package servicehost

import (
	"context"
	"errors"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/kindcheck"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/ph"
)

const (
	// DefaultShutdownDrain bounds how long a stop waits for a service's
	// lifetime scope after its Unmount, before it closes the bus client
	// regardless. It must stay below the host's shutdown grace.
	DefaultShutdownDrain = 5 * time.Second
	// DefaultLinger is how long a running service nothing claims is kept
	// before its idle stop (ADR-0414 §SD4).
	DefaultLinger = time.Minute
	// maxLaunchConfigBytes is the size cap on a seeded config, the same cap
	// windowhost applies to a launch request (ADR-0135 §SD4).
	maxLaunchConfigBytes = 64 << 10

	// StopReasonShutdown, StopReasonMountError and StopReasonUnmountError are
	// the stop reasons a service's "stopped" lifecycle row carries
	// (ADR-0352 §SD2); the first two are windowhost's words for
	// the same edges.
	StopReasonShutdown     = "shutdown"
	StopReasonMountError   = "mount-error"
	StopReasonUnmountError = "unmount-error"
	// StopReasonIdle is the stop after the linger of a service nothing
	// claims; StopReasonRequested the stop a person or a task asked for
	// (ADR-0414 §SD9).
	StopReasonIdle      = "idle"
	StopReasonRequested = "requested"

	// ClaimBoot is the claim of a service the boot predicate selected,
	// ClaimAsked the claim a start request takes, and ClaimWindowPrefix
	// starts the claim of an open window whose manifest names the service
	// ([WindowClaim]) (ADR-0414 §SD2).
	ClaimBoot         = "boot"
	ClaimAsked        = "asked"
	ClaimWindowPrefix = "window:"
)

// WindowClaim is the claim of the window keyed key.
func WindowClaim(key uint64) (claim string) {
	claim = ClaimWindowPrefix + strconv.FormatUint(key, 10)
	return
}

// ErrNotPausable is what [Inst.Pause] refuses a service with whose app does
// not implement app.PausableAppI: the host has nothing of its own to stop
// for a service, so a pause would change nothing (ADR-0414
// §SD8).
var ErrNotPausable = errors.New("servicehost: the service does not stop its work when asked (its app does not implement app.PausableAppI); stop it instead")

// StateE is where a service is in its life, as keelson('services') shows
// it.
type StateE uint8

const (
	// StateNotSelected: a headless app the boot predicate did not select
	// and nothing has started.
	StateNotSelected StateE = 0
	// StateStarting: claimed; its Mount has not returned.
	StateStarting StateE = 1
	// StateRunning: Mount returned nil and the run has not been stopped.
	StateRunning StateE = 2
	// StateStopped: the last run ended through Unmount.
	StateStopped StateE = 3
	// StateFailed: Mount returned an error, or Unmount did, or the run was
	// stopped before its Mount returned.
	StateFailed StateE = 4
	// StateStopping: the run is on its closing edge.
	StateStopping StateE = 5
	// StatePaused: running, and its app was told to stop its work.
	StatePaused StateE = 6
)

func (inst StateE) String() (s string) {
	switch inst {
	case StateStarting:
		s = "starting"
	case StateRunning:
		s = "running"
	case StateStopped:
		s = "stopped"
	case StateFailed:
		s = "failed"
	case StateStopping:
		s = "stopping"
	case StatePaused:
		s = "paused"
	default:
		s = "not_selected"
	}
	return
}

// live says whether a run exists in this state.
func (inst StateE) live() (ok bool) {
	ok = inst == StateStarting || inst == StateRunning || inst == StatePaused || inst == StateStopping
	return
}

// Seed is a launch config delivered to one service at Mount, the service
// form of hostboot's SeedWindow (ADR-0135 §SD4): Kind must match the app
// manifest's LaunchKind and Config must pass that kind's registered probe,
// or Start fails. Every run of the service receives it.
type Seed struct {
	AppId  app.AppIdT
	Kind   string
	Config []byte
}

// Event actions, as the host's audit hears them (ADR-0414 §SD9).
const (
	EventStart  = "start"
	EventStop   = "stop"
	EventPause  = "pause"
	EventResume = "resume"
)

// Who caused a start, a stop, a pause or a resume (ADR-0414 §SD9), as
// [Event.By] and [Row.StartedBy] name it. Two more forms carry an id: an
// agent's task is "task:<id>", as its operation call's writer names it,
// and a window is its claim, [WindowClaim].
const (
	// ByBoot is the service predicate, at boot.
	ByBoot = ClaimBoot
	// ByPerson is the person, through a control of the app center.
	ByPerson = "person"
	// ByLinger is the idle stop.
	ByLinger = "linger"
	// ByHost is the host itself: the shutdown reap, and the end of a run
	// whose Mount failed.
	ByHost = "host"
)

// Event is one start, stop, pause or resume of a service.
type Event struct {
	AppId       app.AppIdT
	InstanceKey uint64
	// Action is one of the Event constants.
	Action string
	// Cause is the claim a start came from, a stop's reason, or where a
	// pause or a resume was asked.
	Cause string
	// By is who caused it: one of the By constants, "task:<id>" or a
	// window's claim.
	By string
	At time.Time
	// Err is the mount or unmount error of a stop that had one.
	Err string
}

