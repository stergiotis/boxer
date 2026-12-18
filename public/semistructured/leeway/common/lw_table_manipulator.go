package common

import (
	"bytes"
	"slices"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	canonicaltypes2 "github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	encodingaspects2 "github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	useaspects2 "github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
)

func NewTableManipulator() (inst *TableManipulator, err error) {
	const estPlainValues = 4
	const estSections = 8
	var marshaller *TableMarshaller
	marshaller, err = NewTableMarshaller()
	if err != nil {
		err = eh.Errorf("unable to marshall table")
		return
	}
	plu := make([]map[string]int, 0, MaxPlainItemTypeExcl)
	for i := 0; i < int(MaxPlainItemTypeExcl); i++ {
		plu = append(plu, make(map[string]int, estPlainValues))
	}
	inst = &TableManipulator{
		marshaller:                marshaller,
		buffer:                    bytes.NewBuffer(make([]byte, 0, 4096*4)),
		validator:                 NewTableValidator(),
		upsertedCount:             0,
		plainValueItemNameToIndex: plu,
		sectionNameToIndex:        make(map[string]int, estSections),
		table:                     NewTableDesc(),
	}
	return
}

func (inst *TableManipulator) Reset() {
	inst.buffer.Reset()
	inst.table.Reset()
	for _, lu := range inst.plainValueItemNameToIndex {
		clear(lu)
	}
	clear(inst.sectionNameToIndex)
	inst.upsertedCount = 0
}
func (inst *TableManipulator) BuildTableDesc() (tbl TableDesc, err error) {
	b := inst.buffer
	b.Reset()
	err = inst.marshaller.EncodeTableCbor(b, inst.table)
	if err != nil {
		err = eh.Errorf("unable to marshalling table: %w", err)
		return
	}
	err = inst.marshaller.DecodeTableCbor(b, &tbl)
	if err != nil {
		err = eh.Errorf("unable to unmarshalling table: %w", err)
		return
	}
	// Validate the built table so the manipulator cannot hand out states the
	// validator rejects (cross-style duplicate names, co-slice length skews
	// that would panic in Normalize) — review A-8.
	inst.validator.Reset()
	err = inst.validator.ValidateTable(&tbl)
	if err != nil {
		err = eh.Errorf("built table failed validation: %w", err)
		return
	}
	return
}
func (inst *TableManipulator) BuildTableDescDto() (dto TableDescDto, err error) {
	b := inst.buffer
	b.Reset()
	err = inst.marshaller.EncodeTableCbor(b, inst.table)
	if err != nil {
		err = eh.Errorf("unable to marshalling table: %w", err)
		return
	}
	dto.Reset() // reset to normalize representation ([]string{} vs []string(nil))
	err = inst.marshaller.DecodeDtoCbor(b, &dto)
	if err != nil {
		err = eh.Errorf("unable to unmarshalling table: %w", err)
		return
	}
	return
}

func (inst *TableManipulator) SetTableName(name naming.StylableName) *TableManipulator {
	inst.table.DictionaryEntry.Name = name
	return inst
}
func (inst *TableManipulator) SetTableComment(comment string) *TableManipulator {
	inst.table.DictionaryEntry.Comment = comment
	return inst
}
func (inst *TableManipulator) TaggedValueSection(sectionName naming.StylableName) TaggedValueSectionMerger {
	idx := inst.mergeTaggedValueSection(sectionName, useaspects2.EmptyAspectSet, MembershipSpecNone, "", "")
	return TaggedValueSectionMerger{
		table:        inst.table,
		manip:        inst,
		sectionIndex: idx,
	}
}
func (inst TaggedValueSectionMerger) TaggedValueColumn(name naming.StylableName, canonicalType canonicaltypes2.PrimitiveAstNodeI) TaggedValueColumnMerger {
	sectionIdx, columnIdx := inst.manip.mergeTaggedValueColumn(inst.table.TaggedValuesSections[inst.sectionIndex].Name, name, canonicalType, encodingaspects2.EmptyAspectSet, valueaspects.EmptyAspectSet, useaspects2.EmptyAspectSet, MembershipSpecNone, "", "")
	if sectionIdx != inst.sectionIndex {
		log.Panic().Stringer("name", name).Int("sectionIdx1", sectionIdx).Int("sectionIdx2", inst.sectionIndex).Msg("section index do not match, something is fundamentally wrong")
	}
	return TaggedValueColumnMerger{
		manip:        inst.manip,
		table:        inst.table,
		sectionIndex: sectionIdx,
		columnIndex:  columnIdx,
	}
}

