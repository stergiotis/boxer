package appstate

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

var _ app.MenuBarAppI = (*App)(nil)

var atomsMenuState = c.Atoms().Text("State").Keep()

// RenderMenus is the window's menu, in the menu bar the host draws: what can
// be done to the selected entry and app. A command that does not apply is
// greyed with its reason in the hover.
func (inst *App) RenderMenus(app.FrameContextI) {
	snap := inst.snapshot()
	l := inst.listingOf(&snap)
	item := func(key, label, tip, why string) (chosen bool) {
		if why != "" {
			tip = why
		}
		for range c.EnabledUi(why == "").KeepIter() {
			chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip).
				SendResp().HasPrimaryClicked() && why == ""
		}
		return
	}
	for range c.MenuButton(atomsMenuState).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-state")) {
			if item("clear", labelClear, tipClear, inst.whyNoClear(l, snap.inflight)) {
				inst.armClear(l.entries[l.entry(inst.picked)])
			}
			if item("forget", labelForget, tipForget, inst.whyNoForget(l, snap.inflight)) {
				s, _ := l.app(inst.selected)
				inst.armForget(s)
			}
			c.Separator().Send()
			if item("refresh", "Refresh", tipRefresh, "") {
				inst.refreshGesture()
			}
		}
	}
}
