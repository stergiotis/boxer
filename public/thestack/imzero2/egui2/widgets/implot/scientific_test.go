package implot

import (
	"math"
	"math/rand"
	"testing"

	"github.com/stergiotis/boxer/public/math/numerical/density2d"
	"github.com/stretchr/testify/require"
)

func TestAxisFlagsInvertTransformRoundTrip(t *testing.T) {
	x := axisState{rng: Range{-10, 40}, scale: ScaleLinear, flags: AxisFlagsInvert}
	y := axisState{rng: Range{0, 500}, scale: ScaleLinear, flags: AxisFlagsInvert}
	tr := newAxisTransform(&x, &y, 50, 20, 400, 200)

	// Inverted X: Min on right, Max on left.
	require.InDelta(t, 450.0, float64(tr.pxX(-10)), 1e-3)
	require.InDelta(t, 50.0, float64(tr.pxX(40)), 1e-3)
	// Inverted Y: Min at top, Max at bottom (depth profile convention).
	require.InDelta(t, 20.0, float64(tr.pxY(0)), 1e-3)
	require.InDelta(t, 220.0, float64(tr.pxY(500)), 1e-3)

	for _, vx := range []float64{-10, 0, 12.5, 40} {
		require.InDelta(t, vx, tr.plotX(tr.pxX(vx)), 1e-4)
	}
	for _, vy := range []float64{0, 125, 333.3, 500} {
		require.InDelta(t, vy, tr.plotY(tr.pxY(vy)), 1e-3)
	}

	// Inverted SymLog & Log10 round-trip cleanly too.
	xSym := axisState{rng: Range{-1e4, 1e4}, scale: ScaleSymLog, symLogLinThresh: 1.0, flags: AxisFlagsInvert}
	yLog := axisState{rng: Range{1, 1e4}, scale: ScaleLog10, flags: AxisFlagsInvert}
	trNonLin := newAxisTransform(&xSym, &yLog, 10, 10, 500, 400)
	require.Greater(t, trNonLin.pxX(-100), trNonLin.pxX(100))
	require.Less(t, trNonLin.pxY(10), trNonLin.pxY(1000))
	require.InDelta(t, -250.0, trNonLin.plotX(trNonLin.pxX(-250)), 0.1)
	require.InDelta(t, 316.2, trNonLin.plotY(trNonLin.pxY(316.2)), 0.5)
}

func TestInvertedBarRectsStayOrdered(t *testing.T) {
	x := axisState{rng: Range{0, 10}, scale: ScaleLinear, flags: AxisFlagsInvert}
	y := axisState{rng: Range{0, 10}, scale: ScaleLinear, flags: AxisFlagsInvert}
	tr := newAxisTransform(&x, &y, 0, 0, 100, 100)
	s := seriesFrame{kind: seriesKindBars, xs: []float64{2, 5, math.Inf(1)}, ys: []float64{4, 1, 3}, width: 1, yref: 0}
	minXs, minYs, maxXs, maxYs, _ := barRects(&s, tr, 0xffffffff)
	require.Len(t, minXs, 2, "+Inf sample must be dropped")
	for i := range minXs {
		require.Less(t, minXs[i], maxXs[i])
		require.Less(t, minYs[i], maxYs[i])
	}
}