func (inst *TableManipulator) PlainValueColumn(itemType PlainItemTypeE, name naming.StylableName, canonicalType canonicaltypes2.PrimitiveAstNodeI) PlainValueColumnMerger {
	idx := inst.addPlainValueItem(itemType, name, canonicalType, encodingaspects2.EmptyAspectSet, valueaspects.EmptyAspectSet)
	return PlainValueColumnMerger{
		table:       inst.table,
		manip:       inst,
		columnIndex: idx,
	}
}
func (inst *TableManipulator) AddPlainValueItem(itemType PlainItemTypeE, name naming.StylableName, ct canonicaltypes2.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, valueSemantics valueaspects.AspectSet) *TableManipulator {
	_ = inst.addPlainValueItem(itemType, name, ct, hints, valueSemantics)
	return inst
}
func (inst *TableManipulator) addPlainValueItem(itemType PlainItemTypeE, name naming.StylableName, ct canonicaltypes2.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, valueSemantics valueaspects.AspectSet) (idx int) {
	lu := inst.plainValueItemNameToIndex[itemType]
	var has bool
	idx, has = lu[string(name)]
	if has {
		inst.upsertedCount++
		c := &inst.table.PlainColumns[idx]
		c.CanonicalType = ct
		c.EncodingHints = encodingaspects2.UnionAspectsIgnoreInvalid(c.EncodingHints, hints)
		c.ValueSemantics = valueaspects.UnionAspectsIgnoreInvalid(c.ValueSemantics, valueSemantics)
	} else {
		idx = len(inst.table.PlainColumns)
		lu[string(name)] = idx
		inst.table.PlainColumns = append(inst.table.PlainColumns, PlainColumnDesc{
			Name:           name,
			CanonicalType:  ct,
			EncodingHints:  hints,
			ItemType:       itemType,
			ValueSemantics: valueSemantics,
		})
	}
	return idx
}
func (inst *TableManipulator) MergeTaggedValueSection(sectionName naming.StylableName, aspectSet useaspects2.AspectSet, membership MembershipSpecE, coSectionGroup naming.Key, streamingGroup naming.Key) *TableManipulator {
	_ = inst.mergeTaggedValueSection(sectionName, aspectSet, membership, coSectionGroup, streamingGroup)
	return inst
}
func (inst *TableManipulator) mergeTaggedValueSection(sectionName naming.StylableName, aspectSet useaspects2.AspectSet, membership MembershipSpecE, coSectionGroup naming.Key, streamingGroup naming.Key) (idx int) {
	const estColumns = 8
	descAspects, single, codec := SplitStructuralUseAspects(aspectSet)
	var has bool
	idx, has = inst.sectionNameToIndex[string(sectionName)]
	if has {
		sec := &inst.table.TaggedValuesSections[idx]
		sec.MembershipSpec |= membership
		sec.UseAspects = useaspects2.UnionAspectsIgnoreInvalid(sec.UseAspects, descAspects)
		sec.SingleMembership |= single
		if codec != ParamsCodecUndeclared {
			sec.ParamsCodec = codec
		}
		if coSectionGroup != "" {
			sec.CoSectionGroup = coSectionGroup
		}
		if streamingGroup != "" {
			sec.StreamingGroup = streamingGroup
		}
	} else {
		idx = len(inst.table.TaggedValuesSections)
		inst.sectionNameToIndex[string(sectionName)] = idx
		inst.table.TaggedValuesSections = append(inst.table.TaggedValuesSections, TaggedValuesSection{
			Name:             sectionName,
			MembershipSpec:   membership,
			SingleMembership: single,
			ParamsCodec:      codec,
			Columns:          make([]TaggedColumnDesc, 0, estColumns),
			UseAspects:       descAspects,
			CoSectionGroup:   coSectionGroup,
			StreamingGroup:   streamingGroup,
		})
	}
	return
}
func (inst *TableManipulator) SetOpaqueColumnStreamingGroup(streamingGroup naming.Key) *TableManipulator {
	inst.table.OpaqueStreamingGroup = streamingGroup
	return inst
}
func (inst *TableManipulator) MergeTaggedValueColumn(sectionName naming.StylableName, columnName naming.StylableName, ct canonicaltypes2.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, valueSemantics valueaspects.AspectSet, aspectSet useaspects2.AspectSet, membership MembershipSpecE, coSectionGroup naming.Key, streamingGroup naming.Key) *TableManipulator {
	_, _ = inst.mergeTaggedValueColumn(sectionName, columnName, ct, hints, valueSemantics, aspectSet, membership, coSectionGroup, streamingGroup)
	return inst
}
func (inst *TableManipulator) mergeTaggedValueColumn(sectionName naming.StylableName, columnName naming.StylableName, ct canonicaltypes2.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, valueSemantics valueaspects.AspectSet, aspectSet useaspects2.AspectSet, membership MembershipSpecE, coSectionGroup naming.Key, streamingGroup naming.Key) (sectionIdx int, columnIdx int) {
	sectionIdx = inst.mergeTaggedValueSection(sectionName, aspectSet, membership, coSectionGroup, streamingGroup)
	sec := &inst.table.TaggedValuesSections[sectionIdx]
	columnIdx = slices.IndexFunc(sec.Columns, func(c TaggedColumnDesc) bool { return c.Name == columnName })
	if columnIdx >= 0 {
		inst.upsertedCount++
		c := &sec.Columns[columnIdx]
		c.CanonicalType = ct
		c.EncodingHints = encodingaspects2.UnionAspectsIgnoreInvalid(c.EncodingHints, hints)
		c.ValueSemantics = valueaspects.UnionAspectsIgnoreInvalid(c.ValueSemantics, valueSemantics)
	} else {
		columnIdx = len(sec.Columns)
		sec.Columns = append(sec.Columns, TaggedColumnDesc{
			Name:           columnName,
			CanonicalType:  ct,
			EncodingHints:  hints,
			ValueSemantics: valueSemantics,
		})
	}
	return
}
func (inst *TableManipulator) LoadFromIntermediates(it IntermediateColumnIterator) (err error) {
	tmpStatesPlain := make([]intermediateTmpState, MaxPlainItemTypeExcl)
	tmpStatesTagged := make(map[string]intermediateTmpState, 128)
	sectionNames := make([]naming.StylableName, 0, 128)
	for cc, cp := range it {
		if cc.PlainItemType == PlainItemTypeNone {
			tmp, has := tmpStatesTagged[string(cc.SectionName)]
			if !has {
				sectionNames = append(sectionNames, cc.SectionName)
			}
			membership := tmp.membership
			for i, r := range cp.Roles {
				switch r {
				case ColumnRoleHighCardRef:
					membership = membership.AddHighCardRefOnly()
				case ColumnRoleHighCardRefParametrized:
					membership = membership.AddHighCardRefParametrized()
				case ColumnRoleHighCardVerbatim:
					membership = membership.AddHighCardVerbatim()
				case ColumnRoleLowCardRef:
					membership = membership.AddLowCardRefOnly()
				case ColumnRoleLowCardRefParametrized:
					membership = membership.AddLowCardRefParametrized()
				case ColumnRoleLowCardVerbatim:
					membership = membership.AddLowCardVerbatim()
				case ColumnRoleMixedLowCardVerbatim:
					membership = membership.AddMixedLowCardVerbatimHighCardParameters()
				case ColumnRoleMixedRefHighCardParameters, ColumnRoleMixedVerbatimHighCardParameters:
					// mixed, trigger on other column
				case ColumnRoleMixedLowCardRef:
					membership = membership.AddMixedLowCardRefHighCardParameters()
				case ColumnRoleValue:
					switch cc.SubType {
					case IntermediateColumnsSubTypeHomogenousArraySupport,
						IntermediateColumnsSubTypeSetSupport,
						IntermediateColumnsSubTypeMembershipSupport:
						break
					case IntermediateColumnsSubTypeMembership:
						break
					case IntermediateColumnsSubTypeScalar,
						IntermediateColumnsSubTypeSet,
						IntermediateColumnsSubTypeHomogenousArray:
						tmp.names = append(tmp.names, cp.Names[i])
						tmp.cts = append(tmp.cts, cp.CanonicalType[i])
						tmp.hints = append(tmp.hints, cp.EncodingHints[i])
						tmp.valueSemantics = append(tmp.valueSemantics, cp.ValueSemantics[i])
					default:
						err = eb.Build().Stringer("sectionName", cc.SectionName).Stringer("subType", cc.SubType).Stringer("plainItemType", cc.PlainItemType).Errorf("unhandled subtype")
						return
					}
				case ColumnRoleHighCardRefCardinality,
					ColumnRoleHighCardRefParametrizedCardinality,
					ColumnRoleHighCardVerbatimCardinality,
					ColumnRoleLowCardRefCardinality,
					ColumnRoleLowCardRefParametrizedCardinality,
					ColumnRoleLowCardVerbatimCardinality,
					ColumnRoleMixedLowCardRefCardinality,
					ColumnRoleMixedLowCardVerbatimCardinality:
				case ColumnRoleCardinality, ColumnRoleLength:
				default:
					err = eb.Build().Stringer("role", r).Errorf("encountered unhandled column role")
					return
				}
			}
			tmp.membership = membership
			tmp.aspects = MergeStructuralUseAspects(cc.UseAspects, cc.SingleMembership, cc.ParamsCodec)
			tmp.coSectionGroup = cc.CoSectionGroup
			tmp.streamingGroup = cc.StreamingGroup
			tmpStatesTagged[string(cc.SectionName)] = tmp
		} else {
			switch cc.PlainItemType {
			case PlainItemTypeOpaque:
				inst.SetOpaqueColumnStreamingGroup(cc.StreamingGroup)
			}
			for i, role := range cp.Roles {
				if role == ColumnRoleValue {
					tmp := tmpStatesPlain[cc.PlainItemType]
					tmp.names = append(tmp.names, cp.Names[i])
					tmp.cts = append(tmp.cts, cp.CanonicalType[i])
					tmp.hints = append(tmp.hints, cp.EncodingHints[i])
					tmp.valueSemantics = append(tmp.valueSemantics, cp.ValueSemantics[i])
					tmp.streamingGroup = ""
					tmp.coSectionGroup = ""
					tmpStatesPlain[cc.PlainItemType] = tmp
				}
			}
		}
	}
	for _, sectionName := range sectionNames {
		tmp := tmpStatesTagged[string(sectionName)]
		inst.MergeTaggedValueSection(sectionName, tmp.aspects, tmp.membership, tmp.coSectionGroup, tmp.streamingGroup)
		for i, colName := range tmp.names {
			inst.MergeTaggedValueColumn(sectionName, colName, tmp.cts[i], tmp.hints[i], tmp.valueSemantics[i], tmp.aspects, tmp.membership, tmp.coSectionGroup, tmp.streamingGroup)
		}
	}

	for t, tmp := range tmpStatesPlain {
		if len(tmp.names) > 0 {
			for i, name := range tmp.names {
				inst.AddPlainValueItem(PlainItemTypeE(t), name, tmp.cts[i], tmp.hints[i], tmp.valueSemantics[i])
			}
		}
	}

	return
}
func (inst *TableManipulator) MergeTable(tbl *TableDesc) (err error) {
	// Carry the table name/comment through the merge so DeepCopy/Compare do not
	// silently ignore them (A-4); last-non-empty-wins on a multi-table merge.
	if tbl.DictionaryEntry.Name != "" {
		inst.table.DictionaryEntry.Name = tbl.DictionaryEntry.Name
	}
	if tbl.DictionaryEntry.Comment != "" {
		inst.table.DictionaryEntry.Comment = tbl.DictionaryEntry.Comment
	}
	for _, col := range tbl.PlainColumns {
		inst.AddPlainValueItem(col.ItemType, col.Name, col.CanonicalType, col.EncodingHints, col.ValueSemantics)
	}
	// last-non-empty-wins, consistent with the section co/streaming groups
	// below — merging an empty table must not clobber an existing group (A-13).
	if tbl.OpaqueStreamingGroup != "" {
		inst.SetOpaqueColumnStreamingGroup(tbl.OpaqueStreamingGroup)
	}
	for _, sec := range tbl.TaggedValuesSections {
		mergedAspects := MergeStructuralUseAspects(sec.UseAspects, sec.SingleMembership, sec.ParamsCodec)
		inst.MergeTaggedValueSection(sec.Name, mergedAspects, sec.MembershipSpec, sec.CoSectionGroup, sec.StreamingGroup)
		for _, col := range sec.Columns {
			inst.MergeTaggedValueColumn(sec.Name, col.Name, col.CanonicalType, col.EncodingHints, col.ValueSemantics, mergedAspects, sec.MembershipSpec, sec.CoSectionGroup, sec.StreamingGroup)
		}
	}
	return
}