// Config wires a host.
type Config struct {
	// Registry holds the apps; nil is app.DefaultRegistry.
	Registry *app.Registry
	// Bus mints each service's client over the host's transport; nil hands
	// every service a NoopBus.
	Bus app.BusProvider
	// Facts receives the app-lifecycle rows; nil writes none.
	Facts factsstore.FactsStoreI
	// RunId is the process run every row carries; empty when no runinfo was
	// wired.
	RunId string
	Log   zerolog.Logger
	// AllocateKey mints instance keys. A host with windows passes the
	// window host's allocator so no window and service share a key; nil
	// counts from one, which a process without a window host can afford.
	AllocateKey func() uint64
	// MountValues are handed to every service's mount context
	// (app.MountContextI.MountValue), as the window host hands them to every window.
	MountValues map[any]any
	// Subscriptions, when set, lists the bus's live subscriptions once a
	// service's Mount has returned — at boot, once every selected service's
	// has — so the host can say which of a service's publish caps no
	// subscriber answers in this process (ADR-0352 §SD6). nil skips the
	// check.
	Subscriptions func() []inprocbus.SubscriptionInfo
	// ShutdownDrain bounds the drain of a stop; zero is DefaultShutdownDrain.
	ShutdownDrain time.Duration
	// Denied are the headless apps the deny predicate names
	// ([SelectDenied]): no claim starts them (ADR-0414 §SD5).
	Denied []app.AppIdT
	// Linger is how long a running service nothing claims is kept before
	// its idle stop; zero is DefaultLinger.
	Linger time.Duration
	// Audit, when set, hears every start, stop, pause and resume. It is
	// called on the goroutine that made the change and must not block.
	Audit func(Event)
}

// Row is one headless app's line in keelson('services'). InstanceKey,
// StartedAt, StoppedAt, StopReason and LastError describe the latest run.
type Row struct {
	Id          app.AppIdT
	Selected    bool
	State       StateE
	InstanceKey uint64
	StartedAt   time.Time
	StoppedAt   time.Time
	StopReason  string
	LastError   string
	// Denied: the deny predicate names it, so nothing starts it.
	Denied bool
	// Claims are the reasons it runs, sorted.
	Claims []string
	// Runs counts the runs this process started.
	Runs uint64
	// LingerUntil is when its idle stop is due; zero while something
	// claims it.
	LingerUntil time.Time
	// PausedSince is since when it is paused; zero while it is not.
	PausedSince time.Time
	// Pausable says the latest run's app implements app.PausableAppI, so
	// [Inst.Pause] is not refused for it; false before its first run opens.
	Pausable bool
	// StartedBy is who caused the latest run, as [Event.By] names it; empty
	// before the first run.
	StartedBy string
}

// run is one mount of a service: what a Mount is given and what the
// closing edge ends (ADR-0414 §SD1).
type run struct {
	// seq orders the runs of a host by their start, for the reap.
	seq uint64
	// cause is the claim the run was started for, and by who took it.
	cause string
	by    string
	stop  chan struct{}
	scope *lifetime.Scope
	// mounted is closed when Mount has returned, or when the run ended
	// before reaching it. key, appInst, mountCtx, labels and mountErr are
	// written under the host's mu before it closes; a reader that has not
	// seen it closed reads them under mu.
	mounted  chan struct{}
	key      uint64
	appInst  app.AppI
	mountCtx *app.StaticMountContext
	labels   context.Context
	mountErr error
	stopOnce sync.Once
	endOnce  sync.Once
	// done is closed once the run is unloaded and recorded. stopErr is
	// what its closing edge failed with, written under the host's mu
	// before done closes.
	done    chan struct{}
	stopErr error
}

// service is one headless app the host knows, with its live run if any.
type service struct {
	row      Row
	manifest app.Manifest
	seed     Seed
	// claims are the reasons it runs, each with who took it.
	claims map[string]string
	run    *run
	// restart asks for a new run once the stopping one has unloaded: the
	// claim restartClaim arrived meanwhile.
	restart      bool
	restartClaim string
	linger       *time.Timer
	lingerGen    uint64
	// opMu serialises the host's calls into a mounted instance: SetPaused
	// and Unmount never overlap.
	opMu sync.Mutex
}

// Inst is the service host.
type Inst struct {
	cfg      Config
	mu       sync.Mutex
	services []*service // sorted by id; one per headless app registered at Start
	byId     map[app.AppIdT]*service
	denied   map[app.AppIdT]struct{}
	// ctx is the host's lifetime, under which runs started after boot are
	// mounted and their rows written.
	ctx     context.Context
	started bool
	reaped  bool
	nextKey uint64
	seq     uint64
}

// New builds a host over cfg. Nothing runs until Start.
func New(cfg Config) (inst *Inst) {
	if cfg.Registry == nil {
		cfg.Registry = app.DefaultRegistry
	}
	if cfg.ShutdownDrain <= 0 {
		cfg.ShutdownDrain = DefaultShutdownDrain
	}
	if cfg.Linger <= 0 {
		cfg.Linger = DefaultLinger
	}
	inst = &Inst{cfg: cfg, byId: map[app.AppIdT]*service{}, denied: make(map[app.AppIdT]struct{}, len(cfg.Denied))}
	for _, id := range cfg.Denied {
		inst.denied[id] = struct{}{}
	}
	return
}

