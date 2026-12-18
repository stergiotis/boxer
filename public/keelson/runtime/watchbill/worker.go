package watchbill

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/entrypoint"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Config parameterises a [Worker].
type Config struct {
	// Store is the job table; required.
	Store StoreI
	// Handlers is the registry the worker drains; nil is [DefaultRegistry].
	Handlers *Registry
	// RunId is this process's run id, the worker's mark on every row it
	// changes; required.
	RunId string
	// Bus is where the doorbell is heard, the announcements made, and the
	// tasks reported; nil runs without any of the three.
	Bus app.BusI
	// Liveness answers the sweep (ADR-0223 §SD4); nil sweeps nothing.
	Liveness LivenessI
	// Presence is where the worker declares what it drains, at Start and
	// at Stop (ADR-0237); nil declares nothing.
	Presence PresenceI
	// MaxWorkers is the concurrency per kind; zero is DefaultMaxWorkers.
	MaxWorkers int
	// Queues is the set this worker drains (ADR-0234 §SD3); nil is every
	// queue, which is what a worker drained before queues meant anything.
	// The reserved lane (watchbillstore.QueueLane) is never among them.
	Queues []string
	// IsolateAgentJobs routes an attested agent-caused enqueue this
	// worker's service receives into the reserved lane (ADR-0344 §SD3)
	// instead of the queue the request named.
	IsolateAgentJobs bool
	// Poll, AbandonAfter and Keep default to the environment's.
	Poll         time.Duration
	AbandonAfter time.Duration
	Keep         time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Log is the worker's logger; zero writes nowhere.
	Log zerolog.Logger
}

// DefaultMaxWorkers is the per-kind concurrency when Config leaves it zero.
const DefaultMaxWorkers = 2

// Worker drains the queue (ADR-0223 §SD5): it polls, claims, runs each
// job as a keelson task where a bus exists, writes every transition and
// its event, announces it, honours cancels within a poll, sweeps
// abandoned claims and expires finished rows.
type Worker struct {
	cfg      Config
	handlers *Registry
	// delegation attests an agent-caused enqueue (SetDelegation); nil
	// refuses one.
	delegation atomic.Pointer[delegationRef]
	now        func() time.Time
	log        zerolog.Logger

	wake   chan struct{}
	unsub  func()
	cancel context.CancelFunc
	// started is Start's ctx: what Stop declares the stop under, without
	// its cancellation.
	started  context.Context
	done     chan struct{}
	stopOnce sync.Once

	// stopping is set by Stop before it cancels, and when the loop
	// leaves; a run that ends after it records no outcome, since the row
	// belongs to the sweep from then on.
	stopping atomic.Bool

	mu       sync.Mutex
	running  map[string]*run
	lastTick time.Time
	// lastExpire is when the finished rows were last expired (expire).
	lastExpire time.Time
	ticks      uint64
	unsubReq   func()
	// notices is told a job's terminal state (SetNotices); nil tells
	// no one.
	notices atomic.Pointer[noticesRef]
}

// run is one claimed job in flight.
type run struct {
	job    watchbillstore.Job
	cancel context.CancelCauseFunc
}

var (
	errCancelRequested = errors.New("cancel requested")
	errTimedOut        = errors.New("timed out")
)

