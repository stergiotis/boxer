package implot

import (
	imgcolor "image/color"
	"math"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
)

// heatmapRectCells is the SD5 routing threshold: grids at or under it draw
// as one paintRectsFilled batch, larger grids go through the paintImage
// texture route. The value is a reasoned default; the SD5 measurement pass
// may move it.
const heatmapRectCells = 4096

// heatFrame carries one Heatmap declaration to End's render pass.
type heatFrame struct {
	values         []float64
	rows, cols     int
	cm             *colormap.Config
	x0, y0, x1, y1 float64
}

// heatTex is the retained per-label texture-route state: the colorized
// pixel buffer, the content signature it was built from, and the version
// counter of the mapRaster-style ship-once protocol.
type heatTex struct {
	pix         []uint32
	hash        uint64
	version     uint64
	sentVersion uint64
	// drawnAt is the plot's Begin count when the texture was last drawn.
	drawnAt uint64
}

// maxHeatTextures bounds a plot's heatmap texture cache, which is keyed by
// label: past it, a new label drops the textures this frame did not draw, so
// a heatmap whose label changes from frame to frame does not grow the cache
// without end. The textures of one frame are all kept.
const maxHeatTextures = 8

// heatTexFor is the cached texture for label, made when there is none.
func (st *plotState) heatTexFor(label string) (ht *heatTex) {
	if st.heatCache == nil {
		st.heatCache = make(map[string]*heatTex, 2)
	}
	ht = st.heatCache[label]
	if ht == nil {
		if len(st.heatCache) >= maxHeatTextures {
			for l, old := range st.heatCache {
				if old.drawnAt != st.begins {
					delete(st.heatCache, l)
				}
			}
		}
		ht = &heatTex{}
		st.heatCache[label] = ht
	}
	ht.drawnAt = st.begins
	return
}

// Heatmap declares a rows×cols grid of values, row-major with row 0 at the
// TOP edge (y1), colorized through the colormap config — the integration
// point with the house `colormap` widget (its palettes, range and log
// normalization apply as-is). Small grids draw as a rect batch; grids past
// heatmapRectCells route through a cached texture per SD5, re-shipping
// pixels only when the content signature changes or the host reports the
// texture starved.
func (p *Plot) Heatmap(label string, values []float64, rows int, cols int, cm *colormap.Config, x0 float64, y0 float64, x1 float64, y1 float64) *Plot {
	if p.warnIfEmitting("Heatmap") {
		return p
	}
	p.setupLocked = true
	p.takeNextStyle() // colormap-driven; a pending override must not leak
	if !p.st.hidden[label] {
		p.fitX(x0)
		p.fitX(x1)
		p.fitY(y0)
		p.fitY(y1)
	}
	p.series = append(p.series, seriesFrame{kind: seriesKindHeatmap, label: label,
		xAxis: p.activeXAxis(), yAxis: p.activeYAxis(), slot: p.assignSlot(label),
		heat: &heatFrame{values: values, rows: rows, cols: cols, cm: cm, x0: x0, y0: y0, x1: x1, y1: y1}})
	return p
}

// Histogram bins the samples (Sturges' rule when bins <= 0) and declares
// the result as a bar series over the sample range. With density the bar
// heights integrate to one.
func (p *Plot) Histogram(label string, samples []float64, bins int, density bool) *Plot {
	counts, lo, width, n := binSamples(samples, bins, density)
	if n == 0 {
		return p
	}
	centers := make([]float64, len(counts))
	for i := range counts {
		centers[i] = lo + (float64(i)+0.5)*width
	}
	return p.Bars(label, centers, counts, width)
}

// Histogram2D bins (xs, ys) pairs into an xBins×yBins grid and declares it
// as a heatmap over the data extent, colorized by count.
func (p *Plot) Histogram2D(label string, xs []float64, ys []float64, xBins int, yBins int, cm *colormap.Config) *Plot {
	values, x0, x1, y0, y1, ok := bin2D(xs, ys, xBins, yBins)
	if !ok {
		return p
	}
	if cm.DataMax <= cm.DataMin {
		// Auto-range on a copy: writing the range into the caller's Config
		// would make it non-degenerate, freezing every later frame at this
		// frame's maximum count and leaking into plots sharing the Config.
		vmax := 0.0
		for _, v := range values {
			vmax = math.Max(vmax, v)
		}
		local := *cm
		local.DataMin, local.DataMax = 0, math.Max(vmax, 1)
		cm = &local
	}
	return p.Heatmap(label, values, yBins, xBins, cm, x0, y0, x1, y1)
}

