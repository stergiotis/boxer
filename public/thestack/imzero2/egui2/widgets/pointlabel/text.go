package pointlabel

// The width a label's box is given. The layout takes sizes, not texts, so a
// caller has to bring a width; this is the estimate the house sizes text
// with where it cannot wait a frame for a measurement, and implot exports
// the same arithmetic as EstimateTextWidth, beside the reasoning for
// estimating at all and the elision and wrapping built on it.

// GlyphWidthRatio is the house estimate of a glyph's advance as a fraction of
// the font size, for the proportional UI font at Latin text; close enough
// for the monospace face too.
const GlyphWidthRatio = 0.62

// TextWidth estimates the rendered width of s at fontSize, in canvas pixels.
// It counts runes, not bytes, and charges an East Asian wide glyph a full
// em. Kerning, ligatures and font fallback are not modelled: the result is
// a budget, not a measurement.
func TextWidth(s string, fontSize float32) float32 {
	var w float32
	for _, r := range s {
		w += RuneWidth(r, fontSize)
	}
	return w
}

// RuneWidth is TextWidth for one rune.
func RuneWidth(r rune, fontSize float32) float32 {
	if isWideRune(r) {
		return fontSize
	}
	return fontSize * GlyphWidthRatio
}

// wideRuneRanges are the East Asian Wide and Fullwidth blocks, charged a full
// em because those glyphs really are about twice the Latin average GlyphWidthRatio
// describes.
//
// It is an abridged table kept local rather than a dependency on a width
// package: the blocks below are where the one-em error actually bites, and the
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
