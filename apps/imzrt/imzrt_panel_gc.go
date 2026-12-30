package imzrt

import (
	"fmt"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

func (inst *App) renderGCPanel(snap *PublishedSnapshot) {
	c.Label(fmt.Sprintf("%s collections, %s of them forced · %.2f per second now",
		humanCount(snap.GCCyclesTotal), humanCount(snap.GCCyclesForced), snap.GCPerSec)).Send()
	if snap.PausesInWindow == 0 {
		c.Label("The program was not paused in the last interval.").Send()
	} else {
		for range c.Horizontal().KeepIter() {
			c.Label(fmt.Sprintf("Paused %d times in the last interval: half within %s, 99 %% within", snap.PausesInWindow, humanDuration(snap.PauseP50Sec))).Send()
			for rt := range c.RichTextLabelColored(latencyThresholdColor(snap.PauseP99Sec), colorBgClear, humanDuration(snap.PauseP99Sec)) {
				rt.Strong()
			}
			c.Label("longest " + humanDuration(snap.PauseMaxSec)).Send()
		}
	}
	c.Label(fmt.Sprintf("Allocating %s and %s objects per second",
		humanBytes(uint64(snap.AllocRateBytesPerSec)), humanCount(uint64(snap.AllocObjPerSec)))).Send()

	t := snap.HistTimeUnixSec
	if len(t) < 2 {
		return
	}

	// Rolling GC pause percentiles — the windowed-delta distribution (ADR-0061
	// Q1/O1) plotted over time. Quantiles come straight off the per-interval
	// histogram; routing them through distsummary would need the sample synthesis
	// O1 was chosen to avoid, so the percentile lines are the faithful view.
	if len(snap.HistPauseP99Ms) == len(t) {
		sectionhead.New("Length of the pauses").Send()
		p := inst.beginTimePlot("##gc-pauses", 180, "ms", snap.HistPauseMaxMs)
		inst.smooth.Line(p, "Longest", t, snap.HistPauseMaxMs, colorHot, 1.0)
		inst.smooth.Line(p, "p99", t, snap.HistPauseP99Ms, colorWarn, 1.5)
		inst.smooth.Line(p, "p50", t, snap.HistPauseP50Ms, colorMetricPrimary, 2.0)
		p.End()
	}

	// GC cycle rate, total vs forced.
	if len(snap.HistGCPerSec) == len(t) {
		sectionhead.New("Collections per second").Send()
		p := inst.beginTimePlot("##gc-rate", 140, "1/s", snap.HistGCPerSec)
		inst.smooth.Line(p, "All", t, snap.HistGCPerSec, colorMetricPrimary, 2.0)
		if len(snap.HistGCForcedPerSec) == len(t) {
			// Deliberately raw: forced GCs are discrete events, and a low-pass
			// smears their spike train into a misleading blur (see the
			// trendsmooth package doc).
			p.SetNextColor(colorHot.Literal()).SetNextWeight(1.0)
			p.Line("Forced", t, snap.HistGCForcedPerSec)
		}
		p.End()
	}

	// Allocation rate — the pressure driving GC pacing.
	if len(snap.HistAllocBytesPerSec) == len(t) {
		sectionhead.New("Memory allocated per second").Send()
		p := inst.beginTimePlot("##gc-alloc", 140, "", snap.HistAllocBytesPerSec)
		p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsBinary("B/s"))
		inst.smooth.Line(p, "Allocated", t, snap.HistAllocBytesPerSec, colorMetricPrimary, 2.0)
		p.End()
	}
}
