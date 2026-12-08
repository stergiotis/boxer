package play

import (
	"math"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for the Range mark: a dot on a whisker from `lo` to `hi`.

func rangeRecord(t *testing.T) (schema *arrow.Schema, rec arrow.RecordBatch) {
	schema = arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.BinaryTypes.String},
		{Name: "US", Type: arrow.PrimitiveTypes.Float64, Nullable: true},
		{Name: "China", Type: arrow.PrimitiveTypes.Float64, Nullable: true},
		{Name: "lo", Type: arrow.PrimitiveTypes.Float64, Nullable: true},
		{Name: "hi", Type: arrow.PrimitiveTypes.Float64, Nullable: true},
	}, nil)
	rec = chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"Opus", "GLM", "Fable"}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{91, 0, 96}, []bool{true, false, true})
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{0, 83, 0}, []bool{false, true, false})
		b.Field(3).(*array.Float64Builder).AppendValues([]float64{88, 76, 0}, []bool{true, true, false})
		b.Field(4).(*array.Float64Builder).AppendValues([]float64{95, 88, 0}, []bool{true, true, false})
	})
	return
}

func TestChartRangeColumnsAreClaimedAndRangeLeads(t *testing.T) {
	schema, rec := rangeRecord(t)
	defer rec.Release()
	d, k := chartFold(t, schema, rec)
	assert.Equal(t, 3, k.loCol)
	assert.Equal(t, 4, k.hiCol)
	assert.Equal(t, []int{1, 2}, k.laneCols, "lo and hi are never lanes")
	assert.True(t, d.hasRange)
	marks := d.availableMarks()
	require.NotEmpty(t, marks)
	assert.Equal(t, chartMarkRange, marks[0], "a result naming a range defaults to Range")
	assert.Equal(t, chartMarkRange, d.activeMark())
}

func TestChartRangeKeepsOnlyPointsWithBothBounds(t *testing.T) {
	schema, rec := rangeRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	us, china := &d.lanes[0], &d.lanes[1]
	assert.Equal(t, []float64{0}, us.rangeXs, "Fable has no range, and GLM no US value")
	assert.Equal(t, []float64{91}, us.rangeYs)
	assert.Equal(t, []float64{3}, us.rangeNeg)
	assert.Equal(t, []float64{4}, us.rangePos)
	assert.Equal(t, []float64{1}, china.rangeXs)
	assert.Equal(t, []float64{7}, china.rangeNeg)
	assert.Equal(t, []float64{5}, china.rangePos)
	assert.Equal(t, 83.0, d.yMin, "the values' extent leaves the bounds out")
	assert.Equal(t, 76.0, d.rangeLo, "which are kept apart, for Range alone")
	assert.Equal(t, 95.0, d.rangeHi)
	assert.Equal(t, []float64{-1}, china.rangeHPos, "a categorical axis is negated on its side")
	assert.Equal(t, []float64{0, -1, -2}, us.hXs, "every dot, a value without a range included, has its place on its side")
	assert.True(t, math.IsNaN(us.rangeLo[2]))
}

func TestChartRangeTipNamesItsBounds(t *testing.T) {
	schema, rec := rangeRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	var tips []string
	for _, r := range d.labelOrder {
		tips = append(tips, d.lanes[r.lane].tips[r.point])
	}
	assert.Equal(t, []string{"x = Opus · US = 91 · range 88 – 95", "x = GLM · China = 83 · range 76 – 88", "x = Fable · US = 96"}, tips,
		"every value gets a hover in row order; Fable has no range to read")
}

func TestChartRangeLiesOnItsSide(t *testing.T) {
	schema, rec := rangeRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	d.optsHorizontal, d.optsHorizontalSet = true, true
	assert.True(t, d.horizontalActive(chartMarkRange))
	assert.False(t, d.horizontalActive(chartMarkLine))
}

