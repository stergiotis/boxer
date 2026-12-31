package implot

import "math"

// seriesKindE discriminates the frame-declared items (M2 breadth).
type seriesKindE uint8

const (
	seriesKindLine seriesKindE = iota
	seriesKindScatter
	seriesKindBars
	seriesKindShaded
	seriesKindStairs
	seriesKindStems
	seriesKindInfV
	seriesKindInfH
	seriesKindHeatmap
	seriesKindErrV
	seriesKindErrH
	seriesKindDigital
	seriesKindPieSlice
	seriesKindImage
	seriesKindShadedBetween
	seriesKindBoxes
	seriesKindText
	seriesKindCustom
	seriesKindBarsH
	seriesKindDensity
	seriesKindScatterStyled
	seriesKindErrXY
	seriesKindEllipses
)

// MarkerE selects a scatter glyph; the numbering is the paintMarkers wire
// contract (= ImPlot's marker numbering).
type MarkerE uint8

const (
	MarkerCircle MarkerE = iota
	MarkerSquare
	MarkerDiamond
	MarkerUp
	MarkerDown
	MarkerLeft
	MarkerRight
	MarkerCross
	MarkerPlus
	MarkerAsterisk
)

// Scatter declares a marker series (one paintMarkers opcode per series).
func (p *Plot) Scatter(label string, xs []float64, ys []float64, marker MarkerE, radius float32) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindScatter, label: label, xs: xs, ys: ys,
		marker: marker, radius: radius}, true, true)
	return p
}

// Bars declares vertical bars centered on xs with heights ys and the given
// bar width in plot units (one paintRectsFilled opcode per series). Bars
// are drawn from y=0 to ys[i], like ImPlot's default; BarsRef draws them
// from another reference value.
func (p *Plot) Bars(label string, xs []float64, ys []float64, width float64) *Plot {
	return p.BarsRef(label, xs, ys, width, 0)
}

// BarsRef declares vertical bars like Bars, drawn from yref to ys[i]
// instead of from 0: a bar whose value is below yref runs downward from
// it. Two series sharing one yref make diverging bars. House extension —
// upstream's bars always start at 0.
func (p *Plot) BarsRef(label string, xs []float64, ys []float64, width float64, yref float64) *Plot {
	p.addBars(seriesFrame{kind: seriesKindBars, label: label, xs: xs, ys: ys, width: width, yref: yref})
	return p
}

// BarsH declares horizontal bars centered on ys with lengths xs and the
// given bar height in plot units (one paintRectsFilled opcode per series),
// drawn from x=0 to xs[i]. The slices keep the (xs, ys) order of the other
// items, so xs carries the values and ys the positions — upstream's
// PlotBars with ImPlotBarsFlags_Horizontal, and the same order ErrorBarsH
// takes.
func (p *Plot) BarsH(label string, xs []float64, ys []float64, height float64) *Plot {
	return p.BarsHRef(label, xs, ys, height, 0)
}

// BarsHRef declares horizontal bars like BarsH, drawn from xref to xs[i]
// instead of from 0: a bar whose value is below xref runs leftward from
// it. A tornado chart is two BarsHRef series around one baseline — the
// downside values in one, the upside values in the other. House
// extension, as BarsRef.
func (p *Plot) BarsHRef(label string, xs []float64, ys []float64, height float64, xref float64) *Plot {
	p.addBars(seriesFrame{kind: seriesKindBarsH, label: label, xs: xs, ys: ys, width: height, yref: xref})
	return p
}

// addBars records a bars series of either orientation and widens auto-fit
// to the bar bodies: each position ± half the bar size on the position
// axis, and the reference value on the value axis, which the bars always
// touch. The values themselves fit through addSeries.
func (p *Plot) addBars(s seriesFrame) {
	p.addSeries(s, true, true)
	if p.st.hidden[s.label] {
		return
	}
	pos, fitPos, fitRef := s.xs, p.fitX, p.fitY
	if s.kind == seriesKindBarsH {
		pos, fitPos, fitRef = s.ys, p.fitY, p.fitX
	}
	half := s.width / 2
	n := min(len(s.xs), len(s.ys))
	for i := range n {
		if isFinite(pos[i]) {
			fitPos(pos[i] - half)
			fitPos(pos[i] + half)
		}
	}
	fitRef(s.yref)
}

