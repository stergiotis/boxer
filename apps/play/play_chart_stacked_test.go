package play

import (
	"math"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for the Stacked mark (ADR-0172 §SD4, update of 2026-12-07) and for a
// notebook cell's chart_opts row.

func stackedRecord(t *testing.T) (schema *arrow.Schema, rec arrow.RecordBatch) {
	t.Helper()
	schema = arrow.NewSchema([]arrow.Field{
		{Name: chartColX, Type: arrow.BinaryTypes.String},
		{Name: "up", Type: arrow.PrimitiveTypes.Float64},
		{Name: "down", Type: arrow.PrimitiveTypes.Float64},
		{Name: "more", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec = chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"a", "b", "c"}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{1, 2, 3}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{-4, 0, 5}, []bool{true, false, true})
		b.Field(3).(*array.Float64Builder).AppendValues([]float64{10, 20, 30}, nil)
	})
	return
}

// Stacked is offered after Bar from two series on, and only then.
func TestChartStackedIsOfferedFromTwoSeries(t *testing.T) {
	schema, rec := stackedRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	assert.Equal(t, []chartMarkE{chartMarkBar, chartMarkStacked, chartMarkLine, chartMarkScatter}, d.availableMarks())
	assert.Equal(t, chartMarkBar, d.activeMark(), "bars stay the default")

	d.lanes = d.lanes[:1]
	assert.NotContains(t, d.availableMarks(), chartMarkStacked, "one series has nothing to stack on")

	m, ok := chartMarkByName("Stacked")
	require.True(t, ok)
	assert.Equal(t, chartMarkStacked, m)
}

// Each x is one bar; positive values stack upward from zero, negative ones
// downward, a NULL draws nothing and does not move the stack.
func TestChartStackedLayout(t *testing.T) {
	schema, rec := stackedRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	assert.Equal(t, []float64{0, 1, 2}, d.stackPos)
	require.Len(t, d.stackVals, 3)
	assert.Equal(t, []float64{1, 2, 3}, d.stackVals[0])
	assert.Equal(t, -4.0, d.stackVals[1][0])
	assert.True(t, math.IsNaN(d.stackVals[1][1]), "a NULL is no segment")
	assert.Equal(t, 5.0, d.stackVals[1][2])

	// Segment tops: up 1 | down -4 (its own stack below zero) | more 1+10.
	assert.Equal(t, 1.0, d.lanes[0].stackYs[0])
	assert.Equal(t, -4.0, d.lanes[1].stackYs[0])
	assert.Equal(t, 11.0, d.lanes[2].stackYs[0])
	assert.True(t, math.IsNaN(d.lanes[1].stackYs[1]))
	assert.Equal(t, 22.0, d.lanes[2].stackYs[1], "the NULL leaves the stack where it was")
	assert.Equal(t, 38.0, d.lanes[2].stackYs[2])

	assert.Equal(t, 38.0, d.stackHi)
	assert.Equal(t, -4.0, d.stackLo)
}

// The hit test and the selection echo use the top of a segment, so a click on
// the upper layer of a bar picks that layer's row.
func TestChartStackedNearestRow(t *testing.T) {
	schema, rec := stackedRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	d.mark, d.markSet = chartMarkStacked, true
	row, ok := d.nearestRow(2, 38, 3, 50)
	require.True(t, ok)
	assert.Equal(t, int64(2), row)
	x, y := d.lanes[2].pointAt(2, chartMarkStacked)
	assert.Equal(t, 2.0, x, "a stack is not dodged")
	assert.Equal(t, 38.0, y)
}

// A stack has no log reading, whatever the reader checked.
func TestChartStackedHasNoLogAxis(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: chartColX, Type: arrow.BinaryTypes.String},
		{Name: "a", Type: arrow.PrimitiveTypes.Float64},
		{Name: "b", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"p", "q"}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{1, 10}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{100, 1000}, nil)
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	require.True(t, d.logOK)
	d.logScale, d.logSet = true, true
	assert.True(t, d.logActive())
	d.mark, d.markSet = chartMarkStacked, true
	assert.False(t, d.logActive())
}

// chart_opts names the default mark; the reader's pick still wins, and a name
// that is no mark is said, not guessed at.
func TestChartOptsSetsTheDefaultMark(t *testing.T) {
	schema, rec := stackedRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)

	optsSchema := arrow.NewSchema([]arrow.Field{{Name: "mark", Type: arrow.BinaryTypes.String}}, nil)
	claim, reason := chartPanel{driver: d}.AcceptForChannel(chChartOpts, optsSchema, nil)
	require.Empty(t, reason)
	oc := claim.(chartOptsClaim)
	assert.Equal(t, 0, oc.markCol)

	opts := chartRecord(t, optsSchema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"stacked"}, nil)
	})
	defer opts.Release()
	d.readOpts(opts, oc)
	assert.Equal(t, chartMarkStacked, d.activeMark())

	d.mark, d.markSet = chartMarkLine, true
	assert.Equal(t, chartMarkLine, d.activeMark(), "the reader's pick wins")
	d.markSet = false

	bad := chartRecord(t, optsSchema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"pie"}, nil)
	})
	defer bad.Release()
	d.readOpts(bad, oc)
	assert.Equal(t, chartMarkBar, d.activeMark())
	assert.Contains(t, d.statusLine(), "`chart_opts.mark` \"pie\" is not a mark")

	// A row without `mark` is accepted and changes nothing.
	other := arrow.NewSchema([]arrow.Field{{Name: "height", Type: arrow.PrimitiveTypes.Int64}}, nil)
	claim, reason = chartPanel{driver: d}.AcceptForChannel(chChartOpts, other, nil)
	require.Empty(t, reason)
	assert.Equal(t, -1, claim.(chartOptsClaim).markCol)
}
