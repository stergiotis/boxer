package finddivisions

import (
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGrain(t *testing.T) {
	for _, tc := range []struct {
		step float64
		want int
	}{
		{200, 2}, {15, 0}, {1, 0}, {0.5, -1}, {0.25, -2}, {0.1, -1}, {2e6, 6},
		{2.5e-7, -8}, {5e12, 12}, {1000, 3}, {0.001, -3},
	} {
		got, ok := Grain(tc.step)
		require.True(t, ok)
		require.Equalf(t, tc.want, got, "step %g", tc.step)
	}
	_, ok := Grain(0)
	require.False(t, ok)
}

func TestExponentOfExactPowers(t *testing.T) {
	// math.Log10 alone is one off at some of these.
	for e := -20; e <= 20; e++ {
		v, err := strconv.ParseFloat("1e"+strconv.Itoa(e), 64)
		require.NoError(t, err)
		require.Equalf(t, e, exponentOf(v), "1e%d", e)
	}
	require.Equal(t, 2, exponentOf(999.9))
	require.Equal(t, 3, exponentOf(1000.1))
}

// labels writes vs as an axis of the family whose ticks are multiples of
// 10^grain.
func labels(u NotatorI, grain int, vs ...float64) (out []string) {
	most := 0.0
	for _, v := range vs {
		if v < 0 {
			v = -v
		}
		most = max(most, v)
	}
	n, _ := u.Notation(grain, most)
	for _, v := range vs {
		out = append(out, n.Text(v))
	}
	return
}

func TestUnitsCountNotation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		grain int
		vs    []float64
		want  []string
	}{
		{"four digits stay plain", 3, []float64{0, 2000, 4000, 8000}, []string{"0", "2000", "4000", "8000"}},
		{"five digits take a unit", 4, []float64{0, 10000, 20000, 40000}, []string{"0", "10k", "20k", "40k"}},
		{"the unit is that of the largest label", 5, []float64{0, 200000, 1200000}, []string{"0", "0.2M", "1.2M"}},
		{"decimals are the step's in the unit", 2, []float64{12500, 12600}, []string{"12.5k", "12.6k"}},
		{"billions", 8, []float64{1.5e9, 2e9}, []string{"1.5G", "2.0G"}},
		{"trillions", 12, []float64{1e12, 250e12}, []string{"1T", "250T"}},
		{"past the last prefix an exponent", 14, []float64{0, 5e14, 2e15}, []string{"0", "0.5e15", "2.0e15"}},
		{"decimals", -2, []float64{-0.25, 0, 0.25}, []string{"-0.25", "0", "0.25"}},
		{"small values share one exponent", -5, []float64{2e-5, 4e-5, 8e-5}, []string{"2e-5", "4e-5", "8e-5"}},
		{"down to four decimals plainly", -4, []float64{0.0001, 0.0005}, []string{"0.0001", "0.0005"}},
	} {
		require.Equalf(t, tc.want, labels(UnitsCount, tc.grain, tc.vs...), tc.name)
	}
}

func TestUnitsSINotation(t *testing.T) {
	hz := UnitsSI("Hz")
	require.Equal(t, []string{"868.0 MHz", "868.5 MHz", "869.0 MHz"}, labels(hz, 5, 868e6, 868.5e6, 869e6))
	require.Equal(t, []string{"0 kHz", "5 kHz", "20 kHz"}, labels(hz, 3, 0, 5000, 20000))
	require.Equal(t, []string{"0 Hz", "250 Hz", "750 Hz"}, labels(hz, 1, 0, 250, 750))
	s := UnitsSI("s")
	require.Equal(t, []string{"0 ms", "250 ms", "500 ms"}, labels(s, -2, 0, 0.25, 0.5))
	require.Equal(t, []string{"20 µs", "40 µs"}, labels(s, -5, 20e-6, 40e-6))
	require.Equal(t, []string{"1.5 ns", "2.0 ns"}, labels(s, -10, 1.5e-9, 2e-9))
	require.Equal(t, []string{"0 s", "1 s", "2 s"}, labels(s, 0, 0, 1, 2))
}

