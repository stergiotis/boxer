package notebookview

import (
	"math"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func heatRecord(t *testing.T, schema *arrow.Schema, fill func(b *array.RecordBuilder)) arrow.RecordBatch {
	t.Helper()
	b := array.NewRecordBuilder(memory.NewGoAllocator(), schema)
	defer b.Release()
	fill(b)
	return b.NewRecordBatch()
}

func TestHeatOfReadsTheSetting(t *testing.T) {
	opts := heatRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "heat", Type: arrow.BinaryTypes.String},
		{Name: "heat_max", Type: arrow.PrimitiveTypes.Int64},
		{Name: "height", Type: arrow.PrimitiveTypes.Int64},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).Append(" wind, blind ,")
		b.Field(1).(*array.Int64Builder).Append(100)
		b.Field(2).(*array.Int64Builder).Append(300)
	})
	defer opts.Release()
	spec, ok := heatOf(&mdnotebook.Result{Members: []mdnotebook.Member{{Name: CellOptsMember, Record: opts}}})
	require.True(t, ok)
	assert.Equal(t, []string{"wind", "blind"}, spec.cols)
	assert.True(t, spec.hiSet)
	assert.Equal(t, 100.0, spec.hi)
	assert.False(t, spec.loSet)

	_, ok = heatOf(&mdnotebook.Result{})
	assert.False(t, ok, "no settings member, no heat")
}

func TestApplyHeatTintsOnlyTheNamedColumns(t *testing.T) {
	rec := heatRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "model", Type: arrow.BinaryTypes.String},
		{Name: "wind", Type: arrow.PrimitiveTypes.Float64, Nullable: true},
		{Name: "blind", Type: arrow.PrimitiveTypes.Float64},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"a", "b"}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{0, 50}, []bool{true, false})
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{100, 25}, nil)
	})
	defer rec.Release()
	cols := []recordtable.Column{{Arrow: 0}, {Arrow: 1}, {Arrow: 2}}
	missing := applyHeat(cols, rec, heatSpec{cols: []string{"wind", "blind", "absent"}})
	assert.Equal(t, []string{"absent"}, missing, "a name no shown column carries is returned")

	assert.Nil(t, cols[0].Cell, "an unnamed column keeps the grid's own cell")
	low, high := cols[1].Cell(0), cols[2].Cell(0)
	assert.True(t, low.Filled)
	assert.True(t, high.Filled)
	assert.Equal(t, heatTint(0), low.Fill, "one scale over both columns: 0 is its bottom")
	assert.Equal(t, heatTint(1), high.Fill, "and 100 its top")
	assert.Equal(t, "100", high.Text)
	assert.False(t, cols[1].Cell(1).Filled, "a NULL is not tinted")
}

func TestHeatShareClamps(t *testing.T) {
	assert.Equal(t, float32(0), heatShare(-5, 0, 100))
	assert.Equal(t, float32(1), heatShare(150, 0, 100))
	assert.Equal(t, float32(0.5), heatShare(50, 0, 100))
	assert.Equal(t, float32(1), heatShare(3, 3, 3), "a scale with no width")
}

func TestApplyHeatKeepsAGlossCellAndMatchesItsHeader(t *testing.T) {
	rec := heatRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "p99@gloss/duration;unit=ms", Type: arrow.PrimitiveTypes.Float64},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{10, 20}, nil)
	})
	defer rec.Release()
	glossed := func(row int64) recordtable.Cell {
		return recordtable.Cell{Text: "glossed", Tone: color.Hex(0x112233ff), Toned: true}
	}
	cols := []recordtable.Column{{Arrow: 0, Header: "p99", Cell: glossed}}
	missing := applyHeat(cols, rec, heatSpec{cols: []string{"p99"}})
	assert.Empty(t, missing, "a glossed column is named by its header")
	cell := cols[0].Cell(1)
	assert.Equal(t, "glossed", cell.Text, "the gloss's text stays")
	assert.Equal(t, color.Hex(0x112233ff), cell.Tone, "and its tone")
	assert.True(t, cell.Toned)
	assert.True(t, cell.Filled)
	assert.Equal(t, heatTint(1), cell.Fill)
}

func TestApplyHeatLeavesInfinityOutOfTheScale(t *testing.T) {
	rec := heatRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "v", Type: arrow.PrimitiveTypes.Float64},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{0, 50, math.Inf(1)}, nil)
	})
	defer rec.Release()
	cols := []recordtable.Column{{Arrow: 0}}
	applyHeat(cols, rec, heatSpec{cols: []string{"v"}})
	assert.Equal(t, heatTint(1), cols[0].Cell(1).Fill, "the largest finite value tops the scale")
	assert.Equal(t, heatTint(1), cols[0].Cell(2).Fill, "+Inf takes the top end")
}

func TestHeatOfReportsAFaultySetting(t *testing.T) {
	opts := heatRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "heat", Type: arrow.PrimitiveTypes.Int64},
		{Name: "heat_min", Type: arrow.BinaryTypes.String},
		{Name: "heat_max", Type: arrow.PrimitiveTypes.Int64},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.Int64Builder).Append(1)
		b.Field(1).(*array.StringBuilder).Append("0")
		b.Field(2).(*array.Int64Builder).Append(100)
	})
	defer opts.Release()
	spec, ok := heatOf(&mdnotebook.Result{Members: []mdnotebook.Member{{Name: CellOptsMember, Record: opts}}})
	assert.True(t, ok, "a faulty setting is reported even when it names no column")
	assert.Len(t, spec.problems, 2)

	inverted := heatRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "heat", Type: arrow.BinaryTypes.String},
		{Name: "heat_min", Type: arrow.PrimitiveTypes.Int64},
		{Name: "heat_max", Type: arrow.PrimitiveTypes.Int64},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).Append("v")
		b.Field(1).(*array.Int64Builder).Append(100)
		b.Field(2).(*array.Int64Builder).Append(0)
	})
	defer inverted.Release()
	spec, _ = heatOf(&mdnotebook.Result{Members: []mdnotebook.Member{{Name: CellOptsMember, Record: inverted}}})
	require.Len(t, spec.problems, 1)
	assert.Contains(t, spec.problems[0], "not above heat_min")
}

func TestHeatShareEdgeCasesAndDedup(t *testing.T) {
	assert.Equal(t, float32(0), heatShare(1, 3, 3), "below degenerate scale is 0")
	assert.Equal(t, float32(0), heatShare(math.Inf(-1), 0, 100), "-Inf is 0")
	assert.Equal(t, float32(1), heatShare(math.Inf(1), 0, 100), "+Inf is 1")

	opts := heatRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "heat", Type: arrow.BinaryTypes.LargeString},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.LargeStringBuilder).Append("v, v")
	})
	defer opts.Release()
	spec, ok := heatOf(&mdnotebook.Result{Members: []mdnotebook.Member{{Name: CellOptsMember, Record: opts}}})
	require.True(t, ok)
	assert.Empty(t, spec.problems)
	assert.Equal(t, []string{"v"}, spec.cols, "duplicate column names should be deduplicated")
}
