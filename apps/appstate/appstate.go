// Package appstate is the app-state manager window (ADR-0185 §SD6): what
// each app keeps across restarts — persisted values, saved workingsets,
// column-width overrides — read from keelson('app_state'), with a clear of
// one entry and a forget of an app through the runtime.appstate seam. Nothing
// here waits on a store or the bus from the frame goroutine: a poller reads
// the table on a tick and after every verb, and each verb runs as one piece
// of work on the instance's lifetime scope (W5) and lands its outcome for
// the next frame.
package appstate

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	as "github.com/stergiotis/boxer/public/keelson/runtime/appstate"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

const (
	// refreshEvery is the poller's tick; a verb refreshes sooner. State
	// another window writes arrives at this cadence.
	refreshEvery = 3 * time.Second
	// requestTimeout bounds one verb on the bus.
	requestTimeout = 5 * time.Second
	// ownDrain bounds the wait for the window's goroutines where the app
	// owns its scope (a host without a lifetime: tests); a draining host
	// has its own deadline (ADR-0322).
	ownDrain = 2 * time.Second
)

// armedClear is a clearing waiting for its confirmation (ADR-0185 M3): one
// entry, or every entry of an app. It holds how many entries the app had when
// it was armed, so the question names what the person agreed to.
type armedClear struct {
	appId string
	// entry is the one entry to clear, nil for all of them.
	entry   *entryRow
	entries int
	kinds   [numKinds]int
}

// snapshot is what one frame renders from.
type snapshot struct {
	rows entryCols
	// problemText is the worst record of the problem board as one line,
	// for the agent-facing fields that carry the window's error.
	problemText string
	// lastNote is the outcome of the last verb that landed and lastNoteAt
	// when it was set.
	lastNote   string
	lastNoteAt time.Time
	refreshed  time.Time
	// readFrom is when the read that landed last began; it sees every
	// verb that had landed by then.
	readFrom time.Time
	inflight int
	// reads says the window has a reader; false only where the host minted
	// no bus for it.
	reads bool
	// asked says a read was tried, so that reads false is an answer.
	asked bool
}

// App is the per-window instance.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx   context.Context
	ids     *c.WidgetIdStack
	logger  zerolog.Logger
	density styletokens.DensityE

	client *as.Client
	reader entriesReaderI

	// scope counts the poller and the verbs into the instance's lifetime
	// (W5): the host's, so its drain waits for them, or the app's own root
	// where the host has none, retired at Unmount. stop is the mount
	// context's cancel, which the host closes first.
	scope    *lifetime.Scope
	ownScope bool
	stop     <-chan struct{}
	dirty    chan struct{}
	// paused stops the poller's reads while the window is paused (ADR-0354).
	paused atomic.Bool
	// landed is set when the poller swapped a snapshot in, so the next
	// frame requests one repaint (W7).
	landed atomic.Bool

	// The frame's own state.
	selected string
	// opened says the window has chosen the app it opens on.
	opened bool
	// picked is the store id of the selected app's selected entry, "" for none.
	picked string
	armed  *armedClear
	list   listing
	// clock stands in for the time of day; nil outside the tour.
	clock       func() time.Time
	appsGrid    grid
	entriesGrid grid
	widths      *colwidth.Resolver
	widthsInit  bool
	// frameCtx is the current frame's context, through which the app list
	// and Refresh route as the person's gestures (appstate_ops.go,
	// ADR-0345).
	frameCtx app.FrameContextI
	// latchedRead is the read resource as this frame sees it (latchRead).
	latchedRead readValue

	// problems is the instance's problem board (ADR-0413): the read is a
	// condition of source "read", a failed or refused verb an event of the
	// verb's name. Safe from the poller and the verbs.
	problems     *problems.Board
	problemsChip problemview.State

	mu   sync.Mutex
	snap snapshot
}

var _ app.AppI = (*App)(nil)
var _ app.PausableAppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{ids: c.NewWidgetIdStack(), density: styletokens.ActiveDensity(), dirty: make(chan struct{}, 1)}
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

