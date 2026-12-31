package implot

import (
	"iter"
	"math"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
)

// PointLabels — the plot item over the callout layout (package pointlabel). A house
// extension: upstream's PlotText draws a text at a point and leaves
// collisions to the caller.

// PointLabelFontSize is the font size PointLabels draws at: the tick
// labels' size.
const PointLabelFontSize = tickFontSize

// pointLabelHeight is the height of a label's line of text.
const pointLabelHeight = PointLabelFontSize + 2

// pointLabelMarkCap bounds the marks one frame declares to the layout. A
// scatter past it is not rasterised as an obstacle — the labels then keep
// clear of each other only — since a mark is paid for on every frame that
// draws the plot.
const pointLabelMarkCap = 50_000

type pointLabelFrame struct {
	xs, ys []float64
	texts  []string
	radius float32
	xAxis  AxisE
	yAxis  AxisE
}

// PointLabels names points: texts[i] is drawn for the point (xs[i], ys[i]).
// A label sits beside its point where there is room; in a crowd it is moved
// to free space and tied back by a leader line, Wolfram's Callout idiom, and
// a label with no room at all is left out, so give such points a hover (a
// hit region from a Custom item) for the reader to find them by, and say
// how many there are (PointLabelStats). An empty text is no label.
//
// Labels keep clear of each other, of the marks of the frame's Scatter
// series and of their own leaders, and stay off the frame's Line and Stairs
// series and its error bars where any place in reach allows. A label with
// no such place takes the one that covers the least of the line, on a
// backing that dims the line under the text. The order of the
// points is their priority: an earlier point's label has the first choice
// of place, and gives it up only where a later one would otherwise have
// none. A legend inside the plot area is kept clear.
//
// The picture is a function of the frame — the view, the labels, the
// series — and of nothing before it, with one exception: while the person
// pans or zooms, by a drag or the wheel, a label keeps its place for as long
// as it fits there, also against a label that is left out. When they let
// go, the labels left out get their turn, and the layout that comes of it
// stays until something else changes the view or the data. So a plot nobody
// has moved, an export included, draws the same labels in the same places
// every time, and a plot under the hand does not reshuffle its labels at
// every step. A pan moves labels with their points in either case
// (package pointlabel has the reasoning). SetupPointLabels' NoMemory drops the
// exception. The layout is solved when something it is made of changes and
// drawn again as it is on the frames between.
//
// radius is the radius of the points' own marks, 0 when the points are not
// drawn as marks; it sets how far from the point a label starts. The labels
// of every PointLabels call in a frame are placed together and drawn over
// the series, whatever the declaration order. They take no legend row and
// no palette slot, and do not contribute to auto-fit: the series that draws
// the points does.
//
// Validation: xs, ys and texts are read to their shortest length; a point
// with a NaN coordinate is skipped.
func (p *Plot) PointLabels(xs []float64, ys []float64, texts []string, radius float32) *Plot {
	if p.warnIfEmitting("PointLabels") {
		return p
	}
	p.setupLocked = true
	p.pointLabels = append(p.pointLabels, pointLabelFrame{
		xs: xs, ys: ys, texts: texts, radius: radius,
		xAxis: p.activeXAxis(), yAxis: p.activeYAxis(),
	})
	return p
}

// SetupPointLabels tunes the placement of the frame's PointLabels: how far
// a label may be moved, the room it keeps to its point, and the work one
// frame may spend (pointlabel.Options; a zero field keeps its default). A Setup
// call like the others: it goes before the first item.
func (p *Plot) SetupPointLabels(opts pointlabel.Options) *Plot {
	if p.warnIfLocked("SetupPointLabels") {
		return p
	}
	p.pointLabelOpts = opts
	return p
}

// PointLabelStats describes the plot's point-label layout: after End this
// frame's, before it the last frame's, and in a frame that declares no
// PointLabels the one last made. Left counts the labelled points in the
// plot area whose label found no room — what an application says beside the
// plot, so that a reader does not take the labels shown for all there are.
func (p *Plot) PointLabelStats() pointlabel.Stats {
	return p.st.callouts.Stats()
}

