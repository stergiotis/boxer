package implot

import (
	"iter"
	"math"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// PointLabels — the plot item over the callout layout (callout.go). A house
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
// (callout.go has the reasoning). SetupPointLabels' NoMemory drops the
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
	p.pointLabels = append(p.pointLabels, pointLabelFrame{xs: xs, ys: ys, texts: texts, radius: radius})
	return p
}

// SetupPointLabels tunes the placement of the frame's PointLabels: how far
// a label may be moved, the room it keeps to its point, and the work one
// frame may spend (CalloutOptions; a zero field keeps its default). A Setup
// call like the others: it goes before the first item.
func (p *Plot) SetupPointLabels(opts CalloutOptions) *Plot {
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
func (p *Plot) PointLabelStats() CalloutStats {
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
// left out (CalloutHandOn). When the hand lets go and labels are left out,
// the view is solved once more: the left-out get their turn, and the layout
// changes only if that places more of them (CalloutHandLetGo). What comes
// of it stays until something changes.
func (p *Plot) layoutPointLabels(tr transform, areaX, areaY, areaW, areaH float32) []CalloutPlacement {
	st := p.st
	l := &st.callouts
	sig := p.pointLabelSig()
	// The scales' kinds are not in the transform's numbers; what each makes
	// of a constant is.
	view := [10]float64{tr.txmin, tr.tymin, tr.sx, tr.sy, tr.px0, tr.py0, tr.plotW, tr.plotH, apply(tr.fwdX, 2), apply(tr.fwdY, 2)}
	hand := st.movedByHand || st.dragging || st.gestures.wheelActive()
	if st.calloutValid && sig == st.calloutSig && view == st.calloutView {
		if hand {
			return l.place
		}
		if st.calloutSettled || l.stats.Left == 0 {
			st.calloutSettled = true
			return l.place
		}
	}
	fresh := !st.calloutValid || sig != st.calloutSig ||
		scaleJumped(st.calloutView[2], tr.sx) || scaleJumped(st.calloutView[3], tr.sy) ||
		(view != st.calloutView && !st.movedByHand)
	st.calloutSig, st.calloutView, st.calloutValid, st.calloutSettled = sig, view, true, !hand

	// Any constant of the data serves as the pan-invariant reference; the
	// first labelled point is one the transform is known to be finite at.
	refX, refY := areaX, areaY
	for _, f := range p.pointLabels {
		if n := min(len(f.xs), len(f.ys), len(f.texts)); n > 0 {
			if !math.IsNaN(f.xs[0]) && !math.IsNaN(f.ys[0]) {
				refX, refY = tr.pxX(f.xs[0]), tr.pxY(f.ys[0])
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
		l.Hand = CalloutHandOff
	case hand:
		l.Hand = CalloutHandOn
	default: // the view of the last solve, and the hand off it
		l.Hand = CalloutHandLetGo
	}
	if lw, lh := p.legendW, p.legendH; p.legendInArea() {
		lx, ly := p.legendOrigin(areaX, areaY, areaW)
		l.Block(lx-calloutPadX, ly-calloutPadX, lx+lw+calloutPadX, ly+lh+calloutPadX)
	}
	for s, n := range labelObstacles(p) {
		switch s.kind {
		case kindScatter:
			ra := s.radius
			if ra <= 0 {
				ra = 2.5
			}
			for i := range n {
				l.Mark(tr.pxX(s.xs[i]), tr.pxY(s.ys[i]), ra)
			}
		case kindLine:
			for i := 1; i < n; i++ {
				l.Segment(tr.pxX(s.xs[i-1]), tr.pxY(s.ys[i-1]), tr.pxX(s.xs[i]), tr.pxY(s.ys[i]))
			}
		case kindStairs:
			for i := 1; i < n; i++ {
				x0, y0 := tr.pxX(s.xs[i-1]), tr.pxY(s.ys[i-1])
				x1, y1 := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
				l.Segment(x0, y0, x1, y0)
				l.Segment(x1, y0, x1, y1)
			}
		case kindErrV:
			for i := range n {
				px := tr.pxX(s.xs[i])
				l.Segment(px, tr.pxY(s.ys[i]-s.neg[i]), px, tr.pxY(s.ys[i]+s.pos[i]))
			}
		case kindErrH:
			for i := range n {
				py := tr.pxY(s.ys[i])
				l.Segment(tr.pxX(s.xs[i]-s.neg[i]), py, tr.pxX(s.xs[i]+s.pos[i]), py)
			}
		}
	}
	st.calloutText = st.calloutText[:0]
	key := uint32(0)
	for _, f := range p.pointLabels {
		for i := range min(len(f.xs), len(f.ys), len(f.texts)) {
			key++
			text := f.texts[i]
			if text == "" || math.IsNaN(f.xs[i]) || math.IsNaN(f.ys[i]) {
				continue
			}
			px, py := tr.pxX(f.xs[i]), tr.pxY(f.ys[i])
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
// the shown Scatter, Line, Stairs and error-bar series — each with the
// number of its points that count. Scatter series past pointLabelMarkCap
// marks in total are left out.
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
			case kindScatter:
				if marks+n > pointLabelMarkCap {
					continue
				}
				marks += n
			case kindLine, kindStairs:
			case kindErrV, kindErrH:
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
// besides the view: the options, the legend's box, the obstacles and every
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
	}
	for s, n := range labelObstacles(p) {
		sig = mix64(mix64(sig, uint64(s.kind)<<32|uint64(uint32(n))), uint64(math.Float32bits(s.radius)))
		sig = mixFloats(mixFloats(sig, s.xs[:n]), s.ys[:n])
		if s.kind == kindErrV || s.kind == kindErrH {
			sig = mixFloats(mixFloats(sig, s.neg[:n]), s.pos[:n])
		}
	}
	for _, f := range p.pointLabels {
		n := min(len(f.xs), len(f.ys), len(f.texts))
		sig = mix64(mix64(sig, uint64(n)), uint64(math.Float32bits(f.radius)))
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

// PaintLeader draws the placement's leader line, if it has one: the stroke
// in col over a wider one in knockout — the plot's background, typically —
// which keeps the leader readable where it crosses marks. A caller that
// lays labels out itself (CalloutLayout) paints every leader before any
// text, so no knockout runs over a label.
func (pl *CalloutPlacement) PaintLeader(col color.Color, knockout color.Color) {
	if pl.Leader < 2 {
		return
	}
	n := int(pl.Leader)
	c.PaintPolyline(pl.LX[:n], pl.LY[:n], knockout, 3.0).Send()
	c.PaintPolyline(pl.LX[:n], pl.LY[:n], col, 1.0).Send()
}

// calloutBackingAlpha is the opacity of the backing under a label that sits
// on a line: enough for the text to read, short of hiding that the line
// goes on under it.
const calloutBackingAlpha = 0xD0

// PaintBacking dims what is under a label that had to be placed over a
// declared Segment (Crossed): a rectangle the size of the text, w by h as
// given to Add, in col — the plot's background, typically — a little short
// of opaque, so the line is still seen to go on under the text (a colour
// that is not a literal is painted as it is). It paints nothing for a label
// that sits clear. Call it after the leaders and before
// the text.
func (pl *CalloutPlacement) PaintBacking(w, h float32, col color.Color) {
	if !pl.Crossed {
		return
	}
	if col.Kind() == color.ColorKindLiteral {
		col = color.Hex(col.Literal()&^0xFF | min(col.Literal()&0xFF, calloutBackingAlpha))
	}
	x0 := pl.X - float32(pl.AnchorH)*w/2
	y0 := pl.Y - float32(pl.AnchorV)*h/2
	c.PaintRectFilled(x0-1, y0, x0+w+1, y0+h, 2, col).Send()
}

// PaintText draws the placement's text in the proportional face.
func (pl *CalloutPlacement) PaintText(text string, fontSize float32, col color.Color) {
	c.PaintText(pl.X, pl.Y, pl.AnchorH, pl.AnchorV, text, fontSize, col).Send()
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
