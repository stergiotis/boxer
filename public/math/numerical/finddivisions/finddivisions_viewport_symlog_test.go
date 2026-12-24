package finddivisions

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSymLogTransformRoundTrip(t *testing.T) {
	for _, c := range []float64{1e-4, 0.1, 1, 2, 10, 1000} {
		for _, v := range []float64{-1e7, -100, -c, -0.1 * c, 0, 0.1 * c, c, 100, 1e7} {
			fwd := SymLogForward(v, c)
			back := SymLogInverse(fwd, c)
			tol := max(1e-9, math.Abs(v)*1e-9)
			require.InDelta(t, v, back, tol, "c=%v v=%v", c, v)
		}
		// Odd symmetry: f(-v) == -f(v)
		require.Equal(t, -SymLogForward(42.5, c), SymLogForward(-42.5, c))
		require.Equal(t, 0.0, SymLogForward(0, c))
	}
}

func TestViewportSymLogMultiDecadeSymmetric(t *testing.T) {
	opts := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx:  500,
			SpacingPx:     65,
			Weights:       ViewportDensityOnly,
			LabelExtentPx: 14,
			LabelGapPx:    4,
		},
	}
	layout := ViewportSymLog(-1e5, 1e5, 1.0, opts, SymLogAxisLayout{})
	require.GreaterOrEqual(t, len(layout.TickValues), 5)
	require.Contains(t, layout.TickValues, 0.0)

	// Strictly ascending and mirrored around zero.
	n := len(layout.TickValues)
	for i := range n {
		if i > 0 {
			require.Greater(t, layout.TickValues[i], layout.TickValues[i-1])
		}
		require.InDelta(t, -layout.TickValues[i], layout.TickValues[n-1-i], 1e-9,
			"ticks must be symmetric around 0: %v", layout.TickValues)
	}

	// Verify pixel clearance in transformed space.
	tLo := SymLogForward(-1e5, 1.0)
	tHi := SymLogForward(1e5, 1.0)
	pxPerT := opts.AxisLengthPx / (tHi - tLo)
	for i := 1; i < n; i++ {
		dp := (SymLogForward(layout.TickValues[i], 1.0) - SymLogForward(layout.TickValues[i-1], 1.0)) * pxPerT
		require.GreaterOrEqual(t, dp, opts.LabelExtentPx+opts.LabelGapPx-1e-6,
			"ticks %v and %v overlap (%v px)", layout.TickValues[i-1], layout.TickValues[i], dp)
	}
}

func TestViewportSymLogLinearCoreFallback(t *testing.T) {
	opts := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx: 400,
			SpacingPx:    70,
			Weights:      ViewportDensityOnly,
		},
	}
	layout := ViewportSymLog(-1.5, 1.5, 1.0, opts, SymLogAxisLayout{})
	require.Greater(t, layout.SymLogStep.Linear, 0.0, "linear core must use linear ticks")
	require.GreaterOrEqual(t, len(layout.TickValues), 3)
	require.Contains(t, layout.TickValues, 0.0)
}

func TestViewportSymLogSubDecadeTailFallback(t *testing.T) {
	opts := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx: 400,
			SpacingPx:    70,
			Weights:      ViewportDensityOnly,
		},
	}
	// Narrow window strictly inside positive tail (less than one decade).
	layout := ViewportSymLog(200, 800, 1.0, opts, SymLogAxisLayout{})
	require.Greater(t, layout.SymLogStep.Linear, 0.0)
	require.GreaterOrEqual(t, len(layout.TickValues), 2)

	// Symmetric narrow window strictly inside negative tail.
	neg := ViewportSymLog(-800, -200, 1.0, opts, SymLogAxisLayout{})
	require.Greater(t, neg.SymLogStep.Linear, 0.0)
	require.GreaterOrEqual(t, len(neg.TickValues), 2)
}

func TestViewportSymLogMinorTicks(t *testing.T) {
	opts := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx: 600,
			SpacingPx:    60,
			Weights:      ViewportDensityOnly,
		},
	}
	layout := ViewportSymLog(-1000, 1000, 1.0, opts, SymLogAxisLayout{})
	require.Equal(t, 1, layout.SymLogStep.Decades)
	minors := layout.MinorTicks(600, 14, 1.5, nil)
	require.NotEmpty(t, minors)
	for _, m := range minors {
		require.GreaterOrEqual(t, m, -1000.0)
		require.LessOrEqual(t, m, 1000.0)
	}
}

func TestViewportSymLogConfigurableLinThresh(t *testing.T) {
	opts := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx:  400,
			SpacingPx:     60,
			Weights:       ViewportDensityOnly,
			LabelExtentPx: 14,
			LabelGapPx:    4,
		},
	}
	// Very small linthresh=1e-3 on [-1, 1]: spans 3 decades on each side.
	layout := ViewportSymLog(-1, 1, 1e-3, opts, SymLogAxisLayout{})
	require.Greater(t, layout.SymLogStep.Decades, 0)
	require.Contains(t, layout.TickValues, 0.0)
	require.Contains(t, layout.TickValues, 0.1)
	require.Contains(t, layout.TickValues, -0.1)
}

