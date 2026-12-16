package finddivisions

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	kib = 1 << 10
	mib = 1 << 20
	gib = 1 << 30
)

func TestViewportBinary(t *testing.T) {
	bytes := UnitsBinary("B")
	for _, tc := range []struct {
		name   string
		lo, hi float64
		loose  bool
		want   []string
	}{
		{"bytes", 0, 900, false, []string{"0 B", "200 B", "400 B", "600 B", "800 B"}},
		{"kibibytes", 0, 2.2 * kib, false, []string{"0 KiB", "0.5 KiB", "1.0 KiB", "1.5 KiB", "2.0 KiB"}},
		{"mebibytes", 0, 900 * mib, false, []string{"0 MiB", "200 MiB", "400 MiB", "600 MiB", "800 MiB"}},
		{"gibibytes", 0, 1.1 * gib, false, []string{"0 GiB", "0.2 GiB", "0.4 GiB", "0.6 GiB", "0.8 GiB", "1.0 GiB"}},
		{"a close view far out", 2 * gib, 2*gib + 4*mib, false, []string{"2.000 GiB", "2.001 GiB", "2.002 GiB", "2.003 GiB"}},
		{"negative", -300 * kib, 300 * kib, false, []string{"-200 KiB", "0 KiB", "200 KiB"}},
		{"widened", 0, 1010 * mib, true, []string{"0 GiB", "0.2 GiB", "0.4 GiB", "0.6 GiB", "0.8 GiB", "1.0 GiB"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout := Viewport(tc.lo, tc.hi, ViewportOptions{AxisLengthPx: 4, SpacingPx: 1, Weights: ViewportDensityOnly, Notator: bytes, Loose: tc.loose}, AxisLayout{})
			require.Equal(t, tc.want, layout.TickLabels)
			for i, v := range layout.TickValues {
				require.Equal(t, layout.TickLabels[i], layout.Notation.Text(v))
				if i > 0 {
					require.InEpsilon(t, layout.Step, v-layout.TickValues[i-1], 1e-9)
				}
			}
			require.Equal(t, [2]float64{tc.lo, tc.hi}, [2]float64{layout.DataMin, layout.DataMax})
			require.LessOrEqual(t, layout.ViewMin, tc.lo)
			require.GreaterOrEqual(t, layout.ViewMax, tc.hi)
		})
	}
}

// A slide inside one prefix keeps the step, and so does a memory of it.
func TestViewportBinaryKeepsItsStep(t *testing.T) {
	opts := ViewportOptions{AxisLengthPx: 4, SpacingPx: 1, Weights: ViewportDensityOnly, Notator: UnitsBinary("B")}
	for i := range 300 {
		layout := Viewport(float64(i)*mib, float64(i+400)*mib, opts, AxisLayout{})
		require.Equal(t, 100.0*mib, layout.Step)
	}
	changes := 0
	for i := range 100 {
		layout := Viewport(0, (565+5*float64(i%2))*mib, opts, AxisLayout{})
		if opts.PrevStep != 0 && layout.Step != opts.PrevStep {
			changes++
		}
		opts.PrevStep = layout.Step
	}
	require.Zero(t, changes)
}

func TestUnitsBinaryText(t *testing.T) {
	each := UnitsBinary("B").Each(4)
	for _, tc := range []struct {
		v    float64
		want string
	}{
		{0, "0 B"}, {0.25, "0.25 B"}, {1023, "1023 B"}, {1024, "1 KiB"}, {1536, "1.5 KiB"},
		{1023.2 * kib, "1023 KiB"}, {1023.99 * kib, "1 MiB"}, {-3 * gib, "-3 GiB"}, {gib, "1 GiB"}, {1 << 60, "1 EiB"},
	} {
		require.Equal(t, tc.want, each.Text(tc.v))
	}
	require.Equal(t, "1 GiB", UnitsBinary("B").Each(6).Text(gib))

	_, labels := NotateTicks([]float64{0, 1.5 * mib, 3 * mib}, UnitsBinary("B/s"))
	require.Equal(t, []string{"0 MiB/s", "1.5 MiB/s", "3.0 MiB/s"}, labels)

	n, _ := UnitsBinary("B").Notation(5, 3*mib)
	require.Equal(t, "1.5 MiB", n.Value(1.5*mib, 2, 4))
	require.Equal(t, float64(mib), n.UnitSize())
	require.Equal(t, 1e6, func() float64 { n, _ := UnitsCount.Notation(5, 2e6); return n.UnitSize() }())
}
