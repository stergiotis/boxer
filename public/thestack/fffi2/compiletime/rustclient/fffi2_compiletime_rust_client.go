package rustclient

import (
	"bytes"
	"fmt"
	"io"
	"iter"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

// WriterHolder collects the output streams for generated Rust client code.
type WriterHolder struct {
	DispatchWriter io.Writer
	EnumWriter     io.Writer
}

// CodeGenExprs holds the generic Rust interpreter variable names and snippets
// used by generated dispatch code.
type CodeGenExprs struct {
	InterpreterLifetime        string
	Id                         string
	Instance                   string
	SendMessage                string
	MarkReturn                 string
	FuncProcIdOuter            string
	FuncProcIdInner            string
	MethodProcId               string
	ContextArg                 string
	UiArg                      string
	UiArgInner                 string
	InterpreterDepth           string
	EndConsumeFrameIfNecessary string
	HostEffectsSuppressed      string
	InvokeInterpreterInner     string
}

// DefaultCodeGenExprs provides the standard Rust interpreter variable names
// and expressions.
var DefaultCodeGenExprs = CodeGenExprs{
	InterpreterLifetime:        "'a",
	Id:                         "i",
	Instance:                   "w",
	SendMessage:                "self.io.flush()?;\n",
	MarkReturn:                 "r = true;\n",
	FuncProcIdOuter:            "f",
	FuncProcIdInner:            "f2",
	MethodProcId:               "m",
	ContextArg:                 "c",
	UiArg:                      "u",
	UiArgInner:                 "u2",
	InterpreterDepth:           "d",
	EndConsumeFrameIfNecessary: "if d == 0 {\nself.end_consume_message()?;\n}\n",
	HostEffectsSuppressed:      "self.capture_replay",
	InvokeInterpreterInner: `if u2.is_some() {
	self.interpret_inner(c,u2,&f2,d+1)?;
} else {
	self.interpret_inner(c,u,&f2,d+1)?;
}
`,
}

func (inst CodeGenExprs) withDefaults() CodeGenExprs {
	d := DefaultCodeGenExprs
	if inst.InterpreterLifetime == "" {
		inst.InterpreterLifetime = d.InterpreterLifetime
	}
	if inst.Id == "" {
		inst.Id = d.Id
	}
	if inst.Instance == "" {
		inst.Instance = d.Instance
	}
	if inst.SendMessage == "" {
		inst.SendMessage = d.SendMessage
	}
	if inst.MarkReturn == "" {
		inst.MarkReturn = d.MarkReturn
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
	if inst.ContextArg == "" {
		inst.ContextArg = d.ContextArg
	}
	if inst.UiArg == "" {
		inst.UiArg = d.UiArg
	}
	if inst.UiArgInner == "" {
		inst.UiArgInner = d.UiArgInner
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

// Config configures Rust client code generation. Consumer-specific details
// (such as transfer registers, enum imports, and profiling scopes) are passed
// here rather than hardcoded in fffi2.
type Config struct {
	// EnumPrelude is written near the top of EnumWriter (e.g. module imports).
	EnumPrelude string
	// FuncProcIdOffsetExpr is the Rust constant expression added to FuncProcId
	// discriminants (default: "0").
	FuncProcIdOffsetExpr string
	// TransferRegisters maps lower_snake_case IR type names to Rust expressions
	// that consume an evaluated value from its transfer register.
	TransferRegisters map[string]string
	// InnerContextDecl is an optional Rust declaration emitted inside evaluated
	// argument blocks before InvokeInterpreterInner.
	InnerContextDecl string
	// CodeGenExprs overrides default interpreter expressions; zero fields
	// inherit DefaultCodeGenExprs.
	CodeGenExprs CodeGenExprs
	// EnablePuffinScopes emits `#[cfg(feature = "puffin")] puffin::profile_scope!(...)`
	// in each generated match arm when true.
	EnablePuffinScopes bool
	// ReservedFuncProcIds lists UpperCamelCase names skipped from FuncProcId
	// enum emission.
	ReservedFuncProcIds []string
	// ValidateOptions are passed to ir.Validate before generating code.
	ValidateOptions []ir.ValidateOption
}

func (inst Config) withDefaults() Config {
	inst.CodeGenExprs = inst.CodeGenExprs.withDefaults()
	if inst.FuncProcIdOffsetExpr == "" {
		inst.FuncProcIdOffsetExpr = "0"
	}
	return inst
}

func resolveTypeToTransferRegister(t ir.TypeI, cfg Config) (consumeCode string, err error) {
	key := t.GetName().Convert(naming.LowerSnakeCase).String()
	consumeCode, ok := cfg.TransferRegisters[key]
	if !ok {
		err = eb.Build().Stringer("type", t.GetName()).Str("key", key).Bool("isAbstract", t.IsAbstract()).Errorf("unable to resolve transfer register for given type")
	}
	return
}

func generateArgumentsHandlingPlain(w io.Writer, it iter.Seq2[naming.StylableName, canonicaltypes.PrimitiveAstNodeI], acc *compiletime.ErrAccumulator) {
	for name, typ := range it {
		// No per-`let` lint attribute: `unused_mut` is allowed once on the
		// dispatch match that encloses every one of these reads.
		_, err := fmt.Fprintf(w, `let mut %s = self.io.read_plain_%s()?;
`,
			name.Convert(naming.LowerSnakeCase),
			typ,
		)
		acc.Merge(err)
	}
}

func generateArgumentsHandlingEvaluated(w io.Writer, it iter.Seq2[naming.StylableName, ir.TypeI], cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	var err error
	for name, t := range it {
		var transferRegister string
		transferRegister, err = resolveTypeToTransferRegister(t, cfg)
		acc.Merge(err)
		innerDecl := ""
		if cfg.InnerContextDecl != "" {
			innerDecl = "\t" + cfg.InnerContextDecl + "\n"
		}
		_, err = fmt.Fprintf(w, `
let %s = {
	let (%s, _) = self.read_from_repr(FuncProcId::from_repr)?;
%s	%s
	%s
};
`,
			name.Convert(naming.LowerSnakeCase),
			exprs.FuncProcIdInner,
			innerDecl,
			exprs.InvokeInterpreterInner,
			transferRegister,
		)
		acc.Merge(err)
	}
}

func generateMatchClause(w io.Writer, typ string, element naming.StylableName, cfg Config, acc *compiletime.ErrAccumulator) {
	elemName := element.Convert(naming.UpperCamelCase)
	_, err := fmt.Fprintf(w, "%s::%s => {\n", typ, elemName)
	acc.Merge(err)
	if cfg.EnablePuffinScopes {
		_, err = fmt.Fprintf(w, "    #[cfg(feature = \"puffin\")]\n\tpuffin::profile_scope!(\"match %s::%s\");\n", typ, elemName)
		acc.Merge(err)
	}
}

func generateFactoryInterpreterDispatchCode(w io.Writer, factory *ir.BuilderFactoryNode, cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	acc.Prefix = string(factory.Name)
	generateMatchClause(w, "FuncProcId", factory.Name, cfg, acc)
	var err error

	{ // arguments
		_, err = fmt.Fprint(w, "// arguments\n")
		acc.Merge(err)
		if factory.IdentityArguments.HasId {
			_, err = fmt.Fprintf(w, "    let %s = self.read_id()?;\n", exprs.Id)
			acc.Merge(err)
		}

		generateArgumentsHandlingPlain(w, factory.Arguments.PlainArguments.Iterate(), acc)
		generateArgumentsHandlingEvaluated(w, factory.Arguments.EvaluatedArguments.Iterate(), cfg, acc)
	}

	{ // construct
		_, err = fmt.Fprint(w, "// construct\n")
		acc.Merge(err)
		c := factory.ConstructionCode.CodeClientRust
		code := bytes.NewBuffer(make([]byte, 0, 256))
		if c != nil && !c.UseDefaultCode() {
			_, err = fmt.Fprintf(code, "\nlet mut %s = ", exprs.Instance)
			acc.Merge(err)
			codeS := c.GetVerbatimCode()
			_, err = fmt.Fprint(code, codeS)
			acc.Merge(err)
			if codeS == "" {
				// no-op special case
				code.Reset()
			}
		} else {
			_, err = fmt.Fprintf(code, "    \tlet mut %s = self.construct_%s(%s,%s,%s",
				exprs.Instance,
				factory.Name.Convert(naming.LowerSnakeCase),
				exprs.ContextArg,
				exprs.UiArg,
				exprs.FuncProcIdOuter,
			)
			acc.Merge(err)
			if factory.IdentityArguments.HasId {
				_, err = fmt.Fprintf(code, ",%s", exprs.Id)
				acc.Merge(err)
			}
			for _, arg := range factory.Arguments.PlainArguments.Names {
				_, err = fmt.Fprintf(code, ",%s", arg.Convert(naming.LowerSnakeCase))
				acc.Merge(err)
			}
			for _, arg := range factory.Arguments.EvaluatedArguments.Names {
				_, err = fmt.Fprintf(code, ",%s", arg.Convert(naming.LowerSnakeCase))
				acc.Merge(err)
			}
			_, err = fmt.Fprint(code, ");\n")
			acc.Merge(err)
		}
		_, err = code.WriteTo(w)
		acc.Merge(err)
	}

	if len(factory.BuilderMethods) > 0 { // methods
		_, err = fmt.Fprint(w, "// methods\n")
		acc.Merge(err)
		b := factory.Name.Convert(naming.UpperCamelCase).String()
		_, err = fmt.Fprintf(w, `loop {
    let (%s,_) = self.read_from_repr(%sBuilderMethodId::from_repr)?;
    match %s {
`,
			exprs.MethodProcId,
			b,
			exprs.MethodProcId,
		)
		acc.Merge(err)
		_, err = fmt.Fprintf(w, `%sBuilderMethodId::Build => {
    break;
}
`, b)
		acc.Merge(err)
		for _, mth := range factory.BuilderMethods {
			generateMatchClause(w, b+"BuilderMethodId", mth.Spec.Name, cfg, acc)
			generateArgumentsHandlingPlain(w, mth.Spec.PlainArguments.Iterate(), acc)
			generateArgumentsHandlingEvaluated(w, mth.Spec.EvaluatedArguments.Iterate(), cfg, acc)
			c := mth.CodeHolder.CodeClientRust
			if c != nil && !c.UseDefaultCode() {
				_, err = fmt.Fprint(w, c.GetVerbatimCode())
				acc.Merge(err)
			} else {
				_, err = fmt.Fprintf(w, "%s = %s.%s(",
					exprs.Instance,
					exprs.Instance,
					mth.Spec.Name.Convert(naming.LowerSnakeCase),
				)
				acc.Merge(err)
				first := true
				for _, pa := range mth.Spec.PlainArguments.Names {
					if !first {
						_, err = fmt.Fprint(w, ", ")
						acc.Merge(err)
					}
					_, err = fmt.Fprint(w, pa.Convert(naming.LowerSnakeCase))
					acc.Merge(err)
					first = false
				}
				for _, ea := range mth.Spec.EvaluatedArguments.Names {
					if !first {
						_, err = fmt.Fprint(w, ", ")
						acc.Merge(err)
					}
					_, err = fmt.Fprint(w, ea.Convert(naming.LowerSnakeCase))
					acc.Merge(err)
					first = false
				}
				_, err = fmt.Fprint(w, ");\n")
				acc.Merge(err)
			}
			_, err = fmt.Fprint(w, "\n}\n")
			acc.Merge(err)
		}
		_, err = fmt.Fprint(w, "}\n}\n")
		acc.Merge(err)
	}

	// For nodes with DeferredBlockMaps, the apply code reads the block map
	// from the IPC stream — so end_consume_message must come AFTER the apply
	// code, not before. Otherwise the frame validation skips the block data.
	hasDeferred := len(factory.DeferredBlockMaps) > 0
	if !hasDeferred {
		_, err = fmt.Fprint(w, exprs.EndConsumeFrameIfNecessary)
		acc.Merge(err)
	}

	{ // apply
		_, err = fmt.Fprint(w, "// apply\n")
		acc.Merge(err)
		c := factory.ApplyCode.CodeClientRust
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

	_, err = fmt.Fprint(w, "\n}\n")
	acc.Merge(err)
}

// writeApplyCode emits a node's client apply code; host-effect code is
// guarded so a capture replay reads the node's arguments but does not run it.
func writeApplyCode(w io.Writer, code string, hostEffect bool, exprs CodeGenExprs, acc *compiletime.ErrAccumulator) {
	var err error
	if hostEffect {
		_, err = fmt.Fprintf(w, "if !%s {\n%s\n}\n", exprs.HostEffectsSuppressed, code)
	} else {
		_, err = fmt.Fprint(w, code)
	}
	acc.Merge(err)
}

func generateProcedureInterpreterDispatchCode(w io.Writer, procedural *ir.ProceduralNode, cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	acc.Prefix = string(procedural.Name)
	generateMatchClause(w, "FuncProcId", procedural.Name, cfg, acc)

	var err error
	{ // arguments
		_, err = fmt.Fprint(w, "// arguments\n")
		acc.Merge(err)
		if procedural.IdentityArguments.HasId {
			_, err = fmt.Fprintf(w, "    let %s = self.read_id()?;\n", exprs.Id)
			acc.Merge(err)
		}

		generateArgumentsHandlingPlain(w, procedural.Arguments.PlainArguments.Iterate(), acc)
		generateArgumentsHandlingEvaluated(w, procedural.Arguments.EvaluatedArguments.Iterate(), cfg, acc)
	}

	_, err = fmt.Fprint(w, exprs.EndConsumeFrameIfNecessary)
	acc.Merge(err)

	{ // apply
		_, err = fmt.Fprint(w, "// apply\n")
		acc.Merge(err)
		c := procedural.ApplyCode.CodeClientRust
		if c != nil && !c.UseDefaultCode() {
			writeApplyCode(w, c.GetVerbatimCode(), procedural.Effect == ir.EffectHost, exprs, acc)
		}
	}

	_, err = fmt.Fprint(w, "\n}\n")
	acc.Merge(err)
}

func generateFetcherInterpreterDispatchCode(w io.Writer, fetcher *ir.FetcherNode, cfg Config, acc *compiletime.ErrAccumulator) {
	exprs := cfg.CodeGenExprs
	acc.Prefix = string(fetcher.Name)
	generateMatchClause(w, "FuncProcId", fetcher.Name, cfg, acc)

	_, err := fmt.Fprint(w, exprs.EndConsumeFrameIfNecessary)
	acc.Merge(err)

	{ // apply
		_, err = fmt.Fprint(w, "// apply\n")
		acc.Merge(err)
		c := fetcher.ApplyCode.CodeClientRust
		if c != nil && !c.UseDefaultCode() {
			// A fetcher answers the server: host-effect by its kind.
			writeApplyCode(w, c.GetVerbatimCode(), true, exprs, acc)
		}
	}

	_, err = fmt.Fprint(w, "\n}\n")
	acc.Merge(err)
}

func generateMethodEnum(w io.Writer, factory *ir.BuilderFactoryNode, acc *compiletime.ErrAccumulator) {
	if len(factory.BuilderMethods) == 0 {
		return
	}
	b := factory.Name.Convert(naming.UpperCamelCase).String()
	_, err := fmt.Fprintf(w, `#[derive(strum::FromRepr, Debug, PartialEq, Eq)]
#[repr(u32)]
pub enum %sBuilderMethodId {
    Build = 0,
`, b)
	acc.Merge(err)

	for idx, method := range factory.BuilderMethods {
		_, err = fmt.Fprintf(w, "    %s = %d,\n",
			method.Spec.Name.Convert(naming.UpperCamelCase),
			idx+1,
		)
		acc.Merge(err)
	}
	_, err = fmt.Fprint(w, "}\n\n")
	acc.Merge(err)
}

func generateFactoryEnum(w io.Writer, tls []ir.NodeI, cfg Config, acc *compiletime.ErrAccumulator) {
	// File-level, because this is the first thing written to the enum file:
	// every enum below mirrors the IDL, so a variant no build path names is
	// the IDL's shape rather than a mistake, and the attribute saying so is
	// itself generated (which is what `clippy::allow_attributes` objects to).
	_, err := fmt.Fprintf(w, `#![allow(dead_code, clippy::allow_attributes)]

%s#[derive(strum::FromRepr, Debug, PartialEq, Eq)]
#[repr(u32)]
pub enum FuncProcId {
`, cfg.EnumPrelude)
	acc.Merge(err)
	for idx, tl := range tls {
		b := tl.GetName().Convert(naming.UpperCamelCase).String()
		if slices.Contains(cfg.ReservedFuncProcIds, b) {
			continue
		}

		if cfg.FuncProcIdOffsetExpr == "0" {
			_, err = fmt.Fprintf(w, "\t%s = %d,\n", b, idx)
		} else if idx == 0 {
			// `+ 0` is clippy::identity_op, and this file is not editable.
			_, err = fmt.Fprintf(w, "\t%s = %s,\n", b, cfg.FuncProcIdOffsetExpr)
		} else {
			_, err = fmt.Fprintf(w, "\t%s = %s + %d,\n", b, cfg.FuncProcIdOffsetExpr, idx)
		}
		acc.Merge(err)
	}
	_, err = fmt.Fprintf(w, `}

/// The IDL this client was generated from, as ir.Fingerprint digests it; the
/// Go server's generated enums carry the same value from the same generation.
pub const IDL_FINGERPRINT: u64 = 0x%016x;
`, ir.Fingerprint(tls))
	acc.Merge(err)
}

// GenerateCode validates tls and emits Rust client enum and dispatch code into
// wh according to cfg.
func GenerateCode(wh WriterHolder, tls []ir.NodeI, cfg Config) (err error) {
	cfg = cfg.withDefaults()
	if err = ir.Validate(tls, cfg.ValidateOptions...); err != nil {
		return eb.Build().Errorf("invalid IR: %w", err)
	}

	exprs := cfg.CodeGenExprs
	acc := compiletime.NewErrAccumulator("")
	generateFactoryEnum(wh.EnumWriter, tls, cfg, acc)
	{
		// One lint allowance for the whole dispatch, because no hand edit
		// inside it survives a regeneration. Correctness lints are deliberately
		// absent from this list: one firing here would be a generator bug.
		_, err = fmt.Fprintf(wh.DispatchWriter, `#[allow(
    unused_variables,
    unused_assignments,
    unused_mut,
    clippy::allow_attributes,
    clippy::assign_op_pattern,
    clippy::collapsible_if,
    clippy::elidable_lifetime_names,
    clippy::explicit_into_iter_loop,
    clippy::explicit_iter_loop,
    clippy::indexing_slicing,
    clippy::let_underscore_must_use,
    clippy::let_underscore_untyped,
    clippy::let_unit_value,
    clippy::missing_assert_message,
    clippy::mut_mut,
    clippy::needless_return,
    clippy::redundant_type_annotations,
    clippy::semicolon_if_nothing_returned,
    clippy::unnecessary_unwrap,
    clippy::unused_unit,
    clippy::unwrap_used,
    clippy::useless_conversion,
    clippy::useless_let_if_seq
)]
match %s {
`, exprs.FuncProcIdOuter)
		acc.Merge(err)
	}
	if err = acc.Err(); err != nil {
		return eb.Build().Errorf("unable to create rust code: %w", err)
	}

	for _, tl := range tls {
		acc.Reset()

		switch tlt := tl.(type) {
		case *ir.BuilderFactoryNode:
			generateFactoryInterpreterDispatchCode(wh.DispatchWriter, tlt, cfg, acc)
			generateMethodEnum(wh.EnumWriter, tlt, acc)
		case *ir.ProceduralNode:
			generateProcedureInterpreterDispatchCode(wh.DispatchWriter, tlt, cfg, acc)
		case *ir.FetcherNode:
			generateFetcherInterpreterDispatchCode(wh.DispatchWriter, tlt, cfg, acc)
		default:
			return eb.Build().Type("type", tl).Errorf("unhandled top level type")
		}

		if err = acc.Err(); err != nil {
			return eb.Build().Stringer("name", tl.GetName()).Errorf("unable to create rust code for node: %w", err)
		}
	}

	acc.Reset()
	{
		// The arms above cover every FuncProcId variant, so this one is
		// unreachable today and rustc says so. It stays as the landing site
		// for a peer that sends an opcode this build does not know.
		_, err = fmt.Fprintf(wh.DispatchWriter, `
#[allow(unreachable_patterns)]
_ => {
        tracing::warn!("received unhandled procedure {:?}", %s);
        %s
    }
}
`, exprs.FuncProcIdOuter, exprs.EndConsumeFrameIfNecessary)
		acc.Merge(err)
	}
	if err = acc.Err(); err != nil {
		return eb.Build().Errorf("unable to create rust code: %w", err)
	}
	return nil
}
