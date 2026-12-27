package pointlabel

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// The painters draw one placement each. A caller paints every leader before
// any backing or text, so that no leader's knockout runs over a label.

// PaintLeader draws the placement's leader line, if it has one: the stroke
// in col over a wider one in knockout — the picture's background, typically
// — which keeps the leader readable where it crosses marks.
func (pl *Placement) PaintLeader(col color.Color, knockout color.Color) {
	if pl.Leader < 2 {
		return
	}
	n := int(pl.Leader)
	c.PaintPolyline(pl.LX[:n], pl.LY[:n], knockout, 3.0).Send()
	c.PaintPolyline(pl.LX[:n], pl.LY[:n], col, 1.0).Send()
}

// PaintLeaderDotted draws the placement's leader, if it has one, as a
// dotted line in col: for a picture whose own solid lines mean something —
// a graph's edges, a map's routes — so that a leader is not read as one.
func (pl *Placement) PaintLeaderDotted(col color.Color) {
	for k := 1; k < int(pl.Leader); k++ {
		c.PaintDashedLine(pl.LX[k-1], pl.LY[k-1], pl.LX[k], pl.LY[k], 1.5, 2.5, col, 1).Send()
	}
}

// backingAlpha is the opacity of the backing under a label that sits on a
// line: enough for the text to read, short of hiding that the line goes on
// under it.
const backingAlpha = 0xD0

// PaintBacking dims what is under a label that had to be placed over a
// declared Segment (Crossed): a rectangle the size of the text, w by h as
// given to Add, in col — the picture's background, typically — a little
// short of opaque, so the line is still seen to go on under the text (a
// colour that is not a literal is painted as it is). It paints nothing for
// a label that sits clear. Call it after the leaders and before the text.
func (pl *Placement) PaintBacking(w, h float32, col color.Color) {
	if !pl.Crossed {
		return
	}
	pl.PaintBox(w, h, col, backingAlpha)
}

// PaintBox fills the rectangle the placement's text takes, w by h as given
// to Add, in col at no more than the opacity alpha (a colour that is not a
// literal is painted as it is): the backing of a label over a picture that
// has no quiet background to sit on, a map's tiles for one.
func (pl *Placement) PaintBox(w, h float32, col color.Color, alpha uint8) {
	if col.Kind() == color.ColorKindLiteral {
		col = color.Hex(col.Literal()&^0xFF | min(col.Literal()&0xFF, uint32(alpha)))
	}
	x0 := pl.X - float32(pl.AnchorH)*w/2
	y0 := pl.Y - float32(pl.AnchorV)*h/2
	c.PaintRectFilled(x0-1, y0, x0+w+1, y0+h, 2, col).Send()
}

// PaintBoxBorder strokes the rectangle PaintBox fills, w by h as given to Add,
// in col at width pixels.
func (pl *Placement) PaintBoxBorder(w, h float32, col color.Color, width float32) {
	x0 := pl.X - float32(pl.AnchorH)*w/2
	y0 := pl.Y - float32(pl.AnchorV)*h/2
	c.PaintRectStroke(x0-1, y0, x0+w+1, y0+h, 2, col, width).Send()
}

// PaintText draws the placement's text in the proportional face.
func (pl *Placement) PaintText(text string, fontSize float32, col color.Color) {
	c.PaintText(pl.X, pl.Y, pl.AnchorH, pl.AnchorV, text, fontSize, col).Send()
}

// PaintTextInBox draws the placement's text centred in the rectangle
// PaintBox fills, w wide as given to Add. The width a box is given is an
// estimate that runs wide for most Latin text, so text set at the box's
// edge leaves the whole of the difference on the other side; centred, a
// box that is drawn reads as a chip with even margins. The text moves by
// half the difference, which is why PaintText is the default: a label
// without a box should begin where its place does.
func (pl *Placement) PaintTextInBox(text string, w, fontSize float32, col color.Color) {
	x := pl.X + (1-float32(pl.AnchorH))*w/2
	c.PaintText(x, pl.Y, 1, pl.AnchorV, text, fontSize, col).Send()
}

// PaintTextCentered draws the placement's text centred horizontally and
// vertically in the rectangle PaintBox fills, w by h as given to Add.
func (pl *Placement) PaintTextCentered(text string, w, h, fontSize float32, col color.Color) {
	x := pl.X + (1-float32(pl.AnchorH))*w/2
	y := pl.Y + (1-float32(pl.AnchorV))*h/2
	c.PaintText(x, y, 1, 1, text, fontSize, col).Send()
}
