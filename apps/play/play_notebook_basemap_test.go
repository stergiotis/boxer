package play

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookcells"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// countedTiles answers every tile with png, or fails it where png is nil.
type countedTiles struct {
	png   []byte
	calls atomic.Int32
}

func (inst *countedTiles) Get(context.Context, string) ([]byte, error) {
	inst.calls.Add(1)
	if inst.png == nil {
		return nil, errors.New("refused")
	}
	return inst.png, nil
}

func onePixelTile(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))))
	return buf.Bytes()
}

const locatedCell = "```sql graphview\n" +
	"WITH edges AS (SELECT 'a' AS source, 'a' AS target),\n" +
	"     vertices AS (SELECT 'a' AS id, 47.1 AS lat, 7.2 AS lon)\n" +
	"SELECT * FROM edges\n```\n"

// A located graph in a notebook lies over the basemap where the host hands
// the view a fetcher, and over the country outlines where it hands none or
// the server does not answer: with a server configured, neither is a blank.
func TestALocatedNotebookGraphHasSomethingUnderIt(t *testing.T) {
	t.Setenv("BOXER_MAP_TILE_URL", "http://tiles.example/{z}/{x}/{y}.png")
	nb, err := mdnotebook.Read([]byte(locatedCell))
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		tiles    *countedTiles
		settled  func(d *GraphviewDriver) bool
		outlined bool
		says     string
		notes    string
	}{
		{name: "no fetcher", settled: func(d *GraphviewDriver) bool { return d.pm != nil }, outlined: true,
			says: "over country outlines (tiles are not fetched here)"},
		{name: "refused", tiles: &countedTiles{}, settled: (*GraphviewDriver).tilesFailing, outlined: true,
			says: "over country outlines", notes: "the basemap could not be fetched"},
		{name: "answered", tiles: &countedTiles{png: onePixelTile(t)},
			settled: func(d *GraphviewDriver) bool { return d.pm != nil && d.pm.Stats().TileLoad > 0 }, says: "over a basemap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(egui2test.Install())
			panel := notebookPanels["graphview"](c.NewWidgetIdStack())
			d := panel.(graphviewPanel).driver
			if tc.tiles != nil {
				d.tiles = tc.tiles
			}
			res, err := mdnotebook.Evaluate(nb.Cells[0].Body, nil)
			require.NoError(t, err)
			defer res.Release()
			frame := func() {
				reason := renderNotebookCell(panel, res)
				c.CurrentApplicationState.StateManager.ScriptReset()
				require.Empty(t, reason)
			}
			for until := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
				frame()
				if tc.settled(d) {
					break
				}
				require.True(t, time.Now().Before(until), "the map did not settle: %+v", d.pm.Health())
			}
			assert.Contains(t, d.statusLine(), tc.says)
			if tc.notes == "" {
				assert.NotContains(t, d.statusNotes(), "basemap")
			} else {
				assert.Contains(t, d.statusNotes(), tc.notes)
			}
			assert.Equal(t, tc.outlined, !d.tiled() || d.tilesFailing())
			if tc.tiles != nil {
				assert.Positive(t, tc.tiles.calls.Load())
			}
			notebookPanelClose(panel)()
			assert.Nil(t, d.pm, "closing the cell stops the map's workers")
		})
	}
}

// Both renderers that draw on a map take the fetcher the view was handed.
func TestNotebookMapsFetchThroughTheHostsFetcher(t *testing.T) {
	t.Setenv("BOXER_MAP_TILE_URL", "http://tiles.example/{z}/{x}/{y}.png")
	for name, text := range map[string]string{
		"graphview":                  locatedCell,
		notebookcells.RendererPoints: "```sql points\nSELECT 47.1 AS lat, 7.2 AS lon, 'Biel' AS label\n```\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(egui2test.Install())
			nb, err := mdnotebook.Read([]byte(text))
			require.NoError(t, err)
			tiles := &countedTiles{png: onePixelTile(t)}
			// The first frames have no fetcher: a map built without one is
			// built again.
			v := notebookview.New(c.NewWidgetIdStack(), "t", notebookview.Options{Plain: true})
			defer v.Close()
			v.SetNotebook(nb, nil)
			frame := func() {
				v.Render()
				c.CurrentApplicationState.StateManager.ScriptReset()
			}
			for range 3 {
				frame()
			}
			require.Zero(t, tiles.calls.Load())
			v.Opts.Basemap = tiles
			for until := time.Now().Add(5 * time.Second); tiles.calls.Load() == 0; time.Sleep(2 * time.Millisecond) {
				require.True(t, time.Now().Before(until), "no tile was asked for")
				frame()
			}
		})
	}
}

// The plain wheel over a located graph's map scrolls the notebook around it
// and zooms the map in play's own tab; ctrl+scroll zooms it in both.
func TestTheWheelOverALocatedGraphIsThePagesInANotebook(t *testing.T) {
	nb, err := mdnotebook.Read([]byte(locatedCell))
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		build func() PanelI
		wheel bool
		hint  string
	}{
		{name: "notebook", build: func() PanelI { return notebookPanels["graphview"](c.NewWidgetIdStack()) },
			hint: " · ctrl+scroll zooms the map"},
		{name: "play", build: func() PanelI { return graphviewPanel{driver: NewGraphviewDriver(c.NewWidgetIdStack(), nil)} },
			wheel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(egui2test.Install())
			panel := tc.build()
			d := panel.(graphviewPanel).driver
			defer d.closeHost()
			res, err := mdnotebook.Evaluate(nb.Cells[0].Body, nil)
			require.NoError(t, err)
			defer res.Release()
			sm := c.CurrentApplicationState.StateManager
			frame := func(wheel *c.CanvasWheelValue) {
				if d.pm != nil {
					// The pointer rests on the map throughout: a map it has
					// left handles no input.
					canvas, _ := d.pm.Handles()
					sm.ScriptCanvasCursor(canvas, c.CanvasCursorValue{PosX: 50, PosY: 50})
					if wheel != nil {
						sm.ScriptCanvasWheel(canvas, *wheel)
					}
				}
				require.Empty(t, renderNotebookCell(panel, res))
				sm.ScriptReset()
			}
			settle := func() float64 {
				for until := time.Now().Add(600 * time.Millisecond); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
					frame(nil)
				}
				return d.pm.View().Zoom()
			}
			frame(nil)
			before := settle()
			frame(&c.CanvasWheelValue{Zoom: 1, ScrollY: -120, HoverX: 50, HoverY: 50})
			after := settle()
			if tc.wheel {
				require.Less(t, after, before, "the wheel zooms the map out")
			} else {
				require.InDelta(t, before, after, 1e-9, "the wheel is the page's")
			}
			frame(&c.CanvasWheelValue{Zoom: 0.5, HoverX: 50, HoverY: 50})
			require.Less(t, settle(), after, "ctrl+scroll zooms the map out")

			assert.Equal(t, tc.hint, d.wheelNote())
			d.exporting = true
			assert.Empty(t, d.wheelNote(), "a picture in a page names no gesture")
		})
	}
}
