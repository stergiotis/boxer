package implot

import (
	"strings"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
)

// Text-width estimation — the lane's shared answer to "how wide will this
// label be", for layout decisions that have to be made synchronously.
//
// Estimation is a choice, not the only option. Real measurement exists:
// `bindings.MeasureText` writes a width into a Go-side databinding that Sync
// populates, so the value arrives one frame after the call — `widgets/
// colorscale` drives it that way, seeding its cache with an estimate on the
// first frame and re-running its layout once the real widths land. What
// ADR-0149 §SD6 defers is a fetcher inside *this* package for its own tick and
// legend sizing, not the channel itself.
//
// So: reach for the estimate when a few percent of error is invisible (a
// gutter, a tooltip box, deciding whether a label fits its bar), and for
// MeasureText when a layout has to be exact. What this file exists to stop is
// every widget inventing its own ratio — label fitting that disagrees between
// two charts in the same pane reads as a bug.

// GlyphWidthRatio is the house estimate of a glyph's advance as a fraction of
// the font size, for the proportional UI font at Latin text. It is also close
// enough for the monospace face, whose digits this package's tick labels are.
const GlyphWidthRatio = pointlabel.GlyphWidthRatio

// EstimateTextWidth estimates the rendered width of s at fontSize, in the
// canvas pixels every Paint* opcode takes.
//
// It counts runes, not bytes. Charging a multi-byte glyph once per byte
// overstates every non-ASCII label by its encoding length — a three-byte CJK
// glyph billed at 1.86 em against a true advance near 1.0 — which is how a
// widget ends up hiding labels that would have fit.
//
// Kerning, ligatures and font fallback are not modelled, so treat the result
// as a budget rather than a measurement.
//
// The arithmetic is pointlabel.TextWidth: the label layout sizes its boxes
// with the same estimate, and a package that cannot import this one — it
// would be a cycle, or a tier this package is not in — takes it from there.
func EstimateTextWidth(s string, fontSize float32) float32 {
	return pointlabel.TextWidth(s, fontSize)
}

// EstimateRuneWidth is EstimateTextWidth for one rune — the form an elision
// loop wants, so it can walk a string without building a candidate per step.
func EstimateRuneWidth(r rune, fontSize float32) float32 {
	return pointlabel.RuneWidth(r, fontSize)
}

// Elide shortens s to fit availPx at fontSize, appending an ellipsis, or
// returns "" when not even the ellipsis and one glyph would fit — a
// one-glyph label is noise, not information.
//
// It lives here, beside the estimate, because it is the same decision: the
// string it returns fits the space it was cut for only because it was
// budgeted with the estimate the caller sized the space with. Two widgets
// eliding by different rules is the disagreement this file exists to stop.
//
// The budget is pixels rather than characters, which a character budget
// cannot approximate: it charges a CJK glyph the same as an "l", and those
// labels then overflow the box they were cut to fit.
//
// Not every widget wants this — a bar chart that drops a label it cannot fit
// is making a different, equally reasonable call. This is for the ones that
// would rather show a prefix.
func Elide(s string, availPx float32, fontSize float32) string {
	if EstimateTextWidth(s, fontSize) <= availPx {
		return s
	}
	budget := availPx - EstimateRuneWidth('…', fontSize)
	used, cut := float32(0), 0
	for i, r := range s {
		w := EstimateRuneWidth(r, fontSize)
		if used+w > budget {
			break
		}
		used, cut = used+w, i+utf8.RuneLen(r)
	}
	if cut == 0 {
		return "" // not even one glyph beside the ellipsis
	}
	return s[:cut] + "…"
}

// Wrap breaks s into lines that each fit availPx at fontSize: at spaces where
// it can, inside a word where it must. Newlines in s are honoured as hard
// breaks, so a two-paragraph string never comes back joined.
//
// It is Elide's other half, and lives beside it for the same reason: the lines
// fit the box they were broken for only because they were budgeted with the
// estimate the caller sized the box with. Wrapping by character count instead
// puts a CJK line at twice the width of the Latin line beside it.
//
// A word wider than a whole line starts on a fresh line and is broken at rune
// boundaries — CSS's overflow-wrap: break-word, and what makes it terminate on
// text with no spaces in it at all. A returned line is never empty, so a single
// rune wider than availPx still gets a line of its own and overflows it; that is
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
	spaceW := EstimateRuneWidth(' ', fontSize)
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
			for _, r := range word {
				rw := EstimateRuneWidth(r, fontSize)
				if curW > 0 && curW+rw > availPx {
					flush()
				}
				cur.WriteRune(r)
				curW += rw
			}
		}
		if cur.Len() > 0 {
			flush()
		}
	}
	return
}