// binSamples is the shared 1D binning core: non-finite samples dropped,
// Sturges default, clamp-to-edge on the max sample. Returns per-bin heights (already
// density-normalized when asked), the low edge, the bin width and the
// retained sample count.
func binSamples(samples []float64, bins int, density bool) (counts []float64, lo float64, width float64, n int) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range samples {
		if !isFinite(v) {
			continue
		}
		lo = math.Min(lo, v)
		hi = math.Max(hi, v)
		n++
	}
	if n == 0 || hi <= lo {
		return nil, 0, 0, 0
	}
	if bins <= 0 {
		bins = int(math.Ceil(math.Log2(float64(n)))) + 1
	}
	// A finite range can still overflow its span (-1e308..1e308), which
	// would make every index NaN.
	width = (hi - lo) / float64(bins)
	if !isFinite(width) || width <= 0 {
		return nil, 0, 0, 0
	}
	counts = make([]float64, bins)
	for _, v := range samples {
		if !isFinite(v) {
			continue
		}
		idx := min(max(int((v-lo)/width), 0), bins-1)
		counts[idx]++
	}
	if density {
		norm := 1.0 / (float64(n) * width)
		for i := range counts {
			counts[i] *= norm
		}
	}
	return counts, lo, width, n
}

// bin2D is the 2D binning core behind Histogram2D. The returned grid is
// row-major with row 0 at the TOP (the max-y bin), matching Heatmap's
// orientation contract.
func bin2D(xs []float64, ys []float64, xBins int, yBins int) (values []float64, x0, x1, y0, y1 float64, ok bool) {
	n := min(len(xs), len(ys))
	x0, x1 = math.Inf(1), math.Inf(-1)
	y0, y1 = math.Inf(1), math.Inf(-1)
	kept := 0
	for i := range n {
		if !isFinite(xs[i]) || !isFinite(ys[i]) {
			continue
		}
		x0 = math.Min(x0, xs[i])
		x1 = math.Max(x1, xs[i])
		y0 = math.Min(y0, ys[i])
		y1 = math.Max(y1, ys[i])
		kept++
	}
	if kept == 0 || x1 <= x0 || y1 <= y0 || xBins < 1 || yBins < 1 {
		return nil, 0, 0, 0, 0, false
	}
	xw := (x1 - x0) / float64(xBins)
	yw := (y1 - y0) / float64(yBins)
	if !isFinite(xw) || !isFinite(yw) || xw <= 0 || yw <= 0 {
		return nil, 0, 0, 0, 0, false
	}
	values = make([]float64, xBins*yBins)
	for i := range n {
		if !isFinite(xs[i]) || !isFinite(ys[i]) {
			continue
		}
		xi := min(max(int((xs[i]-x0)/xw), 0), xBins-1)
		yi := min(max(int((ys[i]-y0)/yw), 0), yBins-1)
		row := yBins - 1 - yi // row 0 = top = max-y bin
		values[row*xBins+xi]++
	}
	return values, x0, x1, y0, y1, true
}

const hashSeed = uint64(1469598103934665603)

// hashMix adds one 64-bit word to a content signature: a step of FNV-1a on
// words, then a shift. Without the shift the high bits of a word never reach
// the low ones, and two changed signs cancel each other.
func hashMix(h uint64, word uint64) uint64 {
	h ^= word
	h *= 1099511628211
	return h ^ h>>32
}

func hashF64s(vs []float64) (h uint64) {
	h = hashSeed
	for _, v := range vs {
		h = hashMix(h, math.Float64bits(v))
	}
	return
}

// cells is the number of cells the declaration draws; ok is false when the
// shape is empty or asks for more values than there are.
func (h *heatFrame) cells() (n int, ok bool) {
	// Divided, not multiplied: the product of two large counts overflows.
	if h.rows <= 0 || h.cols <= 0 || h.rows > len(h.values)/h.cols {
		return 0, false
	}
	return h.rows * h.cols, true
}

// signature covers what the texture's pixels depend on: the first n values,
// the grid's shape, every setting of the colormap, and axis inversion flags.
func (h *heatFrame) signature(n int, invertX, invertY bool) (sig uint64) {
	sig = hashF64s(h.values[:n])
	sig = hashMix(sig, uint64(h.rows))
	sig = hashMix(sig, uint64(h.cols))
	var inv uint64
	if invertX {
		inv |= 1
	}
	if invertY {
		inv |= 2
	}
	sig = hashMix(sig, inv)
	cm := h.cm
	sig = hashMix(sig, uint64(cm.Scale))
	sig = hashMix(sig, math.Float64bits(cm.DataMin))
	sig = hashMix(sig, math.Float64bits(cm.DataMax))
	if cm.Scale == colormap.ScaleSymLogE {
		sig = hashMix(sig, math.Float64bits(cm.EffectiveLinThresh()))
	}
	for _, col := range []imgcolor.NRGBA{cm.BadColor, cm.UnderflowColor, cm.OverflowColor} {
		sig = hashMix(sig, uint64(col.R)<<24|uint64(col.G)<<16|uint64(col.B)<<8|uint64(col.A))
	}
	sig = hashMix(sig, uint64(len(cm.Palette)))
	for _, stop := range cm.Palette {
		sig = hashMix(sig, uint64(stop))
	}
	sig = hashMix(sig, uint64(cm.Bins))
	sig = hashMix(sig, uint64(len(cm.Boundaries)))
	for _, b := range cm.Boundaries {
		sig = hashMix(sig, math.Float64bits(b))
	}
	return
}

