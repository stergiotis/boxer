package notebook

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// A query is offered the queries above it, a chart all of them, each with the
// columns its result has.
func TestTheOpenCellIsOfferedTheQueriesItMayRead(t *testing.T) {
	ed := editingOf(t, "minimal")
	ed.Render(1000, 600)
	first := firstOf(ed, mdnotebook.CellKindRecord, 0)
	second := firstOf(ed, mdnotebook.CellKindRecord, first+1)
	require.Positive(t, second)

	openAt(ed, first)
	tables, opts := ed.assistTables()
	assert.Empty(t, tables, "no query stands above the first")
	assert.False(t, opts.HostTablesOnly)

	openAt(ed, second)
	tables, _ = ed.assistTables()
	require.Len(t, tables, 1)
	assert.Equal(t, ed.nb.Cells[first].Name, tables[0].Name)
	assert.NotEmpty(t, tables[0].Columns)

	openAt(ed, firstOf(ed, mdnotebook.CellKindPresentation, 0))
	tables, opts = ed.assistTables()
	assert.Len(t, tables, len(queriesOf(ed.nb)))
	assert.True(t, opts.HostTablesOnly, "a chart asks no server")
}
