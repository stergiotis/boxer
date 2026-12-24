package implot

import (
	"math"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// Text for one value on an axis: the hover readout and the TagX/TagY labels.
// Tick labels leave out what their neighbours share (Oct '26, 15:04); a
// readout or a tag names a single instant and carries the date, at the
// precision of the tick ladder's current unit — upstream's mouse-cursor time
// format, except that the date is never left out.

// timeCursorLayout picks the layout and truncation for an instant on a
// ScaleTime axis whose major ticks step by stepSec seconds.
func timeCursorLayout(stepSec float64) (layout string, trunc time.Duration) {
	switch {
	case stepSec < 1:
		return "2006-01-02 15:04:05.000", time.Millisecond
	case stepSec < 60:
		return "2006-01-02 15:04:05", time.Second
	case stepSec < 86400:
		return "2006-01-02 15:04", time.Minute
	case stepSec < 7*86400:
		return "2006-01-02 15:04", time.Hour
	}
	return "2006-01-02", 24 * time.Hour
}

// formatTimeCursor prints Unix seconds v as an instant in loc (nil is UTC)
// at the precision a tick step of stepSec warrants. Outside UTC an instant
// with a time of day carries the zone's abbreviation, which also tells apart
// the two readings of an hour the clocks go back over. A value no time.Time
// can hold prints as a number.
func formatTimeCursor(v float64, stepSec float64, loc *time.Location) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e15 {
		return strconv.FormatFloat(v, 'g', 6, 64)
	}
	if loc == nil {
		loc = time.UTC
	}
	layout, trunc := timeCursorLayout(stepSec)
	t := time.Unix(int64(math.Floor(v)), 0).In(loc)
	if trunc == time.Millisecond {
		// Rounded, since a float64 holds a thousandth only nearly.
		t = time.UnixMilli(int64(math.Round(v * 1000))).In(loc)
	}
	if trunc == time.Hour {
		// The layout prints minutes; take the wall clock's off. Truncate
		// would round in absolute time, off the hour in a zone whose offset
		// is not whole hours.
		t = t.Add(-time.Duration(t.Minute())*time.Minute - time.Duration(t.Second())*time.Second)
	}
	s := t.Format(layout)
	if trunc < 24*time.Hour && loc != time.UTC && loc.String() != "UTC" {
		s += " " + t.Format("MST")
	}
	return s
}

// majorTickStep is the spacing of the first two major ticks, which on a
// located time axis is the ladder's current unit. With fewer than two the
// visible span stands in: the axis then shows less than two units.
func majorTickStep(ticks []tick, rng Range) float64 {
	first := math.NaN()
	for i := range ticks {
		if !ticks[i].major {
			continue
		}
		if math.IsNaN(first) {
			first = ticks[i].value
			continue
		}
		return ticks[i].value - first
	}
	return rng.Size()
}

// valueForm is how a value of the axis is written: as its ticks are, where
// the linear locator placed them, and in the form ticks at those places would
// have where the caller placed them or there are none. An axis whose values
// run over magnitudes has no one form, and gives each value its own unit; a
// log axis in a view narrower than a decade has one.
func (ax *axisState) valueForm(ticks []tick, sig int) finddivisions.Notation {
	if ax.scale == ScaleLog10 && ax.log.layout.LogStep.Linear > 0 {
		return ax.log.layout.Notation
	}
	if ax.scale == ScaleSymLog && ax.symlog.layout.SymLogStep.Linear > 0 {
		return ax.symlog.layout.Notation
	}
	if ax.scale != ScaleLinear {
		rng := ax.rng.sanitize()
		return ax.standalone(max(math.Abs(rng.Min), math.Abs(rng.Max)), sig)
	}
	if len(ax.ticks.layout.TickValues) > 0 {
		return ax.ticks.layout.Notation
	}
	rng := ax.rng.sanitize()
	most := 0.0
	for i := range ticks {
		if ticks[i].major {
			most = max(most, math.Abs(ticks[i].value))
		}
	}
	if most == 0 {
		most = max(math.Abs(rng.Min), math.Abs(rng.Max))
	}
	// The power of ten of the step and not its grain: the caller's ticks may
	// stand a third apart.
	grain := 0
	if step := math.Abs(majorTickStep(ticks, rng)); step > 0 && !math.IsInf(step, 0) {
		grain = int(math.Floor(math.Log10(step) + 1e-9))
	}
	form, _ := ax.notation().Notation(grain, most)
	return form
}

// valueText prints a value that stands alone in the axis's unit, with sig
// significant digits and at least two decimals more than the ticks, which is
// about a pixel. A value far from the unit — 1200 on an axis in millions —
// takes the unit of its own magnitude.
func (ax *axisState) valueText(ticks []tick, v float64, sig int) string {
	form := ax.valueForm(ticks, sig)
	if form.Kind == finddivisions.NotationKindFunc && (ax.scale == ScaleLog10 || ax.scale == ScaleSymLog) {
		// A function pads its decimals, so it is asked for fewer digits.
		return ax.standalone(v, min(sig, 4)).Text(v)
	}
	if size := form.UnitSize(); size != 1 && (math.Abs(v) < 0.01*size || math.Abs(v) >= 1e4*size) {
		form = ax.standalone(v, sig)
	}
	return form.Value(v, 2, sig)
}

// axisValueText prints v for the axis with the given state and this frame's
// ticks: a dated instant on a ScaleTime axis, otherwise the number in the
// axis's unit with six significant digits.
func axisValueText(ax *axisState, ticks []tick, v float64) string {
	if ax.scale == ScaleTime {
		return formatTimeCursor(v, majorTickStep(ticks, ax.rng), ax.loc)
	}
	return ax.valueText(ticks, v, 6)
}

// axisTagText labels a TagX/TagY: as axisValueText, with four significant
// digits, since a tag stands in the gutter beside the tick labels.
func axisTagText(ax *axisState, ticks []tick, v float64) string {
	if ax.scale == ScaleTime {
		return formatTimeCursor(v, majorTickStep(ticks, ax.rng), ax.loc)
	}
	return ax.valueText(ticks, v, 4)
}

// readoutText is the hover readout for primary plot-space position (x, y).
func (st *plotState) readoutText(x float64, y float64) string {
	return axisValueText(&st.x, st.ticksX, x) + ", " + axisValueText(&st.y, st.ticksY, y)
}

// readoutTextAt is the hover readout at canvas position (px, py), appending
// secondary axis coordinates whenever AxisX2 or AxisY2 is active.
func (st *plotState) readoutTextAt(tr transform, tr2 transform, px, py float32) string {
	xStr := axisValueText(&st.x, st.ticksX, tr.plotX(px))
	if st.x2Active {
		xStr += " (" + axisValueText(&st.x2, st.ticksX2, tr2.plotX(px)) + ")"
	}
	yStr := axisValueText(&st.y, st.ticksY, tr.plotY(py))
	if st.y2Active {
		yStr += " | " + axisValueText(&st.y2, st.ticksY2, tr2.plotY(py))
	}
	return xStr + ", " + yStr
}
