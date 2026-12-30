package colorscale

import (
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// axisRangeResolvable is the guard that keeps a degenerate value range out of
// the Talbot tick search (which would otherwise probe sub-ULP steps whose loops
// cannot advance — the World-map hang, where the map shaded by a uint64 id
// column near 2^63 with every row ~equal). computeAxis falls back to
// endpointsAxis for the rejected cases.
func TestAxisRangeResolvable(t *testing.T) {
	ok := [][2]float64{
		{0, 100}, {-5, 5}, {1e6, 1e6 + 1}, {0, 1e-6}, {1.5, 3.5},
	}
	for _, c := range ok {
		if !axisRangeResolvable(c[0], c[1]) {
			t.Errorf("axisRangeResolvable(%g,%g) = false, want true", c[0], c[1])
		}
	}
	bad := [][2]float64{
		{5, 5},                   // zero span
		{5, 4},                   // reversed
		{1.8e19, 1.8e19 + 20000}, // near-zero-width span at 2^63 (the hang)
		{math.Inf(1), 0},         // non-finite
		{0, math.NaN()},          // NaN
	}
	for _, c := range bad {
		if axisRangeResolvable(c[0], c[1]) {
			t.Errorf("axisRangeResolvable(%g,%g) = true, want false", c[0], c[1])
		}
	}
}

// The gradient samples in palette space: the value painted at fraction t
// normalizes back to t on every scale, so a log bar's colour at the '1K'
// tick is the colour of 1000, not of 5e5.
func TestSampleAtNormalized(t *testing.T) {
	palette := []uint32{0x000000ff, 0xffffffff}
	lin := colormap.NewConfig(palette, 0, 10)
	logCm := colormap.NewConfig(palette, 1, 1e6)
	logCm.Scale = colormap.ScaleLogE
	db := colormap.NewConfig(palette, -80, 0)
	db.Scale = colormap.ScaleDbE
	sq := colormap.NewConfig(palette, 0, 100)
	sq.Scale = colormap.ScaleSqrtE
	sym := colormap.NewConfig(palette, -1000, 1000)
	sym.Scale = colormap.ScaleSymLogE
	sym.LinThresh = 1.0
	for _, cm := range []*colormap.Config{lin, logCm, db, sq, sym} {
		for _, frac := range []float64{0, 0.25, 0.5, 0.75, 1} {
			if got := cm.Normalize(sampleAtNormalized(cm, frac)); math.Abs(got-frac) > 1e-9 {
				t.Errorf("scale %d: Normalize(sampleAtNormalized(%v)) = %v", cm.Scale, frac, got)
			}
		}
	}
	if got := sampleAtNormalized(logCm, 0.5); math.Abs(got-1000) > 1e-6 {
		t.Errorf("log midpoint: got %v want 1000", got)
	}
	if got := sampleAtNormalized(sq, 0.5); math.Abs(got-25) > 1e-9 {
		t.Errorf("sqrt midpoint: got %v want 25", got)
	}
	if got := sampleAtNormalized(sym, 0.5); math.Abs(got) > 1e-9 {
		t.Errorf("symlog midpoint: got %v want 0", got)
	}
}

func TestSqrtAndSymLogTicks(t *testing.T) {
	pal := colormap.FromSequential(styletokens.SequentialBatlow)
	sq := colormap.NewConfig(pal, 0, 100)
	sq.Scale = colormap.ScaleSqrtE
	cs := New(c.NewWidgetIdStack(), "sq", sq, Options{Width: 400, Height: 42})
	ax := cs.ensureAxis(0, 100, 400)
	require.GreaterOrEqual(t, len(ax.TickValues), 3)
	require.Equal(t, len(ax.TickValues), len(ax.TickLabels))
	for _, v := range ax.TickValues {
		require.GreaterOrEqual(t, v, 0.0)
		require.LessOrEqual(t, v, 100.0)
	}

	// Switch the same ColorScale's Config to SymLog and verify cache invalidation.
	sq.Scale = colormap.ScaleSymLogE
	sq.DataMin, sq.DataMax, sq.LinThresh = -1e4, 1e4, 1.0
	axSym := cs.ensureAxis(-1e4, 1e4, 400)
	require.Contains(t, axSym.TickValues, 0.0)
	require.GreaterOrEqual(t, len(axSym.TickValues), 5)
	require.Equal(t, len(axSym.TickValues), len(axSym.TickLabels))
}

// Every tick lies inside the range, whichever search placed it, and the
// labels of a linear scale are in one unit.
func TestTicksLieInsideTheRange(t *testing.T) {
	palette := []uint32{0x000000ff, 0xffffffff}
	logScale := func(lo, hi float64) *colormap.Config {
		cm := colormap.NewConfig(palette, lo, hi)
		cm.Scale = colormap.ScaleLogE
		return cm
	}
	for _, tc := range []struct {
		cm     *colormap.Config
		ticker TickerE
		want   []string
	}{
		{colormap.NewConfig(palette, 1, 1000), TickerTalbot, []string{"200", "400", "600", "800", "1000"}},
		{colormap.NewConfig(palette, 1, 1000), TickerHeckbert, []string{"200", "400", "600", "800", "1000"}},
		{colormap.NewConfig(palette, 1, 1000), TickerNelder, []string{"200", "400", "600", "800", "1000"}},
		{colormap.NewConfig(palette, -110, -20), TickerHeckbert, []string{"-100", "-80", "-60", "-40", "-20"}},
		{colormap.NewConfig(palette, 0, 2e6), TickerHeckbert, []string{"0", "0.5M", "1.0M", "1.5M", "2.0M"}},
		{logScale(1, 1e6), TickerTalbot, []string{"1", "10", "100", "1000", "10k", "100k", "1M"}},
		{logScale(1, 1000), TickerTalbot, []string{"1", "3.16", "10", "31.6", "100", "316", "1000"}},
		{colormap.NewConfig(palette, 1.8e19, 1.8e19+20000), TickerTalbot, []string{"1.8e19", "1.8e19"}},
	} {
		inst := New(c.NewWidgetIdStack(), "t", tc.cm, Options{Width: 700, Height: 42, Ticker: tc.ticker})
		lo, hi := tc.cm.Range()
		axis := inst.ensureAxis(lo, hi, 700)
		require.Equal(t, tc.want, axis.TickLabels)
	}
}

// A formatter of the caller's writes the labels and is what is measured.
func TestLabelFormatIsMeasured(t *testing.T) {
	cm := colormap.NewConfig([]uint32{0x000000ff, 0xffffffff}, 0, 100)
	count := func(format func(float64) string) int {
		axis := New(c.NewWidgetIdStack(), "t", cm, Options{Width: 260, Height: 42, Ticker: TickerTalbot, LabelFormat: format}).ensureAxis(0, 100, 260)
		require.Len(t, axis.TickLabels, len(axis.TickValues))
		return len(axis.TickValues)
	}
	long := func(v float64) string { return strings.Repeat("x", 12) }
	require.Less(t, count(long), count(nil))
}

// The tick numbers of a horizontal scale stay inside it, at the heights the
// callers in this repository give it (34 is the lowest), and the gradient
// keeps its 55 % where there is room for it.
func TestHorizontalRowsHoldTheLabels(t *testing.T) {
	labelH := textmetrics.FontOf(textmetrics.Proportional(DefaultFontSize)).RowHeight(1)
	for _, h := range []float32{30, 34, DefaultSize[1], 44, 56, 80} {
		inst := &ColorScale{height: h, fontSize: DefaultFontSize}
		gradientH, tickY1, labelY := inst.horizontalRows()
		require.LessOrEqual(t, labelY+labelH, h, "height %v", h)
		require.Less(t, gradientH, tickY1)
		require.Less(t, tickY1, labelY)
		require.Greater(t, gradientH, minGradientH, "height %v", h)
		require.LessOrEqual(t, gradientH, h*0.55)
	}
	gradientH, _, _ := (&ColorScale{height: 80, fontSize: DefaultFontSize}).horizontalRows()
	require.InDelta(t, 44, gradientH, 0.01)
}

// A scale given too little height is drawn as high as its numbers need.
func TestALowHorizontalScaleKeepsItsNumbers(t *testing.T) {
	cm := colormap.NewConfig([]uint32{0x000000ff, 0xffffffff}, 0, 100)
	labelH := textmetrics.FontOf(textmetrics.Proportional(DefaultFontSize)).RowHeight(1)
	low := New(c.NewWidgetIdStack(), "low", cm, Options{Width: 200, Height: 14})
	gradientH, _, labelY := low.horizontalRows()
	require.LessOrEqual(t, labelY+labelH, low.height+0.01)
	require.InDelta(t, minGradientH, gradientH, 0.01)
	high := New(c.NewWidgetIdStack(), "high", cm, Options{Width: 200, Height: 42})
	require.InDelta(t, 42, high.height, 0.01)
	upright := New(c.NewWidgetIdStack(), "up", cm, Options{Width: 64, Height: 14, Orientation: OrientationVertical})
	require.InDelta(t, 14, upright.height, 0.01)
}

// The defaults belong to the theme that is running: its text on its surface.
func TestDefaultColoursReadOnTheDefaultGround(t *testing.T) {
	require.GreaterOrEqual(t, implot.ContrastRatio(DefaultLabelColor, DefaultBg), 4.5)
	require.GreaterOrEqual(t, implot.ContrastRatio(DefaultTickColor, DefaultBg), 3.0)
	if styletokens.ActiveTheme() == styletokens.ThemeFresh {
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDefaultColoursReadOnTheDefaultGround$", "-test.v")
	cmd.Env = append(os.Environ(), "IMZERO2_THEME=fresh")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "--- PASS")
}

func TestDiscreteColorScaleBinsBoundariesAndHover(t *testing.T) {
	pal := colormap.FromSequential(styletokens.SequentialBatlow)
	cm := colormap.NewConfig(pal, 0, 100)
	cm.Bins = 5

	cs := New(c.NewWidgetIdStack(), "disc", cm, Options{Width: 400, Height: 42})
	lo, hi := cm.Range()
	ax := cs.ensureAxis(lo, hi, 400)
	require.Equal(t, []float64{0, 20, 40, 60, 80, 100}, ax.TickValues)
	require.Len(t, ax.TickLabels, 6)
	require.Len(t, cs.cachedTickFracs, 6)
	require.InDelta(t, 0.0, cs.cachedTickFracs[0], 1e-9)
	require.InDelta(t, 0.4, cs.cachedTickFracs[2], 1e-9)
	require.InDelta(t, 1.0, cs.cachedTickFracs[5], 1e-9)

	// Narrow bar with many bins culls interior ticks while keeping endpoints.
	cm.Bins = 25
	axNarrow := cs.ensureAxis(lo, hi, 120)
	require.GreaterOrEqual(t, len(axNarrow.TickValues), 2)
	require.Less(t, len(axNarrow.TickValues), 26)
	require.Equal(t, 0.0, axNarrow.TickValues[0])
	require.Equal(t, 100.0, axNarrow.TickValues[len(axNarrow.TickValues)-1])

	// Custom non-uniform boundaries: proportional vs UniformBands.
	cm.Bins = 0
	cm.Boundaries = []float64{0.001, 0.01, 0.05, 0.1, 0.5, 1.0}
	lo, hi = cm.Range()
	require.Equal(t, 0.001, lo)
	require.Equal(t, 1.0, hi)

	// Proportional linear positions cluster near 0, so interior ticks cull cleanly.
	axProp := cs.ensureAxis(lo, hi, 400)
	require.GreaterOrEqual(t, len(axProp.TickValues), 3)
	require.Equal(t, 0.001, axProp.TickValues[0])
	require.Equal(t, 1.0, axProp.TickValues[len(axProp.TickValues)-1])

	// UniformBands spaces every band equally at 1/5 width, keeping all 6 labels readable.
	cs.Opts.UniformBands = true
	axUnif := cs.ensureAxis(lo, hi, 400)
	require.Equal(t, cm.Boundaries, axUnif.TickValues)
	require.Equal(t, []string{"0.001", "0.01", "0.05", "0.1", "0.5", "1"}, axUnif.TickLabels)
	for i := range 6 {
		require.InDelta(t, float64(i)/5.0, cs.cachedTickFracs[i], 1e-9)
	}

	// Hover mapping under UniformBands is piecewise linear per band.
	require.InDelta(t, 0.001, hoverValueAt(cm, 0.0, true), 1e-12)
	require.InDelta(t, 0.01, hoverValueAt(cm, 0.2, true), 1e-12)
	require.InDelta(t, 0.03, hoverValueAt(cm, 0.3, true), 1e-12) // midpoint of [0.01, 0.05]
	require.InDelta(t, 1.0, hoverValueAt(cm, 1.0, true), 1e-12)

	// Vertical orientation keeps endpoints (top=max, bottom=min) without overlap.
	csV := New(c.NewWidgetIdStack(), "disc-v", cm, Options{
		Orientation:  OrientationVertical,
		Width:        72,
		Height:       240,
		UniformBands: true,
	})
	axV := csV.ensureAxis(lo, hi, 240)
	require.Len(t, axV.TickValues, 6)
	require.Equal(t, 1.0, axV.TickValues[0]) // top edge first in screen order
	require.Equal(t, 0.001, axV.TickValues[len(axV.TickValues)-1])

	// Repeating-decimal bin counts (100/6, 100/7) stay compact without 8-digit overflow.
	cm6 := colormap.NewConfig(pal, 0, 100)
	cm6.Bins = 6
	cs6 := New(c.NewWidgetIdStack(), "disc-6", cm6, Options{Width: 430, Height: 38})
	ax6 := cs6.ensureAxis(0, 100, 430)
	require.Equal(t, []string{"0", "16.7", "33.3", "50", "66.7", "83.3", "100"}, ax6.TickLabels)

	cm7 := colormap.NewConfig(pal, 0, 100)
	cm7.Bins = 7
	cs7 := New(c.NewWidgetIdStack(), "disc-7", cm7, Options{Width: 430, Height: 38})
	ax7 := cs7.ensureAxis(0, 100, 430)
	require.Equal(t, []string{"0", "14.3", "28.6", "42.9", "57.1", "71.4", "85.7", "100"}, ax7.TickLabels)

	// Narrow offset range with repeating step keeps adjacent labels distinct.
	cmOff := colormap.NewConfig(pal, 1000, 1001)
	cmOff.Bins = 3
	csOff := New(c.NewWidgetIdStack(), "disc-off", cmOff, Options{Width: 430, Height: 38})
	axOff := csOff.ensureAxis(1000, 1001, 430)
	require.Len(t, axOff.TickLabels, 4)
	for i := 1; i < len(axOff.TickLabels); i++ {
		require.NotEqual(t, axOff.TickLabels[i-1], axOff.TickLabels[i])
	}

	// Switching back to continuous invalidates cachedTickFracs.
	cm.Boundaries = nil
	cm.DataMin, cm.DataMax = 0, 100
	cs.Opts.UniformBands = false
	_ = cs.ensureAxis(0, 100, 400)
	require.Nil(t, cs.cachedTickFracs)
}

func TestColorScaleDbTickFractionAndDiscreteEdgeCases(t *testing.T) {
	pal := colormap.FromSequential(styletokens.SequentialBatlow)

	// Continuous ScaleDbE ticks [-80..0] must span [0, 1] linearly in dB, not collapse to 0.
	dbCM := colormap.NewConfig(pal, -80, 0)
	dbCM.Scale = colormap.ScaleDbE
	dbCS := New(c.NewWidgetIdStack(), "db-cont", dbCM, Options{Width: 400, Height: 42})
	dbAx := dbCS.ensureAxis(-80, 0, 400)
	require.GreaterOrEqual(t, len(dbAx.TickValues), 3)
	require.InDelta(t, 0.0, dbCS.tickFraction(0, -80), 1e-9)
	require.InDelta(t, 0.5, dbCS.tickFraction(0, -40), 1e-9)
	require.InDelta(t, 1.0, dbCS.tickFraction(0, 0), 1e-9)

	// Non-positive ScaleLogE boundaries and negative ScaleSqrtE boundaries fall back linearly
	// in bandFraction without collapsing interior bands to 0.
	logZero := colormap.NewConfig(pal, 1, 100)
	logZero.Scale = colormap.ScaleLogE
	logZero.Boundaries = []float64{0, 10, 50, 100}
	require.InDelta(t, 0.1, bandFraction(logZero, 1, 3, false), 1e-9)
	require.InDelta(t, 0.5, bandFraction(logZero, 2, 3, false), 1e-9)

	sqrtNeg := colormap.NewConfig(pal, 0, 10)
	sqrtNeg.Scale = colormap.ScaleSqrtE
	sqrtNeg.Boundaries = []float64{-10, 0, 10}
	require.InDelta(t, 0.5, bandFraction(sqrtNeg, 1, 2, false), 1e-9)

	// Overflowing ScaleDbE boundary span falls back to uniform fraction (never NaN).
	dbHuge := colormap.NewConfig(pal, -1, 1)
	dbHuge.Scale = colormap.ScaleDbE
	dbHuge.Boundaries = []float64{-1e308, 0, 1e308}
	fracHuge := bandFraction(dbHuge, 1, 2, false)
	require.False(t, math.IsNaN(fracHuge))
	require.InDelta(t, 0.5, fracHuge, 1e-9)

	// UniformBands hoverValueAt interpolates per-scale on Log, Sqrt, and SymLog.
	logPos := colormap.NewConfig(pal, 1, 1000)
	logPos.Scale = colormap.ScaleLogE
	logPos.Boundaries = []float64{1, 10, 100}
	require.InDelta(t, math.Sqrt(10), hoverValueAt(logPos, 0.25, true), 1e-9)

	sqrtPos := colormap.NewConfig(pal, 0, 100)
	sqrtPos.Scale = colormap.ScaleSqrtE
	sqrtPos.Boundaries = []float64{0, 16, 100}
	require.InDelta(t, 4.0, hoverValueAt(sqrtPos, 0.25, true), 1e-9) // sqrt midpoint of [0, 4] is 2 => 2^2 = 4

	symCM := colormap.NewConfig(pal, -100, 100)
	symCM.Scale = colormap.ScaleSymLogE
	symCM.LinThresh = 1
	symCM.Boundaries = []float64{-100, 0, 100}
	vSym := hoverValueAt(symCM, 0.75, true)
	require.Greater(t, vSym, 0.0)
	require.Less(t, vSym, 100.0)

	// In-place Boundaries mutation invalidates ensureAxis cache.
	mutCM := colormap.NewConfig(pal, 0, 10)
	mutCM.Boundaries = []float64{0, 2, 10}
	mutCS := New(c.NewWidgetIdStack(), "mut-b", mutCM, Options{Width: 400, Height: 42})
	ax1 := mutCS.ensureAxis(0, 10, 400)
	require.Equal(t, []float64{0, 2, 10}, ax1.TickValues)
	mutCM.Boundaries[1] = 5
	ax2 := mutCS.ensureAxis(0, 10, 400)
	require.Equal(t, []float64{0, 5, 10}, ax2.TickValues)

	// Single-band Boundaries (len == 2) and custom LabelFormat work cleanly.
	oneBand := colormap.NewConfig(pal, 0, 10)
	oneBand.Boundaries = []float64{2, 8}
	oneCS := New(c.NewWidgetIdStack(), "one-b", oneBand, Options{
		Width:       300,
		Height:      42,
		LabelFormat: func(v float64) string { return "v=" + strconv.FormatFloat(v, 'f', 0, 64) },
	})
	axOne := oneCS.ensureAxis(2, 8, 300)
	require.Equal(t, []float64{2, 8}, axOne.TickValues)
	require.Equal(t, []string{"v=2", "v=8"}, axOne.TickLabels)

	// Degenerate zero-span range with Bins >= 2 falls back safely to endpoints.
	degCM := &colormap.Config{Palette: pal, DataMin: 5, DataMax: 5, Bins: 6}
	degCS := New(c.NewWidgetIdStack(), "deg-bins", degCM, Options{Width: 300, Height: 42})
	axDeg := degCS.ensureAxis(5, 5, 300)
	require.Equal(t, []float64{5, 5}, axDeg.TickValues)
	require.Len(t, axDeg.TickLabels, 2)

	// Closely-spaced wide boundaries never collapse adjacent tick labels to duplicates.
	closeCM := colormap.NewConfig(pal, 1000, 1010)
	closeCM.Boundaries = []float64{1000, 1000.1, 1000.2, 1010}
	closeCS := New(c.NewWidgetIdStack(), "close-b", closeCM, Options{Width: 400, Height: 42, UniformBands: true})
	axClose := closeCS.ensureAxis(1000, 1010, 400)
	require.Len(t, axClose.TickLabels, 4)
	for i := 1; i < len(axClose.TickLabels); i++ {
		require.NotEqual(t, axClose.TickLabels[i-1], axClose.TickLabels[i])
	}
}
