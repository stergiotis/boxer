package appcenter

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/servicehost"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

const (
	svcTick = "github.com/example/tick"
	svcMute = "github.com/example/mute"
)

// fakeServices is a service host of two services: tick, which can pause,
// and mute, which cannot. A stop blocks until release is closed, as a real
// one blocks through the drain.
type fakeServices struct {
	mu       sync.Mutex
	state    map[string]string
	lastErr  map[string]string
	calls    []string
	startErr error
	stopErr  error
	release  chan struct{}
}

func newFakeServices() *fakeServices {
	return &fakeServices{state: map[string]string{svcTick: "not_selected", svcMute: "not_selected"}, lastErr: map[string]string{}}
}

func (inst *fakeServices) set(id string, state string) {
	inst.mu.Lock()
	inst.state[id] = state
	inst.mu.Unlock()
}

func (inst *fakeServices) called() []string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return append([]string(nil), inst.calls...)
}

func (inst *fakeServices) StartService(id app.AppIdT) error {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.calls = append(inst.calls, "start "+string(id))
	if inst.startErr != nil {
		return inst.startErr
	}
	if s := inst.state[string(id)]; s != svcRunning && s != svcPaused {
		inst.state[string(id)] = svcStarting
	}
	return nil
}

func (inst *fakeServices) StopService(ctx context.Context, id app.AppIdT, reason string) error {
	inst.mu.Lock()
	inst.calls = append(inst.calls, "stop "+string(id)+" "+reason)
	release, err := inst.release, inst.stopErr
	inst.mu.Unlock()
	if release != nil {
		<-release
	}
	if err == nil {
		inst.set(string(id), "stopped")
	}
	return err
}

func (inst *fakeServices) Pause(ctx context.Context, id app.AppIdT, from string) error {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.calls = append(inst.calls, "pause "+string(id)+" "+from)
	inst.state[string(id)] = svcPaused
	return nil
}

func (inst *fakeServices) Resume(ctx context.Context, id app.AppIdT, from string) error {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.calls = append(inst.calls, "resume "+string(id)+" "+from)
	inst.state[string(id)] = svcRunning
	return nil
}

func (inst *fakeServices) ServiceState(id app.AppIdT) (state string, pausable bool, lastError string, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	state, ok = inst.state[string(id)]
	return state, id == svcTick, inst.lastErr[string(id)], ok
}

// servicesFixture is an app center wired to a fake service host for the
// test's length.
func servicesFixture(t *testing.T) (inst *App, h *fakeServices) {
	t.Helper()
	inst = opsFixture(t)
	h = newFakeServices()
	SetServices(h)
	t.Cleanup(func() { SetServices(nil) })
	return
}

// keyed applies a command as a caller that waits on its settle.
func keyed(t *testing.T, inst *App, key string, name string, id string) (call app.OperationCall, err error) {
	t.Helper()
	call = app.OperationCall{Writer: "task:t1", Key: key, OnBehalfOf: &app.OnBehalfOf{}}
	args, encErr := buscodec.Encode(ServiceArgs{AppId: id})
	require.NoError(t, encErr)
	_, err = inst.Operations().ApplyCommand(call, name, args)
	return
}

func settled(t *testing.T, inst *App, call app.OperationCall) (done bool, err error) {
	t.Helper()
	done, err = inst.serviceSettled(call)
	return
}

// The interface names the service host's methods; the runtime's satisfies
// it, so host boot can hand it over as it is.
var _ ServicesHostI = (*servicehost.Inst)(nil)

func TestServiceCommandsAreConsequentialAndOpenToAgents(t *testing.T) {
	require.NoError(t, manifest.Operations.Validate())
	for _, name := range []string{opStartService, opStopService, opPauseService, opResumeService} {
		spec, found := manifest.Operations.Lookup(name)
		require.True(t, found, name)
		assert.Equal(t, app.OperationClassCommand, spec.Class, name)
		assert.Equal(t, app.OperationEffectConsequential, spec.Effect, name)
		assert.True(t, spec.Agents, name)
		assert.True(t, spec.Async, name)
		assert.NotEmpty(t, spec.Gesture, name)
	}
}

func TestServiceCommandsAreRefusedWithoutAHost(t *testing.T) {
	inst := opsFixture(t)
	SetServices(nil)
	err := command(t, inst, opStartService, ServiceArgs{AppId: svcTick})
	require.NotNil(t, refusal(err))
	assert.Contains(t, refusal(err).Reason, "wired no service host")
}

func TestServiceCommandsRefuseAnUnknownService(t *testing.T) {
	inst, h := servicesFixture(t)
	for _, name := range []string{opStartService, opStopService, opPauseService, opResumeService} {
		err := command(t, inst, name, ServiceArgs{AppId: "github.com/example/absent"})
		require.NotNil(t, refusal(err), name)
	}
	assert.Empty(t, h.called())
}

