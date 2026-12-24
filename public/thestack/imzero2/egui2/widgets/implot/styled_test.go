package implot

import (
	"fmt"
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stretchr/testify/require"
)

func TestDashPolylineArcLengthContinuity(t *testing.T) {
	pat := []float32{6, 4}

	// Single 100 px straight segment: 10 full 10 px cycles => 60 px inked.
	x0, y0, x1, y1 := dashPolyline([]float32{0, 100}, []float32{0, 0}, pat, nil, nil, nil, nil)
	require.Len(t, x0, 10)
	var sumStraight float64
	for i := range x0 {
		sumStraight += math.Hypot(float64(x1[i]-x0[i]), float64(y1[i]-y0[i]))
	}
	require.InDelta(t, 60.0, sumStraight, 1e-3)

	// Subdivided into 200 tiny 0.5 px vertices (plus zero-length duplicates):
	// arc-length-continuous dasher must produce the exact same 60 px inked total,
	// never resetting dash phase at intermediate vertices.
	const steps = 200
	xs := make([]float32, 0, steps+3)
	ys := make([]float32, 0, steps+3)
	for i := 0; i <= steps; i++ {
		px := float32(i) * 0.5
		xs = append(xs, px)
		ys = append(ys, 0)
		if i == 50 {
			// Inject zero-length duplicate vertex.
			xs = append(xs, px)
			ys = append(ys, 0)
		}
	}
	dx0, dy0, dx1, dy1 := dashPolyline(xs, ys, pat, nil, nil, nil, nil)
	var sumDense float64
	for i := range dx0 {
		sumDense += math.Hypot(float64(dx1[i]-dx0[i]), float64(dy1[i]-dy0[i]))
	}
	require.InDelta(t, 60.0, sumDense, 0.05)

	// All 4 LineStyleE styles have distinct strings and expected patterns.
	require.Equal(t, "solid", LineStyleSolid.String())
	require.Equal(t, "dashed", LineStyleDashed.String())
	require.Equal(t, "dotted", LineStyleDotted.String())
	require.Equal(t, "dash-dot", LineStyleDashDot.String())
	_, n0 := dashPattern(LineStyleSolid, 1.5)
	_, n1 := dashPattern(LineStyleDashed, 1.5)
	_, n2 := dashPattern(LineStyleDotted, 1.5)
	_, n3 := dashPattern(LineStyleDashDot, 1.5)
	require.Equal(t, 0, n0)
	require.Equal(t, 2, n1)
	require.Equal(t, 2, n2)
	require.Equal(t, 4, n3)
}

func TestSetNextLineStyleDoesNotLeak(t *testing.T) {
	p := NewDetached()
	p.SetNextLineStyle(LineStyleDashed).Line("a", []float64{0, 1}, []float64{0, 1})
	p.Line("b", []float64{0, 1}, []float64{1, 2})
	require.Len(t, p.series, 2)
	require.Equal(t, LineStyleDashed, p.series[0].lineStyle)
	require.Equal(t, LineStyleSolid, p.series[1].lineStyle)
}

func TestScatterStyledAreaScalingAndMarkers(t *testing.T) {
	// Area-proportional scaling: halfway in value => halfway in r^2 (area), not r.
	rMin, rMax := float32(2.0), float32(10.0)
	r0, ok0 := sizeToRadius(0, 0, 100, rMin, rMax)
	rMid, okM := sizeToRadius(50, 0, 100, rMin, rMax)
	r1, ok1 := sizeToRadius(100, 0, 100, rMin, rMax)
	require.True(t, ok0 && okM && ok1)
	require.InDelta(t, float64(rMin), float64(r0), 1e-5)
	require.InDelta(t, float64(rMax), float64(r1), 1e-5)
	wantMidArea := 0.5 * (float64(rMin*rMin) + float64(rMax*rMax))
	require.InDelta(t, wantMidArea, float64(rMid*rMid), 1e-3)

	// Non-finite SizeValues are skipped cleanly.
	_, okNaN := sizeToRadius(math.NaN(), 0, 100, rMin, rMax)
	require.False(t, okNaN)

	// Headless render across every MarkerE with per-datum ColorValues, SizeValues, and outline.
	t.Cleanup(egui2test.Install())
	cm := colormap.NewConfig(colormap.FromSequential(styletokens.SequentialBatlow), 0, 10)
	cm.Bins = 5
	xs := []float64{1, 2, 3, math.NaN(), 5}
	ys := []float64{2, 4, 1, 3, 5}
	cvals := []float64{0, 2.5, 5, 7.5, 10}
	svals := []float64{10, 40, 90, math.NaN(), 160}

	for m := MarkerCircle; m <= MarkerAsterisk; m++ {
		p := Begin(c.NewWidgetIdStack(), fmt.Sprintf("##scatter-styled-marker-%d", m), 360, 240)
		p.ScatterStyled("pts", xs, ys, ScatterOptions{
			Marker:       m,
			ColorValues:  cvals,
			Colormap:     cm,
			SizeValues:   svals,
			MinRadius:    3,
			MaxRadius:    10,
			OutlineColor: styletokens.NeutralBgSurface.AsHex(),
		})
		p.End()
		Release(p.ScopeId())
	}
}

