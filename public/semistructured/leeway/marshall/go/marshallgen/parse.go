package marshallgen

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh/eb"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/mappingplan"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/goplan"
)

const (
	optionPkgPath        = "github.com/stergiotis/boxer/public/functional/option"
	roaringPkgPath       = "github.com/RoaringBitmap/roaring"
	lwPkgPath            = "github.com/stergiotis/boxer/public/semistructured/leeway/marshall/lw"
	marshalltypesPkgPath = "github.com/stergiotis/boxer/public/semistructured/leeway/marshall/marshalltypes"
)

// importAliasMap maps local package identifiers in a Go source file to their
// canonical package paths, enabling aliased imports (e.g. `import opt "..."`)
// to classify identically to marshallreflect's PkgPath() checks.
type importAliasMap map[string]string

func buildImportAliasMap(file *ast.File) importAliasMap {
	m := make(importAliasMap, len(file.Imports))
	for _, imp := range file.Imports {
		path := stripQuotes(imp.Path.Value)
		var local string
		if imp.Name != nil {
			local = imp.Name.Name
		} else {
			if idx := strings.LastIndexByte(path, '/'); idx >= 0 {
				local = path[idx+1:]
			} else {
				local = path
			}
		}
		if local != "" && local != "_" && local != "." {
			m[local] = path
		}
	}
	return m
}

func (m importAliasMap) isPkg(ident, fullPath, defaultName string) bool {
	if p, ok := m[ident]; ok {
		return p == fullPath || strings.HasSuffix(p, "/"+defaultName)
	}
	return ident == defaultName
}

func (m importAliasMap) isTime(ident string) bool {
	if p, ok := m[ident]; ok {
		return p == "time"
	}
	return ident == "time"
}

// loadSiblingStructs scans non-test, non-generated sibling .go files in the
// same directory and package so tuple/nested element structs declared in
// another file of the same package resolve without failing ParsePlan.
func loadSiblingStructs(inputPath, pkgName string, existing map[string]*ast.StructType, existingScalars map[string]scalarTypeDecl) (all map[string]*ast.StructType, sibImports map[string]importAliasMap, scalars scalarTypeMap) {
	all = make(map[string]*ast.StructType, len(existing)+8)
	sibImports = make(map[string]importAliasMap)
	decls := make(map[string]scalarTypeDecl, len(existingScalars)+8)
	for k, v := range existing {
		all[k] = v
	}
	for k, v := range existingScalars {
		decls[k] = v
	}
	dir := filepath.Dir(inputPath)
	scalars = scalarTypeMap{decls: decls, ext: newExtScalarResolver(dir)}
	base := filepath.Base(inputPath)
	isTestInput := strings.HasSuffix(base, "_test.go")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == base || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".out.go") {
			continue
		}
		if !isTestInput && strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, perr := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if perr != nil || f.Name.Name != pkgName {
			continue
		}
		imp := buildImportAliasMap(f)
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if st, isStruct := ts.Type.(*ast.StructType); isStruct {
					if _, dup := all[ts.Name.Name]; !dup {
						all[ts.Name.Name] = st
						sibImports[ts.Name.Name] = imp
					}
					continue
				}
				if _, dup := decls[ts.Name.Name]; !dup {
					decls[ts.Name.Name] = scalarTypeDecl{expr: ts.Type, imports: imp}
				}
			}
		}
	}
	return
}

type scalarTypeDecl struct {
	expr    ast.Expr
	imports importAliasMap
}

type scalarTypeMap struct {
	decls map[string]scalarTypeDecl
	ext   *extScalarResolver
}

