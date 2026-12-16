package widgets

import (
	"math"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// implotDemoState holds the demo's series so the slices stay valid across
// the frame (implot.Line does not copy) and stable across frames.
type implotDemoState struct {
	xs, sin, cos, damped []float64
}

// implotM3State carries the M3 scales demo's series, and the two time
// plots' shared x range and crosshair (stable across frames, per the
// heap-pointer rule).
type implotM3State struct {
	tXs, tYs, tErr   []float64
	eXs              []float64
	e1Ys, e2Ys, e3Ys []float64
	tMin, tMax       float64
	cross            implot.CrosshairLink
	gesture          string
}

// implotM4State carries the M4 heatmap/histogram demo's data.
type implotM4State struct {
	smallVals, bigVals []float64
	cmSmall, cmBig     *colormap.Config
	samples            []float64
}

// implotM5State carries the M5 tools demo: the series plus the caller-held
// tool values (stable across frames, per the heap-pointer rule).
type implotM5State struct {
	xs, ys         []float64
	threshold      float64
	probeX, probeY float64
	limitY         float64
}

// implotM6State carries the M6 linked-subplots demo's series.
type implotM6State struct {
	xs, a, b, c, d []float64
}

// implotModuleBars is n bars of a plausible ranking under module short
// names, the shape the data-catalog books put on a category axis
// (apps/sqlapplet/bookcodevol/vol-top.md). Past the list the names repeat
// with a suffix.
func implotModuleBars(n int) (labels []string, vals []float64, pos []float64) {
	names := []string{
		"clickhouse-go", "arrow-go", "zerolog", "protobuf", "grpc",
		"sqlite", "prometheus", "opentelemetry", "yaml.v3", "testify",
		"crypto", "net-http2", "goldmark", "uuid", "compress",
		"errors", "sync", "atomic", "unicode", "encoding",
		"reflect", "runtime", "strconv", "bufio", "regexp",
	}
	labels, vals, pos = make([]string, n), make([]float64, n), make([]float64, n)
	for i := range n {
		labels[i] = names[i%len(names)]
		if i >= len(names) {
			labels[i] += "-v2"
		}
		// Geometric decay off the leader.
		vals[i] = 900 * math.Exp(-float64(i)/9)
		pos[i] = float64(i)
	}
	return labels, vals, pos
}

// implotTicksState carries the tick-label demo's three category axes: the
// names, and the bar heights and positions that go under them.
type implotTicksState struct {
	few, some, many    []string
	fewV, someV, manyV []float64
	fewX, someX, manyX []float64
}

// implotM2State carries the M2 item-breadth demo's series.
type implotM2State struct {
	barXs, barYs     []float64
	scXs, scYs       []float64
	stairXs, stairYs []float64
	stemXs, stemYs   []float64
	shXs, shYs       []float64
}

// implotBarGroupsState carries the bar-groups demo's categories and
// per-series values (values[series][group]).
type implotBarGroupsState struct {
	quarters, regions, flows []string
	teams, states            []string
	qPos, tPos               []float64
	sales, cash, work        [][]float64
}

// implotLegendTableState carries the table legend demo's series: one
// latency line per service, with the cells its table legend shows.
type implotLegendTableState struct {
	xs     []float64
	names  []string
	series [][]float64
	cells  [][]implot.LegendCell
}

// implotM7State carries the M7 remainder demo's data: error-barred series,
// pie shares, digital channels with their analog overlay, and the
// caller-owned RGBA image.
type implotM7State struct {
	ebXs, ebBars, ebErr          []float64
	ebLXs, ebLYs, ebLNeg, ebLPos []float64
	pieLabels                    []string
	pieVals                      []float64
	digXs, digA, digB, digSin    []float64
	imgPix                       []uint32
	imgMarkX, imgMarkY           []float64
}

func init() {
	registry.Register(registry.Demo{
		Name:        "implot_m1",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot M1 (axes / ticks / lines / pan-zoom)",
		Stage:       [2]float32{660, 580},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "ADR-0149 M1 plot frame core: linear axes with located ticks, grid, clipped line series (NaN-split), drag pan, anchored wheel zoom, Shift+drag box-zoom, double-click fit.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotDemoState{}
			const n = 400
			st.xs = make([]float64, n)
			st.sin = make([]float64, n)
			st.cos = make([]float64, n)
			st.damped = make([]float64, n)
			for i := range n {
				x := float64(i) / float64(n-1) * 4 * math.Pi
				st.xs[i] = x
				st.sin[i] = math.Sin(x)
				st.cos[i] = 0.75 * math.Cos(x)
				st.damped[i] = math.Exp(-x/6) * math.Sin(3*x)
				// A NaN gap proves the split-at-NaN contract visibly.
				if i > 180 && i < 195 {
					st.damped[i] = math.NaN()
				}
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotDemoState)
			for p := range implot.Scoped(ids, "waves", 620, 380) {
				p.SetupAxes("x [rad]", "amplitude", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupAxisLimits(implot.AxisX1, 0, 4*math.Pi, implot.CondOnce)
				p.SetupAxisLimits(implot.AxisY1, -1.25, 1.25, implot.CondOnce)
				p.Line("sin(x)", st.xs, st.sin)
				p.Line("0.75·cos(x)", st.xs, st.cos)
				p.Line("damped (NaN gap)", st.xs, st.damped)
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_tick_labels",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot tick labels (callouts / stacking / thinning)",
		Stage:       [2]float32{660, 690},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "Category axes whose names do not fit, one rung of the label ladder each: eight sit centred on their ticks, fifteen slide and stack with a leader line back to the tick each names, forty-four thin to every k-th.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotTicksState{}
			st.few, st.fewV, st.fewX = implotModuleBars(8)
			st.some, st.someV, st.someX = implotModuleBars(15)
			st.many, st.manyV, st.manyX = implotModuleBars(44)
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotTicksState)
			bars := func(title string, labels []string, xs, ys []float64, h float32) {
				for p := range implot.Scoped(ids, title, 620, h) {
					p.SetupAxisTicks(implot.AxisX1, xs, labels)
					p.SetupAxisLimits(implot.AxisX1, -0.7, float64(len(xs))-0.3, implot.CondOnce)
					p.SetupAxes("", "bytes", implot.AxisFlagsNone, implot.AxisFlagsAutoFit)
					p.Bars("text_bytes", xs, ys, 0.7)
				}
			}
			bars("8 names — they fit", st.few, st.fewX, st.fewV, 165)
			bars("15 names — slid and stacked, with leader lines", st.some, st.someX, st.someV, 185)
			bars("44 names — thinned to every k-th", st.many, st.manyX, st.manyV, 165)
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_tick_labels_turned",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot tick labels, turned (slanted / a quarter)",
		Stage:       [2]float32{660, 700},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "Category axes with more names than two lanes hold, the rungs between stacking and thinning: twenty-six names are slanted, each ending at its tick, and thirty-six, on ticks too close for a slant, are turned a quarter and cut to the depth the band may take.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotTicksState{}
			st.some, st.someV, st.someX = implotModuleBars(26)
			st.many, st.manyV, st.manyX = implotModuleBars(36)
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotTicksState)
			bars := func(title string, labels []string, xs, ys []float64) {
				for p := range implot.Scoped(ids, title, 620, 260) {
					p.SetupAxisTicks(implot.AxisX1, xs, labels)
					p.SetupAxisLimits(implot.AxisX1, -0.7, float64(len(xs))-0.3, implot.CondOnce)
					p.SetupAxes("", "bytes", implot.AxisFlagsNone, implot.AxisFlagsAutoFit)
					p.Bars("text_bytes", xs, ys, 0.7)
				}
			}
			bars("26 names — slanted, each ending at its tick", st.some, st.someX, st.someV)
			bars("36 names — turned a quarter", st.many, st.manyX, st.manyV)
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_m2",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot M2 (items / legend)",
		Stage:       [2]float32{660, 580},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "ADR-0149 M2 item breadth on one plot: bars, scatter, stairs, stems, shaded, infinite reference lines — with a clickable legend below the plot (toggle visibility, hover to highlight).",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotM2State{}
			const n = 24
			for i := range n {
				x := float64(i)
				st.barXs = append(st.barXs, x)
				st.barYs = append(st.barYs, 2.2+1.6*math.Sin(x/3.2)+0.6*math.Cos(x/1.1))
				st.stairXs = append(st.stairXs, x)
				st.stairYs = append(st.stairYs, 5.4+1.1*math.Sin(x/4.5))
				st.stemXs = append(st.stemXs, x)
				st.stemYs = append(st.stemYs, -1.2+0.8*math.Sin(x/2.1))
			}
			const m = 60
			for i := range m {
				x := float64(i) / float64(m-1) * 23.0
				st.scXs = append(st.scXs, x)
				st.scYs = append(st.scYs, 7.4+0.7*math.Sin(x/1.7)+0.25*math.Cos(x*1.3))
				st.shXs = append(st.shXs, x)
				st.shYs = append(st.shYs, 9.4+0.6*math.Sin(x/2.6))
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotM2State)
			for p := range implot.Scoped(ids, "item breadth", 620, 400) {
				p.SetupAxes("x", "value", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupAxisLimits(implot.AxisX1, -0.8, 23.8, implot.CondOnce)
				p.SetupAxisLimits(implot.AxisY1, -2.6, 10.6, implot.CondOnce)
				p.SetupLegend(implot.LegendBelow)
				p.Bars("bars", st.barXs, st.barYs, 0.66)
				p.Stairs("stairs", st.stairXs, st.stairYs)
				p.Stems("stems", st.stemXs, st.stemYs, -2.2)
				p.Scatter("scatter", st.scXs, st.scYs, implot.MarkerDiamond, 3.5)
				p.Shaded("shaded", st.shXs, st.shYs, 8.8)
				p.InfLinesH("mean ref", []float64{4.6})
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_bar_groups",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot bar groups (grouped / stacked)",
		Stage:       [2]float32{660, 760},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "BarGroups, the port of PlotBarGroups: side-by-side groups, a vertical stack with a negative layer that stacks below zero, and a horizontal stack on a category axis. Hiding a stacked layer in the legend closes its gap.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			return &implotBarGroupsState{
				quarters: []string{"Q1", "Q2", "Q3", "Q4"},
				qPos:     []float64{0, 1, 2, 3},
				regions:  []string{"north", "south", "east"},
				sales:    [][]float64{{4, 5, 6, 5.5}, {3, 3.5, 2.5, 4}, {2, 2.5, 3.5, 3}},
				flows:    []string{"inflow", "transfers", "outflow"},
				cash:     [][]float64{{5, 4, 6, 7}, {1.5, -1, 2, -0.5}, {-3, -4.5, -2.5, -5}},
				teams:    []string{"api", "web", "data", "infra", "ml"},
				tPos:     []float64{0, 1, 2, 3, 4},
				states:   []string{"done", "in review", "open"},
				work:     [][]float64{{12, 8, 5, 9, 3}, {3, 5, 2, 1, 4}, {6, 2, 7, 3, 5}},
			}
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotBarGroupsState)
			for p := range implot.Scoped(ids, "grouped: sales by region", 620, 220) {
				p.SetupAxisTicks(implot.AxisX1, st.qPos, st.quarters)
				p.SetupAxisLimits(implot.AxisX1, -0.6, float64(len(st.qPos))-0.4, implot.CondOnce)
				p.SetupAxes("", "sales", implot.AxisFlagsNone, implot.AxisFlagsAutoFit)
				p.SetupLegend(implot.LegendRight)
				p.BarGroups(st.regions, st.sales, st.qPos, 0.7, 0)
			}
			for p := range implot.Scoped(ids, "stacked: cash flows, negatives below zero", 620, 240) {
				p.SetupAxisTicks(implot.AxisX1, st.qPos, st.quarters)
				p.SetupAxisLimits(implot.AxisX1, -0.6, float64(len(st.qPos))-0.4, implot.CondOnce)
				p.SetupAxes("", "cash", implot.AxisFlagsNone, implot.AxisFlagsAutoFit)
				p.SetupLegend(implot.LegendRight)
				p.BarGroups(st.flows, st.cash, st.qPos, 0.6, implot.BarGroupsStacked)
				p.InfLinesH("", []float64{0})
			}
			for p := range implot.Scoped(ids, "stacked horizontal: tickets by team", 620, 240) {
				p.SetupAxisTicks(implot.AxisY1, st.tPos, st.teams)
				p.SetupAxisLimits(implot.AxisY1, -0.6, float64(len(st.tPos))-0.4, implot.CondOnce)
				p.SetupAxes("tickets", "", implot.AxisFlagsAutoFit, implot.AxisFlagsNone)
				p.SetupLegend(implot.LegendRight)
				p.BarGroups(st.states, st.work, st.tPos, 0.6, implot.BarGroupsStacked|implot.BarGroupsHorizontal)
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_legend_table",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot legend table",
		Stage:       [2]float32{660, 580},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "A legend drawn as a table below the plot: per series its swatch, its label and the min, max, mean and last value the caller computed. A row click hides the series, a hover highlights it, a header click sorts by that column (ascending, descending, off); rows past a third of the canvas end in a \"+N more\" line.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotLegendTableState{}
			const n = 120
			for i := range n {
				st.xs = append(st.xs, float64(i))
			}
			for k, name := range []string{"checkout", "search", "auth", "catalog", "payments", "inventory", "recommendations", "shipping", "notifications", "billing"} {
				ys := make([]float64, n)
				lo, hi, sum := math.Inf(1), math.Inf(-1), 0.0
				for i := range n {
					x := float64(i)
					y := 20 + 6*float64(k) + 4*math.Sin(x/(7+float64(k))) + 2*math.Cos(x/3.3+float64(k))
					ys[i] = y
					lo, hi, sum = min(lo, y), max(hi, y), sum+y
				}
				ms := func(v float64) implot.LegendCell {
					return implot.MakeLegendCell(strconv.FormatFloat(v, 'f', 1, 64)+" ms", v)
				}
				st.names = append(st.names, name)
				st.series = append(st.series, ys)
				st.cells = append(st.cells, []implot.LegendCell{ms(lo), ms(hi), ms(sum / n), ms(ys[n-1])})
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotLegendTableState)
			for p := range implot.Scoped(ids, "latency by service", 620, 520) {
				p.SetupAxes("minute", "p99 latency (ms)", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupLegend(implot.LegendBelow)
				p.SetupLegendTable("Min", "Max", "Mean", "Last")
				for k, name := range st.names {
					p.LegendCells(name, st.cells[k]...)
					p.Line(name, st.xs, st.series[k])
				}
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_m3",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot M3 (time / log scales)",
		Stage:       [2]float32{660, 680},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "ADR-0149 M3 axis scales, three plots in one frame (the per-id R24 register at work): two Unix-seconds time axes with boundary-snapped ticks, sharing their range and a crosshair — hover either and both mark each series' value at that instant; a plain drag selects a time range and leaves the view alone, as a dashboard panel's does, Shift+drag box-zooms, and the last range gesture shows under them — and a log10 y axis with decade ticks turning exponentials into straight lines.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotM3State{}
			// Fixed epoch keeps the tour capture deterministic.
			base := float64(1_780_000_000)
			const n = 200
			for i := range n {
				tt := base + float64(i)/float64(n-1)*48*3600
				st.tXs = append(st.tXs, tt)
				st.tYs = append(st.tYs, 42+9*math.Sin(float64(i)/11)+3*math.Cos(float64(i)/3.1))
				st.tErr = append(st.tErr, 2+1.5*math.Sin(float64(i)/7+1)+0.6*math.Cos(float64(i)/2.3))
				x := float64(i) / float64(n-1) * 10
				st.eXs = append(st.eXs, x)
				st.e1Ys = append(st.e1Ys, math.Exp(x*0.9))
				st.e2Ys = append(st.e2Ys, 40*math.Exp(x*0.35))
				st.e3Ys = append(st.e3Ys, 3000*math.Exp(-x*0.4))
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotM3State)
			timePlot := func(p *implot.Plot, ylabel string) {
				p.SetupAxes("", ylabel, implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupAxisScale(implot.AxisX1, implot.ScaleTime)
				p.SetupAxisLinks(implot.AxisX1, &st.tMin, &st.tMax)
				p.SetupCrosshair(&st.cross)
				p.HoverSeries()
				p.DragSelects(implot.SelectX)
			}
			for p := range implot.Scoped(ids, "requests over 48 h", 620, 170) {
				timePlot(p, "rate")
				p.Line("rate", st.tXs, st.tYs)
				if vmin, vmax, kind, ok := p.RangeGesture(implot.AxisX1); ok {
					st.gesture = kind.String() + " to " + time.Unix(int64(vmin), 0).UTC().Format("Jan 2 15:04") +
						" – " + time.Unix(int64(vmax), 0).UTC().Format("Jan 2 15:04") + " UTC"
				}
			}
			for p := range implot.Scoped(ids, "errors over 48 h", 620, 170) {
				timePlot(p, "errors")
				p.Line("errors", st.tXs, st.tErr)
				if vmin, vmax, kind, ok := p.RangeGesture(implot.AxisX1); ok {
					st.gesture = kind.String() + " to " + time.Unix(int64(vmin), 0).UTC().Format("Jan 2 15:04") +
						" – " + time.Unix(int64(vmax), 0).UTC().Format("Jan 2 15:04") + " UTC"
				}
			}
			if st.gesture == "" {
				c.Label("Last range gesture: none yet").Send()
			} else {
				c.Label("Last range gesture: " + st.gesture).Send()
			}
			for p2 := range implot.Scoped(ids, "log-scale growth", 620, 240) {
				p2.SetupAxes("x", "value (log10)", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p2.SetupAxisScale(implot.AxisY1, implot.ScaleLog10)
				p2.SetupAxisLimits(implot.AxisY1, 0.5, 20000, implot.CondOnce)
				p2.Line("e^0.9x", st.eXs, st.e1Ys)
				p2.Line("40·e^0.35x", st.eXs, st.e2Ys)
				p2.Line("3000·e^-0.4x", st.eXs, st.e3Ys)
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_m4",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot M4 (heatmaps / histograms)",
		Stage:       [2]float32{660, 580},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "ADR-0149 M4: a small heatmap on the rect-batch route and a 256×160 field on the paintImage texture route (Viridis and Inferno via the colormap widget), plus a Sturges-binned histogram.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotM4State{}
			st.smallVals = make([]float64, 24*14)
			for r := range 14 {
				for cix := range 24 {
					st.smallVals[r*24+cix] = math.Sin(float64(cix)/3.5) * math.Cos(float64(r)/2.2)
				}
			}
			st.cmSmall = colormap.NewConfig(colormap.Viridis8, -1, 1)
			st.bigVals = make([]float64, 256*160)
			for r := range 160 {
				for cix := range 256 {
					x := float64(cix) / 32.0
					y := float64(r) / 24.0
					st.bigVals[r*256+cix] = math.Sin(x)*math.Cos(y) + 0.4*math.Sin(2.4*x+1.7*y)
				}
			}
			st.cmBig = colormap.NewConfig(colormap.Inferno8, -1.4, 1.4)
			// Deterministic LCG samples: a Gaussian-ish sum of uniforms.
			lcg := uint64(88172645463325252)
			next := func() float64 {
				lcg = lcg*6364136223846793005 + 1442695040888963407
				return float64(lcg>>11) / float64(1<<53)
			}
			for range 4000 {
				s := 0.0
				for range 6 {
					s += next()
				}
				st.samples = append(st.samples, s)
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotM4State)
			for p := range implot.Scoped(ids, "heatmaps: rect route / texture route", 620, 250) {
				p.SetupAxes("", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupAxisLimits(implot.AxisX1, 0, 21, implot.CondOnce)
				p.SetupAxisLimits(implot.AxisY1, 0, 10, implot.CondOnce)
				p.Heatmap("small (336 rects)", st.smallVals, 14, 24, st.cmSmall, 0, 0, 10, 10)
				p.Heatmap("big (256x160 texture)", st.bigVals, 160, 256, st.cmBig, 11, 0, 21, 10)
			}
			for p2 := range implot.Scoped(ids, "histograms", 620, 250) {
				p2.SetupAxes("value", "count", implot.AxisFlagsAutoFit, implot.AxisFlagsAutoFit)
				p2.Histogram("histogram", st.samples, 0, false)
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_m5",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot M5 (drag tools / annotations / tags)",
		Stage:       [2]float32{660, 580},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "ADR-0149 M5 tools: a draggable x threshold line and horizontal limit line with axis tags, a draggable probe point with a clamped annotation callout — drag tools win the hit-test over plot pan — and a right-click context menu with the fit actions.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotM5State{threshold: 7.5, probeX: 3.2, probeY: 0.6, limitY: -0.8}
			const n = 300
			for i := range n {
				x := float64(i) / float64(n-1) * 4 * math.Pi
				st.xs = append(st.xs, x)
				st.ys = append(st.ys, math.Sin(x)*math.Exp(-x/12))
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotM5State)
			for p := range implot.Scoped(ids, "tools", 620, 420) {
				p.SetupAxes("x", "y", implot.AxisFlagsNone, implot.AxisFlagsNone)
				p.SetupAxisLimits(implot.AxisX1, 0, 4*math.Pi, implot.CondOnce)
				p.SetupAxisLimits(implot.AxisY1, -1.2, 1.2, implot.CondOnce)
				p.Line("signal", st.xs, st.ys)
				p.DragLineX("threshold", &st.threshold, 0xdd8452ff)
				p.DragLineY("limit", &st.limitY, 0x55a868ff)
				p.DragPoint("probe", &st.probeX, &st.probeY, 0xc44e52ff)
				p.TagX(st.threshold, 0xdd8452ff)
				p.TagY(st.limitY, 0x55a868ff)
				p.Annotation(st.probeX, st.probeY, 18, -24, 0xc44e52ff, true,
					"probe")
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_m7",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot M7 (error bars / pie / digital / image)",
		Stage:       [2]float32{660, 690},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "ADR-0149 M7 remainder: (a)symmetric error whiskers merged into their series' legend entry, a pie with per-slice legend toggles, bottom-pinned digital channels (immune to y pan/zoom), and an RGBA image in plot space.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotM7State{}
			// Error bars: five bars with symmetric errors, a trend line
			// with asymmetric errors.
			st.ebXs = []float64{1, 2, 3, 4, 5}
			st.ebBars = []float64{2.3, 3.8, 3.1, 4.4, 2.9}
			st.ebErr = []float64{0.35, 0.5, 0.28, 0.6, 0.4}
			for i := range 21 {
				x := 0.6 + float64(i)/20*4.4
				st.ebLXs = append(st.ebLXs, x)
				st.ebLYs = append(st.ebLYs, 5.4+0.5*math.Sin(x*1.4))
				st.ebLNeg = append(st.ebLNeg, 0.12)
				st.ebLPos = append(st.ebLPos, 0.3)
			}
			// Pie: fibonacci shares, auto-normalized (sum > 1).
			st.pieLabels = []string{"A", "B", "C", "D", "E"}
			st.pieVals = []float64{1, 1, 2, 3, 5}
			// Digital: two logic channels (one with a NaN gap) + analog sin.
			const n = 300
			for i := range n {
				x := float64(i) / float64(n-1) * 10
				st.digXs = append(st.digXs, x)
				hi := 0.0
				if math.Sin(x) > 0 {
					hi = 1
				}
				st.digA = append(st.digA, hi)
				sq := 0.0
				if math.Mod(x, 2) < 1 {
					sq = 1
				}
				if x > 6.2 && x < 6.8 {
					sq = math.NaN() // proves the run-split contract
				}
				st.digB = append(st.digB, sq)
				st.digSin = append(st.digSin, math.Sin(x))
			}
			// Image: a 48×48 plasma field, RGBA 0xRRGGBBAA, row 0 = top.
			const side = 48
			st.imgPix = make([]uint32, side*side)
			for r := range side {
				for cix := range side {
					fx := float64(cix) / side * 6
					fy := float64(r) / side * 6
					v := math.Sin(fx) + math.Cos(fy) + math.Sin((fx+fy)/2)
					rr := uint32(128 + 90*math.Sin(v*math.Pi/3))
					gg := uint32(128 + 90*math.Sin(v*math.Pi/3+2.1))
					bb := uint32(128 + 90*math.Sin(v*math.Pi/3+4.2))
					st.imgPix[r*side+cix] = rr<<24 | gg<<16 | bb<<8 | 0xff
				}
			}
			st.imgMarkX = []float64{0.7, 1.6, 2.5, 3.4}
			st.imgMarkY = []float64{0.8, 2.9, 1.5, 3.3}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotM7State)
			for range c.Horizontal().KeepIter() {
				for p := range implot.Scoped(ids, "error bars", 306, 236) {
					p.SetupAxes("", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
					p.SetupAxisLimits(implot.AxisX1, 0.2, 5.8, implot.CondOnce)
					p.SetupAxisLimits(implot.AxisY1, 0, 6.4, implot.CondOnce)
					p.Bars("bars", st.ebXs, st.ebBars, 0.55)
					p.ErrorBars("bars", st.ebXs, st.ebBars, st.ebErr, st.ebErr)
					p.Line("trend", st.ebLXs, st.ebLYs)
					p.ErrorBars("trend", st.ebLXs, st.ebLYs, st.ebLNeg, st.ebLPos)
				}
				for p2 := range implot.Scoped(ids, "pie (fib shares)", 306, 236) {
					p2.SetupAxes("", "",
						implot.AxisFlagsNoGrid|implot.AxisFlagsNoTickLabels,
						implot.AxisFlagsNoGrid|implot.AxisFlagsNoTickLabels)
					p2.SetupAxisLimits(implot.AxisX1, 0, 1, implot.CondOnce)
					p2.SetupAxisLimits(implot.AxisY1, 0, 1, implot.CondOnce)
					p2.Pie(st.pieLabels, st.pieVals, 0.5, 0.5, 0.42, 90, "%.0f")
				}
			}
			for range c.Horizontal().KeepIter() {
				for p3 := range implot.Scoped(ids, "digital + analog", 306, 236) {
					p3.SetupAxes("t [s]", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
					p3.SetupAxisLimits(implot.AxisX1, 0, 10, implot.CondOnce)
					p3.SetupAxisLimits(implot.AxisY1, -1.4, 1.4, implot.CondOnce)
					p3.Line("analog sin", st.digXs, st.digSin)
					p3.Digital("d0: sin>0", st.digXs, st.digA)
					p3.Digital("d1: square", st.digXs, st.digB)
				}
				for p4 := range implot.Scoped(ids, "image", 306, 236) {
					p4.SetupAxes("", "", implot.AxisFlagsNone, implot.AxisFlagsNone)
					p4.SetupAxisLimits(implot.AxisX1, -0.3, 4.3, implot.CondOnce)
					p4.SetupAxisLimits(implot.AxisY1, -0.3, 4.3, implot.CondOnce)
					p4.Image("plasma", st.imgPix, 48, 48, 0, 0, 4, 4, 1)
					p4.Scatter("probes", st.imgMarkX, st.imgMarkY, implot.MarkerCross, 4.5)
				}
			}
		},
	})
	registry.Register(registry.Demo{
		Name:        "implot_m6",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot M6 (subplots / linked axes)",
		Stage:       [2]float32{660, 580},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindMixed,
		Description: "ADR-0149 M6: a 2×2 subplot grid with all x axes linked (SetupAxisLinks, the upstream pointer contract) — pan or zoom any cell and the other three follow.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			st := &implotM6State{}
			const n = 240
			for i := range n {
				x := float64(i) / float64(n-1) * 12
				st.xs = append(st.xs, x)
				st.a = append(st.a, math.Sin(x))
				st.b = append(st.b, math.Cos(x*1.3)*0.8)
				st.c = append(st.c, math.Sin(x*0.7)+0.3*math.Sin(x*2.9))
				st.d = append(st.d, math.Exp(-x/8)*math.Cos(2*x))
			}
			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotM6State)
			series := [][]float64{st.a, st.b, st.c, st.d}
			names := []string{"sin x", "0.8 cos 1.3x", "mixed", "damped"}
			implot.Subplots(ids, "linked grid", 2, 2, 620, 440, implot.SubplotFlagsLinkAllX,
				func(sp *implot.SubplotCtx, row int, col int) {
					i := row*2 + col
					for p := range sp.Scoped(names[i]) {
						p.SetupAxisLimits(implot.AxisX1, 0, 12, implot.CondOnce)
						p.SetupAxisLimits(implot.AxisY1, -1.3, 1.3, implot.CondOnce)
						p.Line(names[i], st.xs, series[i])
					}
				})
		},
	})
}
