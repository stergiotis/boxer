package density2d_test

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/math/numerical/density2d"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func TestAggregateCountsAndEmptyTransparency(t *testing.T) {
	xs := []float64{0, 1, 1, math.NaN(), 2.0, 0.5}
	ys := []float64{0, 1, 1, 0.5, 0.5, math.Inf(1)}
	opts := density2d.Options{
		Width:  2,
		Height: 2,
		XMin:   0, XMax: 1,
		YMin: 0, YMax: 1,
	}
	g := density2d.Aggregate(xs, ys, nil, opts, nil)
	require.Equal(t, 6, g.Stats.TotalPoints)
	require.Equal(t, 3, g.Stats.VisiblePoints)
	require.Equal(t, 2, g.Stats.InvalidPoints)
	require.Equal(t, 1, g.Stats.OutOfViewPoints)
	require.Equal(t, 2, g.Stats.OccupiedPixels)
	require.Equal(t, 1.0, g.Stats.MinValue)
	require.Equal(t, 2.0, g.Stats.MaxValue)

	// Row 0 is top (y=1): (1,1) lands at row=0, col=1 with count 2.
	// Row 1 is bottom (y=0): (0,0) lands at row=1, col=0 with count 1.
	require.Equal(t, uint32(2), g.Counts[0*2+1])
	require.Equal(t, uint32(1), g.Counts[1*2+0])
	require.Equal(t, uint32(0), g.Counts[0*2+0])
	require.True(t, math.IsNaN(g.Values[0*2+0]), "empty pixel must be NaN")

	pal := []uint32{0x102030ff, 0xf0e0d0ff}
	pix, _ := density2d.Rasterize(g, pal, opts, nil)
	require.Equal(t, uint32(0), pix[0*2+0], "empty pixel must be transparent 0x00000000")
	require.Equal(t, uint32(0), pix[1*2+1], "empty pixel must be transparent 0x00000000")
	require.NotEqual(t, uint32(0), pix[0*2+1])
	require.NotEqual(t, uint32(0), pix[1*2+0])
}

func TestAggregateInvertAxesOrientation(t *testing.T) {
	// Point at (x=0, y=0) with InvertX and InvertY:
	// InvertX puts x=0 on the RIGHT (col=1); InvertY puts y=0 at the TOP (row=0).
	opts := density2d.Options{
		Width: 2, Height: 2,
		XMin: 0, XMax: 1, YMin: 0, YMax: 1,
		InvertX: true, InvertY: true,
	}
	g := density2d.Aggregate([]float64{0}, []float64{0}, nil, opts, nil)
	require.Equal(t, uint32(1), g.Counts[0*2+1])
}

func TestEqHistRevealsFilamentsUnderExtremeOutlier(t *testing.T) {
	// Build a 10x10 grid with:
	//   - 1 hot core pixel of count 10,000
	//   - 20 filament pixels of counts 2..21
	//   - 50 background pixels of count 1
	// Under linear transfer, counts 2..21 collapse to < 0.002 of the palette.
	// Under TransferEqHist, counts 2..21 must spread across the entire palette!
	var xs, ys []float64
	// Hot pixel at (9.5, 9.5)
	for range 10_000 {
		xs = append(xs, 9.5)
		ys = append(ys, 9.5)
	}
	// Filament pixels at x=0..9, y=0..1 with counts 2..21
	c := 2
	for y := range 2 {
		for x := range 10 {
			for range c {
				xs = append(xs, float64(x)+0.5)
				ys = append(ys, float64(y)+0.5)
			}
			c++
		}
	}
	// Sparse floor pixels of count 1 at y=3..7
	for y := 3; y < 8; y++ {
		for x := range 10 {
			xs = append(xs, float64(x)+0.5)
			ys = append(ys, float64(y)+0.5)
		}
	}

	opts := density2d.Options{
		Width: 10, Height: 10,
		XMin: 0, XMax: 10, YMin: 0, YMax: 10,
		Transfer: density2d.TransferEqHist,
	}
	g := density2d.Aggregate(xs, ys, nil, opts, nil)
	// Monochrome linear ramp 0x000000ff -> 0xffffffff so R channel == round(t*255).
	pal := []uint32{0x000000ff, 0xffffffff}
	pixEq, _ := density2d.Rasterize(g, pal, opts, nil)

	optsLin := opts
	optsLin.Transfer = density2d.TransferLinear
	pixLin, _ := density2d.Rasterize(g, pal, optsLin, nil)

	// Inspect the pixel with count=21 (x=9, y=1 -> row=8, col=9).
	idxFil := 8*10 + 9
	rEq := (pixEq[idxFil] >> 24) & 0xff
	rLin := (pixLin[idxFil] >> 24) & 0xff
	require.LessOrEqual(t, rLin, uint32(1), "linear transfer should crush count=21 against 10k spike")
	require.Greater(t, rEq, uint32(200), "eq_hist must lift count=21 filament clearly above floor")

	// Inspect a count=1 pixel (x=0, y=3 -> row=6, col=0): maps to t=0 (R=0, alpha=0xff).
	idxFloor := 6*10 + 0
	require.Equal(t, uint32(0x000000ff), pixEq[idxFloor])
}

