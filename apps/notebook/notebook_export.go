package notebook

import (
	"context"
	"io/fs"
	"maps"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
)

// Exports is how the notebook of an embedded pane leaves its host's window
// as a file the person chooses, in one of the three forms the notebook
// window writes.
//
//   - one file (.lading.arrow) that holds the notebook and every file it
//     names, which the notebook window's Open file… opens;
//   - one HTML page a browser reads with nothing beside it (ADR-0417);
//   - the text alone (.md).
//
// The first two hold results. For a notebook with a directory they are
// the results it stores there, as the notebook window exports them. A
// draft pane ([NewEmbeddedDraft]) stores none: it keeps the results of the
// live reading on screen, sealed as collection would store them, and its
// exports write those. Nothing is stored anywhere else by an export, and a
// file's mount is a fresh one.
//
// The host draws [Exports.RenderMenu] in a menu of its own, calls
// [Exports.Land] every frame, draws [Exports.RenderJobRow] where its
// progress rows go, and gives the page a tab while [Exports.PageShown].
// Every export starts with the host's save dialog, so it is a person's
// gesture and no operation: the host declares [ExportCaps].
type Exports struct {
	pane *Pane

	bus      app.BusI
	ioCtx    context.Context
	scope    *lifetime.Scope
	ownScope bool

	// trip is the write under way; note is the outcome of the last one
	// until the host takes it.
	trip trip[struct{}]
	note string

	// page is the Page tab, of the notebook named pageStem.
	page     pageState
	pageStem string

	// doc is what the exports write, of the text and results doc.key
	// names.
	doc *exportDoc
}

// exportDoc is a pane's notebook as its exports write it.
type exportDoc struct {
	key string
	// nb is the notebook of text: the pane's own, or the one sealed over a
	// live reading's results.
	nb   *mdnotebook.Notebook
	text []byte
	// files are the files the text names, by path, and fsys the same as a
	// directory.
	files map[string][]byte
	fsys  fs.FS
	// results counts the records whose results are among files.
	results int
}

const (
	sourceExport = "export"

	labelExportText = "Export text…"
	tipExportText   = "Write the notebook's text as one markdown file. No result is in it: whoever opens it runs or collects the records."
	textSuffix      = ".md"

	tipExportPane     = "Write the notebook and the results it shows as one file, to hand on or to keep. The notebook window's Open file… opens it."
	tipExportPanePage = "Show the notebook as a page a browser reads with nothing beside it — the prose, each cell's picture, tables and fonts in one HTML file — and save it."

	whyNothingToExport = "There is no notebook to export."
	whyNotRun          = "The records were not run on this text, so there are no results to write. Run live first; Export text… writes the text alone."
)

// ExportCaps is what a host adds to its manifest for a pane's exports: the
// save dialog. reason is the host's sentence for it.
func ExportCaps(reason string) (caps []app.SubjectFilter) {
	return []app.SubjectFilter{fsbroker.DialogWriteCap(reason)}
}

// mount takes what a write needs of the host's context.
func (inst *Exports) mount(ctx app.MountContextI) {
	inst.ioCtx = app.ContextOf(ctx)
	inst.bus = ctx.Bus()
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
}

// close ends a write and lets go of the page.
func (inst *Exports) close() {
	inst.trip.Cancel()
	inst.page.close()
	inst.doc = nil
	if inst.ownScope && inst.scope != nil {
		inst.scope.Retire()
		inst.scope, inst.ownScope = nil, false
	}
}

// document is what the pane's exports write now, nil where the pane holds
// no notebook: the notebook sealed over the live reading on screen where
// the pane keeps one, else the text with the results its directory stores.
func (inst *Exports) document() (d *exportDoc) {
	p := inst.pane
	if p.nb == nil {
		inst.doc = nil
		return nil
	}
	live := p.shown == readingLive && p.liveSealed != nil
	key := p.textKey
	if live {
		key = p.givenKey + "\x00" + p.textKey
	}
	if inst.doc != nil && inst.doc.key == key {
		return inst.doc
	}
	d = &exportDoc{key: key, nb: p.nb, text: p.nb.Src}
	if live {
		// The sealed text is the pane's with a frontmatter of its
		// results; a text the pane read reads again.
		if nb, err := mdnotebook.Read(p.liveSealed.Text); err == nil {
			d.nb, d.text, d.files = nb, p.liveSealed.Text, maps.Clone(p.liveSealed.Blobs)
		}
	}
	if d.files == nil {
		d.files = filesBeside(p.nb, p.fsys)
	}
	for _, r := range d.nb.Records {
		if _, have := d.files[r.Blob]; have {
			d.results++
		}
	}
	d.fsys = treeOf(d.files)
	inst.doc = d
	return
}

