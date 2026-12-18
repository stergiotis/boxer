// Package factsschema defines the boxer.facts leeway table per ADR-0026
// §SD6. Modelled after spinnaker.facts, whose schema lives in the
// boxerstaging tree that was not migrated into this repo (see
// doc/migration/2026-05-upstream-import.md) — the resemblance is
// provenance, not something readable from here:
// plain-value identity columns + per-canonical-type tagged-value sections
// in a single "data" streaming group, with foreignKey for cross-fact
// references. Fact "kind" is a membership (the vocabulary lives in
// [github.com/stergiotis/boxer/public/keelson/runtime/vocab]), so the same
// row can carry several kind memberships without schema duplication.
//
// No live ClickHouse interaction lives in this package — only the schema
// definition. Hosts that need an actual table execute the CREATE TABLE
// SQL emitted by the generated [factsschema/ddl] package (via
// `ddl.ComposeCreateTableSql`) against a live CH connection. The
// generated package bakes the column block at codegen time so no
// leeway pipeline runs at process startup.
package factsschema

import (
	"slices"
	"strings"

	runtimefacts "github.com/stergiotis/boxer/public/keelson/runtime/factsschema"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	easp "github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
)

// TableRowConfig mirrors spinnaker — multi-attributes-per-row encoding lets
// one fact carry several tagged values across sections without splitting
// into multiple physical rows.
const TableRowConfig = common.TableRowConfigMultiAttributesPerRow

// DatabaseName / TableName are compatibility re-exports of
// [github.com/stergiotis/boxer/public/keelson/runtime/factsschema].
const (
	DatabaseName = runtimefacts.DatabaseName
	TableName    = runtimefacts.TableName
)

// GetSchemaInManipulator returns a freshly-constructed TableManipulator with
// the boxer.facts schema loaded. Consumers proceed to BuildTableDesc plus
// the leeway DDL/DML/RA pipelines; the generated artefacts under dml/,
// ra/ and ddl/ are the runtime entrypoints. The codegen helpers at
// factsschema/codegen build those artefacts on demand.
func GetSchemaInManipulator() (manip *common.TableManipulator, err error) {
	manip, err = common.NewTableManipulator()
	if err != nil {
		err = eh.Errorf("factsschema: unable to create table manipulator: %w", err)
		return
	}
	manip.SetTableName(TableName)
	manip.SetTableComment("ADR-0026 §SD6 boxer.facts: app state, capability grants, and audit records as leeway memberships")
	LoadRuntimeFactsMapping(manip)
	return
}

// LoadRuntimeFactsMapping populates manip with the boxer.facts schema:
// the envelope, the foreignKey section and the data sections, in that
// order. Exposed separately so a composite mapping (a future host
// combining runtime facts with private columns) can extend without
// forking; a table of its own that wants only the facts sections, with an
// envelope of its own, calls LoadFactsDataSections (plan002 B0).
func LoadRuntimeFactsMapping(manip common.TableManipulatorFluidI) {
	LoadFactsEnvelope(manip)
	loadForeignKeySection(manip)
	LoadFactsDataSections(manip)
}

// LoadFactsEnvelope adds boxer.facts' plain columns: id, naturalKey, ts
// and expiresAt.
func LoadFactsEnvelope(manip common.TableManipulatorFluidI) {
	u64 := ctabb.U64
	bytes := ctabb.Y
	dt := ctabb.Z64

	// Plain values: per-row identity, observation timestamp, eviction
	// trigger. The runtime writes id + naturalKey at row insert; ts at
	// every write; expiresAt only when a TTL applies (grants, audit
	// retention).
	{
		manip.PlainValueColumn(common.PlainItemTypeEntityId, "id", u64).
			AddColumnEncodingHints(easp.AspectDeltaEncoding, easp.AspectLightGeneralCompression)
		manip.PlainValueColumn(common.PlainItemTypeEntityId, "naturalKey", bytes).
			AddColumnEncodingHints(easp.AspectLightGeneralCompression)
		manip.PlainValueColumn(common.PlainItemTypeEntityTimestamp, "ts", dt).
			AddColumnEncodingHints(easp.AspectDeltaEncoding, easp.AspectLightGeneralCompression)
		manip.PlainValueColumn(common.PlainItemTypeEntityLifecycle, "expiresAt", dt).
			AddColumnEncodingHints(easp.AspectLightGeneralCompression)
	}
}

