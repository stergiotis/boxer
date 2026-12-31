package mdblocks

import (
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// What a host's menus and buttons ask of the editor. They are called between
// two renders, act on what the last one left, and hand the keyboard back to
// the text, which the click took it from. The source has changed when they
// return; the next Render does not report it.

// CanFormat says a text is open for [Editor.Format] to act on: a text block
// or a table's cell. CanSetHeading says a text block is.
func (e *Editor) CanFormat() bool {
	return e.editing && (e.sub.kind == subKindNone || e.sub.kind == subKindTable)
}

func (e *Editor) CanSetHeading() bool { return e.editing && e.sub.kind == subKindNone }

// Format wraps the selection in the open text in the markup name of
// [mdline.Wraps], or inserts a placeholder in it.
func (e *Editor) Format(name string) {
	w, ok := mdline.Wraps[name]
	if !ok || !e.CanFormat() {
		return
	}
	if e.sub.kind == subKindNone {
		lo, hi := c.UnpackCursorRange(e.bufCursor)
		e.now(func() { e.insert(mdline.WrapSnippet(e.buf, w, lo, hi)) })
		return
	}
	t := &e.sub.tbl
	r, col := t.focusR, t.focusC
	if r >= len(t.rows) || col >= t.cols() {
		return
	}
	cell := t.rows[r][col]
	lo, hi := c.UnpackCursorRange(t.field.cursor)
	snippet := mdline.WrapSnippet(cell, w, lo, hi)
	t.rows[r][col] = cell[:mdline.CharToByte(cell, lo)] + snippet + cell[mdline.CharToByte(cell, hi):]
	t.setFocus(r, col, lo+utf8.RuneCountInString(snippet))
	e.tableOp(func() bool { return true })
}

// SetHeading makes the caret's line a heading of level, or a paragraph for 0.
func (e *Editor) SetHeading(level int) {
	if !e.CanSetHeading() {
		return
	}
	e.now(func() { e.applyLine(mdline.SetHeading(e.buf, clampInt(e.caret-e.bufStart, 0, len(e.buf)), level)) })
}

// now runs an edit of the open text on the source itself rather than through
// the widget, whose caret a click elsewhere has unfocused.
func (e *Editor) now(edit func()) {
	batch := e.keyBatch
	e.keyBatch = true
	edit()
	e.keyBatch = batch
	e.pendingFocus = true
}

// InsertBlock puts a block below the open or the selected one, or at the end
// of the document, and opens it.
func (e *Editor) InsertBlock(t mdline.BlockType) {
	at := len(e.src)
	switch {
	case e.selMode:
		_, b := e.selRange()
		at = e.blocks[b].stop
	case e.editing:
		at = e.caret
		if f := blockAt(e.blocks, e.caret); f >= 0 {
			at = e.blocks[f].stop
		}
	}
	lo, hi, ins, head := mdline.InsertBlock(e.src, at, t.Text)
	e.splice(lo, e.src[lo:hi], ins, lo+head+t.Caret, true)
	e.FocusAt(lo + head + t.Caret)
}
