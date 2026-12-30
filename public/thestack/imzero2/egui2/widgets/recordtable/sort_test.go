package recordtable

import (
	"math"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/decimal128"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sortRec builds a record with a nullable string column and an int column, so
// one fixture covers the text, numeric and null orderings.
func sortRec(t *testing.T, names []string, nulls []bool, nums []int64) arrow.RecordBatch {
	t.Helper()
	mem := memory.NewGoAllocator()
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "name", Type: arrow.BinaryTypes.String, Nullable: true},
		{Name: "n", Type: arrow.PrimitiveTypes.Int64},
	}, nil)
	sb := array.NewStringBuilder(mem)
	nb := array.NewInt64Builder(mem)
	for i := range names {
		if nulls[i] {
			sb.AppendNull()
		} else {
			sb.Append(names[i])
		}
		nb.Append(nums[i])
	}
	sa, na := sb.NewArray(), nb.NewArray()
	rec := array.NewRecordBatch(schema, []arrow.Array{sa, na}, int64(len(names)))
	sb.Release()
	nb.Release()
	sa.Release()
	na.Release()
	return rec
}

// A fresh SortState draws rows in record order: the zero value must be
// "unsorted", not "sorted by column 0".
func TestSortZeroValueIsUnsorted(t *testing.T) {
	rec := sortRec(t, []string{"b", "a"}, []bool{false, false}, []int64{1, 2})
	defer rec.Release()
	var s SortState
	assert.Nil(t, s.OrderFor(rec, rec.NumRows()))
	assert.Equal(t, int64(3), s.RowAt(nil, 3), "identity without a permutation")
	assert.Equal(t, "", s.Glyph(0))
}

// Clicking cycles ascending → descending → unsorted; clicking a different
// column starts that column ascending.
func TestSortClickCycle(t *testing.T) {
	var s SortState
	s.Clicked(2)
	assert.True(t, s.Active)
	assert.Equal(t, 2, s.Col)
	assert.False(t, s.Desc)
	assert.Equal(t, " ▲", s.Glyph(2))

	s.Clicked(2)
	assert.True(t, s.Desc)
	assert.Equal(t, " ▼", s.Glyph(2))

	s.Clicked(2)
	assert.False(t, s.Active, "the third click restores the result's own order")
	assert.Equal(t, "", s.Glyph(2))

	s.Clicked(2)
	s.Clicked(5)
	assert.Equal(t, 5, s.Col)
	assert.False(t, s.Desc, "a new column starts ascending")
	assert.Equal(t, "", s.Glyph(2), "only the sorted column is marked")
}

func TestSortOrdersTextAndNumbers(t *testing.T) {
	rec := sortRec(t,
		[]string{"pear", "apple", "fig"}, []bool{false, false, false},
		[]int64{30, 10, 20})
	defer rec.Release()

	var s SortState
	s.Clicked(0)
	assert.Equal(t, []int64{1, 2, 0}, s.OrderFor(rec, 3), "apple, fig, pear")

	s.Clicked(0)
	assert.Equal(t, []int64{0, 2, 1}, s.OrderFor(rec, 3), "reversed")

	// Numeric columns compare numerically, not as rendered text.
	s.Clicked(1)
	assert.Equal(t, []int64{1, 2, 0}, s.OrderFor(rec, 3), "10, 20, 30")
}

// Numbers must not be compared as strings: "9" > "10" lexicographically.
func TestSortNumericNotLexicographic(t *testing.T) {
	rec := sortRec(t, []string{"a", "b"}, []bool{false, false}, []int64{9, 10})
	defer rec.Release()
	var s SortState
	s.Clicked(1)
	assert.Equal(t, []int64{0, 1}, s.OrderFor(rec, 2))
}

// Ties keep the order the query produced — the sort refines the result's own
// ordering rather than replacing it.
func TestSortIsStable(t *testing.T) {
	rec := sortRec(t,
		[]string{"same", "same", "same"}, []bool{false, false, false},
		[]int64{7, 8, 9})
	defer rec.Release()
	var s SortState
	s.Clicked(0)
	assert.Equal(t, []int64{0, 1, 2}, s.OrderFor(rec, 3))
}

// Nulls sort last ascending; descending is the exact reverse, so re-reading
// the list top-to-bottom shows what the previous click showed, backwards.
func TestSortNullsLastThenReversed(t *testing.T) {
	rec := sortRec(t,
		[]string{"b", "", "a"}, []bool{false, true, false},
		[]int64{1, 2, 3})
	defer rec.Release()

	var s SortState
	s.Clicked(0)
	assert.Equal(t, []int64{2, 0, 1}, s.OrderFor(rec, 3), "a, b, null")
	s.Clicked(0)
	assert.Equal(t, []int64{1, 0, 2}, s.OrderFor(rec, 3), "null, b, a")
}

