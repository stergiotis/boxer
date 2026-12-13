package notebook

// The doors of the window (ADR-0415 §SD7): where a notebook is opened from
// and where it is kept. They are items of the Notebook menu: Open file…
// reads one file, a dump that holds the notebook with the results beside
// it, or a text alone; Open from the store… lists the notebooks the lading
// store holds; Open committed and Open sample are submenus of the notebooks
// a registered book and the samples hold. Export… writes the open notebook
// and what it names as one file. Collect… publishes to the store
// (notebook_collect.go).

import (
	"bytes"
	"context"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync/atomic"
	"testing/fstest"
	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladingview"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
)

const (
	tipFile         = "Open a notebook from one file: a file Export… wrote, which holds the notebook with its stored results, or a notebook's text alone."
	tipStored       = "List the notebooks the lading store holds, the newest snapshot of each mount, and open one with its stored results."
	tipSampleReport = "Open the sample report, which ships with this build: a report that leads with its figures."
	labelSamples    = "Open sample"
	labelSampleOne  = "Open the sample report"
	// The sample an empty window offers by a button; the menu lists them all.
	emptySample = "report"

	whyNoCommitted  = "This build commits no notebook besides the samples."
	whyNoFileList   = "No file that holds several notebooks was opened."
	labelExport     = "Export…"
	labelExporting  = "Exporting…"
	tipExport       = "Write the notebook and every file it names — its stored results, recordings and images — as one file, to hand on or to keep. Open file… opens it again."
	exportSuffix    = ".lading.arrow"
	exportInlineMax = uint64(1) << 30

	whyNoHostFiles  = "This host gives the window no file dialog."
	whyDoorExports  = "An export is being written."
	whyDoorOpens    = "A file is being opened."
	titleStoredList = "Notebooks in the lading store"

	// What the file door is doing, for the control that started it.
	doorOpening   = "open"
	doorExporting = "export"
)

// arrowMagic opens an Arrow IPC file, which a dump is.
var arrowMagic = []byte("ARROW1")

// fileOpened is what the file door read: a dump's newest snapshot with the
// notebooks in it, or a text alone.
type fileOpened struct {
	// name is the file's name as the dialog showed it.
	name string
	// fsys is the newest snapshot of the dump the file is, nil for a text
	// alone. It is held in memory and read with no lock: the frame and the
	// lanes may read it at once, and it is let go by dropping it.
	fsys fs.FS
	// paths are the notebooks the snapshot holds.
	paths []string
	// text is the file's bytes where it is a text alone.
	text []byte
}

// sampleTips say what each sample is, in its item's hover.
var sampleTips = map[string]string{
	"minimal":   "A notebook in two records.",
	"report":    "A report that leads with its figures.",
	"renderers": "One cell per renderer.",
}

// doorsState is the list the window shows to open from, the committed
// notebooks of the menu and the file door's round trips.
type doorsState struct {
	// source is the list shown while browse.shown: the store's, or the
	// notebooks of file.
	source docdoors.SourceE
	// committed is the registered books' notebooks without the samples, and
	// committedRows the same as the menu draws them; both are read when the
	// menu is first drawn.
	committed     []committedDoc
	committedRows []docdoors.Row
	listed        bool
	// file is the file read last that holds several notebooks.
	file *fileOpened

	// The rest is written off the frame under App.mu and landed by
	// landDoors: busy says what is under way, landed is a file that was
	// read, note an outcome, and failed with failure what went wrong at
	// did.
	busy    string
	did     string
	landed  *fileOpened
	note    string
	failed  string
	failure error
	// phase, done and total are how far the round trip under way has
	// come, as its job row reads them (doorJob); phase is "" while it
	// waits on a dialog, when no row is drawn. cancel ends it, and
	// cancelled says the person asked to.
	phase       string
	done, total uint64
	cancel      context.CancelFunc
	cancelled   bool
}

// doorJob is the file door's round trip as the standard job row reads it.
type doorJob struct{ app *App }

func (inst doorJob) Snapshot() (snap bgjob.Snapshot) {
	inst.app.mu.Lock()
	defer inst.app.mu.Unlock()
	d := &inst.app.doors
	if d.busy == "" || d.phase == "" || d.cancelled {
		return bgjob.Snapshot{State: bgjob.StateIdle}
	}
	snap = bgjob.Snapshot{State: bgjob.StateRunning, Fraction: -1, Note: d.phase}
	if d.total > 0 {
		snap.Fraction = float32(d.done) / float32(d.total)
	}
	return
}

