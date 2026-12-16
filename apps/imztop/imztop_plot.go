package imztop

import (
	"time"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// beginTimePlot opens the app's standard history plot (ADR-0149 SD7 —
// the panels moved off the egui_plot bridge onto the implot port): fills
// the pane width (R18 available-size, one frame behind), x follows the
// rolling data window until panned or zoomed (a double-click resumes
// following), local-time calendar ticks on x, and the ticks of yTicks over
// [yTickLo, yTickHi] on y, written by notator (nil for bare numbers). Callers declare series, then End.
//
// The y axis is pinned to the tick layout's own view rather than refitted
// to the data. implot drops ticks outside the visible range, so an axis
// that fits the data cannot show the nice-number tick above it — the top
// label simply vanishes, and a request for ~5 ticks lands as two or three.
// Pinning is also what makes the callers' padding mean anything: they pass
// the range they want the axis to have. Only a degenerate layout falls back
// to refitting, and then with a zero floor.
func (inst *App) beginTimePlot(id string, height float32, ylabel string, notator finddivisions.NotatorI, yTickLo, yTickHi float64) *implot.Plot {
	// One probe slot per plot id, threaded through the instance's id stack so
	// it is window-unique too. NOT CaptureAvailableSize: that register is a
	// single process-wide slot the frame's last capture wins, and imztop's
	// default layout renders the right-hand leaf (Network / Disk / GPU, ~27% of
	// the width) AFTER the wide left leaf — so every plot and heatmap on the
	// left was sized by the narrow column beside it.
	w, _, _ := c.CapturePaneSize(inst.paneProbeSeq("plot#" + id))
	if !(w >= 200) { // no probe has landed yet
		w = 600
	}
	yAxis, yAxisOk := yTicks(yTickLo, yTickHi, notator, inst.yTickStep[id])
	if yAxisOk {
		if inst.yTickStep == nil {
			inst.yTickStep = make(map[string]float64, 4)
		}
		inst.yTickStep[id] = yAxis.Step
	}
	yFlags := implot.AxisFlagsAutoFit
	if yAxisOk {
		yFlags = implot.AxisFlagsNone
	}
	p := implot.Begin(inst.ids, id, w-8, height)
	p.SetupAxes("", ylabel, implot.AxisFlagsFollow, yFlags)
	p.SetupAxisScale(implot.AxisX1, implot.ScaleTime).SetupAxisTimeZone(implot.AxisX1, time.Local)
	p.SetupAxisNotation(implot.AxisY1, notator)
	if yAxisOk {
		p.SetupAxisTicks(implot.AxisY1, yAxis.TickValues, yAxis.TickLabels)
		p.SetupAxisLimits(implot.AxisY1, yAxis.ViewMin, yAxis.ViewMax, implot.CondAlways)
	} else {
		p.IncludeY(0)
	}
	return p
}