// New builds a worker; Start runs it.
func New(cfg Config) (inst *Worker, err error) {
	if cfg.Store == nil {
		return nil, eh.Errorf("watchbill: worker without a store")
	}
	if cfg.RunId == "" {
		return nil, eh.Errorf("watchbill: worker without a run id")
	}
	if cfg.Handlers == nil {
		cfg.Handlers = DefaultRegistry
	}
	if cfg.MaxWorkers <= 0 {
		cfg.MaxWorkers = DefaultMaxWorkers
	}
	if cfg.Poll <= 0 {
		cfg.Poll = Poll.Get()
	}
	if cfg.AbandonAfter <= 0 {
		cfg.AbandonAfter = AbandonAfter.Get()
	}
	if cfg.Keep <= 0 {
		cfg.Keep = Keep.Get()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	inst = &Worker{
		cfg: cfg, handlers: cfg.Handlers, now: cfg.Now, log: cfg.Log,
		wake:    make(chan struct{}, 1),
		running: make(map[string]*run, cfg.MaxWorkers*4),
	}
	return
}

// Start subscribes the doorbell and runs the loop until ctx ends or Stop
// is called.
func (inst *Worker) Start(ctx context.Context) (err error) {
	if inst.cfg.Bus != nil {
		inst.unsub, err = inst.cfg.Bus.Subscribe(SubjectWake, func(*app.Msg) { inst.Wake() })
		if err != nil {
			return eh.Errorf("subscribe wake: %w", err)
		}
	}
	if err = inst.serve(); err != nil {
		if inst.unsub != nil {
			inst.unsub()
		}
		return
	}
	inst.started = ctx
	ctx, inst.cancel = context.WithCancel(ctx)
	inst.done = make(chan struct{})
	if inst.cfg.Presence != nil {
		// Declared before the first poll, so a reader that sees a claim
		// by this run can find what the run is.
		if perr := inst.cfg.Presence.Started(ctx, inst.Status()); perr != nil {
			inst.log.Warn().Err(perr).Msg("watchbill: presence not declared")
		}
	}
	if inst.cfg.IsolateAgentJobs {
		inst.log.Info().Msg("watchbill: agent-caused jobs are routed into the reserved lane, for the lane coordinator's children (ADR-0344 §SD3)")
	}
	go inst.loop(ctx)
	return
}

// RunJob claims the one job id names for this run and, when the claim is
// won, runs it to its transition and returns; it is the body of
// `watchbill run --job <id>` (ADR-0344 §SD4). It polls nothing else:
// cancels are honoured at the poll interval while the job runs, nothing is
// swept or expired, and the reserved lane is reachable here and nowhere
// else. A lost claim — the row is not queued, not due, or another run took
// it — returns ran false and no error. The worker must not be started.
// onClaim, when given, is told the claim's outcome before the job runs —
// the row as claimed and whether this run won it — so a caller can stamp
// its own run row with the job (ADR-0344 §SD5).
func (inst *Worker) RunJob(ctx context.Context, id string, onClaim ...func(job watchbillstore.Job, won bool)) (ran bool, err error) {
	if inst.cancel != nil {
		return false, eh.Errorf("watchbill: RunJob on a started worker")
	}
	now := inst.now().UTC()
	job, won, err := inst.cfg.Store.Claim(ctx, id, inst.cfg.RunId, now)
	if err != nil {
		return false, eb.Build().Str("id", id).Errorf("claim: %w", err)
	}
	for _, f := range onClaim {
		if f != nil {
			f(job, won)
		}
	}
	if !won {
		inst.log.Info().Str("id", id).Msg("watchbill: claim lost; nothing to run")
		return false, nil
	}
	if _, ok := inst.handlers.Lookup(job.Kind); !ok {
		// start would settle it failed; say so before the row changes.
		inst.log.Warn().Str("id", id).Str("kind", job.Kind).Msg("watchbill: no handler for the claimed kind in this binary")
	}
	if inst.cfg.Presence != nil {
		if perr := inst.cfg.Presence.Started(ctx, inst.Status()); perr != nil {
			inst.log.Warn().Err(perr).Msg("watchbill: presence not declared")
		}
		defer func() {
			// The run's ctx may have ended; the stop is declared all the same.
			if perr := inst.cfg.Presence.Stopped(context.WithoutCancel(ctx), inst.Status()); perr != nil {
				inst.log.Warn().Err(perr).Msg("watchbill: presence stop not declared")
			}
		}()
	}
	var wg sync.WaitGroup
	inst.start(ctx, job, now, &wg)
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	ticker := time.NewTicker(inst.cfg.Poll)
	defer ticker.Stop()
	for {
		select {
		case <-finished:
			return true, nil
		case <-ticker.C:
			if herr := inst.honourCancels(ctx); herr != nil && ctx.Err() == nil {
				inst.log.Warn().Err(herr).Msg("watchbill: cancel read")
			}
		case <-ctx.Done():
			// The caller is stopping: the run sees its context end and
			// leaves its row for the sweep, as a stopped worker's does.
			inst.stopping.Store(true)
			<-finished
			return true, nil
		}
	}
}

// Stop ends the loop, cancels every run in flight and waits for them to
// report; their rows are left running for the sweep, since a stopped
// worker is a dead run to every other. Idempotent.
func (inst *Worker) Stop() {
	if inst.cancel == nil {
		return
	}
	inst.stopOnce.Do(func() {
		if inst.unsub != nil {
			inst.unsub()
		}
		if inst.unsubReq != nil {
			inst.unsubReq()
		}
		// Before the cancel, so a run that sees its context end already
		// reads the worker as stopping.
		inst.stopping.Store(true)
		inst.cancel()
		<-inst.done
		if inst.cfg.Presence != nil {
			if perr := inst.cfg.Presence.Stopped(context.WithoutCancel(inst.started), inst.Status()); perr != nil {
				inst.log.Warn().Err(perr).Msg("watchbill: presence stop not declared")
			}
		}
	})
}

// Status is what a worker says about itself (ADR-0234 §SD5): the kinds
// and queues it drains, its concurrency, what it holds, and when it last
// polled. It backs keelson('watchbill_worker') for this process. What it
// does not say is what other processes serve — that is a presence fact
// deferred by the ADR.
type Status struct {
	RunId        string
	Kinds        []string
	Queues       []string
	MaxWorkers   int
	Running      []string
	LastTick     time.Time
	Ticks        uint64
	Poll         time.Duration
	AbandonAfter time.Duration
	Keep         time.Duration
	// Serving is true when the worker answers runtime.watchbill.job.* on a bus.
	Serving bool
	// Sweeping is true when the worker has a liveness source and so
	// rescues abandoned claims.
	Sweeping bool
}

// Status snapshots the worker.
func (inst *Worker) Status() (s Status) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	s = Status{
		RunId: inst.cfg.RunId, Kinds: inst.handlers.Kinds(), Queues: append([]string(nil), inst.cfg.Queues...),
		MaxWorkers: inst.cfg.MaxWorkers, LastTick: inst.lastTick, Ticks: inst.ticks,
		Poll: inst.cfg.Poll, AbandonAfter: inst.cfg.AbandonAfter, Keep: inst.cfg.Keep,
		Serving: inst.cfg.Bus != nil, Sweeping: inst.cfg.Liveness != nil,
	}
	s.Running = make([]string, 0, len(inst.running))
	for id := range inst.running {
		s.Running = append(s.Running, id)
	}
	sort.Strings(s.Running)
	return
}

