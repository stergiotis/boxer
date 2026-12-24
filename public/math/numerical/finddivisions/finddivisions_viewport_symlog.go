package finddivisions

import (
	"math"
)

// SymLogForward maps v into smooth symmetric-log space using
// linthresh * asinh(v / linthresh). It is C^∞, odd-symmetric, has unit slope
// at zero, and grows logarithmically with decade width linthresh * ln(10) in
// both tails. Non-positive linthresh defaults to 1.
func SymLogForward(v float64, linthresh float64) float64 {
	if !(linthresh > 0) || math.IsInf(linthresh, 0) || math.IsNaN(linthresh) {
		linthresh = 1
	}
	if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	q := v / linthresh
	if math.IsInf(q, 0) {
		// |v| / linthresh overflowed float64: use the exact asymptotic form
		// linthresh * (ln(2) + ln(|v|) - ln(linthresh)), which is finite for
		// all finite v and linthresh > 0.
		return math.Copysign(linthresh*(math.Ln2+math.Log(math.Abs(v))-math.Log(linthresh)), v)
	}
	if q == 0 {
		// |v| / linthresh underflowed while v != 0: asinh(q) == q to full precision.
		return v
	}
	return linthresh * math.Asinh(q)
}

// SymLogInverse is the exact inverse of [SymLogForward].
func SymLogInverse(t float64, linthresh float64) float64 {
	if !(linthresh > 0) || math.IsInf(linthresh, 0) || math.IsNaN(linthresh) {
		linthresh = 1
	}
	return linthresh * math.Sinh(t/linthresh)
}

// SymLogStep records the spacing rule chosen by [ViewportSymLog]: either
// Linear (inside the linear core or a sub-decade tail window) or Decades
// (signed powers of ten ±10^k with optional ±2 and ±5 when Within is set).
type SymLogStep struct {
	Decades int
	Linear  float64
	Within  bool
}

// SymLogViewportOptions configures [ViewportSymLog].
type SymLogViewportOptions struct {
	ViewportOptions
	// Prev is the previous frame's step for hysteresis across small zooms.
	Prev SymLogStep
}

// SymLogAxisLayout is the layout produced by [ViewportSymLog].
type SymLogAxisLayout struct {
	AxisLayout
	LinThresh  float64
	SymLogStep SymLogStep
}

var (
	symLogMarksOne    = []int{1}
	symLogMarksWithin = []int{1, 2, 5}
)