// Start records every headless app the registry holds and takes the boot
// claim on the selected ones, which starts each on a goroutine of its own,
// in sorted-id order. An id that is not a registered headless app is logged
// and skipped, as is a selected service the deny predicate names; a seed
// whose app is not selected is skipped, and one that does not fit its app
// is an error, because the caller asked for that exact delivery. Start
// runs once; a second call is an error. ctx is the host's lifetime: runs
// started later are mounted under it.
func (inst *Inst) Start(ctx context.Context, selected []app.AppIdT, seeds []Seed) (err error) {
	inst.mu.Lock()
	if inst.started {
		inst.mu.Unlock()
		err = eb.Build().Errorf("servicehost: started twice")
		return
	}
	inst.started = true
	inst.ctx = ctx
	inst.mu.Unlock()

	want := make(map[app.AppIdT]struct{}, len(selected))
	for _, id := range selected {
		want[id] = struct{}{}
	}
	var svcs []*service
	byId := map[app.AppIdT]*service{}
	for _, r := range inst.cfg.Registry.Registrations() {
		if r.Manifest.Surface != app.SurfaceHeadless {
			continue
		}
		s := &service{row: Row{Id: r.Manifest.Id}, manifest: r.Manifest, claims: map[string]string{}}
		if _, ok := want[r.Manifest.Id]; ok {
			s.row.Selected = true
			delete(want, r.Manifest.Id)
		}
		_, s.row.Denied = inst.denied[r.Manifest.Id]
		svcs = append(svcs, s)
		byId[s.row.Id] = s
	}
	for id := range want {
		inst.cfg.Log.Warn().Str("id", string(id)).Msg("servicehost: selected id is not a registered headless app; skipped")
	}
	for _, sd := range seeds {
		s, ok := byId[sd.AppId]
		if !ok || !s.row.Selected {
			inst.cfg.Log.Warn().Str("id", string(sd.AppId)).Str("kind", sd.Kind).Msg("servicehost: seed names a service that is not selected; skipped")
			continue
		}
		if err = checkSeed(s.manifest, sd); err != nil {
			return
		}
		s.seed = sd
	}
	inst.mu.Lock()
	inst.services = svcs
	inst.byId = byId
	inst.mu.Unlock()

	var booted []*run
	var bootedOf []*service
	for _, s := range svcs {
		if !s.row.Selected {
			continue
		}
		if s.row.Denied {
			inst.cfg.Log.Warn().Str("id", string(s.row.Id)).Msg("servicehost: the service predicate selects a service the deny predicate names; it does not start")
			continue
		}
		inst.mu.Lock()
		s.claims[ClaimBoot] = ByBoot
		r := inst.beginLocked(s, ClaimBoot, ByBoot)
		inst.mu.Unlock()
		// Opened here and not on the run's goroutine, so the boot set's
		// keys and "started" rows come in id order.
		if inst.open(ctx, s, r) {
			booted = append(booted, r)
			bootedOf = append(bootedOf, s)
			go inst.mountRun(ctx, s, r, false)
		}
	}
	if inst.cfg.Subscriptions != nil && len(booted) > 0 {
		go inst.reportUnanswered(bootedOf, booted)
	}
	return
}

// checkSeed applies the window host's launch-config rules to a seed.
func checkSeed(m app.Manifest, sd Seed) (err error) {
	switch {
	case sd.Kind == "":
		err = eb.Build().Str("id", string(sd.AppId)).Errorf("servicehost: seed carries a config without a kind")
	case len(sd.Config) == 0:
		err = eb.Build().Str("id", string(sd.AppId)).Str("kind", sd.Kind).Errorf("servicehost: seed kind claimed but config is empty")
	case m.LaunchKind == "":
		err = eb.Build().Str("id", string(sd.AppId)).Str("kind", sd.Kind).Errorf("servicehost: service accepts no launch config (manifest LaunchKind is empty)")
	case m.LaunchKind != sd.Kind:
		err = eb.Build().Str("id", string(sd.AppId)).Str("kind", sd.Kind).Str("launchKind", m.LaunchKind).Errorf("servicehost: seed kind does not match the service's LaunchKind")
	case len(sd.Config) > maxLaunchConfigBytes:
		err = eb.Build().Str("id", string(sd.AppId)).Int("len", len(sd.Config)).Int("max", maxLaunchConfigBytes).Errorf("servicehost: seed config exceeds the size cap")
	default:
		if cErr := kindcheck.Check(sd.Kind, sd.Config); cErr != nil {
			err = eb.Build().Str("id", string(sd.AppId)).Str("kind", sd.Kind).Errorf("servicehost: seed config bytes refused: %w", cErr)
		}
	}
	return
}

func (inst *Inst) allocateKey() (key uint64) {
	if inst.cfg.AllocateKey != nil {
		key = inst.cfg.AllocateKey()
		return
	}
	inst.mu.Lock()
	inst.nextKey++
	key = inst.nextKey
	inst.mu.Unlock()
	return
}

// beginLocked makes s a new run in the starting state. The caller holds mu
// and then opens and mounts the run off it.
func (inst *Inst) beginLocked(s *service, cause string, by string) (r *run) {
	inst.seq++
	r = &run{seq: inst.seq, cause: cause, by: by, stop: make(chan struct{}), scope: lifetime.New(nil),
		mounted: make(chan struct{}), done: make(chan struct{})}
	s.run = r
	s.restart, s.restartClaim = false, ""
	s.row.State = StateStarting
	s.row.StartedBy = by
	s.row.Runs++
	s.row.InstanceKey = 0
	s.row.StartedAt = time.Now()
	s.row.StoppedAt = time.Time{}
	s.row.StopReason = ""
	s.row.LastError = ""
	s.row.PausedSince = time.Time{}
	return
}

