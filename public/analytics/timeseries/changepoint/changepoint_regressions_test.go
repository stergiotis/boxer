package changepoint_test

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/timeseries/changepoint"
	"github.com/stretchr/testify/require"
)

func TestChangepointCommit15Regressions(t *testing.T) {
	// BOCPD: Lag >= MaxRun rejected.
	prior := changepoint.NormalGammaPrior{Mean: 0, Kappa: 1, Alpha: 1, Beta: 1}
	_, err := changepoint.NewBocpd(changepoint.BocpdConfig{ExpectedRun: 10, Prior: prior, MaxRun: 5, Lag: 5})
	require.Error(t, err)
	_, err = changepoint.NewBocpd(changepoint.BocpdConfig{ExpectedRun: 10, Prior: prior, MaxRun: 5, Lag: 6})
	require.Error(t, err)

	// BOCPD: log-space predictive handles extreme shift without NaN or premature underflow.
	b, err := changepoint.NewBocpd(changepoint.BocpdConfig{ExpectedRun: 50, Prior: prior, MaxRun: 64, Lag: 5})
	require.NoError(t, err)
	for i := range 20 {
		rd, err := b.Push(float64(i%2) * 0.01)
		require.NoError(t, err)
		require.False(t, math.IsNaN(rd.RecentChange))
	}
	// Extreme jump should remain completely finite and signal a new regime cleanly.
	rd, err := b.Push(1e100)
	require.NoError(t, err)
	require.False(t, math.IsNaN(rd.RecentChange))
	require.Greater(t, rd.RecentChange, 0.5)
	// Next sample at same extreme level should not yield NaN.
	rd2, err := b.Push(1e100)
	require.NoError(t, err)
	require.False(t, math.IsNaN(rd2.RecentChange))

	// MosumCritical domain guards.
	require.True(t, math.IsNaN(changepoint.MosumCritical(10, 10, 0.05)))
	require.True(t, math.IsNaN(changepoint.MosumCritical(10, 0, 0.05)))
	require.True(t, math.IsNaN(changepoint.MosumCritical(100, 10, 0)))
	require.True(t, math.IsNaN(changepoint.MosumCritical(100, 10, 1)))
	require.True(t, math.IsNaN(changepoint.MosumCritical(100, 10, math.NaN())))

	// NoiseScaleMAD guards non-finite inputs and large-magnitude RMS fallback.
	require.True(t, math.IsNaN(changepoint.NoiseScaleMAD([]float64{1, math.NaN(), 2})))
	large := []float64{0, 0, 0, 0, 1e200}
	sLarge := changepoint.NoiseScaleMAD(large)
	require.False(t, math.IsInf(sLarge, 0))
	require.Greater(t, sLarge, 0.0)

	// Summarize rejects non-finite values and avoids overflow on large scale.
	_, err = changepoint.Summarize([]float64{1, math.NaN(), 3}, nil)
	require.Error(t, err)
	segs, err := changepoint.Summarize([]float64{1e200, 1e200, 2e200}, nil)
	require.NoError(t, err)
	require.False(t, math.IsInf(segs.StdDev[0], 0))
	require.Greater(t, segs.StdDev[0], 0.0)
}
