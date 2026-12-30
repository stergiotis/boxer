package notebook

import (
	"context"
	"io/fs"
	"path"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/nbhtml"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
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
	tipExportHTML   = "Show the notebook as a page a browser reads with nothing beside it — the prose, each cell's picture, tables, images, recordings and fonts in one HTML file — and save it. The page holds the results that are on screen; nothing is computed."
	labelPage       = "Page"
	labelSavePage   = "Save…"
	tipSavePage     = "Write the page as one HTML file. The window draws each cell's picture alone for a moment while it takes it."
	labelPageSQL    = "With the queries"
	tipPageSQL      = "Each query stands folded where the notebook has it, and each figure and picture leads to its own. Without them the page does not say which tables were read."
	pageSuffix      = ".html"

	// pagePictureMaxHeightPt bounds a picture's height; a picture ends
	// where its content does.
	pagePictureMaxHeightPt = 20000
)

// pageState is the Page tab. It belongs to no window: what it needs of the
// one it is drawn in comes with each call, as a pageHost.
type pageState struct {
	// shown says the tab is in the dock; raise brings it forward once.
	shown bool
	raise bool

	// prepared is the lane the page's reading is prepared on: the stored
	// one, apart from the Read face's, which may show a live one. view
	// owns what landed; givenKey names the text it is of.
	prepared   bgjob.Keyed[*preparedBox]
	disposeSet bool
	view       *notebookview.View
	givenKey   string

	// noQueries leaves the queries out of the page; unfolded are the ones
	// the person opened in the preview, by name.
	noQueries bool
	unfolded  map[string]bool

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

// pageHost is what the Page tab needs of where it is drawn: the notebook
// window, or the exports of an embedded pane.
type pageHost struct {
	ids *c.WidgetIdStack
	// nb is the notebook the page is of, name its file's name and fsys its
	// directory, where the results it stores are read from. key names the
	// text and the results: the page is prepared again when it changes.
	nb   *mdnotebook.Notebook
	name string
	fsys fs.FS
	key  string
	// why is the host's reason Save… cannot be chosen now, "" for none.
	why string
	// waiting says nb is still being put together: the key is the one it will
	// have.
	waiting bool
	// save writes the page to a file the person chooses: build puts it
	// together off the frame. It returns at once.
	save func(suggested string, notWritten string, build func(ctx context.Context, report bgjob.Reporter) (saved, error))
	// note takes an outcome in words, failed why no page was written.
	note   func(note string)
	failed func(reason string, cause error)
}

// show opens the Page tab and brings it forward.
func (inst *pageState) show() {
	inst.shown, inst.raise = true, true
}

// wantsFront says the tab is to be brought forward: it was just shown, or
// its pictures are being taken — a hidden tab draws nothing, and the
// pictures are of what is drawn. The call that says so takes the raise.
func (inst *pageState) wantsFront() (front bool) {
	front = inst.shown && (inst.raise || inst.export != nil)
	if front {
		inst.raise = false
	}
	return
}

// render draws the Page tab's body.
func (inst *pageState) render(ctx app.FrameContextI, h pageHost) {
	pg := inst
	if !pg.disposeSet {
		pg.prepared.SetDispose(func(b *preparedBox) {
			if b != nil {
				b.p.Release()
			}
		})
		pg.disposeSet = true
	}
	nb, fsys, key := h.nb, h.fsys, h.key
	if (pg.export != nil || pg.staged != nil) && pg.exportKey != key {
		// The text moved under the export: its pictures are of another one.
		pg.export, pg.staged, pg.exportKey = nil, nil, ""
		h.note("the text changed while the page's pictures were taken, so no page was written")
	}
	if h.waiting {
		c.RequestRepaint()
		c.Label("Putting the results on the page…").Send()
		return
	}
	if nb == nil {
		c.Label("There is no notebook to show as a page.").Wrap().Send()
		return
	}
	b, done, err, preparing := pg.prepared.DemandReporting(key, func(_ context.Context, report bgjob.Reporter) (*preparedBox, error) {
		return &preparedBox{p: notebookview.PrepareFrom(nb, notebookview.Source{Files: fsys, Report: report})}, nil
	})
	if done && err == nil && b != nil && b.p != nil && pg.givenKey != key {
		if pg.view == nil {
			pg.view = notebookview.New(h.ids, "page", notebookview.Options{Statements: notebookview.StatementsHidden, Plain: true,
				Cell: func(i int, draw func()) { pg.renderCell(h.ids, i, draw) }})
		}
		pg.view.Set(b.p)
		b.p = nil
		pg.givenKey = key
	}
	ready := pg.view != nil && pg.givenKey == key

	why := h.why
	switch {
	case why != "":
	case !ready:
		why = "The page is being prepared."
	case pg.busy():
		why = "The page's pictures are being taken."
	}
	for range c.Horizontal().KeepIter() {
		if cmdwidget.Item(h.ids.PrepareStr("save"), labelSavePage).Tip(tipSavePage).Why(why).SendResp() {
			pg.take()
		}
		switch {
		case pg.export != nil:
			_, _, note := pg.export.Progress()
			weakLabel("Taking the pictures: " + note + ".")
		case pg.stage != "":
			weakLabel("Drawing the pictures…")
		default:
			with := !pg.noQueries
			for range c.HoverText(tipPageSQL).KeepIter() {
				if c.Checkbox(h.ids.PrepareStr("with-queries"), with, labelPageSQL).SendRespVal(&with).HasPrimaryClicked() {
					pg.noQueries = !pg.noQueries
					c.RequestRepaint()
				}
			}
			weakLabel("The notebook as Save… writes it: one HTML file, " + itoa(uint64(nbhtml.DefaultWidthPt)) + " points wide.")
		}
	}
	if !ready {
		if done && err != nil {
			c.Label("The page could not be prepared: " + err.Error()).Wrap().Send()
			return
		}
		if preparing || !done {
			c.RequestRepaint()
		}
		if !bgjobrow.Render(bgjobrow.Input{Job: &pg.prepared, Ids: h.ids, ScopeKey: "page-prepared",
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
					pg.follow(pg.view.Render().Vals)
				}
			}
		}
	}
	if taken {
		pg.stageTaken(ctx, h)
	}
}

