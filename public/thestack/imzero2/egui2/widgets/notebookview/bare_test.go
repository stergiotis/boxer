package notebookview_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// A renderer is asked for the picture alone unless the host has the cell
// open, and always while exporting.
func TestARendererIsAskedForItsControlsOnlyWhereTheHostSaysSo(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var bare []bool
	notebookview.RegisterRenderer("test-bare", func(*c.WidgetIdStack) (notebookview.CellRenderer, func()) {
		return func(*mdnotebook.Result) string {
			bare = append(bare, notebookview.Bare())
			return ""
		}, nil
	})
	nb, err := mdnotebook.Read([]byte("```sql test-bare\nWITH cell_opts AS (SELECT ' The first. ' AS caption) SELECT 1 AS a\n```\n\n```sql test-bare\nSELECT 2 AS a\n```\n"))
	require.NoError(t, err)
	v := notebookview.New(c.NewWidgetIdStack(), "t", notebookview.Options{Plain: true})
	defer v.Close()
	v.SetNotebook(nb, nil)
	v.Render()
	assert.Equal(t, []bool{true, true}, bare, "a page is read")

	bare = nil
	v.Opts.Controls = func(i int) bool { return i == 1 }
	v.Render()
	assert.Equal(t, []bool{true, false}, bare)
	assert.False(t, notebookview.Bare(), "outside a cell nothing is asked for")

	bare = nil
	ex := v.NewExport(notebookview.ExportOptions{})
	for range 400 {
		if ex.Frame() {
			break
		}
	}
	assert.NotContains(t, bare[len(bare)-4:], false, "a picture has no controls")
	cells := ex.Cells([][]byte{[]byte("<svg/>"), []byte("<svg/>")})
	assert.Equal(t, "The first.", cells[0].Caption)
	assert.Empty(t, cells[1].Caption)
}
