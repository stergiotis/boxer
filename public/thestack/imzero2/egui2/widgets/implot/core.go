package implot

import (
	"math"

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
	c := r.Min + (r.Max-r.Min)/2
	if least := minRangeSize * max(1, math.Abs(c)); r.Size() < least {
		// Twice the least size, so that a second call keeps the range.
		return Range{c - least, c + least}
	}
	return r
}

// fitted is the range an axis takes to show data between r's ends. Data of a
// single value has no extent to fit to, and sanitize would show it at the
// least size there is, with ticks of 1e-12: a zero gets the unit range, an
// instant the second around it, any other value half of itself to each side.
func (r Range) fitted(scale ScaleE) Range {
	if c := r.Min + (r.Max-r.Min)/2; r.Size() <= minRangeSize*math.Abs(c) {
		switch {
		case scale == ScaleTime:
			r = Range{c - 0.5, c + 0.5}
		case c == 0:
			r = Range{0, 1}
		default:
			half := math.Abs(c) / 2
			r = Range{c - half, c + half}
		}
	}
	return r.sanitize()
}

// minRangeSize is the least size of a visible range, for values beyond 1 as a
// fraction of the value. A fixed size is below the spacing of float64 at
// large values: 1e-12 is lost from 8192 on, and a Unix timestamp is 1.7e9.
// This fraction leaves some thousands of float64 steps in the range.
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
	// AxisFlagsInvert reverses the axis direction: larger values run left on X
	// or downward on Y (standard depth, oceanography, and image coordinates).
	AxisFlagsInvert AxisFlags = 1 << 6
)

// ResampleModeE controls render-time peak-preserving line resampling in
// [Plot.Line] via [Plot.SetupLineResampling].
type ResampleModeE uint8

const (
	// ResampleModeAuto applies peak-preserving M4 resampling automatically when a
	// monotonic line series exceeds 4 samples per horizontal plot pixel.
	// Non-monotonic parametric curves pass through untouched.
	ResampleModeAuto ResampleModeE = iota
	// ResampleModeOff disables render-time resampling and emits every vertex.
	ResampleModeOff
	// ResampleModeM4 enables M4 resampling (identical to ResampleModeAuto when dense).
	ResampleModeM4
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
	// ScaleSymLog is smooth asinh-based symmetric log: linear near zero
	// (configured by SetupAxisSymLog, default linthresh = 2), logarithmic in
	// both tails.
	ScaleSymLog
)

func log10Fwd(v float64) float64 {
	if v <= 0 {
		v = 5e-324
	}
	return math.Log10(v)
}

func log10Inv(t float64) float64 {
	return math.Pow(10, t)
}

func symLogDefaultFwd(v float64) float64 {
	return finddivisions.SymLogForward(v, defaultSymLogLinThresh)
}

func symLogDefaultInv(t float64) float64 {
	return finddivisions.SymLogInverse(t, defaultSymLogLinThresh)
}

// scaleFwd / scaleInv are the plot-value ↔ transformed-space maps; nil
// means identity (linear and time). Log10 guards non-positive input the
// way ImPlot's TransformForward_Log10 does for direct pxX/pxY calls; item
// renderers additionally break/skip non-positive coordinates via validX/validY.
func scaleFwd(s ScaleE, linthresh float64) func(float64) float64 {
	switch s {
	case ScaleLog10:
		return log10Fwd
	case ScaleSymLog:
		c := linthresh
		if !(c > 0) || math.IsInf(c, 0) || math.IsNaN(c) {
			c = defaultSymLogLinThresh
		}
		if c == defaultSymLogLinThresh {
			return symLogDefaultFwd
		}
		return func(v float64) float64 { return finddivisions.SymLogForward(v, c) }
	}
	return nil
}

