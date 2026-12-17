package adscore_test

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/timeseries/adscore"
	"github.com/stretchr/testify/require"
)

func TestAdscoreValidationGuardsAndConstantScoreVUSDrift(t *testing.T) {
	// BufferLabels handles negative n, negative buffer, and out-of-range ranges without panicking.
	require.Empty(t, adscore.BufferLabels(adscore.Ranges{Start: []int32{-5}, End: []int32{10}}, -1, 4, nil))
	buf := adscore.BufferLabels(adscore.Ranges{Start: []int32{-5, 8}, End: []int32{2, 20}}, 10, -4, nil)
	require.Len(t, buf, 10)
	require.Equal(t, 1.0, buf[0])
	require.Equal(t, 1.0, buf[9])

	// Generate rejects NaN/Inf and unknown AnomalyKindE.
	spec := adscore.DefaultFixtureSpec(adscore.AnomalyKindReversal, 1)
	spec.Period = math.NaN()
	_, err := adscore.Generate(spec)
	require.Error(t, err)

	spec = adscore.DefaultFixtureSpec(adscore.AnomalyKindReversal, 1)
	spec.NoiseStdDev = -1
	_, err = adscore.Generate(spec)
	require.Error(t, err)

	spec = adscore.DefaultFixtureSpec(adscore.AnomalyKindReversal, 1)
	spec.TailExclusionFrac = math.NaN()
	_, err = adscore.Generate(spec)
	require.Error(t, err)

	spec = adscore.DefaultFixtureSpec(adscore.AnomalyKindE(99), 1)
	_, err = adscore.Generate(spec)
	require.Error(t, err)

	// AnomalyFraction on empty fixture returns 0, not NaN.
	require.Equal(t, 0.0, (&adscore.Fixture{}).AnomalyFraction())

	// BaselineScores on empty slice returns empty slice without NaN.
	require.Empty(t, adscore.BaselineScores(nil, adscore.BaselineAbsValue, 8))

	// Triviality rejects nil fixture.
	_, _, err = adscore.Triviality(nil, 4)
	require.Error(t, err)

	// Documented VUS-ROC constant-score upward drift (Paparrizos et al. denominator):
	// Point-wise AUCROC is exactly 0.5, while VUSROC drifts slightly above 0.5 as buffer grows.
	n := 200
	scores := make([]float64, n)
	labels := make([]bool, n)
	for i := 90; i < 110; i++ {
		labels[i] = true
	}
	m, err := adscore.Evaluate(scores, labels, 20)
	require.NoError(t, err)
	require.InDelta(t, 0.5, m.AUCROC, 1e-12)
	require.Greater(t, m.VUSROC, 0.5, "Paparrizos et al. VUS-ROC denominator causes constant scores to drift slightly above 0.5")
	require.Less(t, m.VUSROC, 0.6)
}
