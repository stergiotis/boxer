package textmetrics

import (
	"cmp"
	"slices"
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
// edge at which the cluster that holds it begins, which is its right edge in
// a right-to-left run. Offsets outside the text clamp.
func (inst *Line) PositionToAdvance(pos int) float32 {
	pos = max(pos, 0)
	for i := range inst.Clusters {
		c := &inst.Clusters[i]
		if pos >= c.Start && pos < c.End {
			if inst.clusterIsRTL(i) {
				return c.X + c.Advance
			}
			return c.X
		}
	}
	if pos == 0 {
		return 0
	}
	for i := range inst.Clusters {
		if c := &inst.Clusters[i]; c.End == len(inst.Text) && inst.clusterIsRTL(i) {
			return c.X
		} else if c.End == len(inst.Text) {
			return c.X + c.Advance
		}
	}
	return inst.Width
}

// endsAtLeft reports whether the text ends at the line's left edge: it begins
// with a right-to-left run that is drawn rightmost.
func (inst *Line) endsAtLeft() bool {
	n := len(inst.Clusters)
	return n > 0 && inst.Clusters[n-1].Start == 0 && inst.clusterIsRTL(n-1)
}

// clusterIsRTL reports whether cluster i belongs to a right-to-left visual run
// (logically adjacent clusters have Start decreasing as visual index increases).
func (inst *Line) clusterIsRTL(i int) bool {
	c := &inst.Clusters[i]
	if i+1 < len(inst.Clusters) && inst.Clusters[i+1].End == c.Start {
		return true
	}
	if i > 0 && inst.Clusters[i-1].Start == c.End {
		return true
	}
	return false
}

// AdvanceToPosition is the byte offset of the cluster boundary nearest to
// the advance adv: where a caret goes for a pointer at that distance.
// Advances outside the line clamp to its ends.
func (inst *Line) AdvanceToPosition(adv float32) int {
	n := len(inst.Clusters)
	if n == 0 {
		return 0
	}
	for i := range inst.Clusters {
		c := &inst.Clusters[i]
		if adv < c.X+c.Advance {
			leftHalf := adv < c.X+c.Advance/2
			if inst.clusterIsRTL(i) {
				if leftHalf {
					return c.End
				}
				return c.Start
			}
			if leftHalf {
				return c.Start
			}
			return c.End
		}
	}
	if inst.endsAtLeft() {
		return 0
	}
	return len(inst.Text)
}

// Fit is the largest byte offset, on a cluster boundary, up to which the
// line fits in avail: Text[:Fit(avail)] is what can be shown.
func (inst *Line) Fit(avail float32) int {
	monotone := true
	for i := 1; i < len(inst.Clusters); i++ {
		if inst.Clusters[i].Start < inst.Clusters[i-1].Start {
			monotone = false
			break
		}
	}
	if monotone {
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
	// RTL or bidi line: walk clusters in logical order (ascending Start)
	// and accumulate their advances so Text[:end] is the longest logical
	// prefix whose clusters fit in avail.
	logical := make([]Cluster, len(inst.Clusters))
	copy(logical, inst.Clusters)
	slices.SortFunc(logical, func(a, b Cluster) int {
		return cmp.Compare(a.Start, b.Start)
	})
	var sum float32
	end := 0
	for i := range logical {
		c := &logical[i]
		sum += c.Advance
		if sum > avail {
			break
		}
		end = max(end, c.End)
	}
	return end
}

// estimateLine fills into for text by the house estimate: a cluster per
// rune. Invalid UTF-8 bytes advance by 1 byte rather than utf8.RuneLen(RuneError).
func estimateLine(text string, f Font, into *Line) {
	into.Text, into.Exact = text, false
	into.Clusters = into.Clusters[:0]
	var x float32
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		w := EstimateRune(r, f.Size)
		into.Clusters = append(into.Clusters, Cluster{Start: i, End: i + size, X: x, Advance: w})
		x += w
		i += size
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
// marks or a ligature. A text containing line breaks is elided on its first
// line.
func Elide(text string, avail float32, f Font) string {
	first, _, hasNL := strings.Cut(text, "\n")
	if !hasNL && Width(text, f) <= avail {
		return text
	}
	var l Line
	Shape(first, f, &l)
	end := l.Fit(avail - Width(Ellipsis, f))
	// The cut text is shaped again with its ellipsis: the pair at the cut
	// can kern, and a prefix is not always as wide as it was in the whole.
	for end > 0 {
		s := first[:end] + Ellipsis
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
