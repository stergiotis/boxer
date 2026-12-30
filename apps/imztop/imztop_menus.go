package imztop

import (
	"fmt"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/trendsmooth"
)

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuView = c.Atoms().Text("View").Keep()
	atomsMenuTime = c.Atoms().Text("Time").Keep()
)

const (
	tipSmooth       = "Draw a smoothed line over the history plots; the measured values stay visible, faint"
	whyNotSmoothing = "The history plots are not smoothed."
	whyNoFilter     = "The process table is not filtered."
	whyNoSampler    = "The sampler did not start."
	whyReplayOn     = "A replay is on. Its own row pauses it."
	whyNoReplay     = "No replay is on."
	whyReplayOpen   = "A replay is already open."
	// smoothStep is what one Smooth more or Smooth less moves the kernel's
	// half-width by, in samples.
	smoothStep = 4
)

// RenderMenus is the window's menus, in the menu bar the host draws. A
// command that does not apply is greyed with its reason in the hover.
func (inst *App) RenderMenus(app.FrameContextI) {
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			if cmdwidget.Check(inst.ids.PrepareStr("tree"), "Show processes under their parents", inst.procView.Tree).Tip(tipTree).SendResp() {
				inst.toggleProcTree()
			}
			noFilter := ""
			if inst.procView.Filter == "" {
				noFilter = whyNoFilter
			}
			if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear the process filter").Tip("List every process again").Why(noFilter).SendResp() {
				inst.clearProcFilter()
			}
			c.Separator().Send()
			if cmdwidget.Check(inst.ids.PrepareStr("smooth"), "Smooth the history plots", inst.smooth.On).Tip(tipSmooth).SendResp() {
				inst.smooth.On = !inst.smooth.On
			}
			off := ""
			if !inst.smooth.On {
				off = whyNotSmoothing
			}
			if cmdwidget.Item(inst.ids.PrepareStr("smooth-more"), "Smooth more").Tip(smoothTip(inst.smooth, smoothStep)).Why(off).SendResp() {
				inst.smooth.SetHalfWidth(inst.smooth.HalfWidth() + smoothStep)
			}
			if cmdwidget.Item(inst.ids.PrepareStr("smooth-less"), "Smooth less").Tip(smoothTip(inst.smooth, -smoothStep)).Why(off).SendResp() {
				inst.smooth.SetHalfWidth(inst.smooth.HalfWidth() - smoothStep)
			}
		}
	}
	for range c.MenuButton(atomsMenuTime).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-time")) {
			s := inst.frameSampler
			noFreeze, frozen := "", false
			switch {
			case s == nil:
				noFreeze = whyNoSampler
			case inst.frameReplay.State == ReplayOn:
				noFreeze = whyReplayOn
			default:
				frozen = s.IsPaused()
			}
			if cmdwidget.Check(inst.ids.PrepareStr("freeze"), labelFreeze, frozen).Tip(tipFreeze).Why(noFreeze).SendResp() {
				inst.freezeGesture(s, !frozen)
			}
			c.Separator().Send()
			noOpen, noLeave := "", whyNoReplay
			if inst.frameReplay.State != ReplayOff {
				noOpen, noLeave = whyReplayOpen, ""
			}
			if cmdwidget.Item(inst.ids.PrepareStr("replay"), "Replay the last ten minutes").Tip(tipReplay).Why(noOpen).SendResp() {
				inst.enterReplayGesture()
			}
			if cmdwidget.Item(inst.ids.PrepareStr("leave"), "Leave the replay").Tip(tipLeaveReplay).Why(noLeave).SendResp() {
				gestureOrShared(inst, opLeaveReplay, appops.None{}, func() { _ = LeaveReplay() })
			}
		}
	}
}

// smoothTip says what a step does to the width of the smoothing.
func smoothTip(st *trendsmooth.State, step int32) string {
	next := trendsmooth.New()
	next.SetHalfWidth(st.HalfWidth() + step)
	return fmt.Sprintf("Each point is drawn from the %d samples on either side of it; this makes it %d", st.HalfWidth(), next.HalfWidth())
}
