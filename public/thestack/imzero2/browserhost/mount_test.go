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