// ViewportSymLog lays out ticks for a symmetric-log axis with linear threshold
// linthresh > 0 (default 1 when <= 0).
//
// Inside the linear core around zero, or when the view lies strictly on one
// side and spans less than one decade, ViewportSymLog falls back to [Viewport]
// linear ticks. Across wider multi-decade ranges it places zero (when visible)
// and signed powers of ten ±10^k (or ±1, ±2, ±5 × 10^k when spacing allows)
// in transformed pixel coordinates, preserving left/right symmetry around zero
// and clearing neighbouring labels.
func ViewportSymLog(viewMin, viewMax, linthresh float64, opts SymLogViewportOptions, dst SymLogAxisLayout) (layout SymLogAxisLayout) {
	if !(linthresh > 0) || math.IsInf(linthresh, 0) || math.IsNaN(linthresh) {
		linthresh = 1
	}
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
		Algorithm:  "ViewportSymLog",
	}
	layout.LinThresh = linthresh
	if math.IsNaN(viewMin) || math.IsNaN(viewMax) || math.IsInf(viewMin, 0) || math.IsInf(viewMax, 0) ||
		!(viewMax > viewMin) || !(opts.AxisLengthPx > 0) {
		return
	}

	tLo := SymLogForward(viewMin, linthresh)
	tHi := SymLogForward(viewMax, linthresh)
	tSpan := tHi - tLo
	if !(tSpan > 0) || math.IsInf(tSpan, 0) || math.IsNaN(tSpan) {
		return
	}

	// Decide linear fallback:
	// 1) Whole view sits inside/near the linear core (|v| <= 2*linthresh), or
	// 2) Whole view lies strictly in one tail and spans less than ~1 decade.
	useLinear := false
	narrow := 1.0
	switch {
	case opts.Prev.Linear > 0:
		narrow += logKeep
	case opts.Prev.Decades > 0:
		narrow -= logKeep
	}
	coreLimit := 2.0 * linthresh * narrow
	if math.Abs(viewMin) <= coreLimit && math.Abs(viewMax) <= coreLimit {
		useLinear = true
	} else if viewMin >= linthresh && math.Log10(viewMax)-math.Log10(viewMin) < narrow {
		useLinear = true
	} else if viewMax <= -linthresh && math.Log10(-viewMin)-math.Log10(-viewMax) < narrow {
		useLinear = true
	}

	if useLinear {
		in := opts.ViewportOptions
		in.Loose = false
		in.PrevStep = opts.Prev.Linear
		// Conservative local compression factor at the highest-magnitude end
		// so linear labels do not crowd near the edge of the symlog window.
		in.pitchShare = symLogMinPitchShare(viewMin, viewMax, linthresh)
		layout.AxisLayout = Viewport(viewMin, viewMax, in, layout.AxisLayout)
		layout.Algorithm = "ViewportSymLog"
		layout.SymLogStep = SymLogStep{Linear: layout.Step}
		return
	}

	if opts.Notator == nil {
		opts.Notator = UnitsCount
	}
	if units, ok := opts.Notator.(Units); ok {
		layout.Notation = units.Each(logSignificant)
	} else {
		hiMag := max(math.Abs(viewMin), math.Abs(viewMax))
		layout.Notation, _ = opts.Notator.Notation(int(math.Floor(math.Log10(max(hiMag, linthresh)))), hiMag)
	}

	pxPerT := opts.AxisLengthPx / tSpan
	decadePx := linthresh * math.Ln10 * pxPerT
	spacing := opts.SpacingPx
	if !(spacing > 0) {
		spacing = viewportSpacingDefaultPx
	}

	kMin := int(math.Ceil(math.Log10(linthresh) - logEps))
	maxAbs := max(math.Abs(viewMin), math.Abs(viewMax))
	kMax := int(math.Floor(math.Log10(maxAbs) + logEps))
	if kMax < kMin {
		kMax = kMin
	}

	// Minimum pixel clearance around zero so ±10^kmin never overlaps "0".
	hasZero := viewMin <= 0 && viewMax >= 0
	zeroClearPx := 0.0
	if hasZero {
		zeroW := symLogLabelExtent(opts, "0")
		zeroClearPx = max(zeroW+opts.LabelGapPx, spacing*0.45)
	}

	loBound, hiBound := symLogBounds(viewMin, viewMax)
	step := symLogSearch(viewMin, viewMax, loBound, hiBound, linthresh, kMin, kMax, pxPerT, decadePx, spacing, hasZero, zeroClearPx, opts)
	layout.SymLogStep = step

	// Build candidate major ticks in ascending value order:
	// negative tail (descending magnitude) → 0 → positive tail (ascending magnitude).
	marks := symLogMarks(step)
	startK := symLogAlignK(kMin, step.Decades)

	// Collect negative tail ticks in ascending order (largest magnitude first).
	if viewMin < -linthresh*(1-logEps) {
		kEnd := int(math.Floor(math.Log10(-viewMin) + logEps))
		kTop := symLogAlignKDown(kEnd, step.Decades)
		for k := kTop; k >= startK; k -= step.Decades {
			for mi := len(marks) - 1; mi >= 0; mi-- {
				v := -scale10(float64(marks[mi]), k)
				if math.IsInf(v, 0) || math.IsNaN(v) || v < loBound || v > hiBound {
					continue
				}
				if hasZero && math.Abs(SymLogForward(v, linthresh))*pxPerT < zeroClearPx {
					continue
				}
				layout.TickValues = append(layout.TickValues, v)
				layout.TickLabels = append(layout.TickLabels, symLogText(opts.Notator, v, k))
			}
		}
	}

	if hasZero {
		layout.TickValues = append(layout.TickValues, 0)
		layout.TickLabels = append(layout.TickLabels, symLogText(opts.Notator, 0, 0))
	}

	if viewMax > linthresh*(1-logEps) {
		kEnd := int(math.Floor(math.Log10(viewMax) + logEps))
		for k := startK; k <= kEnd; k += step.Decades {
			for _, m := range marks {
				v := scale10(float64(m), k)
				if math.IsInf(v, 0) || math.IsNaN(v) || v < loBound || v > hiBound {
					continue
				}
				if hasZero && math.Abs(SymLogForward(v, linthresh))*pxPerT < zeroClearPx {
					continue
				}
				layout.TickValues = append(layout.TickValues, v)
				layout.TickLabels = append(layout.TickLabels, symLogText(opts.Notator, v, k))
			}
		}
	}

	// Safety net: guarantee at least 2 ticks when the view is wide enough,
	// falling back to linear if decade alignment left fewer than 2 labels.
	if len(layout.TickValues) < 2 {
		in := opts.ViewportOptions
		in.Loose = false
		in.PrevStep = 0
		in.pitchShare = symLogMinPitchShare(viewMin, viewMax, linthresh)
		lin := Viewport(viewMin, viewMax, in, AxisLayout{
			TickValues: make([]float64, 0, 4),
			TickLabels: make([]string, 0, 4),
		})
		if len(lin.TickValues) >= len(layout.TickValues) {
			layout.AxisLayout = lin
			layout.Algorithm = "ViewportSymLog"
			layout.SymLogStep = SymLogStep{Linear: lin.Step}
		}
	}
	return
}

