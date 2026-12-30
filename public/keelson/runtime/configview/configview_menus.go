package configview

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

var _ app.MenuBarAppI = (*App)(nil)

var atomsMenuList = c.Atoms().Text("List").Keep()

const (
	tipOpenAll  = "Open every section of the list"
	tipCloseAll = "Close every section of the list"
	whyNoList   = "The list is empty."
	whyNoSearch = "Nothing is searched for."
)

// RenderMenus is the window's menu, in the menu bar the host draws: what the
// list shows. A command that does not apply is greyed with its reason in the
// hover.
func (inst *App) RenderMenus(app.FrameContextI) {
	noList, noSearch := "", ""
	if len(inst.navRows) == 0 {
		noList = whyNoList
	}
	if inst.filter.Query == "" {
		noSearch = whyNoSearch
	}
	for range c.MenuButton(atomsMenuList).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-list")) {
			if cmdwidget.Check(inst.ids.PrepareStr("only-set"), "Show only what is set", inst.filter.OnlySet).Tip(tipSet).SendResp() {
				inst.setOnlySetGesture(!inst.filter.OnlySet)
			}
			if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear the search").Tip("List every variable again").Why(noSearch).SendResp() {
				inst.clearSearch()
			}
			c.Separator().Send()
			if cmdwidget.Item(inst.ids.PrepareStr("open"), "Open all sections").Tip(tipOpenAll).Why(noList).SendResp() {
				inst.setAllExpanded(true)
			}
			if cmdwidget.Item(inst.ids.PrepareStr("close"), "Close all sections").Tip(tipCloseAll).Why(noList).SendResp() {
				inst.setAllExpanded(false)
			}
		}
	}
}

// setAllExpanded opens or closes the listed sections, a write of the window's
// and not a gesture for each.
func (inst *App) setAllExpanded(open bool) {
	for i := range inst.navRows {
		if inst.navRows[i].v == nil {
			inst.navState.SetExpanded(int32(i), open)
		}
	}
}
