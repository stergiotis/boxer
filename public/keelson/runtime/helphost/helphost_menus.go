package helphost

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

var _ app.MenuBarAppI = (*HelpHost)(nil)

var atomsMenuView = c.Atoms().Text("View").Keep()

// RenderMenus is the window's menu, in the menu bar the host draws. A command
// that does not apply is greyed with its reason in the hover.
func (inst *HelpHost) RenderMenus(app.FrameContextI) {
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
	noPage, noBook, noSearch := "", "", ""
	if inst.selectedDoc == "" {
		noPage = "No page is open."
	}
	if len(inst.expandedApps) == 0 {
		noBook = "Every book is closed."
	}
	if inst.searchText == "" {
		noSearch = "Nothing is searched for."
	}
	source := inst.viewMode == ViewModeSource
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			if item("start", "Start page", "Leave the page and show how to find another", noPage, false) {
				inst.showDocGesture(help.RefT{})
			}
			if item("source", "Show the markdown source", "The text a page is written in, for its author. It stays on for the next page.", "", source) {
				mode := ViewModeSource
				if source {
					mode = ViewModeRendered
				}
				inst.setViewModeGesture(mode)
			}
			c.Separator().Send()
			if item("clear", "Clear the search", "List the books again", noSearch, false) {
				inst.setSearchGesture("")
			}
			if item("close", "Close all books", "Leave only the topics and the books in the contents", noBook, false) {
				inst.applyExpandedValue("")
			}
		}
	}
}
