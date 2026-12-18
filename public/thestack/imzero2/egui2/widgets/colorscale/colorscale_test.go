package colorscale

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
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
	for _, cm := range []*colormap.Config{lin, logCm, db} {
		for _, frac := range []float64{0, 0.25, 0.5, 0.75, 1} {
			if got := cm.Normalize(sampleAtNormalized(cm, frac)); math.Abs(got-frac) > 1e-9 {
				t.Errorf("scale %d: Normalize(sampleAtNormalized(%v)) = %v", cm.Scale, frac, got)
			}
		}
	}
	if got := sampleAtNormalized(logCm, 0.5); math.Abs(got-1000) > 1e-6 {
		t.Errorf("log midpoint: got %v want 1000", got)
	}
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
