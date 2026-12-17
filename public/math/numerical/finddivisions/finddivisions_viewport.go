package finddivisions

import (
	"math"
)

// The viewport search is this package's own and is not in the paper the
// fitted search (Talbot) ports. It answers the question of an axis whose
// extents are not the search's to choose: a view a person pans and zooms, or
// one that follows live data frame by frame.
//
// Talbot picks extents, step and phase together and rewards covering the data
// range. Run on a view, its step changes as the view slides at a constant
// span, and the ticks jump under the hand. Here the extents are the view, the
// ticks are the multiples of the step inside it, and only the step and the
// notation are scored — by the terms of the same objective that do not depend
// on where the view lies:
//
//   - simplicity: the place of the step's leading number in the step set;
//   - density: the intervals the view holds against the intervals the axis
//     has room for, taken as a real number, so a tick entering or leaving
//     the view does not move it;
//   - legibility: how the notation reads, and the room the widest label has
//     in the distance between two ticks.
//
// There is no coverage term (the view is covered by construction), no search
// over phase, and no bonus for a tick at zero. The answer depends on the
// position of the view only through the widest label of each step considered —
// the label at one of the view's ends — so a slide at a constant span changes
// the step where that label changes its width or its unit, on the step taken
// or on the one given up, and nowhere else.

// ViewportQ is the step set of the viewport search: 1, 2 and 5 times a power
// of ten, in the order of preference. A reader of a moving axis estimates
// values between two ticks by halving and by tenths; the 3 and 4 of the
// fitted search's set serve an axis that is read at its ticks.
var ViewportQ = []float64{1, 5, 2}

// ViewportWeights are the weights of the viewport search. Coverage is not a
// term of it and is ignored.
var ViewportWeights = Weights{Simplicity: 0.2, Density: 0.5, Legibility: 0.3}

// ViewportDensityOnly makes the step the member of the step set nearest, as a
// ratio, to the span over the intervals the axis has room for, and nothing
// else.
var ViewportDensityOnly = Weights{Density: 1}

const (
	viewportSpacingDefaultPx = 80.0
	// viewportHysteresisDefault is the margin of score within which the last
	// step is kept, where the caller hands one in and names no margin.
	viewportHysteresisDefault = 0.05
	// viewportTicksMost bounds the ticks of one layout. An axis has room for
	// a few dozen; the bound is there so that a degenerate view cannot spin
	// the walk.
	viewportTicksMost = 1000
	// viewportIndexMost bounds the index of a tick, the number of steps it
	// lies from zero. Up to 2^53 a float64 holds every index, but neighbouring
	// ticks may still round to one value. Up to 2^50 a step is at least four
	// times the distance between two float64 values where the tick lies, which
	// leaves room for the roundings of the product and of snapDecimal.
	viewportIndexMost = 1 << 50
)

// ViewportOptions describes the axis a viewport search is run for.
type ViewportOptions struct {
	// AxisLengthPx is the length of the axis.
	AxisLengthPx float64
	// SpacingPx is the distance the axis wants between two labels. Zero is
	// taken as 80.
	SpacingPx float64
	// Qs is the step set, in the order of preference. Nil is ViewportQ.
	Qs []float64
	// Weights are the weights of the terms. The zero value is
	// ViewportWeights.
	Weights Weights
	// Notator writes the labels. Nil is UnitsCount.
	Notator NotatorI

	// Loose widens the view outward to whole steps after the step is chosen,
	// so that the axis begins and ends on a tick. It is for an axis that
	// follows live data and whose end should be readable: the caller draws
	// the layout's ViewMin to ViewMax in place of what it asked for, and the
	// ends move in whole steps while the data moves freely.
	Loose bool

	// Measurer, with FontSizePt and Dpi, gives the width of a label. Without
	// one, labels are taken to fit.
	Measurer   TextMeasurerI
	FontSizePt float64
	Dpi        float64
	// LabelExtentPx, where positive, is the room a label takes along the axis
	// whatever its text: the height of a line, on an axis whose labels lie
	// across it. It replaces the measured width.
	LabelExtentPx float64
	// LabelGapPx is the free space a label wants beside it. A step whose
	// labels would stand closer is passed over where another one fits.
	LabelGapPx float64

	// PrevStep is the step the search chose last for this axis, and
	// Hysteresis the margin of score within which it is kept. A zoom may
	// rest at the span where two steps score alike, and an axis's length may
	// depend on the labels it carries; without a memory either makes a step
	// flicker. A zero PrevStep makes the answer a function of the other
	// arguments alone. A zero Hysteresis with a PrevStep is taken as 0.05.
	PrevStep   float64
	Hysteresis float64

	// pitchShare, where positive, scales the distance between two ticks that
	// the labels' room is taken from: on a logarithmic axis it is shorter at
	// the upper end than a linear axis has it.
	pitchShare float64
}