func TestDynamicSpreadActivatesOnlyWhenSparse(t *testing.T) {
	pal := []uint32{0x0000ffff, 0xffff00ff}
	// 1) Sparse: 3 isolated pixels on a 50x50 grid -> DynSpread must dilate.
	opts := density2d.Options{
		Width: 50, Height: 50,
		XMin: 0, XMax: 50, YMin: 0, YMax: 50,
		SpreadRadius: -1,
	}
	gSparse := density2d.Aggregate([]float64{5, 25, 45}, []float64{5, 25, 45}, nil, opts, nil)
	_, spreadSparse := density2d.Rasterize(gSparse, pal, opts, nil)
	require.Greater(t, spreadSparse, 0, "sparse isolated points must trigger DynSpread")

	// 2) Dense: filled 20x20 block -> every pixel has 8-neighbors -> spread == 0.
	var xs, ys []float64
	for y := range 20 {
		for x := range 20 {
			xs = append(xs, float64(x)+10.5)
			ys = append(ys, float64(y)+10.5)
		}
	}
	gDense := density2d.Aggregate(xs, ys, nil, opts, nil)
	_, spreadDense := density2d.Rasterize(gDense, pal, opts, nil)
	require.Equal(t, 0, spreadDense, "dense connected block must stay crisp at 1 px")
}

func TestAggregateReductionsMeanMinMaxSum(t *testing.T) {
	xs := []float64{0.5, 0.5, 0.5}
	ys := []float64{0.5, 0.5, 0.5}
	zs := []float64{2.0, 4.0, 9.0}
	base := density2d.Options{Width: 1, Height: 1, XMin: 0, XMax: 1, YMin: 0, YMax: 1}

	for _, tc := range []struct {
		red  density2d.ReduceE
		want float64
	}{
		{density2d.ReduceCount, 3.0},
		{density2d.ReduceSum, 15.0},
		{density2d.ReduceMean, 5.0},
		{density2d.ReduceMin, 2.0},
		{density2d.ReduceMax, 9.0},
	} {
		o := base
		o.Reduce = tc.red
		g := density2d.Aggregate(xs, ys, zs, o, nil)
		require.InDelta(t, tc.want, g.Values[0], 1e-12)
	}
}

func TestAggregateCategoricalUnbiasedMixing(t *testing.T) {
	// Equal numbers of pure red and pure green in the same pixel must produce
	// identical RGBA regardless of point ordering (no last-plotted-wins bias).
	pal := []uint32{0xff0000ff, 0x00ff00ff}
	opts := density2d.Options{Width: 1, Height: 1, XMin: 0, XMax: 1, YMin: 0, YMax: 1}
	xs := []float64{0.5, 0.5}
	ys := []float64{0.5, 0.5}

	pixAB, stAB := density2d.AggregateCategorical(xs, ys, []uint8{0, 1}, pal, opts, nil)
	pixBA, stBA := density2d.AggregateCategorical(xs, ys, []uint8{1, 0}, pal, opts, nil)
	require.Equal(t, 2, stAB.VisiblePoints)
	require.Equal(t, stAB, stBA)
	require.Equal(t, pixAB[0], pixBA[0], "categorical mixing must be order-independent")
	// Both R and G channels must be active (neither color hid the other).
	r := (pixAB[0] >> 24) & 0xff
	g := (pixAB[0] >> 16) & 0xff
	require.Greater(t, r, uint32(150))
	require.Greater(t, g, uint32(150))
}