// The selection is a record row; under a sort it must be highlighted where
// that row is drawn, not on the line with the same index.
func TestSortSelectionFollowsTheRow(t *testing.T) {
	rec := sortRec(t,
		[]string{"pear", "apple", "fig"}, []bool{false, false, false},
		[]int64{30, 10, 20})
	defer rec.Release()

	var s SortState
	s.Clicked(0)
	order := s.OrderFor(rec, 3)
	require.NotNil(t, order)

	// Record row 0 ("pear") is drawn last after sorting by name.
	assert.Equal(t, int64(2), s.DisplayPos(order, 0))
	assert.Equal(t, int64(0), s.RowAt(order, 2))
	// Every position round-trips.
	for pos := range int64(3) {
		assert.Equal(t, pos, s.DisplayPos(order, s.RowAt(order, pos)))
	}
}

// A new result resets the permutation without discarding the chosen column.
func TestSortCacheKeyedOnRecord(t *testing.T) {
	first := sortRec(t, []string{"b", "a"}, []bool{false, false}, []int64{1, 2})
	defer first.Release()
	second := sortRec(t, []string{"a", "b"}, []bool{false, false}, []int64{1, 2})
	defer second.Release()

	var s SortState
	s.Clicked(0)
	assert.Equal(t, []int64{1, 0}, s.OrderFor(first, 2))
	assert.Equal(t, []int64{0, 1}, s.OrderFor(second, 2), "recomputed for the new record")
	assert.True(t, s.Active, "the chosen column survives a new result")
}

// A descending-first column starts at its interesting end; the cycle then
// runs through the other direction back to unsorted.
func TestSortDescFirst(t *testing.T) {
	var s SortState
	s.ClickedFrom(2, true)
	assert.True(t, s.Active)
	assert.True(t, s.Desc, "the first click sorts descending")
	s.ClickedFrom(2, true)
	assert.False(t, s.Desc)
	s.ClickedFrom(2, true)
	assert.False(t, s.Active, "the third click restores record order")
}

// NoUnsorted flips between the two directions and never leaves the column.
func TestSortNoUnsorted(t *testing.T) {
	s := SortState{NoUnsorted: true}
	s.ClickedFrom(1, true)
	for range 3 {
		was := s.Desc
		s.ClickedFrom(1, true)
		assert.True(t, s.Active)
		assert.Equal(t, !was, s.Desc)
	}
	s.Clicked(4)
	assert.Equal(t, 4, s.Col)
	assert.False(t, s.Desc, "a new column starts in its own first direction")
}

// Apply takes the clicked column's first direction from the grid's result,
// and does nothing on a frame without a click.
func TestSortApply(t *testing.T) {
	var s SortState
	s.Apply(Result{SortClicked: -1})
	assert.False(t, s.Active)
	s.Apply(Result{SortClicked: 3, sortDescFirst: true})
	assert.Equal(t, 3, s.Col)
	assert.True(t, s.Desc)
}

func TestSortOrderForClampsRowCount(t *testing.T) {
	rec := sortRec(t, []string{"b", "a"}, []bool{false, false}, []int64{2, 1})
	defer rec.Release()
	var s SortState
	s.Clicked(0)
	assert.Equal(t, []int64{1, 0}, s.OrderFor(rec, 99), "n past NumRows clamps instead of panicking")
	assert.Nil(t, s.OrderFor(rec, 0))
	assert.Nil(t, s.OrderFor(rec, -5))
}

func TestSortFloatNaNInfAndNull(t *testing.T) {
	mem := memory.NewGoAllocator()
	fb := array.NewFloat64Builder(mem)
	defer fb.Release()
	// Rows: 0:NaN, 1:+Inf, 2:-1.5, 3:NULL, 4:NaN, 5:-Inf, 6:0.0
	fb.Append(math.NaN())
	fb.Append(math.Inf(1))
	fb.Append(-1.5)
	fb.AppendNull()
	fb.Append(math.NaN())
	fb.Append(math.Inf(-1))
	fb.Append(0.0)
	arr := fb.NewArray()
	defer arr.Release()

	rec := array.NewRecordBatch(
		arrow.NewSchema([]arrow.Field{{Name: "f", Type: arrow.PrimitiveTypes.Float64, Nullable: true}}, nil),
		[]arrow.Array{arr}, 7,
	)
	defer rec.Release()

	var s SortState
	s.Clicked(0)
	assert.Equal(t, []int64{5, 2, 6, 1, 0, 4, 3}, s.OrderFor(rec, 7), "-Inf, -1.5, 0, +Inf, NaN(0), NaN(4), NULL(3)")
	s.Clicked(0)
	assert.Equal(t, []int64{3, 0, 4, 1, 6, 2, 5}, s.OrderFor(rec, 7), "NULL first, NaNs stably tied, then +Inf..-Inf")
}

