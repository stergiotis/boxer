package windowhost

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/kindcheck"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/observability/ph"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// panickyApp panics in whichever of its calls the test asks for.
type panickyApp struct {
	manifest         app.Manifest
	mountPanics      bool
	mountDrawsBefore bool
	framePanics      bool
	frameDirtyStream bool
	unmountPanics    bool
	frameCalls       int
	unmountCalls     int
	pausedCalls      []bool
	composeCalls     int
	composeBytes     []byte
	lastLaunchReason app.LaunchReasonE
	lastLaunchConfig []byte
}

func (inst *panickyApp) Manifest() (m app.Manifest) { return inst.manifest }
func (inst *panickyApp) Mount(mc app.MountContextI) (err error) {
	inst.lastLaunchReason = mc.LaunchReason()
	inst.lastLaunchConfig = mc.LaunchConfig()
	if inst.mountDrawsBefore {
		c.Horizontal().Send()
		c.Label("Mount before panic").Send()
		mc.Ids().PushIdToStack(0xbeef)
		if f := typed.GetCurrentFffiVar(); f != nil {
			f.BeginCapture(new(bytes.Buffer), binary.LittleEndian)
		}
	}
	if inst.mountPanics {
		panic("mount boom")
	}
	return
}
func (inst *panickyApp) Frame(fc app.FrameContextI) (err error) {
	inst.frameCalls++
	if inst.frameDirtyStream {
		// Deliberately leave an unclosed Horizontal, an unclosed capture, a
		// pushed id, an unconsumed PrepareStr, and a staged databinding.
		c.Horizontal().Send()
		c.Label("Doomed window body").Send()
		var dummy bool
		c.CurrentApplicationState.StateManager.AddR10Databinding(0x999999, &dummy)
		fc.Ids().PushIdToStack(0xcafe)
		fc.Ids().PrepareStr("unconsumed")
		if f := typed.GetCurrentFffiVar(); f != nil {
			f.BeginCapture(new(bytes.Buffer), binary.LittleEndian)
		}
	} else {
		c.Label("Healthy window body").Send()
	}
	if inst.framePanics {
		panic("frame boom")
	}
	return
}
func (inst *panickyApp) Unmount(app.MountContextI) (err error) {
	inst.unmountCalls++
	if inst.unmountPanics {
		panic("unmount boom")
	}
	return
}
func (inst *panickyApp) SetPaused(paused bool) {
	inst.pausedCalls = append(inst.pausedCalls, paused)
}
func (inst *panickyApp) ComposeWorkingset() ([]byte, bool, error) {
	inst.composeCalls++
	return inst.composeBytes, len(inst.composeBytes) > 0, nil
}

type panickyMenuApp struct {
	panickyApp
}

func (inst *panickyMenuApp) RenderMenus(fc app.FrameContextI) {
	c.Horizontal().Send()
	fc.Ids().PrepareStr("menu-unconsumed")
	panic("menu boom")
}

func openPanicky(t *testing.T, h *Inst) (w *window) {
	t.Helper()
	_, err := h.Open("test.panicky")
	require.NoError(t, err)
	h.mu.Lock()
	w = h.windows[len(h.windows)-1]
	h.mu.Unlock()
	return
}

// A Mount that panics before drawing anything is a failed Mount: the stream
// is as balanced as before the call, so the window can show the error.
func TestMountPanicBeforeDrawingIsAFailedMount(t *testing.T) {
	t.Cleanup(egui2test.Install())
	reg := app.NewRegistry()
	a := &panickyApp{manifest: mkManifest("test.panicky"), mountPanics: true}
	require.NoError(t, reg.Register(a))
	var logged strings.Builder
	h := NewInst(t.Context(), reg, zerolog.New(&logged))
	w := openPanicky(t, h)
	var err error
	assert.NotPanics(t, func() { err = mountGuarded(w, c.NewWidgetIdStack(), h.logger) })
	assert.ErrorIs(t, err, ph.ErrPanic)
	assert.Contains(t, logged.String(), "test.panicky")
}

