package play

import (
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for `chart_opts.step`: the series it names drawn as step lines.

// stepRecord is two series of points and a running best, out of x order
// and with the best null on the rows after its last change.
func stepRecord(t *testing.T) (schema *arrow.Schema, rec arrow.RecordBatch) {
	schema = arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "open", Type: arrow.PrimitiveTypes.Float64, Nullable: true},
		{Name: "best open", Type: arrow.PrimitiveTypes.Float64, Nullable: true},
	}, nil)
	rec = chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{1, 3, 2, 8}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{10, 30, 20, 25}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{10, 30, 0, 0}, []bool{true, true, false, false})
	})
	return
}

// stepOpts is a chart_opts row naming the step series.
func stepOpts(t *testing.T, step string) (rec arrow.RecordBatch, oc chartOptsClaim) {
	schema := arrow.NewSchema([]arrow.Field{{Name: "step", Type: arrow.BinaryTypes.String}}, nil)
	rec = chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).Append(step)
	})
	claim, reason := chartPanel{}.AcceptForChannel(chChartOpts, schema, nil)
	require.Empty(t, reason)
	return rec, claim.(chartOptsClaim)
}

func TestChartStepNamesItsSeries(t *testing.T) {
	schema, rec := stepRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	opts, oc := stepOpts(t, " best open , nope,")
	defer opts.Release()
	assert.Equal(t, 0, oc.stepCol)
	d.readOpts(opts, oc)
	assert.Equal(t, []string{"best open", "nope"}, d.optsStep, "names are trimmed and an empty one dropped")

	for _, m := range []chartMarkE{chartMarkLine, chartMarkScatter} {
		assert.False(t, d.laneStepped(0, m), "open is not named")
		assert.True(t, d.laneStepped(1, m), "best open is, under %v", m)
	}
	assert.False(t, d.laneStepped(1, chartMarkBar), "a bar mark draws it as a bar")
	assert.Equal(t, []string{"nope"}, d.stepUnmatched())
	assert.Contains(t, d.statusLine(), "`chart_opts.step` names no series \"nope\"")
	d.mark, d.markSet = chartMarkBar, true
	assert.Contains(t, d.statusLine(), "draws step lines only under line and scatter")
}

func TestChartStepLineHoldsThroughNullsToTheLastX(t *testing.T) {
	schema, rec := stepRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	xs, ys := d.stepLine(&d.lanes[1])
	assert.Equal(t, []float64{1, 3, 8}, xs, "sorted by x, the nulls left out, carried on to the chart's last x")
	assert.Equal(t, []float64{10, 30, 30}, ys)
	xs2, _ := d.stepLine(&d.lanes[1])
	assert.Same(t, &xs[0], &xs2[0], "built once per fold")
}

func TestChartStepMatchesALegendLabel(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "series", Type: arrow.BinaryTypes.String},
		{Name: "y", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{1, 1, 2, 2}, nil)
		b.Field(1).(*array.StringBuilder).AppendValues([]string{"a", "best", "a", "best"}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{3, 3, 5, 5}, nil)
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	opts, oc := stepOpts(t, "best")
	defer opts.Release()
	d.readOpts(opts, oc)
	assert.False(t, d.laneStepped(0, chartMarkLine))
	assert.True(t, d.laneStepped(1, chartMarkLine), "a series value names its lane")
	d.readOpts(nil, noChartOptsClaim())
	assert.Empty(t, d.optsStep, "a result without chart_opts draws no step line")
}
