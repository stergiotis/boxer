package colormap

import (
	"image/color"
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/designsystem/colors/oklab"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens/data_encoding"
	"github.com/stretchr/testify/require"
)

func TestFromSequentialMatchesDesignSystemLUT(t *testing.T) {
	batlow := FromSequential(styletokens.SequentialBatlow)
	require.Len(t, batlow, 256)
	for i := range 256 {
		c := data_encoding.Batlow[i]
		want := (uint32(c[0]) << 24) | (uint32(c[1]) << 16) | (uint32(c[2]) << 8) | 0xff
		require.Equal(t, want, batlow[i], "index %d", i)
	}
	viridis := FromSequential(styletokens.SequentialViridis)
	require.Len(t, viridis, 256)
	for i := range 256 {
		c := data_encoding.Viridis[i]
		want := (uint32(c[0]) << 24) | (uint32(c[1]) << 16) | (uint32(c[2]) << 8) | 0xff
		require.Equal(t, want, viridis[i], "index %d", i)
	}
	// Out-of-range enum falls back safely without panicking.
	require.Equal(t, batlow, FromSequential(styletokens.SequentialE(250)))
}

func TestFromDivergingMatchesDesignSystemLUT(t *testing.T) {
	vik := FromDiverging(styletokens.DivergingVik)
	require.Len(t, vik, 256)
	for i := range 256 {
		c := data_encoding.Vik[i]
		want := (uint32(c[0]) << 24) | (uint32(c[1]) << 16) | (uint32(c[2]) << 8) | 0xff
		require.Equal(t, want, vik[i], "index %d", i)
	}
	require.Equal(t, vik, FromDiverging(styletokens.DivergingE(250)))
}

func rgbaToOKLab(rgba uint32) (L, a, b float64) {
	r := oklab.SrgbToLinear(float64((rgba>>24)&0xff) / 255.0)
	g := oklab.SrgbToLinear(float64((rgba>>16)&0xff) / 255.0)
	bl := oklab.SrgbToLinear(float64((rgba>>8)&0xff) / 255.0)
	return oklab.LinearSrgbToOklab(r, g, bl)
}

func TestCyclicOklch256WrapAndIsoLuminance(t *testing.T) {
	pal := CyclicOklch256()
	require.Len(t, pal, 256)
	// Exact wrap continuity.
	require.Equal(t, pal[0], pal[255])

	var minL, maxL = 2.0, -1.0
	var minC, maxC = 2.0, -1.0
	for i, rgba := range pal {
		require.Equal(t, uint32(0xff), rgba&0xff, "opaque at %d", i)
		L, a, b := rgbaToOKLab(rgba)
		C := math.Hypot(a, b)
		minL, maxL = min(minL, L), max(maxL, L)
		minC, maxC = min(minC, C), max(maxC, C)
	}
	// Constant lightness & chroma within 8-bit quantization tolerance.
	require.Less(t, maxL-minL, 0.015, "iso-luminance drift too large: [%v, %v]", minL, maxL)
	require.Less(t, maxC-minC, 0.015, "chroma drift too large: [%v, %v]", minC, maxC)
	require.Greater(t, minC, 0.07, "cyclic chroma should stay vivid")
}

