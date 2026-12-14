package mdnotebook_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
)

func readText(t *testing.T, text []byte) *mdnotebook.Notebook {
	t.Helper()
	nb, err := mdnotebook.Read(text)
	require.NoError(t, err)
	return nb
}

func kinds(nb *mdnotebook.Notebook) (out []string) {
	for i := range nb.Cells {
		out = append(out, nb.Cells[i].Kind.String())
	}
	return
}

// A notebook is written from nothing one cell at a time, and reads back as
// the cells that were written.
func TestInsertCellBuildsANotebookFromNothing(t *testing.T) {
	nb := &mdnotebook.Notebook{}
	text, err := mdnotebook.InsertCell(nb, 0, mdnotebook.CellSpec{Kind: mdnotebook.CellKindProse, Text: "# Orders\n\nWhat was sold."})
	require.NoError(t, err)
	nb = readText(t, text)
	text, err = mdnotebook.InsertCell(nb, len(nb.Cells), mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: "orders", Text: "SELECT 1 AS n"})
	require.NoError(t, err)
	nb = readText(t, text)
	text, err = mdnotebook.InsertCell(nb, len(nb.Cells), mdnotebook.CellSpec{Kind: mdnotebook.CellKindPresentation, Renderer: "table", Text: "SELECT n FROM orders"})
	require.NoError(t, err)
	nb = readText(t, text)

	assert.Equal(t, []string{"prose", "record", "presentation"}, kinds(nb))
	assert.Equal(t, "orders", nb.Cells[1].Name)
	assert.Equal(t, "SELECT 1 AS n", strings.TrimSpace(nb.Cells[1].Body))
	assert.Equal(t, "table", nb.Cells[2].Renderer)
	assert.True(t, strings.HasSuffix(string(text), "\n"))
	assert.NotContains(t, string(text), "\n\n\n", "one blank line between cells")
}

// A cell written before another leaves every other cell's bytes as they
// were.
func TestInsertCellKeepsTheOtherCells(t *testing.T) {
	for _, name := range samples.Names() {
		nb := sample(t, name)
		for at := 0; at <= len(nb.Cells); at++ {
			text, err := mdnotebook.InsertCell(nb, at, mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: "inserted_here", Text: "SELECT 42 AS answer"})
			require.NoError(t, err, name)
			got := readText(t, text)
			var names []string
			for i := range got.Cells {
				if got.Cells[i].Kind == mdnotebook.CellKindRecord {
					names = append(names, got.Cells[i].Name)
				}
			}
			assert.Contains(t, names, "inserted_here", name)
			for i := range nb.Cells {
				cell := &nb.Cells[i]
				if cell.Kind == mdnotebook.CellKindProse {
					continue
				}
				assert.Contains(t, string(text), strings.TrimSpace(string(nb.Src[cell.Start:cell.Stop])), "%s: cell %d kept", name, i)
			}
		}
	}
}

func TestReplaceCellWritesOneCellAnew(t *testing.T) {
	nb := sample(t, "minimal.md")
	at := -1
	for i := range nb.Cells {
		if nb.Cells[i].Kind == mdnotebook.CellKindRecord {
			at = i
			break
		}
	}
	require.GreaterOrEqual(t, at, 0)
	text, err := mdnotebook.ReplaceCell(nb, at, mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: nb.Cells[at].Name, Text: "SELECT 7 AS seven"})
	require.NoError(t, err)
	got := readText(t, text)
	require.Len(t, got.Cells, len(nb.Cells))
	assert.Equal(t, kinds(nb), kinds(got))
	assert.Equal(t, "SELECT 7 AS seven", strings.TrimSpace(got.Cells[at].Body))
	for i := range nb.Cells {
		if i != at {
			assert.Equal(t, strings.TrimSpace(string(nb.Src[nb.Cells[i].Start:nb.Cells[i].Stop])),
				strings.TrimSpace(string(got.Src[got.Cells[i].Start:got.Cells[i].Stop])), "cell %d kept", i)
		}
	}
}

func TestRemoveCellTakesOneCellOut(t *testing.T) {
	nb := sample(t, "minimal.md")
	for i := range nb.Cells {
		if nb.Cells[i].Kind != mdnotebook.CellKindRecord {
			continue
		}
		text, err := mdnotebook.RemoveCell(nb, i)
		require.NoError(t, err)
		got := readText(t, text)
		for j := range got.Cells {
			assert.NotEqual(t, nb.Cells[i].Name, got.Cells[j].Name)
		}
		assert.NotContains(t, string(text), "^"+nb.Cells[i].Name+"\n")
		return
	}
	t.Fatal("the sample has no record")
}

// Removing the only cell leaves an empty text, which is a draft's state
// zero and not a notebook with a blank line.
func TestRemoveTheOnlyCellLeavesNothing(t *testing.T) {
	text, err := mdnotebook.InsertCell(&mdnotebook.Notebook{}, 0, mdnotebook.CellSpec{Kind: mdnotebook.CellKindProse, Text: "one line"})
	require.NoError(t, err)
	nb := readText(t, text)
	require.Len(t, nb.Cells, 1)
	text, err = mdnotebook.RemoveCell(nb, 0)
	require.NoError(t, err)
	assert.Empty(t, strings.TrimSpace(string(text)))
}

func TestCellEditsRefuseWhatCannotBeWritten(t *testing.T) {
	nb := sample(t, "minimal.md")
	record := mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: "r", Text: "SELECT 1"}
	for name, call := range map[string]func() ([]byte, error){
		"insert past the end":  func() ([]byte, error) { return mdnotebook.InsertCell(nb, len(nb.Cells)+1, record) },
		"insert before zero":   func() ([]byte, error) { return mdnotebook.InsertCell(nb, -1, record) },
		"replace past the end": func() ([]byte, error) { return mdnotebook.ReplaceCell(nb, len(nb.Cells), record) },
		"remove past the end":  func() ([]byte, error) { return mdnotebook.RemoveCell(nb, len(nb.Cells)) },
		"a cell with no text": func() ([]byte, error) {
			return mdnotebook.InsertCell(nb, 0, mdnotebook.CellSpec{Kind: mdnotebook.CellKindProse, Text: " \n"})
		},
		"a record with no name": func() ([]byte, error) {
			return mdnotebook.InsertCell(nb, 0, mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Text: "SELECT 1"})
		},
		"a name that is not an identifier": func() ([]byte, error) {
			return mdnotebook.InsertCell(nb, 0, mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: "two words", Text: "SELECT 1"})
		},
		"a media cell": func() ([]byte, error) {
			return mdnotebook.InsertCell(nb, 0, mdnotebook.CellSpec{Kind: mdnotebook.CellKindMedia, Text: "x"})
		},
	} {
		_, err := call()
		assert.Error(t, err, name)
	}
}

// A statement that holds a fence of its own is written under a longer one,
// so it cannot close its cell.
func TestInsertCellFencesAStatementThatHoldsBackticks(t *testing.T) {
	stmt := "SELECT '```' AS fence"
	text, err := mdnotebook.InsertCell(&mdnotebook.Notebook{}, 0, mdnotebook.CellSpec{Kind: mdnotebook.CellKindRecord, Name: "f", Text: stmt})
	require.NoError(t, err)
	nb := readText(t, text)
	require.Len(t, nb.Cells, 1)
	assert.Equal(t, stmt, strings.TrimSpace(nb.Cells[0].Body))
	// The only problem is the one every record of a draft has.
	for _, p := range nb.Problems {
		assert.Equal(t, "f", p.Record, p.Text)
	}
}
