package watchbill

import (
	"slices"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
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
	for range c.MenuButton(atomsMenuJob).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-job")) {
			whyRetry, whyCancel, _ := verbsFor(job.State, found, snap.inflight)
			if cmdwidget.Item(inst.ids.PrepareStr("retry"), "Retry job").Tip(tipRetry).Why(whyRetry).SendResp() {
				inst.askRetry(job.ID)
			}
			if cmdwidget.Item(inst.ids.PrepareStr("cancel"), "Cancel job").Tip(tipCancel).Why(whyCancel).SendResp() {
				inst.askCancel(job.ID)
			}
		}
	}
	for range c.MenuButton(atomsMenuList).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-list")) {
			states := inst.filters.stateList()
			trouble := slices.Clone(troubleStates)
			slices.Sort(trouble)
			wrong := slices.Equal(states, trouble)
			if cmdwidget.Check(inst.ids.PrepareStr("trouble"), "Show only what went wrong", wrong).
				Tip("The jobs that are failed, discarded or abandoned").SendResp() {
				if wrong {
					inst.setStates(nil)
				} else {
					inst.setStates(slices.Clone(troubleStates))
				}
			}
			if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear filters").Tip(tipClear).Why(inst.whyNoClearing()).SendResp() {
				inst.clear()
			}
			c.Separator().Send()
			if cmdwidget.Item(inst.ids.PrepareStr("refresh"), "Refresh").Tip(tipRefresh).SendResp() {
				inst.markDirty()
			}
			if cmdwidget.Check(inst.ids.PrepareStr("auto"), "Auto-refresh", inst.autoDraft).Tip(tipAuto).SendResp() {
				inst.autoDraft = !inst.autoDraft
				c.CurrentApplicationState.StateManager.OverrideDatabindingBPtr(&inst.autoDraft)
			}
		}
	}
}