func (inst doorJob) Cancel() {
	inst.app.mu.Lock()
	d := &inst.app.doors
	cancel := d.cancel
	if d.busy != "" {
		d.cancelled = true
	}
	inst.app.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// reportDoor is the round trip's Reporter.
func (inst *App) reportDoor(done uint64, total uint64, phase string) {
	inst.mu.Lock()
	d := &inst.doors
	d.done, d.total, d.phase = done, total, phase
	inst.mu.Unlock()
}

// renderDoorRow draws the progress row of the file door's round trip
// while it is under way and not waiting on a dialog.
func (inst *App) renderDoorRow() {
	title := "Opening a file"
	if inst.doorBusy() == doorExporting {
		title = "Exporting the notebook"
	}
	bgjobrow.Render(bgjobrow.Input{Job: doorJob{app: inst}, Ids: inst.ids, ScopeKey: "doorJob", Cancel: true, Title: title, RateUnit: "notebooks"})
}

// committedDoc is one notebook of a registered book, as the panel lists
// it.
type committedDoc struct {
	ref   appbook.Ref
	title string
	// sample says the notebook is of the samples' book.
	sample bool
}

// committedNotebooks lists every notebook of every registered book of
// notebooks: a markdown file that holds a record.
func committedNotebooks() (docs []committedDoc) {
	for _, b := range appbook.Default.Books(app.KindNotebooklet) {
		found, _ := appbook.Default.Documents(app.KindNotebooklet, b.Id)
		for _, d := range found {
			nb, err := mdnotebook.Read(d.Text)
			if err != nil || !nb.HoldsRecord() {
				continue
			}
			title := nb.Title
			if title == "" {
				title = path.Base(d.Path)
			}
			docs = append(docs, committedDoc{ref: d.Ref, title: title, sample: b.Id == samples.BookId})
		}
	}
	return
}

// openCommitted makes a notebook of a registered book the window's
// document, with the files beside it.
func (inst *App) openCommitted(ref appbook.Ref) (err error) {
	ref.Kind, ref.Path = app.KindNotebooklet, path.Clean(ref.Path)
	doc, err := committedDocument(ref, "")
	if err != nil {
		return
	}
	inst.opening = nil
	inst.browse.shown = false
	inst.touched = true
	inst.setDocument(doc)
	return
}

// showList shows one of the lists a notebook is opened from: the store's,
// or the notebooks of the file read last.
func (inst *App) showList(source docdoors.SourceE) {
	if source == docdoors.SourceStored && inst.browse.shown && inst.doors.source == source {
		// Asked for again while it is on screen: read it again.
		inst.browse.seq++
	}
	inst.doors.source = source
	inst.browse.shown = true
}

// fileWhy is why a file cannot be opened now, "" when it can.
func (inst *App) fileWhy() (why string) {
	switch {
	case inst.bus == nil:
		return whyNoHostFiles
	case inst.doorBusy() == doorExporting:
		return whyDoorExports
	}
	return ""
}

// renderOpenMenu draws the ways to open a notebook as items of the
// Notebook menu, and acts on the one chosen.
func (inst *App) renderOpenMenu(ctx app.FrameContextI) {
	d := &inst.doors
	if !d.listed {
		// The samples have their own submenu; Open committed is the rest of
		// what the build commits.
		d.listed = true
		for _, doc := range committedNotebooks() {
			if !doc.sample {
				d.committed = append(d.committed, doc)
				d.committedRows = append(d.committedRows, docdoors.Row{Title: doc.title, Detail: doc.ref.Provenance()})
			}
		}
	}
	in := docdoors.MenuInput{Ids: inst.ids, ScopeKey: "doors",
		FileTip: tipFile, FileWhy: inst.fileWhy(), FileBusy: inst.doorBusy() == doorOpening,
		FileList: true, FileListWhy: whyNoFileList,
		Stored: true, StoredTip: tipStored,
		Committed: d.committedRows, CommittedEmpty: whyNoCommitted}
	if d.file != nil {
		in.FileListTip, in.FileListWhy = "Choose another of the "+itoa(uint64(len(d.file.paths)))+" notebooks in "+d.file.name+".", ""
	}
	r := docdoors.RenderMenu(in)
	switch {
	case r.File:
		inst.openFile()
	case r.FileList:
		inst.showList(docdoors.SourceFile)
	case r.Stored:
		inst.showList(docdoors.SourceStored)
	case r.Committed:
		inst.openCommittedGesture(ctx, d.committed[r.Row].ref)
	}
	for range c.MenuButton(atomsMenuSamples).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("samples")) {
			for i, file := range samples.Names() {
				name := strings.TrimSuffix(file, ".md")
				tip := sampleTips[name]
				if tip == "" {
					tip = "A sample notebook, which ships with this build."
				}
				for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
					if inst.menuItem("sample", name, tip, "") {
						inst.openSampleGesture(ctx, name)
					}
				}
			}
		}
	}
}

