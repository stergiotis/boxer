package mdblocks

import (
	"iter"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

// The table grid (ADR-0334 §SD3): the open table drawn through the
// deferred-body table op as a grid of single-line fields in resizable
// columns, with a handle before every row and above every column. A
// handle's menu holds the structural operations of table.go for that row
// or column; the top-left handle holds the table's. The keys walk the
// cells and reshape the grid without the menu.
//
// A menu's click lands as a response one frame late and would reshape the
// rows while they are being drawn, so it is recorded as the pending
// operation and applied at the start of the next frame, after that
// frame's write-back has put last frame's typing in the cells it was typed
// in. That is the same frame the click's response would have arrived in
// anyway.

// tableKeyMask is what every cell captures unmodified: Escape leaves for a
// block selection, Enter walks down, the vertical arrows walk the rows (a
// single-line field has no use for them). The horizontal arrows join per
// frame at the field's text edges, from the caret the cell reported.
var tableKeyMask = keycodes.MaskOf(keycodes.Escape, keycodes.Enter, keycodes.ArrowUp, keycodes.ArrowDown)

// tableChordMask is what a cell captures under the command modifier, which
// a plain capture does not see: the editor's undo, redo and wraps, the
// vertical arrows for moving the row and the horizontal ones for moving
// the column. Typora's Ctrl+Enter for a row below is not here: the window
// host polls the command-Enter fetcher every frame as its sign of input,
// and whoever polls it owns the chord for the whole process. A row below
// is the handle's menu, or Enter in the last row.
var tableChordMask = keycodes.MaskOf(keycodes.KeyZ, keycodes.KeyY, keycodes.KeyB, keycodes.KeyI, keycodes.KeyK, keycodes.KeyE,
	keycodes.ArrowUp, keycodes.ArrowDown, keycodes.ArrowLeft, keycodes.ArrowRight)

const (
	// tableCellPad is what a field adds to the renderer's column width:
	// its frame and margin. It is also the slack the handle column keeps
	// beside its button.
	tableCellPad float32 = 8
	// tableHoverLift is how far a hovered or focused widget's frame grows
	// past its rect (the widget visuals' expansion, one point in both
	// themes). A cell clips what it holds, so every cell insets its widget
	// by it (see [insetCell]) and the row leaves room for it.
	tableHoverLift float32 = 1
)

// insetCell is a frameless frame around a cell's one widget, a hover
// lift in from every edge. Without it a field or a button fills the cell,
// and the outline it draws when hovered falls outside the cell's clip.
func insetCell(id c.WidgetIdCreatorI) iter.Seq[functional.NilIteratorValueType] {
	return c.Frame(id).InnerMargin(tableHoverLift).OuterMargin(0).KeepIter()
}

// tableHandleWidth is the handle column's width: a menu button's padding
// around one glyph, taken as an em of the body size, plus the cell's
// slack. The padding follows the theme and the density (the fresh theme
// pads its buttons more), so a constant cuts the button's right edge off
// in one of them.
func tableHandleWidth() (w float32) {
	d := styletokens.ActiveDensity()
	w = styletokens.ScaledPt(styletokens.BodyPt, d) + 2*styletokens.ButtonPaddingX(d) + tableCellPad
	return
}

// tableGridRowHeight is a grid row's height, header included: a menu
// button's, the renderer's row height and the button padding above and
// below, plus the hover lift. The button is the tallest thing in a row;
// a field pads its text less.
func tableGridRowHeight() (h float32) {
	h = markdown.TableRowHeight(false) + 2*styletokens.ButtonPaddingY(styletokens.ActiveDensity()) + 2*tableHoverLift
	return
}

// cellInsert is a snippet to insert at a cell's caret on the next emit.
type cellInsert struct {
	r, col int
	text   string
	ok     bool
}

// setFocus puts the caret at the end of cell (r, col) on the next emit, or
// at char when it is not negative.
func (t *tableState) setFocus(r, col, char int) {
	t.focusR, t.focusC, t.focusChar, t.focus = r, col, char, true
}

// cellOf is the cell whose field has id, when the rows still have it:
// the ids are last frame's and an operation may have reshaped the rows.
func (t *tableState) cellOf(id uint64) (r, col int, ok bool) {
	for r := range t.ids {
		for col := range t.ids[r] {
			if t.ids[r][col] == id {
				return r, col, r < len(t.rows) && col < len(t.rows[r])
			}
		}
	}
	return 0, 0, false
}

// moveCell is Tab (next cell, Shift back) or Enter (next row, same column)
// from a cell; past the last row either adds one. Reports whether a row
// was added.
func (t *tableState) moveCell(r, col int, tab, shift bool) (added bool) {
	cols := t.cols()
	switch {
	case tab && shift:
		col--
		if col < 0 {
			col = cols - 1
			r--
		}
		if r < 0 {
			return
		}
	case tab:
		col++
		if col >= cols {
			col = 0
			r++
		}
	default:
		r++
	}
	if r >= len(t.rows) {
		t.insertRow(len(t.rows))
		added = true
	}
	t.setFocus(r, col, -1)
	return
}

// tableOp runs a structural operation as an undo entry of its own and
// splices it now, so the parse this frame derives from already holds it.
// An operation that changed nothing (a move the header refused) records
// nothing. The cells' carets are positional and the rows moved under
// them, so they are forgotten with the shape; every cell rebinds.
func (e *Editor) tableOp(op func() bool) {
	if !op() {
		return
	}
	e.sub.tbl.cursors = nil
	e.sub.rebind = true
	e.sealNext = true
	e.applySubWriteBack()
	// An operation whose bytes came out the same spliced nothing; the
	// seal it asked for must not fall on the next typing.
	e.sealNext = false
}

// applyTableKey consumes one capture from cell id. Escape is the caller's.
func (e *Editor) applyTableKey(id uint64, k c.CapturedKey) {
	t := &e.sub.tbl
	r, col, ok := t.cellOf(id)
	if !ok {
		return
	}
	cur := t.rows[r][col]
	lo, hi := c.UnpackCursorRange(t.cursors[r][col])
	last := len(t.rows) - 1
	switch {
	case k.Command():
		switch k.Code {
		case keycodes.KeyZ:
			e.Undo()
		case keycodes.KeyY:
			e.Redo()
		case keycodes.ArrowUp, keycodes.ArrowDown, keycodes.ArrowLeft, keycodes.ArrowRight:
			dr, dc := 0, 0
			switch k.Code {
			case keycodes.ArrowUp:
				dr = -1
			case keycodes.ArrowDown:
				dr = +1
			case keycodes.ArrowLeft:
				dc = -1
			default:
				dc = +1
			}
			e.tableOp(func() bool {
				moved := (dr != 0 && t.moveRow(r, dr)) || (dc != 0 && t.moveColumn(col, dc))
				if moved {
					t.setFocus(r+dr, col+dc, -1)
				}
				return moved
			})
		default:
			if name, ok := chordWraps[k.Code]; ok {
				t.insert = cellInsert{r: r, col: col, text: mdline.WrapSnippet(cur, mdline.Wraps[name], lo, hi), ok: true}
				e.sealNext = true
			}
		}
	case k.Code == keycodes.Enter || k.Code == keycodes.Tab:
		if t.moveCell(r, col, k.Code == keycodes.Tab, k.Shift()) {
			e.tableOp(func() bool { return true })
		}
	case k.Code == keycodes.ArrowUp:
		if r == 0 {
			e.moveToNeighbour(-1)
		} else {
			t.setFocus(r-1, col, -1)
		}
	case k.Code == keycodes.ArrowDown:
		if r == last {
			e.moveToNeighbour(+1)
		} else {
			t.setFocus(r+1, col, -1)
		}
	case k.Code == keycodes.ArrowLeft && lo == hi && lo == 0:
		switch {
		case col > 0:
			t.setFocus(r, col-1, -1)
		case r > 0:
			t.setFocus(r-1, t.cols()-1, -1)
		default:
			e.moveToNeighbour(-1)
		}
	case k.Code == keycodes.ArrowRight && lo == hi && int(lo) >= utf8.RuneCountInString(cur):
		switch {
		case col < t.cols()-1:
			t.setFocus(r, col+1, 0)
		case r < last:
			t.setFocus(r+1, 0, 0)
		default:
			e.moveToNeighbour(+1)
		}
	}
}

// applyTableOp runs the operation a menu recorded last frame, and says
// so: the keys captured that frame name cells of the old shape and are
// dropped.
func (e *Editor) applyTableOp() bool {
	op := e.sub.tbl.op
	if op == nil {
		return false
	}
	e.sub.tbl.op = nil
	e.tableOp(op)
	return true
}

// --- rendering ---

// The handles' glyphs come from the Phosphor icon font the client loads,
// as the tree widget's disclosure glyphs do: a symbol from the text font's
// fallback chain draws at the fallback face's size and baseline. The
// table, a row and a column share one glyph, since their handles are the
// same thing — the menu for what sits beside them — and the dots carry
// neither the sort hint of a caret nor a grab.
var (
	atomsHandle = c.Atoms().Text(icons.PhDotsThreeVertical).Keep()
	// The menu items' labels, retained on first use: the bodies render
	// only while open, so each label is built once and kept.
	tableItemAtoms = map[string]typed.RetainedFffiHolderTyped[c.AtomsS]{}
)

func tableItem(label string) typed.RetainedFffiHolderTyped[c.AtomsS] {
	a, ok := tableItemAtoms[label]
	if !ok {
		a = c.Atoms().Text(label).Keep()
		tableItemAtoms[label] = a
	}
	return a
}

// menuItem is one item of a handle's menu; the key must be stable across
// frames, the body rendering only while the menu is open.
func (e *Editor) menuItem(key, label string, selected bool) bool {
	// A selected item shows its frame unhovered, filled as a selection;
	// frameless, the selected flag paints nothing (egui's selectable recipe).
	return c.Button(e.ids.PrepareStr(key), tableItem(label)).Frame(true).FrameWhenInactive(selected).Selected(selected).SendResp().HasPrimaryClicked()
}

// ensureCellSlots sizes the per-cell widget ids and carets to the rows.
func (t *tableState) ensureCellSlots() {
	cols := t.cols()
	if len(t.ids) != len(t.rows) || len(t.cursors) != len(t.rows) {
		t.ids = make([][]uint64, len(t.rows))
		t.cursors = make([][]uint64, len(t.rows))
	}
	for r := range t.rows {
		if len(t.ids[r]) != cols {
			t.ids[r] = make([]uint64, cols)
			t.cursors[r] = make([]uint64, cols)
		}
	}
}

func (e *Editor) renderTableSub() {
	t := &e.sub.tbl
	t.ensureCellSlots()
	cols := t.cols()
	rowH := tableGridRowHeight()
	handleW := tableHandleWidth()
	runes := t.widestCells()

	c.NewTableColumn().Exact(handleW).Resizable(false).Send()
	for i := 0; i < cols; i++ {
		col := c.NewTableColumn()
		if i < cols-1 {
			col = col.Initial(markdown.TableColumnInitialWidth(runes[i], cols) + tableCellPad)
		} else {
			col = col.Remainder()
		}
		col.AtLeast(handleW * 2).Resizable(true).ClipContents(true).Send()
	}
	// The cells centre their content: a field is shorter than the handle
	// beside it and would otherwise sit at the row's top.
	for tbl := range c.NewTable(e.ids.PrepareStr("grid")).Striped(true).HeaderHeight(rowH).
		AutoShrink(false, true).Vscroll(false).ApplyWidths(t.widthEpoch).CellsCenteredVertically(true).Body() {
		for hdr := range tbl.Header() {
			for range hdr.Col() {
				for range insetCell(e.ids.PrepareStr("handle")) {
					e.renderTableMenu()
				}
			}
			for col := 0; col < cols; col++ {
				for range hdr.Col() {
					for range c.IdScope(e.ids.PrepareStr("col")) {
						for range insetCell(e.ids.PrepareSeq(uint64(col))) {
							e.renderColumnMenu(col)
						}
					}
				}
			}
		}
		for r := range t.rows {
			for row := range tbl.Row(rowH) {
				for range c.IdScope(e.ids.PrepareSeq(uint64(r))) {
					for range row.Col() {
						for range insetCell(e.ids.PrepareStr("handle")) {
							e.renderRowMenu(r)
						}
					}
					for col := 0; col < cols; col++ {
						for range row.Col() {
							for range insetCell(e.ids.PrepareSeq(uint64(col))) {
								e.renderCell(r, col)
							}
						}
					}
				}
			}
		}
	}
	t.focus = false
}

// renderCell is one cell's field, bound to its string, its caret reported.
// The field is a one-row multiline one: a single-line field flattens the
// newlines of a paste to spaces, and the paste of a block of cells is the
// one way more than one row gets in. Enter is captured, so no newline is
// typed.
func (e *Editor) renderCell(r, col int) {
	t := &e.sub.tbl
	text := t.rows[r][col]
	mask := tableKeyMask
	lo, hi := c.UnpackCursorRange(t.cursors[r][col])
	if lo == hi && lo == 0 {
		mask |= keycodes.MaskOf(keycodes.ArrowLeft)
	}
	if lo == hi && int(lo) >= utf8.RuneCountInString(text) {
		mask |= keycodes.MaskOf(keycodes.ArrowRight)
	}
	te := c.TextEdit(e.ids.PrepareSeq(uint64(col)), text, true).
		DesiredRows(1).
		DesiredWidth(1e6).
		ReportCursor().
		CaptureKeys(uint64(mask)).
		CaptureTab().
		CaptureKeyChords(uint64(tableChordMask), uint8(keycodes.ModCommand))
	if t.insert.ok && t.insert.r == r && t.insert.col == col {
		te = te.InsertAtCursor(t.insert.text)
		t.insert = cellInsert{}
	}
	if t.focus && t.focusR == r && t.focusC == col {
		ch := t.focusChar
		if n := utf8.RuneCountInString(text); ch < 0 || ch > n {
			ch = n
		}
		te = te.SetCursor(c.PackCursorRange(ch, ch), true)
		t.cursors[r][col] = c.PackCursorRange(ch, ch)
	}
	t.ids[r][col] = te.Id()
	te.SendRespValCursor(&t.rows[r][col], &t.cursors[r][col])
	if e.sub.rebind {
		c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&t.rows[r][col])
	}
}

