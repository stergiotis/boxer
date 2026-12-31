package implot

import (
	"math"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
)

// LineStyleE selects the dash pattern applied to line-based plot items
// (Line, Stairs, InfLinesV, InfLinesH, CovarianceEllipses, ConfidenceEllipse)
// via [Plot.SetNextLineStyle].
type LineStyleE uint8

const (
	// LineStyleSolid draws a continuous unbroken stroke (default).
	LineStyleSolid LineStyleE = iota
	// LineStyleDashed draws evenly spaced dashes with arc-length continuity.
	LineStyleDashed
	// LineStyleDotted draws short dot dashes with arc-length continuity.
	LineStyleDotted
	// LineStyleDashDot draws alternating long dashes and dots.
	LineStyleDashDot
)

// String returns a human-readable name for the line style.
func (inst LineStyleE) String() string {
	switch inst {
	case LineStyleDashed:
		return "dashed"
	case LineStyleDotted:
		return "dotted"
	case LineStyleDashDot:
		return "dash-dot"
	default:
		return "solid"
	}
}

func dashPattern(style LineStyleE, weight float32) (pat [4]float32, n int) {
	s := max(weight/1.5, 1.0)
	switch style {
	case LineStyleDashed:
		return [4]float32{6.0 * s, 4.0 * s}, 2
	case LineStyleDotted:
		return [4]float32{1.5 * s, 3.5 * s}, 2
	case LineStyleDashDot:
		return [4]float32{7.0 * s, 3.0 * s, 1.5 * s, 3.0 * s}, 4
	default:
		return [4]float32{}, 0
	}
}

// clipSegment64 clips segment (ax,ay)->(bx,by) to [x0,x1]x[y0,y1] via
// Liang-Barsky in float64, returning parametric bounds [t0, t1] in [0, 1].
func clipSegment64(ax, ay, bx, by, x0, y0, x1, y1 float64) (t0, t1 float64, ok bool) {
	dx, dy := bx-ax, by-ay
	t0, t1 = 0.0, 1.0
	clip := func(p, q float64) bool {
		switch {
		case p == 0:
			return q >= 0
		case p < 0:
			r := q / p
			if r > t1 {
				return false
			}
			if r > t0 {
				t0 = r
			}
		default:
			r := q / p
			if r < t0 {
				return false
			}
			if r < t1 {
				t1 = r
			}
		}
		return true
	}
	if !clip(-dx, ax-x0) || !clip(dx, x1-ax) || !clip(-dy, ay-y0) || !clip(dy, y1-ay) {
		return 0, 0, false
	}
	return t0, t1, true
}

// dashPolyline decomposes a pixel-space polyline (xs, ys) into dashed line
// segments while maintaining continuous arc-length phase across vertices so
// dense curves never reset their dash pattern at intermediate vertices.
func dashPolyline(
	xs, ys []float32,
	pattern []float32,
	x0s, y0s, x1s, y1s []float32,
) ([]float32, []float32, []float32, []float32) {
	return dashPolylineClipped(xs, ys, pattern, [4]float32{}, false, x0s, y0s, x1s, y1s)
}

func dashPolylineClipped(
	xs, ys []float32,
	pattern []float32,
	clip [4]float32,
	useClip bool,
	x0s, y0s, x1s, y1s []float32,
) ([]float32, []float32, []float32, []float32) {
	n := min(len(xs), len(ys))
	if n < 2 || len(pattern) < 2 {
		return x0s, y0s, x1s, y1s
	}
	period := 0.0
	for _, p := range pattern {
		if !(p > 0) || !isFinite32(p) {
			return x0s, y0s, x1s, y1s
		}
		period += float64(p)
	}
	if !(period > 1e-4) || !isFinite(period) {
		return x0s, y0s, x1s, y1s
	}
	phase := 0.0
	cx0, cy0, cx1, cy1 := float64(clip[0]), float64(clip[1]), float64(clip[2]), float64(clip[3])
	for i := 1; i < n; i++ {
		ax32, ay32 := xs[i-1], ys[i-1]
		bx32, by32 := xs[i], ys[i]
		if !isFinite32(ax32) || !isFinite32(ay32) || !isFinite32(bx32) || !isFinite32(by32) {
			phase = 0
			continue
		}
		ax, ay := float64(ax32), float64(ay32)
		bx, by := float64(bx32), float64(by32)
		dx, dy := bx-ax, by-ay
		segLen := math.Hypot(dx, dy)
		if !(segLen > 1e-4) || !isFinite(segLen) {
			continue
		}
		startDist, endDist := 0.0, segLen
		if useClip {
			t0, t1, ok := clipSegment64(ax, ay, bx, by, cx0, cy0, cx1, cy1)
			if !ok {
				phase = math.Mod(phase+segLen, period)
				continue
			}
			startDist = t0 * segLen
			endDist = t1 * segLen
		}
		localPhase := math.Mod(phase+startDist, period)
		if localPhase < 0 {
			localPhase += period
		}
		patIdx := 0
		rem := float64(pattern[0])
		for patIdx < len(pattern)-1 && localPhase >= rem {
			localPhase -= rem
			patIdx++
			rem = float64(pattern[patIdx])
		}
		rem -= localPhase
		if rem <= 1e-4 {
			patIdx = (patIdx + 1) % len(pattern)
			rem = float64(pattern[patIdx])
		}
		ux, uy := dx/segLen, dy/segLen
		pos := startDist
		for pos < endDist {
			step := min(rem, endDist-pos)
			nextPos := pos + step
			if !(nextPos > pos) {
				break
			}
			if patIdx%2 == 0 && step > 1e-4 {
				x0s = append(x0s, float32(ax+ux*pos))
				y0s = append(y0s, float32(ay+uy*pos))
				x1s = append(x1s, float32(ax+ux*nextPos))
				y1s = append(y1s, float32(ay+uy*nextPos))
			}
			pos = nextPos
			rem -= step
			if rem <= 1e-4 {
				patIdx = (patIdx + 1) % len(pattern)
				rem = float64(pattern[patIdx])
			}
		}
		phase = math.Mod(phase+segLen, period)
	}
	return x0s, y0s, x1s, y1s
}