// Wake asks for a poll now.
func (inst *Worker) Wake() {
	select {
	case inst.wake <- struct{}{}:
	default:
	}
}

func (inst *Worker) loop(ctx context.Context) {
	defer close(inst.done)
	ticker := time.NewTicker(inst.cfg.Poll)
	defer ticker.Stop()
	var wg sync.WaitGroup
	for {
		if err := inst.Tick(ctx, &wg); err != nil && ctx.Err() == nil {
			inst.log.Warn().Err(err).Msg("watchbill: poll")
		}
		select {
		case <-ctx.Done():
			inst.stopping.Store(true)
			wg.Wait()
			return
		case <-ticker.C:
		case <-inst.wake:
		}
	}
}

// Tick is one pass of the loop, exposed so a test drives it without a
// clock: honour cancels, sweep, expire when due, then fill the free slots. wg
// counts the runs started; nil is accepted when the caller does not wait.
func (inst *Worker) Tick(ctx context.Context, wg *sync.WaitGroup) (err error) {
	now := inst.now().UTC()
	inst.mu.Lock()
	inst.lastTick, inst.ticks = now, inst.ticks+1
	inst.mu.Unlock()
	if err = inst.honourCancels(ctx); err != nil {
		return
	}
	if err = inst.sweep(ctx, now); err != nil {
		return
	}
	if err = inst.expire(ctx, now); err != nil {
		return
	}
	return inst.fill(ctx, now, wg)
}