// resolveScalar resolves a package-local named scalar type (e.g. `type Status string`,
// `type MyDur time.Duration`, `type Local otherpkg.Code`, or alias chains) to its
// underlying built-in Go type spelling accepted by goplan.ScalarCanonicalForGoType.
// Returns ("", false) for non-scalar types (structs, slices including named []byte, maps, etc.).
func (m scalarTypeMap) resolveScalar(name string) (base string, ok bool) {
	seen := map[string]bool{}
	cur := name
	for {
		if seen[cur] {
			return "", false
		}
		seen[cur] = true
		decl, found := m.decls[cur]
		if !found {
			return "", false
		}
		switch v := decl.expr.(type) {
		case *ast.Ident:
			if isBuiltinScalarIdent(v.Name) {
				return v.Name, true
			}
			cur = v.Name
		case *ast.SelectorExpr:
			if x, isId := v.X.(*ast.Ident); isId {
				if decl.imports.isTime(x.Name) && v.Sel.Name == "Duration" {
					return "int64", true
				}
				if pkgPath, okImp := decl.imports[x.Name]; okImp && m.ext != nil {
					return m.ext.resolve(x.Name, pkgPath, v.Sel.Name, false)
				}
			}
			return "", false
		case *ast.ArrayType:
			if v.Len == nil {
				return "", false // named []byte is rejected for parity
			}
			bl, okLen := v.Len.(*ast.BasicLit)
			elt, okElt := v.Elt.(*ast.Ident)
			if okLen && bl.Kind == token.INT && okElt && (elt.Name == "byte" || elt.Name == "uint8") {
				return "[" + bl.Value + "]byte", true
			}
			return "", false
		default:
			return "", false
		}
	}
}

func isBuiltinScalarIdent(name string) bool {
	switch name {
	case "uint8", "uint16", "uint32", "uint64",
		"int8", "int16", "int32", "int64",
		"float32", "float64", "bool", "string":
		return true
	}
	return false
}

