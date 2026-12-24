package colormap

import (
	"math"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/designsystem/colors/oklab"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
)

const (
	numSequentialPalettes = int(styletokens.SequentialGrayC) + 1
	numDivergingPalettes  = int(styletokens.DivergingCork) + 1
)

var (
	styleTablesOnce   sync.Once
	sequentialPal256  [numSequentialPalettes][]uint32
	divergingPal256   [numDivergingPalettes][]uint32
	cyclicTablesOnce  sync.Once
	cyclicOklchCached []uint32
	cyclicPhaseCached []uint32
)

func initStyleTables() {
	for i := range numSequentialPalettes {
		p := styletokens.SequentialE(i)
		tbl := make([]uint32, 256)
		for k := range 256 {
			var t float32
			switch k {
			case 0:
				t = 0
			case 255:
				t = 1
			default:
				// +0.5 lands squarely in LUT bin k under styletokens' truncation.
				t = (float32(k) + 0.5) / 255.0
			}
			tbl[k] = styletokens.Sequential(p, t).AsHex()
		}
		sequentialPal256[i] = tbl
	}
	for i := range numDivergingPalettes {
		p := styletokens.DivergingE(i)
		tbl := make([]uint32, 256)
		for k := range 256 {
			var t float32
			switch k {
			case 0:
				t = -1
			case 255:
				t = 1
			default:
				t = 2.0*((float32(k)+0.5)/255.0) - 1.0
			}
			tbl[k] = styletokens.Diverging(p, t).AsHex()
		}
		divergingPal256[i] = tbl
	}
}

// FromSequential returns the full 256-entry perceptually uniform palette for p
// from the design-system LUTs (Crameri Batlow/Lapaz/Oslo/Lajolla/BatlowK/GrayC
// and Viridis/Magma/Plasma/Inferno). Unlike the 8-stop palettes in palettes.go,
// all 256 entries are pre-tabulated, avoiding linear sRGB hue drift between
// coarse stops. The returned slice is shared and must not be mutated.
func FromSequential(p styletokens.SequentialE) []uint32 {
	styleTablesOnce.Do(initStyleTables)
	idx := int(p)
	if idx < 0 || idx >= len(sequentialPal256) {
		idx = int(styletokens.SequentialBatlow)
	}
	return sequentialPal256[idx]
}

// FromDiverging returns the full 256-entry perceptually uniform diverging
// palette for p from the design-system LUTs (Crameri Vik/Roma/Broc/Cork).
// The returned slice is shared and must not be mutated.
func FromDiverging(p styletokens.DivergingE) []uint32 {
	styleTablesOnce.Do(initStyleTables)
	idx := int(p)
	if idx < 0 || idx >= len(divergingPal256) {
		idx = int(styletokens.DivergingVik)
	}
	return divergingPal256[idx]
}

// CyclicOklch256 returns a 256-entry iso-luminant cyclic palette constructed
// in OKLCh with constant lightness and constant in-gamut chroma across the
// full 360° hue circle, with exact wrap continuity (p[0] == p[255]).
// Suitable for periodic quantities (phase angle, azimuth, direction, time of
// day) where false boundaries at the wrap point must not appear.
// The returned slice is shared and must not be mutated.
func CyclicOklch256() []uint32 {
	cyclicTablesOnce.Do(initCyclicTables)
	return cyclicOklchCached
}

// CyclicPhase256 returns a 256-entry symmetric dark→light→dark cyclic palette
// constructed in OKLab and arc-length re-parameterized for uniform perceptual
// steps, with exact wrap continuity (p[0] == p[255]). Ascending phase (0..π)
// passes through cool blue-teal and descending phase (π..2π) passes through
// warm amber-coral, keeping the two halves distinguishable under red-green
// colour-vision deficiency and legible in grayscale.
// The returned slice is shared and must not be mutated.
func CyclicPhase256() []uint32 {
	cyclicTablesOnce.Do(initCyclicTables)
	return cyclicPhaseCached
}

