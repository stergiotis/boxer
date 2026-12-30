package play

import (
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// A host's own tables are offered before the endpoint answers, and in place
// of it for a text that is not sent there.
func TestSqlAssistOffersTheHostsTables(t *testing.T) {
	t.Cleanup(egui2test.Install())
	readings := SqlTable{Name: "readings", Columns: []SqlColumn{{Name: "lag_ms", Type: "Float64"}, {Name: "region", Type: "String"}}}
	at := func(opts SqlAssistOptions, sql string, caret int) (texts []string) {
		ids := c.NewWidgetIdStack()
		a, ed := NewSqlAssist(ids, "list", nil), sqleditor.New(ids, "t")
		a.SetTables(1, []SqlTable{readings}, opts)
		ed.SetCaretForTest(uint64(caret))
		res := ed.Bind(sqleditor.Frame{Value: &sql})
		// What the statement reads is parsed off the frame.
		for deadline := time.Now().Add(5 * time.Second); res.Scope == nil && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			res = ed.Bind(sqleditor.Frame{Value: &sql})
		}
		require.NotNil(t, res.Scope)
		a.refresh(res)
		for _, i := range a.result.Matches {
			texts = append(texts, a.result.Items[i].Text)
		}
		return
	}
	from := "SELECT 1 FROM rea"
	assert.Contains(t, at(SqlAssistOptions{}, from, len(from)), "readings")
	assert.Contains(t, at(SqlAssistOptions{HostTablesOnly: true}, from, len(from)), "readings")

	sql := "SELECT  FROM readings"
	open := at(SqlAssistOptions{}, sql, len("SELECT "))
	require.NotEmpty(t, open)
	assert.Contains(t, open, "lag_ms")
	assert.Greater(t, len(open), 2, "the build's functions stand beside the columns")
	only := at(SqlAssistOptions{HostTablesOnly: true}, sql, len("SELECT "))
	assert.Contains(t, only, "lag_ms")
	assert.Contains(t, only, "region")
	for _, name := range only {
		assert.NotContains(t, name, "LW_", "nothing is computed in a chart")
	}
}

func TestSqlColumnsOfNamesClickHousesTypes(t *testing.T) {
	got := SqlColumnsOf(arrow.NewSchema([]arrow.Field{
		{Name: "t", Type: &arrow.TimestampType{Unit: arrow.Millisecond, TimeZone: "UTC"}},
		{Name: "tags", Type: arrow.ListOf(arrow.BinaryTypes.String)},
		{Name: "kind", Type: &arrow.DictionaryType{IndexType: arrow.PrimitiveTypes.Int8, ValueType: arrow.BinaryTypes.String}},
		{Name: "pair", Type: arrow.StructOf(arrow.Field{Name: "a", Type: arrow.PrimitiveTypes.Int8})},
	}, nil))
	assert.Equal(t, []SqlColumn{{"t", "DateTime64(3, 'UTC')"}, {"tags", "Array(String)"}, {"kind", "String"}, {"pair", ""}}, got)
}
