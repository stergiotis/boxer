package finddivisions

import (
	"math"
	"strconv"
	"strings"
)

// NotationKindE says how a Notation writes a number.
type NotationKindE uint8

const (
	// NotationKindPlain writes the digits and nothing else: "0.25", "1500".
	NotationKindPlain NotationKindE = iota
	// NotationKindUnit writes the value over a power of a thousand, followed
	// by that power's prefix: "1.5M", "250 kHz".
	NotationKindUnit
	// NotationKindExponent writes the value over a power of ten, followed by
	// that power: "1.5e15".
	NotationKindExponent
	// NotationKindEach writes every value in the unit of its own magnitude,
	// with a fixed number of significant digits. It is for values that are
	// not read against each other along one axis: the decades of a log axis,
	// a value that stands alone.
	NotationKindEach
	// NotationKindFunc hands the value to a caller's function.
	NotationKindFunc
)

// notationDecimalsMost bounds the decimals a notation asks for. The twelfth
// decimal is far past what a reader of an axis uses, and past it a float64
// has no digits left to give on most ranges.
const notationDecimalsMost = 12

// Notation is how the numbers of one axis are written. One notation serves a
// whole axis, so that its labels differ in their digits only and are compared
// by them. A search returns the notation it labelled its ticks with in
// AxisLayout.Notation; a caller writes any other value of that axis — a
// readout under the pointer, a tag — through the same one.
//
// The zero value writes plain digits without decimals.
type Notation struct {
	Kind NotationKindE
	// Exp is the power of ten the value is divided by before its digits are
	// written (NotationKindUnit, NotationKindExponent).
	Exp int
	// Decimals is the number of decimals a tick's label carries: as many as
	// the axis's step needs in this notation.
	Decimals int
	// Suffix follows the digits, with its separator: "k", " MHz", " s".
	Suffix string
	// ZeroSuffix follows a zero. A bare count writes "0" without a letter; an
	// axis with a symbol keeps it.
	ZeroSuffix string

	units Units
	sig   int
	fn    func(v float64, decimals int) string
}

// Text writes v as a tick of the axis is written.
func (inst Notation) Text(v float64) (text string) {
	return inst.TextMore(v, 0)
}

// TextMore writes v with extra decimals beyond those of a tick's label, for a
// value that lies between ticks. On NotationKindEach, which has no decimals of
// its own, extra adds significant digits.
func (inst Notation) TextMore(v float64, extra int) (text string) {
	decimals := min(max(inst.Decimals+extra, 0), notationDecimalsMost)
	switch inst.Kind {
	case NotationKindFunc:
		if inst.fn != nil {
			return inst.fn(v, decimals)
		}
	case NotationKindEach:
		return inst.units.standalone(v, max(inst.sig+extra, 1))
	case NotationKindUnit:
		if v == 0 {
			return "0" + inst.ZeroSuffix
		}
		return fixedDecimals(scale10(v, -inst.Exp), decimals) + inst.Suffix
	case NotationKindExponent:
		if v == 0 {
			return "0" + inst.ZeroSuffix
		}
		return fixedDecimals(scale10(v, -inst.Exp), decimals) + "e" + strconv.Itoa(inst.Exp) + inst.Suffix
	}
	if v == 0 {
		return "0" + inst.ZeroSuffix
	}
	return fixedDecimals(v, decimals) + inst.Suffix
}

// fixedDecimals writes v with the given decimals. A value that rounds to zero is not
// written as a negative one.
func fixedDecimals(v float64, decimals int) (text string) {
	var buf [40]byte
	b := strconv.AppendFloat(buf[:0], v, 'f', decimals, 64)
	if len(b) > 1 && b[0] == '-' {
		zero := true
		for _, c := range b[1:] {
			if c != '0' && c != '.' {
				zero = false
				break
			}
		}
		if zero {
			b = b[1:]
		}
	}
	return string(b)
}

// scale10 is v × 10^e, with the power of ten applied as one correctly rounded
// operation on an exactly representable factor wherever there is one
// (10^0 … 10^22). 0.2 × 10^-3 computed as a product with the inexact 10^-3
// carries its error into the digits; computed as a quotient by 10^3 it does
// not.
func scale10(v float64, e int) (scaled float64) {
	switch {
	case e == 0:
		return v
	case e > 0 && e <= 22:
		return v * math.Pow10(e)
	case e < 0 && e >= -22:
		return v / math.Pow10(-e)
	}
	return v * math.Pow(10, float64(e))
}

