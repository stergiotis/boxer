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
// step of the plot's last layout, which is kept while it serves, or 0. notator
// writes the labels, nil for bare numbers.
// Reports ok=false when the range is degenerate, so the axis falls back to
// implot's own locator.
func yTicks(lo, hi float64, notator finddivisions.NotatorI, prevStep float64) (layout finddivisions.AxisLayout, ok bool) {
	if !(hi > lo) {
		return
	}
	layout = finddivisions.Viewport(lo, hi, finddivisions.ViewportOptions{
		AxisLengthPx: yTickIntervals,
		SpacingPx:    1,
		Weights:      finddivisions.ViewportDensityOnly,
		Loose:        true,
		Notator:      notator,
		PrevStep:     prevStep,
	}, finddivisions.AxisLayout{})
	ok = len(layout.TickValues) >= 2
	return
}

// rateFloor is the least a rate plot's axis spans, in bytes/s: an idle device
// gets a labelled axis and not one drawn to its few bytes of noise.
const rateFloor = 1024

// rateUpperBound returns a stable, slightly-padded upper bound for rate
// plots so the ticks don't bounce frame-to-frame as data wiggles.
// It is rateFloor at least.
func rateUpperBound(series ...[]float64) (out float64) {
	for _, s := range series {
		for _, v := range s {
			if v > out {
				out = v
			}
		}
	}
	if out < rateFloor {
		out = rateFloor
		return
	}
	out *= 1.1
	return
}