// viewportCandidate is one step under consideration.
type viewportCandidate struct {
	step     float64
	lead     float64
	grain    int
	notation Notation
	score    float64
	// tier ranks what the step can offer wherever the view lies, before its
	// score is looked at: at least two labels, and they fit (4); at least two
	// that clear each other by half the gap asked for (3); at least one, and
	// it fits (2); at least one, crowded (1); possibly none (0). One label
	// does not say how far apart two values are, so two a little too close
	// rank above it. Crowded labels rank above none because a widget can thin
	// them.
	tier  int
	valid bool
}

// Viewport lays out the ticks of an axis whose extents are given. The ticks
// are the multiples of a step that fall inside [viewMin, viewMax]; the search
// chooses the step and the notation (see the note at the head of this file).
//
// dst's slices are reused for the result, as with append. A view that is
// empty or not finite yields a layout without ticks, and so does one so narrow
// for where it lies that float64 values cannot tell the multiples of its step
// apart.
func Viewport(viewMin, viewMax float64, opts ViewportOptions, dst AxisLayout) (layout AxisLayout) {
	if viewMin > viewMax {
		viewMin, viewMax = viewMax, viewMin
	}
	layout = AxisLayout{
		DataMin:    viewMin,
		DataMax:    viewMax,
		ViewMin:    viewMin,
		ViewMax:    viewMax,
		TickValues: dst.TickValues[:0],
		TickLabels: dst.TickLabels[:0],
		Algorithm:  "Viewport",
	}
	span := viewMax - viewMin
	if !(span > 0) || math.IsInf(span, 0) || math.IsNaN(viewMin) || math.IsNaN(viewMax) || !(opts.AxisLengthPx > 0) {
		return
	}
	if units, ok := opts.Notator.(Units); ok && units.Binary {
		return viewportBinary(viewMin, viewMax, units, opts, layout)
	}
	best := viewportSearch(viewMin, viewMax, opts)
	if !best.valid {
		return
	}
	first, last := viewportIndexRange(viewMin, viewMax, best.step)
	if !(math.Abs(first) <= viewportIndexMost && math.Abs(last) <= viewportIndexMost) {
		// Also taken by an index that is not a number.
		return
	}
	if opts.Loose {
		const eps = 1e-9
		first, last = math.Floor(viewMin/best.step+eps), math.Ceil(viewMax/best.step-eps)
		layout.ViewMin, layout.ViewMax = viewportTick(first, best.step), viewportTick(last, best.step)
		// The end may have reached the next unit.
		var notator NotatorI = UnitsCount
		if opts.Notator != nil {
			notator = opts.Notator
		}
		best.notation, _ = notator.Notation(best.grain, math.Max(math.Abs(layout.ViewMin), math.Abs(layout.ViewMax)))
	}
	layout.Step = best.step
	layout.Lead = best.lead
	layout.Notation = best.notation
	layout.Score = best.score

	// The walk counts in whole numbers: a float64 counter stops advancing
	// where its value outgrows its digits, and the walk with it.
	count := int(math.Min(last-first+1, viewportTicksMost))
	for k := range count {
		v := viewportTick(first+float64(k), best.step)
		layout.TickValues = append(layout.TickValues, v)
		layout.TickLabels = append(layout.TickLabels, best.notation.Text(v))
	}
	return
}

