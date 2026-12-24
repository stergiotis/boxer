package implot

import (
	"math"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stretchr/testify/require"
)

func TestSecondaryAxesSetupAutoFitAndReset(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	const title = "Dual Axes##sec-autofit"
	var scopeId uint64
	t.Cleanup(func() {
		if scopeId != 0 {
			Release(scopeId)
		}
	})

	// Frame 1: Y1 in [-40, 0] and Y2 in [-180, 0], X1 in [1, 1000] (log) and X2 in [0, 10].
	p := Begin(ids, title, 520, 320)
	scopeId = p.ScopeId()
	p.SetupAxes("freq (Hz)", "gain (dB)", AxisFlagsNone, AxisFlagsNone)
	p.SetupAxis(AxisY2, "phase (deg)", AxisFlagsNone)
	p.SetupAxis(AxisX2, "octave", AxisFlagsNone)
	p.SetupAxisScale(AxisX1, ScaleLog10)
	p.SetupAxisNotation(AxisY2, finddivisions.UnitsNone)
	p.Line("gain", []float64{1, 10, 100, 1000}, []float64{0, -3, -20, -40})
	p.SetAxes(AxisX2, AxisY2)
	p.Line("phase", []float64{0, 3, 7, 10}, []float64{0, -45, -135, -180})
	p.End()

	x1Lo, x1Hi, ok := p.AxisLimits(AxisX1)
	require.True(t, ok)
	require.InDelta(t, 1.0, x1Lo, 1e-9)
	require.InDelta(t, 1000.0, x1Hi, 1e-9)

	y1Lo, y1Hi, ok := p.AxisLimits(AxisY1)
	require.True(t, ok)
	require.InDelta(t, -40.0, y1Lo, 1e-9)
	require.InDelta(t, 0.0, y1Hi, 1e-9)

	x2Lo, x2Hi, ok := p.AxisLimits(AxisX2)
	require.True(t, ok)
	require.InDelta(t, 0.0, x2Lo, 1e-9)
	require.InDelta(t, 10.0, x2Hi, 1e-9)

	y2Lo, y2Hi, ok := p.AxisLimits(AxisY2)
	require.True(t, ok)
	require.InDelta(t, -180.0, y2Lo, 1e-9)
	require.InDelta(t, 0.0, y2Hi, 1e-9)

	require.True(t, p.st.prevX2Ok)
	require.True(t, p.st.prevY2Ok)
	require.NotEmpty(t, p.st.ticksX2)
	require.NotEmpty(t, p.st.ticksY2)

	// Frame 2: omit X2/Y2 — beginFrame resets secondary active flags cleanly.
	p2 := Begin(ids, title, 520, 320)
	p2.SetupAxes("freq (Hz)", "gain (dB)", AxisFlagsNone, AxisFlagsNone)
	p2.Line("gain", []float64{1, 1000}, []float64{0, -40})
	p2.End()
	require.False(t, p2.st.x2Active)
	require.False(t, p2.st.y2Active)
	require.False(t, p2.st.prevX2Ok)
	require.False(t, p2.st.prevY2Ok)
}

