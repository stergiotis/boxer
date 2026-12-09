package windowhost

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// menuBar draws one window's menu bar: the app's menus, when it has any,
// then the host's Window menu and the agent badge. A value, so drawing it
// costs a window no allocation.
type menuBar struct {
	inst *Inst
	w    *window
	ids  *c.WidgetIdStack
}

var (
	atomsMenuWindow = c.Atoms().Text("Window").Keep()
	atomsItemSvg    = c.Atoms().Text("Save as SVG…").Keep()
	atomsItemPause  = c.Atoms().Text("Pause").Keep()
	atomsItemResume = c.Atoms().Text("Resume").Keep()
)

const (
	tipItemSvg    = "Save this window, as it is drawn now, to an SVG file."
	tipItemPause  = "Stop drawing this window and ask its app to stop its work; it keeps its state until resumed."
	tipItemResume = "Draw this window again and let its app resume its work."
)

// render draws the bar, menus being the app's or nil. It draws nothing when
// the bar would be empty, so a window with nothing to put there keeps the
// row.
func (inst menuBar) render(menus app.MenuBarAppI) {
	h, w := inst.inst, inst.w
	hostMenu := windowSvgButton || windowPauseButton
	if menus == nil && !hostMenu && h.agentChrome == nil {
		return
	}
	for range c.MenuBar().KeepIter() {
		if menus != nil {
			menus.RenderMenus(w.frameCtxApp)
		}
		if hostMenu {
			for range c.MenuButton(atomsMenuWindow).KeepIter() {
				if windowSvgButton {
					id := inst.ids.PrepareStr("windowhost-save-svg-" + strconv.FormatUint(uint64(w.key), 10))
					if c.Button(id, atomsItemSvg).HoverText(tipItemSvg).SendResp().HasPrimaryClicked() {
						h.pendingExportKey = w.key
						h.saveDialog(inst.ids).Show()
					}
				}
				if windowPauseButton {
					h.renderPauseItem(w, inst.ids)
				}
			}
		}
		if h.agentChrome != nil {
			h.agentChrome.RenderWindowChrome(uint64(w.key), inst.ids)
		}
	}
}
