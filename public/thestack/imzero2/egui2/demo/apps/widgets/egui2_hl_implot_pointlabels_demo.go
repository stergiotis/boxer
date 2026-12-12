package widgets

import (
	"fmt"
	"math"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
)

// implotPointLabelsState holds the three labelled plots of the point-label
// demo: a small named scatter, a crowd, and peaks named on a line.
type implotPointLabelsState struct {
	leaders bool

	carWt, carMpg []float64
	carNames      []string

	crowdXs, crowdYs []float64
	crowdNames       []string

	lineXs, lineYs []float64
	peakXs, peakYs []float64
	peakNames      []string
}

func init() {
	registry.Register(registry.Demo{
		Name:        "implot_point_labels",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot point labels (callouts)",
		Stage:       [2]float32{700, 960},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "PointLabels names the points of a plot. A label sits beside its point where there is room; in a crowd it moves to free space on a leader line, and one with no room is left out. Labels keep clear of marks, of each other and of the leaders, and stay off a line where they can. Pan and zoom: labels ride with their points and keep their place while it is free. The checkbox turns the leaders off, which leaves the slots beside each point.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotPointLabelsState{leaders: true}
			// Motor Trend 1974 road tests: weight (1000 lb) against miles per gallon.
			st.carNames = []string{
				"Mazda RX4", "Mazda RX4 Wag", "Datsun 710", "Hornet 4 Drive", "Hornet Sportabout", "Valiant",
				"Duster 360", "Merc 240D", "Merc 230", "Merc 280", "Merc 280C", "Merc 450SE", "Merc 450SL",
				"Merc 450SLC", "Cadillac Fleetwood", "Lincoln Continental", "Chrysler Imperial", "Fiat 128",
				"Honda Civic", "Toyota Corolla", "Toyota Corona", "Dodge Challenger", "AMC Javelin", "Camaro Z28",
				"Pontiac Firebird", "Fiat X1-9", "Porsche 914-2", "Lotus Europa", "Ford Pantera L", "Ferrari Dino",
				"Maserati Bora", "Volvo 142E",
			}
			st.carWt = []float64{
				2.620, 2.875, 2.320, 3.215, 3.440, 3.460, 3.570, 3.190, 3.150, 3.440, 3.440, 4.070, 3.730,
				3.780, 5.250, 5.424, 5.345, 2.200, 1.615, 1.835, 2.465, 3.520, 3.435, 3.840, 3.845, 1.935,
				2.140, 1.513, 3.170, 2.770, 3.570, 2.780,
			}
			st.carMpg = []float64{
				21.0, 21.0, 22.8, 21.4, 18.7, 18.1, 14.3, 24.4, 22.8, 19.2, 17.8, 16.4, 17.3,
				15.2, 10.4, 10.4, 14.7, 32.4, 30.4, 33.9, 21.5, 15.5, 15.2, 13.3, 19.2, 27.3,
				26.0, 30.4, 15.8, 19.7, 15.0, 21.4,
			}
			// A crowd: four clumps from a fixed low-discrepancy walk, so the
			// picture is the same on every run.
			centers := [][3]float64{{2.2, 6.5, 0.55}, {6.0, 3.0, 0.8}, {7.5, 7.6, 0.4}, {4.2, 8.4, 0.3}}
			for i := range 140 {
				ce := centers[i%len(centers)]
				a := float64(i) * 2.399963 // the golden angle
				r := ce[2] * math.Sqrt(float64(i/len(centers)+1)/36)
				st.crowdXs = append(st.crowdXs, ce[0]+r*math.Cos(a)*1.6)
				st.crowdYs = append(st.crowdYs, ce[1]+r*math.Sin(a))
				st.crowdNames = append(st.crowdNames, fmt.Sprintf("%c%d", 'A'+i%len(centers), i/len(centers)+1))
			}
			for i := range 240 {
				x := float64(i) / 12
				y := math.Sin(x*1.9)*1.2 + math.Sin(x*0.61+1)*2 + 0.25*math.Sin(x*7.3)
				st.lineXs = append(st.lineXs, x)
				st.lineYs = append(st.lineYs, y)
			}
			for i := 2; i < len(st.lineXs)-2; i++ {
				y := st.lineYs[i]
				if y > st.lineYs[i-1] && y >= st.lineYs[i+1] && y > st.lineYs[i-2] && y > st.lineYs[i+2] {
					st.peakXs = append(st.peakXs, st.lineXs[i])
					st.peakYs = append(st.peakYs, y)
					st.peakNames = append(st.peakNames, fmt.Sprintf("peak %.2f at %.1f", y, st.lineXs[i]))
				}
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotPointLabelsState)
			c.Checkbox(ids.PrepareStr("pl-leaders"), st.leaders, "Leader lines").SendRespVal(&st.leaders)
			opts := pointlabel.Options{}
			if !st.leaders {
				opts.LeaderMax = -1
			}
			for p := range implot.Scoped(ids, "32 cars: weight against fuel economy", 660, 340) {
				p.SetupAxes("weight (1000 lb)", "miles per gallon", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupPointLabels(opts)
				p.NoLegend()
				p.Scatter("cars", st.carWt, st.carMpg, implot.MarkerCircle, 3)
				p.PointLabels(st.carWt, st.carMpg, st.carNames, 3)
			}
			for p := range implot.Scoped(ids, "a crowd: 140 named points in four clumps", 660, 340) {
				p.SetupAxes("", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupPointLabels(opts)
				p.NoLegend()
				p.Scatter("points", st.crowdXs, st.crowdYs, implot.MarkerCircle, 2.5)
				p.PointLabels(st.crowdXs, st.crowdYs, st.crowdNames, 2.5)
			}
			for p := range implot.Scoped(ids, "peaks named on a line", 660, 220) {
				p.SetupAxes("", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupPointLabels(opts)
				p.NoLegend()
				p.Line("signal", st.lineXs, st.lineYs)
				p.Scatter("peaks", st.peakXs, st.peakYs, implot.MarkerCircle, 3)
				p.PointLabels(st.peakXs, st.peakYs, st.peakNames, 3)
			}
		},
	})
}
