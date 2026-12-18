// Package mappingplan is the schema-agnostic data model of a leeway DTO ↔
// codec mapping: the parsed Plan (plain columns + tagged-value fields), the
// membership-channel enum and its carriage axes, and the canonical→Go derived
// views on Plan / PlainCol / TaggedField (GoType / IsSlice / IsRoaring, backed
// by DeriveGoShape).
//
// Per ADR-0071 §B1, a field's value type IS the leeway Canonical
// (canonicaltypes.PrimitiveAstNodeI) — the single source of truth; the Go-facing
// type is always derived (DeriveGoShape), never stored.
//
// It is the narrow leaf of the marshalling stack and imports neither go/ast,
// reflect, nor the code generator, so a Plan can be consumed anywhere. The
// Go-DTO front-end machinery is deliberately NOT here — it lives in the sibling
// goplan package: the lw: tag grammar (goplan.SplitLW), per-field validation
// and assembly (goplan.PlanBuilder), field-shape classification
// (goplan.FieldShape), and section grouping (goplan.ComputeGroups).
//
// The split tracks two kinds of consumer:
//
//   - Plan producers import goplan (the front-end toolkit): the marshallgen
//     (go/ast) and marshallreflect (reflect) front-ends classify a DTO's fields
//     and drive goplan.PlanBuilder to assemble a *Plan.
//   - Plan consumers import this model alone, without the toolkit — e.g. the
//     ClickHouse readback generator and codegen WrapperEmitterI implementations
//     (the facts wrapper). Merging the packages would force these onto the
//     grammar / builder / grouping machinery they never use.
//
// Stability: this model is the broad, frozen surface; goplan's surface carries
// a narrower promise — see goplan's package doc.
package mappingplan

import (
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/membership"
)

// Plan is the schema-agnostic model of one DTO. It is produced by a front-end
// through goplan.PlanBuilder — marshallgen.ParsePlan (go/ast) or
// marshallreflect.PlanFor (reflect) — and consumed by the back-ends:
// marshallgen.EmitPlan, the marshallreflect runtime codec, and the ClickHouse
// readback generator.
//
// The fields are exported so goplan.PlanBuilder can assemble the value and so
// consumers can inspect it read-only; a Plan is not meant to be hand-built in
// production. A test fixture may construct one directly, but every PlainCol /
// TaggedField must then carry a Canonical type — the derived views (GoType,
// IsSlice, IsRoaring) panic on a nil canonical (see PlainCol.GoType).
type Plan struct {
	InputPath    string
	PackageName  string
	KindType     string // Go struct type name, e.g. "M1Sample"
	KindName     string // entity-level kind tag from the `_` field, e.g. "m1Sample"
	PlainCols    []PlainCol
	Fields       []TaggedField
	ExtraImports []string // additional Go import specs needed by cross-package named scalar markers
}

// HasNonConstField reports whether the plan declares at least one
// non-const tagged field. It is the exact condition under which the
// generated codec uses the eb package (the FillFromArrow occurrence /
// carrier-count checks) — a
// plain-only or const-only DTO has none, so eb must not be imported.
// Both marshallgen (core import gating) and codegen wrappers (deciding
// whether to supply eb themselves) read this so they cannot disagree.
func (p *Plan) HasNonConstField() bool {
	for i := range p.Fields {
		if !p.Fields[i].IsConst {
			return true
		}
	}
	return false
}

// PlainCol describes one fact-row plain column wired from a Go field
// via an empty-membership `lw:` tag (e.g. `Id uint64 `+"`lw:\",id\"`"+`).
// Plain columns route to physical row columns (id / ts / naturalKey /
// expiresAt) — fixed by the schema, distinct from tagged-value
// sections. Emitted in DTO declaration order.
type PlainCol struct {
	Column  string // wire column name: id / ts / naturalKey / expiresAt
	GoField string // matching DTO struct field name

	// Canonical is the authoritative leeway canonical type for this column's
	// value — the single source of truth. The Go-facing type is derived from
	// it on demand by GoType(), never stored. Plain columns are always scalar.
	Canonical canonicaltypes.PrimitiveAstNodeI

	// GoMarkerType is the as-written named scalar Go type (e.g. "MyID",
	// "time.Duration"), or "" when the DTO field uses the plain GoType() directly.
	GoMarkerType string
}

// GoType returns the plain column's Go type in source form (e.g. "uint64",
// "time.Time", "[]byte"), derived from Canonical — the single source of truth.
func (p PlainCol) GoType() string {
	goType, _, _, err := DeriveGoShape(p.Canonical)
	if err != nil {
		panic("mappingplan: PlainCol.GoType on a column with no canonical type — corrupt plan: " + err.Error())
	}
	return goType
}

