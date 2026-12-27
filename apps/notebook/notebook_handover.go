package notebook

// Hand-overs between this window and others (ADR-0371 §SD10, ADR-0430). The
// text goes to mdedit by mdedit's launch config, with the snapshot the
// document is of, and comes back the same way by this app's own (launchcfg);
// a question goes to a chat. Each hand-over opens a window; neither window
// follows the other afterwards.
//
// Where the host registers an editor app, the Edit menu offers that instead
// (ADR-0365), and its saves come back into this window's text.

import (
	"context"
	"io/fs"
	"path"
	"time"

	mdlaunch "github.com/stergiotis/boxer/apps/mdedit/launchcfg"
	"github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// emptyFS is the directory of a notebook that has none: every file it
// names is missing, so nothing it stores is found.
type emptyFS struct{}

func (emptyFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// handOver opens the notebook a launch config carries. A config that does
// not decode fails the mount: the host validated the claimed kind at the
// boundary, so the bytes are a defect, and a plain window in their place
// would hide it (ADR-0135 §SD4).
func (inst *App) handOver(raw []byte) (handed bool, err error) {
	if len(raw) == 0 {
		return false, nil
	}
	l, err := buscodec.Decode[launchcfg.NotebookLaunch](raw)
	if err != nil {
		return false, eh.Errorf("notebook: decode launch config: %w", err)
	}
	if l.Draft != 0 && inst.drafts.storage != nil {
		// Another window may have it: this one then shows a copy.
		if l.Text != "" {
			inst.drafts.hold(l.Draft)
		} else {
			kept, found, gErr := inst.drafts.storage.Get(inst.ioCtx, draftKey(l.Draft))
			if gErr == nil && found {
				return true, inst.takeDraft(l.Draft, kept)
			}
			inst.fail(sourceHandOver, problems.Problem{Code: codeDraftUnreadable, Cause: gErr,
				Message: "The edited notebook " + l.Name + " could not be read from the store, so it was not opened. Open edited, in the Notebook menu, lists the ones that are kept."})
			return false, nil
		}
	}
	name := l.Name
	if name == "" && l.Path != "" {
		name = path.Base(l.Path)
	}
	if name == "" {
		name = "notebook.md"
	}
	switch {
	case l.Mount != 0 && l.Path != "":
		// The snapshot is read first: the stored results are beside it. A
		// text that came along replaces the snapshot's when it lands.
		inst.opening = &snapshotRef{mount: identifier.TaggedId(l.Mount), snap: time.Unix(0, l.SnapNanos), path: path.Clean(l.Path)}
		inst.handed, inst.handedName, inst.handedHistory = l.Text, name, l.History
	case l.Book != "" && l.Path != "":
		// A committed notebook is read where it lies, so the results it
		// stores come with it. A book this build does not hold leaves the
		// text that came along, and says what is missing.
		ref := appbook.Ref{Kind: app.KindNotebooklet, Book: l.Book, Path: path.Clean(l.Path)}
		doc, rErr := committedDocument(ref, l.Text)
		switch {
		case rErr == nil:
			doc.history = l.History
			inst.setDocument(doc)
		case l.Text != "":
			inst.setDocument(&document{name: name, origin: "handed over as " + name, text: []byte(l.Text), fsys: emptyFS{}, handed: true, history: l.History})
			inst.fail(sourceHandOver, problems.Problem{Code: codeBookUnreadable, Cause: rErr,
				Message: "The notebook's book could not be read here, so the text is shown without its stored results."})
		default:
			inst.fail(sourceHandOver, problems.Problem{Code: codeBookUnreadable, Cause: rErr,
				Message: "The notebook's book could not be read here, so nothing was opened."})
			return false, nil
		}
	case l.Text != "":
		inst.setDocument(&document{name: name, origin: "handed over as " + name, text: []byte(l.Text), fsys: emptyFS{}, handed: true, history: l.History})
	default:
		return false, nil
	}
	return true, nil
}

// committedDocument is the notebook ref names in its registered book, with
// the files beside it. A text that differs from the book's is an edit of
// it, shown over what the book stores.
func committedDocument(ref appbook.Ref, text string) (doc *document, err error) {
	resolved, err := appbook.Resolve(ref)
	if err != nil {
		return
	}
	doc = &document{name: path.Base(ref.Path), origin: "book " + ref.Book + " · " + ref.Path, text: resolved.Text, base: resolved.Text, fsys: resolved.Files, book: &ref}
	if text != "" && text != string(resolved.Text) {
		doc.text, doc.edited = []byte(text), true
	}
	return
}

const (
	labelEditInMdedit = "Edit in mdedit"
	tipEditInMdedit   = "Open mdedit on the notebook's text, with the snapshot it is of. Open in notebook there brings the text back to a notebook window."
)

// editInMdedit asks the window host for an mdedit window on the text. The
// request runs off the render goroutine and the status row says what it
// came to once the host answered.
func (inst *App) editInMdedit() {
	if inst.doc == nil || inst.bus == nil {
		return
	}
	if err := inst.settleTyping(); err != nil {
		inst.fail(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: err,
			Message: "The cell being edited could not be written into the notebook before opening mdedit."})
		return
	}
	l := mdlaunch.MdeditLaunch{Text: string(inst.doc.text), Name: inst.doc.name}
	if r := inst.doc.ref; r != nil {
		l.Mount, l.SnapNanos, l.Path = r.mount.Value(), r.snap.UnixNano(), r.path
	}
	if b := inst.doc.book; b != nil {
		l.Book, l.Path = b.Book, b.Path
	}
	cfg, err := buscodec.Encode(l)
	if err != nil {
		inst.fail(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: err,
			Message: "The text could not be handed to mdedit, so no window was opened."})
		return
	}
	inst.openWindow(mdlaunch.AppId, mdlaunch.Kind, cfg, "Opening mdedit…", "Opened in mdedit. Open in notebook there brings the text back.",
		"mdedit was not opened: the window host did not answer the request.")
}

