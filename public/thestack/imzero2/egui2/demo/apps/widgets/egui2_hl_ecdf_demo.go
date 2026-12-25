package widgets

import (
	"fmt"
	"math/rand"
	"sort"

	"github.com/stergiotis/boxer/public/analytics/stats/ecdfbands"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/ecdf"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// =============================================================================
// ecdf widget demo — empirical CDF with a simultaneous confidence band
//
// Three synthetic samples, sorted at init. One is drawn at a time, with the
// band's family and its confidence to choose, and the readout below the plot.
// =============================================================================

type ecdfDemoState struct {
	sampleIdx int
	methodIdx int
	alphaIdx  int
	// resetRequested is a one-frame latch set by the "Reset zoom" button and
	// consumed in the plot block (forwarded to PlotFluid.ResetBounds), so the
	// programmatic auto-fit fires exactly on the frame the button was clicked.
	resetRequested bool
}

type ecdfSample struct {
	name   string
	sorted []float64
}

var (
	ecdfDemoSamples = buildEcdfDemoSamples()

	ecdfDemoMethods = []struct {
		label  string
		method ecdfbands.BandMethodE
		tip    string
	}{
		{"Berk-Jones", ecdfbands.BandMethodBerkJones, "Narrow in the tails, close to DKW in the middle. The widget's default."},
		{"DKW-Massart", ecdfbands.BandMethodDKW, "The same height everywhere, from a closed formula."},
		{"Equal precision", ecdfbands.BandMethodEqualPrecision, "As wide as the curve is uncertain at each value, cut off at the ends."},
		{"Higher criticism", ecdfbands.BandMethodHigherCriticism, "Sensitive to the extreme tails."},
	}

	ecdfDemoAlphas = []float64{0.10, 0.05, 0.01}

	// Fixed quarter-point ticks: the grid lines cross the curve at the
	// quartiles and the median.
	ecdfDemoYTickVals   = []float64{0, 0.25, 0.5, 0.75, 1}
	ecdfDemoYTickLabels = []string{"0%", "25%", "50%", "75%", "100%"}
)

func init() {
	registry.Register(registry.Demo{
		Name:     "ecdf",
		Category: "Charts & plots",
		Title:    icons.IconChartLine + " ecdf",
		Stage:    [2]float32{960, 640},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindUX,
		Description: "How the values of a sample are spread: the curve is the " +
			"share of them at or below each value, and the shaded band is where " +
			"the true curve lies with the chosen confidence, everywhere at once. " +
			"Four families of band (analytics/stats/ecdfbands) differ in where " +
			"along the curve they are narrow.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			state = &ecdfDemoState{
				sampleIdx: 0,
				methodIdx: 0,
				alphaIdx:  1, // α = 0.05
			}
			return
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoEcdf(ids, state.(*ecdfDemoState))
		},
		SourceFunc: demoEcdf,
	})
}

func demoEcdf(ids *c.WidgetIdStack, st *ecdfDemoState) {
	// --- Controls ---------------------------------------------------------
	sep := func() { c.AddSpace(gapSections()) }
	for range c.Horizontal().KeepIter() {
		c.Label("Sample").Send()
		sample := selector.Segmented(ids, "sample", &st.sampleIdx)
		for i, s := range ecdfDemoSamples {
			sample = sample.Option(i, s.name)
		}
		sample.Send()
		sep()
		c.Label("Confidence").Send()
		confidence := selector.Segmented(ids, "confidence", &st.alphaIdx)
		for i, a := range ecdfDemoAlphas {
			confidence = confidence.Option(i, fmt.Sprintf("%.0f%%", (1-a)*100))
		}
		confidence.Send()
	}
	for range c.Horizontal().KeepIter() {
		c.Label("Band").Send()
		band := selector.Segmented(ids, "band", &st.methodIdx)
		for i, m := range ecdfDemoMethods {
			band = band.OptionIcon(i, "", m.label, m.tip)
		}
		band.Send()
		sep()
		if c.Button(ids.PrepareStr("ecdf-reset-zoom"), c.Atoms().Text("Reset zoom").Keep()).
			HoverText("Fit the view again. A double-click on the plot does the same.").
			SendResp().HasPrimaryClicked() {
			st.resetRequested = true
		}
	}
	c.AddSpace(padInner())

	// --- Plot ------------------------------------------------------------
	method := ecdfDemoMethods[st.methodIdx].method
	alpha := ecdfDemoAlphas[st.alphaIdx]
	sample := ecdfDemoSamples[st.sampleIdx]

	in := ecdf.Input{
		Style:  ecdf.Style{Method: method, Alpha: alpha, SeriesName: sample.name},
		Sorted: sample.sorted,
		Band:   ecdf.BandExact,
	}

	// The viewport constraints pin the outer view so zooming out cannot
	// strand the reader in empty space — ECDF support is naturally
	// [0, 1] on Y, and the sample's [min, max] bounds X; zooming in
	// remains unrestricted. FitNext (wired to the Reset zoom button above)
	// re-fits the view, as does a double-click.
	xLo, xHi := sample.sorted[0], sample.sorted[len(sample.sorted)-1]
	// Consume the one-frame reset latch set by the Reset zoom button.
	resetZoom := st.resetRequested
	st.resetRequested = false
	p := implot.Begin(ids, "##ecdf-plot", 900, 380)
	p.SetupAxes("value", "at or below", implot.AxisFlagsNone, implot.AxisFlagsNone)
	p.SetupAxisTicks(implot.AxisY1, ecdfDemoYTickVals, ecdfDemoYTickLabels)
	p.SetupAxisLimitsConstraints(implot.AxisX1, xLo, xHi)
	p.SetupAxisLimitsConstraints(implot.AxisY1, 0, 1)
	p.IncludeY(0)
	p.IncludeY(1)
	p.NoLegend().NoMouseText()
	if resetZoom {
		p.FitNext()
	}
	ch := ecdf.At(p, in)
	_ = ecdf.Paint(p, in)
	ecdf.PaintCrosshair(p, in.Style, ch)
	p.End()

	c.AddSpace(padInner())
	ecdf.WriteStatusLine(ch)
}

// buildEcdfDemoSamples seeds three distinct sample shapes at moderate
// n. The size is chosen so the Moscovich-Nadler inversion runs in a
// few ms per (method, α) cell — the demo's combo toggles re-invert on
// every change, so we want it snappy.
func buildEcdfDemoSamples() []*ecdfSample {
	type variant struct {
		name string
		gen  func(rnd *rand.Rand) float64
		seed int64
		n    int
	}
	variants := []variant{
		{"Normal", func(rnd *rand.Rand) float64 { return rnd.NormFloat64() }, 11, 80},
		{"Uniform", func(rnd *rand.Rand) float64 { return rnd.Float64() }, 22, 80},
		{"Exponential", func(rnd *rand.Rand) float64 { return rnd.ExpFloat64() }, 33, 80},
	}
	out := make([]*ecdfSample, 0, len(variants))
	for _, v := range variants {
		rnd := rand.New(rand.NewSource(v.seed))
		data := make([]float64, v.n)
		for i := range data {
			data[i] = v.gen(rnd)
		}
		sort.Float64s(data)
		out = append(out, &ecdfSample{name: v.name, sorted: data})
	}
	return out
}
