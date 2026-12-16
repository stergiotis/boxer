package finddivisions

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNotateTicks(t *testing.T) {
	for _, c := range []struct {
		ticks   []float64
		notator NotatorI
		labels  []string
	}{
		{[]float64{0, 200, 400}, UnitsCount, []string{"0", "200", "400"}},
		{[]float64{100, 300, 500}, UnitsCount, []string{"100", "300", "500"}},
		{[]float64{0.8, 2.4, 4}, UnitsCount, []string{"0.8", "2.4", "4.0"}},
		{[]float64{0, 5e5, 1e6}, UnitsCount, []string{"0", "0.5M", "1.0M"}},
		{[]float64{-1e-17, 0.1, 0.2}, UnitsCount, []string{"0", "0.1", "0.2"}},
		{[]float64{0, 2e-4}, UnitsSeconds, []string{"0 µs", "200 µs"}},
		{[]float64{0, 2000}, UnitsSeconds, []string{"0 s", "2000 s"}},
		{nil, UnitsCount, []string{}},
	} {
		_, labels := NotateTicks(c.ticks, c.notator)
		require.Equal(t, c.labels, labels)
	}
}

// A fitted search weighed by the notation scorer takes fewer labels on a
// short axis than they would crowd, and labels them as it scored them.
func TestNotationScorerThinsCrowdedLabels(t *testing.T) {
	search := func(length float64) AxisLayout {
		return Talbot(0, 1e6, 11, TalbotOptions{Weights: DefaultWeights, Qs: DefaultQ, FastMode: true}, NotationScorer{
			Notator: UnitsCount, AxisLengthPx: length, Measurer: logMonoMeasurer(7), FontSizePt: 10, Dpi: 72,
		})
	}
	long, short := search(900), search(150)
	require.Equal(t, "1.0M", long.TickLabels[len(long.TickLabels)-1])
	require.Len(t, long.TickLabels, len(long.TickValues))
	require.Less(t, len(short.TickValues), len(long.TickValues))
	require.GreaterOrEqual(t, len(short.TickValues), 2)
	pitch := 150 * short.Step / 1e6
	for _, l := range short.TickLabels {
		require.Less(t, 7*float64(len(l)), pitch)
	}
}

func TestViewportLoose(t *testing.T) {
	for _, c := range []struct {
		min, max, viewMax float64
		labels            []string
	}{
		{0, 1, 1, []string{"0", "0.2", "0.4", "0.6", "0.8", "1.0"}},
		{0, 87, 100, []string{"0", "20", "40", "60", "80", "100"}},
		{0, 9700, 10000, []string{"0", "2k", "4k", "6k", "8k", "10k"}},
	} {
		layout := Viewport(c.min, c.max, ViewportOptions{AxisLengthPx: 5, SpacingPx: 1, Weights: ViewportDensityOnly, Loose: true}, AxisLayout{})
		require.Equal(t, c.labels, layout.TickLabels)
		require.Equal(t, c.viewMax, layout.ViewMax)
		require.Equal(t, c.max, layout.DataMax)
		require.Equal(t, layout.ViewMin, layout.TickValues[0])
		require.Equal(t, layout.ViewMax, layout.TickValues[len(layout.TickValues)-1])
	}
}