func TestDashPolylineClippedHugeAndNonFinite(t *testing.T) {
	pat := []float32{1.5, 3.5} // period = 5 px (LineStyleDotted)
	clip := [4]float32{0, 0, 400, 300}

	// Zoomed-in 1e9 px line clipped to 400 px viewport must terminate quickly
	// with O(viewport) segments and preserve exact dash phase modulo period.
	x0, y0, x1, y1 := dashPolylineClipped(
		[]float32{-5e8, 5e8},
		[]float32{100, 100},
		pat, clip, true, nil, nil, nil, nil,
	)
	require.Greater(t, len(x0), 50)
	require.Less(t, len(x0), 120)
	var sum float64
	for i := range x0 {
		require.GreaterOrEqual(t, x0[i], float32(-0.5))
		require.LessOrEqual(t, x1[i], float32(400.5))
		sum += math.Hypot(float64(x1[i]-x0[i]), float64(y1[i]-y0[i]))
	}
	// 400 px viewport / 5 px period = 80 cycles * 1.5 px ink = 120 px.
	require.InDelta(t, 120.0, sum, 2.0)

	// Non-finite (+Inf, NaN) vertices never loop or emit invalid coordinates.
	ix0, _, _, _ := dashPolylineClipped(
		[]float32{0, float32(math.Inf(1)), 100, float32(math.NaN()), 200},
		[]float32{0, 0, 0, 0, 0},
		pat, clip, true, nil, nil, nil, nil,
	)
	require.Empty(t, ix0)

	// Clipped line style on Stairs, InfLinesV, InfLinesH, Shaded renders cleanly headless.
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	p := Begin(ids, "##styled-kinds", 400, 260)
	t.Cleanup(func() { Release(p.ScopeId()) })
	p.SetupAxisLimits(AxisX1, 0, 10, CondAlways)
	p.SetupAxisLimits(AxisY1, 0, 10, CondAlways)
	// Include a huge zoomed-out segment alongside normal styled items.
	p.SetNextLineStyle(LineStyleDotted).Line("zoomed", []float64{-1e8, 1e8}, []float64{5, 5})
	p.SetNextLineStyle(LineStyleDashed).Stairs("stairs", []float64{0, 3, 7, 10}, []float64{2, 6, 4, 8})
	p.SetNextLineStyle(LineStyleDashDot).InfLinesV("vref", []float64{4})
	p.SetNextLineStyle(LineStyleDotted).InfLinesH("href", []float64{7})
	p.SetNextLineStyle(LineStyleDashed).Shaded("band", []float64{0, 5, 10}, []float64{1, 3, 2}, 0)
	p.End()
}

