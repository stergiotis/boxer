package implot

import (
	"math"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/math/numerical/density2d"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
)

// DensityOptions configures [Plot.DensityScatter]. Zero values select
// perceptually uniform, anti-overplotting defaults: Crameri Batlow 256-entry
// palette, shifted empirical-CDF histogram equalization (TransferEqHist),
// count reduction, and viewport-adaptive dynamic spreading when sparse.
type DensityOptions struct {
	// Palette holds 0xRRGGBBAA color stops (length >= 2). Nil defaults to
	// colormap.FromSequential(styletokens.SequentialBatlow).
	Palette []uint32
	// Values supplies per-point payloads when Reduce != ReduceCount.
	Values []float64
	// Categories supplies optional per-point category indices for unbiased
	// order-independent linear-RGB categorical blending instead of scalar
	// density shading.
	Categories []uint8
	// CategoryColors supplies 0xRRGGBBAA colors indexed by Categories. When
	// empty, defaults to the design-system Okabe-Ito qualitative cycle.
	CategoryColors []uint32
	// MinPaletteT lifts the lowest occupied pixel into the palette (default
	// 0.14 when 0; pass a negative value to start at 0.0) so single isolated
	// points remain visible against dark and light plot backgrounds.
	MinPaletteT float64
	// DataVersion is an optional caller-maintained revision number. When
	// non-zero, texture caching keys on (DataVersion, len) instead of hashing
	// every coordinate each frame, yielding O(1) steady-state cache hits on
	// large static point clouds.
	DataVersion uint64
	// SpreadRadius sets a fixed circular dilation radius in pixels when > 0.
	// Zero enables automatic viewport-adaptive dynamic spreading when the
	// raster is sparse; set NoSpread to disable spreading altogether.
	SpreadRadius int
	// Oversample scales the raster relative to logical plot-area pixels
	// (default 1, clamped to [1, 2]).
	Oversample int
	// Transfer selects density-to-palette normalization: EqHist (default),
	// Log, Cbrt, or Linear.
	Transfer density2d.TransferE
	// Reduce selects the per-pixel aggregator: Count (default), Sum, Mean,
	// Min, or Max. Non-Count modes read Values.
	Reduce   density2d.ReduceE
	NoSpread bool
}

type densityFrame struct {
	xs, ys []float64
	opts   DensityOptions
}

type densityTex struct {
	pix         []uint32
	grid        density2d.Grid
	stats       density2d.Stats
	hash        uint64
	version     uint64
	sentVersion uint64
	drawnAt     uint64
}

const (
	maxDensityTextures     = 8
	defaultDensityMinPalT  = 0.14
	maxDensityRasterSidePx = 2048
)

func (st *plotState) densityTexFor(label string, seq int) (dt *densityTex, key string) {
	if st.densityCache == nil {
		st.densityCache = make(map[string]*densityTex, 2)
	}
	key = label
	dt = st.densityCache[key]
	if dt != nil && dt.drawnAt == st.begins {
		// Same label (commonly anonymous "") emitted more than once in the
		// same frame: disambiguate so the two textures do not clobber each
		// other's cache slot or texture ID.
		key = label + "\x00#" + strconv.Itoa(seq)
		dt = st.densityCache[key]
	}
	if dt == nil {
		if len(st.densityCache) >= maxDensityTextures {
			for l, old := range st.densityCache {
				if old.drawnAt != st.begins {
					delete(st.densityCache, l)
				}
			}
		}
		dt = &densityTex{}
		st.densityCache[key] = dt
	}
	dt.drawnAt = st.begins
	return dt, key
}

