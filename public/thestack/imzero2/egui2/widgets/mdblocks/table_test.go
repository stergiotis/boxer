package mdblocks

import (
	"testing"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

const tableSrc = "| a | b |\n| - | - |\n| x | 2 |\n| y | 10 |"

func loadTable(text string) *tableState {
	var t tableState
	t.load(text)
	return &t
}

func TestTableRowOperationsKeepTheHeader(t *testing.T) {
	tb := loadTable(tableSrc)
	tb.insertRow(0) // clamped below the header
	if len(tb.rows) != 4 || tb.rows[0][0] != "a" || tb.rows[1][0] != "" {
		t.Fatalf("insert above header: %v", tb.rows)
	}
	if tb.compose() != "| a | b |\n| - | - |\n|  |  |\n| x | 2 |\n| y | 10 |" {
		t.Fatalf("%q", tb.compose())
	}
	if _, moved := tb.moveRowTo(1, 0); moved {
		t.Fatal("a row moved above the header")
	}
	if _, moved := tb.moveRowTo(0, 2); moved {
		t.Fatal("the header moved")
	}
	if to, moved := tb.moveRowTo(2, 4); !moved || to != 3 || tb.rows[2][0] != "y" || tb.rows[3][0] != "x" {
		t.Fatalf("move down: %v", tb.rows)
	}
	if !tb.deleteRow(1) || len(tb.rows) != 3 || tb.rows[1][0] != "y" {
		t.Fatalf("delete: %v", tb.rows)
	}
	// moved rows keep their original lines verbatim
	if tb.compose() != "| a | b |\n| - | - |\n| y | 10 |\n| x | 2 |" {
		t.Fatalf("%q", tb.compose())
	}
	if !tb.deleteRow(0) || tb.rows[0][0] != "y" {
		t.Fatalf("deleting the header promotes the row below: %v", tb.rows)
	}
	tb.deleteRow(1)
	if tb.deleteRow(0) || len(tb.rows) != 1 {
		t.Fatal("the last row is kept")
	}
	if tb.compose() != "| y | 10 |\n| - | - |" {
		t.Fatalf("%q", tb.compose())
	}
}

func TestTableColumnOperations(t *testing.T) {
	tb := loadTable("| a | b |\n|:--|--:|\n| x | 2 |")
	tb.insertColumn(1)
	if tb.cols() != 3 || tb.align[1] != "---" || tb.rows[1][1] != "" || tb.rows[1][2] != "2" {
		t.Fatalf("%v %v", tb.align, tb.rows)
	}
	if to, moved := tb.moveColumnTo(1, 3); !moved || to != 2 || tb.align[2] != "---" || tb.align[1] != "--:" || tb.rows[1][1] != "2" {
		t.Fatalf("move: %v %v", tb.align, tb.rows)
	}
	if !tb.deleteColumn(2) || tb.cols() != 2 || tb.rows[0][1] != "b" {
		t.Fatalf("delete: %v", tb.rows)
	}
	tb.setAlign(0, alignCenter)
	if alignOf(tb.align[0]) != alignCenter || alignOf(tb.align[1]) != alignRight || alignOf("---") != alignNone || alignOf(":--") != alignLeft {
		t.Fatalf("%v", tb.align)
	}
	if tb.compose() != "| a | b |\n| :-: | --: |\n| x | 2 |" {
		t.Fatalf("%q", tb.compose())
	}
	tb.deleteColumn(0)
	if tb.deleteColumn(0) || tb.cols() != 1 {
		t.Fatal("the last column is kept")
	}
}

func TestTableSortIsNumericAwareAndStable(t *testing.T) {
	tb := loadTable("| n | v |\n| - | - |\n| b | 10 |\n| e |  |\n| a | 9 |\n| c | x |\n| B | 9 |")
	names := func() (got []string) {
		for _, r := range tb.rows[1:] {
			got = append(got, r[0])
		}
		return
	}
	tb.sortBody(1, false)
	if got := names(); !equalCells(got, []string{"a", "B", "b", "c", "e"}) {
		t.Fatalf("ascending, numbers before text, empty last: %v", got)
	}
	tb.sortBody(1, true)
	if got := names(); !equalCells(got, []string{"c", "b", "a", "B", "e"}) {
		t.Fatalf("descending, empty still last: %v", got)
	}
	tb.sortBody(0, true)
	// B and b fold equal and keep the order the previous sort left them in
	if got := names(); !equalCells(got, []string{"e", "c", "b", "B", "a"}) {
		t.Fatalf("descending, case folded, stable: %v", got)
	}
	if tb.rows[0][0] != "n" {
		t.Fatal("the header moved")
	}
}

func TestTableExpandsAPastedBlockAndReadsOutTSV(t *testing.T) {
	tb := loadTable(tableSrc)
	tb.rows[1][1] = "p\tq\t\r\nr\ts\tt\n\n"
	if !tb.expandPasted() || tb.expandPasted() {
		t.Fatal("expanded once")
	}
	want := [][]string{{"a", "b", "", ""}, {"x", "p", "q", ""}, {"y", "r", "s", "t"}}
	if len(tb.rows) != len(want) || tb.cols() != 4 {
		t.Fatalf("%v", tb.rows)
	}
	for r := range want {
		if !equalCells(tb.rows[r], want[r]) {
			t.Fatalf("%v", tb.rows)
		}
	}
	if tsv(tb.rows[1:3]) != "x\tp\tq\t\ny\tr\ts\tt" {
		t.Fatalf("%q", tsv(tb.rows[1:3]))
	}
}

// keyOn simulates one captured key with (r, col) the current cell of the open
// table and the caret at its start; keyAt with the caret at cursor.
func keyOn(e *Editor, r, col int, code keycodes.Code, mods uint8) {
	keyAt(e, r, col, 0, code, mods)
}

func keyAt(e *Editor, r, col int, cursor uint64, code keycodes.Code, mods uint8) {
	t := &e.sub.tbl
	t.field.r, t.field.col, t.field.cursor = r, col, cursor
	t.focusR, t.focusC, t.focus = r, col, false
	e.applyTableKeys([]c.CapturedKey{{Code: code, Mods: mods}})
}

func TestTableMenuOperationSplicesAndUndoesAsOne(t *testing.T) {
	e := newTestEditor(t, "intro\n\n"+tableSrc+"\n")
	e.FocusAt(10)
	frame(e)
	if e.sub.kind != subKindTable {
		t.Fatal("no grid")
	}
	// a menu click lands as a recorded operation, applied next frame
	e.sub.tbl.op = func() bool { e.sub.tbl.sortBody(1, true); return true }
	frame(e)
	if e.src != "intro\n\n| a | b |\n| - | - |\n| y | 10 |\n| x | 2 |\n" {
		t.Fatalf("sorted: %q", e.src)
	}
	if n := len(e.hist.undo); n != 1 {
		t.Fatalf("one entry, got %d", n)
	}
	e.Undo()
	frame(e)
	if e.src != "intro\n\n"+tableSrc+"\n" || e.sub.kind != subKindTable || e.sub.tbl.rows[1][0] != "x" {
		t.Fatalf("undone: %q %v", e.src, e.sub.tbl.rows)
	}
}

func TestTableKeysReshapeAndWalk(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	// the row menu's "insert below" on x, recorded for the next frame
	e.sub.tbl.op = func() bool { e.sub.tbl.insertRow(2); e.sub.tbl.setFocus(2, 0, -1); return true }
	frame(e)
	if e.src != "| a | b |\n| - | - |\n| x | 2 |\n|  |  |\n| y | 10 |" || e.sub.tbl.focus || e.sub.tbl.focusR != 2 {
		t.Fatalf("insert below: %q focus %v", e.src, e.sub.tbl.focus)
	}
	keyOn(e, 2, 0, keycodes.ArrowDown, uint8(keycodes.ModCommand))
	if e.src != "| a | b |\n| - | - |\n| x | 2 |\n| y | 10 |\n|  |  |" {
		t.Fatalf("Ctrl+Down: %q", e.src)
	}
	frame(e)
	keyOn(e, 1, 1, keycodes.ArrowLeft, uint8(keycodes.ModCommand))
	if e.src != "| b | a |\n| - | - |\n| 2 | x |\n| 10 | y |\n|  |  |" {
		t.Fatalf("Ctrl+Left: %q", e.src)
	}
	frame(e)
	// plain arrows walk; Up from the header leaves the block, which here
	// has nothing above it
	keyOn(e, 1, 0, keycodes.ArrowUp, 0)
	if !e.sub.tbl.focus || e.sub.tbl.focusR != 0 || e.sub.tbl.focusC != 0 {
		t.Fatalf("up: %+v", e.sub.tbl)
	}
	frame(e)
	keyOn(e, 0, 1, keycodes.ArrowRight, 0) // caret at 0 of "a": not an edge
	if e.sub.tbl.focus {
		t.Fatal("Right away from the end moved")
	}
	keyAt(e, 0, 1, c.PackCursorRange(1, 1), keycodes.ArrowRight, 0)
	if !e.sub.tbl.focus || e.sub.tbl.focusR != 1 || e.sub.tbl.focusC != 0 || e.sub.tbl.focusChar != 0 {
		t.Fatalf("Right at the end wraps to the next row's first cell: %+v", e.sub.tbl)
	}
	frame(e)
	keyOn(e, 1, 0, keycodes.ArrowLeft, 0)
	if !e.sub.tbl.focus || e.sub.tbl.focusR != 0 || e.sub.tbl.focusC != 1 {
		t.Fatalf("Left at the start wraps back: %+v", e.sub.tbl)
	}
	if n := len(e.hist.undo); n != 3 {
		t.Fatalf("three structural entries, got %d", n)
	}
}

func TestTableWrapChordIsACellInsert(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	keyAt(e, 1, 0, c.PackCursorRange(0, 1), keycodes.KeyB, uint8(keycodes.ModCommand))
	ins := e.sub.tbl.insert
	if !ins.ok || ins.r != 1 || ins.col != 0 || ins.text != "**x**" || !e.sealNext {
		t.Fatalf("%+v", ins)
	}
	frame(e) // the emit consumes it
	if e.sub.tbl.insert.ok {
		t.Fatal("not consumed")
	}
}

func TestTablePasteIntoACellExpands(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	e.sub.tbl.rows[2][1] = "7\tnew"
	frame(e)
	if e.src != "| a | b |  |\n| - | - | --- |\n| x | 2 |  |\n| y | 7 | new |" {
		t.Fatalf("%q", e.src)
	}
}

func TestTableLoadKeepsTheDelimiterWidth(t *testing.T) {
	tb := loadTable("| a | b |\n|-|-|\n| 1 | 2 | 3 |\n| 4 |")
	if tb.cols() != 2 || len(tb.rows[1]) != 3 || len(tb.rows[2]) != 2 {
		t.Fatalf("%v", tb.rows)
	}
	tb.rows[2][0] = "44"
	if tb.compose() != "| a | b |\n|-|-|\n| 1 | 2 | 3 |\n| 44 |  |" {
		t.Fatalf("the hidden cell stays, the delimiter row stays: %q", tb.compose())
	}
	if w := tb.widestCells(); len(w) != 2 || w[0] != 2 {
		t.Fatalf("%v", w)
	}
}

func TestCellNumbersArePlainDecimals(t *testing.T) {
	for _, s := range []string{"NaN", "Inf", "0x10", "1,000", "$9", "1e"} {
		if _, ok := cellNumber(s); ok {
			t.Fatalf("%q is a number", s)
		}
	}
	for _, s := range []string{"7", "-1.5", ".5", "2e3", " 10 "} {
		if _, ok := cellNumber(s); !ok {
			t.Fatalf("%q is not a number", s)
		}
	}
	tb := loadTable("| n |\n| - |\n| Nan |\n| Bob |\n| 3 |\n| Al |")
	tb.sortBody(0, false)
	if got := []string{tb.rows[1][0], tb.rows[2][0], tb.rows[3][0], tb.rows[4][0]}; !equalCells(got, []string{"3", "Al", "Bob", "Nan"}) {
		t.Fatalf("%v", got)
	}
}

func TestTableOperationsAreTheirOwnUndoEntries(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	e.sub.tbl.op = func() bool { e.sub.tbl.setAlign(0, alignRight); return true }
	frame(e)
	// then typing: one entry for the operation, one for the typing
	e.sub.tbl.rows[1][0] = "xa"
	frame(e)
	e.sub.tbl.rows[1][0] = "xab"
	frame(e)
	if n := len(e.hist.undo); n != 2 {
		t.Fatalf("entries: %d", n)
	}
	// a refused move records nothing and seals nothing
	e.sub.tbl.op = func() bool { return e.sub.tbl.moveCurrentRow(1, 0) }
	frame(e)
	e.sub.tbl.rows[1][0] = "xabc"
	frame(e)
	if n := len(e.hist.undo); n != 2 {
		t.Fatalf("after a refused move: %d", n)
	}
	// a paste is sealed on both sides
	e.sub.tbl.rows[1][1] = "2\tq"
	frame(e)
	e.sub.tbl.rows[1][2] = "qr"
	frame(e)
	if n := len(e.hist.undo); n != 4 {
		t.Fatalf("after a paste and typing: %d", n)
	}
}

func TestAKeyOnAReshapedRowIsDropped(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	e.sub.tbl.deleteRow(2)
	keyOn(e, 2, 0, keycodes.Tab, 0)
	if e.sub.tbl.focus || len(e.sub.tbl.rows) != 2 {
		t.Fatalf("a key of the deleted row acted: %+v", e.sub.tbl)
	}
}

func TestKeysOfOneFrameApplyInOrder(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	tb := &e.sub.tbl
	tb.field.r, tb.field.col, tb.field.cursor, tb.focus = 0, 0, 0, false
	e.applyTableKeys([]c.CapturedKey{{Code: keycodes.Tab}, {Code: keycodes.Tab}, {Code: keycodes.ArrowDown}})
	if !tb.focus || tb.focusR != 2 || tb.focusC != 0 {
		t.Fatalf("at (%d, %d)", tb.focusR, tb.focusC)
	}
}

func TestMovingIntoAGap(t *testing.T) {
	const src = "| n | v |\n| - | - |\n| a | 1 |\n| b | 2 |\n| c | 3 |"
	column := func(tb *tableState) (s string) {
		for _, r := range tb.rows[1:] {
			s += r[0]
		}
		return
	}
	for _, tc := range []struct {
		from, gap, to int
		moved         bool
		want          string
	}{
		{1, 4, 3, true, "bca"},
		{3, 1, 1, true, "cab"},
		{1, 3, 2, true, "bac"},
		{2, 2, 2, false, "abc"}, // the gap above itself
		{2, 3, 2, false, "abc"}, // the gap below itself
		{3, 0, 1, true, "cab"},  // no gap above the header
	} {
		tb := loadTable(src)
		if to, moved := tb.moveRowTo(tc.from, tc.gap); to != tc.to || moved != tc.moved || column(tb) != tc.want {
			t.Errorf("row %d into gap %d: at %d, %v, %q", tc.from, tc.gap, to, moved, column(tb))
		}
	}
	tb := loadTable(src)
	if to, moved := tb.moveColumnTo(0, 2); to != 1 || !moved || tb.rows[1][1] != "a" {
		t.Fatalf("column: %d %v %v", to, moved, tb.rows)
	}
	if at := gapNear(3, 25, func(i int) (lo, hi float32) { return float32(i) * 10, float32(i)*10 + 10 }); at != 3 {
		t.Fatalf("past the last middle: %d", at)
	}
	if at := gapNear(3, 14, func(i int) (lo, hi float32) { return float32(i) * 10, float32(i)*10 + 10 }); at != 1 {
		t.Fatalf("before the second middle: %d", at)
	}
}

func TestSortKeepsTheCurrentRow(t *testing.T) {
	tb := loadTable(tableSrc)
	tb.focusR = 1
	tb.sortBody(1, true)
	if tb.focusR != 2 || tb.rows[2][0] != "x" {
		t.Fatalf("current row %d of %v", tb.focusR, tb.rows)
	}
}

// menuPick opens a menu on (r, col) and chooses the item with key.
func menuPick(t *testing.T, e *Editor, r, col int, kind tableMenuE, key string) {
	t.Helper()
	e.sub.tbl.setFocus(r, col, -1)
	for _, it := range e.tableMenuItems(kind) {
		if it.key != key {
			continue
		}
		if it.why != "" {
			t.Fatalf("%s: %s", key, it.why)
		}
		it.do()
		frame(e)
		return
	}
	t.Fatalf("no item %s", key)
}

func TestTableMenusReshape(t *testing.T) {
	for _, tc := range []struct {
		key        string
		r, col     int
		kind       tableMenuE
		want       string
		atR, atCol int
	}{
		{"ins-above", 1, 1, tableMenuRow, "| a | b |\n| - | - |\n|  |  |\n| x | 2 |\n| y | 10 |", 1, 1},
		{"ins-below", 0, 0, tableMenuRow, "| a | b |\n| - | - |\n|  |  |\n| x | 2 |\n| y | 10 |", 1, 0},
		{"move-down", 1, 0, tableMenuRow, "| a | b |\n| - | - |\n| y | 10 |\n| x | 2 |", 2, 0},
		{"del-row", 2, 1, tableMenuRow, "| a | b |\n| - | - |\n| x | 2 |", 1, 1},
		{"ins-left", 1, 1, tableMenuColumn, "| a |  | b |\n| - | --- | - |\n| x |  | 2 |\n| y |  | 10 |", 1, 1},
		{"move-right", 1, 0, tableMenuColumn, "| b | a |\n| - | - |\n| 2 | x |\n| 10 | y |", 1, 1},
		{"al-right", 1, 1, tableMenuColumn, "| a | b |\n| - | --: |\n| x | 2 |\n| y | 10 |", 1, 1},
		{"sort-desc", 1, 1, tableMenuCell, "| a | b |\n| - | - |\n| y | 10 |\n| x | 2 |", 2, 1},
		{"del-col", 1, 1, tableMenuCell, "| a |\n| - |\n| x |\n| y |", 1, 0},
	} {
		t.Run(tc.key, func(t *testing.T) {
			e := newTestEditor(t, tableSrc)
			e.FocusAt(1)
			frame(e)
			menuPick(t, e, tc.r, tc.col, tc.kind, tc.key)
			if tb := &e.sub.tbl; e.src != tc.want || tb.focusR != tc.atR || tb.focusC != tc.atCol {
				t.Fatalf("%q at (%d, %d)", e.src, tb.focusR, tb.focusC)
			}
		})
	}
}

func TestTableMenuKeys(t *testing.T) {
	e := newTestEditor(t, tableSrc)
	e.FocusAt(1)
	frame(e)
	e.sub.tbl.setFocus(0, 0, -1)
	e.openTableMenu(tableMenuRow, 0, 0)
	keyAt := func(code keycodes.Code) bool { return e.applyMenuKey(c.CapturedKey{Code: code}) }
	// The header's first item is refused, so Down lands on the second.
	if !keyAt(keycodes.ArrowDown) || e.menu.sel != 1 {
		t.Fatalf("at %d", e.menu.sel)
	}
	if !keyAt(keycodes.Enter) || e.menu.open {
		t.Fatal("Enter chooses and closes")
	}
	frame(e)
	if len(e.sub.tbl.rows) != 4 {
		t.Fatalf("%v", e.sub.tbl.rows)
	}
	e.openTableMenu(tableMenuRow, 0, 0)
	if keyAt(keycodes.Tab) || e.menu.open {
		t.Fatal("another key closes the menu and goes to the cell")
	}
	e.openTableMenu(tableMenuRow, 0, 0)
	if !keyAt(keycodes.Escape) || e.menu.open || !e.editing {
		t.Fatal("Escape closes the menu and stays in the table")
	}
}
