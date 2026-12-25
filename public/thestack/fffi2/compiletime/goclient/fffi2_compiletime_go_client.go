package goclient

import (
	"bytes"
	"fmt"
	"io"
	"iter"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/codegen"
	"github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

// WriterHolder collects the output streams for generated Go client code.
type WriterHolder struct {
	DispatchWriter io.Writer
	EnumWriter     io.Writer
}

// GoCodeGenExprs holds variable names and snippets used in generated Go
// interpreter dispatch code.
type GoCodeGenExprs struct {
	Id                         string
	Instance                   string
	FuncProcIdOuter            string
	FuncProcIdInner            string
	MethodProcId               string
	InterpreterDepth           string
	EndConsumeFrameIfNecessary string
	HostEffectsSuppressed      string
	InvokeInterpreterInner     string
}

// DefaultGoCodeGenExprs provides the standard Go interpreter variable names
// and expressions.
var DefaultGoCodeGenExprs = GoCodeGenExprs{
	Id:                         "id",
	Instance:                   "w",
	FuncProcIdOuter:            "f",
	FuncProcIdInner:            "f2",
	MethodProcId:               "m",
	InterpreterDepth:           "d",
	EndConsumeFrameIfNecessary: "if d == 0 {\ninst.endConsumeMessage()\n}\n",
	HostEffectsSuppressed:      "inst.captureReplay",
	InvokeInterpreterInner:     "inst.dispatch(u, f2, d+1)\n",
}

func (inst GoCodeGenExprs) withDefaults() GoCodeGenExprs {
	d := DefaultGoCodeGenExprs
	if inst.Id == "" {
		inst.Id = d.Id
	}
	if inst.Instance == "" {
		inst.Instance = d.Instance
	}
	if inst.FuncProcIdOuter == "" {
		inst.FuncProcIdOuter = d.FuncProcIdOuter
	}
	if inst.FuncProcIdInner == "" {
		inst.FuncProcIdInner = d.FuncProcIdInner
	}
	if inst.MethodProcId == "" {
		inst.MethodProcId = d.MethodProcId
	}
	if inst.InterpreterDepth == "" {
		inst.InterpreterDepth = d.InterpreterDepth
	}
	if inst.EndConsumeFrameIfNecessary == "" {
		inst.EndConsumeFrameIfNecessary = d.EndConsumeFrameIfNecessary
	}
	if inst.HostEffectsSuppressed == "" {
		inst.HostEffectsSuppressed = d.HostEffectsSuppressed
	}
	if inst.InvokeInterpreterInner == "" {
		inst.InvokeInterpreterInner = d.InvokeInterpreterInner
	}
	return inst
}

// Config configures Go client interpreter code generation.
type Config struct {
	// FuncProcIdOffsetExpr is the Go constant expression added to FuncProcId
	// values. When empty, `const FuncProcIdOffset FuncProcIdE = 0` is emitted
	// and used as the offset.
	FuncProcIdOffsetExpr string
	// TransferRegisters maps lower_snake_case IR type names to Go expressions
	// that consume an evaluated value from its transfer register.
	TransferRegisters map[string]string
	// CodeGenExprs overrides default interpreter expressions; zero fields
	// inherit DefaultGoCodeGenExprs.
	CodeGenExprs GoCodeGenExprs
	// ReservedFuncProcIds lists UpperCamelCase node names skipped from
	// FuncProcId enum emission.
	ReservedFuncProcIds []string
	// ValidateOptions are passed to ir.Validate before generating code.
	ValidateOptions []ir.ValidateOption
}

func (inst Config) withDefaults() Config {
	inst.CodeGenExprs = inst.CodeGenExprs.withDefaults()
	return inst
}

// canonicalTypeToReadExpr maps a canonical primitive (scalar or homogeneous
// slice) to a Go expression that reads it from `u` (`runtime.UnmarshallReaderI`).
func canonicalTypeToReadExpr(typ canonicaltypes.PrimitiveAstNodeI) (expr string, err error) {
	if typ.IsScalar() {
		var typeCode string
		typeCode, _, _, err = codegen.GenerateGoCode(typ, encodingaspects.EmptyAspectSet)
		if err != nil {
			return
		}
		if typeCode == "[]byte" {
			return "u.ReadBytes()", nil
		}
		camel := naming.MustBeValidStylableName(typeCode).Convert(naming.UpperCamelCase).String()
		return "u.Read" + camel + "()", nil
	}
	scalar := canonicaltypes.DemoteToScalarPrim(typ)
	var typeCode string
	typeCode, _, _, err = codegen.GenerateGoCode(scalar, encodingaspects.EmptyAspectSet)
	if err != nil {
		return
	}
	camel := naming.MustBeValidStylableName(typeCode).Convert(naming.UpperCamelCase).String()
	return fmt.Sprintf("runtime.Get%sSliceRetr[runtime.UnmarshallReaderI, %s](u)", camel, typeCode), nil
}

func resolveTransferRegister(t ir.TypeI, cfg Config) (consumeCode string, err error) {
	key := t.GetName().Convert(naming.LowerSnakeCase).String()
	consumeCode, ok := cfg.TransferRegisters[key]
	if !ok {
		err = eb.Build().Stringer("type", t.GetName()).Str("key", key).Bool("isAbstract", t.IsAbstract()).Errorf("unable to resolve transfer register for given type")
	}
	return
}

func generateArgumentsReadPlain(w io.Writer, it iter.Seq2[naming.StylableName, canonicaltypes.PrimitiveAstNodeI], acc *compiletime.ErrAccumulator) {
	for name, typ := range it {
		readExpr, err := canonicalTypeToReadExpr(typ)
		acc.Merge(err)
		if err != nil {
			continue
		}
		_, err = fmt.Fprintf(w, "%s := %s\n",
			name.Convert(naming.LowerCamelCase),
			readExpr,
		)
		acc.Merge(err)
	}
}

func generateArgumentsReadEvaluated(w io.Writer, it iter.Seq2[naming.StylableName, ir.TypeI], cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	for name, t := range it {
		transferExpr, err := resolveTransferRegister(t, cfg)
		acc.Merge(err)
		if err != nil {
			continue
		}
		_, err = fmt.Fprintf(w, "{\n\t%s := FuncProcIdE(u.ReadUint32())\n\t%s}\n%s := %s\n",
			exprs.FuncProcIdInner,
			exprs.InvokeInterpreterInner,
			name.Convert(naming.LowerCamelCase),
			transferExpr,
		)
		acc.Merge(err)
	}
}

func generateCaseClause(w io.Writer, element naming.StylableName, acc *compiletime.ErrAccumulator) {
	_, err := fmt.Fprintf(w, "case FuncProcId%s:\n",
		element.Convert(naming.UpperCamelCase))
	acc.Merge(err)
}

func generateMethodCaseClause(w io.Writer, factoryName string, element naming.StylableName, acc *compiletime.ErrAccumulator) {
	_, err := fmt.Fprintf(w, "case %sMethodId%s:\n",
		factoryName,
		element.Convert(naming.UpperCamelCase))
	acc.Merge(err)
}

func writeApplyCode(w io.Writer, code string, hostEffect bool, exprs GoCodeGenExprs, acc *compiletime.ErrAccumulator) {
	var err error
	if hostEffect {
		_, err = fmt.Fprintf(w, "if !%s {\n%s\n}\n", exprs.HostEffectsSuppressed, code)
	} else {
		_, err = fmt.Fprint(w, code)
	}
	acc.Merge(err)
}

func generateFactoryDispatch(w io.Writer, factory *ir.BuilderFactoryNode, cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	acc.Prefix = string(factory.Name)
	generateCaseClause(w, factory.Name, acc)
	var err error

	{ // arguments
		_, err = fmt.Fprint(w, "// arguments\n")
		acc.Merge(err)
		if factory.IdentityArguments.HasId {
			_, err = fmt.Fprintf(w, "%s := u.ReadUint64()\n", exprs.Id)
			acc.Merge(err)
		}

		generateArgumentsReadPlain(w, factory.Arguments.PlainArguments.Iterate(), acc)
		generateArgumentsReadEvaluated(w, factory.Arguments.EvaluatedArguments.Iterate(), cfg, acc)
	}

	{ // construct
		_, err = fmt.Fprint(w, "// construct\n")
		acc.Merge(err)
		c := factory.ConstructionCode.CodeServerGo
		code := bytes.NewBuffer(make([]byte, 0, 256))
		if c != nil && !c.UseDefaultCode() {
			codeS := c.GetVerbatimCode()
			if codeS != "" {
				_, err = fmt.Fprintf(code, "%s := %s\n", exprs.Instance, codeS)
				acc.Merge(err)
			}
		} else {
			_, err = fmt.Fprintf(code, "%s := inst.construct%s(%s",
				exprs.Instance,
				factory.Name.Convert(naming.UpperCamelCase),
				exprs.FuncProcIdOuter,
			)
			acc.Merge(err)
			if factory.IdentityArguments.HasId {
				_, err = fmt.Fprintf(code, ", %s", exprs.Id)
				acc.Merge(err)
			}
			for _, arg := range factory.Arguments.PlainArguments.Names {
				_, err = fmt.Fprintf(code, ", %s", arg.Convert(naming.LowerCamelCase))
				acc.Merge(err)
			}
			for _, arg := range factory.Arguments.EvaluatedArguments.Names {
				_, err = fmt.Fprintf(code, ", %s", arg.Convert(naming.LowerCamelCase))
				acc.Merge(err)
			}
			_, err = fmt.Fprint(code, ")\n")
			acc.Merge(err)
		}
		_, err = code.WriteTo(w)
		acc.Merge(err)
	}

	if len(factory.BuilderMethods) > 0 { // methods
		_, err = fmt.Fprint(w, "// methods\n")
		acc.Merge(err)
		b := factory.Name.Convert(naming.UpperCamelCase).String()
		_, err = fmt.Fprintf(w, `for {
%s := %sMethodIdE(u.ReadUint32())
switch %s {
`,
			exprs.MethodProcId,
			b,
			exprs.MethodProcId,
		)
		acc.Merge(err)

		_, err = fmt.Fprintf(w, "case %sMethodIdBuild:\ngoto done%s\n", b, b)
		acc.Merge(err)

		for _, mth := range factory.BuilderMethods {
			generateMethodCaseClause(w, b, mth.Spec.Name, acc)
			generateArgumentsReadPlain(w, mth.Spec.PlainArguments.Iterate(), acc)
			generateArgumentsReadEvaluated(w, mth.Spec.EvaluatedArguments.Iterate(), cfg, acc)
			c := mth.CodeHolder.CodeServerGo
			if c != nil && !c.UseDefaultCode() {
				_, err = fmt.Fprint(w, c.GetVerbatimCode())
				acc.Merge(err)
			} else {
				_, err = fmt.Fprintf(w, "%s = %s.%s(",
					exprs.Instance,
					exprs.Instance,
					mth.Spec.Name.Convert(naming.UpperCamelCase),
				)
				acc.Merge(err)
				first := true
				for _, pa := range mth.Spec.PlainArguments.Names {
					if !first {
						_, err = fmt.Fprint(w, ", ")
						acc.Merge(err)
					}
					_, err = fmt.Fprint(w, pa.Convert(naming.LowerCamelCase))
					acc.Merge(err)
					first = false
				}
				for _, ea := range mth.Spec.EvaluatedArguments.Names {
					if !first {
						_, err = fmt.Fprint(w, ", ")
						acc.Merge(err)
					}
					_, err = fmt.Fprint(w, ea.Convert(naming.LowerCamelCase))
					acc.Merge(err)
					first = false
				}
				_, err = fmt.Fprint(w, ")\n")
				acc.Merge(err)
			}
		}

		_, err = fmt.Fprintf(w, "}\n}\ndone%s:\n", b)
		acc.Merge(err)
	}

	hasDeferred := len(factory.DeferredBlockMaps) > 0
	if !hasDeferred {
		_, err = fmt.Fprint(w, exprs.EndConsumeFrameIfNecessary)
		acc.Merge(err)
	}

	{ // apply
		_, err = fmt.Fprint(w, "// apply\n")
		acc.Merge(err)
		c := factory.ApplyCode.CodeServerGo
		if c != nil && !c.UseDefaultCode() {
			if factory.Effect == ir.EffectHost && hasDeferred {
				acc.Merge(eb.Build().Stringer("factory", factory.Name).Errorf("a factory with deferred block maps cannot declare host effects"))
			}
			writeApplyCode(w, c.GetVerbatimCode(), factory.Effect == ir.EffectHost && !hasDeferred, exprs, acc)
		}
	}

	if hasDeferred {
		_, err = fmt.Fprint(w, exprs.EndConsumeFrameIfNecessary)
		acc.Merge(err)
	}

	_, err = fmt.Fprint(w, "\n")
	acc.Merge(err)
}

func generateProcedureDispatch(w io.Writer, procedural *ir.ProceduralNode, cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	acc.Prefix = string(procedural.Name)
	generateCaseClause(w, procedural.Name, acc)

	var err error
	{ // arguments
		_, err = fmt.Fprint(w, "// arguments\n")
		acc.Merge(err)
		if procedural.IdentityArguments.HasId {
			_, err = fmt.Fprintf(w, "%s := u.ReadUint64()\n", exprs.Id)
			acc.Merge(err)
		}

		generateArgumentsReadPlain(w, procedural.Arguments.PlainArguments.Iterate(), acc)
		generateArgumentsReadEvaluated(w, procedural.Arguments.EvaluatedArguments.Iterate(), cfg, acc)
	}

	_, err = fmt.Fprint(w, exprs.EndConsumeFrameIfNecessary)
	acc.Merge(err)

	{ // apply
		_, err = fmt.Fprint(w, "// apply\n")
		acc.Merge(err)
		c := procedural.ApplyCode.CodeServerGo
		if c != nil && !c.UseDefaultCode() {
			writeApplyCode(w, c.GetVerbatimCode(), procedural.Effect == ir.EffectHost, exprs, acc)
		}
	}

	_, err = fmt.Fprint(w, "\n")
	acc.Merge(err)
}

func generateFetcherDispatch(w io.Writer, fetcher *ir.FetcherNode, cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	acc.Prefix = string(fetcher.Name)
	generateCaseClause(w, fetcher.Name, acc)

	_, err := fmt.Fprint(w, exprs.EndConsumeFrameIfNecessary)
	acc.Merge(err)

	{ // apply
		_, err = fmt.Fprint(w, "// apply\n")
		acc.Merge(err)
		c := fetcher.ApplyCode.CodeServerGo
		if c != nil && !c.UseDefaultCode() {
			writeApplyCode(w, c.GetVerbatimCode(), true, exprs, acc)
		}
	}

	_, err = fmt.Fprint(w, "\n")
	acc.Merge(err)
}

func generateMethodEnum(w io.Writer, factory *ir.BuilderFactoryNode, acc *compiletime.ErrAccumulator) {
	if len(factory.BuilderMethods) == 0 {
		return
	}
	b := factory.Name.Convert(naming.UpperCamelCase).String()
	_, err := fmt.Fprintf(w, `type %sMethodIdE uint32
const (
	%sMethodIdBuild %sMethodIdE = 0

`, b, b, b)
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
	offsetExpr := cfg.FuncProcIdOffsetExpr
	if offsetExpr == "" {
		_, err := fmt.Fprint(w, `type FuncProcIdE uint32
const FuncProcIdOffset FuncProcIdE = 0
const (
`)
		acc.Merge(err)
		offsetExpr = "FuncProcIdOffset"
	} else {
		_, err := fmt.Fprint(w, `type FuncProcIdE uint32
const (
`)
		acc.Merge(err)
	}
	for idx, tl := range tls {
		b := tl.GetName().Convert(naming.UpperCamelCase).String()
		if slices.Contains(cfg.ReservedFuncProcIds, b) {
			continue
		}
		_, err := fmt.Fprintf(w, "\tFuncProcId%s FuncProcIdE = %s + %d\n",
			b, offsetExpr, idx)
		acc.Merge(err)
	}
	_, err := fmt.Fprintf(w, `)

// IdlFingerprint is the IDL these bindings were generated from, as
// ir.Fingerprint digests it.
const IdlFingerprint uint64 = 0x%016x

`, ir.Fingerprint(tls))
	acc.Merge(err)
}

// GenerateCode validates tls and emits Go client enum and dispatch code into
// wh according to cfg.
func GenerateCode(wh WriterHolder, tls []ir.NodeI, cfg Config) (err error) {
	cfg = cfg.withDefaults()
	if err = ir.Validate(tls, cfg.ValidateOptions...); err != nil {
		return eb.Build().Errorf("invalid IR: %w", err)
	}

	exprs := cfg.CodeGenExprs
	acc := compiletime.NewErrAccumulator("")
	generateFuncProcIdEnum(wh.EnumWriter, tls, cfg, acc)
	{
		_, err = fmt.Fprintf(wh.DispatchWriter, "switch %s {\n", exprs.FuncProcIdOuter)
		acc.Merge(err)
	}
	if err = acc.Err(); err != nil {
		return eb.Build().Errorf("unable to create go interpreter code: %w", err)
	}

	for _, tl := range tls {
		acc.Reset()

		switch tlt := tl.(type) {
		case *ir.BuilderFactoryNode:
			generateFactoryDispatch(wh.DispatchWriter, tlt, cfg, acc)
			generateMethodEnum(wh.EnumWriter, tlt, acc)
		case *ir.ProceduralNode:
			generateProcedureDispatch(wh.DispatchWriter, tlt, cfg, acc)
		case *ir.FetcherNode:
			generateFetcherDispatch(wh.DispatchWriter, tlt, cfg, acc)
		default:
			return eb.Build().Type("type", tl).Errorf("unhandled top level type")
		}

		if err = acc.Err(); err != nil {
			return eb.Build().Stringer("name", tl.GetName()).Errorf("unable to create go interpreter code for node: %w", err)
		}
	}

	acc.Reset()
	{
		_, err = fmt.Fprintf(wh.DispatchWriter, `default:
log.Printf("received unhandled procedure %%d", %s)
%s}
`, exprs.FuncProcIdOuter, exprs.EndConsumeFrameIfNecessary)
		acc.Merge(err)
	}
	if err = acc.Err(); err != nil {
		return eb.Build().Errorf("unable to create go interpreter code: %w", err)
	}
	return nil
}