func (inst TaggedValueSectionMerger) SectionName(sectionName naming.StylableName) TaggedValueSectionMerger {
	oldName := inst.table.TaggedValuesSections[inst.sectionIndex].Name
	if oldName != sectionName {
		if idx, ok := inst.manip.sectionNameToIndex[string(oldName)]; ok && idx == inst.sectionIndex {
			delete(inst.manip.sectionNameToIndex, string(oldName))
		}
		inst.table.TaggedValuesSections[inst.sectionIndex].Name = sectionName
		inst.manip.sectionNameToIndex[string(sectionName)] = inst.sectionIndex
	}
	return inst
}
func (inst TaggedValueSectionMerger) AddSectionUseAspectSet(aspects useaspects2.AspectSet) TaggedValueSectionMerger {
	desc, single, codec := SplitStructuralUseAspects(aspects)
	sec := &inst.table.TaggedValuesSections[inst.sectionIndex]
	sec.UseAspects = sec.UseAspects.UnionAspectsIgnoreInvalid(desc)
	sec.SingleMembership |= single
	if codec != ParamsCodecUndeclared {
		sec.ParamsCodec = codec
	}
	return inst
}
func (inst TaggedValueSectionMerger) AddSectionUseAspects(aspects ...useaspects2.AspectE) TaggedValueSectionMerger {
	return inst.AddSectionUseAspectSet(useaspects2.EncodeAspectsIgnoreInvalid(aspects...))
}
func (inst TaggedValueSectionMerger) ResetSectionUseAspects() TaggedValueSectionMerger {
	inst.table.TaggedValuesSections[inst.sectionIndex].UseAspects = useaspects2.EmptyAspectSet
	return inst
}
func (inst TaggedValueSectionMerger) AddSectionMembership(memberships ...MembershipSpecE) TaggedValueSectionMerger {
	for _, membership := range memberships {
		inst.table.TaggedValuesSections[inst.sectionIndex].MembershipSpec =
			inst.table.TaggedValuesSections[inst.sectionIndex].MembershipSpec | membership
	}
	return inst
}

