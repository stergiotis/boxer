package servicehost

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
)

// The runs, claims, linger and pause of ADR-0414.

func stateOf(t *testing.T, h *Inst, id app.AppIdT) (s StateE) {
	t.Helper()
	return rowOf(t, h, id).State
}

func eventuallyState(t *testing.T, h *Inst, id app.AppIdT, want StateE) {
	t.Helper()
	require.Eventually(t, func() bool { return stateOf(t, h, id) == want }, 2*time.Second, 2*time.Millisecond,
		"state of %s: want %s", id, want)
}

func (f *fixture) hostWith(t *testing.T, mut func(c *Config)) (h *Inst) {
	t.Helper()
	cfg := Config{Registry: f.reg, Bus: f.bus, Facts: f.facts, RunId: "run-1", Log: zerolog.New(zerolog.NewTestWriter(t)), ShutdownDrain: 2 * time.Second}
	if mut != nil {
		mut(&cfg)
	}
	h = New(cfg)
	return
}

func TestClaim_StartsARunAndTheNextRunHasItsOwnKey(t *testing.T) {
	a := &recorder{manifest: headless("test.a")}
	f := newFixture(t, a)
	h := f.host(t)
	require.NoError(t, h.Start(context.Background(), nil, nil))
	assert.Equal(t, StateNotSelected, stateOf(t, h, "test.a"))

	require.NoError(t, h.StartService("test.a"))
	eventuallyState(t, h, "test.a", StateRunning)
	first := rowOf(t, h, "test.a")
	assert.Equal(t, []string{ClaimAsked}, first.Claims)
	assert.False(t, first.Selected, "a start while the host runs does not make it the boot predicate's")
	assert.Equal(t, uint64(1), first.Runs)
	require.NoError(t, h.StartService("test.a"), "starting a running service is applied, not an error")
	assert.Equal(t, uint64(1), rowOf(t, h, "test.a").Runs)

	require.NoError(t, h.StopService(t.Context(), "test.a", StopReasonRequested))
	stopped := rowOf(t, h, "test.a")
	assert.Equal(t, StateStopped, stopped.State)
	assert.Equal(t, StopReasonRequested, stopped.StopReason)
	assert.Empty(t, stopped.Claims, "a stop drops every claim")
	assert.Equal(t, 0, len(f.bus.Subscriptions()), "the run's bus client is closed")
	require.NoError(t, h.StopService(t.Context(), "test.a", StopReasonRequested), "stopping a stopped service is applied")

	require.NoError(t, h.Claim("test.a", WindowClaim(7)))
	eventuallyState(t, h, "test.a", StateRunning)
	second := rowOf(t, h, "test.a")
	assert.Equal(t, uint64(2), second.Runs)
	assert.NotEqual(t, first.InstanceKey, second.InstanceKey, "a run has a key of its own")
	assert.Equal(t, []string{"window:7"}, second.Claims)
	assert.True(t, second.StoppedAt.IsZero())

	lc := f.facts.Lifecycles()
	require.Len(t, lc, 3)
	assert.Equal(t, first.InstanceKey, lc[0].TileKey)
	assert.Equal(t, factsstore.AppLifecyclePhaseStopped, lc[1].Phase)
	assert.Equal(t, first.InstanceKey, lc[1].TileKey)
	assert.Equal(t, factsstore.AppLifecyclePhaseStarted, lc[2].Phase)
	assert.Equal(t, second.InstanceKey, lc[2].TileKey)
	h.ReapAll(t.Context(), StopReasonShutdown)
}

func TestRelease_TheLastOneStopsAfterTheLinger(t *testing.T) {
	a := &recorder{manifest: headless("test.a")}
	f := newFixture(t, a)
	h := f.hostWith(t, func(c *Config) { c.Linger = 40 * time.Millisecond })
	require.NoError(t, h.Start(context.Background(), nil, nil))
	require.NoError(t, h.Claim("test.a", WindowClaim(1)))
	require.NoError(t, h.Claim("test.a", WindowClaim(2)))
	eventuallyState(t, h, "test.a", StateRunning)

	h.Release("test.a", WindowClaim(1))
	assert.True(t, rowOf(t, h, "test.a").LingerUntil.IsZero(), "another window still claims it")
	h.Release("test.a", WindowClaim(1)) // not held: nothing happens
	h.Release("test.a", WindowClaim(2))
	row := rowOf(t, h, "test.a")
	assert.False(t, row.LingerUntil.IsZero())
	assert.Equal(t, StateRunning, row.State, "it runs through the linger")

	eventuallyState(t, h, "test.a", StateStopped)
	row = rowOf(t, h, "test.a")
	assert.Equal(t, StopReasonIdle, row.StopReason)
	assert.True(t, row.LingerUntil.IsZero())
	assert.Equal(t, int32(1), a.unmountCalls.Load())
}