// exponentOf is the power of ten of av's leading digit: the e with
// 10^e ≤ av < 10^(e+1). math.Log10 alone is one off at some exact powers
// (it returns 2.9999999999999996 for 1000), so the result is checked against
// the powers themselves.
func exponentOf(av float64) (e int) {
	e = int(math.Floor(math.Log10(av)))
	if math.Pow10(e+1) <= av {
		e++
	} else if math.Pow10(e) > av {
		e--
	}
	return
}

// Grain is the largest power of ten that step is a whole multiple of: 2 for a
// step of 200, 0 for 15, -1 for 0.5, -2 for 0.25. It is what a notation needs
// to know of a step to give its labels the decimals they need and no more.
// ok is false for a step that is not a usable decimal (zero, NaN, infinite).
func Grain(step float64) (grain int, ok bool) {
	step = math.Abs(step)
	if !(step > 0) || math.IsInf(step, 0) {
		return 0, false
	}
	e := exponentOf(step)
	for p := e; p >= e-notationDecimalsMost; p-- {
		x := scale10(step, -p)
		if math.Abs(x-math.Round(x)) <= x*1e-9 {
			return p, true
		}
	}
	return e - notationDecimalsMost, true
}

// NotatorI chooses the notation of an axis.
type NotatorI interface {
	// Notation is how an axis is written whose ticks are multiples of
	// 10^grain and whose largest label has the magnitude most. score, from 0
	// to 1, says how well the notation reads at that magnitude; a search
	// weighs it together with the room the labels need.
	Notation(grain int, most float64) (notation Notation, score float64)
}

// Units is a family of unit prefixes, and the NotatorI of an axis measured in
// them. The zero value has no prefixes: its axes are written in plain digits,
// and with an exponent outside the range plain digits read in.
type Units struct {
	// Symbol is the unit itself, written after the prefix: "Hz", "s". A
	// count has none.
	Symbol string
	// Sep stands between the digits and the unit: "" for a count, " " for a
	// unit with a symbol.
	Sep string
	// Up are the prefixes of 10^3, 10^6 and so on.
	Up []string
	// Down are the prefixes of 10^-3, 10^-6 and so on. A count has none: a
	// thousandth of a count is written in decimals.
	Down []string
	// From is the magnitude from which an axis is written with an Up prefix.
	// Zero is taken as 1000.
	From float64
}

var (
	// UnitsNone writes plain digits.
	UnitsNone = Units{}
	// UnitsCount writes a bare number, and from five digits a number of
	// thousands, millions and so on: "250k", "1.5M". Four digits are read at
	// a glance, and are what a year has; five without a separator are
	// counted.
	UnitsCount = Units{Up: []string{"k", "M", "G", "T"}, From: 1e4}
)

// UnitsSI is the family of a unit with a symbol and the SI prefixes from
// pico to tera: "868.5 MHz", "250 ms".
func UnitsSI(symbol string) (units Units) {
	return Units{
		Symbol: symbol,
		Sep:    " ",
		Up:     []string{"k", "M", "G", "T"},
		Down:   []string{"m", "µ", "n", "p"},
		From:   1e3,
	}
}

// Scores of the notations of a Units family. Plain digits read best; a prefix
// costs a look at the letter; an exponent is read last.
const (
	notationScorePlain    = 1.0
	notationScoreUnit     = 0.9
	notationScoreExponent = 0.4
)

// plainFrom is the magnitude below which plain decimals are mostly zeros.
const plainFrom = 1e-4

// Notation implements NotatorI.
func (inst Units) Notation(grain int, most float64) (notation Notation, score float64) {
	most = math.Abs(most)
	tail := ""
	if inst.Symbol != "" {
		tail = inst.Sep + inst.Symbol
	}
	notation.ZeroSuffix = tail
	if !(most > 0) || math.IsInf(most, 0) {
		notation.Decimals = clampDecimals(-grain)
		notation.Suffix = tail
		return notation, notationScorePlain
	}
	exp, prefix, kind := inst.unitOf(most)
	switch kind {
	case NotationKindUnit:
		notation.Kind = NotationKindUnit
		notation.Exp = exp
		notation.Decimals = clampDecimals(exp - grain)
		notation.Suffix = inst.Sep + prefix + inst.Symbol
		notation.ZeroSuffix = ""
		if inst.Symbol != "" {
			notation.ZeroSuffix = notation.Suffix
		}
		return notation, notationScoreUnit
	case NotationKindExponent:
		notation.Kind = NotationKindExponent
		notation.Exp = exp
		notation.Decimals = clampDecimals(exp - grain)
		notation.Suffix = tail
		return notation, notationScoreExponent
	}
	notation.Decimals = clampDecimals(-grain)
	notation.Suffix = tail
	return notation, notationScorePlain
}