// MembershipChannel selects one of the leeway membership channels the
// DML exposes via AddMembership*P. Per ADR-0008 D3, every lw:-tagged
// field selects one channel; the section-level uniformity invariant
// (one channel per section) holds across all channels.
//
// All eight channels are implemented (ADR-0008 D3, Cut-2 complete): the
// four "simple" channels — LowCardRef (the default), LowCardVerbatim,
// HighCardRef, HighCardVerbatim — plus the four carrier channels —
// MixedLowCardRef, MixedLowCardVerbatim, and the two parametrized
// channels — which pair a value field with a marshalltypes carrier
// sibling (UsesCarrier reports true).
//
// Naming: a "mixed" channel pairs a low-card membership identity (a uint64
// id or a verbatim []byte name) with a high-card per-row params blob. The
// leeway DML protocol exposes no high-card-identity mixed method, so
// MixedLowCardRef and MixedLowCardVerbatim are the only mixed channels;
// high-card identities are reached via HighCardRef / HighCardVerbatim (no
// params) or HighCardRefParametrized (opaque params-only). There is
// deliberately no MixedHighCard* channel.
//
// The default (zero value) is MembershipChannelLowCardRef so existing
// DTOs without a channel flag continue to compile.
type MembershipChannel uint8

const (
	// MembershipChannelLowCardRef is the default channel: a uint64
	// membership id resolved via the wrapper / lookup registry, emitted
	// via AddMembershipLowCardRefP.
	MembershipChannelLowCardRef MembershipChannel = iota
	// MembershipChannelLowCardVerbatim embeds the lw: tag's literal
	// []byte name on the wire via AddMembershipLowCardVerbatimP. The
	// `,verbatim` flag is the original spelling; `,lowCardVerbatim` is
	// the explicit alias added by ADR-0008.
	MembershipChannelLowCardVerbatim
	// MembershipChannelHighCardRef mirrors LowCardRef on the high-card
	// channel: AddMembershipHighCardRefP(uint64).
	MembershipChannelHighCardRef
	// MembershipChannelHighCardVerbatim mirrors LowCardVerbatim on the
	// high-card channel: AddMembershipHighCardVerbatimP([]byte).
	MembershipChannelHighCardVerbatim
	// MembershipChannelMixedLowCardRef is the first Cut-2 channel
	// (ADR-0008 D3 Cut-2 update): AddMembershipMixedLowCardRefP(id uint64,
	// params []byte). Both the id and the params are per-row carrier data
	// (a marshalltypes.MixedLowCardRef sibling field), not a registry
	// lookup — so NeedsKindVar is false. UsesCarrier reports true.
	MembershipChannelMixedLowCardRef
	// MembershipChannelMixedLowCardVerbatim is the verbatim sibling:
	// AddMembershipMixedLowCardVerbatimP(name []byte, params []byte). The
	// membership label is embedded literally (a marshalltypes.MixedLowCardVerbatim
	// carrier's []byte Name) rather than a uint64 id, but the carrier /
	// one-membership-per-section dispatch model is identical to MixedLowCardRef.
	MembershipChannelMixedLowCardVerbatim
	// MembershipChannelLowCardRefParametrized and …HighCardRefParametrized
	// are the Cut-2 parametrized channels: AddMembership<X>RefParametrizedP(blob
	// []byte). The whole membership identity is an opaque per-row params blob
	// (a marshalltypes.Parametrized carrier — no separate id/name field), so
	// the read is a single Seq[[]byte] rather than the mixed channels' Seq2.
	// CarrierValueField is "" for both, which discriminates them from the
	// mixed channels everywhere the codec branches.
	MembershipChannelLowCardRefParametrized
	MembershipChannelHighCardRefParametrized
)

// The three carriage axes of a membership channel (ADR-0072 plane D). The flat
// MembershipChannel enum stays the dispatch key; these make the product it
// encodes — cardinality × identity × params — first-class and queryable. The
// realized eight channels are a sparse subset of the grid, validated below.

// ChannelCardinalityE is the dictionary-cardinality axis: Low (dictionary-
// encodable) or High.
type ChannelCardinalityE uint8

const (
	ChannelCardinalityLow ChannelCardinalityE = iota
	ChannelCardinalityHigh
)