func (p *Plot) emitStyledPolyline(xs, ys []float32, style LineStyleE, colHex uint32, weight float32, areaX, areaY, areaW, areaH float32) {
	if len(xs) < 2 {
		return
	}
	pat, pn := dashPattern(style, weight)
	if pn == 0 {
		c.PaintPolyline(xs, ys, color.Hex(colHex), weight).Send()
		return
	}
	pad := max(weight*2, 4)
	clip := [4]float32{areaX - pad, areaY - pad, areaX + areaW + pad, areaY + areaH + pad}
	st := p.st
	st.segX0, st.segY0 = st.segX0[:0], st.segY0[:0]
	st.segX1, st.segY1 = st.segX1[:0], st.segY1[:0]
	st.segX0, st.segY0, st.segX1, st.segY1 = dashPolylineClipped(xs, ys, pat[:pn], clip, true, st.segX0, st.segY0, st.segX1, st.segY1)
	if len(st.segX0) == 0 {
		return
	}
	st.segCols = st.segCols[:0]
	for range len(st.segX0) {
		st.segCols = append(st.segCols, colHex)
	}
	c.PaintSegments(st.segX0, st.segY0, st.segX1, st.segY1, color.ColorsFromU32(st.segCols), weight).Send()
}

func (p *Plot) emitStyledSegment(x0, y0, x1, y1 float32, style LineStyleE, colHex uint32, weight float32, areaX, areaY, areaW, areaH float32) {
	if style == LineStyleSolid {
		c.PaintLine(x0, y0, x1, y1, color.Hex(colHex), weight).Send()
		return
	}
	xs := [2]float32{x0, x1}
	ys := [2]float32{y0, y1}
	p.emitStyledPolyline(xs[:], ys[:], style, colHex, weight, areaX, areaY, areaW, areaH)
}

// ScatterOptions configures per-datum visual encoding for [Plot.ScatterStyled].
// Zero fields fall back to series defaults (MarkerCircle, radius 3.5, series
// palette colour, no outline).
type ScatterOptions struct {
	// Colormap maps ColorValues to RGBA colours (supports continuous scales as
	// well as discrete Bins and Boundaries).
	Colormap *colormap.Config
	// Colors sets an explicit 0xRRGGBBAA fill colour per point. Takes
	// precedence over ColorValues when non-empty.
	Colors []uint32
	// ColorValues maps scalar values through Colormap to per-point fill
	// colours. Ignored when Colors is non-empty or Colormap is nil.
	ColorValues []float64
	// Radii sets an explicit logical-pixel radius per point (entries <= 0 fall
	// back to Radius). Takes precedence over SizeValues when non-empty.
	Radii []float32
	// SizeValues maps non-negative scalar values to area-proportional radii in
	// [MinRadius, MaxRadius] using square-root scaling so marker area scales
	// linearly with value.
	SizeValues []float64
	// SizeMin and SizeMax optionally fix the SizeValues domain mapped to
	// [MinRadius, MaxRadius]. When SizeMax <= 0 or SizeMax <= SizeMin, the
	// domain is derived automatically from the finite non-negative entries of
	// SizeValues.
	SizeMin float64
	SizeMax float64
	// Radius is the fallback marker radius in logical pixels (defaults to 3.5).
	Radius float32
	// MinRadius and MaxRadius bound area-scaled radii for SizeValues
	// (default 2.5 and 12.0 logical pixels).
	MinRadius float32
	MaxRadius float32
	// OutlineColor optionally strokes each marker's border (0 disables).
	OutlineColor uint32
	// OutlineWeight sets the border stroke width in logical pixels (default 1.0).
	OutlineWeight float32
	// Marker selects the glyph drawn for each point (default MarkerCircle).
	Marker MarkerE
}

