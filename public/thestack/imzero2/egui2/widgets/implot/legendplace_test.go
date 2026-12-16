package implot

import (
	"testing"

	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/legend"
)

// legendFrame renders one frame of a plot with n labelled series under the
// given placement and returns its plot area and the handle.
func legendFrame(t *testing.T, place LegendPlacementE, labels []string, noLegend bool) (x, y, w, h float32, p *Plot) {
	t.Helper()
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	p = Begin(ids, "##legend-place-test", 400, 300)
	p.SetupAxisLimits(AxisX1, 0, 1, CondAlways).SetupAxisLimits(AxisY1, 0, 1, CondAlways).SetupLegend(place)
	if noLegend {
		p.NoLegend()
	}
	for _, l := range labels {
		p.Line(l, []float64{0, 1}, []float64{0, 1})
	}
	p.End()
	t.Cleanup(func() { Release(p.ScopeId()) })
	x, y, w, h, ok := p.PlotAreaPrev()
	require.True(t, ok)
	return x, y, w, h, p
}

// An outside legend takes its room from the plot area — the width to the
// right, the height below — and an inside one, or none, takes nothing.
func TestOutsideLegendShrinksThePlotArea(t *testing.T) {
	labels := []string{"requests", "errors", "p99 latency"}
	x0, y0, w0, h0, _ := legendFrame(t, LegendInside, labels, false)

	x, y, w, h, p := legendFrame(t, LegendRight, labels, false)
	require.Equal(t, [3]float32{x0, y0, h0}, [3]float32{x, y, h})
	require.InDelta(t, w0-p.legendW-legendGap, w, 0.01)
	lx, ly := p.legendOrigin(x, y, w, h)
	require.InDelta(t, x+w+legendGap, lx, 0.01)
	require.LessOrEqual(t, lx+p.legendW, float32(400))
	require.Equal(t, y, ly)

	x, y, w, h, p = legendFrame(t, LegendBelow, labels, false)
	require.Equal(t, [3]float32{x0, y0, w0}, [3]float32{x, y, w})
	require.InDelta(t, h0-p.legendH-legendGap, h, 0.01)
	_, ly = p.legendOrigin(x, y, w, h)
	require.Greater(t, ly, y+h, "the legend overlaps the plot area")
	require.InDelta(t, 300-legendMargin, ly+p.legendH, 0.01)

	_, _, w, h, _ = legendFrame(t, LegendRight, labels, true)
	require.Equal(t, [2]float32{w0, h0}, [2]float32{w, h}, "NoLegend still reserved room")
	_, _, w, h, _ = legendFrame(t, LegendBelow, nil, false)
	require.Equal(t, [2]float32{w0, h0}, [2]float32{w, h}, "an empty legend reserved room")
}

// A legend below wraps at the canvas width rather than running off it.
func TestLegendBelowWraps(t *testing.T) {
	var labels []string
	for _, l := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india", "juliett"} {
		labels = append(labels, l+" series")
	}
	_, _, _, _, p := legendFrame(t, LegendBelow, labels, false)
	require.LessOrEqual(t, p.legendW, float32(400-2*legendMargin))
	one, _ := legend.Measure(nil, p.legendStyle())
	require.Zero(t, one)
	_, oneLine := legend.Measure([]legend.Item{{Label: "x"}}, p.legendStyle())
	require.Greater(t, p.legendH, oneLine, "ten long labels fit one line of a 400 px canvas")
}

// cornerFrame renders one frame of a 400×300 plot over [0,10]×[0,10] with an
// inside legend and returns the handle and its plot area.
func cornerFrame(t *testing.T, ids *c.WidgetIdStack, declare func(p *Plot)) (p *Plot, x, y, w, h float32) {
	t.Helper()
	p = Begin(ids, "##legend-corner-test", 400, 300)
	p.SetupAxisLimits(AxisX1, 0, 10, CondAlways).SetupAxisLimits(AxisY1, 0, 10, CondAlways)
	declare(p)
	p.End()
	x, y, w, h, ok := p.PlotAreaPrev()
	require.True(t, ok)
	return
}