// ChannelIdentityE is the identity-encoding axis. It aliases the shared
// membership.IdentityEncoding (ADR-0072 Open question 3): Ref resolves a
// registry uint64 id; Verbatim embeds the literal lw: name as []byte; the three
// PerRow encodings carry the identity as per-row carrier data — PerRowId a
// uint64 id, PerRowName a []byte name, PerRowBlob an opaque params blob. The
// five-way split makes the axis bijective with the realized channels, so
// CarrierValueField / CarrierValueIsBytes derive from it rather than from
// separate descriptor fields. Channels never use the IdentityNone zero value.
type ChannelIdentityE = membership.IdentityEncoding //boxer:lint disable=CS008 reason="deliberate re-export alias of the shared membership.IdentityEncoding (ADR-0072 OQ3); keeps ChannelIdentityE and the ChannelIdentity* constants assignable across the membership boundary — the textbook re-export use of a type alias"

const (
	ChannelIdentityRef        = membership.IdentityRef
	ChannelIdentityVerbatim   = membership.IdentityVerbatim
	ChannelIdentityPerRowId   = membership.IdentityPerRowId
	ChannelIdentityPerRowName = membership.IdentityPerRowName
	ChannelIdentityPerRowBlob = membership.IdentityPerRowBlob
)

// channelDescriptor is the single per-channel fact row. Every accessor
// method on MembershipChannel reads exactly one field from here — adding
// a channel is one new table entry, not an edit to N parallel switches.
// This table is also the de-facto registry coupling the schema-agnostic
// model to the leeway runtime's method-naming convention (the DML's
// AddMembership<addMethodSuffix>P, the RA's GetMembValue<…> accessors,
// and the marshalltypes carrier struct + field names).
type channelDescriptor struct {
	// flag is the lw: tag spelling (String). "" for the default LowCardRef.
	flag string
	// addMethodSuffix is the DML AddMembership<Suffix>P / RA GetMembValue<Suffix> suffix.
	addMethodSuffix string
	// carrierType is the marshalltypes carrier struct name a carrier channel pairs with.
	carrierType string
	// carrierReadSuffix is the RA combined-accessor suffix (GetMembValue<Suffix>) for carriers.
	carrierReadSuffix string
	// carrierSeq2Types is the iter.Seq2 element-type list for a mixed channel's combined read.
	carrierSeq2Types string
	// readIterElemType is the source-form element type of the read-side membership iterator.
	readIterElemType string
	// usesCarrier marks the mixed / parametrized channels (membership identity is per-row carrier data).
	usesCarrier bool
	// embedsLiteralName marks channels whose wire identity is the literal lw: name as []byte.
	embedsLiteralName bool
	// needsKindVar marks ref channels that require a package-level kindXxx resolved id symbol.
	needsKindVar bool

	// The three ADR-0072 carriage axes, made explicit (plane D). The enum value
	// stays the dispatch key; these summarise its product. validateChannelTable
	// asserts they cannot drift from the behavioural fields above.
	cardinality ChannelCardinalityE
	identity    ChannelIdentityE
	hasParams   bool
}

// channelTable is keyed by the MembershipChannel constant, so reordering the
// constants cannot misalign a row. Keep one entry per channel.
var channelTable = [...]channelDescriptor{
	MembershipChannelLowCardRef:              {flag: "", addMethodSuffix: "LowCardRef", readIterElemType: "uint64", needsKindVar: true, cardinality: ChannelCardinalityLow, identity: ChannelIdentityRef},
	MembershipChannelLowCardVerbatim:         {flag: "lowCardVerbatim", addMethodSuffix: "LowCardVerbatim", readIterElemType: "[]byte", embedsLiteralName: true, cardinality: ChannelCardinalityLow, identity: ChannelIdentityVerbatim},
	MembershipChannelHighCardRef:             {flag: "highCardRef", addMethodSuffix: "HighCardRef", readIterElemType: "uint64", needsKindVar: true, cardinality: ChannelCardinalityHigh, identity: ChannelIdentityRef},
	MembershipChannelHighCardVerbatim:        {flag: "highCardVerbatim", addMethodSuffix: "HighCardVerbatim", readIterElemType: "[]byte", embedsLiteralName: true, cardinality: ChannelCardinalityHigh, identity: ChannelIdentityVerbatim},
	MembershipChannelMixedLowCardRef:         {flag: "mixedLowCardRef", addMethodSuffix: "MixedLowCardRef", carrierType: "MixedLowCardRef", carrierReadSuffix: "LowCardRefHighCardParams", carrierSeq2Types: "uint64, []byte", readIterElemType: "[]byte", usesCarrier: true, cardinality: ChannelCardinalityLow, identity: ChannelIdentityPerRowId, hasParams: true},
	MembershipChannelMixedLowCardVerbatim:    {flag: "mixedLowCardVerbatim", addMethodSuffix: "MixedLowCardVerbatim", carrierType: "MixedLowCardVerbatim", carrierReadSuffix: "LowCardVerbatimHighCardParams", carrierSeq2Types: "[]byte, []byte", readIterElemType: "[]byte", usesCarrier: true, cardinality: ChannelCardinalityLow, identity: ChannelIdentityPerRowName, hasParams: true},
	MembershipChannelLowCardRefParametrized:  {flag: "lowCardRefParametrized", addMethodSuffix: "LowCardRefParametrized", carrierType: "Parametrized", carrierReadSuffix: "LowCardRefParametrized", readIterElemType: "[]byte", usesCarrier: true, cardinality: ChannelCardinalityLow, identity: ChannelIdentityPerRowBlob, hasParams: true},
	MembershipChannelHighCardRefParametrized: {flag: "highCardRefParametrized", addMethodSuffix: "HighCardRefParametrized", carrierType: "Parametrized", carrierReadSuffix: "HighCardRefParametrized", readIterElemType: "[]byte", usesCarrier: true, cardinality: ChannelCardinalityHigh, identity: ChannelIdentityPerRowBlob, hasParams: true},
}

