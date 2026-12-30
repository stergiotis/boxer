package notebook

// The doors of the window (ADR-0415 §SD7): where a notebook is opened from
// and where it is kept. They are items of the Notebook menu: Open file…
// reads one file, a dump that holds the notebook with the results beside
// it, or a text alone; Open from the store… lists the notebooks the lading
// store holds; Open from the file, Open committed and Open sample are
// submenus of the notebooks of the file read last, a registered book and
// the samples. A file of several notebooks opens its first, and the
// switcher over the notebook moves between them without reading it again.
// Export… writes the open notebook, with the results on screen, as one file.
// Store results… publishes to the store (notebook_collect.go).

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
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
)

const (
	tipFile      = "Open a notebook from one file: a file Export… wrote, which holds the notebook with its stored results, or a notebook's text alone."
	tipStored    = "List the notebooks the lading store holds, the newest snapshot of each mount, and open one with its stored results."
	labelSamples = "Open sample"

	whyNoCommitted   = "This build commits no notebook besides the samples."
	whyNoFileList    = "No file that holds several notebooks was opened."
	whySwitchCollect = "The notebook is being stored; switch when that has ended."
	labelExport      = "Export…"
	labelExporting   = "Exporting…"
	tipExport        = "Write the notebook and every file it names — the results on screen, recordings and images — as one file, to hand on or to keep. Open file… opens it again."
	exportSuffix     = ".lading.arrow"
	exportInlineMax  = uint64(1) << 30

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
	// handle is the read handle the file was read through, kept to follow
	// it (notebook_follow.go); "" for a file with none. reopen is the
	// notebook a reload shows again.
	handle string
	reopen string
}

// sampleTips say what each sample is, in its item's hover.
var sampleTips = map[string]string{
	"minimal":   "Two queries, their results and a sentence with a figure from them.",
	"report":    "A report that leads with its figures.",
	"decisions": "What boxer's own decision records say about its history, read from the facts table.",
	"wind":      "Forty-eight hours of global 10 m wind from a NOAA GFS forecast.",
	"renderers": "Every way a result can be drawn.",
}

// doorsState is the committed notebooks of the menu, the file of several
// notebooks read last and the file door's round trips.
type doorsState struct {
	// committed is the registered books' notebooks without the samples, and
	// committedRows the same as the menu draws them; both are read when the
	// menu is first drawn.
	committed     []committedDoc
	committedRows []docdoors.Row
	listed        bool
	// file is the file read last that holds several notebooks: the
	// switcher's and the Open from the file submenu's.
	file *fileOpened

	// trip is the door's round trip: a file that was read lands as its
	// fileOpened, an export lands nothing.
	trip trip[*fileOpened]
}

// doorJob is the file door's round trip as the standard job row reads it.
type doorJob struct{ app *App }

func (inst doorJob) Snapshot() bgjob.Snapshot { return inst.app.doors.trip.Snapshot() }
func (inst doorJob) Cancel()                  { inst.app.doors.trip.Cancel() }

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
	inst.dropOpening()
	inst.browse.shown = false
	inst.touched = true
	inst.setDocument(doc)
	return
}