func TestCyclicPhase256WrapSymmetryUniformityAndCVD(t *testing.T) {
	pal := CyclicPhase256()
	require.Len(t, pal, 256)
	require.Equal(t, pal[0], pal[255])

	// Check lightness dark at wrap (0, 255), bright at midpoint (127/128),
	// and opposite b* signs in first half (cool) vs second half (warm) for CVD safety.
	L0, _, _ := rgbaToOKLab(pal[0])
	Lmid, _, _ := rgbaToOKLab(pal[128])
	require.Less(t, L0, 0.35)
	require.Greater(t, Lmid, 0.80)

	_, _, bQ1 := rgbaToOKLab(pal[64])
	_, _, bQ3 := rgbaToOKLab(pal[192])
	require.Less(t, bQ1, -0.05, "first half should be cool (b < 0)")
	require.Greater(t, bQ3, 0.05, "second half should be warm (b > 0)")

	// Perceptual step uniformity (arc-length re-parameterized).
	steps := make([]float64, 255)
	sum := 0.0
	for i := range 255 {
		L1, a1, b1 := rgbaToOKLab(pal[i])
		L2, a2, b2 := rgbaToOKLab(pal[i+1])
		d := math.Sqrt((L2-L1)*(L2-L1) + (a2-a1)*(a2-a1) + (b2-b1)*(b2-b1))
		steps[i] = d
		sum += d
	}
	mean := sum / float64(len(steps))
	for i, d := range steps {
		require.InDelta(t, mean, d, mean*0.6+0.004, "step %d perceptual jump %v vs mean %v", i, d, mean)
	}
}

func TestPrebakeOKLabEndpointsAndSmoothness(t *testing.T) {
	stops := []uint32{0x0000ffff, 0xffff00ff}
	baked := PrebakeOKLab(stops, 64)
	require.Len(t, baked, 64)
	require.Equal(t, stops[0], baked[0])
	require.Equal(t, stops[1], baked[63])
	// OKLab midpoint between blue and yellow avoids muddy dark gray (L > 0.65).
	Lmid, _, _ := rgbaToOKLab(baked[32])
	require.Greater(t, Lmid, 0.65)
}

func TestMapAndNormalizeSqrtScale(t *testing.T) {
	cfg := NewConfig(FromSequential(styletokens.SequentialBatlow), 0, 100)
	cfg.Scale = ScaleSqrtE
	cfg.UnderflowColor = color.NRGBA{R: 0x22, A: 0xff}
	cfg.OverflowColor = color.NRGBA{B: 0x44, A: 0xff}

	require.InDelta(t, 0.0, cfg.Normalize(0), 1e-12)
	require.InDelta(t, 0.5, cfg.Normalize(25), 1e-12)
	require.InDelta(t, 1.0, cfg.Normalize(100), 1e-12)

	src := []float32{-1, 0, 25, 100, 120, float32(math.NaN())}
	dst := make([]uint32, len(src))
	stats := cfg.Map(src, dst)
	require.Equal(t, uint32(1), stats.Underflow)
	require.Equal(t, uint32(1), stats.Overflow)
	require.Equal(t, uint32(1), stats.BadSamples)
	require.Equal(t, cfg.Palette[0], dst[1])
	require.Equal(t, cfg.Palette[len(cfg.Palette)-1], dst[3])
}

func TestMapAndNormalizeSymLogScale(t *testing.T) {
	cfg := NewConfig(FromDiverging(styletokens.DivergingVik), -1000, 1000)
	cfg.Scale = ScaleSymLogE
	cfg.LinThresh = 1.0

	// Symmetric bounds place zero at exact midpoint 0.5.
	require.InDelta(t, 0.5, cfg.Normalize(0), 1e-12)
	require.InDelta(t, 0.0, cfg.Normalize(-1000), 1e-12)
	require.InDelta(t, 1.0, cfg.Normalize(1000), 1e-12)
	// Odd symmetry around midpoint.
	require.InDelta(t, 1.0-cfg.Normalize(10), cfg.Normalize(-10), 1e-12)

	src := []float32{-2000, -1000, 0, 1000, 2000, float32(math.Inf(1))}
	dst := make([]uint32, len(src))
	stats := cfg.Map(src, dst)
	require.Equal(t, uint32(1), stats.Underflow)
	require.Equal(t, uint32(1), stats.Overflow)
	require.Equal(t, uint32(1), stats.BadSamples)
	require.Equal(t, cfg.Palette[0], dst[1])
	require.Equal(t, cfg.Palette[len(cfg.Palette)-1], dst[3])
}

