package notebook

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// exportedPane is a mounted pane whose exports ask bus for the save dialog.
func exportedPane(t *testing.T, pane *EmbeddedPane, bus *dialogBus) (ex *Exports, ctx *app.StaticFrameContext) {
	t.Helper()
	mc := apptest.MountContext(t, "t.host")
	require.NoError(t, pane.Mount(mc))
	t.Cleanup(func() { _ = pane.Unmount(mc) })
	ex = pane.Exports()
	ex.bus, ex.ioCtx = bus, t.Context()
	ctx = app.NewStaticFrameContext(nil)
	return
}

// written waits for the export under way and lands it.
func written(t *testing.T, ex *Exports, ctx app.FrameContextI) (note string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for ex.Land(ctx) {
		require.True(t, time.Now().Before(deadline), "the export did not end in time")
		time.Sleep(2 * time.Millisecond)
	}
	return ex.TakeNote()
}

func exportProblem(ex *Exports) (s string) {
	if e, ok := ex.pane.problems.Snapshot().Source(sourceExport).Worst(); ok {
		s = e.Message + " " + e.CauseText
	}
	return
}

// A draft has no stored results. Its text is exported at any time; the
// file with results and the page wait for a live reading, write what it
// computed, sealed, and wait again once the text changes.
func TestADraftPaneExportsItsTextAndItsLiveResults(t *testing.T) {
	t.Cleanup(egui2test.Install())
	run := func(_ context.Context, _ string) ([]byte, error) { return streamOf(t, sizesRecord(3)), nil }
	pane, err := NewEmbeddedDraft(EmbedConfig{Host: "t.host", Key: "draft", Run: run})
	require.NoError(t, err)
	bus := &dialogBus{grant: true}
	ex, ctx := exportedPane(t, pane, bus)

	// No notebook yet: nothing to export.
	require.Error(t, ex.ExportText("sizes"))
	require.Error(t, ex.ExportFile("sizes"))
	assert.Equal(t, whyNothingToExport, ex.whyNot(false))

	require.NoError(t, pane.SetText([]byte(draftPaneText), nil))
	require.NoError(t, ex.ExportText("sizes"))
	note := written(t, ex, ctx)
	assert.Contains(t, note, "exported the text to sizes.md")
	bus.mu.Lock()
	assert.Equal(t, "sizes.md", bus.asked)
	assert.Equal(t, draftPaneText, string(bus.wrote))
	bus.wrote = nil
	bus.mu.Unlock()

	// Not run: no results to write.
	err = ex.ExportFile("sizes")
	require.Error(t, err)
	var refusal *app.OperationRefusal
	assert.ErrorAs(t, err, &refusal)
	assert.Equal(t, whyNotRun, ex.whyNot(true))

	until(t, pane, pane.Classified)
	require.NoError(t, pane.Run())
	until(t, pane, func() bool { started, ended := pane.Runs(); return started > 0 && ended == started })
	require.Equal(t, "live", pane.State().Reading)
	require.Empty(t, ex.whyNot(true))

	require.NoError(t, ex.ExportFile("sizes"))
	note = written(t, ex, ctx)
	require.Empty(t, exportProblem(ex))
	assert.Contains(t, note, "exported sizes.md with the results of 1 records to sizes.lading.arrow")
	bus.mu.Lock()
	dump := bus.wrote
	assert.Equal(t, "sizes"+exportSuffix, bus.asked)
	bus.mu.Unlock()
	require.NotEmpty(t, dump)

	// The file is one the notebook window opens, sealed over the results.
	to := newApp()
	withDialogs(t, to, &dialogBus{grant: true, name: "sizes.lading.arrow", file: dump})
	to.openFile()
	settle(t, to)
	require.Empty(t, to.problemText(sourceFileDoor))
	require.NotNil(t, to.doc)
	assert.Equal(t, "file sizes.lading.arrow · sizes.md", to.doc.origin)
	read(t, to)
	ck, err := query[CheckReport](t, to.Operations(), opCheckNotebook)
	require.NoError(t, err)
	assert.True(t, ck.Sealed, "the file's results are the notebook's: %v", ck.Problems)
	require.Len(t, to.nb.Records, 1)
	assert.True(t, strings.HasPrefix(to.nb.Records[0].Blob, liveBlobDir+"/"))
	blob, err := fs.ReadFile(to.doc.fsys, to.nb.Records[0].Blob)
	require.NoError(t, err)
	assert.Equal(t, mdnotebook.BlobHash(blob)+mdnotebook.RecordExt, strings.TrimPrefix(to.nb.Records[0].Blob, liveBlobDir+"/"))
	require.NoError(t, to.Unmount(nil))

	// The page is of the same results.
	host := &stageHost{}
	ctx.SetStageHost(host)
	bus.mu.Lock()
	bus.name, bus.wrote = "sizes.html", nil
	bus.mu.Unlock()
	ex.ShowPage("sizes")
	require.True(t, ex.PageShown())
	assert.True(t, ex.PageWantsFront())
	assert.False(t, ex.PageWantsFront(), "asked once")
	frames := func(done func() bool) {
		t.Helper()
		for range 5000 {
			ex.Land(ctx)
			ex.FramePage(ctx)
			c.CurrentApplicationState.StateManager.ScriptReset()
			if done() {
				return
			}
			time.Sleep(time.Millisecond)
		}
		require.Fail(t, "the page did not get there")
	}
	pg := &ex.page
	frames(func() bool { return pg.view != nil && pg.givenKey == ex.document().key })
	pg.take()
	frames(func() bool { return !pg.busy() })
	note = written(t, ex, ctx)
	require.Empty(t, exportProblem(ex))
	assert.Contains(t, note, "exported sizes.md as the page sizes.html")
	bus.mu.Lock()
	page := string(bus.wrote)
	assert.Equal(t, "sizes"+pageSuffix, bus.asked)
	bus.mu.Unlock()
	require.True(t, strings.HasPrefix(page, "<!DOCTYPE html>"))
	assert.Contains(t, page, "<table>")
	assert.Contains(t, page, "102", "a value of the run is on the page")

	// A text with another record: it was not run, and the page has
	// nothing to show.
	require.NoError(t, pane.SetText([]byte(strings.Replace(draftPaneText, "FROM system.parts_sizes", "FROM system.parts_sizes WHERE size > 0", 1)), nil))
	assert.Equal(t, whyNotRun, ex.whyNot(true))
	require.Error(t, ex.ExportFile("sizes"))
	ex.FramePage(ctx)
	c.CurrentApplicationState.StateManager.ScriptReset()
	assert.False(t, pg.busy())
	ex.ClosePage()
	assert.False(t, ex.PageShown())
}