func TestClaim_DuringTheLingerCancelsTheStop(t *testing.T) {
	a := &recorder{manifest: headless("test.a")}
	f := newFixture(t, a)
	h := f.hostWith(t, func(c *Config) { c.Linger = 60 * time.Millisecond })
	require.NoError(t, h.Start(context.Background(), nil, nil))
	require.NoError(t, h.Claim("test.a", WindowClaim(1)))
	eventuallyState(t, h, "test.a", StateRunning)
	h.Release("test.a", WindowClaim(1))
	require.NoError(t, h.Claim("test.a", WindowClaim(2)))
	assert.True(t, rowOf(t, h, "test.a").LingerUntil.IsZero())
	time.Sleep(150 * time.Millisecond)
	row := rowOf(t, h, "test.a")
	assert.Equal(t, StateRunning, row.State)
	assert.Equal(t, uint64(1), row.Runs)
	assert.Equal(t, int32(0), a.unmountCalls.Load())
	h.ReapAll(t.Context(), StopReasonShutdown)
}

// A boot claim is never released, so the linger does not reach a service
// the predicate selected.
func TestBootClaim_IsNotIdle(t *testing.T) {
	a := &recorder{manifest: headless("test.a")}
	f := newFixture(t, a)
	h := f.hostWith(t, func(c *Config) { c.Linger = 20 * time.Millisecond })
	require.NoError(t, h.Start(context.Background(), []app.AppIdT{"test.a"}, nil))
	require.NoError(t, h.Wait(context.Background()))
	require.NoError(t, h.Claim("test.a", WindowClaim(1)))
	h.Release("test.a", WindowClaim(1))
	time.Sleep(80 * time.Millisecond)
	row := rowOf(t, h, "test.a")
	assert.Equal(t, StateRunning, row.State)
	assert.Equal(t, []string{ClaimBoot}, row.Claims)
	h.ReapAll(t.Context(), StopReasonShutdown)
}

func TestClaim_OnAFailedServiceStartsANewRun(t *testing.T) {
	var failing atomic.Bool
	failing.Store(true)
	m := headless("test.a")
	f := newFixture(t)
	var made []*recorder
	var mu sync.Mutex
	require.NoError(t, f.reg.RegisterFactory(m, func() (app.AppI, error) {
		r := &recorder{manifest: m}
		if failing.Load() {
			r.mountErr = errors.New("no store")
		}
		mu.Lock()
		made = append(made, r)
		mu.Unlock()
		return r, nil
	}))
	h := f.host(t)
	require.NoError(t, h.Start(context.Background(), []app.AppIdT{"test.a"}, nil))
	eventuallyState(t, h, "test.a", StateFailed)
	assert.Equal(t, []string{ClaimBoot}, rowOf(t, h, "test.a").Claims, "the claim outlives the failed run")

	failing.Store(false)
	require.NoError(t, h.StartService("test.a"))
	eventuallyState(t, h, "test.a", StateRunning)
	row := rowOf(t, h, "test.a")
	assert.Equal(t, uint64(2), row.Runs)
	assert.Empty(t, row.LastError, "the latest run's error, and it has none")
	mu.Lock()
	assert.Len(t, made, 2, "each run mounts a fresh instance")
	mu.Unlock()
	h.ReapAll(t.Context(), StopReasonShutdown)
}

func TestDenied_NothingStartsIt(t *testing.T) {
	a := &recorder{manifest: headless("test.a")}
	b := &recorder{manifest: headless("test.b")}
	f := newFixture(t, a, b)
	h := f.hostWith(t, func(c *Config) { c.Denied = []app.AppIdT{"test.a"} })
	require.NoError(t, h.Start(context.Background(), []app.AppIdT{"test.a", "test.b"}, nil))
	require.NoError(t, h.Wait(context.Background()))

	row := rowOf(t, h, "test.a")
	assert.True(t, row.Denied)
	assert.True(t, row.Selected, "the row still says the predicate selected it")
	assert.Equal(t, StateNotSelected, row.State)
	assert.Empty(t, row.Claims)
	assert.Nil(t, a.mountCtx)
	assert.Equal(t, StateRunning, stateOf(t, h, "test.b"))
	assert.False(t, rowOf(t, h, "test.b").Denied)

	for _, claim := range []string{ClaimAsked, WindowClaim(3)} {
		err := h.Claim("test.a", claim)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "deny predicate")
	}
	assert.Empty(t, rowOf(t, h, "test.a").Claims)
	h.ReapAll(t.Context(), StopReasonShutdown)
}