func TestSymLogAxisConfigurableLinThreshAndReset(t *testing.T) {
	p := newTestPlot()
	p.SetupAxisSymLog(AxisY1, 0.5)
	require.Equal(t, ScaleSymLog, p.st.y.scale)
	require.Equal(t, 0.5, p.st.y.effectiveSymLogLinThresh())

	// Ticks on [-1e5, 1e5] with linthresh=0.5 include zero and mirrored powers of ten.
	p.st.y.rng = Range{-1e5, 1e5}
	ticks := p.st.y.locateTicksScaled(tickOpts{sizePx: 400, pxPerMajor: tickPxPerMajorY}, nil)
	var majors []float64
	for _, tk := range ticks {
		if tk.major {
			majors = append(majors, tk.value)
		}
	}
	require.GreaterOrEqual(t, len(majors), 5)
	require.Contains(t, majors, 0.0)
	// Symmetry check.
	for i := range majors {
		require.InDelta(t, -majors[i], majors[len(majors)-1-i], 1e-9)
	}
	// Readout prints values at their own magnitude.
	require.Equal(t, "1500", axisValueText(&p.st.y, ticks, 1500))
	require.Equal(t, "1.5M", axisValueText(&p.st.y, ticks, 1.5e6))
	require.Equal(t, "-1.5M", axisValueText(&p.st.y, ticks, -1.5e6))

	// Per-frame Setup protocol: next beginFrame resets ScaleSymLog and linthresh.
	p.st.beginFrame()
	require.Equal(t, ScaleLinear, p.st.y.scale)
	require.Equal(t, defaultSymLogLinThresh, p.st.y.effectiveSymLogLinThresh())
}

func TestSetupEqualAspectEnforcesUnityPixelRatio(t *testing.T) {
	// Wide plot area (600x200) with unit square [-1, 1] x [-1, 1] should widen X.
	p := newTestPlot()
	p.SetupEqualAspect()
	p.st.x.rng = Range{-1, 1}
	p.st.y.rng = Range{-1, 1}
	changed := p.applyEqualAspect(600, 200)
	require.True(t, changed)
	require.InDelta(t, 6.0, p.st.x.rng.Size(), 1e-9)
	require.InDelta(t, 2.0, p.st.y.rng.Size(), 1e-9)
	require.InDelta(t, 0.0, (p.st.x.rng.Min+p.st.x.rng.Max)/2, 1e-9)
	require.False(t, p.applyEqualAspect(600, 200), "settled aspect must be idempotent")

	// Tall plot area (200x600) with unit square should widen Y.
	p2 := newTestPlot()
	p2.SetupEqualAspect()
	p2.st.x.rng = Range{-1, 1}
	p2.st.y.rng = Range{-1, 1}
	require.True(t, p2.applyEqualAspect(200, 600))
	require.InDelta(t, 2.0, p2.st.x.rng.Size(), 1e-9)
	require.InDelta(t, 6.0, p2.st.y.rng.Size(), 1e-9)

	// When X has AxisFlagsNoZoom, Y must adjust instead of X.
	p3 := newTestPlot()
	p3.SetupAxes("", "", AxisFlagsNoZoom, AxisFlagsNone)
	p3.SetupEqualAspect()
	p3.st.x.rng = Range{-1, 1}
	p3.st.y.rng = Range{-1, 1}
	require.True(t, p3.applyEqualAspect(600, 200))
	require.InDelta(t, 2.0, p3.st.x.rng.Size(), 1e-9)
	require.InDelta(t, 2.0/3.0, p3.st.y.rng.Size(), 1e-9)
}