// ParsePlan parses the DTO source file at inputPath and returns the
// resolved mappingplan.Plan. The file declares exactly one DTO struct — the
// one carrying an `_` field with `kind:"<name>"` — plus, optionally, the
// tuple / nested element structs its fields reference. Beside the `_` field
// the DTO carries plain columns (`lw:",<col>"`) and tagged-value fields
// (`lw:"<membership>[,<section>[:<column>]][,<flag>…]"`).
//
// ParsePlan does NOT consult any membership registry or schema
// descriptor. Membership-name typos, missing memberships, and
// section / Go-type incompatibilities surface at `go build` time of
// the generated wrapper output, where the FactsWrapper / NoOpWrapper
// reference `vdd.Memb<Name>` (facts) or compare against package-local
// consts (anchor), and where the generated BuildEntities /
// FillFromArrow are bound against a typed DML / RA at the call site.
//
// What ParsePlan does check:
//
//   - lw: tag grammar (comma layout, optional section, optional sub-
//     column, optional trailing flag tokens).
//   - Recognised flag tokens (`unit`, channel flags, `const=`,
//     `ct=<canonical>`).
//   - Flag-vs-Go-shape consistency (see mappingplan.FieldFlags doc).
//   - mappingplan.Plan completeness (kind name present, at least one plain column).
//   - In-DTO uniqueness of (membership, sub-column) pairs.
//   - Forbidden Go shapes: Option[[]T] (except Option[[]byte]),
//     []Option[T], multi-name fields, non-roaring pointer types, plain
//     fields with non-scalar shapes.
func ParsePlan(inputPath string) (plan *mappingplan.Plan, err error) {
	fset := token.NewFileSet()
	var file *ast.File
	file, err = parser.ParseFile(fset, inputPath, nil, parser.ParseComments)
	if err != nil {
		err = eb.Build().Str("input", inputPath).Errorf("parse file: %w", err)
		return
	}
	imports := buildImportAliasMap(file)

	// Collect every top-level struct type. One is the DTO; the others may
	// only be tuple element structs referenced by the DTO's slice-of-struct
	// fields (ADR-0103) — anything else keeps the one-DTO-per-file error.
	structDecls := map[string]*ast.StructType{}
	scalarDecls := map[string]scalarTypeDecl{}
	var structOrder []string
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			if st, isStruct := ts.Type.(*ast.StructType); isStruct {
				structDecls[ts.Name.Name] = st
				structOrder = append(structOrder, ts.Name.Name)
				continue
			}
			scalarDecls[ts.Name.Name] = scalarTypeDecl{expr: ts.Type, imports: imports}
		}
	}
	if len(structOrder) == 0 {
		err = eb.Build().Str("input", inputPath).Errorf("no struct type found in input")
		return
	}
	var structType *ast.StructType
	var kindType string
	if len(structOrder) == 1 {
		kindType = structOrder[0]
		structType = structDecls[kindType]
	} else {
		// With several structs the DTO is the (single) one carrying the `_`
		// entity-level kind field; the rest must be tuple element types.
		for _, name := range structOrder {
			if !structHasKindField(structDecls[name]) {
				continue
			}
			if structType != nil {
				err = eb.Build().Str("input", inputPath).Errorf("more than one struct carries a `_` kind field; only one DTO per file")
				return
			}
			kindType = name
			structType = structDecls[name]
		}
		if structType == nil {
			err = eb.Build().Str("input", inputPath).Errorf("several structs declared but none carries the `_` kind field — with tuple element structs present, the DTO must declare `kind:`")
			return
		}
	}

	allStructs, sibImports, allScalars := loadSiblingStructs(inputPath, file.Name.Name, structDecls, scalarDecls)
	elemImports := func(name string) importAliasMap {
		if m, ok := sibImports[name]; ok {
			return m
		}
		return imports
	}

	// Per-field validation + plan assembly is shared with the reflect
	// front-end (marshallreflect.buildPlan) via goplan.PlanBuilder; this loop
	// only handles the go/ast-specific concerns (tag extraction, the
	// multi-name/anonymous-field check, type classification).
	b := goplan.NewPlanBuilder(inputPath, file.Name.Name, kindType)
	usedTupleStructs := map[string]bool{}

	for _, field := range structType.Fields.List {
		if field.Tag == nil {
			err = eb.Build().Str("input", inputPath).Errorf("untagged DTO field; every field must carry `lw:` or be the `_` entity-level field")
			return
		}
		st := reflect.StructTag(stripQuotes(field.Tag.Value))

		// `_` entity-level field — kind directive and/or a `,const=`
		// declaration; validated by the shared builder.
		if len(field.Names) == 1 && field.Names[0].Name == "_" {
			if err = b.AddUnderscoreField(st.Get("kind"), st.Get("plain"), st.Get("lw")); err != nil {
				return
			}
			continue
		}

		lwTag := st.Get("lw")
		if lwTag == "" {
			err = eb.Build().Str("input", inputPath).Str("field", fieldNamesString(field)).Errorf("non-`_` field missing `lw:` tag")
			return
		}
		// Multi-name / anonymous fields are a go/ast-only concern (reflect
		// fields always carry exactly one name).
		if len(field.Names) != 1 {
			err = eb.Build().Str("input", inputPath).Errorf("multi-name or anonymous struct field forbidden — declare one field per line")
			return
		}
		goFieldName := field.Names[0].Name

		// An unexported tagged field would generate a codec that compiles
		// in-package while marshallreflect rejects the same DTO (it cannot
		// read or set the field through reflection). Reject at plan-build,
		// matching marshallreflect's message — the parity corpus gates the
		// two accept sets against each other.
		if !ast.IsExported(goFieldName) {
			err = eb.Build().Str("input", inputPath).Str("field", goFieldName).Errorf("unexported field carries an `lw:` tag; tagged fields must be exported")
			return
		}

		if elemName, elemStruct, isSlice := tupleElemStruct(field.Type, allStructs, kindType); isSlice {
			usedTupleStructs[elemName] = true
			eImp := elemImports(elemName)
			var elems []goplan.TupleElem
			switch goplan.ClassifySliceSection(lwTag, elemHasLwMembershipMarkerAst(elemStruct, eImp), elemHasAtMembershipAst(elemStruct)) {
			case goplan.SliceSectionKindNested:
				elems, err = buildAstNestedElems(elemStruct, eImp, allScalars)
				if err != nil {
					err = eb.Build().Str("field", goFieldName).Str("elemStruct", elemName).Errorf("%w", err)
					return
				}
				if err = b.AddNestedSliceFieldWithPtr(goFieldName, lwTag, elemName, elems, mappingplan.AttrCardinalityMany, false); err != nil {
					return
				}
			default:
				elems, err = buildAstTupleElems(elemStruct, eImp, allScalars)
				if err != nil {
					err = eb.Build().Str("field", goFieldName).Str("elemStruct", elemName).Errorf("%w", err)
					return
				}
				if err = b.AddTupleSliceField(goFieldName, lwTag, elemName, elems); err != nil {
					return
				}
			}
			continue
		}

		if elemName, elemStruct, card, optionalPtr, isNested := nestedSectionCardinalityAst(field.Type, allStructs, kindType, imports); isNested {
			usedTupleStructs[elemName] = true
			eImp := elemImports(elemName)
			var elems []goplan.TupleElem
			elems, err = buildAstNestedElems(elemStruct, eImp, allScalars)
			if err != nil {
				err = eb.Build().Str("field", goFieldName).Str("elemStruct", elemName).Errorf("%w", err)
				return
			}
			if err = b.AddNestedSliceFieldWithPtr(goFieldName, lwTag, elemName, elems, card, optionalPtr); err != nil {
				return
			}
			continue
		}

		var shape goplan.FieldShape
		shape, err = classifyTypeWithScalars(field.Type, imports, allScalars)
		if err != nil {
			err = eb.Build().Str("field", goFieldName).Errorf("classify field type: %w", err)
			return
		}

		if err = b.AddField(goFieldName, lwTag, shape); err != nil {
			return
		}
	}

	// Every non-DTO struct in the file must have been consumed as a tuple
	// element type — otherwise the file layout is ambiguous (the historical
	// one-DTO-per-file rule, relaxed exactly for tuple elements).
	for _, name := range structOrder {
		if name == kindType || usedTupleStructs[name] {
			continue
		}
		err = eb.Build().Str("input", inputPath).Str("struct", name).Errorf("struct is neither the DTO nor referenced as a tuple element type; only one DTO per file")
		return
	}

	plan, err = b.Finish()
	if err == nil && plan != nil {
		plan.ExtraImports = allScalars.ext.extraImports()
	}
	return
}

