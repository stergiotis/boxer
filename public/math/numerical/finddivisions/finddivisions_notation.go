package finddivisions

import (
	"math"
	"strconv"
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
	// Scale is a further divisor, the power of 1024 of a binary prefix. Zero
	// is none.
	Scale float64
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

// UnitSize is the value that is written as 1: 1e6 for an axis in millions,
// 1048576 for one in MiB, 1 for plain digits.
func (inst Notation) UnitSize() (size float64) {
	size = 1
	if inst.Kind == NotationKindUnit || inst.Kind == NotationKindExponent {
		size = math.Pow10(inst.Exp)
	}
	if inst.Scale > 0 {
		size *= inst.Scale
	}
	return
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
	if inst.Scale > 0 {
		v /= inst.Scale
	}
	switch inst.Kind {
	case NotationKindFunc:
		if inst.fn != nil {
			return inst.fn(v, decimals)
		}
	case NotationKindEach:
		return inst.units.standalone(v, max(inst.sig+extra, 1))
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'g', -1, 64) + inst.Suffix
	}
	if v == 0 {
		return "0" + inst.ZeroSuffix
	}
	switch inst.Kind {
	case NotationKindUnit:
		return fixedDecimals(scale10(v, -inst.Exp), decimals) + inst.Suffix
	case NotationKindExponent:
		return fixedDecimals(scale10(v, -inst.Exp), decimals) + "e" + strconv.Itoa(inst.Exp) + inst.Suffix
	}
	return fixedDecimals(v, decimals) + inst.Suffix
}

// Value writes a value read off the axis rather than one of its ticks: with at
// least extra decimals beyond a tick's, with more where sig significant digits
// need them, and without trailing zeros. On NotationKindEach it writes sig
// significant digits.
func (inst Notation) Value(v float64, extra int, sig int) (text string) {
	switch inst.Kind {
	case NotationKindEach:
		return inst.units.standalone(v, max(sig, 1))
	case NotationKindFunc:
		return inst.TextMore(v, extra)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'g', -1, 64) + inst.Suffix
	}
	if inst.Scale > 0 {
		v /= inst.Scale
	}
	exp := 0
	if inst.Kind != NotationKindPlain {
		exp = inst.Exp
	}
	x := scale10(v, -exp)
	decimals := inst.Decimals + extra
	if x != 0 {
		decimals = max(decimals, sig-1-exponentOf(math.Abs(x)))
	}
	digits := trimTrailingZeros(fixedDecimals(x, clampDecimals(decimals)))
	if digits == "0" {
		return "0" + inst.ZeroSuffix
	}
	if inst.Kind == NotationKindExponent {
		digits += "e" + strconv.Itoa(exp)
	}
	return digits + inst.Suffix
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
// not. Exponents beyond ±308 are applied in two steps so subnormals do not
// overflow math.Pow(10, e) to +Inf.
func scale10(v float64, e int) (scaled float64) {
	switch {
	case e == 0:
		return v
	case e > 0 && e <= 22:
		return v * math.Pow10(e)
	case e < 0 && e >= -22:
		return v / math.Pow10(-e)
	case e > 308:
		return (v * 1e200) * math.Pow(10, float64(e-200))
	case e < -308:
		return (v * 1e-200) * math.Pow(10, float64(e+200))
	}
	return v * math.Pow(10, float64(e))
}

