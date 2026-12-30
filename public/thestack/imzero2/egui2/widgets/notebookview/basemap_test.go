package notebookview_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan"
)

type noTile struct{}

func (*noTile) Get(context.Context, string) ([]byte, error) { return nil, assert.AnError }

// A renderer is handed the host's tile fetcher while its cell is drawn, and
// none where the host has none, outside a cell, or for an export.
func TestARendererIsHandedTheHostsTileFetcher(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var got []portolan.TileFetcherI
	notebookview.RegisterRenderer("test-basemap", func(*c.WidgetIdStack) (notebookview.CellRenderer, func()) {
		return func(*mdnotebook.Result) string {
			got = append(got, notebookview.Basemap())
			return ""
		}, nil
	})
	nb, err := mdnotebook.Read([]byte("```sql test-basemap\nSELECT 1 AS a\n```\n"))
	require.NoError(t, err)
	v := notebookview.New(c.NewWidgetIdStack(), "t", notebookview.Options{Plain: true})
	defer v.Close()
	v.SetNotebook(nb, nil)
	v.Render()
	require.Len(t, got, 1)
	assert.Nil(t, got[0], "the host handed none")

	tiles := &noTile{}
	v.Opts.Basemap = tiles
	v.Render()
	require.Len(t, got, 2)
	assert.Same(t, tiles, got[1])
	assert.Nil(t, notebookview.Basemap(), "outside a cell there is none")

	got = nil
	ex := v.NewExport(notebookview.ExportOptions{})
	for range 400 {
		if ex.Frame() {
			break
		}
	}
	require.NotEmpty(t, got)
	for _, f := range got {
		assert.Nil(t, f, "a picture does not wait for a server")
	}
}
