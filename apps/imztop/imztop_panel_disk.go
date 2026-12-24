package imztop

import (
	"fmt"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// colorDiskFill is the ProgressBar fill behind each mount's used/total
// percentage. IDS InfoDefault @ alpha 0x88: blue-family hue marks
// disk-capacity bars as informational (matching colorMetricPrimary
// for primary metric series), and the half-alpha keeps the bar a
// tinted background rather than a solid block so the percentage
// label reads cleanly on top. Withholds the IDS-alpha-aware token
// path scheduled in ADR-0029 §SD12 via the local withAlpha bridge.
var colorDiskFill = withAlpha(styletokens.InfoDefault, 0x88)

func (inst *App) renderDiskPanel(snap *PublishedSnapshot) {
	diskSnap := snap.LatestDisk
	if diskSnap == nil {
		inst.noFigures(snap, sysmsnap.DomainDisk, "disk")
		return
	}
	busies := make([]float64, 0, len(diskSnap.BlockDevices))
	idleLoops := 0
	for i, d := range diskSnap.BlockDevices {
		if loopDevice(d.Name) && d.BusyPercent == 0 && d.ReadBytesPerSec+d.WriteBytesPerSec == 0 {
			idleLoops++
			continue
		}
		busies = append(busies, float64(d.BusyPercent))
		c.LabelAtoms(deviceAtoms(i, d.Name, fmt.Sprintf("%d%% busy · %s/s read · %s/s written", d.BusyPercent,
			humanBytes(d.ReadBytesPerSec), humanBytes(d.WriteBytesPerSec)))).Send()
	}
	if idleLoops > 0 {
		for rt := range c.RichTextLabel(fmt.Sprintf("%d idle loop devices are left out", idleLoops)) {
			rt.Small().Weak()
		}
	}
	// Whether one device is hot while the others idle.
	inst.renderPerDeviceDistsummary(
		inst.diskDistsumDigest, busies,
		"Busy, across devices", "disk-distsum", "app.imztop.event.disk.busy.per_device.pct",
		time.UnixMilli(snap.SampledAtUnixMs), formatPercent,
	)

	if times := snap.HistoryTimeUnixSec; len(times) >= 2 {
		inst.renderRateHistoryPlot(times, ratePlotSpec{
			plotID:            "disk-io-plot",
			primaryByDev:      snap.HistoryDiskReadByDev,
			secondaryByDev:    snap.HistoryDiskWriteByDev,
			primaryDevLabel:   "read",
			secondaryDevLabel: "written",
			primarySum:        snap.HistoryDiskRead,
			secondarySum:      snap.HistoryDiskWrite,
			primarySumLabel:   "All read",
			secondarySumLabel: "All written",
		})
	}

	sectionhead.New("Space").Send()
	for i, m := range diskSnap.Mounts {
		if !m.Real {
			continue
		}
		for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
			var frac float32
			if m.Capacity.TotalBytes > 0 {
				frac = float32(m.Capacity.UsedBytes) / float32(m.Capacity.TotalBytes)
			}
			c.Label(fmt.Sprintf("%s · %s · %s of %s in use", m.MountPoint, m.FSType,
				humanBytes(m.Capacity.UsedBytes), humanBytes(m.Capacity.TotalBytes))).Truncate().Send()
			c.ProgressBar(frac).
				Text(fmt.Sprintf("%.1f%%", frac*100)).
				Fill(colorDiskFill).
				Send()
			c.AddSpace(inst.spaceInner())
		}
	}
}

func trimTo(s string, n int) (out string) {
	if len(s) <= n {
		out = s
		return
	}
	out = s[:n-1] + "…"
	return
}

// loopDevice reports whether a block device is a file mounted as one.
func loopDevice(name string) bool { return strings.HasPrefix(name, "loop") }

// deviceAtoms is one device's line in a list: the marker in the colour of its
// line in the plot, its name and its figures.
func deviceAtoms(i int, name, figures string) typed.RetainedFffiHolderTyped[c.AtomsS] {
	return c.Atoms().BeginRichTextColored(markerColor(i), colorBgClear, "● ").End().
		BeginRichText(name + "  ").Strong().End().Text(figures).Keep()
}
