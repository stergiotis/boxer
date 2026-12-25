package play

import (
	"math"
	"unicode"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// play_amount.go is how the panes that draw a column's numbers as areas,
// widths and positions write them in words: as the Table pane writes the
// column where it has a gloss, and as a short number with the result's own
// `unit` where it has none (ADR-0186's 2026-12-25 update).

// amountText writes an amount: through format where the column has a gloss,
// else as a short number with unit after it. A unit starting with a letter is
// spaced off the number ("9G bytes") and a sign is not ("72.5%").
func amountText(format func(float64) string, v float64, unit string) (s string) {
	if format != nil {
		return format(v)
	}
	s = humanfmt.Compact(v)
	if unit == "" {
		return
	}
	if r, _ := utf8.DecodeRuneInString(unit); unicode.IsLetter(r) {
		s += " "
	}
	return s + unit
}

// amountGloss is the gloss a pane's number column is written with.
type amountGloss struct {
	mediaType string
	params    map[string]string
	inst      gloss.InstanceI
	// format writes one amount; nil for a column without a gloss, or with one
	// that takes no numbers.
	format func(float64) string
}

// amountGlossOf resolves the gloss of the contract column label, by the rules
// the Table pane resolves it by: the declaration in the name, else the
// buffer's directives, the rule sets and the affinities. A list column's gloss
// is its items'. cache is the pane's own: a pane may draw another schema than
// the Table does, and sharing one slot would resolve both anew every frame.
func (inst *PlayApp) amountGlossOf(cache *glossResolution, schema *arrow.Schema, label string) (g amountGloss) {
	if schema == nil {
		return
	}
	cols := inst.resolveGlossColumns(cache, schema)
	for i := range cols {
		if pathColumnLabel(schema.Field(i).Name) != label {
			continue
		}
		gc := &cols[i]
		if gc.glossed() || gc.glossedElem() {
			g = amountGloss{mediaType: gc.mediaType, params: gc.params, inst: gc.inst, format: gloss.NumberFormat(gc.inst)}
		}
	}
	return
}

// amountOnly is the gloss without the moments: an area or a width is an
// amount, and a point in time is none.
func (inst amountGloss) amountOnly() amountGloss {
	if inst.mediaType == gloss.MediaTypeEpoch {
		return amountGloss{}
	}
	return inst
}

// text writes v where a sentence has room for it.
func (inst amountGloss) text(v float64) string {
	if inst.format != nil {
		return inst.format(v)
	}
	return humanfmt.Number(v)
}

// difference writes the distance between two values of the column, sign first:
// a size under zero is no size to gloss/bytes, and the distance between two
// moments is a span.
func (inst amountGloss) difference(d float64) string {
	of := inst
	if inst.mediaType == gloss.MediaTypeEpoch {
		unit := inst.params[gloss.ParamUnit]
		if unit == "" {
			unit = gloss.UnitSecond
		}
		span, _ := declaredColumnCatalog().ParseColumn("d@" + gloss.MediaTypeDuration + ";" + gloss.ParamUnit + "=" + unit)
		of = amountGloss{format: gloss.NumberFormat(span.Instance)}
	}
	if d < 0 {
		return "-" + of.text(math.Abs(d))
	}
	return of.text(d)
}

// notation is how an axis of the column writes its ticks, where there is a way
// that keeps them round and short; nil leaves them bare numbers.
func (inst amountGloss) notation() finddivisions.NotatorI {
	switch inst.mediaType {
	case gloss.MediaTypeBytes:
		return finddivisions.UnitsBinary("B")
	case gloss.MediaTypePercent:
		if inst.params[gloss.ParamUnit] == gloss.UnitShare {
			return finddivisions.NotatorFunc(distPercentTick)
		}
		return finddivisions.Units{Symbol: "%"}
	case gloss.MediaTypeDuration:
		if inst.params[gloss.ParamUnit] == gloss.UnitSecond {
			return finddivisions.UnitsSeconds
		}
	}
	return nil
}
