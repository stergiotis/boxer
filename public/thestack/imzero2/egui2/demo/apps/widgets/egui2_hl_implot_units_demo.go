package widgets

import (
	"math"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

type implotUnitsState struct {
	freqs, levels  []float64
	loads, medians []float64
	p99s           []float64
}

func init() {
	registry.Register(registry.Demo{
		Name:        "implot_units",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot axis units",
		Stage:       [2]float32{660, 560},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "SetupAxisNotation: the data is in hertz, seconds and shares of one; the axes, the hover readout and the values beside the line names take the prefix of their magnitude, or the notation of a function.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotUnitsState{}
			for i := range 301 {
				f := 868e6 + float64(i)*1e4
				st.freqs = append(st.freqs, f)
				st.levels = append(st.levels, 0.02+0.9*math.Exp(-math.Pow((f-869.525e6)/9e4, 2))+0.35*math.Exp(-math.Pow((f-868.3e6)/5e4, 2)))
			}
			for i := range 96 {
				load := float64(i) / 100
				st.loads = append(st.loads, load)
				st.medians = append(st.medians, 4e-4/(1-load))
				st.p99s = append(st.p99s, 3e-3/math.Pow(1-load, 1.6))
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotUnitsState)
			percent := finddivisions.NotatorFunc(implotPercent)
			for p := range implot.Scoped(ids, "band occupancy", 620, 220) {
				p.SetupAxes("frequency", "occupied", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupAxisNotation(implot.AxisX1, finddivisions.UnitsSI("Hz"))
				p.SetupAxisNotation(implot.AxisY1, percent)
				p.Line("occupied", st.freqs, st.levels)
			}
			for p := range implot.Scoped(ids, "response time under load", 620, 220) {
				p.SetupAxes("load", "time", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupAxisScale(implot.AxisY1, implot.ScaleLog10)
				p.SetupAxisNotation(implot.AxisX1, percent)
				p.SetupAxisNotation(implot.AxisY1, finddivisions.UnitsSeconds)
				p.SetupSeriesLabels(implot.SeriesLabelOptions{Values: true})
				p.Line("median", st.loads, st.medians)
				p.Line("p99", st.loads, st.p99s)
			}
		},
	})
}

// implotPercent writes a share of one as a percentage, with the decimals the
// axis needs for the share.
func implotPercent(v float64, decimals int) (text string) {
	return strconv.FormatFloat(100*v, 'f', max(decimals-2, 0), 64) + "%"
}
