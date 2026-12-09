package windowhost

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// menuApp records the order its menus and its Frame are drawn in.
type menuApp struct {
	panickyApp
	calls []string
}

func (inst *menuApp) RenderMenus(app.FrameContextI) { inst.calls = append(inst.calls, "menus") }
func (inst *menuApp) Frame(app.FrameContextI) (err error) {
	inst.calls = append(inst.calls, "frame")
	return
}

// The host draws an app's menus in the window's menu bar, before its Frame,
// and an app without menus only gets its Frame.
func TestMenuBarDrawsAppMenusBeforeFrame(t *testing.T) {
	t.Cleanup(egui2test.Install())
	reg := app.NewRegistry()
	a := &menuApp{panickyApp: panickyApp{manifest: mkManifest("test.panicky")}}
	require.NoError(t, reg.Register(a))
	h := NewInst(t.Context(), reg, zerolog.Nop())
	w := openPanicky(t, h)
	require.NoError(t, frameReraising(w, h.logger, menuBar{inst: h, w: w, ids: c.NewWidgetIdStack()}))
	assert.Equal(t, []string{"menus", "frame"}, a.calls)

	var bare app.AppI = &a.panickyApp
	_, hasMenus := bare.(app.MenuBarAppI)
	assert.False(t, hasMenus)
}
