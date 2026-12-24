package implot

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// Data of a single value has no extent; the axis still has to be readable.
func TestFittedSingleValue(t *testing.T) {
	require.Equal(t, Range{0, 1}, Range{0, 0}.fitted(ScaleLinear))
	require.Equal(t, Range{2.5, 7.5}, Range{5, 5}.fitted(ScaleLinear))
	require.Equal(t, Range{-7.5, -2.5}, Range{-5, -5}.fitted(ScaleLinear))
	require.Equal(t, Range{1.7e9 - 0.5, 1.7e9 + 0.5}, Range{1.7e9, 1.7e9}.fitted(ScaleTime))
	require.Equal(t, Range{-0.5, 0.5}, Range{0, 0}.fitted(ScaleTime))

	log := Range{1e-3, 1e-3}.fitted(ScaleLog10)
	require.Positive(t, log.Min)
	require.Less(t, log.Min, log.Max)

	// Rounding noise around one value is one value.
	noisy := Range{5, math.Nextafter(5, 6)}.fitted(ScaleLinear)
	require.Greater(t, noisy.Size(), 1.0)
}

// Data with an extent, however small beside its values, is fitted exactly.
func TestFittedKeepsAnExtent(t *testing.T) {
	for _, r := range []Range{{0, 1e-9}, {0, 100}, {-3, 4}, {1.7e9, 1.7e9 + 1}} {
		require.Equal(t, r, r.fitted(ScaleLinear))
		require.Equal(t, r, r.fitted(ScaleTime))
	}
}
