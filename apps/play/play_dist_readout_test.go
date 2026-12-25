package play

import (
	"math"
	"strings"
	"testing"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What every label starts with names the axis, and what is left names the
// series. Labels that share nothing, or would be left empty, stay whole.
func TestDistShortLabels(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels []string
		axis   string
		short  []string
	}{
		{"one column, grouped", []string{"ms · a", "ms · b · x"}, "ms", []string{"a", "b · x"}},
		{"two columns", []string{"ms · a", "kb · a"}, "", []string{"ms · a", "kb · a"}},
		{"one series", []string{"ms · a"}, "", []string{"ms · a"}},
		{"by hand", []string{"a", "b"}, "", []string{"a", "b"}},
		{"nothing left", []string{"ms · a", "ms"}, "", []string{"ms · a", "ms"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			axis, short := distShortLabels(tc.labels)
			assert.Equal(t, tc.axis, axis)
			assert.Equal(t, tc.short, short)
		})
	}
}

func distReadoutDriver() *DistDriver {
	ps := []float64{0.05, 0.25, 0.5, 0.75, 0.95}
	d := NewDistDriver(c.NewWidgetIdStack())
	d.sharedGrid, d.haveHist = true, true
	d.series = []distSeries{
		{label: "ms · a", short: "a", n: 1000, ps: ps, qs: []float64{10, 20, 30, 40, 50}, estimator: "exact-hf7",
			hist: [3][]float64{{0, 30}, {30, 60}, {25, 75}}},
		{label: "ms · b", short: "b", n: 1000, ps: ps, qs: []float64{15, 25, 35, 45, 55}, estimator: "exact-hf7",
			xMin: 1, xMax: 90, haveExtremes: true, hist: [3][]float64{{0, 30}, {30, 60}, {300, 100}}},
		{label: "ms · c", short: "c", n: 40, ps: ps, qs: []float64{5, 5, 5, 5, 5}, estimator: "exact-hf7",
			hist: [3][]float64{{0}, {10}, {40}}},
	}
	return d
}

// The line under the ECDF reads the selected series first, and past the ends
// of a grid it gives a bound and not the end's share as if it were read there.
func TestDistEcdfReadout(t *testing.T) {
	d := distReadoutDriver()
	assert.Equal(t, "At or below 30: 50% of a, 37.5% of b, over 95% of c.", d.ecdfReadout(30, 0.4))
	d.selected = 1
	assert.Equal(t, "At or below 30: 37.5% of b, 50% of a, over 95% of c.", d.ecdfReadout(30, 0.5))
	assert.Contains(t, d.ecdfReadout(8, 0), "under 5% of b")
	assert.Contains(t, d.ecdfReadout(0.5, 0), "0% of b, under 5% of", "below the known smallest value there is nothing")
	assert.Contains(t, d.ecdfReadout(90, 0), "100% of b, over 95% of")
	assert.Contains(t, d.ecdfReadout(60, 0), "over 95% of b", "past the grid and short of the largest value")
	d.series = append(d.series, d.series...)
	assert.Contains(t, d.ecdfReadout(30, 0.4), "(and 2 more).")
	d.readoutW = 250
	assert.Equal(t, "At or below 30: 37.5% of b (and 5 more).", d.ecdfReadout(30, 0.4), "as many as the line has room for")
	d.readoutW = 10
	assert.NotEmpty(t, d.ecdfReadout(30, 0.4))
}

// The Shift view's line names the baseline, the direction and the band, and
// says so where the band is open.
func TestDistShiftReadout(t *testing.T) {
	d := distReadoutDriver()
	d.view = 1
	curves := d.shiftCurves()
	require.Len(t, curves, 2)
	line := d.shiftReadout(curves, 0.5, 5)
	assert.True(t, strings.HasPrefix(line, "At the 50% quantile, against a: b is 5 above (band "), line)
	assert.Contains(t, line, "c is 25 below (band ")
	assert.Contains(t, d.shiftReadout(curves, 0.05, 5), "b is 5 above (no bound here)", "so far out the sample does not bound it")
	assert.Equal(t, 5.0, curves[0].at(0.6))
	lo, hi := curves[0].bandAt(0.5)
	assert.Equal(t, []float64{curves[0].lo[2], curves[0].hi[2]}, []float64{lo, hi}, "the band read is the band drawn")
	assert.Contains(t, d.idleReadout(), "Mean distance from a's quantiles (Wasserstein-1): b ")
}

// Unhovered, the line gives the selected series; a constant one is said to be.
func TestDistIdleReadout(t *testing.T) {
	d := distReadoutDriver()
	assert.Equal(t, "a: median 30, the middle half between 20 and 40, the middle 90% between 10 and 50 (n = 1,000).", d.idleReadout())
	d.readoutW = 420
	assert.Equal(t, "a: median 30, the middle half between 20 and 40 (n = 1,000).", d.idleReadout())
	d.readoutW = 50
	assert.Equal(t, "a: median 30 (n = 1,000).", d.idleReadout())
	d.selected = 2
	assert.Equal(t, "c: every quantile is 5 (n = 40).", d.idleReadout())
}