// open opens the app, builds the run's mount context as the window host
// builds a window's, and writes the "started" row. ok is false when the
// app's ctor failed: the run is then ended as a failed one, with nothing to
// unmount.
func (inst *Inst) open(ctx context.Context, s *service, r *run) (ok bool) {
	m := s.manifest
	a, err := inst.cfg.Registry.Open(m.Id)
	if err != nil {
		inst.cfg.Log.Warn().Err(err).Str("id", string(m.Id)).Msg("servicehost: service did not open; continuing without it")
		inst.mu.Lock()
		r.mountErr = err
		inst.mu.Unlock()
		close(r.mounted)
		inst.leave(r)
		inst.endRun(ctx, s, r, StateFailed, StopReasonMountError, ByHost, err, false)
		return
	}
	key := inst.allocateKey()
	var busC app.BusI
	var storageC app.StorageI
	if inst.cfg.Bus != nil {
		caps := append([]app.SubjectFilter(nil), m.Caps...)
		caps = append(caps, persist.CapsFor(m.SubjectAlias(), m.PersistedKeys)...)
		client, busErr := inst.cfg.Bus.NewBusClient(m.Id, caps)
		if busErr != nil {
			inst.cfg.Log.Warn().Err(busErr).Str("id", string(m.Id)).Msg("servicehost: bus client construction failed; using NoopBus")
		} else {
			busC = client
			if bi, isInst := client.(app.BusInstanceI); isInst {
				bi.SetInstanceKey(key)
			}
			sc, sErr := persist.NewClient(busC, m.SubjectAlias())
			if sErr != nil {
				inst.cfg.Log.Warn().Err(sErr).Str("id", string(m.Id)).Msg("servicehost: persist client construction failed; using NoopStorage")
			} else {
				storageC = sc
			}
		}
	}
	logger := app.AppLogger(inst.cfg.Log, m.Id).With().Uint64("instance_id", key).Logger()
	mc := app.NewStaticMountContext(m.Id, logger, storageC, busC, r.stop)
	mc.SetLifetime(r.scope)
	mc.SetInstanceKey(key)
	mc.SetRunId(inst.cfg.RunId)
	if s.seed.Kind != "" {
		mc.SetLaunchConfig(append([]byte(nil), s.seed.Config...))
		mc.SetLaunchReason(app.LaunchReasonCaller)
	}
	for k, v := range inst.cfg.MountValues {
		mc.SetMountValue(k, v)
	}
	inst.mu.Lock()
	superseded := s.run != r
	if !superseded {
		r.key = key
		r.appInst = a
		r.mountCtx = mc
		r.labels = task.LabelContext(m.Id, key)
		s.row.InstanceKey = key
		_, s.row.Pausable = a.(app.PausableAppI)
	}
	inst.mu.Unlock()
	if superseded {
		if bc, ok := busC.(app.BusCloserI); ok {
			_ = bc.Close()
		}
		close(r.mounted)
		inst.leave(r)
		return false
	}
	inst.writeLifecycle(ctx, s, key, factsstore.AppLifecyclePhaseStarted, "", time.Time{})
	inst.audit(Event{AppId: m.Id, InstanceKey: key, Action: EventStart, Cause: r.cause, By: r.by, At: time.Now()})
	ok = true
	return
}

// mountRun runs Mount on the calling goroutine, which is the run's own. A
// run started after boot says by itself which of its publish caps nothing
// answers; the boot set is reported together.
func (inst *Inst) mountRun(ctx context.Context, s *service, r *run, report bool) {
	pprof.SetGoroutineLabels(r.labels)
	// A panic in Mount is a failed Mount: the service is left out and
	// the process goes on (ADR-0386).
	mErr := ph.Guard(func() error { return r.appInst.Mount(r.mountCtx) })
	inst.mu.Lock()
	r.mountErr = mErr
	if mErr == nil && s.run == r && s.row.State == StateStarting {
		s.row.State = StateRunning
	}
	inst.mu.Unlock()
	close(r.mounted)
	if mErr != nil {
		// Mount failed: nothing to unmount; the resources the host
		// minted go at once (ADR-0188's leave and unload).
		inst.cfg.Log.Warn().Err(mErr).Str("id", string(s.manifest.Id)).Uint64("instance_id", r.key).Msg("servicehost: Mount failed; service left out")
		inst.leave(r)
		inst.endRun(ctx, s, r, StateFailed, StopReasonMountError, ByHost, mErr, true)
		return
	}
	if report && inst.cfg.Subscriptions != nil {
		inst.reportUnanswered([]*service{s}, []*run{r})
	}
}

// openAndMount is a run started after boot, whole, on its own goroutine.
func (inst *Inst) openAndMount(ctx context.Context, s *service, r *run) {
	if inst.open(ctx, s, r) {
		inst.mountRun(ctx, s, r, true)
	}
}

// endRun releases what the host minted for r and records how it ended,
// once; by is who ended it. A claim taken while the run was stopping starts
// the next run here, in that claim's name while it is still held.
func (inst *Inst) endRun(ctx context.Context, s *service, r *run, state StateE, reason string, by string, cause error, writeStop bool) {
	r.endOnce.Do(func() {
		now := time.Now()
		var next *run
		inst.mu.Lock()
		key, mc := r.key, r.mountCtx
		inst.mu.Unlock()
		inst.unload(s, mc)
		inst.mu.Lock()
		if s.run == r {
			s.row.State = state
			s.row.StoppedAt = now
			s.row.StopReason = reason
			s.row.PausedSince = time.Time{}
			if cause != nil {
				s.row.LastError = cause.Error()
			}
			s.run = nil
			if s.restart && len(s.claims) > 0 && !inst.reaped {
				claim := s.restartClaim
				if _, held := s.claims[claim]; !held {
					claim = sortedClaims(s.claims)[0]
				}
				next = inst.beginLocked(s, claim, s.claims[claim])
			}
			s.restart, s.restartClaim = false, ""
		}
		inst.mu.Unlock()
		if writeStop {
			inst.writeLifecycle(ctx, s, key, factsstore.AppLifecyclePhaseStopped, reason, time.Time{})
			ev := Event{AppId: s.manifest.Id, InstanceKey: key, Action: EventStop, Cause: reason, By: by, At: now}
			if cause != nil {
				ev.Err = cause.Error()
			}
			inst.audit(ev)
		}
		close(r.done)
		if next != nil {
			go inst.openAndMount(inst.ctx, s, next)
		}
	})
}

