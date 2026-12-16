package implot

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

const (
	// readoutInsetX and readoutInsetY are from the area's border to the
	// hover readout.
	readoutInsetX = float32(4)
	readoutInsetY = float32(3)
	// readoutTextH is the height allowed for its one line.
	readoutTextH = float32(tickFontSize * 1.4)
	// readoutLegendGap is the least room between it and the legend.
	readoutLegendGap = float32(4)
)

// placeReadout finds the corner of the plot area for a hover readout textW
// wide: bottom-right as upstream, or the next of bottom-left, top-right and
// top-left where an inside legend leaves room for it. The legend does not
// move for the readout: it stands where it covers the fewest marks, whether
// or not a pointer is over the plot. clear is false when the legend reaches
// into all four, and the corner is then bottom-right.
func (p *Plot) placeReadout(textW, areaX, areaY, areaW, areaH float32) (corner legendCornerE, clear bool) {
	if !p.legendInArea() {
		return legendCornerBottomRight, true
	}
	lx0, ly0 := p.legendOrigin(areaX, areaY, areaW, areaH)
	lx1, ly1 := lx0+p.legendW+readoutLegendGap, ly0+p.legendH+readoutLegendGap
	lx0, ly0 = lx0-readoutLegendGap, ly0-readoutLegendGap
	for _, corner = range [...]legendCornerE{legendCornerBottomRight, legendCornerBottomLeft, legendCornerTopRight, legendCornerTopLeft} {
		x, y := readoutOrigin(corner, textW, areaX, areaY, areaW, areaH)
		if x >= lx1 || x+textW <= lx0 || y >= ly1 || y+readoutTextH <= ly0 {
			return corner, true
		}
	}
	return legendCornerBottomRight, false
}

// readoutOrigin is the top-left of a readout textW wide in the given corner.
func readoutOrigin(corner legendCornerE, textW, areaX, areaY, areaW, areaH float32) (x, y float32) {
	x, y = areaX+readoutInsetX, areaY+readoutInsetY
	if corner == legendCornerTopRight || corner == legendCornerBottomRight {
		x = areaX + areaW - readoutInsetX - textW
	}
	if corner == legendCornerBottomLeft || corner == legendCornerBottomRight {
		y = areaY + areaH - readoutInsetY - readoutTextH
	}
	return x, y
}

// emitReadout draws the hover readout. It runs after the legend: where no
// corner is clear of it, the readout is drawn over it on a ground of its own.
func (p *Plot) emitReadout(text string, areaX, areaY, areaW, areaH float32) {
	textW := monoTextWidth(text, tickFontSize)
	corner, clear := p.placeReadout(textW, areaX, areaY, areaW, areaH)
	x, y := readoutOrigin(corner, textW, areaX, areaY, areaW, areaH)
	if !clear {
		c.PaintRectFilled(x-readoutInsetX, y, x+textW+readoutInsetX, y+readoutTextH+readoutInsetY, 0, color.Hex(colAreaBg)).Send()
	}
	// Anchored at the border it stands by, so that it stays there if the
	// host draws the text a little wider than it was measured.
	hAlign, vAlign := uint8(0), uint8(0)
	if corner == legendCornerTopRight || corner == legendCornerBottomRight {
		x, hAlign = x+textW, 2
	}
	if corner == legendCornerBottomLeft || corner == legendCornerBottomRight {
		y, vAlign = y+readoutTextH, 2
	}
	c.PaintText(x, y, hAlign, vAlign, text, tickFontSize, color.Hex(colReadout)).Monospace().Send()
}