// Mount takes the host's bus client, reads the table through it, and starts
// the poller.
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ioCtx = app.ContextOf(ctx)
	inst.ids = ctx.Ids()
	inst.logger = ctx.Log()
	inst.problems = problems.Attach(ctx)
	inst.client = as.NewClient(ctx.Bus())
	inst.client.Timeout = requestTimeout
	if inst.reader == nil {
		// A test sets its own reader before Mount; the window reads the
		// table over the bus, or nothing when the host minted none.
		if r := newTableReader(ctx.Bus()); r != nil {
			inst.reader = r
		}
	}
	inst.stop = ctx.Cancel()
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		// No host drain: the app owns a root scope and retires it at
		// Unmount.
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	inst.scope.Go(inst.poll)
	inst.markDirty()
	return
}

// Unmount has the poller and the verbs on the lifetime scope: the host
// retired it before this and drains it after (ADR-0322); where the app
// owns the scope it drains it here, bounded.
func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	inst.list.release()
	if inst.ownScope {
		dctx, cancel := context.WithTimeout(context.Background(), ownDrain)
		defer cancel()
		if dErr := inst.scope.Drain(dctx); dErr != nil {
			inst.logger.Debug().Err(dErr).Msg("appstate: own scope not drained")
		}
	}
	return
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.density = styletokens.ActiveDensity()
	inst.frameCtx = ctx
	inst.initWidths(ctx)
	if inst.landed.Swap(false) {
		// A snapshot landed since the last frame: one repaint, so the
		// window shows it before the next input (W7).
		c.RequestRepaint()
	}
	inst.latchRead()
	inst.render()
	return
}

// --- the bus side, off the frame goroutine --------------------------------

// SetPaused stops the poller's reads while the person has paused the window,
// and reads at once on the resume (ADR-0354 §SD2).
func (inst *App) SetPaused(paused bool) {
	inst.paused.Store(paused)
	if !paused {
		inst.markDirty()
	}
}

func (inst *App) markDirty() {
	select {
	case inst.dirty <- struct{}{}:
	default:
	}
}

// poll is the poller, on the lifetime scope: it ends when the scope's
// context ends or the host closes the mount context's cancel (W5).
func (inst *App) poll(ctx context.Context) {
	ticker := time.NewTicker(refreshEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-inst.stop:
			return
		case <-ticker.C:
		case <-inst.dirty:
		}
		if inst.paused.Load() {
			continue
		}
		inst.refresh(ctx)
	}
}

// refresh reads the table and lands it as one snapshot. A failed read keeps
// the rows the window had; the board's "read" condition says why, and the
// next good read clears it.
func (inst *App) refresh(ctx context.Context) {
	began := time.Now()
	if inst.reader == nil {
		inst.problems.Set(sourceRead, problems.Problem{Code: "no_bus",
			Message: "This window has no bus to read the stored state through, so there is nothing to list."})
		inst.mu.Lock()
		inst.snap.reads, inst.snap.asked = false, true
		inst.mu.Unlock()
		inst.landed.Store(true)
		return
	}
	rows, err := inst.reader.entries(ctx)
	inst.problems.Check(sourceRead, err, problems.Problem{Code: "read_failed",
		Message: "What the apps keep could not be read. The window shows what it read before and tries again every few seconds."})
	inst.mu.Lock()
	inst.snap.reads, inst.snap.asked = true, true
	if err == nil {
		inst.snap.rows = rows
		inst.snap.refreshed = time.Now()
		inst.snap.readFrom = began
	}
	inst.mu.Unlock()
	inst.landed.Store(true)
}

// sourceRead is the board source of the poller's read.
const sourceRead = "read"

// The verbs, and the board sources of their failures.
const (
	verbClear  = "clear"
	verbForget = "forget"
)