// ScatterStyled declares a scatter series with per-datum colour and/or
// area-proportional size encoding and optional marker outline, preserving
// exact declaration z-order. Data slices are not copied and must stay valid
// until End.
func (p *Plot) ScatterStyled(label string, xs []float64, ys []float64, opts ScatterOptions) *Plot {
	if p.warnIfEmitting("ScatterStyled") {
		return p
	}
	p.setupLocked = true
	colHex, colOk, weight, lineStyle := p.takeNextStyle()
	slot := p.assignSlot(label)
	if !colOk {
		if len(opts.Colors) > 0 {
			colHex, colOk = opts.Colors[0], true
		} else if len(opts.ColorValues) > 0 && opts.Colormap != nil && len(opts.Colormap.Palette) >= 2 {
			pal := opts.Colormap.Palette
			colHex, colOk = pal[(len(pal)-1)*3/4], true
		}
	}
	n := min(len(xs), len(ys))
	if !p.st.hidden[label] {
		for i := range n {
			if isFinite(xs[i]) && isFinite(ys[i]) {
				p.fitX(xs[i])
				p.fitY(ys[i])
			}
		}
	}
	optsCopy := opts
	p.series = append(p.series, seriesFrame{
		kind:      seriesKindScatterStyled,
		label:     label,
		xs:        xs[:n],
		ys:        ys[:n],
		marker:    opts.Marker,
		lineStyle: lineStyle,
		xAxis:     p.activeXAxis(),
		yAxis:     p.activeYAxis(),
		slot:      slot,
		colHex:    colHex,
		colOk:     colOk,
		weight:    weight,
		scatter:   &optsCopy,
	})
	return p
}

func resolveSizeBounds(opts ScatterOptions, n int) (lo, hi float64, minR, maxR float32, ok bool) {
	if len(opts.Radii) > 0 || len(opts.SizeValues) == 0 {
		return 0, 0, 0, 0, false
	}
	minR = opts.MinRadius
	if !isFinite32(minR) || minR <= 0 {
		minR = 2.5
	}
	maxR = opts.MaxRadius
	if !isFinite32(maxR) || maxR <= 0 {
		maxR = 12.0
	}
	if maxR < minR {
		minR, maxR = maxR, minR
	}
	if isFinite(opts.SizeMin) && isFinite(opts.SizeMax) && opts.SizeMax > 0 && opts.SizeMax > opts.SizeMin {
		return max(opts.SizeMin, 0), opts.SizeMax, minR, maxR, true
	}
	limit := min(n, len(opts.SizeValues))
	lo = math.Inf(1)
	hi = math.Inf(-1)
	for i := range limit {
		v := opts.SizeValues[i]
		if !isFinite(v) || v < 0 {
			continue
		}
		lo = min(lo, v)
		hi = max(hi, v)
	}
	if !isFinite(lo) || !isFinite(hi) {
		return 0, 0, minR, maxR, false
	}
	return lo, hi, minR, maxR, true
}

func sizeToRadius(v, lo, hi float64, minR, maxR float32) (r float32, ok bool) {
	if !isFinite(v) {
		return 0, false
	}
	if v < 0 {
		v = 0
	}
	if !(hi > lo) {
		return (minR + maxR) * 0.5, true
	}
	u := (v - lo) / (hi - lo)
	if u < 0 {
		u = 0
	}
	if u > 1 {
		u = 1
	}
	aMin := float64(minR) * float64(minR)
	aMax := float64(maxR) * float64(maxR)
	return float32(math.Sqrt(aMin + u*(aMax-aMin))), true
}

func scatterBaseRadius(opts ScatterOptions) float32 {
	if isFinite32(opts.Radius) && opts.Radius > 0 {
		return opts.Radius
	}
	return 3.5
}

func scatterPointRadius(opts ScatterOptions, i int, baseR float32, sizeLo, sizeHi float64, minR, maxR float32, hasSizeVals bool) (float32, bool) {
	if len(opts.Radii) > 0 {
		if i < len(opts.Radii) {
			if r := opts.Radii[i]; isFinite32(r) && r > 0 {
				return r, true
			}
		}
		return baseR, true
	}
	if hasSizeVals && i < len(opts.SizeValues) {
		return sizeToRadius(opts.SizeValues[i], sizeLo, sizeHi, minR, maxR)
	}
	return baseR, true
}

