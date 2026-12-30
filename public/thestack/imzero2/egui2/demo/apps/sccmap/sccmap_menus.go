package sccmap

import (
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

var _ runtimeapp.MenuBarAppI = (*App)(nil)

var (
	atomsMenuRepository = c.Atoms().Text("Repository").Keep()
	atomsMenuView       = c.Atoms().Text("View").Keep()
)

// RenderMenus draws the window's menus in the host's bar (ADR-0416). A menu
// has the same items in every state; one that is off says why on its hover.
func (inst *App) RenderMenus(runtimeapp.FrameContextI) {
	for range c.MenuButton(atomsMenuRepository).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-repository")) {
			running := inst.job.Snapshot().State == bgjob.StateRunning
			if cmdwidget.Item(inst.ids.PrepareStr("scan"), "Scan").Tip("Count the folder in the box above the map again").
				Why(cmdwidget.WhyUnless(!running, "A scan is running")).SendResp() {
				inst.startScan()
			}
			if cmdwidget.Item(inst.ids.PrepareStr("cancel"), "Cancel the scan").Tip("Stop counting and keep what is shown").
				Why(cmdwidget.WhyUnless(running, "No scan is running")).SendResp() {
				inst.job.Cancel()
			}
		}
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			for t := range sideTabs {
				if cmdwidget.Check(inst.ids.PrepareStr("tab-"+sideTabs[t].title), sideTabs[t].title, !inst.closed[t]).Tip(sideTabs[t].tip).SendResp() {
					inst.closed[t] = !inst.closed[t]
					if !inst.closed[t] {
						inst.raise = sideTabs[t].id
					}
				}
			}
			c.Separator().Send()
			// The cells read the flag as they are drawn, so nothing is rebuilt.
			if cmdwidget.Check(inst.ids.PrepareStr("show-values"), "Values in the map", inst.showValues).SendResp() {
				inst.showValues = !inst.showValues
			}
			inst.renderFilters()
		}
	}
}
