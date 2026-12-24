package implot

import (
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// defaultSymLogLinThresh is the default linear-core half-width for ScaleSymLog
// when SetupAxisScale(..., ScaleSymLog) is used without SetupAxisSymLog.
// Matches 2 * asinh(v/2).
const defaultSymLogLinThresh = 2.0

// axisSymLog retains the symmetric-log locator's layout between frames,
// mirroring axisLog.
type axisSymLog struct {
	by        finddivisions.NotatorI
	minors    []float64
	layout    finddivisions.SymLogAxisLayout
	rng       Range
	linthresh float64
	opts      tickOpts
}

// locateTicks locates major and minor ticks for a ScaleSymLog axis via
// finddivisions.ViewportSymLog.
func (inst *axisSymLog) locateTicks(rng Range, linthresh float64, opts tickOpts, notator finddivisions.NotatorI, dst []tick) []tick {
	dst = dst[:0]
	rng = rng.sanitize()
	if !(opts.pxPerMajor > 0) || !(opts.sizePx > 0) {
		return dst
	}
	if rng != inst.rng || linthresh != inst.linthresh || opts != inst.opts || !sameNotator(inst.by, notator) || len(inst.layout.TickValues) == 0 {
		search := finddivisions.SymLogViewportOptions{Prev: inst.layout.SymLogStep}
		search.AxisLengthPx = float64(opts.sizePx)
		search.SpacingPx = opts.spacing()
		search.Weights = finddivisions.ViewportDensityOnly
		search.Notator = notator
		if opts.fit {
			search.Measurer = tickMeasurer{}
			search.FontSizePt = tickFontSize
			search.Dpi = 72
			search.LabelGapPx = tickLabelGap
		} else {
			search.LabelExtentPx = tickLabelLaneH
			search.LabelGapPx = tickLabelGapY
		}
		inst.layout = finddivisions.ViewportSymLog(rng.Min, rng.Max, linthresh, search, inst.layout)
		inst.minors = inst.layout.MinorTicks(float64(opts.sizePx), tickMinorMinPx, tickMinorLogMinPx, inst.minors[:0])
		inst.rng, inst.linthresh, inst.opts, inst.by = rng, linthresh, opts, notator
	}
	for _, v := range inst.minors {
		dst = append(dst, tick{value: v})
	}
	for i, v := range inst.layout.TickValues {
		dst = append(dst, tick{value: v, major: true, label: inst.layout.TickLabels[i]})
	}
	return dst
}