func TestClaim_Refusals(t *testing.T) {
	a := &recorder{manifest: headless("test.a")}
	b := &recorder{manifest: headless("test.b")}
	f := newFixture(t, a, b)
	h := f.host(t)
	require.Error(t, h.Claim("test.a", ClaimAsked), "before Start")
	f.reg.LimitLaunches([]app.AppIdT{"test.b"})
	require.NoError(t, h.Start(context.Background(), nil, nil))

	err := h.Claim("test.a", ClaimAsked)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "launch limit")
	require.Error(t, h.Claim("test.windowed", ClaimAsked), "a windowed app is not a service")
	require.Error(t, h.Claim("test.absent", ClaimAsked))
	require.Error(t, h.Claim("test.b", ""))
	require.NoError(t, h.Claim("test.b", ClaimAsked))
	eventuallyState(t, h, "test.b", StateRunning)

	h.ReapAll(t.Context(), StopReasonShutdown)
	err = h.Claim("test.b", ClaimAsked)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "shutting down")
	assert.Equal(t, uint64(1), rowOf(t, h, "test.b").Runs)
}

// A claim taken while the run is on its closing edge starts the next run
// once that one has unloaded, never beside it.
func TestClaim_WhileStoppingStartsAfterTheUnload(t *testing.T) {
	m := headless("test.a")
	f := newFixture(t)
	release := make(chan struct{})
	var n atomic.Int32
	require.NoError(t, f.reg.RegisterFactory(m, func() (app.AppI, error) {
		r := &recorder{manifest: m}
		if n.Add(1) == 1 {
			r.tail, r.release = true, release
		}
		return r, nil
	}))
	h := f.host(t)
	require.NoError(t, h.Start(context.Background(), nil, nil))
	require.NoError(t, h.StartService("test.a"))
	eventuallyState(t, h, "test.a", StateRunning)

	done := make(chan struct{})
	go func() { _ = h.StopService(t.Context(), "test.a", StopReasonRequested); close(done) }()
	eventuallyState(t, h, "test.a", StateStopping)
	require.NoError(t, h.Claim("test.a", WindowClaim(1)))
	time.Sleep(30 * time.Millisecond)
	assert.Equal(t, StateStopping, stateOf(t, h, "test.a"), "the first run still drains")
	assert.Equal(t, int32(1), n.Load(), "no second instance beside the first")

	close(release)
	<-done
	eventuallyState(t, h, "test.a", StateRunning)
	row := rowOf(t, h, "test.a")
	assert.Equal(t, uint64(2), row.Runs)
	assert.Equal(t, []string{"window:1"}, row.Claims)
	h.ReapAll(t.Context(), StopReasonShutdown)
}

// pausable is a recorder whose app stops its work when asked.
type pausable struct {
	recorder
	mu     sync.Mutex
	paused []bool
}

func (inst *pausable) SetPaused(paused bool) {
	inst.mu.Lock()
	inst.paused = append(inst.paused, paused)
	inst.mu.Unlock()
}

func (inst *pausable) seen() (out []bool) {
	inst.mu.Lock()
	out = append(out, inst.paused...)
	inst.mu.Unlock()
	return
}

func TestPause_AsksTheAppAndKeepsTheRun(t *testing.T) {
	m := headless("test.p")
	p := &pausable{recorder: recorder{manifest: m}}
	plain := &recorder{manifest: headless("test.plain")}
	f := newFixture(t, plain)
	require.NoError(t, f.reg.RegisterFactory(m, func() (app.AppI, error) { return p, nil }))
	h := f.hostWith(t, func(c *Config) { c.Linger = 30 * time.Millisecond })
	require.NoError(t, h.Start(context.Background(), []app.AppIdT{"test.p", "test.plain"}, nil))
	require.NoError(t, h.Wait(context.Background()))

	assert.ErrorIs(t, h.Pause(t.Context(), "test.plain", "test"), ErrNotPausable)
	assert.Equal(t, StateRunning, stateOf(t, h, "test.plain"))
	require.NoError(t, h.Resume(t.Context(), "test.p", "test"), "resuming a running service is applied")
	assert.Empty(t, p.seen(), "and the app is not told")

	require.NoError(t, h.Pause(t.Context(), "test.p", "app-center"))
	row := rowOf(t, h, "test.p")
	assert.Equal(t, StatePaused, row.State)
	assert.False(t, row.PausedSince.IsZero())
	assert.Equal(t, []bool{true}, p.seen())
	require.NoError(t, h.Pause(t.Context(), "test.p", "app-center"), "pausing a paused service is applied")
	assert.Equal(t, []bool{true}, p.seen(), "and the app is not told twice")
	assert.Equal(t, 2, h.Running(), "a paused service is still mounted")
	assert.Contains(t, h.RunningServices(), row.InstanceKey)

	// A claim is kept and does not resume it.
	require.NoError(t, h.Claim("test.p", WindowClaim(1)))
	assert.Equal(t, StatePaused, stateOf(t, h, "test.p"))
	assert.Equal(t, []bool{true}, p.seen())

	require.NoError(t, h.Resume(t.Context(), "test.p", "app-center"))
	row = rowOf(t, h, "test.p")
	assert.Equal(t, StateRunning, row.State)
	assert.True(t, row.PausedSince.IsZero())
	assert.Equal(t, []bool{true, false}, p.seen())
	assert.Equal(t, uint64(1), row.Runs, "the run was kept")

	var phases []factsstore.AppLifecyclePhaseE
	for _, lc := range f.facts.Lifecycles() {
		if lc.AppId == "test.p" {
			phases = append(phases, lc.Phase)
			if lc.Phase == factsstore.AppLifecyclePhasePaused {
				assert.Equal(t, "app-center", lc.StopReason)
			}
		}
	}
	assert.Equal(t, []factsstore.AppLifecyclePhaseE{factsstore.AppLifecyclePhaseStarted, factsstore.AppLifecyclePhasePaused, factsstore.AppLifecyclePhaseResumed}, phases)

	// A paused service is stopped like a running one.
	require.NoError(t, h.Pause(t.Context(), "test.p", "app-center"))
	require.NoError(t, h.StopService(t.Context(), "test.p", StopReasonRequested))
	row = rowOf(t, h, "test.p")
	assert.Equal(t, StateStopped, row.State)
	assert.True(t, row.PausedSince.IsZero())
	require.Error(t, h.Pause(t.Context(), "test.p", "app-center"), "a stopped service is not paused")
	h.ReapAll(t.Context(), StopReasonShutdown)
}