// A pane over a notebook with a directory exports what the directory
// stores, as the notebook window does, without a run.
func TestAPaneWithADirectoryExportsWhatItStores(t *testing.T) {
	t.Cleanup(egui2test.Install())
	text, err := fs.ReadFile(samples.FS(), "report.md")
	require.NoError(t, err)
	pane, err := NewEmbedded(text, EmbedConfig{Host: "t.host", Key: "report", Files: samples.FS(),
		Run: func(context.Context, string) ([]byte, error) { return nil, assert.AnError }})
	require.NoError(t, err)
	bus := &dialogBus{grant: true}
	ex, ctx := exportedPane(t, pane, bus)
	require.Empty(t, ex.whyNot(true))
	d := ex.document()
	require.NotNil(t, d)
	assert.Positive(t, d.results)
	assert.Same(t, d, ex.document(), "the same text and results, the same document")

	require.NoError(t, ex.ExportFile("report"))
	note := written(t, ex, ctx)
	require.Empty(t, exportProblem(ex))
	assert.Contains(t, note, "exported report.md with the results of")
	bus.mu.Lock()
	dump := bus.wrote
	bus.mu.Unlock()
	f, err := readNotebookFile(t.Context(), "report.lading.arrow", dump, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"report.md"}, f.paths)
	for p, want := range d.files {
		got, rErr := fs.ReadFile(f.fsys, p)
		require.NoError(t, rErr, p)
		assert.Equal(t, want, got, p)
	}

	// A dialog the person closed writes nothing and is no failure; a host
	// without one is refused with the reason.
	bus.mu.Lock()
	bus.grant, bus.wrote = false, nil
	bus.mu.Unlock()
	require.NoError(t, ex.ExportText("report"))
	assert.Empty(t, written(t, ex, ctx))
	assert.Empty(t, exportProblem(ex))
	ex.bus = nil
	err = ex.ExportText("report")
	require.Error(t, err)
	assert.Contains(t, err.Error(), whyNoHostFiles)
}
