package play

import (
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// Tests for the chart's options as SQL sets them (ADR-0172, update of
// 2026-12-07): every mark and orientation a `chart_opts` row can name, run
// through a notebook cell's SQL into the panel play draws with.

// Every combination chart_opts offers, evaluated as SQL and drawn.
func TestChartOptsEveryOptionFromSQL(t *testing.T) {
	records := fixtureRecords(t)

	// Lanes split by series over a categorical x and over a time x: the two
	// shapes a bar chart is drawn over. A cell selects and never computes,
	// so the shapes come from the records as they stand.
	const cat = "SELECT source AS x, target AS series, calls FROM calls"
	const timed = "SELECT t AS x, region AS series, p99 FROM p99_by_hour"
	type want struct {
		mark       chartMarkE
		horizontal bool
		status     string
	}
	cases := []struct {
		name, opts, main string
		want             want
	}{
		{"no opts", "", cat, want{mark: chartMarkBar}},
		{"bar", "'bar' AS mark", cat, want{mark: chartMarkBar}},
		{"bar horizontal", "'bar' AS mark, 'horizontal' AS orientation", cat, want{mark: chartMarkBar, horizontal: true}},
		{"orientation alone", "'horizontal' AS orientation", cat, want{mark: chartMarkBar, horizontal: true}},
		{"stacked", "'stacked' AS mark", cat, want{mark: chartMarkStacked}},
		{"stacked vertical", "'stacked' AS mark, 'vertical' AS orientation", cat, want{mark: chartMarkStacked}},
		{"stacked horizontal", "'stacked' AS mark, 'horizontal' AS orientation", cat, want{mark: chartMarkStacked, horizontal: true}},
		{"stacked horizontal over time", "'stacked' AS mark, 'horizontal' AS orientation", timed, want{mark: chartMarkStacked, horizontal: true}},
		{"bar horizontal over time", "'bar' AS mark, 'Horizontal' AS orientation", timed, want{mark: chartMarkBar, horizontal: true}},
		{"line", "'line' AS mark", timed, want{mark: chartMarkLine}},
		{"scatter", "'scatter' AS mark", cat, want{mark: chartMarkScatter}},
		{"step", "'line' AS mark, 'p99' AS step", timed, want{mark: chartMarkLine}},
		{"step under scatter", "'scatter' AS mark, 'p99' AS step", timed, want{mark: chartMarkScatter}},
		{"step under bar", "'bar' AS mark, 'p99' AS step", timed,
			want{mark: chartMarkBar, status: "`chart_opts.step` draws step lines only under line and scatter"}},
		{"step names nothing", "'line' AS mark, 'p50' AS step", timed,
			want{mark: chartMarkLine, status: "`chart_opts.step` names no series \"p50\""}},
		{"line ignores horizontal", "'line' AS mark, 'horizontal' AS orientation", cat,
			want{mark: chartMarkLine, status: "lays only bar, stacked and range charts on their side"}},
		{"not an orientation", "'stacked' AS mark, 'diagonal' AS orientation", cat,
			want{mark: chartMarkStacked, status: "`chart_opts.orientation` \"diagonal\" is neither vertical nor horizontal"}},
		{"axis titles", "'total calls' AS y_title, 'caller' AS x_title", cat, want{mark: chartMarkBar}},
		{"not a mark", "'pie' AS mark", cat, want{mark: chartMarkBar, status: "`chart_opts.mark` \"pie\" is not a mark"}},
		{"stacked over one series", "'stacked' AS mark",
			"SELECT source AS x, calls FROM calls",
			want{mark: chartMarkBar, status: "`chart_opts.mark` stacked is not offered for this result"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stmt := tc.main
			if tc.opts != "" {
				stmt = "WITH chart_opts AS (SELECT " + tc.opts + ") " + tc.main
			}
			// Per case: the capture belongs to the goroutine that installs it.
			messages, zero, reset := egui2test.InstallCounting()
			defer reset()
			res, err := mdnotebook.Evaluate(stmt, records)
			require.NoError(t, err, stmt)
			defer res.Release()
			defer c.CurrentApplicationState.StateManager.ScriptReset()
			panel := notebookPanels["chart"](c.NewWidgetIdStack()).(chartPanel)
			zero()
			reason := renderNotebookCell(panel, res)
			require.Empty(t, reason)
			assert.Positive(t, messages())

			d := panel.driver
			mark := d.activeMark()
			assert.Equal(t, tc.want.mark, mark)
			assert.Equal(t, tc.want.horizontal, d.horizontalActive(mark))
			if tc.want.status != "" {
				assert.Contains(t, d.statusLine(), tc.want.status)
			} else {
				assert.NotContains(t, d.statusLine(), "chart_opts")
			}
		})
	}
}

// On its side a categorical chart lists its first category at the top, and
// the hit test reads a click on the drawn axes back into x and value.
func TestChartHorizontalPositionsAndHitTest(t *testing.T) {
	schema, rec := stackedRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	d.horizontal, d.horizontalSet = true, true

	require.Len(t, d.lanes, 3)
	for i := range d.lanes {
		for j, x := range d.lanes[i].barXs {
			assert.Equal(t, -x, d.lanes[i].hBarPos[j], "categories run downward")
		}
	}
	assert.Equal(t, []float64{0, -1, -2}, d.hStackPos)

	// Stacked: lane `more` at category c (x 2, drawn at y −2) tops out at 38.
	d.mark, d.markSet = chartMarkStacked, true
	require.True(t, d.horizontalActive(chartMarkStacked))
	row, ok := d.lanesRowAt(38, -2, 50, 3)
	require.True(t, ok)
	assert.Equal(t, int64(2), row)
	// The same click with the chart upright is nowhere near that point.
	d.horizontalSet, d.horizontal = true, false
	_, ok = d.lanesRowAt(38, -2, 50, 3)
	assert.False(t, ok)

	// A line has no orientation: it reads clicks upright whatever was asked.
	d.horizontal = true
	d.mark = chartMarkLine
	assert.False(t, d.horizontalActive(chartMarkLine))
	row, ok = d.lanesRowAt(2, 30, 3, 50)
	require.True(t, ok)
	assert.Equal(t, int64(2), row)
}

// A numeric x keeps its values on a horizontal chart's vertical axis.
func TestChartHorizontalKeepsANumericAxis(t *testing.T) {
	schema := arrow.NewSchema([]arrow.Field{
		{Name: chartColX, Type: arrow.PrimitiveTypes.Int64},
		{Name: "a", Type: arrow.PrimitiveTypes.Float64},
		{Name: "b", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Int64Builder).AppendValues([]int64{10, 20}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{1, 2}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{3, 4}, nil)
	})
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	assert.Equal(t, d.stackPos, d.hStackPos)
	assert.Equal(t, d.lanes[0].barXs, d.lanes[0].hBarPos)
}

// The reader's pick outranks chart_opts, as it does for the mark.
func TestChartHorizontalPickOutranksChartOpts(t *testing.T) {
	schema, rec := stackedRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	optsSchema := arrow.NewSchema([]arrow.Field{{Name: "orientation", Type: arrow.BinaryTypes.String}}, nil)
	claim, reason := chartPanel{driver: d}.AcceptForChannel(chChartOpts, optsSchema, nil)
	require.Empty(t, reason)
	opts := chartRecord(t, optsSchema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"horizontal"}, nil)
	})
	defer opts.Release()
	d.readOpts(opts, claim.(chartOptsClaim))
	assert.True(t, d.horizontalActive(chartMarkBar))

	require.NoError(t, d.setOptions(SetChartOptionsArgs{Horizontal: new(false)}))
	assert.False(t, d.horizontalActive(chartMarkBar))
}

