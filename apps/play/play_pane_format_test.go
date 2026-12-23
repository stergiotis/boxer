package play

import (
	"strings"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

var formattedPanels = []formattedPanelI{kanbanPanel{}, chartPanel{}, sankeyPanel{},
	seriesPanel{}, timelinePanel{}, distPanel{}, treemapPanel{}, iciclePanel{}, worldPanel{}, vectorFieldPanel{},
	layeredGraphPanel{}, graphviewPanel{}, filesPanel{}, cardgridPanel{app: &PlayApp{cardgridDriver: &CardGridDriver{}}}, chatPanel{}, bowtiePanel{}, riskMatrixPanel{}, tolerancePanel{}}

// formatTestType is an arrow type a column of the kind accepts.
func formatTestType(k formatKindE) arrow.DataType {
	switch k {
	case formatNumber, formatDecimal:
		return arrow.PrimitiveTypes.Float64
	case formatFlag:
		return arrow.FixedWidthTypes.Boolean
	case formatNumbers:
		return arrow.ListOf(arrow.PrimitiveTypes.Float64)
	case formatList, formatTexts:
		return arrow.ListOf(arrow.BinaryTypes.String)
	case formatWhole:
		return arrow.PrimitiveTypes.Uint32
	case formatTime, formatDateTime:
		return arrow.FixedWidthTypes.Timestamp_ms
	}
	return arrow.BinaryTypes.String
}

func formatTestSchema(cols []formatColumn, skip string) *arrow.Schema {
	var fields []arrow.Field
	for i := range cols {
		if col := &cols[i]; col.Required && col.Name != skip {
			fields = append(fields, arrow.Field{Name: col.Name, Type: formatTestType(col.wants())})
		}
	}
	return arrow.NewSchema(fields, nil)
}

// The declaration and the pane's own check agree on the required columns:
// all of them are enough, and any one absent is refused by name.
func TestPaneFormatsAgreeWithTheirPanes(t *testing.T) {
	for _, p := range formattedPanels {
		f := p.Format()
		declared := map[ChannelID]bool{}
		for i := range f.Inputs {
			in := &f.Inputs[i]
			declared[in.Channel] = true
			for j := range in.Forms {
				form := &in.Forms[j]
				where := string(p.ID()) + "/" + string(in.Channel) + "/" + form.Name
				_, reason := p.AcceptForChannel(in.Channel, formatTestSchema(form.Columns, ""), sigNone())
				assert.Empty(t, reason, where)
				for k := range form.Columns {
					col := &form.Columns[k]
					if !col.Required || col.Name == form.Mark {
						continue
					}
					_, reason = p.AcceptForChannel(in.Channel, formatTestSchema(form.Columns, col.Name), sigNone())
					assert.NotEmpty(t, reason, "%s accepts a result without %s", where, col.Name)
					if !col.Open {
						assert.Contains(t, reason, "`"+col.Name+"`", where)
					}
				}
			}
		}
		for _, ch := range p.Channels() {
			if ch.Required {
				assert.True(t, declared[ch.ID], "%s declares no format for %s", p.ID(), ch.ID)
			}
		}
	}
}

func TestPaneFormatExamplesParse(t *testing.T) {
	for _, p := range formattedPanels {
		for _, in := range p.Format().Inputs {
			for _, form := range in.Forms {
				if form.Example == "" {
					assert.False(t, in.Required, "%s: a required input has an example", p.ID())
					continue
				}
				_, err := nanopass.Parse(form.Example)
				assert.NoError(t, err, p.ID())
				if in.Cte != "" {
					split, sErr := splitGraph(form.Example)
					require.NoError(t, sErr)
					assert.True(t, splitHasNode(split, in.Cte), "%s: the example has the CTE", p.ID())
				}
			}
		}
	}
}

func schemaOf(cols ...string) *arrow.Schema {
	var fields []arrow.Field
	for _, c := range cols {
		name, kind, _ := strings.Cut(c, ":")
		dt := arrow.DataType(arrow.BinaryTypes.String)
		if kind == "n" {
			dt = arrow.PrimitiveTypes.Uint64
		}
		fields = append(fields, arrow.Field{Name: name, Type: dt})
	}
	return arrow.NewSchema(fields, nil)
}

func TestAdaptRenamesPickedColumns(t *testing.T) {
	in := kanbanFormat.input(chMain)
	from := schemaOf("t", "n:n")
	form := in.formFor(from)
	choices, ok := form.choices(from, from)
	require.True(t, ok)
	require.Len(t, choices, 2)
	assert.Equal(t, formatChoice{Column: "lane", For: "lane", Candidates: []string{"t", "n"}}, choices[0])

	out, err := adaptSql("SET param_a = 1;\nSELECT t, count() AS n FROM x GROUP BY t -- by type\n;", in, form, from,
		[]formatPick{{Column: "lane", From: "t"}, {Column: "title", From: "n"}})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "SET param_a = 1"), out)
	assert.Contains(t, out, " AS lane,\n")
	assert.Contains(t, out, " AS title,\n  *\nFROM (\nSELECT t, count() AS n FROM x GROUP BY t")
	_, err = splitGraph(out)
	assert.NoError(t, err)
}

