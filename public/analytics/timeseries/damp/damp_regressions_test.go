package damp_test

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/timeseries/damp"
	"github.com/stretchr/testify/require"
)

func TestDampValidationConstantNonDyadicAndHistoryLimit(t *testing.T) {
	// Reject invalid StdDevFloorRel, negative HistoryLimit, and overflowing Window*8.
	_, err := damp.NewDetector(damp.Config{Window: 8, StdDevFloorRel: math.NaN()})
	require.Error(t, err)
	_, err = damp.NewDetector(damp.Config{Window: 8, StdDevFloorRel: -0.1})
	require.Error(t, err)
	_, err = damp.NewDetector(damp.Config{Window: 8, HistoryLimit: -1})
	require.Error(t, err)
	_, err = damp.NewDetector(damp.Config{Window: math.MaxInt32 / 4})
	require.Error(t, err)

	// Constant 0.1 series produces exact 0 left-discord distances.
	vals := make([]float64, 128)
	for i := range vals {
		vals[i] = 0.1
	}
	readings, err := damp.Score(vals, damp.Config{Window: 8, TrainLength: 32, Exact: true})
	require.NoError(t, err)
	require.NotEmpty(t, readings)
	for _, r := range readings {
		require.Equal(t, 0.0, r.Score)
	}

	// PositionScores clamps negative n without panicking.
	require.Empty(t, damp.PositionScores(readings, -5, nil))

	// Logical HistoryLimit enforcement: a unique motif placed at index 0 is
	// forgotten once it moves outside HistoryLimit, even before lazy 2*HistoryLimit compaction.
	const w = 8
	const train = 24
	const hist = 40
	// Build a signal where [0..8) has a distinct ramp, followed by pure sine,
	// and then the exact same ramp recurs at offset 45 (outside hist=40, inside 2*hist=80).
	sig := make([]float64, 70)
	for i := range sig {
		sig[i] = math.Sin(float64(i) * 0.7)
	}
	pattern := []float64{0, 1, 2, 3, 4, 3, 2, 1}
	copy(sig[0:w], pattern)
	copy(sig[45:45+w], pattern)

	rLimited, err := damp.Score(sig, damp.Config{Window: w, TrainLength: train, HistoryLimit: hist, Exact: true})
	require.NoError(t, err)
	rUnlimited, err := damp.Score(sig, damp.Config{Window: w, TrainLength: train, HistoryLimit: 0, Exact: true})
	require.NoError(t, err)
	// Find reading starting at 45.
	var scoreLim, scoreUnlim float64
	for _, r := range rLimited {
		if r.Start == 45 {
			scoreLim = r.Score
		}
	}
	for _, r := range rUnlimited {
		if r.Start == 45 {
			scoreUnlim = r.Score
		}
	}
	require.Less(t, scoreUnlim, 1e-9, "unlimited history must remember motif at 0")
	require.Greater(t, scoreLim, 0.5, "logical HistoryLimit must forget motif outside horizon before 2*HistoryLimit compaction")
}
