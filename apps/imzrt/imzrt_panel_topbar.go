package imzrt

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The texts of the top row and the status row, as constants so a scene can
// read them (A5).
const (
	// labelFreeze and labelGoLive stop and restart the shared sampler for
	// every window of this app — imztop's verbs for the same act (L3); Pause
	// is the host's act on one window (W6).
	labelFreeze = "Freeze"
	labelGoLive = "Go live"
	tipFreeze   = "Stop measuring; the plots hold their last sample, in every window of this monitor"
	tipGoLive   = "Measure again, in every window of this monitor"
	// tipSelfMeasured is the hover of the status row's caveat.
	tipSelfMeasured = "This window runs inside the program it measures, so its own sampling and drawing are part of every figure here."
	tipSettings     = "GOMAXPROCS: how many CPUs Go code may use, of those there are. GOGC: how much the heap may grow before the next collection. Limit: the memory limit, GOMEMLIMIT."
)

// renderTopBar draws the one command over time, whether the view is stale, and
// the vital figures, which hold on every tab.
func (inst *App) renderTopBar(snap *PublishedSnapshot, s *Sampler) {
	for range c.HorizontalWrapped().KeepIter() {
		frozen := s.IsPaused()
		// Restarting is the one thing a frozen window is for, so it is the
		// primary then.
		label, tip, kind := labelFreeze, tipFreeze, c.ButtonKindSecondary
		if frozen {
			label, tip, kind = labelGoLive, tipGoLive, c.ButtonKindPrimary
		}
		if c.Button(inst.ids.PrepareStr("topbar-freeze"), c.Atoms().Text(label).Keep()).
			Kind(kind).HoverText(tip).
			SendResp().HasPrimaryClicked() {
			inst.freezeGesture(s, !frozen)
		}
		if frozen {
			badge.New(inst.ids.PrepareStr("topbar-frozen"), "Frozen at "+sampleClock(snap)).Tone(badge.ToneWarning).Send()
		}
		for _, v := range vitals(snap) {
			for range c.HoverText(v.hover).KeepIter() {
				c.LabelAtoms(c.Atoms().BeginRichText(v.name + " ").Weak().End().
					BeginRichText(v.value).Strong().End().Keep()).Send()
			}
		}
	}
}

func sampleClock(snap *PublishedSnapshot) string {
	return time.UnixMilli(snap.SampledAtUnixMs).Format("15:04:05")
}

// vital is one figure of the top row: what it is, its value now, and how to
// read it.
type vital struct {
	name, value, hover string
}

func vitals(snap *PublishedSnapshot) []vital {
	return []vital{
		{"Heap", humanBytes(snap.HeapObjectsBytes), "Memory in objects, collected or not. The next collection aims to start before it reaches " + humanBytes(snap.HeapGoalBytes) + "."},
		{"Allocating", humanBytes(uint64(snap.AllocRateBytesPerSec)) + "/s", "New memory asked for per second, over the last interval"},
		{"Collections", humanCount(snap.GCCyclesTotal), fmt.Sprintf("Garbage collections since the program started, %s of them asked for by the program", humanCount(snap.GCCyclesForced))},
		{"Goroutines", humanCount(snap.Goroutines), "Goroutines alive now"},
		{"Scheduling p99", humanDuration(snap.SchedP99Sec), "Of the goroutines made ready in the last interval, 99 % started running within this time"},
	}
}

// renderStatusRow draws what is wrong, that the program measures itself, and
// the settings the figures depend on. It wraps in a narrow window.
func (inst *App) renderStatusRow(snap *PublishedSnapshot, s *Sampler) {
	for range c.HorizontalWrapped().KeepIter() {
		// What is wrong (ADR-0413): the board's chip, drawn only while it
		// holds a record.
		inst.applyProblemResult(problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems",
			Problems: inst.problems.Snapshot(), State: &inst.problemsChip}))

		// Observer-effect disclosure (ADR-0061 SD7).
		for range c.HoverText(tipSelfMeasured).KeepIter() {
			for rt := range c.RichTextLabelColored(colorWarn, colorBgClear, "⊙ self-measured") {
				rt.Small()
			}
		}
		for range c.HoverText(tipSettings).KeepIter() {
			for rt := range c.RichTextLabel(statusFigures(snap, s.IntervalLabel())) {
				rt.Small().Weak()
			}
		}
	}
}

// statusFigures is the status row's text: when the sample was taken and how
// often one is, the settings that explain the figures, and the build.
func statusFigures(snap *PublishedSnapshot, interval string) string {
	parts := []string{
		"sampled " + sampleClock(snap),
		"every " + interval,
		fmt.Sprintf("GOMAXPROCS %d of %d", runtime.GOMAXPROCS(0), runtime.NumCPU()),
		"GOGC " + gogcLabel(snap.GOGCPercent),
		"limit " + memLimitLabel(snap),
		fmt.Sprintf("%s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH),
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
