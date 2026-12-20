package finddivisions

import (
	"math"
)

// LogStep is the rule by which a logarithmic axis places its labelled ticks.
// At most one of its forms is in use: Decades for an axis labelled at powers
// of ten, Linear for a view too narrow for them. The zero value is no step.
type LogStep struct {
	// Decades is the number of decades from one labelled power of ten to the
	// next.
	Decades int
	// Within says that 2 and 5 of each decade are labelled too. Decades is
	// then 1.
	Within bool
	// Linear is the distance between two ticks of a view narrower than a
	// decade, which has the ticks of a linear axis.
	Linear float64
}

// LogViewportOptions describes the axis ViewportLog10 is run for. Of the
// embedded options Qs, Weights, PrevStep and Hysteresis apply to a view
// narrower than a decade, and PrevStep is taken from Prev.
type LogViewportOptions struct {
	ViewportOptions
	// Prev is the step chosen last for this axis. It is kept a little past
	// the span where an axis without a memory would change it.
	Prev LogStep
}

// LogAxisLayout is the layout of a logarithmic axis. The embedded Step and
// Lead are set for a view narrower than a decade only.
type LogAxisLayout struct {
	AxisLayout
	LogStep LogStep
}

// logDecadeSteps are the steps of several decades. 3 and 6 put a label at
// every thousand and every million, where the unit letters change; the list
// ends where a float64 does.
var logDecadeSteps = []int{1, 2, 3, 6, 10, 20, 50, 100, 200}

const (
	// logSignificant is the number of significant digits of a label; a label
	// between the decades has one.
	logSignificant = 4
	// logKeep is the share of a threshold the step in use may pass it by.
	logKeep = 0.05
	// logEps admits a tick that lies on an end of the view but for the
	// rounding of math.Log10.
	logEps = 1e-9
)

// ViewportLog10 lays out the ticks of a logarithmic axis whose extents are
// given and positive. It is Viewport's counterpart: the extents are the view,
// and the step follows from the span in decades and the length of the axis,
// not from where the view lies.
//
//   - The powers of ten are labelled where they stand at least half the wanted
//     distance apart and their labels clear each other, and every second,
//     third, sixth and so on where they do not.
//   - 2 and 5 of each decade are labelled as well where they stand the wanted
//     distance apart, and, if their labels fit, on a view of less than two
//     decades: such a view may hold a single power of ten, and one label does
//     not say how far apart two values are.
//   - A view of less than one decade takes the ticks of Viewport, with the
//     room for labels taken at its upper end, where they stand closest.
//
// Every label of a view of a decade or more is in the unit of its own
// magnitude; a narrower view has one notation.
func ViewportLog10(viewMin, viewMax float64, opts LogViewportOptions, dst LogAxisLayout) (layout LogAxisLayout) {
	if viewMin > viewMax {
		viewMin, viewMax = viewMax, viewMin
	}
	layout.AxisLayout = AxisLayout{
		DataMin:    viewMin,
		DataMax:    viewMax,
		ViewMin:    viewMin,
		ViewMax:    viewMax,
		TickValues: dst.TickValues[:0],
		TickLabels: dst.TickLabels[:0],
		Algorithm:  "ViewportLog10",
	}
	if !(viewMin > 0) || !(viewMax > viewMin) || math.IsInf(viewMax, 0) || !(opts.AxisLengthPx > 0) {
		return
	}
	lo, hi := math.Log10(viewMin), math.Log10(viewMax)
	span := hi - lo

	narrow := 1.0
	switch {
	case opts.Prev.Linear > 0:
		narrow += logKeep
	case opts.Prev.Decades > 0:
		narrow -= logKeep
	}
	if span < narrow {
		in := opts.ViewportOptions
		in.Loose = false
		in.PrevStep = opts.Prev.Linear
		in.pitchShare = logPitchShare(viewMin, viewMax)
		layout.AxisLayout = Viewport(viewMin, viewMax, in, layout.AxisLayout)
		layout.Algorithm = "ViewportLog10"
		layout.LogStep = LogStep{Linear: layout.Step}
		return
	}

	if opts.Notator == nil {
		opts.Notator = UnitsCount
	}
	if units, ok := opts.Notator.(Units); ok {
		layout.Notation = units.Each(logSignificant)
	} else {
		layout.Notation, _ = opts.Notator.Notation(int(math.Floor(lo)), viewMax)
	}
	layout.LogStep = logSearch(lo, hi, opts)
	step := layout.LogStep
	first := int(math.Floor(lo/float64(step.Decades))) * step.Decades
	for k := first; k <= int(math.Floor(hi+logEps)); k += step.Decades {
		for _, m := range logLabelled(step) {
			if !logInside(m, k, lo, hi) {
				continue
			}
			v := scale10(float64(m), k)
			layout.TickValues = append(layout.TickValues, v)
			layout.TickLabels = append(layout.TickLabels, logText(opts.Notator, v, k))
		}
	}
	return
}

// logText writes the tick v = m × 10^k in the notation of its own magnitude.
func logText(notator NotatorI, v float64, k int) (text string) {
	if units, ok := notator.(Units); ok {
		return units.standalone(v, logSignificant)
	}
	n, _ := notator.Notation(k, v)
	return n.Text(v)
}

// logPitchShare is the distance between two ticks at the upper end of a
// logarithmic view, as a share of their distance on a linear axis.
func logPitchShare(viewMin, viewMax float64) (share float64) {
	return (viewMax - viewMin) / (viewMax * math.Log(viewMax/viewMin))
}

func logLabelled(step LogStep) (marks []int) {
	if step.Within {
		return []int{1, 2, 5}
	}
	return []int{1}
}