// structHasKindField reports whether the struct declares a `_` field
// carrying a `kind:"…"` tag — the marker identifying the DTO struct when
// a file also declares tuple element structs.
func structHasKindField(st *ast.StructType) bool {
	for _, field := range st.Fields.List {
		if len(field.Names) != 1 || field.Names[0].Name != "_" || field.Tag == nil {
			continue
		}
		if reflect.StructTag(stripQuotes(field.Tag.Value)).Get("kind") != "" {
			return true
		}
	}
	return false
}

// tupleElemStruct reports whether expr is `[]X` for a struct X declared in
// the same file (excluding the DTO struct itself — a self-referential DTO
// slice is not a tuple).
func tupleElemStruct(expr ast.Expr, structDecls map[string]*ast.StructType, kindType string) (name string, st *ast.StructType, ok bool) {
	at, isArr := expr.(*ast.ArrayType)
	if !isArr || at.Len != nil {
		return
	}
	id, isIdent := at.Elt.(*ast.Ident)
	if !isIdent || id.Name == kindType {
		return
	}
	st, ok = structDecls[id.Name]
	name = id.Name
	return
}

// buildAstTupleElems walks a tuple element struct's fields and classifies
// each with the shared go/ast classifier; the validation rules live in
// goplan.PlanBuilder.AddTupleSliceField, shared with the reflect
// front-end.
func buildAstTupleElems(st *ast.StructType, imports importAliasMap, scalars scalarTypeMap) (elems []goplan.TupleElem, err error) {
	for _, field := range st.Fields.List {
		if len(field.Names) != 1 {
			err = eb.Build().Errorf("multi-name or anonymous tuple element field forbidden — declare one field per line")
			return
		}
		name := field.Names[0].Name
		if name == "_" {
			err = eb.Build().Errorf("`_` fields are not supported inside a tuple element struct — entity metadata belongs on the DTO")
			return
		}
		if !ast.IsExported(name) {
			err = eb.Build().Str("elemField", name).Errorf("unexported tuple element field; fields must be exported")
			return
		}
		if field.Tag == nil {
			err = eb.Build().Str("elemField", name).Errorf("tuple element field missing `lw:` tag")
			return
		}
		lw := reflect.StructTag(stripQuotes(field.Tag.Value)).Get("lw")
		if lw == "" {
			err = eb.Build().Str("elemField", name).Errorf("tuple element field missing `lw:` tag")
			return
		}
		var shape goplan.FieldShape
		shape, err = classifyTypeWithScalars(field.Type, imports, scalars)
		if err != nil {
			err = eb.Build().Str("elemField", name).Errorf("classify tuple element field type: %w", err)
			return
		}
		elems = append(elems, goplan.TupleElem{GoFieldName: name, LWTag: lw, Shape: shape})
	}
	return
}

