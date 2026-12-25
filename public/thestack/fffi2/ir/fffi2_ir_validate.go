package ir

import (
	"errors"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

// ValidateConfig configures [Validate].
type ValidateConfig struct {
	RequireProceduralEffects bool
	ReservedNodeNames        []string
}

// ValidateOption configures [Validate].
type ValidateOption func(*ValidateConfig)

// RequireProceduralEffects refuses any [ProceduralNode] whose Effect is
// [EffectUnset].
func RequireProceduralEffects() ValidateOption {
	return func(c *ValidateConfig) {
		c.RequireProceduralEffects = true
	}
}

// WithReservedNodeNames refuses top-level nodes whose UpperCamelCase name
// matches any of the supplied names (for example, externally defined opcodes
// like "EndFrame").
func WithReservedNodeNames(names ...string) ValidateOption {
	return func(c *ValidateConfig) {
		c.ReservedNodeNames = append(c.ReservedNodeNames, names...)
	}
}

var reservedBuilderMethodNames = []string{"Send", "Keep", "KeepIter", "Build"}

// Validate checks structural, semantic, and orthogonality invariants across a
// slice of FFFI2 IDL nodes. Every code generator runs this before emitting
// code so illegal feature combinations fail at generation time rather than
// silently producing broken bindings or wire desyncs.
func Validate(nodes []NodeI, opts ...ValidateOption) error {
	var cfg ValidateConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var errs []error
	seenNodes := make(map[string]naming.StylableName, len(nodes))

	for idx, tl := range nodes {
		if tl == nil {
			errs = append(errs, eb.Build().Int("index", idx).Errorf("nil node"))
			continue
		}
		name := tl.GetName()
		if !name.IsValid() {
			errs = append(errs, eb.Build().Int("index", idx).Str("name", string(name)).Errorf("invalid node name"))
			continue
		}
		upper := name.Convert(naming.UpperCamelCase).String()
		if prev, dup := seenNodes[upper]; dup {
			errs = append(errs, eb.Build().Stringer("name", name).Stringer("previous", prev).Errorf("duplicate top-level node name"))
		} else {
			seenNodes[upper] = name
		}
		if slices.Contains(cfg.ReservedNodeNames, upper) {
			errs = append(errs, eb.Build().Stringer("name", name).Errorf("top-level node name is reserved"))
		}

		switch n := tl.(type) {
		case *BuilderFactoryNode:
			errs = validateBuilderFactory(errs, n)
		case *ProceduralNode:
			errs = validateProcedural(errs, n, cfg.RequireProceduralEffects)
		case *FetcherNode:
			errs = validateFetcher(errs, n)
		default:
			errs = append(errs, eb.Build().Type("type", tl).Stringer("name", name).Errorf("unhandled top-level node type"))
		}
	}
	return errors.Join(errs...)
}

func validateBuilderFactory(errs []error, n *BuilderFactoryNode) []error {
	if !n.Settings.Immediate && !n.Settings.Retained && !n.Settings.BlockIterator {
		errs = append(errs, eb.Build().Stringer("factory", n.Name).Errorf("factory must enable at least one terminal mode (Immediate, Retained, or BlockIterator)"))
	}
	if n.Settings.Retained && n.ReturnType == nil {
		errs = append(errs, eb.Build().Stringer("factory", n.Name).Errorf("retained factory must declare a ReturnType"))
	}
	if n.IdentityArguments.IsReference {
		errs = append(errs, eb.Build().Stringer("factory", n.Name).Errorf("builder factory does not support IdentityArguments.IsReference"))
	}
	hasDeferred := len(n.DeferredBlockMaps) > 0
	if hasDeferred {
		if n.Settings.Retained {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Errorf("factory with deferred block maps cannot be Retained"))
		}
		if n.Settings.BlockIterator {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Errorf("factory with deferred block maps cannot be BlockIterator"))
		}
		if n.Effect == EffectHost {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Errorf("factory with deferred block maps cannot declare EffectHost"))
		}
	}

	errs = validateArgSpec(errs, n.Name.String(), n.Arguments)

	reservedMethods := make(map[string]struct{}, len(reservedBuilderMethodNames)+2*len(n.DeferredBlockMaps))
	for _, r := range reservedBuilderMethodNames {
		reservedMethods[r] = struct{}{}
	}
	seenDbms := make(map[string]struct{}, len(n.DeferredBlockMaps))
	for _, dbm := range n.DeferredBlockMaps {
		if dbm.Name == "" || !naming.StylableName(dbm.Name).IsValid() {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Str("blockMap", dbm.Name).Errorf("invalid deferred block map name"))
			continue
		}
		dbmUpper := naming.StylableName(dbm.Name).Convert(naming.UpperCamelCase).String()
		if _, dup := seenDbms[dbmUpper]; dup {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Str("blockMap", dbm.Name).Errorf("duplicate deferred block map name"))
		}
		seenDbms[dbmUpper] = struct{}{}
		reservedMethods["Begin"+dbmUpper] = struct{}{}
		reservedMethods["End"+dbmUpper] = struct{}{}
		if len(dbm.KeyTypes) == 0 {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Str("blockMap", dbm.Name).Errorf("deferred block map must declare at least one key type"))
		}
		for i, kt := range dbm.KeyTypes {
			if kt == nil || !kt.IsValid() {
				errs = append(errs, eb.Build().Stringer("factory", n.Name).Str("blockMap", dbm.Name).Int("keyIndex", i).Errorf("invalid deferred block map key type"))
			} else if !kt.IsScalar() {
				errs = append(errs, eb.Build().Stringer("factory", n.Name).Str("blockMap", dbm.Name).Int("keyIndex", i).Stringer("type", kt).Errorf("deferred block map key type must be scalar"))
			}
		}
	}

	seenMethods := make(map[string]struct{}, len(n.BuilderMethods))
	for _, m := range n.BuilderMethods {
		if !m.Spec.Name.IsValid() {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Str("method", string(m.Spec.Name)).Errorf("invalid builder method name"))
			continue
		}
		mUpper := m.Spec.Name.Convert(naming.UpperCamelCase).String()
		if _, dup := seenMethods[mUpper]; dup {
			errs = append(errs, eb.Build().Stringer("factory", n.Name).Stringer("method", m.Spec.Name).Errorf("duplicate builder method name"))
		}
		seenMethods[mUpper] = struct{}{}
		if !m.Spec.UnexportedGoName {
			if _, reserved := reservedMethods[mUpper]; reserved {
				errs = append(errs, eb.Build().Stringer("factory", n.Name).Stringer("method", m.Spec.Name).Errorf("builder method name collides with reserved/generated method"))
			}
		}
		errs = validateArgSpec(errs, n.Name.String()+"."+m.Spec.Name.String(), ArgumentSpec{
			PlainArguments:     m.Spec.PlainArguments,
			EvaluatedArguments: m.Spec.EvaluatedArguments,
		})
	}
	return errs
}