// Shaded declares a filled region between the curve and yref (per-segment
// convex quads — a whole-polygon fill would be concave).
func (p *Plot) Shaded(label string, xs []float64, ys []float64, yref float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindShaded, label: label, xs: xs, ys: ys, yref: yref}, true, true)
	p.fitRefY(label, yref)
	return p
}

// fitRefY widens the y auto-fit to a series' reference value, which its marks
// reach whenever they are drawn, so not while the legend hides them.
func (p *Plot) fitRefY(label string, yref float64) {
	if !p.st.hidden[label] {
		p.fitY(yref)
	}
}

// Stairs declares a step-after series (one polyline opcode).
func (p *Plot) Stairs(label string, xs []float64, ys []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindStairs, label: label, xs: xs, ys: ys}, true, true)
	return p
}

// Stems declares vertical stems from yref to ys with a circle head.
func (p *Plot) Stems(label string, xs []float64, ys []float64, yref float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindStems, label: label, xs: xs, ys: ys, yref: yref}, true, true)
	p.fitRefY(label, yref)
	return p
}

// InfLinesV declares vertical reference lines at xs, spanning the plot
// height. Contributes only x to auto-fit, per ImPlot.
func (p *Plot) InfLinesV(label string, xs []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindInfV, label: label, xs: xs}, true, false)
	return p
}

// InfLinesH declares horizontal reference lines at ys, spanning the plot
// width. Contributes only y to auto-fit.
func (p *Plot) InfLinesH(label string, ys []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindInfH, label: label, ys: ys}, false, true)
	return p
}

// ErrorBars declares vertical error whiskers about (xs, ys): bar i spans
// ys[i]-neg[i] to ys[i]+pos[i]. Pass the same slice twice for symmetric
// errors. Reusing the label of the series the bars decorate merges them
// into that series' legend entry and visibility toggle; the whiskers
// themselves draw in a fixed foreground color, as upstream's error-bar
// style color does.
func (p *Plot) ErrorBars(label string, xs []float64, ys []float64, neg []float64, pos []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindErrV, label: label, xs: xs, ys: ys, neg: neg, pos: pos}, true, false)
	if !p.st.hidden[label] {
		n := min(len(xs), len(ys), len(neg), len(pos))
		for i := range n {
			if whiskerMissing(xs[i], ys[i], neg[i], pos[i]) {
				continue
			}
			p.fitY(ys[i] - neg[i])
			p.fitY(ys[i] + pos[i])
		}
	}
	return p
}

// ErrorBarsH declares horizontal error whiskers: bar i spans xs[i]-neg[i]
// to xs[i]+pos[i] at height ys[i].
func (p *Plot) ErrorBarsH(label string, xs []float64, ys []float64, neg []float64, pos []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindErrH, label: label, xs: xs, ys: ys, neg: neg, pos: pos}, false, true)
	if !p.st.hidden[label] {
		n := min(len(xs), len(ys), len(neg), len(pos))
		for i := range n {
			if whiskerMissing(xs[i], ys[i], neg[i], pos[i]) {
				continue
			}
			p.fitX(xs[i] - neg[i])
			p.fitX(xs[i] + pos[i])
		}
	}
	return p
}

// whiskerMissing reports an error bar that is not drawn: one whose point or
// whose extent is NaN or ±Inf.
func whiskerMissing(x float64, y float64, neg float64, pos float64) bool {
	return !isFinite(x) || !isFinite(y) || !isFinite(neg) || !isFinite(pos)
}

// ShadedBetween declares a filled region between two curves sharing xs —
// upstream's two-curve PlotShaded. Each segment renders as one quad;
// segments where the curves cross render the crossing quad as-is, like
// upstream. With SetupNextColor the fill uses the given color verbatim
// (bring your own alpha); the palette default gets a soft alpha.
func (p *Plot) ShadedBetween(label string, xs []float64, ys1 []float64, ys2 []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindShadedBetween, label: label, xs: xs, ys: ys1, ys2: ys2}, true, true)
	if !p.st.hidden[label] {
		n := min(len(xs), len(ys2))
		for i := range n {
			if isFinite(xs[i]) && isFinite(ys2[i]) {
				p.fitY(ys2[i])
			}
		}
	}
	return p
}

// IncludeX extends auto-fit to cover v on the x axis (the fit itself
// still only applies on fitting frames: first show, AutoFit, or a
// double-click / context-menu fit).
func (p *Plot) IncludeX(v float64) *Plot {
	p.fitX(v)
	return p
}

