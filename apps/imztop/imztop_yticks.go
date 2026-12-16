package imztop

import (
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// yTickIntervals is the number of intervals a history plot's y axis aims at.
const yTickIntervals = 4

// yTicks lays out a plot's y axis over [lo, hi], shaped for
// implot.SetupAxisTicks and SetupAxisLimits. The axis follows live data, so
// it takes the viewport search of finddivisions (ADR-0423 SD2), widened
// outward to whole steps: the callers pin the axis to the layout's view, and a
// view that clipped the range would clip the data with it. prevStep is the
// step of the plot's last layout, which is kept while it serves, or 0.
// Reports ok=false when the range is degenerate, so the axis falls back to
// implot's own locator.
func yTicks(lo, hi float64, prevStep float64) (layout finddivisions.AxisLayout, ok bool) {
	if !(hi > lo) {
		return
	}
	layout = finddivisions.Viewport(lo, hi, finddivisions.ViewportOptions{
		AxisLengthPx: yTickIntervals,
		SpacingPx:    1,
		Weights:      finddivisions.ViewportDensityOnly,
		Loose:        true,
		PrevStep:     prevStep,
	}, finddivisions.AxisLayout{})
	ok = len(layout.TickValues) >= 2
	return
}

// rateUpperBound returns a stable, slightly-padded upper bound for rate
// plots so the ticks don't bounce frame-to-frame as data wiggles.
// Empty / all-zero data falls back to 1 so the axis still produces 0..1
// labels rather than nothing.
func rateUpperBound(series ...[]float64) (out float64) {
	for _, s := range series {
		for _, v := range s {
			if v > out {
				out = v
			}
		}
	}
	if out < 1.0 {
		out = 1.0
		return
	}
	out *= 1.1
	return
}
