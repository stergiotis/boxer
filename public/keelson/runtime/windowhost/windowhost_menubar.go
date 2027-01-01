package windowhost

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// menuBar draws one window's menu bar: the app's menus, when it has any,
// then the host's Window menu. A value, so drawing it costs a window no
// allocation.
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

// render draws the bar, menus being the app's or nil. The Window menu holds
// the host's items, then those of the agent tasks working in the window,
// whose status its name carries. Nothing is drawn when the bar would be
// empty, so a window with nothing to put there keeps the row.
func (inst menuBar) render(menus app.MenuBarAppI) {
	h, w := inst.inst, inst.w
	var agentStatus string
	var agentItems bool
	if h.agentChrome != nil {
		agentStatus, agentItems = h.agentChrome.WindowStatus(uint64(w.key))
	}
	pauseItem := windowPauseButton && !w.isFaulted()
	hostItems := windowSvgButton || pauseItem
	if menus == nil && !hostItems && !agentItems {
		return
	}
	for range c.MenuBar().KeepIter() {
		if menus != nil {
			menus.RenderMenus(w.frameCtxApp)
		}
		if !hostItems && !agentItems {
			continue
		}
		name := atomsMenuWindow
		if agentStatus != "" {
			name = c.Atoms().Text("Window · " + agentStatus).Keep()
		}
		for range c.MenuButton(name).KeepIter() {
			if windowSvgButton {
				id := inst.ids.PrepareStr("windowhost-save-svg-" + strconv.FormatUint(uint64(w.key), 10))
				if c.Button(id, atomsItemSvg).HoverText(tipItemSvg).SendResp().HasPrimaryClicked() {
					h.pendingExportKey = w.key
					h.saveDialog(inst.ids).Show()
				}
			}
			if pauseItem {
				h.renderPauseItem(w, inst.ids)
			}
			if agentItems {
				if hostItems {
					c.Separator().Send()
				}
				h.agentChrome.RenderWindowItems(uint64(w.key), inst.ids)
			}
		}
	}
}
