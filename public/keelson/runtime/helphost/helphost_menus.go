package helphost

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

var _ app.MenuBarAppI = (*HelpHost)(nil)

var atomsMenuView = c.Atoms().Text("View").Keep()

// RenderMenus is the window's menu, in the menu bar the host draws. A command
// that does not apply is greyed with its reason in the hover.
func (inst *HelpHost) RenderMenus(app.FrameContextI) {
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
			if cmdwidget.Item(inst.ids.PrepareStr("start"), "Start page").Tip("Leave the page and show how to find another").Why(noPage).SendResp() {
				inst.showDocGesture(help.RefT{})
			}
			if cmdwidget.Check(inst.ids.PrepareStr("source"), "Show the markdown source", source).
				Tip("The text a page is written in, for its author. It stays on for the next page.").SendResp() {
				mode := ViewModeSource
				if source {
					mode = ViewModeRendered
				}
				inst.setViewModeGesture(mode)
			}
			c.Separator().Send()
			if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear the search").Tip("List the books again").Why(noSearch).SendResp() {
				inst.setSearchGesture("")
			}
			if cmdwidget.Item(inst.ids.PrepareStr("close"), "Close all books").
				Tip("Leave only the topics and the books in the contents").Why(noBook).SendResp() {
				inst.applyExpandedValue("")
			}
		}
	}
}