func (inst *Inst) audit(ev Event) {
	if inst.cfg.Audit != nil {
		inst.cfg.Audit(ev)
	}
}

func (inst *Inst) writeLifecycle(ctx context.Context, s *service, key uint64, phase factsstore.AppLifecyclePhaseE, reason string, ts time.Time) {
	if inst.cfg.Facts == nil {
		return
	}
	row := factsstore.AppLifecycleRow{RunId: inst.cfg.RunId, AppId: s.manifest.Id, TileKey: key, Phase: phase, StopReason: reason, Ts: ts}
	if phase == factsstore.AppLifecyclePhaseStarted {
		// Windows leave the same row; this tells them apart (ADR-0443 §SD4).
		row.Opener = factsstore.OpenerService
	}
	_, err := inst.cfg.Facts.WriteAppLifecycle(ctx, row)
	if err != nil {
		inst.cfg.Log.Warn().Err(err).Str("id", string(s.manifest.Id)).Str("phase", phase.String()).Msg("servicehost: write app-lifecycle row failed")
	}
}

// leave closes the run's stop channel and retires its scope.
func (inst *Inst) leave(r *run) {
	r.stopOnce.Do(func() { close(r.stop) })
	r.scope.Retire()
}

// unload closes the bus client of a run's mount context; nil when the run
// never opened.
func (inst *Inst) unload(s *service, mc *app.StaticMountContext) {
	if mc == nil {
		return
	}
	bc, ok := mc.Bus().(app.BusCloserI)
	if !ok {
		return
	}
	if cErr := bc.Close(); cErr != nil {
		inst.cfg.Log.Warn().Err(cErr).Str("id", string(s.manifest.Id)).Msg("servicehost: bus client close")
	}
}

func sortedClaims(claims map[string]string) (out []string) {
	out = make([]string, 0, len(claims))
	for c := range claims {
		out = append(out, c)
	}
	slices.Sort(out)
	return
}

// Claim records claim as a reason for the service id to run and starts a
// run when none is live (ADR-0414 §SD2). It does not wait for
// the Mount: the caller may be a render goroutine. A claim is refused, with
// the reason, for an id that is not a headless app registered at boot, for
// one the launch limit excludes or the deny predicate names (§SD6), and
// outside the host's life. A claim on a paused service is kept and does not
// resume it; one taken while the run is stopping starts a new run once that
// one has unloaded.
func (inst *Inst) Claim(id app.AppIdT, claim string) (err error) {
	// The boot claim and a window's name who took them.
	err = inst.claimBy(id, claim, claim)
	return
}