func TestStartServiceSettlesWhenTheMountReturns(t *testing.T) {
	inst, h := servicesFixture(t)
	call, err := keyed(t, inst, "k1", opStartService, svcTick)
	require.NoError(t, err)
	assert.Equal(t, []string{"start " + svcTick}, h.called())

	done, err := settled(t, inst, call)
	require.NoError(t, err)
	assert.False(t, done, "the run is still mounting")

	h.set(svcTick, svcRunning)
	done, err = settled(t, inst, call)
	require.NoError(t, err)
	assert.True(t, done)
}

func TestStartServiceFailsWithTheMountError(t *testing.T) {
	inst, h := servicesFixture(t)
	call, err := keyed(t, inst, "k1", opStartService, svcTick)
	require.NoError(t, err)
	h.mu.Lock()
	h.state[svcTick], h.lastErr[svcTick] = svcFailed, "no port"
	h.mu.Unlock()
	done, err := settled(t, inst, call)
	assert.True(t, done)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no port")
}

func TestStartServiceRefusalCarriesTheHostsReason(t *testing.T) {
	inst, h := servicesFixture(t)
	h.startErr = errors.New("the deny predicate names it")
	err := command(t, inst, opStartService, ServiceArgs{AppId: svcTick})
	require.NotNil(t, refusal(err))
	assert.Contains(t, refusal(err).Reason, "deny predicate")
}

func TestStopServiceRunsOffTheCallAndSettles(t *testing.T) {
	inst, h := servicesFixture(t)
	h.set(svcTick, svcRunning)
	h.release = make(chan struct{})

	call, err := keyed(t, inst, "k1", opStopService, svcTick)
	require.NoError(t, err, "the command returns while the service still unmounts")
	done, err := settled(t, inst, call)
	require.NoError(t, err)
	assert.False(t, done)

	// A second change of the same service waits for the first.
	busy := command(t, inst, opPauseService, ServiceArgs{AppId: svcTick})
	require.NotNil(t, refusal(busy))
	assert.Equal(t, serviceBusyReason, refusal(busy).Reason)

	close(h.release)
	require.Eventually(t, func() bool {
		done, err = settled(t, inst, call)
		return done
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, []string{"stop " + svcTick + " " + serviceStopReason}, h.called())
}

func TestStopServiceFailureReachesTheCallerAndThePersonsNote(t *testing.T) {
	inst, h := servicesFixture(t)
	h.set(svcTick, svcRunning)
	h.stopErr = errors.New("drain timed out")

	call, err := keyed(t, inst, "k1", opStopService, svcTick)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		var done bool
		done, err = settled(t, inst, call)
		return done
	}, 5*time.Second, 5*time.Millisecond)
	require.Error(t, err)
	inst.svc.mu.Lock()
	assert.Empty(t, inst.svc.note, "a task's failure goes back through its call, not onto the tab")
	inst.svc.mu.Unlock()

	inst.serviceGesture(opStopService, svcTick)
	require.Eventually(t, func() bool {
		inst.svc.mu.Lock()
		defer inst.svc.mu.Unlock()
		return inst.svc.note != ""
	}, 5*time.Second, 5*time.Millisecond)
	inst.svc.mu.Lock()
	assert.Contains(t, inst.svc.note, "drain timed out")
	inst.svc.mu.Unlock()
}

func TestPauseAndResumeAreSetNeverToggle(t *testing.T) {
	inst, h := servicesFixture(t)

	err := command(t, inst, opPauseService, ServiceArgs{AppId: svcTick})
	require.NotNil(t, refusal(err), "a service that does not run is not paused")

	h.set(svcTick, svcRunning)
	h.set(svcMute, svcRunning)
	err = command(t, inst, opPauseService, ServiceArgs{AppId: svcMute})
	require.NotNil(t, refusal(err))
	assert.Equal(t, notPausableReason, refusal(err).Reason)

	call, err := keyed(t, inst, "k1", opPauseService, svcTick)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		done, _ := settled(t, inst, call)
		return done
	}, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{"pause " + svcTick + " " + servicePauseFrom}, h.called())

	// Asked again, it is applied and the service is not told twice.
	call, err = keyed(t, inst, "k2", opPauseService, svcTick)
	require.NoError(t, err)
	done, err := settled(t, inst, call)
	require.NoError(t, err)
	assert.True(t, done)
	assert.Len(t, h.called(), 1)

	call, err = keyed(t, inst, "k3", opResumeService, svcTick)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		done, _ := settled(t, inst, call)
		return done
	}, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, "resume "+svcTick+" "+servicePauseFrom, h.called()[1])

	require.NoError(t, command(t, inst, opResumeService, ServiceArgs{AppId: svcTick}), "resuming a running service is applied")
	assert.Len(t, h.called(), 2)
}

