package logviewer

import (
	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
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
	for range c.MenuButton(atomsMenuList).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-list")) {
			trouble := inst.filterLevel == zerolog.WarnLevel
			if cmdwidget.Check(inst.ids.PrepareStr("trouble"), "Show only warnings and errors", trouble).Tip(tipTrouble).Why(stored).SendResp() {
				level := zerolog.WarnLevel
				if trouble {
					level = noFilter.Level
				}
				inst.setLevelGesture(level)
			}
			if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear filters").Tip(tipClear).Why(stored, inst.whyNoClearing()).SendResp() {
				inst.setFilterGesture(noFilter)
			}
			c.Separator().Send()
			if cmdwidget.Check(inst.ids.PrepareStr("follow"), "Follow the newest line", inst.follow).Tip(tipFollow).Why(stored).SendResp() {
				inst.setFollowGesture(!inst.follow)
			}
			if cmdwidget.Item(inst.ids.PrepareStr("refresh"), "Refresh").Tip(tipRefresh).Why(stored).SendResp() {
				inst.cache.refreshNow = true
			}
		}
	}
}