func scaleInv(s ScaleE, linthresh float64) func(float64) float64 {
	switch s {
	case ScaleLog10:
		return log10Inv
	case ScaleSymLog:
		c := linthresh
		if !(c > 0) || math.IsInf(c, 0) || math.IsNaN(c) {
			c = defaultSymLogLinThresh
		}
		if c == defaultSymLogLinThresh {
			return symLogDefaultInv
		}
		return func(t float64) float64 { return finddivisions.SymLogInverse(t, c) }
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
	by     finddivisions.NotatorI
}

// tickOpts are the arguments of a locator beside the range.
type tickOpts struct {
	sizePx     float32 // the axis's length
	pxPerMajor float32 // the distance it wants between two labels
	fit        bool    // whether labels lie along the axis and must clear each other
}

// spacing is the distance a search is asked for: that of a whole number of
// intervals, so that a gutter that moves by a pixel does not move the step.
func (inst tickOpts) spacing() float64 {
	intervals := min(max(math.Round(float64(inst.sizePx/inst.pxPerMajor)), 1), tickIntervalsMost)
	return float64(inst.sizePx) / intervals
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
func (inst *axisTicks) locateTicks(rng Range, opts tickOpts, notator finddivisions.NotatorI, dst []tick) []tick {
	dst = dst[:0]
	rng = rng.sanitize()
	if !(opts.pxPerMajor > 0) || !(opts.sizePx > 0) {
		return dst
	}
	if rng != inst.rng || opts != inst.opts || !sameNotator(inst.by, notator) || len(inst.layout.TickValues) == 0 {
		search := finddivisions.ViewportOptions{
			AxisLengthPx: float64(opts.sizePx),
			SpacingPx:    opts.spacing(),
			Weights:      finddivisions.ViewportDensityOnly,
			PrevStep:     inst.layout.Step,
			Notator:      notator,
		}
		if opts.fit {
			search.Measurer = tickMeasurer{}
			search.FontSizePt = tickFontSize
			search.Dpi = 72
			search.LabelGapPx = tickLabelGap
		}
		inst.layout = finddivisions.Viewport(rng.Min, rng.Max, search, inst.layout)
		inst.rng, inst.opts, inst.by = rng, opts, notator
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

// locateTicksScaled locates the axis's ticks on its scale: linear ticks for
// ScaleLinear, calendar boundaries for ScaleTime, decade ticks for ScaleLog10,
// and symmetric-log ticks for ScaleSymLog.
func (inst *axisState) locateTicksScaled(opts tickOpts, dst []tick) []tick {
	switch inst.scale {
	case ScaleLog10:
		return inst.log.locateTicks(inst.rng, opts, inst.notator, dst)
	case ScaleSymLog:
		return inst.symlog.locateTicks(inst.rng, inst.effectiveSymLogLinThresh(), opts, inst.notator, dst)
	case ScaleTime:
		return inst.time.locateTicks(inst.rng, opts, inst.loc, dst)
	}
	return inst.ticks.locateTicks(inst.rng, opts, inst.notator, dst)
}

// transform maps plot space to canvas-relative pixels through the axis
// scales: value → transformed space (fwd) → affine → pixels. Built once
// per frame; float64 until the final cast (SD4). y is inverted by default
// (plot-space up is pixel-space down) unless invertY is set; x increases
// right by default unless invertX is set. Nil fwd/inv means identity.
type transform struct {
	fwdX, invX       func(float64) float64
	fwdY, invY       func(float64) float64
	txmin, tymin     float64 // transformed-space minimums
	xMin, yMin       float64 // plot-space sanitized minimums
	sx, sy           float64 // px per transformed unit
	px0, py0         float64 // plot-area origin (canvas px)
	plotW, plotH     float64 // plot-area size (canvas px)
	invertX, invertY bool
	logX, logY       bool
}

func newTransform(xr, yr Range, xs, ys ScaleE, areaX, areaY, areaW, areaH float32) transform {
	x := axisState{rng: xr, scale: xs, symLogLinThresh: defaultSymLogLinThresh}
	y := axisState{rng: yr, scale: ys, symLogLinThresh: defaultSymLogLinThresh}
	return newAxisTransform(&x, &y, areaX, areaY, areaW, areaH)
}

func newAxisTransform(x, y *axisState, areaX, areaY, areaW, areaH float32) transform {
	xr := sanitizeScaled(x.rng, x.scale)
	yr := sanitizeScaled(y.rng, y.scale)
	t := transform{
		fwdX:    scaleFwd(x.scale, x.effectiveSymLogLinThresh()),
		invX:    scaleInv(x.scale, x.effectiveSymLogLinThresh()),
		fwdY:    scaleFwd(y.scale, y.effectiveSymLogLinThresh()),
		invY:    scaleInv(y.scale, y.effectiveSymLogLinThresh()),
		xMin:    xr.Min,
		yMin:    yr.Min,
		px0:     float64(areaX),
		py0:     float64(areaY),
		plotW:   float64(areaW),
		plotH:   float64(areaH),
		invertX: x.flags&AxisFlagsInvert != 0,
		invertY: y.flags&AxisFlagsInvert != 0,
		logX:    x.scale == ScaleLog10,
		logY:    y.scale == ScaleLog10,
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
	off := (apply(t.fwdX, v) - t.txmin) * t.sx
	if t.invertX {
		return float32(t.px0 + t.plotW - off)
	}
	return float32(t.px0 + off)
}

func (t transform) pxY(v float64) float32 {
	off := (apply(t.fwdY, v) - t.tymin) * t.sy
	if t.invertY {
		return float32(t.py0 + off)
	}
	return float32(t.py0 + t.plotH - off)
}

// plotX / plotY invert the transform (canvas px → plot space), used by
// interactions: pan deltas, zoom anchors, box-zoom corners, hover
// readout. Because they run through the scale's inverse, pixel-space
// gesture math stays correct on any monotone scale, normal or inverted.
func (t transform) plotX(px float32) float64 {
	if t.invertX {
		return apply(t.invX, t.txmin+(t.px0+t.plotW-float64(px))/t.sx)
	}
	return apply(t.invX, t.txmin+(float64(px)-t.px0)/t.sx)
}

func (t transform) plotY(px float32) float64 {
	if t.invertY {
		return apply(t.invY, t.tymin+(float64(px)-t.py0)/t.sy)
	}
	return apply(t.invY, t.tymin+(t.py0+t.plotH-float64(px))/t.sy)
}

func (t transform) validX(v float64) bool {
	return isFinite(v) && (!t.logX || v > 0)
}

func (t transform) validY(v float64) bool {
	return isFinite(v) && (!t.logY || v > 0)
}

func (t transform) validPoint(x, y float64) bool {
	return t.validX(x) && t.validY(y)
}

func (t transform) valid() bool {
	return t.sx != 0 && t.sy != 0 && !math.IsNaN(t.sx) && !math.IsNaN(t.sy) &&
		!math.IsInf(t.sx, 0) && !math.IsInf(t.sy, 0)
}
