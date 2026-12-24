package watchbill

import (
	"slices"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuJob  = c.Atoms().Text("Job").Keep()
	atomsMenuList = c.Atoms().Text("List").Keep()
)

// RenderMenus is the window's menus, in the menu bar the host draws: what
// can be done to the selected job, and what the list shows. A command that
// does not apply is greyed with its reason in the hover.
func (inst *App) RenderMenus(app.FrameContextI) {
	snap := inst.snapshot()
	job, found := findJob(snap.jobs, inst.selectedID)
	item := func(key, label, tip, why string, on bool) (chosen bool) {
		if why != "" {
			tip = why
		}
		for range c.EnabledUi(why == "").KeepIter() {
			chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Selected(on).HoverText(tip).SendResp().HasPrimaryClicked() && why == ""
		}
		return
	}
	for range c.MenuButton(atomsMenuJob).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-job")) {
			whyRetry, whyCancel, _ := verbsFor(job.State, found, snap.inflight)
			if item("retry", "Retry job", tipRetry, whyRetry, false) {
				inst.askRetry(job.ID)
			}
			if item("cancel", "Cancel job", tipCancel, whyCancel, false) {
				inst.askCancel(job.ID)
			}
		}
	}
	for range c.MenuButton(atomsMenuList).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-list")) {
			states := inst.filters.stateList()
			trouble := slices.Clone(troubleStates)
			slices.Sort(trouble)
			if item("trouble", "Show only what went wrong", "The jobs that are failed, discarded or abandoned", "", slices.Equal(states, trouble)) {
				inst.setStates(slices.Clone(troubleStates))
			}
			if item("clear", "Clear filters", tipClear, inst.whyNoClearing(), false) {
				inst.clear()
			}
			c.Separator().Send()
			if item("refresh", "Refresh", tipRefresh, "", false) {
				inst.markDirty()
			}
			if item("auto", "Auto-refresh", tipAuto, "", inst.autoDraft) {
				inst.autoDraft = !inst.autoDraft
				c.CurrentApplicationState.StateManager.OverrideDatabindingBPtr(&inst.autoDraft)
			}
		}
	}
}