func symLogBounds(viewMin, viewMax float64) (loBound, hiBound float64) {
	loBound = viewMin - math.Abs(viewMin)*1e-9
	if math.IsInf(loBound, 0) {
		loBound = viewMin
	}
	hiBound = viewMax + math.Abs(viewMax)*1e-9
	if math.IsInf(hiBound, 0) {
		hiBound = viewMax
	}
	return loBound, hiBound
}

func symLogAlignK(kMin int, decades int) int {
	if decades <= 1 {
		return kMin
	}
	// Smallest multiple of decades >= kMin.
	q := int(math.Ceil(float64(kMin) / float64(decades)))
	return q * decades
}

func symLogAlignKDown(kMax int, decades int) int {
	if decades <= 1 {
		return kMax
	}
	q := int(math.Floor(float64(kMax) / float64(decades)))
	return q * decades
}

func symLogMarks(step SymLogStep) []int {
	if step.Within {
		return symLogMarksWithin
	}
	return symLogMarksOne
}

func symLogText(notator NotatorI, v float64, k int) string {
	if v == 0 {
		if units, ok := notator.(Units); ok {
			return units.standalone(0, logSignificant)
		}
		n, _ := notator.Notation(0, 0)
		return n.Text(0)
	}
	return logText(notator, v, k)
}

func symLogLabelExtent(opts SymLogViewportOptions, text string) float64 {
	if opts.LabelExtentPx > 0 {
		return opts.LabelExtentPx
	}
	if opts.Measurer != nil {
		return opts.Measurer.MeasureSingleLine(text, opts.FontSizePt, opts.Dpi)
	}
	return 0
}

// symLogMinPitchShare is the ratio of local derivative df/dv at the largest
// magnitude endpoint to the average slope across [viewMin, viewMax].
func symLogMinPitchShare(viewMin, viewMax, linthresh float64) float64 {
	tSpan := SymLogForward(viewMax, linthresh) - SymLogForward(viewMin, linthresh)
	vSpan := viewMax - viewMin
	if !(tSpan > 0) || !(vSpan > 0) || math.IsInf(tSpan, 0) || math.IsInf(vSpan, 0) {
		return 1
	}
	avgSlope := tSpan / vSpan
	maxAbs := max(math.Abs(viewMin), math.Abs(viewMax))
	// d/dv [c * asinh(v/c)] = 1 / sqrt(1 + (v/c)^2)
	u := maxAbs / linthresh
	minSlope := 1.0 / math.Hypot(1, u)
	share := minSlope / avgSlope
	if !(share > 0) || share > 1 {
		return 1
	}
	return share
}