// whyNoDocument is why the pane has nothing to export, "" when it has;
// results says the export is one that holds results. A draft pane has
// results only while a live reading of its text is on screen.
func (inst *Exports) whyNoDocument(results bool) (why string) {
	p := inst.pane
	if p.nb == nil {
		return whyNothingToExport
	}
	if results && p.cfg.draft && p.nb.HoldsRecord() {
		switch {
		case p.shown != readingLive:
			return whyNotRun
		case p.liveSealed == nil && p.liveSealErr != nil:
			return "The results of the last run could not be kept: " + p.liveSealErr.Error() + "."
		case p.liveSealed == nil:
			return whyNotRun
		}
	}
	return ""
}

// whyNoWrite is why no file can be written now, "" when one can.
func (inst *Exports) whyNoWrite() (why string) {
	switch {
	case inst.bus == nil || inst.scope == nil:
		return whyNoHostFiles
	case inst.trip.what() != "":
		return whyDoorExports
	}
	return ""
}

// whyNot is why an export cannot start now, "" when it can.
func (inst *Exports) whyNot(results bool) (why string) {
	if why = inst.whyNoDocument(results); why == "" {
		why = inst.whyNoWrite()
	}
	return
}

// RenderMenu draws the exports as items of a menu the host has open, and
// starts the one chosen. stem is the notebook's file name without an
// extension, which the save dialogs offer. Every item is listed in every
// state; one that does not apply is greyed with the reason in its hover.
func (inst *Exports) RenderMenu(stem string) {
	ids := inst.pane.ids
	for range c.IdScope(ids.PrepareStr("notebook-exports")) {
		label := labelExport
		if inst.trip.what() != "" {
			label = labelExporting
		}
		if menuItem(ids, "export", label, tipExportPane, inst.whyNot(true)) {
			_ = inst.ExportFile(stem)
		}
		// The page is shown whatever is being written; its Save… waits.
		why := inst.whyNoDocument(true)
		if why == "" && (inst.bus == nil || inst.scope == nil) {
			why = whyNoHostFiles
		}
		if menuItem(ids, "export-html", labelExportHTML, tipExportPanePage, why) {
			inst.ShowPage(stem)
		}
		if menuItem(ids, "export-text", labelExportText, tipExportText, inst.whyNot(false)) {
			_ = inst.ExportText(stem)
		}
	}
}

// start runs one write off the frame; what the last one said is let go.
func (inst *Exports) start(run tripRun[struct{}]) {
	inst.note = ""
	inst.pane.problems.Clear(sourceExport)
	if inst.bus == nil || inst.scope == nil {
		inst.failed(whyNoHostFiles, nil)
		return
	}
	if !inst.trip.start(inst.scope, doorExporting, doorCancelled, run) {
		inst.note = "a file is still being written; try again when it is done"
	}
}

// failed publishes why nothing was written, on the pane's board.
func (inst *Exports) failed(sentence string, cause error) {
	inst.note = ""
	inst.pane.problems.Report(sourceExport, problems.Problem{Code: codeNotExported, Cause: cause, Anchor: inst.pane.problemAnchor, Message: sentence})
}

// ExportFile writes the notebook and the results it shows as one file the
// person chooses, as the menu's Export… does. It returns at once; a
// refusal is why nothing was started.
func (inst *Exports) ExportFile(stem string) (err error) {
	if why := inst.whyNot(true); why != "" {
		return app.RefuseOperation(why)
	}
	d := inst.document()
	name := stem + textSuffix
	files := maps.Clone(d.files)
	files[name] = d.text
	results := d.results
	inst.start(saveRun[struct{}](inst.ioCtx, inst.bus, stem+exportSuffix, "The notebook was not exported, and no file was written.",
		func(ctx context.Context, report bgjob.Reporter) (s saved, err error) {
			report(0, 0, "writing "+name+" and the files it names")
			mount, err := ladingpublish.MintMount(mountTag)
			if err != nil {
				return
			}
			s.data, err = writeDump(ctx, files, mount)
			s.note = func(file string) string {
				return "exported " + name + " with the results of " + itoa(uint64(results)) + " records to " + file + "; the notebook window's Open file… opens it"
			}
			return
		}))
	return nil
}