// showStored shows the store's list a notebook is opened from.
func (inst *App) showStored() {
	if inst.browse.shown {
		// Asked for again while it is on screen: read it again.
		inst.browse.seq++
	}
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
		FileList: true, FileListWhy: whyNoFileList, FileCurrent: -1,
		Stored: true, StoredTip: tipStored,
		Committed: d.committedRows, CommittedEmpty: whyNoCommitted}
	if f := d.file; f != nil {
		switch {
		case inst.collect.job.Running():
			in.FileListWhy = whySwitchCollect
		default:
			in.FileListTip = "The " + itoa(uint64(len(f.paths))) + " notebooks in " + f.name + "; the file is not read again."
			in.FileRows, in.FileCurrent = inst.fileRows(f), inst.currentInFile()
		}
	}
	r := docdoors.RenderMenu(in)
	switch {
	case r.File:
		inst.openFile()
	case r.FileList:
		inst.openInFileGesture(ctx, d.file.paths[r.FileRow])
	case r.Stored:
		inst.showStored()
	case r.Committed:
		inst.openCommittedGesture(ctx, d.committed[r.Row].ref)
	}
	inst.renderEditedMenu(ctx)
	for range c.MenuButton(atomsMenuSamples).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("samples")) {
			for i, file := range samples.Names() {
				name := strings.TrimSuffix(file, ".md")
				tip := sampleTips[name]
				if tip == "" {
					tip = "A sample notebook, which ships with this build."
				}
				for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
					if cmdwidget.Item(inst.ids.PrepareStr("sample"), name).Tip(tip).SendResp() {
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

// fileRows are the file's notebooks as the switcher and the menu list them:
// by path, an edited one said so.
func (inst *App) fileRows(f *fileOpened) (rows []docdoors.Row) {
	rows = make([]docdoors.Row, 0, len(f.paths))
	for _, p := range f.paths {
		r := docdoors.Row{Title: p}
		if inst.keptInFile(f, p) != nil {
			r.Title += " (edited)"
			r.Detail = tipEdited
		}
		rows = append(rows, r)
	}
	return
}

// currentInFile is the index of the open notebook among the paths of the
// file read last, -1 where the window holds none of them.
func (inst *App) currentInFile() int {
	f := inst.doors.file
	if f == nil || inst.doc == nil || inst.doc.file != f {
		return -1
	}
	for i, p := range f.paths {
		if p == inst.doc.inFile {
			return i
		}
	}
	return -1
}

// renderSwitcher draws, over the faces, the choice of the notebook among
// those of the file it is one of: a click switches without reading the
// file again.
func (inst *App) renderSwitcher(ctx app.FrameContextI) {
	f := inst.doors.file
	cur := inst.currentInFile()
	if cur < 0 || len(f.paths) < 2 {
		return
	}
	rows := inst.fileRows(f)
	why := ""
	if inst.collect.job.Running() {
		why = whySwitchCollect
	}
	for range c.Horizontal().KeepIter() {
		c.Label("Notebook").Send()
		for range c.EnabledUi(why == "").KeepIter() {
			for range c.ComboBox(inst.ids.PrepareStr("inFile"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(rows[cur].Title).Keep()).KeepIter() {
				for range c.IdScope(inst.ids.PrepareStr("inFileRows")) {
					for i, r := range rows {
						b := c.Button(inst.ids.PrepareSeq(uint64(i)), c.Atoms().Text(r.Title).Keep()).Selected(i == cur)
						if r.Detail != "" {
							b = b.HoverText(r.Detail)
						}
						if b.SendResp().HasPrimaryClicked() && i != cur && why == "" {
							inst.openInFileGesture(ctx, f.paths[i])
						}
					}
				}
			}
		}
		line := itoa(uint64(cur+1)) + " of " + itoa(uint64(len(f.paths))) + " in " + f.name
		if why != "" {
			line += " · " + why
		}
		weakLabel(line)
	}
}

// openInFileGesture opens another notebook of the file read last as the
// person.
func (inst *App) openInFileGesture(ctx app.FrameContextI, p string) {
	gesture(ctx, opOpenInFile, OpenInFileArgs{Path: p}, func() {
		if oErr := inst.openInFile(p); oErr != nil {
			inst.fail(sourceFileDoor, problems.Problem{Code: codeFileNotOpened, Cause: oErr, Message: "The notebook was not opened from the file."})
		}
	})
}

// openInFile makes the notebook at p of the file read last the window's
// document.
func (inst *App) openInFile(p string) (err error) {
	f := inst.doors.file
	switch {
	case f == nil:
		return eh.Errorf("no file that holds several notebooks was opened")
	case inst.collect.job.Running():
		return eh.Errorf("the results are being stored; switch when that is done")
	}
	for _, have := range f.paths {
		if have == p {
			return inst.openFromFile(f, p)
		}
	}
	return eb.Build().Str("path", p).Str("file", f.name).Errorf("the file holds no notebook at that path")
}

// openFromFile makes the notebook at p of the file's snapshot the window's
// document. An edited notebook of the same file that is switched away from
// is kept, and found again as it was left.
func (inst *App) openFromFile(f *fileOpened, p string) (err error) {
	if inst.doc != nil && inst.doc.file == f && inst.doc.inFile == p {
		inst.browse.shown = false
		return nil
	}
	if kept := inst.keptInFile(f, p); kept != nil {
		inst.openKept(kept)
		return nil
	}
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
	inst.dropOpening()
	inst.browse.shown = false
	inst.touched = true
	inst.setDocument(&document{name: path.Base(p), origin: "file " + f.name + " · " + p, text: h.Data, fsys: dir, file: f, inFile: p, handle: f.handle})
	return
}

// doorBusy says what the file door is doing, "" for nothing.
func (inst *App) doorBusy() string { return inst.doors.trip.what() }

// doorCancelled is the outcome of a round trip the person cancelled.
func doorCancelled(what string) string {
	if what == doorExporting {
		return "the export was cancelled"
	}
	return "opening the file was cancelled; what was open stays open"
}

// startDoor runs one round trip of the file door off the frame; a second
// one waits for the first. run reports how far it came through report; a
// round trip the person cancelled drops what it opened, and says so.
func (inst *App) startDoor(what string, run tripRun[*fileOpened]) (started bool) {
	if inst.bus == nil || inst.scope == nil {
		inst.fail(sourceFileDoor, problems.Problem{Code: codeFileNotOpened, Message: whyNoHostFiles})
		return false
	}
	if !inst.doors.trip.start(inst.scope, what, doorCancelled, run) {
		inst.setNote("the window is still reading or writing a file; try again when it is done")
		return false
	}
	return true
}

// landDoors takes what the file door's last round trip came to.
func (inst *App) landDoors() {
	did, landed, note, failed, failure := inst.doors.trip.take()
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
	reloaded := did == doorReloading
	if reloaded {
		switch {
		case inst.doc == nil || inst.doc.handle != landed.handle:
			return
		case inst.doc.edited || inst.keptOfFile(inst.doc.file) || inst.cells.openKey() != 0 || inst.views.source.dirty():
			inst.setNote(landed.name + " changed on disk; it was not read again, so your edits stay. Open file… takes the version on disk")
			return
		}
	}
	switch {
	case landed.fsys == nil:
		inst.dropOpening()
		inst.browse.shown = false
		inst.touched = true
		inst.setDocument(&document{name: landed.name, origin: "file " + landed.name, text: landed.text, fsys: emptyFS{}, handle: landed.handle})
		if !reloaded {
			inst.setNote("opened the text alone: a text file has no folder beside it, so the results it stores are missing. Export… writes a notebook with its results as one file")
		}
	default:
		// A file opens its first notebook, a reload the one it showed; one
		// of several is the switcher's, in place of the file read before.
		inst.doors.file = nil
		if len(landed.paths) > 1 {
			inst.doors.file = landed
		}
		p := landed.paths[0]
		for _, have := range landed.paths {
			if reloaded && have == landed.reopen {
				p = have
			}
		}
		if oErr := inst.openFromFile(landed, p); oErr != nil {
			inst.fail(sourceFileDoor, problems.Problem{Code: codeFileNotOpened, Cause: oErr, Message: "The notebook was not opened from the file."})
			if !reloaded && landed.handle != "" {
				inst.releaseHandle(landed.handle, nil)
			}
			return
		}
		if len(landed.paths) > 1 && !reloaded {
			inst.setNote(landed.name + " holds " + itoa(uint64(len(landed.paths))) + " notebooks; opened " + landed.paths[0] + ", and the Notebook choice above the tabs switches to the others")
		}
	}
	if reloaded {
		inst.setNote("read " + landed.name + " again: it changed on disk")
		return
	}
	inst.follow(landed.handle)
}

// openFile asks the person for a file and reads it.
func (inst *App) openFile() {
	bus, ioCtx := inst.bus, inst.ioCtx
	inst.startDoor(doorOpening, func(ctx context.Context, report bgjob.Reporter) (landed *fileOpened, note string, failed string, err error) {
		name, body, handle, cancelled, err := pickAndRead(ctx, bus, func(name string) { report(0, 0, "reading "+name) })
		switch {
		case cancelled || ctx.Err() != nil:
			if handle != "" {
				teardownFollow(ioCtx, bus, handle, nil)
			}
			return nil, "", "", nil
		case err != nil:
			return nil, "", "The file was not read, so nothing was opened.", err
		}
		landed, err = readNotebookFile(ctx, name, body, report)
		if err != nil || ctx.Err() != nil {
			// A cancel that comes after this check drops the handle
			// unclosed; the broker closes it with the window.
			teardownFollow(ioCtx, bus, handle, nil)
		}
		if err != nil {
			return nil, "", "The file holds no notebook the window can open.", err
		}
		landed.handle = handle
		return landed, "", "", nil
	})
}

// pickAndRead opens the host's file dialog and reads the file the person
// chose; chosen is told its name before it is read. The read handle is
// handed back open, for the window to follow the file with
// (notebook_follow.go); the caller closes it.
func pickAndRead(ctx context.Context, bus app.BusI, chosen func(name string)) (name string, body []byte, handle string, cancelled bool, err error) {
	raw, err := app.RequestWithin(ctx, bus, fsbroker.DialogTimeout, fsbroker.SubjectDialogRead, nil)
	if err != nil {
		return "", nil, "", false, eh.Errorf("the file dialog: %w", err)
	}
	dr, err := fsbroker.UnmarshalDialogReply(raw)
	if err != nil {
		return "", nil, "", false, eh.Errorf("the file dialog's answer: %w", err)
	}
	if !dr.Granted {
		// A dialog the person closed asked for nothing.
		return "", nil, "", true, nil
	}
	if chosen != nil {
		chosen(path.Base(dr.DisplayName))
	}
	body, err = readHandle(ctx, bus, dr.HandleSubjectPrefix)
	if err != nil {
		teardownFollow(ctx, bus, dr.HandleSubjectPrefix, nil)
		return "", nil, "", false, err
	}
	name = dr.DisplayName
	if name == "" {
		name = "notebook.md"
	}
	return path.Base(name), body, dr.HandleSubjectPrefix, false, nil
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
			return nil, eb.Build().Str("file", name).Errorf("the text holds no query with a name, so it is not a notebook")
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

// maxTabFileBytes bounds the notebook file a tab reads, at what the
// desktop's file dialog hands a window in one read.
const maxTabFileBytes = 64 << 20

// LoadTabFile is a tab binary's prepare step for a notebook: it reads the
// file [TabFile] names beside the page, with the tab host's read (such as
// tabhost.ReadPageFile), and has the window open it. A tab has no file
// dialog, so the file a notebook is opened from is one the bundle holds. The
// id is empty when [TabFile] is unset.
func LoadTabFile(ctx context.Context, base string, read func(ctx context.Context, base string, filePath string, maxBytes int64) (body []byte, err error)) (id app.AppIdT, err error) {
	p := TabFile.Get()
	if p == "" {
		return
	}
	body, err := read(ctx, base, p, maxTabFileBytes)
	if err != nil {
		return
	}
	return SeedFile(ctx, path.Base(p), body)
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
	if err := inst.settleTyping(); err != nil {
		inst.fail(sourceFileDoor, problems.Problem{Code: codeNotExported, Cause: err, Message: "Not exported: the cell being edited could not be written into the notebook."})
		return
	}
	doc := inst.doc
	missing := len(inst.cells.needed) + len(inst.cells.blocked)
	s := inst.sealing()
	stem := strings.TrimSuffix(doc.name, path.Ext(doc.name))
	if !inst.startDoor(doorExporting, saveRun[*fileOpened](inst.ioCtx, inst.bus, stem+exportSuffix, "The notebook was not exported, and no file was written.",
		func(ctx context.Context, report bgjob.Reporter) (out saved, err error) {
			report(0, 0, "writing "+doc.name+" and the files it names")
			sealed, err := s.seal()
			if err != nil {
				return
			}
			files := sealed.files
			files[doc.name] = sealed.text
			mount, err := exportMount(doc)
			if err != nil {
				return
			}
			out.data, err = writeDump(ctx, files, mount)
			out.note = func(name string) string {
				note := "Exported " + doc.name + " and " + countOf(len(files)-1, "file", "files") + " beside it to " + name + ". Open file… opens it."
				if missing > 0 {
					note += " " + countOf(missing, "query was", "queries were") + " exported without a current result."
				}
				return note
			}
			return
		})) {
		s.release()
	}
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
	defer func() {
		if dr.HandleSubjectPrefix != "" && bus != nil {
			_, _ = app.RequestWithin(context.WithoutCancel(ctx), bus, followTeardownTimeout, dr.HandleSubjectPrefix+opClose, nil)
		}
	}()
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

// filesBeside are the files a notebook names beside its text — stored
// results, recordings, images — read from fsys, the notebook's directory,
// by path. A file that cannot be read is left out, and is a problem of the
// notebook wherever it is opened next.
func filesBeside(nb *mdnotebook.Notebook, fsys fs.FS) (files map[string][]byte) {
	files = map[string][]byte{}
	if fsys == nil {
		return
	}
	keep := func(p string) {
		if p == "" || strings.Contains(p, "://") {
			return
		}
		p = path.Clean(p)
		if _, have := files[p]; have {
			return
		}
		if data, rErr := fs.ReadFile(fsys, p); rErr == nil {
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

// writeDump is files — a notebook's text and what it names — as the one
// file Export… writes: a dump of one snapshot of mount, with every file's
// content in it.
func writeDump(ctx context.Context, files map[string][]byte, mount identifier.TaggedId) (dump []byte, err error) {
	var buf bytes.Buffer
	if _, _, _, err = ladingdump.WriteTree(ctx, treeOf(files), mount, exportPolicy(), &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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