// A result without a number still has rows to count.
func TestAdaptCountsRowsForAChart(t *testing.T) {
	in := chartFormat.input(chMain)
	from := schemaOf("database", "engine")
	form := in.formFor(from)
	choices, ok := form.choices(from, from)
	require.True(t, ok)
	assert.Equal(t, []formatChoice{{Column: "x", For: "value", Counts: true, Candidates: []string{"database", "engine"}}}, choices)
	out, err := adaptSql("SELECT database, engine FROM system.tables", in, form, from, []formatPick{{Column: "x", From: "engine", Counts: true}})
	require.NoError(t, err)
	assert.Contains(t, out, "count() AS row_count")
	assert.Contains(t, out, "GROUP BY x")
}

// A column of the wrong kind is replaced, not doubled.
func TestAdaptReplacesAColumnOfTheWrongKind(t *testing.T) {
	in := chartFormat.input(chMain)
	from := schemaOf("x", "y", "z", "n:n")
	form := in.formFor(from)
	require.Equal(t, "heatmap", form.Name)
	choices, ok := form.choices(from, from)
	require.True(t, ok)
	assert.Equal(t, []formatChoice{{Column: "z", For: "z", Candidates: []string{"n"}}}, choices)
	out, err := adaptSql("SELECT * FROM g", in, form, from, []formatPick{{Column: "z", From: "n"}})
	require.NoError(t, err)
	assert.Contains(t, out, "SELECT\n  n AS z,\n  x,\n  y\nFROM (")
}

func TestFormatIdentQuotesOnlyWhereNeeded(t *testing.T) {
	assert.Equal(t, "engine", formatIdent("engine"))
	assert.NotEqual(t, "own op", formatIdent("own op"))
	assert.NotEqual(t, "null", formatIdent("null"))
	for _, name := range []string{"own op", "order", "select", "from", "title@text/markdown"} {
		_, err := nanopass.Parse("SELECT " + formatIdent(name) + " AS x FROM t")
		assert.NoError(t, err, name)
	}
}

func TestAdaptWritesTheNamedCte(t *testing.T) {
	in := sankeyFormat.input(chFlows)
	from := schemaOf("a", "b", "n:n")
	form := in.formFor(nil)
	choices, ok := form.choices(nil, from)
	require.True(t, ok)
	require.Len(t, choices, 3)
	assert.Equal(t, []string{"n"}, choices[2].Candidates, "only a number is offered for the value")
	out, err := adaptSql("WITH q AS (SELECT 1) SELECT a, b, n FROM q", in, form, from,
		[]formatPick{{Column: "source", From: "a"}, {Column: "target", From: "b"}, {Column: "value", From: "n"}})
	require.NoError(t, err)
	split, err := splitGraph(out)
	require.NoError(t, err)
	assert.True(t, splitHasNode(split, sankeyFlowsNodeID), out)
}

func TestAdaptRefusesWhatItCannotWrap(t *testing.T) {
	in := kanbanFormat.input(chMain)
	from := schemaOf("a", "b")
	picks := []formatPick{{Column: "lane", From: "a"}, {Column: "title", From: "b"}}
	for _, sql := range []string{"SELECT 1; SELECT 2", "SELECT 1 FORMAT JSON", "SELECT (", ""} {
		_, err := adaptSql(sql, in, in.formFor(from), from, picks)
		assert.Error(t, err, sql)
	}
}

