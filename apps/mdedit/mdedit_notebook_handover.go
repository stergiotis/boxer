package mdedit

// The hand-over of a notebook to the window that works on one (ADR-0371
// §SD10). mdedit is where a notebook's prose and presentation cells are
// written; the notebook window is where its records are worked on and where
// it is collected. The button opens that window on the buffer as it stands,
// with the snapshot the document was read from, so the stored results the
// text names are found beside it there. The notebook window hands a text
// here the same way, by mdedit's launch config.

import (
	"context"
	"path"

	nblaunch "github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

const tipOpenNotebook = "Open the notebook window on this text: work on its records in play and collect it. The text is handed over as it stands, with the snapshot it was read from; what was changed here is not stored until the notebook is collected."

// notebookHandover is the hand-over's state: what name/book the document was
// handed over with, and what the last request came to, written off the render
// goroutine under App.mu.
type notebookHandover struct {
	// name is the name the document was handed over under, "" for one that
	// was not: what it is handed on as when no file names it.
	name string
	// book and bookPath name the committed appbook a handed notebook belongs
	// to so handing it back keeps its blobs intact.
	book     string
	bookPath string
	// note is the outcome of a request that succeeded and err how one
	// failed, taken into the status line and the board by the next frame;
	// busy says one is in flight.
	note string
	err  error
	busy bool
}

// bufferIsNotebook says whether the buffer holds a record, sharing the cached
// parse with the reading mode.
func (inst *App) bufferIsNotebook() bool {
	return inst.parsedNotebook() != nil
}

// drainNotebookHandover lands the outcome of the last request in the status
// line and reports whether a request is still in flight so the caller keeps
// frames coming.
func (inst *App) drainNotebookHandover() (busy bool) {
	inst.mu.Lock()
	note, nErr := inst.nbHand.note, inst.nbHand.err
	busy = inst.nbHand.busy
	inst.nbHand.note, inst.nbHand.err = "", nil
	inst.mu.Unlock()
	if note != "" {
		inst.setStatus(note)
	}
	if nErr != nil {
		inst.fail(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: nErr,
			Message: "The notebook window was not opened: the window host did not answer the request."})
	}
	return busy
}

func (inst *App) notebookBusy() bool {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.nbHand.busy
}

// notebookLaunchConfig builds the launch config sent to apps/notebook, keeping
// either the lading snapshot reference or the committed appbook reference.
func (inst *App) notebookLaunchConfig() (l nblaunch.NotebookLaunch) {
	name := inst.boundName
	if name == "" {
		name = inst.readName
	}
	if name == "" {
		name = inst.nbHand.name
	}
	l = nblaunch.NotebookLaunch{Text: inst.src, Name: name}
	switch {
	case inst.snapRef != nil && inst.snapRef.path != "":
		r := inst.snapRef
		l.Mount, l.SnapNanos, l.Path = r.mount.Value(), r.snap.UnixNano(), r.path
		if l.Name == "" {
			l.Name = path.Base(r.path)
		}
	case inst.nbHand.book != "" && inst.nbHand.bookPath != "":
		l.Book, l.Path = inst.nbHand.book, inst.nbHand.bookPath
		if l.Name == "" {
			l.Name = path.Base(inst.nbHand.bookPath)
		}
	}
	return l
}

// openInNotebook asks the window host for a notebook window on the buffer.
// The request runs off the render goroutine; the status line says what it
// came to once the host answered.
func (inst *App) openInNotebook() {
	if inst.bus == nil {
		inst.noBus("Opening the notebook window")
		return
	}
	l := inst.notebookLaunchConfig()
	cfg, err := buscodec.Encode(l)
	if err != nil {
		inst.fail(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: err,
			Message: "The text could not be handed to a notebook window, so none was opened."})
		return
	}
	bus := inst.bus
	inst.mu.Lock()
	inst.nbHand.busy = true
	inst.mu.Unlock()
	inst.setStatus("opening the notebook window…")
	started := inst.spawn(func(context.Context) {
		_, oErr := windowopen.RequestOpen(inst.ioCtx, bus, nblaunch.AppId, nblaunch.Kind, cfg)
		inst.mu.Lock()
		inst.nbHand.busy = false
		if oErr != nil {
			inst.nbHand.err = oErr
		} else {
			inst.nbHand.note = "opened in the notebook window"
		}
		inst.mu.Unlock()
	})
	if !started {
		inst.mu.Lock()
		inst.nbHand.busy = false
		inst.mu.Unlock()
	}
}