func (p *Plot) emitScatterStyled(s *seriesFrame, tr transform, defaultCol uint32, weight float32) {
	if s.scatter == nil {
		return
	}
	opts := *s.scatter
	n := min(len(s.xs), len(s.ys))
	if n == 0 {
		return
	}
	baseR := scatterBaseRadius(opts)
	outW := opts.OutlineWeight
	if !isFinite32(outW) || outW <= 0 {
		outW = 1.0
	}
	hasExplicitColors := len(opts.Colors) > 0
	hasPerColor := hasExplicitColors || (len(opts.ColorValues) > 0 && opts.Colormap != nil)
	sizeLo, sizeHi, minR, maxR, hasSizeVals := resolveSizeBounds(opts, n)
	hasPerRadius := len(opts.Radii) > 0 || hasSizeVals

	// Fast path when no per-datum encoding or outline is active.
	if !hasPerColor && !hasPerRadius && opts.OutlineColor == 0 {
		st := p.st
		st.scratchX, st.scratchY = st.scratchX[:0], st.scratchY[:0]
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			st.scratchX = append(st.scratchX, tr.pxX(s.xs[i]))
			st.scratchY = append(st.scratchY, tr.pxY(s.ys[i]))
		}
		if len(st.scratchX) > 0 {
			c.PaintMarkers(st.scratchX, st.scratchY, uint8(opts.Marker), baseR, color.Hex(defaultCol), weight).Send()
		}
		return
	}

	pointColor := func(i int) uint32 {
		if hasExplicitColors {
			if i < len(opts.Colors) {
				return opts.Colors[i]
			}
			return defaultCol
		}
		if opts.Colormap != nil && i < len(opts.ColorValues) {
			return opts.Colormap.At(opts.ColorValues[i])
		}
		return defaultCol
	}
	pointRadius := func(i int) (float32, bool) {
		return scatterPointRadius(opts, i, baseR, sizeLo, sizeHi, minR, maxR, hasSizeVals)
	}

	st := p.st
	// Batched fast path for unoutlined squares.
	if opts.Marker == MarkerSquare && opts.OutlineColor == 0 {
		st.segX0, st.segY0 = st.segX0[:0], st.segY0[:0]
		st.segX1, st.segY1 = st.segX1[:0], st.segY1[:0]
		st.segCols = st.segCols[:0]
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			r, ok := pointRadius(i)
			if !ok {
				continue
			}
			px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
			st.segX0 = append(st.segX0, px-r)
			st.segY0 = append(st.segY0, py-r)
			st.segX1 = append(st.segX1, px+r)
			st.segY1 = append(st.segY1, py+r)
			st.segCols = append(st.segCols, pointColor(i))
		}
		if len(st.segX0) > 0 {
			c.PaintRectsFilled(st.segX0, st.segY0, st.segX1, st.segY1, color.ColorsFromU32(st.segCols)).Send()
		}
		return
	}

	// Batched fast path for stroke-only markers (Cross, Plus, Asterisk).
	if opts.Marker == MarkerCross || opts.Marker == MarkerPlus || opts.Marker == MarkerAsterisk {
		st.segX0, st.segY0 = st.segX0[:0], st.segY0[:0]
		st.segX1, st.segY1 = st.segX1[:0], st.segY1[:0]
		st.segCols = st.segCols[:0]
		addSeg := func(x0, y0, x1, y1 float32, col uint32) {
			st.segX0 = append(st.segX0, x0)
			st.segY0 = append(st.segY0, y0)
			st.segX1 = append(st.segX1, x1)
			st.segY1 = append(st.segY1, y1)
			st.segCols = append(st.segCols, col)
		}
		for i := range n {
			if !tr.validPoint(s.xs[i], s.ys[i]) {
				continue
			}
			r, ok := pointRadius(i)
			if !ok {
				continue
			}
			px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
			col := pointColor(i)
			if opts.Marker == MarkerPlus || opts.Marker == MarkerAsterisk {
				addSeg(px-r, py, px+r, py, col)
				addSeg(px, py-r, px, py+r, col)
			}
			if opts.Marker == MarkerCross || opts.Marker == MarkerAsterisk {
				d := r * 0.70710678
				addSeg(px-d, py-d, px+d, py+d, col)
				addSeg(px-d, py+d, px+d, py-d, col)
			}
		}
		if len(st.segX0) > 0 {
			c.PaintSegments(st.segX0, st.segY0, st.segX1, st.segY1, color.ColorsFromU32(st.segCols), weight).Send()
		}
		return
	}

	var polyX [5]float32
	var polyY [5]float32
	for i := range n {
		if !tr.validPoint(s.xs[i], s.ys[i]) {
			continue
		}
		r, ok := pointRadius(i)
		if !ok {
			continue
		}
		px, py := tr.pxX(s.xs[i]), tr.pxY(s.ys[i])
		col := pointColor(i)
		switch opts.Marker {
		case MarkerSquare:
			c.PaintRectFilled(px-r, py-r, px+r, py+r, 0, color.Hex(col)).Send()
			if opts.OutlineColor != 0 {
				c.PaintRectStroke(px-r, py-r, px+r, py+r, 0, color.Hex(opts.OutlineColor), outW).Send()
			}
		case MarkerDiamond:
			polyX[0], polyY[0] = px, py-r
			polyX[1], polyY[1] = px+r, py
			polyX[2], polyY[2] = px, py+r
			polyX[3], polyY[3] = px-r, py
			polyX[4], polyY[4] = px, py-r
			c.PaintPolygonFilled(polyX[:4], polyY[:4], color.Hex(col)).Send()
			if opts.OutlineColor != 0 {
				c.PaintPolyline(polyX[:5], polyY[:5], color.Hex(opts.OutlineColor), outW).Send()
			}
		case MarkerUp, MarkerDown, MarkerLeft, MarkerRight:
			fillTriangleMarker(opts.Marker, px, py, r, &polyX, &polyY)
			c.PaintPolygonFilled(polyX[:3], polyY[:3], color.Hex(col)).Send()
			if opts.OutlineColor != 0 {
				c.PaintPolyline(polyX[:4], polyY[:4], color.Hex(opts.OutlineColor), outW).Send()
			}
		default: // MarkerCircle
			c.PaintCircleFilled(px, py, r, color.Hex(col)).Send()
			if opts.OutlineColor != 0 {
				c.PaintCircleStroke(px, py, r, color.Hex(opts.OutlineColor), outW).Send()
			}
		}
	}
}