// expireEveryMax bounds how long a finished row may outlive Keep.
const expireEveryMax = 10 * time.Minute

// expireEvery is how often the finished rows are expired: a hundredth of
// Keep, and no less often than expireEveryMax. A row past Keep is of no
// consequence to the queue, and on a ClickHouse store each expiry is a
// mutation, so it does not ride on every poll.
func expireEvery(keep time.Duration) (every time.Duration) {
	return min(keep/100, expireEveryMax)
}

// expire deletes the rows finished longer ago than Keep, when the last time
// it did so is at least expireEvery back. A failed expiry is tried again at
// the next poll.
func (inst *Worker) expire(ctx context.Context, now time.Time) (err error) {
	inst.mu.Lock()
	due := inst.lastExpire.IsZero() || now.Sub(inst.lastExpire) >= expireEvery(inst.cfg.Keep)
	inst.mu.Unlock()
	if !due {
		return
	}
	if err = inst.cfg.Store.Expire(ctx, now.Add(-inst.cfg.Keep)); err != nil {
		return
	}
	inst.mu.Lock()
	inst.lastExpire = now
	inst.mu.Unlock()
	return
}

// honourCancels cancels the context of every held job whose row says
// cancel; the run's goroutine then writes cancelled. A row this run holds
// with no run in flight — a claim whose read-back failed, a settle whose
// transition failed — is an orphan the sweep never reaches, since the
// sweep skips this run's rows; it is settled here: cancelled when a
// cancel was requested, a failed attempt otherwise.
func (inst *Worker) honourCancels(ctx context.Context) (err error) {
	held, err := inst.cfg.Store.Held(ctx, inst.cfg.RunId)
	if err != nil {
		return
	}
	var orphans []watchbillstore.Job
	inst.mu.Lock()
	for _, j := range held {
		r, ok := inst.running[j.ID]
		if !ok {
			orphans = append(orphans, j)
			continue
		}
		if j.State == watchbillstore.StateCancel {
			r.cancel(errCancelRequested)
		}
	}
	inst.mu.Unlock()
	if ctx.Err() != nil || inst.stopping.Load() {
		// A run that ended on the worker stopping left its row for the
		// sweep; read after the lock, which ordered its leaving.
		return
	}
	for _, j := range orphans {
		if j.State == watchbillstore.StateCancel {
			inst.settle(j, outcomeCancelled, nil, "cancel requested; no run in flight")
			continue
		}
		inst.settle(j, outcomeFailed, eb.Build().Str("id", j.ID).Errorf("held by this run with no run in flight"), "")
	}
	return
}

// sweep abandons the jobs held by runs that show no life (ADR-0223 §SD4)
// and re-queues those with attempts left. Every held job not this run's
// is a candidate; liveness is asked once per run.
func (inst *Worker) sweep(ctx context.Context, now time.Time) (err error) {
	if inst.cfg.Liveness == nil {
		return
	}
	held, err := inst.cfg.Store.Held(ctx, "")
	if err != nil {
		return
	}
	alive := make(map[string]bool, 4)
	since := now.Add(-inst.cfg.AbandonAfter)
	for _, j := range held {
		if j.WorkerRun == inst.cfg.RunId {
			continue
		}
		live, seen := alive[j.WorkerRun]
		if !seen {
			live, err = inst.cfg.Liveness.Alive(ctx, j.WorkerRun, since)
			if err != nil {
				return
			}
			alive[j.WorkerRun] = live
		}
		if live {
			continue
		}
		if err = inst.abandon(ctx, j, now); err != nil {
			return
		}
	}
	return
}

