package imztop

import (
	"fmt"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

func (inst *App) renderGPUPanel(snap *PublishedSnapshot) {
	if snap.LatestGPU == nil {
		inst.noFigures(snap, sysmsnap.DomainGPU, "GPU")
		return
	}
	if len(snap.LatestGPU.Devices) == 0 {
		c.Label("No GPU was found.").Send()
		return
	}
	for i, d := range snap.LatestGPU.Devices {
		for range c.IdScope(inst.ids.PrepareSeq(uint64(0x500 + i))) {
			facts := []string{fmt.Sprintf("%d%% busy", d.BusyPercent)}
			if d.MemoryTotalBytes > 0 {
				facts = append(facts, fmt.Sprintf("%s of %s memory in use", humanBytes(d.MemoryUsedBytes), humanBytes(d.MemoryTotalBytes)))
			}
			if d.PowerWatts > 0 {
				facts = append(facts, fmt.Sprintf("%.1f W", d.PowerWatts))
			}
			if d.TempC > 0 {
				facts = append(facts, fmt.Sprintf("%.0f °C", d.TempC))
			}
			if d.FreqMHz > 0 {
				facts = append(facts, gpuClock(d))
			}
			c.LabelAtoms(deviceAtoms(i, gpuName(int(d.Index)), d.Vendor+" "+d.Name)).Send()
			c.Label(strings.Join(facts, " · ")).Send()
			c.AddSpace(inst.spaceInner())
		}
	}

	// Whether one device is hot while the others idle.
	busies := make([]float64, 0, len(snap.LatestGPU.Devices))
	for _, d := range snap.LatestGPU.Devices {
		busies = append(busies, float64(d.BusyPercent))
	}
	c.AddSpace(inst.spaceInner())
	inst.renderPerDeviceDistsummary(
		inst.gpuDistsumDigest, busies,
		"Busy, across devices", "gpu-distsum", "app.imztop.event.gpu.busy.per_device.pct",
		time.UnixMilli(snap.SampledAtUnixMs), formatPercent,
	)

	times := snap.HistoryTimeUnixSec
	if len(times) < 2 {
		return
	}
	drew := false
	for _, dev := range snap.HistoryGPUBusyPerDev {
		if len(dev) == len(times) {
			drew = true
			break
		}
	}
	if !drew {
		return
	}
	c.AddSpace(inst.spaceTight())
	p := inst.beginTimePlot("##gpu-busy", 144, "%", nil, 0, 100)
	for i, dev := range snap.HistoryGPUBusyPerDev {
		if len(dev) != len(times) {
			continue
		}
		inst.smooth.Line(p, gpuName(i), times, dev, markerColor(i), 1.8)
	}
	p.SetNextColor(colorGridLine.Literal()).SetNextWeight(0.5)
	p.InfLinesH("100%", []float64{100})
	p.End()
}

// gpuClock is a device's clock, and what holds it down where the driver
// says so.
func gpuClock(d sysmsnap.GPUDevice) (s string) {
	s = fmt.Sprintf("%d MHz", d.FreqMHz)
	if d.LimitedBy != sysmsnap.GPULimitNone {
		s += ", held down by " + d.LimitedBy.String()
	}
	return
}

// gpuName is one device's name in the list and in the plot.
func gpuName(index int) string { return fmt.Sprintf("GPU %d", index) }
