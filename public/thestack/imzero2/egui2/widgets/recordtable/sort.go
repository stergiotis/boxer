package recordtable

import (
	"bytes"
	"math"
	"sort"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
)

// The header-click sort is a **view permutation over the record the host
// already holds**, not a re-issued query: it costs no round trip, it works on
// a result whose query cannot be re-run, and it leaves the record itself — and
// therefore every other pane's idea of what row 7 is — untouched. Row identity
// stays the record's own index, so a selection (a cursor into the record)
// keeps agreeing with the grid after a sort; only the drawing order moves.
//
// Clicking cycles ascending → descending → unsorted. The third state matters
// for a query result: it usually arrives in a deliberate ORDER BY, and
// without a way back the user cannot recover it short of re-running. A list
// with no order of its own worth returning to (a process table) sets
// NoUnsorted and flips between the two directions instead.

// SortState is a grid's sort: which Arrow column, which direction, and the
// cached permutation for the record it was computed over. The cache is keyed
// on the record pointer, so a new result resets the order without resetting
// the user's chosen column.
//
// The zero value is "unsorted" — hence Active rather than a sentinel column
// index, so a host that never initialises the field draws its rows in record
// order. A host may set Active, Col and Desc directly (play restores them from
// an agent's set_table_options); the cache notices on the next OrderFor.
type SortState struct {
	Active bool
	Col    int // Arrow column index, meaningful only while Active
	Desc   bool
	// NoUnsorted drops the cycle's third state: a click on the sorted
	// column flips its direction rather than returning to record order.
	NoUnsorted bool

	forRec    arrow.RecordBatch
	forActive bool
	forCol    int
	forDesc   bool
	// order maps display position → record row; inv is its inverse, so the
	// selected record row can be highlighted at its displayed position.
	order []int64
	inv   []int64
}

// Clicked advances the cycle for col: a new column starts ascending, the
// sorted column goes descending, then back to unsorted.
func (inst *SortState) Clicked(col int) {
	inst.ClickedFrom(col, false)
}

// ClickedFrom advances the cycle for col with the column's first direction:
// a new column starts descending when descFirst, the sorted column takes the
// other direction, and a second click from there returns to unsorted — or,
// with NoUnsorted, flips back.
func (inst *SortState) ClickedFrom(col int, descFirst bool) {
	switch {
	case !inst.Active || inst.Col != col:
		inst.Active, inst.Col, inst.Desc = true, col, descFirst
	case inst.Desc == descFirst || inst.NoUnsorted:
		inst.Desc = !inst.Desc
	default:
		inst.Active, inst.Desc = false, false
	}
}

// Apply applies a grid frame's header click, if it had one, with the clicked
// column's Column.DescFirst. A host that routes the click elsewhere first
// reads Result.SortClicked instead.
func (inst *SortState) Apply(res Result) {
	if res.SortClicked >= 0 {
		inst.ClickedFrom(res.SortClicked, res.sortDescFirst)
	}
}

// Glyph is the header suffix marking the sorted column.
func (inst *SortState) Glyph(col int) (s string) {
	if !inst.Active || inst.Col != col {
		return
	}
	if inst.Desc {
		return " ▼"
	}
	return " ▲"
}

// OrderFor returns the display→record permutation for the first n rows of rec,
// or nil when the rows are drawn in record order (no sort, or a column the
// record does not have). Recomputed only when the record or the sort changes;
// the slice is the state's own and valid until the next OrderFor.
func (inst *SortState) OrderFor(rec arrow.RecordBatch, n int64) (order []int64) {
	if rec != nil {
		n = min(n, rec.NumRows())
	}
	if rec == nil || !inst.Active || inst.Col < 0 || inst.Col >= int(rec.NumCols()) || n <= 0 {
		return nil
	}
	if inst.forRec == rec && inst.forActive && inst.forCol == inst.Col &&
		inst.forDesc == inst.Desc && int64(len(inst.order)) == n {
		return inst.order
	}
	order = make([]int64, n)
	for i := range order {
		order[i] = int64(i)
	}
	col := rec.Column(inst.Col)
	// Stable, so rows that tie keep the order the query gave them — the
	// sort refines the result's order rather than replacing it.
	sort.SliceStable(order, func(a, b int) bool {
		cmp := compareCells(col, order[a], order[b])
		if inst.Desc {
			return cmp > 0
		}
		return cmp < 0
	})
	inv := make([]int64, n)
	for pos, row := range order {
		inv[row] = int64(pos)
	}
	inst.forRec, inst.forActive, inst.forCol, inst.forDesc = rec, true, inst.Col, inst.Desc
	inst.order, inst.inv = order, inv
	return order
}

