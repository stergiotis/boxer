// Package colormap maps a stream of float32 samples to packed RGBA
// (0xRRGGBBAA) u32 colors, with NaN/Inf and out-of-range substitution
// (matplotlib set_bad / set_under / set_over style), intensity scaling
// (linear, log10, dB-from-linear-power, sqrt, or symlog), and
// linearly-interpolated palette lookup.
//
// See doc/adr/0009-imzero2-scrolling-texture-widget.md SD1, SD5, SD6 for
// why the colormap lives in Go and not Rust. The package is widget-neutral:
// the heatmapscroll wrapper composes it with the scrollingTexture widget,
// but it is equally usable by any caller that needs to convert intensity
// values to colors (e.g. a static heatmap, legend strip, or export buffer).
//
// # Typical use
//
//	cfg := colormap.NewConfig(colormap.Viridis8, 0, 1)
//	cfg.BadColor = color.NRGBA{A: 0} // NaN → transparent
//	dst := make([]uint32, len(samples))
//	stats := cfg.Map(samples, dst)
//	if stats.BadSamples > 0 { ... }
//
// The RGBA layout matches the scrollingTexture IDL: big-endian u32 with
// 0xRR in the top byte, 0xAA in the bottom. Alpha is preserved from the
// palette; use palette entries with a=0xff for fully opaque heatmaps.
package colormap

