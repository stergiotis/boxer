package implot

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// imageFrame carries one Image declaration to the render pass.
type imageFrame struct {
	pix            []uint32
	rows, cols     int
	x0, y0, x1, y1 float64
	version        uint64
}

// Image declares a rows×cols RGBA (0xRRGGBBAA, row 0 at the TOP edge y1 —
// Heatmap's orientation contract) texture drawn across the plot-space rect
// (x0,y0)-(x1,y1). The caller owns the pixel buffer and bumps version when
// its content changes; an unchanged version ships no pixels and reuses the
// GPU-resident texture (the mapRaster ship-once protocol — the substrate
// has no upstream-style GPU texture handles, see doc.go).
func (p *Plot) Image(label string, pix []uint32, rows int, cols int, x0 float64, y0 float64, x1 float64, y1 float64, version uint64) *Plot {
	p.setupLocked = true
	p.takeNextStyle() // pixel content owns its colors; an override must not leak
	if !p.st.hidden[label] {
		p.fitX(x0)
		p.fitX(x1)
		p.fitY(y0)
		p.fitY(y1)
	}
	p.series = append(p.series, seriesFrame{kind: seriesKindImage, label: label,
		xAxis: p.activeXAxis(), yAxis: p.activeYAxis(), slot: p.assignSlot(label),
		img: &imageFrame{pix: pix, rows: rows, cols: cols, x0: x0, y0: y0, x1: x1, y1: y1, version: version}})
	return p
}

type imgFlipCache struct {
	pix      []uint32
	srcVer   uint64
	rows     int
	cols     int
	flipMask uint8
}

// emitImage renders one image declaration through the ship-once protocol:
// pixels go over the wire only on a version change or when the host
// reports the texture starved (hidden-tab discard, LRU eviction).
func (p *Plot) emitImage(s *seriesFrame, tr transform) {
	im := s.img
	n := im.rows * im.cols
	if n == 0 || len(im.pix) < n {
		return
	}
	st := p.st
	if st.imgSent == nil {
		st.imgSent = make(map[string]uint64, 2)
	}
	texId := p.ids.PrepareStr("img-" + s.label).Derive()
	sm := c.CurrentApplicationState.StateManager

	px0, px1 := tr.pxX(im.x0), tr.pxX(im.x1)
	if px1 < px0 {
		px0, px1 = px1, px0
	}
	py0, py1 := tr.pxY(im.y1), tr.pxY(im.y0)
	if py1 < py0 {
		py0, py1 = py1, py0
	}

	var flipMask uint8
	if tr.invertX {
		flipMask |= 1
	}
	if tr.invertY {
		flipMask |= 2
	}

	pix := im.pix[:n]
	// Pack orientation bits into the effective version so toggling AxisFlagsInvert
	// always forces a texture refresh even when the caller's version did not bump.
	effVer := im.version*4 + uint64(flipMask)
	if flipMask != 0 {
		if st.imgFlip == nil {
			st.imgFlip = make(map[string]*imgFlipCache, 2)
		}
		fc := st.imgFlip[s.label]
		if fc == nil {
			fc = &imgFlipCache{}
			st.imgFlip[s.label] = fc
		}
		if fc.srcVer != im.version || fc.flipMask != flipMask || fc.rows != im.rows || fc.cols != im.cols || len(fc.pix) != n {
			if cap(fc.pix) < n {
				fc.pix = make([]uint32, n)
			}
			fc.pix = fc.pix[:n]
			for r := range im.rows {
				dstR := r
				if tr.invertY {
					dstR = im.rows - 1 - r
				}
				for cix := range im.cols {
					dstC := cix
					if tr.invertX {
						dstC = im.cols - 1 - cix
					}
					fc.pix[dstR*im.cols+dstC] = im.pix[r*im.cols+cix]
				}
			}
			fc.srcVer = im.version
			fc.rows = im.rows
			fc.cols = im.cols
			fc.flipMask = flipMask
		}
		pix = fc.pix
	}

	send := pix
	if sent, ok := st.imgSent[s.label]; ok && sent == effVer && !sm.TextureStarved(texId) {
		send = emptyPixels
	}
	c.PaintImage(texId, px0, py0, px1, py1,
		uint32(im.cols), uint32(im.rows), effVer, send).
		Send()
	st.imgSent[s.label] = effVer
}