// A bin is read as a share of its own series, whatever the weights add up to.
func TestDistHistReadout(t *testing.T) {
	d := distReadoutDriver()
	assert.Equal(t, "a has 75% of its values between 30 and 60, b has 25% of its values between 30 and 60.", d.histReadout(30))
	assert.Equal(t, "No bin at 70.", d.histReadout(70))
}

// The selected series lies over the others, and the one whose chip is pointed
// at over that.
func TestDistDrawOrder(t *testing.T) {
	d := distReadoutDriver()
	assert.Equal(t, []int{1, 2, 0}, d.drawOrder())
	d.hot = 2
	assert.Equal(t, []int{1, 0, 2}, d.drawOrder())
	d.hot = 0
	assert.Equal(t, []int{1, 2, 0}, d.drawOrder(), "no series twice")
	assert.Greater(t, d.strokeWidth(0), d.strokeWidth(1))
}

// The status line's hover says what the shading claims, and the estimator's
// own error is mentioned only where there is one.
func TestDistStatusHover(t *testing.T) {
	d := distReadoutDriver()
	assert.NotContains(t, d.statusLine(), "sketch error")
	assert.Contains(t, d.statusHover(), "whole true curve")
	assert.NotContains(t, d.statusHover(), "estimator other than")
	assert.Equal(t, "3 series · 2,040 values · exact-hf7 · 95% DKW bands", d.statusLineShort())
	d.series[1].estimator = "tdigest"
	assert.Contains(t, d.statusLine(), "sketch error not included")
	assert.Contains(t, d.statusLineShort(), "without sketch error")
	assert.Contains(t, d.statusHover(), "Its own error is not shown")
	d.view = 2
	assert.Contains(t, d.statusHover(), "no confidence band")
}

// Every view draws a frame over ordinary, bounded and constant series.
func TestDistViewsDraw(t *testing.T) {
	t.Cleanup(egui2test.Install())
	d := distReadoutDriver()
	for range 2 {
		assert.Equal(t, -1, d.renderEcdf(600, 300))
		d.renderShift(600, 300)
		assert.Equal(t, -1, d.renderBoxen(600, 300))
		d.renderHistogram(600, 300)
	}
}

// A few far values do not decide the scale: the value axis is cut to where
// each body can be read, and left whole where that gains little.
func TestDistValueWindow(t *testing.T) {
	ps := []float64{0.001, 0.05, 0.25, 0.5, 0.75, 0.95, 0.999}
	short := distSeries{n: 1000, ps: ps, qs: []float64{0, 5, 10, 15, 20, 25, 30}}
	long := distSeries{n: 1000, ps: ps, qs: []float64{0, 5, 10, 15, 20, 60, 9000}}
	constant := distSeries{n: 9, ps: ps, qs: []float64{2, 2, 2, 2, 2, 2, 2}}
	assert.False(t, distValueWindow([]distSeries{short, constant}).cut)
	win := distValueWindow([]distSeries{short, long, constant})
	assert.True(t, win.cut)
	assert.LessOrEqual(t, win.lo, 0.0)
	assert.Greater(t, win.hi, 60.0)
	assert.Less(t, win.hi, 100.0)
	assert.Equal(t, 9000.0, win.fullHi)
	assert.False(t, distValueWindow([]distSeries{constant}).cut)
}

func TestDistShiftWindow(t *testing.T) {
	nan := math.NaN()
	cv := distShiftCurve{ps: []float64{0.01, 0.1, 0.5, 0.9, 0.99}, delta: []float64{1, 2, 3, 4, 900},
		lo: []float64{nan, 1, 2, 3, nan}, hi: []float64{nan, 3, 4, 5, nan}}
	win := distShiftWindow([]distShiftCurve{cv})
	assert.True(t, win.cut)
	assert.InDelta(t, 0, win.lo, 0.5, "the baseline's zero is always in view")
	assert.InDelta(t, 5, win.hi, 0.5)
	cv.delta[4] = 6
	assert.False(t, distShiftWindow([]distShiftCurve{cv}).cut)
	assert.False(t, distShiftWindow(nil).cut)
}

// The axes are fitted for a new result and, on Shift, for another baseline,
// and otherwise left as the person set them.
func TestDistFitKey(t *testing.T) {
	d := distReadoutDriver()
	d.foldGen = 1
	fit := func(view int) bool {
		before := d.fitted[view]
		d.fitAxes(implot.NewDetached(), view, implot.AxisX1, distWindow{hi: 1, fullHi: 9, cut: true}, 0, 1)
		return d.fitted[view] != before
	}
	assert.True(t, fit(0))
	assert.False(t, fit(0))
	assert.True(t, fit(1))
	d.selected = 1
	assert.False(t, fit(0), "the ECDF shows the same curves")
	assert.True(t, fit(1), "the differences are to another series")
	d.foldGen = 2
	assert.True(t, fit(0))
	assert.Contains(t, d.caption(0), "outside the view")
}

func TestDistPercentKeepsShortOfAll(t *testing.T) {
	for p, want := range map[float64]string{0: "0%", 1: "100%", 0.5: "50%", 0.123456: "12.3%", 0.9997: "99.97%", 0.99999: "99.999%", 0.996: "99.6%"} {
		assert.Equal(t, want, distPercent(p))
	}
}