// claimBy is Claim with who takes the claim. A claim already held keeps
// the name it was first taken under.
func (inst *Inst) claimBy(id app.AppIdT, claim string, by string) (err error) {
	if claim == "" {
		err = eb.Build().Str("id", string(id)).Errorf("servicehost: a claim needs a name")
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	switch {
	case !inst.started:
		err = eb.Build().Str("id", string(id)).Errorf("servicehost: the host has not started")
		return
	case inst.reaped:
		err = eb.Build().Str("id", string(id)).Errorf("servicehost: the host is shutting down")
		return
	}
	s, ok := inst.byId[id]
	switch {
	case !ok:
		err = eb.Build().Str("id", string(id)).Errorf("servicehost: not a headless app registered at boot")
		return
	case s.row.Denied:
		err = eb.Build().Str("id", string(id)).Str("var", DenyWhere.Spec().Name).Errorf("servicehost: the deny predicate names this service; it does not start in this process")
		return
	case !inst.cfg.Registry.Launchable(id):
		err = eb.Build().Str("id", string(id)).Errorf("servicehost: the launch limit excludes this service")
		return
	}
	if _, held := s.claims[claim]; !held {
		s.claims[claim] = by
	}
	inst.cancelLingerLocked(s)
	switch {
	case s.row.State == StateStopping:
		if !s.restart {
			s.restart, s.restartClaim = true, claim
		}
	case !s.row.State.live():
		r := inst.beginLocked(s, claim, s.claims[claim])
		go inst.openAndMount(inst.ctx, s, r)
	}
	return
}

// Release drops claim from the service id. When it was the last one on a
// live run, the idle stop is due after the linger (ADR-0414
// §SD4). Releasing a claim that is not held does nothing.
func (inst *Inst) Release(id app.AppIdT, claim string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	s, ok := inst.byId[id]
	if !ok {
		return
	}
	if _, held := s.claims[claim]; !held {
		return
	}
	delete(s.claims, claim)
	if len(s.claims) == 0 && s.run != nil && s.row.State != StateStopping && !inst.reaped {
		inst.armLingerLocked(s)
	}
}

func (inst *Inst) armLingerLocked(s *service) {
	inst.cancelLingerLocked(s)
	gen := s.lingerGen
	s.row.LingerUntil = time.Now().Add(inst.cfg.Linger)
	s.linger = time.AfterFunc(inst.cfg.Linger, func() {
		// What the closing edge failed with is logged there and on the row.
		_ = inst.stop(inst.ctx, s, StopReasonIdle, ByLinger, &gen)
	})
}

func (inst *Inst) cancelLingerLocked(s *service) {
	if s.linger != nil {
		s.linger.Stop()
		s.linger = nil
	}
	s.lingerGen++
	s.row.LingerUntil = time.Time{}
}

// StartService takes the asked claim on id (ADR-0414 §SD7): a
// service that runs keeps running, one that does not starts. by is who
// asked — [ByPerson] or a task's "task:<id>" — and is what the run's start
// is recorded under. It returns once the claim is recorded; [Inst.Wait] and
// [Inst.Row] say how the Mount went.
func (inst *Inst) StartService(id app.AppIdT, by string) (err error) {
	err = inst.claimBy(id, ClaimAsked, by)
	return
}

// StopService ends the service's run through the closing edge — leave,
// unmount, drain, unload — and drops every claim on it; the next claim
// starts a new run. by is who asked. It returns when the run has unloaded,
// within the drain budget of ctx, with what the closing edge failed with:
// an Unmount that returned an error or panicked, work that did not drain in
// time, or a Mount that had not returned. The run is ended either way.
// Stopping a service that does not run only drops its claims.
func (inst *Inst) StopService(ctx context.Context, id app.AppIdT, reason string, by string) (err error) {
	inst.mu.Lock()
	s, ok := inst.byId[id]
	inst.mu.Unlock()
	if !ok {
		err = eb.Build().Str("id", string(id)).Errorf("servicehost: not a headless app registered at boot")
		return
	}
	err = inst.stop(ctx, s, reason, by, nil)
	return
}

// stop is StopService on a known service. With idleGen set it is the
// linger's stop, and does nothing unless that linger still stands: no claim
// was taken since.
func (inst *Inst) stop(ctx context.Context, s *service, reason string, by string, idleGen *uint64) (err error) {
	inst.mu.Lock()
	if idleGen != nil && (s.lingerGen != *idleGen || len(s.claims) > 0 || inst.reaped) {
		inst.mu.Unlock()
		return
	}
	inst.cancelLingerLocked(s)
	clear(s.claims)
	s.restart, s.restartClaim = false, ""
	r := s.run
	if r == nil {
		inst.mu.Unlock()
		return
	}
	if s.row.State == StateStopping {
		// Another caller's stop is on its way; this one reports how it went.
		inst.mu.Unlock()
		select {
		case <-r.done:
			inst.mu.Lock()
			err = r.stopErr
			inst.mu.Unlock()
		case <-ctx.Done():
			err = ctx.Err()
		}
		return
	}
	s.row.State = StateStopping
	inst.mu.Unlock()
	inst.closeRuns(ctx, []*service{s}, []*run{r}, reason, by)
	inst.mu.Lock()
	err = r.stopErr
	inst.mu.Unlock()
	return
}

// closeRuns takes runs already marked stopping through the closing edge
// together: leave for all, so work that spans services winds down as one;
// then Unmount each in order; then the drains in parallel within the
// budget; then unload and the "stopped" row. A run whose Mount has not
// returned is given until the drain deadline to return; one that does not
// is recorded as failed and its resources are released without Unmount.
// by is who ended them. What a run's edge failed with is left in its
// stopErr.
//
// The drain runs within ShutdownDrain of ctx and the rows are written under
// ctx itself, so a store that does not answer cannot hold a stop past ctx's
// deadline.
func (inst *Inst) closeRuns(ctx context.Context, svcs []*service, runs []*run, reason string, by string) {
	dctx, cancel := context.WithTimeout(ctx, inst.cfg.ShutdownDrain)
	defer cancel()
	for _, r := range runs {
		inst.leave(r)
	}
	type outcome struct {
		unmounted bool
		reason    string
		err       error
	}
	outs := make([]outcome, len(runs))
	drainErrs := make([]error, len(runs))
	for i, r := range runs {
		s := svcs[i]
		// A Mount that has returned is unmounted whatever the budget says:
		// an earlier run's Unmount may have used it up, and a select over
		// both would then pick either.
		mounted := false
		select {
		case <-r.mounted:
			mounted = true
		default:
		}
		if !mounted {
			select {
			case <-r.mounted:
			case <-dctx.Done():
				inst.cfg.Log.Warn().Str("id", string(s.manifest.Id)).Msg("servicehost: Mount did not return before the drain ended; released without Unmount")
				sErr := eb.Build().Str("id", string(s.manifest.Id)).Errorf("servicehost: Mount did not return within the drain budget; released without Unmount: %w", dctx.Err())
				inst.mu.Lock()
				opened := r.mountCtx != nil
				r.stopErr = sErr
				inst.mu.Unlock()
				inst.endRun(ctx, s, r, StateFailed, reason, by, sErr, opened)
				continue
			}
		}
		if r.mountErr != nil {
			// The run's own goroutine records and releases it.
			select {
			case <-r.done:
			case <-dctx.Done():
			}
			continue
		}
		outs[i] = outcome{unmounted: true, reason: reason}
		s.opMu.Lock()
		pprof.SetGoroutineLabels(r.labels)
		umErr := ph.Guard(func() error { return r.appInst.Unmount(r.mountCtx) })
		pprof.SetGoroutineLabels(context.Background()) //boxer:lint disable=CS020 reason="clears the goroutine's profiler labels; no I/O"
		s.opMu.Unlock()
		if umErr != nil {
			inst.cfg.Log.Warn().Err(umErr).Str("id", string(s.manifest.Id)).Msg("servicehost: Unmount failed")
			outs[i].reason, outs[i].err = StopReasonUnmountError, umErr
		}
	}
	// drain, in parallel, within the budget; then unload and record.
	var wg sync.WaitGroup
	for i, r := range runs {
		if !outs[i].unmounted {
			continue
		}
		wg.Add(1)
		go func(i int, s *service, r *run) {
			defer wg.Done()
			start := time.Now()
			if dErr := r.scope.Drain(dctx); dErr != nil {
				inst.cfg.Log.Warn().Err(dErr).Str("id", string(s.manifest.Id)).Dur("waited", time.Since(start)).Msg("servicehost: the service did not drain before its bus closed")
				drainErrs[i] = eb.Build().Str("id", string(s.manifest.Id)).Errorf("servicehost: the service's work did not end within the drain budget; its bus is closed: %w", dErr)
			}
		}(i, svcs[i], r)
	}
	wg.Wait()
	for i, r := range runs {
		if !outs[i].unmounted {
			continue
		}
		// An Unmount that failed is a failed run. Work that outlived the
		// drain leaves the run stopped, with the fact on its row.
		state, endErr := StateStopped, drainErrs[i]
		if outs[i].err != nil {
			state, endErr = StateFailed, outs[i].err
		}
		inst.mu.Lock()
		r.stopErr = endErr
		inst.mu.Unlock()
		inst.endRun(ctx, svcs[i], r, state, outs[i].reason, by, endErr, true)
	}
}

// Pause tells the service's app to stop its work (ADR-0414
// §SD8), on the calling goroutine under the service's labels; from says
// where it was asked and by who asked. A service that is not running is refused, one already
// paused stays so, and one whose app does not implement app.PausableAppI is
// refused with [ErrNotPausable]. A paused service keeps its run, its claims
// and its state.
func (inst *Inst) Pause(ctx context.Context, id app.AppIdT, from string, by string) (err error) {
	err = inst.setPaused(ctx, id, true, from, by)
	return
}

// Resume tells a paused service's app to take its work up again.
func (inst *Inst) Resume(ctx context.Context, id app.AppIdT, from string, by string) (err error) {
	err = inst.setPaused(ctx, id, false, from, by)
	return
}

func (inst *Inst) setPaused(ctx context.Context, id app.AppIdT, pause bool, from string, by string) (err error) {
	inst.mu.Lock()
	s, ok := inst.byId[id]
	inst.mu.Unlock()
	if !ok {
		err = eb.Build().Str("id", string(id)).Errorf("servicehost: not a headless app registered at boot")
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	now := time.Now()
	inst.mu.Lock()
	r := s.run
	have, want := StateRunning, StatePaused
	if !pause {
		have, want = StatePaused, StateRunning
	}
	switch {
	case r != nil && s.row.State == want:
		inst.mu.Unlock()
		return
	case r == nil || s.row.State != have:
		state := s.row.State
		inst.mu.Unlock()
		err = eb.Build().Str("id", string(id)).Stringer("state", state).Errorf("servicehost: only a running service is paused and only a paused one resumed")
		return
	}
	// The state is running or paused, so Mount has returned.
	p, pausable := r.appInst.(app.PausableAppI)
	if !pausable {
		inst.mu.Unlock()
		err = ErrNotPausable
		return
	}
	since := s.row.PausedSince
	s.row.State = want
	if pause {
		s.row.PausedSince = now
	} else {
		s.row.PausedSince = time.Time{}
	}
	inst.mu.Unlock()

	pprof.SetGoroutineLabels(r.labels)
	pErr := ph.Guard(func() error { p.SetPaused(pause); return nil })
	pprof.SetGoroutineLabels(context.Background()) //boxer:lint disable=CS020 reason="clears the goroutine's profiler labels; no I/O"
	if pErr != nil {
		inst.cfg.Log.Warn().Err(pErr).Str("id", string(id)).Bool("pause", pause).Msg("servicehost: SetPaused panicked")
		inst.mu.Lock()
		if s.run == r {
			s.row.State = have
			s.row.PausedSince = since
			s.row.LastError = pErr.Error()
		}
		inst.mu.Unlock()
		err = eb.Build().Str("id", string(id)).Bool("pause", pause).Errorf("servicehost: SetPaused panicked: %w", pErr)
		return
	}
	phase, action := factsstore.AppLifecyclePhasePaused, EventPause
	log := inst.cfg.Log.Info().Str("id", string(id)).Uint64("instance_id", r.key).Str("from", from).Str("by", by)
	if !pause {
		phase, action = factsstore.AppLifecyclePhaseResumed, EventResume
		log = log.Dur("pausedFor", now.Sub(since))
	}
	log.Msg("servicehost: service " + action + "d")
	inst.writeLifecycle(ctx, s, r.key, phase, from, now)
	inst.audit(Event{AppId: id, InstanceKey: r.key, Action: action, Cause: from, By: by, At: now})
	return
}

// Wait blocks until the Mount of every run live at the call has returned,
// or ctx ends. Boot does not wait; tests and callers that report how a
// start went do.
func (inst *Inst) Wait(ctx context.Context) (err error) {
	inst.mu.Lock()
	var runs []*run
	for _, s := range inst.services {
		if s.run != nil {
			runs = append(runs, s.run)
		}
	}
	inst.mu.Unlock()
	for _, r := range runs {
		select {
		case <-r.mounted:
		case <-ctx.Done():
			err = ctx.Err()
			return
		}
	}
	return
}

// ReapAll stops every live run, in reverse start order, through the closing
// edge, and refuses claims from then on. Idempotent.
func (inst *Inst) ReapAll(ctx context.Context, reason string) {
	inst.mu.Lock()
	if inst.reaped {
		inst.mu.Unlock()
		return
	}
	inst.reaped = true
	var svcs []*service
	var stopping []*run
	for _, s := range inst.services {
		inst.cancelLingerLocked(s)
		clear(s.claims)
		s.restart, s.restartClaim = false, ""
		switch {
		case s.run == nil:
		case s.row.State == StateStopping:
			// A stop is already on its way; it is waited for below.
			stopping = append(stopping, s.run)
		default:
			s.row.State = StateStopping
			svcs = append(svcs, s)
		}
	}
	slices.SortFunc(svcs, func(a, b *service) int { return int(b.run.seq) - int(a.run.seq) })
	runs := make([]*run, len(svcs))
	for i, s := range svcs {
		runs[i] = s.run
	}
	inst.mu.Unlock()
	inst.closeRuns(ctx, svcs, runs, reason, ByHost)
	for _, r := range stopping {
		select {
		case <-r.done:
		case <-ctx.Done():
			return
		}
	}
}

func cloneRow(s *service) (row Row) {
	row = s.row
	row.Claims = sortedClaims(s.claims)
	return
}

// Rows is a snapshot of every headless app the host knows, sorted by id.
func (inst *Inst) Rows() (rows []Row) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	rows = make([]Row, 0, len(inst.services))
	for _, s := range inst.services {
		rows = append(rows, cloneRow(s))
	}
	return
}

// Row is the line of the service id; ok is false for an id that is not a
// headless app registered at boot.
func (inst *Inst) Row(id app.AppIdT) (row Row, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	s, ok := inst.byId[id]
	if ok {
		row = cloneRow(s)
	}
	return
}

// ServiceState is the service's state as keelson('services') names it,
// whether its latest run can be paused, and its latest run's error — the
// row in plain types, for a caller that does not link this package. ok is
// false for an id that is not a headless app registered at boot.
func (inst *Inst) ServiceState(id app.AppIdT) (state string, pausable bool, lastError string, ok bool) {
	row, ok := inst.Row(id)
	if ok {
		state, pausable, lastError = row.State.String(), row.Pausable, row.LastError
	}
	return
}

// Running is the number of services whose Mount returned nil and whose run
// has not been stopped, the paused ones among them.
func (inst *Inst) Running() (n int) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, s := range inst.services {
		if s.row.State == StateRunning || s.row.State == StatePaused {
			n++
		}
	}
	return
}