// abandon writes abandoned on a job held by a dead run, then queued when
// attempts remain; a competing sweeper loses the first guard and writes
// nothing. A job whose cancel was requested is cancelled instead: the
// dead run cannot acknowledge the request, and re-queuing would run the
// job it asked to stop.
func (inst *Worker) abandon(ctx context.Context, j watchbillstore.Job, now time.Time) (err error) {
	if j.State == watchbillstore.StateCancel {
		job, ok, terr := inst.cfg.Store.Transition(ctx, Transition{
			ID: j.ID, From: []string{watchbillstore.StateCancel}, HeldBy: j.WorkerRun, To: watchbillstore.StateCancelled,
			Actor: inst.cfg.RunId, FinishedAt: &now,
		})
		if terr != nil || !ok {
			return terr
		}
		return inst.event(ctx, now, job, watchbillstore.StateCancelled, nil, "cancel requested; worker run "+j.WorkerRun+" showed no life")
	}
	if j.Attempt < j.MaxAttempts {
		after := now
		job, ok, terr := inst.cfg.Store.Transition(ctx, Transition{
			ID: j.ID, From: heldStates, HeldBy: j.WorkerRun, To: watchbillstore.StateQueued,
			Actor: inst.cfg.RunId, RunAfter: &after,
		})
		if terr != nil || !ok {
			return terr
		}
		if err = inst.event(ctx, now, job, watchbillstore.StateAbandoned, nil, "worker run "+j.WorkerRun+" showed no life"); err != nil {
			return
		}
		inst.notify(now, job, watchbillstore.StateAbandoned, "worker run "+j.WorkerRun+" showed no life")
		return inst.event(ctx, now, job, watchbillstore.StateQueued, nil, "re-queued after abandonment")
	}
	job, ok, err := inst.cfg.Store.Transition(ctx, Transition{
		ID: j.ID, From: heldStates, HeldBy: j.WorkerRun, To: watchbillstore.StateAbandoned,
		Actor: inst.cfg.RunId, FinishedAt: &now,
	})
	if err != nil || !ok {
		return
	}
	if err = inst.event(ctx, now, job, watchbillstore.StateAbandoned, nil, "worker run "+j.WorkerRun+" showed no life"); err != nil {
		return
	}
	inst.notify(now, job, watchbillstore.StateAbandoned, "worker run "+j.WorkerRun+" showed no life")
	return
}

// fill claims due jobs for the kinds with free slots and starts them.
func (inst *Worker) fill(ctx context.Context, now time.Time, wg *sync.WaitGroup) (err error) {
	kinds := inst.handlers.Kinds()
	if len(kinds) == 0 {
		return
	}
	free := inst.freeSlots(kinds)
	for _, k := range kinds {
		if free[k] <= 0 {
			continue
		}
		ids, qerr := inst.cfg.Store.Queue(ctx, []string{k}, inst.cfg.Queues, now, free[k])
		if qerr != nil {
			return qerr
		}
		for _, id := range ids {
			if free[k] <= 0 {
				break
			}
			job, won, cerr := inst.cfg.Store.Claim(ctx, id, inst.cfg.RunId, now)
			if cerr != nil {
				return cerr
			}
			if !won {
				continue
			}
			free[k]--
			inst.start(ctx, job, now, wg)
		}
	}
	return
}

func (inst *Worker) freeSlots(kinds []string) (free map[string]int) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	free = make(map[string]int, len(kinds))
	for _, k := range kinds {
		free[k] = inst.cfg.MaxWorkers
	}
	for _, r := range inst.running {
		free[r.job.Kind]--
	}
	return
}