func validateProcedural(errs []error, n *ProceduralNode, requireEffect bool) []error {
	if requireEffect && n.Effect == EffectUnset {
		errs = append(errs, eb.Build().Stringer("procedure", n.Name).Errorf("procedural node has unset Effect: add WithEffect(ir.EffectLocal) or WithEffect(ir.EffectHost)"))
	}
	if n.IdentityArguments.IsReference && !n.IdentityArguments.HasId {
		errs = append(errs, eb.Build().Stringer("procedure", n.Name).Errorf("IdentityArguments.IsReference requires HasId=true"))
	}
	return validateArgSpec(errs, n.Name.String(), n.Arguments)
}

func validateFetcher(errs []error, n *FetcherNode) []error {
	return validatePlainSpec(errs, n.Name.String(), n.ReturnTypes, false)
}

func validateArgSpec(errs []error, ctx string, spec ArgumentSpec) []error {
	errs = validatePlainSpec(errs, ctx, spec.PlainArguments, true)
	if len(spec.EvaluatedArguments.Names) != len(spec.EvaluatedArguments.AcceptedTypes) {
		errs = append(errs, eb.Build().Str("context", ctx).
			Int("names", len(spec.EvaluatedArguments.Names)).
			Int("types", len(spec.EvaluatedArguments.AcceptedTypes)).
			Errorf("evaluated arguments Names/AcceptedTypes length mismatch"))
	}
	seen := make(map[string]struct{}, len(spec.PlainArguments.Names)+len(spec.EvaluatedArguments.Names))
	for _, name := range spec.PlainArguments.Names {
		seen[name.Convert(naming.DefaultNamingStyle).String()] = struct{}{}
	}
	for i, name := range spec.EvaluatedArguments.Names {
		if !name.IsValid() {
			errs = append(errs, eb.Build().Str("context", ctx).Int("index", i).Str("name", string(name)).Errorf("invalid evaluated argument name"))
			continue
		}
		k := name.Convert(naming.DefaultNamingStyle).String()
		if _, dup := seen[k]; dup {
			errs = append(errs, eb.Build().Str("context", ctx).Stringer("name", name).Errorf("duplicate or clashing argument name"))
		}
		seen[k] = struct{}{}
		if i < len(spec.EvaluatedArguments.AcceptedTypes) && spec.EvaluatedArguments.AcceptedTypes[i] == nil {
			errs = append(errs, eb.Build().Str("context", ctx).Stringer("name", name).Errorf("nil evaluated argument type"))
		}
	}
	return errs
}

func validatePlainSpec(errs []error, ctx string, spec PlainArgumentSpec, checkUnique bool) []error {
	if len(spec.Names) != len(spec.Types) {
		errs = append(errs, eb.Build().Str("context", ctx).
			Int("names", len(spec.Names)).
			Int("types", len(spec.Types)).
			Errorf("plain arguments Names/Types length mismatch"))
	}
	seen := make(map[string]struct{}, len(spec.Names))
	for i, name := range spec.Names {
		if !name.IsValid() {
			errs = append(errs, eb.Build().Str("context", ctx).Int("index", i).Str("name", string(name)).Errorf("invalid plain argument name"))
			continue
		}
		k := name.Convert(naming.DefaultNamingStyle).String()
		if checkUnique {
			if _, dup := seen[k]; dup {
				errs = append(errs, eb.Build().Str("context", ctx).Stringer("name", name).Errorf("duplicate plain argument name"))
			}
			seen[k] = struct{}{}
		}
		if i < len(spec.Types) && (spec.Types[i] == nil || !spec.Types[i].IsValid()) {
			errs = append(errs, eb.Build().Str("context", ctx).Stringer("name", name).Errorf("invalid plain argument canonical type"))
		}
	}
	return errs
}
