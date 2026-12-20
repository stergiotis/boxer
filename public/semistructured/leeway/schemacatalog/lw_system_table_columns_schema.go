// Package schemacatalog defines leeway's self-describing schema catalog
// (`systemTableColumns`) and its generated Arrow DML writer, extracted out of
// leeway/common so leeway/common stays free of Apache Arrow dependencies.
package schemacatalog

import (
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	easp "github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
)

const SystemTableColumnsTableRowConfig = common.TableRowConfigMultiAttributesPerRow

func GetSystemTableColumnsManipulator() (manip *common.TableManipulator, err error) {
	manip, err = common.NewTableManipulator()
	if err != nil {
		err = eh.Errorf("unable to create table manipulator: %w", err)
		return
	}
	manip.SetTableName("systemTableColumns")
	manip.SetTableComment("Leeway schema catalog: one entity per physical column of a described table")
	LoadSystemTableColumnsSchema(manip)
	return
}

func LoadSystemTableColumnsSchema(manip common.TableManipulatorFluidI) {
	membershipSpec := []common.MembershipSpecE{
		common.MembershipSpecLowCardRef,
		common.MembershipSpecHighCardRef,
		common.MembershipSpecMixedLowCardRefHighCardParameters,
	}
	{ // plain values
		manip.PlainValueColumn(common.PlainItemTypeEntityId, "tableHash", ctabb.U64).
			AddColumnEncodingHints(easp.AspectDeltaEncoding, easp.AspectLightGeneralCompression)
		manip.PlainValueColumn(common.PlainItemTypeEntityId, "columnIndex", ctabb.U64).
			AddColumnEncodingHints(easp.AspectDeltaEncoding, easp.AspectLightGeneralCompression)
		manip.PlainValueColumn(common.PlainItemTypeEntityRouting, "tableName", ctabb.S).
			AddColumnEncodingHints(easp.AspectInterRecordLowCardinality, easp.AspectLightGeneralCompression)
	}
	{ // symbol section — low-cardinality categorical column metadata
		sec := manip.TaggedValueSection("symbol").
			SectionStreamingGroup("meta").
			AddSectionMembership(membershipSpec...)
		sec.TaggedValueColumn("value", ctabb.S).
			AddColumnValueSemantics(valueaspects.AspectCanonicalizedValue).
			AddColumnEncodingHints(easp.AspectInterRecordLowCardinality,
				easp.AspectIntraRecordLowCardinality,
				easp.AspectLightGeneralCompression)
	}
	{ // string section — variable-length string metadata
		sec := manip.TaggedValueSection("string").
			SectionStreamingGroup("meta").
			AddSectionMembership(membershipSpec...)
		sec.TaggedValueColumn("value", ctabb.S).
			AddColumnEncodingHints(easp.AspectLightGeneralCompression)
	}
	{ // u64 section — numeric metadata
		sec := manip.TaggedValueSection("u64").
			SectionStreamingGroup("meta").
			AddSectionMembership(membershipSpec...)
		sec.TaggedValueColumn("value", ctabb.U64).
			AddColumnEncodingHints(easp.AspectLightGeneralCompression)
	}
	{ // text section — aspect sets (one attribute per aspect in set)
		sec := manip.TaggedValueSection("text").
			SectionStreamingGroup("aspects").
			AddSectionMembership(membershipSpec...).
			AddSectionUseAspects(useaspects.AspectDocumentation)
		sec.TaggedValueColumn("value", ctabb.S).
			AddColumnEncodingHints(easp.AspectLightGeneralCompression)
	}
}
