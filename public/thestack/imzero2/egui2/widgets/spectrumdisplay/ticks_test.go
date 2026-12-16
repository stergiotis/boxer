package spectrumdisplay

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Each unit is labelled in the prefix of its axis's magnitude, and every tick
// lies inside the axis.
func TestAxisTicksUnits(t *testing.T) {
	for _, c := range []struct {
		spec   AxisSpec
		labels []string
	}{
		{AxisSpec{Min: 88e6, Max: 108e6, Unit: AxisUnitHertz}, []string{"90 MHz", "95 MHz", "100 MHz", "105 MHz"}},
		{AxisSpec{Min: 0, Max: 2e9, Unit: AxisUnitHertz}, []string{"0 GHz", "0.5 GHz", "1.0 GHz", "1.5 GHz", "2.0 GHz"}},
		{AxisSpec{Min: 0, Max: 6, Unit: AxisUnitSeconds}, []string{"0 s", "1 s", "2 s", "3 s", "4 s", "5 s", "6 s"}},
		{AxisSpec{Min: 0, Max: 3600, Unit: AxisUnitSeconds, DesiredTicks: 3}, []string{"0 s", "1000 s", "2000 s", "3000 s"}},
		{AxisSpec{Min: 0, Max: 5e-4, Unit: AxisUnitSeconds}, []string{"0 µs", "100 µs", "200 µs", "300 µs", "400 µs", "500 µs"}},
		{AxisSpec{Min: -110, Max: -20, Unit: AxisUnitDecibel}, []string{"-100", "-80", "-60", "-40", "-20"}},
		{AxisSpec{Min: 0, Max: 50000, Unit: AxisUnitGeneric}, []string{"0", "10000", "20000", "30000", "40000", "50000"}},
	} {
		pos, lab := AxisTicks(c.spec)
		require.Equal(t, c.labels, lab)
		for _, v := range pos {
			require.GreaterOrEqual(t, v, c.spec.Min)
			require.LessOrEqual(t, v, c.spec.Max)
		}
	}
}

// A short axis has fewer labels than it asks for, and an axis at rest keeps
// its layout.
func TestAxisTicksFitTheAxis(t *testing.T) {
	spec := AxisSpec{Min: 88e6, Max: 108e6, Unit: AxisUnitHertz, DesiredTicks: 12}
	var wide, narrow axisTicks
	require.Greater(t, len(wide.along(spec, 900, DefaultFontSize).TickValues), len(narrow.along(spec, 180, DefaultFontSize).TickValues))
	require.NotEmpty(t, narrow.layout.TickValues)
	first := &wide.layout.TickValues[0]
	require.Same(t, first, &wide.along(spec, 900, DefaultFontSize).TickValues[0])
}

// TestAxisTicksHertzSharedSuffix checks that a frequency axis produces ascending
// ticks within range, all sharing the MHz suffix.
func TestAxisTicksHertzSharedSuffix(t *testing.T) {
	pos, lab := AxisTicks(AxisSpec{Min: 868.59e6, Max: 871.59e6, Unit: AxisUnitHertz})
	require.GreaterOrEqual(t, len(pos), 2)
	require.Equal(t, len(pos), len(lab))
	for i, p := range pos {
		require.GreaterOrEqual(t, p, 868.0e6)
		require.LessOrEqual(t, p, 872.0e6)
		require.True(t, strings.HasSuffix(lab[i], " MHz"), "label %q should be in MHz", lab[i])
		if i > 0 {
			require.Greater(t, p, pos[i-1], "ticks ascend")
		}
	}
}

// TestAxisTicksDegenerate returns the two endpoints for a zero/inverted span.
func TestAxisTicksDegenerate(t *testing.T) {
	pos, lab := AxisTicks(AxisSpec{Min: 5, Max: 5, Unit: AxisUnitGeneric})
	require.Equal(t, []float64{5, 5}, pos)
	require.Len(t, lab, 2)
}
