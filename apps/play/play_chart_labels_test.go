package play

import (
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for the point labels of the lanes reading and the log scale a
// `chart_opts` row asks for.

func labelledRecord(t *testing.T) (schema *arrow.Schema, rec arrow.RecordBatch) {
	schema = arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "series", Type: arrow.BinaryTypes.String},
		{Name: "label", Type: arrow.BinaryTypes.String, Nullable: true},
		{Name: "size", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec = chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{90, 60, 30}, nil)
		b.Field(1).(*array.StringBuilder).AppendValues([]string{"US", "China", "US"}, nil)
		b.Field(2).(*array.StringBuilder).AppendValues([]string{"Opus", "", "Gemma"}, []bool{true, false, true})
		b.Field(3).(*array.Float64Builder).AppendValues([]float64{1000, 27, 31}, nil)
	})
	return
}

func TestChartLabelColumnIsClaimedNotALane(t *testing.T) {
	schema, rec := labelledRecord(t)
	defer rec.Release()
	d, k := chartFold(t, schema, rec)
	assert.Equal(t, 2, k.labelCol)
	assert.Equal(t, []int{3}, k.laneCols, "label is never a lane")

	got := map[string][]string{}
	for _, l := range d.lanes {
		got[l.label] = l.labels
	}
	assert.Equal(t, []string{"Opus", "Gemma"}, got["US"])
	assert.Equal(t, []string{""}, got["China"], "a NULL label keeps its point's place, empty")
}

func TestChartLabelsArePlacedInRowOrder(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "series", Type: arrow.BinaryTypes.String},
		{Name: "label", Type: arrow.BinaryTypes.String},
		{Name: "size", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{90, 60, 30}, nil)
		b.Field(1).(*array.StringBuilder).AppendValues([]string{"US", "China", "US"}, nil)
		b.Field(2).(*array.StringBuilder).AppendValues([]string{"Opus", "Qwen", "Gemma"}, nil)
		b.Field(3).(*array.Float64Builder).AppendValues([]float64{1000, 27, 31}, nil)
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	var order []string
	for _, r := range d.labelOrder {
		order = append(order, d.lanes[r.lane].labels[r.point])
	}
	assert.Equal(t, []string{"Opus", "Qwen", "Gemma"}, order, "across lanes, the result's row order decides")
	first := d.labelOrder[0]
	assert.Equal(t, "x: 90\nUS: 1,000", d.lanes[first.lane].tips[first.point])
	assert.False(t, d.labelsCapped)
}

func TestChartLabelsPastTheCapAreNotDrawn(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "label", Type: arrow.BinaryTypes.String},
		{Name: "y", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	n := chartMaxLabelled + 1
	xs, labels := make([]float64, n), make([]string, n)
	for i := range n {
		xs[i], labels[i] = float64(i), "p"
	}
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues(xs, nil)
		b.Field(1).(*array.StringBuilder).AppendValues(labels, nil)
		b.Field(2).(*array.Float64Builder).AppendValues(xs, nil)
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	assert.True(t, d.labelsCapped)
	assert.Empty(t, d.labelOrder)
	assert.Contains(t, d.statusLine(), "no label or hover is drawn")
}

func TestChartStatusSaysHowManyLabelsHaveNoRoom(t *testing.T) {
	schema, rec := labelledRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	assert.NotContains(t, d.statusLine(), "no room")
	d.labelsLeft = 3
	assert.Contains(t, d.statusLine(), "no room for 3 of the labels")
}

func TestChartOptionsDigestLeavesOutTheQuerysLog(t *testing.T) {
	schema, rec := labelledRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	before := chartOptionsDigest(&PlayApp{chartDriver: d})
	d.optsLog, d.optsLogSet = true, true
	assert.Equal(t, before, chartOptionsDigest(&PlayApp{chartDriver: d}), "chart_opts.log is the query's, not a change the person made")
	d.logScale, d.logSet = true, true
	assert.NotEqual(t, before, chartOptionsDigest(&PlayApp{chartDriver: d}))
}