// logInside reports whether m × 10^k lies in the view with ends 10^lo and
// 10^hi.
func logInside(m int, k int, lo, hi float64) (inside bool) {
	at := float64(k) + math.Log10(float64(m))
	return at >= lo-logEps && at <= hi+logEps
}

func logSearch(lo, hi float64, opts LogViewportOptions) (best LogStep) {
	span := hi - lo
	decadePx := opts.AxisLengthPx / span
	spacing := opts.SpacingPx
	if !(spacing > 0) {
		spacing = viewportSpacingDefaultPx
	}
	// relax lets the step in use pass a least distance by a little.
	relax := func(step LogStep) float64 {
		if step == opts.Prev {
			return 1 - logKeep
		}
		return 1
	}

	within := LogStep{Decades: 1, Within: true}
	keep := relax(within)
	closest := math.Log10(2) * decadePx
	withinFit := (opts.Measurer == nil && !(opts.LabelExtentPx > 0)) ||
		closest-logExtent(lo, hi, within, opts) >= opts.LabelGapPx
	if withinFit && (closest >= spacing*keep || (span*keep < 2 && closest >= spacing/2*keep)) {
		return within
	}

	// The finest step of the highest tier; the tiers are Viewport's. Among
	// crowded ones, the coarsest.
	bestTier := -1
	for _, d := range logDecadeSteps {
		cand := LogStep{Decades: d}
		pitch := float64(d) * decadePx
		have := span / float64(d)
		free := pitch - logExtent(lo, hi, cand, opts)
		fits := pitch >= spacing/2*relax(cand) && free >= opts.LabelGapPx
		tier := 0
		switch {
		case have < 1:
		case have >= 2 && fits:
			tier = 4
		case have >= 2 && free >= opts.LabelGapPx/2:
			tier = 3
		case have < 2 && fits:
			tier = 2
		default:
			tier = 1
		}
		if tier > bestTier || (tier == bestTier && tier == 1) {
			best, bestTier = cand, tier
		}
	}
	return
}

// logExtent is the room the widest label of a step takes along the axis.
func logExtent(lo, hi float64, step LogStep, opts LogViewportOptions) (extent float64) {
	if opts.LabelExtentPx > 0 {
		return opts.LabelExtentPx
	}
	if opts.Measurer == nil {
		return 0
	}
	first := int(math.Floor(lo/float64(step.Decades))) * step.Decades
	marks := logLabelled(step)
	for k := first; k <= int(math.Floor(hi+logEps)); k += step.Decades {
		for _, m := range marks {
			if !logInside(m, k, lo, hi) {
				continue
			}
			text := logText(opts.Notator, scale10(float64(m), k), k)
			extent = math.Max(extent, opts.Measurer.MeasureSingleLine(text, opts.FontSizePt, opts.Dpi))
		}
	}
	return
}

var logMinorDecadeSteps = []int{1, 2, 3, 5, 6, 10, 20, 50, 100}

// MinorTicks appends to dst the unlabelled marks between the ticks of the
// layout, on an axis axisPx long:
//
//   - between labelled powers of ten, the marks from 2 to 9 of each decade
//     where the closest two, at 9 and 10, are minLogPx apart. Such marks bunch
//     towards the next decade, which is what a logarithmic axis is told by, so
//     they may stand closer than even ones;
//   - between steps of several decades, the powers of ten left out, or as many
//     of them as stand minPx apart;
//   - on a view narrower than a decade, the division of MinorParts at the
//     upper end of the view.
func (inst LogAxisLayout) MinorTicks(axisPx float64, minPx float64, minLogPx float64, dst []float64) (minors []float64) {
	minors = dst
	if !(axisPx > 0) || !(inst.ViewMin > 0) || !(inst.ViewMax > inst.ViewMin) || math.IsInf(inst.ViewMax, 0) {
		return
	}
	if len(inst.TickValues) == 0 && inst.LogStep.Decades == 0 {
		return
	}
	lo, hi := math.Log10(inst.ViewMin), math.Log10(inst.ViewMax)
	decadePx := axisPx / (hi - lo)
	step := inst.LogStep
	switch {
	case step.Linear > 0:
		if len(inst.TickValues) == 0 {
			return
		}
		stepPx := axisPx * step.Linear / (inst.ViewMax - inst.ViewMin) * logPitchShare(inst.ViewMin, inst.ViewMax)
		n := inst.MinorParts(stepPx, minPx)
		// The interval the view cuts at its lower end has marks too.
		for i := -1; i < len(inst.TickValues); i++ {
			from := inst.TickValues[0] - step.Linear
			if i >= 0 {
				from = inst.TickValues[i]
			}
			for j := 1; j < n; j++ {
				v := from + float64(j)*step.Linear/float64(n)
				if v >= inst.ViewMin && v <= inst.ViewMax {
					minors = append(minors, v)
				}
			}
		}
	case step.Decades == 1:
		if math.Log10(10.0/9)*decadePx < minLogPx {
			return
		}
		for k := int(math.Floor(lo)); k <= int(math.Floor(hi+logEps)); k++ {
			for m := 2; m <= 9; m++ {
				labelled := step.Within && (m == 2 || m == 5)
				if !labelled && logInside(m, k, lo, hi) {
					minors = append(minors, scale10(float64(m), k))
				}
			}
		}
	case step.Decades > 1:
		for _, d := range logMinorDecadeSteps {
			if d >= step.Decades {
				break
			}
			if step.Decades%d != 0 || float64(d)*decadePx < minPx {
				continue
			}
			for k := int(math.Floor(lo/float64(d))) * d; k <= int(math.Floor(hi+logEps)); k += d {
				if k%step.Decades != 0 && logInside(1, k, lo, hi) {
					minors = append(minors, scale10(1, k))
				}
			}
			return
		}
	}
	return
}