func fillTriangleMarker(m MarkerE, px, py, r float32, xs, ys *[5]float32) {
	switch m {
	case MarkerUp:
		xs[0], ys[0] = px, py-r
		xs[1], ys[1] = px+r, py+r
		xs[2], ys[2] = px-r, py+r
	case MarkerDown:
		xs[0], ys[0] = px, py+r
		xs[1], ys[1] = px-r, py-r
		xs[2], ys[2] = px+r, py-r
	case MarkerLeft:
		xs[0], ys[0] = px-r, py
		xs[1], ys[1] = px+r, py-r
		xs[2], ys[2] = px+r, py+r
	default: // MarkerRight
		xs[0], ys[0] = px+r, py
		xs[1], ys[1] = px-r, py+r
		xs[2], ys[2] = px-r, py-r
	}
	xs[3], ys[3] = xs[0], ys[0]
}

type errXYFrame struct {
	xNeg []float64
	xPos []float64
	yNeg []float64
	yPos []float64
}

// ErrorBarsXY declares 2D asymmetric error crosses about (xs, ys): horizontal
// bar i spans xs[i]-xNeg[i] to xs[i]+xPos[i], and vertical bar i spans
// ys[i]-yNeg[i] to ys[i]+yPos[i]. Pass the same slice twice for symmetric
// errors, or nil for either direction to omit that axis's whiskers.
// Contributes all finite whisker endpoints to auto-fit on the active axes.
func (p *Plot) ErrorBarsXY(label string, xs, ys, xNeg, xPos, yNeg, yPos []float64) *Plot {
	if p.warnIfEmitting("ErrorBarsXY") {
		return p
	}
	n := min(len(xs), len(ys))
	p.addSeries(seriesFrame{
		kind:  seriesKindErrXY,
		label: label,
		xs:    xs[:n],
		ys:    ys[:n],
		errXY: &errXYFrame{xNeg: xNeg, xPos: xPos, yNeg: yNeg, yPos: yPos},
	}, false, false)
	if !p.st.hidden[label] {
		for i := range n {
			if isFinite(xs[i]) && isFinite(ys[i]) {
				p.fitX(xs[i])
				p.fitY(ys[i])
			}
		}
		nx := min(n, len(xNeg), len(xPos))
		for i := range nx {
			if !whiskerMissing(xs[i], ys[i], xNeg[i], xPos[i]) {
				p.fitX(xs[i] - xNeg[i])
				p.fitX(xs[i] + xPos[i])
			}
		}
		ny := min(n, len(yNeg), len(yPos))
		for i := range ny {
			if !whiskerMissing(xs[i], ys[i], yNeg[i], yPos[i]) {
				p.fitY(ys[i] - yNeg[i])
				p.fitY(ys[i] + yPos[i])
			}
		}
	}
	return p
}

func (p *Plot) emitErrorBarsXY(s *seriesFrame, tr transform, weight float32) {
	if s.errXY == nil {
		return
	}
	ec := uint32(colErrorBar)
	if s.colOk {
		ec = s.colHex
	}
	st := p.st
	st.segX0, st.segY0 = st.segX0[:0], st.segY0[:0]
	st.segX1, st.segY1 = st.segX1[:0], st.segY1[:0]
	st.segCols = st.segCols[:0]
	addSeg := func(x0, y0, x1, y1 float32) {
		st.segX0 = append(st.segX0, x0)
		st.segY0 = append(st.segY0, y0)
		st.segX1 = append(st.segX1, x1)
		st.segY1 = append(st.segY1, y1)
		st.segCols = append(st.segCols, ec)
	}

	e := s.errXY
	n := min(len(s.xs), len(s.ys))
	nx := min(n, len(e.xNeg), len(e.xPos))
	for i := range nx {
		if whiskerMissing(s.xs[i], s.ys[i], e.xNeg[i], e.xPos[i]) || !tr.validPoint(s.xs[i], s.ys[i]) {
			continue
		}
		if e.xNeg[i] == 0 && e.xPos[i] == 0 {
			continue
		}
		lo := s.xs[i] - e.xNeg[i]
		hi := s.xs[i] + e.xPos[i]
		if tr.logX && lo <= 0 {
			lo = tr.xMin
		}
		if !tr.validX(lo) || !tr.validX(hi) {
			continue
		}
		py := tr.pxY(s.ys[i])
		px0, px1 := tr.pxX(lo), tr.pxX(hi)
		addSeg(px0, py, px1, py)
		addSeg(px0, py-errCapPx, px0, py+errCapPx)
		addSeg(px1, py-errCapPx, px1, py+errCapPx)
	}
	ny := min(n, len(e.yNeg), len(e.yPos))
	for i := range ny {
		if whiskerMissing(s.xs[i], s.ys[i], e.yNeg[i], e.yPos[i]) || !tr.validPoint(s.xs[i], s.ys[i]) {
			continue
		}
		if e.yNeg[i] == 0 && e.yPos[i] == 0 {
			continue
		}
		lo := s.ys[i] - e.yNeg[i]
		hi := s.ys[i] + e.yPos[i]
		if tr.logY && lo <= 0 {
			lo = tr.yMin
		}
		if !tr.validY(lo) || !tr.validY(hi) {
			continue
		}
		px := tr.pxX(s.xs[i])
		py0, py1 := tr.pxY(lo), tr.pxY(hi)
		addSeg(px, py0, px, py1)
		addSeg(px-errCapPx, py0, px+errCapPx, py0)
		addSeg(px-errCapPx, py1, px+errCapPx, py1)
	}
	if len(st.segX0) > 0 {
		c.PaintSegments(st.segX0, st.segY0, st.segX1, st.segY1, color.ColorsFromU32(st.segCols), weight).Send()
	}
}