// start records the run and launches its goroutine.
func (inst *Worker) start(ctx context.Context, job watchbillstore.Job, now time.Time, wg *sync.WaitGroup) {
	jobCtx, cancel := context.WithCancelCause(ctx)
	if job.TimeoutMs > 0 {
		var stop context.CancelFunc
		jobCtx, stop = context.WithTimeoutCause(jobCtx, msDuration(job.TimeoutMs), errTimedOut)
		prev := cancel
		cancel = func(cause error) { prev(cause); stop() }
	}
	inst.mu.Lock()
	inst.running[job.ID] = &run{job: job, cancel: cancel}
	inst.mu.Unlock()
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		defer func() {
			cancel(nil)
			inst.mu.Lock()
			delete(inst.running, job.ID)
			inst.mu.Unlock()
			if wg != nil {
				wg.Done()
			}
		}()
		inst.execute(jobCtx, job, now, ctx.Err)
	}()
}

// outcomeE is what a finished attempt writes.
type outcomeE uint8

const (
	outcomeSucceeded outcomeE = iota
	outcomeCancelled
	outcomeFailed
	// outcomeAbandon writes nothing: the worker is stopping and the row
	// stays running for the sweep, since a stopped worker is a dead run.
	outcomeAbandon
)

// execute runs one claimed job to its transition (ADR-0223 §SD2, §SD5).
// jobCtx is the run's, ended by a cancel request, a timeout, or the worker
// stopping; workerErr is the Err of the worker's context it derives from,
// whose end is the worker stopping.
func (inst *Worker) execute(jobCtx context.Context, job watchbillstore.Job, claimedAt time.Time, workerErr func() error) {
	// The claim is the running transition; its event is written here,
	// after the read-back said the claim was won.
	if err := inst.event(context.Background(), claimedAt, job, watchbillstore.StateRunning, nil, ""); err != nil {
		inst.log.Warn().Err(err).Str("id", job.ID).Msg("watchbill: running event")
	}
	h, ok := inst.handlers.Lookup(job.Kind)
	if !ok {
		inst.settle(job, outcomeFailed, eb.Build().Str("kind", job.Kind).Errorf("no handler registered"), "")
		return
	}
	handle, err := inst.spawnTask(jobCtx, job)
	if err != nil {
		inst.settle(job, outcomeFailed, err, "")
		return
	}
	hctx := handle.Ctx()
	// The handler runs under the entry frame the job's delegation earns
	// (ADR-0344 §SD1): a job an attested agent call enqueued is agentic,
	// every other job is not. Every stack captured inside says which.
	var runErr error
	entrypoint.For(job.AgentCaused())(func() {
		runErr = inst.runHandler(hctx, h, job, handle)
	})
	// Read before the task is finished: Done and Error end the handle's
	// context themselves, so afterwards every outcome would look like a
	// cancel through the task.
	cancelledViaTask := jobCtx.Err() == nil && hctx.Err() != nil
	inst.finishTask(handle, runErr)

	cause := context.Cause(jobCtx)
	var outcome outcomeE
	var note string
	switch {
	case runErr == nil:
		outcome = outcomeSucceeded
	case errors.Is(cause, errCancelRequested):
		outcome = outcomeCancelled
	case cancelledViaTask:
		// The task's own cancel subject ended the handle's context while
		// the job's was still live: a cancel from an observer.
		outcome = outcomeCancelled
		note = "cancelled through the task"
	case errors.Is(cause, errTimedOut):
		outcome = outcomeFailed
		runErr = eb.Build().Str("timeout", msDuration(job.TimeoutMs).String()).Errorf("timed out: %w", runErr)
	case workerErr() != nil || inst.stopping.Load():
		// The worker's own context ended — Stop, or Start's context —
		// which a parent records before any child sees it.
		outcome = outcomeAbandon
	default:
		outcome = outcomeFailed
	}
	inst.settle(job, outcome, runErr, note)
}

// runHandler guards the handler against a panic, which is an error of
// the attempt like any other.
func (inst *Worker) runHandler(ctx context.Context, h HandlerI, job watchbillstore.Job, handle task.HandleI) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = eb.Build().Str("panic", fmt.Sprint(r)).Errorf("handler panicked")
		}
	}()
	return h.Run(ctx, job, handle)
}