// emitHeatmap renders one heatmap declaration through the SD5 routing.
func (p *Plot) emitHeatmap(s *seriesFrame, tr transform) {
	h := s.heat
	n, ok := h.cells()
	if !ok {
		return
	}
	pxL, pxR := tr.pxX(h.x0), tr.pxX(h.x1)
	pyT, pyB := tr.pxY(h.y1), tr.pxY(h.y0)
	if n <= heatmapRectCells {
		minXs := make([]float32, 0, n)
		minYs := make([]float32, 0, n)
		maxXs := make([]float32, 0, n)
		maxYs := make([]float32, 0, n)
		cols := make([]uint32, 0, n)
		cw := (h.x1 - h.x0) / float64(h.cols)
		rh := (h.y1 - h.y0) / float64(h.rows)
		for r := range h.rows {
			cellTop := h.y1 - float64(r)*rh
			cellBot := cellTop - rh
			if !tr.validY(cellTop) || !tr.validY(cellBot) {
				continue
			}
			for cix := range h.cols {
				cellL := h.x0 + float64(cix)*cw
				cellR := cellL + cw
				if !tr.validX(cellL) || !tr.validX(cellR) {
					continue
				}
				x0, x1 := tr.pxX(cellL), tr.pxX(cellR)
				if x1 < x0 {
					x0, x1 = x1, x0
				}
				y0, y1 := tr.pxY(cellTop), tr.pxY(cellBot)
				if y1 < y0 {
					y0, y1 = y1, y0
				}
				minXs = append(minXs, x0)
				minYs = append(minYs, y0)
				maxXs = append(maxXs, x1)
				maxYs = append(maxYs, y1)
				cols = append(cols, h.cm.At(h.values[r*h.cols+cix]))
			}
		}
		if len(minXs) > 0 {
			c.PaintRectsFilled(minXs, minYs, maxXs, maxYs, color.ColorsFromU32(cols)).Send()
		}
		return
	}
	if !tr.validPoint(h.x0, h.y0) || !tr.validPoint(h.x1, h.y1) {
		return
	}

	// Texture route: colorize into the retained per-label buffer only when
	// the content signature moves; ship pixels only on a version change or
	// when the host reports the texture starved (hidden-tab discard, LRU).
	// PaintImage requires min <= max rect coordinates, so inverted axes flip
	// the cached texture rows/columns and pass sorted rect bounds.
	ht := p.st.heatTexFor(s.label)
	hash := h.signature(n, tr.invertX, tr.invertY)
	if hash != ht.hash || len(ht.pix) != n {
		if cap(ht.pix) < n {
			ht.pix = make([]uint32, n)
		}
		ht.pix = ht.pix[:n]
		if !tr.invertX && !tr.invertY {
			for i := range n {
				ht.pix[i] = h.cm.At(h.values[i])
			}
		} else {
			for r := range h.rows {
				dstR := r
				if tr.invertY {
					dstR = h.rows - 1 - r
				}
				for cix := range h.cols {
					dstC := cix
					if tr.invertX {
						dstC = h.cols - 1 - cix
					}
					ht.pix[dstR*h.cols+dstC] = h.cm.At(h.values[r*h.cols+cix])
				}
			}
		}
		ht.hash = hash
		ht.version++
	}
	texId := p.ids.PrepareStr("heat-" + s.label).Derive()
	sm := c.CurrentApplicationState.StateManager
	send := ht.pix
	if ht.version == ht.sentVersion && !sm.TextureStarved(texId) {
		send = emptyPixels // unchanged → reuse the cached texture
	}
	if pxR < pxL {
		pxL, pxR = pxR, pxL
	}
	if pyB < pyT {
		pyT, pyB = pyB, pyT
	}
	c.PaintImage(texId, pxL, pyT, pxR, pyB, uint32(h.cols), uint32(h.rows), ht.version, send).
		Nearest(true).
		Send()
	ht.sentVersion = ht.version
}

// emptyPixels is the non-nil empty slice the ship-once protocol sends for
// an unchanged texture (nil would read as a different wire shape).
var emptyPixels = []uint32{}

// isFinite reports whether v is neither NaN nor ±Inf.
func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
