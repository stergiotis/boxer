package marshallreflect

import (
	"reflect"
	"sync"

	"github.com/stergiotis/boxer/public/observability/eh/eb"

	"github.com/stergiotis/boxer/public/semistructured/leeway/mappingplan"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/goplan"
)

// PlanFor returns the mappingplan.Plan derived from T's struct tags.
// Cached per reflect.Type via sync.Map — call once per type per
// process is the same cost as building the plan once at codegen time.
func PlanFor[T any]() (plan *mappingplan.Plan, err error) {
	rt := reflect.TypeFor[T]()
	plan, err = planForType(rt)
	return
}

var planCache sync.Map // map[reflect.Type]*planEntry

// resolvedPlan bundles a built Plan with its section grouping and its read
// contract. All three are pure functions of the DTO type, so they are computed
// once per type and cached together: Marshal, Unmarshal, and RowComposer read
// the shared groups instead of recomputing goplan.ComputeGroups per row / per
// call, and Unmarshal / Detect read the shared contract rather than deriving it
// per row (ADR-0146 D1).
type resolvedPlan struct {
	plan     *mappingplan.Plan
	groups   []goplan.SectionGroup
	contract mappingplan.ReadContract
}

// planEntry wraps the (resolvedPlan, err) result in a sync.OnceValues so
// concurrent first-touch goroutines collapse onto a single buildPlan +
// ComputeGroups call instead of stampeding the reflection path.
type planEntry struct {
	once func() (*resolvedPlan, error)
}

func resolveForType(rt reflect.Type) (*resolvedPlan, error) {
	if cached, ok := planCache.Load(rt); ok {
		return cached.(*planEntry).once()
	}
	entry := &planEntry{
		once: sync.OnceValues(func() (*resolvedPlan, error) {
			plan, err := buildPlan(rt)
			if err != nil {
				return nil, err
			}
			contract, err := mappingplan.DeriveReadContract(plan)
			if err != nil {
				return nil, err
			}
			return &resolvedPlan{plan: plan, groups: goplan.ComputeGroups(plan), contract: contract}, nil
		}),
	}
	actual, _ := planCache.LoadOrStore(rt, entry)
	return actual.(*planEntry).once()
}

func planForType(rt reflect.Type) (plan *mappingplan.Plan, err error) {
	r, err := resolveForType(rt)
	if err != nil {
		return nil, err
	}
	return r.plan, nil
}

// buildPlan is the reflect front-end of the shared plan builder: it
// classifies each struct field's reflect.Type into a goplan.FieldShape
// and feeds it to goplan.PlanBuilder, which applies exactly the same
// per-field validation + assembly the codegen front-end (marshallgen.ParsePlan)
// uses. The result is a mappingplan.Plan the Marshal / Unmarshal helpers
// drive via the shared TaggedField vocabulary.
func buildPlan(rt reflect.Type) (plan *mappingplan.Plan, err error) {
	if rt.Kind() != reflect.Struct {
		err = eb.Build().Str("type", rt.String()).Errorf("DTO must be a struct type")
		return
	}

	b := goplan.NewPlanBuilder(rt.PkgPath()+"/"+rt.Name(), pkgLastSegment(rt.PkgPath()), rt.Name())

	for f := range rt.Fields() {
		st := f.Tag

		// `_` blank-identifier — entity-level metadata + optional const
		// declarations; validated by the shared builder.
		if f.Name == "_" {
			if err = b.AddUnderscoreField(st.Get("kind"), st.Get("plain"), st.Get("lw")); err != nil {
				return
			}
			continue
		}

		lwTag := st.Get("lw")
		if lwTag == "" {
			err = eb.Build().Str("field", f.Name).Errorf("non-`_` field missing `lw:` tag")
			return
		}

		// An unexported tagged field cannot be read or set through reflection;
		// the plan would build and then mustCall would panic at marshal time
		// (review E-2). Reject at plan-build; marshallgen.ParsePlan applies
		// the same rejection, and the parity corpus gates the two accept
		// sets against each other.
		if !f.IsExported() {
			err = eb.Build().Str("field", f.Name).Errorf("unexported field carries an `lw:` tag; tagged fields must be exported")
			return
		}

		// A `[]S` section field: a slice of a named plain struct — not one of
		// the special struct types the classifier owns (marshalltypes carrier,
		// option.Option, time.Time). Which builder it feeds is the shared
		// grammar decision in goplan.ClassifySliceSection, so this front-end
		// only supplies the two signals it can see off the reflect.Type. The
		// element struct's fields are classified individually and validated by
		// the shared builder either way.
		if isTupleSliceType(f.Type) {
			elem := f.Type.Elem()
			switch goplan.ClassifySliceSection(lwTag, elemHasLwMembershipMarker(elem), elemHasAtMembership(elem)) {
			case goplan.SliceSectionKindNested:
				err = addNestedSectionField(b, rt, f.Name, lwTag, elem, mappingplan.AttrCardinalityMany, false)
			default:
				err = addReflectTupleField(b, rt, f.Name, lwTag, elem)
			}
			if err != nil {
				return
			}
			continue
		}

		// Nested (static-membership) section field: a struct value whose fields
		// are the section's sub-columns (Slice A). Recognised before the scalar
		// classifier, which would otherwise reject a DTO-package struct as an
		// unsupported scalar type.
		if elemType, card, optionalPtr, ok := nestedSectionCardinality(f.Type); ok {
			if err = addNestedSectionField(b, rt, f.Name, lwTag, elemType, card, optionalPtr); err != nil {
				return
			}
			continue
		}

		var shape goplan.FieldShape
		shape, err = classifyReflectTypeInPkg(f.Type, rt.PkgPath())
		if err != nil {
			err = eb.Build().Str("field", f.Name).Errorf("classify field type: %w", err)
			return
		}

		if err = b.AddField(f.Name, lwTag, shape); err != nil {
			return
		}
	}

	return b.Finish()
}

