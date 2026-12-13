package widgets

import (
	"fmt"
	"math"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// implotSeriesLabelsState holds the three plots of the series-label demo:
// lines that end close together, lines beside series the legend keeps, and
// more lines than the plot has rows for names.
type implotSeriesLabelsState struct {
	keepLegend bool
	values     bool

	xs      []float64
	regions [][]float64
	names   []string

	demand, lo, hi, capacity []float64
	incidentXs, incidentYs   []float64

	manyYs [][]float64
}

func init() {
	registry.Register(registry.Demo{
		Name:        "implot_series_labels",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot series labels (lines named where they end)",
		Stage:       [2]float32{700, 900},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "SetupSeriesLabels names each line where it ends, in a gutter beside the plot, in place of its legend row. Names that would overlap move apart and keep their order; a line that ends early is named beside its end where the name has room and crosses no other line, and otherwise gets a dotted run to the gutter; a series that is not a line keeps its legend row, and a plot with more lines than rows for names draws its legend. Click a name to hide its series, as a legend row does. Values writes after each name the value its line is last seen at. Zoom in: a name follows the place its line leaves the view, and a line out of view has none.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotSeriesLabelsState{}
			st.names = []string{"North America", "Europe", "Asia Pacific", "Latin America", "Middle East and Africa", "Rest of world"}
			// Six curves from fixed phases, three of which end within a few
			// units of each other, and one whose data stops early.
			ends := []float64{62, 58.5, 57, 31, 22, 20.5}
			for k := range st.names {
				ys := make([]float64, 0, 48)
				for i := range 48 {
					t := float64(i) / 47
					ys = append(ys, ends[k]*(0.35+0.65*t*t)+3*math.Sin(float64(i)*0.45+float64(k)*1.7)*(1-t))
				}
				st.regions = append(st.regions, ys)
			}
			for i := range 48 {
				st.xs = append(st.xs, 2014+float64(i)/4)
			}
			for i := range 48 {
				t := float64(i)
				d := 40 + 12*math.Sin(t*0.21) + 0.35*t
				st.demand = append(st.demand, d)
				st.lo = append(st.lo, d-4-0.08*t)
				st.hi = append(st.hi, d+4+0.08*t)
				st.capacity = append(st.capacity, 50+10*math.Floor(t/16))
				if i%7 == 3 {
					st.incidentXs = append(st.incidentXs, st.xs[i])
					st.incidentYs = append(st.incidentYs, d+6)
				}
			}
			for k := range 14 {
				ys := make([]float64, 0, 48)
				for i := range 48 {
					ys = append(ys, float64(k)*3+float64(i)*0.05*float64(k%5)+math.Sin(float64(i)*0.3+float64(k)))
				}
				st.manyYs = append(st.manyYs, ys)
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotSeriesLabelsState)
			for range c.Horizontal().KeepIter() {
				c.Checkbox(ids.PrepareStr("sl-keep"), st.keepLegend, "Keep the legend").SendRespVal(&st.keepLegend)
				c.Checkbox(ids.PrepareStr("sl-values"), st.values, "Values").SendRespVal(&st.values)
			}
			opts := implot.SeriesLabelOptions{KeepLegend: st.keepLegend, Values: st.values}
			var stats [3]implot.SeriesLabelStats
			for p := range implot.Scoped(ids, "revenue by region: lines that end close together", 660, 300) {
				p.SetupAxes("", "revenue", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupSeriesLabels(opts)
				for k, name := range st.names {
					n := len(st.xs)
					if k == 3 {
						n = 34 // this region's data stops early
					}
					p.Line(name, st.xs[:n], st.regions[k][:n])
				}
				stats[0] = p.SeriesLabelStats()
			}
			for p := range implot.Scoped(ids, "lines named, marks in the legend", 660, 240) {
				p.SetupAxes("", "load", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupSeriesLabels(opts)
				p.SetNextColor(p.SeriesColor("demand")&^0xff | 0x30)
				p.ShadedBetween("demand", st.xs, st.lo, st.hi)
				p.Line("demand", st.xs, st.demand)
				p.Stairs("capacity", st.xs, st.capacity)
				p.Scatter("incidents", st.incidentXs, st.incidentYs, implot.MarkerDiamond, 4)
				stats[1] = p.SeriesLabelStats()
			}
			for p := range implot.Scoped(ids, "fourteen lines in a plot with rows for fewer: the legend", 660, 190) {
				p.SetupAxes("", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupLegend(implot.LegendBelow)
				p.SetupSeriesLabels(opts)
				for k, ys := range st.manyYs {
					p.Line(fmt.Sprintf("sensor %02d", k+1), st.xs, ys)
				}
				stats[2] = p.SeriesLabelStats()
			}
			// One frame late: a plot's stats are its last End's.
			third := "names"
			if stats[2].Legend {
				third = "legend"
			}
			c.Label(fmt.Sprintf("Series labels: %d shown, %d beside, %d left · %d shown, %d left · %s",
				stats[0].Shown, stats[0].Beside, stats[0].Left, stats[1].Shown, stats[1].Left, third)).Send()
		},
	})
}
