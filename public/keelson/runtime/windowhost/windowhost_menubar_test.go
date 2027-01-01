package windowhost

import (
	"bytes"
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
	ids := c.NewWidgetIdStack()
	iso, err := frameIsolated(w, ids, menuBar{inst: h, w: w, ids: ids})
	require.False(t, iso.Panicked)
	require.NoError(t, err)
	assert.Equal(t, []string{"menus", "frame"}, a.calls)

	var bare app.AppI = &a.panickyApp
	_, hasMenus := bare.(app.MenuBarAppI)
	assert.False(t, hasMenus)
}

// fakeAgentChrome reports one status and draws one item.
type fakeAgentChrome struct {
	status string
	items  bool
	drawn  int
}

func (inst *fakeAgentChrome) WindowStatus(uint64) (string, bool) { return inst.status, inst.items }
func (inst *fakeAgentChrome) RenderWindowItems(uint64, *c.WidgetIdStack) {
	inst.drawn++
	c.Label("Agent item").Send()
}
func (inst *fakeAgentChrome) RenderDialogs(*c.WidgetIdStack) bool { return false }

// A window's agent tasks are in its Window menu, whose name carries their
// status; there is no second menu button, and a bar with nothing in it is
// not drawn.
func TestWindowMenuCarriesTheAgentsStatusAndItems(t *testing.T) {
	svg, pause := windowSvgButton, windowPauseButton
	t.Cleanup(func() { windowSvgButton, windowPauseButton = svg, pause })
	t.Cleanup(egui2test.Install())
	reg := app.NewRegistry()
	require.NoError(t, reg.Register(&panickyApp{manifest: mkManifest("test.panicky")}))
	h := NewInst(t.Context(), reg, zerolog.Nop())
	w := openPanicky(t, h)
	for _, tc := range []struct {
		name      string
		hostItems bool
		chrome    *fakeAgentChrome
		menus     int
		label     string
	}{
		{"no service", true, nil, 1, "Window"},
		{"no task", true, &fakeAgentChrome{}, 1, "Window"},
		{"a task", true, &fakeAgentChrome{status: "agent · act", items: true}, 1, "Window · agent · act"},
		{"a task, host items hidden", false, &fakeAgentChrome{status: "agent · act", items: true}, 1, "Window · agent · act"},
		{"left by a task, host items hidden", false, &fakeAgentChrome{items: true}, 1, "Window"},
		{"nothing to draw", false, &fakeAgentChrome{}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Per case: the capture belongs to the goroutine that installs it.
			take, reset := egui2test.InstallTracing()
			defer reset()
			windowSvgButton, windowPauseButton = tc.hostItems, tc.hostItems
			h.agentChrome = nil
			if tc.chrome != nil {
				h.agentChrome = tc.chrome
			}
			take()
			menuBar{inst: h, w: w, ids: c.NewWidgetIdStack()}.render(nil)
			sent := take()
			assert.Equal(t, tc.menus, egui2test.CountSent(sent, c.FuncProcIdMenuBar), "bars")
			assert.Equal(t, tc.menus, egui2test.CountSent(sent, c.FuncProcIdMenuButton), "menus")
			for _, m := range sent {
				if m.Opcode == c.FuncProcIdMenuButton {
					assert.True(t, bytes.Contains(m.Payload, []byte(tc.label)))
					assert.Equal(t, tc.chrome != nil && tc.chrome.status != "", bytes.Contains(m.Payload, []byte("Window · ")))
				}
			}
			if tc.chrome != nil {
				want := 0
				if tc.chrome.items {
					want = 1
				}
				assert.Equal(t, want, tc.chrome.drawn)
			}
		})
	}
}
