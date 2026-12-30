package humanfmt

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNumber(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0", 1: "1", 0.5: "0.5", 12.3456: "12.35", 0.00012349: "0.0001235", -3.10: "-3.1",
		999.96: "1,000", -999.96: "-1,000", 1234.5: "1,235", -1234567: "-1,234,567", 100: "100",
		1e12: "1e+12", 0.00001: "1e-05",
	} {
		assert.Equal(t, want, Number(v), "%v", v)
	}
	assert.Equal(t, "0", Number(math.Copysign(0, -1)))
	assert.Equal(t, "NaN", Number(math.NaN()))
}

func TestCompact(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0", 18: "18", 12.345: "12.3", 0.5: "0.5", 999.4: "999", 999.6: "1,000", 1234: "1,234", -9999: "-9,999",
		9999.7: "10k", 12345: "12.3k", 999_999: "1M", 1e6: "1M", 1.5e9: "1.5G", -2.5e12: "-2.5T",
		0.001: "0.001", 0.0005: "500µ", 1e-9: "1n", 1e30: "1e+30",
	} {
		assert.Equal(t, want, Compact(v), "%v", v)
	}
	// Every power of ten takes the prefix it belongs to, whatever its
	// logarithm rounds to.
	for e, want := range map[int]string{3: "1,000", 4: "10k", 5: "100k", 9: "1G", 12: "1T", 15: "1P", 18: "1E", 21: "1Z", -6: "1µ", -12: "1p", -15: "1f"} {
		assert.Equal(t, want, Compact(math.Pow10(e)), "1e%d", e)
	}
	assert.Equal(t, "NaN", Compact(math.NaN()))
	assert.Equal(t, "+Inf", Compact(math.Inf(1)))
}

func TestPercent(t *testing.T) {
	for p, want := range map[float64]string{
		0: "0%", 100: "100%", 50: "50%", 12.5: "12.5%", 93.75: "93.8%", 0.32: "0.32%", 0.0977: "0.098%",
		99.9: "99.9%", 99.95: "99.95%", 0.0004: "under 0.001%", 99.9996: "over 99.999%",
		100 - 1e-12: "100%", 1e-12: "0%", 142.86: "142.9%", -12.34: "-12.3%", 12345: "12,345%",
	} {
		assert.Equal(t, want, Percent(p), "%v", p)
	}
	assert.Equal(t, "NaN%", Percent(math.NaN()))
	assert.Equal(t, "33.3%", Share(1./3))
	assert.Equal(t, "100%", Share(0.1+0.2+0.7))
}
