package humanfmt

import (
	"math"
	"strconv"
	"strings"
)

// Number writes v for reading: about four significant digits, and whole with
// separated thousands from 1000 up — "0.1235", "12.35", "1,235". Magnitudes a
// reader would count the zeros of are left to the exponent form.
func Number(v float64) (s string) {
	a := math.Abs(v)
	switch {
	case v == 0:
		return "0"
	case a >= 1e3 && a < 1e12:
		return groupThousands(strconv.FormatFloat(math.Round(v), 'f', 0, 64))
	case a >= 1e-4 && a < 1e3:
		s = significant(v, 4)
		if s == "1000" || s == "-1000" {
			return groupThousands(s)
		}
		return s
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// Compact writes v where there is little room: three significant digits, all
// of them from 1,000 to 9,999, and an SI prefix past that and under 0.001 —
// "12.3", "1,234", "12.3k", "1.5M", "500µ".
func Compact(v float64) (s string) {
	if v == 0 {
		return "0"
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'g', 4, 64)
	}
	a := math.Abs(v)
	if a >= 999.5 && math.Round(a) < 1e4 {
		return Number(math.Round(v))
	}
	if a >= 1e-3 && a < 999.5 {
		return significant(v, 3)
	}
	// Rounded before the prefix is chosen, so 999,999 is 1M and not 1000k.
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 3, 64), 64)
	if err != nil {
		return strconv.FormatFloat(v, 'g', 3, 64)
	}
	step := int(math.Floor(math.Log10(math.Abs(r)) / 3))
	if p := math.Abs(r) / math.Pow10(3*step); p >= 1000 {
		step++ // a logarithm that fell just short of a whole one
	}
	if step < -len(smallPrefixes) || step > len(largePrefixes) {
		return strconv.FormatFloat(v, 'g', 3, 64)
	}
	prefix := ""
	switch {
	case step > 0:
		prefix = largePrefixes[step-1]
	case step < 0:
		prefix = smallPrefixes[-step-1]
	}
	return significant(r/math.Pow10(3*step), 3) + prefix
}

var (
	largePrefixes = []string{"k", "M", "G", "T", "P", "E", "Z", "Y"}
	smallPrefixes = []string{"m", "µ", "n", "p", "f", "a", "z", "y"}
)

// Share writes a part of a whole, where 1 is all of it, as a percentage; see
// [Percent].
func Share(part float64) (s string) { return Percent(100 * part) }

// Percent writes a percentage, where 100 is all: one decimal — "12.5%",
// "50%" — and up to three near 0 and 100, so that a small part does not read
// as none and nearly all does not read as all. Past those three it says
// "under 0.001%" and "over 99.999%". Values under 0 and over 100 are growth
// rates and are written the same way.
func Percent(p float64) (s string) {
	a := math.Abs(p)
	switch {
	case math.IsNaN(p) || math.IsInf(p, 0):
		return strconv.FormatFloat(p, 'g', -1, 64) + "%"
	case a >= 1000:
		return Number(p) + "%"
	}
	// percentDust is what summing and dividing leaves on an exact 0 or 100.
	const percentDust = 1e-9
	fromEnd := min(a, math.Abs(a-100))
	decimals := 1
	switch {
	case fromEnd < percentDust:
		decimals = 0
	case fromEnd < 0.001 && p > 0 && p < 50:
		return "under 0.001%"
	case fromEnd < 0.001 && p > 50 && p < 100:
		return "over 99.999%"
	case fromEnd < 0.1:
		decimals = 3
	case fromEnd < 1:
		decimals = 2
	}
	return trimZeros(strconv.FormatFloat(p, 'f', decimals, 64)) + "%"
}

// significant writes v with digits significant digits, never in the exponent
// form and without trailing zeros: "18", not "18.0".
func significant(v float64, digits int) (s string) {
	if v == 0 {
		return "0"
	}
	decimals := digits - 1 - int(math.Floor(math.Log10(math.Abs(v))))
	return trimZeros(strconv.FormatFloat(v, 'f', max(decimals, 0), 64))
}

func trimZeros(s string) string {
	if strings.IndexByte(s, '.') >= 0 {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		return "0"
	}
	return s
}

// groupThousands separates the thousands of a whole number's digits.
func groupThousands(digits string) string {
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	var b strings.Builder
	b.WriteString(sign)
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