func initCyclicTables() {
	cyclicOklchCached = buildCyclicOklch256()
	cyclicPhaseCached = buildCyclicPhase256()
}

// buildCyclicOklch256 finds the largest chroma C that stays inside the sRGB
// gamut cube across all 360° at L=0.68 and samples 256 uniform hue steps.
func buildCyclicOklch256() []uint32 {
	const (
		lightness = 0.68
		hueStart  = 25.0 // warm-to-cool start away from harsh green wrap
	)
	// Binary search the maximum constant chroma staying strictly inside sRGB
	// across 1024 hue angles so lightness and chroma never clip anywhere.
	loC, hiC := 0.0, 0.25
	for range 32 {
		mid := 0.5 * (loC + hiC)
		ok := true
		for j := range 1024 {
			h := float64(j) * (360.0 / 1024.0)
			_, a, b := oklab.OklchToOklab(lightness, mid, h)
			r, g, bl := oklab.OklabToLinearSrgb(lightness, a, b)
			if r < 0 || r > 1 || g < 0 || g > 1 || bl < 0 || bl > 1 {
				ok = false
				break
			}
		}
		if ok {
			loC = mid
		} else {
			hiC = mid
		}
	}
	chroma := loC * 0.99
	out := make([]uint32, 256)
	for i := range 256 {
		h := math.Mod(hueStart+360.0*float64(i)/255.0, 360.0)
		if i == 255 {
			out[i] = out[0]
			continue
		}
		_, a, b := oklab.OklchToOklab(lightness, chroma, h)
		out[i] = oklabToRGBAu32(lightness, a, b, 0xff)
	}
	return out
}

// buildCyclicPhase256 constructs a smooth closed curve in OKLab that cycles
// dark (L=0.26) → cool blue (b<0) → light (L=0.88) → warm amber (b>0) → dark,
// clamps chroma smoothly into the sRGB gamut at fixed lightness, and
// re-parameterizes by cumulative OKLab arc length for uniform perceptual speed.
func buildCyclicPhase256() []uint32 {
	const denseN = 4096
	type labPt struct{ L, a, b float64 }

	evalCurve := func(u float64) labPt {
		theta := 2 * math.Pi * u
		L := 0.57 - 0.31*math.Cos(theta)
		// Opposite b signs on [0, π] (blue, b < 0) vs [π, 2π] (amber, b > 0)
		// ensure CVD-safe discrimination of ascending vs descending phase,
		// with gentle a modulation for natural hue separation.
		s := math.Sin(theta)
		a := -0.025*s - 0.022*math.Sin(2*theta)
		b := -0.105 * s
		// Preserve L strictly while pulling (a, b) into sRGB gamut if needed.
		C := math.Hypot(a, b)
		if C > 0 {
			lo, hi := 0.0, 1.0
			r, g, bl := oklab.OklabToLinearSrgb(L, a, b)
			if r < 0 || r > 1 || g < 0 || g > 1 || bl < 0 || bl > 1 {
				for range 24 {
					mid := 0.5 * (lo + hi)
					tr, tg, tb := oklab.OklabToLinearSrgb(L, a*mid, b*mid)
					if tr >= 0 && tr <= 1 && tg >= 0 && tg <= 1 && tb >= 0 && tb <= 1 {
						lo = mid
					} else {
						hi = mid
					}
				}
				a *= lo * 0.995
				b *= lo * 0.995
			}
		}
		return labPt{L: L, a: a, b: b}
	}

	pts := make([]labPt, denseN+1)
	cum := make([]float64, denseN+1)
	pts[0] = evalCurve(0)
	for i := 1; i <= denseN; i++ {
		if i == denseN {
			pts[i] = pts[0]
		} else {
			pts[i] = evalCurve(float64(i) / float64(denseN))
		}
		dL := pts[i].L - pts[i-1].L
		da := pts[i].a - pts[i-1].a
		db := pts[i].b - pts[i-1].b
		cum[i] = cum[i-1] + math.Sqrt(dL*dL+da*da+db*db)
	}
	total := cum[denseN]

	out := make([]uint32, 256)
	cursor := 0
	for i := range 256 {
		if i == 0 {
			out[0] = oklabToRGBAu32(pts[0].L, pts[0].a, pts[0].b, 0xff)
			continue
		}
		if i == 255 {
			out[255] = out[0]
			continue
		}
		target := total * float64(i) / 255.0
		for cursor+1 < denseN && cum[cursor+1] < target {
			cursor++
		}
		seg := cum[cursor+1] - cum[cursor]
		frac := 0.0
		if seg > 0 {
			frac = (target - cum[cursor]) / seg
		}
		p0, p1 := pts[cursor], pts[cursor+1]
		L := p0.L + frac*(p1.L-p0.L)
		a := p0.a + frac*(p1.a-p0.a)
		b := p0.b + frac*(p1.b-p0.b)
		out[i] = oklabToRGBAu32(L, a, b, 0xff)
	}
	return out
}