import (
	"image/color"
	"math"

	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

// ScaleE selects how an input float32 value is transformed before it is
// normalized into the palette's [0, 1] lookup range.
type ScaleE uint8

const (
	// ScaleLinearE: t = (v - DataMin) / (DataMax - DataMin).
	ScaleLinearE ScaleE = iota
	// ScaleLogE: t = (log10(v) - log10(DataMin)) / (log10(DataMax) - log10(DataMin)).
	// DataMin and DataMax must both be strictly positive; non-positive
	// samples count as underflow.
	ScaleLogE
	// ScaleDbE: converts samples (assumed to be linear power or magnitude)
	// to decibels via 10*log10(v), then normalizes linearly against
	// [DataMin, DataMax] — which are interpreted as dB values (e.g. -80, 0).
	// Non-positive samples count as underflow.
	ScaleDbE
	// ScaleSqrtE: t = (sqrt(v) - sqrt(DataMin)) / (sqrt(DataMax) - sqrt(DataMin)).
	// DataMin must be non-negative and DataMax > DataMin; negative samples
	// count as underflow. Useful for count/Poisson-variance data where
	// low values need extra perceptual resolution without discarding zero.
	ScaleSqrtE
	// ScaleSymLogE: smooth symmetric-log mapping using
	// linthresh * asinh(v / linthresh), linear near zero and logarithmic in
	// both positive and negative tails. Configured via Config.LinThresh
	// (defaults to 1 when non-positive).
	ScaleSymLogE
)

// Config is the full f32 → RGBA mapping configuration. A zero-valued
// Config is not usable; construct via NewConfig and tune the three bad/
// under/over colors as needed.
//
// The Palette is interpreted as equispaced stops at t ∈ {0, 1/(n-1), …, 1}
// with linear RGBA interpolation between neighbouring stops. A 2-stop
// palette is the minimum; longer palettes produce smoother gradients
// without changing the hot-loop cost (still two fetches + four lerps).
type Config struct {
	// Palette holds RGBA u32 stops in 0xRRGGBBAA layout. Length ≥ 2.
	Palette []uint32
	// Boundaries optionally defines explicit ascending discrete band edges
	// b_0 < b_1 < ... < b_k (length ≥ 2, all finite). When valid, values in
	// [b_j, b_{j+1}) (and b_k in the top band) map to band j of k = len-1
	// discrete palette levels, and Range() reports [b_0, b_k]. Takes
	// precedence over Bins.
	Boundaries []float64
	// DataMin / DataMax delimit the sample range that maps to [0, 1] of
	// the palette. Samples outside this range are recoloured via
	// UnderflowColor / OverflowColor. Ignored as range endpoints when valid
	// Boundaries are configured.
	DataMin float64
	DataMax float64
	// LinThresh sets the linear core half-width for ScaleSymLogE. Non-positive
	// values default to 1.0 (see EffectiveLinThresh). Ignored by other scales.
	LinThresh float64
	// Bins optionally quantizes the normalized [0, 1] palette domain into
	// Bins uniform discrete bands (active when Bins >= 2 and Boundaries is
	// not configured). Zero or 1 keeps continuous interpolation.
	Bins uint16
	// BadColor substitutes samples that are NaN or ±Inf (matplotlib
	// set_bad equivalent). Default transparent (Map zero-allocs on this).
	BadColor color.NRGBA
	// UnderflowColor substitutes samples strictly below DataMin (or
	// non-positive in Log/Db mode, or negative in Sqrt mode). Default transparent.
	UnderflowColor color.NRGBA
	// OverflowColor substitutes samples strictly above DataMax.
	// Default transparent.
	OverflowColor color.NRGBA
	// Scale selects Linear / Log / Db / Sqrt / SymLog behaviour (see ScaleE docs).
	Scale ScaleE
}

// NewConfig constructs a Config with a linear scale, the given palette
// (must have ≥ 2 stops), the given data range (min < max), and all
// three substitution colours set to fully transparent.
func NewConfig(palette []uint32, min, max float64) *Config {
	if len(palette) < 2 {
		panic("colormap: palette must have at least 2 stops")
	}
	if !(min < max) {
		panic("colormap: NewConfig requires min < max")
	}
	return &Config{
		Palette: palette,
		DataMin: min,
		DataMax: max,
		Scale:   ScaleLinearE,
	}
}

// validBoundaries reports whether b defines at least one valid discrete band
// (at least two finite, strictly ascending thresholds).
func validBoundaries(b []float64) bool {
	if len(b) < 2 {
		return false
	}
	prev := b[0]
	if math.IsNaN(prev) || math.IsInf(prev, 0) {
		return false
	}
	for i := 1; i < len(b); i++ {
		cur := b[i]
		if math.IsNaN(cur) || math.IsInf(cur, 0) || !(cur > prev) {
			return false
		}
		prev = cur
	}
	return true
}

// HasValidBoundaries reports whether Boundaries holds at least two strictly
// ascending finite thresholds.
func (inst *Config) HasValidBoundaries() bool {
	return validBoundaries(inst.Boundaries)
}

// IsDiscrete reports whether the configuration maps values into discrete
// bands (via valid Boundaries or Bins >= 2).
func (inst *Config) IsDiscrete() bool {
	return validBoundaries(inst.Boundaries) || inst.Bins >= 2
}

// BandCount returns the number of discrete bands (len(Boundaries)-1 when valid
// Boundaries are set, int(Bins) when Bins >= 2, or 0 for continuous mode).
func (inst *Config) BandCount() int {
	if validBoundaries(inst.Boundaries) {
		return len(inst.Boundaries) - 1
	}
	if inst.Bins >= 2 {
		return int(inst.Bins)
	}
	return 0
}

// BandColor returns the packed RGBA (0xRRGGBBAA) colour assigned to discrete
// band index j in [0, BandCount()-1], clamping out-of-range indices. When the
// configuration is continuous (BandCount() == 0), returns Palette[0].
func (inst *Config) BandColor(j int) uint32 {
	if len(inst.Palette) == 0 {
		return 0
	}
	k := inst.BandCount()
	if k <= 0 {
		return inst.Palette[0]
	}
	if j < 0 {
		j = 0
	}
	if j >= k {
		j = k - 1
	}
	return bandPaletteColor(inst.Palette, j, k)
}

func bandPaletteColor(palette []uint32, j, k int) uint32 {
	if k <= 1 {
		return paletteLerp(palette, 0.5)
	}
	return paletteLerp(palette, float64(j)/float64(k-1))
}

func quantizeNormalized(t float64, bins int) float64 {
	if bins < 2 {
		return t
	}
	j := int(math.Floor(t * float64(bins)))
	if j < 0 {
		j = 0
	}
	if j >= bins {
		j = bins - 1
	}
	return float64(j) / float64(bins-1)
}

// boundaryBand finds the band index j in [0, len(b)-2] for a finite value v
// given strictly ascending boundaries b (len >= 2). Values below b[0] report
// under=true (band 0); values above b[len-1] report over=true (band len-2).
func boundaryBand(b []float64, v float64) (band int, under, over bool) {
	k := len(b) - 1
	if v < b[0] {
		return 0, true, false
	}
	if v > b[k] {
		return k - 1, false, true
	}
	if v == b[k] {
		return k - 1, false, false
	}
	// Binary search for largest j in [0, k-1] with b[j] <= v.
	lo, hi := 0, k-1
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if b[mid] <= v {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo, false, false
}

// Range returns the active data range [min, max] this config maps onto the
// palette. When valid Boundaries are set, returns [Boundaries[0], Boundaries[last]].
func (inst *Config) Range() (min, max float64) {
	if validBoundaries(inst.Boundaries) {
		return inst.Boundaries[0], inst.Boundaries[len(inst.Boundaries)-1]
	}
	return inst.DataMin, inst.DataMax
}

// IsLog reports whether the scale is logarithmic, so a legend can place
// log-spaced ticks. Db is linear in decibels, so it reports false.
func (inst *Config) IsLog() bool { return inst.Scale == ScaleLogE }

// EffectiveLinThresh returns the positive linear-core half-width used by
// ScaleSymLogE, defaulting to 1.0 when LinThresh is non-positive or non-finite.
func (inst *Config) EffectiveLinThresh() float64 {
	if !(inst.LinThresh > 0) || math.IsInf(inst.LinThresh, 0) || math.IsNaN(inst.LinThresh) {
		return 1.0
	}
	return inst.LinThresh
}

// Normalize returns the continuous 0..1 palette position for value under the
// configured scale, clamped to [0, 1] — the single-value form of the per-scale
// math in Map. Domain-invalid values (non-positive under Log/Db, negative under
// Sqrt), NaN, and degenerate ranges return 0.
func (inst *Config) Normalize(value float64) (t float64) {
	dataMin, dataMax := inst.Range()
	switch inst.Scale {
	case ScaleLogE:
		if value <= 0 || dataMin <= 0 || dataMax <= 0 {
			return 0
		}
		logMin := math.Log10(dataMin)
		logSpan := math.Log10(dataMax) - logMin
		if !(logSpan > 0) {
			return 0
		}
		t = (math.Log10(value) - logMin) / logSpan
	case ScaleDbE:
		span := dataMax - dataMin
		if !(span > 0) || value <= 0 {
			return 0
		}
		t = (10*math.Log10(value) - dataMin) / span
	case ScaleSqrtE:
		if value < 0 || dataMin < 0 || !(dataMax > dataMin) {
			return 0
		}
		sMin := math.Sqrt(dataMin)
		sSpan := math.Sqrt(dataMax) - sMin
		if !(sSpan > 0) {
			return 0
		}
		t = (math.Sqrt(value) - sMin) / sSpan
	case ScaleSymLogE:
		if !(dataMax > dataMin) {
			return 0
		}
		lt := inst.EffectiveLinThresh()
		tMin := finddivisions.SymLogForward(dataMin, lt)
		tSpan := finddivisions.SymLogForward(dataMax, lt) - tMin
		if !(tSpan > 0) {
			return 0
		}
		t = (finddivisions.SymLogForward(value, lt) - tMin) / tSpan
	default: // ScaleLinearE
		span := dataMax - dataMin
		if !(span > 0) {
			return 0
		}
		t = (value - dataMin) / span
	}
	if !(t > 0) {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return
}

// At returns the palette colour (0xRRGGBBAA) for value — the gradient sample
// a legend draws, and the per-cell colour the implot heatmap and scatter
// routes take. Uses the same scaling and discrete quantization (Boundaries or
// Bins) as Map, so the legend matches the rendered data exactly.
//
// NaN and ±Inf substitute BadColor, as they do in Map. Values outside the
// active range clamp to the palette endpoints here rather than substituting
// UnderflowColor / OverflowColor as Map does.
func (inst *Config) At(value float64) uint32 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nrgbaToRGBAu32(inst.BadColor)
	}
	if validBoundaries(inst.Boundaries) {
		k := len(inst.Boundaries) - 1
		if (inst.Scale == ScaleLogE || inst.Scale == ScaleDbE) && value <= 0 {
			return bandPaletteColor(inst.Palette, 0, k)
		}
		if inst.Scale == ScaleSqrtE && value < 0 {
			return bandPaletteColor(inst.Palette, 0, k)
		}
		v := value
		if inst.Scale == ScaleDbE {
			v = 10.0 * math.Log10(value)
		}
		j, _, _ := boundaryBand(inst.Boundaries, v)
		return bandPaletteColor(inst.Palette, j, k)
	}
	t := inst.Normalize(value)
	if inst.Bins >= 2 {
		t = quantizeNormalized(t, int(inst.Bins))
	}
	return paletteLerp(inst.Palette, t)
}

// IndexAt quantizes value to the nearest of n equispaced palette slots. Used by
// callers (e.g. treemap) that key pre-derived per-slot data off the colormap.
func (inst *Config) IndexAt(value float64, n int) (idx int) {
	if n <= 1 {
		return 0
	}
	idx = max(int(inst.Normalize(value)*float64(n-1)), 0)
	if idx >= n {
		idx = n - 1
	}
	return
}

// ColumnStats carries per-Map counts of samples that fell into each
// substitution bucket. Useful for test assertions ("expect BadSamples=0
// on this fixture") and production dashboards ("underflow rate over the
// last 10 s" via an external counter).
type ColumnStats struct {
	BadSamples uint32 // NaN or ±Inf
	Underflow  uint32 // v < DataMin (or v <= 0 under Log/Db)
	Overflow   uint32 // v > DataMax
}

// Add accumulates another ColumnStats' counts into this one.
// Useful for summing stats across many column pushes.
func (inst *ColumnStats) Add(other ColumnStats) {
	inst.BadSamples += other.BadSamples
	inst.Underflow += other.Underflow
	inst.Overflow += other.Overflow
}

// Map writes len(src) RGBA u32 colours into dst, applying the configured
// scale + palette + substitution pipeline. Returns per-call stats.
// dst must be at least as long as src; no allocation beyond that.
//
// Not goroutine-safe: callers sharing a Config across goroutines must
// synchronize externally. The Palette slice is read in the hot loop; do
// not mutate it concurrently with Map.
func (inst *Config) Map(src []float32, dst []uint32) (stats ColumnStats) {
	if len(dst) < len(src) {
		panic("colormap: Map dst shorter than src")
	}
	paletteLen := len(inst.Palette)
	if paletteLen < 2 {
		panic("colormap: palette has fewer than 2 stops")
	}
	badRGBA := nrgbaToRGBAu32(inst.BadColor)
	underRGBA := nrgbaToRGBAu32(inst.UnderflowColor)
	overRGBA := nrgbaToRGBAu32(inst.OverflowColor)

	var bandLUT [256]uint32
	if validBoundaries(inst.Boundaries) {
		b := inst.Boundaries
		k := len(b) - 1
		if k <= len(bandLUT) {
			for j := range k {
				bandLUT[j] = bandPaletteColor(inst.Palette, j, k)
			}
		}
		for i, v := range src {
			f := float64(v)
			switch {
			case math.IsNaN(f) || math.IsInf(f, 0):
				stats.BadSamples++
				dst[i] = badRGBA
			case (inst.Scale == ScaleLogE || inst.Scale == ScaleDbE) && f <= 0:
				stats.Underflow++
				dst[i] = underRGBA
			case inst.Scale == ScaleSqrtE && f < 0:
				stats.Underflow++
				dst[i] = underRGBA
			default:
				val := f
				if inst.Scale == ScaleDbE {
					val = 10.0 * math.Log10(f)
				}
				j, under, over := boundaryBand(b, val)
				switch {
				case under:
					stats.Underflow++
					dst[i] = underRGBA
				case over:
					stats.Overflow++
					dst[i] = overRGBA
				default:
					if k <= len(bandLUT) {
						dst[i] = bandLUT[j]
					} else {
						dst[i] = bandPaletteColor(inst.Palette, j, k)
					}
				}
			}
		}
		return
	}

	bins := int(inst.Bins)
	if bins >= 2 && bins <= len(bandLUT) {
		for j := range bins {
			bandLUT[j] = bandPaletteColor(inst.Palette, j, bins)
		}
	}

	switch inst.Scale {
	case ScaleLinearE:
		span := inst.DataMax - inst.DataMin
		if !(span > 0) {
			panic("colormap: Scale=Linear requires DataMax > DataMin")
		}
		invSpan := 1.0 / span
		min := inst.DataMin
		for i, v := range src {
			f := float64(v)
			switch {
			case math.IsNaN(f) || math.IsInf(f, 0):
				stats.BadSamples++
				dst[i] = badRGBA
			case f < min:
				stats.Underflow++
				dst[i] = underRGBA
			case f > inst.DataMax:
				stats.Overflow++
				dst[i] = overRGBA
			default:
				t := (f - min) * invSpan
				dst[i] = sampleColor(inst.Palette, &bandLUT, bins, t)
			}
		}
	case ScaleLogE:
		if !(inst.DataMin > 0) || !(inst.DataMax > 0) {
			panic("colormap: Scale=Log requires DataMin > 0 and DataMax > 0")
		}
		logMin := math.Log10(inst.DataMin)
		logSpan := math.Log10(inst.DataMax) - logMin
		if !(logSpan > 0) {
			panic("colormap: Scale=Log requires DataMax > DataMin")
		}
		invLogSpan := 1.0 / logSpan
		for i, v := range src {
			f := float64(v)
			switch {
			case math.IsNaN(f) || math.IsInf(f, 0):
				stats.BadSamples++
				dst[i] = badRGBA
			case f <= 0 || f < inst.DataMin:
				stats.Underflow++
				dst[i] = underRGBA
			case f > inst.DataMax:
				stats.Overflow++
				dst[i] = overRGBA
			default:
				t := (math.Log10(f) - logMin) * invLogSpan
				dst[i] = sampleColor(inst.Palette, &bandLUT, bins, t)
			}
		}
	case ScaleDbE:
		span := inst.DataMax - inst.DataMin
		if !(span > 0) {
			panic("colormap: Scale=Db requires DataMax > DataMin")
		}
		invSpan := 1.0 / span
		for i, v := range src {
			f := float64(v)
			switch {
			case math.IsNaN(f) || math.IsInf(f, 0):
				stats.BadSamples++
				dst[i] = badRGBA
			case f <= 0:
				stats.Underflow++
				dst[i] = underRGBA
			default:
				dBVal := 10.0 * math.Log10(f)
				switch {
				case dBVal < inst.DataMin:
					stats.Underflow++
					dst[i] = underRGBA
				case dBVal > inst.DataMax:
					stats.Overflow++
					dst[i] = overRGBA
				default:
					t := (dBVal - inst.DataMin) * invSpan
					dst[i] = sampleColor(inst.Palette, &bandLUT, bins, t)
				}
			}
		}
	case ScaleSqrtE:
		if !(inst.DataMin >= 0) || !(inst.DataMax > inst.DataMin) {
			panic("colormap: Scale=Sqrt requires DataMin >= 0 and DataMax > DataMin")
		}
		sMin := math.Sqrt(inst.DataMin)
		sSpan := math.Sqrt(inst.DataMax) - sMin
		if !(sSpan > 0) {
			panic("colormap: Scale=Sqrt requires DataMax > DataMin")
		}
		invSpan := 1.0 / sSpan
		for i, v := range src {
			f := float64(v)
			switch {
			case math.IsNaN(f) || math.IsInf(f, 0):
				stats.BadSamples++
				dst[i] = badRGBA
			case f < 0 || f < inst.DataMin:
				stats.Underflow++
				dst[i] = underRGBA
			case f > inst.DataMax:
				stats.Overflow++
				dst[i] = overRGBA
			default:
				t := (math.Sqrt(f) - sMin) * invSpan
				dst[i] = sampleColor(inst.Palette, &bandLUT, bins, t)
			}
		}
	case ScaleSymLogE:
		if !(inst.DataMax > inst.DataMin) {
			panic("colormap: Scale=SymLog requires DataMax > DataMin")
		}
		lt := inst.EffectiveLinThresh()
		tMin := finddivisions.SymLogForward(inst.DataMin, lt)
		tSpan := finddivisions.SymLogForward(inst.DataMax, lt) - tMin
		if !(tSpan > 0) {
			panic("colormap: Scale=SymLog requires DataMax > DataMin")
		}
		invLt := 1.0 / lt
		aMin := tMin * invLt
		aSpan := tSpan * invLt
		invASpan := 1.0 / aSpan
		fastScale := !math.IsInf(invLt, 0) && !math.IsInf(aMin, 0) && !math.IsInf(invASpan, 0) && invASpan > 0
		for i, v := range src {
			f := float64(v)
			switch {
			case math.IsNaN(f) || math.IsInf(f, 0):
				stats.BadSamples++
				dst[i] = badRGBA
			case f < inst.DataMin:
				stats.Underflow++
				dst[i] = underRGBA
			case f > inst.DataMax:
				stats.Overflow++
				dst[i] = overRGBA
			default:
				var t float64
				if fastScale {
					if q := f * invLt; !math.IsInf(q, 0) && (q != 0 || f == 0) {
						t = (math.Asinh(q) - aMin) * invASpan
					} else {
						t = (finddivisions.SymLogForward(f, lt) - tMin) / tSpan
					}
				} else {
					t = (finddivisions.SymLogForward(f, lt) - tMin) / tSpan
				}
				dst[i] = sampleColor(inst.Palette, &bandLUT, bins, t)
			}
		}
	default:
		panic("colormap: unknown Scale value")
	}
	return
}

func sampleColor(palette []uint32, bandLUT *[256]uint32, bins int, t float64) uint32 {
	if bins < 2 {
		return paletteLerp(palette, t)
	}
	var j int
	if t > 0 {
		j = int(math.Floor(t * float64(bins)))
		if j < 0 {
			j = 0
		}
		if j >= bins {
			j = bins - 1
		}
	}
	if bins <= len(bandLUT) {
		return bandLUT[j]
	}
	return bandPaletteColor(palette, j, bins)
}

// paletteLerp samples palette at t ∈ [0, 1] with per-channel linear
// interpolation between the two nearest stops. t is assumed pre-clamped
// by the caller; t outside [0, 1] clamps to the nearest endpoint.
//
// The low guard is spelled !(t > 0) rather than t <= 0 so that a NaN position
// lands on the first stop instead of falling through to int(NaN) —
// math.MinInt64 — and indexing out of range. Every caller is supposed to have
// substituted a non-number before reaching here (At, Map), but an unexported
// helper that panics on one is a trap for the next caller, and the negated
// comparison costs nothing: it is the same branch, and identical for every
// non-NaN input.
func paletteLerp(palette []uint32, t float64) uint32 {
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
	return lerpRGBA(palette[idx], palette[idx+1], frac)
}

// lerpRGBA blends two 0xRRGGBBAA values linearly in each channel.
// Input t ∈ [0, 1]; output has nearest-integer rounding per channel.
func lerpRGBA(a, b uint32, t float64) uint32 {
	ar := float64((a >> 24) & 0xff)
	ag := float64((a >> 16) & 0xff)
	ab := float64((a >> 8) & 0xff)
	aa := float64(a & 0xff)
	br := float64((b >> 24) & 0xff)
	bg := float64((b >> 16) & 0xff)
	bb := float64((b >> 8) & 0xff)
	ba := float64(b & 0xff)
	u := 1.0 - t
	r := uint32(ar*u + br*t + 0.5)
	g := uint32(ag*u + bg*t + 0.5)
	bl := uint32(ab*u + bb*t + 0.5)
	al := uint32(aa*u + ba*t + 0.5)
	return (r << 24) | (g << 16) | (bl << 8) | al
}

// nrgbaToRGBAu32 packs a color.NRGBA into the 0xRRGGBBAA layout used
// throughout this package and the scrollingTexture IDL.
func nrgbaToRGBAu32(c color.NRGBA) uint32 {
	return (uint32(c.R) << 24) | (uint32(c.G) << 16) | (uint32(c.B) << 8) | uint32(c.A)
}
