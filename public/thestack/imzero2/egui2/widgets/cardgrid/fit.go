package cardgrid

import (
	"strings"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// What a card draws of a text is decided here, against the width the host
// draws it at (package textmetrics): a text that fits is drawn whole, one
// that does not ends in an ellipsis and is shown whole on hover.

// fitSlack keeps a line that is as wide as its slot from being broken again
// by the host's rounding.
const fitSlack float32 = 0.5

// fitCacheMax bounds the memo of [State]; past it the memo starts over.
const fitCacheMax = 1024

type fitKey struct {
	text  string
	avail float32
	size  float32
	lines int
}

type fitted struct {
	text string
	cut  bool
}

// bodyFont and smallFont are the two fonts a card's text is set in.
func bodyFont() textmetrics.Font {
	return textmetrics.Proportional(styletokens.ScaledPt(styletokens.BodyPt, styletokens.ActiveDensity()))
}

func smallFont() textmetrics.Font {
	return textmetrics.Proportional(styletokens.ScaledPt(styletokens.CaptionPt, styletokens.ActiveDensity()))
}

// fitLines breaks text into at most maxLines lines of avail, a further line
// where the text has a line break, and ends the last one with an ellipsis
// when text is left over. The breaks are in the result, so the host draws
// the lines counted here. A frame asks for the same texts as the last one,
// so the answer is remembered.
func (inst *State) fitLines(text string, avail float32, f textmetrics.Font, maxLines int) (out string, cut bool) {
	if text == "" || maxLines < 1 {
		return "", text != ""
	}
	k := fitKey{text: text, avail: avail, size: f.Size, lines: maxLines}
	if v, ok := inst.fit[k]; ok {
		return v.text, v.cut
	}
	out, cut = breakLines(text, avail, f, maxLines)
	if inst.fit == nil || len(inst.fit) >= fitCacheMax {
		inst.fit = make(map[fitKey]fitted, 64)
	}
	inst.fit[k] = fitted{text: out, cut: cut}
	return
}

func breakLines(text string, avail float32, f textmetrics.Font, maxLines int) (out string, cut bool) {
	// What the lines cannot hold however narrow its letters are is not
	// shaped.
	text, cut = displayCut(text, maxLines*(int(6*avail/f.Size)+8))
	avail -= fitSlack
	var b strings.Builder
	var l textmetrics.Line
	for n := 1; ; n++ {
		para, rest, more := strings.Cut(text, "\n")
		para = strings.TrimRight(para, " ")
		if textmetrics.Width(para, f) > avail {
			textmetrics.Shape(para, f, &l)
			end := breakAt(para, l.Fit(avail))
			rest = strings.TrimLeft(text[end:], " ")
			para, more = strings.TrimRight(para[:end], " "), true
		}
		if !more {
			b.WriteString(para)
			return b.String(), cut
		}
		if n == maxLines {
			if strings.TrimSpace(rest) == "" {
				b.WriteString(para)
				return b.String(), cut
			}
			// The line as it would run on, ended where the room does.
			line, _, _ := strings.Cut(text, "\n")
			if textmetrics.Width(line, f) <= avail {
				line += textmetrics.Ellipsis
			}
			line = strings.TrimSuffix(textmetrics.Elide(line, avail, f), textmetrics.Ellipsis)
			b.WriteString(strings.TrimRight(line, " "))
			b.WriteString(textmetrics.Ellipsis)
			return b.String(), true
		}
		b.WriteString(para)
		b.WriteByte('\n')
		text = rest
	}
}

// breakAt is where a line that has room for s[:fit] ends: after the last
// space, else after the last mark a path or an identifier breaks at, else
// where the room does — at least one rune in, so breaking always advances.
func breakAt(s string, fit int) (end int) {
	if fit >= len(s) {
		return len(s)
	}
	if s[fit] == ' ' {
		return fit
	}
	if i := strings.LastIndexByte(s[:fit], ' '); i > 0 {
		return i + 1
	}
	if i := strings.LastIndexAny(s[:fit], "/\\-_.,:;"); i > 0 {
		return i + 1
	}
	if fit <= 0 {
		_, size := utf8.DecodeRuneInString(s)
		return size
	}
	return fit
}

// moreFacts is what "+k more" stands for, a line each, for its hover: the
// facts lo..hi of the model and how many the host left out before them.
func (inst *Model) moreFacts(lo, hi int, hidden int32) (s string) {
	var b strings.Builder
	for k := lo; k < hi; k++ {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(inst.FactLabel[k])
		b.WriteString(": ")
		b.WriteString(inst.FactValue[k])
	}
	if hidden > 0 {
		if b.Len() > 0 {
			b.WriteString("\nand ")
		}
		b.WriteString(countOf(int(hidden), "further value", "further values"))
	}
	return b.String()
}