var atomsMenuSamples = c.Atoms().Text(labelSamples).Keep()

// openCommittedGesture opens a notebook of a registered book as the person.
func (inst *App) openCommittedGesture(ctx app.FrameContextI, ref appbook.Ref) {
	gesture(ctx, opOpenCommitted, OpenCommittedArgs{Book: ref.Book, Path: ref.Path}, func() {
		if oErr := inst.openCommitted(ref); oErr != nil {
			inst.fail(sourceFileDoor, problems.Problem{Code: codeBookUnreadable, Cause: oErr, Message: "The notebook was not opened: its book could not be read."})
		}
	})
}

// renderFileList lists the notebooks of the file last read.
func (inst *App) renderFileList() {
	f := inst.doors.file
	if f == nil {
		return
	}
	rows := make([]docdoors.Row, 0, len(f.paths))
	for _, p := range f.paths {
		rows = append(rows, docdoors.Row{Title: p})
	}
	r := docdoors.RenderList(docdoors.ListInput{Ids: inst.ids, ScopeKey: "inFile", Rows: rows,
		Count: docdoors.CountLine(len(rows), "notebooks, at the file's root and one folder down; a click opens one with the results stored beside it")})
	if r.Picked {
		if oErr := inst.openFromFile(f, f.paths[r.Row]); oErr != nil {
			inst.fail(sourceFileDoor, problems.Problem{Code: codeFileNotOpened, Cause: oErr, Message: "The notebook was not opened from the file."})
		}
	}
}

// openFromFile makes the notebook at p of the file's snapshot the window's
// document.
func (inst *App) openFromFile(f *fileOpened, p string) (err error) {
	h, err := ladingview.ReadHead(f.fsys, p, maxSnapshotDocBytes, 0)
	if err != nil {
		return eh.Errorf("read the notebook: %w", err)
	}
	if h.IsDir || h.Truncated {
		return eb.Build().Str("path", p).Int64("size", h.Size).Errorf("the path is no notebook the window can hold")
	}
	dir, err := fs.Sub(f.fsys, path.Dir(p))
	if err != nil {
		return
	}
	inst.opening = nil
	inst.browse.shown = false
	inst.touched = true
	inst.setDocument(&document{name: path.Base(p), origin: "file " + f.name + " · " + p, text: h.Data, fsys: dir})
	return
}

// doorBusy says what the file door is doing, "" for nothing.
func (inst *App) doorBusy() (what string) {
	inst.mu.Lock()
	what = inst.doors.busy
	inst.mu.Unlock()
	return
}

// startDoor runs one round trip of the file door off the frame; a second
// one waits for the first. run reports how far it came through report; a
// round trip the person cancelled drops what it opened, and says so.
func (inst *App) startDoor(what string, run func(ctx context.Context, report bgjob.Reporter) (landed *fileOpened, note string, failed string, err error)) {
	if inst.bus == nil || inst.scope == nil {
		inst.fail(sourceFileDoor, problems.Problem{Code: codeFileNotOpened, Message: whyNoHostFiles})
		return
	}
	inst.mu.Lock()
	if inst.doors.busy != "" {
		inst.mu.Unlock()
		inst.setNote("the window is still reading or writing a file; try again when it is done")
		return
	}
	inst.doors.busy = what
	inst.doors.phase, inst.doors.done, inst.doors.total, inst.doors.cancelled = "", 0, 0, false
	inst.mu.Unlock()
	done := func(landed *fileOpened, note string, failed string, err error) {
		inst.mu.Lock()
		d := &inst.doors
		if d.cancelled {
			landed, failed, err = nil, "", nil
			note = "opening the file was cancelled; what was open stays open"
			if what == doorExporting {
				note = "the export was cancelled"
			}
		}
		d.busy, d.did, d.landed, d.note, d.failed, d.failure = "", what, landed, note, failed, err
		d.phase, d.done, d.total, d.cancel, d.cancelled = "", 0, 0, nil, false
		inst.mu.Unlock()
	}
	if !inst.scope.Go(func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		inst.mu.Lock()
		inst.doors.cancel = cancel
		cancelled := inst.doors.cancelled
		inst.mu.Unlock()
		if cancelled {
			done(nil, "", "", nil)
			return
		}
		done(run(ctx, inst.reportDoor))
	}) {
		done(nil, "", "", nil)
	}
}

