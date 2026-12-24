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