func symLogCountAligned(viewMin, viewMax, loBound, hiBound, linthresh float64, kMin int, pxPerT float64, hasZero bool, zeroClearPx float64, step SymLogStep) (count int) {
	if hasZero {
		count = 1
	}
	marks := symLogMarks(step)
	startK := symLogAlignK(kMin, step.Decades)
	if viewMin < -linthresh*(1-logEps) {
		kEnd := int(math.Floor(math.Log10(-viewMin) + logEps))
		kTop := symLogAlignKDown(kEnd, step.Decades)
		for k := kTop; k >= startK; k -= step.Decades {
			for mi := len(marks) - 1; mi >= 0; mi-- {
				v := -scale10(float64(marks[mi]), k)
				if math.IsInf(v, 0) || math.IsNaN(v) || v < loBound || v > hiBound {
					continue
				}
				if hasZero && math.Abs(SymLogForward(v, linthresh))*pxPerT < zeroClearPx {
					continue
				}
				count++
				if count >= 2 {
					return count
				}
			}
		}
	}
	if viewMax > linthresh*(1-logEps) {
		kEnd := int(math.Floor(math.Log10(viewMax) + logEps))
		for k := startK; k <= kEnd; k += step.Decades {
			for _, m := range marks {
				v := scale10(float64(m), k)
				if math.IsInf(v, 0) || math.IsNaN(v) || v < loBound || v > hiBound {
					continue
				}
				if hasZero && math.Abs(SymLogForward(v, linthresh))*pxPerT < zeroClearPx {
					continue
				}
				count++
				if count >= 2 {
					return count
				}
			}
		}
	}
	return count
}

func symLogSearch(viewMin, viewMax, loBound, hiBound, linthresh float64, kMin, kMax int, pxPerT, decadePx, spacing float64, hasZero bool, zeroClearPx float64, opts SymLogViewportOptions) (best SymLogStep) {
	relax := func(step SymLogStep) float64 {
		if step == opts.Prev {
			return 1 - logKeep
		}
		return 1
	}

	// Estimate widest label from the endpoints (including minus sign if negative).
	maxExtent := func(step SymLogStep) float64 {
		if opts.LabelExtentPx > 0 {
			return opts.LabelExtentPx
		}
		if opts.Measurer == nil {
			return 0
		}
		ext := symLogLabelExtent(opts, "0")
		marks := symLogMarks(step)
		startK := symLogAlignK(kMin, step.Decades)
		for _, sign := range [2]float64{-1, 1} {
			for k := startK; k <= kMax; k += step.Decades {
				for _, m := range marks {
					v := sign * scale10(float64(m), k)
					if math.IsInf(v, 0) || math.IsNaN(v) || v < loBound || v > hiBound {
						continue
					}
					ext = max(ext, symLogLabelExtent(opts, symLogText(opts.Notator, v, k)))
				}
			}
		}
		return ext
	}

	// Try Decades=1 with 1, 2, 5 sub-decade labels if there is plenty of room.
	within := SymLogStep{Decades: 1, Within: true}
	closestWithin := math.Log10(2) * decadePx
	if closestWithin >= spacing*relax(within) &&
		closestWithin-maxExtent(within) >= opts.LabelGapPx &&
		symLogCountAligned(viewMin, viewMax, loBound, hiBound, linthresh, kMin, pxPerT, hasZero, zeroClearPx, within) >= 2 {
		return within
	}

	bestTier := -1
	for _, d := range logDecadeSteps {
		cand := SymLogStep{Decades: d}
		pitch := float64(d) * decadePx
		have := symLogCountAligned(viewMin, viewMax, loBound, hiBound, linthresh, kMin, pxPerT, hasZero, zeroClearPx, cand)
		free := pitch - maxExtent(cand)
		fits := pitch >= spacing/2*relax(cand) && free >= opts.LabelGapPx
		tier := 0
		switch {
		case have < 1:
		case have >= 2 && fits:
			tier = 4
		case have >= 2 && free >= opts.LabelGapPx/2:
			tier = 3
		case have == 1 && fits:
			tier = 2
		default:
			tier = 1
		}
		if tier > bestTier || (tier == bestTier && tier == 1) {
			best, bestTier = cand, tier
		}
	}
	if best.Decades == 0 {
		best.Decades = 1
	}
	return
}

