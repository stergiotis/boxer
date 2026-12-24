package imzrt

import (
	"fmt"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

func (inst *App) renderHeapPanel(snap *PublishedSnapshot) {
	c.Label(fmt.Sprintf("%s in %s objects, %s of it live at the last collection · next collection near %s",
		humanBytes(snap.HeapObjectsBytes), humanCount(snap.HeapObjectsCount), humanBytes(snap.HeapLiveBytes), humanBytes(snap.HeapGoalBytes))).Send()
	c.Label(fmt.Sprintf("%s taken from the system, %s of it given back",
		humanBytes(snap.TotalMappedBytes), humanBytes(snap.ReleasedBytes))).Send()

	// Headroom-to-GOMEMLIMIT gauge — tinted good→hot as mapped memory nears the limit.
	if snap.MemLimitSet() {
		var frac float32
		if snap.GOMemLimitBytes > 0 {
			frac = float32(float64(snap.TotalMappedBytes) / float64(snap.GOMemLimitBytes))
		}
		if frac > 1 {
			frac = 1
		}
		c.ProgressBar(frac).
			Text(fmt.Sprintf("%s taken, of a limit of %s (%.1f%%)",
				humanBytes(snap.TotalMappedBytes), humanBytes(snap.GOMemLimitBytes), frac*100)).
			Fill(thresholdColor(frac * 100)).
			Send()
	} else {
		c.Label("No memory limit is set (GOMEMLIMIT).").Send()
	}

	t := snap.HistTimeUnixSec
	if len(t) < 2 {
		return
	}

	// GC sawtooth — heap objects climbing toward the GC goal, GOMEMLIMIT as ceiling.
	if len(snap.HistHeapObjectsBytes) == len(t) {
		sectionhead.New("Heap between collections").Tip("The heap climbs toward the goal and falls when a collection ends; a floor that rises from one fall to the next is memory that is kept").Send()
		p := inst.beginTimePlot("##heap-sawtooth", 180, "", snap.HistHeapObjectsBytes, snap.HistHeapGoalBytes)
		p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsBinary("B"))
		p.SetNextColor(colorMetricPrimary.Literal()).SetNextWeight(2.0)
		p.Line("Heap", t, snap.HistHeapObjectsBytes)
		if len(snap.HistHeapGoalBytes) == len(t) {
			p.SetNextColor(colorWarn.Literal()).SetNextWeight(1.0)
			p.Line("Goal", t, snap.HistHeapGoalBytes)
		}
		if snap.MemLimitSet() {
			p.SetNextColor(colorHot.Literal()).SetNextWeight(1.0)
			p.InfLinesH("Limit", []float64{float64(snap.GOMemLimitBytes)})
		}
		p.End()
	}

	// Stacked memory classes over time. Drawn as cumulative boundaries filled to
	// zero, largest first, so each smaller band paints over the one above it;
	// band k keeps colour k, so the plot legend maps names to the visible bands.
	bands := heapBands(snap)
	if len(bands) > 0 {
		sectionhead.New("What the memory is used for").Send()
		cum := cumulativeBands(bands)
		p := inst.beginTimePlot("##heap-classes", 180, "")
		p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsBinary("B"))
		for k := len(cum) - 1; k >= 0; k-- {
			p.SetNextColor(bandColor(k).Literal()).SetNextWeight(1.0)
			p.Shaded(bands[k].name, t, cum[k], 0)
		}
		p.End()
	}
}

// heapBand is one stacked memory-class series (bytes over time).
type heapBand struct {
	name   string
	series []float64
}

// heapBands returns the five memory-class bands, bottom (objects) to top (other),
// only when all are present and length-aligned with the time axis. They partition
// the mapped total, so stacking them recovers (≈) total mapped memory.
func heapBands(snap *PublishedSnapshot) (out []heapBand) {
	n := len(snap.HistTimeUnixSec)
	cand := []heapBand{
		{"objects", snap.HistHeapObjectsBytes},
		{"idle", snap.HistIdleBytes},
		{"stacks", snap.HistStacksBytes},
		{"metadata", snap.HistMetadataBytes},
		{"other", snap.HistOtherBytes},
	}
	for _, b := range cand {
		if len(b.series) != n {
			return nil
		}
	}
	out = cand
	return
}

// cumulativeBands returns running cumulative sums: out[k][ti] is the sum of bands
// 0..k at time ti — the stacked boundary lines.
func cumulativeBands(bands []heapBand) (out [][]float64) {
	if len(bands) == 0 {
		return
	}
	n := len(bands[0].series)
	out = make([][]float64, len(bands))
	for k := range bands {
		out[k] = make([]float64, n)
	}
	for ti := range n {
		var acc float64
		for k := range bands {
			acc += bands[k].series[ti]
			out[k][ti] = acc
		}
	}
	return
}
