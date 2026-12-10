package implot

import (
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
// hit region from a Custom item) for the reader to find them by. An empty
// text is no label.
//
// Labels keep clear of each other, of the marks of the frame's Scatter
// series and of their own leaders, and stay off the frame's Line and Stairs
// series and its error bars where a nearby slot allows. The order of the points is their
// priority: an earlier point's label is placed first. A legend inside the
// plot area is kept clear.
//
// The picture is a function of the frame — the view, the labels, the
// series — and of nothing before it, with one exception: while the person
// pans or zooms, by a drag or the wheel, a label keeps its place for as long
// as it fits there, and the layout they arrive at stays until something
// else changes the view or the data. So a plot nobody has moved, an export
// included, draws the same labels in the same places every time, and a plot
// under the hand does not reshuffle its labels at every step. A pan moves
// labels with their points in either case (callout.go has the reasoning).
// SetupPointLabels' NoMemory drops the exception.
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
		place[i].PaintText(st.calloutText[place[i].Index], PointLabelFontSize, ink)
	}
}

// layoutPointLabels feeds the frame's marks, lines and labels to the plot's
// callout layout and solves it. It paints nothing; st.calloutText holds the
// texts by the placements' Index.
func (p *Plot) layoutPointLabels(tr transform, areaX, areaY, areaW, areaH float32) []CalloutPlacement {
	st := p.st
	l := &st.callouts
	// Any constant of the data serves as the pan-invariant reference; the
	// first labelled point is one the transform is known to be finite at.
	refX, refY := areaX, areaY
	total := 0
	for _, f := range p.pointLabels {
		n := min(len(f.xs), len(f.ys), len(f.texts))
		if total == 0 && n > 0 && !math.IsNaN(f.xs[0]) && !math.IsNaN(f.ys[0]) {
			refX, refY = tr.pxX(f.xs[0]), tr.pxY(f.ys[0])
		}
		total += n
	}
	if !isFinite32(refX) || !isFinite32(refY) {
		refX, refY = areaX, areaY
	}
	// sig gathers what the layout is made of besides the view: the options,
	// the legend's box, the obstacles by their count, and every label by
	// its text and its point.
	o := p.pointLabelOpts
	sig := mix64(mix64(mix64(calloutSigSeed, uint64(math.Float32bits(o.Gap))),
		uint64(math.Float32bits(o.LeaderMax))), uint64(uint32(o.Budget)))
	l.Opts = o
	l.Begin(areaX, areaY, areaX+areaW, areaY+areaH, refX, refY)
	if lw, lh := p.legendW, p.legendH; p.legendPlace == LegendInside && !p.noLegend && lw > 0 && lh > 0 {
		lx, ly := p.legendOrigin(areaX, areaY, areaW)
		l.Block(lx-calloutPadX, ly-calloutPadX, lx+lw+calloutPadX, ly+lh+calloutPadX)
		sig = mix64(mix64(sig, uint64(math.Float32bits(lw))), uint64(math.Float32bits(lh)))
	}

	marks, strokes := 0, 0
	for si := range p.series {
		s := &p.series[si]
		if st.hidden[s.label] {
			continue
		}
		n := min(len(s.xs), len(s.ys))
		switch s.kind {
		case kindScatter:
			if marks+n > pointLabelMarkCap {
				continue
			}
			marks += n
			ra := s.radius
			if ra <= 0 {
				ra = 2.5
			}
			for i := range n {
				l.Mark(tr.pxX(s.xs[i]), tr.pxY(s.ys[i]), ra)
			}
		case kindLine:
			strokes += max(n-1, 0)
			for i := 1; i < n; i++ {
				l.Segment(tr.pxX(s.xs[i-1]), tr.pxY(s.ys[i-1]), tr.pxX(s.xs[i]), tr.pxY(s.ys[i]))
			}
		case kindStairs:
			strokes += 2 * max(n-1, 0)
			for i := 1; i < n; i++ {
				x0, y0 := tr.pxX(s.xs[i-1]), tr.pxY(s.ys[i-1])
				x1, y1 := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
				l.Segment(x0, y0, x1, y0)
				l.Segment(x1, y0, x1, y1)
			}
		case kindErrV:
			strokes += min(n, len(s.neg), len(s.pos))
			for i := range min(n, len(s.neg), len(s.pos)) {
				px := tr.pxX(s.xs[i])
				l.Segment(px, tr.pxY(s.ys[i]-s.neg[i]), px, tr.pxY(s.ys[i]+s.pos[i]))
			}
		case kindErrH:
			strokes += min(n, len(s.neg), len(s.pos))
			for i := range min(n, len(s.neg), len(s.pos)) {
				py := tr.pxY(s.ys[i])
				l.Segment(tr.pxX(s.xs[i]-s.neg[i]), py, tr.pxX(s.xs[i]+s.pos[i]), py)
			}
		}
	}

	sig = mix64(mix64(sig, uint64(marks)), uint64(strokes))

	st.calloutText = st.calloutText[:0]
	key := uint32(0)
	for _, f := range p.pointLabels {
		n := min(len(f.xs), len(f.ys), len(f.texts))
		sig = mix64(mix64(sig, uint64(n)), uint64(math.Float32bits(f.radius)))
		for i := range n {
			key++
			text := f.texts[i]
			sig = mix64(mix64(mix64(sig, math.Float64bits(f.xs[i])), math.Float64bits(f.ys[i])), hashText(text))
			if text == "" || math.IsNaN(f.xs[i]) || math.IsNaN(f.ys[i]) {
				continue
			}
			px, py := tr.pxX(f.xs[i]), tr.pxY(f.ys[i])
			if !isFinite32(px) || !isFinite32(py) {
				continue
			}
			l.Add(key-1, px, py, f.radius, EstimateTextWidth(text, PointLabelFontSize), PointLabelFontSize+2)
			st.calloutText = append(st.calloutText, text)
		}
	}

	// The slots of the last layout are kept only where the person's own
	// pan or zoom leads from it to this one, and from then on while nothing
	// else moves: there the alternative is labels trading places under the
	// hand. Everywhere else — the frames of a plot settling into its pane,
	// a fit, a box zoom, a link, a resize, other data, and every frame
	// before the first pan or zoom — the layout is made from nothing, so
	// it is the one this frame alone gives, however the frame was reached.
	view := [8]float64{tr.txmin, tr.tymin, tr.sx, tr.sy, tr.px0, tr.py0, tr.plotW, tr.plotH}
	fresh := sig != st.calloutSig ||
		scaleJumped(st.calloutView[2], tr.sx) || scaleJumped(st.calloutView[3], tr.sy) ||
		(!st.movedByHand && (view != st.calloutView || !st.calloutHeld))
	if fresh {
		l.Forget()
		st.calloutHeld = false
	} else if st.movedByHand {
		st.calloutHeld = true
	}
	st.calloutSig, st.calloutView = sig, view
	return l.Solve()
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