// take starts taking the pictures of the page on screen: what Save… does.
func (inst *pageState) take() {
	inst.export = inst.view.NewExport(notebookview.ExportOptions{NoQueries: inst.noQueries})
	inst.exportKey = inst.givenKey
}

// renderCell draws a cell as the page has it: a query folded to a line, and
// under a picture or a table the queries it shows. The page's own words come
// from the view, so the preview and the page say the same.
func (inst *pageState) renderCell(ids *c.WidgetIdStack, i int, draw func()) {
	draw()
	nb := inst.view.Notebook()
	if inst.noQueries || nb == nil {
		return
	}
	switch cell := &nb.Cells[i]; cell.Kind {
	case mdnotebook.CellKindRecord:
		for range c.IdScope(ids.PrepareStr("query:" + cell.Name + ":" + itoa(uint64(i)))) {
			caret := icons.PhCaretRight
			if inst.unfolded[cell.Name] {
				caret = icons.PhCaretDown
			}
			for range c.Horizontal().KeepIter() {
				if c.Button(ids.PrepareStr("fold"), c.Atoms().Text(caret+" Query "+cell.Name).Keep()).Frame(false).SendResp().HasPrimaryClicked() {
					inst.unfold(cell.Name, !inst.unfolded[cell.Name])
				}
				if s := inst.view.QuerySummary(i); s != "" {
					weakLabel(s)
				}
			}
			if inst.unfolded[cell.Name] {
				inst.view.Statement(i)
			}
		}
	case mdnotebook.CellKindPresentation:
		if reads := inst.view.Reads(i); len(reads) > 0 {
			weakLabel("From " + strings.Join(reads, ", "))
		}
	}
}

func (inst *pageState) unfold(name string, open bool) {
	if inst.unfolded == nil {
		inst.unfolded = make(map[string]bool)
	}
	inst.unfolded[name] = open
	// The cell was drawn before the click was known.
	c.RequestRepaint()
}

// follow goes where a figure of the page leads: to its query, unfolded.
func (inst *pageState) follow(vals []notebookview.ValClick) {
	if len(vals) == 0 || inst.noQueries {
		return
	}
	nb := inst.view.Notebook()
	for i := range nb.Cells {
		if cell := &nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord && cell.Name == vals[0].Record {
			inst.unfold(cell.Name, true)
			inst.view.ScrollToCell(i)
			return
		}
	}
}

