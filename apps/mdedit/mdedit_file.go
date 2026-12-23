package mdedit

// File I/O through the fs Powerbox (ADR-0178 M4).
//
// Three gestures — Open, Save, Save as — over `fsbroker`'s two dialog
// subjects. The broker's grant model shapes all of them, and it is worth
// stating what it gives and what it withholds, because both are visible to
// whoever uses this.
//
// **The app never learns the path.** `DialogReply` carries a handle subject
// prefix and — since the Powerbox widening ADR-0178 had recorded as a
// deferral — the file's BASENAME; `handle.path` stays inside the broker
// ([ADR-0026](../../doc/adr/0026-app-runtime-and-capability-subjects.md) §SD7).
// So the editor can now title what it has open and tell two documents apart,
// while still never seeing a directory or a location. The name is the
// broker's own truth (`filepath.Base` of the resolved path), not an echo of
// the suggestion this app put in the save dialog — the user may have typed
// something else entirely, and echoing the suggestion back would be a guess
// presented as a fact.
//
// **A read handle can never write.** The broker refuses it by mode, by design,
// so opening a document does not give the app anywhere to save it. The first
// Save after an Open therefore raises a dialog — the portal-style behaviour
// ADR-0178 chose over asking fsbroker for a read-write mode — and every save
// after that reuses the granted handle silently.
//
// **The cap set stays narrow.** The manifest declares the two dialog subjects
// only. `runtime.fs.handle.{uuid}.>` is granted by the broker at the moment the user
// approves a dialog, and revoked on close, so a static `runtime.fs.handle.>` in the
// manifest would widen the app's standing authority to every handle the broker
// ever mints in exchange for nothing.
//
// Everything here runs OFF the render goroutine: each gesture is one or two
// blocking bus round-trips, and one of them is a human deciding in a file
// picker. Results come back through the guarded fields drainAsync moves onto
// the render thread.

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

// Handle ops. The broker splits `runtime.fs.handle.{uuid}.{op}` on dots, so these are
// appended to the prefix the dialog reply carried.
const (
	opRead  = ".read"
	opWrite = ".write"
	opClose = ".close"
)

const (
	// defaultFileName is the save dialog's suggestion when the document gives
	// nothing better to go on.
	defaultFileName = "untitled.md"

	// maxSuggestedNameLen bounds a name derived from a heading. A heading can
	// be a sentence; a filename should not be.
	maxSuggestedNameLen = 48

	// dialogTimeout and transferTimeout come from the broker rather than being
	// chosen here: which of its requests waits on a person is a property of
	// the subject, and fsbroker is what knows it. Named locally only so the
	// call sites below read as prose.
	dialogTimeout   = fsbroker.DialogTimeout
	transferTimeout = fsbroker.HandleOpTimeout

	// discardConfirmFor is how long the first click of a two-click discard
	// stays armed: long enough to read the status line and click again.
	discardConfirmFor = 10 * time.Second

	// discardOpen is the Open button as confirmReplace knows it; a snapshot
	// load is known by its load key.
	discardOpen = "open"
)

// Hover help for the file row.
const (
	tipOpen = "Open a document from a file. The system file picker chooses it — this app never sees your filesystem, only the one file you pick. The current document is replaced, so save it first if it matters."

	tipSave = "Save to the file this document is bound to, asking where to put it the first time. Opening a file does NOT bind it for saving: the Powerbox grants read and write separately and refuses a write on a read handle, so the first save after an open asks once and then stays quiet."

	tipSaveAs = "Save to a different file, and bind the document to that one from now on. The file it was opened from is then no longer followed."

	tipFileBound = "The file this document saves to, by name only. The Powerbox reveals the basename and keeps the path, so the badge can say which file — never where it lives."

	tipFileRead = "The file this document was opened from, by name only — the Powerbox reveals the basename and keeps the path. Opening does not bind for saving; the first Save still asks where."
)

// fileOpE distinguishes what a finished file goroutine was doing, so the drain
// applies the right thing.
type fileOpE uint8

const (
	fileOpNone fileOpE = iota
	fileOpOpen
	fileOpSave
)