func TestSecondaryAxesGuttersAndLegendRightClearance(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	const w, h float32 = 520, 320

	// Baseline without secondary axes.
	pBase := Begin(ids, "Base##sec-layout-base", w, h)
	t.Cleanup(func() { Release(pBase.ScopeId()) })
	pBase.SetupAxes("x", "y", AxisFlagsNone, AxisFlagsNone)
	pBase.SetupLegend(LegendRight)
	pBase.Line("primary", []float64{0, 10}, []float64{0, 100})
	pBase.End()
	ax0, ay0, aw0, ah0 := pBase.layoutFrame(1, 1)

	// With active Y2 + X2 + LegendRight.
	pDual := Begin(ids, "Base##sec-layout-dual", w, h)
	t.Cleanup(func() { Release(pDual.ScopeId()) })
	pDual.SetupAxes("x", "y", AxisFlagsNone, AxisFlagsNone)
	pDual.SetupAxis(AxisY2, "right axis", AxisFlagsNone)
	pDual.SetupAxis(AxisX2, "top axis", AxisFlagsNone)
	pDual.SetupLegend(LegendRight)
	pDual.Line("primary", []float64{0, 10}, []float64{0, 100})
	pDual.SetAxes(AxisX2, AxisY2)
	pDual.Line("secondary", []float64{100, 200}, []float64{-180, 180})
	pDual.End()
	ax1, ay1, aw1, ah1 := pDual.layoutFrame(1, 1)

	// X2 pushes areaY downward and shortens areaH; Y2 narrows areaW.
	require.Equal(t, ax0, ax1)
	require.Greater(t, ay1, ay0, "X2 must reserve top gutter below title")
	require.Less(t, ah1, ah0)
	require.Less(t, aw1, aw0, "Y2 must reserve right gutter")

	// Outside LegendRight must start strictly past the Y2 right gutter without overlap.
	lx, _ := pDual.legendOrigin(ax1, ay1, aw1, ah1)
	require.GreaterOrEqual(t, lx, ax1+aw1+pDual.rightAxisW+legendGap-0.01)
	require.LessOrEqual(t, lx+pDual.legendW, w+0.01)
}

func TestSecondaryAxesLockstepPanZoomBoxAndFit(t *testing.T) {
	lockY2 := false
	r := newGestureRig(t, func(p *Plot) {
		y2Flags := AxisFlagsNone
		if lockY2 {
			y2Flags = AxisFlagsNoZoom | AxisFlagsNoPan
		}
		p.SetupAxes("x", "y1", AxisFlagsNone, AxisFlagsNone)
		p.SetupAxis(AxisY2, "y2", y2Flags)
		p.SetupAxis(AxisX2, "x2", AxisFlagsNone)
		p.Line("a", []float64{0, 10}, []float64{0, 100})
		p.SetAxes(AxisX2, AxisY2)
		p.Line("b", []float64{100, 200}, []float64{-180, 0})
	})

	// Frame 1: auto-fit settles both primary and secondary axes.
	p1 := r.frame(nil)
	require.Equal(t, Range{0, 10}, p1.st.x.rng)
	require.Equal(t, Range{0, 100}, p1.st.y.rng)
	require.Equal(t, Range{100, 200}, p1.st.x2.rng)
	require.Equal(t, Range{-180, 0}, p1.st.y2.rng)

	// Shift+drag box zoom over central [2, 7] x [20, 80] in primary coords.
	// In secondary coords, the exact same pixel box maps to [120, 170] x [-144, -36].
	r.frame(func() { r.at(2, 20, c.DragStartedResponseFlags|c.DraggedResponseFlags, true) })
	r.frame(func() { r.at(7, 80, c.DraggedResponseFlags, true) })
	pZoom := r.frame(func() { r.at(7, 80, c.DragStoppedResponseFlags, true) })

	require.InDelta(t, 2.0, pZoom.st.x.rng.Min, 0.2)
	require.InDelta(t, 7.0, pZoom.st.x.rng.Max, 0.2)
	require.InDelta(t, 20.0, pZoom.st.y.rng.Min, 1.0)
	require.InDelta(t, 80.0, pZoom.st.y.rng.Max, 1.0)
	require.InDelta(t, 120.0, pZoom.st.x2.rng.Min, 2.0)
	require.InDelta(t, 170.0, pZoom.st.x2.rng.Max, 2.0)
	require.InDelta(t, -144.0, pZoom.st.y2.rng.Min, 2.0)
	require.InDelta(t, -36.0, pZoom.st.y2.rng.Max, 2.0)

	// Next frame reports GestureBoxZoom on all 4 axes.
	pReport := r.frame(nil)
	for _, a := range []AxisE{AxisX1, AxisY1, AxisX2, AxisY2} {
		_, _, k, ok := pReport.RangeGesture(a)
		require.True(t, ok, "axis %d", a)
		require.Equal(t, GestureBoxZoom, k, "axis %d", a)
	}

	// Double-click fit restores all 4 axes to full data extents.
	pFit := r.frame(func() { r.at(5, 50, c.DoubleClickedResponseFlags, false) })
	require.InDelta(t, 0.0, pFit.st.x.rng.Min, 1e-6)
	require.InDelta(t, 10.0, pFit.st.x.rng.Max, 1e-6)
	require.InDelta(t, -180.0, pFit.st.y2.rng.Min, 1e-6)
	require.InDelta(t, 0.0, pFit.st.y2.rng.Max, 1e-6)

	// Selective lock on Y2: wheel zoom moves Y1 while Y2 stays pinned.
	lockY2 = true
	r.frame(nil) // apply flags
	pWheel := r.frame(func() {
		pr := r.last.st.prev
		r.sm.ScriptCanvasWheel(r.canvas, c.CanvasWheelValue{
			Zoom:   2.0,
			HoverX: pr.pxX(5),
			HoverY: pr.pxY(50),
		})
	})
	require.Less(t, pWheel.st.y.rng.Size(), 60.0, "Y1 must zoom")
	require.InDelta(t, -180.0, pWheel.st.y2.rng.Min, 1e-9, "locked Y2 must not zoom")
	require.InDelta(t, 0.0, pWheel.st.y2.rng.Max, 1e-9, "locked Y2 must not zoom")
}