// EllipseSpec describes one 2D covariance or confidence ellipse in data space:
// the locus (p - mu)^T Sigma^{-1} (p - mu) = Scale^2 for symmetric positive
// semi-definite covariance [[VarX, CovXY], [CovXY, VarY]].
type EllipseSpec struct {
	MeanX     float64
	MeanY     float64
	VarX      float64
	VarY      float64
	CovXY     float64
	Scale     float64 // Mahalanobis radius (e.g. 1.0, or Chi2Radius2D(0.95))
	FillAlpha uint8   // optional interior fill alpha (0 = outline only)
}

// Chi2Radius2D returns the exact Mahalanobis radius sqrt(-2*ln(1-confidence))
// enclosing the given probability mass (0 < confidence < 1) of a 2D Gaussian
// distribution (chi-square with 2 degrees of freedom). Returns 0 for invalid
// confidence values outside (0, 1).
func Chi2Radius2D(confidence float64) float64 {
	if !(confidence > 0 && confidence < 1) {
		return 0
	}
	return math.Sqrt(-2.0 * math.Log1p(-confidence))
}

// SampleCovariance2D computes the unbiased (n-1 denominator) sample mean and
// 2x2 covariance matrix of all finite (xs[i], ys[i]) pairs using an
// overflow-safe incremental mean pass followed by a centered covariance pass.
// Returns count < 2 and zero variances when fewer than two finite pairs exist.
func SampleCovariance2D(xs, ys []float64) (meanX, meanY, varX, varY, covXY float64, count int) {
	n := min(len(xs), len(ys))
	for i := range n {
		if isFinite(xs[i]) && isFinite(ys[i]) {
			count++
			inv := 1.0 / float64(count)
			meanX += (xs[i] - meanX) * inv
			meanY += (ys[i] - meanY) * inv
		}
	}
	if count < 2 {
		return meanX, meanY, 0, 0, 0, count
	}
	var sxx, syy, sxy float64
	for i := range n {
		if isFinite(xs[i]) && isFinite(ys[i]) {
			dx := xs[i] - meanX
			dy := ys[i] - meanY
			sxx += dx * dx
			syy += dy * dy
			sxy += dx * dy
		}
	}
	denom := float64(count - 1)
	return meanX, meanY, sxx / denom, syy / denom, sxy / denom, count
}

func ellipseParams(spec EllipseSpec) (a, b, theta float64, ok bool) {
	if !isFinite(spec.MeanX) || !isFinite(spec.MeanY) ||
		!isFinite(spec.VarX) || !isFinite(spec.VarY) || !isFinite(spec.CovXY) ||
		!isFinite(spec.Scale) || !(spec.Scale > 0) || spec.VarX < 0 || spec.VarY < 0 {
		return 0, 0, 0, false
	}
	maxCov := math.Sqrt(spec.VarX) * math.Sqrt(spec.VarY)
	cov := min(max(spec.CovXY, -maxCov), maxCov)
	tr := 0.5*spec.VarX + 0.5*spec.VarY
	halfDiff := 0.5*spec.VarX - 0.5*spec.VarY
	disc := math.Hypot(halfDiff, cov)
	lam1 := tr + disc
	lam2 := 0.0
	if lam1 > 0 {
		// Use Vieta's identity lam1*lam2 = VarX*VarY - cov^2 = (maxCov+|cov|)*(maxCov-|cov|)
		// to avoid catastrophic cancellation when VarX >> VarY or |rho| -> 1.
		absCov := math.Abs(cov)
		lam2 = max(((maxCov+absCov)/lam1)*(maxCov-absCov), 0)
	}
	theta = 0.5 * math.Atan2(cov, halfDiff)
	return spec.Scale * math.Sqrt(lam1), spec.Scale * math.Sqrt(lam2), theta, true
}