// loadForeignKeySection adds boxer.facts' reference section.
func loadForeignKeySection(manip common.TableManipulatorFluidI) {
	ctId := ctabb.U64
	// Relation: cross-fact references — e.g., an audit fact's link to the
	// grant fact that authorised it, or a state-write's link back to the
	// grant for the persistence subject.
	{
		sec := manip.TaggedValueSection("foreignKey").
			AddSectionMembership(common.MembershipSpecLowCardRef).
			SectionStreamingGroup("foreignKey").
			AddSectionUseAspects(useaspects.AspectLinking)
		sec.TaggedValueColumn("value", ctId).
			AddColumnEncodingHints(easp.AspectLightGeneralCompression)
	}
}

// FactsMembershipSpecs is the spinnaker triple every facts data section
// accepts, so any tagged value can carry a low-cardinality name, a
// high-cardinality reference, or a mixed name + parameters address.
var FactsMembershipSpecs = []common.MembershipSpecE{
	common.MembershipSpecLowCardRef,
	common.MembershipSpecHighCardRef,
	common.MembershipSpecMixedLowCardRefHighCardParameters,
}

// LoadFactsDataSections adds boxer.facts' per-canonical-type data
// sections, all in the "data" streaming group, each accepting
// FactsMembershipSpecs and then extra. A table of its own built on them
// shares the facts sections' names, value types and codecs, and so their
// read surface; extra is how such a table carries a channel facts does
// not, as the journal's vault carries the verbatim path of a shredded
// document (plan002 B3).
func LoadFactsDataSections(manip common.TableManipulatorFluidI, extra ...common.MembershipSpecE) {
	u32 := ctabb.U32
	str := ctabb.S
	bytes := ctabb.Y
	dt := ctabb.Z64
	boolType := ctabb.B
	membershipSpec := append(slices.Clone(FactsMembershipSpecs), extra...)
	{
		strh := canonicaltypes.PromoteScalarPrim(str, canonicaltypes.ScalarModifierHomogenousArray)
		// text vs string: both are utf8 arrays, and before ADR-0168 §SD4 they
		// generated byte-identical columns — the section names claimed a
		// distinction nothing downstream could read. The split is now carried by
		// value semantics, and by a codec chosen for what each holds: prose has
		// redundancy worth ZSTD(12), machine-facing strings do not.
		{
			sec := manip.TaggedValueSection("textArray").
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("value", strh).
				AddColumnValueSemantics(valueaspects.AspectHumanReadable).
				AddColumnEncodingHints(easp.AspectHeavyGeneralCompression)
		}
		{
			sec := manip.TaggedValueSection("stringArray").
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("value", strh).
				AddColumnValueSemantics(valueaspects.AspectMachineReadable).
				AddColumnEncodingHints(easp.AspectLightGeneralCompression)
		}
		// symbol kept as scalar (interned/low-cardinality — 1-element-array
		// wrapping would defeat the inter-record low-cardinality encoding
		// that audit/grant rows rely on).
		{
			sec := manip.TaggedValueSection("symbol").
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("value", str).
				AddColumnValueSemantics(valueaspects.AspectCanonicalizedValue).
				AddColumnEncodingHints(easp.AspectInterRecordLowCardinality,
					easp.AspectIntraRecordLowCardinality,
					easp.AspectLightGeneralCompression)
		}
		{
			sec := manip.TaggedValueSection("symbolArray").
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("value", strh).
				AddColumnValueSemantics(valueaspects.AspectCanonicalizedValue).
				AddColumnEncodingHints(easp.AspectInterRecordLowCardinality,
					easp.AspectIntraRecordLowCardinality,
					easp.AspectLightGeneralCompression)
		}
		{
			sec := manip.TaggedValueSection("blobArray").
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("value", canonicaltypes.PromoteScalarPrim(bytes, canonicaltypes.ScalarModifierHomogenousArray)).
				AddColumnEncodingHints(easp.AspectLightGeneralCompression)
		}
		for _, ct := range []canonicaltypes.PrimitiveAstNodeI{
			ctabb.U8, ctabb.U16, ctabb.U32, ctabb.U64,
			ctabb.I8, ctabb.I16, ctabb.I32, ctabb.I64,
		} {
			name := strings.ToLower(ct.String())
			{
				cth := canonicaltypes.PromoteScalarPrim(ct, canonicaltypes.ScalarModifierHomogenousArray)
				sec := manip.TaggedValueSection(naming.StylableName(name + "Array")).
					SectionStreamingGroup("data").
					AddSectionMembership(membershipSpec...)
				sec.TaggedValueColumn("value", cth).
					AddColumnEncodingHints(easp.AspectLightGeneralCompression)
			}
			switch ct {
			case ctabb.U32, ctabb.U64:
				{
					ctm := canonicaltypes.PromoteScalarPrim(ct, canonicaltypes.ScalarModifierSet)
					sec := manip.TaggedValueSection(naming.StylableName(name + "Set")).
						SectionStreamingGroup("data").
						AddSectionMembership(membershipSpec...)
					sec.TaggedValueColumn("value", ctm).
						AddColumnEncodingHints(easp.AspectLightGeneralCompression)
				}
			}
		}
		for _, ct := range []canonicaltypes.PrimitiveAstNodeI{
			ctabb.F32, ctabb.F64,
		} {
			name := strings.ToLower(ct.String())
			{
				cth := canonicaltypes.PromoteScalarPrim(ct, canonicaltypes.ScalarModifierHomogenousArray)
				sec := manip.TaggedValueSection(naming.StylableName(name + "Array")).
					SectionStreamingGroup("data").
					AddSectionMembership(membershipSpec...)
				sec.TaggedValueColumn("value", cth).
					AddColumnEncodingHints(easp.AspectLightGeneralCompression, easp.AspectLightSlowlyChangingFloat)
			}
		}
		// u32Range: half-open integer range for grant validity windows.
		{
			sec := manip.TaggedValueSection("u32Range").
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("beginIncl", u32).
				AddColumnEncodingHints(easp.AspectLightGeneralCompression)
			sec.TaggedValueColumn("endExcl", u32).
				AddColumnEncodingHints(easp.AspectLightGeneralCompression)
		}
		{
			dth := canonicaltypes.PromoteScalarPrim(dt, canonicaltypes.ScalarModifierHomogenousArray)
			sec := manip.TaggedValueSection(naming.StylableName("timeArray")).
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("value", dth).
				AddColumnEncodingHints(easp.AspectLightGeneralCompression)
		}

		{
			sec := manip.TaggedValueSection(naming.StylableName("bool")).
				SectionStreamingGroup("data").
				AddSectionMembership(membershipSpec...)
			sec.TaggedValueColumn("value", boolType).
				AddColumnEncodingHints(easp.AspectLightGeneralCompression)
		}
	}
}

// LoadValuelessSections adds the three sections of a JSON value that has
// no value — null, {} and [] — which the lossless mode of the shredder
// (jsonshred) writes as attributes carrying only their path (plan002 B1).
// boxer.facts never loads them: a section there is a DDL change on every
// host's audit table.
func LoadValuelessSections(manip common.TableManipulatorFluidI, specs ...common.MembershipSpecE) {
	for _, name := range []naming.StylableName{"null", "emptyObject", "emptyArray"} {
		manip.TaggedValueSection(name).
			SectionStreamingGroup("data").
			AddSectionMembership(specs...)
	}
}