func TestSecondaryAxesHoverSeriesAndReadoutText(t *testing.T) {
	r := newGestureRig(t, func(p *Plot) {
		p.SetupAxes("x", "y1", AxisFlagsNone, AxisFlagsNone)
		p.SetupAxis(AxisY2, "y2", AxisFlagsNone)
		p.HoverSeries()
		p.Line("gain", []float64{0, 5, 10}, []float64{0, -3, -20})
		p.SetAxis(AxisY2)
		p.Line("phase", []float64{0, 5, 10}, []float64{0, -90, -180})
	})

	r.frame(nil)
	p := r.frame(func() { r.at(5, -3, 0, false) })

	rx, rows, ok := p.SeriesReadout()
	require.True(t, ok)
	require.InDelta(t, 5.0, rx, 0.25)
	require.Len(t, rows, 2)
	require.Equal(t, "gain", rows[0].Label)
	require.Equal(t, -3.0, rows[0].Y)
	require.Equal(t, "phase", rows[1].Label)
	require.Equal(t, -90.0, rows[1].Y)

	// Corner readoutTextAt includes both Y1 and Y2 separated by "|".
	pr := p.st.prev
	pr2 := p.st.prev2
	txt := p.st.readoutTextAt(pr, pr2, pr.pxX(5), pr.pxY(-3))
	require.True(t, strings.Contains(txt, "|"), "expected Y2 separator in %q", txt)
	require.False(t, math.IsNaN(pr2.plotY(pr.pxY(-3))))
}

