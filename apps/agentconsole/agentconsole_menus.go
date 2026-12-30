package agentconsole

import (
	"context"

	"github.com/stergiotis/boxer/apps/opsdemo"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

var _ app.MenuBarAppI = (*App)(nil)

var atomsMenuTask = c.Atoms().Text("Task").Keep()

// RenderMenus is the window's menu, in the menu bar the host draws: every
// command, greyed with its reason in the hover where it does not apply.
func (inst *App) RenderMenus(app.FrameContextI) {
	inst.mu.Lock()
	v := inst.viewLocked()
	inst.mu.Unlock()
	noBus := cmdwidget.WhyUnless(inst.bus != nil, whyNoBus)
	noCall := inst.whyNoCall(&v)
	noTask := cmdwidget.WhyUnless(v.grant.Handle != "", whyNoGrant)
	for range c.MenuButton(atomsMenuTask).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-task")) {
			if cmdwidget.Item(inst.ids.PrepareStr("demo"), "Open the operations demo").Tip(tipDemo).Why(noBus).SendResp() {
				inst.openWindow(opsdemo.AppId)
			}
			c.Separator().Send()
			if cmdwidget.Item(inst.ids.PrepareStr("grant"), "Request a grant over the window").Tip(tipGrant).Why(inst.whyNoRequest(&v)).SendResp() {
				inst.requestGrant()
			}
			if cmdwidget.Item(inst.ids.PrepareStr("stop"), "Stop the task").Tip(tipStop).Why(noTask).SendResp() {
				inst.stop()
			}
			c.Separator().Send()
			if cmdwidget.Item(inst.ids.PrepareStr("call"), "Call the operation").Tip(tipCall).Why(noCall).SendResp() {
				inst.call()
			}
			if cmdwidget.Item(inst.ids.PrepareStr("turn"), "Start a turn").Tip(tipTurn).Why(noTask).SendResp() {
				inst.turn()
			}
			if cmdwidget.Item(inst.ids.PrepareStr("catalog"), "Read the operations again").Tip(tipCatalog).Why(noTask).SendResp() {
				inst.spawn(func(ctx context.Context) { inst.readCatalog(ctx, v.grant.Handle, v.granted) })
			}
			c.Separator().Send()
			if cmdwidget.Item(inst.ids.PrepareStr("svg"), "Capture the window as SVG").Tip(tipSvg).Why(noCall).SendResp() {
				inst.capture(agent.CaptureFormatSvg)
			}
			if cmdwidget.Item(inst.ids.PrepareStr("png"), "Capture the window as PNG").Tip(tipPng).Why(noCall).SendResp() {
				inst.capture(agent.CaptureFormatPng)
			}
		}
	}
}