// AddSectionSingleMembership declares the given membership channels
// single-instance (ADR-0213): every attribute of the section carries
// exactly one membership on each declared channel. Stored on
// TaggedValuesSection.SingleMembership (and encoded onto physical column names
// by the naming convention so it round-trips through schema discovery).
func (inst TaggedValueSectionMerger) AddSectionSingleMembership(memberships ...MembershipSpecE) TaggedValueSectionMerger {
	for _, membership := range memberships {
		for m := range membership.Iterate() {
			if _, ok := GetSingleMembershipAspectByMembershipSpec(m); !ok {
				log.Panic().Stringer("membership", m).Msg("no single-membership aspect for membership spec")
			}
			inst.table.TaggedValuesSections[inst.sectionIndex].SingleMembership |= m
		}
	}
	return inst
}

// AddSectionParamsCodec declares the encoding of the section's membership
// params blobs (ADR-0233), on every params-bearing channel it carries.
// Stored on TaggedValuesSection.ParamsCodec (and encoded onto physical column
// names by the naming convention so it round-trips through schema discovery).
func (inst TaggedValueSectionMerger) AddSectionParamsCodec(codec ParamsCodecE) TaggedValueSectionMerger {
	if _, ok := codec.Aspect(); !ok {
		log.Panic().Stringer("codec", codec).Msg("no use-aspect for params codec")
	}
	inst.table.TaggedValuesSections[inst.sectionIndex].ParamsCodec = codec
	return inst
}

