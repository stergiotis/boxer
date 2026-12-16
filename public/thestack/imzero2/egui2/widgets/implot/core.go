package implot

import (
	"math"
	"strconv"
	"time"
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
// x axis is as wide as its digits, and locateTicksFitted thins the axis
// further when its labels are wider than that; a label on the y axis is one
// line high wherever it stands, so that axis can carry more of them.
const (
	tickPxPerMajorX = float32(90)
	tickPxPerMajorY = float32(52)
)

// tickMinorMinPx is the least distance between two minor ticks. A major
// interval is not subdivided more finely than that.
const tickMinorMinPx = float32(14)

// tickIntervalsMost bounds the major intervals asked of one axis.
const tickIntervalsMost = 16

// tickStep is the step of the default locator: the number 1, 2 or 5 × 10^k
// nearest, as a ratio, to raw. It returns the step's leading digit and its
// power of ten.
//
// The thresholds are the geometric means of neighbouring steps (√2, √10,
// √50), so the step taken is never more than √2.5 away from the one asked
// for in either direction.
func tickStep(raw float64) (lead int, exp int) {
	exp = int(math.Floor(math.Log10(raw)))
	switch f := raw / math.Pow10(exp); {
	case f < math.Sqrt2:
		return 1, exp
	case f < math.Sqrt(10):
		return 2, exp
	case f < math.Sqrt(50):
		return 5, exp
	}
	return 1, exp + 1
}

// tickStepFiner is the next step below lead × 10^exp.
func tickStepFiner(lead int, exp int) (finerLead int, finerExp int) {
	switch lead {
	case 5:
		return 2, exp
	case 2:
		return 1, exp
	}
	return 5, exp - 1
}

// tickStepValue is lead × 10^exp, with the power of ten applied exactly
// where it can be: a negative power is a division by 10^-exp, one correctly
// rounded operation on an exact divisor, so the step is the nearest double
// to the decimal meant (finddivisions.niceStep does the same).
func tickStepValue(lead int, exp int) float64 {
	if exp < 0 && exp >= -22 {
		return float64(lead) / math.Pow10(-exp)
	}
	return float64(lead) * math.Pow10(exp)
}

// tickMinorsPer is the number of parts a major interval of the given leading
// digit is divided into by its minor ticks, given the interval's length in
// pixels: into fifths or halves under a 1, quarters or halves under a 2,
// fifths under a 5 — the divisions whose own values are round — and the
// finest of them that keeps the minor ticks tickMinorMinPx apart. 1 is no
// minor ticks.
func tickMinorsPer(lead int, stepPx float32) int {
	var parts [2]int
	switch lead {
	case 1:
		parts = [2]int{5, 2}
	case 2:
		parts = [2]int{4, 2}
	default:
		parts = [2]int{5, 1}
	}
	for _, n := range parts {
		if stepPx/float32(n) >= tickMinorMinPx {
			return n
		}
	}
	return 1
}

// locateTicks is the default locator: labelled major ticks at multiples of a
// step of 1, 2 or 5 × 10^k, about pxPerMajor pixels apart, and minor ticks
// between them. Ticks outside the (sanitized) range are dropped.
//
// It departs from ImPlot's, which this package ported first. Upstream takes
// few major ticks — it sizes the step for the range rounded up to a round
// number — and labels its minor ticks as well, pruning every other label
// when they crowd. Ported with labels on the major ticks only, that step left
// an axis from 5 to 62 with the one label "50". Here the step is the round
// number nearest to the range divided by the number of labels there is room
// for, so the labels come out at the asked distance, within the factor
// tickStep states.
//
// The step is a function of the range's size and the axis's length alone,
// not of where the range starts. A pan therefore moves the ticks with the
// data and changes none of them, which is why this is not the extended
// Wilkinson search of package finddivisions: that scores how well the ticks
// cover the range, so its step can change while the range slides.
//
// An axis keeps at least two labelled ticks where a finer step can provide
// them: one label says where a value is, not how far apart two are.
//
// The major walk indexes (first + i·step) rather than accumulating
// (major += step), and settles each value with snapTickDecimal before it is
// labelled. Accumulation is not what a compensated sum would fix here: first
// and step are each the nearest double to a decimal with no binary form, so
// on an axis crossing zero their exact sum at the crossing is -5.55e-17
// rather than 0 — which formatTick's scientific branch then prints. Upstream
// guards the same case by snapping the straddling major to zero ("combat zero
// formatting issues"); indexing costs no more and also keeps the tick one
// step below zero, which that guard swallows on a tiny-magnitude axis.
func locateTicks(rng Range, sizePx float32, pxPerMajor float32, dst []tick) []tick {
	dst = dst[:0]
	rng = rng.sanitize()
	size := rng.Size()
	if !(size > 0) || math.IsInf(size, 0) || !(pxPerMajor > 0) {
		return dst
	}
	intervals := min(max(int(math.Round(float64(sizePx/pxPerMajor))), 1), tickIntervalsMost)
	lead, exp := tickStep(size / float64(intervals))
	step := tickStepValue(lead, exp)
	for range 3 {
		// Majors in view: the multiples of step from the first at or above
		// Min to the last at or below Max.
		if math.Floor(rng.Max/step)-math.Ceil(rng.Min/step) >= 1 {
			break
		}
		lead, exp = tickStepFiner(lead, exp)
		step = tickStepValue(lead, exp)
	}
	if !(step > 0) || math.IsInf(step, 0) {
		return dst
	}
	first := math.Floor(rng.Min/step) * step
	prec := stepPrecision(step)
	// One unit for the whole axis, from its largest label: labels that
	// change unit along an axis are compared by their letters first.
	unit := tickUnitOf(max(math.Abs(math.Ceil(rng.Min/step)*step), math.Abs(math.Floor(rng.Max/step)*step)))
	if unit.exp > 0 {
		prec = max(unit.exp-exp, 0)
	}
	nMinor := tickMinorsPer(lead, sizePx*float32(step/size))
	minorStep := step / float64(nMinor)
	// The accumulating walk's bound, resolved to a count up front — an indexed
	// walk needs one. A non-finite first or step (reachable only for a range up
	// against the float64 ceiling) yields a non-finite count, where the walk
	// would otherwise never advance past its first value.
	count := math.Floor((rng.Max + 0.5*step - first) / step)
	if math.IsNaN(count) || math.IsInf(count, 0) {
		return dst
	}
	if count > maxLocatedMajors {
		count = maxLocatedMajors
	}
	for i := 0; i <= int(count); i++ {
		major := snapTickDecimal(first+float64(i)*step, step)
		if rng.Contains(major) {
			dst = append(dst, tick{value: major, major: true, label: unit.format(major, prec)})
		}
		for k := 1; k < nMinor; k++ {
			mv := major + float64(k)*minorStep
			if rng.Contains(mv) {
				dst = append(dst, tick{value: mv})
			}
		}
	}
	return dst
}

// maxLocatedMajors bounds the located walk. An axis is asked for at most
// tickIntervalsMost intervals and gets at most √2.5 times as many, so a
// legitimate axis stays below this; the cap is only here so a degenerate
// range cannot spin the loop.
const maxLocatedMajors = 64

// snapTickDecimal settles one located major. Indexing bounds the walk's error
// at a single rounding instead of letting it accumulate, but it does not
// remove it — 3·0.4 is 1.2000000000000002 — so the value is rounded onto a
// decimal grid ten decades below step's own decade: fine enough to leave every
// digit a reader could care about untouched (the grid sits far below the step's
// last significant digit, and far below one pixel on any axis), coarse enough
// to erase the binary noise. The scale factor is a power of ten, so both the
// multiply and the divide are single correctly rounded operations; outside the
// exactly-representable range the value is returned as it came rather than
// snapped onto a grid that is itself inexact.
//
// The zero case is the one that shows: a major only drift away from zero must
// become zero, or formatTick's exact-equality guard misses it and the
// scientific branch prints the drift. Snapping also normalises the negative
// zero the rounding can produce. Both steps follow
// finddivisions.GenerateTicksRobust, which answers the same question for the
// standalone axis solvers.
func snapTickDecimal(v float64, step float64) float64 {
	if math.Abs(v) < step*1e-10 {
		return 0
	}
	g := 10 - math.Floor(math.Log10(step))
	if g < 0 || g > 22 {
		return v
	}
	scale := math.Pow(10, g)
	sv := v * scale
	if math.IsInf(sv, 0) {
		return v
	}
	return math.Round(sv) / scale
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

// locateTicksScaled dispatches to the scale's locator. SymLog currently
// uses the default locator on raw values — an approximation recorded in
// the package doc; Log10 and Time have faithful ports.
//
// loc is the zone of a time axis (nil is UTC); other scales ignore it.
// pxPerMajor is the default locator's distance between labels
// (tickPxPerMajorX, tickPxPerMajorY); the log and time locators have their
// own ladders and ignore it.
func locateTicksScaled(rng Range, sizePx float32, pxPerMajor float32, scale ScaleE, loc *time.Location, dst []tick) []tick {
	switch scale {
	case ScaleLog10:
		return locateTicksLog10(rng, dst)
	case ScaleTime:
		return locateTicksTime(rng, sizePx, loc, dst)
	}
	return locateTicks(rng, sizePx, pxPerMajor, dst)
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
		return locateTicks(rng, 300, tickPxPerMajorX, dst)
	}
	for k := kLo; k <= kHi; k++ {
		dec := math.Pow(10, float64(k))
		if rng.Contains(dec) {
			dst = append(dst, tick{value: dec, major: true, label: formatLogTick(dec)})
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

// formatLogTick prints a decade. Each takes the unit of its own magnitude,
// since on a log axis that is what a label is read for.
func formatLogTick(v float64) string {
	if u := tickUnitOf(v); u.exp > 0 {
		return u.format(v, 0)
	}
	if v >= 1e-3 && v < 1e5 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', 2, 64)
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

// stepPrecision is the number of fractional digits needed to print
// multiples of step exactly (0 for steps ≥ 1).
func stepPrecision(step float64) int {
	p := int(math.Ceil(-math.Log10(step)))
	if p < 0 {
		return 0
	}
	if p > 12 {
		return 12
	}
	return p
}

// formatTick renders a tick value the way ImPlot's default formatter
// ("%g"-family) reads: fixed decimals at the step's precision in the
// human range, scientific outside it. Both forms cap their digits, so float
// walk error never reaches a printed one — 0.30000000000000004 renders as 0.3.
//
// The exception is a value that is only drift away from zero: the guard below
// tests exact equality, so a near-zero value falls through to the scientific
// branch and prints its own drift. Deciding that belongs to the caller with
// the step in hand (snapTickDecimal) rather than here — prec cannot stand in
// for it, since stepPrecision saturates at 12, and tools.go shares this
// formatter for data coordinates at a fixed prec, where a value below the last
// printed digit is small rather than zero.
func formatTick(v float64, prec int) string {
	if v == 0 {
		return "0"
	}
	av := math.Abs(v)
	if av >= 1e5 {
		if text, ok := formatUnit(v, 4); ok {
			return text
		}
	}
	if av >= 1e5 || av < 1e-4 {
		return strconv.FormatFloat(v, 'g', 4, 64)
	}
	return strconv.FormatFloat(v, 'f', prec, 64)
}

// Large values are written in thousands, millions and so on, with the SI
// letter after the digits — "250k", "1.5M" — the form of upstream's metric
// formatter example, in place of an exponent. tickUnitFrom is the magnitude
// from which an axis does so: five digits, which without a separator are
// counted rather than read.
const tickUnitFrom = 1e4

// tickUnit is a power of a thousand and its letter. The zero value is no
// unit.
type tickUnit struct {
	exp    int // the power of ten: 3, 6, 9 or 12
	div    float64
	suffix string
}

// tickUnitOf is the unit a magnitude of av is written in: none below
// tickUnitFrom, and none from 1e15, where the exponent form is shorter.
func tickUnitOf(av float64) tickUnit {
	switch {
	case !(av >= tickUnitFrom) || av >= 1e15:
		return tickUnit{}
	case av >= 1e12:
		return tickUnit{exp: 12, div: 1e12, suffix: "T"}
	case av >= 1e9:
		return tickUnit{exp: 9, div: 1e9, suffix: "G"}
	case av >= 1e6:
		return tickUnit{exp: 6, div: 1e6, suffix: "M"}
	}
	return tickUnit{exp: 3, div: 1e3, suffix: "k"}
}

// format prints v in the unit with prec decimals; without a unit it is
// formatTick. Zero carries no letter.
func (inst tickUnit) format(v float64, prec int) string {
	if inst.exp == 0 || v == 0 {
		return formatTick(v, prec)
	}
	return strconv.FormatFloat(v/inst.div, 'f', prec, 64) + inst.suffix
}

// formatUnit prints v with sig significant digits in the unit of its own
// magnitude, for a value that stands alone — a readout, a tag. ok is false
// where the magnitude has no unit.
func formatUnit(v float64, sig int) (text string, ok bool) {
	u := tickUnitOf(math.Abs(v))
	if u.exp == 0 {
		return "", false
	}
	text = strconv.FormatFloat(v/u.div, 'g', sig, 64)
	if f, err := strconv.ParseFloat(text, 64); err == nil && math.Abs(f) >= 1000 {
		// Rounding carried into the next unit: 999.96k is 1M.
		if up := tickUnitOf(math.Abs(f) * u.div); up.exp > u.exp {
			u = up
			text = strconv.FormatFloat(v/u.div, 'g', sig, 64)
		}
	}
	return text + u.suffix, true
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
