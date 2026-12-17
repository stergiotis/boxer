package finddivisions

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// monoMeasurer is a fixed-pitch face: 0.6 em a character.
type monoMeasurer struct{}

func (monoMeasurer) MeasureSingleLine(s string, fontSizePt float64, dpi float64) float64 {
	n := 0
	for range s {
		n++
	}
	return float64(n) * 0.6 * fontSizePt * dpi / 72
}

func measuredOpts(lengthPx, spacingPx float64) ViewportOptions {
	return ViewportOptions{
		AxisLengthPx: lengthPx,
		SpacingPx:    spacingPx,
		Measurer:     monoMeasurer{},
		FontSizePt:   11,
		Dpi:          72,
		LabelGapPx:   8,
	}
}

// TestViewportStepHoldsUnderASlide is the property the search exists for: a
// view that slides at a constant span keeps its step, except where the widest
// label of the step taken or of the step given up changes — and with it the
// room that step's labels need. The step given up matters as much: a minus
// sign that leaves the view can make room for a finer step while the labels of
// the coarser one stay as they were.
func TestViewportStepHoldsUnderASlide(t *testing.T) {
	for _, span := range []float64{57, 1, 3.7, 44000, 0.013, 12, 2.5e7, 9.9e-6} {
		for _, length := range []float64{120, 335, 640, 1500} {
			for _, weights := range []Weights{ViewportWeights, ViewportDensityOnly} {
				opts := measuredOpts(length, 80)
				opts.Weights = weights
				var layout AxisLayout
				prevStep, prevLo := 0.0, 0.0
				const n = 2000
				for i := range n {
					lo := -span + float64(i)*span*3/n
					layout = Viewport(lo, lo+span, opts, layout)
					require.Greater(t, layout.Step, 0.0)
					require.NotEmpty(t, layout.TickValues)
					if i > 0 && layout.Step != prevStep {
						changed := labelShape(prevLo, span, prevStep) != labelShape(lo, span, prevStep) ||
							labelShape(prevLo, span, layout.Step) != labelShape(lo, span, layout.Step)
						require.Truef(t, changed,
							"span %g length %g at %g: the step went from %g to %g while the widest label of each kept its shape",
							span, length, lo, prevStep, layout.Step)
					}
					prevStep, prevLo = layout.Step, lo
				}
			}
		}
	}
}

// shape is all the search may read of where a view lies, for one step: how
// its labels are written, and how many characters the widest one has.
type shape struct {
	kind   NotationKindE
	exp    int
	suffix string
	widest int
}

// labelShape is the shape of a step's labels on the view of the given span
// from lo. It is worked out from the step alone, not taken from the search.
func labelShape(lo, span, step float64) shape {
	grain, _ := Grain(step)
	a, b := math.Ceil(lo/step-1e-9)*step, math.Floor((lo+span)/step+1e-9)*step
	n, _ := UnitsCount.Notation(grain, math.Max(math.Abs(a), math.Abs(b)))
	return shape{n.Kind, n.Exp, n.Suffix, max(len(n.Text(a)), len(n.Text(b)))}
}

// TestViewportDensityOnlyIsTheNearestRoundStep: with density as the only
// term, the step is the number 1, 2 or 5 × 10^k nearest, as a ratio, to the
// span over the intervals the axis has room for.
func TestViewportDensityOnlyIsTheNearestRoundStep(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 600, SpacingPx: 100, Weights: ViewportDensityOnly}
	for _, tc := range []struct {
		span float64
		want float64
	}{
		{6, 1}, {8, 1}, {9, 2}, {12, 2}, {18, 2}, {20, 5}, {30, 5}, {42, 5}, {43, 10}, {60, 10},
		{0.06, 0.01}, {0.12, 0.02}, {6e6, 1e6}, {3e-7, 5e-8},
	} {
		layout := Viewport(100, 100+tc.span, opts, AxisLayout{})
		require.InEpsilonf(t, tc.want, layout.Step, 1e-12, "span %g", tc.span)
	}
}

func TestViewportTicksAreTheMultiplesInsideTheView(t *testing.T) {
	layout := Viewport(-0.35, 0.95, ViewportOptions{AxisLengthPx: 500, SpacingPx: 80}, AxisLayout{})
	require.Equal(t, 0.2, layout.Step)
	require.Equal(t, []float64{-0.2, 0, 0.2, 0.4, 0.6, 0.8}, layout.TickValues)
	require.Equal(t, []string{"-0.2", "0", "0.2", "0.4", "0.6", "0.8"}, layout.TickLabels)
	require.Equal(t, 2.0, layout.Lead)

	// A bound that is itself a multiple of the step is a tick.
	layout = Viewport(0, 1, ViewportOptions{AxisLengthPx: 500, SpacingPx: 100}, layout)
	require.Equal(t, []string{"0", "0.2", "0.4", "0.6", "0.8", "1.0"}, layout.TickLabels)

	layout = Viewport(0, 43000, ViewportOptions{AxisLengthPx: 400, SpacingPx: 90}, layout)
	require.Equal(t, []string{"0", "10k", "20k", "30k", "40k"}, layout.TickLabels)
	require.Equal(t, "12.3k", layout.Notation.TextMore(12345, 1))

	// An inverted view is the same axis.
	layout = Viewport(1, 0, ViewportOptions{AxisLengthPx: 500, SpacingPx: 100}, layout)
	require.Len(t, layout.TickValues, 6)
}

