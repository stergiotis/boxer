package notebookview_test

import (
	"html"
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/fixture"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/nbhtml"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// take runs an export to its end and returns the frames it took.
func take(t *testing.T, ex *notebookview.Export) (frames int) {
	t.Helper()
	for frames = 1; frames <= 1000; frames++ {
		taken := ex.Frame()
		c.CurrentApplicationState.StateManager.ScriptReset()
		if taken {
			return
		}
	}
	require.Fail(t, "the export did not come to an end")
	return
}

// An export takes one stream per cell a renderer draws, each under an id
// prefix of its own, and leaves tables and refused cells to the page.
func TestExportTakesAPicturePerDrawnCell(t *testing.T) {
	t.Cleanup(egui2test.Install())
	src, err := fs.ReadFile(fixture.FS(), fixture.Name)
	require.NoError(t, err)
	nb, err := mdnotebook.Read(src)
	require.NoError(t, err)
	v := notebookview.New(c.NewWidgetIdStack(), "t", notebookview.Options{Statements: notebookview.StatementsHidden, Plain: true})
	defer v.Close()
	v.SetNotebook(nb, fixture.FS())

	ex := v.NewExport(notebookview.ExportOptions{TableRows: 2})
	assert.False(t, ex.Taking(), "the notebook is drawn whole first")
	take(t, ex)
	assert.InDelta(t, nbhtml.DefaultWidthPt, ex.Width(), 0)

	var charts []int
	for i := range nb.Cells {
		if nb.Cells[i].Kind == mdnotebook.CellKindPresentation && nb.Cells[i].Renderer == "chart" {
			charts = append(charts, i)
		}
	}
	require.Len(t, charts, 2)
	pictures := ex.Pictures()
	prefixes := map[string]bool{}
	drawn := map[int]bool{}
	for _, p := range pictures {
		assert.NotEmpty(t, p.Stream, p.Name)
		assert.False(t, prefixes[p.IdPrefix], "an id prefix is one picture's")
		prefixes[p.IdPrefix] = true
		drawn[p.Cell] = true
		assert.True(t, strings.HasPrefix(p.Name, nb.Cells[p.Cell].Renderer), p.Name)
		assert.NotEqual(t, mdnotebook.RendererTable, nb.Cells[p.Cell].Renderer, "a table is the page's, not a picture")
	}
	for _, i := range charts {
		assert.True(t, drawn[i], "a cell its renderer draws is a picture")
	}

	// Every picture came back: the cells hold them, and the tables are cut
	// at the bound and say what they hold.
	svgs := make([][]byte, len(pictures))
	for k := range svgs {
		svgs[k] = []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	}
	cells := ex.Cells(svgs)
	require.Len(t, cells, len(nb.Cells))
	tables, refused := 0, 0
	for i := range cells {
		cell := &nb.Cells[i]
		switch {
		case drawn[i]:
			assert.NotEmpty(t, cells[i].Picture)
			assert.Nil(t, cells[i].Table)
		case cells[i].Table != nil:
			tables++
			tb := cells[i].Table
			assert.NotEmpty(t, tb.Columns)
			assert.LessOrEqual(t, len(tb.Rows), 2)
			assert.GreaterOrEqual(t, tb.Total, int64(len(tb.Rows)))
			for _, row := range tb.Rows {
				assert.Len(t, row, len(tb.Columns))
			}
		case cell.Kind == mdnotebook.CellKindPresentation:
			refused++
			require.NotEmpty(t, cells[i].Notes, "a cell with no answer says why")
			assert.Equal(t, nbhtml.ToneError, cells[i].Notes[0].Tone)
			assert.NotEmpty(t, cells[i].Title, "and is headed, as the view heads it")
		}
	}
	assert.Positive(t, tables)
	assert.Positive(t, refused, "the fixture holds cells that are refused")

	// A picture that did not come back leaves its cell saying so.
	cells = ex.Cells(nil)
	for i := range cells {
		if drawn[i] {
			assert.Empty(t, cells[i].Picture)
			require.NotEmpty(t, cells[i].Notes)
			assert.Equal(t, nbhtml.ToneError, cells[i].Notes[len(cells[i].Notes)-1].Tone)
		}
	}

	// The page is put together from it.
	st := v.ExportStatus()
	assert.Equal(t, "results match their queries", st.Label)
	assert.Equal(t, nbhtml.ToneSuccess, st.Tone)
	page, err := nbhtml.Render(ex.Page(svgs, fixture.Name, fixture.FS(), nil))
	require.NoError(t, err)
	assert.Contains(t, string(page), "<svg")
	assert.Contains(t, string(page), "<table>")
	assert.Contains(t, string(page), `<audio controls`)

	// Every record cell is in the page with its statement, and every cell
	// that was answered says from what; a page without the queries has none.
	asText := html.EscapeString(strings.TrimRight(firstRecord(t, nb).Body, "\n"))
	assert.Contains(t, string(page), asText)
	for i := range cells {
		switch {
		case nb.Cells[i].Kind == mdnotebook.CellKindRecord:
			require.NotNil(t, cells[i].Query)
			assert.GreaterOrEqual(t, cells[i].Query.Rows, int64(0), nb.Cells[i].Name)
		case drawn[i]:
			assert.NotEmpty(t, cells[i].Sources)
		}
	}
	bare := v.NewExport(notebookview.ExportOptions{NoQueries: true})
	take(t, bare)
	page, err = nbhtml.Render(bare.Page(svgs, fixture.Name, fixture.FS(), nil))
	require.NoError(t, err)
	assert.NotContains(t, string(page), asText)
}

func firstRecord(t *testing.T, nb *mdnotebook.Notebook) *mdnotebook.Cell {
	t.Helper()
	for i := range nb.Cells {
		if nb.Cells[i].Kind == mdnotebook.CellKindRecord {
			return &nb.Cells[i]
		}
	}
	require.Fail(t, "the notebook holds no record")
	return nil
}

// A view that holds no notebook has nothing to take.
func TestExportOfNoNotebook(t *testing.T) {
	t.Cleanup(egui2test.Install())
	v := notebookview.New(c.NewWidgetIdStack(), "t", notebookview.Options{})
	defer v.Close()
	ex := v.NewExport(notebookview.ExportOptions{})
	assert.Equal(t, 1, take(t, ex))
	assert.Empty(t, ex.Pictures())
	assert.Empty(t, ex.Cells(nil))
}

func TestExportUnrunStatusAndFallbackNote(t *testing.T) {
	t.Cleanup(egui2test.Install())
	src := "# Unrun\n\n```sql unknown_renderer\nSELECT 1 AS a\n```\n\n```sql\nSELECT 1 AS a\n```\n\n^r\n"
	nb, err := mdnotebook.Read([]byte(src))
	require.NoError(t, err)

	v := notebookview.New(c.NewWidgetIdStack(), "unrun", notebookview.Options{Statements: notebookview.StatementsHidden, Plain: true})
	defer v.Close()
	v.Set(notebookview.PrepareFrom(nb, notebookview.Source{Unrun: true}))

	st := v.ExportStatus()
	assert.Equal(t, "not run", st.Label)
	assert.Zero(t, st.Tone)

	ex := v.NewExport(notebookview.ExportOptions{})
	cells := ex.Cells(nil)
	require.Len(t, cells, len(nb.Cells))
	require.NotEmpty(t, cells[1].Notes)
	assert.Zero(t, cells[1].Notes[0].Tone, "unrun refusal note should be neutral, not error")

	// Unknown renderer folded before export still keeps its noRenderer note.
	src2 := "# Fallback\n\n```sql nosuch_viz\nSELECT 1 AS a\n```\n"
	nb2, err := mdnotebook.Read([]byte(src2))
	require.NoError(t, err)
	v2 := notebookview.New(c.NewWidgetIdStack(), "fallback", notebookview.Options{})
	defer v2.Close()
	v2.Set(notebookview.PrepareFrom(nb2, notebookview.Source{}))
	v2.FoldAll(true)
	ex2 := v2.NewExport(notebookview.ExportOptions{})
	cells2 := ex2.Cells(nil)
	require.Len(t, cells2, len(nb2.Cells))
	require.NotEmpty(t, cells2[1].Notes)
	assert.Contains(t, cells2[1].Notes[0].Text, "nosuch_viz")
}