// exponentOf is the power of ten of av's leading digit: the e with
// 10^e ≤ av < 10^(e+1). math.Log10 alone is one off at some exact powers
// (it returns 2.9999999999999996 for 1000), so the result is checked against
// the powers themselves. Far from one math.Pow10 is itself rounded, and a
// value that close to a power counts as the power.
func exponentOf(av float64) (e int) {
	if !(av > 0) || math.IsInf(av, 0) {
		return 0
	}
	if av < 0x1p-1022 {
		var buf [32]byte
		b := strconv.AppendFloat(buf[:0], av, 'e', -1, 64)
		for i := len(b) - 1; i >= 0; i-- {
			if b[i] == 'e' {
				if parsed, err := strconv.Atoi(string(b[i+1:])); err == nil {
					return parsed
				}
				break
			}
		}
		return exponentOf(av*1e200) - 200
	}
	e = int(math.Floor(math.Log10(av)))
	if (e < -22 || e > 22) && av <= math.MaxFloat64/(1+1e-15) {
		av *= 1 + 1e-15
	}
	if e < 308 && math.Pow10(e+1) <= av {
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
	// Binary makes Up the prefixes of 1024, 1024^2 and so on, each taken from
	// its own magnitude; From and Down are not used.
	Binary bool
}

var (
	// UnitsNone writes plain digits.
	UnitsNone = Units{}
	// UnitsCount writes a bare number, and from five digits a number of
	// thousands, millions and so on: "250k", "1.5M". Four digits are read at
	// a glance, and are what a year has; five without a separator are
	// counted.
	UnitsCount = Units{Up: []string{"k", "M", "G", "T"}, From: 1e4}
	// UnitsSeconds is a duration in seconds and their parts: "2.5 s",
	// "250 ms". Nobody counts in thousands of seconds, so it has no prefix
	// upwards.
	UnitsSeconds = Units{Symbol: "s", Sep: " ", Down: []string{"m", "µ", "n"}}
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

// UnitsBinary is the family of a unit counted in powers of 1024, with the IEC
// prefixes from Ki to Ei: "1.5 GiB" for "B", "250 KiB/s" for "B/s". Values are
// in the unit itself.
//
// The ticks of Viewport are round in the prefix the axis is written in: 200,
// 400 and 600 MiB, or 0.5, 1 and 1.5 GiB. ViewportLog10 places its ticks at
// powers of ten on a view of a decade or more, which are not round in this
// family.
func UnitsBinary(symbol string) (units Units) {
	return Units{Symbol: symbol, Sep: " ", Up: []string{"Ki", "Mi", "Gi", "Ti", "Pi", "Ei"}, Binary: true}
}

// binaryPrefix is the prefix of a magnitude of most in a binary family and
// the power of 1024 it stands for: "" and 1 below 1024.
func (inst Units) binaryPrefix(most float64) (scale float64, prefix string) {
	scale = 1
	for _, up := range inst.Up {
		if !(most >= scale*1024) {
			break
		}
		scale *= 1024
		prefix = up
	}
	return
}

// inPrefix is how values of a magnitude of most are laid out in the family: as
// plain numbers of units of the size scale. A notation made by plain has to be
// given the scale to write the values themselves.
func (inst Units) inPrefix(most float64) (plain Units, scale float64) {
	scale, prefix := inst.binaryPrefix(most)
	return Units{Symbol: prefix + inst.Symbol, Sep: inst.Sep}, scale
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
	if inst.Binary {
		plain, scale := inst.inPrefix(most)
		// A power of ten is no round part of the prefix; this is enough
		// decimals to tell two values that far apart.
		notation, score = plain.Notation(grain-int(math.Ceil(math.Log10(scale))), most/scale)
		notation.Scale = scale
		return
	}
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
// magnitude, without trailing zeros. The value is rounded before its unit is
// chosen, so that a rounding that carries into the next unit is written in
// it: 999.96k is 1M.
func (inst Units) standalone(v float64, sig int) (text string) {
	tail := ""
	if inst.Symbol != "" {
		tail = inst.Sep + inst.Symbol
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'g', -1, 64) + tail
	}
	if inst.Binary {
		plain, scale := inst.inPrefix(math.Abs(v))
		x := v / scale
		// Rounding may carry into the next prefix: 1023.99 KiB is 1 MiB.
		if unit := math.Pow10(exponentOf(max(math.Abs(x), 1e-300)) - sig + 1); unit > 0 && math.Round(math.Abs(x)/unit)*unit >= 1024 && sig >= 4 {
			plain, scale = inst.inPrefix(scale * 1024)
			x = v / scale
		}
		return plain.standalone(x, sig)
	}
	if rounded, err := strconv.ParseFloat(strconv.FormatFloat(v, 'e', sig-1, 64), 64); err == nil {
		v = rounded
	}
	if v == 0 {
		return "0" + tail
	}
	exp, prefix, kind := inst.unitOf(math.Abs(v))
	x := scale10(v, -exp)
	digits := trimTrailingZeros(fixedDecimals(x, max(sig-1-exponentOf(math.Abs(x)), 0)))
	switch kind {
	case NotationKindUnit:
		return digits + inst.Sep + prefix + inst.Symbol
	case NotationKindExponent:
		digits += "e" + strconv.Itoa(exp)
	}
	return digits + tail
}

// NotatorFunc is the NotatorI of a caller that writes its own labels: a
// percentage, a currency, a unit this package has no family for. It is called
// with the value and the decimals the axis's step needs.
type NotatorFunc func(v float64, decimals int) string

// Notation implements NotatorI.
func (inst NotatorFunc) Notation(grain int, most float64) (notation Notation, score float64) {
	return Notation{Kind: NotationKindFunc, Decimals: clampDecimals(-grain), fn: inst}, notationScorePlain
}
