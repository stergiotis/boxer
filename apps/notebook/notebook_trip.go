package notebook

import (
	"context"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
)

// trip is a file's round trip off the frame, one at a time: a dialog the
// person answers, then a read or a write. What it came to waits until the
// frame takes it. The window's file door is one, and so is the door of an
// embedded pane's exports.
type trip[T any] struct {
	mu sync.Mutex
	// busy says what is under way, "" for nothing; did what ended last.
	busy string
	did  string
	// landed is what the trip brought back, note its outcome in words, and
	// failed with failure what went wrong.
	landed  T
	note    string
	failed  string
	failure error
	// phase, done and total are how far the trip under way has come, as
	// its job row reads them; phase is "" while it waits on a dialog, when
	// no row is drawn. cancel ends it, and cancelled says the person asked
	// to.
	phase       string
	done, total uint64
	cancel      context.CancelFunc
	cancelled   bool
}

// tripRun is what a trip does off the frame. It reports how far it came
// through report, and returns what it brought back, an outcome in words,
// and, where it failed, a sentence with its cause.
type tripRun[T any] func(ctx context.Context, report bgjob.Reporter) (landed T, note string, failed string, err error)

// what says what the trip under way is, "" for none.
func (inst *trip[T]) what() (what string) {
	inst.mu.Lock()
	what = inst.busy
	inst.mu.Unlock()
	return
}

// report is the trip's Reporter.
func (inst *trip[T]) report(done uint64, total uint64, phase string) {
	inst.mu.Lock()
	inst.done, inst.total, inst.phase = done, total, phase
	inst.mu.Unlock()
}

// Snapshot is the trip as the standard job row reads it: running while it
// has a phase, idle while a dialog is open.
func (inst *trip[T]) Snapshot() (snap bgjob.Snapshot) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.busy == "" || inst.phase == "" || inst.cancelled {
		return bgjob.Snapshot{State: bgjob.StateIdle}
	}
	snap = bgjob.Snapshot{State: bgjob.StateRunning, Fraction: -1, Note: inst.phase}
	if inst.total > 0 {
		snap.Fraction = float32(inst.done) / float32(inst.total)
	}
	return
}

// Cancel ends the trip under way; what it opened is dropped.
func (inst *trip[T]) Cancel() {
	inst.mu.Lock()
	cancel := inst.cancel
	if inst.busy != "" {
		inst.cancelled = true
	}
	inst.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// start runs one trip on scope; started is false while another is under
// way. A trip the person cancelled drops what it brought back and leaves
// cancelledNote(what) as its outcome.
func (inst *trip[T]) start(scope *lifetime.Scope, what string, cancelledNote func(what string) string, run tripRun[T]) (started bool) {
	inst.mu.Lock()
	if inst.busy != "" {
		inst.mu.Unlock()
		return false
	}
	inst.busy = what
	inst.phase, inst.done, inst.total, inst.cancelled = "", 0, 0, false
	inst.mu.Unlock()
	done := func(landed T, note string, failed string, err error) {
		inst.mu.Lock()
		if inst.cancelled {
			var none T
			landed, failed, err = none, "", nil
			note = cancelledNote(what)
		}
		inst.busy, inst.did, inst.landed, inst.note, inst.failed, inst.failure = "", what, landed, note, failed, err
		inst.phase, inst.done, inst.total, inst.cancel, inst.cancelled = "", 0, 0, nil, false
		inst.mu.Unlock()
	}
	var none T
	if !scope.Go(func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		inst.mu.Lock()
		inst.cancel = cancel
		cancelled := inst.cancelled
		inst.mu.Unlock()
		if cancelled {
			done(none, "", "", nil)
			return
		}
		done(run(ctx, inst.report))
	}) {
		done(none, "", "", nil)
	}
	return true
}

// give lands something as if a trip of kind did had brought it back.
func (inst *trip[T]) give(did string, landed T) {
	inst.mu.Lock()
	inst.did, inst.landed = did, landed
	inst.mu.Unlock()
}

// take hands over what the last trip came to, once.
func (inst *trip[T]) take() (did string, landed T, note string, failed string, failure error) {
	var none T
	inst.mu.Lock()
	did, landed, note, failed, failure = inst.did, inst.landed, inst.note, inst.failed, inst.failure
	inst.landed, inst.note, inst.failed, inst.failure = none, "", "", nil
	inst.mu.Unlock()
	return
}

// saved is what a save's build hands back: the file's bytes, and the
// outcome in words once the file has the name the person gave it.
type saved struct {
	data []byte
	note func(name string) string
}

// saveRun is the trip that writes one file the person chooses: build makes
// its bytes, off the frame, and the host's save dialog, offered suggested,
// names it. No row is drawn while the dialog is open. notWritten is the
// sentence of a save that failed.
func saveRun[T any](_ context.Context, bus app.BusI, suggested string, notWritten string, build func(ctx context.Context, report bgjob.Reporter) (saved, error)) tripRun[T] {
	return func(ctx context.Context, report bgjob.Reporter) (landed T, note string, failed string, err error) {
		s, err := build(ctx, report)
		if err != nil {
			return landed, "", notWritten, err
		}
		if ctx.Err() != nil {
			return landed, "", "", nil
		}
		report(0, 0, "")
		name, cancelled, err := pickAndWrite(ctx, bus, suggested, s.data)
		switch {
		case cancelled || ctx.Err() != nil:
			return landed, "", "", nil
		case err != nil:
			return landed, "", notWritten, err
		}
		return landed, s.note(name), "", nil
	}
}
