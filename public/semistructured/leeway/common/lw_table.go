package common

import (
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	canonicaltypes3 "github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
)

const plainItemEst = 8
const taggedSecEst = 4

func NewTableDesc() *TableDesc {
	inst := &TableDesc{}
	inst.Reset()
	return inst
}
func (inst *TableDesc) CountStructuredItemsByType(itemType PlainItemTypeE) (n int) {
	for _, col := range inst.PlainColumns {
		if itemType == col.ItemType {
			n++
		}
	}
	return
}
func (inst *TableDesc) Reset() {
	clear(inst.PlainColumns)
	inst.PlainColumns = initSlice(inst.PlainColumns, plainItemEst)

	inst.DictionaryEntry.Name = ""
	inst.DictionaryEntry.Comment = ""
	inst.OpaqueStreamingGroup = ""
	clear(inst.TaggedValuesSections)
	inst.TaggedValuesSections = initSlice(inst.TaggedValuesSections, taggedSecEst)
}
func (inst *TableDesc) AddPlainColumns(itemType PlainItemTypeE, names []naming.StylableName, canonicalTypes []string, encodingHints []encodingaspects.AspectSet, valueSemantics []valueaspects.AspectSet) (err error) {
	l := len(names)
	if l != len(canonicalTypes) || l != len(encodingHints) || l != len(valueSemantics) {
		err = eh.Errorf("invalid arguments: all slices must be co-slices")
		return
	}
	if l == 0 {
		return
	}
	p := canonicaltypes3.NewParser()
	var parsed []canonicaltypes3.PrimitiveAstNodeI
	parsed, err = parseAndCopyTypes(p, nil, canonicalTypes)
	if err != nil {
		err = eh.Errorf("unable to parse canonical types: %w", err)
		return
	}
	inst.PlainColumns = slices.Grow(inst.PlainColumns, l)
	for i := range l {
		inst.PlainColumns = append(inst.PlainColumns, PlainColumnDesc{
			ItemType:       itemType,
			Name:           names[i],
			CanonicalType:  parsed[i],
			EncodingHints:  encodingHints[i],
			ValueSemantics: valueSemantics[i],
		})
	}
	return
}
func (inst *TableDesc) AddTaggedValuesSections(secs []TaggedValuesSectionDto) (err error) {
	p := canonicaltypes3.NewParser()
	inst.TaggedValuesSections = slices.Grow(inst.TaggedValuesSections, len(secs))
	for _, sec := range secs {
		l := len(sec.ValueColumnNames)
		if l != len(sec.ValueColumnTypes) || l != len(sec.ValueColumnEncodingHints) || l != len(sec.ValueSemantics) {
			err = eb.Build().Stringer("section", sec.Name).Errorf("invalid arguments: all section slices must be co-slices")
			return
		}
		var types []canonicaltypes3.PrimitiveAstNodeI
		types, err = parseAndCopyTypes(p, nil, sec.ValueColumnTypes)
		if err != nil {
			err = eh.Errorf("unable to copy section column types: %w", err)
			return
		}
		cols := make([]TaggedColumnDesc, l)
		for i := range l {
			cols[i] = TaggedColumnDesc{
				Name:           sec.ValueColumnNames[i],
				CanonicalType:  types[i],
				EncodingHints:  sec.ValueColumnEncodingHints[i],
				ValueSemantics: sec.ValueSemantics[i],
			}
		}
		descUseAspects, singleMembership, paramsCodec := SplitStructuralUseAspects(sec.UseAspects)
		inst.TaggedValuesSections = append(inst.TaggedValuesSections, TaggedValuesSection{
			Name:             sec.Name,
			MembershipSpec:   sec.MembershipSpec,
			SingleMembership: singleMembership,
			ParamsCodec:      paramsCodec,
			Columns:          cols,
			UseAspects:       descUseAspects,
			CoSectionGroup:   sec.CoSectionGroup,
			StreamingGroup:   sec.StreamingGroup,
		})
	}
	return
}