// landDoors takes what the file door's last round trip came to.
func (inst *App) landDoors() {
	inst.mu.Lock()
	d := &inst.doors
	did, landed, note, failed, failure := d.did, d.landed, d.note, d.failed, d.failure
	d.landed, d.note, d.failed, d.failure = nil, "", "", nil
	inst.mu.Unlock()
	if failed != "" {
		code := codeFileNotOpened
		if did == doorExporting {
			code = codeNotExported
		}
		inst.fail(sourceFileDoor, problems.Problem{Code: code, Cause: failure, Message: failed})
	}
	if note != "" {
		inst.setNote(note)
	}
	if landed == nil {
		return
	}
	switch {
	case landed.fsys == nil:
		inst.opening = nil
		inst.browse.shown = false
		inst.touched = true
		inst.setDocument(&document{name: landed.name, origin: "file " + landed.name, text: landed.text, fsys: emptyFS{}})
		inst.setNote("opened the text alone: a text file has no folder beside it, so the results it stores are missing. Export… writes a notebook with its results as one file")
	default:
		// A file of one notebook is opened; one of several is listed, in
		// place of the file listed before it.
		if len(landed.paths) == 1 {
			inst.doors.file = nil
			if oErr := inst.openFromFile(landed, landed.paths[0]); oErr != nil {
				inst.fail(sourceFileDoor, problems.Problem{Code: codeFileNotOpened, Cause: oErr, Message: "The notebook was not opened from the file."})
			}
		} else {
			inst.doors.file = landed
			inst.showList(docdoors.SourceFile)
			inst.setNote(landed.name + " holds " + itoa(uint64(len(landed.paths))) + " notebooks; choose one from the list")
		}
	}
}

// openFile asks the person for a file and reads it.
func (inst *App) openFile() {
	bus, ioCtx := inst.bus, inst.ioCtx
	inst.startDoor(doorOpening, func(ctx context.Context, report bgjob.Reporter) (landed *fileOpened, note string, failed string, err error) {
		name, body, cancelled, err := pickAndRead(ioCtx, bus, func(name string) { report(0, 0, "reading "+name) })
		switch {
		case cancelled:
			return nil, "", "", nil
		case err != nil:
			return nil, "", "The file was not read, so nothing was opened.", err
		}
		landed, err = readNotebookFile(ctx, name, body, report)
		if err != nil {
			return nil, "", "The file holds no notebook the window can open.", err
		}
		return landed, "", "", nil
	})
}

// pickAndRead opens the host's file dialog and reads the file the person
// chose; chosen is told its name before it is read.
func pickAndRead(ctx context.Context, bus app.BusI, chosen func(name string)) (name string, body []byte, cancelled bool, err error) {
	raw, err := app.RequestWithin(ctx, bus, fsbroker.DialogTimeout, fsbroker.SubjectDialogRead, nil)
	if err != nil {
		return "", nil, false, eh.Errorf("the file dialog: %w", err)
	}
	dr, err := fsbroker.UnmarshalDialogReply(raw)
	if err != nil {
		return "", nil, false, eh.Errorf("the file dialog's answer: %w", err)
	}
	if !dr.Granted {
		// A dialog the person closed asked for nothing.
		return "", nil, true, nil
	}
	if chosen != nil {
		chosen(path.Base(dr.DisplayName))
	}
	defer func() {
		// The file is read whole, so the grant is handed back at once.
		_, _ = app.RequestWithin(ctx, bus, fsbroker.HandleOpTimeout, dr.HandleSubjectPrefix+".close", nil)
	}()
	body, err = app.RequestWithin(ctx, bus, fsbroker.HandleOpTimeout, dr.HandleSubjectPrefix+".read", nil)
	if err != nil {
		return "", nil, false, eh.Errorf("read the file: %w", err)
	}
	// A read the broker refuses is answered with a dialog reply in place of
	// the file's bytes: a file past the broker's size cap, one that went away.
	if refusal, rErr := fsbroker.UnmarshalDialogReply(body); rErr == nil && !refusal.Granted {
		return "", nil, false, eb.Build().Str("reason", refusal.Reason).Errorf("the file broker refused to read the file")
	}
	name = dr.DisplayName
	if name == "" {
		name = "notebook.md"
	}
	return path.Base(name), body, false, nil
}