func TestAggregatePropertyCountConservation(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := rapid.IntRange(1, 32).Draw(t, "w")
		h := rapid.IntRange(1, 32).Draw(t, "h")
		n := rapid.IntRange(0, 400).Draw(t, "n")
		xs := make([]float64, n)
		ys := make([]float64, n)
		for i := range n {
			if rapid.Float64Range(0, 1).Draw(t, "bad") < 0.05 {
				xs[i] = math.NaN()
				ys[i] = 0
			} else {
				xs[i] = rapid.Float64Range(-2, 12).Draw(t, "x")
				ys[i] = rapid.Float64Range(-2, 12).Draw(t, "y")
			}
		}
		opts := density2d.Options{
			Width: w, Height: h,
			XMin: 0, XMax: 10, YMin: 0, YMax: 10,
			InvertX: rapid.Bool().Draw(t, "invX"),
			InvertY: rapid.Bool().Draw(t, "invY"),
		}
		g := density2d.Aggregate(xs, ys, nil, opts, nil)
		require.Equal(t, n, g.Stats.TotalPoints)
		require.Equal(t, n, g.Stats.VisiblePoints+g.Stats.InvalidPoints+g.Stats.OutOfViewPoints)
		var sum uint64
		occ := 0
		for i, cn := range g.Counts {
			sum += uint64(cn)
			if cn > 0 {
				occ++
				require.False(t, math.IsNaN(g.Values[i]))
			} else {
				require.True(t, math.IsNaN(g.Values[i]))
			}
		}
		require.Equal(t, uint64(g.Stats.VisiblePoints), sum)
		require.Equal(t, g.Stats.OccupiedPixels, occ)
	})
}

func TestAggregateCategoricalEmptyReturnsTransparentGrid(t *testing.T) {
	pal := []uint32{0xff0000ff, 0x00ff00ff}
	opts := density2d.Options{Width: 4, Height: 3, XMin: 0, XMax: 1, YMin: 0, YMax: 1}
	pix, st := density2d.AggregateCategorical(nil, nil, nil, pal, opts, nil)
	require.Len(t, pix, 12)
	require.Equal(t, 0, st.OccupiedPixels)
	for _, p := range pix {
		require.Equal(t, uint32(0), p)
	}
}

func TestAggregateCategoricalSpreadIsCountWeighted(t *testing.T) {
	// 100 red points at pixel (1,1) next to 1 blue point at pixel (2,1).
	// With spread=1, pixel (1,1) overlaps both and must remain overwhelmingly
	// red (100:1) rather than 50/50 purple.
	pal := []uint32{0xff0000ff, 0x0000ffff}
	xs := make([]float64, 0, 101)
	ys := make([]float64, 0, 101)
	cats := make([]uint8, 0, 101)
	for range 100 {
		xs = append(xs, 1.5)
		ys = append(ys, 1.5)
		cats = append(cats, 0)
	}
	xs = append(xs, 2.5)
	ys = append(ys, 1.5)
	cats = append(cats, 1)

	opts := density2d.Options{
		Width: 4, Height: 3,
		XMin: 0, XMax: 4, YMin: 0, YMax: 3,
		SpreadRadius: 1,
	}
	pix, st := density2d.AggregateCategorical(xs, ys, cats, pal, opts, nil)
	require.Equal(t, 1, st.EffectiveSpread)
	// Row 1, col 1 (y=1.5 in [0,3] is middle row 1).
	px := pix[1*4+1]
	r := (px >> 24) & 0xff
	b := (px >> 8) & 0xff
	require.Greater(t, r, uint32(235), "dominant 100-point red cluster must stay strongly red")
	require.Less(t, b, uint32(40), "adjacent 1-point blue outlier must not dilute red cluster 50/50")
}

func TestRasterizeExtremeFloatSpansDoNotProduceNaN(t *testing.T) {
	pal := []uint32{0x000000ff, 0xffffffff}
	xs := []float64{0.25, 0.75}
	ys := []float64{0.5, 0.5}
	zs := []float64{-1e308, 1e308}
	for _, tr := range []density2d.TransferE{
		density2d.TransferEqHist,
		density2d.TransferLog,
		density2d.TransferCbrt,
		density2d.TransferLinear,
	} {
		opts := density2d.Options{
			Width: 2, Height: 1, XMin: 0, XMax: 1, YMin: 0, YMax: 1,
			Reduce: density2d.ReduceSum, Transfer: tr,
		}
		g := density2d.Aggregate(xs, ys, zs, opts, nil)
		pix, _ := density2d.Rasterize(g, pal, opts, nil)
		require.Len(t, pix, 2)
		require.Equal(t, uint32(0x000000ff), pix[0], "transfer %v low pixel", tr)
		require.Equal(t, uint32(0xffffffff), pix[1], "transfer %v high pixel", tr)
	}
}