// RowAt maps a display position to the record row drawn there.
func (inst *SortState) RowAt(order []int64, pos int64) (row int64) {
	if order == nil || pos < 0 || pos >= int64(len(order)) {
		return pos
	}
	return order[pos]
}

// DisplayPos maps a record row to where it is drawn, so a selection made
// before a sort stays highlighted on the right line after it. order must be
// the one OrderFor last returned.
func (inst *SortState) DisplayPos(order []int64, row int64) (pos int64) {
	if order == nil || row < 0 || row >= int64(len(inst.inv)) {
		return row
	}
	return inst.inv[row]
}

// derefCell unwraps any dictionary layers on col at row, reporting isNull when
// either an index slot or its referenced dictionary value is null.
func derefCell(col arrow.Array, row int) (arr arrow.Array, idx int, isNull bool) {
	for {
		if col == nil || row < 0 || row >= col.Len() || col.IsNull(row) {
			return nil, 0, true
		}
		d, isDict := col.(*array.Dictionary)
		if !isDict {
			return col, row, false
		}
		row = d.GetValueIndex(row)
		col = d.Dictionary()
	}
}

// compareCells orders two rows of one Arrow column: -1, 0 or +1.
//
// Nulls sort last in ascending order (and, since descending negates the
// comparison, first in descending) — the simple rule, chosen over ClickHouse's
// NULLS LAST default matching in both directions because this is a view
// permutation, not a query, and a user re-reading the same list top-to-bottom
// should see the reverse of what they just saw. Floating-point NaNs sort
// immediately before nulls so they tie only with other NaNs and preserve a
// strict weak ordering.
//
// Numeric and decimal columns compare numerically, strings lexicographically,
// binary slices bytewise (matching their hex rendering), and dictionaries by
// their unwrapped values; anything else falls back to its rendered text.
func compareCells(col arrow.Array, a, b int64) (cmp int) {
	arrA, ia, an := derefCell(col, int(a))
	_, ib, bn := derefCell(col, int(b))
	switch {
	case an && bn:
		return 0
	case an:
		return 1
	case bn:
		return -1
	case ia == ib:
		return 0
	}
	switch v := arrA.(type) {
	case *array.String:
		return strings.Compare(v.Value(ia), v.Value(ib))
	case *array.LargeString:
		return strings.Compare(v.Value(ia), v.Value(ib))
	case *array.StringView:
		return strings.Compare(v.Value(ia), v.Value(ib))
	case *array.Binary:
		return bytes.Compare(v.Value(ia), v.Value(ib))
	case *array.LargeBinary:
		return bytes.Compare(v.Value(ia), v.Value(ib))
	case *array.BinaryView:
		return bytes.Compare(v.Value(ia), v.Value(ib))
	case *array.FixedSizeBinary:
		return bytes.Compare(v.Value(ia), v.Value(ib))
	case *array.Boolean:
		return compareOrdered(boolOrd(v.Value(ia)), boolOrd(v.Value(ib)))
	case *array.Int8:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Int16:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Int32:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Int64:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Uint8:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Uint16:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Uint32:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Uint64:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Float16:
		return compareFloat(float64(v.Value(ia).Float32()), float64(v.Value(ib).Float32()))
	case *array.Float32:
		return compareFloat(float64(v.Value(ia)), float64(v.Value(ib)))
	case *array.Float64:
		return compareFloat(v.Value(ia), v.Value(ib))
	case *array.Decimal32:
		return v.Value(ia).Cmp(v.Value(ib))
	case *array.Decimal64:
		return v.Value(ia).Cmp(v.Value(ib))
	case *array.Decimal128:
		return v.Value(ia).Cmp(v.Value(ib))
	case *array.Decimal256:
		return v.Value(ia).Cmp(v.Value(ib))
	case *array.Date32:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Date64:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Time32:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Time64:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Timestamp:
		return compareOrdered(v.Value(ia), v.Value(ib))
	case *array.Duration:
		return compareOrdered(v.Value(ia), v.Value(ib))
	}
	return strings.Compare(arrA.ValueStr(ia), arrA.ValueStr(ib))
}

type ordered interface {
	~int8 | ~int16 | ~int32 | ~int64 | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

func compareOrdered[T ordered](a, b T) (cmp int) {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func compareFloat(a, b float64) (cmp int) {
	na, nb := math.IsNaN(a), math.IsNaN(b)
	switch {
	case na && nb:
		return 0
	case na:
		return 1
	case nb:
		return -1
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func boolOrd(b bool) (n uint8) {
	if b {
		return 1
	}
	return 0
}