// DensityScatter declares a viewport-adaptive 2D density-shaded scatter plot
// over (xs, ys) — rendering hundreds of thousands to millions of points without
// overplotting saturation or O(n) marker draw calls. Every pan and zoom
// re-aggregates at the plot area's exact pixel resolution, reuses retained
// buffers, and ships a single texture per frame only when data or view moves.
func (p *Plot) DensityScatter(label string, xs []float64, ys []float64, opts DensityOptions) *Plot {
	if p.warnIfEmitting("DensityScatter") {
		return p
	}
	p.setupLocked = true
	colHex, colOk, weight, _ := p.takeNextStyle()
	slot := p.assignSlot(label)
	if !colOk {
		pal := opts.Palette
		if len(pal) < 2 {
			pal = colormap.FromSequential(styletokens.SequentialBatlow)
		}
		// Pick a legible mid-high stop for the legend swatch.
		colHex = pal[(len(pal)-1)*3/4]
		colOk = true
	}
	n := min(len(xs), len(ys))
	if len(opts.Categories) > 0 {
		n = min(n, len(opts.Categories))
	} else if opts.Reduce != density2d.ReduceCount {
		n = min(n, len(opts.Values))
	}
	if !p.st.hidden[label] {
		for i := range n {
			x, y := xs[i], ys[i]
			if !isFinite(x) || !isFinite(y) {
				continue
			}
			p.fitX(x)
			p.fitY(y)
		}
	}
	p.series = append(p.series, seriesFrame{
		kind:   seriesKindDensity,
		label:  label,
		xs:     xs[:n],
		ys:     ys[:n],
		xAxis:  p.activeXAxis(),
		yAxis:  p.activeYAxis(),
		slot:   slot,
		colHex: colHex,
		colOk:  colOk,
		weight: weight,
		dens:   &densityFrame{xs: xs[:n], ys: ys[:n], opts: opts},
	})
	return p
}

// DensityStats reports the raster statistics (total visible points, occupied
// pixels, value min/max, applied spread radius) computed for the named
// DensityScatter series during the most recent completed End. When called
// inside a Scoped block before End runs, it returns the previous frame's
// statistics (ok == false on the very first frame, matching SeriesReadout).
func (p *Plot) DensityStats(label string) (stats density2d.Stats, ok bool) {
	if p == nil || p.st == nil || p.st.densityCache == nil {
		return density2d.Stats{}, false
	}
	dt, found := p.st.densityCache[label]
	if !found || dt.version == 0 {
		return density2d.Stats{}, false
	}
	return dt.stats, true
}

func fillDefaultCategoryColors(buf *[styletokens.QualitativeCycleLen]uint32) []uint32 {
	for i := range buf {
		buf[i] = styletokens.QualitativeCycle(i).AsHex()
	}
	return buf[:]
}

// prepareDensity computes or retrieves the cached density RGBA raster for s
// without touching the paint stream, keeping cache/raster behavior directly
// unit-testable.
func (p *Plot) prepareDensity(s *seriesFrame, seq int, tr transform, areaW, areaH float32) (dt *densityTex, key string, w, h int, ok bool) {
	d := s.dens
	if d == nil || !tr.valid() {
		return nil, "", 0, 0, false
	}
	oversample := d.opts.Oversample
	if oversample < 1 {
		oversample = 1
	} else if oversample > 2 {
		oversample = 2
	}
	w = min(max(int(math.Round(float64(areaW)))*oversample, 1), maxDensityRasterSidePx)
	h = min(max(int(math.Round(float64(areaH)))*oversample, 1), maxDensityRasterSidePx)

	pal := d.opts.Palette
	if len(pal) < 2 {
		pal = colormap.FromSequential(styletokens.SequentialBatlow)
	}
	catMode := len(d.opts.Categories) > 0
	var defaultCatBuf [styletokens.QualitativeCycleLen]uint32
	var catColors []uint32
	if catMode {
		catColors = d.opts.CategoryColors
		if len(catColors) == 0 {
			catColors = fillDefaultCategoryColors(&defaultCatBuf)
		}
	}

	minPalT := d.opts.MinPaletteT
	switch {
	case minPalT == 0:
		minPalT = defaultDensityMinPalT
	case minPalT < 0:
		minPalT = 0
	}
	spread := -1 // auto DynSpread
	if d.opts.NoSpread {
		spread = 0
	} else if d.opts.SpreadRadius > 0 {
		spread = d.opts.SpreadRadius * oversample
	}

	st := p.st
	axX := st.axis(s.effectiveXAxis())
	axY := st.axis(s.effectiveYAxis())
	rx := sanitizeScaled(axX.rng, axX.scale)
	ry := sanitizeScaled(axY.rng, axY.scale)
	sig := d.signature(axX, axY, rx, ry, tr, w, h, pal, catMode, catColors, minPalT, spread)
	dt, key = st.densityTexFor(s.label, seq)

	if sig != dt.hash || len(dt.pix) != w*h {
		var fwdX, fwdY func(float64) float64
		if axX.scale == ScaleLog10 {
			fwdX = log10Strict
		} else if tr.fwdX != nil {
			fwdX = tr.fwdX
		}
		if axY.scale == ScaleLog10 {
			fwdY = log10Strict
		} else if tr.fwdY != nil {
			fwdY = tr.fwdY
		}
		dopts := density2d.Options{
			Width:        w,
			Height:       h,
			XMin:         rx.Min,
			XMax:         rx.Max,
			YMin:         ry.Min,
			YMax:         ry.Max,
			FwdX:         fwdX,
			FwdY:         fwdY,
			InvertX:      tr.invertX,
			InvertY:      tr.invertY,
			Reduce:       d.opts.Reduce,
			Transfer:     d.opts.Transfer,
			SpreadRadius: spread,
			MinPaletteT:  minPalT,
		}
		if catMode {
			dt.pix, dt.stats = dt.grid.AggregateCategorical(
				d.xs, d.ys, d.opts.Categories, catColors, dopts, dt.pix,
			)
		} else {
			density2d.Aggregate(d.xs, d.ys, d.opts.Values, dopts, &dt.grid)
			dt.pix, _ = density2d.Rasterize(&dt.grid, pal, dopts, dt.pix)
			dt.stats = dt.grid.Stats
		}
		dt.hash = sig
		dt.version++
	}
	if len(dt.pix) != w*h {
		return dt, key, w, h, false
	}
	return dt, key, w, h, true
}