// set_chart_options sets the orientation, get_chart reads it back, and the
// resource records it.
func TestSetChartOptionsHorizontal(t *testing.T) {
	l, h := opsLauncher(t)
	p := l.inner
	schema := chartLanesSchema()
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"eu", "us"}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{1, 2}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{3, 4}, nil)
	})
	defer rec.Release()
	foldChart(t, p, schema, rec, 1)
	drawnPane(p, chartPaneId, 5, schema)

	before := h.ResourceValue(opsResChart)
	mark := "stacked"
	require.NoError(t, applyOp(t, h, opSetChartOptions, SetChartOptionsArgs{Mark: &mark, Horizontal: new(true)}))
	assert.NotEqual(t, before, h.ResourceValue(opsResChart))
	r := queryOp[ChartReading](t, h, opGetChart, nil)
	assert.Equal(t, "stacked", r.Mark)
	assert.True(t, r.Horizontal)
	assert.True(t, r.HorizontalDrawn)
	assert.False(t, r.LogAvailable && r.LogDrawn, "a stack draws no log axis")

	line := "line"
	require.NoError(t, applyOp(t, h, opSetChartOptions, SetChartOptionsArgs{Mark: &line}))
	r = queryOp[ChartReading](t, h, opGetChart, nil)
	assert.True(t, r.Horizontal, "kept for when a bar mark comes back")
	assert.False(t, r.HorizontalDrawn, "a line draws upright")

	err := applyOp(t, h, opSetChartOptions, SetChartOptionsArgs{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "horizontal")
}

