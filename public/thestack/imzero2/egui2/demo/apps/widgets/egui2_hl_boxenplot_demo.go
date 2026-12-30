package widgets

import (
	"math/rand"
	"sort"

	"github.com/stergiotis/boxer/public/analytics/stats/letterval"
	"github.com/stergiotis/boxer/public/analytics/stats/tdigest"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/boxenplot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// =============================================================================
// boxenplot widget demo — letter-value plots over four pre-built digests
//
// Four samples of normal variables are fed into TDigests at init and drawn
// side by side in one plot, a column each. The controls pick what is drawn
// past the last box, the colouring and the shrink per box.
// =============================================================================

type boxenplotDemoState struct {
	outlierModeIdx int     // 0=Auto, 1=Points, 2=Count, 3=None
	colorIdx       int     // index into bpColorOptions
	shrink         float64 // per-depth box width multiplier
}

type bpDist struct {
	name     string
	digest   *tdigest.TDigest
	extremes []float64 // bottom-K + top-K for OutlierModePoints
}

var (
	bpDistributions = buildBpDistributions()

	bpOutlierModes = []struct {
		label string
		mode  boxenplot.OutlierModeE
		tip   string
	}{
		{"Auto", boxenplot.OutlierModeAuto, "Dots while few values lie past the last box, their count from 20 on"},
		{"Dots", boxenplot.OutlierModePoints, "The eight smallest and eight largest values, where they lie past the last box"},
		{"Count", boxenplot.OutlierModeCount, "How many values are expected past each end"},
		{"None", boxenplot.OutlierModeNone, "Nothing past the last box"},
	}

	bpColorOptions = []struct {
		label string
		tip   string
	}{
		{"By column", "One colour per distribution, fading with depth"},
		{"By depth", "The sequential palette of the session's accessibility preset"},
		{"High contrast", "The palette of the high-contrast preset"},
		{"Monochrome", "The palette of the monochrome preset"},
	}
)

func init() {
	registry.Register(registry.Demo{
		Name:     "boxenplot",
		Category: "Charts & plots",
		Title:    icons.IconChartBar + " boxenplot",
		Stage:    [2]float32{1024, 700},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindUX,
		Description: "Several distributions side by side, tails included: the widest box of " +
			"a column holds the middle half of its values, and each narrower one adds half of " +
			"what is left (letter-value plot, Hofmann, Wickham and Kafadar 2017). Drawn from " +
			"streaming digests, 10,000 values each.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			return &boxenplotDemoState{shrink: 0.85}
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoBoxenplot(ids, state.(*boxenplotDemoState))
		},
		SourceFunc: demoBoxenplot,
	})
}

func demoBoxenplot(ids *c.WidgetIdStack, st *boxenplotDemoState) {
	// --- Controls ---------------------------------------------------------
	for range c.Horizontal().KeepIter() {
		c.Label("Past the last box").Send()
		outliers := selector.Segmented(ids, "outliers", &st.outlierModeIdx)
		for i, opt := range bpOutlierModes {
			outliers = outliers.OptionIcon(i, "", opt.label, opt.tip)
		}
		outliers.Send()
		c.AddSpace(gapSections())
		c.Label("Shrink per box").Send()
		c.SliderF64(ids.PrepareStr("bp-shrink"), st.shrink, 0.40, 1.00).
			SendRespVal(&st.shrink)
	}
	for range c.Horizontal().KeepIter() {
		c.Label("Colour").Send()
		colors := selector.Segmented(ids, "colors", &st.colorIdx)
		for i, opt := range bpColorOptions {
			colors = colors.OptionIcon(i, "", opt.label, opt.tip)
		}
		colors.Send()
	}
	c.AddSpace(padInner())

	// --- Plot ------------------------------------------------------------
	style := boxenplot.Style{OutlierMode: bpOutlierModes[st.outlierModeIdx].mode, WidthShrink: st.shrink}
	switch bpColorOptions[st.colorIdx].label {
	case "High contrast":
		style.Palette = styletokens.SequentialBatlowK
		style.PaletteTStart, style.PaletteTEnd = 0.10, 0.95
	case "Monochrome":
		style.Palette = styletokens.SequentialGrayC
	}

	p := implot.Begin(ids, "##bp-plot", 940, 400)
	ticks, names := make([]float64, len(bpDistributions)), make([]string, len(bpDistributions))
	for i, d := range bpDistributions {
		ticks[i], names[i] = float64(i), d.name
	}
	p.SetupAxisTicks(implot.AxisX1, ticks, names)
	p.SetupAxes("", "value", implot.AxisFlagsNone, implot.AxisFlagsNone)
	p.NoLegend().NoMouseText()
	p.IncludeX(-0.6)
	p.IncludeX(float64(len(bpDistributions)) - 0.4)
	var ch boxenplot.Crosshair
	for i, d := range bpDistributions {
		rs := style
		if st.colorIdx == 0 {
			rs.Hue = color.Hex(styletokens.QualitativeCycle(i).AsHex())
		}
		in := boxenplot.Input{Style: rs, Argument: float64(i), Levels: letterval.RecommendedLevels(d.digest),
			Extremes: d.extremes, Name: d.name, N: d.digest.Count()}
		if maybe := boxenplot.At(p, in); maybe.Valid {
			ch = maybe
		}
		boxenplot.Paint(p, in)
	}
	boxenplot.PaintCrosshair(p, style, ch)
	p.End()

	c.AddSpace(padInner())
	boxenplot.WriteStatusLineVerbose(ch)
}

// buildBpDistributions seeds four TDigests with synthetic Gaussian
// variants and pre-extracts the bottom-K + top-K extremes so
// OutlierModePoints has authentic data to draw. K=8 matches
// letterval.MinTailCount.
func buildBpDistributions() (out []*bpDist) {
	type variant struct {
		name string
		mu   float64
		sig  float64
		seed int64
	}
	variants := []variant{
		{"mean 0, sd 1", 0.0, 1.0, 11},
		{"mean 0, sd 2", 0.0, 2.0, 22},
		{"mean 2, sd 1", 2.0, 1.0, 33},
		{"mean -1, sd 0.5", -1.0, 0.5, 44},
	}
	const n = 10_000
	const k = 8
	out = make([]*bpDist, 0, len(variants))
	for _, v := range variants {
		rnd := rand.New(rand.NewSource(v.seed))
		data := make([]float64, n)
		for i := range data {
			data[i] = v.mu + v.sig*rnd.NormFloat64()
		}
		d := tdigest.NewTDigest()
		for _, x := range data {
			d.Push(x)
		}
		sorted := make([]float64, len(data))
		copy(sorted, data)
		sort.Float64s(sorted)
		extremes := make([]float64, 0, 2*k)
		extremes = append(extremes, sorted[:k]...)
		extremes = append(extremes, sorted[len(sorted)-k:]...)
		out = append(out, &bpDist{
			name:     v.name,
			digest:   d,
			extremes: extremes,
		})
	}
	return
}