// fileResult is one completed file gesture, handed from the goroutine to the
// render thread. Assembled off-thread and read under inst.mu.
type fileResult struct {
	op fileOpE
	// text is the document read by fileOpOpen, and base the buffer it was
	// asked to replace.
	text string
	base string
	// saved is the snapshot that actually landed, for fileOpSave. The
	// checkpoint is what reached the disk, not what the buffer holds when the
	// reply arrives — the reader may have typed while the write was in
	// flight, and that typing is genuinely unsaved.
	saved string
	// handle is the write-handle prefix to reuse for later saves.
	handle string
	// displayName is the basename the broker named in the dialog reply —
	// which file, never where. Set only when a dialog actually ran: a silent
	// save through the existing handle learns nothing new about the name and
	// must not clobber it.
	displayName string
	// cancelled separates "the user pressed Cancel" from "it failed". One is
	// not an error and must not be logged or coloured like one.
	cancelled bool
	// dropHandle asks the render thread to forget the bound file, set only
	// when the BROKER refused a write through the bound handle — that handle
	// is then demonstrably not somewhere to save. A "Save as" that was
	// cancelled or refused says nothing about the bound file and leaves it
	// alone.
	dropHandle bool
	// follow is the opened file's follow (mdedit_follow.go), nil with
	// followErr saying why there is none. Following is an enhancement, not
	// the gesture — its failure never fails the open.
	follow    *followState
	followErr error
	// followEnds says a save went to a file that could not be shown to be the
	// followed one, so the follow has to stop: it would otherwise reload the
	// old file's text into a document bound to the new one.
	followEnds bool
	err        error
}

// ---------------------------------------------------------------------------
// Pure helpers
// ---------------------------------------------------------------------------

// suggestedFileName is what the save dialog pre-fills, derived from the
// document's first heading.
//
// Advisory in the strongest sense: the broker never derives the write path
// from it and the user may replace it outright. That is also why the editor
// does not remember it as "the filename" afterwards — it is what this app
// asked for, not what the user chose.
func suggestedFileName(headings []markdown.HeadingInfo) (name string) {
	base := sanitiseFileBase(firstHeadingText(headings))
	if base == "" {
		return defaultFileName
	}
	return base + ".md"
}

// firstHeadingText is the document's working title: the first heading that
// has text, or "".
func firstHeadingText(headings []markdown.HeadingInfo) (title string) {
	for _, h := range headings {
		if h.Text != "" {
			return h.Text
		}
	}
	return ""
}