func TestAudit_HearsEveryEdge(t *testing.T) {
	m := headless("test.p")
	p := &pausable{recorder: recorder{manifest: m}}
	f := newFixture(t)
	require.NoError(t, f.reg.RegisterFactory(m, func() (app.AppI, error) { return p, nil }))
	var mu sync.Mutex
	var evs []Event
	h := f.hostWith(t, func(c *Config) {
		c.Audit = func(ev Event) { mu.Lock(); evs = append(evs, ev); mu.Unlock() }
	})
	require.NoError(t, h.Start(context.Background(), nil, nil))
	require.NoError(t, h.Claim("test.p", WindowClaim(4)))
	eventuallyState(t, h, "test.p", StateRunning)
	require.NoError(t, h.Pause(t.Context(), "test.p", "app-center"))
	require.NoError(t, h.Resume(t.Context(), "test.p", "app-center"))
	require.NoError(t, h.StopService(t.Context(), "test.p", StopReasonRequested))

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, evs, 4)
	key := evs[0].InstanceKey
	assert.NotZero(t, key)
	want := []struct{ action, cause string }{
		{EventStart, "window:4"}, {EventPause, "app-center"}, {EventResume, "app-center"}, {EventStop, StopReasonRequested},
	}
	for i, w := range want {
		assert.Equal(t, w.action, evs[i].Action)
		assert.Equal(t, w.cause, evs[i].Cause)
		assert.Equal(t, key, evs[i].InstanceKey)
		assert.Equal(t, app.AppIdT("test.p"), evs[i].AppId)
	}
}

// The reap ends runs started after boot too, latest first, and a linger
// that was due does not fire into the shutdown.
func TestReapAll_EndsLaterRunsAndCancelsLingers(t *testing.T) {
	a := &recorder{manifest: headless("test.a")}
	b := &recorder{manifest: headless("test.b")}
	f := newFixture(t, a, b)
	h := f.hostWith(t, func(c *Config) { c.Linger = 30 * time.Millisecond })
	require.NoError(t, h.Start(context.Background(), []app.AppIdT{"test.a"}, nil))
	require.NoError(t, h.Wait(context.Background()))
	require.NoError(t, h.Claim("test.b", WindowClaim(1)))
	eventuallyState(t, h, "test.b", StateRunning)
	h.Release("test.b", WindowClaim(1))

	h.ReapAll(t.Context(), StopReasonShutdown)
	for _, id := range []app.AppIdT{"test.a", "test.b"} {
		row := rowOf(t, h, id)
		assert.Equal(t, StateStopped, row.State)
		assert.Equal(t, StopReasonShutdown, row.StopReason, "the reap's reason, not the linger's")
	}
	time.Sleep(60 * time.Millisecond)
	assert.Equal(t, int32(1), b.unmountCalls.Load())
	lc := f.facts.Lifecycles()
	require.Len(t, lc, 4)
	assert.Equal(t, app.AppIdT("test.b"), lc[2].AppId, "the later run is reaped first")
	assert.Equal(t, app.AppIdT("test.a"), lc[3].AppId)
}
