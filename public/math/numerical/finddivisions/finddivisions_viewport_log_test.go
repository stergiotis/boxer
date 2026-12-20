package finddivisions

import (
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// logMonoMeasurer gives every character the same width.
type logMonoMeasurer float64

func (inst logMonoMeasurer) MeasureSingleLine(s string, _ float64, _ float64) float64 {
	return float64(inst) * float64(len([]rune(s)))
}

func logOpts(lengthPx, spacingPx float64) LogViewportOptions {
	return LogViewportOptions{ViewportOptions: ViewportOptions{
		AxisLengthPx: lengthPx, SpacingPx: spacingPx, Weights: ViewportDensityOnly,
		Measurer: logMonoMeasurer(7), FontSizePt: 11, Dpi: 72, LabelGapPx: 8,
	}}
}

func TestViewportLog10Steps(t *testing.T) {
	for _, c := range []struct {
		name     string
		min, max float64
		length   float64
		labels   []string
	}{
		{"decades", 0.5, 2000, 300, []string{"1", "10", "100", "1000"}},
		{"ends on decades", 1, 1000, 250, []string{"1", "10", "100", "1000"}},
		{"thousands", 1e-3, 1e12, 300, []string{"0.001", "1", "1000", "1M", "1G", "1T"}},
		{"2 and 5 with room", 1, 100, 900, []string{"1", "2", "5", "10", "20", "50", "100"}},
		{"one power of ten in view", 2, 90, 400, []string{"2", "5", "10", "20", "50"}},
		{"one power of ten, no room", 2, 90, 80, []string{"10"}},
		{"under a decade", 1.2, 9.5, 400, []string{"2", "4", "6", "8"}},
		{"far under a decade", 10000, 10400, 400, []string{"10.0k", "10.1k", "10.2k", "10.3k", "10.4k"}},
		{"all of float64", 1e-300, 1e300, 500, []string{"1e-300", "1e-200", "1e-100", "1", "1e100", "1e200", "1e300"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			layout := ViewportLog10(c.min, c.max, logOpts(c.length, 90), LogAxisLayout{})
			require.Equal(t, c.labels, layout.TickLabels)
			require.Len(t, layout.TickValues, len(c.labels))
		})
	}
}

// A slide at a constant span does not change the step of a view of a decade
// or more, as long as the labels have room whatever their width.
func TestViewportLog10SlideKeepsTheStep(t *testing.T) {
	for _, span := range []float64{1.01, 1.5, 2.3, 4.6, 9, 17, 40} {
		for _, length := range []float64{120, 300, 800} {
			opts := logOpts(length, 52)
			opts.LabelExtentPx = 14
			var step LogStep
			for i := range 500 {
				lo := -20 + float64(i)*0.037
				layout := ViewportLog10(math.Pow(10, lo), math.Pow(10, lo+span), opts, LogAxisLayout{})
				if i == 0 {
					step = layout.LogStep
				}
				require.Equal(t, step, layout.LogStep, "span %v on %v px at %v", span, length, lo)
				require.NotEmpty(t, layout.TickValues)
			}
		}
	}
}

// Labels clear each other wherever the view lies and however wide it is, and
// ticks ascend inside the view.
func TestViewportLog10LabelsClear(t *testing.T) {
	for _, length := range []float64{200, 350, 900} {
		for span := 0.02; span < 30; span *= 1.07 {
			for _, lo := range []float64{-9.3, -2.71, 0, 0.4, 3.33, 12.9} {
				opts := logOpts(length, 90)
				layout := ViewportLog10(math.Pow(10, lo), math.Pow(10, lo+span), opts, LogAxisLayout{})
				require.NotEmpty(t, layout.TickValues, "span %v at %v", span, lo)
				at := func(i int) float64 { return (math.Log10(layout.TickValues[i]) - lo) / span * length }
				w := func(i int) float64 { return opts.Measurer.MeasureSingleLine(layout.TickLabels[i], 0, 0) }
				for i := range layout.TickValues {
					require.InDelta(t, length/2, at(i), length/2+1e-3)
					if i > 0 {
						require.GreaterOrEqual(t, at(i)-at(i-1), (w(i)+w(i-1))/2+opts.LabelGapPx/2,
							"%v on %v px, span %v at %v", layout.TickLabels, length, span, lo)
					}
				}
			}
		}
	}
}

// At a span where the step changes, an axis that has a step keeps it.
func TestViewportLog10KeepsItsStep(t *testing.T) {
	opts := logOpts(300, 90)
	// 45 px a decade is the least; 6.8 decades leave 44.1.
	fresh := ViewportLog10(1, math.Pow(10, 6.8), opts, LogAxisLayout{})
	require.Equal(t, LogStep{Decades: 2}, fresh.LogStep)
	opts.Prev = LogStep{Decades: 1}
	require.Equal(t, opts.Prev, ViewportLog10(1, math.Pow(10, 6.8), opts, LogAxisLayout{}).LogStep)

	opts.Prev = LogStep{Decades: 1, Within: true}
	require.Zero(t, ViewportLog10(2, 2*math.Pow(10, 0.97), opts, LogAxisLayout{}).LogStep.Linear)
	opts.Prev = LogStep{Linear: 5}
	require.NotZero(t, ViewportLog10(2, 2*math.Pow(10, 1.03), opts, LogAxisLayout{}).LogStep.Linear)
}

func TestLogMinorTicks(t *testing.T) {
	minors := func(min, max, length float64) []float64 {
		return ViewportLog10(min, max, logOpts(length, 90), LogAxisLayout{}).MinorTicks(length, 14, 2, nil)
	}
	require.Equal(t, []float64{2, 3, 4, 5, 6, 7, 8, 9, 20, 30, 40, 50, 60, 70, 80, 90, 200, 300, 400, 500, 600, 700, 800, 900},
		minors(1, 1000, 250))
	require.Equal(t, []float64{3, 4, 6, 7, 8, 9, 30, 40}, minors(2, 45, 400), "2 and 5 are labelled")
	require.Equal(t, []float64{10, 1000, 1e5, 1e7, 1e9}, minors(1, 1e10, 300), "the decades left out")
	require.Equal(t, []float64{1.5, 2.5, 3.5, 4.5, 5.5, 6.5, 7.5, 8.5, 9.5}, minors(1.2, 9.5, 1000))
	require.Empty(t, ViewportLog10(0, 1, logOpts(300, 90), LogAxisLayout{}).MinorTicks(300, 14, 2, nil))
}

func TestViewportLog10Degenerate(t *testing.T) {
	for _, r := range [][2]float64{{0, 10}, {-5, 10}, {3, 3}, {math.NaN(), 1}, {1, math.Inf(1)}} {
		require.Empty(t, ViewportLog10(r[0], r[1], logOpts(300, 90), LogAxisLayout{}).TickValues)
	}
}

func TestViewportLog10Notators(t *testing.T) {
	opts := logOpts(400, 90)
	opts.Notator = UnitsSI("Hz")
	require.Equal(t, []string{"1 kHz", "10 kHz", "100 kHz", "1 MHz"}, ViewportLog10(900, 2e6, opts, LogAxisLayout{}).TickLabels)
	opts.Notator = NotatorFunc(func(v float64, decimals int) string { return strconv.FormatFloat(v, 'f', decimals, 64) + "%" })
	require.Equal(t, []string{"0.01%", "0.1%", "1%", "10%"}, ViewportLog10(0.005, 20, opts, LogAxisLayout{}).TickLabels)
}

// Every power of ten a float64 holds is written with a leading 1.
func TestPowersOfTenAreWrittenAsSuch(t *testing.T) {
	for k := -307; k <= 308; k++ {
		require.Equal(t, k, exponentOf(scale10(1, k)))
		if k < -4 || k > 15 {
			require.Equal(t, "1e"+strconv.Itoa(k), UnitsCount.Each(4).Text(scale10(1, k)))
		}
	}
}

func TestViewportLog10LooseAndWideLabels(t *testing.T) {
	// Loose must never widen a sub-decade log view down to 0.
	opts := logOpts(400, 90)
	opts.Loose = true
	layout := ViewportLog10(0.5, 4.5, opts, LogAxisLayout{})
	require.Greater(t, layout.ViewMin, 0.0)
	for _, v := range layout.TickValues {
		require.Greater(t, v, 0.0)
	}
	require.NotPanics(t, func() { _ = layout.MinorTicks(400, 14, 2, nil) })

	// Wide labels exceeding spacing must not trigger Within:true with overlap.
	wideOpts := logOpts(350, 40)
	wideOpts.Measurer = logMonoMeasurer(20) // 4-char labels = 80 px > spacing 40
	wide := ViewportLog10(1, 100, wideOpts, LogAxisLayout{})
	require.False(t, wide.LogStep.Within)

	// MinorTicks for Decades=200 must pick round strides (never 4, 8, 40).
	huge := ViewportLog10(1e-200, 1e200, logOpts(150, 90), LogAxisLayout{})
	require.Equal(t, 200, huge.LogStep.Decades)
	minors := huge.MinorTicks(150, 6, 2, nil)
	require.NotEmpty(t, minors)
	stride := int(math.Round(math.Log10(minors[1]) - math.Log10(minors[0])))
	require.Contains(t, []int{1, 2, 5, 10, 20, 50, 100}, stride)
}

func BenchmarkViewportLog10(b *testing.B) {
	opts := logOpts(400, 90)
	var layout LogAxisLayout
	b.ReportAllocs()
	for range b.N {
		layout = ViewportLog10(0.5, 2e4, opts, layout)
	}
}