// Even when Mount drew widgets, opened containers, pushed ids, and opened a
// deferred-block capture before panicking, RunIsolated rolls everything back
// cleanly into a failed mount instead of crashing the host.
func TestMountPanicAfterDrawingRollsBackCleanly(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	reg := app.NewRegistry()
	a := &panickyApp{manifest: mkManifest("test.panicky"), mountPanics: true, mountDrawsBefore: true}
	require.NoError(t, reg.Register(a))
	var logged strings.Builder
	h := NewInst(t.Context(), reg, zerolog.New(&logged))
	w := openPanicky(t, h)
	hostIds := c.NewWidgetIdStack()

	var err error
	assert.NotPanics(t, func() { err = mountGuarded(w, hostIds, h.logger) })
	assert.ErrorIs(t, err, ph.ErrPanic)
	assert.Empty(t, take(), "staged Mount wire bytes must be rolled back on panic")
	assert.Equal(t, 0, w.appIds.Depth())
	assert.Equal(t, 0, typed.GetCurrentFffiVar().CaptureDepth())
	assert.Contains(t, logged.String(), "Mount panicked")
}

// A mid-Frame panic rolls back unbalanced containers, leaked captures, id
// stacks, seenIds, and databindings; transitions the window to its fault card
// in the same frame; notifies PausableAppI; and leaves sibling windows running.
func TestFramePanicIsIsolatedAndSiblingContinues(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	defer func() { _ = c.OnIdViolation(prev) }()

	reg := app.NewRegistry()
	bad := &panickyApp{
		manifest:         mkManifest("test.panicky"),
		framePanics:      true,
		frameDirtyStream: true,
	}
	good := &panickyApp{manifest: mkManifest("test.good")}
	require.NoError(t, reg.Register(bad))
	require.NoError(t, reg.Register(good))

	var logged strings.Builder
	h := NewInst(t.Context(), reg, zerolog.New(&logged))
	badKey, err := h.Open("test.panicky")
	require.NoError(t, err)
	goodKey, err := h.Open("test.good")
	require.NoError(t, err)

	ids := c.NewWidgetIdStack()
	require.NotPanics(t, func() { require.NoError(t, h.Frame(ids)) })

	stream := take()
	assert.Empty(t, violations, "fallback UI after rollback must trigger zero id violations")
	assert.Equal(t, 0, typed.GetCurrentFffiVar().CaptureDepth())
	assert.False(t, typed.GetCurrentFffiVar().IsStaging())
	assert.Equal(t, 0, ids.Depth())

	// The panicking app's doomed payload never reached the wire, while the
	// fault card and the healthy sibling window both rendered cleanly.
	assert.NotContains(t, string(stream), "Doomed window body")
	assert.Contains(t, string(stream), "Window crashed")
	assert.Contains(t, string(stream), "frame boom")
	assert.Contains(t, string(stream), "Healthy window body")

	// Balanced window scopes: 2 windows opened, and every Begin/End in the
	// stream is balanced (no leaked Horizontal from the panicking app).
	wins, err := egui2test.CountOpcode(stream, c.FuncProcIdWindow)
	require.NoError(t, err)
	assert.Equal(t, 2, wins)

	// Fault state is reported via FaultedSince and WindowInfos; PausableAppI
	// heard SetPaused(true), and Pause/Resume are refused while faulted.
	assert.False(t, h.FaultedSince(badKey).IsZero())
	assert.True(t, h.FaultedSince(goodKey).IsZero())
	assert.Equal(t, []bool{true}, bad.pausedCalls)
	assert.False(t, h.Pause(badKey, PauseFromWindow))
	assert.False(t, h.Resume(badKey, PauseFromWindow))
	assert.Contains(t, logged.String(), "window isolated")
	assert.Contains(t, logged.String(), "test.panicky")

	infos := h.WindowInfos()
	require.Len(t, infos, 2)
	assert.False(t, infos[0].FaultedSince.IsZero())
	assert.Equal(t, "frame boom", infos[0].FaultReason)
	assert.True(t, infos[1].FaultedSince.IsZero())

	// Subsequent frame does NOT re-call the panicking app's Frame, while the
	// healthy sibling keeps rendering and bad stays mounted until closed.
	c.CurrentApplicationState.StateManager.ScriptReset()
	ids.Reset()
	require.NotPanics(t, func() { require.NoError(t, h.Frame(ids)) })
	assert.Equal(t, 1, bad.frameCalls, "faulted app must not be framed again")
	assert.Equal(t, 2, good.frameCalls, "sibling window must continue framing")
	assert.Equal(t, 0, bad.unmountCalls, "crashed instance stays mounted until Close or Reload")

	// Closing the faulted window unmounts it cleanly.
	h.Close(badKey, "")
	c.CurrentApplicationState.StateManager.ScriptReset()
	ids.Reset()
	require.NoError(t, h.Frame(ids))
	assert.Equal(t, 1, bad.unmountCalls)
}

