package remoteview

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuHost      = c.Atoms().Text("Host").Keep()
	atomsMenuView      = c.Atoms().Text("View").Keep()
	atomsMenuClipboard = c.Atoms().Text("Clipboard").Keep()
)

const (
	tipConnect = "Watch the chosen host."
	tipEnd     = "End the connection. The last picture stays."
	whyLive    = "A host is watched already, or being tried."
	whyNotLive = "No host is watched."
)

// RenderMenus draws the window's menus into the bar the host draws. What a
// person sets once is only here; the row repeats what they use all the time.
func (inst *App) RenderMenus(app.FrameContextI) {
	for range c.MenuButton(atomsMenuHost).KeepIter() {
		live := inst.live()
		if inst.menuItem("menu-connect", "Connect", tipConnect, whyLive, !live) {
			inst.connect()
		}
		if inst.menuItem("menu-end", inst.endText(), tipEnd, whyNotLive, live) {
			inst.disconnect()
		}
		c.Separator().Send()
		inst.renderControl("menu-control")
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for _, v := range allSizes {
			selector.RadioValue(inst.ids.PrepareStr("size-"+v.String()), &inst.size, v).Text(v.String()).Tooltip(v.tip()).Send()
		}
		c.Separator().Send()
		inst.renderLane()
	}
	for range c.MenuButton(atomsMenuClipboard).KeepIter() {
		current := inst.clipboardSetting()
		for _, v := range allClipboards {
			if selector.RadioValue(inst.ids.PrepareStr("clipboard-"+v.String()), &current, v).Text(v.String()).Tooltip(v.tip()).SendResp() {
				inst.setClipboard(v)
			}
		}
	}
}

// menuItem draws a command, greyed with why in its hover where it does not
// apply.
func (inst *App) menuItem(key, label, tip, why string, applies bool) (chosen bool) {
	if !applies {
		tip = why
	}
	for range c.EnabledUi(applies).KeepIter() {
		chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked()
	}
	return chosen && applies
}