func elemHasLwMembershipMarkerAst(st *ast.StructType, imports importAliasMap) bool {
	for _, field := range st.Fields.List {
		if name, _, _, ok := lwMarkerName(field.Type, imports); ok && goplan.IsMembershipMarker(name) {
			return true
		}
	}
	return false
}

func elemHasAtMembershipAst(st *ast.StructType) bool {
	for _, field := range st.Fields.List {
		if field.Tag == nil {
			continue
		}
		lw := reflect.StructTag(stripQuotes(field.Tag.Value)).Get("lw")
		if goplan.IsAtMembershipTag(lw) {
			return true
		}
	}
	return false
}

// nestedSectionCardinalityAst reports whether expr is a non-slice NESTED section:
// a struct value `S` (One), `option.Option[S]` (Optional, optionalPtr=false),
// or `*S` (Optional, optionalPtr=true), where S is a struct declared in this
// package (not the DTO). Mirrors marshallreflect.nestedSectionCardinality.
func nestedSectionCardinalityAst(expr ast.Expr, structDecls map[string]*ast.StructType, kindType string, imports importAliasMap) (name string, st *ast.StructType, card mappingplan.AttrCardinalityE, optionalPtr bool, ok bool) {
	local := func(id *ast.Ident) (*ast.StructType, bool) {
		if id == nil || id.Name == kindType {
			return nil, false
		}
		s, found := structDecls[id.Name]
		return s, found
	}
	switch v := expr.(type) {
	case *ast.Ident: // S → One
		if s, found := local(v); found {
			return v.Name, s, mappingplan.AttrCardinalityOne, false, true
		}
	case *ast.StarExpr: // *S → Optional (pointer form)
		if id, isIdent := v.X.(*ast.Ident); isIdent {
			if s, found := local(id); found {
				return id.Name, s, mappingplan.AttrCardinalityOptional, true, true
			}
		}
	case *ast.IndexExpr: // option.Option[S] → Optional
		if sel, sok := v.X.(*ast.SelectorExpr); sok && sel.Sel.Name == "Option" {
			if pkg, pok := sel.X.(*ast.Ident); pok && imports.isPkg(pkg.Name, optionPkgPath, "option") {
				if id, isIdent := v.Index.(*ast.Ident); isIdent {
					if s, found := local(id); found {
						return id.Name, s, mappingplan.AttrCardinalityOptional, false, true
					}
				}
			}
		}
	}
	return
}