// A panic inside MenuBarAppI.RenderMenus rolls back cleanly and isolates the window.
func TestMenuBarPanicIsIsolated(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	reg := app.NewRegistry()
	bad := &panickyMenuApp{panickyApp: panickyApp{manifest: mkManifest("test.badmenu")}}
	require.NoError(t, reg.Register(bad))

	h := NewInst(t.Context(), reg, zerolog.Nop())
	key, err := h.Open("test.badmenu")
	require.NoError(t, err)

	ids := c.NewWidgetIdStack()
	require.NotPanics(t, func() { require.NoError(t, h.Frame(ids)) })
	assert.False(t, h.FaultedSince(key).IsZero())
	assert.Equal(t, 0, bad.frameCalls)
	stream := take()
	assert.Contains(t, string(stream), "Window crashed")
	assert.Contains(t, string(stream), "menu boom")
}

// A faulted window skips workingset persistence on close/shutdown and records
// "frame-panic" as its default StopReason.
func TestFaultedWindowSkipsWorkingsetSaveAndUsesFramePanicStopReason(t *testing.T) {
	_, reset := egui2test.InstallRecording()
	defer reset()

	reg := app.NewRegistry()
	m := mkManifest("test.ws-panicky")
	m.Workingset = true
	m.LaunchKind = "test.ws.v1"
	bad := &panickyApp{
		manifest:     m,
		framePanics:  true,
		composeBytes: []byte{0xa0},
	}
	require.NoError(t, reg.RegisterFactory(m, func() (app.AppI, error) { return bad, nil }))

	h := NewInst(t.Context(), reg, zerolog.Nop())
	stores := attachStores(h)

	key, err := h.Open("test.ws-panicky")
	require.NoError(t, err)
	require.NoError(t, h.Frame(c.NewWidgetIdStack()))
	require.False(t, h.FaultedSince(key).IsZero())

	// Close without explicit reason -> defaultStopReason uses "frame-panic" and
	// saveWorkingset is skipped completely.
	h.Close(key, "")
	c.CurrentApplicationState.StateManager.ScriptReset()
	require.NoError(t, h.Frame(c.NewWidgetIdStack()))

	assert.Equal(t, 0, bad.composeCalls, "ComposeWorkingset must not run for a faulted window")
	assert.Empty(t, stores.Workingsets(), "workingset must not be written for a faulted window")
	assert.Equal(t, 1, bad.unmountCalls)

	rows := stores.Lifecycles()
	var stopped *factsstore.AppLifecycleRow
	for i := range rows {
		if rows[i].Phase == factsstore.AppLifecyclePhaseStopped {
			stopped = &rows[i]
		}
	}
	require.NotNil(t, stopped)
	assert.Equal(t, "frame-panic", stopped.StopReason)
}