func TestChartWithoutLabelKeepsNoLabels(t *testing.T) {
	schema, rec := stackedRecord(t)
	defer rec.Release()
	d, k := chartFold(t, schema, rec)
	assert.Equal(t, -1, k.labelCol)
	for _, l := range d.lanes {
		assert.Nil(t, l.labels)
	}
}

func TestChartMarkRadiusFollowsTheMark(t *testing.T) {
	// A label starts where its point's mark ends, so the radius has to be
	// the one renderLanes draws: none under Line, where the points are not
	// drawn as marks at all.
	d := &ChartDriver{points: chartScatterRingMax}
	assert.Equal(t, chartScatterRadius-chartScatterRing/2, d.markRadius(chartMarkScatter), "less the ring on it")
	assert.Equal(t, chartRangeRadius, d.markRadius(chartMarkRange))
	assert.Zero(t, d.markRadius(chartMarkLine))
	d.points++
	assert.Equal(t, chartScatterDenseRadius, d.markRadius(chartMarkScatter))
	assert.False(t, d.scatterRinged())
}

func TestChartOptsLogIsTheDefaultUntilTheReaderPicks(t *testing.T) {
	schema, rec := labelledRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	require.True(t, d.logOK)

	optsSchema := arrow.NewSchema([]arrow.Field{{Name: "log", Type: arrow.BinaryTypes.String}}, nil)
	claim, reason := chartPanel{driver: d}.AcceptForChannel(chChartOpts, optsSchema, nil)
	require.Empty(t, reason)
	oc := claim.(chartOptsClaim)
	assert.Equal(t, 0, oc.logCol)

	opts := chartRecord(t, optsSchema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"true"}, nil)
	})
	defer opts.Release()
	d.readOpts(opts, oc)
	assert.True(t, d.logActive())

	off := false
	require.NoError(t, d.setOptions(SetChartOptionsArgs{Log: &off}))
	assert.False(t, d.logActive(), "the reader's pick wins")

	bad := chartRecord(t, optsSchema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"sometimes"}, nil)
	})
	defer bad.Release()
	d.readOpts(bad, oc)
	assert.Contains(t, d.statusLine(), "`chart_opts.log` \"sometimes\" is not true, false, x, y, xy or none")
}

// A `tip` column is claimed, never a lane, gives its point a hover without
// a label, and adds its text below the values; `chart_opts` titles name the
// axes there as on the plot, and a change of title rebuilds the hovers.
func TestChartTipColumnAndAxisTitles(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "tip", Type: arrow.BinaryTypes.String, Nullable: true},
		{Name: "score", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{90, 30}, nil)
		b.Field(1).(*array.StringBuilder).AppendValues([]string{"Opus 5.5\nUSD 1.20 per attempt", ""}, []bool{true, false})
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{91, 15}, nil)
	})
	defer rec.Release()
	d, k := chartFold(t, schema, rec)
	assert.Equal(t, 1, k.tipCol)
	assert.Equal(t, []int{2}, k.laneCols, "tip is never a lane")
	require.Len(t, d.labelOrder, 1, "a point with a tip has a hover; one without has none")
	r := d.labelOrder[0]
	assert.Equal(t, "x: 90\nscore: 91\nOpus 5.5\nUSD 1.20 per attempt", d.lanes[r.lane].tips[r.point])

	d.optsXTitle, d.optsYTitle = "total parameters, B", "score, 0 to 100"
	x, y := d.axisTitles()
	assert.Equal(t, "total parameters, B", x)
	assert.Equal(t, "score, 0 to 100", y)
	d.composeTips()
	assert.Equal(t, "total parameters, B: 90\nscore, 0 to 100: 91\nOpus 5.5\nUSD 1.20 per attempt", d.lanes[r.lane].tips[r.point])
}
