package finddivisions

import (
	"math"
)

// NotateTicks chooses the notation of ticks that were placed without one, by
// Heckbert, Nelder or a caller, and writes their labels in it.
func NotateTicks(ticks []float64, notator NotatorI) (notation Notation, labels []string) {
	if notator == nil {
		notator = UnitsCount
	}
	// Ticks need not be multiples of the step between them, so each tick is
	// asked for its decimals.
	grain, most, known := 0, 0.0, false
	for _, v := range ticks {
		most = math.Max(most, math.Abs(v))
	}
	scale := 1.0
	if units, ok := notator.(Units); ok && units.Binary {
		notator, scale = units.inPrefix(most)
	}
	for _, v := range ticks {
		// What is left of a zero after rounding would ask for every decimal.
		if math.Abs(v) <= most*1e-12 {
			continue
		}
		if g, ok := Grain(v / scale); ok && (!known || g < grain) {
			grain, known = g, true
		}
	}
	notation, _ = notator.Notation(grain, most/scale)
	if scale != 1 {
		notation.Scale = scale
	}
	labels = make([]string, len(ticks))
	for i, v := range ticks {
		if math.Abs(v) <= most*1e-12 {
			v = 0
		}
		labels[i] = notation.Text(v)
	}
	return
}

// NotationScorer is the LegibilityScorerI of an axis labelled in one
// notation: a candidate is scored by how the notation reads and by the room
// its widest label has, and one whose labels touch is rejected.
type NotationScorer struct {
	Notator NotatorI
	// AxisLengthPx is the length on which the axis's range is drawn.
	AxisLengthPx float64
	Measurer     TextMeasurerI
	FontSizePt   float64
	Dpi          float64
	// LabelExtentPx, where positive, is the room a label takes along the axis
	// whatever its text (e.g. line height on a vertical axis). It replaces
	// the measured width.
	LabelExtentPx float64
}

// Score implements LegibilityScorerI.
func (inst NotationScorer) Score(lmin, lmax, lstep, dmin, dmax float64) (score float64) {
	notation, score := inst.notation(lmin, lmax, lstep)
	span := math.Max(dmax, lmax) - math.Min(dmin, lmin)
	if !(span > 0) {
		span = dmax - dmin
	}
	if !(span > 0) || !(inst.AxisLengthPx > 0) {
		return
	}
	extent := inst.LabelExtentPx
	if !(extent > 0) {
		if inst.Measurer == nil {
			return
		}
		extent = math.Max(
			inst.Measurer.MeasureSingleLine(notation.Text(lmin), inst.FontSizePt, inst.Dpi),
			inst.Measurer.MeasureSingleLine(notation.Text(lmax), inst.FontSizePt, inst.Dpi))
	}
	free := inst.AxisLengthPx*lstep/span - extent
	if free <= 0 {
		return math.Inf(-1)
	}
	return (score + overlapScore(free, inst.FontSizePt, inst.Dpi)) / 2
}

// Format implements LegibilityScorerI.
func (inst NotationScorer) Format(lmin, lmax, lstep, _, _ float64) (labels []string) {
	notation, _ := inst.notation(lmin, lmax, lstep)
	ticks := GenerateTicks(lmin, lmax, lstep)
	labels = make([]string, len(ticks))
	for i, v := range ticks {
		labels[i] = notation.Text(v)
	}
	return
}

func (inst NotationScorer) notation(lmin, lmax, lstep float64) (notation Notation, score float64) {
	notator, scale := inst.Notator, 1.0
	if notator == nil {
		notator = UnitsCount
	}
	if units, ok := notator.(Units); ok && units.Binary {
		notator, scale = units.inPrefix(math.Max(math.Abs(lmin), math.Abs(lmax)))
		lmin, lmax, lstep = lmin/scale, lmax/scale, lstep/scale
	}
	grain, _ := Grain(lstep)
	// Talbot's ticks may skip multiples of the step's number, and then start
	// on one that is not a multiple of the step.
	if math.Abs(lmin) > lstep*1e-9 {
		if g, ok := Grain(snapDecimal(lmin, lstep)); ok {
			grain = min(grain, g)
		}
	}
	notation, score = notator.Notation(grain, math.Max(math.Abs(lmin), math.Abs(lmax)))
	if scale != 1 {
		notation.Scale = scale
	}
	return
}