func buildAstNestedElems(st *ast.StructType, imports importAliasMap, scalars scalarTypeMap) (elems []goplan.TupleElem, err error) {
	for _, field := range st.Fields.List {
		if len(field.Names) != 1 {
			err = eb.Build().Errorf("multi-name or anonymous nested sub-column field forbidden — declare one field per line")
			return
		}
		name := field.Names[0].Name
		if name == "_" {
			err = eb.Build().Errorf("`_` fields are not supported inside a nested attribute struct — entity metadata belongs on the DTO")
			return
		}
		if !ast.IsExported(name) {
			err = eb.Build().Str("elemField", name).Errorf("unexported nested sub-column field; fields must be exported")
			return
		}
		var lw string
		if field.Tag != nil {
			lw = reflect.StructTag(stripQuotes(field.Tag.Value)).Get("lw")
		}
		var shape goplan.FieldShape
		shape, err = classifyTypeWithScalars(field.Type, imports, scalars)
		if err != nil {
			err = eb.Build().Str("elemField", name).Errorf("classify nested sub-column field type: %w", err)
			return
		}
		elems = append(elems, goplan.TupleElem{GoFieldName: name, LWTag: lw, Shape: shape})
	}
	return
}

func lwMarkerName(expr ast.Expr, imports importAliasMap) (name string, indexArg ast.Expr, isSlice, ok bool) {
	switch v := expr.(type) {
	case *ast.SelectorExpr: // lw.Ref, lw.IPv4, …
		if pkg, pok := v.X.(*ast.Ident); pok && imports.isPkg(pkg.Name, lwPkgPath, "lw") {
			return v.Sel.Name, nil, false, true
		}
	case *ast.IndexExpr: // lw.Single[T]
		if sel, sok := v.X.(*ast.SelectorExpr); sok {
			if pkg, pok := sel.X.(*ast.Ident); pok && imports.isPkg(pkg.Name, lwPkgPath, "lw") {
				return sel.Sel.Name, v.Index, false, true
			}
		}
	case *ast.ArrayType: // []lw.Ref
		if v.Len == nil {
			n, idx, _, o := lwMarkerName(v.Elt, imports)
			return n, idx, true, o
		}
	}
	return "", nil, false, false
}

func classifyLwMarker(name string, indexArg ast.Expr, isSlice bool, imports importAliasMap, scalars scalarTypeMap) (shape goplan.FieldShape, err error) {
	if name == "Single" && indexArg != nil {
		if isSlice {
			err = eb.Build().Str("marker", "lw."+name).Errorf("only lw membership markers (lw.Ref / lw.Verbatim / …) may be sliced — []lw.Single / []lw.<lane> is not supported")
			return
		}
		inner, _, rerr := renderScalarWithMarker(indexArg, imports, scalars)
		if rerr != nil {
			err = rerr
			return
		}
		shape.Canonical, err = goplan.ScalarCanonicalForGoType(inner)
		if err != nil {
			return
		}
		shape.Unit = true
		shape.MarkerGoType = "lw.Single[" + inner + "]"
		return
	}
	if ls, ok, lerr := goplan.LaneMarkerShape(name); ok {
		if lerr != nil {
			err = lerr
			return
		}
		if isSlice {
			err = eb.Build().Str("marker", "lw."+name).Errorf("only lw membership markers (lw.Ref / lw.Verbatim / …) may be sliced — []lw.Single / []lw.<lane> is not supported")
			return
		}
		return ls, nil
	}
	shape, ok, err := goplan.MembershipMarkerShape(name)
	if err != nil {
		return
	}
	if !ok {
		err = eb.Build().Str("marker", "lw."+name).Errorf("unknown lw marker type (recognised: Single[T], IPv4, IPv6, IPv4Prefix, IPv6Prefix, Ref, HighRef, Verbatim, HighVerbatim)")
		return
	}
	if isSlice {
		shape.Canonical = canonicaltypes.PromoteScalarPrim(shape.Canonical, canonicaltypes.ScalarModifierHomogenousArray)
	}
	return
}

func stripQuotes(s string) (out string) {
	out, err := strconv.Unquote(s)
	if err != nil {
		out = s
	}
	return
}

func fieldNamesString(field *ast.Field) (out string) {
	names := make([]string, 0, len(field.Names))
	for _, id := range field.Names {
		names = append(names, id.Name)
	}
	out = strings.Join(names, ",")
	return
}