// IncludeY extends auto-fit to cover v on the y axis.
func (p *Plot) IncludeY(v float64) *Plot {
	p.fitY(v)
	return p
}

// Digital declares a digital channel: y > 0 is high (the value scales the
// bit height, so 0/1 data reads as a logic trace), rendered as filled
// runs pinned to the bottom of the plot area in pixel space — digital
// channels never scale or pan with the y axis, per upstream. Visible
// digital series stack upward in declaration order. Contributes only x to
// auto-fit.
func (p *Plot) Digital(label string, xs []float64, ys []float64) *Plot {
	p.addSeries(seriesFrame{kind: seriesKindDigital, label: label, xs: xs, ys: ys}, true, false)
	return p
}

// digitalRuns walks (xs, ys) pairwise and emits one run per stretch of
// equal y: emit(x0, x1, v) covers x0..x1 at value v, ending at the next
// transition sample. Non-finite samples (NaN/±Inf) in either coordinate end
// the current run before them and start fresh past them.
func digitalRuns(xs []float64, ys []float64, emit func(x0 float64, x1 float64, v float64)) {
	n := min(len(xs), len(ys))
	i := 0
	for i < n {
		if !isFinite(xs[i]) || !isFinite(ys[i]) {
			i++
			continue
		}
		j := i + 1
		for j < n && isFinite(xs[j]) && isFinite(ys[j]) && ys[j] == ys[i] {
			j++
		}
		if j < n && isFinite(xs[j]) && isFinite(ys[j]) {
			emit(xs[i], xs[j], ys[i])
		} else if j-1 > i {
			emit(xs[i], xs[j-1], ys[i])
		}
		i = j
	}
}

// addSeries locks setup, assigns the palette slot, accumulates fit extents
// (skipping a series the legend has hidden), and records the item for
// End's render pass. During End emission it is a debug-logged no-op — an
// item declared from inside a Custom closure would silently never render.
func (p *Plot) addSeries(s seriesFrame, fitXs bool, fitYs bool) {
	if p.warnIfEmitting("item declaration") {
		return
	}
	p.setupLocked = true
	s.slot = p.assignSlot(s.label)
	s.outline = p.nextOutline
	s.colHex, s.colOk, s.weight, s.lineStyle = p.takeNextStyle()
	s.xAxis = p.activeXAxis()
	s.yAxis = p.activeYAxis()
	if !p.st.hidden[s.label] {
		n := max(len(s.xs), len(s.ys))
		if fitXs && fitYs {
			n = min(len(s.xs), len(s.ys))
		}
		if fitXs {
			for i := 0; i < n && i < len(s.xs); i++ {
				if isFinite(s.xs[i]) {
					p.fitX(s.xs[i])
				}
			}
		}
		if fitYs {
			for i := 0; i < n && i < len(s.ys); i++ {
				if isFinite(s.ys[i]) {
					p.fitY(s.ys[i])
				}
			}
		}
	}
	p.series = append(p.series, s)
}

// fitX widens the active x axis auto-fit to v. Non-finite values (and
// non-positive values when the active x axis is ScaleLog10) are ignored.
func (p *Plot) fitX(v float64) {
	axis := p.activeXAxis()
	if !isFinite(v) || (p.st != nil && p.st.axis(axis).scale == ScaleLog10 && v <= 0) {
		return
	}
	if axis == AxisX2 {
		p.dataX2Min = math.Min(p.dataX2Min, v)
		p.dataX2Max = math.Max(p.dataX2Max, v)
		p.dataX2Ok = true
		return
	}
	p.dataXMin = math.Min(p.dataXMin, v)
	p.dataXMax = math.Max(p.dataXMax, v)
	p.dataXOk = true
}

// fitY widens the active y axis auto-fit to v.
func (p *Plot) fitY(v float64) {
	axis := p.activeYAxis()
	if !isFinite(v) || (p.st != nil && p.st.axis(axis).scale == ScaleLog10 && v <= 0) {
		return
	}
	if axis == AxisY2 {
		p.dataY2Min = math.Min(p.dataY2Min, v)
		p.dataY2Max = math.Max(p.dataY2Max, v)
		p.dataY2Ok = true
		return
	}
	p.dataYMin = math.Min(p.dataYMin, v)
	p.dataYMax = math.Max(p.dataYMax, v)
	p.dataYOk = true
}
