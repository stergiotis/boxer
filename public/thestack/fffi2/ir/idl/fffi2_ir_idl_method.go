package idl

import (
	"slices"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

type MethodBuilderStateE uint8

const (
	MethodBuilderStateInitial  MethodBuilderStateE = 0
	MethodBuilderStateInMethod MethodBuilderStateE = 1
)

type MethodBuilder struct {
	retr  []ir.Method
	state MethodBuilderStateE
	// lastArgKindWasPlain tracks which spec received the most-recent arg
	// for the current in-progress method, letting AsColor/AsColors target
	// the right parallel slice.
	lastArgKindWasPlain bool
}

func NewMethodBuilder() *MethodBuilder {
	return &MethodBuilder{
		retr:  make([]ir.Method, 0, 4),
		state: MethodBuilderStateInitial,
	}
}
func (inst *MethodBuilder) transitionState(to MethodBuilderStateE, allowed MethodBuilderStateE) {
	if inst.state != allowed {
		log.Panic().Msg("invalid state transition")
	}
	inst.state = to
}
func (inst *MethodBuilder) verifyState(allowed MethodBuilderStateE) {
	if inst.state != allowed {
		log.Panic().Msg("builder is in wrong state")
	}
}
func (inst *MethodBuilder) Merge(mths ...ir.Method) *MethodBuilder {
	for _, mth := range mths {
		inst.BeginMethod(mth.Spec.Name)
		if mth.Spec.UnexportedGoName {
			inst.Unexported()
		}
		for i, n := range mth.Spec.PlainArguments.Names {
			inst.Arg(n, mth.Spec.PlainArguments.Types[i])
			if i < len(mth.Spec.PlainArguments.Annotations) && mth.Spec.PlainArguments.Annotations[i] != ir.ArgAnnotationNone {
				inst.Annotate(mth.Spec.PlainArguments.Annotations[i])
			}
		}
		for i, n := range mth.Spec.EvaluatedArguments.Names {
			inst.EvaluatedArg(n, mth.Spec.EvaluatedArguments.AcceptedTypes[i])
			if i < len(mth.Spec.EvaluatedArguments.Annotations) && mth.Spec.EvaluatedArguments.Annotations[i] != ir.ArgAnnotationNone {
				inst.Annotate(mth.Spec.EvaluatedArguments.Annotations[i])
			}
		}
		inst.CodeClientRust(mth.CodeHolder.CodeClientRust)
		inst.CodeServerGo(mth.CodeHolder.CodeServerGo)
		inst.EndMethod()
	}
	return inst
}
func (inst *MethodBuilder) BeginMethod(name naming.StylableName) *MethodBuilder {
	if !name.IsValid() {
		log.Panic().Str("name", string(name)).Msg("invalid method name")
	}
	inst.transitionState(MethodBuilderStateInMethod, MethodBuilderStateInitial)
	name = name.Convert(naming.DefaultNamingStyle)
	for _, r := range inst.retr {
		if r.Spec.Name == name {
			log.Panic().Stringer("name", name).Msg("a method with this name is already registered")
		}
	}
	inst.retr = append(inst.retr, ir.Method{
		Spec: ir.MethodSpec{
			Name: name,
			PlainArguments: ir.PlainArgumentSpec{
				Names:       make([]naming.StylableName, 0, 4),
				Types:       make([]canonicaltypes.PrimitiveAstNodeI, 0, 4),
				Annotations: make([]ir.ArgAnnotation, 0, 4),
			},
			EvaluatedArguments: ir.EvaluatedArgumentSpec{
				Names:         make([]naming.StylableName, 0, 4),
				AcceptedTypes: make([]ir.TypeI, 0, 4),
				Annotations:   make([]ir.ArgAnnotation, 0, 4),
			},
		},
		CodeHolder: ir.CodeHolder{
			CodeClientRust: ir.DefaultCode,
			CodeServerGo:   ir.DefaultCode,
		},
	})
	inst.lastArgKindWasPlain = false
	return inst
}
func (inst *MethodBuilder) Arg(name naming.StylableName, typ canonicaltypes.PrimitiveAstNodeI) *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	validateArgName(name)
	if !typ.IsValid() {
		log.Panic().Msg("supplied argument type is not a valid canonical type")
	}
	name = name.Convert(naming.DefaultNamingStyle)
	cur := &inst.retr[len(inst.retr)-1].Spec
	if slices.Contains(cur.PlainArguments.Names, name) || slices.Contains(cur.EvaluatedArguments.Names, name) {
		log.Panic().Stringer("name", name).Msg("an argument with this name is already registered")
	}
	cur.PlainArguments.Names = append(cur.PlainArguments.Names, name)
	cur.PlainArguments.Types = append(cur.PlainArguments.Types, typ)
	cur.PlainArguments.Annotations = append(cur.PlainArguments.Annotations, ir.ArgAnnotationNone)
	inst.lastArgKindWasPlain = true
	return inst
}
func (inst *MethodBuilder) EvaluatedArg(name naming.StylableName, typ ir.TypeI) *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	validateArgName(name)
	name = name.Convert(naming.DefaultNamingStyle)
	cur := &inst.retr[len(inst.retr)-1].Spec
	if slices.Contains(cur.PlainArguments.Names, name) || slices.Contains(cur.EvaluatedArguments.Names, name) {
		log.Panic().Stringer("name", name).Msg("an evaluated argument with this name is already registered")
	}
	cur.EvaluatedArguments.Names = append(cur.EvaluatedArguments.Names, name)
	cur.EvaluatedArguments.AcceptedTypes = append(cur.EvaluatedArguments.AcceptedTypes, typ)
	cur.EvaluatedArguments.Annotations = append(cur.EvaluatedArguments.Annotations, ir.ArgAnnotationNone)
	inst.lastArgKindWasPlain = false
	return inst
}

