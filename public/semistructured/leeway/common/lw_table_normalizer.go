package common

import (
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

type TableNormalizer struct {
	validator   *TableValidator
	namingStyle naming.NamingStyleE
}

func NewTableNormalizer(namingStyle naming.NamingStyleE) *TableNormalizer {
	return &TableNormalizer{
		namingStyle: namingStyle,
		validator:   NewTableValidator(),
	}
}
func (inst *TableNormalizer) Equal(other *TableNormalizer) (same bool) {
	return inst.namingStyle == other.namingStyle
}

// Scramble is the inverse of Normalize: it rewrites the table into a random
// styling and column order that Normalize must map back to the canonical form.
func (inst *TableNormalizer) Scramble(table *TableDesc, rnd *rand.Rand) {
	inst.ScrambleNames(table, rnd)
	inst.ScrambleOrder(table, rnd)
}

func (inst *TableNormalizer) ScrambleNames(table *TableDesc, rnd *rand.Rand) {
	styles := stableStylesFor(table)
	if len(styles) == 0 {
		return
	}
	style := styles[rnd.IntN(len(styles))]
	for i := range table.PlainColumns {
		table.PlainColumns[i].Name = naming.ConvertNameStyle(table.PlainColumns[i].Name, style)
	}
	for i := range table.TaggedValuesSections {
		sec := &table.TaggedValuesSections[i]
		sec.Name = naming.ConvertNameStyle(sec.Name, style)
		for j := range sec.Columns {
			sec.Columns[j].Name = naming.ConvertNameStyle(sec.Columns[j].Name, style)
		}
	}
}

func stableStylesFor(table *TableDesc) (out []naming.NamingStyleE) {
	stable := func(style naming.NamingStyleE) bool {
		for _, col := range table.PlainColumns {
			if !naming.IsStyleStable(col.Name, style) {
				return false
			}
		}
		for i := range table.TaggedValuesSections {
			sec := &table.TaggedValuesSections[i]
			if !naming.IsStyleStable(sec.Name, style) {
				return false
			}
			for _, col := range sec.Columns {
				if !naming.IsStyleStable(col.Name, style) {
					return false
				}
			}
		}
		return true
	}
	for _, style := range naming.AllNamingStyles {
		if stable(style) {
			out = append(out, style)
		}
	}
	return
}

func (inst *TableNormalizer) ScrambleOrder(table *TableDesc, rnd *rand.Rand) {
	rnd.Shuffle(len(table.PlainColumns), func(i, j int) {
		table.PlainColumns[j], table.PlainColumns[i] = table.PlainColumns[i], table.PlainColumns[j]
	})
	rnd.Shuffle(len(table.TaggedValuesSections), func(i, j int) {
		table.TaggedValuesSections[j], table.TaggedValuesSections[i] = table.TaggedValuesSections[i], table.TaggedValuesSections[j]
	})
	for k := range table.TaggedValuesSections {
		cols := table.TaggedValuesSections[k].Columns
		rnd.Shuffle(len(cols), func(i, j int) {
			cols[j], cols[i] = cols[i], cols[j]
		})
	}
}

func (inst *TableNormalizer) Normalize(table *TableDesc) (nameChanges bool, reorderPlain bool, reorderTagged bool, err error) {
	err = inst.validator.ValidateTable(table)
	if err != nil {
		err = eh.Errorf("can not normalize invalid table, would be too dangerous: %w", err)
		return
	}
	if !slices.Contains(stableStylesFor(table), inst.namingStyle) {
		err = eb.Build().Stringer("namingStyle", inst.namingStyle).Errorf("can not normalize the table to the naming style: one or more names are not style-stable")
		return
	}
	nameChanges = inst.normalizeNames(table)
	reorderPlain, reorderTagged = inst.normalizeOrder(table)
	return
}
func (inst *TableNormalizer) normalizeOrder(table *TableDesc) (reorderPlain bool, reorderTagged bool) {
	cmpPlain := func(a, b PlainColumnDesc) int {
		return strings.Compare(string(a.Name), string(b.Name))
	}
	if !slices.IsSortedFunc(table.PlainColumns, cmpPlain) {
		reorderPlain = true
		slices.SortFunc(table.PlainColumns, cmpPlain)
	}
	cmpSec := func(a, b TaggedValuesSection) int {
		return strings.Compare(string(a.Name), string(b.Name))
	}
	if !slices.IsSortedFunc(table.TaggedValuesSections, cmpSec) {
		reorderTagged = true
		slices.SortFunc(table.TaggedValuesSections, cmpSec)
	}
	cmpCol := func(a, b TaggedColumnDesc) int {
		return strings.Compare(string(a.Name), string(b.Name))
	}
	for k := range table.TaggedValuesSections {
		if !slices.IsSortedFunc(table.TaggedValuesSections[k].Columns, cmpCol) {
			reorderTagged = true
			slices.SortFunc(table.TaggedValuesSections[k].Columns, cmpCol)
		}
	}
	return
}
func (inst *TableNormalizer) normalizeNames(table *TableDesc) (changes bool) {
	ns := inst.namingStyle
	for i := range table.PlainColumns {
		name := table.PlainColumns[i].Name
		newName := naming.ConvertNameStyle(name, ns)
		changes = changes || newName != name
		table.PlainColumns[i].Name = newName
	}
	for i := range table.TaggedValuesSections {
		sec := &table.TaggedValuesSections[i]
		newName := naming.ConvertNameStyle(sec.Name, ns)
		changes = changes || newName != sec.Name
		sec.Name = newName
		for j := range sec.Columns {
			name := sec.Columns[j].Name
			newColName := naming.ConvertNameStyle(name, ns)
			changes = changes || newColName != name
			sec.Columns[j].Name = newColName
		}
	}
	return
}