func TestChartRangeColumnsRejectedAlone(t *testing.T) {
	_, reason := resolveChartColumns(arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.BinaryTypes.String},
		{Name: "v", Type: arrow.PrimitiveTypes.Float64},
		{Name: "lo", Type: arrow.PrimitiveTypes.Float64},
	}, nil))
	assert.Contains(t, reason, "come together")
	_, reason = resolveChartColumns(arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.BinaryTypes.String},
		{Name: "v", Type: arrow.PrimitiveTypes.Float64},
		{Name: "lo", Type: arrow.PrimitiveTypes.Float64},
		{Name: "hi", Type: arrow.BinaryTypes.String},
	}, nil))
	assert.Contains(t, reason, "must be numeric")
}

func TestChartRangeBoundAtZeroWithdrawsLog(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.BinaryTypes.String},
		{Name: "v", Type: arrow.PrimitiveTypes.Float64},
		{Name: "lo", Type: arrow.PrimitiveTypes.Float64},
		{Name: "hi", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"a"}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{5}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{0}, nil)
		b.Field(3).(*array.Float64Builder).AppendValues([]float64{9}, nil)
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	assert.False(t, d.logAvailableFor(chartMarkRange), "a log axis cannot place a bound at zero")
	assert.True(t, d.logAvailableFor(chartMarkLine), "a mark that draws no bound keeps the log axis")
}

func TestChartRangeSpansExactlyItsBounds(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.BinaryTypes.String},
		{Name: "v", Type: arrow.PrimitiveTypes.Float64},
		{Name: "lo", Type: arrow.PrimitiveTypes.Float64},
		{Name: "hi", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"out", "swapped"}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{50, 6}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{1, 7}, nil)
		b.Field(3).(*array.Float64Builder).AppendValues([]float64{9, 3}, nil)
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	l := &d.lanes[0]
	assert.Equal(t, []float64{49, 3}, l.rangeNeg)
	assert.Equal(t, []float64{-41, 1}, l.rangePos, "a value above its range keeps its dot apart: the whisker still ends at hi")
	assert.Equal(t, 1, d.rangeSwapped)
	assert.Contains(t, d.statusLine(), "1 ranges have `lo` above `hi`")
}

func TestChartRangeWithoutAValueSaysSo(t *testing.T) {
	_, reason := resolveChartColumns(arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.BinaryTypes.String},
		{Name: "lo", Type: arrow.PrimitiveTypes.Float64},
		{Name: "hi", Type: arrow.PrimitiveTypes.Float64},
	}, nil))
	assert.Contains(t, reason, "no value column for them to bound")
}

func TestChartRangePastTheCapSaysTheHoversAreGone(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "v", Type: arrow.PrimitiveTypes.Float64},
		{Name: "lo", Type: arrow.PrimitiveTypes.Float64},
		{Name: "hi", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	n := chartMaxLabelled + 1
	xs := make([]float64, n)
	for i := range n {
		xs[i] = float64(i + 1)
	}
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		for f := range 4 {
			b.Field(f).(*array.Float64Builder).AppendValues(xs, nil)
		}
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	assert.True(t, d.labelsCapped)
	assert.Contains(t, d.statusLine(), "hovering reads no values or ranges")
	assert.NotContains(t, d.statusLine(), "labelled")
}

func TestChartMarkByNameKnowsRange(t *testing.T) {
	m, ok := chartMarkByName("range")
	assert.True(t, ok)
	assert.Equal(t, chartMarkRange, m)
}

func TestChartOnItsSideGivesEachCategoryARow(t *testing.T) {
	schema, rec := rangeRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	d.catLabels = make([]string, 30)
	assert.Equal(t, float32(chartPlotHeight), d.plotHeight(), "upright, the preferred height")
	d.optsHorizontal, d.optsHorizontalSet = true, true
	assert.Equal(t, 30*chartCategoryRowH+chartPlotMinH, d.plotHeight(), "on its side, a row per category")
	d.paneH = 300
	assert.Equal(t, float32(300-chartPaneSlack), d.plotHeight(), "and never taller than the pane")
}
