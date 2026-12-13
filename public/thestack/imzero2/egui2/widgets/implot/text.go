package implot

import (
	"strings"

	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// Text widths — the lane's shared answer to "how wide will this label be",
// for layout decisions that have to be made within the frame.
//
// The figures come from package textmetrics (ADR-0419). Where the launcher
// has told this process which font files the host draws in, a width is the
// one the host will draw, kerning and ligatures included. Where it has not —
// a unit test, a host whose faces are built into its client — a width is
// the house estimate, 0.62 em a glyph. The functions here keep "Estimate"
// in their names from when that was all they did.
//
// They measure the proportional face. A text drawn with Monospace() is
// measured with monoTextWidth, or outside this package with
// textmetrics.Width and textmetrics.Monospace: the two faces differ by
// several percent on digits, which is what tick labels are.
//
// `bindings.MeasureText` remains for what this cannot answer: a text the
// host draws in a face built into it, sized a frame late.
//
// What this file exists to stop is every widget inventing its own ratio —
// label fitting that disagrees between two charts in the same pane reads as
// a bug.

// GlyphWidthRatio is the house estimate of a glyph's advance as a fraction of
// the font size, for the proportional UI font at Latin text. It is also close
// enough for the monospace face.
const GlyphWidthRatio = textmetrics.GlyphWidthRatio

// EstimateTextWidth is the rendered width of s in the proportional face at
// fontSize, in the canvas pixels every Paint* opcode takes: measured where
// the host's faces are known, estimated otherwise.
//
// The estimate counts runes, not bytes. Charging a multi-byte glyph once per
// byte overstates every non-ASCII label by its encoding length — a three-byte
// CJK glyph billed at 1.86 em against a true advance near 1.0 — which is how
// a widget ends up hiding labels that would have fit.
//
// It is pointlabel.TextWidth: the label layout sizes its boxes with the same
// figure.
func EstimateTextWidth(s string, fontSize float32) float32 {
	return textmetrics.Width(s, textmetrics.Proportional(fontSize))
}

// monoTextWidth is EstimateTextWidth for a text drawn with Monospace().
func monoTextWidth(s string, fontSize float32) float32 {
	return textmetrics.Width(s, textmetrics.Monospace(fontSize))
}

// EstimateRuneWidth is the house estimate of one rune's width. It is an
// estimate on every host: a rune's width in a text depends on its
// neighbours, so a loop that sums it does not arrive at EstimateTextWidth.
// Cut and wrap with Elide and Wrap, which measure what they return.
func EstimateRuneWidth(r rune, fontSize float32) float32 {
	return textmetrics.EstimateRune(r, fontSize)
}

// Elide shortens s to fit availPx at fontSize in the proportional face,
// appending an ellipsis, or returns "" when not even the ellipsis and one
// glyph would fit — a one-glyph label is noise, not information.
//
// It lives here, beside the width, because it is the same decision: the
// string it returns fits the space it was cut for only because it was
// measured the way the caller sized the space. Two widgets eliding by
// different rules is the disagreement this file exists to stop.
//
// The budget is pixels rather than characters, which a character budget
// cannot approximate: it charges a CJK glyph the same as an "l", and those
// labels then overflow the box they were cut to fit. The cut falls between
// clusters, so a letter keeps its marks and a ligature stays whole.
//
// Not every widget wants this — a bar chart that drops a label it cannot fit
// is making a different, equally reasonable call. This is for the ones that
// would rather show a prefix.
func Elide(s string, availPx float32, fontSize float32) string {
	return textmetrics.Elide(s, availPx, textmetrics.Proportional(fontSize))
}

// Wrap breaks s into lines that each fit availPx at fontSize: at spaces where
// it can, inside a word where it must. Newlines in s are honoured as hard
// breaks, so a two-paragraph string never comes back joined.
//
// It is Elide's other half, and lives beside it for the same reason: the lines
// fit the box they were broken for only because they were measured the way
// the caller sized the box. Wrapping by character count instead
// puts a CJK line at twice the width of the Latin line beside it.
//
// A word wider than a whole line starts on a fresh line and is broken at
// cluster boundaries — CSS's overflow-wrap: break-word, and what makes it terminate on
// text with no spaces in it at all. A returned line is never empty, so a single
// cluster wider than availPx still gets a line of its own and overflows it; that is
// the one case where the fit guarantee does not hold. availPx <= 0 and an empty
// s return nothing.
//
// Runs of spaces inside a paragraph are collapsed to one, which is what a
// caller wrapping a label wants and a caller wrapping preformatted text does
// not.
func Wrap(s string, availPx float32, fontSize float32) (lines []string) {
	if s == "" || availPx <= 0 {
		return
	}
	spaceW := EstimateTextWidth(" ", fontSize)
	var shaped textmetrics.Line
	for _, para := range strings.Split(s, "\n") {
		var cur strings.Builder
		var curW float32
		flush := func() {
			lines = append(lines, cur.String())
			cur.Reset()
			curW = 0
		}
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "") // a blank line in s stays a blank line
			continue
		}
		for _, word := range words {
			if w := EstimateTextWidth(word, fontSize); w <= availPx {
				if curW > 0 && curW+spaceW+w > availPx {
					flush()
				}
				if curW > 0 {
					cur.WriteByte(' ')
					curW += spaceW
				}
				cur.WriteString(word)
				curW += w
				continue
			}
			// Wider than any line can hold: break inside it, from a fresh line.
			if curW > 0 {
				flush()
			}
			textmetrics.Shape(word, textmetrics.Proportional(fontSize), &shaped)
			for _, cl := range shaped.Clusters {
				if curW > 0 && curW+cl.Advance > availPx {
					flush()
				}
				cur.WriteString(word[cl.Start:cl.End])
				curW += cl.Advance
			}
		}
		if cur.Len() > 0 {
			flush()
		}
	}
	return
}