func servicesFixtureCols() serviceCols {
	return serviceCols{
		Id:          []string{svcTick, svcMute, "github.com/example/down", "github.com/example/kept"},
		State:       []string{svcRunning, svcPaused, "not_selected", "stopped"},
		Denied:      []bool{false, false, true, false},
		Pausable:    []bool{true, false, false, false},
		Claims:      [][]string{{"boot", "window:2"}, {"asked"}, nil, nil},
		Runs:        []uint64{1, 2, 0, 1},
		StartedAt:   []string{"2026-10-29T10:00:00Z", "2026-10-29T10:00:00Z", "", "2026-10-29T09:00:00Z"},
		StoppedAt:   []string{"", "", "", "2026-10-29T09:30:00Z"},
		StopReason:  []string{"", "", "", "idle"},
		LastError:   []string{"", "", "", ""},
		LingerUntil: []string{"", "", "", ""},
		PausedSince: []string{"", "2026-10-29T10:05:00Z", "", ""},
	}
}

func TestServiceTargetsFollowTheState(t *testing.T) {
	inst := opsFixture(t)
	cols := servicesFixtureCols()
	v := &runningView{services: assembleServices(&cols)}
	start, stop, pause, resume := inst.serviceTargets(v, []int64{0, 1, 2, 3})
	assert.Equal(t, []string{"github.com/example/kept"}, start, "a denied service is never offered a start")
	assert.Equal(t, []string{svcTick, svcMute}, stop)
	assert.Equal(t, []string{svcTick}, pause)
	assert.Equal(t, []string{svcMute}, resume)

	inst.svc.inflight = map[string]*serviceAct{svcTick: {op: opStopService, id: svcTick}}
	_, stop, pause, _ = inst.serviceTargets(v, []int64{0, 1, 2, 3})
	assert.Equal(t, []string{svcMute}, stop, "a service with a change under way is offered none")
	assert.Empty(t, pause)
}

func TestServiceRowsReadAndFilter(t *testing.T) {
	cols := servicesFixtureCols()
	rows := assembleServices(&cols)
	require.Len(t, rows, 4)
	assert.Equal(t, "denied", serviceStateText(&rows[2]))
	assert.Equal(t, "not started", serviceStateText(&serviceRow{state: "not_selected"}))
	assert.Equal(t, "running", serviceStateText(&rows[0]))

	assert.True(t, serviceMatches(&rows[0], "window:2"))
	assert.True(t, serviceMatches(&rows[2], "denied"))
	assert.False(t, serviceMatches(&rows[3], "tick"))

	now := time.Date(2026, 10, 29, 10, 10, 0, 0, time.UTC)
	cx := &cellCtx{now: now}
	assert.Equal(t, "boot, window:2", claimsText(&rows[0], cx))
	assert.Equal(t, "—", claimsText(&rows[3], cx))
	idle := serviceRow{state: svcRunning, lingerUntil: "2026-10-29T10:10:40Z"}
	assert.Equal(t, "none; stops in 40s", claimsText(&idle, cx))

	// The Stop confirmation names the open windows that lose the service.
	w, f, tk := runningFixture()
	v := assembleRunning(&w, &f, &tk)
	v.services = rows
	assert.Equal(t, "tick (needed by Chat)", armedServiceNames(&v, []string{svcTick}))
	rec := gridRecord(serviceColumns, rows, cx)
	defer rec.Release()
	assert.EqualValues(t, 4, rec.NumRows())
	assert.EqualValues(t, len(serviceColumns), rec.NumCols())
}

func TestRefreshReadsServicesWithTheRunningTab(t *testing.T) {
	cols := servicesFixtureCols()
	fx := &fixtureReader{answers: map[string]func(dst any){
		tableServices: func(dst any) { *dst.(*serviceCols) = cols },
	}}
	inst := newApp()
	inst.reader = fx
	inst.appCtx, inst.cancelApp = context.WithCancel(context.Background())
	t.Cleanup(inst.cancelApp)
	inst.setView(viewRunning)
	inst.refresh()
	assert.Len(t, inst.snapshot().running.view.services, 4)

	// A host that serves no services table shows none, and the windows stay.
	fx.refused = map[string]bool{tableServices: true}
	inst.refresh()
	rn := inst.snapshot().running
	assert.Equal(t, lensStateRefused, rn.services.state)
	assert.Empty(t, rn.view.services)
	assert.Equal(t, lensStateOk, rn.windows.state)
}
