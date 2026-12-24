package imzrt

import (
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/trendsmooth"
)

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuView = c.Atoms().Text("View").Keep()
	atomsMenuTime = c.Atoms().Text("Time").Keep()
)

const (
	tipSmooth       = "Draw a smoothed line over the rate and latency plots; the measured values stay visible, faint"
	whyNotSmoothing = "The plots are not smoothed."
	whyNoSampler    = "The sampler did not start."
	tipInterval     = "Measuring runs inside the program it measures: a shorter interval costs more of what the plots show, a longer one misses short spikes. It holds for every window of this monitor."
	// smoothStep is what one Smooth more or Smooth less moves the kernel's
	// half-width by, in samples.
	smoothStep = 4
)

// intervalChoices are the intervals the Time menu offers, inside the
// sampler's clamp; set_interval takes any other.
var intervalChoices = []time.Duration{100 * time.Millisecond, 500 * time.Millisecond, time.Second,
	2 * time.Second, 5 * time.Second, 10 * time.Second, time.Minute}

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
			if item("smooth", "Smooth the plots", tipSmooth, "", inst.smooth.On) {
				inst.smooth.On = !inst.smooth.On
				inst.smoothingGesture()
			}
			off := ""
			if !inst.smooth.On {
				off = whyNotSmoothing
			}
			for _, step := range []struct {
				key, label string
				by         int32
			}{{"smooth-more", "Smooth more", smoothStep}, {"smooth-less", "Smooth less", -smoothStep}} {
				if item(step.key, step.label, smoothTip(inst.smooth, step.by), off, false) {
					inst.smooth.SetHalfWidth(inst.smooth.HalfWidth() + step.by)
					inst.smoothingGesture()
				}
			}
		}
	}
	for range c.MenuButton(atomsMenuTime).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-time")) {
			s, err := ensureSampler()
			why, frozen, interval := "", false, time.Duration(0)
			if err != nil {
				why = whyNoSampler
			} else {
				frozen, interval = s.IsPaused(), s.Interval()
			}
			if item("freeze", labelFreeze, tipFreeze, why, frozen) {
				inst.freezeGesture(s, !frozen)
			}
			c.Separator().Send()
			for _, d := range intervalChoices {
				if item("every-"+d.String(), "Measure every "+intervalText(d), tipInterval, why, d == interval) {
					inst.intervalGesture(s, d)
				}
			}
		}
	}
}

// intervalText is an interval in the words of the menu.
func intervalText(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%d ms", d.Milliseconds())
	case d == time.Second:
		return "second"
	case d == time.Minute:
		return "minute"
	}
	return fmt.Sprintf("%.0f s", d.Seconds())
}

// smoothTip says what a step does to the width of the smoothing.
func smoothTip(st *trendsmooth.State, step int32) string {
	next := trendsmooth.New()
	next.SetHalfWidth(st.HalfWidth() + step)
	return fmt.Sprintf("Each point is drawn from the %d samples on either side of it; this makes it %d", st.HalfWidth(), next.HalfWidth())
}