// ReloadFaulted opens a fresh factory instance preserving floating placement
// and closes the faulted window, while refusing singleton registrations.
func TestReloadFaultedFactoryVsSingleton(t *testing.T) {
	_, reset := egui2test.InstallRecording()
	defer reset()

	reg := app.NewRegistry()
	var created []*panickyApp
	fm := mkManifest("test.factory")
	require.NoError(t, reg.RegisterFactory(fm, func() (app.AppI, error) {
		inst := &panickyApp{manifest: fm, framePanics: len(created) == 0}
		created = append(created, inst)
		return inst, nil
	}))
	sm := mkManifest("test.single")
	single := &panickyApp{manifest: sm, framePanics: true}
	require.NoError(t, reg.Register(single))

	h := NewInst(t.Context(), reg, zerolog.Nop())
	fKey, err := h.Open("test.factory")
	require.NoError(t, err)
	sKey1, err := h.Open("test.single")
	require.NoError(t, err)
	sKey2, err := h.Open("test.single")
	require.NoError(t, err)

	require.NoError(t, h.Frame(c.NewWidgetIdStack()))
	require.False(t, h.FaultedSince(fKey).IsZero())
	// Singleton fault propagates to both windows sharing the same AppI instance.
	require.False(t, h.FaultedSince(sKey1).IsZero())
	require.False(t, h.FaultedSince(sKey2).IsZero())
	assert.Equal(t, 1, single.frameCalls, "second window over faulted singleton must not call Frame")

	// Simulate R27 geometry reported from the client for the factory window.
	h.mu.Lock()
	h.windows[0].geom = WindowGeom{Shown: true, Rect: Rect{MinX: 120, MinY: 80, MaxX: 620, MaxY: 480}}
	h.mu.Unlock()

	// Singleton reload is refused.
	_, err = h.ReloadFaulted(sKey1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "singleton")

	// Factory reload opens a fresh instance, queues placement, and marks old closed.
	newKey, err := h.ReloadFaulted(fKey)
	require.NoError(t, err)
	assert.NotEqual(t, fKey, newKey)

	h.mu.Lock()
	placedRect, hasPlace := h.pendingPlaces[newKey]
	h.mu.Unlock()
	assert.True(t, hasPlace)
	assert.Equal(t, Rect{MinX: 120, MinY: 80, MaxX: 620, MaxY: 480}, placedRect)

	// Next Frame reaps old faulted window and runs the fresh healthy instance.
	c.CurrentApplicationState.StateManager.ScriptReset()
	require.NoError(t, h.Frame(c.NewWidgetIdStack()))
	require.Len(t, created, 2)
	assert.Equal(t, 1, created[0].unmountCalls)
	assert.Equal(t, 1, created[1].frameCalls)
	assert.True(t, h.FaultedSince(newKey).IsZero())
}

// One app's Unmount panic does not stop the reap of the other windows.
func TestReapAllGoesOnPastAPanickingUnmount(t *testing.T) {
	reg := app.NewRegistry()
	bad := &panickyApp{manifest: mkManifest("test.panicky"), unmountPanics: true}
	good := &panickyApp{manifest: mkManifest("test.good")}
	require.NoError(t, reg.Register(bad))
	require.NoError(t, reg.Register(good))
	h := NewInst(t.Context(), reg, zerolog.Nop())
	_, err := h.Open("test.panicky")
	require.NoError(t, err)
	_, err = h.Open("test.good")
	require.NoError(t, err)
	h.mu.Lock()
	for _, w := range h.windows {
		w.mount.mounted = true
		w.mount.mountCtx = w.mountCtx
	}
	h.mu.Unlock()
	assert.NotPanics(t, func() { h.ReapAll(t.Context(), "shutdown") })
	assert.Equal(t, 1, bad.unmountCalls)
	assert.Equal(t, 1, good.unmountCalls)
	assert.Equal(t, 0, h.Len())
}

type panickyOpsApp struct {
	panickyApp
	handler *panickyOpsHandler
}

func (inst *panickyOpsApp) Operations() app.OperationsHandlerI { return inst.handler }

type panickyOpsHandler struct{}

