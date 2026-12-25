package ir

import (
	"iter"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/compiletimeflags"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

type AbstractType struct {
	name naming.StylableName
}

var _ TypeI = AbstractType{}

type ConcreteType struct {
	name                     naming.StylableName
	implementedAbstractTypes []AbstractType
}

var _ TypeI = ConcreteType{}

func NewConcreteType(name naming.StylableName, implementedAbstractTypes ...AbstractType) ConcreteType {
	if compiletimeflags.ExtraChecks && !name.IsValid() {
		log.Panic().Str("name", string(name)).Msg("invalid name")
	}
	return ConcreteType{
		name:                     name,
		implementedAbstractTypes: implementedAbstractTypes,
	}
}

type TypeI interface {
	IsAbstract() bool
	GetName() naming.StylableName
	ImplementedAbstractTypes() iter.Seq[AbstractType]
}

type BuilderFactoryFeaturesSpec struct {
	Immediate     bool
	Retained      bool
	BlockIterator bool
}

// EffectE classifies what a node's client apply code reaches beyond the UI
// it is given (ADR-0281 §SD5). A capture replay re-runs recorded opcodes
// into a separate context; host-effect apply code must not run then.
type EffectE uint8

const (
	// EffectUnset is the zero value. A procedural node must not keep it; a
	// builder factory with it draws (EffectLocal), by its kind.
	EffectUnset EffectE = 0
	// EffectLocal reaches only the egui context and Ui it is given and the
	// interpreter's per-frame registers.
	EffectLocal EffectE = 1
	// EffectHost reaches anything else: files, the host's viewport or
	// clipboard, the video pipeline, interpreter state that outlives a frame,
	// or the pipe back to the server. Fetchers are host-effect by their kind.
	EffectHost EffectE = 2
)

func (inst EffectE) String() string {
	switch inst {
	case EffectLocal:
		return "local"
	case EffectHost:
		return "host"
	default:
		return "unset"
	}
}

// ArgAnnotation names an optional consumer-defined surface-type adapter for an
// argument (for example "color" or "colors"). Empty string means the default
// canonical type is emitted. Wire transport is unaffected.
type ArgAnnotation string

const (
	// ArgAnnotationNone is the zero value: no custom surface-type adapter.
	ArgAnnotationNone ArgAnnotation = ""
)

type PlainArgumentSpec struct {
	Names       []naming.StylableName
	Types       []canonicaltypes.PrimitiveAstNodeI
	Annotations []ArgAnnotation
}
type EvaluatedArgumentSpec struct {
	Names         []naming.StylableName
	AcceptedTypes []TypeI
	Annotations   []ArgAnnotation
}
type LangE string

type MethodSpec struct {
	Name               naming.StylableName
	PlainArguments     PlainArgumentSpec
	EvaluatedArguments EvaluatedArgumentSpec
	// UnexportedGoName emits the server-side builder method with a
	// lower-camel (unexported) Go name, so it is callable only from within
	// the bindings package. The opcode enum stays UpperCamel and the wire
	// format is unchanged. Used to hide raw wire sub-protocol methods (e.g.
	// the atoms richText/style/endRichText family) behind a hand-written
	// type-safe wrapper, making an unbalanced call a compile error rather
	// than a runtime FFI desync.
	UnexportedGoName bool
}
type Method struct {
	Spec       MethodSpec
	CodeHolder CodeHolder
}
type ArgumentSpec struct {
	EvaluatedArguments EvaluatedArgumentSpec
	PlainArguments     PlainArgumentSpec
}
type VerbatimCodeI interface {
	UseDefaultCode() bool
	GetVerbatimCode() string
}
type StringVerbatimCode struct {
	Default      bool
	VerbatimCode string
}

var _ VerbatimCodeI = (*StringVerbatimCode)(nil)

type CodeHolder struct {
	CodeClientRust VerbatimCodeI
	CodeServerGo   VerbatimCodeI
}
type IdentityArgumentSpec struct {
	HasId bool
	// IsReference marks the id as naming an existing entity rather than
	// creating a new one. Generated Go call sites take the configured
	// reference handle type instead of the ID creator interface and write
	// the resolved raw ID directly.
	IsReference bool
}
type BuilderFactoryNode struct {
	Name              naming.StylableName
	IdentityArguments IdentityArgumentSpec
	Arguments         ArgumentSpec
	BuilderMethods    []Method
	Settings          BuilderFactoryFeaturesSpec
	ConstructionCode  CodeHolder
	ApplyCode         CodeHolder
	ReturnType        TypeI
	DeferredBlockMaps []DeferredBlockMapSpec
	Effect            EffectE
}

var _ NodeI = (*BuilderFactoryNode)(nil)

type ProceduralNode struct {
	Name              naming.StylableName
	IdentityArguments IdentityArgumentSpec
	Arguments         ArgumentSpec
	ApplyCode         CodeHolder
	Effect            EffectE
}

var _ NodeI = (*ProceduralNode)(nil)

type FetcherNode struct {
	Name        naming.StylableName
	ApplyCode   CodeHolder
	ReturnTypes PlainArgumentSpec
}

var _ NodeI = (*FetcherNode)(nil)

type NodeI interface {
	GetName() naming.StylableName
}

// A DeferredBlockMap is a first-class argument type in the IDL.
// It represents a collection of opcode sequences, each addressed by
// a composite key, that are captured on the Go side and replayed on
// the Rust side inside delegate/callback contexts.
//
// This is the fundamental primitive that enables binding any Rust API
// with a trait/delegate/callback pattern (egui_table, plot delegates,
// tab bar delegates, dock/tile layouts, etc.).
//
// The DeferredBlockMap is:
//   - Declared in the IDL via WithDeferredBlockMap(name, keyTypes...)
//   - Go side: captured via Begin<Name>(key...) / End<Name>()
//   - Serialized: count + (key, len, bytes) tuples, spliced into the
//     consuming node's message before Send()
//   - Rust side: rustclient defers end_consume_message() until after the
//     apply code, which deserializes the block map via
//     self.io.read_deferred_block_map_*()
//   - Replayed: via self.replay_deferred_block(ctx, ui, &block_bytes)

// DeferredBlockMapSpec declares a deferred block map on an IDL node.
//
// The code generator uses this to:
//   - Go side: generate Begin<Name>/End<Name> methods and the
//     writer-swap + splicing + ReleaseWithHint logic in .Send().
//   - Rust side: defer end_consume_message() until after the apply code so
//     the apply code can read the block map from self.io.
type DeferredBlockMapSpec struct {
	// Name of the block map (used for Go Begin/End methods and ScopeHint kind).
	Name string

	// KeyTypes defines the composite key type for addressing blocks.
	// E.g. for a table: [U64, U32] → key is (row: u64, col: u32)
	// E.g. for a tab bar: [U32] → key is (tab_idx: u32)
	// E.g. for a plot: [U32] → key is (series_idx: u32)
	KeyTypes []canonicaltypes.PrimitiveAstNodeI
}
