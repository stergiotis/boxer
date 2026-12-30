package gloss

import (
	"math"
	"strconv"
)

// NumberCell is a cell over a number that is in no column: a sum of one, a
// position on an axis.
type NumberCell float64

var _ CellI = NumberCell(0)

func (inst NumberCell) IsNull() bool     { return false }
func (inst NumberCell) Kind() ValueKindE { return ValueKindNumeric }
func (inst NumberCell) Text() string {
	return strconv.FormatFloat(float64(inst), 'f', -1, 64)
}
func (inst NumberCell) Raw() (raw string, ok bool)    { return "", false }
func (inst NumberCell) Float64() (v float64, ok bool) { return float64(inst), true }

// Int64 and Uint64 read a whole number a float64 holds exactly; a larger one
// has lost digits, and a gloss that wants every digit is not served by it.
func (inst NumberCell) Int64() (v int64, ok bool) {
	f := float64(inst)
	if f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int64(f), true
}

func (inst NumberCell) Uint64() (v uint64, ok bool) {
	i, ok := inst.Int64()
	if !ok || i < 0 {
		return 0, false
	}
	return uint64(i), true
}

// NumberFormat is the gloss's inline face as a function of a number, for a
// chart that draws a glossed column's values and their sums. nil for no
// instance and for one that takes no numbers, which is what a widget reads
// as "no formatter".
func NumberFormat(inst InstanceI) func(v float64) string {
	if inst == nil {
		return nil
	}
	if ok, _ := inst.Accepts(ValueKindNumeric); !ok {
		return nil
	}
	return func(v float64) string { return inst.Inline(NumberCell(v)).Text }
}
