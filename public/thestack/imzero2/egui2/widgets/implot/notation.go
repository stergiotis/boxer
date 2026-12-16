package implot

import (
	"math"
	"reflect"
	"slices"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// SetupAxisNotation says how the numbers of an axis are written: its tick
// labels, and with them the hover readout, TagX/TagY and the values beside
// line names. The plot's values are in the unit itself — hertz, seconds — and
// the axis takes the prefix of their magnitude:
//
//	p.SetupAxisNotation(implot.AxisX1, finddivisions.UnitsSI("Hz"))   // 868.5 MHz
//	p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsSeconds)    // 250 ms
//	p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsBinary("B")) // 1.5 GiB, ticks round in GiB
//	p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsNone)       // 25000, not 25k
//	p.SetupAxisNotation(implot.AxisY1, finddivisions.NotatorFunc(
//		func(v float64, decimals int) string { … }))                  // a notation of the caller's
//
// A nil notator is the default, UnitsCount: a bare number, in thousands and
// millions from five digits. Labels a caller sets with SetupAxisTicks stay as
// they are, and a ScaleTime axis ignores the call. Per-frame Setup state like
// the scale; it stands in for upstream's SetupAxisFormat.
func (p *Plot) SetupAxisNotation(axis AxisE, notator finddivisions.NotatorI) *Plot {
	if p.warnIfLocked("SetupAxisNotation") {
		return p
	}
	if axis == AxisY1 {
		p.st.y.notator = notator
	} else {
		p.st.x.notator = notator
	}
	return p
}

// notation is the axis's notator with the default filled in.
func (ax *axisState) notation() (notator finddivisions.NotatorI) {
	if ax.notator == nil {
		return finddivisions.UnitsCount
	}
	return ax.notator
}

// standalone is how the axis writes a value v that is not read against its
// ticks: in the unit of its own magnitude, with sig significant digits.
func (ax *axisState) standalone(v float64, sig int) (form finddivisions.Notation) {
	notator := ax.notation()
	if units, ok := notator.(finddivisions.Units); ok {
		return units.Each(sig)
	}
	grain := 0
	if av := math.Abs(v); av > 0 && !math.IsInf(av, 0) {
		grain = int(math.Floor(math.Log10(av)+1e-9)) - sig + 1
	}
	form, _ = notator.Notation(grain, math.Abs(v))
	return
}

// sameNotator reports whether a layout made with a still serves b. A caller
// states its notation every frame, so equal families have to be recognised.
// Two functions cannot be compared and count as different: such an axis is
// laid out each frame.
func sameNotator(a, b finddivisions.NotatorI) (same bool) {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if ua, ok := a.(finddivisions.Units); ok {
		ub, isUnits := b.(finddivisions.Units)
		return isUnits && ua.Symbol == ub.Symbol && ua.Sep == ub.Sep && ua.From == ub.From && ua.Binary == ub.Binary &&
			slices.Equal(ua.Up, ub.Up) && slices.Equal(ua.Down, ub.Down)
	}
	return reflect.TypeOf(a) == reflect.TypeOf(b) && reflect.ValueOf(a).Comparable() && a == b
}