func TestNonFiniteAndLogDomainHygiene(t *testing.T) {
	// Log10 auto-fit ignores non-positive and infinite samples.
	p := newTestPlot()
	p.SetupAxisScale(AxisY1, ScaleLog10)
	p.Line("s",
		[]float64{0, 1, 2, 3, 4, 5},
		[]float64{-10, 0, 1, 100, math.Inf(1), math.NaN()},
	)
	require.True(t, p.dataYOk)
	require.Equal(t, 1.0, p.dataYMin)
	require.Equal(t, 100.0, p.dataYMax)

	// Log10 bars anchor yref=0 to tr.yMin and skip non-positive/Inf bars.
	x := axisState{rng: Range{0, 10}, scale: ScaleLinear}
	y := axisState{rng: Range{1, 100}, scale: ScaleLog10}
	tr := newAxisTransform(&x, &y, 0, 0, 100, 100)
	s := seriesFrame{kind: seriesKindBars, xs: []float64{1, 2, 3, 4}, ys: []float64{-5, 0, 10, math.Inf(1)}, width: 0.5, yref: 0}
	minXs, minYs, maxXs, maxYs, _ := barRects(&s, tr, 0xffffffff)
	require.Len(t, minXs, 1)
	require.InDelta(t, 50.0, float64(minYs[0]), 1e-3, "y=10 sits halfway up log10([1,100])")
	require.InDelta(t, 100.0, float64(maxYs[0]), 1e-3, "yref=0 anchors to bottom of log axis")
	require.Less(t, minXs[0], maxXs[0])

	// nearestSample ignores ±Inf as well as NaN.
	idx := nearestSample([]float64{0, 1, 2}, []float64{1, math.Inf(1), 3}, 1.0, false)
	require.Equal(t, 0, idx)

	// digitalRuns splits cleanly on ±Inf.
	var runs int
	digitalRuns([]float64{0, 1, 2, 3, 4}, []float64{1, 1, math.Inf(1), 1, 1}, func(x0, x1, v float64) {
		runs++
	})
	require.Equal(t, 2, runs)
}

func TestDensityScatterDeclarationAutoFitAndSignature(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	const n = 20_000
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := range n {
		xs[i] = rng.NormFloat64() * 2.0
		ys[i] = rng.NormFloat64() * 3.0
	}
	xs[0] = math.NaN()
	ys[1] = math.Inf(-1)

	p := newTestPlot()
	p.DensityScatter("cloud", xs, ys, DensityOptions{
		Transfer:    density2d.TransferEqHist,
		DataVersion: 7,
	})
	require.True(t, p.setupLocked)
	require.True(t, p.dataXOk && p.dataYOk)
	require.True(t, isFinite(p.dataXMin) && isFinite(p.dataXMax))
	require.True(t, isFinite(p.dataYMin) && isFinite(p.dataYMax))
	require.Len(t, p.series, 1)
	require.Equal(t, seriesKindDensity, p.series[0].kind)

	// Signature invalidates when DataVersion, transfer, or viewport moves.
	p.st.x.rng = Range{p.dataXMin, p.dataXMax}
	p.st.y.rng = Range{p.dataYMin, p.dataYMax}
	rx := sanitizeScaled(p.st.x.rng, p.st.x.scale)
	ry := sanitizeScaled(p.st.y.rng, p.st.y.scale)
	tr := newAxisTransform(&p.st.x, &p.st.y, 0, 0, 400, 300)
	d := p.series[0].dens
	sig1 := d.signature(&p.st.x, &p.st.y, rx, ry, tr, 400, 300, []uint32{0x000000ff, 0xffffffff}, false, nil, 0.14, -1)
	d.opts.DataVersion = 8
	sig2 := d.signature(&p.st.x, &p.st.y, rx, ry, tr, 400, 300, []uint32{0x000000ff, 0xffffffff}, false, nil, 0.14, -1)
	require.NotEqual(t, sig1, sig2)

	d.opts.DataVersion = 7
	d.opts.Transfer = density2d.TransferLog
	sig3 := d.signature(&p.st.x, &p.st.y, rx, ry, tr, 400, 300, []uint32{0x000000ff, 0xffffffff}, false, nil, 0.14, -1)
	require.NotEqual(t, sig1, sig3)
}

func TestSetupLineResamplingLockAndDefault(t *testing.T) {
	p := newTestPlot()
	require.Equal(t, ResampleModeAuto, p.resampleMode)
	p.SetupLineResampling(ResampleModeOff)
	require.Equal(t, ResampleModeOff, p.resampleMode)
	p.Line("a", []float64{0, 1}, []float64{0, 1})
	// Setup after first item is ignored.
	p.SetupLineResampling(ResampleModeM4)
	require.Equal(t, ResampleModeOff, p.resampleMode)
}