// clearEntry clears one entry, named as the table names it.
func (inst *App) clearEntry(r entryRow) {
	inst.verb(verbClear, func() (res as.Result, note string, err error) {
		res, err = inst.client.Delete(inst.ioCtx, app.AppIdT(r.AppId), r.Kind, r.Key, r.EntityId)
		return res, "Cleared the " + kindWords[kindOf(r.Kind)].one + " " + entryName(r) + " of " + appName(r.AppId), err
	})
}

// armClear asks about one entry; nothing is cleared yet.
func (inst *App) armClear(r entryRow) {
	inst.picked = r.EntityId
	inst.armed = &armedClear{appId: r.AppId, entry: &r, entries: 1}
}

// armForget asks about everything an app keeps; nothing is cleared yet.
func (inst *App) armForget(s appSummary) {
	inst.armed = &armedClear{appId: s.appId, entries: s.entries, kinds: s.kinds}
}

// cancelArmed drops the question.
func (inst *App) cancelArmed() {
	inst.armed = nil
}

// confirm sends what the person confirmed, and disarms.
func (inst *App) confirm() {
	armed := inst.armed
	inst.armed = nil
	switch {
	case armed == nil:
	case armed.entry != nil:
		inst.clearEntry(*armed.entry)
	default:
		inst.verb(verbForget, func() (res as.Result, note string, err error) {
			res, err = inst.client.Forget(inst.ioCtx, app.AppIdT(armed.appId))
			return res, forgotText(res, appName(armed.appId)), err
		})
	}
}

// forgotText says what a forget cleared, kind by kind.
func forgotText(res as.Result, name string) string {
	var kinds [numKinds]int
	for _, o := range res.Outcomes {
		kinds[kindOf(o.Kind)] += int(o.Cleared)
	}
	if kinds == [numKinds]int{} {
		return "Forgot " + name + "; nothing was stored"
	}
	return "Forgot " + name + ": " + kindsText(kinds)
}

// verbProblem is a request that did not do what it was asked, as a record of
// the problem board: it did not arrive, or the service refused it or cleared
// a part. ok is true when there is none.
func verbProblem(name string, res as.Result, err error) (p problems.Problem, ok bool) {
	switch {
	case err != nil:
		return problems.Problem{Code: name + "_failed",
			Message: "The state service did not answer, so it is not known whether anything was cleared. The list shows what is stored.", Cause: err}, false
	case !res.Ok:
		reason := strings.TrimSuffix(res.Reason, ".")
		what := "The entry was not cleared: "
		if name == verbForget {
			what = "Not everything was cleared: "
		}
		return problems.Problem{Code: "not_cleared", Message: what + reason + ".",
			Values: []problems.Value{{Key: "reason", Value: reason}}}, false
	}
	return p, true
}

// verb runs one request on the lifetime scope and lands its outcome, then
// asks the poller to re-read so the list shows what the store now holds. A
// scope that retired starts nothing.
func (inst *App) verb(name string, fn func() (res as.Result, note string, err error)) {
	if inst.client == nil || inst.scope == nil || inst.scope.IsRetired() {
		return
	}
	inst.mu.Lock()
	inst.snap.inflight++
	inst.mu.Unlock()
	if !inst.scope.Go(func(context.Context) {
		res, note, err := fn()
		p, ok := verbProblem(name, res, err)
		if !ok {
			inst.problems.Report(name, p)
		}
		inst.mu.Lock()
		inst.snap.inflight--
		if ok {
			inst.snap.lastNote, inst.snap.lastNoteAt = note, time.Now()
		}
		inst.mu.Unlock()
		inst.landed.Store(true)
		inst.markDirty()
	}) {
		inst.mu.Lock()
		inst.snap.inflight--
		inst.mu.Unlock()
	}
}

func (inst *App) snapshot() (s snapshot) {
	inst.mu.Lock()
	s = inst.snap
	inst.mu.Unlock()
	s.problemText = inst.problems.Snapshot().WorstLine(problems.SeverityInfo)
	return
}