// viewportBinary lays out an axis in a binary family. The search runs on the
// view counted in the prefix its largest value is written in, so the step is
// 1, 2 or 5 times a power of ten of that prefix, and the labels are as short
// as a decimal axis has them. A step of a power of two would be the same in
// every prefix, but its labels would not: an eighth of a GiB takes three
// decimals, and a close view at 2 GiB takes ten.
//
// The price is that the step changes a little where the view's largest value
// passes into the next prefix, as the labels do.
func viewportBinary(viewMin, viewMax float64, units Units, opts ViewportOptions, dst AxisLayout) (layout AxisLayout) {
	plain, scale := units.inPrefix(math.Max(math.Abs(viewMin), math.Abs(viewMax)))
	prev := opts.PrevStep
	for {
		// Dividing by a power of two and multiplying by it are exact.
		opts.Notator, opts.PrevStep = plain, prev/scale
		layout = Viewport(viewMin/scale, viewMax/scale, opts, dst)
		// A widened end may have reached the next prefix: 1000 MiB rounded up
		// to 1200 is laid out again in GiB.
		next, nextScale := units.inPrefix(math.Max(math.Abs(layout.ViewMin), math.Abs(layout.ViewMax)) * scale)
		if nextScale <= scale {
			break
		}
		plain, scale, dst = next, nextScale, layout
	}
	for i := range layout.TickValues {
		layout.TickValues[i] *= scale
	}
	layout.Step *= scale
	layout.ViewMin *= scale
	layout.ViewMax *= scale
	layout.DataMin, layout.DataMax = viewMin, viewMax
	if scale != 1 {
		layout.Notation.Scale = scale
	}
	return
}

// viewportIndexRange is the range of whole multiples of step inside the view.
// The margin admits a bound that is itself a multiple of the step but for the
// rounding of the division.
func viewportIndexRange(viewMin, viewMax, step float64) (first, last float64) {
	const eps = 1e-9
	first = math.Ceil(viewMin/step - eps)
	last = math.Floor(viewMax/step + eps)
	return
}

// viewportTick is the i-th multiple of step. The product is settled onto a
// decimal grid far below the step (3 × 0.1 is 0.30000000000000004), and a
// value that is only that noise away from zero is zero.
func viewportTick(i float64, step float64) (v float64) {
	if i == 0 {
		return 0
	}
	return snapDecimal(i*step, step)
}

func viewportSearch(viewMin, viewMax float64, opts ViewportOptions) (best viewportCandidate) {
	span := viewMax - viewMin
	qs := opts.Qs
	if len(qs) == 0 {
		qs = ViewportQ
	}
	w := opts.Weights
	if w == (Weights{}) {
		w = ViewportWeights
	}
	spacing := opts.SpacingPx
	if !(spacing > 0) {
		spacing = viewportSpacingDefaultPx
	}
	var notator NotatorI = UnitsCount
	if opts.Notator != nil {
		notator = opts.Notator
	}
	// The intervals the axis has room for. Below one the axis is shorter
	// than the distance it wants between two labels, and asks for one.
	want := math.Max(opts.AxisLengthPx/spacing, 1)
	raw := span / want
	if !(raw > 0) || math.IsInf(raw, 0) {
		return
	}
	z0 := exponentOf(raw)
	if z0 < -300 || z0 > 300 {
		return
	}
	zMax := min(max(z0+1, exponentOf(span)), 300)

	var prev viewportCandidate
	for z := z0 - 1; z <= zMax; z++ {
		if z > z0+1 && best.valid && best.tier == 4 {
			break
		}
		for qi, q := range qs {
			cand := viewportCandidate{step: niceStep(q, float64(z)), lead: q, valid: true}
			if !(cand.step > 0) || math.IsInf(cand.step, 0) {
				continue
			}
			have := span / cand.step
			simplicity := 1.0
			if len(qs) > 1 {
				simplicity = 1 - float64(qi)/float64(len(qs)-1)
			}
			density := 2 - math.Max(have/want, want/have)
			partial := w.Simplicity*simplicity + w.Density*density
			isPrev := opts.PrevStep > 0 && math.Abs(cand.step-opts.PrevStep) <= opts.PrevStep*1e-9
			// A step that cannot reach the best one even with labels that
			// read perfectly is not measured. Its tier may still be higher,
			// so the bound only applies against a best of the top tier.
			if !isPrev && best.valid && best.tier == 4 && partial+w.Legibility <= best.score {
				continue
			}
			legibility, free := viewportLegibility(viewMin, viewMax, &cand, q, z, notator, opts)
			cand.score = partial + w.Legibility*legibility
			switch {
			case have < 1:
				cand.tier = 0
			case have >= 2 && free >= opts.LabelGapPx:
				cand.tier = 4
			case have >= 2 && free >= opts.LabelGapPx/2:
				cand.tier = 3
			case have < 2 && free >= opts.LabelGapPx:
				cand.tier = 2
			default:
				cand.tier = 1
			}
			if isPrev {
				prev = cand
			}
			if !best.valid || cand.tier > best.tier || (cand.tier == best.tier && cand.score > best.score) {
				best = cand
			}
		}
	}
	if prev.valid && prev.tier == best.tier {
		margin := opts.Hysteresis
		if !(margin > 0) {
			margin = viewportHysteresisDefault
		}
		if best.score-prev.score <= margin {
			best = prev
		}
	}
	return
}