// unitOf is how a magnitude of most is written in the family: plainly, over
// a power of a thousand with its prefix, or over the power of ten of its
// leading digit.
func (inst Units) unitOf(most float64) (exp int, prefix string, kind NotationKindE) {
	from := inst.From
	if from <= 0 {
		from = 1e3
	}
	switch {
	case most >= from && len(inst.Up) > 0:
		k := 1
		for k < len(inst.Up) && most >= math.Pow10(3*(k+1)) {
			k++
		}
		if most >= math.Pow10(3*(k+1)) {
			// Past the last prefix the digits before it grow without end.
			return exponentOf(most), "", NotationKindExponent
		}
		return 3 * k, inst.Up[k-1], NotationKindUnit
	case most < 1 && len(inst.Down) > 0:
		k := 1
		for k < len(inst.Down) && most < math.Pow10(-3*k) {
			k++
		}
		if most < math.Pow10(-3*k-3) {
			return exponentOf(most), "", NotationKindExponent
		}
		return -3 * k, inst.Down[k-1], NotationKindUnit
	case most >= 1e15 || most < plainFrom:
		return exponentOf(most), "", NotationKindExponent
	}
	return 0, "", NotationKindPlain
}

func clampDecimals(d int) (clamped int) {
	return min(max(d, 0), notationDecimalsMost)
}

// Each is the notation of values that are not read against each other: every
// value is written in the unit of its own magnitude, with sig significant
// digits.
func (inst Units) Each(sig int) (notation Notation) {
	return Notation{Kind: NotationKindEach, units: inst, sig: max(sig, 1)}
}

// standalone writes v with sig significant digits in the unit of its own
// magnitude.
func (inst Units) standalone(v float64, sig int) (text string) {
	tail := ""
	if inst.Symbol != "" {
		tail = inst.Sep + inst.Symbol
	}
	av := math.Abs(v)
	if !(av > 0) || math.IsInf(av, 0) || math.IsNaN(av) {
		return compactExponent(strconv.FormatFloat(v, 'g', sig, 64)) + tail
	}
	exp, prefix, kind := inst.unitOf(av)
	if kind != NotationKindUnit {
		return compactExponent(strconv.FormatFloat(v, 'g', sig, 64)) + tail
	}
	digits := strconv.FormatFloat(scale10(v, -exp), 'g', sig, 64)
	if f, err := strconv.ParseFloat(digits, 64); err == nil && math.Abs(f) >= 1000 {
		// Rounding carried into the next unit: 999.96k is 1M.
		if exp2, prefix2, kind2 := inst.unitOf(math.Abs(scale10(f, exp))); kind2 == NotationKindUnit && exp2 > exp {
			exp, prefix = exp2, prefix2
			digits = strconv.FormatFloat(scale10(v, -exp), 'g', sig, 64)
		}
	}
	return compactExponent(digits) + inst.Sep + prefix + inst.Symbol
}

// compactExponent rewrites the exponent strconv writes ("1e+15", "2e-05") in
// the form the exponent notation uses ("1e15", "2e-5").
func compactExponent(s string) (compact string) {
	i := strings.IndexByte(s, 'e')
	if i < 0 {
		return s
	}
	exp := s[i+1:]
	neg := strings.HasPrefix(exp, "-")
	exp = strings.TrimLeft(exp, "+-0")
	if exp == "" {
		return s[:i]
	}
	if neg {
		exp = "-" + exp
	}
	return s[:i] + "e" + exp
}

// NotatorFunc is the NotatorI of a caller that writes its own labels: a
// percentage, a currency, a unit this package has no family for. It is called
// with the value and the decimals the axis's step needs.
type NotatorFunc func(v float64, decimals int) string

// Notation implements NotatorI.
func (inst NotatorFunc) Notation(grain int, most float64) (notation Notation, score float64) {
	return Notation{Kind: NotationKindFunc, Decimals: clampDecimals(-grain), fn: inst}, notationScorePlain
}
