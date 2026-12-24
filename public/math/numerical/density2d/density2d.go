// Package density2d implements viewport-adaptive 2D spatial aggregation and
// perceptually equalized rasterization to eliminate overplotting on large
// scatter datasets.
//
// Empty pixels are kept strictly distinct from occupied pixels (NaN in the
// scalar grid, fully transparent 0x00000000 in RGBA output) so missing data
// is never conflated with the minimum occupied value.
package density2d

import (
	"math"
	"slices"
)

// ReduceE selects how samples falling into the same pixel are aggregated.
type ReduceE uint8

const (
	// ReduceCount counts points per pixel (default; ignores Values).
	ReduceCount ReduceE = iota
	// ReduceSum sums Values per pixel.
	ReduceSum
	// ReduceMean averages Values per pixel.
	ReduceMean
	// ReduceMin takes the minimum Value per pixel.
	ReduceMin
	// ReduceMax takes the maximum Value per pixel.
	ReduceMax
)

// TransferE selects how occupied pixel aggregates map into [0, 1] for
// colormap lookup.
type TransferE uint8

const (
	// TransferEqHist applies exact shifted empirical-CDF histogram equalization
	// over occupied pixels so both dense cores and faint sparse filaments
	// remain distinguishable even under extreme power-law outliers.
	TransferEqHist TransferE = iota
	// TransferLog applies log1p compression (for non-negative aggregates;
	// falls back to signed log1p when negative values are present).
	TransferLog
	// TransferCbrt applies signed cube-root compression.
	TransferCbrt
	// TransferLinear maps [MinValue, MaxValue] linearly into [0, 1].
	TransferLinear
)

// Options configures 2D pixel aggregation and rasterization.
type Options struct {
	// FwdX and FwdY optionally map data coordinates into transformed axis
	// space (e.g. log10 or symlog). Non-finite results count as InvalidPoints.
	FwdX func(float64) float64
	FwdY func(float64) float64
	// Width and Height are the output raster dimensions in pixels.
	Width  int
	Height int
	// XMin, XMax, YMin, YMax delimit the visible viewport in data space.
	XMin, XMax float64
	YMin, YMax float64
	// SpreadRadius dilates occupied pixels by a circular disk of this radius:
	//   < 0 : automatic dynamic spreading based on isolated-pixel fraction
	//     0 : no spreading (exact 1x1 pixels)
	//   > 0 : fixed disk radius in pixels (clamped to [1, 4])
	SpreadRadius int
	// DynamicSpreadThreshold is the fraction of occupied pixels with an
	// 8-neighbor below which automatic dynamic spreading activates. <= 0
	// defaults to 0.5.
	DynamicSpreadThreshold float64
	// MinPaletteT lifts the lowest occupied pixel's palette position into
	// [MinPaletteT, 1] (default 0). Setting a small floor (e.g. 0.12) keeps
	// single-point counts visibly distinct from a dark plot background on
	// dark-origin ramps such as Inferno or Batlow.
	MinPaletteT float64
	// InvertX reverses horizontal pixel mapping (XMin on the right).
	InvertX bool
	// InvertY reverses vertical pixel mapping (YMin at the top).
	InvertY bool
	// Reduce selects the per-pixel aggregation operator (default ReduceCount).
	Reduce ReduceE
	// Transfer selects the occupied-value normalization (default TransferEqHist).
	Transfer TransferE
}

// Stats reports exact accounting for one aggregation / rasterization pass.
type Stats struct {
	TotalPoints     int
	VisiblePoints   int
	InvalidPoints   int
	OutOfViewPoints int
	OccupiedPixels  int
	MinValue        float64
	MaxValue        float64
	EffectiveSpread int
}

