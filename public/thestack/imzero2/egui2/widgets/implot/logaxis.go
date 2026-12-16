package implot

import (
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// tickMinorLogMinPx is the least distance between the closest marks of a
// decade, those at 9 and 10. The bunching of the marks is what a log axis is
// recognised by, so they may stand closer than tickMinorMinPx.
const tickMinorLogMinPx = 1.5

// axisLog is what the log locator keeps of one axis between calls, as
// axisTicks is for the linear one.
type axisLog struct {
	layout finddivisions.LogAxisLayout
	minors []float64
	rng    Range
	opts   tickOpts
	by     finddivisions.NotatorI
}

// locateTicks is the log locator: ViewportLog10 of package finddivisions. It
// labels powers of ten, or every second, third or sixth of them where they
// are too close; 2 and 5 as well where there is room or where the view might
// hold a single power of ten; and has linear ticks in a view narrower than a
// decade.
func (inst *axisLog) locateTicks(rng Range, opts tickOpts, notator finddivisions.NotatorI, dst []tick) []tick {
	dst = dst[:0]
	rng = sanitizeScaled(rng, ScaleLog10)
	if !(opts.pxPerMajor > 0) || !(opts.sizePx > 0) {
		return dst
	}
	if rng != inst.rng || opts != inst.opts || !sameNotator(inst.by, notator) || len(inst.layout.TickValues) == 0 {
		search := finddivisions.LogViewportOptions{Prev: inst.layout.LogStep}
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
			// Ticks of a log axis bunch, so lines of labels that lie across
			// it have to clear each other too.
			search.LabelExtentPx = tickLabelLaneH
			search.LabelGapPx = tickLabelGapY
		}
		inst.layout = finddivisions.ViewportLog10(rng.Min, rng.Max, search, inst.layout)
		inst.minors = inst.layout.MinorTicks(float64(opts.sizePx), tickMinorMinPx, tickMinorLogMinPx, inst.minors[:0])
		inst.rng, inst.opts, inst.by = rng, opts, notator
	}
	for _, v := range inst.minors {
		dst = append(dst, tick{value: v})
	}
	for i, v := range inst.layout.TickValues {
		dst = append(dst, tick{value: v, major: true, label: inst.layout.TickLabels[i]})
	}
	return dst
}
