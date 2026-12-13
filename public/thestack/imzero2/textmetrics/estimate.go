package textmetrics

// The house estimate: what a width is taken to be where no measurer can
// say. It is a choice of last resort and it is the only answer in a test
// that installs nothing, so it is kept deterministic and simple.

// GlyphWidthRatio is the estimate of a glyph's advance as a fraction of the
// font size, for the proportional UI face at Latin text. It runs wide for
// most lower-case text and is close for the monospace face.
const GlyphWidthRatio = 0.62

// Estimate is the estimated width of s at size: GlyphWidthRatio of the size
// for a rune, a full em for an East Asian wide one. It counts runes, not
// bytes, and knows nothing of kerning, ligatures or the face.
func Estimate(s string, size float32) float32 {
	var w float32
	for _, r := range s {
		w += EstimateRune(r, size)
	}
	return w
}

// EstimateRune is Estimate for one rune.
func EstimateRune(r rune, size float32) float32 {
	if isWideRune(r) {
		return size
	}
	return size * GlyphWidthRatio
}

// estimateFont is the house estimate of a face's measures.
func estimateFont(f Font) FontMetrics {
	return FontMetrics{
		Ascent:     0.93 * f.Size,
		Descent:    0.27 * f.Size,
		LineHeight: 1.2 * f.Size,
		XHeight:    0.52 * f.Size,
		CapHeight:  0.71 * f.Size,
	}
}

// wideRuneRanges are the East Asian Wide and Fullwidth blocks, charged a
// full em because those glyphs are about twice the Latin average
// GlyphWidthRatio describes.
//
// It is an abridged table kept local rather than a dependency on a width
// package: the blocks below are where the one-em error bites, and the
// result is an estimate either way. Ambiguous-width runes are treated as
// narrow, which is the right default outside an East Asian locale.
var wideRuneRanges = [...][2]rune{
	{0x1100, 0x115F},   // Hangul Jamo initials
	{0x2E80, 0x303E},   // CJK radicals, Kangxi, CJK symbols and punctuation
	{0x3041, 0x33FF},   // kana, Bopomofo, Hangul compatibility, CJK compat
	{0x3400, 0x4DBF},   // CJK unified ideographs extension A
	{0x4E00, 0x9FFF},   // CJK unified ideographs
	{0xA000, 0xA4CF},   // Yi syllables and radicals
	{0xAC00, 0xD7A3},   // Hangul syllables
	{0xF900, 0xFAFF},   // CJK compatibility ideographs
	{0xFE30, 0xFE6F},   // CJK compatibility forms, small form variants
	{0xFF00, 0xFF60},   // fullwidth forms
	{0xFFE0, 0xFFE6},   // fullwidth signs
	{0x1F300, 0x1F64F}, // emoji
	{0x1F900, 0x1F9FF}, // supplemental emoji
	{0x20000, 0x3FFFD}, // CJK unified ideographs extension B and beyond
}

func isWideRune(r rune) bool {
	if r < wideRuneRanges[0][0] {
		return false // the fast path: all of Latin, Greek, Cyrillic, symbols
	}
	for _, rg := range wideRuneRanges {
		if r >= rg[0] && r <= rg[1] {
			return true
		}
	}
	return false
}