// isHandBusy reports whether a window hand-over request is currently in flight.
func (inst *App) isHandBusy() bool {
	inst.mu.Lock()
	busy := inst.handBusy
	inst.mu.Unlock()
	return busy
}

// openWindow asks the window host for a window of another app, off the
// frame; the row above the notebook says what came of it.
func (inst *App) openWindow(target app.AppIdT, kind string, cfg []byte, opening string, opened string, failed string) {
	inst.mu.Lock()
	busy := inst.handBusy
	inst.handBusy = true
	inst.mu.Unlock()
	if busy {
		return
	}
	bus := inst.bus
	inst.setNote(opening)
	started := inst.scope.Go(func(context.Context) {
		_, oErr := windowopen.RequestOpen(inst.ioCtx, bus, target, kind, cfg)
		inst.mu.Lock()
		defer inst.mu.Unlock()
		inst.handBusy = false
		if oErr != nil {
			inst.handErr, inst.handFailed = oErr, failed
		} else {
			inst.handNote = opened
		}
	})
	if !started {
		inst.mu.Lock()
		inst.handBusy = false
		inst.mu.Unlock()
	}
}

// workingsetMaxBytes is the window host's launch-config ceiling (64 KiB).
const workingsetMaxBytes = 64 << 10

// workingsetHistoryRoom is what the changes may take beside l's text. The
// envelope around the fields is a few hundred bytes.
func workingsetHistoryRoom(l *launchcfg.NotebookLaunch) int {
	return nbdraft.KeptMaxBytes - len(l.Text) - len(l.Name) - 512
}

// ComposeWorkingset is the host's closing-edge hook (ADR-0148 §SD4): the
// launch config that opens this window's notebook again, written only when
// the person did something in the window. A notebook of a snapshot is
// named by its snapshot, with its text when that was edited here; a text
// that is of no snapshot travels whole, unless it is a committed notebook,
// which is named by its book. A sample that was not edited is not kept: an
// empty window offers it.
//
// The work nothing else holds is written as drafts first (ADR-0441), and a
// text too long for a launch config is named by its draft alone. The host
// also calls it for a layout that is saved while the window stays open.
func (inst *App) ComposeWorkingset() (cfg []byte, dirty bool, err error) {
	if tErr := inst.settleTyping(); tErr != nil {
		inst.log.Warn().Err(tErr).Msg("notebook: what was typed last is not kept")
	}
	if !inst.touched {
		return nil, false, nil
	}
	kept, dErr := inst.keepDrafts()
	if dErr != nil {
		inst.log.Warn().Err(dErr).Msg("notebook: the edited notebooks are not kept as drafts")
	}
	doc := inst.doc
	if doc == nil || (doc.sample != "" && !doc.edited) || (len(doc.text) == 0 && !doc.edited) {
		return nil, false, nil
	}
	l, err := launchOf(doc, inst.cells.draft.History, workingsetHistoryRoom)
	if err != nil {
		return nil, false, err
	}
	l.Draft = kept
	for {
		if cfg, err = buscodec.Encode(l); err != nil {
			return nil, false, eh.Errorf("notebook: encode workingset: %w", err)
		}
		switch {
		case len(cfg) <= workingsetMaxBytes:
			return cfg, true, nil
		case l.History != "":
			l.History = ""
		case l.Draft != 0 && l.Text != "":
			l.Text = ""
		default:
			inst.log.Warn().Int("bytes", len(cfg)).Int("limit", workingsetMaxBytes).Msg("notebook: workingset exceeds launch config ceiling; skipping")
			return nil, false, nil
		}
	}
}

// landHandOver takes the outcome of a hand-over into the status row.
func (inst *App) landHandOver() {
	inst.mu.Lock()
	note, hErr, failed := inst.handNote, inst.handErr, inst.handFailed
	inst.handNote, inst.handErr = "", nil
	inst.mu.Unlock()
	if note != "" {
		inst.setNote(note)
	}
	if hErr != nil {
		inst.fail(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: hErr,
			Message: failed})
	}
}