func (p *Plot) emitDensity(s *seriesFrame, seq int, tr transform, areaX, areaY, areaW, areaH float32) {
	dt, key, w, h, ok := p.prepareDensity(s, seq, tr, areaW, areaH)
	if !ok {
		return
	}
	texId := p.ids.PrepareStr("dens-" + key).Derive()
	sm := c.CurrentApplicationState.StateManager
	send := dt.pix
	if dt.version == dt.sentVersion && !sm.TextureStarved(texId) {
		send = emptyPixels
	}
	c.PaintImage(texId, areaX, areaY, areaX+areaW, areaY+areaH, uint32(w), uint32(h), dt.version, send).
		Nearest(true).
		Send()
	dt.sentVersion = dt.version
}

func log10Strict(v float64) float64 {
	if !(v > 0) {
		return math.NaN()
	}
	return math.Log10(v)
}

func (d *densityFrame) signature(axX, axY *axisState, rx, ry Range, tr transform, w, h int, pal []uint32, catMode bool, catColors []uint32, minPalT float64, spread int) (sig uint64) {
	sig = hashSeed
	sig = hashMix(sig, uint64(w))
	sig = hashMix(sig, uint64(h))
	sig = hashMix(sig, math.Float64bits(rx.Min))
	sig = hashMix(sig, math.Float64bits(rx.Max))
	sig = hashMix(sig, math.Float64bits(ry.Min))
	sig = hashMix(sig, math.Float64bits(ry.Max))
	sig = hashMix(sig, uint64(axX.scale)|uint64(axY.scale)<<8)
	if axX.scale == ScaleSymLog {
		sig = hashMix(sig, math.Float64bits(axX.effectiveSymLogLinThresh()))
	}
	if axY.scale == ScaleSymLog {
		sig = hashMix(sig, math.Float64bits(axY.effectiveSymLogLinThresh()))
	}
	var flags uint64
	if tr.invertX {
		flags |= 1
	}
	if tr.invertY {
		flags |= 2
	}
	if catMode {
		flags |= 4
	}
	sig = hashMix(sig, flags)
	sig = hashMix(sig, uint64(d.opts.Transfer)|uint64(d.opts.Reduce)<<8)
	sig = hashMix(sig, uint64(spread))
	sig = hashMix(sig, math.Float64bits(minPalT))
	sig = hashMix(sig, uint64(len(d.xs)))
	sig = hashMix(sig, uint64(len(d.opts.Values)))
	sig = hashMix(sig, uint64(len(d.opts.Categories)))
	if d.opts.DataVersion != 0 {
		sig = hashMix(sig, d.opts.DataVersion)
	} else {
		for _, v := range d.xs {
			sig = hashMix(sig, math.Float64bits(v))
		}
		for _, v := range d.ys {
			sig = hashMix(sig, math.Float64bits(v))
		}
		for _, v := range d.opts.Values {
			sig = hashMix(sig, math.Float64bits(v))
		}
		for _, cat := range d.opts.Categories {
			sig = hashMix(sig, uint64(cat))
		}
	}
	if catMode {
		sig = hashMix(sig, uint64(len(catColors)))
		for _, col := range catColors {
			sig = hashMix(sig, uint64(col))
		}
	} else {
		sig = hashMix(sig, uint64(len(pal)))
		for _, stop := range pal {
			sig = hashMix(sig, uint64(stop))
		}
	}
	return
}