// MinorTicks appends unlabelled minor ticks for a [SymLogAxisLayout] to dst.
func (inst SymLogAxisLayout) MinorTicks(axisPx float64, minPx float64, minLogPx float64, dst []float64) (minors []float64) {
	minors = dst
	linthresh := inst.LinThresh
	if !(axisPx > 0) || !(linthresh > 0) || !(inst.ViewMax > inst.ViewMin) ||
		math.IsInf(inst.ViewMin, 0) || math.IsInf(inst.ViewMax, 0) {
		return
	}
	tLo := SymLogForward(inst.ViewMin, linthresh)
	tHi := SymLogForward(inst.ViewMax, linthresh)
	tSpan := tHi - tLo
	if !(tSpan > 0) || math.IsInf(tSpan, 0) {
		return
	}
	pxPerT := axisPx / tSpan
	decadePx := linthresh * math.Ln10 * pxPerT
	step := inst.SymLogStep

	switch {
	case step.Linear > 0:
		if len(inst.TickValues) == 0 {
			return
		}
		viewSpan := inst.ViewMax - inst.ViewMin
		if !(viewSpan > 0) || math.IsInf(viewSpan, 0) {
			return
		}
		stepPx := axisPx * step.Linear / viewSpan * symLogMinPitchShare(inst.ViewMin, inst.ViewMax, linthresh)
		n := inst.MinorParts(stepPx, minPx)
		for i := -1; i < len(inst.TickValues); i++ {
			from := inst.TickValues[0] - step.Linear
			if i >= 0 {
				from = inst.TickValues[i]
			}
			for j := 1; j < n; j++ {
				v := from + float64(j)*step.Linear/float64(n)
				if !math.IsInf(v, 0) && !math.IsNaN(v) && v >= inst.ViewMin && v <= inst.ViewMax {
					minors = append(minors, v)
				}
			}
		}

	case step.Decades == 1:
		if math.Log10(10.0/9)*decadePx < minLogPx {
			return
		}
		kMin := int(math.Ceil(math.Log10(linthresh) - logEps))
		addTail := func(sign float64, bound float64) {
			if bound <= linthresh {
				return
			}
			kEnd := int(math.Floor(math.Log10(bound) + logEps))
			for k := kMin; k <= kEnd; k++ {
				for m := 2; m <= 9; m++ {
					if step.Within && (m == 2 || m == 5) {
						continue
					}
					v := sign * scale10(float64(m), k)
					if !math.IsInf(v, 0) && v >= inst.ViewMin && v <= inst.ViewMax {
						minors = append(minors, v)
					}
				}
			}
		}
		if inst.ViewMin < -linthresh {
			addTail(-1, -inst.ViewMin)
		}
		if inst.ViewMax > linthresh {
			addTail(1, inst.ViewMax)
		}

	case step.Decades > 1:
		kMin := int(math.Ceil(math.Log10(linthresh) - logEps))
		for _, d := range logMinorDecadeSteps {
			if d >= step.Decades {
				break
			}
			if step.Decades%d != 0 || float64(d)*decadePx < minPx {
				continue
			}
			startK := symLogAlignK(kMin, d)
			addTail := func(sign float64, bound float64) {
				if bound <= linthresh {
					return
				}
				kEnd := int(math.Floor(math.Log10(bound) + logEps))
				for k := startK; k <= kEnd; k += d {
					if k%step.Decades == 0 {
						continue
					}
					v := sign * scale10(1, k)
					if !math.IsInf(v, 0) && v >= inst.ViewMin && v <= inst.ViewMax {
						minors = append(minors, v)
					}
				}
			}
			if inst.ViewMin < -linthresh {
				addTail(-1, -inst.ViewMin)
			}
			if inst.ViewMax > linthresh {
				addTail(1, inst.ViewMax)
			}
			return
		}
	}
	return
}
