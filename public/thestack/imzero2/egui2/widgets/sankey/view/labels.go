package view

import (
	"cmp"
	"slices"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// nodeLabel is one label as planLabels placed it.
type nodeLabel struct {
	name, value string
	// x0..x1 is the text's extent, y its centre line; vx is where the value
	// starts.
	x0, x1, vx, y float32
}

// labelBox is what planLabels needs from a draw: the projection and the
// horizontal bounds of the plot area. A Transform cannot be built outside
// implot, so the tests supply their own.
type labelBox struct {
	pxX, pxY func(float64) float32
	x0, x1   float32
}

// planLabels decides which nodes are labelled, with what, and where.
//
// Labels sit beside the bar, inside the diagram: to the right of it, except at
// the last stage, where they go to its left. A label has the room up to the
// next stage's bars, or half of that where a last-stage label comes the other
// way at the same height. It carries the node's value when name and value both
// fit, and is cut with an ellipsis when not even the name does.
//
// Within a stage the largest nodes are placed first, and one whose label
// would run into a placed one goes without: a missing label is a hover away,
// two printed over each other are neither.
func (s *state) planLabels(b labelBox) {
	s.labels = s.labels[:0]
	nodes := s.lay.Nodes
	last := s.lay.Stages - 1
	s.order = fit(s.order, len(nodes))
	for i := range s.order {
		s.order[i] = i
	}
	slices.SortFunc(s.order, func(a, b int) int {
		return cmp.Or(cmp.Compare(nodes[a].Stage, nodes[b].Stage),
			cmp.Compare(nodes[b].Value, nodes[a].Value), cmp.Compare(a, b))
	})
	row := s.fontSize * labelRowFactor
	stage := -1
	for _, i := range s.order {
		n := &nodes[i]
		if n.Stage != stage {
			stage, s.spans = n.Stage, s.spans[:0]
		}
		top, bot := b.pxY(n.Y1), b.pxY(n.Y0)
		if bot-top < minLabelBarPx {
			continue
		}
		cy := (top + bot) / 2
		if slices.ContainsFunc(s.spans, func(sp [2]float32) bool { return cy-row/2 < sp[1] && cy+row/2 > sp[0] }) {
			continue
		}

		left := n.Stage == last && last > 0
		var from, to float32
		if left {
			from, to = b.x0, b.pxX(n.X0)-labelGapPx
			if x, ok := s.stageEdge(b, n.Stage-1, false); ok {
				from = x + labelGapPx
			}
		} else {
			from, to = b.pxX(n.X1)+labelGapPx, b.x1
			if x, ok := s.stageEdge(b, n.Stage+1, true); ok {
				to = x - labelGapPx
			}
		}
		if (left && s.facing(b, n.Stage-1, cy, row)) || (n.Stage == last-1 && s.facing(b, last, cy, row)) {
			if left {
				from = (from+to)/2 + labelGapPx
			} else {
				to = (from+to)/2 - labelGapPx
			}
		}
		// Panned or zoomed, the bar can be outside the plot area, and its
		// label with it.
		from, to = max(from, b.x0), min(to, b.x1)

		l := nodeLabel{name: n.Label, y: cy}
		wName, wValue := implot.EstimateTextWidth(l.name, s.fontSize), float32(0)
		if s.opts.FormatValue != nil {
			l.value = s.opts.FormatValue(n.Value)
			wValue = s.fontSize*0.6 + implot.EstimateTextWidth(l.value, s.fontSize)
		}
		if wName+wValue > to-from {
			l.value, wValue = "", 0
		}
		if wName > to-from {
			if l.name = implot.Elide(l.name, to-from, s.fontSize); l.name == "" {
				continue
			}
			wName = implot.EstimateTextWidth(l.name, s.fontSize)
		}
		l.x0 = from
		if left {
			l.x0 = to - wName - wValue
		}
		l.vx = l.x0 + wName + s.fontSize*0.6
		l.x1 = l.x0 + wName + wValue
		s.labels = append(s.labels, l)
		s.spans = append(s.spans, [2]float32{cy - row/2, cy + row/2})
	}
}

// stageEdge is the pixel x of a stage's bars, their left edge or their right.
func (s *state) stageEdge(b labelBox, stage int, leftEdge bool) (x float32, ok bool) {
	for i := range s.lay.Nodes {
		if n := &s.lay.Nodes[i]; n.Stage == stage {
			if leftEdge {
				return b.pxX(n.X0), true
			}
			return b.pxX(n.X1), true
		}
	}
	return 0, false
}

// facing reports whether a bar of stage has its label's row at height cy.
func (s *state) facing(b labelBox, stage int, cy float32, row float32) bool {
	for i := range s.lay.Nodes {
		n := &s.lay.Nodes[i]
		if n.Stage != stage {
			continue
		}
		if y := (b.pxY(n.Y0) + b.pxY(n.Y1)) / 2; y-row < cy && cy < y+row {
			return true
		}
	}
	return false
}

// drawLabels paints the planned labels, each on a ground of the background's
// colour: a ribbon can have any hue, and no single ink reads on all of them.
func (s *state) drawLabels(dc implot.DrawCtx) {
	s.planLabels(labelBox{pxX: dc.T.PxX, pxY: dc.T.PxY, x0: dc.AreaX, x1: dc.AreaX + dc.AreaW})
	if len(s.labels) == 0 {
		return
	}
	s.rMinX, s.rMinY = s.rMinX[:0], s.rMinY[:0]
	s.rMaxX, s.rMaxY, s.rCols = s.rMaxX[:0], s.rMaxY[:0], s.rCols[:0]
	ground := withAlpha(styletokens.NeutralBgExtreme.AsHex(), labelGroundAlpha)
	half := s.fontSize * labelRowFactor / 2
	for i := range s.labels {
		l := &s.labels[i]
		s.rMinX = append(s.rMinX, l.x0-labelPadPx)
		s.rMaxX = append(s.rMaxX, l.x1+labelPadPx)
		s.rMinY = append(s.rMinY, l.y-half)
		s.rMaxY = append(s.rMaxY, l.y+half)
		s.rCols = append(s.rCols, ground)
	}
	c.PaintRectsFilled(s.rMinX, s.rMinY, s.rMaxX, s.rMaxY, color.ColorsFromU32(s.rCols)).Send()
	ink := color.Hex(styletokens.NeutralTextPrimary.AsHex())
	quiet := color.Hex(styletokens.NeutralTextSecondary.AsHex())
	for i := range s.labels {
		l := &s.labels[i]
		c.PaintText(l.x0, l.y, 0, 1, l.name, s.fontSize, ink).Send()
		if l.value != "" {
			c.PaintText(l.vx, l.y, 0, 1, l.value, s.fontSize, quiet).Send()
		}
	}
}
