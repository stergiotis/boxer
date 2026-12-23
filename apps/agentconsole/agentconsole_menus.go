package agentconsole

import (
	"context"

	"github.com/stergiotis/boxer/apps/opsdemo"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

var _ app.MenuBarAppI = (*App)(nil)

var atomsMenuTask = c.Atoms().Text("Task").Keep()

// RenderMenus is the window's menu, in the menu bar the host draws: every
// command, greyed with its reason in the hover where it does not apply.
func (inst *App) RenderMenus(app.FrameContextI) {
	inst.mu.Lock()
	v := inst.viewLocked()
	inst.mu.Unlock()
	noBus := whyUnless(inst.bus != nil, whyNoBus)
	noCall := inst.whyNoCall(&v)
	noTask := whyUnless(v.grant.Handle != "", whyNoGrant)
	item := func(key, label, tip, why string) (chosen bool) {
		if why != "" {
			tip = why
		}
		for range c.EnabledUi(why == "").KeepIter() {
			chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() && why == ""
		}
		return
	}
	for range c.MenuButton(atomsMenuTask).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-task")) {
			if item("demo", "Open the operations demo", tipDemo, noBus) {
				inst.openWindow(opsdemo.AppId)
			}
			c.Separator().Send()
			if item("grant", "Request a grant over the window", tipGrant, inst.whyNoRequest(&v)) {
				inst.requestGrant()
			}
			if item("stop", "Stop the task", tipStop, noTask) {
				inst.stop()
			}
			c.Separator().Send()
			if item("call", "Call the operation", tipCall, noCall) {
				inst.call()
			}
			if item("turn", "Start a turn", tipTurn, noTask) {
				inst.turn()
			}
			if item("catalog", "Read the operations again", tipCatalog, noTask) {
				inst.spawn(func(ctx context.Context) { inst.readCatalog(ctx, v.grant.Handle, v.granted) })
			}
			c.Separator().Send()
			if item("svg", "Capture the window as SVG", tipSvg, noCall) {
				inst.capture(agent.CaptureFormatSvg)
			}
			if item("png", "Capture the window as PNG", tipPng, noCall) {
				inst.capture(agent.CaptureFormatPng)
			}
		}
	}
}