// emitPointLabels lays out and paints the frame's point labels; runs inside
// the plot-area clip, after the series.
func (p *Plot) emitPointLabels(tr transform, areaX, areaY, areaW, areaH float32) {
	if len(p.pointLabels) == 0 {
		return
	}
	st := p.st
	place := p.layoutPointLabels(tr, areaX, areaY, areaW, areaH)
	ink, lead, knock := color.Hex(colTickLabel), color.Hex(colBorder), color.Hex(colAreaBg)
	for i := range place {
		place[i].PaintLeader(lead, knock)
	}
	for i := range place {
		text := st.calloutText[place[i].Index]
		place[i].PaintBacking(EstimateTextWidth(text, PointLabelFontSize), pointLabelHeight, knock)
		place[i].PaintText(text, PointLabelFontSize, ink)
	}
}

func calloutViewOf(tr transform) [10]float64 {
	return [10]float64{tr.txmin, tr.tymin, tr.sx, tr.sy, tr.px0, tr.py0, tr.plotW, tr.plotH, apply(tr.fwdX, 2), apply(tr.fwdY, 2)}
}

// layoutPointLabels returns the frame's point-label layout: the last one
// where nothing it is made of has changed, a new solve otherwise. It paints
// nothing; st.calloutText holds the texts by the placements' Index.
//
// Two rules decide what a solve starts from and how far it goes.
//
// The slots of the last layout are kept only where the person's own pan or
// zoom leads from it to this one: there the alternative is labels trading
// places under the hand. Everywhere else — a fit, a box zoom, a link, a
// resize, other data, the frames of a plot settling into its pane — the
// layout is made from nothing, so it is the one this frame alone gives,
// however the frame was reached.
//
// And while the hand is on the plot — a drag under way, a run of wheel
// steps not yet over — no label gives up a slot it holds to one that is
// left out (pointlabel.HandOn). When the hand lets go and labels are left out,
// the view is solved once more: the left-out get their turn, and the layout
// changes only if that places more of them (pointlabel.HandLetGo). What comes
// of it stays until something changes.
func (p *Plot) layoutPointLabels(tr transform, areaX, areaY, areaW, areaH float32) []pointlabel.Placement {
	st := p.st
	l := &st.callouts
	sig := p.pointLabelSig()
	// The scales' kinds are not in the transform's numbers; what each makes
	// of a constant is.
	view := calloutViewOf(tr)
	var view2 [10]float64
	var tr2 transform
	if st.x2Active || st.y2Active {
		axX2 := &st.x
		if st.x2Active {
			axX2 = &st.x2
		}
		axY2 := &st.y
		if st.y2Active {
			axY2 = &st.y2
		}
		tr2 = newAxisTransform(axX2, axY2, areaX, areaY, areaW, areaH)
		view2 = calloutViewOf(tr2)
	}
	var invertMask uint8
	if tr.invertX {
		invertMask |= 1
	}
	if tr.invertY {
		invertMask |= 2
	}
	if st.x2Active {
		invertMask |= 4
		if tr2.invertX {
			invertMask |= 8
		}
	}
	if st.y2Active {
		invertMask |= 16
		if tr2.invertY {
			invertMask |= 32
		}
	}
	hand := st.movedByHand || st.dragging || st.gestures.wheelActive()
	if st.calloutValid && sig == st.calloutSig && view == st.calloutView && view2 == st.calloutView2 && invertMask == st.calloutInvert {
		if hand {
			return l.Placements()
		}
		if st.calloutSettled || l.Stats().Left == 0 {
			st.calloutSettled = true
			return l.Placements()
		}
	}
	fresh := !st.calloutValid || sig != st.calloutSig || invertMask != st.calloutInvert ||
		scaleJumped(st.calloutView[2], tr.sx) || scaleJumped(st.calloutView[3], tr.sy) ||
		scaleJumped(st.calloutView2[2], view2[2]) || scaleJumped(st.calloutView2[3], view2[3]) ||
		((view != st.calloutView || view2 != st.calloutView2) && !st.movedByHand)
	st.calloutSig, st.calloutView, st.calloutView2, st.calloutInvert, st.calloutValid, st.calloutSettled =
		sig, view, view2, invertMask, true, !hand

	// Any constant of the data serves as the pan-invariant reference; the
	// first labelled point is one the transform is known to be finite at.
	refX, refY := areaX, areaY
	for _, f := range p.pointLabels {
		if n := min(len(f.xs), len(f.ys), len(f.texts)); n > 0 {
			fTr := p.transformForAxes(f.xAxis, f.yAxis, tr, areaX, areaY, areaW, areaH)
			if fTr.validPoint(f.xs[0], f.ys[0]) {
				refX, refY = fTr.pxX(f.xs[0]), fTr.pxY(f.ys[0])
			}
			break
		}
	}
	if !isFinite32(refX) || !isFinite32(refY) {
		refX, refY = areaX, areaY
	}
	l.Opts = p.pointLabelOpts
	l.Begin(areaX, areaY, areaX+areaW, areaY+areaH, refX, refY)
	if fresh {
		l.Forget()
	}
	switch {
	case fresh:
		l.Hand = pointlabel.HandOff
	case hand:
		l.Hand = pointlabel.HandOn
	default: // the view of the last solve, and the hand off it
		l.Hand = pointlabel.HandLetGo
	}
	if lw, lh := p.legendW, p.legendH; p.legendInArea() {
		lx, ly := p.legendOrigin(areaX, areaY, areaW, areaH)
		l.Block(lx-pointlabel.PadX, ly-pointlabel.PadX, lx+lw+pointlabel.PadX, ly+lh+pointlabel.PadX)
	}
	for s, n := range labelObstacles(p) {
		sTr := p.seriesTransform(s, tr, areaX, areaY, areaW, areaH)
		switch s.kind {
		case seriesKindScatter:
			ra := s.radius
			if ra <= 0 {
				ra = 2.5
			}
			// Half the ring lies on the marker, in the background's color.
			ra = max(ra-s.outline/2, 0)
			for i := range n {
				if !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				l.Mark(sTr.pxX(s.xs[i]), sTr.pxY(s.ys[i]), ra)
			}
		case seriesKindScatterStyled:
			if s.scatter == nil {
				continue
			}
			opts := *s.scatter
			baseR := scatterBaseRadius(opts)
			sizeLo, sizeHi, minR, maxR, hasSizeVals := resolveSizeBounds(opts, n)
			for i := range n {
				if !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				ra, ok := scatterPointRadius(opts, i, baseR, sizeLo, sizeHi, minR, maxR, hasSizeVals)
				if !ok {
					continue
				}
				l.Mark(sTr.pxX(s.xs[i]), sTr.pxY(s.ys[i]), ra)
			}
		case seriesKindLine:
			for i := 1; i < n; i++ {
				if !sTr.validPoint(s.xs[i-1], s.ys[i-1]) || !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				l.Segment(sTr.pxX(s.xs[i-1]), sTr.pxY(s.ys[i-1]), sTr.pxX(s.xs[i]), sTr.pxY(s.ys[i]))
			}
		case seriesKindStairs:
			for i := 1; i < n; i++ {
				if !sTr.validPoint(s.xs[i-1], s.ys[i-1]) || !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				x0, y0 := sTr.pxX(s.xs[i-1]), sTr.pxY(s.ys[i-1])
				x1, y1 := sTr.pxX(s.xs[i]), sTr.pxY(s.ys[i])
				l.Segment(x0, y0, x1, y0)
				l.Segment(x1, y0, x1, y1)
			}
		case seriesKindErrV:
			for i := range n {
				if whiskerMissing(s.xs[i], s.ys[i], s.neg[i], s.pos[i]) || !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				lo, hi := s.ys[i]-s.neg[i], s.ys[i]+s.pos[i]
				if sTr.logY && lo <= 0 {
					lo = sTr.yMin
				}
				if !sTr.validY(lo) || !sTr.validY(hi) {
					continue
				}
				px := sTr.pxX(s.xs[i])
				l.Segment(px, sTr.pxY(lo), px, sTr.pxY(hi))
			}
		case seriesKindErrH:
			for i := range n {
				if whiskerMissing(s.xs[i], s.ys[i], s.neg[i], s.pos[i]) || !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				lo, hi := s.xs[i]-s.neg[i], s.xs[i]+s.pos[i]
				if sTr.logX && lo <= 0 {
					lo = sTr.xMin
				}
				if !sTr.validX(lo) || !sTr.validX(hi) {
					continue
				}
				py := sTr.pxY(s.ys[i])
				l.Segment(sTr.pxX(lo), py, sTr.pxX(hi), py)
			}
		case seriesKindErrXY:
			if s.errXY == nil {
				continue
			}
			e := s.errXY
			nx := min(n, len(e.xNeg), len(e.xPos))
			for i := range nx {
				if whiskerMissing(s.xs[i], s.ys[i], e.xNeg[i], e.xPos[i]) || !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				lo, hi := s.xs[i]-e.xNeg[i], s.xs[i]+e.xPos[i]
				if sTr.logX && lo <= 0 {
					lo = sTr.xMin
				}
				if !sTr.validX(lo) || !sTr.validX(hi) {
					continue
				}
				py := sTr.pxY(s.ys[i])
				l.Segment(sTr.pxX(lo), py, sTr.pxX(hi), py)
			}
			ny := min(n, len(e.yNeg), len(e.yPos))
			for i := range ny {
				if whiskerMissing(s.xs[i], s.ys[i], e.yNeg[i], e.yPos[i]) || !sTr.validPoint(s.xs[i], s.ys[i]) {
					continue
				}
				lo, hi := s.ys[i]-e.yNeg[i], s.ys[i]+e.yPos[i]
				if sTr.logY && lo <= 0 {
					lo = sTr.yMin
				}
				if !sTr.validY(lo) || !sTr.validY(hi) {
					continue
				}
				px := sTr.pxX(s.xs[i])
				l.Segment(px, sTr.pxY(lo), px, sTr.pxY(hi))
			}
		}
	}
	st.calloutText = st.calloutText[:0]
	key := uint32(0)
	for _, f := range p.pointLabels {
		fTr := p.transformForAxes(f.xAxis, f.yAxis, tr, areaX, areaY, areaW, areaH)
		for i := range min(len(f.xs), len(f.ys), len(f.texts)) {
			key++
			text := f.texts[i]
			if text == "" || !fTr.validPoint(f.xs[i], f.ys[i]) {
				continue
			}
			px, py := fTr.pxX(f.xs[i]), fTr.pxY(f.ys[i])
			if !isFinite32(px) || !isFinite32(py) {
				continue
			}
			l.Add(key-1, px, py, f.radius, EstimateTextWidth(text, PointLabelFontSize), pointLabelHeight)
			st.calloutText = append(st.calloutText, text)
		}
	}
	return l.Solve()
}