func (inst TaggedValueSectionMerger) ClearSectionMembership(memberships ...MembershipSpecE) TaggedValueSectionMerger {
	for _, membership := range memberships {
		inst.table.TaggedValuesSections[inst.sectionIndex].MembershipSpec =
			inst.table.TaggedValuesSections[inst.sectionIndex].MembershipSpec & ^membership
	}
	return inst
}
func (inst TaggedValueSectionMerger) ResetSectionMembership() TaggedValueSectionMerger {
	inst.table.TaggedValuesSections[inst.sectionIndex].MembershipSpec = MembershipSpecNone
	return inst
}
func (inst TaggedValueSectionMerger) SectionCoSectionGroup(coSectionGroup naming.Key) TaggedValueSectionMerger {
	inst.table.TaggedValuesSections[inst.sectionIndex].CoSectionGroup = coSectionGroup
	return inst
}
func (inst TaggedValueSectionMerger) SectionStreamingGroup(streamingGroup naming.Key) TaggedValueSectionMerger {
	inst.table.TaggedValuesSections[inst.sectionIndex].StreamingGroup = streamingGroup
	return inst
}

func (inst TaggedValueColumnMerger) Section() TaggedValueSectionMerger {
	return TaggedValueSectionMerger{
		table:        inst.table,
		manip:        inst.manip,
		sectionIndex: inst.sectionIndex,
	}
}
func (inst TaggedValueColumnMerger) SetColumnName(columnName naming.StylableName) TaggedValueColumnMerger {
	inst.table.TaggedValuesSections[inst.sectionIndex].Columns[inst.columnIndex].Name = columnName
	return inst
}
func (inst TaggedValueColumnMerger) SetColumnCanonicalType(ct canonicaltypes2.PrimitiveAstNodeI) TaggedValueColumnMerger {
	inst.table.TaggedValuesSections[inst.sectionIndex].Columns[inst.columnIndex].CanonicalType = ct
	return inst
}
func (inst TaggedValueColumnMerger) AddColumnEncodingHintSet(aspects encodingaspects2.AspectSet) TaggedValueColumnMerger {
	c := &inst.table.TaggedValuesSections[inst.sectionIndex].Columns[inst.columnIndex]
	c.EncodingHints = c.EncodingHints.UnionAspectsIgnoreInvalid(aspects)
	return inst
}
func (inst TaggedValueColumnMerger) AddColumnEncodingHints(aspects ...encodingaspects2.AspectE) TaggedValueColumnMerger {
	c := &inst.table.TaggedValuesSections[inst.sectionIndex].Columns[inst.columnIndex]
	c.EncodingHints = c.EncodingHints.UnionAspectsIgnoreInvalid(encodingaspects2.EncodeAspectsIgnoreInvalid(aspects...))
	return inst
}
func (inst TaggedValueColumnMerger) AddColumnValueSemanticSet(semantics valueaspects.AspectSet) TaggedValueColumnMerger {
	c := &inst.table.TaggedValuesSections[inst.sectionIndex].Columns[inst.columnIndex]
	c.ValueSemantics = c.ValueSemantics.UnionAspectsIgnoreInvalid(semantics)
	return inst
}
func (inst TaggedValueColumnMerger) AddColumnValueSemantics(semantics ...valueaspects.AspectE) TaggedValueColumnMerger {
	c := &inst.table.TaggedValuesSections[inst.sectionIndex].Columns[inst.columnIndex]
	c.ValueSemantics = c.ValueSemantics.UnionAspectsIgnoreInvalid(valueaspects.EncodeAspectsIgnoreInvalid(semantics...))
	return inst
}