// viewportLegibility scores how the labels of a step read: the notation's own
// score, and the room the widest label has in the distance between two ticks.
// free is the space left between two labels of that width, without bound where
// no width is known.
func viewportLegibility(viewMin, viewMax float64, cand *viewportCandidate, q float64, z int, notator NotatorI, opts ViewportOptions) (legibility float64, free float64) {
	step := cand.step
	// The ticks are multiples of q × 10^z, so of 10^(z − the decimals of q).
	qGrain, ok := Grain(q)
	if !ok {
		qGrain = 0
	}
	cand.grain = z + qGrain

	// The widest label is at one end of the view: labels of one notation
	// grow with the magnitude, and only the lowest can carry a sign.
	first, last := viewportIndexRange(viewMin, viewMax, step)
	lo, hi := viewMin, viewMax
	if first <= last {
		lo, hi = viewportTick(first, step), viewportTick(last, step)
	}
	notation, notationScore := notator.Notation(cand.grain, math.Max(math.Abs(lo), math.Abs(hi)))
	cand.notation = notation

	pitch := opts.AxisLengthPx * step / (viewMax - viewMin)
	if opts.pitchShare > 0 {
		pitch *= opts.pitchShare
	}
	extent := opts.LabelExtentPx
	if !(extent > 0) {
		if opts.Measurer == nil {
			return (notationScore + 1) / 2, math.Inf(1)
		}
		extent = math.Max(
			opts.Measurer.MeasureSingleLine(notation.Text(lo), opts.FontSizePt, opts.Dpi),
			opts.Measurer.MeasureSingleLine(notation.Text(hi), opts.FontSizePt, opts.Dpi))
	}
	free = pitch - extent
	overlap := overlapScore(free, opts.FontSizePt, opts.Dpi)
	return (notationScore + overlap) / 2, free
}

// overlapScore is the paper's overlap term: full marks from a distance of
// 1.5 em between two labels, falling off below it, and -1 where they touch.
func overlapScore(free float64, fontSizePt float64, dpi float64) (score float64) {
	em := fontSizePt
	if dpi > 0 {
		em = fontSizePt * dpi / 72
	}
	switch {
	case !(em > 0) || free >= 1.5*em:
		return 1
	case free <= 0:
		return -1
	}
	return math.Max(2-1.5*em/free, -1)
}

// MinorParts is the number of parts a major interval of the layout is divided
// into by minor ticks: the finest division with round values of its own
// whose ticks stay at least minPx apart, on an axis where a major interval is
// stepPx long. 1 is no minor ticks.
//
// The divisions follow from the step's leading number: fifths or halves under
// a 1, quarters or halves under a 2 or a 4, fifths under a 5 or a 2.5, thirds
// under a 3.
func (inst AxisLayout) MinorParts(stepPx float64, minPx float64) (parts int) {
	var choices [2]int
	switch inst.Lead {
	case 1:
		choices = [2]int{5, 2}
	case 2, 4:
		choices = [2]int{4, 2}
	case 5, 2.5:
		choices = [2]int{5, 1}
	case 3:
		choices = [2]int{3, 1}
	default:
		return 1
	}
	for _, n := range choices {
		if n > 1 && stepPx/float64(n) >= minPx {
			return n
		}
	}
	return 1
}