// desc returns the channel's descriptor row, or the zero descriptor for an
// out-of-range value (no real enum value lands there; the zero row keeps the
// accessors total).
func (c MembershipChannel) desc() channelDescriptor {
	if int(c) >= 0 && int(c) < len(channelTable) {
		return channelTable[c]
	}
	return channelDescriptor{}
}

// String returns the lw: flag spelling for this channel. The default
// (LowCardRef) returns "" because it requires no flag in a tag; an
// out-of-range value returns "unknown".
func (c MembershipChannel) String() string {
	if int(c) < 0 || int(c) >= len(channelTable) {
		return "unknown"
	}
	return channelTable[c].flag
}

// UsesCarrier reports whether the channel carries its membership identity
// as per-row sibling data (a marshalltypes carrier struct) rather than a
// registry id or a literal lw: name. True for the mixed / parametrized
// channels; a field on such a channel pairs with a carrier field sharing
// its (membership, section) and emits/decodes the membership-side data
// from that carrier. False for the four Cut-1 channels.
func (c MembershipChannel) UsesCarrier() bool { return c.desc().usesCarrier }

// CarrierTypeName returns the marshalltypes carrier struct name a field on
// this channel must pair with (e.g. "MixedLowCardRef"), or "" for channels
// that take no carrier. Used by the front-ends to check that a field's
// channel flag and its sibling carrier's Go type agree.
func (c MembershipChannel) CarrierTypeName() string { return c.desc().carrierType }

// CarrierReadMethodSuffix returns the read-side combined-accessor suffix
// for a carrier channel: the readaccess runtime exposes
// GetMembValue<Suffix> returning an iter.Seq2 that yields the per-row
// membership data (id/name + params) together. "" for non-carrier channels.
func (c MembershipChannel) CarrierReadMethodSuffix() string { return c.desc().carrierReadSuffix }

// CarrierReadSeq2Types returns the comma-separated iter.Seq2 element types
// the carrier channel's combined read accessor yields — e.g. "uint64, []byte"
// for mixedLowCardRef (an id and a params blob). "" for non-carrier channels.
func (c MembershipChannel) CarrierReadSeq2Types() string { return c.desc().carrierSeq2Types }

// CarrierValueField returns the carrier struct field holding the membership
// value for this channel — "Id" (uint64) for mixedLowCardRef, "Name"
// ([]byte) for mixedLowCardVerbatim. "" for non-carrier channels. The
// Params field name is uniform ("Params") across carriers.
func (c MembershipChannel) CarrierValueField() string {
	switch c.desc().identity {
	case ChannelIdentityPerRowId:
		return "Id"
	case ChannelIdentityPerRowName:
		return "Name"
	default:
		return ""
	}
}

// CarrierValueIsBytes reports whether the carrier's membership-value field
// is a []byte (needing a defensive copy out of the Arrow buffer on read)
// rather than a scalar id. True for mixedLowCardVerbatim.
func (c MembershipChannel) CarrierValueIsBytes() bool {
	return c.desc().identity == ChannelIdentityPerRowName
}

// EmbedsLiteralName reports whether the channel's wire identity is the
// literal lw: membership name as []byte rather than a uint64 id from
// the lookup registry. True for LowCardVerbatim and HighCardVerbatim.
func (c MembershipChannel) EmbedsLiteralName() bool { return c.desc().embedsLiteralName }

// NeedsKindVar reports whether emitted code requires a package-level
// kindXxx symbol holding the resolved uint64 membership id for this
// channel. True for the ref channels (LowCardRef, HighCardRef); false
// for the verbatim channels, which embed a []byte name directly on the
// wire.
func (c MembershipChannel) NeedsKindVar() bool { return c.desc().needsKindVar }