// isTupleSliceType reports whether ft is `[]S` for a named plain struct S
// — the shape selecting the dynamic-membership tuple interpretation. The
// struct types with dedicated classifier lanes (marshalltypes carriers,
// option.Option, time.Time) are excluded and keep their existing paths.
func isTupleSliceType(ft reflect.Type) bool {
	if ft.Kind() != reflect.Slice {
		return false
	}
	e := ft.Elem()
	if e.Kind() != reflect.Struct || e.Name() == "" {
		return false
	}
	switch e.PkgPath() {
	case marshalltypesPkgPath, optionPkgPath, lwPkgPath, "time":
		return false
	}
	return true
}

// addReflectTupleField walks the tuple element struct's fields, classifies
// each with the shared reflect classifier, and hands them to
// goplan.PlanBuilder.AddTupleSliceField — the single home of the tuple
// validation rules, shared with the go/ast front-end.
func addReflectTupleField(b *goplan.PlanBuilder, dto reflect.Type, goFieldName, lwTag string, elemType reflect.Type) (err error) {
	if elemType.PkgPath() != dto.PkgPath() {
		// Front-end parity: the go/ast front-end resolves the element struct
		// from the DTO's own file, so a foreign-package element type would be
		// reflect-only. Reject it here with the reason.
		err = eb.Build().Str("field", goFieldName).Str("elemType", elemType.String()).Errorf("tuple element struct must be declared in the DTO's package (the marshallgen front-end resolves it from the DTO's file)")
		return
	}
	elems := make([]goplan.TupleElem, 0, elemType.NumField())
	for ef := range elemType.Fields() {
		if ef.Name == "_" {
			err = eb.Build().Str("field", goFieldName).Errorf("`_` fields are not supported inside a tuple element struct — entity metadata belongs on the DTO")
			return
		}
		lw := ef.Tag.Get("lw")
		if lw == "" {
			err = eb.Build().Str("field", goFieldName).Str("elemField", ef.Name).Errorf("tuple element field missing `lw:` tag")
			return
		}
		if !ef.IsExported() {
			err = eb.Build().Str("field", goFieldName).Str("elemField", ef.Name).Errorf("unexported tuple element field carries an `lw:` tag; tagged fields must be exported")
			return
		}
		var shape goplan.FieldShape
		shape, err = classifyReflectType(ef.Type)
		if err != nil {
			err = eb.Build().Str("field", goFieldName).Str("elemField", ef.Name).Errorf("classify tuple element field type: %w", err)
			return
		}
		elems = append(elems, goplan.TupleElem{GoFieldName: ef.Name, LWTag: lw, Shape: shape})
	}
	return b.AddTupleSliceField(goFieldName, lwTag, elemType.Name(), elems)
}

// isAttrStructType reports whether t is a named plain struct usable as a nested
// attribute struct (or a dynamic-tuple element): a named struct that is NOT one
// of the struct types with a dedicated classifier lane (marshalltypes carriers,
// option.Option, time.Time, roaring). The same exclusion set isTupleSliceType
// uses, factored out so the nested-section detector shares it.
func isAttrStructType(t reflect.Type) bool {
	if t.Kind() != reflect.Struct || t.Name() == "" {
		return false
	}
	switch t.PkgPath() {
	case marshalltypesPkgPath, optionPkgPath, roaringPkgPath, lwPkgPath, "time":
		return false
	}
	return true
}

