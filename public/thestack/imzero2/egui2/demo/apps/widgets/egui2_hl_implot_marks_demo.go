package widgets

import (
	"math"
	"math/rand/v2"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colorscale"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

type implotMarksState struct {
	// Pointer fields first for minimal GC scan prefix.
	scContCM     *colormap.Config
	scContCS     *colorscale.ColorScale
	scDiscCM     *colormap.Config
	scDiscCS     *colorscale.ColorScale
	csContCM     *colormap.Config
	csContH      *colorscale.ColorScale
	csBinsCM     *colormap.Config
	csBinsH      *colorscale.ColorScale
	csBinsV      *colorscale.ColorScale
	csSymCM      *colormap.Config
	csSymH       *colorscale.ColorScale
	csPValCM     *colormap.Config
	csPValPropH  *colorscale.ColorScale
	csPValUnifH  *colorscale.ColorScale
	bandedHeatCM *colormap.Config

	// Tab 0: Bode RLC filter (dual Y1/Y2) and Dual X2/Y2 line-style gallery.
	bodeFreq    []float64
	bodeGain    []float64
	bodePhase   []float64
	styleX      []float64
	styleSolid  []float64
	styleUpper  []float64
	styleLower  []float64
	styleStairX []float64
	styleStairY []float64

	// Tab 1: Per-datum color + area-scaled scatter (continuous & discrete).
	scX, scY    []float64
	scColorVals []float64
	scSizeVals  []float64

	// Tab 2: Correlated 2D clusters + 2D asymmetric error bars & ellipses.
	clAX, clAY       []float64
	clBX, clBY       []float64
	errX, errY       []float64
	errXNeg, errXPos []float64
	errYNeg, errYPos []float64
	analyticEllipses []implot.EllipseSpec

	// Tab 3: Discrete-contour heatmap values.
	bandedHeat []float64

	tab          int
	scOutlineHex uint32
}

const marksHeatGrid = 88

var marksTabLabels = [...]string{
	"Dual Axes & Styles",
	"Encoded Scatter",
	"2D Errors & Ellipses",
	"Banded ColorScale",
}

func init() {
	registry.Register(registry.Demo{
		Name:        "implot_scientific_marks",
		Category:    "Graphics & canvas",
		Title:       icons.IconChartLine + " implot axes & marks",
		Stage:       [2]float32{960, 440},
		Flags:       registry.DemoFlagNone,
		Kind:        registry.DemoKindMixed,
		Description: "Secondary axes (AxisX2/AxisY2), arc-length-continuous line styles (Solid/Dashed/Dotted/DashDot), per-datum color and area-proportional size ScatterStyled, 2D asymmetric ErrorBarsXY, covariance/confidence ellipses, and discrete/banded ColorScale with uniform and custom boundaries.",
		Init: func(ids *c.WidgetIdStack) (state any) {
			st := &implotMarksState{
				scOutlineHex: styletokens.NeutralBgSurface.AsHex(),
			}
			rng := rand.New(rand.NewPCG(20261225, 1))

			// Tab 0a: 2nd-order RLC low-pass Bode plot (f0 = 1 kHz, Q = 2.5).
			const nBode = 240
			st.bodeFreq = make([]float64, nBode)
			st.bodeGain = make([]float64, nBode)
			st.bodePhase = make([]float64, nBode)
			const (
				f0 = 1000.0
				q  = 2.5
			)
			for i := range nBode {
				logF := 1.0 + 4.0*float64(i)/float64(nBode-1) // 10 Hz .. 100 kHz
				f := math.Pow(10, logF)
				u := f / f0
				re := 1.0 - u*u
				im := u / q
				mag := 1.0 / math.Hypot(re, im)
				st.bodeFreq[i] = f
				st.bodeGain[i] = 20.0 * math.Log10(mag)
				st.bodePhase[i] = -math.Atan2(im, re) * 180.0 / math.Pi
			}

			// Tab 0b: All 4 line styles + Dual X2/Y2 axes.
			const nStyle = 120
			st.styleX = make([]float64, nStyle)
			st.styleSolid = make([]float64, nStyle)
			st.styleUpper = make([]float64, nStyle)
			st.styleLower = make([]float64, nStyle)
			for i := range nStyle {
				x := 1.0 + 9.0*float64(i)/float64(nStyle-1)
				base := 0.85*math.Sin(x*0.9) + 0.25*math.Cos(x*2.1)
				env := 0.35 + 0.12*math.Sin(x*0.6)
				st.styleX[i] = x
				st.styleSolid[i] = base
				st.styleUpper[i] = base + env
				st.styleLower[i] = base - env
			}
			const nStep = 12
			st.styleStairX = make([]float64, nStep)
			st.styleStairY = make([]float64, nStep)
			for i := range nStep {
				x2 := 100.0 + float64(i)*80.0
				st.styleStairX[i] = x2
				st.styleStairY[i] = 15.0 + 55.0*(1.0-math.Exp(-float64(i)/3.2))
			}

			// Tab 1: Per-datum color & area-proportional size scatter.
			const nSc = 90
			st.scX = make([]float64, nSc)
			st.scY = make([]float64, nSc)
			st.scColorVals = make([]float64, nSc)
			st.scSizeVals = make([]float64, nSc)
			for i := range nSc {
				u := float64(i) / float64(nSc-1)
				x := 0.5 + 9.0*u + rng.NormFloat64()*0.35
				y := 1.5 + 0.72*x + 1.4*math.Sin(x*0.85) + rng.NormFloat64()*0.65
				temp := 10.0 + 85.0*u + rng.NormFloat64()*6.0
				mass := 5.0 + 95.0*math.Pow(0.5+0.5*math.Cos(x*0.65-0.8), 1.4) + rng.Float64()*12.0
				st.scX[i] = x
				st.scY[i] = y
				st.scColorVals[i] = max(0, min(100, temp))
				st.scSizeVals[i] = mass
			}
			st.scContCM = colormap.NewConfig(colormap.FromSequential(styletokens.SequentialBatlow), 0, 100)
			st.scContCS = colorscale.New(ids, "marks-sc-cont-cs", st.scContCM, colorscale.Options{
				Orientation: colorscale.OrientationVertical,
				Width:       68,
				Height:      285,
			})
			st.scDiscCM = colormap.NewConfig(colormap.FromSequential(styletokens.SequentialViridis), 0, 100)
			st.scDiscCM.Bins = 6
			st.scDiscCS = colorscale.New(ids, "marks-sc-disc-cs", st.scDiscCM, colorscale.Options{
				Orientation: colorscale.OrientationVertical,
				Width:       68,
				Height:      285,
			})

			// Tab 2a: Two correlated 2D Gaussian clusters (rho = +0.78 and -0.68).
			const nCl = 48
			st.clAX = make([]float64, nCl)
			st.clAY = make([]float64, nCl)
			st.clBX = make([]float64, nCl)
			st.clBY = make([]float64, nCl)
			for i := range nCl {
				z1, z2 := rng.NormFloat64(), rng.NormFloat64()
				st.clAX[i] = -1.35 + 0.85*z1
				st.clAY[i] = -0.35 + 0.65*(0.78*z1+math.Sqrt(1-0.78*0.78)*z2)
				z3, z4 := rng.NormFloat64(), rng.NormFloat64()
				st.clBX[i] = 1.45 + 0.72*z3
				st.clBY[i] = 0.55 + 0.88*(-0.68*z3+math.Sqrt(1-0.68*0.68)*z4)
			}

			// Tab 2b: 10 calibration points with asymmetric 2D error bars + analytic covariance.
			const nErr = 10
			st.errX = make([]float64, nErr)
			st.errY = make([]float64, nErr)
			st.errXNeg = make([]float64, nErr)
			st.errXPos = make([]float64, nErr)
			st.errYNeg = make([]float64, nErr)
			st.errYPos = make([]float64, nErr)
			for i := range nErr {
				a := 2.0 * math.Pi * float64(i) / float64(nErr)
				st.errX[i] = 2.0 + 1.35*math.Cos(a) + 0.25*math.Sin(2*a)
				st.errY[i] = 1.5 + 0.95*math.Sin(a) + 0.55*math.Cos(a)
				st.errXNeg[i] = 0.14 + 0.12*rng.Float64()
				st.errXPos[i] = 0.22 + 0.18*rng.Float64()
				st.errYNeg[i] = 0.18 + 0.14*rng.Float64()
				st.errYPos[i] = 0.12 + 0.16*rng.Float64()
			}
			st.analyticEllipses = []implot.EllipseSpec{
				{MeanX: 2.0, MeanY: 1.5, VarX: 0.92, VarY: 0.68, CovXY: 0.42, Scale: 1.0, FillAlpha: 0x36},
				{MeanX: 2.0, MeanY: 1.5, VarX: 0.92, VarY: 0.68, CovXY: 0.42, Scale: 2.0, FillAlpha: 0},
			}

			// Tab 3: Banded colorscale gallery + discrete 7-band 2D field.
			st.csContCM = colormap.NewConfig(colormap.FromSequential(styletokens.SequentialBatlow), 0, 100)
			st.csContH = colorscale.New(ids, "marks-cs-cont-h", st.csContCM, colorscale.Options{
				Width:  430,
				Height: 38,
			})
			st.csBinsCM = colormap.NewConfig(colormap.FromSequential(styletokens.SequentialBatlow), 0, 100)
			st.csBinsCM.Bins = 7
			st.csBinsH = colorscale.New(ids, "marks-cs-bins-h", st.csBinsCM, colorscale.Options{
				Width:  430,
				Height: 38,
			})
			st.csBinsV = colorscale.New(ids, "marks-cs-bins-v", st.csBinsCM, colorscale.Options{
				Orientation: colorscale.OrientationVertical,
				Width:       68,
				Height:      285,
			})
			st.csSymCM = colormap.NewConfig(colormap.FromDiverging(styletokens.DivergingVik), -1e4, 1e4)
			st.csSymCM.Scale = colormap.ScaleSymLogE
			st.csSymCM.LinThresh = 1.0
			st.csSymCM.Bins = 9
			st.csSymH = colorscale.New(ids, "marks-cs-sym-h", st.csSymCM, colorscale.Options{
				Width:  430,
				Height: 38,
			})
			st.csPValCM = colormap.NewConfig(colormap.FromSequential(styletokens.SequentialViridis), 0.001, 1.0)
			st.csPValCM.Boundaries = []float64{0.001, 0.01, 0.05, 0.1, 0.5, 1.0}
			st.csPValPropH = colorscale.New(ids, "marks-cs-pval-prop", st.csPValCM, colorscale.Options{
				Width:  430,
				Height: 38,
			})
			st.csPValUnifH = colorscale.New(ids, "marks-cs-pval-unif", st.csPValCM, colorscale.Options{
				Width:        430,
				Height:       38,
				UniformBands: true,
			})

			st.bandedHeat = make([]float64, marksHeatGrid*marksHeatGrid)
			for r := range marksHeatGrid {
				y := 1.0 - 2.0*float64(r)/float64(marksHeatGrid-1)
				for cix := range marksHeatGrid {
					x := -1.0 + 2.0*float64(cix)/float64(marksHeatGrid-1)
					g1 := math.Exp(-((x+0.35)*(x+0.35) + (y-0.25)*(y-0.25)) / 0.28)
					g2 := 0.72 * math.Exp(-((x-0.4)*(x-0.4)+(y+0.3)*(y+0.3))/0.35)
					st.bandedHeat[r*marksHeatGrid+cix] = 100.0 * min(1.0, g1+g2)
				}
			}
			st.bandedHeatCM = st.csBinsCM

			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotMarksState)
			const (
				plotW = float32(452)
				plotH = float32(288)
			)

			for range c.Horizontal().KeepIter() {
				for idx, lbl := range marksTabLabels {
					if c.SelectableLabel(ids.PrepareStr("marks-tab-"+lbl), st.tab == idx, lbl).SendResp().HasPrimaryClicked() {
						st.tab = idx
					}
				}
			}

			switch st.tab {
			case 0:
				for range c.Horizontal().KeepIter() {
					for p := range implot.Scoped(ids, "Bode RLC (Y1 gain dB, Y2 phase deg)##marks-bode", plotW, plotH) {
						p.SetupAxes("frequency", "gain (dB)", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupAxis(implot.AxisY2, "phase (deg)", implot.AxisFlagsNone)
						p.SetupAxisScale(implot.AxisX1, implot.ScaleLog10)
						p.SetupAxisNotation(implot.AxisX1, finddivisions.UnitsSI("Hz"))
						p.SetupAxisNotation(implot.AxisY2, finddivisions.UnitsNone)
						p.SetupAxisLimits(implot.AxisY1, -60, 15, implot.CondOnce)
						p.SetupAxisLimits(implot.AxisY2, -180, 0, implot.CondOnce)
						p.SetupLegend(implot.LegendBelow)
						p.HoverSeries()
						p.SetNextWeight(2.0).Line("gain (dB)", st.bodeFreq, st.bodeGain)
						p.SetNextLineStyle(implot.LineStyleDotted).
							SetNextColor(styletokens.NeutralTextSecondary.AsHex()).
							InfLinesH("-3 dB ref", []float64{-3.0})
						p.SetAxis(implot.AxisY2)
						p.SetNextWeight(2.0).SetNextLineStyle(implot.LineStyleDashed).
							Line("phase (deg)", st.bodeFreq, st.bodePhase)
					}
					for p := range implot.Scoped(ids, "Dual X2/Y2 & Line Styles##marks-styles", plotW, plotH) {
						p.SetupAxes("frequency (Hz)", "response", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupAxis(implot.AxisX2, "period (ms)", implot.AxisFlagsNone)
						p.SetupAxis(implot.AxisY2, "step gain (%)", implot.AxisFlagsNone)
						p.SetupLegend(implot.LegendBelow)
						p.SetNextWeight(2.0).Line("solid model", st.styleX, st.styleSolid)
						p.SetNextWeight(2.0).SetNextLineStyle(implot.LineStyleDashed).Line("dashed +CI", st.styleX, st.styleUpper)
						p.SetNextWeight(2.0).SetNextLineStyle(implot.LineStyleDotted).Line("dotted -CI", st.styleX, st.styleLower)
						p.SetAxes(implot.AxisX2, implot.AxisY2)
						p.SetNextWeight(2.0).SetNextLineStyle(implot.LineStyleDashDot).Stairs("dash-dot Y2", st.styleStairX, st.styleStairY)
					}
				}

			case 1:
				for range c.Horizontal().KeepIter() {
					for p := range implot.Scoped(ids, "Continuous Color + Area Scatter (Batlow256)##marks-sc-cont", plotW-78, plotH) {
						p.NoLegend()
						p.SetupAxes("reaction coordinate", "yield", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.ScatterStyled("samples", st.scX, st.scY, implot.ScatterOptions{
							Marker:        implot.MarkerCircle,
							ColorValues:   st.scColorVals,
							Colormap:      st.scContCM,
							SizeValues:    st.scSizeVals,
							MinRadius:     3.0,
							MaxRadius:     10.5,
							OutlineColor:  st.scOutlineHex,
							OutlineWeight: 1.0,
						})
					}
					st.scContCS.Render()
					for p := range implot.Scoped(ids, "Discrete Bins=6 Diamonds (Viridis256)##marks-sc-disc", plotW-78, plotH) {
						p.NoLegend()
						p.SetupAxes("reaction coordinate", "yield", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.ScatterStyled("quantized", st.scX, st.scY, implot.ScatterOptions{
							Marker:        implot.MarkerDiamond,
							ColorValues:   st.scColorVals,
							Colormap:      st.scDiscCM,
							SizeValues:    st.scSizeVals,
							MinRadius:     3.5,
							MaxRadius:     10.5,
							OutlineColor:  st.scOutlineHex,
							OutlineWeight: 1.0,
						})
					}
					st.scDiscCS.Render()
				}

			case 2:
				for range c.Horizontal().KeepIter() {
					for p := range implot.Scoped(ids, "Confidence Ellipses (68% solid, 95% dashed)##marks-ellipses", plotW, plotH) {
						p.SetupAxes("PC1", "PC2", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.SetupLegend(implot.LegendBelow)
						colA := p.SeriesColor("Cluster A (+0.78)")
						colB := p.SeriesColor("Cluster B (-0.68)")
						p.SetNextColor(colA).SetNextWeight(1.8).ConfidenceEllipse("Cluster A (+0.78)", st.clAX, st.clAY, 0.68, 0x34)
						p.SetNextColor(colA).SetNextWeight(1.5).SetNextLineStyle(implot.LineStyleDashed).ConfidenceEllipse("", st.clAX, st.clAY, 0.95, 0)
						p.SetNextColor(colA).Scatter("Cluster A (+0.78)", st.clAX, st.clAY, implot.MarkerCircle, 2.8)
						p.SetNextColor(colB).SetNextWeight(1.8).ConfidenceEllipse("Cluster B (-0.68)", st.clBX, st.clBY, 0.68, 0x34)
						p.SetNextColor(colB).SetNextWeight(1.5).SetNextLineStyle(implot.LineStyleDashed).ConfidenceEllipse("", st.clBX, st.clBY, 0.95, 0)
						p.SetNextColor(colB).Scatter("Cluster B (-0.68)", st.clBX, st.clBY, implot.MarkerSquare, 2.8)
					}
					for p := range implot.Scoped(ids, "2D Asymmetric ErrorBarsXY & 1σ/2σ Covariance##marks-errxy", plotW, plotH) {
						p.SetupAxes("x offset (mm)", "y offset (mm)", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.SetupLegend(implot.LegendBelow)
						colCov := p.SeriesColor("1σ / 2σ cov")
						p.SetNextColor(colCov).SetNextWeight(1.8).CovarianceEllipses("1σ / 2σ cov", st.analyticEllipses[:1])
						p.SetNextColor(colCov).SetNextWeight(1.5).SetNextLineStyle(implot.LineStyleDashDot).CovarianceEllipses("", st.analyticEllipses[1:])
						p.ErrorBarsXY("sensor samples", st.errX, st.errY, st.errXNeg, st.errXPos, st.errYNeg, st.errYPos)
						p.Scatter("sensor samples", st.errX, st.errY, implot.MarkerCircle, 3.6)
					}
				}

			case 3:
				for range c.Horizontal().KeepIter() {
					for range c.Vertical().KeepIter() {
						c.Label("Batlow256: continuous vs discrete Bins = 7 (0..100)").Send()
						st.csContH.Render()
						st.csBinsH.Render()
						c.Label("Vik256 SymLog (±1e4, LinThresh = 1, Bins = 9 — centered neutral band)").Send()
						st.csSymH.Render()
						c.Label("Custom p-value Boundaries [0.001, 0.01, 0.05, 0.1, 0.5, 1] (proportional vs UniformBands)").Send()
						st.csPValPropH.Render()
						st.csPValUnifH.Render()
					}
					for p := range implot.Scoped(ids, "Banded Heatmap (Batlow256, Bins = 7)##marks-band-heat", 360, plotH) {
						p.NoLegend()
						p.SetupAxes("x", "y", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.Heatmap("field", st.bandedHeat, marksHeatGrid, marksHeatGrid, st.bandedHeatCM, -1, -1, 1, 1)
					}
					st.csBinsV.Render()
				}
			}
		},
	})
}