func TestSortDictionaryDecimalBinaryAndViews(t *testing.T) {
	mem := memory.NewGoAllocator()

	// Dictionary(Int64) with a null dictionary entry: 10, null-entry, 9, 2
	vb := array.NewInt64Builder(mem)
	defer vb.Release()
	vb.AppendValues([]int64{10, 0, 9, 2}, []bool{true, false, true, true})
	dictVals := vb.NewArray()
	defer dictVals.Release()
	ib := array.NewInt32Builder(mem)
	defer ib.Release()
	ib.AppendValues([]int32{0, 1, 2, 3}, nil)
	indices := ib.NewArray()
	defer indices.Release()
	dt := &arrow.DictionaryType{IndexType: arrow.PrimitiveTypes.Int32, ValueType: arrow.PrimitiveTypes.Int64}
	dictArr := array.NewDictionaryArray(dt, indices, dictVals)
	defer dictArr.Release()

	// Decimal128(10, 2): 100.00, -10.00, -2.00, 20.00 (string sort would invert negatives and widths)
	decType := &arrow.Decimal128Type{Precision: 10, Scale: 2}
	db := array.NewDecimal128Builder(mem, decType)
	defer db.Release()
	for _, v := range []int64{10000, -1000, -200, 2000} {
		db.Append(decimal128.FromI64(v))
	}
	decArr := db.NewArray()
	defer decArr.Release()

	// Binary: 0xff, 0x02, 0x10, 0x02
	bb := array.NewBinaryBuilder(mem, arrow.BinaryTypes.Binary)
	defer bb.Release()
	bb.Append([]byte{0xff})
	bb.Append([]byte{0x02})
	bb.Append([]byte{0x10})
	bb.Append([]byte{0x02})
	binArr := bb.NewArray()
	defer binArr.Release()

	// StringView: "pear", "apple", "fig", "banana"
	svb := array.NewStringViewBuilder(mem)
	defer svb.Release()
	svb.AppendValues([]string{"pear", "apple", "fig", "banana"}, nil)
	svArr := svb.NewArray()
	defer svArr.Release()

	schema := arrow.NewSchema([]arrow.Field{
		{Name: "dict_i64", Type: dt, Nullable: true},
		{Name: "dec", Type: decType},
		{Name: "bin", Type: arrow.BinaryTypes.Binary},
		{Name: "sv", Type: arrow.BinaryTypes.StringView},
	}, nil)
	rec := array.NewRecordBatch(schema, []arrow.Array{dictArr, decArr, binArr, svArr}, 4)
	defer rec.Release()

	var s SortState
	s.Clicked(0)
	assert.Equal(t, []int64{3, 2, 0, 1}, s.OrderFor(rec, 4), "Dictionary(Int64): 2, 9, 10, null-entry")

	s.Clicked(1)
	assert.Equal(t, []int64{1, 2, 3, 0}, s.OrderFor(rec, 4), "Decimal128: -10.00, -2.00, 20.00, 100.00")

	s.Clicked(2)
	assert.Equal(t, []int64{1, 3, 2, 0}, s.OrderFor(rec, 4), "Binary: 0x02(1), 0x02(3), 0x10(2), 0xff(0)")

	s.Clicked(3)
	assert.Equal(t, []int64{1, 3, 2, 0}, s.OrderFor(rec, 4), "StringView: apple, banana, fig, pear")
}

func TestSortNullsLastPinning(t *testing.T) {
	rec := sortRec(t,
		[]string{"b", "", "a"}, []bool{false, true, false},
		[]int64{1, 2, 3})
	defer rec.Release()

	s := SortState{NullsLast: true}
	s.Clicked(0)
	assert.Equal(t, []int64{2, 0, 1}, s.OrderFor(rec, 3), "ascending: a, b, null")
	s.Clicked(0)
	assert.Equal(t, []int64{0, 2, 1}, s.OrderFor(rec, 3), "descending with NullsLast: b, a, null")

	// Flipping NullsLast invalidates the cached permutation.
	s.NullsLast = false
	assert.Equal(t, []int64{1, 0, 2}, s.OrderFor(rec, 3), "descending without NullsLast: null, b, a")

	// Float64 with NaN + Inf + NULL: under NullsLast, both NaNs and NULL stay at
	// the bottom when descending while finite/infinite values reverse.
	mem := memory.NewGoAllocator()
	fb := array.NewFloat64Builder(mem)
	defer fb.Release()
	// 0:NaN, 1:10.0, 2:NULL, 3:-5.0, 4:math.Inf(1), 5:NaN
	fb.Append(math.NaN())
	fb.Append(10.0)
	fb.AppendNull()
	fb.Append(-5.0)
	fb.Append(math.Inf(1))
	fb.Append(math.NaN())
	farr := fb.NewArray()
	defer farr.Release()
	frec := array.NewRecordBatch(
		arrow.NewSchema([]arrow.Field{{Name: "f", Type: arrow.PrimitiveTypes.Float64, Nullable: true}}, nil),
		[]arrow.Array{farr}, 6,
	)
	defer frec.Release()

	sf := SortState{NullsLast: true}
	sf.ClickedFrom(0, true) // descending first
	assert.Equal(t, []int64{4, 1, 3, 0, 5, 2}, sf.OrderFor(frec, 6), "+Inf, 10, -5, NaN(0), NaN(5), NULL(2)")
}