func TestSecondaryAxisLinksAndLateCondOnce(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	const title = "##sec-late-once"
	var scopeId uint64
	t.Cleanup(func() {
		if scopeId != 0 {
			Release(scopeId)
		}
	})

	// Frame 1: primary axes only.
	p1 := Begin(ids, title, 400, 260)
	scopeId = p1.ScopeId()
	p1.Line("a", []float64{0, 1}, []float64{0, 1})
	p1.End()

	// Frame 2: Y2 activates for the first time with CondOnce limits + link.
	lo, hi := 0.0, 0.0
	p2 := Begin(ids, title, 400, 260)
	p2.SetupAxis(AxisY2, "late", AxisFlagsNone)
	p2.SetupAxisLimits(AxisY2, -50, 50, CondOnce)
	p2.SetupAxisLinks(AxisY2, &lo, &hi)
	p2.Line("a", []float64{0, 1}, []float64{0, 1})
	p2.SetAxis(AxisY2)
	p2.Line("b", []float64{0, 1}, []float64{10, 20})
	p2.End()

	gotLo, gotHi, ok := p2.AxisLimits(AxisY2)
	require.True(t, ok)
	require.InDelta(t, -50.0, gotLo, 1e-9)
	require.InDelta(t, 50.0, gotHi, 1e-9)
	require.InDelta(t, -50.0, lo, 1e-9)
	require.InDelta(t, 50.0, hi, 1e-9)

	// Frame 3: unlinking with nil,nil and empty SetupAxisTicks must NOT activate Y2,
	// and an inactive Y2 must NOT overwrite an external change to lo/hi.
	lo, hi = -200.0, 200.0
	p3 := Begin(ids, title, 400, 260)
	p3.SetupAxisTicks(AxisY2, nil, nil)
	p3.Line("a", []float64{0, 1}, []float64{0, 1})
	p3.End()
	require.False(t, p3.st.y2Active)
	require.InDelta(t, -200.0, lo, 1e-9, "inactive Y2 must not clobber shared link")
	require.InDelta(t, 200.0, hi, 1e-9, "inactive Y2 must not clobber shared link")

	p4 := Begin(ids, title, 400, 260)
	p4.SetupAxisLinks(AxisY2, nil, nil)
	p4.Line("a", []float64{0, 1}, []float64{0, 1})
	p4.End()
	require.False(t, p4.st.y2Active)
	require.Nil(t, p4.st.y2.linkMin)
}

func TestSecondaryAxisStickyFlagsReset(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	const title = "##sec-sticky-flags"
	var scopeId uint64
	t.Cleanup(func() {
		if scopeId != 0 {
			Release(scopeId)
		}
	})

	// Frame 1 sets AxisFlagsInvert|AxisFlagsLock on Y2.
	p1 := Begin(ids, title, 400, 260)
	scopeId = p1.ScopeId()
	p1.SetupAxis(AxisY2, "depth", AxisFlagsInvert|AxisFlagsLock)
	p1.SetAxis(AxisY2)
	p1.Line("y2", []float64{0, 10}, []float64{0, 100})
	p1.End()
	require.NotZero(t, p1.st.y2.flags&AxisFlagsInvert)

	// Frame 2 omits SetupAxis while keeping Y2 active via SetAxis: flags must reset to None.
	p2 := Begin(ids, title, 400, 260)
	p2.SetAxis(AxisY2)
	p2.Line("y2", []float64{0, 10}, []float64{0, 100})
	p2.End()
	require.True(t, p2.st.y2Active)
	require.Equal(t, AxisFlagsNone, p2.st.y2.flags)
}

