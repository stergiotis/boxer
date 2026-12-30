package mssmooth_test

import (
	"testing"

	"github.com/stergiotis/boxer/public/analytics/timeseries/mssmooth"
	"github.com/stretchr/testify/require"
)

func TestMSSmoothBoundaryOffsetAndHalfWidthBounds(t *testing.T) {
	// Huge constant offset on a linear ramp must preserve slope without cancellation.
	k, err := mssmooth.NewKernel(4, 8)
	require.NoError(t, err)
	const offset = 1e12
	vals := make([]float64, 40)
	for i := range vals {
		vals[i] = offset + 2.0*float64(i)
	}
	sm, err := k.Smooth(vals, nil)
	require.NoError(t, err)
	for i := range vals {
		require.InDelta(t, vals[i], sm[i], 1e-3, "index %d", i)
	}
	drv, err := k.Derivative(vals, nil)
	require.NoError(t, err)
	for i := range vals {
		require.InDelta(t, 2.0, drv[i], 1e-3, "derivative at %d", i)
	}

	// Extreme bandwidth/fwhm and oversized halfWidth are rejected cleanly.
	_, err = mssmooth.NewKernel(4, mssmooth.MaxHalfWidth+1)
	require.Error(t, err)
	_, err = mssmooth.HalfWidthForBandwidth(4, 1e-20)
	require.Error(t, err)
	_, err = mssmooth.HalfWidthForPeak(4, 1e20, mssmooth.Fidelity95)
	require.Error(t, err)
}