func (inst PlainValueColumnMerger) SetColumnName(columnName naming.StylableName) PlainValueColumnMerger {
	c := &inst.table.PlainColumns[inst.columnIndex]
	oldName := c.Name
	if oldName != columnName {
		itemType := c.ItemType
		if itemType < MaxPlainItemTypeExcl {
			lu := inst.manip.plainValueItemNameToIndex[itemType]
			if idx, ok := lu[string(oldName)]; ok && idx == inst.columnIndex {
				delete(lu, string(oldName))
			}
			lu[string(columnName)] = inst.columnIndex
		}
		c.Name = columnName
	}
	return inst
}
func (inst PlainValueColumnMerger) SetColumnCanonicalType(ct canonicaltypes2.PrimitiveAstNodeI) PlainValueColumnMerger {
	inst.table.PlainColumns[inst.columnIndex].CanonicalType = ct
	return inst
}
func (inst PlainValueColumnMerger) AddColumnEncodingHintSet(aspects encodingaspects2.AspectSet) PlainValueColumnMerger {
	c := &inst.table.PlainColumns[inst.columnIndex]
	c.EncodingHints = c.EncodingHints.UnionAspectsIgnoreInvalid(aspects)
	return inst
}
func (inst PlainValueColumnMerger) AddColumnEncodingHints(aspects ...encodingaspects2.AspectE) PlainValueColumnMerger {
	c := &inst.table.PlainColumns[inst.columnIndex]
	c.EncodingHints = c.EncodingHints.UnionAspectsIgnoreInvalid(encodingaspects2.EncodeAspectsIgnoreInvalid(aspects...))
	return inst
}
func (inst PlainValueColumnMerger) AddColumnValueSemanticSet(semantics valueaspects.AspectSet) PlainValueColumnMerger {
	c := &inst.table.PlainColumns[inst.columnIndex]
	c.ValueSemantics = c.ValueSemantics.UnionAspectsIgnoreInvalid(semantics)
	return inst
}
func (inst PlainValueColumnMerger) AddColumnValueSemantics(semantics ...valueaspects.AspectE) PlainValueColumnMerger {
	c := &inst.table.PlainColumns[inst.columnIndex]
	c.ValueSemantics = c.ValueSemantics.UnionAspectsIgnoreInvalid(valueaspects.EncodeAspectsIgnoreInvalid(semantics...))
	return inst
}

type intermediateTmpState struct {
	aspects        useaspects2.AspectSet
	coSectionGroup naming.Key
	streamingGroup naming.Key
	names          []naming.StylableName
	cts            []canonicaltypes2.PrimitiveAstNodeI
	hints          []encodingaspects2.AspectSet
	valueSemantics []valueaspects.AspectSet
	membership     MembershipSpecE
}