func TestScatterStyledPrecedenceAndEdgeCases(t *testing.T) {
	// Negative SizeMin/SizeMax falls back to auto-range rather than returning lo > hi.
	lo, hi, _, _, ok := resolveSizeBounds(ScatterOptions{
		SizeValues: []float64{10, 50, 90},
		SizeMin:    -10,
		SizeMax:    -2,
	}, 3)
	require.True(t, ok)
	require.InDelta(t, 10.0, lo, 1e-9)
	require.InDelta(t, 90.0, hi, 1e-9)

	// Radii takes strict precedence over SizeValues, and +Inf radius falls back to baseR.
	opts := ScatterOptions{
		Radii:      []float32{8, float32(math.Inf(1))},
		SizeValues: []float64{10, 50, 90},
		Radius:     4,
	}
	_, _, _, _, hasSizes := resolveSizeBounds(opts, 3)
	require.False(t, hasSizes)
	r0, ok0 := scatterPointRadius(opts, 0, 4, 0, 0, 0, 0, hasSizes)
	r1, ok1 := scatterPointRadius(opts, 1, 4, 0, 0, 0, 0, hasSizes)
	r2, ok2 := scatterPointRadius(opts, 2, 4, 0, 0, 0, 0, hasSizes)
	require.True(t, ok0 && ok1 && ok2)
	require.Equal(t, float32(8), r0)
	require.Equal(t, float32(4), r1) // +Inf rejected -> fallback baseR
	require.Equal(t, float32(4), r2) // short Radii slice falls back to baseR, not SizeValues

	// HoverSeries skips ScatterStyled points with non-finite SizeValues.
	r := newGestureRig(t, func(p *Plot) {
		p.HoverSeries()
		p.ScatterStyled("s", []float64{1, 5, 9}, []float64{10, 50, 90}, ScatterOptions{
			SizeValues: []float64{1, math.NaN(), 4},
		})
	})
	r.frame(nil)
	p := r.frame(func() { r.at(5, 50, 0, false) })
	_, rows, ok := p.SeriesReadout()
	require.True(t, ok)
	require.Len(t, rows, 1)
	require.NotEqual(t, 1, rows[0].Index, "NaN-sized point must not be selected by HoverSeries")
}

func TestErrorBarsXYAutoFitAndRender(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	p := Begin(ids, "##errxy-test", 400, 260)
	t.Cleanup(func() { Release(p.ScopeId()) })
	p.SetupAxisScale(AxisX1, ScaleLog10)
	// Third point has NaN x and y=9999: orphan y must NOT pollute Y1 auto-fit.
	p.ErrorBarsXY("meas",
		[]float64{1, 10, math.NaN()},
		[]float64{2, 5, 9999},
		[]float64{0.8, 2, 0.5}, // xNeg (first goes to 0.2 > 0)
		[]float64{1.5, 5, 0.5}, // xPos (second goes to 15)
		[]float64{1.0, 2.5, 1}, // yNeg (first goes to 1.0)
		[]float64{0.5, 4.0, 1}, // yPos (second goes to 9.0)
	)
	// Secondary axis with nil X whiskers (Y-only) works cleanly.
	p.SetAxis(AxisY2)
	p.ErrorBarsXY("y2-only", []float64{1, 10}, []float64{-20, -10}, nil, nil, []float64{5, 2}, []float64{3, 4})
	p.End()

	xLo, xHi, ok := p.AxisLimits(AxisX1)
	require.True(t, ok)
	require.InDelta(t, 0.2, xLo, 1e-9)
	require.InDelta(t, 15.0, xHi, 1e-9)

	yLo, yHi, ok := p.AxisLimits(AxisY1)
	require.True(t, ok)
	require.InDelta(t, 1.0, yLo, 1e-9)
	require.InDelta(t, 9.0, yHi, 1e-9)

	y2Lo, y2Hi, ok := p.AxisLimits(AxisY2)
	require.True(t, ok)
	require.InDelta(t, -25.0, y2Lo, 1e-9)
	require.InDelta(t, -6.0, y2Hi, 1e-9)
}

