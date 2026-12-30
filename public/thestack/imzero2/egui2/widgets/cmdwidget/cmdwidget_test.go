package cmdwidget

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// forms draws each of the three with the same tip and reasons.
var forms = map[string]func(id c.WidgetIdCreatorI, tip string, whys ...string) bool{
	"item": func(id c.WidgetIdCreatorI, tip string, whys ...string) bool {
		return Item(id, "Run").Shortcut("Ctrl+Enter").Tip(tip).Why(whys...).SendResp()
	},
	"check": func(id c.WidgetIdCreatorI, tip string, whys ...string) bool {
		return Check(id, "Follow", true).Tip(tip).Why(whys...).SendResp()
	},
	"button": func(id c.WidgetIdCreatorI, tip string, whys ...string) bool {
		return Button(id, "Run").Kind(c.ButtonKindGhost).AccessibleName("Run it").Tip(tip).Why(whys...).SendResp()
	},
}

func TestReasons(t *testing.T) {
	assert.Empty(t, FirstWhy())
	assert.Empty(t, FirstWhy("", ""))
	assert.Equal(t, "b", FirstWhy("", "b", "c"))
	assert.Empty(t, WhyUnless(true, "why"))
	assert.Equal(t, "why", WhyUnless(false, "why"))
}

func TestAClickIsReportedOnlyWhileTheCommandApplies(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	for name, draw := range forms {
		ids := c.NewWidgetIdStack()
		frame := func(clicked bool, whys ...string) bool {
			sm.ScriptReset()
			if clicked {
				sm.ScriptResponse(widgethandle.Make(ids.PrepareStr("cmd").Derive()), c.PrimaryClickedResponseFlags)
			}
			return draw(ids.PrepareStr("cmd"), "tip", whys...)
		}
		assert.False(t, frame(false), name)
		assert.True(t, frame(true), name)
		assert.True(t, frame(true, "", ""), "%s: no reason holds", name)
		assert.False(t, frame(true, "", "No job is selected."), "%s: the click of a frame in which it still applied", name)
	}
}

// One that applies is drawn without a scope around it, and one that does not
// in exactly one.
func TestOnlyAGreyedCommandStandsInAScope(t *testing.T) {
	take, reset := egui2test.InstallTracing()
	t.Cleanup(reset)
	for name, draw := range forms {
		ids := c.NewWidgetIdStack()
		_ = take()
		draw(ids.PrepareStr("cmd"), "")
		assert.Zero(t, egui2test.CountSent(take(), c.FuncProcIdEnabledUi), name)
		c.CurrentApplicationState.StateManager.ScriptReset()
		draw(ids.PrepareStr("cmd"), "", "No job is selected.")
		assert.Equal(t, 1, egui2test.CountSent(take(), c.FuncProcIdEnabledUi), name)
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
}

// egui shows no HoverText in a disabled ui, so a greyed setting's reason has
// to stand around the greyed scope.
func TestAGreyedSettingsReasonIsOutsideTheGreyedScope(t *testing.T) {
	take, reset := egui2test.InstallTracing()
	t.Cleanup(reset)
	ids := c.NewWidgetIdStack()
	Check(ids.PrepareStr("follow"), "Follow", true).Tip("tip").Why("No log is open.").SendResp()
	var order []c.FuncProcIdE
	for _, m := range take() {
		switch m.Opcode {
		case c.FuncProcIdHoverText:
			assert.Contains(t, string(m.Payload), "No log is open.")
			assert.NotContains(t, string(m.Payload), "tip")
			order = append(order, m.Opcode)
		case c.FuncProcIdEnabledUi, c.FuncProcIdCheckbox:
			order = append(order, m.Opcode)
		}
	}
	require.Equal(t, []c.FuncProcIdE{c.FuncProcIdHoverText, c.FuncProcIdEnabledUi, c.FuncProcIdCheckbox}, order)
}
