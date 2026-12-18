package common

import (
	"cmp"
	"slices"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

type TableOperations struct {
	manip      *TableManipulator
	normalizer *TableNormalizer
}

func NewTableOperations() (inst *TableOperations, err error) {
	var manip *TableManipulator
	manip, err = NewTableManipulator()
	if err != nil {
		err = eh.Errorf("unable to create table manipulator: %w", err)
		return
	}
	inst = &TableOperations{
		manip:      manip,
		normalizer: NewTableNormalizer(naming.DefaultNamingStyle),
	}
	return
}
func (inst *TableOperations) MergeTables(tbl1, tbl2 *TableDesc) (out *TableDesc, err error) {
	manip := inst.manip
	manip.Reset()
	err = manip.MergeTable(tbl1)
	if err != nil {
		err = eh.Errorf("unable to merge table in manipulator: %w", err)
		return
	}
	err = manip.MergeTable(tbl2)
	if err != nil {
		err = eh.Errorf("unable to merge table in manipulator: %w", err)
		return
	}
	// out was a never-allocated named pointer return; `*out = …` nil-derefed on
	// every call (review A-1). Allocate before writing through it.
	out = &TableDesc{}
	*out, err = manip.BuildTableDesc()
	if err != nil {
		err = eh.Errorf("unable to get table from manipulator: %w", err)
		out = nil
		return
	}
	return
}

func (inst *TableOperations) MustCompare(tbl1, tbl2 *TableDesc) (r int) {
	var err error
	r, err = inst.Compare(tbl1, tbl2)
	if err != nil {
		log.Panic().Err(err).Msg("unable to compare tables")
	}
	return
}
func (inst *TableOperations) Compare(tbl1, tbl2 *TableDesc) (r int, err error) {
	tbl1C := tbl1.Clone()
	tbl2C := tbl2.Clone()
	normalizer := inst.normalizer
	_, _, _, err = normalizer.Normalize(&tbl1C)
	if err != nil {
		err = eh.Errorf("unable to normalize tbl1: %w", err)
		return
	}
	_, _, _, err = normalizer.Normalize(&tbl2C)
	if err != nil {
		err = eh.Errorf("unable to normalize tbl2: %w", err)
		return
	}
	r = compareTableDesc(&tbl1C, &tbl2C)
	return
}
func (inst *TableOperations) DeepCopy(tbl *TableDesc) (out TableDesc, err error) {
	if tbl == nil {
		return
	}
	out = tbl.Clone()
	return
}

// Clone returns a deep copy of inst with independent slices.
func (inst *TableDesc) Clone() (out TableDesc) {
	if inst == nil {
		return
	}
	out.DictionaryEntry = inst.DictionaryEntry
	out.OpaqueStreamingGroup = inst.OpaqueStreamingGroup
	out.PlainColumns = slices.Clone(inst.PlainColumns)
	if inst.TaggedValuesSections != nil {
		out.TaggedValuesSections = make([]TaggedValuesSection, len(inst.TaggedValuesSections))
		for i, s := range inst.TaggedValuesSections {
			out.TaggedValuesSections[i] = TaggedValuesSection{
				Name:             s.Name,
				UseAspects:       s.UseAspects,
				SingleMembership: s.SingleMembership,
				ParamsCodec:      s.ParamsCodec,
				CoSectionGroup:   s.CoSectionGroup,
				StreamingGroup:   s.StreamingGroup,
				Columns:          slices.Clone(s.Columns),
				MembershipSpec:   s.MembershipSpec,
			}
		}
	}
	return
}

// Equal reports whether two TableDesc values are structurally identical without
// normalization.
func (inst *TableDesc) Equal(other *TableDesc) bool {
	return compareTableDesc(inst, other) == 0
}

func compareTableDesc(a, b *TableDesc) int {
	if a == b {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	if r := cmp.Compare(a.DictionaryEntry.Name, b.DictionaryEntry.Name); r != 0 {
		return r
	}
	if r := cmp.Compare(a.DictionaryEntry.Comment, b.DictionaryEntry.Comment); r != 0 {
		return r
	}
	if r := cmp.Compare(a.OpaqueStreamingGroup, b.OpaqueStreamingGroup); r != 0 {
		return r
	}
	if r := cmp.Compare(len(a.PlainColumns), len(b.PlainColumns)); r != 0 {
		return r
	}
	for i := range a.PlainColumns {
		ca, cb := a.PlainColumns[i], b.PlainColumns[i]
		if r := cmp.Compare(ca.ItemType, cb.ItemType); r != 0 {
			return r
		}
		if r := cmp.Compare(ca.Name, cb.Name); r != 0 {
			return r
		}
		if r := cmp.Compare(canonicalTypeString(ca.CanonicalType), canonicalTypeString(cb.CanonicalType)); r != 0 {
			return r
		}
		if r := cmp.Compare(ca.EncodingHints, cb.EncodingHints); r != 0 {
			return r
		}
		if r := cmp.Compare(ca.ValueSemantics, cb.ValueSemantics); r != 0 {
			return r
		}
	}
	if r := cmp.Compare(len(a.TaggedValuesSections), len(b.TaggedValuesSections)); r != 0 {
		return r
	}
	for i := range a.TaggedValuesSections {
		sa, sb := &a.TaggedValuesSections[i], &b.TaggedValuesSections[i]
		if r := cmp.Compare(sa.Name, sb.Name); r != 0 {
			return r
		}
		if r := cmp.Compare(sa.UseAspects, sb.UseAspects); r != 0 {
			return r
		}
		if r := cmp.Compare(sa.SingleMembership, sb.SingleMembership); r != 0 {
			return r
		}
		if r := cmp.Compare(sa.ParamsCodec, sb.ParamsCodec); r != 0 {
			return r
		}
		if r := cmp.Compare(sa.CoSectionGroup, sb.CoSectionGroup); r != 0 {
			return r
		}
		if r := cmp.Compare(sa.StreamingGroup, sb.StreamingGroup); r != 0 {
			return r
		}
		if r := cmp.Compare(sa.MembershipSpec, sb.MembershipSpec); r != 0 {
			return r
		}
		if r := cmp.Compare(len(sa.Columns), len(sb.Columns)); r != 0 {
			return r
		}
		for j := range sa.Columns {
			ca, cb := sa.Columns[j], sb.Columns[j]
			if r := cmp.Compare(ca.Name, cb.Name); r != 0 {
				return r
			}
			if r := cmp.Compare(canonicalTypeString(ca.CanonicalType), canonicalTypeString(cb.CanonicalType)); r != 0 {
				return r
			}
			if r := cmp.Compare(ca.EncodingHints, cb.EncodingHints); r != 0 {
				return r
			}
			if r := cmp.Compare(ca.ValueSemantics, cb.ValueSemantics); r != 0 {
				return r
			}
		}
	}
	return 0
}