func (e *Editor) renderTableMenu() {
	t := &e.sub.tbl
	for range c.MenuButton(atomsHandle).KeepIter() {
		if e.menuItem("add-row", "Add row", false) {
			t.op = func() bool { t.insertRow(len(t.rows)); t.setFocus(len(t.rows)-1, 0, -1); return true }
		}
		if e.menuItem("add-col", "Add column", false) {
			t.op = func() bool { t.insertColumn(t.cols()); return true }
		}
		// Neither of these touches the rows: no operation, no undo entry.
		if e.menuItem("copy-table", "Copy table as TSV", false) {
			e.copyRequest = tsv(t.rows)
		}
		if e.menuItem("reset-widths", "Reset column widths", false) {
			t.widthEpoch++
		}
	}
}

func (e *Editor) renderColumnMenu(col int) {
	t := &e.sub.tbl
	for range c.MenuButton(atomsHandle).KeepIter() {
		if e.menuItem("ins-left", "Insert column left", false) {
			t.op = func() bool { t.insertColumn(col); t.setFocus(0, col, -1); return true }
		}
		if e.menuItem("ins-right", "Insert column right", false) {
			t.op = func() bool { t.insertColumn(col + 1); t.setFocus(0, col+1, -1); return true }
		}
		if col > 0 && e.menuItem("move-left", "Move column left", false) {
			t.op = func() bool { return t.moveColumn(col, -1) }
		}
		if col < t.cols()-1 && e.menuItem("move-right", "Move column right", false) {
			t.op = func() bool { return t.moveColumn(col, +1) }
		}
		c.Separator().Send()
		cur := alignOf(t.align[col])
		for _, a := range [...]struct {
			key, label string
			al         alignE
		}{{"al-left", "Align left", alignLeft}, {"al-center", "Align center", alignCenter}, {"al-right", "Align right", alignRight}, {"al-none", "Align default", alignNone}} {
			if cur != a.al && e.menuItem(a.key, a.label, cur == a.al) {
				t.op = func() bool { t.setAlign(col, a.al); return true }
			}
		}
		if len(t.rows) > 2 {
			c.Separator().Send()
			if e.menuItem("sort-asc", "Sort ascending", false) {
				t.op = func() bool { t.sortBody(col, false); return true }
			}
			if e.menuItem("sort-desc", "Sort descending", false) {
				t.op = func() bool { t.sortBody(col, true); return true }
			}
		}
		if t.cols() > 1 {
			c.Separator().Send()
			if e.menuItem("del-col", "Delete column", false) {
				t.op = func() bool {
					ok := t.deleteColumn(col)
					t.setFocus(0, min(col, t.cols()-1), -1)
					return ok
				}
			}
		}
	}
}

func (e *Editor) renderRowMenu(r int) {
	t := &e.sub.tbl
	for range c.MenuButton(atomsHandle).KeepIter() {
		if r > 0 && e.menuItem("ins-above", "Insert row above", false) {
			t.op = func() bool { t.insertRow(r); t.setFocus(r, 0, -1); return true }
		}
		if e.menuItem("ins-below", "Insert row below", false) {
			t.op = func() bool { t.insertRow(r + 1); t.setFocus(r+1, 0, -1); return true }
		}
		if r > 1 && e.menuItem("move-up", "Move row up", false) {
			t.op = func() bool { return t.moveRow(r, -1) }
		}
		if r > 0 && r < len(t.rows)-1 && e.menuItem("move-down", "Move row down", false) {
			t.op = func() bool { return t.moveRow(r, +1) }
		}
		if e.menuItem("copy-row", "Copy row as TSV", false) {
			e.copyRequest = tsv(t.rows[r : r+1])
		}
		if len(t.rows) > 1 {
			c.Separator().Send()
			if e.menuItem("del-row", "Delete row", false) {
				t.op = func() bool {
					ok := t.deleteRow(r)
					t.setFocus(min(r, len(t.rows)-1), 0, -1)
					return ok
				}
			}
		}
	}
}