func TestDescribePaneBeforeAndAfterARun(t *testing.T) {
	_, h := opsLauncher(t)
	d := queryOp[PaneDescription](t, h, opDescribePane, DescribePaneArgs{Pane: "kanban"})
	require.Len(t, d.Inputs, 2)
	assert.Equal(t, "lane", d.Inputs[0].Forms[0].Columns[0].Name)
	assert.True(t, d.Inputs[0].Forms[0].Columns[0].Required)
	assert.NotEmpty(t, d.Inputs[0].Forms[0].Example)

	out := describeInput(kanbanFormat.input(chMain), schemaOf("lane", "t"), nil)
	cols := out.Forms[0].Columns
	assert.Equal(t, columnFound, cols[0].Fit)
	assert.Equal(t, columnMissing, cols[1].Fit)
	assert.Equal(t, []string{"t"}, cols[1].Candidates)

	flows := describeInput(sankeyFormat.input(chFlows), schemaOf("a", "n:n"), nil)
	assert.Equal(t, "flows", flows.Cte)
	assert.Equal(t, []string{"a", "n"}, flows.Forms[0].Columns[0].Candidates)
	assert.Empty(t, describeInput(sankeyFormat.input(chFlows), schemaOf("a"), []string{"flows"}).Forms[0].Columns[0].Candidates)
}

func TestDescribePaneRefusesByName(t *testing.T) {
	_, h := opsLauncher(t)
	for pane, want := range map[string]string{"table": "takes any result", "editor": "no pane editor draws a result", "nope": "no pane nope"} {
		assert.ErrorContains(t, queryErr(t, h, opDescribePane, DescribePaneArgs{Pane: pane}), want)
	}
}

// The guide's replacement can be taken back, to the reader's own query even
// after a second one.
func TestGuideKeepsTheReadersQuery(t *testing.T) {
	l, _ := opsLauncher(t)
	p := l.inner
	p.sql = "SELECT mine"
	p.guideReplace("SELECT adapted")
	p.sql = "SELECT adapted"
	p.guideReplace("SELECT example")
	assert.Equal(t, guideSwap{before: "SELECT mine", after: "SELECT example"}, p.guideSwap)
}

func TestGuideAdaptsOnlyTheQueryOfTheResult(t *testing.T) {
	l, _ := opsLauncher(t)
	p := l.inner
	from := schemaOf("a")
	p.sql, p.lastSentSql = "SELECT a", ""
	assert.Contains(t, p.guideAdaptGate("kanban", false, from), "Run a query")
	p.lastSentSql = "SELECT b"
	assert.Contains(t, p.guideAdaptGate("kanban", false, from), "has changed")
	p.lastSentSql = "SELECT a"
	p.observedNode = p.currentSplit.Sink
	assert.Empty(t, p.guideAdaptGate("kanban", false, from))
}

// A guide draws in each state, with and without an editor to write to, and
// offers a change only where there is one.
func TestGuideDraws(t *testing.T) {
	for _, p := range formattedPanels {
		for name, from := range map[string]*arrow.Schema{"no result": nil, "text": schemaOf("a", "b"), "numbers": schemaOf("a:n", "z:n")} {
			t.Run(string(p.ID())+"/"+name, func(t *testing.T) {
				messages, zero, reset := egui2test.InstallCounting()
				defer reset()
				l, _ := opsLauncher(t)
				inst := l.inner
				inst.sql, inst.lastSentSql = "SELECT a", "SELECT a"
				inputs := map[ChannelID]channelInput{chMain: {schema: from}}
				zero()
				inst.renderPaneReject(p, "reason", inputs, from)
				with := messages()
				assert.Positive(t, with)

				require.NoError(t, inst.tabs.Remove("editor"))
				zero()
				inst.renderPaneReject(p, "reason", inputs, from)
				assert.Less(t, messages(), with, "without an editor nothing is offered")
			})
		}
	}
}

