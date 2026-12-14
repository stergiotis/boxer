// Package linediff computes the line diff of two texts and draws it: what
// a revision of a document changed, as a person reviews it. [Diff] is a
// pure function and may run on any goroutine; [New] is a fluid widget
// (ADR-0267) without an id, which draws labels and reads nothing back.
//
// The diff is by whole lines, over a longest common subsequence, with the
// unchanged runs between two changes cut to a gap. Added and removed lines
// carry a sign as well as a tone, since colour is never the only channel.
package linediff

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// OpE is a line's part in a diff.
type OpE uint8

const (
	// OpSame is a line both texts hold.
	OpSame OpE = iota
	// OpAdd is a line of the new text alone.
	OpAdd
	// OpDel is a line of the old text alone.
	OpDel
	// OpGap stands for unchanged lines left out between two hunks.
	OpGap
)

// Line is one line of a diff. A gap has no text.
type Line struct {
	Op   OpE
	Text string
}

// maxCells bounds the LCS table; past it the diff is the old text removed
// and the new one added, which is still correct, only coarse.
const maxCells = 4_000_000

// Context is the unchanged lines kept around a change.
const Context = 2

// DefaultMaxShown bounds the lines a diff draws when its caller sets no
// bound; the rest is counted.
const DefaultMaxShown = 400

// Diff is the line diff of old against new, with unchanged runs longer
// than [Context] on either side of a change cut to a gap. Time and memory
// grow with the product of the two texts' changed middles in lines, up to
// a table of four million cells; past that the middle is reported as
// removed and added whole.
func Diff(old string, new string) (out []Line) {
	a, b := splitLines(old), splitLines(new)
	// Common head and tail are cheap and keep the table small.
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	full := make([]Line, 0, len(a)+len(b))
	for _, l := range a[:p] {
		full = append(full, Line{Op: OpSame, Text: l})
	}
	full = append(full, lcs(a[p:len(a)-s], b[p:len(b)-s])...)
	for _, l := range a[len(a)-s:] {
		full = append(full, Line{Op: OpSame, Text: l})
	}
	return withContext(full)
}

// Counts are the added and removed lines of a diff.
func Counts(d []Line) (added int, removed int) {
	for _, l := range d {
		switch l.Op {
		case OpAdd:
			added++
		case OpDel:
			removed++
		}
	}
	return
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func lcs(a []string, b []string) (out []Line) {
	if len(a)*len(b) > maxCells {
		for _, l := range a {
			out = append(out, Line{Op: OpDel, Text: l})
		}
		for _, l := range b {
			out = append(out, Line{Op: OpAdd, Text: l})
		}
		return
	}
	// t[i][j] is the LCS length of a[i:] and b[j:], flattened.
	w := len(b) + 1
	t := make([]int32, (len(a)+1)*w)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i*w+j] = t[(i+1)*w+j+1] + 1
			} else {
				t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, Line{Op: OpSame, Text: a[i]})
			i++
			j++
		case t[(i+1)*w+j] >= t[i*w+j+1]:
			out = append(out, Line{Op: OpDel, Text: a[i]})
			i++
		default:
			out = append(out, Line{Op: OpAdd, Text: b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, Line{Op: OpDel, Text: a[i]})
	}
	for ; j < len(b); j++ {
		out = append(out, Line{Op: OpAdd, Text: b[j]})
	}
	return
}

// withContext keeps Context unchanged lines on either side of each change
// and replaces the rest of an unchanged run with one gap.
func withContext(full []Line) (out []Line) {
	near := make([]bool, len(full))
	for i, l := range full {
		if l.Op == OpSame {
			continue
		}
		for k := max(0, i-Context); k <= min(len(full)-1, i+Context); k++ {
			near[k] = true
		}
	}
	for i, l := range full {
		switch {
		case near[i]:
			out = append(out, l)
		case len(out) == 0 || out[len(out)-1].Op != OpGap:
			out = append(out, Line{Op: OpGap})
		}
	}
	return
}

// Fluid is one diff, built by New and drawn by Send.
type Fluid struct {
	lines []Line
	max   int
}

// New starts the drawing of a diff [Diff] computed.
func New(lines []Line) Fluid { return Fluid{lines: lines, max: DefaultMaxShown} }

// MaxShown bounds the lines drawn; what is left is counted in a last line.
func (inst Fluid) MaxShown(n int) Fluid { inst.max = n; return inst }

// Send draws the diff in the current ui as monospace lines: added and
// removed in their tones with a sign, unchanged ones weak.
func (inst Fluid) Send() {
	add := color.Hex(styletokens.SuccessDefault.AsHex())
	del := color.Hex(styletokens.ErrorDefault.AsHex())
	for i, l := range inst.lines {
		if inst.max > 0 && i == inst.max {
			more := len(inst.lines) - inst.max
			noun := " more lines"
			if more == 1 {
				noun = " more line"
			}
			for rt := range c.RichTextLabel("… " + strconv.Itoa(more) + noun) {
				rt.Weak()
			}
			return
		}
		switch l.Op {
		case OpAdd:
			for rt := range c.RichTextLabelColored(add, color.Transparent, "+ "+l.Text) {
				rt.Monospace()
			}
		case OpDel:
			for rt := range c.RichTextLabelColored(del, color.Transparent, "- "+l.Text) {
				rt.Monospace()
			}
		case OpGap:
			for rt := range c.RichTextLabel("  …") {
				rt.Monospace().Weak()
			}
		default:
			for rt := range c.RichTextLabel("  " + l.Text) {
				rt.Monospace().Weak()
			}
		}
	}
}