// sanitiseFileBase reduces a heading to something that can be a basename:
// letters, digits and single hyphens, trimmed and bounded.
//
// Deliberately conservative rather than merely legal. The picker treats the
// hint as a basename and reduces any directory component away, so a `/` here
// would silently lose everything before it; dropping every separator up front
// means the suggestion says what it looks like.
func sanitiseFileBase(title string) (base string) {
	var b strings.Builder
	lastDash := false
	for _, r := range title {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= maxSuggestedNameLen {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// readReplyError reports whether a reply to `runtime.fs.handle.{uuid}.read` is the
// broker refusing rather than the file's bytes.
//
// The op answers with the raw body on success and a CBOR DialogReply on
// failure, so the two share one channel and something has to tell them apart.
// A successful decode is the discriminator, and it is safe for the documents
// this app edits rather than merely unlikely to collide: the encoded reply
// begins 0x81, a UTF-8 CONTINUATION byte, which no valid UTF-8 text can start
// with. A test pins that leading byte so the argument cannot rot quietly.
//
// An empty file decodes to nothing and reads as content, which is right — an
// empty document is a document.
func readReplyError(reply []byte) (reason string, isErr bool) {
	r, err := fsbroker.UnmarshalDialogReply(reply)
	if err != nil || r.Granted {
		return "", false
	}
	reason = r.Reason
	if reason == "" {
		reason = "the file could not be read"
	}
	return reason, true
}

// ---------------------------------------------------------------------------
// Gestures
// ---------------------------------------------------------------------------

// fileUnsettled reports whether a file gesture is running or its result still
// waits for the render thread. Another gesture's click is dropped meanwhile,
// and what else replaces the buffer — a followed reload, a snapshot load —
// waits: until a save has landed, which file the document belongs to is
// undecided.
func (inst *App) fileUnsettled() (unsettled bool) {
	inst.mu.Lock()
	unsettled = inst.fileBusy || inst.fileDone
	inst.mu.Unlock()
	return
}

// beginFile claims the single in-flight slot, reporting false while another
// gesture is unsettled. A result not applied yet counts: a save begun over it
// would write the buffer an open is about to replace.
func (inst *App) beginFile(op fileOpE, status string) (ok bool) {
	inst.mu.Lock()
	if inst.fileBusy || inst.fileDone {
		inst.mu.Unlock()
		return false
	}
	inst.fileBusy = true
	inst.fileOp = op
	inst.mu.Unlock()
	inst.setStatus(status)
	return true
}

// finishFile publishes a result to the render thread. After Unmount no frame
// takes it, so a follow it carries ends here.
func (inst *App) finishFile(res fileResult) {
	inst.mu.Lock()
	inst.fileBusy = false
	inst.fileOp = fileOpNone
	inst.fileDone = true
	inst.fileRes = res
	left := inst.unmounted
	inst.mu.Unlock()
	if left {
		teardownFollow(inst.ioCtx, inst.bus, res.follow)
	}
}

// readHandle reads the text of the file behind a granted read handle.
func (inst *App) readHandle(handle string) (text string, err error) {
	body, err := app.RequestWithin(inst.ioCtx, inst.bus, transferTimeout, handle+opRead, nil)
	if err != nil {
		return "", err
	}
	if reason, isErr := readReplyError(body); isErr {
		return "", errFile(reason)
	}
	return documentText(body)
}

// closeHandle gives a granted handle back, best effort. Blocks on the bus.
func (inst *App) closeHandle(handle string) {
	_, _ = app.RequestWithin(inst.ioCtx, inst.bus, transferTimeout, handle+opClose, nil)
}

// documentText is a file's bytes as a document. The editor's widget replaces
// bytes that are not UTF-8 and hands the replacements back with the first
// edit, so a save would write them over the file: such a file is refused.
func documentText(body []byte) (text string, err error) {
	if !utf8.Valid(body) {
		return "", errFile("the file is not UTF-8 text")
	}
	return string(body), nil
}

// openFile raises the read dialog and loads whatever the user picks.
//
// An open REPLACES the buffer through a whole-buffer rebind, outside the
// widget's edit path, so egui's undo does not describe it and the autosave
// carries the new document over the persisted one within a few seconds. With
// unsaved changes that is a way to lose work by clicking the wrong button, so
// the first click on a modified document refuses and says so; a second click
// means it. Two clicks rather than a confirmation dialog because there is no
// dialog facility here but the picker, and rather than a flat refusal because
// a scratch buffer the reader wants rid of should not have to be saved
// somewhere first to be discarded.
func (inst *App) openFile() {
	if inst.bus == nil {
		inst.noBus("Opening a file")
		return
	}
	if !inst.confirmReplace(discardOpen, "open anyway, or keep them?") {
		return
	}
	if !inst.beginFile(fileOpOpen, "choose a file to open…") {
		return
	}
	// The current follow stays until the new document takes the buffer: a
	// cancelled dialog or a failed read leaves the document on screen, and
	// with it the file it follows. drainFollow holds meanwhile.
	bus, base := inst.bus, inst.src
	go func() {
		res := fileResult{op: fileOpOpen, base: base}
		defer func() { inst.finishFile(res) }()
		// Run to completion: the broker requests take no context.
		_ = task.RunToCompletion(inst.tasks, task.SpawnOpts{Kind: "mdedit.open", Title: "open a file"}, func() error {
			reply, err := app.RequestWithin(inst.ioCtx, bus, dialogTimeout, fsbroker.SubjectDialogRead, nil)
			if err != nil {
				res.err = err
				return res.err
			}
			dr, derr := fsbroker.UnmarshalDialogReply(reply)
			if derr != nil {
				res.err = derr
				return res.err
			}
			if !dr.Granted {
				res.cancelled = true
				return res.err
			}
			res.displayName = dr.DisplayName

			// The handle is kept while the file can be followed: the broker
			// watches the file for it and re-reads ride it. Otherwise, or
			// when the read failed, it goes back.
			res.follow, res.followErr = inst.startFollow(dr.HandleSubjectPrefix)
			res.text, res.err = inst.readHandle(dr.HandleSubjectPrefix)
			switch {
			case res.follow == nil:
				inst.closeHandle(dr.HandleSubjectPrefix)
			case res.err != nil:
				teardownFollow(inst.ioCtx, bus, res.follow)
				res.follow = nil
			}
			return res.err
		})
	}()
}

// saveFile writes the buffer to the bound file, raising the save dialog when
// there is none — or when the caller asked for one ("Save as").
func (inst *App) saveFile(chooseFile bool) {
	if inst.bus == nil {
		inst.noBus("Saving to a file")
		return
	}
	handle := inst.writeHandle
	if chooseFile {
		handle = ""
	}
	status := "saving…"
	if handle == "" {
		status = "choose where to save…"
	}
	if !inst.beginFile(fileOpSave, status) {
		return
	}
	bus := inst.bus
	snapshot := inst.src
	suggested := suggestedFileName(inst.headings())
	// What the save is compared with when a dialog names its target: the
	// followed file, by handle and by the name it was opened under.
	followed := ""
	if inst.follow != nil {
		followed = inst.follow.handle
	}
	followedName := inst.readName
	go func() {
		asked := handle == ""
		res := fileResult{op: fileOpSave, handle: handle}
		defer func() { inst.finishFile(res) }()
		// Run to completion, like the open.
		_ = task.RunToCompletion(inst.tasks, task.SpawnOpts{Kind: "mdedit.save", Title: "save to a file"}, func() error {
			if asked {
				reqBytes, merr := fsbroker.MarshalDialogRequest(fsbroker.DialogRequest{SuggestedName: suggested})
				if merr != nil {
					res.err = merr
					return res.err
				}
				reply, err := app.RequestWithin(inst.ioCtx, bus, dialogTimeout, fsbroker.SubjectDialogWrite, reqBytes)
				if err != nil {
					res.err = err
					return res.err
				}
				dr, derr := fsbroker.UnmarshalDialogReply(reply)
				if derr != nil {
					res.err = derr
					return res.err
				}
				if !dr.Granted {
					res.cancelled = true
					return res.err
				}
				res.handle = dr.HandleSubjectPrefix
				res.displayName = dr.DisplayName
			} else {
				// A save through the bound handle goes where the last one
				// went, and that one settled the follow.
				followed = ""
			}
			// Equal names are only a candidate; the write decides below.
			sameName := followed != "" && res.displayName == followedName
			heldBefore := sameName && inst.followedHolds(followed, snapshot)

			var refused bool
			refused, res.err = inst.writeThrough(res.handle, snapshot)
			if res.err != nil {
				if asked {
					// The document never became this file's; the one it was
					// bound to, if any, stands.
					inst.closeHandle(res.handle)
				} else {
					// The bound handle may have been closed or revoked under
					// us. Dropping it sends the next Save back through the
					// dialog rather than retrying what the broker declined.
					res.dropHandle = refused
				}
				return res.err
			}
			res.saved = snapshot
			res.followEnds = followed != "" &&
				!(sameName && !heldBefore && inst.followedHolds(followed, snapshot))
			return res.err
		})
	}()
}

// writeThrough writes text through a granted write handle; refused says the
// broker declined it, rather than did not answer.
func (inst *App) writeThrough(handle string, text string) (refused bool, err error) {
	ack, err := app.RequestWithin(inst.ioCtx, inst.bus, transferTimeout, handle+opWrite, []byte(text))
	if err != nil {
		return false, err
	}
	wr, err := fsbroker.UnmarshalDialogReply(ack)
	if err != nil {
		return false, err
	}
	if !wr.Granted {
		return true, errFile(wr.Reason)
	}
	return false, nil
}

// followedHolds reads the followed file and reports whether it holds exactly
// text. Asked before and after a write, it is how a save finds out whether it
// went to the followed file: the broker names files by basename only, and two
// folders can each hold a notes.md. A file that held the text already proves
// nothing, and the caller then ends the follow — a lost follow costs an Open,
// a wrong one costs the document. Runs on the save goroutine.
func (inst *App) followedHolds(handle string, text string) (yes bool) {
	held, err := inst.readHandle(handle)
	return err == nil && held == text
}

// newDocument is a document that takes the window's buffer: its text, the
// name it is shown under, and what comes with it.
type newDocument struct {
	text string
	name string
	// snapshot and images are set for a document read from a snapshot.
	snapshot *snapshotRef
	images   *snapshotImages
	// follow is set for a file that is followed on disk.
	follow *followState
}

// replaceDocument makes d the window's document: everything that belonged to
// the previous one — its follow, its save target, its snapshot, a load still
// running — goes with it. The one way a document other than the restored or
// handed-over one gets into the buffer. The autosave carries d into the
// store by itself, since the store holds other text.
func (inst *App) replaceDocument(d newDocument) {
	inst.stopFollow()
	inst.unbindFile()
	inst.cancelSnapshotLoad()
	inst.rebindBuffer(d.text)
	inst.saved = d.text
	// The caret has nowhere meaningful to be in a document the reader has
	// not seen; the top is where they will start reading.
	inst.requestCaret(0, 0, false)
	inst.readName, inst.readFromSnapshot = d.name, d.snapshot != nil
	inst.nbHand.name = ""
	inst.snapRef = d.snapshot
	inst.setSnapshotImages(d.images)
	inst.follow, inst.followActive = d.follow, d.follow != nil
}

// editedSince reports whether the buffer holds unsaved edits made after base,
// the text a load was asked to replace. Such edits are kept: nobody agreed to
// discard them.
func (inst *App) editedSince(base string) (yes bool) {
	return inst.dirty() && inst.src != base
}

// unbindFile forgets the save target, because another document took the
// buffer: the next Save asks where to put it rather than writing it over the
// file the previous document was saved to. The write grant goes back too.
func (inst *App) unbindFile() {
	handle := inst.writeHandle
	inst.writeHandle = ""
	inst.boundName = ""
	inst.releaseHandle(handle)
}

// releaseHandle is closeHandle from the render thread; "" is no handle.
func (inst *App) releaseHandle(handle string) {
	if handle == "" || inst.bus == nil {
		return
	}
	// A retired scope starts nothing, and needs nothing: the window is
	// leaving, and its grants go with its bus client.
	_ = inst.spawn(func(context.Context) { inst.closeHandle(handle) })
}

// headings is the preview's heading list, or nil before the first parse.
func (inst *App) headings() (hs []markdown.HeadingInfo) {
	if inst.doc == nil {
		return nil
	}
	return inst.doc.Headings()
}

// errFile is a broker-reported refusal as an error. A plain string carrier —
// the reason came off the wire and there is nothing to wrap.
type errFile string

func (e errFile) Error() string { return string(e) }

// ---------------------------------------------------------------------------
// Drain
// ---------------------------------------------------------------------------

// applyFileResult moves a finished gesture onto the render thread. Called from
// drainAsync, so every c.* touch below is on the render goroutine.
func (inst *App) applyFileResult(res fileResult) {
	switch {
	case res.cancelled:
		// Not an error: the user closed the picker. Say so plainly and log
		// nothing.
		inst.setStatus("cancelled")
		return
	case res.err != nil:
		if res.op == fileOpOpen {
			inst.fail(sourceFile, problems.Problem{Code: codeOpenFailed, Cause: res.err,
				Message: "The file was not opened; the document on screen is unchanged."})
		} else {
			inst.fail(sourceFile, problems.Problem{Code: codeSaveFailed, Cause: res.err,
				Message: "The document was not saved. Save again, or Save as to choose another file."})
			if res.dropHandle {
				inst.unbindFile()
			}
		}
		return
	}

	switch res.op {
	case fileOpOpen:
		if inst.editedSince(res.base) {
			inst.dropFollow(res.follow)
			inst.armDiscard(discardOpen, "kept what you typed; "+res.displayName+" was not opened — Open again to discard your edits")
			return
		}
		inst.replaceDocument(newDocument{text: res.text, name: res.displayName, follow: res.follow})
		// The open stands; only the following half may be missing, which
		// loses nothing on screen: a note, not an error.
		inst.board().Check(sourceFollow, res.followErr, problems.Problem{Code: codeFollowUnavailable, Severity: problems.SeverityInfo,
			Message: "The file is not followed: a change on disk does not reload the document."})
		inst.setStatus("opened")
		if res.displayName != "" {
			inst.setStatus("opened " + res.displayName)
		}
	case fileOpSave:
		if inst.writeHandle != res.handle {
			inst.releaseHandle(inst.writeHandle)
			inst.writeHandle = res.handle
		}
		// Only a dialog names the file; a silent save through the existing
		// handle carries no name and must not clear the one the dialog gave.
		if res.displayName != "" {
			inst.boundName = res.displayName
		}
		inst.saved = res.saved
		inst.setStatus("saved")
		if inst.boundName != "" {
			inst.setStatus("saved " + inst.boundName)
		}
		if res.followEnds {
			inst.stopFollow()
			inst.setStatus(inst.status + " — the file it was opened from is no longer followed")
			return
		}
		// A re-read that finished while the save ran holds the text the save
		// replaced; the save's own event brings a fresh one.
		if inst.follow != nil {
			inst.mu.Lock()
			inst.follow.reloadDone = false
			inst.mu.Unlock()
		}
	}
}

// fileBound reports whether the document has somewhere to save to without
// asking again.
func (inst *App) fileBound() (yes bool) {
	return inst.writeHandle != ""
}

// fileBadge resolves the bar's file badge. The strongest claim wins: the save
// target when the document is bound, else the source it was loaded from —
// a Powerbox-named file or a snapshot entry, each under the tooltip that
// states its contract. Names only, never paths, either way.
func (inst *App) fileBadge() (label, tip string, show bool) {
	switch {
	case inst.fileBound():
		label = inst.boundName
		if label == "" {
			// Bound before the broker named files (or the name was lost with
			// a restore); the fact still deserves its badge.
			label = "file bound"
		}
		return label, tipFileBound, true
	case inst.readName != "" && inst.readFromSnapshot:
		return inst.readName, tipFileSnapshot, true
	case inst.readName != "":
		return inst.readName, tipFileRead, true
	}
	return "", "", false
}

// confirmReplace is the shared two-click guard for every gesture that
// REPLACES the buffer — Open, and a snapshot load: on a modified document the
// first click refuses and says so (hint completes the sentence "unsaved
// changes — …"), a second click on the same gesture straight after means it.
// Two clicks rather than a dialog for the reason openFile's comment records.
func (inst *App) confirmReplace(gesture string, hint string) (ok bool) {
	if inst.dirty() && !inst.discardArmed(gesture) {
		inst.armDiscard(gesture, "unsaved changes — "+hint)
		return false
	}
	inst.confirmDiscard = false
	return true
}

// armDiscard refuses to replace the buffer, saying why, and lets the next
// click of gesture do it.
func (inst *App) armDiscard(gesture string, status string) {
	inst.confirmDiscard = true
	inst.confirmDiscardGesture = gesture
	inst.confirmDiscardSrc = inst.src
	inst.confirmDiscardAt = time.Now()
	inst.setStatus(status)
}

// discardArmed reports whether gesture's next click discards the buffer.
func (inst *App) discardArmed(gesture string) (yes bool) {
	return inst.confirmDiscard && inst.confirmDiscardGesture == gesture
}

// clearDiscardConfirm disarms the two-click confirmation once the reader has
// typed or discardConfirmFor has passed. Called once a frame from the render
// body: an armed confirmation that outlived either would turn a later,
// unrelated click into a silent discard, which is the failure the
// confirmation exists to prevent.
func (inst *App) clearDiscardConfirm() {
	if inst.src != inst.confirmDiscardSrc || time.Since(inst.confirmDiscardAt) > discardConfirmFor {
		inst.confirmDiscard = false
	}
}