// Grid holds the aggregated 2D pixel grid (row-major, row 0 = screen top).
// Empty pixels have Counts[i] == 0 and math.IsNaN(Values[i]).
type Grid struct {
	Counts []uint32
	Values []float64

	// Reusable scratch buffers for zero-steady-state-alloc scalar and
	// categorical rasterization.
	normScratch   []float64
	spreadScratch []float64
	occScratch    []float64
	catR          []float64
	catG          []float64
	catB          []float64
	catSR         []float64
	catSG         []float64
	catSB         []float64
	catSN         []float64

	Stats  Stats
	Width  int
	Height int
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func applyFwd(fwd func(float64) float64, v float64) float64 {
	if fwd == nil {
		return v
	}
	return fwd(v)
}

func resolveTransformBounds(opts Options) (tx0, tx1, ty0, ty1 float64, ok bool) {
	if opts.Width < 1 || opts.Height < 1 {
		return 0, 0, 0, 0, false
	}
	x0, x1 := opts.XMin, opts.XMax
	y0, y1 := opts.YMin, opts.YMax
	if !isFinite(x0) || !isFinite(x1) || !isFinite(y0) || !isFinite(y1) {
		return 0, 0, 0, 0, false
	}
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	tx0, tx1 = applyFwd(opts.FwdX, x0), applyFwd(opts.FwdX, x1)
	ty0, ty1 = applyFwd(opts.FwdY, y0), applyFwd(opts.FwdY, y1)
	if !isFinite(tx0) || !isFinite(tx1) || !isFinite(ty0) || !isFinite(ty1) {
		return 0, 0, 0, 0, false
	}
	if !(tx1 > tx0) || !(ty1 > ty0) || !isFinite(tx1-tx0) || !isFinite(ty1-ty0) {
		return 0, 0, 0, 0, false
	}
	return tx0, tx1, ty0, ty1, true
}

func projectPixel(tx, ty, tx0, invTx, ty0, invTy float64, w, h int, invertX, invertY bool) (col, row int) {
	nx := (tx - tx0) * invTx
	if invertX {
		nx = 1.0 - nx
	}
	col = int(nx * float64(w))
	if col < 0 {
		col = 0
	} else if col >= w {
		col = w - 1
	}

	ny := (ty - ty0) * invTy
	if !invertY {
		ny = 1.0 - ny
	}
	row = int(ny * float64(h))
	if row < 0 {
		row = 0
	} else if row >= h {
		row = h - 1
	}
	return col, row
}

// Aggregate bins (xs, ys) — and optional zs for non-count reductions — into
// a Width×Height pixel grid over the viewport specified by opts. Passing a
// previous Grid in dst reuses its backing slices.
func Aggregate(xs []float64, ys []float64, zs []float64, opts Options, dst *Grid) (g *Grid) {
	if dst == nil {
		dst = &Grid{}
	}
	g = dst
	n := min(len(xs), len(ys))
	if opts.Reduce != ReduceCount {
		n = min(n, len(zs))
	}

	tx0, tx1, ty0, ty1, ok := resolveTransformBounds(opts)
	if !ok {
		g.Width, g.Height = 0, 0
		g.Counts = g.Counts[:0]
		g.Values = g.Values[:0]
		g.Stats = Stats{TotalPoints: n}
		return g
	}

	cells := opts.Width * opts.Height
	if cap(g.Counts) < cells {
		g.Counts = make([]uint32, cells)
	} else {
		g.Counts = g.Counts[:cells]
		clear(g.Counts)
	}
	if cap(g.Values) < cells {
		g.Values = make([]float64, cells)
	} else {
		g.Values = g.Values[:cells]
	}
	nan := math.NaN()
	for i := range cells {
		g.Values[i] = nan
	}
	g.Width, g.Height = opts.Width, opts.Height

	invTx := 1.0 / (tx1 - tx0)
	invTy := 1.0 / (ty1 - ty0)
	w, h := opts.Width, opts.Height
	stats := Stats{TotalPoints: n}

	for i := range n {
		x, y := xs[i], ys[i]
		if !isFinite(x) || !isFinite(y) {
			stats.InvalidPoints++
			continue
		}
		var z float64
		if opts.Reduce != ReduceCount {
			z = zs[i]
			if !isFinite(z) {
				stats.InvalidPoints++
				continue
			}
		}
		tx := applyFwd(opts.FwdX, x)
		ty := applyFwd(opts.FwdY, y)
		if !isFinite(tx) || !isFinite(ty) {
			stats.InvalidPoints++
			continue
		}
		if tx < tx0 || tx > tx1 || ty < ty0 || ty > ty1 {
			stats.OutOfViewPoints++
			continue
		}
		col, row := projectPixel(tx, ty, tx0, invTx, ty0, invTy, w, h, opts.InvertX, opts.InvertY)
		idx := row*w + col
		prev := g.Counts[idx]
		g.Counts[idx] = prev + 1
		stats.VisiblePoints++

		switch opts.Reduce {
		case ReduceCount:
			g.Values[idx] = float64(prev + 1)
		case ReduceSum, ReduceMean:
			if prev == 0 {
				g.Values[idx] = z
			} else {
				g.Values[idx] += z
			}
		case ReduceMin:
			if prev == 0 || z < g.Values[idx] {
				g.Values[idx] = z
			}
		case ReduceMax:
			if prev == 0 || z > g.Values[idx] {
				g.Values[idx] = z
			}
		}
	}

	minV, maxV := math.Inf(1), math.Inf(-1)
	occupied := 0
	for i := range cells {
		cn := g.Counts[i]
		if cn == 0 {
			continue
		}
		if opts.Reduce == ReduceMean {
			g.Values[i] /= float64(cn)
		}
		v := g.Values[i]
		if !isFinite(v) {
			continue
		}
		occupied++
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	stats.OccupiedPixels = occupied
	if occupied > 0 {
		stats.MinValue = minV
		stats.MaxValue = maxV
	}
	g.Stats = stats
	return g
}

// Rasterize maps an aggregated [Grid] to packed 0xRRGGBBAA pixels using
// palette (length >= 2) and opts.Transfer. Empty pixels become 0x00000000.
// When opts.SpreadRadius < 0, dynamic spreading dilates sparse isolated pixels
// so zoomed-in clouds stay legible while dense clusters stay crisp at 1 px.
func Rasterize(g *Grid, palette []uint32, opts Options, dst []uint32) (pix []uint32, effectiveSpread int) {
	if g == nil || g.Width < 1 || g.Height < 1 || len(palette) < 2 {
		return dst[:0], 0
	}
	cells := g.Width * g.Height
	if cap(dst) < cells {
		pix = make([]uint32, cells)
	} else {
		pix = dst[:cells]
		clear(pix)
	}
	if g.Stats.OccupiedPixels == 0 {
		g.Stats.EffectiveSpread = 0
		return pix, 0
	}

	// Step 1: normalize every occupied pixel value into [0, 1] (NaN for empty).
	norm := normalizeGrid(g, opts.Transfer)

	// Step 2: resolve effective spread radius (fixed or dynamic).
	effectiveSpread = resolveSpreadRadius(g, opts.SpreadRadius, opts.DynamicSpreadThreshold)
	g.Stats.EffectiveSpread = effectiveSpread

	src := norm
	if effectiveSpread > 0 {
		src = spreadMaxDisk(norm, g.Width, g.Height, effectiveSpread, g)
	}

	minT := opts.MinPaletteT
	if !(minT >= 0 && minT < 1) {
		minT = 0
	}
	spanT := 1.0 - minT

	for i := range cells {
		t := src[i]
		if !isFinite(t) {
			continue // stays 0x00000000 transparent
		}
		pix[i] = samplePalette(palette, minT+t*spanT)
	}
	return pix, effectiveSpread
}

// normalizeGrid maps each occupied pixel in g.Values to [0, 1] and leaves
// empty pixels as NaN.
func normalizeGrid(g *Grid, transfer TransferE) []float64 {
	cells := g.Width * g.Height
	if cap(g.normScratch) < cells {
		g.normScratch = make([]float64, cells)
	} else {
		g.normScratch = g.normScratch[:cells]
	}
	norm := g.normScratch
	nan := math.NaN()

	minV, maxV := g.Stats.MinValue, g.Stats.MaxValue
	if minV == maxV {
		fillConstantNorm(g, norm, 0.5)
		return norm
	}

	switch transfer {
	case TransferEqHist:
		// Exact shifted empirical CDF:
		//   t(v) = (hi(v) - hi(minV)) / (N - hi(minV))
		// Maps minV -> 0.0, maxV -> 1.0, and spreads all values strictly above
		// minV evenly across (0, 1] even when 90%+ of occupied pixels share
		// count == 1.
		occ := g.occScratch[:0]
		for i := range cells {
			if g.Counts[i] > 0 && isFinite(g.Values[i]) {
				occ = append(occ, g.Values[i])
			}
		}
		slices.Sort(occ)
		g.occScratch = occ
		nOcc := len(occ)
		hiMin := upperBoundFloat64(occ, minV)
		denom := float64(nOcc - hiMin)
		if !(denom > 0) {
			fillConstantNorm(g, norm, 0.5)
			return norm
		}
		invDenom := 1.0 / denom
		for i := range cells {
			if g.Counts[i] == 0 || !isFinite(g.Values[i]) {
				norm[i] = nan
				continue
			}
			v := g.Values[i]
			if v <= minV {
				norm[i] = 0
				continue
			}
			hi := upperBoundFloat64(occ, v)
			t := float64(hi-hiMin) * invDenom
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			norm[i] = t
		}

	case TransferLog:
		lo := signedLog1p(minV)
		hi := signedLog1p(maxV)
		span := hi - lo
		if !(span > 0) || !isFinite(span) {
			fillConstantNorm(g, norm, 0.5)
			return norm
		}
		invSpan := 1.0 / span
		for i := range cells {
			if g.Counts[i] == 0 || !isFinite(g.Values[i]) {
				norm[i] = nan
				continue
			}
			norm[i] = clamp01((signedLog1p(g.Values[i]) - lo) * invSpan)
		}

	case TransferCbrt:
		lo := math.Cbrt(minV)
		hi := math.Cbrt(maxV)
		span := hi - lo
		if !(span > 0) || !isFinite(span) {
			fillConstantNorm(g, norm, 0.5)
			return norm
		}
		invSpan := 1.0 / span
		for i := range cells {
			if g.Counts[i] == 0 || !isFinite(g.Values[i]) {
				norm[i] = nan
				continue
			}
			norm[i] = clamp01((math.Cbrt(g.Values[i]) - lo) * invSpan)
		}

	default: // TransferLinear
		span := maxV - minV
		if !(span > 0) {
			fillConstantNorm(g, norm, 0.5)
			return norm
		}
		if !isFinite(span) {
			// Overflow-safe half-scaling when minV/maxV span > MaxFloat64.
			loH := minV * 0.5
			invHalf := 1.0 / (maxV*0.5 - loH)
			for i := range cells {
				if g.Counts[i] == 0 || !isFinite(g.Values[i]) {
					norm[i] = nan
					continue
				}
				norm[i] = clamp01((g.Values[i]*0.5 - loH) * invHalf)
			}
			return norm
		}
		invSpan := 1.0 / span
		for i := range cells {
			if g.Counts[i] == 0 || !isFinite(g.Values[i]) {
				norm[i] = nan
				continue
			}
			norm[i] = clamp01((g.Values[i] - minV) * invSpan)
		}
	}
	return norm
}

func fillConstantNorm(g *Grid, norm []float64, val float64) {
	nan := math.NaN()
	for i := range g.Width * g.Height {
		if g.Counts[i] > 0 && isFinite(g.Values[i]) {
			norm[i] = val
		} else {
			norm[i] = nan
		}
	}
}

func signedLog1p(v float64) float64 {
	if v >= 0 {
		return math.Log1p(v)
	}
	return -math.Log1p(-v)
}

func clamp01(t float64) float64 {
	if !(t > 0) {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t
}

// resolveSpreadRadius determines the effective circular dilation radius.
func resolveSpreadRadius(g *Grid, requested int, threshold float64) int {
	if requested == 0 {
		return 0
	}
	if requested > 0 {
		return min(requested, 4)
	}
	if threshold <= 0 || threshold > 1 {
		threshold = 0.5
	}
	occ := g.Stats.OccupiedPixels
	if occ == 0 {
		return 0
	}
	w, h := g.Width, g.Height
	clustered := 0
	for y := range h {
		rowOff := y * w
		for x := range w {
			if g.Counts[rowOff+x] == 0 {
				continue
			}
			if hasOccupiedNeighbor8(g.Counts, w, h, x, y) {
				clustered++
			}
		}
	}
	frac := float64(clustered) / float64(occ)
	switch {
	case frac >= threshold:
		return 0
	case frac >= threshold*0.5:
		return 1
	case frac >= threshold*0.16:
		return 2
	default:
		return 3
	}
}

func hasOccupiedNeighbor8(counts []uint32, w, h, x, y int) bool {
	y0, y1 := max(y-1, 0), min(y+1, h-1)
	x0, x1 := max(x-1, 0), min(x+1, w-1)
	for ny := y0; ny <= y1; ny++ {
		off := ny * w
		for nx := x0; nx <= x1; nx++ {
			if nx == x && ny == y {
				continue
			}
			if counts[off+nx] > 0 {
				return true
			}
		}
	}
	return false
}

// spreadMaxDisk dilates occupied normalized values by a circular disk of radius
// r using a max-composite so high-density peaks stay dominant over sparse halos.
func spreadMaxDisk(norm []float64, w, h, r int, g *Grid) []float64 {
	cells := w * h
	if cap(g.spreadScratch) < cells {
		g.spreadScratch = make([]float64, cells)
	} else {
		g.spreadScratch = g.spreadScratch[:cells]
	}
	out := g.spreadScratch
	nan := math.NaN()
	for i := range cells {
		out[i] = nan
	}
	// Precompute circular disk offsets (dx^2 + dy^2 <= r^2 + r/2 for clean small circles).
	r2 := r*r + r/2
	type off2 struct{ dx, dy int }
	var offs [81]off2
	nOff := 0
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			if dx*dx+dy*dy <= r2 {
				offs[nOff] = off2{dx, dy}
				nOff++
			}
		}
	}
	for y := range h {
		rowOff := y * w
		for x := range w {
			v := norm[rowOff+x]
			if !isFinite(v) {
				continue
			}
			for k := range nOff {
				nx, ny := x+offs[k].dx, y+offs[k].dy
				if nx < 0 || nx >= w || ny < 0 || ny >= h {
					continue
				}
				idx := ny*w + nx
				if cur := out[idx]; !isFinite(cur) || v > cur {
					out[idx] = v
				}
			}
		}
	}
	return out
}

// upperBoundFloat64 returns the smallest index k in [0, len(sorted)] such that
// sorted[k] > v (inline replacement for sort.Search without closure overhead).
func upperBoundFloat64(sorted []float64, v float64) int {
	lo, hi := 0, len(sorted)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if sorted[mid] <= v {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func ensureFloat64(buf []float64, n int) []float64 {
	if cap(buf) < n {
		return make([]float64, n)
	}
	return buf[:n]
}

func ensureFloat64Zero(buf []float64, n int) []float64 {
	if cap(buf) < n {
		return make([]float64, n)
	}
	buf = buf[:n]
	clear(buf)
	return buf
}

// AggregateCategorical bins (xs, ys) with per-point category IDs cats into a
// pixel grid, blending category colors proportionally to each pixel's category
// counts in linear-RGB space and modulating alpha by the pixel's total density
// under opts.Transfer (preventing plotting-order bias where the last category
// drawn hides all earlier categories underneath).
//
// palette holds 0xRRGGBBAA colors indexed by cats[i] % len(palette).
// To avoid per-frame scratch allocations across interactive pan/zoom, retain a
// [Grid] and call [Grid.AggregateCategorical] instead.
func AggregateCategorical(xs []float64, ys []float64, cats []uint8, palette []uint32, opts Options, dst []uint32) (pix []uint32, stats Stats) {
	var g Grid
	return g.AggregateCategorical(xs, ys, cats, palette, opts, dst)
}

// AggregateCategorical performs [AggregateCategorical] reusing g's internal
// scratch buffers (zero heap allocations in steady state once buffers are warm).
func (g *Grid) AggregateCategorical(xs []float64, ys []float64, cats []uint8, palette []uint32, opts Options, dst []uint32) (pix []uint32, stats Stats) {
	if g == nil {
		g = &Grid{}
	}
	n := min(len(xs), len(ys), len(cats))
	stats.TotalPoints = n
	tx0, tx1, ty0, ty1, ok := resolveTransformBounds(opts)
	if !ok {
		g.Width, g.Height = 0, 0
		g.Counts = g.Counts[:0]
		g.Values = g.Values[:0]
		g.Stats = stats
		return dst[:0], stats
	}

	w, h := opts.Width, opts.Height
	cells := w * h
	if cap(dst) < cells {
		pix = make([]uint32, cells)
	} else {
		pix = dst[:cells]
		clear(pix)
	}
	if n == 0 || len(palette) == 0 {
		g.Width, g.Height = w, h
		g.Stats = stats
		return pix, stats
	}

	// Precompute linear-RGB per category on the stack (up to 256 categories)
	// for physically unbiased additive color mixing (blending in gamma-encoded
	// sRGB darkens midtones).
	nPal := len(palette)
	var linRBuf, linGBuf, linBBuf [256]float64
	var linR, linG, linB []float64
	if nPal <= len(linRBuf) {
		linR, linG, linB = linRBuf[:nPal], linGBuf[:nPal], linBBuf[:nPal]
	} else {
		linR = make([]float64, nPal)
		linG = make([]float64, nPal)
		linB = make([]float64, nPal)
	}
	for i, c := range palette {
		linR[i] = srgbToLinear(float64((c>>24)&0xff) / 255.0)
		linG[i] = srgbToLinear(float64((c>>16)&0xff) / 255.0)
		linB[i] = srgbToLinear(float64((c>>8)&0xff) / 255.0)
	}

	g.catR = ensureFloat64Zero(g.catR, cells)
	g.catG = ensureFloat64Zero(g.catG, cells)
	g.catB = ensureFloat64Zero(g.catB, cells)
	if cap(g.Counts) < cells {
		g.Counts = make([]uint32, cells)
	} else {
		g.Counts = g.Counts[:cells]
		clear(g.Counts)
	}
	g.Values = ensureFloat64(g.Values, cells)
	sumR, sumG, sumB := g.catR, g.catG, g.catB
	counts, vals := g.Counts, g.Values
	nan := math.NaN()
	for i := range cells {
		vals[i] = nan
	}

	invTx := 1.0 / (tx1 - tx0)
	invTy := 1.0 / (ty1 - ty0)
	for i := range n {
		x, y := xs[i], ys[i]
		if !isFinite(x) || !isFinite(y) {
			stats.InvalidPoints++
			continue
		}
		tx := applyFwd(opts.FwdX, x)
		ty := applyFwd(opts.FwdY, y)
		if !isFinite(tx) || !isFinite(ty) {
			stats.InvalidPoints++
			continue
		}
		if tx < tx0 || tx > tx1 || ty < ty0 || ty > ty1 {
			stats.OutOfViewPoints++
			continue
		}
		col, row := projectPixel(tx, ty, tx0, invTx, ty0, invTy, w, h, opts.InvertX, opts.InvertY)
		idx := row*w + col
		ci := int(cats[i]) % nPal
		sumR[idx] += linR[ci]
		sumG[idx] += linG[ci]
		sumB[idx] += linB[ci]
		counts[idx]++
		stats.VisiblePoints++
	}

	minV, maxV := math.Inf(1), math.Inf(-1)
	occupied := 0
	for i := range cells {
		if counts[i] == 0 {
			continue
		}
		v := float64(counts[i])
		vals[i] = v
		occupied++
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	stats.OccupiedPixels = occupied
	g.Width, g.Height = w, h
	if occupied == 0 {
		g.Stats = stats
		return pix, stats
	}
	stats.MinValue = minV
	stats.MaxValue = maxV
	g.Stats = stats

	norm := normalizeGrid(g, opts.Transfer)
	spread := resolveSpreadRadius(g, opts.SpreadRadius, opts.DynamicSpreadThreshold)
	stats.EffectiveSpread = spread
	g.Stats.EffectiveSpread = spread

	// If spreading is active, dilate count-weighted linear-RGB sums over the
	// disk so dense clusters preserve true sample proportions against sparse
	// adjacent outliers while equal-count neighbors still blend 50/50.
	if spread > 0 {
		g.catSR = ensureFloat64Zero(g.catSR, cells)
		g.catSG = ensureFloat64Zero(g.catSG, cells)
		g.catSB = ensureFloat64Zero(g.catSB, cells)
		g.catSN = ensureFloat64Zero(g.catSN, cells)
		g.spreadScratch = ensureFloat64(g.spreadScratch, cells)
		sR, sG, sB, sN, sNorm := g.catSR, g.catSG, g.catSB, g.catSN, g.spreadScratch
		for i := range cells {
			sNorm[i] = nan
		}
		r2 := spread*spread + spread/2
		type off2 struct{ dx, dy int }
		var offs [81]off2
		nOff := 0
		for dy := -spread; dy <= spread; dy++ {
			for dx := -spread; dx <= spread; dx++ {
				if dx*dx+dy*dy <= r2 {
					offs[nOff] = off2{dx, dy}
					nOff++
				}
			}
		}
		for y := range h {
			rowOff := y * w
			for x := range w {
				srcIdx := rowOff + x
				if counts[srcIdx] == 0 {
					continue
				}
				c := float64(counts[srcIdx])
				rSum, gSum, bSum := sumR[srcIdx], sumG[srcIdx], sumB[srcIdx]
				nv := norm[srcIdx]
				for k := range nOff {
					nx, ny := x+offs[k].dx, y+offs[k].dy
					if nx < 0 || nx >= w || ny < 0 || ny >= h {
						continue
					}
					dstIdx := ny*w + nx
					sR[dstIdx] += rSum
					sG[dstIdx] += gSum
					sB[dstIdx] += bSum
					sN[dstIdx] += c
					if !isFinite(sNorm[dstIdx]) || nv > sNorm[dstIdx] {
						sNorm[dstIdx] = nv
					}
				}
			}
		}
		minAlpha := 0.35
		for i := range cells {
			if sN[i] == 0 {
				continue
			}
			inv := 1.0 / sN[i]
			r := linearToSrgbByte(sR[i] * inv)
			gr := linearToSrgbByte(sG[i] * inv)
			b := linearToSrgbByte(sB[i] * inv)
			a := clampByte((minAlpha + (1.0-minAlpha)*sNorm[i]) * 255.0)
			pix[i] = (r << 24) | (gr << 16) | (b << 8) | a
		}
		return pix, stats
	}

	minAlpha := 0.35
	for i := range cells {
		if counts[i] == 0 {
			continue
		}
		inv := 1.0 / float64(counts[i])
		r := linearToSrgbByte(sumR[i] * inv)
		gr := linearToSrgbByte(sumG[i] * inv)
		b := linearToSrgbByte(sumB[i] * inv)
		a := clampByte((minAlpha + (1.0-minAlpha)*norm[i]) * 255.0)
		pix[i] = (r << 24) | (gr << 16) | (b << 8) | a
	}
	return pix, stats
}

// srgbToLinear applies the IEC 61966-2-1 sRGB transfer function.
func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// srgbSqrtLUT tabulates (1.055 * (u^2)^(1/2.4) - 0.055) * 255 over u = sqrt(l)
// in [0, 1]. Indexing in sqrt-space keeps the slope bounded everywhere above
// the linear toe so linear interpolation matches math.Pow to < 1e-3 of an
// 8-bit channel while avoiding 3× math.Pow per occupied pixel.
var srgbSqrtLUT [1025]float64

func init() {
	for i := range srgbSqrtLUT {
		u := float64(i) / 1024.0
		srgbSqrtLUT[i] = (1.055*math.Pow(u*u, 1.0/2.4) - 0.055) * 255.0
	}
}

// linearToSrgbByte applies the inverse IEC 61966-2-1 sRGB transfer function
// and quantizes directly to [0, 255].
func linearToSrgbByte(l float64) uint32 {
	if !(l > 0) {
		return 0
	}
	if l <= 0.0031308 {
		return uint32(12.92*255.0*l + 0.5)
	}
	if l >= 1.0 {
		return 255
	}
	pos := math.Sqrt(l) * 1024.0
	idx := int(pos)
	if idx >= 1024 {
		return 255
	}
	frac := pos - float64(idx)
	v := srgbSqrtLUT[idx] + frac*(srgbSqrtLUT[idx+1]-srgbSqrtLUT[idx])
	return uint32(v + 0.5)
}

func clampByte(v float64) uint32 {
	if !(v > 0) {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint32(v + 0.5)
}

func samplePalette(palette []uint32, t float64) uint32 {
	n := len(palette) - 1
	switch {
	case !(t > 0):
		return palette[0]
	case t >= 1:
		return palette[n]
	}
	scaled := t * float64(n)
	idx := int(scaled)
	if idx >= n {
		return palette[n]
	}
	frac := scaled - float64(idx)
	a, b := palette[idx], palette[idx+1]
	u := 1.0 - frac
	r := uint32(float64((a>>24)&0xff)*u + float64((b>>24)&0xff)*frac + 0.5)
	g := uint32(float64((a>>16)&0xff)*u + float64((b>>16)&0xff)*frac + 0.5)
	bl := uint32(float64((a>>8)&0xff)*u + float64((b>>8)&0xff)*frac + 0.5)
	al := uint32(float64(a&0xff)*u + float64(b&0xff)*frac + 0.5)
	return (r << 24) | (g << 16) | (bl << 8) | al
}
