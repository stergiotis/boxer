package imzrt

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/trendsmooth"
)

// The texts of the top bar and the status row, as constants so a scene can read them (A5).
const (
	// labelFreeze and labelGoLive stop and restart the shared sampler for
	// every imzrt window — imztop's verbs for the same act (L3); Pause is the
	// host's act on one window (W6).
	labelFreeze = "Freeze"
	labelGoLive = "Go live"
	// tipFreeze is the hover of that button.
	tipFreeze = "Stop the sampler for every imzrt window; the plots hold their last sample. Go live restarts it."
	// intervalStep is what one click on − or + moves the sampling interval by.
	intervalStep = 500 * time.Millisecond
	// tipIntervalDown and tipIntervalUp are the hovers of the icon-only
	// interval buttons (A5). The sampler clamps to 100 ms and 60 s.
	tipIntervalDown = "Sample 500 ms more often, down to every 100 ms. Sampling runs inside the process it measures, so a shorter interval costs more of what the plots show."
	tipIntervalUp   = "Sample 500 ms less often, up to every 60 s. A longer interval smooths the plots and misses short spikes."
	// tipSelfMeasured is the hover of the status row's caveat.
	tipSelfMeasured = "imzrt runs inside the process it measures. Its own sampling and drawing are part of every figure here."
)

// renderTopBar draws what the person sets: the sampler and the smoothing. What
// the window reads is in the status row (renderStatusRow).
func (inst *App) renderTopBar(s *Sampler) {
	for range c.Horizontal().KeepIter() {
		// Freeze is the top bar's one action (L2).
		frozen := s.IsPaused()
		freezeLabel := labelFreeze
		if frozen {
			freezeLabel = labelGoLive
		}
		for range c.HoverText(tipFreeze).KeepIter() {
			if c.Button(inst.ids.PrepareStr("topbar-freeze"), c.Atoms().Text(freezeLabel).Keep()).
				Kind(c.ButtonKindPrimary).
				Selected(frozen).
				SendResp().HasPrimaryClicked() {
				inst.freezeGesture(s, !frozen)
			}
		}
		c.Label(fmt.Sprintf("every %s", s.IntervalLabel())).Send()
		for range c.HoverText(tipIntervalDown).KeepIter() {
			if c.Button(inst.ids.PrepareStr("topbar-int-down"), c.Atoms().Text("−").Keep()).
				SendResp().HasPrimaryClicked() {
				inst.intervalGesture(s, -intervalStep)
			}
		}
		for range c.HoverText(tipIntervalUp).KeepIter() {
			if c.Button(inst.ids.PrepareStr("topbar-int-up"), c.Atoms().Text("+").Keep()).
				SendResp().HasPrimaryClicked() {
				inst.intervalGesture(s, intervalStep)
			}
		}
		c.Separator().Vertical().Send()

		// Trend smoothing (ADR-0152); acts on the rate/latency plots only.
		// The shared row applies its own change; the gesture records it as
		// the person's (ADR-0269 §SD8).
		if trendsmooth.Render(trendsmooth.Input{Ids: inst.ids, ScopeKey: "trendsmooth", State: inst.smooth}).Changed {
			inst.smoothingGesture()
		}
	}
}

// renderStatusRow draws what is wrong, that the process measures itself, and
// the runtime's figures that hold on every tab. It wraps in a narrow window.
func (inst *App) renderStatusRow(snap *PublishedSnapshot) {
	for range c.HorizontalWrapped().KeepIter() {
		// What is wrong (ADR-0413): the board's chip, drawn only while it
		// holds a record.
		inst.applyProblemResult(problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems",
			Problems: inst.problems.Snapshot(), State: &inst.problemsChip}))

		// Observer-effect disclosure: imzrt runs inside the process it measures,
		// so its own sampling/rendering perturbs these very numbers (ADR-0061 SD7).
		for range c.HoverText(tipSelfMeasured).KeepIter() {
			for rt := range c.RichTextLabelColored(colorWarn, colorBgClear, "⊙ self-measured") {
				rt.Small()
			}
		}
		for rt := range c.RichTextLabel(statusFigures(snap)) {
			rt.Small().Weak()
		}
	}
}

// statusFigures is the status row's text: the live figures, the settings that
// explain them, the build, and when the sample was taken.
func statusFigures(snap *PublishedSnapshot) string {
	parts := []string{
		"goroutines " + humanCount(snap.Goroutines),
		"live " + humanBytes(snap.HeapLiveBytes),
		"GC " + humanCount(snap.GCCyclesTotal),
		fmt.Sprintf("GOMAXPROCS %d/%d", runtime.GOMAXPROCS(0), runtime.NumCPU()),
		"GOGC " + gogcLabel(snap.GOGCPercent),
		"limit " + memLimitLabel(snap),
		fmt.Sprintf("%s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH),
		"sampled " + time.UnixMilli(snap.SampledAtUnixMs).Format("15:04:05"),
	}
	switch n := snap.MissingMetrics; {
	case n == 1:
		parts = append(parts, "1 metric not available")
	case n > 1:
		parts = append(parts, fmt.Sprintf("%d metrics not available", n))
	}
	return strings.Join(parts, " · ")
}

// gogcLabel renders /gc/gogc:percent, mapping the disabled state (GOGC=off, which
// surfaces as a sentinel) and an absent metric to "off".
func gogcLabel(v uint64) (s string) {
	if v == 0 || v >= 1<<63 {
		s = "off"
		return
	}
	s = fmt.Sprintf("%d%%", v)
	return
}

func memLimitLabel(snap *PublishedSnapshot) (s string) {
	if snap.MemLimitSet() {
		s = humanBytes(snap.GOMemLimitBytes)
		return
	}
	s = "off"
	return
}