// elemHasLwMembershipMarker reports whether a slice-of-struct element carries an
// lw.* membership marker FIELD (lw.Ref / lw.Verbatim / …) — the nested-model,
// tag-free spelling of a per-attribute membership. Such a `[]S` is a dynamic
// nested tuple. elemHasAtMembership is the sibling for the original
// `@membership`-tag spelling (ADR-0103); the two route to different builders.
func elemHasLwMembershipMarker(elemType reflect.Type) bool {
	for field := range elemType.Fields() {
		if isLwMembershipType(field.Type) {
			return true
		}
	}
	return false
}

func elemHasAtMembership(elemType reflect.Type) bool {
	for field := range elemType.Fields() {
		if goplan.IsAtMembershipTag(field.Tag.Get("lw")) {
			return true
		}
	}
	return false
}

// nestedSectionCardinality reports whether ft is a nested (static-membership)
// section field with a *non-slice* shape and, if so, its element struct type and
// attributes-per-row cardinality: a struct value `S` → One; a pointer `*S` or an
// `option.Option[S]` → Optional (zero-or-one). The static-Many shape (`[]S`) is
// recognised separately in buildPlan (it shares the `isTupleSliceType` slice
// check with the dynamic tuple, disambiguated by the tag).
func nestedSectionCardinality(ft reflect.Type) (elemType reflect.Type, card mappingplan.AttrCardinalityE, optionalPtr bool, ok bool) {
	switch ft.Kind() {
	case reflect.Struct:
		if ft.PkgPath() == optionPkgPath {
			// option.Option[S]: the payload S is the attribute struct.
			if vf, has := ft.FieldByName("Val"); has && isAttrStructType(vf.Type) {
				return vf.Type, mappingplan.AttrCardinalityOptional, false, true
			}
			return nil, 0, false, false
		}
		if isAttrStructType(ft) {
			return ft, mappingplan.AttrCardinalityOne, false, true
		}
	case reflect.Pointer:
		if isAttrStructType(ft.Elem()) {
			return ft.Elem(), mappingplan.AttrCardinalityOptional, true, true
		}
	}
	return nil, 0, false, false
}

// addNestedSectionField walks a nested section struct's fields, classifies each
// with the shared reflect classifier, and hands them to
// goplan.PlanBuilder.AddNestedSliceFieldWithPtr — the static-membership sibling of
// addReflectTupleField. Unlike a tuple element, a nested sub-column field need
// not carry an `lw:` tag (its column defaults to "value", the flat
// single-sub-column default); the tag, when present, names the column and may
// carry a `,ct=` override.
func addNestedSectionField(b *goplan.PlanBuilder, dto reflect.Type, goFieldName, lwTag string, elemType reflect.Type, card mappingplan.AttrCardinalityE, optionalPtr bool) (err error) {
	if elemType.PkgPath() != dto.PkgPath() {
		// Front-end parity with the go/ast path, which resolves the struct from
		// the DTO's own file.
		err = eb.Build().Str("field", goFieldName).Str("elemType", elemType.String()).Errorf("nested section struct must be declared in the DTO's package (the marshallgen front-end resolves it from the DTO's file)")
		return
	}
	elems := make([]goplan.TupleElem, 0, elemType.NumField())
	for ef := range elemType.Fields() {
		if ef.Name == "_" {
			err = eb.Build().Str("field", goFieldName).Errorf("`_` fields are not supported inside a nested section struct — entity metadata belongs on the DTO")
			return
		}
		if !ef.IsExported() {
			err = eb.Build().Str("field", goFieldName).Str("elemField", ef.Name).Errorf("unexported field in a nested section struct")
			return
		}
		var shape goplan.FieldShape
		shape, err = classifyReflectTypeInPkg(ef.Type, dto.PkgPath())
		if err != nil {
			err = eb.Build().Str("field", goFieldName).Str("elemField", ef.Name).Errorf("classify nested sub-column field type: %w", err)
			return
		}
		elems = append(elems, goplan.TupleElem{GoFieldName: ef.Name, LWTag: ef.Tag.Get("lw"), Shape: shape})
	}
	return b.AddNestedSliceFieldWithPtr(goFieldName, lwTag, elemType.Name(), elems, card, optionalPtr)
}

func pkgLastSegment(pkg string) string {
	if pkg == "" {
		return "main"
	}
	for i := len(pkg) - 1; i >= 0; i-- {
		if pkg[i] == '/' {
			return pkg[i+1:]
		}
	}
	return pkg
}