func TestSymLogForwardOverflowAndUnderflow(t *testing.T) {
	// |v| / linthresh overflows float64, yet mathematically linthresh*asinh(v/linthresh)
	// is small and finite.
	pos := SymLogForward(1e308, 1e-5)
	neg := SymLogForward(-1e308, 1e-5)
	require.False(t, math.IsInf(pos, 0) || math.IsNaN(pos), "SymLogForward(1e308, 1e-5) must stay finite")
	require.Equal(t, -pos, neg, "odd symmetry must hold across overflow path")
	want := 1e-5 * (math.Ln2 + math.Log(1e308) - math.Log(1e-5))
	require.InDelta(t, want, pos, 1e-12)

	// Subnormal ratio underflow: |v| / linthresh == 0 while v != 0 preserves v.
	tiny := SymLogForward(1e-320, 1e300)
	require.Equal(t, 1e-320, tiny)
	require.Equal(t, -1e-320, SymLogForward(-1e-320, 1e300))

	// Invalid linthresh defaults to 1.0 in both Forward and Inverse.
	require.Equal(t, SymLogForward(5, 1), SymLogForward(5, 0))
	require.Equal(t, SymLogForward(5, 1), SymLogForward(5, -2))
	require.Equal(t, SymLogForward(5, 1), SymLogForward(5, math.NaN()))
	require.Equal(t, SymLogInverse(2, 1), SymLogInverse(2, 0))
	require.Equal(t, SymLogInverse(2, 1), SymLogInverse(2, math.Inf(1)))
}

type fixedWidthMeasurer struct{}

func (fixedWidthMeasurer) MeasureSingleLine(s string, fontSizePt float64, _ float64) float64 {
	return float64(len(s)) * fontSizePt * 0.6
}

func TestViewportSymLogAsymmetricWideWithinAndMinors(t *testing.T) {
	// 1. Asymmetric positive-tail window [10, 5000] with linthresh=10 must
	// pick aligned decade ticks (>= 2) instead of falling back to linear.
	optsAsym := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx: 400,
			SpacingPx:    90,
			Weights:      ViewportDensityOnly,
			Measurer:     fixedWidthMeasurer{},
			FontSizePt:   11,
			Dpi:          72,
			LabelGapPx:   6,
		},
	}
	asym := ViewportSymLog(10, 5000, 10, optsAsym, SymLogAxisLayout{})
	require.Greater(t, asym.SymLogStep.Decades, 0, "multi-decade asymmetric window should stay logarithmic")
	require.GreaterOrEqual(t, len(asym.TickValues), 2)

	// 2. Wide multi-decade range selects Decades > 1 and emits inter-decade minor ticks.
	optsWide := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx:  240,
			SpacingPx:     70,
			Weights:       ViewportDensityOnly,
			LabelExtentPx: 28,
			LabelGapPx:    6,
		},
	}
	wide := ViewportSymLog(-1e12, 1e12, 1.0, optsWide, SymLogAxisLayout{})
	require.Greater(t, wide.SymLogStep.Decades, 1, "24 decades on 240 px must skip decades")
	wideMinors := wide.MinorTicks(240, 4, 1.5, nil)
	require.NotEmpty(t, wideMinors, "Decades > 1 must produce intermediate decade minors")
	for _, m := range wideMinors {
		require.GreaterOrEqual(t, m, -1e12)
		require.LessOrEqual(t, m, 1e12)
	}

	// 3. Generous pixel budget picks Within (1, 2, 5) and omits 2 and 5 from MinorTicks.
	optsWithin := SymLogViewportOptions{
		ViewportOptions: ViewportOptions{
			AxisLengthPx:  2000,
			SpacingPx:     40,
			Weights:       ViewportDensityOnly,
			LabelExtentPx: 14,
			LabelGapPx:    4,
		},
	}
	within := ViewportSymLog(-100, 100, 1.0, optsWithin, SymLogAxisLayout{})
	require.True(t, within.SymLogStep.Within)
	require.Contains(t, within.TickValues, 20.0)
	require.Contains(t, within.TickValues, -50.0)
	withinMinors := within.MinorTicks(2000, 14, 1.5, nil)
	require.NotEmpty(t, withinMinors)
	for _, m := range withinMinors {
		require.NotEqual(t, 20.0, m, "Within major 20 must not duplicate as minor")
		require.NotEqual(t, 50.0, m, "Within major 50 must not duplicate as minor")
	}

	// 4. Linear-core MinorTicks mode and MaxFloat64 guard.
	linCore := ViewportSymLog(-1.5, 1.5, 1.0, SymLogViewportOptions{
		ViewportOptions: ViewportOptions{AxisLengthPx: 600, SpacingPx: 200, Weights: ViewportDensityOnly},
	}, SymLogAxisLayout{})
	require.Greater(t, linCore.SymLogStep.Linear, 0.0)
	require.NotEmpty(t, linCore.MinorTicks(600, 14, 1.5, nil))

	huge := ViewportSymLog(-math.MaxFloat64, math.MaxFloat64, 1e-5, optsWide, SymLogAxisLayout{})
	for _, v := range huge.TickValues {
		require.False(t, math.IsInf(v, 0) || math.IsNaN(v))
	}
}