func classifyType(expr ast.Expr, imports importAliasMap) (shape goplan.FieldShape, err error) {
	return classifyTypeWithScalars(expr, imports, scalarTypeMap{})
}

func classifyTypeWithScalars(expr ast.Expr, imports importAliasMap, scalars scalarTypeMap) (shape goplan.FieldShape, err error) {
	if mname, idxArg, isSlice, ok := lwMarkerName(expr, imports); ok {
		return classifyLwMarker(mname, idxArg, isSlice, imports, scalars)
	}
	// option.Option[T] at the top level (functional.option in boxer).
	if idx, ok := expr.(*ast.IndexExpr); ok {
		sel, sok := idx.X.(*ast.SelectorExpr)
		pkgOk := false
		if sok {
			if pkg, pok := sel.X.(*ast.Ident); pok {
				pkgOk = imports.isPkg(pkg.Name, optionPkgPath, "option")
			}
		}
		if !sok || !pkgOk || sel.Sel.Name != "Option" {
			err = eb.Build().Errorf("only option.Option[T] generic wrapper is supported")
			return
		}
		shape.IsOption = true
		if at, isArr := idx.Index.(*ast.ArrayType); isArr && at.Len == nil {
			id, isIdent := at.Elt.(*ast.Ident)
			if !isIdent || (id.Name != "byte" && id.Name != "uint8") {
				err = eb.Build().Errorf("option.Option[[]T] is forbidden — use []T for multi-element membership (option.Option[[]byte] is allowed as a scalar blob)")
				return
			}
			shape.Canonical, err = goplan.ScalarCanonicalForGoType("[]byte")
			return
		}
		var inner, marker string
		inner, marker, err = renderScalarWithMarker(idx.Index, imports, scalars)
		if err != nil {
			return
		}
		shape.MarkerGoType = marker
		shape.Canonical, err = goplan.ScalarCanonicalForGoType(inner)
		return
	}
	// []T at the top level.
	if at, ok := expr.(*ast.ArrayType); ok && at.Len == nil {
		if _, isIdx := at.Elt.(*ast.IndexExpr); isIdx {
			err = eb.Build().Errorf("[]Option[T] is forbidden — Option[T] is only allowed as a scalar field")
			return
		}
		if id, isIdent := at.Elt.(*ast.Ident); isIdent && (id.Name == "byte" || id.Name == "uint8") {
			shape.Canonical, err = goplan.ScalarCanonicalForGoType("[]byte")
			return
		}
		if sel, isSel := at.Elt.(*ast.SelectorExpr); isSel {
			if pkg, pkgOk := sel.X.(*ast.Ident); pkgOk && imports.isPkg(pkg.Name, marshalltypesPkgPath, "marshalltypes") {
				err = eb.Build().Str("carrier", sel.Sel.Name).Errorf("slice carriers were removed with `,explode` (ADR-0113 D1) — a carrier is a scalar `marshalltypes.<T>`, one per attribute")
				return
			}
		}
		var elem string
		elem, err = renderInner(at.Elt, imports)
		if err != nil {
			return
		}
		var scalar canonicaltypes.PrimitiveAstNodeI
		scalar, err = goplan.ScalarCanonicalForGoType(elem)
		if err != nil {
			return
		}
		shape.Canonical = canonicaltypes.PromoteScalarPrim(scalar, canonicaltypes.ScalarModifierHomogenousArray)
		return
	}
	// *roaring.Bitmap — the only allowed pointer-typed field on a scalar/set slot.
	if se, ok := expr.(*ast.StarExpr); ok {
		sel, sok := se.X.(*ast.SelectorExpr)
		if sok {
			pkg, pkgOk := sel.X.(*ast.Ident)
			if pkgOk && imports.isPkg(pkg.Name, roaringPkgPath, "roaring") && sel.Sel.Name == "Bitmap" {
				shape.Canonical = canonicaltypes.PromoteScalarPrim(goplan.RoaringElemCanonical(), canonicaltypes.ScalarModifierSet)
				return
			}
		}
		err = eb.Build().Errorf("pointer types forbidden except *roaring.Bitmap — use option.Option[T] for ZeroToOne fields")
		return
	}
	// marshalltypes carrier (Cut-2)
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		if pkg, pkgOk := sel.X.(*ast.Ident); pkgOk && imports.isPkg(pkg.Name, marshalltypesPkgPath, "marshalltypes") {
			shape.CarrierType = sel.Sel.Name
			return
		}
	}
	// Plain scalar (T, time.Time, time.Duration, local named scalar, fixed-length [N]byte).
	var scalar, marker string
	scalar, marker, err = renderScalarWithMarker(expr, imports, scalars)
	if err != nil {
		return
	}
	shape.MarkerGoType = marker
	shape.Canonical, err = goplan.ScalarCanonicalForGoType(scalar)
	return
}