// stageTaken hands the streams taken to the host, which draws each as a
// picture off the window.
func (inst *pageState) stageTaken(ctx app.FrameContextI, h pageHost) {
	pg := inst
	ex := pg.export
	pg.export = nil
	taken := ex.Pictures()
	if len(taken) == 0 {
		pg.save(h, ex, nil)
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
		h.failed(refusal, nil)
		return
	}
	pg.stage, pg.staged = job, ex
}

// land takes a stage the host finished and writes the page.
func (inst *pageState) land(ctx app.FrameContextI, h pageHost) {
	pg := inst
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
	case ex == nil || (pg.exportKey != "" && pg.exportKey != h.key):
		// Dropped while the host drew: the tab closed or the text moved.
		pg.exportKey = ""
	case res.Phase != app.StagePhaseCompleted:
		pg.exportKey = ""
		h.failed("the pictures were not drawn — "+res.Reason, nil)
	default:
		pg.save(h, ex, res.Pictures)
	}
}

// save assembles the page from the pictures and writes it to the file the
// person chooses.
func (inst *pageState) save(h pageHost, ex *notebookview.Export, svgs [][]byte) {
	name := h.name
	// What the cells show is read here, on the frame; the fonts are read
	// and the page is put together off it.
	in := ex.Page(svgs, name, h.fsys, nil)
	inst.exportKey = ""
	stem := strings.TrimSuffix(name, path.Ext(name))
	h.save(stem+pageSuffix, "The page was not exported, and no file was written.", func(ctx context.Context, report bgjob.Reporter) (s saved, err error) {
		report(0, 0, "putting the page together")
		fonts, notes := notebookview.ExportFonts()
		in.Fonts = fonts
		if s.data, err = nbhtml.Render(in); err != nil {
			return
		}
		size := uint64(len(s.data) >> 10)
		s.note = func(file string) (note string) {
			note = "exported " + name + " as the page " + file + ", " + itoa(size) + " KiB with " + itoa(uint64(len(svgs))) + " pictures"
			if len(notes) > 0 {
				note += "; " + strings.Join(notes, "; ")
			}
			return
		}
		return
	})
}

// The Page tab in the notebook window.

// pageHost is the window as its Page tab needs it. The page is the notebook
// with the results on screen.
func (inst *App) pageHost() (h pageHost) {
	h = pageHost{ids: inst.ids, nb: inst.nb, key: inst.textKey, note: inst.setNote, failed: inst.notExported,
		save: func(suggested string, notWritten string, build func(ctx context.Context, report bgjob.Reporter) (saved, error)) {
			inst.startDoor(doorExporting, saveRun[*fileOpened](inst.ioCtx, inst.bus, suggested, notWritten, build))
		}}
	if inst.doc != nil && inst.nb != nil {
		h.name, h.fsys = inst.doc.name, inst.doc.fsys
		inst.pageOf(&h)
	}
	switch {
	case inst.bus == nil:
		h.why = whyNoHostFiles
	case inst.doorBusy() != "":
		h.why = "A file is being read or written."
	}
	return
}

// pageOf puts the results that are not stored on the page: the notebook is
// sealed over them off the frame, once for each set of them.
func (inst *App) pageOf(h *pageHost) {
	results := inst.cells.unstored()
	if len(results) == 0 {
		return
	}
	h.key = inst.sealKey(results)
	sealed, done, err, running := inst.pageSeal.Demand(h.key, nil)
	switch {
	case running || (!done && err == nil):
		if !running {
			s := inst.sealing()
			_, _, _, _ = inst.pageSeal.Demand(h.key, func(context.Context) (*sealedText, error) { return s.seal() })
		}
		h.nb, h.waiting = nil, true
	case err != nil || sealed == nil:
		h.why = "The results on screen could not be put on the page: " + errText(err) + "."
	default:
		h.nb, h.fsys = sealed.nb, sealed.fsys
	}
}

// showPage opens the Page tab and brings it forward.
func (inst *App) showPage() {
	inst.page.show()
	inst.views.show(viewPage)
}

// notExported publishes why no page was written.
func (inst *App) notExported(reason string, cause error) {
	inst.fail(sourceFileDoor, problems.Problem{Code: codeNotExported, Cause: cause, Message: "Not exported: " + reason + "."})
}

// renderPage draws the Page tab's body.
func (inst *App) renderPage(ctx app.FrameContextI) { inst.page.render(ctx, inst.pageHost()) }

// landPage takes a stage the host finished and writes the page.
func (inst *App) landPage(ctx app.FrameContextI) {
	if inst.page.busy() {
		inst.page.land(ctx, inst.pageHost())
	}
}
