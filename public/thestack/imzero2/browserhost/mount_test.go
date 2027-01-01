package browserhost

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// frameApp records what of it a frame draws.
type frameApp struct{ calls []string }

func (inst *frameApp) Manifest() (m app.Manifest)            { return }
func (inst *frameApp) Mount(app.MountContextI) (err error)   { return }
func (inst *frameApp) Unmount(app.MountContextI) (err error) { return }
func (inst *frameApp) Frame(app.FrameContextI) (err error) {
	inst.calls = append(inst.calls, "frame")
	return
}

// menuApp is a frameApp with menus.
type menuApp struct{ frameApp }

func (inst *menuApp) RenderMenus(app.FrameContextI) { inst.calls = append(inst.calls, "menus") }

func mounted(a app.AppI) (m *Mounted) {
	mc := app.NewStaticMountContext("test.menus", zerolog.Nop(), nil, nil, nil)
	return &Mounted{inst: a, mount: mc, frame: app.NewStaticFrameContext(mc), stop: make(chan struct{})}
}

// A tab has no window host around the app, so its own frame draws the app's
// menus, before the Frame, as every host does (ADR-0416 §SD2).
func TestFrameDrawsTheAppsMenus(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	withMenus, without := &menuApp{}, &frameApp{}
	mounted(withMenus).Frame(ids)
	mounted(without).Frame(ids)
	assert.Equal(t, []string{"menus", "frame"}, withMenus.calls)
	assert.Equal(t, []string{"frame"}, without.calls)
	require.Zero(t, ids.Depth())
}

type panickyTabApp struct {
	frameApp
	framePanics   bool
	unmountPanics bool
	pausedCalls   []bool
}

func (inst *panickyTabApp) Frame(fc app.FrameContextI) (err error) {
	inst.calls = append(inst.calls, "frame")
	c.Horizontal().Send()
	c.Label("Doomed tab body").Send()
	if inst.framePanics {
		panic("tab boom")
	}
	return
}

func (inst *panickyTabApp) Unmount(app.MountContextI) (err error) {
	if inst.unmountPanics {
		panic("tab unmount boom")
	}
	return
}

func (inst *panickyTabApp) SetPaused(p bool) { inst.pausedCalls = append(inst.pausedCalls, p) }

func TestFramePanicIsIsolatedInTab(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	ids := c.NewWidgetIdStack()
	a := &panickyTabApp{framePanics: true, unmountPanics: true}
	m := mounted(a)

	require.NotPanics(t, func() { m.Frame(ids) })
	assert.True(t, m.Faulted())
	assert.Equal(t, 0, ids.Depth())
	assert.Equal(t, []bool{true}, a.pausedCalls)

	stream := take()
	assert.NotContains(t, string(stream), "Doomed tab body")
	assert.Contains(t, string(stream), "App crashed")
	assert.Contains(t, string(stream), "tab boom")

	// Subsequent frame renders the fault card without calling Frame again.
	require.NotPanics(t, func() { m.Frame(ids) })
	assert.Equal(t, []string{"frame"}, a.calls)

	// Unmount panic is guarded too.
	var uErr error
	require.NotPanics(t, func() { uErr = m.Unmount() })
	assert.Error(t, uErr)
}
