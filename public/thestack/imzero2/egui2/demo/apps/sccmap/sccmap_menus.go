package sccmap

import (
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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
			if inst.menuItem("scan", "Scan", "Count the folder in the box above the map again", running, "A scan is running") {
				inst.startScan()
			}
			if inst.menuItem("cancel", "Cancel the scan", "Stop counting and keep what is shown", !running, "No scan is running") {
				inst.job.Cancel()
			}
		}
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			for t := range sideTabs {
				open := !inst.closed[t]
				for range c.HoverText(sideTabs[t].tip).KeepIter() {
					if c.Checkbox(inst.ids.PrepareStr("tab-"+sideTabs[t].title), open, sideTabs[t].title).SendRespVal(&open).HasPrimaryClicked() {
						inst.closed[t] = !inst.closed[t]
						if !inst.closed[t] {
							inst.raise = sideTabs[t].id
						}
					}
				}
			}
			c.Separator().Send()
			// The cells read the flag as they are drawn, so nothing is rebuilt.
			c.Checkbox(inst.ids.PrepareStr("show-values"), inst.showValues, "Values in the map").SendRespVal(&inst.showValues)
			inst.renderFilters()
		}
	}
}

func (inst *App) menuItem(key, label, tip string, off bool, why string) (chosen bool) {
	if off {
		tip = why
	}
	for range c.EnabledUi(!off).KeepIter() {
		chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() && !off
	}
	return
}
