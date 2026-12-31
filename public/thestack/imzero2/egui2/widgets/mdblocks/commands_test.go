package mdblocks

import (
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

func blockType(t *testing.T, name string) mdline.BlockType {
	t.Helper()
	for _, b := range mdline.BlockTypes {
		if b.Name == name {
			return b
		}
	}
	t.Fatalf("no block type %q", name)
	return mdline.BlockType{}
}

func TestInsertBlockGoesBelowTheOpenOne(t *testing.T) {
	const src = "one\ntwo\n\nthree\n"
	for _, tc := range []struct {
		name  string
		place func(e *Editor)
		want  string
	}{
		{"an open block", func(e *Editor) { e.FocusAt(1); frame(e) }, "one\ntwo\n\n---\n\nthree\n"},
		{"a selected one", func(e *Editor) { e.FocusAt(1); frame(e); e.selectCurrent(); frame(e) }, "one\ntwo\n\n---\n\nthree\n"},
		{"nothing open", func(e *Editor) { frame(e) }, "one\ntwo\n\nthree\n\n---"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEditor(t, src)
			tc.place(e)
			e.InsertBlock(blockType(t, "Divider"))
			if e.src != tc.want || !e.editing || !e.pendingFocus {
				t.Fatalf("%q editing %v", e.src, e.editing)
			}
			e.Undo()
			if e.src != src {
				t.Fatalf("one entry takes it back: %q", e.src)
			}
		})
	}
}

func TestAnInsertedTableOpensAtItsFirstCell(t *testing.T) {
	e := newTestEditor(t, "one")
	e.FocusAt(1)
	frame(e)
	e.InsertBlock(blockType(t, "Table"))
	frame(e)
	if e.sub.kind != subKindTable || e.sub.tbl.focusR != 0 || e.sub.tbl.focusC != 0 {
		t.Fatalf("%v at (%d, %d)", e.sub.kind, e.sub.tbl.focusR, e.sub.tbl.focusC)
	}
}

func TestFormatFromOutside(t *testing.T) {
	e := newTestEditor(t, "a word\n\n"+tableSrc)
	frame(e)
	if e.CanFormat() {
		t.Fatal("nothing is open")
	}
	e.FocusAt(0)
	frame(e)
	e.bufCursor = c.PackCursorRange(2, 6)
	e.Format("bold")
	if e.src != "a **word**\n\n"+tableSrc || !e.pendingFocus || e.caret != 10 {
		t.Fatalf("%q caret %d", e.src, e.caret)
	}
	frame(e)
	e.SetHeading(2)
	if e.src != "## a **word**\n\n"+tableSrc {
		t.Fatalf("%q", e.src)
	}
	e.FocusAt(17)
	frame(e)
	if !e.CanFormat() || e.CanSetHeading() {
		t.Fatal("a table's cell is text and no heading")
	}
	e.sub.tbl.setFocus(1, 0, 0)
	frame(e)
	e.sub.tbl.field.cursor = c.PackCursorRange(0, 1)
	e.Format("mark")
	if got := e.sub.tbl.rows[1][0]; got != "==x==" || !e.sub.tbl.focus || e.sub.tbl.focusChar != 5 {
		t.Fatalf("cell %q, focus %v at %d", got, e.sub.tbl.focus, e.sub.tbl.focusChar)
	}
}