// chart_opts supports log='x', explicit bounds (x/y/z min/max), legend
// placement, integer-only value ticks, step color pairing (`a=b`), and static
// export mode.
func TestChartOptsExtended(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	d := NewChartDriver(ids)
	d.static = true

	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.PrimitiveTypes.Float64},
		{Name: "open", Type: arrow.PrimitiveTypes.Float64},
		{Name: "best_open", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.Float64Builder).AppendValues([]float64{10, 100}, nil)
		b.Field(1).(*array.Float64Builder).AppendValues([]float64{40, 80}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{40, 80}, nil)
	})
	defer rec.Release()

	optsSchema := arrow.NewSchema([]arrow.Field{
		{Name: "mark", Type: arrow.BinaryTypes.String},
		{Name: "log", Type: arrow.BinaryTypes.String},
		{Name: "y_min", Type: arrow.PrimitiveTypes.Float64},
		{Name: "y_max", Type: arrow.PrimitiveTypes.Float64},
		{Name: "legend", Type: arrow.BinaryTypes.String},
		{Name: "y_int", Type: arrow.BinaryTypes.String},
		{Name: "step", Type: arrow.BinaryTypes.String},
	}, nil)
	opts := chartRecord(t, optsSchema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"scatter"}, nil)
		b.Field(1).(*array.StringBuilder).AppendValues([]string{"x"}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{0}, nil)
		b.Field(3).(*array.Float64Builder).AppendValues([]float64{100}, nil)
		b.Field(4).(*array.StringBuilder).AppendValues([]string{"below"}, nil)
		b.Field(5).(*array.StringBuilder).AppendValues([]string{"true"}, nil)
		b.Field(6).(*array.StringBuilder).AppendValues([]string{"best_open=open"}, nil)
	})
	defer opts.Release()

	p := chartPanel{driver: d}
	mainClaim, reason := p.AcceptForChannel(chMain, schema, nil)
	require.Empty(t, reason)
	optsClaim, reason := p.AcceptForChannel(chChartOpts, optsSchema, nil)
	require.Empty(t, reason)

	p.Render(map[ChannelID]ChannelResult{
		chMain:      {Rec: rec, Claim: mainClaim},
		chChartOpts: {Rec: opts, Claim: optsClaim},
	}, dropSignals{})

	assert.True(t, d.logXActive(), "log='x' activates log scale on positive numeric x")
	assert.False(t, d.logActive(), "log='x' leaves y linear")
	lo, hi := d.valueBounds(chartMarkScatter)
	assert.Equal(t, 0.0, lo)
	assert.Equal(t, 100.0, hi)
	place, hide := d.legendPlacement(chartMarkScatter, false, "score")
	assert.False(t, hide)
	assert.Equal(t, implot.LegendBelow, place)
	src, ok := d.stepColorSource(&d.lanes[1])
	assert.True(t, ok)
	assert.Equal(t, "open", src)
	assert.Empty(t, d.staticWarning())

	vals, labels := chartIntTicks(0, 5)
	assert.Equal(t, []float64{0, 1, 2, 3, 4, 5}, vals)
	assert.Equal(t, []string{"0", "1", "2", "3", "4", "5"}, labels)
}

// Categorical heatmap rows order top-down in query ORDER BY, matching
// horizontal bar charts and tables.
func TestChartCategoricalGridTopDownAndZBounds(t *testing.T) {
	t.Cleanup(egui2test.Install())
	d := NewChartDriver(c.NewWidgetIdStack())
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "x", Type: arrow.BinaryTypes.String},
		{Name: "y", Type: arrow.BinaryTypes.String},
		{Name: "z", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	rec := chartRecord(t, schema, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).AppendValues([]string{"p1", "p1"}, nil)
		b.Field(1).(*array.StringBuilder).AppendValues([]string{"best", "worst"}, nil)
		b.Field(2).(*array.Float64Builder).AppendValues([]float64{90, 20}, nil)
	})
	defer rec.Release()
	k, reason := resolveChartColumns(schema)
	require.Empty(t, reason)
	d.rebuild(rec, schema, k)

	// yLabels index 0 is bottom, index nRows-1 is top; row 0 of g.values is top.
	assert.Equal(t, []string{"worst", "best"}, d.grid.yLabels)
	assert.Equal(t, 90.0, d.grid.values[0], "first categorical y sits at the top row")
	assert.Equal(t, 20.0, d.grid.values[1], "second categorical y sits at the bottom row")
}

func TestChartIntTicksOverflowAndBoundsValidation(t *testing.T) {
	vals, labels := chartIntTicks(1e18, 1e18+5)
	assert.Nil(t, vals)
	assert.Nil(t, labels)

	vals, labels = chartIntTicks(-1e308, 1e308)
	assert.Nil(t, vals)
	assert.Nil(t, labels)

	t.Cleanup(egui2test.Install())
	d := NewChartDriver(c.NewWidgetIdStack())
	opts := chartRecord(t, arrow.NewSchema([]arrow.Field{
		{Name: "log", Type: arrow.BinaryTypes.String},
		{Name: "y_min", Type: arrow.PrimitiveTypes.Float64},
		{Name: "y_max", Type: arrow.PrimitiveTypes.Float64},
		{Name: "x_min", Type: arrow.BinaryTypes.String},
	}, nil), func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).Append("bogus")
		b.Field(1).(*array.Float64Builder).Append(100)
		b.Field(2).(*array.Float64Builder).Append(10)
		b.Field(3).(*array.StringBuilder).Append("nope")
	})
	defer opts.Release()
	ocAny, reason := (chartPanel{driver: d}).AcceptForChannel(chChartOpts, opts.Schema(), nil)
	require.Empty(t, reason)
	d.readOpts(opts, ocAny.(chartOptsClaim))
	assert.False(t, d.optsYMinSet)
	assert.False(t, d.optsYMaxSet)
	joined := d.statusLine()
	assert.Contains(t, joined, "xy")
	assert.Contains(t, joined, "y_max")
	assert.Contains(t, joined, "x_min")
}