// An inside legend stands in the corner where it covers the least of what
// the plot draws: top-left while that is clear, and otherwise the first
// clear corner.
func TestInsideLegendTakesTheEmptiestCorner(t *testing.T) {
	t.Cleanup(egui2test.Install())
	corner := func(declare func(p *Plot)) legendCornerE {
		ids := c.NewWidgetIdStack()
		p, _, _, _, _ := cornerFrame(t, ids, declare)
		// Each case is a plot of its own: the corner is state a plot keeps.
		defer Release(p.ScopeId())
		return p.st.legendCorner
	}
	// A line from bottom-left to top-right leaves the top-left corner clear.
	require.Equal(t, legendCornerTopLeft, corner(func(p *Plot) {
		p.Line("rising", []float64{0, 10}, []float64{0, 10})
	}))
	// Falling: it runs through the top-left and the bottom-right corner.
	require.Equal(t, legendCornerTopRight, corner(func(p *Plot) {
		p.Line("falling", []float64{0, 10}, []float64{10, 0})
	}))
	// Marks in both upper corners.
	require.Equal(t, legendCornerBottomLeft, corner(func(p *Plot) {
		p.Scatter("marks", []float64{0.6, 9.4}, []float64{9.5, 9.5}, MarkerCircle, 3)
	}))
	// Bars along the bottom and a line across the top leave no corner
	// clear; the legend goes where the least is under it.
	got := corner(func(p *Plot) {
		p.Bars("bars", []float64{0.5, 1, 1.5, 2, 9}, []float64{9.9, 9.9, 9.9, 9.9, 1}, 0.4)
		p.Line("across", []float64{0, 10}, []float64{9.6, 9.6})
		p.Line("across too", []float64{0, 10}, []float64{9.4, 9.4})
	})
	require.Equal(t, legendCornerBottomRight, got, "one bar reaches into this corner, two lines or more into the others")
	// A hidden series covers nothing.
	require.Equal(t, legendCornerTopLeft, corner(func(p *Plot) {
		p.Line("falling", []float64{0, 10}, []float64{10, 0})
		p.SetSeriesHidden("falling", true)
	}))
}

// The legend's box lies inside the plot area in every corner.
func TestInsideLegendStaysInTheArea(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	p, x, y, w, h := cornerFrame(t, ids, func(p *Plot) {
		p.Line("falling", []float64{0, 10}, []float64{10, 0})
	})
	t.Cleanup(func() { Release(p.ScopeId()) })
	for k := range legendCornerCount {
		lx, ly := p.legendCornerOrigin(k, x, y, w, h)
		require.GreaterOrEqual(t, lx, x+legendInset-0.01)
		require.GreaterOrEqual(t, ly, y+legendInset-0.01)
		require.LessOrEqual(t, lx+p.legendW, x+w-legendInset+0.01)
		require.LessOrEqual(t, ly+p.legendH, y+h-legendInset+0.01)
	}
	lx, ly := p.legendOrigin(x, y, w, h)
	require.InDelta(t, x+w-legendInset-p.legendW, lx, 0.01)
	require.InDelta(t, y+legendInset, ly, 0.01)
}

// The corner is kept while it covers little: a legend does not change
// corner for a mark that drifts under it, only for a corner that is clear
// or covers less than half as much.
func TestInsideLegendKeepsItsCorner(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	frame := func(xs, ys []float64) legendCornerE {
		p, _, _, _, _ := cornerFrame(t, ids, func(p *Plot) {
			p.Scatter("marks", xs, ys, MarkerCircle, 3)
		})
		t.Cleanup(func() { Release(p.ScopeId()) })
		return p.st.legendCorner
	}
	// Top-left is clear and taken.
	require.Equal(t, legendCornerTopLeft, frame([]float64{5}, []float64{5}))
	// One mark under it, and every other corner holds one too: it stays.
	four := func(extraTopLeft int) (xs, ys []float64) {
		xs, ys = []float64{9.4, 0.6, 9.4}, []float64{9.5, 0.5, 0.5}
		for k := range extraTopLeft {
			xs, ys = append(xs, 0.5+0.1*float64(k)), append(ys, 9.5)
		}
		return
	}
	xs, ys := four(1)
	require.Equal(t, legendCornerTopLeft, frame(xs, ys))
	// Twice as much under it as under another is not yet reason to move.
	xs, ys = four(2)
	require.Equal(t, legendCornerTopLeft, frame(xs, ys))
	// More than twice is.
	xs, ys = four(3)
	require.Equal(t, legendCornerTopRight, frame(xs, ys))
	// And a corner that is clear is taken over one that is not.
	require.Equal(t, legendCornerTopLeft, frame([]float64{9.4}, []float64{9.5}))
}

// A corner the caller names is kept over marks, and lifting the pin gives
// the choice back at once, not after the pinned corner has been outdone.
func TestInsideLegendStandsWhereItIsPinned(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	frame := func(pin LegendCornerE) legendCornerE {
		p, _, _, _, _ := cornerFrame(t, ids, func(p *Plot) {
			p.SetupLegendCorner(pin)
			// One mark in the top-right corner, none elsewhere.
			p.Scatter("marks", []float64{9.4}, []float64{9.5}, MarkerCircle, 3)
		})
		return p.st.legendCorner
	}
	require.Equal(t, legendCornerTopRight, frame(LegendCornerTopRight), "over the one mark there is")
	require.Equal(t, legendCornerTopLeft, frame(LegendCornerAuto))
	require.Equal(t, legendCornerBottomRight, frame(LegendCornerBottomRight))
	require.Equal(t, legendCornerBottomRight, frame(LegendCornerBottomRight))
	require.Equal(t, legendCornerTopLeft, frame(LegendCornerAuto), "a clear corner in the preferred order, not the pinned one kept")
}
