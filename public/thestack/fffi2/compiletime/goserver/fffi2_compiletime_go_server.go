package goserver

import (
	"fmt"
	"io"
	"iter"
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/containers"
	"github.com/stergiotis/boxer/public/containers/ragged"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/codegen"
	"github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

const (
	defaultBlockEndFunc         = "End"
	defaultIdentityCreatorType  = "WidgetIdCreatorI"
	defaultIdentityRefType      = "widgethandle.WidgetHandle"
	defaultIdentityRefImport    = "github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	defaultFuncProcIdOffsetExpr = "FuncProcIdOffset"
)

// ArgAdapter customizes the Go parameter type and marshalling statement emitted
// for arguments carrying a specific ir.ArgAnnotation.
type ArgAdapter struct {
	// GoType is the Go parameter type emitted in generated signatures.
	GoType string
	// Imports lists import paths required in generated files using this adapter.
	Imports []string
	// PutPlain formats the marshalling statement for a plain argument given the
	// builder variable name (e.g. "r") and parameter name.
	PutPlain func(builderVar, argVar string) string
	// PutEval formats the marshalling statement for an evaluated argument given
	// the builder variable name and parameter name.
	PutEval func(builderVar, argVar string) string
}

// Config configures Go server binding generation. Zero-value fields fall back
// to defaults matching the imzero2/egui2 conventions.
type Config struct {
	// BlockEndFunc is the function invoked at the end of a BlockIterator scope
	// (default: "End").
	BlockEndFunc string
	// IdentityCreatorType is the Go parameter/field type for HasId (!IsReference)
	// nodes (default: "WidgetIdCreatorI").
	IdentityCreatorType string
	// IdentityRefType is the Go parameter type for HasId && IsReference nodes
	// (default: "widgethandle.WidgetHandle").
	IdentityRefType string
	// IdentityRefImport is the import path for IdentityRefType when used.
	// Defaults to widgethandle when IdentityRefType is empty; leave empty when
	// a custom IdentityRefType is declared in the generated package itself.
	IdentityRefImport string
	// FuncProcIdOffsetExpr is the Go expression added to FuncProcId enum values
	// (default: "FuncProcIdOffset").
	FuncProcIdOffsetExpr string
	// ArgAdapters maps ir.ArgAnnotation values to custom Go types and
	// marshalling helpers.
	ArgAdapters map[ir.ArgAnnotation]ArgAdapter
	// ValidateOptions are passed to ir.Validate before generating code.
	ValidateOptions []ir.ValidateOption
}

func (inst Config) withDefaults() Config {
	if inst.BlockEndFunc == "" {
		inst.BlockEndFunc = defaultBlockEndFunc
	}
	if inst.IdentityCreatorType == "" {
		inst.IdentityCreatorType = defaultIdentityCreatorType
	}
	if inst.IdentityRefType == "" {
		inst.IdentityRefType = defaultIdentityRefType
		if inst.IdentityRefImport == "" {
			inst.IdentityRefImport = defaultIdentityRefImport
		}
	}
	if inst.FuncProcIdOffsetExpr == "" {
		inst.FuncProcIdOffsetExpr = defaultFuncProcIdOffsetExpr
	}
	return inst
}

// WriterHolder collects the output streams for the five generated Go files.
type WriterHolder struct {
	MethodWriter  io.Writer
	FactoryWriter io.Writer
	FetcherWriter io.Writer
	EnumWriter    io.Writer
	TypeWriter    io.Writer
}

func composeConcreteTypeName(t ir.ConcreteType) string {
	return t.GetName().Convert(naming.UpperCamelCase).String() + "S"
}
func composeAbstractTypeName(t ir.AbstractType) string {
	return t.GetName().Convert(naming.UpperCamelCase).String() + "I"
}
func composeTypeName(t ir.TypeI) string {
	switch tt := t.(type) {
	case ir.ConcreteType:
		return composeConcreteTypeName(tt)
	case ir.AbstractType:
		return composeAbstractTypeName(tt)
	}
	return "<invalid>"
}

func annotationAt(annotations []ir.ArgAnnotation, i int) ir.ArgAnnotation {
	if i < len(annotations) {
		return annotations[i]
	}
	return ir.ArgAnnotationNone
}

func lookupAdapter(cfg Config, ann ir.ArgAnnotation, acc *compiletime.ErrAccumulator) (adapter ArgAdapter, ok bool) {
	if ann == ir.ArgAnnotationNone {
		return
	}
	adapter, ok = cfg.ArgAdapters[ann]
	if !ok {
		acc.Merge(eb.Build().Str("annotation", string(ann)).Errorf("no ArgAdapter configured for annotation"))
	}
	return
}

func generateArgumentsDeclPlain(first bool, w io.Writer, spec ir.PlainArgumentSpec, cfg Config, acc *compiletime.ErrAccumulator) (firstOut bool) {
	var err error
	for i, name := range spec.Names {
		typ := spec.Types[i]
		if !first {
			_, err = fmt.Fprint(w, ", ")
			acc.Merge(err)
		}
		var typeCode string
		if ann := annotationAt(spec.Annotations, i); ann != ir.ArgAnnotationNone {
			if adapter, ok := lookupAdapter(cfg, ann, acc); ok {
				if adapter.GoType == "" {
					acc.Merge(eb.Build().Str("annotation", string(ann)).Errorf("ArgAdapter has empty GoType"))
				} else {
					typeCode = adapter.GoType
				}
			}
		}
		if typeCode == "" {
			typeCode, _, _, err = codegen.GenerateGoCode(typ, encodingaspects.EmptyAspectSet)
			acc.Merge(err)
		}
		_, err = fmt.Fprintf(w, "%s %s",
			name.Convert(naming.LowerCamelCase),
			typeCode,
		)
		acc.Merge(err)
		first = false
	}
	firstOut = first
	return
}

func generateArgumentsDeclPlainLastIterator(w io.Writer, it iter.Seq2[naming.StylableName, canonicaltypes.PrimitiveAstNodeI], acc *compiletime.ErrAccumulator) {
	var err error
	names := make([]naming.StylableName, 0, 4)
	typs := make([]canonicaltypes.PrimitiveAstNodeI, 0, 4)
	for name, typ := range it {
		names = append(names, name)
		typs = append(typs, typ)
	}
	l := len(names)
	first := true
	if l == 0 {
		return
	}
	if l > 1 {
		for name, typ := range ragged.Zip2(names[:l-1], typs[:l-1]) {
			if !first {
				_, err = fmt.Fprint(w, ", ")
				acc.Merge(err)
			}
			var typeCode string
			typeCode, _, _, err = codegen.GenerateGoCode(typ, encodingaspects.EmptyAspectSet)
			acc.Merge(err)
			_, err = fmt.Fprintf(w, "%s %s",
				name.Convert(naming.LowerCamelCase),
				typeCode,
			)
			acc.Merge(err)
			first = false
		}
	}
	if !first {
		_, err = fmt.Fprint(w, ", ")
		acc.Merge(err)
	}
	if typs[l-1].IsScalar() {
		var typeCode string
		typeCode, _, _, err = codegen.GenerateGoCode(typs[l-1], encodingaspects.EmptyAspectSet)
		acc.Merge(err)
		_, err = fmt.Fprintf(w, "%s %s",
			names[l-1].Convert(naming.LowerCamelCase),
			typeCode,
		)
	} else {
		var typeCode string
		typeCode, _, _, err = codegen.GenerateGoCode(canonicaltypes.DemoteToScalarPrim(typs[l-1]), encodingaspects.EmptyAspectSet)
		acc.Merge(err)
		_, err = fmt.Fprintf(w, "%s iter.Seq[%s]",
			names[l-1].Convert(naming.LowerCamelCase),
			typeCode,
		)
	}
	acc.Merge(err)
}

func generateArgumentsDeclEvaluated(first bool, w io.Writer, spec ir.EvaluatedArgumentSpec, cfg Config, acc *compiletime.ErrAccumulator) (firstOut bool) {
	var err error
	for i, name := range spec.Names {
		typ := spec.AcceptedTypes[i]
		if !first {
			_, err = fmt.Fprint(w, ", ")
			acc.Merge(err)
		}
		if ann := annotationAt(spec.Annotations, i); ann != ir.ArgAnnotationNone {
			if adapter, ok := lookupAdapter(cfg, ann, acc); ok {
				if adapter.GoType == "" {
					acc.Merge(eb.Build().Str("annotation", string(ann)).Errorf("ArgAdapter has empty GoType"))
				} else {
					_, err = fmt.Fprintf(w, "%s %s",
						name.Convert(naming.LowerCamelCase),
						adapter.GoType,
					)
					acc.Merge(err)
				}
			}
		} else {
			_, err = fmt.Fprintf(w, "%s typed.RetainedFffiHolderTyped[%s]",
				name.Convert(naming.LowerCamelCase),
				composeTypeName(typ),
			)
			acc.Merge(err)
		}
		first = false
	}
	firstOut = first
	return
}

func generateArgumentsHandlingPlain(w io.Writer, spec ir.PlainArgumentSpec, cfg Config, acc *compiletime.ErrAccumulator) {
	var err error
	for i, name := range spec.Names {
		typ := spec.Types[i]
		argVar := name.Convert(naming.LowerCamelCase).String()
		if ann := annotationAt(spec.Annotations, i); ann != ir.ArgAnnotationNone {
			if adapter, ok := lookupAdapter(cfg, ann, acc); ok {
				if adapter.PutPlain == nil {
					acc.Merge(eb.Build().Str("annotation", string(ann)).Errorf("ArgAdapter has nil PutPlain"))
				} else {
					_, err = fmt.Fprintf(w, "\t%s\n", adapter.PutPlain("r", argVar))
					acc.Merge(err)
				}
			}
			continue
		}
		var typeCode string
		if typ.IsScalar() {
			typeCode, _, _, err = codegen.GenerateGoCode(typ, encodingaspects.EmptyAspectSet)
			acc.Merge(err)
			typeCode = naming.MustBeValidStylableName(typeCode).Convert(naming.UpperCamelCase).String()
			_, err = fmt.Fprintf(w, "\tr.Write%s(%s)\n", typeCode, argVar)
			acc.Merge(err)
		} else {
			scalar := canonicaltypes.DemoteToScalarPrim(typ)
			typeCode, _, _, err = codegen.GenerateGoCode(scalar, encodingaspects.EmptyAspectSet)
			acc.Merge(err)
			typeCode = naming.MustBeValidStylableName(typeCode).Convert(naming.UpperCamelCase).String()
			_, err = fmt.Fprintf(w, "\truntime.Put%sSliceArg(r, %s)\n", typeCode, argVar)
			acc.Merge(err)
		}
	}
}

func generateFetcherReturnHandlingPlain(w io.Writer, it iter.Seq2[naming.StylableName, canonicaltypes.PrimitiveAstNodeI], acc *compiletime.ErrAccumulator) {
	names := make([]naming.StylableName, 0, 4)
	typs := make([]canonicaltypes.PrimitiveAstNodeI, 0, 4)
	for name, typ := range it {
		names = append(names, name)
		typs = append(typs, typ)
	}
	l := len(names)
	if l == 0 {
		return
	}
	if l > 1 {
		for name, typ := range ragged.Zip2(names[:l-1], typs[:l-1]) {
			typS := naming.MustBeValidStylableName(typ.String()).Convert(naming.UpperCamelCase).String()
			_, err := fmt.Fprintf(w, "\t%s = inst.read%s()\n",
				name.Convert(naming.LowerCamelCase),
				typS,
			)
			acc.Merge(err)
		}
	}
	if typs[l-1].IsScalar() {
		typS := naming.MustBeValidStylableName(typs[l-1].String()).Convert(naming.UpperCamelCase).String()
		_, err := fmt.Fprintf(w, "\t%s = inst.read%s()\n",
			names[l-1].Convert(naming.LowerCamelCase),
			typS,
		)
		acc.Merge(err)
	} else {
		typS := naming.MustBeValidStylableName(canonicaltypes.DemoteToScalarPrim(typs[l-1]).String()).Convert(naming.UpperCamelCase).String()
		_, err := fmt.Fprintf(w, "\t%s = inst.iterate%sh()\n",
			names[l-1].Convert(naming.LowerCamelCase),
			typS,
		)
		acc.Merge(err)
	}
}

func generateArgumentsHandlingEvaluated(w io.Writer, spec ir.EvaluatedArgumentSpec, cfg Config, acc *compiletime.ErrAccumulator) {
	var err error
	for i, name := range spec.Names {
		argVar := name.Convert(naming.LowerCamelCase).String()
		if ann := annotationAt(spec.Annotations, i); ann != ir.ArgAnnotationNone {
			if adapter, ok := lookupAdapter(cfg, ann, acc); ok {
				if adapter.PutEval == nil {
					acc.Merge(eb.Build().Str("annotation", string(ann)).Errorf("ArgAdapter has nil PutEval"))
				} else {
					_, err = fmt.Fprintf(w, "\t%s\n", adapter.PutEval("r", argVar))
					acc.Merge(err)
				}
			}
			continue
		}
		_, err = fmt.Fprintf(w, "\tr.SpliceRetained(%s.Untype())\n", argVar)
		acc.Merge(err)
	}
}

type importSet map[string]struct{}

func (s importSet) add(paths ...string) {
	for _, p := range paths {
		if p != "" {
			s[p] = struct{}{}
		}
	}
}

func writeImportBlock(w io.Writer, imports importSet, acc *compiletime.ErrAccumulator) {
	if w == nil || len(imports) == 0 {
		return
	}
	paths := make([]string, 0, len(imports))
	for p := range imports {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	_, err := fmt.Fprint(w, "\nimport (\n")
	acc.Merge(err)
	for _, p := range paths {
		_, err = fmt.Fprintf(w, "\t%q\n", p)
		acc.Merge(err)
	}
	_, err = fmt.Fprint(w, ")\n")
	acc.Merge(err)
}

func collectPlainSpecImports(spec ir.PlainArgumentSpec, cfg Config, dst importSet) {
	for i, typ := range spec.Types {
		if ann := annotationAt(spec.Annotations, i); ann != ir.ArgAnnotationNone {
			if adapter, ok := cfg.ArgAdapters[ann]; ok {
				dst.add(adapter.Imports...)
			}
			continue
		}
		if typ != nil && !typ.IsScalar() {
			dst.add("github.com/stergiotis/boxer/public/thestack/fffi2/runtime")
		}
	}
}

func collectEvalSpecImports(spec ir.EvaluatedArgumentSpec, cfg Config, dst importSet) (usesTyped bool) {
	for i := range spec.Names {
		if ann := annotationAt(spec.Annotations, i); ann != ir.ArgAnnotationNone {
			if adapter, ok := cfg.ArgAdapters[ann]; ok {
				dst.add(adapter.Imports...)
			}
			continue
		}
		usesTyped = true
	}
	return
}

func generateImports(wh WriterHolder, tls []ir.NodeI, cfg Config, acc *compiletime.ErrAccumulator) {
	const (
		pkgTyped      = "github.com/stergiotis/boxer/public/thestack/fffi2/typed"
		pkgRuntime    = "github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
		pkgFunctional = "github.com/stergiotis/boxer/public/functional"
	)
	factoryImports := importSet{}
	methodImports := importSet{}
	typeImports := importSet{}
	fetcherImports := importSet{}

	for _, tl := range tls {
		switch tlt := tl.(type) {
		case *ir.BuilderFactoryNode:
			factoryImports.add(pkgTyped)
			typeImports.add(pkgTyped)
			if tlt.IdentityArguments.HasId && tlt.IdentityArguments.IsReference {
				factoryImports.add(cfg.IdentityRefImport)
			}
			collectPlainSpecImports(tlt.Arguments.PlainArguments, cfg, factoryImports)
			collectEvalSpecImports(tlt.Arguments.EvaluatedArguments, cfg, factoryImports)
			if len(tlt.DeferredBlockMaps) > 0 {
				factoryImports.add("encoding/binary", pkgRuntime)
				typeImports.add(pkgRuntime)
			}
			if tlt.Settings.Retained && len(tlt.DeferredBlockMaps) == 0 {
				methodImports.add(pkgTyped)
			}
			if tlt.Settings.BlockIterator {
				methodImports.add(pkgFunctional, "iter")
			}
			for _, m := range tlt.BuilderMethods {
				collectPlainSpecImports(m.Spec.PlainArguments, cfg, methodImports)
				if collectEvalSpecImports(m.Spec.EvaluatedArguments, cfg, methodImports) {
					methodImports.add(pkgTyped)
				}
			}
		case *ir.ProceduralNode:
			factoryImports.add(pkgTyped)
			if tlt.IdentityArguments.HasId && tlt.IdentityArguments.IsReference {
				factoryImports.add(cfg.IdentityRefImport)
			}
			collectPlainSpecImports(tlt.Arguments.PlainArguments, cfg, factoryImports)
			collectEvalSpecImports(tlt.Arguments.EvaluatedArguments, cfg, factoryImports)
		case *ir.FetcherNode:
			n := len(tlt.ReturnTypes.Types)
			if n > 0 && !tlt.ReturnTypes.Types[n-1].IsScalar() {
				fetcherImports.add("iter")
			}
		}
	}

	writeImportBlock(wh.FactoryWriter, factoryImports, acc)
	writeImportBlock(wh.MethodWriter, methodImports, acc)
	writeImportBlock(wh.TypeWriter, typeImports, acc)
	writeImportBlock(wh.FetcherWriter, fetcherImports, acc)
}

func generateRootFunc(w io.Writer, name naming.StylableName, identitySpec ir.IdentityArgumentSpec, arguments ir.ArgumentSpec, cfg Config, acc *compiletime.ErrAccumulator) {
	_, err := fmt.Fprintf(w, `func %s(`, name.Convert(naming.UpperCamelCase))
	acc.Merge(err)
	first := true
	if identitySpec.HasId {
		first = false
		if identitySpec.IsReference {
			_, err = fmt.Fprintf(w, "h %s", cfg.IdentityRefType)
		} else {
			_, err = fmt.Fprintf(w, "i %s", cfg.IdentityCreatorType)
		}
		acc.Merge(err)
	}
	first = generateArgumentsDeclEvaluated(first, w, arguments.EvaluatedArguments, cfg, acc)
	generateArgumentsDeclPlain(first, w, arguments.PlainArguments, cfg, acc)
}

func generateIdentityHandling(w io.Writer, identitySpec ir.IdentityArgumentSpec, acc *compiletime.ErrAccumulator, variant string) {
	var err error
	if identitySpec.HasId {
		if identitySpec.IsReference {
			_, err = fmt.Fprintf(w, "\tr.WriteWidgetId(h.Resolve())\n")
		} else {
			_, err = fmt.Fprintf(w, `	v := i.Derive%s()
	r.WriteWidgetId(checkId(v))
`, variant)
		}
		acc.Merge(err)
	}
}

func generateTypeCode(w io.Writer, tls []ir.NodeI, cfg Config, acc *compiletime.ErrAccumulator) {
	concreteTypes := containers.NewBinarySearchGrowingKVOrdered[string, []string](128)
	abstractTypes := containers.NewHashSet[string](128)
	addT := func(t ir.TypeI) {
		s := composeTypeName(t)
		if t.IsAbstract() {
			abstractTypes.Add(s)
		} else {
			if !concreteTypes.Has(s) {
				var l []string
				for a := range t.ImplementedAbstractTypes() {
					sa := composeAbstractTypeName(a)
					abstractTypes.Add(sa)
					l = append(l, sa)
				}
				concreteTypes.UpsertSingle(s, l)
			}
		}
	}
	for _, tl := range tls {
		switch tlt := tl.(type) {
		case *ir.BuilderFactoryNode:
			for _, t := range tlt.Arguments.EvaluatedArguments.AcceptedTypes {
				addT(t)
			}
			for _, m := range tlt.BuilderMethods {
				for _, t := range m.Spec.EvaluatedArguments.AcceptedTypes {
					addT(t)
				}
			}
			if tlt.ReturnType != nil {
				addT(tlt.ReturnType)
			}
			generateTypeCodeFactory(w, tlt, cfg, acc)
		case *ir.ProceduralNode:
			for _, t := range tlt.Arguments.EvaluatedArguments.AcceptedTypes {
				addT(t)
			}
		}
	}
	for concrete, abstracts := range concreteTypes.IteratePairs() {
		_, err := fmt.Fprintf(w, "type %s struct {}\n\n", concrete)
		acc.Merge(err)
		for _, a := range abstracts {
			_, err = fmt.Fprintf(w, `func (inst %s) DummyInterfaceImplementationMethod%s() {}
var _ %s = %s{}

`, concrete, a,
				a, concrete)
			acc.Merge(err)
		}
	}
	{
		sl := abstractTypes.Slice()
		slices.Sort(sl)
		for _, a := range sl {
			_, err := fmt.Fprintf(w, `type %s interface {
	DummyInterfaceImplementationMethod%s()
}

`, a, a)
			acc.Merge(err)
		}
	}
}

func generateTypeCodeFactory(w io.Writer, factory *ir.BuilderFactoryNode, cfg Config, acc *compiletime.ErrAccumulator) {
	acc.Prefix = fmt.Sprintf("%s", factory.Name)
	b := factory.Name.Convert(naming.UpperCamelCase).String()
	_, err := fmt.Fprintf(w, `type %sFluid struct {
	r *typed.RetainedFffiBuilder
`, b)
	acc.Merge(err)
	if factory.IdentityArguments.HasId {
		_, err = fmt.Fprintf(w, "\tid uint64\n\tidGen %s\n", cfg.IdentityCreatorType)
		acc.Merge(err)
	}
	for _, dbm := range factory.DeferredBlockMaps {
		dbmName := naming.MustBeValidStylableName(dbm.Name).Convert(naming.UpperCamelCase)
		_, err = fmt.Fprintf(w, "\tdeferred%s *runtime.DeferredBlockScope\n", dbmName)
		acc.Merge(err)
	}
	_, err = fmt.Fprint(w, "}\n")
	acc.Merge(err)
	if len(factory.BuilderMethods) > 0 {
		_, err = fmt.Fprintf(w, "type %sMethodIdE uint32\n", b)
		acc.Merge(err)
	}
	_, err = fmt.Fprint(w, "\n")
	acc.Merge(err)
}

func generateProceduralCode(w io.Writer, procedure *ir.ProceduralNode, cfg Config, acc *compiletime.ErrAccumulator) {
	acc.Prefix = fmt.Sprintf("proc %s", procedure.Name)
	generateRootFunc(w, procedure.Name, procedure.IdentityArguments, procedure.Arguments, cfg, acc)
	_, err := fmt.Fprint(w, `) {
`)
	acc.Merge(err)

	_, err = fmt.Fprintf(w, `	r := typed.NewRetainedFffiBuilder()
	r.WriteUint32(uint32(FuncProcId%s))
`, procedure.Name.Convert(naming.UpperCamelCase))
	acc.Merge(err)

	generateIdentityHandling(w, procedure.IdentityArguments, acc, "")
	generateArgumentsHandlingPlain(w, procedure.Arguments.PlainArguments, cfg, acc)
	generateArgumentsHandlingEvaluated(w, procedure.Arguments.EvaluatedArguments, cfg, acc)

	_, err = fmt.Fprint(w, `
	r.SendIntermediate()
}

`)
	acc.Merge(err)
}

// generateFetcherCode emits three functions per fetcher: `<Name>`, the round
// trip (write the opcode, read the reply), and its two halves `Issue<Name>`
// (the opcode only) and `Collect<Name>` (the reply only). A caller that needs
// several fetches issues them all and then collects in the same order, so a
// batch costs one flush and one wait instead of one per fetch; the replies
// arrive in issue order because the peer answers messages in the order it reads
// them.
func generateFetcherCode(w io.Writer, fetcher *ir.FetcherNode, acc *compiletime.ErrAccumulator) {
	acc.Prefix = fmt.Sprintf("fetcher %s", fetcher.Name)
	name := fetcher.Name.Convert(naming.UpperCamelCase)
	var err error
	writeReturnDecl := func() {
		_, err = fmt.Fprint(w, `() (`)
		acc.Merge(err)
		generateArgumentsDeclPlainLastIterator(w, fetcher.ReturnTypes.Iterate(), acc)
		_, err = fmt.Fprint(w, `) {
`)
		acc.Merge(err)
	}
	writeInvoke := func() {
		_, err = fmt.Fprintf(w, `	inst.invoke(FuncProcId%s)
`, name)
		acc.Merge(err)
	}
	writeReturn := func() {
		_, err = fmt.Fprint(w, `	return
}
`)
		acc.Merge(err)
	}

	_, err = fmt.Fprintf(w, `func (inst *Fetcher) %s`, name)
	acc.Merge(err)
	writeReturnDecl()
	writeInvoke()
	generateFetcherReturnHandlingPlain(w, fetcher.ReturnTypes.Iterate(), acc)
	writeReturn()

	_, err = fmt.Fprintf(w, `func (inst *Fetcher) Issue%s() {
`, name)
	acc.Merge(err)
	writeInvoke()
	_, err = fmt.Fprint(w, `}
`)
	acc.Merge(err)

	_, err = fmt.Fprintf(w, `func (inst *Fetcher) Collect%s`, name)
	acc.Merge(err)
	writeReturnDecl()
	generateFetcherReturnHandlingPlain(w, fetcher.ReturnTypes.Iterate(), acc)
	writeReturn()
}

func generateFactoryCode(w io.Writer, factory *ir.BuilderFactoryNode, cfg Config, acc *compiletime.ErrAccumulator) {
	acc.Prefix = fmt.Sprintf("builder factory %s", factory.Name)
	generateRootFunc(w, factory.Name, factory.IdentityArguments, factory.Arguments, cfg, acc)
	_, err := fmt.Fprintf(w, `) (inst %sFluid) {
`, factory.Name.Convert(naming.UpperCamelCase))
	acc.Merge(err)

	_, err = fmt.Fprintf(w, `	r := typed.NewRetainedFffiBuilder()
	r.WriteOpCode(uint32(FuncProcId%s))
`, factory.Name.Convert(naming.UpperCamelCase))
	acc.Merge(err)
	// A block iterator's id is derived here but pushed only when KeepIter's
	// body runs, and popped when it ends. Pushing here instead leaked the id
	// onto the stack for the rest of the frame whenever the builder was
	// finished with Send or Keep, or dropped, rather than ranged.
	generateIdentityHandling(w, factory.IdentityArguments, acc, "")
	generateArgumentsHandlingPlain(w, factory.Arguments.PlainArguments, cfg, acc)
	generateArgumentsHandlingEvaluated(w, factory.Arguments.EvaluatedArguments, cfg, acc)

	_, err = fmt.Fprintf(w, `
	inst = %sFluid{
		r: r,
	}

`, factory.Name.Convert(naming.UpperCamelCase))
	acc.Merge(err)
	if factory.IdentityArguments.HasId {
		_, err = fmt.Fprint(w, `
	inst.id = v
	inst.idGen = i
`)
		acc.Merge(err)
	}
	for _, dbm := range factory.DeferredBlockMaps {
		dbmName := naming.MustBeValidStylableName(dbm.Name).Convert(naming.UpperCamelCase)
		// Hint the dataBuf initial capacity with the per-kind atomic registered
		// at the runtime layer. The hint is folded back via ReleaseWithHint in
		// the generated Send(). RegisterScopeHint is idempotent — repeated
		// calls with the same kind name return the same *atomic.Uint64.
		_, err = fmt.Fprintf(w,
			"\tinst.deferred%s = runtime.NewDeferredBlockScopeHinted(typed.GetCurrentFffiCapture, binary.LittleEndian, runtime.RegisterScopeHint(%q))\n",
			dbmName, dbmName)
		acc.Merge(err)
	}
	_, err = fmt.Fprint(w, `
	return
}

`)
	acc.Merge(err)
}

func generateMethodCodeBuildMethods(w io.Writer, factory *ir.BuilderFactoryNode, cfg Config, acc *compiletime.ErrAccumulator) {
	b := factory.Name.Convert(naming.UpperCamelCase).String()
	var buildMethodInvoke string
	if len(factory.BuilderMethods) > 0 {
		buildMethodInvoke = fmt.Sprintf("r.WriteOpCode(uint32(%sMethodIdBuild))", b)
	}
	if factory.Settings.Immediate {
		if len(factory.DeferredBlockMaps) > 0 {
			// Send() must splice deferred block maps before sending. Each
			// scope's buffer high-water is folded back into the per-kind hint
			// via ReleaseWithHint AFTER Splice has copied the captured bytes
			// out of the scope.
			var spliceCalls strings.Builder
			var releaseCalls strings.Builder
			for _, dbm := range factory.DeferredBlockMaps {
				dbmName := naming.MustBeValidStylableName(dbm.Name).Convert(naming.UpperCamelCase)
				spliceCalls.WriteString(fmt.Sprintf("\tr.SpliceDeferredBlockMap(inst.deferred%s)\n", dbmName))
				releaseCalls.WriteString(fmt.Sprintf("\tinst.deferred%s.ReleaseWithHint()\n", dbmName))
			}
			_, err := fmt.Fprintf(w, `func (inst %sFluid) Send() {
	r := inst.r
	%s
%s%s	r.SendIntermediate()
}
`, b, buildMethodInvoke, spliceCalls.String(), releaseCalls.String())
			acc.Merge(err)
		} else {
			_, err := fmt.Fprintf(w, `func (inst %sFluid) Send() {
	r := inst.r
	%s
	r.SendIntermediate()
}
`, b, buildMethodInvoke)
			acc.Merge(err)
		}
	}
	if factory.Settings.Retained && len(factory.DeferredBlockMaps) == 0 {
		// Keep() is not generated for nodes with DeferredBlockMaps because
		// deferred blocks are per-frame and cannot be captured in a retained holder.
		t := composeTypeName(factory.ReturnType)
		_, err := fmt.Fprintf(w, `func (inst %sFluid) Keep() typed.RetainedFffiHolderTyped[%s] {
	r := inst.r
	%s
	return typed.NewRetainedFffiHolderTyped[%s](r.BuildRetained())
}
`, b,
			t,
			buildMethodInvoke,
			t)
		acc.Merge(err)
	}
	if factory.Settings.BlockIterator {
		var idHandlingDefer string
		if factory.IdentityArguments.HasId {
			idHandlingDefer = `inst.idGen.PushIdToStack(inst.id)
		defer func() { inst.idGen.PopIdFromStackChecked(inst.id) }()
`
		}
		if buildMethodInvoke != "" {
			buildMethodInvoke = "inst." + buildMethodInvoke
		}
		_, err := fmt.Fprintf(w, `func (inst %sFluid) KeepIter() iter.Seq[functional.NilIteratorValueType] {
	%s
	r := inst.r
	consumed := false
	return func(yield func(functional.NilIteratorValueType) bool) {
		if consumed {
			panic("fffi2: KeepIter iterator ranged more than once")
		}
		consumed = true
		%s
		r.SendIntermediate()
		defer func() {
			%s()
		}()
		yield(functional.NilIteratorValue)
	}
}
`, b,
			buildMethodInvoke,
			idHandlingDefer,
			cfg.BlockEndFunc,
		)
		acc.Merge(err)
	}
}

func generateMethodCode(w io.Writer, factory *ir.BuilderFactoryNode, cfg Config, acc *compiletime.ErrAccumulator) {
	b := factory.Name.Convert(naming.UpperCamelCase).String()
	for _, method := range factory.BuilderMethods {
		acc.Prefix = fmt.Sprintf("%s.%s", factory.Name, method.Spec.Name)
		// Unexported methods emit a lower-camel Go name (callable only from
		// inside the bindings package); the opcode enum stays UpperCamel so the
		// wire format and the client dispatch are unchanged.
		goMethodName := method.Spec.Name.Convert(naming.UpperCamelCase)
		if method.Spec.UnexportedGoName {
			goMethodName = method.Spec.Name.Convert(naming.LowerCamelCase)
		}
		_, err := fmt.Fprintf(w, `func (inst %sFluid) %s(`,
			b,
			goMethodName,
		)
		acc.Merge(err)
		first := generateArgumentsDeclPlain(true, w, method.Spec.PlainArguments, cfg, acc)
		generateArgumentsDeclEvaluated(first, w, method.Spec.EvaluatedArguments, cfg, acc)
		_, err = fmt.Fprintf(w, `) %sFluid {
	r := inst.r
	r.WriteOpCode(uint32(%sMethodId%s))
`, factory.Name.Convert(naming.UpperCamelCase),
			b,
			method.Spec.Name.Convert(naming.UpperCamelCase),
		)
		acc.Merge(err)

		generateArgumentsHandlingPlain(w, method.Spec.PlainArguments, cfg, acc)
		generateArgumentsHandlingEvaluated(w, method.Spec.EvaluatedArguments, cfg, acc)

		_, err = fmt.Fprintf(w, `
	return inst
}

`)
		acc.Merge(err)
	}
	generateMethodCodeBuildMethods(w, factory, cfg, acc)
	generateDeferredBlockMethods(w, factory, acc)
}

func generateDeferredBlockMethods(w io.Writer, factory *ir.BuilderFactoryNode, acc *compiletime.ErrAccumulator) {
	if len(factory.DeferredBlockMaps) == 0 {
		return
	}
	b := factory.Name.Convert(naming.UpperCamelCase).String()
	for _, dbm := range factory.DeferredBlockMaps {
		dbmName := naming.MustBeValidStylableName(dbm.Name).Convert(naming.UpperCamelCase).String()

		_, err := fmt.Fprintf(w, "func (inst %sFluid) Begin%s(", b, dbmName)
		acc.Merge(err)
		for i, kt := range dbm.KeyTypes {
			if i > 0 {
				_, err = fmt.Fprint(w, ", ")
				acc.Merge(err)
			}
			var typeCode string
			typeCode, _, _, err = codegen.GenerateGoCode(kt, encodingaspects.EmptyAspectSet)
			acc.Merge(err)
			_, err = fmt.Fprintf(w, "key%d %s", i, typeCode)
			acc.Merge(err)
		}
		_, err = fmt.Fprintf(w, ") %sFluid {\n", b)
		acc.Merge(err)

		_, err = fmt.Fprintf(w, "\tinst.deferred%s.Begin(", dbmName)
		acc.Merge(err)
		for i := range dbm.KeyTypes {
			if i > 0 {
				_, err = fmt.Fprint(w, ", ")
				acc.Merge(err)
			}
			_, err = fmt.Fprintf(w, "key%d", i)
			acc.Merge(err)
		}
		_, err = fmt.Fprint(w, ")\n\treturn inst\n}\n\n")
		acc.Merge(err)

		_, err = fmt.Fprintf(w, `func (inst %sFluid) End%s() %sFluid {
	inst.deferred%s.End()
	return inst
}

`, b, dbmName, b, dbmName)
		acc.Merge(err)
	}
}

func generateMethodEnum(w io.Writer, factory *ir.BuilderFactoryNode, acc *compiletime.ErrAccumulator) {
	if len(factory.BuilderMethods) == 0 {
		return
	}
	b := factory.Name.Convert(naming.UpperCamelCase).String()
	_, err := fmt.Fprintf(w, `const (
	%sMethodIdBuild %sMethodIdE = 0

`, b, b)
	acc.Merge(err)

	for idx, method := range factory.BuilderMethods {
		_, err = fmt.Fprintf(w, "\t%sMethodId%s %sMethodIdE = %d\n",
			b,
			method.Spec.Name.Convert(naming.UpperCamelCase),
			b,
			idx+1,
		)
		acc.Merge(err)
	}
	_, err = fmt.Fprint(w, ")\n\n")
	acc.Merge(err)
}

func generateFuncProcIdEnum(w io.Writer, tls []ir.NodeI, cfg Config, acc *compiletime.ErrAccumulator) {
	_, err := fmt.Fprint(w, `type FuncProcIdE uint32
const (
`)
	acc.Merge(err)
	for idx, tl := range tls {
		b := tl.GetName().Convert(naming.UpperCamelCase).String()
		_, err = fmt.Fprintf(w, `	FuncProcId%s FuncProcIdE = %s + %d
`, b, cfg.FuncProcIdOffsetExpr, idx)
		acc.Merge(err)
	}
	_, err = fmt.Fprintf(w, `
)

// IdlFingerprint is the IDL these bindings were generated from, as
// ir.Fingerprint digests it; generated clients carry the same value.
const IdlFingerprint uint64 = 0x%016x
`, ir.Fingerprint(tls))
	acc.Merge(err)
}

// GenerateCode validates tls and emits Go server bindings into wh according to cfg.
func GenerateCode(wh WriterHolder, tls []ir.NodeI, cfg Config) (err error) {
	cfg = cfg.withDefaults()
	if err = ir.Validate(tls, cfg.ValidateOptions...); err != nil {
		return eb.Build().Errorf("invalid IR: %w", err)
	}

	acc := compiletime.NewErrAccumulator("")
	generateImports(wh, tls, cfg, acc)
	generateTypeCode(wh.TypeWriter, tls, cfg, acc)
	generateFuncProcIdEnum(wh.EnumWriter, tls, cfg, acc)
	if err = acc.Err(); err != nil {
		return eb.Build().Errorf("unable to create go code: %w", err)
	}

	for _, tl := range tls {
		acc.Reset()

		switch tlt := tl.(type) {
		case *ir.BuilderFactoryNode:
			generateFactoryCode(wh.FactoryWriter, tlt, cfg, acc)
			generateMethodCode(wh.MethodWriter, tlt, cfg, acc)
			generateMethodEnum(wh.EnumWriter, tlt, acc)
		case *ir.ProceduralNode:
			generateProceduralCode(wh.FactoryWriter, tlt, cfg, acc)
		case *ir.FetcherNode:
			generateFetcherCode(wh.FetcherWriter, tlt, acc)
		default:
			return eb.Build().Type("type", tl).Errorf("unhandled top level type")
		}

		if err = acc.Err(); err != nil {
			return eb.Build().Stringer("name", tl.GetName()).Errorf("unable to create go code for top level node: %w", err)
		}
	}
	return nil
}