func TestViewportDegenerateViews(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 400}
	for _, v := range [][2]float64{{1, 1}, {math.NaN(), 1}, {0, math.Inf(1)}, {math.Inf(-1), math.Inf(1)}} {
		layout := Viewport(v[0], v[1], opts, AxisLayout{})
		require.Empty(t, layout.TickValues)
	}
	require.Empty(t, Viewport(0, 1, ViewportOptions{}, AxisLayout{}).TickValues)
	// Views a float64 cannot number the ticks of have none: here the values
	// between the ends are 1024 apart and the step would be about that.
	for _, v := range [][2]float64{{9.2e18, 9.2e18 + 4096}, {-9.2e18 - 4096, -9.2e18}, {1e300, math.Nextafter(1e300, math.Inf(1))}, {5e-324, 1e-323}} {
		layout := Viewport(v[0], v[1], opts, AxisLayout{})
		require.Emptyf(t, layout.TickValues, "%g to %g", v[0], v[1])
		require.Empty(t, layout.TickLabels)
		require.Zero(t, layout.Step)
	}
}

// TestViewportTicksAreDistinct: at any magnitude, and down to the narrowest
// views a float64 has, the ticks rise, lie in the view and are few.
func TestViewportTicksAreDistinct(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 400}
	withTicks := 0
	for e := -280; e <= 280; e += 4 {
		at := math.Pow(10, float64(e)) * 1.7
		for narrow := 0; narrow <= 17; narrow++ {
			for _, lo := range []float64{at, -at} {
				hi := lo + at*math.Pow10(-narrow)
				layout := Viewport(lo, hi, opts, AxisLayout{})
				require.LessOrEqual(t, len(layout.TickValues), 20)
				require.Len(t, layout.TickLabels, len(layout.TickValues))
				// A tick is the float64 nearest to a multiple of the step, so
				// on a view a few values wide it may round past the end by one.
				margin := layout.Step*1e-6 + math.Nextafter(1.2*at, math.Inf(1)) - 1.2*at
				for i, v := range layout.TickValues {
					require.GreaterOrEqual(t, v, lo-margin)
					require.LessOrEqual(t, v, hi+margin)
					if i > 0 {
						require.Greaterf(t, v, layout.TickValues[i-1], "%g to %g", lo, hi)
					}
				}
				if len(layout.TickValues) > 0 {
					withTicks++
				}
			}
		}
	}
	require.Greater(t, withTicks, 1000)
}

func TestViewportBoundsItsTicks(t *testing.T) {
	layout := Viewport(0, 1e6, ViewportOptions{AxisLengthPx: 1e6, SpacingPx: 1}, AxisLayout{})
	require.Len(t, layout.TickValues, viewportTicksMost)
}

// TestViewportAxisKeepsTwoLabels: a step that leaves the view fewer than two
// intervals is passed over, so two ticks are in view wherever it lies.
func TestViewportAxisKeepsTwoLabels(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 60, SpacingPx: 90}
	for i := range 500 {
		lo := float64(i) * 0.37
		layout := Viewport(lo, lo+57, opts, AxisLayout{})
		require.GreaterOrEqualf(t, len(layout.TickValues), 2, "view from %g", lo)
	}
}

// TestViewportAlwaysHasATick: an axis too short for two of its labels keeps
// one wherever the view lies, and does not take a step longer than the view.
func TestViewportAlwaysHasATick(t *testing.T) {
	for _, span := range []float64{9.9e-6, 0.013, 57, 44000} {
		for _, length := range []float64{10, 60, 120} {
			opts := measuredOpts(length, 80)
			for i := range 3000 {
				lo := -span + float64(i)*span/1000
				layout := Viewport(lo, lo+span, opts, AxisLayout{})
				require.NotEmptyf(t, layout.TickValues, "span %g length %g from %g: step %g", span, length, lo, layout.Step)
			}
		}
	}
}

// TestViewportLabelsThatDoNotFitTakeACoarserStep: the same view and length
// takes a coarser step where its labels are wide.
func TestViewportLabelsThatDoNotFitTakeACoarserStep(t *testing.T) {
	opts := measuredOpts(300, 40)
	narrow := Viewport(0, 8, opts, AxisLayout{})
	wide := Viewport(1234500, 1234508, opts, AxisLayout{})
	require.Equal(t, 1.0, narrow.Step)
	require.Greater(t, wide.Step, narrow.Step)
	pitch := 300 * wide.Step / 8
	for _, l := range wide.TickLabels {
		require.LessOrEqual(t, monoMeasurer{}.MeasureSingleLine(l, 11, 72)+8, pitch)
	}
	// A y axis: labels lie across it and take a line each, whatever their text.
	opts.LabelExtentPx = 14
	require.Equal(t, 1.0, Viewport(1234500, 1234508, opts, AxisLayout{}).Step)
}