func TestM4ScratchBufferNeverAliasesCallerSlice(t *testing.T) {
	// A non-monotonic curve returns the caller's slice unmodified (Resampled=false).
	// A subsequent monotonic series must NEVER overwrite that caller slice via
	// plotState.resampleX/resampleY.
	const n = 2000
	paramX := make([]float64, n)
	paramY := make([]float64, n)
	for i := range n {
		a := 4 * math.Pi * float64(i) / float64(n-1)
		paramX[i] = math.Cos(a)
		paramY[i] = math.Sin(a)
	}
	origX := append([]float64(nil), paramX...)
	origY := append([]float64(nil), paramY...)

	monoX := make([]float64, n)
	monoY := make([]float64, n)
	for i := range n {
		monoX[i] = -1.0 + 2.0*float64(i)/float64(n-1)
		monoY[i] = float64(i) * 0.01
	}

	p := newTestPlot()
	p.st.x.rng = Range{-1, 1}
	p.st.y.rng = Range{-2, 25}
	tr := newAxisTransform(&p.st.x, &p.st.y, 0, 0, 100, 100)

	sParam := seriesFrame{kind: seriesKindLine, xs: paramX, ys: paramY}
	sMono := seriesFrame{kind: seriesKindLine, xs: monoX, ys: monoY}
	// Run resampling helper directly (avoiding nil paint-stream calls).
	rx := sanitizeScaled(p.st.x.rng, p.st.x.scale)
	outX, outY := p.resampledLine(&sParam, tr, rx)
	require.Equal(t, n, len(outX))
	require.Equal(t, n, len(outY))

	outX2, outY2 := p.resampledLine(&sMono, tr, rx)
	require.Less(t, len(outX2), n)
	require.Equal(t, len(outX2), len(outY2))
	require.Equal(t, origX, paramX, "caller parametric X slice must never be mutated")
	require.Equal(t, origY, paramY, "caller parametric Y slice must never be mutated")
}

func TestPrepareDensityScalarCategoricalCacheEvictionAndAnonIsolation(t *testing.T) {
	p := newTestPlot()
	p.st.begins = 1
	p.st.x.rng = Range{1, 1000}
	p.st.y.rng = Range{-100, 100}
	p.SetupAxisScale(AxisX1, ScaleLog10)
	p.SetupAxisSymLog(AxisY1, 1.0)

	// Before rasterizing, DensityStats reports not-ok.
	_, ok := p.DensityStats("cloud")
	require.False(t, ok)

	xs := []float64{-5, 0, 1, 10, 100, 1000}
	ys := []float64{0, 0, -50, 0, 50, 10}
	p.DensityScatter("cloud", xs, ys, DensityOptions{
		Transfer:    density2d.TransferEqHist,
		DataVersion: 1,
		Oversample:  2,
	})
	tr := newAxisTransform(&p.st.x, &p.st.y, 0, 0, 64, 48)
	dt, key, w, h, prepOk := p.prepareDensity(&p.series[0], 0, tr, 64, 48)
	require.True(t, prepOk)
	require.Equal(t, "cloud", key)
	require.Equal(t, 128, w)
	require.Equal(t, 96, h)
	require.Equal(t, uint64(1), dt.version)
	require.Equal(t, 4, dt.stats.VisiblePoints, "log10 X must drop non-positive x=-5, 0")
	require.Equal(t, 2, dt.stats.InvalidPoints)

	stats, ok := p.DensityStats("cloud")
	require.True(t, ok)
	require.Equal(t, dt.stats, stats)

	// Unchanged frame hits cache (version does not bump).
	p.st.begins = 2
	dt2, _, _, _, prepOk := p.prepareDensity(&p.series[0], 0, tr, 64, 48)
	require.True(t, prepOk)
	require.Equal(t, dt, dt2)
	require.Equal(t, uint64(1), dt2.version)

	// Categorical mode with default Okabe-Ito colors + multiple anonymous ""
	// series in the same frame must not clobber each other's cache slots.
	p.st.begins = 3
	cats := []uint8{0, 1, 0, 1, 0, 1}
	p.DensityScatter("", xs, ys, DensityOptions{Categories: cats, NoSpread: true, MinPaletteT: -1})
	p.DensityScatter("", xs, ys, DensityOptions{Categories: cats, SpreadRadius: 1})
	dtA, keyA, _, _, okA := p.prepareDensity(&p.series[1], 0, tr, 40, 30)
	dtB, keyB, _, _, okB := p.prepareDensity(&p.series[2], 1, tr, 40, 30)
	require.True(t, okA && okB)
	require.Equal(t, "", keyA)
	require.NotEqual(t, keyA, keyB, "second anonymous DensityScatter in same frame must disambiguate key")
	require.NotSame(t, dtA, dtB)
	require.Equal(t, 0, dtA.stats.EffectiveSpread)
	require.Equal(t, 1, dtB.stats.EffectiveSpread)

	// LRU eviction: filling past maxDensityTextures across frames evicts stale entries.
	for i := range maxDensityTextures + 3 {
		p.st.begins = uint64(10 + i)
		lbl := "s-" + string(rune('a'+i))
		s := seriesFrame{
			kind: seriesKindDensity, label: lbl, xs: xs[2:], ys: ys[2:],
			dens: &densityFrame{xs: xs[2:], ys: ys[2:], opts: DensityOptions{NoSpread: true}},
		}
		_, _, _, _, okEv := p.prepareDensity(&s, 0, tr, 16, 16)
		require.True(t, okEv)
	}
	require.LessOrEqual(t, len(p.st.densityCache), maxDensityTextures)
}

