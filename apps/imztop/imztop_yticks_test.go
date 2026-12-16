package imztop

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// beginTimePlot pins the y axis to the view yTicks returns, so that view
// has to contain the range it was asked for: a view that clipped the range
// would clip the plotted data with it. It also has to place a tick at each
// end, which is the whole reason the axis is pinned — implot drops ticks
// outside the visible range, so a data-fitted axis loses its top label.
func TestYTicksViewContainsRange(t *testing.T) {
	for _, hi := range []float64{1.0, 1.1, 1.5, 3.3, 55, 100, 0.0007} {
		layout, ok := yTicks(0, hi, nil, 0)
		require.True(t, ok, "hi=%v", hi)
		assert.LessOrEqual(t, layout.ViewMin, 0.0, "hi=%v: view floor above the range", hi)
		assert.GreaterOrEqual(t, layout.ViewMax, hi, "hi=%v: view ceiling below the range", hi)
		require.NotEmpty(t, layout.TickValues, "hi=%v", hi)
		require.Len(t, layout.TickLabels, len(layout.TickValues), "hi=%v", hi)
		assert.Equal(t, layout.ViewMin, layout.TickValues[0], "hi=%v: no tick at the axis floor", hi)
		assert.Equal(t, layout.ViewMax, layout.TickValues[len(layout.TickValues)-1], "hi=%v: no tick at the axis ceiling", hi)
	}
}

// A degenerate range has no layout to pin, and the caller falls back to
// refitting the axis to the data.
func TestYTicksRejectsDegenerateRange(t *testing.T) {
	for _, tc := range []struct{ lo, hi float64 }{{0, 0}, {1, 0}, {0, math.NaN()}} {
		_, ok := yTicks(tc.lo, tc.hi, nil, 0)
		assert.False(t, ok, "lo=%v hi=%v", tc.lo, tc.hi)
	}
}

// A peak that wavers about the value where two steps serve alike does not
// change the step back and forth.
func TestYTicksKeepTheirStep(t *testing.T) {
	step, changes := 0.0, 0
	for i := range 200 {
		layout, ok := yTicks(0, 5.66+0.05*float64(i%2), nil, step)
		require.True(t, ok)
		if step != 0 && layout.Step != step {
			changes++
		}
		step = layout.Step
	}
	assert.Zero(t, changes)
}

// rateUpperBound pads the peak so the pinned axis top does not chase every
// wiggle, and never reports less than rateFloor so an idle interface still
// gets a labelled axis rather than a degenerate one.
func TestRateUpperBound(t *testing.T) {
	assert.Equal(t, 1024.0, rateUpperBound(nil))
	assert.Equal(t, 1024.0, rateUpperBound([]float64{0, 20, 500}))
	assert.InDelta(t, 4400, rateUpperBound([]float64{1000, 4000}, []float64{2000, 3000}), 1e-9)
}

// A rate axis is labelled in the prefix of its size, and ends on a round
// value of that prefix.
func TestRateAxisPrefix(t *testing.T) {
	for _, tc := range []struct {
		hi   float64
		want []string
	}{
		{1024, []string{"0 KiB/s", "0.2 KiB/s", "0.4 KiB/s", "0.6 KiB/s", "0.8 KiB/s", "1.0 KiB/s"}},
		{3.3 * (1 << 20), []string{"0 MiB/s", "1 MiB/s", "2 MiB/s", "3 MiB/s", "4 MiB/s"}},
	} {
		layout, ok := yTicks(0, tc.hi, rateNotation, 0)
		require.True(t, ok)
		assert.Equal(t, tc.want, layout.TickLabels)
	}
}