// EllipsePoints evaluates steps+1 closed perimeter vertices (vertex steps equals
// vertex 0) of spec in data space and appends them to dstX, dstY. Returns the
// original slices unchanged if spec is invalid or steps < 3.
func EllipsePoints(spec EllipseSpec, steps int, dstX, dstY []float64) ([]float64, []float64) {
	if steps < 3 {
		return dstX, dstY
	}
	a, b, theta, ok := ellipseParams(spec)
	if !ok {
		return dstX, dstY
	}
	cosT, sinT := math.Cos(theta), math.Sin(theta)
	dPhi := 2.0 * math.Pi / float64(steps)
	for k := range steps + 1 {
		phi := float64(k) * dPhi
		if k == steps {
			phi = 0
		}
		cp, sp := math.Cos(phi), math.Sin(phi)
		x := spec.MeanX + a*cp*cosT - b*sp*sinT
		y := spec.MeanY + a*cp*sinT + b*sp*cosT
		dstX = append(dstX, x)
		dstY = append(dstY, y)
	}
	return dstX, dstY
}

// CovarianceEllipses declares one or more 2D covariance / confidence ellipses
// evaluated in data space and projected through the active axes' transform
// (supporting Linear, Inverted, Log10, and SymLog axes). Contributes each
// ellipse's center and analytical bounding box (mean ± Scale*sqrt(var)) to
// auto-fit and honours SetNextColor, SetNextWeight, and SetNextLineStyle.
func (p *Plot) CovarianceEllipses(label string, specs []EllipseSpec) *Plot {
	if p.warnIfEmitting("CovarianceEllipses") {
		return p
	}
	p.addSeries(seriesFrame{
		kind:     seriesKindEllipses,
		label:    label,
		ellipses: specs,
	}, false, false)
	if !p.st.hidden[label] {
		for _, sp := range specs {
			if _, _, _, ok := ellipseParams(sp); !ok {
				continue
			}
			halfX := sp.Scale * math.Sqrt(sp.VarX)
			halfY := sp.Scale * math.Sqrt(sp.VarY)
			p.fitX(sp.MeanX)
			p.fitX(sp.MeanX - halfX)
			p.fitX(sp.MeanX + halfX)
			p.fitY(sp.MeanY)
			p.fitY(sp.MeanY - halfY)
			p.fitY(sp.MeanY + halfY)
		}
	}
	return p
}

// ConfidenceEllipse computes the sample 2x2 covariance of (xs, ys) and
// declares the 2D Gaussian confidence ellipse enclosing probability mass
// confidence in (0, 1) (e.g. 0.68, 0.95). Consumes any pending SetNext* style
// overrides even when fewer than two finite samples exist or confidence is
// outside (0, 1).
func (p *Plot) ConfidenceEllipse(label string, xs, ys []float64, confidence float64, fillAlpha uint8) *Plot {
	if p.warnIfEmitting("ConfidenceEllipse") {
		return p
	}
	radius := Chi2Radius2D(confidence)
	if radius <= 0 {
		p.setupLocked = true
		p.takeNextStyle()
		return p
	}
	mx, my, vx, vy, cov, count := SampleCovariance2D(xs, ys)
	if count < 2 {
		p.setupLocked = true
		p.takeNextStyle()
		return p
	}
	return p.CovarianceEllipses(label, []EllipseSpec{{
		MeanX:     mx,
		MeanY:     my,
		VarX:      vx,
		VarY:      vy,
		CovXY:     cov,
		Scale:     radius,
		FillAlpha: fillAlpha,
	}})
}

const ellipseSteps = 64

