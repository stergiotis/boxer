package notebook

import (
	"strings"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

func schemaOf(fields ...arrow.Field) *arrow.Schema { return arrow.NewSchema(fields, nil) }

var (
	hourField   = arrow.Field{Name: "hour", Type: arrow.FixedWidthTypes.Timestamp_s}
	regionField = arrow.Field{Name: "region", Type: arrow.BinaryTypes.String}
	p50Field    = arrow.Field{Name: "p50", Type: arrow.PrimitiveTypes.Float64}
	p99Field    = arrow.Field{Name: "p99", Type: arrow.PrimitiveTypes.Uint32}
)

func TestWhatAChartStartsAs(t *testing.T) {
	pick := func(column, as string) mdnotebook.Pick { return mdnotebook.Pick{Column: column, As: as} }
	assert.Equal(t, []mdnotebook.Pick{pick("hour", "x"), pick("region", "series"), pick("p50", "p50"), pick("p99", "p99")},
		chartPicks(schemaOf(regionField, hourField, p50Field, p99Field)))
	assert.Equal(t, []mdnotebook.Pick{pick("region", "x"), pick("p50", "p50")}, chartPicks(schemaOf(p50Field, regionField)))
	assert.Equal(t, []mdnotebook.Pick{pick("p50", "p50")}, chartPicks(schemaOf(p50Field)), "over the row numbers")
	assert.Nil(t, chartPicks(schemaOf(regionField, hourField)))

	picks := []mdnotebook.Pick{pick("hour", "x"), pick("p50", "p50")}
	assert.Equal(t, picks, keptPicks(picks, schemaOf(hourField, p50Field, p99Field)))
	assert.Equal(t, []mdnotebook.Pick{pick("hour", "x"), pick("p99", "p99")}, keptPicks(picks, schemaOf(hourField, p99Field)), "with no value left it starts over")
}

func TestTheFormWritesTheStatement(t *testing.T) {
	schema := schemaOf(hourField, regionField, p50Field, p99Field)
	do := func(text string, change func(f *mdnotebook.CellForm) (string, error)) string {
		form, err := mdnotebook.ReadCellForm(text)
		require.NoError(t, err)
		out, err := change(form)
		require.NoError(t, err)
		return out
	}
	set := func(as, column string) func(f *mdnotebook.CellForm) (string, error) {
		return func(f *mdnotebook.CellForm) (string, error) { return setPick(f, schema, as, column) }
	}
	toggle := func(column string) func(f *mdnotebook.CellForm) (string, error) {
		return func(f *mdnotebook.CellForm) (string, error) { return toggleValue(f, schema, column) }
	}
	assert.Equal(t, "SELECT hour AS x, region, p50, p99 FROM lag", do("SELECT * FROM lag", set("x", "hour")))
	assert.Equal(t, "SELECT hour, region, p99 FROM lag", do("SELECT * FROM lag", toggle("p50")))
	assert.Equal(t, "SELECT region AS x, p50 FROM lag", do("SELECT hour AS x, p50 FROM lag", set("x", "region")))
	assert.Equal(t, "SELECT p50 AS x, p99 FROM lag", do("SELECT hour AS x, p50, p99 FROM lag", set("x", "p50")), "a column that becomes x is not drawn as well")
	assert.Equal(t, "SELECT p50 FROM lag", do("SELECT hour AS x, p50 FROM lag", set("x", "")))
	assert.Equal(t, "SELECT hour AS x, p50, p99 FROM lag", do("SELECT hour AS x, p50 FROM lag", toggle("p99")))
	assert.Equal(t, "SELECT hour AS x FROM lag", do("SELECT hour AS x, p50 AS y FROM lag", toggle("p50")))

	form, err := mdnotebook.ReadCellForm("SELECT hour AS x, p50 AS y, p99 FROM lag")
	require.NoError(t, err)
	assert.Equal(t, []string{"p50", "p99"}, drawnValues(form, schema))
	assert.Equal(t, "hour", columnAs(form, schema, "x"))
	assert.Empty(t, columnAs(form, schema, "series"))
}

// What a chart's own controls pick is in the notebook's text, and is what the
// cell shows.
func TestAPickIsWrittenIntoTheCell(t *testing.T) {
	st := editingOf(t, "minimal")
	at := len(st.nb.Cells)
	require.NoError(t, agentInserts(st, at, mdnotebook.CellSpec{Kind: mdnotebook.CellKindPresentation, Renderer: "chart", Text: "SELECT hour AS x, p50 FROM lag"}))
	i := len(st.nb.Cells) - 1
	require.Equal(t, mdnotebook.CellKindPresentation, st.nb.Cells[i].Kind)
	st.picked(i, "chart_opts", "mark", "bar")
	assert.Nil(t, st.do, "a cell that is not open has no controls")

	st.openCell(st.keys[i])
	st.picked(i, "chart_opts", "mark", "bar")
	require.NotNil(t, st.do)
	st.do()
	st.picked(i, "chart_opts", "log", true)
	st.do()
	assert.Equal(t, "WITH chart_opts AS (SELECT 'bar' AS mark, true AS log)\nSELECT hour AS x, p50 FROM lag", st.buf)
	assert.Contains(t, string(st.nb.Src), st.buf)
	st.picked(i, "chart_opts", "log", false)
	st.do()
	assert.Contains(t, string(st.nb.Src), "WITH chart_opts AS (SELECT 'bar' AS mark)\n")
	st.step(false)
	assert.Contains(t, string(st.nb.Src), "true AS log", "a pick is undone as a change of the text is")
}

// A typed setting reaches the statement as it is typed, and follows the
// statement where that is changed by hand.
func TestATypedSetting(t *testing.T) {
	st := editingOf(t, "minimal")
	require.NoError(t, agentInserts(st, len(st.nb.Cells), mdnotebook.CellSpec{Kind: mdnotebook.CellKindPresentation, Renderer: "chart", Text: "SELECT t AS x, lag_ms FROM readings"}))
	openAt(st, len(st.nb.Cells)-1)
	frame := func() {
		st.Render(1000, 600)
		st.apply()
	}
	frame()
	require.Contains(t, st.form.fields, "caption")
	st.form.fields["caption"].text = "Lag, it's high"
	frame()
	assert.Equal(t, "WITH cell_opts AS (SELECT 'Lag, it\\'s high' AS caption)\nSELECT t AS x, lag_ms FROM readings", st.buf)
	assert.NotContains(t, string(st.nb.Src), "caption", "the notebook has it when the field is left")

	st.buf = "WITH cell_opts AS (SELECT 'By hand' AS caption)\nSELECT t AS x, lag_ms FROM readings"
	frame()
	assert.Equal(t, "By hand", st.form.fields["caption"].text)
	st.buf = "WITH cell_opts AS (SELECT 'By hand"
	frame()
	assert.True(t, st.form.broken)
	assert.Equal(t, "By hand", st.form.fields["caption"].text, "a statement half written leaves the form as it was")
	assert.Equal(t, "WITH cell_opts AS (SELECT 'By hand", st.buf)
}

// A query of constants is changed in its fields: the statement has the value,
// and the query is run, which computes the ones that read it too.
func TestAConstantIsSet(t *testing.T) {
	st := editingOf(t, "minimal")
	require.NoError(t, agentInserts(st, 1, mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: "settings", Text: "SELECT 'emea' AS region, 3 AS n, true AS weekdays"}))
	i := firstOf(st, mdnotebook.CellKindRecord, 0)
	key := st.keys[i]
	var asked []string
	st.ask = func(names ...string) { asked = append(asked, names...) }
	frame := func() {
		st.Render(1000, 600)
		st.apply()
	}
	frame()
	shown := st.constants[key]
	require.NotNil(t, shown.row)
	require.Contains(t, shown.fields, "region")

	// The keyboard was in the field, and is not any more.
	shown.fields["region"].text, shown.typing = "apac", "region"
	frame()
	assert.Contains(t, string(st.nb.Src), "SELECT 'apac' AS region, 3 AS n, true AS weekdays")
	assert.Equal(t, []string{"settings"}, asked)
	assert.Equal(t, key, st.keys[i])

	shown.fields["n"].text, shown.typing = "three", "n"
	frame()
	assert.Contains(t, string(st.nb.Src), "3 AS n", "what is no number is not written")
	assert.Equal(t, "3", shown.fields["n"].text)
	assert.Len(t, asked, 1)

	require.True(t, st.setConstant(key, "weekdays", "false"))
	assert.Contains(t, string(st.nb.Src), "false AS weekdays")
	st.step(false)
	assert.Contains(t, string(st.nb.Src), "true AS weekdays", "undone as any change")

	st.add(0, mdnotebook.CellKindRecord, addedConstants)
	assert.Equal(t, "settings_2", st.name)
	require.True(t, st.closeCell())
	at := cellOfRecord(st.nb, "settings_2")
	require.GreaterOrEqual(t, at, 0, "it is there to be changed, untouched as it is")
	assert.False(t, st.unfolded[st.keys[at]], "and shows its fields")
	st.step(false)
	assert.NotContains(t, string(st.nb.Src), "settings_2", "one step takes it back")
}

// A command takes the value that is being typed with it: a run, and a file
// that is written, are of what the fields show.
func TestAValueBeingTypedIsTakenByACommand(t *testing.T) {
	inst, server := windowAsking(t, "```sql\nSELECT 'emea' AS region, 3 AS n\n```\n\n^settings\n\n```sql\nSELECT (SELECT region FROM settings) AS r FROM src\n```\n\n^q\n")
	st := inst.cells
	shown := st.constantsOf(st.keyAt(0), &inst.nb.Cells[0])
	shown.field("region", "emea").text, shown.typing = "apac", "region"
	require.NoError(t, inst.settleTyping())
	require.NoError(t, st.desk.ask())
	ran(t, inst)
	assert.Contains(t, strings.Join(server.asked, "\n"), "'apac'")
	assert.NotContains(t, strings.Join(server.asked, "\n"), "'emea'")
	assert.Empty(t, shown.typing)

	shown = st.constantsOf(st.keyAt(0), &inst.nb.Cells[0])
	shown.field("n", "3").text, shown.typing = "three", "n"
	require.ErrorContains(t, inst.settleTyping(), "n is not a number")
	assert.Equal(t, "3", shown.fields["n"].text)
	require.NoError(t, inst.settleTyping(), "said once")
}