// spawnTask reports the run as a keelson task with the job's id; without
// a bus it is a handle over the job context that reports to no one.
func (inst *Worker) spawnTask(ctx context.Context, job watchbillstore.Job) (h task.HandleI, err error) {
	if inst.cfg.Bus == nil {
		return noopHandle{ctx: ctx, id: task.TaskIdT(job.ID)}, nil
	}
	logger := inst.log
	h, err = task.Spawn(ctx, inst.cfg.Bus, task.SpawnOpts{
		Id: task.TaskIdT(job.ID), Kind: job.Kind, Title: job.Kind + " " + job.Subject,
		OwnerAppId: app.AppIdT(job.OwnerAppId), OwnerRunId: inst.cfg.RunId,
		Cancellable: true, Logger: &logger,
	})
	if err != nil {
		err = eb.Build().Str("id", job.ID).Errorf("spawn task: %w", err)
	}
	return
}

func (inst *Worker) finishTask(h task.HandleI, runErr error) {
	if runErr == nil {
		_ = h.Done(nil)
		return
	}
	_ = h.Error(runErr, runErr.Error())
}

// settle writes the outcome: succeeded; cancelled; queued again under
// the policy when attempts remain and discarded otherwise. Each is one
// guarded transition by this run on the row it holds, then one event.
func (inst *Worker) settle(job watchbillstore.Job, outcome outcomeE, runErr error, note string) {
	if outcome == outcomeAbandon {
		inst.log.Debug().Str("id", job.ID).Msg("watchbill: stopping; row left running for the sweep")
		return
	}
	ctx := context.Background()
	now := inst.now().UTC()
	base := Transition{ID: job.ID, From: heldStates, HeldBy: inst.cfg.RunId, Actor: inst.cfg.RunId}
	var t Transition
	var eventState string
	switch outcome {
	case outcomeSucceeded:
		t, eventState = base, watchbillstore.StateSucceeded
		t.To, t.FinishedAt = watchbillstore.StateSucceeded, &now
	case outcomeCancelled:
		t, eventState = base, watchbillstore.StateCancelled
		t.To, t.FinishedAt = watchbillstore.StateCancelled, &now
	default:
		msg := runErr.Error()
		t = base
		t.LastError = &msg
		if job.Attempt < job.MaxAttempts {
			after := now.Add(backoffOf(job))
			t.To, t.RunAfter = watchbillstore.StateQueued, &after
			eventState = watchbillstore.StateFailed
			note = "attempt failed; due again at " + after.Format(time.RFC3339)
		} else {
			t.To, t.FinishedAt = watchbillstore.StateDiscarded, &now
			eventState = watchbillstore.StateDiscarded
			note = "attempts exhausted"
		}
	}
	after, ok, err := inst.cfg.Store.Transition(ctx, t)
	if err != nil {
		inst.log.Warn().Err(err).Str("id", job.ID).Msg("watchbill: settle")
		return
	}
	if !ok {
		// The row moved under this run — a sweep abandoned it — so the
		// outcome is not this run's to record.
		inst.log.Debug().Str("id", job.ID).Str("state", after.State).Msg("watchbill: outcome not recorded; row no longer held")
		return
	}
	if err = inst.event(ctx, now, after, eventState, runErr, note); err != nil {
		inst.log.Warn().Err(err).Str("id", job.ID).Msg("watchbill: settle event")
	}
	if eventState == watchbillstore.StateFailed || eventState == watchbillstore.StateDiscarded {
		inst.notify(now, after, eventState, note)
	}
	// A re-queued attempt that is due already should not wait a poll:
	// ring the worker's own bell. One with a backoff waits its runAfter,
	// which the next poll or wake reads.
	if after.State == watchbillstore.StateQueued && !after.RunAfter.After(now) {
		inst.Wake()
	}
}

// maxBackoff bounds the wait before a retry: the row's base and attempt
// come from the enqueuing client unchecked, and an unbounded product
// wraps into the past and retries at once.
const maxBackoff = 30 * 24 * time.Hour