func (inst *TableDesc) LoadFrom(dto *TableDescDto) (err error) {
	inst.DictionaryEntry = dto.DictionaryEntry
	inst.OpaqueStreamingGroup = dto.OpaqueColumnStreamingGroup

	for _, t := range AllPlainItemTypes {
		if t == PlainItemTypeNone {
			continue
		}
		err = inst.AddPlainColumns(t, dto.GetPlainItemNames(t), dto.GetPlainItemTypes(t), dto.GetPlainItemEncodingHints(t), dto.GetPlainItemValueSemantics(t))
		if err != nil {
			err = eb.Build().Stringer("plainItemType", t).Errorf("unable to add structured items: %w", err)
			return
		}
	}
	err = inst.AddTaggedValuesSections(dto.TaggedValuesSections)
	if err != nil {
		err = eh.Errorf("unable to add semi structured sections: %w", err)
		return
	}
	return
}
func (inst *TableDesc) GetPlainItemNames(itemType PlainItemTypeE, in []naming.StylableName) (out []naming.StylableName) {
	out = inst.copyPlainItemNames(itemType, in)
	return
}
func (inst *TableDesc) GetPlainItemTypesStr(itemType PlainItemTypeE, in []string) (out []string, err error) {
	out, err = inst.serializeAndCopyStructuredTypes(itemType, in)
	return
}
func (inst *TableDesc) GetPlainItemTypes(itemType PlainItemTypeE, in []canonicaltypes3.AstNodeI) (out []canonicaltypes3.AstNodeI) {
	out = inst.copyPlainItemTypes(itemType, in)
	return
}
func (inst *TableDesc) GetPlainItemEncodingHints(itemType PlainItemTypeE, in []encodingaspects.AspectSet) (out []encodingaspects.AspectSet, err error) {
	out = inst.copyPlainItemEncodingHints(itemType, in)
	return
}
func (inst *TableDesc) GetPlainItemValueSemantics(itemType PlainItemTypeE, in []valueaspects.AspectSet) (out []valueaspects.AspectSet, err error) {
	out = inst.copyPlainItemValueSemantics(itemType, in)
	return
}

// LoadTo writes the table description into dto. Every type is checked
// before dto is touched, so an error leaves dto as it was rather than with
// its co-arrays out of step.
func (inst *TableDesc) LoadTo(dto *TableDescDto) (err error) {
	err = inst.checkTypes()
	if err != nil {
		return
	}
	dto.DictionaryEntry = inst.DictionaryEntry
	dto.OpaqueColumnStreamingGroup = inst.OpaqueStreamingGroup
	tmp := make([]string, 0, 10)
	tmp2 := make([]encodingaspects.AspectSet, 0, 10)
	tmp3 := make([]valueaspects.AspectSet, 0, 10)
	tmp4 := make([]naming.StylableName, 0, 10)
	for _, t := range AllPlainItemTypes {
		if t == PlainItemTypeNone {
			continue
		}
		tmp4 = inst.copyPlainItemNames(t, tmp4[:0])
		dto.AddPlainItemNames(t, tmp4)

		tmp2 = inst.copyPlainItemEncodingHints(t, tmp2[:0])
		dto.AddPlainItemEncodingHints(t, tmp2)

		tmp3 = inst.copyPlainItemValueSemantics(t, tmp3[:0])
		dto.AddPlainItemValueSemantics(t, tmp3)

		tmp, err = inst.serializeAndCopyStructuredTypes(t, tmp[:0])
		if err != nil {
			// checkTypes ran first: not reached unless the table changed
			// underneath.
			err = eb.Build().Stringer("plainItemType", t).Errorf("unable to copy types: %w", err)
			return
		}
		dto.AddPlainItemTypes(t, tmp)
	}

	dto.TaggedValuesSections = slices.Grow(dto.TaggedValuesSections, len(inst.TaggedValuesSections))
	for _, sec := range inst.TaggedValuesSections {
		nCols := len(sec.Columns)
		names := make([]naming.StylableName, nCols)
		types := make([]string, nCols)
		hints := make([]encodingaspects.AspectSet, nCols)
		sems := make([]valueaspects.AspectSet, nCols)
		for i, col := range sec.Columns {
			if col.CanonicalType == nil || !col.CanonicalType.IsValid() {
				err = eb.Build().Stringer("section", sec.Name).Errorf("encountered invalid canonical type")
				return
			}
			names[i] = col.Name
			types[i] = col.CanonicalType.String()
			hints[i] = col.EncodingHints
			sems[i] = col.ValueSemantics
		}
		dto.TaggedValuesSections = append(dto.TaggedValuesSections, TaggedValuesSectionDto{
			Name:                     sec.Name,
			MembershipSpec:           sec.MembershipSpec,
			ValueColumnNames:         names,
			ValueColumnTypes:         types,
			ValueColumnEncodingHints: hints,
			ValueSemantics:           sems,
			UseAspects:               MergeStructuralUseAspects(sec.UseAspects, sec.SingleMembership, sec.ParamsCodec),
			CoSectionGroup:           sec.CoSectionGroup,
			StreamingGroup:           sec.StreamingGroup,
		})
	}
	return
}