// ExportText writes the notebook's text, as it was given to the pane, as
// one markdown file the person chooses, as the menu's Export text… does.
func (inst *Exports) ExportText(stem string) (err error) {
	if why := inst.whyNot(false); why != "" {
		return app.RefuseOperation(why)
	}
	text := inst.pane.nb.Src
	inst.start(saveRun[struct{}](inst.ioCtx, inst.bus, stem+textSuffix, "The text was not exported, and no file was written.",
		func(ctx context.Context, report bgjob.Reporter) (s saved, err error) {
			s.data = text
			s.note = func(file string) string {
				return "exported the text to " + file + "; no result is in it"
			}
			return
		}))
	return nil
}

// ShowPage opens the Page tab on the notebook, as the menu's Export as
// HTML… does: the host draws it while [Exports.PageShown], and its Save…
// writes the page.
func (inst *Exports) ShowPage(stem string) {
	inst.pageStem = stem
	inst.page.show()
}

// PageShown says the Page tab is open.
func (inst *Exports) PageShown() bool { return inst.page.shown }

// PageWantsFront says the host is to bring the Page tab forward now: it
// was just opened, or its pictures are being taken, which are of what is
// drawn. Asking takes the request.
func (inst *Exports) PageWantsFront() bool { return inst.page.wantsFront() }

// ClosePage closes the Page tab; pictures being taken are dropped.
func (inst *Exports) ClosePage() { inst.page.close() }

// pageHost is the pane as its Page tab needs it: the page is of what the
// exports write, and there is none while the pane has nothing to export.
func (inst *Exports) pageHost() (h pageHost) {
	h = pageHost{ids: inst.pane.ids, name: inst.pageStem + textSuffix, why: inst.whyNoWrite(),
		note:   func(note string) { inst.note = note },
		failed: func(reason string, cause error) { inst.failed("Not exported: "+reason+".", cause) },
		save: func(suggested string, notWritten string, build func(ctx context.Context, report bgjob.Reporter) (saved, error)) {
			inst.start(saveRun[struct{}](inst.ioCtx, inst.bus, suggested, notWritten, build))
		}}
	if inst.whyNoDocument(true) == "" {
		if d := inst.document(); d != nil {
			h.nb, h.fsys, h.key = d.nb, d.fsys, d.key
		}
	}
	return
}

// FramePage draws the Page tab's body into the host's current region.
func (inst *Exports) FramePage(ctx app.FrameContextI) {
	h := inst.pageHost()
	for range c.IdScope(h.ids.PrepareStr("notebook-page")) {
		if h.nb == nil {
			// The text is gone or its results were let go: pictures being
			// taken are of what is no longer there.
			inst.page.export, inst.page.staged, inst.page.exportKey = nil, nil, ""
			c.Label(inst.whyNoDocument(true)).Wrap().Send()
			continue
		}
		inst.page.render(ctx, h)
	}
}

// Land takes what a write came to and a page the host finished drawing;
// the host calls it every frame. busy says a write or a page is under way,
// and the host keeps frames coming.
func (inst *Exports) Land(ctx app.FrameContextI) (busy bool) {
	// Asked before the outcome is taken: a write that ends between the two
	// is busy for one more frame, which takes it.
	writing := inst.trip.what() != ""
	_, _, note, failed, failure := inst.trip.take()
	if failed != "" {
		inst.failed(failed, failure)
	}
	if note != "" {
		inst.note = note
	}
	inst.page.land(ctx, inst.pageHost())
	return writing || inst.trip.what() != "" || inst.page.busy()
}

// TakeNote is the outcome of the last export in words, once: "" when there
// is none to show. A failure is on the pane's problem board instead, under
// the source "export".
func (inst *Exports) TakeNote() (note string) {
	note, inst.note = inst.note, ""
	return
}

// RenderJobRow draws the progress row of a write under way, with its
// Cancel, and nothing while the save dialog is open.
func (inst *Exports) RenderJobRow() {
	bgjobrow.Render(bgjobrow.Input{Job: &inst.trip, Ids: inst.pane.ids, ScopeKey: "notebook-export-job", Cancel: true, Title: "Exporting the notebook", RateUnit: "files"})
}
