package textmetrics

import (
	"strings"
	"unicode/utf8"
)

// Line is one line of text laid out: its width, where each of its clusters
// lies, and the extent of its ink. It is the Go counterpart of the canvas's
// proposed ShapedText. All measures are points, from the text's start on
// its alphabetic baseline.
type Line struct {
	Text string
	// Width is the line's advance: where a text set after it would begin.
	Width float32
	// Clusters are the line's smallest units that can be told apart once
	// it is shaped, in the order they are drawn: a letter with its marks,
	// or the letters of a ligature together. A caret, a cut for an
	// ellipsis or a glyph set along a path falls on their boundaries.
	Clusters []Cluster
	// Ink is the box of what is painted, which is not the box of the
	// advance: a text beginning with a "j" or ending in an "f" reaches
	// outside it, and one without descenders ends above the font's descent.
	Ink Ink
	// Exact is false when the line was sized by the house estimate.
	Exact bool
}

// Cluster is one unit of a shaped line: the bytes Text[Start:End], drawn
// from X over Advance.
type Cluster struct {
	Start, End int
	X, Advance float32
}

// Ink is a painted box in the canvas's terms (actualBoundingBox*): each
// field is a distance from the text's start on its baseline, Left counted
// leftwards and Ascent upwards, so each is positive in the usual case and
// negative where the ink lies wholly on the other side.
type Ink struct {
	Left, Right     float32
	Ascent, Descent float32
}

// PositionToAdvance is the advance at which the byte offset pos falls: the
// start of the cluster that holds it. Offsets outside the text clamp.
func (inst *Line) PositionToAdvance(pos int) float32 {
	for i := range inst.Clusters {
		c := &inst.Clusters[i]
		if pos >= c.Start && pos < c.End {
			return c.X
		}
	}
	if pos <= 0 {
		return 0
	}
	return inst.Width
}

// AdvanceToPosition is the byte offset of the cluster boundary nearest to
// the advance adv: where a caret goes for a pointer at that distance.
// Advances outside the line clamp to its ends.
func (inst *Line) AdvanceToPosition(adv float32) int {
	for i := range inst.Clusters {
		c := &inst.Clusters[i]
		if adv < c.X+c.Advance {
			if adv < c.X+c.Advance/2 {
				return c.Start
			}
			return c.End
		}
	}
	return len(inst.Text)
}

// Fit is the largest byte offset, on a cluster boundary, up to which the
// line fits in avail: Text[:Fit(avail)] is what can be shown.
func (inst *Line) Fit(avail float32) int {
	end := 0
	for i := range inst.Clusters {
		c := &inst.Clusters[i]
		if c.X+c.Advance > avail {
			break
		}
		end = max(end, c.End)
	}
	return end
}

// estimateLine fills into for text by the house estimate: a cluster per
// rune.
func estimateLine(text string, f Font, into *Line) {
	into.Text, into.Exact = text, false
	into.Clusters = into.Clusters[:0]
	var x float32
	for i, r := range text {
		w := EstimateRune(r, f.Size)
		into.Clusters = append(into.Clusters, Cluster{Start: i, End: i + utf8.RuneLen(r), X: x, Advance: w})
		x += w
	}
	into.Width = x
	fm := estimateFont(f)
	into.Ink = Ink{Left: 0, Right: x, Ascent: fm.CapHeight, Descent: fm.Descent}
	if strings.TrimSpace(text) == "" {
		into.Ink = Ink{}
	}
}

// Ellipsis is what Elide ends a shortened text with.
const Ellipsis = "…"

// Elide shortens text to fit avail in f, ending it with an ellipsis, or
// returns "" when not even one cluster and the ellipsis would fit — a
// label of an ellipsis alone is noise. A text that fits is returned as it
// is. The cut falls between clusters, so it never splits a letter from its
// marks or a ligature.
func Elide(text string, avail float32, f Font) string {
	if Width(text, f) <= avail {
		return text
	}
	var l Line
	Shape(text, f, &l)
	end := l.Fit(avail - Width(Ellipsis, f))
	// The cut text is shaped again with its ellipsis: the pair at the cut
	// can kern, and a prefix is not always as wide as it was in the whole.
	for end > 0 {
		s := text[:end] + Ellipsis
		if Width(s, f) <= avail {
			return s
		}
		end = l.before(end)
	}
	return ""
}

// before is the cluster boundary before the byte offset end.
func (inst *Line) before(end int) int {
	b := 0
	for i := range inst.Clusters {
		if s := inst.Clusters[i].Start; s < end && s > b {
			b = s
		}
	}
	return b
}
