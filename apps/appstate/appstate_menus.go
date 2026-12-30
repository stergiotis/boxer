package appstate

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

var _ app.MenuBarAppI = (*App)(nil)

var atomsMenuState = c.Atoms().Text("State").Keep()

// RenderMenus is the window's menu, in the menu bar the host draws: what can
// be done to the selected entry and app. A command that does not apply is
// greyed with its reason in the hover.
func (inst *App) RenderMenus(app.FrameContextI) {
	snap := inst.snapshot()
	l := inst.listingOf(&snap)
	for range c.MenuButton(atomsMenuState).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-state")) {
			if cmdwidget.Item(inst.ids.PrepareStr("clear"), labelClear).Tip(tipClear).Why(inst.whyNoClear(l, snap.inflight)).SendResp() {
				inst.armClear(l.entries[l.entry(inst.picked)])
			}
			if cmdwidget.Item(inst.ids.PrepareStr("forget"), labelForget).Tip(tipForget).Why(inst.whyNoForget(l, snap.inflight)).SendResp() {
				s, _ := l.app(inst.selected)
				inst.armForget(s)
			}
			c.Separator().Send()
			if cmdwidget.Item(inst.ids.PrepareStr("refresh"), "Refresh").Tip(tipRefresh).SendResp() {
				inst.refreshGesture()
			}
		}
	}
}