// TestViewportTwoLabelsALittleTooClose: where the gap asked for is missed by
// a little, two labels are kept rather than one; where they would touch, one.
func TestViewportTwoLabelsALittleTooClose(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 100, SpacingPx: 50, Measurer: monoMeasurer{}, FontSizePt: 10, Dpi: 72, LabelGapPx: 10}
	// A step of 10 stands 28.6 px apart, one of 20 leaves the view fewer than
	// two intervals.
	opts.LabelExtentPx = 22
	require.Equal(t, 10.0, Viewport(0, 35, opts, AxisLayout{}).Step)
	opts.LabelExtentPx = 26
	require.Equal(t, 20.0, Viewport(0, 35, opts, AxisLayout{}).Step)
}

// TestViewportKeepsItsLastStep: at a span where two steps score alike, the
// step handed back in is the one kept, from either side.
func TestViewportKeepsItsLastStep(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 600, SpacingPx: 100, Weights: ViewportDensityOnly}
	// Density alone turns from 1 to 2 at a span of 6·√2.
	turn := 6 * math.Sqrt2
	below := Viewport(0, turn*0.99, opts, AxisLayout{})
	above := Viewport(0, turn*1.01, opts, AxisLayout{})
	require.Equal(t, 1.0, below.Step)
	require.Equal(t, 2.0, above.Step)

	opts.PrevStep = 1
	require.Equal(t, 1.0, Viewport(0, turn*1.01, opts, AxisLayout{}).Step)
	opts.PrevStep = 2
	require.Equal(t, 2.0, Viewport(0, turn*0.99, opts, AxisLayout{}).Step)
	// Far from the turn the last step is let go.
	require.Equal(t, 1.0, Viewport(0, turn*0.8, opts, AxisLayout{}).Step)
	// A last step the search would not consider is ignored.
	opts.PrevStep = 3
	require.Equal(t, 2.0, Viewport(0, turn*1.01, opts, AxisLayout{}).Step)
}

func TestViewportStepSetOfTheCaller(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 600, SpacingPx: 100, Weights: ViewportDensityOnly, Qs: []float64{1, 5, 2, 2.5}}
	layout := Viewport(0, 15, opts, AxisLayout{})
	require.Equal(t, 2.5, layout.Step)
	require.Equal(t, []string{"0", "2.5", "5.0", "7.5", "10.0", "12.5", "15.0"}, layout.TickLabels)
	require.Equal(t, 5, layout.MinorParts(100, 14))
}

func TestMinorParts(t *testing.T) {
	require.Equal(t, 5, AxisLayout{Lead: 1}.MinorParts(100, 14))
	require.Equal(t, 2, AxisLayout{Lead: 1}.MinorParts(40, 14))
	require.Equal(t, 1, AxisLayout{Lead: 1}.MinorParts(20, 14))
	require.Equal(t, 4, AxisLayout{Lead: 2}.MinorParts(100, 14))
	require.Equal(t, 1, AxisLayout{Lead: 5}.MinorParts(40, 14))
	require.Equal(t, 1, AxisLayout{}.MinorParts(100, 14))
}

func TestViewportReusesItsSlices(t *testing.T) {
	opts := measuredOpts(600, 80)
	layout := Viewport(0, 57, opts, AxisLayout{})
	vals := layout.TickValues
	layout = Viewport(3, 60, opts, layout)
	require.Same(t, &vals[0], &layout.TickValues[0])
}

func TestViewportWideLabelsSearchHigherDecades(t *testing.T) {
	// SpacingPx=20 on 1000 px asks for 50 intervals (raw=9.98, z0=0), so z0+1
	// tops out at step=50 (pitch=100 px). With LabelExtentPx=120, step=100
	// (z=2, pitch=200 px) must still be found so labels do not overlap.
	opts := ViewportOptions{
		AxisLengthPx:  1000,
		SpacingPx:     20,
		LabelExtentPx: 120,
		LabelGapPx:    10,
		Weights:       ViewportDensityOnly,
	}
	layout := Viewport(0, 499, opts, AxisLayout{})
	require.GreaterOrEqual(t, layout.Step, 100.0)
	pitch := opts.AxisLengthPx * layout.Step / 499
	require.GreaterOrEqual(t, pitch, opts.LabelExtentPx+opts.LabelGapPx)
}

func TestAxisLayoutMapToScreenDegenerate(t *testing.T) {
	deg := AxisLayout{ViewMin: 5, ViewMax: 5}
	require.Equal(t, 100.0, deg.MapToScreen(5, 100, 500))
}

func BenchmarkViewport(b *testing.B) {
	opts := measuredOpts(600, 80)
	var layout AxisLayout
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		lo := float64(i%1000) * 0.171
		layout = Viewport(lo, lo+57, opts, layout)
	}
}

// BenchmarkViewportSearch is the search alone, without the labels of the
// ticks it lays out.
func BenchmarkViewportSearch(b *testing.B) {
	opts := measuredOpts(600, 80)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		lo := float64(i%1000) * 0.171
		viewportSearch(lo, lo+57, opts)
	}
}