func TestAggregateWithAxisTransformsAndDegenerateBounds(t *testing.T) {
	logFwd := func(v float64) float64 {
		if !(v > 0) {
			return math.NaN()
		}
		return math.Log10(v)
	}
	// 10 sits halfway between 1 and 100 in log10 space.
	opts := density2d.Options{
		Width: 10, Height: 4,
		XMin: 100, XMax: 1, // reversed bounds normalize cleanly
		YMin: 0, YMax: 4,
		FwdX: logFwd,
	}
	xs := []float64{1, 10, 100, -5, 0}
	ys := []float64{2, 2, 2, 2, 2}
	g := density2d.Aggregate(xs, ys, nil, opts, nil)
	require.Equal(t, 5, g.Stats.TotalPoints)
	require.Equal(t, 3, g.Stats.VisiblePoints)
	require.Equal(t, 2, g.Stats.InvalidPoints, "non-positive log10 values must count as invalid")
	// Equal single counts across all occupied pixels exercise fillConstantNorm.
	pal := []uint32{0x000000ff, 0xffffffff}
	pix, _ := density2d.Rasterize(g, pal, opts, nil)
	require.Len(t, pix, 40)

	// Degenerate bounds (log10 on non-positive XMin) yield empty grid without panicking.
	bad := density2d.Aggregate(xs, ys, nil, density2d.Options{
		Width: 8, Height: 8, XMin: -1, XMax: 10, YMin: 0, YMax: 1, FwdX: logFwd,
	}, g)
	require.Equal(t, 0, bad.Width)
	require.Equal(t, 0, bad.Height)
}

func TestGridAggregateCategoricalMatchesAndZeroAllocsSteadyState(t *testing.T) {
	xs := []float64{-2, -1, 0, 1, 2, 0.1, -0.2, 0.3}
	ys := []float64{-1, 0, 1, 0.5, -0.5, 0.2, -0.3, 0.4}
	cats := []uint8{0, 1, 2, 0, 1, 2, 0, 1}
	pal := []uint32{0xe69f00ff, 0x56b4e9ff, 0x009e73ff}

	for _, spread := range []int{0, 2, -1} {
		opts := density2d.Options{
			Width: 64, Height: 48,
			XMin: -3, XMax: 3, YMin: -2, YMax: 2,
			Transfer:     density2d.TransferEqHist,
			SpreadRadius: spread,
		}
		wantPix, wantSt := density2d.AggregateCategorical(xs, ys, cats, pal, opts, nil)
		var g density2d.Grid
		var pix []uint32
		gotPix, gotSt := g.AggregateCategorical(xs, ys, cats, pal, opts, pix)
		require.Equal(t, wantSt, gotSt)
		require.Equal(t, wantPix, gotPix)

		// Steady-state reuse must allocate 0 bytes/op.
		allocs := testing.AllocsPerRun(50, func() {
			pix, _ = g.AggregateCategorical(xs, ys, cats, pal, opts, pix)
		})
		require.Equal(t, 0.0, allocs, "spread=%d steady-state Grid.AggregateCategorical must zero-alloc", spread)
	}

	// Scalar Aggregate + Rasterize steady-state must also zero-alloc.
	var g density2d.Grid
	var pix []uint32
	sOpts := density2d.Options{
		Width: 64, Height: 48,
		XMin: -3, XMax: 3, YMin: -2, YMax: 2,
		Transfer: density2d.TransferEqHist, SpreadRadius: -1,
	}
	density2d.Aggregate(xs, ys, nil, sOpts, &g)
	pix, _ = density2d.Rasterize(&g, pal, sOpts, pix)
	allocs := testing.AllocsPerRun(50, func() {
		density2d.Aggregate(xs, ys, nil, sOpts, &g)
		pix, _ = density2d.Rasterize(&g, pal, sOpts, pix)
	})
	require.Equal(t, 0.0, allocs, "steady-state Aggregate+Rasterize must zero-alloc")
}

func TestCategoricalLinearRGBExactRoundTripAll256Levels(t *testing.T) {
	pal := make([]uint32, 256)
	xs := make([]float64, 256)
	ys := make([]float64, 256)
	cats := make([]uint8, 256)
	for i := range 256 {
		v := uint32(i)
		pal[i] = (v << 24) | (v << 16) | (v << 8) | 0xff
		xs[i] = float64(i) + 0.5
		ys[i] = 0.5
		cats[i] = uint8(i)
	}
	opts := density2d.Options{
		Width: 256, Height: 1,
		XMin: 0, XMax: 256, YMin: 0, YMax: 1,
		SpreadRadius: 0,
	}
	var g density2d.Grid
	pix, st := g.AggregateCategorical(xs, ys, cats, pal, opts, nil)
	require.Equal(t, 256, st.OccupiedPixels)
	for i := range 256 {
		got := (pix[i] >> 24) & 0xff
		require.Equal(t, uint32(i), got, "sRGB level %d failed exact round-trip through sqrt LUT", i)
	}
}