// ReadIterElemType returns the source-form Go element type yielded by
// the read-side `GetMembValue<Suffix>` iterator for this channel.
// Used by the emitter to declare the right `iter.Seq[T]` type in the
// generated <Sec>MembsReadI interface.
func (c MembershipChannel) ReadIterElemType() string { return c.desc().readIterElemType }

// AddMethodSuffix returns the suffix used on the DML's per-channel
// AddMembership<Suffix>P method names (e.g. "LowCardRef" →
// "AddMembershipLowCardRefP"). The suffix also matches the prefix of
// the read-side `GetMembValue<Suffix>` accessor on the readaccess
// runtime.
func (c MembershipChannel) AddMethodSuffix() string { return c.desc().addMethodSuffix }

// Cardinality / Identity / HasParams expose the channel's three ADR-0072
// carriage axes (plane D) as a queryable product. They are documentation, not
// dispatch: most behavioural branches switch the flat enum via the denormalised
// UsesCarrier / EmbedsLiteralName / NeedsKindVar booleans (each equivalent to
// one Identity value), and these accessors are otherwise read only by
// TestChannelTableAxes. The identity axis is now bijective (PerRowId /
// PerRowName / PerRowBlob), so CarrierValueField and CarrierValueIsBytes already
// derive from Identity; routing the remaining dispatch through the axes is now
// possible but deferred (the denormalised booleans stay the dispatch key). They
// answer "where on the product grid is this channel" for humans and
// schema/playground tooling.
func (c MembershipChannel) Cardinality() ChannelCardinalityE { return c.desc().cardinality }
func (c MembershipChannel) Identity() ChannelIdentityE       { return c.desc().identity }
func (c MembershipChannel) HasParams() bool                  { return c.desc().hasParams }

// validateChannelTable asserts the carriage-axis fields stay consistent with
// the behavioural dispatch fields they summarise, so the ADR-0072 product and
// the method-dispatch facts cannot drift as channels are added. A static-table
// invariant check (see TestChannelTableAxes), not a runtime path.
func validateChannelTable() (err error) {
	for i := range channelTable {
		if err = validateChannelDescriptor(MembershipChannel(i).String(), channelTable[i]); err != nil {
			return
		}
	}
	return nil
}

// validateChannelDescriptor asserts one descriptor row is self-consistent:
// its carriage axes match the behavioural dispatch booleans, and the de-facto
// runtime-coupling fields (the method-name suffixes + carrier type/Seq2 list,
// which name the DML's AddMembership<…>P and the RA's GetMembValue<…>) are
// populated consistently with the channel class. The latter is what catches a
// new or mis-edited row that forgets / typos a coupling field: it then fails at
// load instead of silently naming a method that does not exist — which would
// otherwise stay latent for any channel no codec exercises yet (the carrier
// channels have no in-tree codec consumer). Split out from validateChannelTable
// so the per-row contract is unit-testable against deliberately-broken rows.
func validateChannelDescriptor(name string, d channelDescriptor) (err error) {
	if (d.identity == ChannelIdentityRef) != d.needsKindVar {
		return eb.Build().Str("channel", name).Errorf("identity=Ref must match needsKindVar")
	}
	if (d.identity == ChannelIdentityVerbatim) != d.embedsLiteralName {
		return eb.Build().Str("channel", name).Errorf("identity=Verbatim must match embedsLiteralName")
	}
	carrier := d.identity.HasParams()
	if carrier != d.usesCarrier {
		return eb.Build().Str("channel", name).Errorf("a per-row identity must match usesCarrier")
	}
	if carrier != d.hasParams {
		return eb.Build().Str("channel", name).Errorf("hasParams must match the per-row (carrier) identity")
	}
	// Coupling fields. Every channel names a write + read method; only carrier
	// channels name a carrier type + combined read accessor; only mixed
	// carriers (a per-row id/name value beside params) read via a Seq2, while
	// the parametrized carriers (params-only) read via a plain Seq.
	if d.addMethodSuffix == "" {
		return eb.Build().Str("channel", name).Errorf("addMethodSuffix must be non-empty")
	}
	if d.readIterElemType == "" {
		return eb.Build().Str("channel", name).Errorf("readIterElemType must be non-empty")
	}
	if (d.carrierType != "") != carrier {
		return eb.Build().Str("channel", name).Errorf("carrierType must be set iff the channel uses a carrier")
	}
	if (d.carrierReadSuffix != "") != carrier {
		return eb.Build().Str("channel", name).Errorf("carrierReadSuffix must be set iff the channel uses a carrier")
	}
	mixed := d.identity == ChannelIdentityPerRowId || d.identity == ChannelIdentityPerRowName
	if (d.carrierSeq2Types != "") != mixed {
		return eb.Build().Str("channel", name).Errorf("carrierSeq2Types must be set iff the channel is a mixed carrier")
	}
	return nil
}