// emitEllipseFillMonotone fills a non-degenerate ellipse under nonlinear
// monotone transforms (ScaleLog10 / ScaleSymLog) by slicing it along x into
// vertical convex trapezoids/triangles. Any coordinate-wise monotone transform
// preserves x-monotonicity and vertical ordering, so every strip stays convex
// even when the whole ellipse becomes kidney- or S-shaped.
func emitEllipseFillMonotone(spec EllipseSpec, tr transform, fillCol uint32) {
	sx := math.Sqrt(spec.VarX)
	sy := math.Sqrt(spec.VarY)
	maxCov := sx * sy
	if !(maxCov > 0) {
		return
	}
	cov := min(max(spec.CovXY, -maxCov), maxCov)
	rho := cov / maxCov
	perp := math.Sqrt(max((1.0+math.Abs(rho))*(1.0-math.Abs(rho)), 0))
	if !(perp > 0) {
		return
	}
	const slices = 32
	halfX := spec.Scale * sx
	scaleY := spec.Scale * sy
	fill := color.Hex(fillCol)

	sliceAt := func(k int) (x, yTop, yBot float64) {
		psi := math.Pi * float64(k) / float64(slices)
		cp, sp := math.Cos(psi), math.Sin(psi)
		x = spec.MeanX + halfX*cp
		yMid := spec.MeanY + scaleY*rho*cp
		yH := scaleY * perp * sp
		return x, yMid + yH, yMid - yH
	}

	x0, yt0, yb0 := sliceAt(0)
	for k := 1; k <= slices; k++ {
		x1, yt1, yb1 := sliceAt(k)
		switch {
		case k == 1:
			if tr.validPoint(x0, yt0) && tr.validPoint(x1, yt1) && tr.validPoint(x1, yb1) {
				tx := [3]float32{tr.pxX(x0), tr.pxX(x1), tr.pxX(x1)}
				ty := [3]float32{tr.pxY(yt0), tr.pxY(yt1), tr.pxY(yb1)}
				if tx[0] != tx[1] && ty[1] != ty[2] {
					c.PaintPolygonFilled(tx[:], ty[:], fill).Send()
				}
			}
		case k == slices:
			if tr.validPoint(x0, yt0) && tr.validPoint(x0, yb0) && tr.validPoint(x1, yt1) {
				tx := [3]float32{tr.pxX(x0), tr.pxX(x1), tr.pxX(x0)}
				ty := [3]float32{tr.pxY(yt0), tr.pxY(yt1), tr.pxY(yb0)}
				if tx[0] != tx[1] && ty[0] != ty[2] {
					c.PaintPolygonFilled(tx[:], ty[:], fill).Send()
				}
			}
		default:
			if tr.validPoint(x0, yt0) && tr.validPoint(x0, yb0) && tr.validPoint(x1, yt1) && tr.validPoint(x1, yb1) {
				qx := [4]float32{tr.pxX(x0), tr.pxX(x1), tr.pxX(x1), tr.pxX(x0)}
				qy := [4]float32{tr.pxY(yt0), tr.pxY(yt1), tr.pxY(yb1), tr.pxY(yb0)}
				if quadHasArea(qx[:], qy[:]) {
					c.PaintPolygonFilled(qx[:], qy[:], fill).Send()
				}
			}
		}
		x0, yt0, yb0 = x1, yt1, yb1
	}
}

func (p *Plot) emitEllipses(s *seriesFrame, tr transform, areaX, areaY, areaW, areaH float32, colHex uint32, weight float32) {
	st := p.st
	affine := !tr.logX && !tr.logY && tr.fwdX == nil && tr.fwdY == nil
	for _, spec := range s.ellipses {
		a, b, _, ok := ellipseParams(spec)
		if !ok {
			continue
		}
		st.ellX, st.ellY = st.ellX[:0], st.ellY[:0]
		st.ellX, st.ellY = EllipsePoints(spec, ellipseSteps, st.ellX, st.ellY)
		if len(st.ellX) < 4 {
			continue
		}
		badIdx := -1
		for i := range ellipseSteps {
			if !tr.validPoint(st.ellX[i], st.ellY[i]) {
				badIdx = i
				break
			}
		}
		if spec.FillAlpha > 0 && a > 0 && b > 0 {
			fillCol := (colHex &^ 0xff) | uint32(spec.FillAlpha)
			if affine && badIdx < 0 {
				st.scratchX, st.scratchY = st.scratchX[:0], st.scratchY[:0]
				for i := range ellipseSteps {
					st.scratchX = append(st.scratchX, tr.pxX(st.ellX[i]))
					st.scratchY = append(st.scratchY, tr.pxY(st.ellY[i]))
				}
				c.PaintPolygonFilled(st.scratchX, st.scratchY, color.Hex(fillCol)).Send()
				st.scratchX = append(st.scratchX, st.scratchX[0])
				st.scratchY = append(st.scratchY, st.scratchY[0])
				p.emitStyledPolyline(st.scratchX, st.scratchY, s.lineStyle, colHex, weight, areaX, areaY, areaW, areaH)
				continue
			}
			emitEllipseFillMonotone(spec, tr, fillCol)
		}
		if badIdx < 0 {
			st.scratchX, st.scratchY = st.scratchX[:0], st.scratchY[:0]
			for i := range len(st.ellX) {
				st.scratchX = append(st.scratchX, tr.pxX(st.ellX[i]))
				st.scratchY = append(st.scratchY, tr.pxY(st.ellY[i]))
			}
			p.emitStyledPolyline(st.scratchX, st.scratchY, s.lineStyle, colHex, weight, areaX, areaY, areaW, areaH)
			continue
		}
		// Start scanning at an invalid vertex so a contiguous visible arc
		// crossing phi = 0 is never split into two polylines.
		st.scratchX, st.scratchY = st.scratchX[:0], st.scratchY[:0]
		flush := func() {
			if len(st.scratchX) > 1 {
				p.emitStyledPolyline(st.scratchX, st.scratchY, s.lineStyle, colHex, weight, areaX, areaY, areaW, areaH)
			}
			st.scratchX, st.scratchY = st.scratchX[:0], st.scratchY[:0]
		}
		for step := 1; step <= ellipseSteps; step++ {
			idx := (badIdx + step) % ellipseSteps
			if !tr.validPoint(st.ellX[idx], st.ellY[idx]) {
				flush()
				continue
			}
			st.scratchX = append(st.scratchX, tr.pxX(st.ellX[idx]))
			st.scratchY = append(st.scratchY, tr.pxY(st.ellY[idx]))
		}
		flush()
	}
}
