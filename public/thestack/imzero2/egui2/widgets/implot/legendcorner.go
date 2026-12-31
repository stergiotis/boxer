package implot

import "math"

// The corner of an inside legend — a house extension. Upstream puts the
// legend where the caller says, by default over the top-left corner, and a
// plot whose data is in that corner has its legend drawn over it. Here an
// inside legend stands in the corner of the plot area where it covers the
// least of what the plot draws (matplotlib's loc="best", among corners).

// legendCornerE is a corner of the plot area. The order is the one corners
// are preferred in when they cover equally little: top-left first, where a
// legend stood before the choice and where a reader looks first.
type legendCornerE uint8

const (
	legendCornerTopLeft legendCornerE = iota
	legendCornerTopRight
	legendCornerBottomLeft
	legendCornerBottomRight
	legendCornerCount
)

// LegendCornerE names the corner an inside legend stands in, for
// SetupLegendCorner.
type LegendCornerE uint8

const (
	// LegendCornerAuto is the default: the corner where the legend covers
	// the least of what the plot draws.
	LegendCornerAuto LegendCornerE = iota
	LegendCornerTopLeft
	LegendCornerTopRight
	LegendCornerBottomLeft
	LegendCornerBottomRight
)

// SetupLegendCorner keeps an inside legend in the corner named, whatever
// the plot draws there: for a plot whose reader has learnt where its legend
// is, or one of several side by side whose legends should line up.
// LegendCornerAuto gives the choice back. It does nothing for a legend
// outside the plot area. Like every Setup call it holds for this frame only
// and must precede the first item.
func (p *Plot) SetupLegendCorner(corner LegendCornerE) *Plot {
	if p.warnIfLocked("SetupLegendCorner") {
		return p
	}
	if corner > LegendCornerBottomRight {
		corner = LegendCornerAuto
	}
	p.legendCornerPin = corner
	return p
}

// legendInset is the room between an inside legend and the area's border.
const legendInset = float32(8)

// legendCornerOrigin is the legend box's top-left in the given corner.
func (p *Plot) legendCornerOrigin(corner legendCornerE, areaX, areaY, areaW, areaH float32) (x, y float32) {
	x, y = areaX+legendInset, areaY+legendInset
	if corner == legendCornerTopRight || corner == legendCornerBottomRight {
		x = max(areaX+areaW-legendInset-p.legendW, x)
	}
	if corner == legendCornerBottomLeft || corner == legendCornerBottomRight {
		y = max(areaY+areaH-legendInset-p.legendH, y)
	}
	return x, y
}

// placeLegendInside chooses the corner an inside legend stands in this
// frame: the one whose box covers the least of the frame's marks
// (legendCover), top-left where several cover as little.
//
// The corner is kept from frame to frame and given up only for one that is
// clear, or covers less than half as much: a legend that changed corner
// with every mark that drifted under it would be harder to read than one
// that covers a little. It is not changed while the view is being dragged.
func (p *Plot) placeLegendInside(tr transform, areaX, areaY, areaW, areaH float32) {
	st := p.st
	if !p.legendInArea() {
		return
	}
	if p.legendCornerPin != LegendCornerAuto {
		// A corner the caller named is not one this frame chose: the frame
		// after the pin is lifted chooses afresh.
		st.legendCorner, st.legendCornerSet = legendCornerE(p.legendCornerPin-1), false
		return
	}
	if st.dragging && st.legendCornerSet {
		return
	}
	var boxes [legendCornerCount][4]float32
	for k := range legendCornerCount {
		x, y := p.legendCornerOrigin(k, areaX, areaY, areaW, areaH)
		boxes[k] = [4]float32{x, y, x + p.legendW, y + p.legendH}
	}
	var cover [legendCornerCount]int
	for si := range p.series {
		s := &p.series[si]
		if st.hidden[s.label] {
			continue
		}
		sTr := p.seriesTransform(s, tr, areaX, areaY, areaW, areaH)
		legendCover(s, sTr, &boxes, &cover)
	}
	best := legendCornerTopLeft
	for k := range legendCornerCount {
		if cover[k] < cover[best] {
			best = k
		}
	}
	if st.legendCornerSet {
		if cur := cover[st.legendCorner]; cur == 0 || (cover[best] > 0 && cover[best]*2 >= cur) {
			return
		}
	}
	st.legendCorner, st.legendCornerSet = best, true
}

