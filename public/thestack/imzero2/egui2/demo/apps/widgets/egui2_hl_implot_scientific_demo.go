package widgets

import (
	"fmt"
	"math"
	"math/rand"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/math/numerical/density2d"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colorscale"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

type implotScientificState struct {
	tab int

	// 1. SymLog multi-decade signed curve with NaN & +Inf gap.
	symX, symY []float64

	// 2. 250k-sample waveform with 1-sample sharp spikes and NaN gaps (M4).
	m4X, m4Y []float64

	// 3. Equal-aspect 1:1 geometry: unit circle, r=0.5 circle, inscribed square.
	circOuterX, circOuterY []float64
	circInnerX, circInnerY []float64
	sqX, sqY               []float64

	// 4. Inverted Y oceanographic depth profile (0 m top -> 500 m bottom).
	depthTemp, depthY []float64
	depthSal          []float64

	// 5. 300k-point multi-modal cloud (dense Gaussian core + faint spirals).
	densX, densY []float64

	// 6. Cyclic phase atan2(y, x) field + colorbar.
	phaseVals []float64
	phaseCM   *colormap.Config
	phaseCS   *colorscale.ColorScale

	// 7. 150k-point 3-class overlapping categorical density cloud.
	catX, catY []float64
	catIdx     []uint8
	catColors  []uint32

	// 8. Signed multi-decade diverging field with ScaleSymLogE colorbar.
	divVals []float64
	divCM   *colormap.Config
	divCS   *colorscale.ColorScale
}

const (
	sciPhaseGrid = 96
	sciDivGrid   = 96
)

var sciTabLabels = [...]string{
	"SymLog & M4",
	"Aspect & Invert",
	"DensityScatter",
	"Colormaps & Scale",
}

func init() {
	registry.Register(registry.Demo{
		Name:        "implot_scientific_core",
		Category:    "Graphics & canvas",
		Title:       icons.IconPaintBucket + " implot scientific core",
		Stage:       [2]float32{960, 440},
		Flags:       registry.DemoFlagNone,
		Kind:        registry.DemoKindMixed,
		Description: "Scientific correctness, peak-preserving M4 resampling, and anti-overplotting density shading: SymLog axes with configurable linthresh, 1:1 equal aspect, inverted axes, 250k-point M4 line resampling, 300k-point EqHist DensityScatter, unbiased categorical mixing, and OKLab cyclic/symlog colormaps.",
		Init: func(ids *c.WidgetIdStack) (state any) {
			st := &implotScientificState{}
			rng := rand.New(rand.NewSource(20261224))

			// 1. SymLog multi-decade signed waveform [-1e5, +1e5] with core detail & NaN/+Inf gaps.
			const nSym = 600
			st.symX = make([]float64, nSym)
			st.symY = make([]float64, nSym)
			for i := range nSym {
				u := -1.0 + 2.0*float64(i)/float64(nSym-1) // [-1, 1]
				st.symX[i] = u * 10
				if i >= 210 && i <= 220 {
					st.symY[i] = math.NaN()
					continue
				}
				if i >= 415 && i <= 423 {
					st.symY[i] = math.Inf(1)
					continue
				}
				// Smooth odd-symmetric curve spanning 5 decades + fine core ripple.
				st.symY[i] = math.Sinh(u*12.2)*0.5 + 0.6*math.Sin(u*28.0)
			}

			// 2. 250,000-sample waveform with 3 single-sample sharp spikes & 2 NaN gaps.
			const nM4 = 250_000
			st.m4X = make([]float64, nM4)
			st.m4Y = make([]float64, nM4)
			for i := range nM4 {
				t := float64(i) / 1000.0
				st.m4X[i] = t
				if (i >= 90_000 && i < 105_000) || (i >= 180_000 && i < 190_000) {
					st.m4Y[i] = math.NaN()
					continue
				}
				st.m4Y[i] = 2.0*math.Sin(t*0.18) + 0.5*math.Cos(t*1.7) + 0.35*rng.NormFloat64()
			}
			// Inject 3 isolated 1-sample anomalies that naive decimation would drop.
			st.m4Y[42_317] = 12.5
			st.m4Y[138_901] = -11.8
			st.m4Y[221_543] = 14.2

			// 3. Equal-aspect 1:1 geometry: unit circle, r=0.5 circle, inscribed square.
			const nCirc = 181
			st.circOuterX = make([]float64, nCirc)
			st.circOuterY = make([]float64, nCirc)
			st.circInnerX = make([]float64, nCirc)
			st.circInnerY = make([]float64, nCirc)
			for i := range nCirc {
				a := 2 * math.Pi * float64(i) / float64(nCirc-1)
				st.circOuterX[i], st.circOuterY[i] = math.Cos(a), math.Sin(a)
				st.circInnerX[i], st.circInnerY[i] = 0.5*math.Cos(a), 0.5*math.Sin(a)
			}
			s := math.Sqrt2 / 2
			st.sqX = []float64{-s, s, s, -s, -s}
			st.sqY = []float64{-s, -s, s, s, -s}

			// 4. Inverted Y oceanographic depth profile (0 m surface -> 500 m deep).
			const nDepth = 101
			st.depthY = make([]float64, nDepth)
			st.depthTemp = make([]float64, nDepth)
			st.depthSal = make([]float64, nDepth)
			for i := range nDepth {
				d := float64(i) * 5.0
				st.depthY[i] = d
				// Sharp thermocline around 120 m.
				st.depthTemp[i] = 4.0 + 18.0/(1.0+math.Exp((d-120.0)/24.0))
				st.depthSal[i] = 33.4 + 1.8/(1.0+math.Exp(-(d-160.0)/35.0)) - 22.0
			}

			// 5. 300,000-point multi-modal cloud: ultra-dense core + faint 2-arm spiral + satellite.
			const nDens = 300_000
			st.densX = make([]float64, nDens)
			st.densY = make([]float64, nDens)
			for i := range nDens {
				switch {
				case i < 200_000:
					// Tight dense Gaussian core.
					st.densX[i] = rng.NormFloat64() * 0.45
					st.densY[i] = rng.NormFloat64() * 0.45
				case i < 275_000:
					// Two faint logarithmic spiral arms.
					arm := float64(i % 2)
					u := rng.Float64() * 3.4
					theta := u*2.4 + arm*math.Pi
					r := 0.55 + 1.15*u
					st.densX[i] = r*math.Cos(theta) + rng.NormFloat64()*0.18
					st.densY[i] = r*math.Sin(theta) + rng.NormFloat64()*0.18
				default:
					// Sparse satellite cluster + faint filament bridge.
					if i%3 == 0 {
						t := rng.Float64()
						st.densX[i] = t*3.8 + rng.NormFloat64()*0.08
						st.densY[i] = t*2.4 + rng.NormFloat64()*0.08
					} else {
						st.densX[i] = 3.8 + rng.NormFloat64()*0.35
						st.densY[i] = 2.4 + rng.NormFloat64()*0.35
					}
				}
			}

			// 6. Cyclic phase field atan2(y, x) in [-pi, +pi] with CyclicPhase256.
			st.phaseVals = make([]float64, sciPhaseGrid*sciPhaseGrid)
			for r := range sciPhaseGrid {
				y := 1.0 - 2.0*float64(r)/float64(sciPhaseGrid-1)
				for cix := range sciPhaseGrid {
					x := -1.0 + 2.0*float64(cix)/float64(sciPhaseGrid-1)
					st.phaseVals[r*sciPhaseGrid+cix] = math.Atan2(y, x)
				}
			}
			st.phaseCM = colormap.NewConfig(colormap.CyclicPhase256(), -math.Pi, math.Pi)
			st.phaseCS = colorscale.New(ids, "sci-phase-cs", st.phaseCM, colorscale.Options{
				Orientation: colorscale.OrientationVertical,
				Width:       64,
				Height:      275,
			})

			// 7. 150,000-point 3-class overlapping categorical cloud.
			const nCat = 150_000
			st.catX = make([]float64, nCat)
			st.catY = make([]float64, nCat)
			st.catIdx = make([]uint8, nCat)
			centers := [3][2]float64{{-1.0, -0.55}, {1.0, -0.55}, {0.0, 1.05}}
			for i := range nCat {
				cls := i % 3
				st.catIdx[i] = uint8(cls)
				st.catX[i] = centers[cls][0] + rng.NormFloat64()*0.95
				st.catY[i] = centers[cls][1] + rng.NormFloat64()*0.95
			}
			st.catColors = []uint32{
				styletokens.QualitativeCycle(0).AsHex(),
				styletokens.QualitativeCycle(1).AsHex(),
				styletokens.QualitativeCycle(2).AsHex(),
			}

			// 8. Signed multi-decade diverging dipole field with Vik256 + ScaleSymLogE colorbar.
			st.divVals = make([]float64, sciDivGrid*sciDivGrid)
			for r := range sciDivGrid {
				y := 2.0 - 4.0*float64(r)/float64(sciDivGrid-1)
				for cix := range sciDivGrid {
					x := -2.0 + 4.0*float64(cix)/float64(sciDivGrid-1)
					rPos := math.Hypot(x-0.7, y) + 0.015
					rNeg := math.Hypot(x+0.7, y) + 0.015
					st.divVals[r*sciDivGrid+cix] = 8.0/(rPos*rPos*rPos) - 8.0/(rNeg*rNeg*rNeg)
				}
			}
			st.divCM = colormap.NewConfig(colormap.FromDiverging(styletokens.DivergingVik), -1e4, 1e4)
			st.divCM.Scale = colormap.ScaleSymLogE
			st.divCM.LinThresh = 1.0
			st.divCS = colorscale.New(ids, "sci-div-cs", st.divCM, colorscale.Options{
				Orientation: colorscale.OrientationVertical,
				Width:       72,
				Height:      275,
			})

			return st
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			st := state.(*implotScientificState)
			const (
				plotW = float32(450)
				plotH = float32(275)
			)

			for range c.Horizontal().KeepIter() {
				for idx, lbl := range sciTabLabels {
					if c.SelectableLabel(ids.PrepareStr("sci-tab-"+lbl), st.tab == idx, lbl).SendResp().HasPrimaryClicked() {
						st.tab = idx
					}
				}
			}

			switch st.tab {
			case 0:
				// SymLog multi-decade signed curve & 250k M4 peak-preserving line.
				for range c.Horizontal().KeepIter() {
					for p := range implot.Scoped(ids, "SymLog axis (linthresh=1, NaN/+Inf break)##sci-symlog", plotW, plotH) {
						p.SetupAxes("x", "signal", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupAxisSymLog(implot.AxisY1, 1.0)
						p.Line("bipolar", st.symX, st.symY)
					}
					for p := range implot.Scoped(ids, "M4 resampling (250k pts, 3 spikes, 2 gaps)##sci-m4", plotW, plotH) {
						p.SetupAxes("time (s)", "amplitude", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.Line("250k waveform", st.m4X, st.m4Y)
					}
				}

			case 1:
				// Equal Aspect 1:1 circle & Inverted Y depth profile.
				for range c.Horizontal().KeepIter() {
					for p := range implot.Scoped(ids, "Equal Aspect 1:1 (2:1 canvas)##sci-aspect", plotW, plotH) {
						p.SetupAxes("x", "y", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.SetupAxisLimits(implot.AxisX1, -1.2, 1.2, implot.CondOnce)
						p.SetupAxisLimits(implot.AxisY1, -1.2, 1.2, implot.CondOnce)
						p.Line("r = 1.0", st.circOuterX, st.circOuterY)
						p.Line("r = 0.5", st.circInnerX, st.circInnerY)
						p.Line("inscribed sq", st.sqX, st.sqY)
					}
					for p := range implot.Scoped(ids, "Inverted Y axis (ocean depth profile)##sci-invert", plotW, plotH) {
						p.SetupAxes("temperature (°C) / rel. salinity", "depth (m)", implot.AxisFlagsNone, implot.AxisFlagsInvert)
						p.Line("temp (°C)", st.depthTemp, st.depthY)
						p.Line("salinity - 22", st.depthSal, st.depthY)
					}
				}

			case 2:
				// 300k EqHist DensityScatter (Batlow256) & 150k Categorical DensityScatter (unbiased linear RGB).
				var densStats density2d.Stats
				var densStatsOk bool
				for range c.Horizontal().KeepIter() {
					for p := range implot.Scoped(ids, "DensityScatter 300k (EqHist, Batlow256)##sci-dens", plotW, plotH) {
						p.SetupAxes("x", "y", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.DensityScatter("300k cloud", st.densX, st.densY, implot.DensityOptions{
							Palette:     colormap.FromSequential(styletokens.SequentialBatlow),
							Transfer:    density2d.TransferEqHist,
							DataVersion: 1,
						})
						densStats, densStatsOk = p.DensityStats("300k cloud")
					}
					for p := range implot.Scoped(ids, "Categorical Density 150k (linear-RGB mix)##sci-cat", plotW, plotH) {
						p.SetupAxes("x", "y", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.Scatter("Class A", nil, nil, implot.MarkerCircle, 0)
						p.Scatter("Class B", nil, nil, implot.MarkerCircle, 0)
						p.Scatter("Class C", nil, nil, implot.MarkerCircle, 0)
						p.DensityScatter("", st.catX, st.catY, implot.DensityOptions{
							Categories:     st.catIdx,
							CategoryColors: st.catColors,
							Transfer:       density2d.TransferEqHist,
							DataVersion:    1,
						})
					}
				}
				if densStatsOk {
					c.Label(fmt.Sprintf(
						"DensityScatter stats: %d visible / %d total · %d occupied px · max count %.0f · effective spread %d px",
						densStats.VisiblePoints, densStats.TotalPoints, densStats.OccupiedPixels, densStats.MaxValue, densStats.EffectiveSpread,
					)).Send()
				}

			case 3:
				// Cyclic Phase Heatmap (CyclicPhase256) & SymLog Vik256 diverging field.
				for range c.Horizontal().KeepIter() {
					for p := range implot.Scoped(ids, "CyclicPhase256 (atan2, seamless wrap)##sci-phase", plotW-78, plotH) {
						p.NoLegend()
						p.SetupAxes("x", "y", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.Heatmap("phase", st.phaseVals, sciPhaseGrid, sciPhaseGrid, st.phaseCM, -1, -1, 1, 1)
					}
					st.phaseCS.Render()
					for p := range implot.Scoped(ids, "SymLog ColorScale (Vik256, ±1e4)##sci-div", plotW-82, plotH) {
						p.NoLegend()
						p.SetupAxes("x", "y", implot.AxisFlagsNone, implot.AxisFlagsNone)
						p.SetupEqualAspect()
						p.Heatmap("dipole", st.divVals, sciDivGrid, sciDivGrid, st.divCM, -2, -2, 2, 2)
					}
					st.divCS.Render()
				}
			}
		},
	})
}
