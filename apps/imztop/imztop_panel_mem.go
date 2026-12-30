package imztop

import (
	"fmt"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// colorMemFill is the translucent ProgressBar fill behind the
// RAM-used percentage. IDS AccentDefault @ alpha 0x88 marks main
// memory as the system's "focus" colour — distinct from disk's
// InfoDefault so the two bars don't read identically when both
// panels are visible side-by-side. History-plot line keeps using
// colorMetricPrimary (InfoDefault) from imztop_theme.go so the
// primary scalar series stays in the "info" family across panels.
//
// colorSwapFill marks swap-used as a Warning role: any non-trivial
// swap activity signals RAM pressure, which is a system-degradation
// hint worth surfacing in amber. Alpha 0xff (opaque) so the swap
// bar reads more emphatically than the half-alpha RAM bar above it.
var (
	colorMemFill  = withAlpha(styletokens.AccentDefault, 0x88)
	colorSwapFill = withAlpha(styletokens.WarningDefault, 0xff)
)

func (inst *App) renderMemPanel(snap *PublishedSnapshot) {
	if snap.LatestMem == nil {
		inst.noFigures(snap, sysmsnap.DomainMem, "memory")
		return
	}
	memSnap := snap.LatestMem

	var usedFrac float32
	if memSnap.TotalBytes > 0 {
		usedFrac = float32(memSnap.UsedBytes) / float32(memSnap.TotalBytes)
	}
	var swapFrac float32
	if memSnap.SwapTotalBytes > 0 {
		swapFrac = float32(memSnap.SwapUsedBytes) / float32(memSnap.SwapTotalBytes)
	}

	c.Label(fmt.Sprintf("%s of %s in use · %s free · %s file cache · %s buffers",
		humanBytes(memSnap.UsedBytes), humanBytes(memSnap.TotalBytes), humanBytes(memSnap.FreeBytes),
		humanBytes(memSnap.CachedBytes), humanBytes(memSnap.BuffersBytes))).Send()
	c.ProgressBar(usedFrac).
		Text(fmt.Sprintf("Memory %.1f%%", usedFrac*100)).
		Fill(colorMemFill).
		Send()

	if memSnap.SwapTotalBytes > 0 {
		c.AddSpace(inst.spaceInner())
		c.Label(fmt.Sprintf("%s of %s swap in use", humanBytes(memSnap.SwapUsedBytes), humanBytes(memSnap.SwapTotalBytes))).Send()
		c.ProgressBar(swapFrac).
			Text(fmt.Sprintf("Swap %.1f%%", swapFrac*100)).
			Fill(colorSwapFill).
			Send()
	}

	if len(snap.HistoryTimeUnixSec) >= 2 && len(snap.HistoryMemUsed) == len(snap.HistoryTimeUnixSec) {
		c.AddSpace(inst.spaceTight())
		p := inst.beginTimePlot("##mem-history", 168, "%", nil, 0, 100)
		inst.smooth.Line(p, "Memory", snap.HistoryTimeUnixSec, snap.HistoryMemUsed, colorMetricPrimary, 2.0)
		p.SetNextColor(colorGridLine.Literal()).SetNextWeight(0.5)
		p.InfLinesH("100%", []float64{100})
		p.End()
	}
}

// humanBytes renders a byte count with a binary unit suffix. It delegates to
// the shared formatter lifted out of imzrt + imztop per ADR-0061 SD13.
func humanBytes(n uint64) (s string) {
	return humanfmt.Bytes(n)
}