// checkTypes reports the first invalid canonical type among the plain
// items and the tagged-value sections.
func (inst *TableDesc) checkTypes() (err error) {
	for _, col := range inst.PlainColumns {
		if col.ItemType == PlainItemTypeNone {
			continue
		}
		if col.CanonicalType == nil || !col.CanonicalType.IsValid() {
			err = eb.Build().Stringer("plainItemType", col.ItemType).Errorf("unable to copy types: %w", ErrInvalidType)
			return
		}
	}
	for _, sec := range inst.TaggedValuesSections {
		for _, col := range sec.Columns {
			if col.CanonicalType == nil || !col.CanonicalType.IsValid() {
				err = eb.Build().Stringer("section", sec.Name).Errorf("encountered invalid canonical type")
				return
			}
		}
	}
	return
}

func (inst *TableDesc) serializeAndCopyStructuredTypes(itemType PlainItemTypeE, in []string) (out []string, err error) {
	out = in
	for _, col := range inst.PlainColumns {
		if col.ItemType != itemType {
			continue
		}
		if col.CanonicalType == nil || !col.CanonicalType.IsValid() {
			err = ErrInvalidType
			return
		}
		out = append(out, col.CanonicalType.String())
	}
	return
}
func (inst *TableDesc) copyPlainItemNames(itemType PlainItemTypeE, in []naming.StylableName) (out []naming.StylableName) {
	out = in
	for _, col := range inst.PlainColumns {
		if col.ItemType == itemType {
			out = append(out, col.Name)
		}
	}
	return
}
func (inst *TableDesc) copyPlainItemEncodingHints(itemType PlainItemTypeE, in []encodingaspects.AspectSet) (out []encodingaspects.AspectSet) {
	out = in
	for _, col := range inst.PlainColumns {
		if col.ItemType == itemType {
			out = append(out, col.EncodingHints)
		}
	}
	return
}
func (inst *TableDesc) copyPlainItemValueSemantics(itemType PlainItemTypeE, in []valueaspects.AspectSet) (out []valueaspects.AspectSet) {
	out = in
	for _, col := range inst.PlainColumns {
		if col.ItemType == itemType {
			out = append(out, col.ValueSemantics)
		}
	}
	return
}
func (inst *TableDesc) copyPlainItemTypes(itemType PlainItemTypeE, in []canonicaltypes3.AstNodeI) (out []canonicaltypes3.AstNodeI) {
	out = in
	for _, col := range inst.PlainColumns {
		if col.ItemType == itemType {
			out = append(out, col.CanonicalType)
		}
	}
	return
}
func parseAndCopyTypes(p *canonicaltypes3.Parser, in []canonicaltypes3.PrimitiveAstNodeI, types []string) (out []canonicaltypes3.PrimitiveAstNodeI, err error) {
	if len(types) == 0 {
		if in == nil {
			out = []canonicaltypes3.PrimitiveAstNodeI{}
		} else {
			out = in
		}
		return
	}
	out = slices.Grow(in, len(types))
	for _, t := range types {
		var a canonicaltypes3.PrimitiveAstNodeI
		a, err = p.ParsePrimitiveTypeAst(t)
		if err != nil {
			err = eh.Errorf("%w: %w", ErrInvalidType, err)
			return
		}
		out = append(out, a)
	}
	return
}
