package notebook

import (
	"context"
	"path"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/nbhtml"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// The notebook as one HTML page (ADR-0417): the Page tab shows the notebook
// as the page lays it out — plain, without statements, at the page's width
// — and Save… writes it. What a renderer draws of a cell is a picture the
// host replays off the window from the bytes the cell is drawn with, so the
// tab is where those bytes come from: saving draws each such cell alone for
// a few frames, in view, and takes its stream once it stands still.

const (
	labelExportHTML = "Export as HTML…"
	tipExportHTML   = "Show the notebook as a page a browser reads with nothing beside it — the prose, each cell's picture, tables, images, recordings and fonts in one HTML file — and save it. The page is what the notebook stores; nothing is computed."
	labelPage       = "Page"
	labelSavePage   = "Save…"
	tipSavePage     = "Write the page as one HTML file. The window draws each cell's picture alone for a moment while it takes it."
	pageSuffix      = ".html"

	// pagePictureMaxHeightPt bounds a picture's height; a picture ends
	// where its content does.
	pagePictureMaxHeightPt = 20000
)

// pageState is the Page tab.
type pageState struct {
	// shown says the tab is in the dock; raise brings it forward once.
	shown bool
	raise bool

	// prepared is the lane the page's reading is prepared on: the stored
	// one, apart from the Read face's, which may show a live one. view
	// owns what landed; givenKey names the text it is of.
	prepared bgjob.Keyed[*notebookview.Prepared]
	view     *notebookview.View
	givenKey string

	// export takes the pictures' streams, frame by frame; staged is one
	// whose streams are with the host, and stage the host's job that draws
	// them. Both are of the text exportKey names.
	export    *notebookview.Export
	staged    *notebookview.Export
	stage     string
	exportKey string
}

// busy says the page's pictures are being taken or drawn.
func (inst *pageState) busy() bool { return inst.export != nil || inst.stage != "" }

// close lets go of the tab's view and of an export under way. A stage the
// host is drawing is still polled to its end (landPage), and dropped.
func (inst *pageState) close() {
	inst.shown, inst.raise = false, false
	inst.prepared.Cancel()
	inst.prepared.Invalidate()
	if inst.view != nil {
		inst.view.Close()
		inst.view = nil
	}
	inst.givenKey = ""
	inst.export, inst.staged, inst.exportKey = nil, nil, ""
}

// showPage opens the Page tab and brings it forward.
func (inst *App) showPage() {
	inst.page.shown, inst.page.raise = true, true
}

// notExported publishes why no page was written.
func (inst *App) notExported(reason string, cause error) {
	inst.fail(sourceFileDoor, problems.Problem{Code: codeNotExported, Cause: cause, Message: "Not exported: " + reason + "."})
}

// renderPage draws the Page tab's body.
func (inst *App) renderPage(ctx app.FrameContextI) {
	pg := &inst.page
	nb, doc, key := inst.nb, inst.doc, inst.textKey
	if (pg.export != nil || pg.staged != nil) && pg.exportKey != key {
		// The text moved under the export: its pictures are of another one.
		pg.export, pg.staged, pg.exportKey = nil, nil, ""
		inst.setNote("the text changed while the page's pictures were taken, so no page was written")
	}
	p, done, err, preparing := pg.prepared.DemandReporting(key, func(_ context.Context, report bgjob.Reporter) (*notebookview.Prepared, error) {
		return notebookview.PrepareFrom(nb, notebookview.Source{Files: doc.fsys, Report: report}), nil
	})
	if done && err == nil && p != nil && pg.givenKey != key {
		if pg.view == nil {
			pg.view = notebookview.New(inst.ids, "page", notebookview.Options{Statements: notebookview.StatementsHidden, Plain: true})
		}
		pg.view.Set(p)
		pg.givenKey = key
	}
	ready := pg.view != nil && pg.givenKey == key

	why := ""
	switch {
	case inst.bus == nil:
		why = whyNoHostFiles
	case !ready:
		why = "The page is being prepared."
	case pg.busy():
		why = "The page's pictures are being taken."
	case inst.doorBusy() != "":
		why = "A file is being read or written."
	}
	for range c.Horizontal().KeepIter() {
		if inst.menuItem("save", labelSavePage, tipSavePage, why) {
			inst.takePage()
		}
		switch {
		case pg.export != nil:
			_, _, note := pg.export.Progress()
			weakLabel("Taking the pictures: " + note + ".")
		case pg.stage != "":
			weakLabel("Drawing the pictures…")
		default:
			weakLabel("The notebook as Save… writes it: one HTML file, " + itoa(uint64(nbhtml.DefaultWidthPt)) + " points wide.")
		}
	}
	if !ready {
		if preparing || !done {
			c.RequestRepaint()
		}
		if !bgjobrow.Render(bgjobrow.Input{Job: &pg.prepared, Ids: inst.ids, ScopeKey: "page-prepared",
			Title: "Preparing the page", Note: "reading the stored results…", RateUnit: "cells"}).Running {
			c.Label("Reading the notebook's stored results…").Send()
		}
		return
	}
	taken := false
	if pg.export != nil && pg.export.Taking() {
		// One cell alone, at the top of the tab: in view, so a widget that
		// sends the rows it shows sends them.
		taken = pg.export.Frame()
	} else {
		for range c.ScrollArea().Hscroll(true).Vscroll(true).AutoShrink(false, false).KeepIter() {
			for range c.Vertical().KeepIter() {
				c.UiSetWidth(nbhtml.DefaultWidthPt)
				if pg.export != nil {
					taken = pg.export.Frame()
				} else {
					pg.view.Render()
				}
			}
		}
	}
	if taken {
		inst.stagePage(ctx)
	}
}

// takePage starts taking the pictures of the page on screen: what Save…
// does.
func (inst *App) takePage() {
	pg := &inst.page
	pg.export = pg.view.NewExport(notebookview.ExportOptions{})
	pg.exportKey = pg.givenKey
}

// stagePage hands the streams taken to the host, which draws each as a
// picture off the window.
func (inst *App) stagePage(ctx app.FrameContextI) {
	pg := &inst.page
	ex := pg.export
	pg.export = nil
	taken := ex.Pictures()
	if len(taken) == 0 {
		inst.savePage(ex, nil)
		return
	}
	// No background: the page's shows through. No fonts: the page holds
	// each face once, and the pictures name them.
	stage := app.Stage{WidthPt: ex.Width(), MaxHeightPt: pagePictureMaxHeightPt}
	for _, p := range taken {
		stage.Pictures = append(stage.Pictures, app.StagePicture{Name: p.Name, Stream: p.Stream, IdPrefix: p.IdPrefix})
	}
	job, refusal := ctx.RenderStage(stage)
	if refusal != "" {
		pg.exportKey = ""
		inst.notExported(refusal, nil)
		return
	}
	pg.stage, pg.staged = job, ex
}

// landPage takes a stage the host finished and writes the page.
func (inst *App) landPage(ctx app.FrameContextI) {
	pg := &inst.page
	if pg.stage == "" {
		return
	}
	res := ctx.StageResult(pg.stage)
	if res.Phase == app.StagePhaseRunning {
		c.RequestRepaint()
		return
	}
	ex := pg.staged
	pg.stage, pg.staged = "", nil
	switch {
	case ex == nil:
		// Dropped while the host drew: the tab closed or the text moved.
	case res.Phase != app.StagePhaseCompleted:
		pg.exportKey = ""
		inst.notExported("the pictures were not drawn — "+res.Reason, nil)
	default:
		inst.savePage(ex, res.Pictures)
	}
}

// savePage assembles the page from the pictures and writes it to the file
// the person chooses.
func (inst *App) savePage(ex *notebookview.Export, svgs [][]byte) {
	doc := inst.doc
	// What the cells show is read here, on the frame; the fonts are read
	// and the page is put together off it.
	in := ex.Page(svgs, doc.name, doc.fsys, nil)
	inst.page.exportKey = ""
	bus, ioCtx := inst.bus, inst.ioCtx
	inst.startDoor(doorExporting, func(ctx context.Context, report bgjob.Reporter) (landed *fileOpened, note string, failed string, err error) {
		const notWritten = "The page was not exported, and no file was written."
		report(0, 0, "putting the page together")
		fonts, notes := notebookview.ExportFonts()
		in.Fonts = fonts
		page, err := nbhtml.Render(in)
		if err != nil {
			return nil, "", notWritten, err
		}
		stem := strings.TrimSuffix(doc.name, path.Ext(doc.name))
		// No row while the save dialog is open.
		report(0, 0, "")
		name, cancelled, err := pickAndWrite(ioCtx, bus, stem+pageSuffix, page)
		switch {
		case cancelled:
			return nil, "", "", nil
		case err != nil:
			return nil, "", notWritten, err
		}
		note = "exported " + doc.name + " as the page " + name + ", " + itoa(uint64(len(page)>>10)) + " KiB with " + itoa(uint64(len(svgs))) + " pictures"
		if len(notes) > 0 {
			note += "; " + strings.Join(notes, "; ")
		}
		return nil, note, "", nil
	})
}