// PrebakeOKLab resamples stops (length ≥ 2, 0xRRGGBBAA) into an n-entry palette
// by interpolating smoothly in perceptual OKLab space (and linearly in alpha).
// Returns a copy of stops when n < 2 or len(stops) < 2.
func PrebakeOKLab(stops []uint32, n int) (out []uint32) {
	if len(stops) < 2 || n < 2 {
		out = make([]uint32, len(stops))
		copy(out, stops)
		return
	}
	type labAlpha struct{ L, a, b, alpha float64 }
	src := make([]labAlpha, len(stops))
	for i, rgba := range stops {
		r := oklab.SrgbToLinear(float64((rgba>>24)&0xff) / 255.0)
		g := oklab.SrgbToLinear(float64((rgba>>16)&0xff) / 255.0)
		bl := oklab.SrgbToLinear(float64((rgba>>8)&0xff) / 255.0)
		L, a, b := oklab.LinearSrgbToOklab(r, g, bl)
		src[i] = labAlpha{L: L, a: a, b: b, alpha: float64(rgba & 0xff)}
	}
	out = make([]uint32, n)
	lastSrc := len(src) - 1
	for i := range n {
		t := float64(i) / float64(n-1)
		scaled := t * float64(lastSrc)
		idx := min(int(scaled), lastSrc-1)
		frac := scaled - float64(idx)
		p0, p1 := src[idx], src[idx+1]
		L := p0.L + frac*(p1.L-p0.L)
		a := p0.a + frac*(p1.a-p0.a)
		b := p0.b + frac*(p1.b-p0.b)
		al := uint8(math.Round(p0.alpha + frac*(p1.alpha-p0.alpha)))
		out[i] = oklabToRGBAu32(L, a, b, al)
	}
	return
}

func oklabToRGBAu32(L, a, b float64, alpha uint8) uint32 {
	r, g, bl := oklab.OklabToLinearSrgb(L, a, b)
	if r < 0 || r > 1 || g < 0 || g > 1 || bl < 0 || bl > 1 {
		// Chroma-preserving gamut projection at fixed lightness L.
		lo, hi := 0.0, 1.0
		for range 20 {
			mid := 0.5 * (lo + hi)
			tr, tg, tb := oklab.OklabToLinearSrgb(L, a*mid, b*mid)
			if tr >= 0 && tr <= 1 && tg >= 0 && tg <= 1 && tb >= 0 && tb <= 1 {
				lo = mid
			} else {
				hi = mid
			}
		}
		r, g, bl = oklab.OklabToLinearSrgb(L, a*lo, b*lo)
	}
	ru := oklab.SrgbU8(oklab.LinearToSrgb(r))
	gu := oklab.SrgbU8(oklab.LinearToSrgb(g))
	bu := oklab.SrgbU8(oklab.LinearToSrgb(bl))
	return (uint32(ru) << 24) | (uint32(gu) << 16) | (uint32(bu) << 8) | uint32(alpha)
}