func (*panickyOpsHandler) ResourceValue(string) any { return 0 }
func (*panickyOpsHandler) Confined() bool           { return false }
func (*panickyOpsHandler) Restore(string, any) bool { return false }
func (*panickyOpsHandler) Editing(string) bool      { return false }
func (*panickyOpsHandler) ApplyCommand(app.OperationCall, string, []byte) ([]byte, error) {
	return nil, nil
}
func (*panickyOpsHandler) Snapshot() app.OperationsSnapshotI { return nil }

// Faulting a window with an operations catalog refuses subsequent commands with
// faultedReason, just as pausing refuses them with pausedReason.
func TestFramePanicRefusesOpsCommands(t *testing.T) {
	_, reset := egui2test.InstallRecording()
	defer reset()

	m := mkManifest("test.ops-panicky")
	m.Operations = &app.OperationsCatalog{
		Resources: []app.ResourceSpec{{Name: "state", Summary: "test state"}},
		Operations: []app.OperationSpec{{
			Name:    "ping",
			Version: 1,
			Summary: "Trigger a test command",
			Class:   app.OperationClassCommand,
			Effect:  app.OperationEffectView,
			Writes:  []string{"state"},
		}},
	}
	a := &panickyOpsApp{
		panickyApp: panickyApp{manifest: m, framePanics: true},
		handler:    &panickyOpsHandler{},
	}
	reg := app.NewRegistry()
	require.NoError(t, reg.RegisterFactory(m, func() (app.AppI, error) { return a, nil }))

	h := NewInst(t.Context(), reg, zerolog.Nop())
	key, err := h.Open("test.ops-panicky")
	require.NoError(t, err)

	require.NoError(t, h.Frame(c.NewWidgetIdStack()))
	require.False(t, h.FaultedSince(key).IsZero())

	out, ok := h.OpsSubmit(t.Context(), uint64(key), "ping", opwire.CallRequest{CallId: "c1"})
	require.True(t, ok)
	assert.Equal(t, opwire.PhaseRefused, out.Phase)
	assert.Equal(t, faultedReason, out.Reason)
}

// ReloadFaulted skips workingset restore when the crashed window itself opened
// via LaunchReasonRestore, breaking restart crash loops caused by stored state.
func TestReloadFaultedSkipsRestoreAfterRestorePanic(t *testing.T) {
	_, reset := egui2test.InstallRecording()
	defer reset()

	const testKind = "test.fault.restore.v1"
	kindcheck.Register(testKind, func([]byte) error { return nil })

	m := mkManifest("test.restore-crash")
	m.Workingset = true
	m.LaunchKind = testKind
	var instances []*panickyApp
	reg := app.NewRegistry()
	require.NoError(t, reg.RegisterFactory(m, func() (app.AppI, error) {
		inst := &panickyApp{manifest: m, framePanics: len(instances) == 0}
		instances = append(instances, inst)
		return inst, nil
	}))

	h := NewInst(t.Context(), reg, zerolog.Nop())
	stores := attachStores(h)
	require.NoError(t, stores.WriteWorkingset(t.Context(), statestore.WorkingsetRow{
		RunId:  "prior",
		AppId:  m.Id,
		Name:   WorkingsetDefaultName,
		Kind:   testKind,
		Config: []byte{0xa0},
		Reason: "user-close",
	}))

	firstKey, err := h.Open(m.Id)
	require.NoError(t, err)
	require.NoError(t, h.Frame(c.NewWidgetIdStack()))
	require.Len(t, instances, 1)
	assert.Equal(t, app.LaunchReasonRestore, instances[0].lastLaunchReason)
	require.False(t, h.FaultedSince(firstKey).IsZero())

	reloadedKey, err := h.ReloadFaulted(firstKey)
	require.NoError(t, err)
	c.CurrentApplicationState.StateManager.ScriptReset()
	require.NoError(t, h.Frame(c.NewWidgetIdStack()))

	require.Len(t, instances, 2)
	assert.Equal(t, app.LaunchReasonPlain, instances[1].lastLaunchReason, "reload after restore-crash must skip workingset restore")
	assert.Empty(t, instances[1].lastLaunchConfig)
	assert.True(t, h.FaultedSince(reloadedKey).IsZero())
}
