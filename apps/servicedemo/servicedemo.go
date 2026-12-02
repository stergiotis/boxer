// Package servicedemo is a headless app — a service (ADR-0352
// §SD1) — that does one visible thing: it counts ticks in the background
// and keeps the count under a persist key, so a reader can see the
// service host's lifecycle on something: keelson('services') shows it
// selected and running, its lifecycle rows carry its instance key, and
// `runtime.persist` holds a count that grows while it runs and survives
// the process when ClickHouse is up.
//
// It also shows how a service tells a conversation something unasked
// (ADR-0411, proposed): every MilestoneEvery ticks it sends the milestone
// notification its manifest declares, from its own goroutine. Only a task
// whose grant names notify:<this app> hears it; without one the host
// answers that nobody listens, and the service carries on.
//
// It is the reference shape for a service: Mount starts the work on the
// instance's lifetime scope and returns, Cancel() ends the work, and
// Unmount has nothing left to release. It can be paused (ADR-0414
// §SD8): while paused the ticker skips its ticks, and the count
// stays where it was.
package servicedemo

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

const (
	// TickKey is the persist key the count lives under.
	TickKey = "ticks"
	// DefaultInterval is the tick period.
	DefaultInterval = time.Second
	// MilestoneNotification names the notification; MilestoneEvery is how
	// many ticks apart it is sent.
	MilestoneNotification = "milestone"
	MilestoneEvery        = 100
)

// Milestone is the notification's payload: the count it passed.
type Milestone struct {
	Ticks uint64
}

// App is one instance of the service.
type App struct {
	interval time.Duration
	// every is MilestoneEvery, or a test's.
	every uint64
	log   zerolog.Logger
	// ticks is the count since Mount; read by tests through Ticks.
	ticks   chan uint64
	stopped chan struct{}
	// paused is what the host last asked through SetPaused.
	paused atomic.Bool
	// problems is the instance's problem board (ADR-0413). The service has
	// no window: its records are read in keelson('app_problems'). A tick
	// the store refused is the "store" condition, which the next stored
	// tick clears.
	problems *problems.Board
}

var _ app.AppI = (*App)(nil)
var _ app.PausableAppI = (*App)(nil)

// SetPaused stops the count while paused is true. The host calls it from a
// goroutine of its own, so it only sets a flag the ticker reads.
func (inst *App) SetPaused(paused bool) { inst.paused.Store(paused) }

// New is an instance ticking every interval; zero is DefaultInterval.
func New(interval time.Duration) (inst *App) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	inst = &App{interval: interval, every: MilestoneEvery, ticks: make(chan uint64, 1), stopped: make(chan struct{})}
	inst.ticks <- 0
	return
}

func (inst *App) Manifest() (m app.Manifest) { return manifest }

// Mount reads the stored count back, so a restart continues where the last
// run stopped, and starts the ticker on the lifetime scope. It returns at
// once: the service's work is the goroutine, not Mount.
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.log = ctx.Log()
	inst.problems = problems.Attach(ctx)
	start := uint64(0)
	if raw, found, gErr := ctx.Storage().Get(app.ContextOf(ctx), TickKey); gErr == nil && found {
		if n, pErr := strconv.ParseUint(string(raw), 10, 64); pErr == nil {
			start = n
		}
	}
	inst.set(start)
	var notifier *agent.Notifier
	if b := ctx.Bus(); b != nil {
		notifier = agent.NewNotifier(b)
	}
	run := func(c context.Context) {
		defer close(inst.stopped)
		t := time.NewTicker(inst.interval)
		defer t.Stop()
		n := start
		for {
			select {
			case <-c.Done():
				return
			case <-ctx.Cancel():
				return
			case <-t.C:
				if inst.paused.Load() {
					continue
				}
				n++
				inst.set(n)
				sErr := ctx.Storage().Set(c, TickKey, []byte(strconv.FormatUint(n, 10)))
				inst.problems.Check("store", sErr, problems.Problem{Code: "tick_not_stored", Severity: problems.SeverityWarning,
					Message: "The count is not being stored, so the next run starts from the last stored count; the persist store refused the write."})
				if notifier != nil && inst.every > 0 && n%inst.every == 0 {
					// From the service's own goroutine: nothing here waits
					// on a frame.
					res, nErr := notifier.Notify(c, agent.Notification{Name: MilestoneNotification, Payload: Milestone{Ticks: n}})
					if nErr == nil && res.Delivered == 0 {
						inst.log.Debug().Str("reason", res.Reason).Msg("servicedemo: nobody heard the milestone")
					}
				}
			}
		}
	}
	scope := ctx.Lifetime()
	if scope != nil {
		// A refused start means the scope already retired: the window is
		// leaving, and the ticker has nothing left to count.
		if !scope.Go(run) {
			close(inst.stopped)
		}
		return
	}
	// A host without a lifetime scope (a bare test context): plain goroutine.
	go run(context.Background())
	return
}

// Frame is never called on a headless app.
func (inst *App) Frame(ctx app.FrameContextI) (err error) { return }

// Unmount has nothing to release: the ticker ended with Cancel(), and the
// host drains the scope it ran on.
func (inst *App) Unmount(ctx app.MountContextI) (err error) { return }

func (inst *App) set(n uint64) {
	select {
	case <-inst.ticks:
	default:
	}
	inst.ticks <- n
}

// Ticks is the count so far.
func (inst *App) Ticks() (n uint64) {
	n = <-inst.ticks
	inst.ticks <- n
	return
}

// Problems is the instance's board; nil before Mount.
func (inst *App) Problems() (b *problems.Board) { return inst.problems }

// Stopped is closed once the ticker goroutine has ended.
func (inst *App) Stopped() (done <-chan struct{}) { return inst.stopped }
