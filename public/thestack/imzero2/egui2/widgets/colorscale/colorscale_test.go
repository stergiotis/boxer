package colorscale

import (
	"math"
	"os"
	"os/exec"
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