// legendCover adds, per box, how much of the series s the box covers: the
// points of a scatter, stem, error-bar, ellipse or text series inside it, the
// pieces of a line or step line that run through it, the bars that reach into
// it, and one for an infinite line that crosses it. Fills, images and heat maps
// are not counted — they are under a legend wherever it stands.
func legendCover(s *seriesFrame, tr transform, boxes *[legendCornerCount][4]float32, cover *[legendCornerCount]int) {
	n := min(len(s.xs), len(s.ys))
	hit := func(x0, y0, x1, y1 float32) {
		// The marks of [x0,x1]×[y0,y1] reach into a box.
		for k := range boxes {
			if b := &boxes[k]; x1 >= b[0] && x0 <= b[2] && y1 >= b[1] && y0 <= b[3] {
				cover[k]++
			}
		}
	}
	switch s.kind {
	case seriesKindLine, seriesKindStairs:
		piece := func(ax, ay, bx, by float32) {
			for k := range boxes {
				b := &boxes[k]
				if (ax < b[0] && bx < b[0]) || (ax > b[2] && bx > b[2]) || (ay < b[1] && by < b[1]) || (ay > b[3] && by > b[3]) {
					continue
				}
				if _, _, ok := lastInRect(ax, ay, bx, by, b[0], b[1], b[2], b[3]); ok {
					cover[k]++
				}
			}
		}
		var qx, qy float32
		have := false
		for i := range n {
			px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
			if !isFinite32(px) || !isFinite32(py) {
				have = false
				continue
			}
			if have {
				if s.kind == seriesKindStairs {
					piece(qx, qy, px, qy)
					piece(px, qy, px, py)
				} else {
					piece(qx, qy, px, py)
				}
			}
			qx, qy, have = px, py, true
		}
	case seriesKindDensity:
		stride := max(n/4096, 1)
		for i := 0; i < n; i += stride {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
			if isFinite32(px) && isFinite32(py) {
				hit(px, py, px, py)
			}
		}
	case seriesKindScatter, seriesKindScatterStyled, seriesKindStems, seriesKindErrV, seriesKindErrH, seriesKindErrXY, seriesKindText:
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
			if isFinite32(px) && isFinite32(py) {
				hit(px, py, px, py)
			}
		}
	case seriesKindEllipses:
		var bufX [17]float64
		var bufY [17]float64
		for _, sp := range s.ellipses {
			ex, ey := EllipsePoints(sp, 16, bufX[:0], bufY[:0])
			for i := range len(ex) - 1 {
				if !tr.validPoint(ex[i], ey[i]) {
					continue
				}
				px, py := tr.pxX(ex[i]), tr.pxY(ey[i])
				if isFinite32(px) && isFinite32(py) {
					hit(px, py, px, py)
				}
			}
		}
	case seriesKindBars, seriesKindBarsH:
		half := s.width / 2
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			ref := s.yref
			if s.refs != nil {
				if i >= len(s.refs) || !isFinite(s.refs[i]) {
					continue
				}
				ref = s.refs[i]
			}
			var x0, x1, y0, y1 float32
			if s.kind == seriesKindBarsH {
				x0, x1 = tr.pxX(ref), tr.pxX(s.xs[i])
				y0, y1 = tr.pxY(s.ys[i]-half), tr.pxY(s.ys[i]+half)
			} else {
				x0, x1 = tr.pxX(s.xs[i]-half), tr.pxX(s.xs[i]+half)
				y0, y1 = tr.pxY(ref), tr.pxY(s.ys[i])
			}
			hit(min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1))
		}
	case seriesKindInfV:
		for i := range s.xs {
			if px := tr.pxX(s.xs[i]); isFinite32(px) {
				hit(px, float32(math.Inf(-1)), px, float32(math.Inf(1)))
			}
		}
	case seriesKindInfH:
		for i := range s.ys {
			if py := tr.pxY(s.ys[i]); isFinite32(py) {
				hit(float32(math.Inf(-1)), py, float32(math.Inf(1)), py)
			}
		}
	}
}
