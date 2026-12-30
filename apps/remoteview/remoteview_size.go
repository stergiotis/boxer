package remoteview

import (
	"math"
	"time"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

const (
	// settleTime is how long the pane keeps its size before the host is asked
	// to follow. Every resize starts a new stream there.
	settleTime = 300 * time.Millisecond
	// A pane smaller than this is on its way to something else.
	minFitWidth, minFitHeight = 320, 200
	// wholeSteps is how many points of a pane are given up at most for a size
	// that is whole in points and in pixels.
	wholeSteps = 40

	tipSize = "Scaled to fit: a larger screen is made smaller. Actual size: as large as the host lays it out, with scroll bars. Resize the host: while you have control the host lays its screen out for this window, for everyone who watches it."
)

// sizeE says how the host's screen and the window come to match.
type sizeE uint8

const (
	sizeScaled sizeE = iota
	sizeActual
	sizeResize
)

var allSizes = []sizeE{sizeScaled, sizeActual, sizeResize}

// String is the choice as the window shows it.
func (inst sizeE) String() (s string) {
	switch inst {
	case sizeScaled:
		return "Scaled to fit"
	case sizeActual:
		return "Actual size"
	case sizeResize:
		return "Resize the host"
	}
	return "?"
}

// extent is the size of a screen in pixels, and its pixels per point.
type extent struct {
	w, h  int
	scale float32
}

func (inst extent) points() (w, h float32) {
	return float32(inst.w) / inst.scale, float32(inst.h) / inst.scale
}

// wholeExtent is the largest length up to points that is a whole number of
// points and an even number of pixels, so that the picture is neither scaled
// nor rounded up by the host. A scale without one nearby gets an even number
// of pixels.
func wholeExtent(points float32, scale float32) (px int) {
	top := math.Floor(float64(points))
	for p := top; p > 0 && p > top-wholeSteps; p-- {
		px, rest := math.Modf(p*float64(scale) + 1e-3)
		if rest < 2e-3 && int(px)%2 == 0 {
			return int(px)
		}
	}
	return int(float64(points)*float64(scale)) &^ 1
}

// paneExtent is the screen that fills a pane of w by h points without scaling;
// ok is false for a pane too small to lay an application out in.
func paneExtent(w, h float32, scale float32) (e extent, ok bool) {
	if scale <= 0 || w < minFitWidth || h < minFitHeight {
		return e, false
	}
	return extent{w: wholeExtent(w, scale), h: wholeExtent(h, scale), scale: scale}, true
}

// fitter decides when the host is asked for a new size. Its zero value has
// asked for nothing.
type fitter struct {
	want, asked extent
	since       time.Time
	// before is the host's size at the first request, to go back to.
	before extent
}

// follow says whether to ask the host, whose screen is have, for want now.
// settling asks for another frame soon. A size is asked for once: the host may
// give another one, and asking again would not change that.
func (inst *fitter) follow(now time.Time, want extent, have extent) (ask bool, settling bool) {
	if want != inst.want {
		inst.want, inst.since = want, now
	}
	switch {
	case want == inst.asked:
		return false, false
	case want == have:
		inst.asked = want
		return false, false
	case now.Sub(inst.since) < settleTime:
		return false, true
	}
	if inst.before == (extent{}) {
		inst.before = have
	}
	inst.asked = want
	return true, false
}

// fitHost keeps the host's screen at the pane's size while the person has
// chosen that and is in control, and gives it its earlier size back when they
// choose otherwise. Control that ended leaves the size as it is, since it is
// somebody else's to set then.
func (inst *App) fitHost(now time.Time) {
	if inst.session == nil || !inst.status.InControl {
		inst.fit = fitter{}
		return
	}
	if inst.size != sizeResize {
		if before := inst.fit.before; before != (extent{}) {
			w, h := before.points()
			inst.session.watcher.Resize(w, h, before.scale)
		}
		inst.fit = fitter{}
		return
	}
	want, ok := paneExtent(inst.paneW, inst.paneH, inst.localScale())
	if !ok || inst.machine.Current() != phaseWatching {
		return
	}
	have := extent{w: inst.status.WidthPx, h: inst.status.HeightPx, scale: inst.status.PixelsPerPoint}
	ask, settling := inst.fit.follow(now, want, have)
	if ask {
		w, h := want.points()
		inst.session.watcher.Resize(w, h, want.scale)
	}
	if settling {
		c.RequestRepaint()
	}
}

// localScale is this window's pixels per point; 1 before it is known.
func (inst *App) localScale() (scale float32) {
	if scale = c.CurrentApplicationState.StateManager.GetPixelsPerPoint(); scale > 0 {
		return scale
	}
	return 1
}

func (inst *App) renderSize() {
	c.Label("Size").Selectable(false).Send()
	for range c.HoverText(tipSize).KeepIter() {
		for range c.ComboBox(inst.ids.PrepareStr("size"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(inst.size.String()).Keep()).KeepIter() {
			for _, v := range allSizes {
				if c.Button(inst.ids.PrepareStr("size-"+v.String()), c.Atoms().Text(v.String()).Keep()).Selected(v == inst.size).
					SendResp().HasPrimaryClicked() {
					inst.size = v
				}
			}
		}
	}
}