func TestSecondaryAxesCompositionSeriesLabelsLegendPointLabelsAndCrosshair(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()

	// 1. SetupSeriesLabels with AxisY2: values format on Y2's own scale and both labels stay in view.
	pSL := Begin(ids, "##sec-serieslabels", 560, 320)
	t.Cleanup(func() { Release(pSL.ScopeId()) })
	pSL.SetupAxes("x", "y1", AxisFlagsNone, AxisFlagsNone)
	pSL.SetupAxis(AxisY2, "y2", AxisFlagsNone)
	pSL.SetupAxis(AxisX2, "x2", AxisFlagsNone)
	pSL.SetupSeriesLabels(SeriesLabelOptions{Values: true})
	pSL.Line("primary", []float64{0, 5, 10}, []float64{0, 2, 4})
	pSL.SetAxis(AxisY2)
	pSL.Line("secondary", []float64{0, 5, 10}, []float64{1000, 1500, 2000})
	pSL.End()

	require.Equal(t, 2, pSL.SeriesLabelStats().Shown)
	require.Len(t, pSL.st.seriesLabels, 2)
	require.Equal(t, AxisY1, pSL.st.seriesLabels[0].yAxis)
	require.Equal(t, AxisY2, pSL.st.seriesLabels[1].yAxis)
	require.Contains(t, pSL.st.seriesLabels[1].value, "2", "Y2 series label must format Y2 value, got %q", pSL.st.seriesLabels[1].value)

	// 2. LegendInside chooses a clear corner away from top-left AxisY2 and ScatterStyled marks.
	pLeg := Begin(ids, "##sec-legend-corner", 480, 320)
	t.Cleanup(func() { Release(pLeg.ScopeId()) })
	pLeg.SetupAxisLimits(AxisX1, 0, 10, CondAlways)
	pLeg.SetupAxisLimits(AxisY1, 0, 10, CondAlways)
	pLeg.SetupAxisLimits(AxisY2, 0, 1000, CondAlways)
	pLeg.SetAxis(AxisY2)
	// Cluster points in the top-left corner in Y2 coordinates (x in [0.5..2], y2 in [850..980]).
	pLeg.ScatterStyled("top-left-y2",
		[]float64{0.5, 1.0, 1.5, 2.0},
		[]float64{950, 920, 900, 880},
		ScatterOptions{Radius: 5},
	)
	pLeg.End()
	require.NotEqual(t, legendCornerTopLeft, pLeg.st.legendCorner, "LegendInside must avoid Y2 ScatterStyled cluster in top-left")

	// 3. PointLabels declared under SetAxis(AxisY2) place their point in Y2 coordinates.
	pPL := Begin(ids, "##sec-pointlabels", 480, 320)
	t.Cleanup(func() { Release(pPL.ScopeId()) })
	pPL.SetupAxisLimits(AxisX1, 0, 10, CondAlways)
	pPL.SetupAxisLimits(AxisY1, 0, 10, CondAlways)
	pPL.SetupAxisLimits(AxisY2, 100, 200, CondAlways)
	pPL.SetAxis(AxisY2)
	pPL.ScatterStyled("y2pts", []float64{5}, []float64{150}, ScatterOptions{Radius: 4})
	pPL.ErrorBarsXY("y2err", []float64{5}, []float64{150}, []float64{0.5}, []float64{0.5}, []float64{5}, []float64{5})
	pPL.PointLabels([]float64{5}, []float64{150}, []string{"mid-y2"}, 4)
	pPL.End()
	require.Equal(t, int32(1), pPL.PointLabelStats().Placed)

	// 4. Linked CrosshairLink on unhovered plot still resolves AxisX2 readout.
	var link CrosshairLink
	link.Set(5.0)
	pLink := Begin(ids, "##sec-crosshair-link", 480, 300)
	t.Cleanup(func() { Release(pLink.ScopeId()) })
	pLink.SetupAxisLimits(AxisX1, 0, 10, CondAlways)
	pLink.SetupAxisLimits(AxisX2, 100, 200, CondAlways)
	pLink.SetupCrosshair(&link)
	pLink.HoverSeries()
	pLink.SetAxis(AxisX2)
	pLink.Line("x2curve", []float64{100, 150, 200}, []float64{1, 42, 3})
	pLink.End()
	_, rows, ok := pLink.SeriesReadout()
	require.True(t, ok)
	require.Len(t, rows, 1)
	require.Equal(t, 42.0, rows[0].Y)

	// 5. Secondary axes with Inverted + Log10 + SymLog + Time + DensityScatter + DragSelects.
	pScales := Begin(ids, "##sec-scales", 480, 300)
	t.Cleanup(func() { Release(pScales.ScopeId()) })
	pScales.SetupAxis(AxisX2, "time", AxisFlagsInvert)
	pScales.SetupAxisScale(AxisX2, ScaleTime)
	pScales.SetupAxis(AxisY2, "symlog", AxisFlagsNone)
	pScales.SetupAxisSymLog(AxisY2, 1.0)
	pScales.SetupAxisScale(AxisY1, ScaleLog10)
	pScales.DragSelects(SelectXY)
	pScales.Line("y1", []float64{1, 2, 3}, []float64{1, 10, 100})
	pScales.SetAxes(AxisX2, AxisY2)
	pScales.DensityScatter("d2", []float64{1700000000, 1700003600, 1700007200}, []float64{-10, 0, 10}, DensityOptions{})
	pScales.End()
	require.True(t, pScales.st.prevX2Ok)
	require.True(t, pScales.st.prevY2Ok)
}