func TestLogAxisBarEdgeClampingAndSeriesLabelBreaks(t *testing.T) {
	// Vertical bar centered at x=1 with width=4 has left edge x-half=-1 <= 0;
	// on ScaleLog10 X it must clamp to tr.xMin rather than collapsing to 5e-324.
	xLog := axisState{rng: Range{0.5, 100}, scale: ScaleLog10}
	yLin := axisState{rng: Range{0, 10}, scale: ScaleLinear}
	trX := newAxisTransform(&xLog, &yLin, 0, 0, 100, 100)
	sV := seriesFrame{kind: seriesKindBars, xs: []float64{1}, ys: []float64{5}, width: 4, yref: 0}
	minXs, _, maxXs, _, _ := barRects(&sV, trX, 0xffffffff)
	require.Len(t, minXs, 1)
	require.InDelta(t, 0.0, float64(minXs[0]), 1e-3, "clamped log-X left edge sits at tr.xMin (px 0)")
	require.Greater(t, maxXs[0], minXs[0])

	// Horizontal bar centered at y=1 with width=4 on ScaleLog10 Y clamps to tr.yMin.
	xLin := axisState{rng: Range{0, 10}, scale: ScaleLinear}
	yLog := axisState{rng: Range{0.5, 100}, scale: ScaleLog10}
	trY := newAxisTransform(&xLin, &yLog, 0, 0, 100, 100)
	sH := seriesFrame{kind: seriesKindBarsH, xs: []float64{5}, ys: []float64{1}, width: 4, yref: 0}
	_, minYs, _, maxYs, _ := barRects(&sH, trY, 0xffffffff)
	require.Len(t, minYs, 1)
	require.InDelta(t, 100.0, float64(maxYs[0]), 1e-3, "clamped log-Y bottom edge sits at tr.yMin (px 100)")
	require.Less(t, minYs[0], maxYs[0])

	// lineCrossesRect and lineEnd ignore non-positive Y points on ScaleLog10 Y.
	sLine := seriesFrame{
		kind: seriesKindLine,
		xs:   []float64{1, 2, 3},
		ys:   []float64{-10, 0, -5},
	}
	require.False(t, lineCrossesRect(&sLine, trY, 0, 0, 100, 100))
	_, _, end := lineEnd(&sLine, trY, 0, 0, 100, 100)
	require.Equal(t, lineEndNone, end)
}
