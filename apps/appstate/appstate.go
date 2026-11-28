// Package appstate is the app-state manager window (ADR-0185 §SD6): what
// each app keeps across restarts — persisted values, saved workingsets,
// column-width overrides — read from keelson('app_state'), with a delete
// per entry and a forget per app through the runtime.appstate seam. Nothing
// here waits on a store or the bus from the frame goroutine: a poller reads
// the table on a tick and after every verb, and each verb runs as one piece
// of work on the instance's lifetime scope (W5) and lands its outcome for
// the next frame.
package appstate

import (
	"context"
	"sort"
	"strconv"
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

// appSummary is one app's line in the left list.
type appSummary struct {
	appId   string
	entries int
	bytes   int64
}

// summarize groups entries by app, in app order.
func summarize(cols *entryCols) (apps []appSummary) {
	idx := make(map[string]int, 8)
	for j, appId := range cols.AppId {
		i, ok := idx[appId]
		if !ok {
			i = len(apps)
			idx[appId] = i
			apps = append(apps, appSummary{appId: appId})
		}
		apps[i].entries++
		apps[i].bytes += cols.PayloadBytes[j]
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].appId < apps[j].appId })
	return
}

// entriesOf is the indices of one app's entries.
func entriesOf(cols *entryCols, appId string) (idx []int) {
	for i, a := range cols.AppId {
		if a == appId {
			idx = append(idx, i)
		}
	}
	return
}

// shortApp is the last segment of an app id — its import path's leaf, or
// an applet's slug. The full id is on hover.
func shortApp(appId string) (s string) {
	s = appId
	if i := strings.LastIndexByte(s, '/'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return
}

// armedForget is a forget waiting for its confirmation (ADR-0185 M3): the
// app, and how many entries it had when armed, so the confirmation names
// what the user agreed to.
type armedForget struct {
	appId   string
	entries int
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
	armed    *armedForget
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
			Message: "This window has no bus to read keelson('app_state') through, so there is nothing to list."})
		inst.mu.Lock()
		inst.snap.reads = false
		inst.mu.Unlock()
		inst.landed.Store(true)
		return
	}
	rows, err := inst.reader.entries(ctx)
	inst.problems.Check(sourceRead, err, problems.Problem{Code: "read_failed",
		Message: "The window could not read keelson('app_state'); it keeps the rows it had and tries again on the next tick."})
	inst.mu.Lock()
	inst.snap.reads = true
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

// deleteEntry clears one row, named as the table names it.
func (inst *App) deleteEntry(r entryRow) {
	inst.verb("delete", func() (note string, err error) {
		res, err := inst.client.Delete(inst.ioCtx, app.AppIdT(r.AppId), r.Kind, r.Key, r.EntityId)
		if err != nil {
			return "", err
		}
		if !res.Ok {
			return describe(res, ""), nil
		}
		return "cleared " + r.Kind + " " + r.Key + " of " + shortApp(r.AppId), nil
	})
}

// armForget arms the confirmation; nothing is cleared yet.
func (inst *App) armForget(s appSummary) {
	inst.armed = &armedForget{appId: s.appId, entries: s.entries}
}

// cancelForget drops the armed confirmation.
func (inst *App) cancelForget() {
	inst.armed = nil
}

// confirmForget sends the forget the user confirmed, and disarms.
func (inst *App) confirmForget() {
	armed := inst.armed
	inst.armed = nil
	if armed == nil {
		return
	}
	inst.verb("forget", func() (note string, err error) {
		res, err := inst.client.Forget(inst.ioCtx, app.AppIdT(armed.appId))
		if err != nil {
			return "", err
		}
		return describe(res, "forgot "+shortApp(armed.appId)), nil
	})
}

// describe is a result's one-line note. A refusal or a partial clear
// starts with refusedPrefix and lands on the board as an event: the reason
// is what the user must read.
func describe(res as.Result, done string) (note string) {
	if !res.Ok {
		return refusedPrefix + res.Reason
	}
	parts := make([]string, 0, len(res.Outcomes))
	for _, o := range res.Outcomes {
		parts = append(parts, o.Kind+" ×"+strconv.FormatUint(o.Cleared, 10))
	}
	if len(parts) == 0 {
		return done + " (nothing was stored)"
	}
	return done + ": " + strings.Join(parts, ", ")
}

// verb runs one request on the lifetime scope and lands its outcome, then
// asks the poller to re-read so the list shows what the store now holds. A
// scope that retired starts nothing.
func (inst *App) verb(name string, fn func() (note string, err error)) {
	if inst.client == nil || inst.scope == nil || inst.scope.IsRetired() {
		return
	}
	inst.mu.Lock()
	inst.snap.inflight++
	inst.mu.Unlock()
	if !inst.scope.Go(func(context.Context) {
		note, err := fn()
		switch {
		case err != nil:
			inst.problems.Report(name, problems.Problem{Code: name + "_failed",
				Message: "The " + name + " did not reach the state service; nothing was cleared. Try again.", Cause: err})
		case strings.HasPrefix(note, refusedPrefix):
			reason := strings.TrimSuffix(strings.TrimPrefix(note, refusedPrefix), ".")
			inst.problems.Report(name, problems.Problem{Code: "not_cleared",
				Message: "The " + name + " was refused: " + reason + ".",
				Values:  []problems.Value{{Key: "reason", Value: reason}}})
		}
		inst.mu.Lock()
		inst.snap.inflight--
		if err == nil && !strings.HasPrefix(note, refusedPrefix) {
			inst.snap.lastNote, inst.snap.lastNoteAt = note, time.Now()
		}
		inst.mu.Unlock()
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

// refusedPrefix starts describe's note of a refusal or a partial clear.
const refusedPrefix = "not cleared: "
