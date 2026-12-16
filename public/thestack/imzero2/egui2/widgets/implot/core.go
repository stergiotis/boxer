package implot

import (
	"math"
	"time"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// Range is a closed interval in plot space. Plot space is float64
// throughout (ADR-0149 SD4); pixels appear only at emission.
type Range struct {
	Min float64
	Max float64
}

func (r Range) Size() float64 { return r.Max - r.Min }

func (r Range) Contains(v float64) bool { return v >= r.Min && v <= r.Max }

// Clamp returns v limited to the range.
func (r Range) Clamp(v float64) float64 {
	if v < r.Min {
		return r.Min
	}
	if v > r.Max {
		return r.Max
	}
	return v
}

// sanitize enforces a non-empty, finite, ordered range so the transform
// stays invertible: NaN/Inf endpoints reset to the unit range, inverted
// endpoints swap, and a degenerate range is widened around its center —
// ImPlot's constraint behavior, condensed.
func (r Range) sanitize() Range {
	if math.IsNaN(r.Min) || math.IsInf(r.Min, 0) || math.IsNaN(r.Max) || math.IsInf(r.Max, 0) {
		return Range{0, 1}
	}
	if r.Min > r.Max {
		r.Min, r.Max = r.Max, r.Min
	}
	if r.Size() < minRangeSize {
		c := (r.Min + r.Max) / 2
		return Range{c - minRangeSize/2, c + minRangeSize/2}
	}
	return r
}

const minRangeSize = 1e-12

// AxisFlags configures one axis at Setup time.
type AxisFlags uint32

const (
	AxisFlagsNone AxisFlags = 0
	// AxisFlagsAutoFit refits the axis to the frame's data every frame.
	AxisFlagsAutoFit AxisFlags = 1 << 0
	// AxisFlagsNoGrid suppresses the grid lines for this axis.
	AxisFlagsNoGrid AxisFlags = 1 << 1
	// AxisFlagsNoTickLabels suppresses the tick labels (marks remain).
	AxisFlagsNoTickLabels AxisFlags = 1 << 2
	// AxisFlagsFollow keeps refitting the axis to the data until the user
	// pans or zooms it; a double-click (or context-menu) fit resumes
	// following. The egui_plot auto-bounds model, carried over for the
	// monitoring panels whose data is a rolling window — not an upstream
	// ImPlot flag.
	AxisFlagsFollow AxisFlags = 1 << 3
	// AxisFlagsNoPan stops gestures translating this axis: a drag moves
	// only the other one. The axis still zooms, about its own centre.
	AxisFlagsNoPan AxisFlags = 1 << 4
	// AxisFlagsNoZoom stops gestures scaling this axis: the wheel, box-zoom
	// and a double-click fit leave its span alone, so a caller that derives
	// the span from the plot-area height keeps a constant pixels-per-unit.
	// Panning still slides the window, which is how a depth axis scrolls.
	AxisFlagsNoZoom AxisFlags = 1 << 5
	// AxisFlagsLock is NoPan|NoZoom: the range is the caller's alone, and
	// no gesture changes it — upstream's ImPlotAxisFlags_Lock, which locks
	// both ends together.
	AxisFlagsLock = AxisFlagsNoPan | AxisFlagsNoZoom
)

// Cond controls when SetupAxisLimits applies, mirroring ImPlot's ImPlotCond.
type Cond uint8

const (
	// CondOnce applies the limits only the first time this plot id is seen.
	CondOnce Cond = iota
	// CondAlways applies the limits every frame (the axis is then not
	// user-navigable).
	CondAlways
)

// tick is one located axis tick in plot space, with its formatted label.
type tick struct {
	value float64
	major bool
	label string // empty for minor ticks
}

// ScaleE selects an axis scale, mirroring ImPlotScale. Time is a linear
// transform with the time locator/formatter; Log10 and SymLog change the
// value↔pixel mapping itself.
type ScaleE uint8

const (
	ScaleLinear ScaleE = iota
	// ScaleTime treats values as Unix seconds, labelled in UTC (ImPlot's
	// default) unless SetupAxisTimeZone names another zone.
	ScaleTime
	ScaleLog10
	// ScaleSymLog is ImPlot's asinh-based symmetric log: linear near
	// zero, logarithmic in both tails.
	ScaleSymLog
)

// scaleFwd / scaleInv are the plot-value ↔ transformed-space maps; nil
// means identity (linear and time). Log10 guards non-positive input the
// way ImPlot's TransformForward_Log10 does.
func scaleFwd(s ScaleE) func(float64) float64 {
	switch s {
	case ScaleLog10:
		return func(v float64) float64 {
			if v <= 0 {
				v = 5e-324
			}
			return math.Log10(v)
		}
	case ScaleSymLog:
		return func(v float64) float64 { return 2 * math.Asinh(v/2) }
	}
	return nil
}

func scaleInv(s ScaleE) func(float64) float64 {
	switch s {
	case ScaleLog10:
		return func(t float64) float64 { return math.Pow(10, t) }
	case ScaleSymLog:
		return func(t float64) float64 { return 2 * math.Sinh(t/2) }
	}
	return nil
}

// sanitizeScaled is sanitize plus the per-scale domain constraint: a log
// axis must stay strictly positive (ImPlot constrains the same way).
func sanitizeScaled(r Range, s ScaleE) Range {
	r = r.sanitize()
	if s == ScaleLog10 {
		if r.Max <= 0 {
			return Range{1e-3, 1}
		}
		if r.Min <= 0 {
			r.Min = r.Max * 1e-4
		}
	}
	return r
}

// tickPxPerMajorX and tickPxPerMajorY are the distances, in pixels, the
// default locator aims to put between two labelled ticks. A label on the
// x axis is as wide as its digits, and the search takes a coarser step when
// its labels are wider than that; a label on the y axis is one
// line high wherever it stands, so that axis can carry more of them.
const (
	tickPxPerMajorX = float32(90)
	tickPxPerMajorY = float32(52)
)

// tickMinorMinPx is the least distance between two minor ticks. A major
// interval is not subdivided more finely than that.
const tickMinorMinPx = 14.0

// tickIntervalsMost bounds the major intervals asked of one axis.
const tickIntervalsMost = 16

// axisTicks is what the linear locator keeps of one axis between calls: the
// layout it made last, the arguments it made it for, and with them the step
// the next search holds on to. The zero value is an axis not located yet.
type axisTicks struct {
	layout finddivisions.AxisLayout
	rng    Range
	opts   tickOpts
}

// tickOpts are the arguments of the linear locator beside the range.
type tickOpts struct {
	sizePx     float32 // the axis's length
	pxPerMajor float32 // the distance it wants between two labels
	fit        bool    // whether labels lie along the axis and must clear each other
}

// tickMeasurer gives the tick search the widths the labels are drawn with.
// The plot's sizes are in points of the canvas, hence the 72 dpi below.
type tickMeasurer struct{}

func (tickMeasurer) MeasureSingleLine(s string, fontSizePt float64, _ float64) float64 {
	return float64(monoTextWidth(s, float32(fontSizePt)))
}

// locateTicks is the linear locator: labelled major ticks at multiples of a
// step of 1, 2 or 5 × 10^k, about pxPerMajor pixels apart, and minor ticks
// between them. The step and the notation come from the viewport search of
// package finddivisions (ADR-0423), which answers from the range's size and
// not from where it lies, so a pan moves the ticks with the data.
//
// Density is the search's only term here: the step is the member of the set
// nearest to the distance asked for, and no round number is preferred to
// another at the price of fewer labels or more.
//
// It departs from ImPlot's locator, which takes few major ticks and labels
// its minor ticks as well, pruning every other label when they crowd.
func (inst *axisTicks) locateTicks(rng Range, opts tickOpts, dst []tick) []tick {
	dst = dst[:0]
	rng = rng.sanitize()
	if !(opts.pxPerMajor > 0) || !(opts.sizePx > 0) {
		return dst
	}
	if rng != inst.rng || opts != inst.opts || len(inst.layout.TickValues) == 0 {
		// A whole number of intervals, so that a gutter that moves by a
		// pixel does not move the step.
		intervals := min(max(math.Round(float64(opts.sizePx/opts.pxPerMajor)), 1), tickIntervalsMost)
		search := finddivisions.ViewportOptions{
			AxisLengthPx: float64(opts.sizePx),
			SpacingPx:    float64(opts.sizePx) / intervals,
			Weights:      finddivisions.ViewportDensityOnly,
			PrevStep:     inst.layout.Step,
		}
		if opts.fit {
			search.Measurer = tickMeasurer{}
			search.FontSizePt = tickFontSize
			search.Dpi = 72
			search.LabelGapPx = tickLabelGap
		}
		inst.layout = finddivisions.Viewport(rng.Min, rng.Max, search, inst.layout)
		inst.rng, inst.opts = rng, opts
	}
	layout := &inst.layout
	if len(layout.TickValues) == 0 {
		return dst
	}
	stepPx := float64(opts.sizePx) * layout.Step / rng.Size()
	nMinor := layout.MinorParts(stepPx, tickMinorMinPx)
	minors := func(major float64) {
		for k := 1; k < nMinor; k++ {
			if mv := major + float64(k)*layout.Step/float64(nMinor); rng.Contains(mv) {
				dst = append(dst, tick{value: mv})
			}
		}
	}
	// The interval that the range cuts at its lower end has minor ticks too.
	minors(layout.TickValues[0] - layout.Step)
	for i, v := range layout.TickValues {
		dst = append(dst, tick{value: v, major: true, label: layout.TickLabels[i]})
		minors(v)
	}
	return dst
}

// filterTicksInRange copies the caller-supplied SetupAxisTicks ticks
// that fall inside the (sanitized) visible range into dst.
func filterTicksInRange(rng Range, src []tick, dst []tick) []tick {
	dst = dst[:0]
	rng = rng.sanitize()
	for _, t := range src {
		if rng.Contains(t.value) {
			dst = append(dst, t)
		}
	}
	return dst
}

// locateTicksScaled locates the axis's ticks on its scale. SymLog uses the
// linear locator on raw values — an approximation recorded in the package
// doc; Log10 and Time have ports of upstream's, which have their own ladders
// and ignore pxPerMajor.
func (inst *axisState) locateTicksScaled(opts tickOpts, dst []tick) []tick {
	switch inst.scale {
	case ScaleLog10:
		return locateTicksLog10(inst.rng, dst)
	case ScaleTime:
		return locateTicksTime(inst.rng, opts.sizePx, inst.loc, dst)
	}
	return inst.ticks.locateTicks(inst.rng, opts, dst)
}

// locateTicksLog10 ports ImPlot's log locator: major ticks at decades
// 10^k with minors at 2..9 × 10^k. Inside a single decade (deep zoom)
// the default locator takes over, as upstream does.
func locateTicksLog10(rng Range, dst []tick) []tick {
	dst = dst[:0]
	rng = sanitizeScaled(rng, ScaleLog10)
	kLo := int(math.Floor(math.Log10(rng.Min)))
	kHi := int(math.Ceil(math.Log10(rng.Max)))
	if kHi-kLo < 1 {
		return new(axisTicks).locateTicks(rng, tickOpts{sizePx: 300, pxPerMajor: tickPxPerMajorX}, dst)
	}
	// Each decade takes the unit of its own magnitude, since on a log axis
	// that is what a label is read for.
	decade := finddivisions.UnitsCount.Each(4)
	for k := kLo; k <= kHi; k++ {
		dec := math.Pow(10, float64(k))
		if rng.Contains(dec) {
			dst = append(dst, tick{value: dec, major: true, label: decade.Text(dec)})
		}
		for m := 2; m <= 9; m++ {
			mv := float64(m) * dec
			if rng.Contains(mv) {
				dst = append(dst, tick{value: mv})
			}
		}
	}
	return dst
}

// timeStep is one rung of the time-unit ladder. Month and year rungs walk
// calendar boundaries instead of fixed seconds.
type timeStep struct {
	sec    float64 // nominal length; calendar rungs approximate
	months int     // 0 = fixed-duration rung
	format string  // Go reference-time layout for tick labels
}

var timeSteps = []timeStep{
	{1, 0, "15:04:05"}, {5, 0, "15:04:05"}, {15, 0, "15:04:05"}, {30, 0, "15:04:05"},
	{60, 0, "15:04"}, {300, 0, "15:04"}, {900, 0, "15:04"}, {1800, 0, "15:04"},
	{3600, 0, "15:04"}, {3 * 3600, 0, "15:04"}, {6 * 3600, 0, "Jan 2 15:04"},
	{12 * 3600, 0, "Jan 2 15:04"}, {86400, 0, "Jan 2"}, {7 * 86400, 0, "Jan 2"},
	{2629800, 1, "Jan '06"}, {3 * 2629800, 3, "Jan '06"}, {6 * 2629800, 6, "Jan '06"},
	{31557600, 12, "2006"}, {10 * 31557600, 120, "2006"}, {100 * 31557600, 1200, "2006"},
}

// locateTicksTime ports the shape of ImPlot's time locator: pick the
// smallest unit whose tick count fits the pixel density, snap the first
// tick to that unit's boundary, and walk. Minor ticks and the two-level
// context labels of upstream are deferred (package doc).
//
// Boundaries and labels are in loc (nil is UTC). Rungs of a day or more walk
// the zone's calendar, so a tick is a local midnight and a day with a DST
// change is 23 or 25 hours long; weeks start on a Monday. Rungs of several
// hours fall on the same wall-clock hours of every local day. Rungs of an
// hour or less step evenly from a local hour boundary, so where the clocks
// go back an hour's labels repeat rather than leaving a gap.
func locateTicksTime(rng Range, sizePx float32, loc *time.Location, dst []tick) []tick {
	dst = dst[:0]
	if loc == nil {
		loc = time.UTC
	}
	rng = rng.sanitize()
	nMax := max(int(math.Round(float64(sizePx)/110.0)), 2)
	span := rng.Size()
	step := timeSteps[len(timeSteps)-1]
	for _, s := range timeSteps {
		if span/s.sec <= float64(nMax) {
			step = s
			break
		}
	}
	tMin := time.Unix(int64(math.Floor(rng.Min)), 0).In(loc)
	// emit appends cur unless it lies outside the range or does not advance
	// (a wall-clock time a DST change skipped normalizes onto its neighbour),
	// and reports whether the walk should go on.
	emit := func(cur time.Time) bool {
		v := float64(cur.Unix())
		if v > rng.Max {
			return false
		}
		if rng.Contains(v) && (len(dst) == 0 || v > dst[len(dst)-1].value) {
			dst = append(dst, tick{value: v, major: true, label: cur.Format(step.format)})
		}
		return true
	}
	y, mo, d := tMin.Date()
	switch {
	case step.months > 0:
		monthsSinceZero := (y*12 + int(mo) - 1) / step.months * step.months
		for i := 0; len(dst) < 64; i++ {
			if !emit(time.Date(monthsSinceZero/12, time.Month(monthsSinceZero%12+1+i*step.months), 1, 0, 0, 0, 0, loc)) {
				break
			}
		}
	case step.sec >= 86400:
		days := int(step.sec / 86400)
		// Civil days since Monday 1969-12-29, floored to the step.
		civil := int(time.Date(y, mo, d, 0, 0, 0, 0, time.UTC).Unix()/86400) + 3
		first := civil - ((civil%days)+days)%days - 3
		for i := 0; len(dst) < 128; i++ {
			if !emit(time.Date(1970, 1, 1+first+i*days, 0, 0, 0, 0, loc)) {
				break
			}
		}
	case step.sec > 3600:
		hours := int(step.sec / 3600)
		h0 := tMin.Hour() / hours * hours
		for i := 0; len(dst) < 128; i++ {
			if !emit(time.Date(y, mo, d, h0+i*hours, 0, 0, 0, loc)) {
				break
			}
		}
	default:
		// The hour boundary is found in absolute time, by taking the wall
		// clock's minutes and seconds off: time.Date of an hour the clocks
		// repeat may pick its later instance and skip ticks.
		dur := time.Duration(step.sec * float64(time.Second))
		hour := tMin.Add(-time.Duration(tMin.Minute())*time.Minute - time.Duration(tMin.Second())*time.Second)
		cur := hour.Add(tMin.Sub(hour) / dur * dur)
		for len(dst) < 128 {
			if !emit(cur) {
				break
			}
			cur = cur.Add(dur)
		}
	}
	return dst
}

// transform maps plot space to canvas-relative pixels through the axis
// scales: value → transformed space (fwd) → affine → pixels. Built once
// per frame; float64 until the final cast (SD4). y is inverted:
// plot-space up is pixel-space down. Nil fwd/inv means identity.
type transform struct {
	fwdX, invX   func(float64) float64
	fwdY, invY   func(float64) float64
	txmin, tymin float64 // transformed-space minimums
	sx, sy       float64 // px per transformed unit
	px0, py0     float64 // plot-area origin (canvas px)
	plotW, plotH float64 // plot-area size (canvas px)
}

func newTransform(xr, yr Range, xs, ys ScaleE, areaX, areaY, areaW, areaH float32) transform {
	xr = sanitizeScaled(xr, xs)
	yr = sanitizeScaled(yr, ys)
	t := transform{
		fwdX: scaleFwd(xs), invX: scaleInv(xs),
		fwdY: scaleFwd(ys), invY: scaleInv(ys),
		px0: float64(areaX), py0: float64(areaY),
		plotW: float64(areaW), plotH: float64(areaH),
	}
	tx0, tx1 := apply(t.fwdX, xr.Min), apply(t.fwdX, xr.Max)
	ty0, ty1 := apply(t.fwdY, yr.Min), apply(t.fwdY, yr.Max)
	t.txmin, t.tymin = tx0, ty0
	t.sx = float64(areaW) / (tx1 - tx0)
	t.sy = float64(areaH) / (ty1 - ty0)
	return t
}

func apply(f func(float64) float64, v float64) float64 {
	if f == nil {
		return v
	}
	return f(v)
}

func (t transform) pxX(v float64) float32 {
	return float32(t.px0 + (apply(t.fwdX, v)-t.txmin)*t.sx)
}

func (t transform) pxY(v float64) float32 {
	return float32(t.py0 + t.plotH - (apply(t.fwdY, v)-t.tymin)*t.sy)
}

// plotX / plotY invert the transform (canvas px → plot space), used by
// interactions: pan deltas, zoom anchors, box-zoom corners, hover
// readout. Because they run through the scale's inverse, pixel-space
// gesture math stays correct on any monotone scale.
func (t transform) plotX(px float32) float64 {
	return apply(t.invX, t.txmin+(float64(px)-t.px0)/t.sx)
}

func (t transform) plotY(px float32) float64 {
	return apply(t.invY, t.tymin+(t.py0+t.plotH-float64(px))/t.sy)
}

func (t transform) valid() bool {
	return t.sx != 0 && t.sy != 0 && !math.IsNaN(t.sx) && !math.IsNaN(t.sy) &&
		!math.IsInf(t.sx, 0) && !math.IsInf(t.sy, 0)
}
