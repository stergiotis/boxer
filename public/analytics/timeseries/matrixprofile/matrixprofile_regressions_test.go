package matrixprofile_test

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/timeseries/matrixprofile"
	"github.com/stretchr/testify/require"
)

func TestConstantNonDyadicSeriesAndFloorValidation(t *testing.T) {
	// Constant 0.1 previously produced non-zero rounding variance under naive sum/n.
	vals := make([]float64, 64)
	for i := range vals {
		vals[i] = 0.1
	}
	s, err := matrixprofile.NewSeries(vals, 8, 0)
	require.NoError(t, err)
	require.Equal(t, 0.0, s.StdDevFloor())
	for i := range s.NumWindows() {
		require.True(t, s.IsConstantAt(i), "window %d of constant 0.1 series must be constant", i)
	}
	prof := s.Compute()
	for i, d := range prof.Distance {
		if prof.Index[i] >= 0 {
			require.Equal(t, 0.0, d)
		}
	}

	// NaN, negative, and +Inf stdDevFloorRel rejected.
	_, err = matrixprofile.NewSeries(vals, 8, math.NaN())
	require.Error(t, err)
	_, err = matrixprofile.NewSeries(vals, 8, -1e-6)
	require.Error(t, err)
	_, err = matrixprofile.NewSeries(vals, 8, math.Inf(1))
	require.Error(t, err)
}

func TestSelectDimsMDLRejectsMismatchedWindowCount(t *testing.T) {
	ch1 := make([]float64, 40)
	ch2 := make([]float64, 50)
	for i := range ch1 {
		ch1[i] = math.Sin(float64(i) * 0.2)
	}
	for i := range ch2 {
		ch2[i] = math.Sin(float64(i) * 0.2)
	}
	ms1, err := matrixprofile.NewMultiSeries([][]float64{ch1, ch1}, 8, 0)
	require.NoError(t, err)
	ms2, err := matrixprofile.NewMultiSeries([][]float64{ch2, ch2}, 8, 0)
	require.NoError(t, err)

	prof2 := ms2.Compute()
	_, _, _, err = ms1.SelectDimsMDL(prof2, 0)
	require.Error(t, err)
}