// readNotebookFile reads what the file door was given: a dump, whose newest
// snapshot is searched for notebooks, or a notebook's text. report, which
// may be nil, is told each phase, and the notebooks searched of those
// found.
func readNotebookFile(ctx context.Context, name string, body []byte, report bgjob.Reporter) (f *fileOpened, err error) {
	if report == nil {
		report = func(uint64, uint64, string) {}
	}
	if !bytes.HasPrefix(body, arrowMagic) {
		nb, rErr := mdnotebook.Read(body)
		if rErr != nil {
			return nil, eh.Errorf("read the text as a notebook: %w", rErr)
		}
		if !nb.HoldsRecord() {
			return nil, eb.Build().Str("file", name).Errorf("the text holds no record, so it is not a notebook")
		}
		return &fileOpened{name: name, text: body}, nil
	}
	report(0, 0, "reading the snapshot")
	dump, err := ladingdump.Open(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// The dump lists a mount's snapshots newest first; the file door reads
	// the first mount's newest, which is all a file Export… wrote holds.
	view, err := dump.FS(dump.Snapshots()[0])
	if err != nil {
		return nil, err
	}
	f = &fileOpened{name: name, fsys: view}
	var candidates []string
	for _, pattern := range []string{"*.md", "*/*.md"} {
		matches, _ := fs.Glob(f.fsys, pattern)
		candidates = append(candidates, matches...)
	}
	for i, p := range candidates {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		report(uint64(i), uint64(len(candidates)), "looking for notebooks")
		h, rErr := ladingview.ReadHead(f.fsys, p, maxSnapshotDocBytes, 0)
		if rErr != nil || h.IsDir || h.Truncated {
			continue
		}
		if nb, nErr := mdnotebook.Read(h.Data); nErr == nil && nb.HoldsRecord() {
			f.paths = append(f.paths, p)
		}
	}
	if len(f.paths) == 0 {
		return nil, eb.Build().Str("file", name).Errorf("the file's snapshot holds no notebook at its root or one folder down")
	}
	return f, nil
}

// seededFile is the file a host read for the windows it opens (SeedFile).
var seededFile atomic.Pointer[fileOpened]

// SeedFile gives every notebook window opened from here on a file to open
// at once, as Open file… opens one: a dump's notebook with the results beside
// it, or a text alone. It is for a host that reads the file itself and has
// no dialog to offer, a browser tab's prepare step for one ([TabFile]); the
// window neither fetches nor asks. It returns the id of the app to mount,
// and refuses a file that holds no notebook.
func SeedFile(ctx context.Context, name string, body []byte) (id app.AppIdT, err error) {
	f, err := readNotebookFile(ctx, name, body, nil)
	if err != nil {
		return "", eb.Build().Str("file", name).Errorf("notebook: the file holds no notebook the window can open: %w", err)
	}
	seededFile.Store(f)
	return AppId, nil
}

// exportable says whether the notebook can be written to a file, and why
// not.
func (inst *App) exportable() (reason string) {
	switch {
	case inst.doc == nil || inst.nb == nil:
		return "no notebook is open"
	case inst.bus == nil:
		return "this host gives the window no file dialog"
	}
	return ""
}

// exportFile writes the notebook and what it names as one file the person
// chooses.
func (inst *App) exportFile() {
	if reason := inst.exportable(); reason != "" {
		inst.fail(sourceFileDoor, problems.Problem{Code: codeNotExported, Message: "Not exported: " + reason + "."})
		return
	}
	bus, ioCtx := inst.bus, inst.ioCtx
	nb, doc := inst.nb, inst.doc
	inst.startDoor(doorExporting, func(ctx context.Context, report bgjob.Reporter) (landed *fileOpened, note string, failed string, err error) {
		const notWritten = "The notebook was not exported, and no file was written."
		report(0, 0, "writing "+doc.name+" and the files it names")
		files := notebookFiles(nb, doc)
		mount, err := exportMount(doc)
		if err != nil {
			return nil, "", notWritten, err
		}
		var buf bytes.Buffer
		_, _, _, err = ladingdump.WriteTree(ctx, treeOf(files), mount, exportPolicy(), &buf)
		if err != nil {
			return nil, "", notWritten, err
		}
		stem := strings.TrimSuffix(doc.name, path.Ext(doc.name))
		// No row while the save dialog is open.
		report(0, 0, "")
		name, cancelled, err := pickAndWrite(ioCtx, bus, stem+exportSuffix, buf.Bytes())
		switch {
		case cancelled:
			return nil, "", "", nil
		case err != nil:
			return nil, "", notWritten, err
		}
		return nil, "exported " + doc.name + " and " + itoa(uint64(len(files)-1)) + " files beside it to " + name + "; Open file… opens it", "", nil
	})
}

// pickAndWrite opens the host's save dialog and writes data to the file the
// person chose.
func pickAndWrite(ctx context.Context, bus app.BusI, suggested string, data []byte) (name string, cancelled bool, err error) {
	req, err := fsbroker.MarshalDialogRequest(fsbroker.DialogRequest{SuggestedName: suggested})
	if err != nil {
		return
	}
	raw, err := app.RequestWithin(ctx, bus, fsbroker.DialogTimeout, fsbroker.SubjectDialogWrite, req)
	if err != nil {
		return "", false, eh.Errorf("the save dialog: %w", err)
	}
	dr, err := fsbroker.UnmarshalDialogReply(raw)
	if err != nil {
		return "", false, eh.Errorf("the save dialog's answer: %w", err)
	}
	if !dr.Granted {
		return "", true, nil
	}
	ack, err := app.RequestWithin(ctx, bus, fsbroker.HandleOpTimeout, dr.HandleSubjectPrefix+".write", data)
	if err != nil {
		return "", false, eh.Errorf("write the file: %w", err)
	}
	wr, err := fsbroker.UnmarshalDialogReply(ack)
	if err != nil {
		return "", false, eh.Errorf("the write's answer: %w", err)
	}
	if !wr.Granted {
		return "", false, eb.Build().Str("reason", wr.Reason).Errorf("the file was not written")
	}
	name = dr.DisplayName
	if name == "" {
		name = suggested
	}
	return name, false, nil
}

// notebookFiles is the notebook's own tree: its text at the root and every
// file it names beside it — stored results, recordings, images — read from
// where the notebook was opened. A file that cannot be read is left out,
// and is a problem of the notebook wherever it is opened next.
func notebookFiles(nb *mdnotebook.Notebook, doc *document) (files map[string][]byte) {
	files = map[string][]byte{doc.name: doc.text}
	keep := func(p string) {
		if p == "" || strings.Contains(p, "://") {
			return
		}
		p = path.Clean(p)
		if _, have := files[p]; have {
			return
		}
		if data, rErr := fs.ReadFile(doc.fsys, p); rErr == nil {
			files[p] = data
		}
	}
	for _, r := range nb.Records {
		keep(r.Blob)
	}
	for i := range nb.Cells {
		if cell := &nb.Cells[i]; cell.Kind == mdnotebook.CellKindMedia {
			keep(cell.Path)
		}
	}
	for _, img := range nb.Images {
		keep(img.Path)
	}
	return
}

// treeOf is files as a file tree, in path order.
func treeOf(files map[string][]byte) (fsys fs.FS) {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	at := time.Now().UTC()
	m := make(fstest.MapFS, len(paths))
	for _, p := range paths {
		m[p] = &fstest.MapFile{Data: files[p], Mode: 0o644, ModTime: at}
	}
	return m
}

// exportPolicy is how an exported notebook is taken: every file's content
// goes into the file, whatever its size, so nothing is left referenced.
func exportPolicy() (policy ladingingest.Policy) {
	policy = ladingingest.DefaultPolicy()
	policy.Ttl, policy.InlineMax = ladingingest.TtlClass90d, exportInlineMax
	return
}

// exportMount is the mount an exported notebook is a snapshot of: the one
// it was opened from, so a file loaded into a store joins its history, or
// a fresh one under the notebook mount tag.
func exportMount(doc *document) (mount identifier.TaggedId, err error) {
	if doc.ref != nil {
		return doc.ref.mount, nil
	}
	return ladingpublish.MintMount(mountTag)
}