func TestNormalizeNaNAllScalesAndSymLogConsistency(t *testing.T) {
	pal := FromDiverging(styletokens.DivergingVik)
	for _, tc := range []struct {
		name  string
		scale ScaleE
		lo    float64
		hi    float64
	}{
		{"linear", ScaleLinearE, -10, 10},
		{"log", ScaleLogE, 1, 1000},
		{"db", ScaleDbE, -80, 0},
		{"sqrt", ScaleSqrtE, 0, 100},
		{"symlog", ScaleSymLogE, -1e4, 1e4},
	} {
		cfg := NewConfig(pal, tc.lo, tc.hi)
		cfg.Scale = tc.scale
		got := cfg.Normalize(math.NaN())
		require.False(t, math.IsNaN(got), "%s: Normalize(NaN) must not return NaN", tc.name)
		require.Equal(t, 0.0, got, "%s: Normalize(NaN) must return 0", tc.name)
	}

	// Verify hoisted Map fast path matches scalar At across normal and extreme LinThresh.
	for _, lt := range []float64{1.0, 0.01, 1e-30, 1e-320} {
		cfg := NewConfig(pal, -1e4, 1e4)
		cfg.Scale = ScaleSymLogE
		cfg.LinThresh = lt
		src := []float32{-1e4, -500, -1, 0, 1, 500, 1e4}
		dst := make([]uint32, len(src))
		stats := cfg.Map(src, dst)
		require.Equal(t, ColumnStats{}, stats, "lt=%v", lt)
		for i, v := range src {
			require.Equal(t, cfg.At(float64(v)), dst[i], "lt=%v sample %v", lt, v)
		}
	}
}

func BenchmarkColormapMapSymLog(b *testing.B) {
	const n = 256 * 256
	src := make([]float32, n)
	for i := range n {
		// Sweep symmetrically across [-1e4, 1e4].
		t := float64(i)/float64(n-1)*2.0 - 1.0
		src[i] = float32(t * 1e4)
	}
	dst := make([]uint32, n)
	cfg := NewConfig(FromDiverging(styletokens.DivergingVik), -1e4, 1e4)
	cfg.Scale = ScaleSymLogE
	cfg.LinThresh = 1.0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cfg.Map(src, dst)
	}
}

func TestDiscreteBinsQuantizationAllScales(t *testing.T) {
	pal := FromDiverging(styletokens.DivergingVik)

	// Odd Bins on symmetric diverging Vik puts 0 in the exact neutral center band.
	cfg := NewConfig(pal, -100, 100)
	cfg.Bins = 5
	require.True(t, cfg.IsDiscrete())
	require.Equal(t, 5, cfg.BandCount())
	require.Equal(t, paletteLerp(pal, 0.5), cfg.At(0))
	require.Equal(t, pal[0], cfg.At(-100))
	require.Equal(t, pal[len(pal)-1], cfg.At(100))
	require.Equal(t, cfg.BandColor(0), cfg.At(-99.9))
	require.Equal(t, cfg.BandColor(0), cfg.At(-60.01))
	require.Equal(t, cfg.BandColor(1), cfg.At(-59.99))
	require.Equal(t, cfg.BandColor(4), cfg.At(100))
	// Out-of-range BandColor clamps safely.
	require.Equal(t, cfg.BandColor(0), cfg.BandColor(-3))
	require.Equal(t, cfg.BandColor(4), cfg.BandColor(99))

	// Verify Map == At across all 5 scales, plus Bins > 256 fallback path.
	for _, tc := range []struct {
		name  string
		scale ScaleE
		lo    float64
		hi    float64
		bins  uint16
		vals  []float32
	}{
		{"linear5", ScaleLinearE, 0, 10, 5, []float32{0, 1.9, 2.0, 5.0, 9.9, 10.0}},
		{"log4", ScaleLogE, 1, 1e4, 4, []float32{1, 5, 10, 50, 100, 999, 1e4}},
		{"db4", ScaleDbE, -40, 0, 4, []float32{1.1e-4, 1e-3, 1e-2, 1e-1, 1.0}},
		{"sqrt5", ScaleSqrtE, 0, 100, 5, []float32{0, 3.9, 4.1, 25, 64, 100}},
		{"symlog7", ScaleSymLogE, -1000, 1000, 7, []float32{-1000, -50, 0, 50, 1000}},
		{"bins300", ScaleLinearE, 0, 300, 300, []float32{0, 1.5, 150, 299.9, 300}},
	} {
		c := NewConfig(pal, tc.lo, tc.hi)
		c.Scale = tc.scale
		c.Bins = tc.bins
		dst := make([]uint32, len(tc.vals))
		stats := c.Map(tc.vals, dst)
		require.Equal(t, ColumnStats{}, stats, tc.name)
		for i, v := range tc.vals {
			require.Equal(t, c.At(float64(v)), dst[i], "%s[%d]=%v", tc.name, i, v)
		}
	}

	// Map with Bins must allocate zero heap memory.
	src := make([]float32, 128)
	for i := range src {
		src[i] = float32(-100 + float64(i)*200/127)
	}
	dst := make([]uint32, len(src))
	allocs := testing.AllocsPerRun(50, func() {
		cfg.Map(src, dst)
	})
	require.Zero(t, allocs, "quantized Map must not allocate")
}

