package mdblocks

import (
	"strings"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// Where the keyboard goes when a sub-editor opens. A block that edits as
// text takes the caret itself (renderEditor); a sub-editor has several
// fields, so the caret's place in the block picks one of them: a table's
// cell, a fence's or a callout's body, an image's alt text or target. A
// field left without the focus would strand the person: the arrow that
// opened the block closed the field that had the keyboard.

const (
	codeBodyField    = 1
	calloutBodyField = 2
)

// fieldFocus is the field to focus on the next emit, by its place in
// [subState.fieldIds], and the caret in it in characters.
type fieldFocus struct {
	field, char int
	ok          bool
}

// focusAt asks for the field holding the byte offset at of the block's text
// to be focused on the next emit.
func (s *subState) focusAt(text string, at int) {
	head := len(firstLine(text)) + 1
	switch s.kind {
	case subKindTable:
		s.tbl.setFocus(s.tbl.cellAt(at))
	case subKindCode:
		s.focus = fieldFocus{field: codeBodyField, char: mdline.ByteToChar(s.codeBody, clampInt(at-head, 0, len(s.codeBody))), ok: true}
	case subKindCallout:
		s.focus = fieldFocus{field: calloutBodyField, ok: true}
		if at > 0 {
			s.focus.char = mdline.ByteToChar(s.calBody, len(s.calBody))
		}
	case subKindImage:
		first := s.imgAlt
		if s.imgWiki {
			first = s.imgTarget
		}
		s.focus = fieldFocus{ok: true}
		switch {
		case at <= 0:
		case !s.imgWiki && at > len("![")+len(s.imgAlt):
			s.focus.field, s.focus.char = 1, mdline.ByteToChar(s.imgTarget, len(s.imgTarget))
		default:
			s.focus.char = mdline.ByteToChar(first, len(first))
		}
	}
}

// cellAt is the cell holding the byte offset at of the loaded text, with
// the caret at its end, or at its start for the block's first byte. The
// delimiter row belongs to the header.
func (t *tableState) cellAt(at int) (r, col, char int) {
	if at <= 0 {
		return 0, 0, 0
	}
	line := 0
	for line < len(t.lines)-1 && at > len(t.lines[line]) {
		at -= len(t.lines[line]) + 1
		line++
	}
	for i, src := range t.src {
		if src == line {
			r = i
		}
	}
	text := t.lines[line]
	lead := len(text) - len(strings.TrimLeft(text, " \t"))
	if strings.HasPrefix(text[lead:], "|") {
		lead++
	}
	for i := lead; i < min(at, len(text)); i++ {
		switch {
		case text[i] == '\\' && i+1 < len(text) && text[i+1] == '|':
			i++
		case text[i] == '|':
			col++
		}
	}
	return r, min(col, t.cols()-1), -1
}

// focusedField is the sub-editor's field that had the keyboard last frame.
func (s *subState) focusedField() (id uint64, ok bool) {
	for _, id = range s.fieldIds() {
		if id != 0 && responseOf(id).HasFocus() {
			return id, true
		}
	}
	return 0, false
}

// withFocus gives te, the sub-editor's field number i, the focus asked for.
func (s *subState) withFocus(te c.TextEditFluid, i int) c.TextEditFluid {
	if !s.focus.ok || s.focus.field != i {
		return te
	}
	ch := s.focus.char
	s.focus = fieldFocus{}
	return te.SetCursor(c.PackCursorRange(ch, ch), true)
}
