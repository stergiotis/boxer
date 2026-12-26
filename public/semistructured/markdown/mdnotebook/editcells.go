package mdnotebook

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
)

// CellSpec is a cell as a programme states one, for [InsertCell] and
// [ReplaceCell]. It is written as [Writer] writes it, so a statement cannot
// close its own fence and a name the text cannot hold is refused.
type CellSpec struct {
	// Kind is [CellKindProse], [CellKindRecord] or [CellKindPresentation].
	// A media cell is written as prose: the line that embeds its file.
	Kind CellKindE
	// Text is a prose cell's markdown, as [Writer.Markdown] takes it, or
	// the statement of a record or of a presentation cell.
	Text string
	// Name is a record's name in SQL.
	Name string
	// Renderer is a presentation cell's renderer.
	Renderer string
}

// cellText is spec as the text of one cell, ending in a line break.
func cellText(spec CellSpec) (text []byte, err error) {
	var w Writer
	if strings.TrimSpace(spec.Text) == "" {
		return nil, eh.Errorf("a cell needs text: a prose cell its markdown, a record or a presentation cell its statement")
	}
	switch spec.Kind {
	case CellKindProse:
		w.Markdown(spec.Text)
	case CellKindRecord:
		w.Record(spec.Name, spec.Text)
	case CellKindPresentation:
		w.Cell(spec.Renderer, spec.Text)
	default:
		return nil, eh.Errorf("a cell that is written is prose, a record or a presentation cell") //boxer:lint disable=CS013 reason="the refusal reaches a caller as text; the kind it was given is the caller's own argument"
	}
	return w.Bytes(), w.Err()
}

// InsertCell is nb's text with the cell spec states written before cell at;
// an at of len(nb.Cells) writes it after the last. Every other cell keeps
// its bytes.
//
// What is written need not come back as one cell of its own. Prose written
// beside a prose cell reads as one cell with it, since a prose cell is
// everything between two of the others (ADR-0371 §SD1), and markdown that
// spells a cell holds that cell. A caller that goes on to address cells by
// index reads the text again.
func InsertCell(nb *Notebook, at int, spec CellSpec) (text []byte, err error) {
	if at < 0 || at > len(nb.Cells) {
		return nil, cellRangeError(nb, at, true)
	}
	cell, err := cellText(spec)
	if err != nil {
		return nil, err
	}
	off := len(nb.Src)
	if at < len(nb.Cells) {
		off = nb.Cells[at].Start
	}
	return splice(nb.Src, off, off, cell), nil
}

// ReplaceCell is nb's text with cell i written anew from spec; the cells
// around it keep their bytes, and a record that stays one keeps the blank
// lines it has above its id. A record's id is part of its cell, so
// replacing a record by a record of another name renames it, and what read
// it by the old name no longer does.
func ReplaceCell(nb *Notebook, i int, spec CellSpec) (text []byte, err error) {
	if i < 0 || i >= len(nb.Cells) {
		return nil, cellRangeError(nb, i, false)
	}
	cell, err := cellText(spec)
	if err != nil {
		return nil, err
	}
	if was := &nb.Cells[i]; was.Kind == CellKindRecord && spec.Kind == CellKindRecord {
		cell = spaceAboveId(cell, blankAboveId(nb.Src[was.Start:was.Stop]))
	}
	return splice(nb.Src, nb.Cells[i].Start, nb.Cells[i].Stop, cell), nil
}

// blankAboveId counts the blank lines between a record's fence and the line of
// its id, its last.
func blankAboveId(record []byte) (n int) {
	lines := strings.Split(strings.TrimRight(string(record), " \t\r\n"), "\n")
	for i := len(lines) - 2; i >= 0 && strings.TrimSpace(lines[i]) == ""; i-- {
		n++
	}
	return
}

// spaceAboveId is a record as [Writer] writes it, its id on the line after the
// fence, with n blank lines between the two.
func spaceAboveId(record []byte, n int) (out []byte) {
	at := strings.LastIndex(string(record), "\n^")
	if n == 0 || at < 0 {
		return record
	}
	return []byte(string(record[:at]) + strings.Repeat("\n", n) + string(record[at:]))
}

// RemoveCell is nb's text without cell i. A record is removed with its id;
// what read it is left as it is, and reads nothing.
func RemoveCell(nb *Notebook, i int) (text []byte, err error) {
	if i < 0 || i >= len(nb.Cells) {
		return nil, cellRangeError(nb, i, false)
	}
	return splice(nb.Src, nb.Cells[i].Start, nb.Cells[i].Stop, nil), nil
}

// ReplaceSpan is nb's text with cells from up to, not with, to replaced by
// text as it is, nothing for a removal: how cells that were taken out of a
// text, or changed in it, are put back ([Notebook.Text] is their text).
// from and to alike write text before that cell.
func ReplaceSpan(nb *Notebook, from int, to int, text []byte) (out []byte, err error) {
	if from < 0 || from > to || to > len(nb.Cells) {
		return nil, cellRangeError(nb, from, true)
	}
	start := len(nb.Src)
	if from < len(nb.Cells) {
		start = nb.Cells[from].Start
	}
	stop := start
	if to > from {
		stop = nb.Cells[to-1].Stop
	}
	return splice(nb.Src, start, stop, text), nil
}

func cellRangeError(nb *Notebook, i int, insert bool) (err error) {
	n := len(nb.Cells)
	if n == 0 && !insert {
		return eh.Errorf("the notebook has no cell") //boxer:lint disable=CS013 reason="the refusal reaches a caller as text"
	}
	last := n - 1
	if insert {
		last = n
	}
	return eh.Errorf("no cell %s: the notebook's cells are 0 to %s", strconv.Itoa(i), strconv.Itoa(last)) //boxer:lint disable=CS013 reason="the refusal reaches a caller as text; the index and the range are what it acts on"
}

// splice is src with [from, to) replaced by cell, which is nil for a
// removal, with one blank line between what is written and its neighbours
// and none left at either end of the text: what [Writer] keeps between two
// blocks. The frontmatter block is a neighbour like any other.
func splice(src []byte, from int, to int, cell []byte) (out []byte) {
	head := strings.TrimRight(string(src[:from]), " \t\r\n")
	tail := string(src[to:])
	// Drop leading blank (whitespace-only) lines while preserving indentation
	// on the first non-blank line.
	for len(tail) > 0 {
		nl := strings.IndexByte(tail, '\n')
		var line string
		if nl < 0 {
			line = tail
		} else {
			line = tail[:nl]
		}
		if strings.Trim(line, " \t\r") != "" {
			break
		}
		if nl < 0 {
			tail = ""
			break
		}
		tail = tail[nl+1:]
	}
	tail = strings.TrimRight(tail, " \t\r\n")
	mid := strings.Trim(string(cell), "\n")
	var b strings.Builder
	b.Grow(len(head) + len(mid) + len(tail) + 4)
	b.WriteString(head)
	for _, part := range []string{mid, tail} {
		part = strings.TrimRight(part, " \t\r\n")
		if part == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(part)
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	return []byte(b.String())
}
