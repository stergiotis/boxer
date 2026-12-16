package play

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The axis is the span itself, its ticks lie in it, and a span of less than a
// millisecond has ticks too.
func TestCostAxis(t *testing.T) {
	for _, tc := range []struct {
		span   time.Duration
		trackW float32
		labels []string
	}{
		{10600 * time.Microsecond, 480, []string{"0", "2", "4", "6", "8", "10"}},
		{400 * time.Microsecond, 480, []string{"0", "0.1", "0.2", "0.3", "0.4"}},
		{12 * time.Second, 480, []string{"0", "2000", "4000", "6000", "8000", "10000", "12000"}},
		{12 * time.Second, 60, []string{"0", "10000"}},
	} {
		axis := costAxis(tc.span, tc.trackW)
		require.InDelta(t, float64(tc.span)/float64(time.Millisecond), axis.ViewMax, 1e-9)
		require.Equal(t, tc.labels, axis.TickLabels, "%v", tc.span)
	}
}
