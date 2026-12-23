package imztop

import (
	"fmt"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// rateNotation labels a rate axis: KiB/s, MiB/s or GiB/s, by its size.
var rateNotation = finddivisions.UnitsBinary("B/s")

// ratePlotSpec parameterises the shared rate-history plot used by the disk and
// network panels: two per-device series sets (primary/secondary — read/write or
// rx/tx) plus their aggregate Σ sums, all bytes/s over the shared time axis.
type ratePlotSpec struct {
	plotID                             string
	primaryByDev, secondaryByDev       []NamedSeries
	primaryDevLabel, secondaryDevLabel string // suffix after the device name, e.g. "R"/"W" or "rx"/"tx"
	primarySum, secondarySum           []float64
	primarySumLabel, secondarySumLabel string // full legend label, e.g. "Σ read"/"Σ rx"
}

// renderRateHistoryPlot draws spec as one line plot. A separator and
// outer-padding gap precede it so the Y-axis labels (which start at the plot
// rect's top edge) don't read as attached to the list above. Each device
// contributes one thin line per series set (the secondary set drawn without
// highlight); the two aggregate Σ series are thick lines, and the Y-ticks
// are scaled to the sums. Callers gate on len(times) >= 2.
func (inst *App) renderRateHistoryPlot(times []float64, spec ratePlotSpec) {
	c.AddSpace(inst.spaceInner())
	c.Separator().Horizontal().Send()
	c.AddSpace(inst.spaceOuter())
	p := inst.beginTimePlot("##"+spec.plotID, 168, "", rateNotation,
		0, rateUpperBound(spec.primarySum, spec.secondarySum))
	for i, s := range spec.primaryByDev {
		if len(s.Y) != len(times) {
			continue
		}
		inst.smooth.Line(p, fmt.Sprintf("%s %s", s.Name, spec.primaryDevLabel), times, s.Y, rateDeviceColor(i, len(spec.primaryByDev), false), 1.2)
	}
	for i, s := range spec.secondaryByDev {
		if len(s.Y) != len(times) {
			continue
		}
		inst.smooth.Line(p, fmt.Sprintf("%s %s", s.Name, spec.secondaryDevLabel), times, s.Y, rateDeviceColor(i, len(spec.primaryByDev), true), 1.2)
	}
	if len(spec.primarySum) == len(times) {
		inst.smooth.Line(p, spec.primarySumLabel, times, spec.primarySum, rateSumColor(false), 2.4)
	}
	if len(spec.secondarySum) == len(times) {
		inst.smooth.Line(p, spec.secondarySumLabel, times, spec.secondarySum, rateSumColor(true), 2.4)
	}
	p.End()
}

// rateDeviceColor is the colour of device i's line in a rate plot. The
// primary lines take the first n places of the qualitative cycle, so a
// device's line has the colour of its marker in the list above the plot, and
// the secondary ones the n after those. The cycle has seven colours: with
// more than three devices some repeat.
func rateDeviceColor(i, n int, secondary bool) color.Color {
	if secondary {
		i += n
	}
	return markerColor(i)
}

// rateSumColor is the colour of a Σ line. A sum is not one more device, so it
// takes a neutral, which no place of the cycle is, and no number of devices
// repeats it.
func rateSumColor(secondary bool) color.Color {
	if secondary {
		return color.Hex(styletokens.NeutralTextSecondary.AsHex())
	}
	return color.Hex(styletokens.NeutralTextExtreme.AsHex())
}