func TestNotationTextMore(t *testing.T) {
	n, _ := UnitsCount.Notation(5, 1.2e6)
	require.Equal(t, "0.2M", n.Text(200000))
	require.Equal(t, "0.234M", n.TextMore(234000, 2))
	plain, _ := UnitsCount.Notation(0, 50)
	require.Equal(t, "12.35", plain.TextMore(12.345678, 2))
	require.Equal(t, "0.0", plain.TextMore(-0.0001, 1), "a value that rounds to zero is not negative")
}

func TestUnitsEach(t *testing.T) {
	each := UnitsCount.Each(4)
	for v, want := range map[float64]string{
		1.79235e9: "1.792G",
		123456:    "123.5k",
		999960:    "1M",
		9999:      "9999",
		9999.6:    "10k",
		1000:      "1000",
		1e8:       "100M",
		-1.5e6:    "-1.5M",
		0.0012346: "0.001235",
		2e-5:      "2e-5",
		3e15:      "3e15",
		0:         "0",
	} {
		require.Equalf(t, want, each.Text(v), "%g", v)
	}
	require.Equal(t, "1.79235G", UnitsCount.Each(6).Text(1.79235e9))
	require.Equal(t, "1 kHz", UnitsSI("Hz").Each(3).Text(1000))
}

func TestNotationValue(t *testing.T) {
	millions, _ := UnitsCount.Notation(5, 1.2e6)
	require.Equal(t, "1.23457M", millions.Value(1234567, 2, 6))
	require.Equal(t, "0.2M", millions.Value(200000, 2, 6))
	require.Equal(t, "0", millions.Value(0, 2, 6))
	plain, _ := UnitsCount.Notation(1, 100)
	require.Equal(t, "63.2", plain.Value(63.2, 2, 6))
	require.Equal(t, "-63.2173", plain.Value(-63.21732, 2, 6))
	require.Equal(t, "0", plain.Value(-3e-17, 2, 6), "noise about zero")
	// Ticks a thousandth apart far from zero: the decimals are the step's.
	near, _ := UnitsNone.Notation(-3, 5000)
	require.Equal(t, "5000.00123", near.Value(5000.00123, 2, 4))
	small, _ := UnitsCount.Notation(-5, 8e-5)
	require.Equal(t, "2.35e-5", small.Value(2.35e-5, 2, 3))
	require.Equal(t, "1.79235G", UnitsCount.Each(6).Value(1.79235e9, 2, 6))
}

func TestNotatorFunc(t *testing.T) {
	pct := NotatorFunc(func(v float64, decimals int) string {
		return strconv.FormatFloat(v*100, 'f', max(decimals-2, 0), 64) + "%"
	})
	require.Equal(t, []string{"0%", "25%", "50%"}, labels(pct, -2, 0, 0.25, 0.5))
	require.Equal(t, []string{"0.0%", "0.5%"}, labels(pct, -3, 0, 0.005))
}

func TestNotationExtremesAndNonFinite(t *testing.T) {
	// MaxFloat64 must not overflow exponentOf to 309.
	require.Equal(t, 308, exponentOf(math.MaxFloat64))
	require.Equal(t, "1.798e308", UnitsCount.Each(4).Text(math.MaxFloat64))

	// Subnormals must not overflow scale10 to +Inf.
	require.Equal(t, "1e-310", UnitsCount.Each(4).Text(1e-310))

	// TextMore handles NaN/Inf without appending exponents.
	sci, _ := UnitsCount.Notation(14, 2e15)
	require.Equal(t, "NaN", sci.TextMore(math.NaN(), 0))
	require.Equal(t, "+Inf", sci.TextMore(math.Inf(1), 0))
	require.Equal(t, "0", sci.TextMore(0, 0))

	// Binary standalone carry-over must respect sig >= 5 (not clamp unit to 1).
	require.Equal(t, "1023.6 KiB", UnitsBinary("B").Each(5).Text(1023.6*1024))
	require.Equal(t, "1 MiB", UnitsBinary("B").Each(4).Text(1023.99*1024))
}
