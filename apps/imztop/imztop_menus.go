package imztop

import (
	"fmt"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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
	item := func(key, label, tip, why string, on bool) (chosen bool) {
		if why != "" {
			tip = why
		}
		for range c.EnabledUi(why == "").KeepIter() {
			chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Selected(on).HoverText(tip).
				SendResp().HasPrimaryClicked() && why == ""
		}
		return
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			if item("tree", "Show processes under their parents", tipTree, "", inst.procView.Tree) {
				inst.toggleProcTree()
			}
			noFilter := ""
			if inst.procView.Filter == "" {
				noFilter = whyNoFilter
			}
			if item("clear", "Clear the process filter", "List every process again", noFilter, false) {
				inst.clearProcFilter()
			}
			c.Separator().Send()
			if item("smooth", "Smooth the history plots", tipSmooth, "", inst.smooth.On) {
				inst.smooth.On = !inst.smooth.On
			}
			off := ""
			if !inst.smooth.On {
				off = whyNotSmoothing
			}
			if item("smooth-more", "Smooth more", smoothTip(inst.smooth, smoothStep), off, false) {
				inst.smooth.SetHalfWidth(inst.smooth.HalfWidth() + smoothStep)
			}
			if item("smooth-less", "Smooth less", smoothTip(inst.smooth, -smoothStep), off, false) {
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
			if item("freeze", labelFreeze, tipFreeze, noFreeze, frozen) {
				inst.freezeGesture(s, !frozen)
			}
			c.Separator().Send()
			noOpen, noLeave := "", whyNoReplay
			if inst.frameReplay.State != ReplayOff {
				noOpen, noLeave = whyReplayOpen, ""
			}
			if item("replay", "Replay the last ten minutes", tipReplay, noOpen, false) {
				inst.enterReplayGesture()
			}
			if item("leave", "Leave the replay", tipLeaveReplay, noLeave, false) {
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
