package logviewer

import (
	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

var _ app.MenuBarAppI = (*LogViewerApp)(nil)

var atomsMenuList = c.Atoms().Text("List").Keep()

// RenderMenus is the window's menu, in the menu bar the host draws: what the
// list shows and how it is kept current. A command that does not apply is
// greyed with its reason in the hover.
func (inst *LogViewerApp) RenderMenus(app.FrameContextI) {
	stored := ""
	if !inst.source().persisted() {
		stored = "The log is not stored, so there is nothing to list."
	}
	item := func(key, label, tip, why string, on bool) (chosen bool) {
		if stored != "" {
			why = stored
		}
		if why != "" {
			tip = why
		}
		for range c.EnabledUi(why == "").KeepIter() {
			chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Selected(on).HoverText(tip).
				SendResp().HasPrimaryClicked() && why == ""
		}
		return
	}
	for range c.MenuButton(atomsMenuList).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-list")) {
			trouble := inst.filterLevel == zerolog.WarnLevel
			if item("trouble", "Show only warnings and errors", tipTrouble, "", trouble) && !trouble {
				inst.setLevelGesture(zerolog.WarnLevel)
			}
			if item("clear", "Clear filters", tipClear, inst.whyNoClearing(), false) {
				inst.setFilterGesture(noFilter)
			}
			c.Separator().Send()
			if item("follow", "Follow the newest line", tipFollow, "", inst.follow) {
				inst.setFollowGesture(!inst.follow)
			}
			if item("refresh", "Refresh", tipRefresh, "", false) {
				inst.cache.refreshNow = true
			}
		}
	}
}