// init fail-fasts if the static channelTable's carriage axes are inconsistent
// with its dispatch fields — a mis-edit is a programming error, caught at load
// for every importer rather than only under test.
func init() {
	if err := validateChannelTable(); err != nil {
		panic("mappingplan: inconsistent channelTable — " + err.Error())
	}
}

// FieldFlags carries the boolean opt-ins parsed from the lw: tag's
// trailing flag positions. They are orthogonal:
//
//   - Unit selects BeginAttributeSingle over BeginAttribute when
//     emitting the per-attribute value call. Meaningful on scalar
//     shapes (T, Option[T]).
//
//   - Channel selects one of the eight leeway membership channels.
//     Default is LowCardRef (uint64 id resolved via lookup). Each
//     channel has a matching `lw:` flag spelling — see
//     MembershipChannel.String. The historical `,verbatim` flag is
//     accepted as an alias for `,lowCardVerbatim`.
//
// Begin-shape combinations:
//
//	(none)   scalar → BeginAttribute(v)                       1×1
//	Unit     scalar → BeginAttributeSingle(v)                 1×1
//	(none)   multi  → BeginAttribute()+AddToContainer*N+End   1×N
//
// Unit on a multi shape is rejected by ParsePlan. (The former
// `,explode` flag — one attribute per element, the N×1 shapes — was
// removed by ADR-0113 D1; the nested `[]Attr` section is the
// per-element spelling.) Channel is orthogonal to the above and may
// combine with any. All fields targeting the same section must agree
// on the Channel — mixed-channel sections rejected because the
// read-side dispatch iterator type differs per channel.
type FieldFlags struct {
	Unit    bool
	Channel MembershipChannel

	// HasConst signals that `,const=<value>` appeared in the lw: tag.
	// Combined with the field being a `_` blank identifier, this
	// produces a TaggedField with IsConst=true and ConstValue set.
	// Non-`_` fields carrying HasConst are rejected by the parser.
	HasConst   bool
	ConstValue string

	// CanonicalType is the optional `,ct=<canonical>` override: a leeway
	// canonical-type string (e.g. "v" IPv4, "w" IPv6, "vc" IPv4-CIDR) that
	// replaces the canonical the front-end derives from the field's Go type.
	// The override must reproduce the field's Go/wire shape — PlanBuilder
	// rejects one that would reshape it — so it only relabels (e.g. a [4]byte
	// field as IPv4) without changing the bytes. "" when absent.
	CanonicalType string
}

// AttrCardinalityE is the attributes-per-row multiplicity of a tuple-family
// (nested) section — how many attributes one row emits into the section. It is
// carried on every value TaggedField of a nested section (TupleCardinality) in
// identical copies. The zero value is Many, which is exactly today's
// dynamic-membership tuple (`[]X`) and every plan built before nested sections
// existed, so introducing the axis is backward-compatible.
type AttrCardinalityE uint8

const (
	// AttrCardinalityMany is the `[]X` shape: N attributes per row, in slice
	// order (the ADR-0103 dynamic-membership tuple). Zero value.
	AttrCardinalityMany AttrCardinalityE = iota
	// AttrCardinalityOne is the `X` shape: exactly one attribute per row.
	AttrCardinalityOne
	// AttrCardinalityOptional is the `option.Option[X]` / `*X` shape: zero or
	// one attribute per row (absent ⇒ zero attributes, the splice).
	AttrCardinalityOptional
)

