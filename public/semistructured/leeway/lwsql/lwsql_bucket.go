package lwsql

import (
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
)

// TaggedSectionLanes holds the physical columns of one tagged section
// bucketed by lane kind and validated for section-level metadata consistency.
// Shared by AuditQueries and constructsql's static shape checker so both
// enforce identical parsing and lane-classification rules.
type TaggedSectionLanes struct {
	Display    string
	CoGroup    naming.Key
	Streaming  naming.Key
	UseAspects string

	ValueCount int
	ScalarVals []string
	ArrayVals  []string
	SetVals    []string
	LenLane    string
	CardLane   string
	MembLanes  map[common.ColumnRoleE]string
	MembCards  map[common.ColumnRoleE]string // keyed by base membership role
}

// BucketTaggedSections parses physical column names under the detected leeway
// naming convention and groups all tagged-value columns by section name in
// first-seen order. Plain columns are skipped. Section-level segments
// (co-section group, streaming group, use aspects) must agree across every
// lane of a section.
func BucketTaggedSections(columnNames []string) (sections []*TaggedSectionLanes, err error) {
	if len(columnNames) == 0 {
		return nil, nil
	}
	conv, err := ddl.NewHumanReadableNamingConvention(detectSeparator(columnNames))
	if err != nil {
		return nil, err
	}
	return BucketTaggedSectionsWith(conv, columnNames)
}

// BucketTaggedSectionsWith is BucketTaggedSections using a pre-constructed
// naming convention.
func BucketTaggedSectionsWith(conv *ddl.HumanReadableNamingConvention, columnNames []string) (sections []*TaggedSectionLanes, err error) {
	phys, err := conv.ParseColumns(columnNames)
	if err != nil {
		err = eb.Build().Errorf("column name does not parse under the leeway naming convention: %w", err)
		return
	}
	byKey := make(map[string]*TaggedSectionLanes, 8)
	sections = make([]*TaggedSectionLanes, 0, 8)
	for i, phy := range phys {
		var secName naming.StylableName
		secName, err = conv.ExtractSectionName(phy)
		if err != nil {
			err = eb.Build().Str("column", columnNames[i]).Errorf("unable to classify: %w", err)
			return
		}
		if secName == "" {
			continue
		}
		var coGroup, streaming naming.Key
		var use string
		{
			coGroup, err = conv.ExtractCoSectionGroup(phy)
			if err != nil {
				return
			}
			streaming, err = conv.ExtractStreamingGroup(phy)
			if err != nil {
				return
			}
			var useSet useaspects.AspectSet
			useSet, err = conv.ExtractUseAspects(phy)
			if err != nil {
				return
			}
			use = useSet.String()
		}
		key := string(secName)
		sec := byKey[key]
		if sec == nil {
			sec = &TaggedSectionLanes{
				Display:    key,
				CoGroup:    coGroup,
				Streaming:  streaming,
				UseAspects: use,
				MembLanes:  make(map[common.ColumnRoleE]string, 2),
				MembCards:  make(map[common.ColumnRoleE]string, 2),
			}
			byKey[key] = sec
			sections = append(sections, sec)
		} else {
			switch {
			case coGroup != sec.CoGroup:
				return nil, eb.Build().Str("section", sec.Display).Str("column", columnNames[i]).Str("got", coGroup.String()).Str("want", sec.CoGroup.String()).Errorf("lanes of one section disagree on the co-section group")
			case streaming != sec.Streaming:
				return nil, eb.Build().Str("section", sec.Display).Str("column", columnNames[i]).Str("got", streaming.String()).Str("want", sec.Streaming.String()).Errorf("lanes of one section disagree on the streaming group")
			case use != sec.UseAspects:
				return nil, eb.Build().Str("section", sec.Display).Str("column", columnNames[i]).Str("got", use).Str("want", sec.UseAspects).Errorf("lanes of one section disagree on the use aspects — every lane of a section carries the same use segment")
			}
		}
		var role common.ColumnRoleE
		role, err = conv.ExtractColumnRole(phy)
		if err != nil {
			err = eb.Build().Str("column", columnNames[i]).Errorf("unable to classify: %w", err)
			return
		}
		name := columnNames[i]
		kind, base := ClassifyLaneRole(role)
		switch kind {
		case LaneKindValue:
			sec.ValueCount++
			var ct canonicaltypes.PrimitiveAstNodeI
			ct, err = conv.ExtractCanonicalType(phy)
			if err != nil {
				err = eb.Build().Str("column", name).Errorf("unable to classify: %w", err)
				return
			}
			var mod canonicaltypes.ScalarModifierE
			mod, err = common.ExtractScalarModifier(ct)
			if err != nil {
				err = eb.Build().Str("column", name).Errorf("unable to classify: %w", err)
				return
			}
			switch mod {
			case canonicaltypes.ScalarModifierHomogenousArray:
				sec.ArrayVals = append(sec.ArrayVals, name)
			case canonicaltypes.ScalarModifierSet:
				sec.SetVals = append(sec.SetVals, name)
			default:
				sec.ScalarVals = append(sec.ScalarVals, name)
			}
		case LaneKindLength:
			sec.LenLane = name
		case LaneKindSetCardinality:
			sec.CardLane = name
		case LaneKindCusum:
			// materialized cumulative companions
		case LaneKindMembership:
			sec.MembLanes[role] = name
		case LaneKindMembershipCardinality:
			sec.MembCards[base] = name
		default:
			return nil, eb.Build().Str("column", name).Stringer("role", role).Errorf("unclassified column role — extend the lane classifier before classifying it")
		}
	}
	return sections, nil
}