// Annotate attaches a consumer-defined surface-type annotation to the
// last-appended argument of the in-progress method.
func (inst *MethodBuilder) Annotate(annotation ir.ArgAnnotation) *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	if annotation == ir.ArgAnnotationNone {
		log.Panic().Msg("Annotate: empty annotation")
	}
	spec := &inst.retr[len(inst.retr)-1].Spec
	if inst.lastArgKindWasPlain {
		n := len(spec.PlainArguments.Annotations)
		if n == 0 {
			log.Panic().Msg("Annotate: no argument to annotate")
		}
		if spec.PlainArguments.Annotations[n-1] != ir.ArgAnnotationNone {
			log.Panic().Stringer("name", spec.PlainArguments.Names[n-1]).Msg("Annotate: argument is already annotated")
		}
		spec.PlainArguments.Annotations[n-1] = annotation
		return inst
	}
	n := len(spec.EvaluatedArguments.Annotations)
	if n == 0 {
		log.Panic().Msg("Annotate: no argument to annotate")
	}
	if spec.EvaluatedArguments.Annotations[n-1] != ir.ArgAnnotationNone {
		log.Panic().Stringer("name", spec.EvaluatedArguments.Names[n-1]).Msg("Annotate: argument is already annotated")
	}
	spec.EvaluatedArguments.Annotations[n-1] = annotation
	return inst
}

// AsColor annotates the last-appended arg of the in-progress method with
// "color". See ArgumentsBuilder.AsColor for semantics.
func (inst *MethodBuilder) AsColor() *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	if inst.lastArgKindWasPlain {
		spec := &inst.retr[len(inst.retr)-1].Spec.PlainArguments
		n := len(spec.Types)
		if n == 0 {
			log.Panic().Msg("AsColor: no argument to annotate")
		}
		validatePlainColorScalar(spec.Types[n-1], spec.Names[n-1])
	}
	return inst.Annotate("color")
}

// AsColors annotates the last-appended arg of the in-progress method with
// "colors". Valid only on Plain-transport slice args.
func (inst *MethodBuilder) AsColors() *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	if !inst.lastArgKindWasPlain {
		log.Panic().Msg("AsColors: applies only to Plain-transport arguments (SD9: retained is scalar-only)")
	}
	spec := &inst.retr[len(inst.retr)-1].Spec.PlainArguments
	n := len(spec.Types)
	if n == 0 {
		log.Panic().Msg("AsColors: no argument to annotate")
	}
	validatePlainColorSlice(spec.Types[n-1], spec.Names[n-1])
	return inst.Annotate("colors")
}

// Unexported marks the in-progress method so its server-side Go builder
// method emits a lower-camel (unexported) name — callable only from inside
// the bindings package. The opcode enum and wire format are unchanged. Use
// to hide a raw wire sub-protocol behind a hand-written type-safe wrapper.
func (inst *MethodBuilder) Unexported() *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	inst.retr[len(inst.retr)-1].Spec.UnexportedGoName = true
	return inst
}
func (inst *MethodBuilder) CodeClientRust(code ir.VerbatimCodeI) *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	inst.retr[len(inst.retr)-1].CodeHolder.CodeClientRust = code
	return inst
}
func (inst *MethodBuilder) CodeServerGo(code ir.VerbatimCodeI) *MethodBuilder {
	inst.verifyState(MethodBuilderStateInMethod)
	inst.retr[len(inst.retr)-1].CodeHolder.CodeServerGo = code
	return inst
}
func (inst *MethodBuilder) EndMethod() *MethodBuilder {
	inst.transitionState(MethodBuilderStateInitial, MethodBuilderStateInMethod)
	return inst
}
func (inst *MethodBuilder) Build() []ir.Method {
	inst.verifyState(MethodBuilderStateInitial)
	return inst.retr
}
func (inst *MethodBuilder) BuildOne() ir.Method {
	inst.verifyState(MethodBuilderStateInitial)
	b := inst.Build()
	if len(b) != 1 {
		log.Panic().Int("should", 1).Int("actual", len(b)).Msg("unexpected number of methods")
	}
	return b[0]
}