func TestCovarianceEllipseMathAndAutoFit(t *testing.T) {
	// Exact chi2(df=2) quantiles, including very small confidence via Log1p.
	require.InDelta(t, 2.44774683, Chi2Radius2D(0.95), 1e-6)
	require.InDelta(t, 3.03485426, Chi2Radius2D(0.99), 1e-6)
	require.InDelta(t, math.Sqrt(2e-14), Chi2Radius2D(1e-14), 1e-12)
	require.Equal(t, 0.0, Chi2Radius2D(0))
	require.Equal(t, 0.0, Chi2Radius2D(1))
	require.Equal(t, 0.0, Chi2Radius2D(math.NaN()))

	// Mismatched-scale axes (VarX = 1e12, VarY = 1e-6) must NOT collapse minor axis b to 0.
	aMis, bMis, _, okMis := ellipseParams(EllipseSpec{VarX: 1e12, VarY: 1e-6, CovXY: 0, Scale: 1})
	require.True(t, okMis)
	require.InDelta(t, 1e6, aMis, 1e-6)
	require.InDelta(t, 1e-3, bMis, 1e-12)

	// Tiny 1e-200 variances must not underflow VarX*VarY to zero correlation.
	aTiny, bTiny, thetaTiny, okTiny := ellipseParams(EllipseSpec{VarX: 1e-200, VarY: 1e-200, CovXY: 0.8e-200, Scale: 1})
	require.True(t, okTiny)
	require.InDelta(t, math.Sqrt(1.8e-200), aTiny, 1e-106)
	require.InDelta(t, math.Sqrt(0.2e-200), bTiny, 1e-106)
	require.InDelta(t, math.Pi/4, thetaTiny, 1e-12)

	// Huge constant samples near MaxFloat64 must not overflow mean pass.
	big := make([]float64, 20)
	for i := range big {
		big[i] = 1e307
	}
	bmx, bmy, bvx, bvy, _, bcnt := SampleCovariance2D(big, big)
	require.Equal(t, 20, bcnt)
	require.InDelta(t, 1e307, bmx, 1e295)
	require.InDelta(t, 1e307, bmy, 1e295)
	require.Equal(t, 0.0, bvx)
	require.Equal(t, 0.0, bvy)

	// SampleCovariance2D on known 4-point correlated sample (+ NaN ignored).
	xs := []float64{1, 2, 3, 4, math.NaN()}
	ys := []float64{2, 4, 5, 9, 100}
	mx, my, vx, vy, cov, cnt := SampleCovariance2D(xs, ys)
	require.Equal(t, 4, cnt)
	require.InDelta(t, 2.5, mx, 1e-12)
	require.InDelta(t, 5.0, my, 1e-12)
	require.InDelta(t, 5.0/3.0, vx, 1e-12)
	require.InDelta(t, 26.0/3.0, vy, 1e-12)
	require.InDelta(t, 11.0/3.0, cov, 1e-12)

	// Evaluate ellipse vertices and verify exact quadratic form (p-mu)^T Sigma^{-1} (p-mu) == Scale^2
	// AND verify analytical bounding box matches vertex extrema.
	spec := EllipseSpec{
		MeanX: mx, MeanY: my, VarX: vx, VarY: vy, CovXY: cov, Scale: 2.0, FillAlpha: 0x33,
	}
	ex, ey := EllipsePoints(spec, 256, nil, nil)
	require.Len(t, ex, 257)
	require.Equal(t, ex[0], ex[256])
	require.Equal(t, ey[0], ey[256])

	det := vx*vy - cov*cov
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for i := range ex {
		dx := ex[i] - mx
		dy := ey[i] - my
		q := (vy*dx*dx - 2*cov*dx*dy + vx*dy*dy) / det
		require.InDelta(t, spec.Scale*spec.Scale, q, 1e-9, "vertex %d off ellipse", i)
		minX, maxX = min(minX, ex[i]), max(maxX, ex[i])
		minY, maxY = min(minY, ey[i]), max(maxY, ey[i])
	}
	wantHalfX := spec.Scale * math.Sqrt(vx)
	wantHalfY := spec.Scale * math.Sqrt(vy)
	require.InDelta(t, mx-wantHalfX, minX, 1e-3)
	require.InDelta(t, mx+wantHalfX, maxX, 1e-3)
	require.InDelta(t, my-wantHalfY, minY, 1e-3)
	require.InDelta(t, my+wantHalfY, maxY, 1e-3)

	// Degenerate zero-variance and invalid specs never panic.
	dx0, dy0 := EllipsePoints(EllipseSpec{MeanX: 1, MeanY: 2, VarX: 0, VarY: 0, Scale: 1}, 32, nil, nil)
	require.Len(t, dx0, 33)
	require.Equal(t, 1.0, dx0[0])
	require.Equal(t, 2.0, dy0[0])
	dxBad, _ := EllipsePoints(EllipseSpec{MeanX: math.NaN(), VarX: 1, VarY: 1, Scale: 1}, 32, nil, nil)
	require.Empty(t, dxBad)

	// ConfidenceEllipse early returns must consume pending SetNext* style overrides.
	pLeak := NewDetached()
	pLeak.SetNextColor(0x112233ff).SetNextWeight(4).SetNextLineStyle(LineStyleDashed).
		ConfidenceEllipse("invalid-conf", xs, ys, 0, 0x33)
	pLeak.Line("after1", []float64{0, 1}, []float64{0, 1})
	pLeak.SetNextColor(0x445566ff).SetNextLineStyle(LineStyleDotted).
		ConfidenceEllipse("too-few", []float64{1}, []float64{2}, 0.95, 0x33)
	pLeak.Line("after2", []float64{0, 1}, []float64{1, 2})
	require.Len(t, pLeak.series, 2)
	require.False(t, pLeak.series[0].colOk)
	require.Equal(t, LineStyleSolid, pLeak.series[0].lineStyle)
	require.False(t, pLeak.series[1].colOk)
	require.Equal(t, LineStyleSolid, pLeak.series[1].lineStyle)

	// Headless render of ConfidenceEllipse on Linear, ScaleLog10 (including partial
	// domain clipping and center auto-fit), ScaleSymLog (S-shaped filled ellipse),
	// and collinear degenerate ellipse.
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	p := Begin(ids, "##ellipse-render", 420, 300)
	t.Cleanup(func() { Release(p.ScopeId()) })
	p.SetupEqualAspect()
	p.ConfidenceEllipse("68%", xs, ys, 0.68, 0x38)
	p.SetNextLineStyle(LineStyleDashed).ConfidenceEllipse("95%", xs, ys, 0.95, 0)
	p.CovarianceEllipses("collinear", []EllipseSpec{{MeanX: 2, MeanY: 3, VarX: 1, VarY: 1, CovXY: 1, Scale: 1, FillAlpha: 0x40}})
	p.End()

	xLo, xHi, ok := p.AxisLimits(AxisX1)
	require.True(t, ok)
	r95 := Chi2Radius2D(0.95)
	require.LessOrEqual(t, xLo, mx-r95*math.Sqrt(vx)+1e-6)
	require.GreaterOrEqual(t, xHi, mx+r95*math.Sqrt(vx)-1e-6)

	// ScaleLog10: ellipse straddling x = 0 still auto-fits around MeanX > 0 and fills/clips cleanly.
	pLog := Begin(ids, "##ellipse-log", 420, 300)
	t.Cleanup(func() { Release(pLog.ScopeId()) })
	pLog.SetupAxisScale(AxisX1, ScaleLog10)
	pLog.SetNextLineStyle(LineStyleDashed).CovarianceEllipses("log-ell", []EllipseSpec{
		{MeanX: 2.0, MeanY: 5.0, VarX: 4.0, VarY: 1.0, CovXY: 1.2, Scale: 1.5, FillAlpha: 0x40},
	})
	pLog.End()
	lxLo, lxHi, ok := pLog.AxisLimits(AxisX1)
	require.True(t, ok)
	require.LessOrEqual(t, lxLo, 2.0+1e-9)
	require.GreaterOrEqual(t, lxHi, 5.0-1e-9)

	// ScaleSymLog: tilted filled ellipse straddling origin renders cleanly.
	pSym := Begin(ids, "##ellipse-symlog", 420, 300)
	t.Cleanup(func() { Release(pSym.ScopeId()) })
	pSym.SetupAxisScale(AxisX1, ScaleSymLog)
	pSym.SetupAxisScale(AxisY1, ScaleSymLog)
	pSym.CovarianceEllipses("sym-ell", []EllipseSpec{
		{MeanX: 0, MeanY: 0, VarX: 100, VarY: 100, CovXY: 80, Scale: 2.0, FillAlpha: 0x40},
	})
	pSym.End()
}