// backoffOf is the wait before the next attempt (ADR-0223 §SD6), from the
// attempt that just failed, saturated at maxBackoff.
func backoffOf(job watchbillstore.Job) (d time.Duration) {
	base := min(msDuration(job.BackoffBaseMs), maxBackoff)
	switch job.Backoff {
	case watchbillstore.BackoffLinear:
		n := time.Duration(max(job.Attempt, 1))
		if base > maxBackoff/n {
			return maxBackoff
		}
		return base * n
	case watchbillstore.BackoffExponential:
		shift := min(max(job.Attempt, 1)-1, 30)
		if base > maxBackoff>>shift {
			return maxBackoff
		}
		return base << shift
	default:
		return 0
	}
}

// msDuration is ms milliseconds, saturated at the longest duration rather
// than wrapped negative.
func msDuration(ms uint64) (d time.Duration) {
	if ms > uint64(math.MaxInt64/int64(time.Millisecond)) {
		return math.MaxInt64
	}
	return time.Duration(ms) * time.Millisecond
}

// event writes the transition row after the update it records, then
// announces the id. The row is flushed before the message, every time.
func (inst *Worker) event(ctx context.Context, at time.Time, job watchbillstore.Job, state string, runErr error, note string) (err error) {
	ev := watchbillstore.Event{ID: job.ID, State: state, Attempt: job.Attempt, WorkerRun: inst.cfg.RunId, Note: note}
	if runErr != nil {
		ev.Error = []byte(eh.FormatErrorWithStackS(runErr))
	}
	if err = inst.cfg.Store.WriteEvent(ctx, at, ev); err != nil {
		return
	}
	if inst.cfg.Bus != nil {
		if perr := inst.cfg.Bus.Publish(SubjectChanged, []byte(job.ID)); perr != nil {
			inst.log.Debug().Err(perr).Str("id", job.ID).Msg("watchbill: changed not announced")
		}
	}
	return
}

// noopHandle is the task handle a worker without a bus hands its
// handlers: the context is real, the reports go nowhere.
type noopHandle struct {
	ctx context.Context
	id  task.TaskIdT
}

var _ task.HandleI = noopHandle{}

func (inst noopHandle) Id() (id task.TaskIdT)            { return inst.id }
func (inst noopHandle) Ctx() (ctx context.Context)       { return inst.ctx }
func (inst noopHandle) Cancelled() (b bool)              { return inst.ctx.Err() != nil }
func (inst noopHandle) Report(task.ProgressReport)       {}
func (inst noopHandle) Note(string)                      {}
func (inst noopHandle) Done([]byte) (err error)          { return }
func (inst noopHandle) Error(error, string) (rerr error) { return }

// NoticesI is told a job's terminal state as the worker settles the row
// (ADR-0323 §SD7): an attempt that failed and will be retried, a job
// discarded after its last attempt, or one abandoned because its worker
// showed no life. The host hands the attention service's notices here;
// the worker reports, being host-side and the one that settles the row,
// so a job enqueued by an app that is no longer open still reaches the
// person. Succeeded and cancelled are not reported: the table of ADR-0323
// §SD6 names no row for them.
type NoticesI interface {
	JobEnded(at time.Time, job watchbillstore.Job, state string, note string)
}

type noticesRef struct{ n NoticesI }

// SetNotices installs the listener told of terminal states; nil removes
// it. It may be set after Start, since the host builds the attention
// service after the worker.
func (inst *Worker) SetNotices(n NoticesI) {
	if n == nil {
		inst.notices.Store(nil)
		return
	}
	inst.notices.Store(&noticesRef{n: n})
}

// notify tells the listener, if any, of a terminal state.
func (inst *Worker) notify(at time.Time, job watchbillstore.Job, state string, note string) {
	if ref := inst.notices.Load(); ref != nil && ref.n != nil {
		ref.n.JobEnded(at, job, state, note)
	}
}
