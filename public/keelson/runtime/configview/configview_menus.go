package configview

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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
	item := func(key, label, tip, why string, on bool) (chosen bool) {
		if why != "" {
			tip = why
		}
		for range c.EnabledUi(why == "").KeepIter() {
			chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Selected(on).HoverText(tip).
				SendResp().HasPrimaryClicked() && why == ""
		}
		return
	}
	noList, noSearch := "", ""
	if len(inst.navRows) == 0 {
		noList = whyNoList
	}
	if inst.filter.Query == "" {
		noSearch = whyNoSearch
	}
	for range c.MenuButton(atomsMenuList).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-list")) {
			if item("only-set", "Show only what is set", tipSet, "", inst.filter.OnlySet) {
				inst.setOnlySetGesture(!inst.filter.OnlySet)
			}
			if item("clear", "Clear the search", "List every variable again", noSearch, false) {
				inst.clearSearch()
			}
			c.Separator().Send()
			if item("open", "Open all sections", tipOpenAll, noList, false) {
				inst.setAllExpanded(true)
			}
			if item("close", "Close all sections", tipCloseAll, noList, false) {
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