func TestDiscreteBoundariesAndFallback(t *testing.T) {
	pal := FromSequential(styletokens.SequentialBatlow)
	cfg := NewConfig(pal, 0, 1)
	cfg.Boundaries = []float64{0.001, 0.01, 0.05, 0.1, 1.0}
	cfg.UnderflowColor = color.NRGBA{R: 0x11, A: 0xff}
	cfg.OverflowColor = color.NRGBA{B: 0x99, A: 0xff}
	cfg.BadColor = color.NRGBA{G: 0x77, A: 0xff}

	require.True(t, cfg.IsDiscrete())
	require.True(t, cfg.HasValidBoundaries())
	require.Equal(t, 4, cfg.BandCount())
	lo, hi := cfg.Range()
	require.Equal(t, 0.001, lo)
	require.Equal(t, 1.0, hi)

	// Left-closed intervals [b_j, b_{j+1}), top endpoint b_k inclusive.
	require.Equal(t, cfg.BandColor(0), cfg.At(0.001))
	require.Equal(t, cfg.BandColor(0), cfg.At(0.0099))
	require.Equal(t, cfg.BandColor(1), cfg.At(0.01))
	require.Equal(t, cfg.BandColor(2), cfg.At(0.05))
	require.Equal(t, cfg.BandColor(3), cfg.At(0.1))
	require.Equal(t, cfg.BandColor(3), cfg.At(1.0))
	// At clamps outside boundaries to endpoint bands; NaN maps to BadColor.
	require.Equal(t, cfg.BandColor(0), cfg.At(-5))
	require.Equal(t, cfg.BandColor(3), cfg.At(99))
	require.Equal(t, nrgbaToRGBAu32(cfg.BadColor), cfg.At(math.NaN()))

	src := []float32{0.0005, 0.001, 0.02, 0.08, 1.0, 2.0, float32(math.NaN())}
	dst := make([]uint32, len(src))
	stats := cfg.Map(src, dst)
	require.Equal(t, uint32(1), stats.Underflow)
	require.Equal(t, uint32(1), stats.Overflow)
	require.Equal(t, uint32(1), stats.BadSamples)
	require.Equal(t, nrgbaToRGBAu32(cfg.UnderflowColor), dst[0])
	require.Equal(t, cfg.BandColor(0), dst[1])
	require.Equal(t, cfg.BandColor(1), dst[2])
	require.Equal(t, cfg.BandColor(2), dst[3])
	require.Equal(t, cfg.BandColor(3), dst[4])
	require.Equal(t, nrgbaToRGBAu32(cfg.OverflowColor), dst[5])
	require.Equal(t, nrgbaToRGBAu32(cfg.BadColor), dst[6])

	allocs := testing.AllocsPerRun(50, func() {
		cfg.Map(src, dst)
	})
	require.Zero(t, allocs, "boundary Map must not allocate")

	// ScaleDbE with dB boundaries compares 10*log10(power) against dB thresholds.
	dbCfg := NewConfig(pal, -60, 0)
	dbCfg.Scale = ScaleDbE
	dbCfg.Boundaries = []float64{-60, -30, -10, 0}
	require.Equal(t, dbCfg.BandColor(0), dbCfg.At(1e-5)) // -50 dB
	require.Equal(t, dbCfg.BandColor(1), dbCfg.At(1e-2)) // -20 dB
	require.Equal(t, dbCfg.BandColor(2), dbCfg.At(0.5))  // -3 dB
	require.Equal(t, dbCfg.BandColor(0), dbCfg.At(0))    // non-positive clamps
	dbSrc := []float32{0, 1e-5, 1e-2, 0.5, 10}
	dbDst := make([]uint32, len(dbSrc))
	dbStats := dbCfg.Map(dbSrc, dbDst)
	require.Equal(t, uint32(1), dbStats.Underflow)
	require.Equal(t, uint32(1), dbStats.Overflow)
	require.Equal(t, dbCfg.BandColor(0), dbDst[1])
	require.Equal(t, dbCfg.BandColor(1), dbDst[2])
	require.Equal(t, dbCfg.BandColor(2), dbDst[3])

	// ScaleLogE and ScaleSqrtE with Boundaries clamp domain-invalid inputs in At
	// and classify them as Underflow in Map.
	logCfg := NewConfig(pal, 1, 100)
	logCfg.Scale = ScaleLogE
	logCfg.Boundaries = []float64{-10, -1, 1, 10}
	logCfg.UnderflowColor = color.NRGBA{R: 0x22, A: 0xff}
	require.Equal(t, logCfg.BandColor(0), logCfg.At(-2))
	require.Equal(t, logCfg.BandColor(0), logCfg.At(0))
	logDst := make([]uint32, 2)
	logStats := logCfg.Map([]float32{-2, 5}, logDst)
	require.Equal(t, uint32(1), logStats.Underflow)
	require.Equal(t, nrgbaToRGBAu32(logCfg.UnderflowColor), logDst[0])
	require.Equal(t, logCfg.BandColor(2), logDst[1])

	sqrtCfg := NewConfig(pal, 0, 100)
	sqrtCfg.Scale = ScaleSqrtE
	sqrtCfg.Boundaries = []float64{-10, -2, 0, 16}
	sqrtCfg.UnderflowColor = color.NRGBA{R: 0x33, A: 0xff}
	require.Equal(t, sqrtCfg.BandColor(0), sqrtCfg.At(-5))
	sqrtDst := make([]uint32, 2)
	sqrtStats := sqrtCfg.Map([]float32{-5, 4}, sqrtDst)
	require.Equal(t, uint32(1), sqrtStats.Underflow)
	require.Equal(t, nrgbaToRGBAu32(sqrtCfg.UnderflowColor), sqrtDst[0])
	require.Equal(t, sqrtCfg.BandColor(2), sqrtDst[1])

	// Malformed boundaries (descending, duplicate, NaN, len<2) fall back cleanly.
	for _, bad := range [][]float64{{1}, {5, 2}, {1, 1, 2}, {0, math.NaN(), 2}, {0, math.Inf(1)}} {
		bcfg := NewConfig(pal, 0, 10)
		bcfg.Boundaries = bad
		require.False(t, bcfg.HasValidBoundaries(), "bad=%v", bad)
		require.False(t, bcfg.IsDiscrete(), "bad=%v", bad)
		require.Equal(t, pal[0], bcfg.At(0))
	}
}
