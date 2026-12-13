package pointlabel

import "github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"

// The width a label's box is given. The layout takes sizes, not texts, so a
// caller has to bring a width; this is where it gets one for a label drawn
// in the proportional face, and implot exports the same figure as
// EstimateTextWidth, beside the elision and wrapping built on it.

// GlyphWidthRatio is the house estimate of a glyph's advance as a fraction of
// the font size, for the proportional UI font at Latin text; close enough
// for the monospace face too.
const GlyphWidthRatio = textmetrics.GlyphWidthRatio

// TextWidth is the width of s drawn in the proportional face at fontSize,
// in canvas pixels: the width the host will draw where the host's faces are
// known to this process, and the house estimate where they are not (package
// textmetrics, ADR-0419). A label drawn in the monospace face is measured
// with textmetrics.Width and textmetrics.Monospace instead.
func TextWidth(s string, fontSize float32) float32 {
	return textmetrics.Width(s, textmetrics.Proportional(fontSize))
}

// RuneWidth is the house estimate of one rune's width: GlyphWidthRatio of
// the font size, a full em for an East Asian wide rune. It is an estimate
// on every host, since a rune's width in a text depends on its neighbours.
func RuneWidth(r rune, fontSize float32) float32 {
	return textmetrics.EstimateRune(r, fontSize)
}
