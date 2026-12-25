package idl

import (
	"regexp"
	"slices"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

// reReservedArgName matches names that are a single letter optionally followed
// by digits (e.g. "r", "w", "x1", "a0"). These are excluded because the FFFI2
// Rust code generator uses single-letter variables internally:
//
//	i = widget ID, w = widget instance, f = FuncProcId, m = MethodProcId,
//	c = egui Context, u = egui Ui (optional), d = interpreter depth,
//	r = return flag
//
// Excluding the full [a-zA-Z][0-9]* pattern leaves room for future generator
// variables without requiring definition changes.
var reReservedArgName = regexp.MustCompile(`^[a-zA-Z][0-9]*$`)

func validateArgName(name naming.StylableName) {
	if !name.IsValid() {
		log.Panic().Str("name", string(name)).Msg("invalid argument name")
	}
	lower := string(name.Convert(naming.LowerSnakeCase))
	if reReservedArgName.MatchString(lower) {
		log.Panic().Str("name", string(name)).Str("lowerSnakeCase", lower).
			Msg("argument name matches reserved pattern [a-zA-Z][0-9]* — use a name with 2+ letters (e.g. 'wi' instead of 'w')")
	}
}

type ArgumentsBuilder struct {
	retr ir.ArgumentSpec
	// lastArgKindWasPlain tracks which spec received the most-recent arg,
	// so AsColor/AsColors can target the right parallel slice without the
	// caller re-specifying which transport it annotates.
	lastArgKindWasPlain bool
}

func NewArgumentsBuilder() *ArgumentsBuilder {
	return &ArgumentsBuilder{
		retr: ir.ArgumentSpec{
			EvaluatedArguments: ir.EvaluatedArgumentSpec{
				Names:         make([]naming.StylableName, 0, 4),
				AcceptedTypes: make([]ir.TypeI, 0, 4),
				Annotations:   make([]ir.ArgAnnotation, 0, 4),
			},
			PlainArguments: ir.PlainArgumentSpec{
				Names:       make([]naming.StylableName, 0, 4),
				Types:       make([]canonicaltypes.PrimitiveAstNodeI, 0, 4),
				Annotations: make([]ir.ArgAnnotation, 0, 4),
			},
		},
	}
}
func (inst *ArgumentsBuilder) PlainArg(name naming.StylableName, typ canonicaltypes.PrimitiveAstNodeI) *ArgumentsBuilder {
	validateArgName(name)
	if !typ.IsValid() {
		log.Panic().Msg("supplied argument type is not a valid canonical type")
	}
	name = name.Convert(naming.DefaultNamingStyle)
	if slices.Contains(inst.retr.PlainArguments.Names, name) || slices.Contains(inst.retr.EvaluatedArguments.Names, name) {
		log.Panic().Stringer("name", name).Msg("an argument with this name is already registered")
	}
	inst.retr.PlainArguments.Names = append(inst.retr.PlainArguments.Names, name)
	inst.retr.PlainArguments.Types = append(inst.retr.PlainArguments.Types, typ)
	inst.retr.PlainArguments.Annotations = append(inst.retr.PlainArguments.Annotations, ir.ArgAnnotationNone)
	inst.lastArgKindWasPlain = true
	return inst
}
func (inst *ArgumentsBuilder) EvaluatedArg(name naming.StylableName, acceptedTypes ir.TypeI) *ArgumentsBuilder {
	validateArgName(name)
	name = name.Convert(naming.DefaultNamingStyle)
	if slices.Contains(inst.retr.PlainArguments.Names, name) || slices.Contains(inst.retr.EvaluatedArguments.Names, name) {
		log.Panic().Stringer("name", name).Msg("an argument with this name is already registered")
	}
	inst.retr.EvaluatedArguments.Names = append(inst.retr.EvaluatedArguments.Names, name)
	inst.retr.EvaluatedArguments.AcceptedTypes = append(inst.retr.EvaluatedArguments.AcceptedTypes, acceptedTypes)
	inst.retr.EvaluatedArguments.Annotations = append(inst.retr.EvaluatedArguments.Annotations, ir.ArgAnnotationNone)
	inst.lastArgKindWasPlain = false
	return inst
}

func validatePlainColorScalar(typ canonicaltypes.PrimitiveAstNodeI, name naming.StylableName) {
	if typ == nil || typ.String() != "u32" {
		log.Panic().Stringer("name", name).Str("type", fmtTypeStr(typ)).Msg("AsColor: plain argument must have canonical type u32")
	}
}

func validatePlainColorSlice(typ canonicaltypes.PrimitiveAstNodeI, name naming.StylableName) {
	if typ == nil || typ.String() != "u32h" {
		log.Panic().Stringer("name", name).Str("type", fmtTypeStr(typ)).Msg("AsColors: plain argument must have canonical type u32h")
	}
}

func fmtTypeStr(typ canonicaltypes.PrimitiveAstNodeI) string {
	if typ == nil {
		return "<nil>"
	}
	return typ.String()
}

// Annotate attaches a consumer-defined surface-type annotation to the
// last-appended argument. Panics if no argument has been appended yet or if
// it is already annotated.
func (inst *ArgumentsBuilder) Annotate(annotation ir.ArgAnnotation) *ArgumentsBuilder {
	if annotation == ir.ArgAnnotationNone {
		log.Panic().Msg("Annotate: empty annotation")
	}
	if inst.lastArgKindWasPlain {
		n := len(inst.retr.PlainArguments.Annotations)
		if n == 0 {
			log.Panic().Msg("Annotate: no argument to annotate")
		}
		if inst.retr.PlainArguments.Annotations[n-1] != ir.ArgAnnotationNone {
			log.Panic().Stringer("name", inst.retr.PlainArguments.Names[n-1]).Msg("Annotate: argument is already annotated")
		}
		inst.retr.PlainArguments.Annotations[n-1] = annotation
		return inst
	}
	n := len(inst.retr.EvaluatedArguments.Annotations)
	if n == 0 {
		log.Panic().Msg("Annotate: no argument to annotate")
	}
	if inst.retr.EvaluatedArguments.Annotations[n-1] != ir.ArgAnnotationNone {
		log.Panic().Stringer("name", inst.retr.EvaluatedArguments.Names[n-1]).Msg("Annotate: argument is already annotated")
	}
	inst.retr.EvaluatedArguments.Annotations[n-1] = annotation
	return inst
}

// AsColor annotates the last-appended argument with "color" after verifying
// that a plain argument carries canonical type u32.
func (inst *ArgumentsBuilder) AsColor() *ArgumentsBuilder {
	if inst.lastArgKindWasPlain {
		n := len(inst.retr.PlainArguments.Types)
		if n == 0 {
			log.Panic().Msg("AsColor: no argument to annotate")
		}
		validatePlainColorScalar(inst.retr.PlainArguments.Types[n-1], inst.retr.PlainArguments.Names[n-1])
	}
	return inst.Annotate("color")
}

// AsColors annotates the last-appended plain slice argument with "colors"
// after verifying it carries canonical type u32h.
func (inst *ArgumentsBuilder) AsColors() *ArgumentsBuilder {
	if !inst.lastArgKindWasPlain {
		log.Panic().Msg("AsColors: applies only to Plain-transport arguments (SD9: retained is scalar-only)")
	}
	n := len(inst.retr.PlainArguments.Types)
	if n == 0 {
		log.Panic().Msg("AsColors: no argument to annotate")
	}
	validatePlainColorSlice(inst.retr.PlainArguments.Types[n-1], inst.retr.PlainArguments.Names[n-1])
	return inst.Annotate("colors")
}
func (inst *ArgumentsBuilder) Build() ir.ArgumentSpec {
	return inst.retr
}
