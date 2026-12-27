package notebook

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// stageHost draws every picture of a stage as a small SVG that names it.
type stageHost struct {
	stages []app.Stage
}

func (inst *stageHost) RenderStage(stage app.Stage) (job string, refusal string) {
	inst.stages = append(inst.stages, stage)
	return "stage-1", ""
}

func (inst *stageHost) StageResult(job string) (res app.StageResult) {
	st := inst.stages[len(inst.stages)-1]
	res.Phase = app.StagePhaseCompleted
	for _, p := range st.Pictures {
		res.Pictures = append(res.Pictures, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><title>`+p.Name+`</title></svg>`))
	}
	return
}

// pageFrames draws the Page tab until done says so.
func pageFrames(t *testing.T, inst *App, ctx app.FrameContextI, done func() bool) {
	t.Helper()
	for range 5000 {
		inst.landPage(ctx)
		inst.renderPage(ctx)
		c.CurrentApplicationState.StateManager.ScriptReset()
		if done() {
			return
		}
	}
	require.Fail(t, "the page did not get there")
}

// The Page tab prepares the stored reading, Save… takes a stream per cell a
// renderer draws, the host draws them, and the page goes to the file the
// person chose.
func TestThePageIsSavedAsOneHTMLFile(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	bus := &dialogBus{grant: true, name: "report.html"}
	withDialogs(t, inst, bus)
	require.NoError(t, inst.openSample("report"))
	read(t, inst)

	host := &stageHost{}
	ctx := app.NewStaticFrameContext(nil)
	ctx.SetStageHost(host)
	inst.showPage()
	pg := &inst.page
	pageFrames(t, inst, ctx, func() bool { return pg.view != nil && pg.givenKey == inst.textKey })
	require.False(t, pg.busy())

	inst.page.take()
	require.True(t, pg.busy())
	pageFrames(t, inst, ctx, func() bool { return !pg.busy() })
	require.Len(t, host.stages, 1)
	stage := host.stages[0]
	require.NotEmpty(t, stage.Pictures, "the report holds cells a renderer draws")
	assert.Zero(t, stage.BackgroundRgba, "the page's background shows through a picture")
	assert.False(t, stage.EmbedFonts, "the page holds each face once")
	assert.Positive(t, stage.WidthPt)
	for _, p := range stage.Pictures {
		assert.NotEmpty(t, p.Stream, p.Name)
		assert.NotEmpty(t, p.IdPrefix, p.Name)
	}

	settle(t, inst)
	require.Empty(t, inst.problemText(sourceFileDoor))
	assert.Contains(t, inst.note, "exported report.md as the page report.html")
	bus.mu.Lock()
	page := string(bus.wrote)
	assert.Equal(t, "report"+pageSuffix, bus.asked)
	bus.mu.Unlock()
	require.True(t, strings.HasPrefix(page, "<!DOCTYPE html>"))
	assert.Contains(t, page, "<title>"+stage.Pictures[0].Name+"</title>", "a picture the host drew is in the page")
	assert.Contains(t, page, "<table>")
	assert.Contains(t, page, "<audio controls")
	assert.NotContains(t, page, "<script")
	assert.Contains(t, page, `id="query:stats"`, "the page has the queries")
	assert.Contains(t, page, `href="#query:stats"`, "and its figures lead to them")

	// Left out, the page holds no statement.
	pg.noQueries = true
	inst.page.take()
	pageFrames(t, inst, ctx, func() bool { return !pg.busy() })
	settle(t, inst)
	bus.mu.Lock()
	page = string(bus.wrote)
	bus.mu.Unlock()
	assert.NotContains(t, page, "SELECT")
	assert.NotContains(t, page, "#query:")
	require.NoError(t, inst.Unmount(nil))
}

// A click on a figure in the preview opens the query it was read from, as
// the page's link does.
func TestAFigureOfThePreviewLeadsToItsQuery(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	require.NoError(t, inst.openSample("report"))
	read(t, inst)
	ctx := app.NewStaticFrameContext(nil)
	inst.showPage()
	pg := &inst.page
	pageFrames(t, inst, ctx, func() bool { return pg.view != nil && pg.givenKey == inst.textKey })
	pg.follow([]notebookview.ValClick{{Record: "stats", Column: "worst_ms"}})
	assert.True(t, pg.unfolded["stats"])
	pg.noQueries = true
	pg.follow([]notebookview.ValClick{{Record: "slowest", Column: "region"}})
	assert.False(t, pg.unfolded["slowest"], "a page without the queries leads nowhere")
	require.NoError(t, inst.Unmount(nil))
}

// A host that draws nothing off the window writes no page, and the board
// says why.
func TestThePageNeedsAHostThatDrawsOffTheWindow(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	bus := &dialogBus{grant: true, name: "report.html"}
	withDialogs(t, inst, bus)
	require.NoError(t, inst.openSample("report"))
	read(t, inst)
	ctx := app.NewStaticFrameContext(nil)
	inst.showPage()
	pg := &inst.page
	pageFrames(t, inst, ctx, func() bool { return pg.view != nil && pg.givenKey == inst.textKey })
	inst.page.take()
	pageFrames(t, inst, ctx, func() bool { return !pg.busy() })
	assert.Contains(t, inst.problemText(sourceFileDoor), "this host draws nothing off the window")
	bus.mu.Lock()
	assert.Empty(t, bus.wrote)
	bus.mu.Unlock()
	require.NoError(t, inst.Unmount(nil))
}
