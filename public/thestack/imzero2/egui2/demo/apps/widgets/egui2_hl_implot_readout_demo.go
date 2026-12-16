package widgets

import (
	"math"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

type implotReadoutState struct {
	xs, reads, writes []float64
}

func init() {
	registry.Register(registry.Demo{
		Name:        "implot_readout",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot hover readout beside a legend",
		Stage:       [2]float32{660, 560},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "Both legends are pinned bottom-right, where the hover readout stands by default. The first plot's readout takes the next free corner; the second plot's box of series values is drawn over the legend.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotReadoutState{}
			for i := range 121 {
				x := float64(i) / 10
				st.xs = append(st.xs, x)
				st.reads = append(st.reads, 40+30*math.Sin(x/2))
				st.writes = append(st.writes, 25+12*math.Cos(x/1.5))
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotReadoutState)
			plot := func(title string, perSeries bool) {
				for p := range implot.Scoped(ids, title, 620, 220) {
					p.SetupAxes("", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
					p.SetupLegendCorner(implot.LegendCornerBottomRight)
					if perSeries {
						p.HoverSeries()
					}
					p.Line("reads", st.xs, st.reads)
					p.Line("writes", st.xs, st.writes)
				}
			}
			plot("pointer position", false)
			plot("values per series", true)
		},
	})
}