// TaggedField is one DTO field (or constant) bound to a leeway
// membership via an lw: tag.
type TaggedField struct {
	GoFieldName string // DTO struct field name; "" when IsConst is true

	IsOption bool // option.Option[T] wrapper — Option[[]byte] uses the scalar-blob lane

	// Canonical is the authoritative leeway canonical type the field's value
	// maps to — the single source of truth for the value type. The Go-facing
	// forms (GoType / IsSlice / IsRoaring) are derived from it on demand by the
	// methods below, never stored. nil for const fields (GoType() → "string").
	Canonical canonicaltypes.PrimitiveAstNodeI

	LWMembership string // first comma-segment of the lw: tag
	LWSection    string // second comma-segment ("" if author omitted; section[:column])
	LWColumn     string // sub-column suffix after ':' (e.g. "beginIncl" / "endExcl") or ""

	Flags FieldFlags // trailing comma-separated flag tokens (unit / channel / const= / ct=)

	// IsConst marks fields that emit a fixed string value on every row
	// rather than reading from a Go DTO field. Declared on `_` blank-
	// identifier fields with `lw:"<membership>,<section>,const=<value>"`.
	// Constant values are string-typed only; section must accept
	// strings (symbol / symbolArray / text / textArray / stringArray).
	IsConst    bool
	ConstValue string

	// CarrierField / CarrierType wire a mixed / parametrized value field
	// (Flags.Channel.UsesCarrier()) to its sibling carrier — the Go field
	// name and the marshalltypes struct name (e.g. "MixedLowCardRef").
	// PlanBuilder.Finish resolves them from the carrier field declared on
	// the same (membership, section). The codec reads the membership-side
	// data (id / params) from this carrier per row. Both are "" for the
	// Cut-1 channels.
	CarrierField string
	CarrierType  string

	// TupleField / TupleStructType / TupleMemberships wire a sub-column field
	// of a dynamic-membership tuple section (ADR-0103, extended by ADR-0109):
	// the DTO declares one slice-of-struct field (`Texts []LabeledText` with
	// `lw:"text"`) whose elements each emit one attribute carrying one or more
	// memberships. TupleField names that outer DTO field, TupleStructType the
	// element struct type (the codegen front-end renders `[][]<T>` SoA columns
	// from it), and TupleMemberships lists the element's `@membership` fields —
	// each an id-or-name value on a verbatim / ref channel (ADR-0109 (a)+(b)),
	// in declaration order. GoFieldName then names a value field INSIDE the
	// element struct. All sub-fields of one tuple carry identical copies (set
	// by PlanBuilder.AddTupleSliceField); LWMembership is "" — the memberships
	// are per-element data, not a static tag. All are zero for non-tuple fields.
	TupleField       string
	TupleStructType  string
	TupleMemberships []TupleMembership

	// TupleParamsField names the element field holding the parameters of
	// the attribute's one mixed-channel membership (ADR-0326 §SD1). "" when
	// the element carries none. All sub-fields of one tuple carry identical
	// copies.
	TupleParamsField string
	// TupleParamsGoType is that field's Go type: "[]uint64", encoded by
	// membership.EncodeParams on write and decoded by membership.DecodeParams
	// on read, or "string" / "[]byte", written and read as the blob itself.
	TupleParamsGoType string

	// TupleValueless marks the one field a tuple records when its element
	// declares no value field (ADR-0326 §SD3): the section has no value
	// column, every element emits BeginAttribute() with no argument, and
	// GoFieldName / LWColumn are "". The field carries the tuple's
	// metadata (TupleField, TupleMemberships, ...) so the section groups
	// like any other tuple section.
	TupleValueless bool

	// TupleCardinality is the attributes-per-row multiplicity of the tuple
	// section this field belongs to: Many (`[]X`, the dynamic-membership
	// tuple), One (`X`), or Optional (`option.Option[X]` / `*X`). The zero
	// value Many covers every dynamic-membership tuple and every plan built
	// before nested sections existed, so the field is additive. When
	// TupleMemberships is empty the section carries a single STATIC membership
	// (read from the section's LWMembership / Flags.Channel like a flat
	// section) rather than per-element `@membership` fields — this is the
	// nested-section (non-dynamic) case. All sub-fields of one tuple carry
	// identical copies.
	TupleCardinality AttrCardinalityE

	// TupleOptionalPtr is true when an AttrCardinalityOptional nested section
	// was declared as `*S` rather than `option.Option[S]`.
	TupleOptionalPtr bool

	// GoMarkerType is the as-written lw.* value marker or named scalar Go type
	// (e.g. "lw.IPv4", "lw.Single[uint64]", "Status", "time.Duration"), or ""
	// when the DTO field uses GoType() directly.
	GoMarkerType string
}

// TupleMembership describes one `@membership` field of a dynamic-membership
// tuple element (ADR-0109). An element may declare more than one — repeated
// fixed fields and/or one repeated (slice) field per channel — so each
// attribute carries several memberships (`membership-card > 1`), possibly on
// heterogeneous channels.
type TupleMembership struct {
	// GoField is the element struct field holding the membership value(s).
	GoField string
	// GoType is the (element) Go type: "uint64" for a ref channel (the id is
	// carried directly, no lookup), "string" or "[]byte" for a verbatim channel
	// (the literal name is embedded on the wire). For a repeated field it is the
	// slice element type.
	GoType string
	// Channel is one of the four simple channels — LowCardRef / HighCardRef
	// (ref, uint64 id) or LowCardVerbatim / HighCardVerbatim (verbatim, name)
	// — or a mixed channel, MixedLowCardRef / MixedLowCardVerbatim, whose
	// parameters the element carries in its TupleParamsField (ADR-0326
	// §SD1). The parametrized channels are rejected (AddTupleSliceField):
	// their whole identity is an opaque blob.
	Channel MembershipChannel
	// IsSlice is true for a repeated `@membership` field (`[]T`): one
	// AddMembership<Channel>P call per slice element, in slice order. A slice
	// field is the sole membership on its channel (ADR-0109 D3).
	IsSlice bool
	// MarkerGoType is the as-written lw.* membership marker type (e.g. "lw.Ref",
	// "lw.Verbatim"), or "" for a plain `@membership` field whose Go type is
	// GoType directly. The codegen codec bridges the newtype — uint64(x) on
	// write, lw.Ref(v) on read; the reflect codec ignores it (it converts off the
	// live reflect.Type). For a repeated field it is the slice ELEMENT marker.
	MarkerGoType string
}

