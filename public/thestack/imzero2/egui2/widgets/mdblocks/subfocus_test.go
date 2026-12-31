package mdblocks

import (
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// withFocus scripts the response of a focused field for the next frame.
func withFocus(id uint64) {
	c.CurrentApplicationState.StateManager.ScriptResponse(widgethandle.Make(id), c.HasFocusResponseFlags)
}

func TestCellAtFollowsTheSource(t *testing.T) {
	const text = "| a | b |\n| - | - |\n| x \\| y | 2 |\n| z | 10 |"
	tbl := loadTable(text)
	for _, tc := range []struct {
		name         string
		at           int
		r, col, char int
	}{
		{"the block's start", 0, 0, 0, 0},
		{"a header cell", 2, 0, 0, -1},
		{"the second header cell", 6, 0, 1, -1},
		{"the delimiter row is the header's", 12, 0, 0, -1},
		{"past an escaped pipe, still the first cell", 28, 1, 0, -1},
		{"the cell after it", 31, 1, 1, -1},
		{"the block's end", len(text), 2, 1, -1},
		{"past the block", len(text) + 5, 2, 1, -1},
	} {
		if r, col, char := tbl.cellAt(tc.at); r != tc.r || col != tc.col || char != tc.char {
			t.Errorf("%s: (%d, %d, %d), want (%d, %d, %d)", tc.name, r, col, char, tc.r, tc.col, tc.char)
		}
	}
}

func TestOpeningATableFocusesACell(t *testing.T) {
	src := "above\n\n" + tableSrc + "\n\nbelow"
	for _, tc := range []struct {
		name   string
		enter  func(e *Editor)
		r, col int
	}{
		{"Down from the block above", func(e *Editor) { e.FocusAt(5); frame(e); e.moveToNeighbour(+1) }, 0, 0},
		{"Up from the block below", func(e *Editor) { e.FocusAt(len(src)); frame(e); e.moveToNeighbour(-1) }, 2, 1},
		{"a click", func(e *Editor) { frame(e); e.pendingOpen, e.pendingOpenOk = 1, true; frame(e) }, 2, 1},
		{"Enter on the selected block", func(e *Editor) {
			e.FocusAt(8)
			frame(e)
			e.selectCurrent()
			frame(e)
			e.applyFrameKey(c.CapturedKey{Code: keycodes.Enter})
		}, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEditor(t, src)
			tc.enter(e)
			e.deriveBuffer()
			tbl := &e.sub.tbl
			if e.sub.kind != subKindTable || !tbl.focus || tbl.focusR != tc.r || tbl.focusC != tc.col {
				t.Fatalf("kind %v focus %v at (%d, %d)", e.sub.kind, tbl.focus, tbl.focusR, tbl.focusC)
			}
			frame(e)
			if e.sub.tbl.focus || e.pendingFocus {
				t.Fatal("asked for more than once")
			}
		})
	}
}

func TestAClickOnATextPlacesNoCaretInATableEnteredLater(t *testing.T) {
	e := newTestEditor(t, "above\n\n"+tableSrc)
	frame(e)
	e.pendingOpen, e.pendingOpenOk = 0, true
	e.openAt = c.PointerValue{X: 9, Y: 9, Valid: true} // what the click on the text left
	frame(e)
	frame(e) // the click opens the block a frame later
	e.moveToNeighbour(+1)
	e.deriveBuffer()
	if tbl := &e.sub.tbl; tbl.place.ok || !tbl.focus || tbl.focusChar != 0 {
		t.Fatalf("placed %v, focus %v at %d", tbl.place.ok, tbl.focus, tbl.focusChar)
	}
}

func TestOpeningTheOtherSubEditorsFocusesAField(t *testing.T) {
	for _, tc := range []struct {
		name, block string
		at          int
		field, char int
	}{
		{"code from above", "```go\nab\n```", 0, codeBodyField, 0},
		{"code at an offset", "```go\nab\n```", 7, codeBodyField, 1},
		{"code from below", "```go\nab\n```", 12, codeBodyField, 2},
		{"callout from above", "> [!note] T\n> body", 0, calloutBodyField, 0},
		{"callout from below", "> [!note] T\n> body", 18, calloutBodyField, 4},
		{"image alt", "![alt](u)", 2, 0, 3},
		{"image target", "![alt](u)", 9, 1, 1},
		{"wiki image", "![[pic.png|20]]", 15, 0, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEditor(t, "above\n\n"+tc.block)
			e.FocusAt(7 + tc.at)
			e.deriveBuffer()
			if e.sub.focus != (fieldFocus{field: tc.field, char: tc.char, ok: true}) {
				t.Fatalf("focus %+v", e.sub.focus)
			}
			frame(e)
			if e.sub.focus.ok || e.pendingFocus {
				t.Fatal("asked for more than once")
			}
		})
	}
}

func TestUndoInATableKeepsTheKeyboardInIt(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	// Tab past the last cell adds a row, and the caret is in it.
	keyOn(e, 2, 1, keycodes.Tab, 0)
	frame(e)
	withFocus(e.sub.tbl.field.id)
	e.Undo()
	e.deriveBuffer()
	tbl := &e.sub.tbl
	if len(tbl.rows) != 3 || !tbl.focus || tbl.focusR != 2 || tbl.focusC != 0 {
		t.Fatalf("the focused row went: rows %d focus %v at (%d, %d)", len(tbl.rows), tbl.focus, tbl.focusR, tbl.focusC)
	}
	frame(e)
	// A cell that is still there keeps the focus it has.
	e.sub.tbl.setFocus(1, 1, -1)
	e.sub.tbl.rows[1][1] = "3"
	frame(e)
	withFocus(e.sub.tbl.field.id)
	e.Undo()
	e.deriveBuffer()
	if e.src != tableSrc || e.sub.tbl.focus {
		t.Fatalf("src %q focus %v", e.src, e.sub.tbl.focus)
	}
}

func TestFocusedKnowsTheSubEditorsFields(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	if e.Focused() {
		t.Fatal("no field reported focus")
	}
	withFocus(e.sub.tbl.field.id)
	if !e.Focused() {
		t.Fatal("a cell has the keyboard")
	}
}
