package notebook

// Following the file. A file Open file… read stays watched while the
// notebook on screen is one of it: the read handle the dialog granted is
// kept and asked to watch its own file (fsbroker's read-handle watch, the
// seam mdedit follows its document through). A change on disk is read
// again through the same handle, on the file door's round trip, and the
// notebook that was on screen is opened again from the new contents.
//
// A window that holds edits of the file is not reloaded: a note says the
// file changed, and Open file… takes the version on disk. The follow ends
// when a document of something else takes the window, when the broker ends
// the stream, and at Unmount. A file a host seeded (SeedFile) has no handle
// and is not followed.
//
// The event handler runs on the broker's goroutine and only files a flag;
// the frame debounces it, since a save is a burst of events, and starts the
// re-read. The host repaints reactively, so a low-rate tick keeps frames
// coming while a follow is on.

import (
	"context"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

const (
	opRead    = ".read"
	opClose   = ".close"
	opWatch   = ".watch"
	opUnwatch = ".unwatch"

	// doorReloading is the file door reading a followed file again.
	doorReloading = "reload"

	// followDebounce coalesces the events of one save into one re-read.
	followDebounce = 250 * time.Millisecond
	// followTickSecs is the repaint cadence while a follow is on.
	followTickSecs = 0.5
	// followTeardownTimeout bounds the unwatch and close of a follow.
	followTeardownTimeout = 2 * time.Second
)

// followState is the followed file's handle and what its events said. All
// of it is mu-guarded: the broker's goroutine writes, the frame reads.
type followState struct {
	mu sync.Mutex
	// handle is the kept read handle's subject prefix, "" for no follow.
	handle string
	unsub  func()
	// pending says the file changed at changedAt and was not read since;
	// closed says the broker ended the stream.
	pending   bool
	changedAt time.Time
	closed    bool
}

// follow makes handle the followed file, ending the follow before it. The
// watch starts off the frame; one that does not start closes the handle
// and leaves the window unfollowed.
func (inst *App) follow(handle string) {
	inst.stopFollow()
	if handle == "" {
		return
	}
	inst.fol.mu.Lock()
	inst.fol.handle = handle
	inst.fol.mu.Unlock()
	bus, ioCtx := inst.bus, inst.ioCtx
	if inst.scope == nil || !inst.scope.Go(func(context.Context) { inst.startWatch(ioCtx, bus, handle) }) {
		inst.stopFollow()
	}
}

// startWatch subscribes to the handle's events and asks the broker to
// watch the file; subscribing first lets no early event slip between the
// two.
func (inst *App) startWatch(ctx context.Context, bus app.BusI, handle string) {
	unsub, err := bus.Subscribe(handle+"."+fsbroker.HandleEventOp, func(msg *app.Msg) { inst.onFollowEvent(handle, msg) })
	if err == nil {
		var reply []byte
		reply, err = app.RequestWithin(ctx, bus, fsbroker.HandleOpTimeout, handle+opWatch, nil)
		if err == nil {
			var wr fsbroker.WatchReply
			if wr, err = fsbroker.UnmarshalWatchReply(reply); err == nil && !wr.Started {
				err = eb.Build().Str("reason", wr.Reason).Errorf("the broker did not start the watch")
			}
		}
	}
	inst.fol.mu.Lock()
	current := inst.fol.handle == handle
	if current && err == nil {
		inst.fol.unsub = unsub
	}
	if current && err != nil {
		inst.fol.handle = ""
	}
	inst.fol.mu.Unlock()
	if err != nil {
		inst.log.Debug().Err(err).Msg("notebook: the opened file is not followed")
	}
	if !current || err != nil {
		// The follow ended while the watch started, or it did not start.
		teardownFollow(ctx, bus, handle, unsub)
	}
}

// onFollowEvent files what an event says; it runs on the broker's
// goroutine, so it neither blocks nor draws.
func (inst *App) onFollowEvent(handle string, msg *app.Msg) {
	ev, err := fsbroker.UnmarshalWatchEvent(msg.Payload)
	if err != nil {
		return
	}
	inst.fol.mu.Lock()
	defer inst.fol.mu.Unlock()
	if inst.fol.handle != handle {
		return
	}
	switch ev.Kind {
	case fsbroker.WatchEventModify, fsbroker.WatchEventCreate, fsbroker.WatchEventRenameTo,
		fsbroker.WatchEventAttrib, fsbroker.WatchEventOverflow:
		// Overflow lost events; reading the one file again recovers them.
		inst.fol.pending, inst.fol.changedAt = true, time.Now()
	case fsbroker.WatchEventClosed:
		inst.fol.closed = true
	}
}

// drainFollow is the frame's part of the follow: it ends a follow whose
// file is no longer on screen and reads a changed file again once its
// events have settled. following says a follow is on.
func (inst *App) drainFollow() (following bool) {
	inst.fol.mu.Lock()
	handle, pending, changedAt, closed := inst.fol.handle, inst.fol.pending, inst.fol.changedAt, inst.fol.closed
	inst.fol.mu.Unlock()
	switch {
	case handle == "":
		return false
	case closed || inst.doc == nil || inst.doc.handle != handle:
		inst.stopFollow()
		return false
	case !pending || time.Since(changedAt) < followDebounce || inst.doorBusy() != "" || inst.collect.job.Running():
		return true
	}
	inst.fol.mu.Lock()
	inst.fol.pending = false
	inst.fol.mu.Unlock()
	name := inst.doc.name
	if f := inst.doc.file; f != nil {
		name = f.name
	}
	if inst.doc.edited || inst.keptOfFile(inst.doc.file) || inst.cells.openKey() != 0 || inst.views.source.dirty() {
		inst.setNote(name + " changed on disk; it was not read again, so your edits stay. Open file… takes the version on disk")
		return true
	}
	inst.reload(handle, name, inst.doc.inFile)
	return true
}

// reload reads the followed file again on the file door's round trip; it
// lands as a file opened, and the notebook at reopen is shown again.
func (inst *App) reload(handle string, name string, reopen string) {
	bus := inst.bus
	inst.startDoor(doorReloading, func(ctx context.Context, report bgjob.Reporter) (landed *fileOpened, note string, failed string, err error) {
		report(0, 0, "reading "+name+" again")
		body, err := readHandle(ctx, bus, handle)
		if err != nil {
			return nil, "", "The file changed on disk and could not be read again; the notebook on screen is the earlier one.", err
		}
		landed, err = readNotebookFile(ctx, name, body, report)
		if err != nil {
			return nil, "", "The file changed on disk and holds no notebook the window can open now; the notebook on screen is the earlier one.", err
		}
		landed.handle, landed.reopen = handle, reopen
		return landed, "", "", nil
	})
}

// stopFollow ends the follow. The local state drops at once; the bus half
// runs off the frame where the window's scope still takes work.
func (inst *App) stopFollow() {
	inst.fol.mu.Lock()
	handle, unsub := inst.fol.handle, inst.fol.unsub
	inst.fol.handle, inst.fol.unsub, inst.fol.pending, inst.fol.closed = "", nil, false, false
	inst.fol.mu.Unlock()
	if handle == "" {
		return
	}
	inst.releaseHandle(handle, unsub)
}

// releaseHandle unwatches and closes a handle off the frame, inline where
// the window's scope has retired.
func (inst *App) releaseHandle(handle string, unsub func()) {
	bus, ioCtx := inst.bus, inst.ioCtx
	if inst.scope == nil || !inst.scope.Go(func(context.Context) { teardownFollow(ioCtx, bus, handle, unsub) }) {
		teardownFollow(ioCtx, bus, handle, unsub)
	}
}

// teardownFollow unwatches, unsubscribes and closes a handle, bounded and
// best effort. The close is what stops the broker's watch.
func teardownFollow(ctx context.Context, bus app.BusI, handle string, unsub func()) {
	if handle == "" {
		return
	}
	if bus != nil {
		_, _ = app.RequestWithin(ctx, bus, followTeardownTimeout, handle+opUnwatch, nil)
	}
	if unsub != nil {
		unsub()
	}
	if bus != nil {
		_, _ = app.RequestWithin(ctx, bus, followTeardownTimeout, handle+opClose, nil)
	}
}

// readHandle reads the whole file a read handle grants.
func readHandle(ctx context.Context, bus app.BusI, handle string) (body []byte, err error) {
	body, err = app.RequestWithin(ctx, bus, fsbroker.HandleOpTimeout, handle+opRead, nil)
	if err != nil {
		return nil, eh.Errorf("read the file: %w", err)
	}
	// A read the broker refuses is answered with a dialog reply in place of
	// the file's bytes: a file past the broker's size cap, one that went away.
	if refusal, rErr := fsbroker.UnmarshalDialogReply(body); rErr == nil && !refusal.Granted {
		return nil, eb.Build().Str("reason", refusal.Reason).Errorf("the file broker refused to read the file")
	}
	return body, nil
}