// GoType returns the field's value type in Go source form (e.g. "uint64",
// "string", "[]byte", "[16]byte", "time.Time", "*roaring.Bitmap"), derived
// from Canonical via the single canonical→Go rule (DeriveGoShape) — the inner
// element type for []T / Option[T]. Const fields are always "string". Canonical
// is the plan's source of truth; this is a derived view, never stored.
func (f TaggedField) GoType() string {
	if f.IsConst {
		return "string"
	}
	if f.TupleValueless {
		return "" // a value-less tuple's marker field holds no value
	}
	goType, _, _, err := DeriveGoShape(f.Canonical)
	if err != nil {
		panic("mappingplan: TaggedField.GoType on a field with no canonical type — corrupt plan (PlanBuilder validates this at AddField): " + err.Error())
	}
	return goType
}

// IsSlice reports whether the field's value is a top-level []T element-slice
// (the canonical HomogenousArray modifier). Derived from Canonical; false for
// const / nil-canonical fields.
func (f TaggedField) IsSlice() bool {
	if f.Canonical == nil {
		return false
	}
	mod, _ := canonicaltypes.GetScalarModifier(f.Canonical)
	return mod == canonicaltypes.ScalarModifierHomogenousArray
}

// IsRoaring reports whether the field's value is a *roaring.Bitmap (the
// canonical Set modifier). Derived from Canonical; false for const / nil.
func (f TaggedField) IsRoaring() bool {
	if f.Canonical == nil {
		return false
	}
	mod, _ := canonicaltypes.GetScalarModifier(f.Canonical)
	return mod == canonicaltypes.ScalarModifierSet
}

// IsMulti reports whether the field emits multiple values (a []T container or
// a roaring set) rather than a single scalar attribute.
func (f TaggedField) IsMulti() bool {
	return f.IsSlice() || f.IsRoaring()
}

// KindVar returns the package-level identifier holding the resolved
// membership id for this field. Wrapper code (FactsWrapper /
// NoOpWrapper) declares the symbol — facts target as a var assigned
// from vdd in init(), anchor target as a const in declaration order.
// The generated BuildEntities references it by name. Multi-sub-column
// sections share a single KindVar per membership.
//
// The identifier is keyed on LWMembership for every field shape: the
// symbol semantically is the membership's id, and membership names are
// schema-global — so kind vars stay unique when several kinds sharing Go
// field names (Amount, Owner, …) are generated into one package (the
// ADR-0100 store generator emits one codec per component into the
// store's package). Several consts on one membership share a single
// symbol; PlanBuilder.Finish still rejects a const and a value field
// sharing one ref-channel membership (one membership, one meaning).
// Channels that do not consult the registry (Verbatim and Parametrized
// non-mixed) return "" — no kindXxx is declared.
func (f TaggedField) KindVar() string {
	if !f.ResolvesMembershipId() {
		return ""
	}
	return "kind" + UpperFirst(f.LWMembership)
}

// ResolvesMembershipId reports whether the field's static membership is
// a registry id the emitted code holds in a kindXxx symbol: a ref
// channel, or a static nested section on the mixed ref channel, whose id
// comes from the tag while the element carries the parameters (ADR-0326
// §SD1). A carrier-paired flat field takes its id from the carrier row,
// and a dynamic tuple from its elements, so neither resolves one.
func (f TaggedField) ResolvesMembershipId() bool {
	if len(f.TupleMemberships) > 0 {
		return false
	}
	if f.Flags.Channel.NeedsKindVar() {
		return true
	}
	return f.Flags.Channel == MembershipChannelMixedLowCardRef && f.TupleParamsField != ""
}

// Section returns the trusted section name from the lw: tag — the
// PascalCase seed for the DML's GetSection<X>() getter. The lw: string
// is trusted verbatim; the Go compiler verifies the resulting call.
func (f TaggedField) Section() string { return f.LWSection }
