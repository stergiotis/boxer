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
// priority: an earlier point's label is placed first. Across frames a label
// keeps its place while it still fits there, and a pan moves labels with
// their points (callout.go has the reasoning); a view that jumps — a fit, a
// box zoom — is laid out afresh. A legend inside the plot area is kept clear.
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
	if total != st.calloutCount || scaleJumped(st.calloutSX, tr.sx) || scaleJumped(st.calloutSY, tr.sy) {
		// A different set of labels, whose remembered slots name other
		// points; or a view that is not a step on from the last one — a
		// fit, a box zoom, the first frames of a plot settling into its
		// pane — where there is no picture to stay consistent with, and the
		// layout should be the one the view alone gives.
		st.calloutCount = total
		l.Forget()
	}
	st.calloutSX, st.calloutSY = tr.sx, tr.sy
	l.Opts = p.pointLabelOpts
	l.Begin(areaX, areaY, areaX+areaW, areaY+areaH, refX, refY)
	if lw, lh := p.legendW, p.legendH; p.legendPlace == LegendInside && !p.noLegend && lw > 0 && lh > 0 {
		lx, ly := p.legendOrigin(areaX, areaY, areaW)
		l.Block(lx-calloutPadX, ly-calloutPadX, lx+lw+calloutPadX, ly+lh+calloutPadX)
	}

	marks := 0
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
			for i := range min(n, len(s.neg), len(s.pos)) {
				px := tr.pxX(s.xs[i])
				l.Segment(px, tr.pxY(s.ys[i]-s.neg[i]), px, tr.pxY(s.ys[i]+s.pos[i]))
			}
		case kindErrH:
			for i := range min(n, len(s.neg), len(s.pos)) {
				py := tr.pxY(s.ys[i])
				l.Segment(tr.pxX(s.xs[i]-s.neg[i]), py, tr.pxX(s.xs[i]+s.pos[i]), py)
			}
		}
	}

	st.calloutText = st.calloutText[:0]
	key := uint32(0)
	for _, f := range p.pointLabels {
		n := min(len(f.xs), len(f.ys), len(f.texts))
		for i := range n {
			key++
			text := f.texts[i]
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
	return l.Solve()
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