// legendInArea reports whether the legend is drawn inside the plot area,
// where the point labels keep clear of it.
func (p *Plot) legendInArea() bool {
	return p.legendPlace == LegendInside && !p.noLegend && p.legendW > 0 && p.legendH > 0
}

// labelObstacles yields the frame's series the point labels keep clear of —
// the shown Scatter, ScatterStyled, Line, Stairs and error-bar series — each
// with the number of its points that count. Scatter series past
// pointLabelMarkCap marks in total are left out.
func labelObstacles(p *Plot) iter.Seq2[*seriesFrame, int] {
	return func(yield func(*seriesFrame, int) bool) {
		marks := 0
		for si := range p.series {
			s := &p.series[si]
			if p.st.hidden[s.label] {
				continue
			}
			n := min(len(s.xs), len(s.ys))
			switch s.kind {
			case seriesKindScatter, seriesKindScatterStyled:
				if marks+n > pointLabelMarkCap {
					continue
				}
				marks += n
			case seriesKindLine, seriesKindStairs, seriesKindErrXY:
			case seriesKindErrV, seriesKindErrH:
				n = min(n, len(s.neg), len(s.pos))
			default:
				continue
			}
			if !yield(s, n) {
				return
			}
		}
	}
}

// pointLabelSig hashes what the frame's point-label layout is made of
// besides the view: the options, the legend's box and corner, the obstacles and every
// label by its text and its point. Two frames with the same signature and
// the same view have the same layout.
func (p *Plot) pointLabelSig() (sig uint64) {
	o := p.pointLabelOpts
	sig = mix64(mix64(mix64(calloutSigSeed, uint64(math.Float32bits(o.Gap))),
		uint64(math.Float32bits(o.LeaderMax))), uint64(uint32(o.Budget)))
	if o.NoMemory {
		sig = mix64(sig, 1)
	}
	if p.legendInArea() {
		sig = mix64(mix64(sig, uint64(math.Float32bits(p.legendW))), uint64(math.Float32bits(p.legendH)))
		sig = mix64(sig, uint64(p.st.legendCorner))
	}
	for s, n := range labelObstacles(p) {
		sig = mix64(mix64(sig, uint64(s.kind)<<32|uint64(uint32(n))), uint64(math.Float32bits(s.radius))<<32|uint64(math.Float32bits(s.outline)))
		sig = mix64(sig, uint64(s.effectiveXAxis())<<8|uint64(s.effectiveYAxis()))
		sig = mixFloats(mixFloats(sig, s.xs[:n]), s.ys[:n])
		switch s.kind {
		case seriesKindErrV, seriesKindErrH:
			sig = mixFloats(mixFloats(sig, s.neg[:n]), s.pos[:n])
		case seriesKindErrXY:
			if e := s.errXY; e != nil {
				nx := min(n, len(e.xNeg), len(e.xPos))
				sig = mixFloats(mixFloats(sig, e.xNeg[:nx]), e.xPos[:nx])
				ny := min(n, len(e.yNeg), len(e.yPos))
				sig = mixFloats(mixFloats(sig, e.yNeg[:ny]), e.yPos[:ny])
			}
		case seriesKindScatterStyled:
			if sc := s.scatter; sc != nil {
				sig = mix64(sig, uint64(math.Float32bits(sc.Radius))<<32|uint64(math.Float32bits(sc.MinRadius)))
				sig = mix64(sig, uint64(math.Float32bits(sc.MaxRadius))<<32|uint64(len(sc.Radii)))
				sig = mix64(mix64(sig, math.Float64bits(sc.SizeMin)), math.Float64bits(sc.SizeMax))
				nr := min(n, len(sc.Radii))
				for i := range nr {
					sig = mix64(sig, uint64(math.Float32bits(sc.Radii[i])))
				}
				ns := min(n, len(sc.SizeValues))
				sig = mixFloats(sig, sc.SizeValues[:ns])
			}
		}
	}
	for _, f := range p.pointLabels {
		n := min(len(f.xs), len(f.ys), len(f.texts))
		sig = mix64(mix64(sig, uint64(n)), uint64(math.Float32bits(f.radius)))
		sig = mix64(sig, uint64(f.xAxis)<<8|uint64(f.yAxis))
		sig = mixFloats(mixFloats(sig, f.xs[:n]), f.ys[:n])
		for _, text := range f.texts[:n] {
			sig = mix64(sig, hashText(text))
		}
	}
	return
}

func mixFloats(h uint64, vs []float64) uint64 {
	for _, v := range vs {
		h = mix64(h, math.Float64bits(v))
	}
	return h
}

// calloutSigSeed starts a layout's signature off zero, the value a plot
// that has laid nothing out yet holds.
const calloutSigSeed = 0x9E3779B97F4A7C15

// mix64 folds v into the running hash h.
func mix64(h uint64, v uint64) uint64 {
	h = (h ^ v) * 0xFF51AFD7ED558CCD
	return h ^ (h >> 32)
}

// hashText is FNV-1a over the text's bytes.
func hashText(s string) (h uint64) {
	h = 0xCBF29CE484222325
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * 0x100000001B3
	}
	return
}

// pointLabelJump is the ratio of one frame's axis scale to the last past
// which the view counts as a jump rather than a step of a zoom.
const pointLabelJump = 2.0

func scaleJumped(prev float64, cur float64) bool {
	if prev == 0 {
		return false // nothing to compare with: the layout has no memory yet
	}
	r := math.Abs(cur / prev)
	return !(r <= pointLabelJump && r >= 1/pointLabelJump)
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}