// A plain DateTime reaches the pane as a UInt32. It is offered where a time
// is missing, in the cast that keeps its type, and the number it was does not
// become a line beside it.
func TestAdaptCastsADateTime(t *testing.T) {
	from := arrow.NewSchema([]arrow.Field{
		{Name: "event_time", Type: arrow.PrimitiveTypes.Uint32},
		{Name: "load", Type: arrow.PrimitiveTypes.Float64},
		{Name: "host", Type: arrow.BinaryTypes.String},
	}, nil)
	in := seriesFormat.input(chMain)
	form := in.formFor(from)
	choices, ok := form.choices(from, from)
	require.True(t, ok)
	assert.Equal(t, []formatChoice{{Column: "time", For: "time", Candidates: []string{"event_time"}}}, choices)
	out, err := adaptSql("SELECT * FROM t", in, form, from, []formatPick{{Column: "time", From: "event_time"}})
	require.NoError(t, err)
	assert.Contains(t, out, "SELECT\n  toDateTime64(event_time, 3) AS time,\n  load,\n  host\nFROM (")

	d := describeInput(in, from, nil)
	assert.Equal(t, []string{"toDateTime64(event_time, 3)"}, d.Forms[0].Columns[0].Candidates)
}

// A required column that is there with a type a cast mends is offered to
// itself, and the reason names the cast.
func TestAdaptCastsAColumnInPlace(t *testing.T) {
	from := arrow.NewSchema([]arrow.Field{
		{Name: "ts", Type: arrow.PrimitiveTypes.Uint32},
		{Name: "sender", Type: arrow.BinaryTypes.String},
		{Name: "body", Type: arrow.BinaryTypes.String},
	}, nil)
	in := chatFormat.input(chMain)
	form := in.formFor(from)
	assert.Contains(t, chatFormat.reject(chMain, from), "`toDateTime64(ts, 3)` makes it one")
	choices, ok := form.choices(from, from)
	require.True(t, ok)
	assert.Equal(t, []formatChoice{{Column: "ts", For: "ts", Candidates: []string{"ts"}}}, choices)
	out, err := adaptSql("SELECT * FROM t", in, form, from, []formatPick{{Column: "ts", From: "ts"}})
	require.NoError(t, err)
	assert.Contains(t, out, "SELECT\n  toDateTime64(ts, 3) AS ts,\n  sender,\n  body\nFROM (")
}

func TestAdaptSplitsAPath(t *testing.T) {
	from := schemaOf("path", "value:n")
	in := treemapFormat.input(chMain)
	form := in.formFor(from)
	assert.Equal(t, "paths", form.Name)
	out, err := adaptSql("SELECT * FROM t", in, form, from, []formatPick{{Column: "stack", From: "path"}})
	require.NoError(t, err)
	assert.Contains(t, out, "splitByChar('/', path) AS stack,\n  value\n")
}

// Counting rows for a plot over time keeps them in the order of time.
func TestAdaptCountsRowsOverTime(t *testing.T) {
	from := arrow.NewSchema([]arrow.Field{
		{Name: "day", Type: arrow.FixedWidthTypes.Date32},
		{Name: "host", Type: arrow.BinaryTypes.String},
	}, nil)
	in := seriesFormat.input(chMain)
	form := in.formFor(from)
	choices, ok := form.choices(from, from)
	require.True(t, ok)
	assert.Equal(t, []formatChoice{{Column: "time", For: "value", Counts: true, Candidates: []string{"day"}}}, choices)
	out, err := adaptSql("SELECT * FROM t", in, form, from, []formatPick{{Column: "time", From: "day", Counts: true}})
	require.NoError(t, err)
	assert.Contains(t, out, "day AS time,\n  count() AS row_count\n")
	assert.Contains(t, out, "ORDER BY time")
}

func TestFormatReadsASecondName(t *testing.T) {
	from := schemaOf("service", "scenario", "tolerance:n", "recovery_hours:n")
	form := toleranceFormat.input(chMain).formFor(from)
	assert.Empty(t, form.unmet(from))
	assert.Contains(t, toleranceFormat.reject(chMain, schemaOf("service", "scenario", "recovery:n")), "a column `tolerance_hours` or `tolerance`")
}

// Every pane whose tab is marked as drawing only results of a shape says
// which shape.
func TestShapePanesDeclareTheirFormat(t *testing.T) {
	l, _ := opsLauncher(t)
	for _, spec := range l.inner.tabs.all() {
		if spec.ShapeContract {
			_, ok := spec.Panel.(formattedPanelI)
			assert.True(t, ok, spec.ID)
		}
	}
}