// renderScalarWithMarker resolves expr to its built-in Go type spelling plus
// an optional GoMarkerType when expr is time.Duration or a package-local named
// scalar type.
func renderScalarWithMarker(expr ast.Expr, imports importAliasMap, scalars scalarTypeMap) (base string, marker string, err error) {
	switch v := expr.(type) {
	case *ast.Ident:
		if !isBuiltinScalarIdent(v.Name) && len(scalars.decls) > 0 {
			if resolved, ok := scalars.resolveScalar(v.Name); ok {
				return resolved, v.Name, nil
			}
		}
		return v.Name, "", nil
	case *ast.SelectorExpr:
		x, ok := v.X.(*ast.Ident)
		if !ok {
			err = eb.Build().Errorf("nested selector type not supported")
			return
		}
		if imports.isTime(x.Name) && v.Sel.Name == "Duration" {
			return "int64", "time.Duration", nil
		}
		if !(imports.isTime(x.Name) && v.Sel.Name == "Time") && scalars.ext != nil {
			if pkgPath, okImp := imports[x.Name]; okImp {
				if resolved, okExt := scalars.ext.resolve(x.Name, pkgPath, v.Sel.Name, true); okExt {
					return resolved, x.Name + "." + v.Sel.Name, nil
				}
			}
		}
	}
	base, err = renderInner(expr, imports)
	return
}

func renderInner(expr ast.Expr, imports importAliasMap) (s string, err error) {
	switch v := expr.(type) {
	case *ast.Ident:
		s = v.Name
	case *ast.SelectorExpr:
		x, ok := v.X.(*ast.Ident)
		if !ok {
			err = eb.Build().Errorf("nested selector type not supported")
			return
		}
		if imports.isTime(x.Name) && v.Sel.Name == "Time" {
			s = "time.Time"
			return
		}
		s = x.Name + "." + v.Sel.Name
	case *ast.ArrayType:
		if v.Len == nil {
			elt, ok := v.Elt.(*ast.Ident)
			if !ok || (elt.Name != "byte" && elt.Name != "uint8") {
				err = eb.Build().Errorf("only []byte slices and fixed-length [N]byte arrays are supported")
				return
			}
			s = "[]byte"
			return
		}
		bl, ok := v.Len.(*ast.BasicLit)
		if !ok || bl.Kind != token.INT {
			err = eb.Build().Errorf("only fixed-length `[N]byte` arrays are supported (e.g. [4]byte, [16]byte)")
			return
		}
		elt, ok := v.Elt.(*ast.Ident)
		if !ok || (elt.Name != "byte" && elt.Name != "uint8") {
			err = eb.Build().Errorf("only byte arrays are supported as fixed-length payloads")
			return
		}
		s = "[" + bl.Value + "]byte"
	case *ast.StarExpr:
		err = eb.Build().Errorf("pointer types forbidden — use option.Option[T] for ZeroToOne fields")
		return
	default:
		err = eb.Build().Type("expr", expr).Errorf("unsupported type expression")
		return
	}
	return
}