// reportUnanswered waits for the runs' Mounts and logs, per service, the
// publish caps no live subscription in this process answers.
func (inst *Inst) reportUnanswered(svcs []*service, runs []*run) {
	for _, r := range runs {
		<-r.mounted
	}
	subs := inst.cfg.Subscriptions()
	for i, s := range svcs {
		inst.mu.Lock()
		running := s.run == runs[i] && s.row.State == StateRunning
		inst.mu.Unlock()
		if !running {
			continue
		}
		if unanswered := UnansweredCaps(subs, s.manifest.Caps); len(unanswered) > 0 {
			inst.cfg.Log.Warn().Str("id", string(s.manifest.Id)).Strs("caps", unanswered).
				Msg("servicehost: no subscriber in this process answers these publish caps; requests on them fail at call time (ADR-0352 SD6)")
		}
	}
}

// UnansweredCaps is the publish-direction patterns of caps that no
// subscription in subs can receive. Two patterns overlap when some concrete
// subject matches both, decided token by token: equal tokens, a `*` on
// either side, or a `>` on either side from there on. Reply inboxes are
// not subscribers of anything a cap names and are skipped.
func UnansweredCaps(subs []inprocbus.SubscriptionInfo, caps []app.SubjectFilter) (unanswered []string) {
	for _, c := range caps {
		if c.Direction != app.CapDirectionPub && c.Direction != app.CapDirectionBoth {
			continue
		}
		answered := false
		for _, sub := range subs {
			if strings.HasPrefix(sub.Pattern, inprocbus.InboxPrefix) {
				continue
			}
			if PatternsOverlap(c.Pattern, sub.Pattern) {
				answered = true
				break
			}
		}
		if !answered {
			unanswered = append(unanswered, c.Pattern)
		}
	}
	return
}

// PatternsOverlap says whether some concrete subject matches both NATS-style
// patterns.
func PatternsOverlap(a, b string) (overlap bool) {
	if a == "" || b == "" {
		return
	}
	at := strings.Split(a, ".")
	bt := strings.Split(b, ".")
	for i := 0; ; i++ {
		if i >= len(at) || i >= len(bt) {
			overlap = len(at) == len(bt)
			return
		}
		if at[i] == ">" || bt[i] == ">" {
			overlap = true
			return
		}
		if at[i] != "*" && bt[i] != "*" && at[i] != bt[i] {
			return
		}
	}
}

// RunningServices is each mounted service's instance key and app, the
// paused ones among them, for the dispatcher to hear a service a task's
// grant names (ADR-0411 (proposed) §SD2).
func (inst *Inst) RunningServices() (running map[uint64]app.AppIdT) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	running = make(map[uint64]app.AppIdT, len(inst.services))
	for _, s := range inst.services {
		if (s.row.State == StateRunning || s.row.State == StatePaused) && s.row.InstanceKey != 0 {
			running[s.row.InstanceKey] = s.row.Id
		}
	}
	return
}
