package mdblocks

import (
	"slices"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

// The open table (ADR-0437): the grid the renderer draws, cell for cell and
// at the same place, with one difference — the current cell is a text field
// over the cell's source. A click on another cell makes that one current, and
// the keys walk the cells and reshape the table. What acts on a row or a
// column hangs on the table's edge beside the current cell (table_handles.go)
// and takes no room in the grid, so opening a table moves nothing.
//
// A menu's click lands as a response one frame late and would reshape the
// rows while they are being drawn, so it is recorded as the pending
// operation and applied at the start of the next frame, after that
// frame's write-back has put last frame's typing in the cell it was typed
// in. That is the same frame the click's response would have arrived in
// anyway.

// tableKeyMask is what the current cell captures unmodified: Escape leaves
// for a block selection, Enter walks down, the vertical arrows walk the rows.
// The horizontal arrows join per frame at the field's text edges, from the
// caret the cell reported.
var tableKeyMask = keycodes.MaskOf(keycodes.Escape, keycodes.Enter, keycodes.ArrowUp, keycodes.ArrowDown)

// tableChordMask is what a cell captures under the command modifier, which
// a plain capture does not see: the editor's undo, redo and wraps, the
// vertical arrows for moving the row and the horizontal ones for moving
// the column. Typora's Ctrl+Enter for a row below is not here: the window
// host polls the command-Enter fetcher every frame as its sign of input,
// and whoever polls it owns the chord for the whole process. A row below
// is the row's menu, or Enter in the last row.
var tableChordMask = keycodes.MaskOf(keycodes.KeyZ, keycodes.KeyY, keycodes.KeyB, keycodes.KeyI, keycodes.KeyK, keycodes.KeyE,
	keycodes.ArrowUp, keycodes.ArrowDown, keycodes.ArrowLeft, keycodes.ArrowRight)

// cellRing is the outline of the current cell. A frame's stroke takes room,
// so the cell's padding gives up as much.
const cellRing = 1

// cellInsert is a snippet to insert at a cell's caret on the next emit.
type cellInsert struct {
	r, col int
	text   string
	ok     bool
}

// cellField is the field of the current cell: which cell it was drawn for,
// the caret it reported, and the measured width of its text.
type cellField struct {
	id     uint64
	r, col int
	cursor uint64
	textW  float64
}

// clickPlace is a point on screen waiting for the cells to have one.
type clickPlace struct {
	x, y   float32
	frames int
	ok     bool
}

// tableGeometry is where the open table's cells were drawn last frame, read
// back from the probe each of them carries.
type tableGeometry struct {
	start, rows, cols int
	seq               uint64
	// rowH is each row's height, the tallest of its texts: a cell fills its
	// row whatever it holds, so a click beside a short text still hits it.
	rowH  []float32
	moved bool
	// wide is the cell drawn wider than its column, by wideBy, or -1.
	wide   int
	wideBy float32
}

// textRect is the screen rect of a cell's text; cellRect with its padding.
func (g *tableGeometry) textRect(r, col int) (v c.UiRectValue, ok bool) {
	if g.seq == 0 || r < 0 || col < 0 || r >= g.rows || col >= g.cols {
		return
	}
	v, ok = c.CurrentApplicationState.StateManager.GetUiRect(g.seq + uint64(r*g.cols+col))
	if g.wide == r*g.cols+col {
		v.MaxX -= g.wideBy
	}
	return
}

func (g *tableGeometry) cellRect(r, col int) (v c.UiRectValue, ok bool) {
	if v, ok = g.textRect(r, col); ok {
		x, y := markdown.TableCellPadding()
		v.MinX, v.MaxX = v.MinX-x, v.MaxX+x
		v.MinY, v.MaxY = v.MinY-y, v.MinY+g.rowH[r]+y
	}
	return
}

// cellNear is the cell at a point, or the nearest one.
func (g *tableGeometry) cellNear(x, y float32) (r, col int, ok bool) {
	if _, ok = g.textRect(0, 0); !ok {
		return
	}
	for ; r < g.rows-1; r++ {
		if v, has := g.cellRect(r, 0); has && y <= v.MaxY {
			break
		}
	}
	for ; col < g.cols-1; col++ {
		if v, has := g.cellRect(0, col); has && x <= v.MaxX {
			break
		}
	}
	return r, col, true
}

// forgetHeights lets every row take the height of what is in it again, for
// when the rows moved: a frame at another row's height is a visible jump.
// The rects at hand are still the old rows', so the next update skips them.
func (g *tableGeometry) forgetHeights() {
	clear(g.rowH)
	g.moved = true
}

// update reads last frame's rects for the block at start and reports whether
// the rows' heights moved.
func (g *tableGeometry) update(start, rows, cols int) (moved bool) {
	if g.start != start || g.rows != rows || g.cols != cols {
		*g = tableGeometry{start: start, rows: rows, cols: cols, rowH: make([]float32, rows), wide: -1}
		return true
	}
	if g.moved {
		g.moved = false
		return true
	}
	for r := range g.rowH {
		h := float32(0)
		for col := 0; col < cols; col++ {
			if v, ok := g.textRect(r, col); ok {
				h = max(h, v.MaxY-v.MinY)
			}
		}
		if abs32(h-g.rowH[r]) > 0.5 {
			g.rowH[r], moved = h, true
		}
	}
	return
}

// setFocus makes (r, col) the current cell and puts the caret at its end on
// the next emit, or at char when that is not negative.
func (t *tableState) setFocus(r, col, char int) {
	t.focusR, t.focusC, t.focusChar, t.focus = r, col, char, true
	t.place = clickPlace{}
}

// positionOf is the cell the field with id was drawn for last frame.
func (t *tableState) positionOf(id uint64) (r, col int, ok bool) {
	return t.field.r, t.field.col, id != 0 && t.field.id == id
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
// nothing. The rows moved under the field, so it rebinds.
func (e *Editor) tableOp(op func() bool) {
	if !op() {
		return
	}
	e.sub.rebind = true
	e.grid.forgetHeights()
	e.sealNext = true
	e.applySubWriteBack()
	// An operation whose bytes came out the same spliced nothing; the
	// seal it asked for must not fall on the next typing.
	e.sealNext = false
}

// applyTableKeys applies the keys the current cell captured in one frame, in
// order: each acts on the cell the one before it went to. Keys behind one
// that left the table, or that undid what the fields were loaded from, are
// dropped.
func (e *Editor) applyTableKeys(keys []c.CapturedKey) {
	t := &e.sub.tbl
	r, col, cursor := t.field.r, t.field.col, t.field.cursor
	for _, k := range keys {
		if t.focus {
			r, col = t.focusR, t.focusC
			if ch := t.focusChar; r < len(t.rows) && col < t.cols() {
				if n := utf8.RuneCountInString(t.rows[r][col]); ch < 0 || ch > n {
					ch = n
				}
				cursor = c.PackCursorRange(ch, ch)
			}
		}
		if r >= len(t.rows) || col >= t.cols() {
			return
		}
		if k.Code == keycodes.Escape && !e.menu.open {
			e.selectCurrent()
			return
		}
		e.applyTableKey(r, col, cursor, k)
		if !e.editing || e.pendingFocus || t.insert.ok {
			return
		}
	}
}

// applyTableKey runs one key in the cell (r, col) with the caret at cursor.
func (e *Editor) applyTableKey(r, col int, cursor uint64, k c.CapturedKey) {
	if e.applyMenuKey(k) {
		return
	}
	t := &e.sub.tbl
	cur := t.rows[r][col]
	lo, hi := c.UnpackCursorRange(cursor)
	last := len(t.rows) - 1
	switch {
	case k.Command():
		switch k.Code {
		case keycodes.KeyZ:
			e.Undo()
		case keycodes.KeyY:
			e.Redo()
		case keycodes.ArrowUp:
			e.tableOp(func() bool { return t.moveCurrentRow(r, r-1) })
		case keycodes.ArrowDown:
			e.tableOp(func() bool { return t.moveCurrentRow(r, r+2) })
		case keycodes.ArrowLeft:
			e.tableOp(func() bool { return t.moveCurrentColumn(col, col-1) })
		case keycodes.ArrowRight:
			e.tableOp(func() bool { return t.moveCurrentColumn(col, col+2) })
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

// moveCurrentRow and moveCurrentColumn move a row or a column into a gap and
// take the caret along.
func (t *tableState) moveCurrentRow(r, gap int) (moved bool) {
	if gap < 1 {
		return
	}
	to, moved := t.moveRowTo(r, gap)
	if moved {
		t.setFocus(to, t.focusC, -1)
	}
	return moved
}

func (t *tableState) moveCurrentColumn(col, gap int) (moved bool) {
	if gap < 0 {
		return
	}
	to, moved := t.moveColumnTo(col, gap)
	if moved {
		t.setFocus(t.focusR, to, -1)
	}
	return moved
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

// tableView is the table as the renderer has it. Without one — the parse
// sees no table where the fields do — the columns take the same width
// estimate and the cells show their source.
func (e *Editor) tableView(blk block) (v markdown.TableCells) {
	t := &e.sub.tbl
	v, ok := e.doc.TableCells(blk.docIndex)
	if ok && v.Cols == t.cols() {
		return v
	}
	v = markdown.TableCells{Cols: t.cols(), Header: t.rows[0][:t.cols()]}
	for _, n := range t.widestCells() {
		v.Widths = append(v.Widths, markdown.TableColumnInitialWidth(n, t.cols()))
	}
	for _, r := range t.rows[1:] {
		v.Cells = append(v.Cells, r[:t.cols()]...)
	}
	return v
}

func (e *Editor) renderTableSub(blk block) {
	t, g := &e.sub.tbl, &e.grid
	cols := t.cols()
	t.focusR, t.focusC = clampInt(t.focusR, 0, len(t.rows)-1), clampInt(t.focusC, 0, cols-1)
	if g.update(blk.start, len(t.rows), cols) {
		c.RequestRepaint()
	}
	e.placeClick()
	view := e.tableView(blk)

	picked, menu := cellInsert{}, false
	t.field.id = 0
	g.seq, g.wide = e.ids.ProbeSeq("cells"), -1
	c.UiSetItemSpacing(0, markdown.TableRowGap())
	for range c.Grid(e.ids.PrepareStr("grid")).NumColumns(uint32(cols)).Striped(true).KeepIter() {
		for r := range t.rows {
			for range c.IdScope(e.ids.PrepareSeq(uint64(r))) {
				for col := 0; col < cols; col++ {
					var flags c.ResponseFlagsE
					if r == t.focusR && col == t.focusC && !t.place.ok {
						flags = e.renderCellField(r, col, view)
					} else if flags = e.renderCellText(r, col, view); flags.HasPrimaryClicked() {
						picked = cellInsert{r: r, col: col, ok: true}
					}
					if flags.HasSecondaryClicked() {
						picked, menu = cellInsert{r: r, col: col, ok: true}, true
					}
				}
			}
			c.EndRow()
		}
	}
	t.focus = false
	if picked.ok {
		if picked.r != t.focusR || picked.col != t.focusC {
			t.setFocus(picked.r, picked.col, -1)
		}
		e.menu.close()
		c.RequestRepaint()
	}
	if p := c.CurrentApplicationState.StateManager.GetPointer(); menu && p.Valid {
		e.openTableMenu(tableMenuCell, p.X, p.Y)
	}
}

// placeClick turns the click that opened the table into its current cell,
// once the cells have been drawn; a click that finds none puts the caret in
// the last cell, where opening a block puts it.
func (e *Editor) placeClick() {
	t := &e.sub.tbl
	if !t.place.ok {
		return
	}
	if r, col, ok := e.grid.cellNear(t.place.x, t.place.y); ok {
		t.setFocus(r, col, -1)
		return
	}
	if t.place.frames++; t.place.frames > 2 {
		t.setFocus(len(t.rows)-1, t.cols()-1, -1)
	}
	c.RequestRepaint()
}

// cellBody draws the inside of a cell's frame: content where the renderer
// has the text, probed for its natural height, in a cell as tall as its row.
func (e *Editor) cellBody(r, col int, view markdown.TableCells, content func()) {
	c.UiSetMinHeight(e.grid.rowH[r])
	view.Cell(col, func() {
		content()
		c.CaptureUiRect(e.grid.seq + uint64(r*e.grid.cols+col))
	})
}

func (e *Editor) renderCellText(r, col int, view markdown.TableCells) c.ResponseFlagsE {
	x, y := markdown.TableCellPadding()
	f := c.Frame(e.ids.PrepareSeq(uint64(col))).InnerMarginSides(x, x, y, y).SenseClick().HoverCursorPointer()
	if r == 0 {
		f = f.Fill(markdown.TableHeaderFill())
	}
	for range f.KeepIter() {
		e.cellBody(r, col, view, func() { view.Label(view.Text(r, col), r == 0) })
	}
	return c.CurrentApplicationState.StateManager.GetResponseByIdRaw(f.Id())
}

// renderCellField is the current cell: a field over its source, wrapping at
// the column's width as the text it stands for does. The field is a multiline
// one because a single-line field flattens the newlines of a paste to spaces,
// and the paste of a block of cells is the one way more than one row gets in;
// Enter is captured, so no newline is typed.
func (e *Editor) renderCellField(r, col int, view markdown.TableCells) (flags c.ResponseFlagsE) {
	t := &e.sub.tbl
	text := t.rows[r][col]
	if t.focus {
		ch := t.focusChar
		if n := utf8.RuneCountInString(text); ch < 0 || ch > n {
			ch = n
		}
		t.field.cursor = c.PackCursorRange(ch, ch)
	}
	mask := tableKeyMask
	lo, hi := c.UnpackCursorRange(t.field.cursor)
	if lo == hi && lo == 0 {
		mask |= keycodes.MaskOf(keycodes.ArrowLeft)
	}
	if lo == hi && int(lo) >= utf8.RuneCountInString(text) {
		mask |= keycodes.MaskOf(keycodes.ArrowRight)
	}

	x, y := markdown.TableCellPadding()
	width, wideBy := e.cellFieldWidth(text, view, col, x-cellRing)
	if wideBy > 0 {
		e.grid.wide, e.grid.wideBy = r*e.grid.cols+col, wideBy
		view.Widths = slices.Clone(view.Widths)
		view.Widths[col] += wideBy
	}
	f := c.Frame(e.ids.PrepareSeq(uint64(col))).InnerMarginSides(x-cellRing, x-cellRing-wideBy, y-cellRing, y-cellRing).Stroke(cellRing, subStroke)
	if r == 0 {
		f = f.Fill(markdown.TableHeaderFill())
	}
	for range f.KeepIter() {
		e.cellBody(r, col, view, func() {
			te := c.TextEdit(e.ids.PrepareStr("field"), text, true).
				Frame(false).
				DesiredRows(1).
				DesiredWidth(width).
				ReportCursor().
				CaptureKeys(uint64(mask)).
				CaptureTab().LockFocus(true).
				CaptureKeyChords(uint64(tableChordMask), uint8(keycodes.ModCommand))
			if t.insert.ok && t.insert.r == r && t.insert.col == col {
				te = te.InsertAtCursor(t.insert.text)
			}
			t.insert = cellInsert{}
			if t.focus {
				te = te.SetCursor(t.field.cursor, true)
			}
			t.field.id, t.field.r, t.field.col = te.Id(), r, col
			flags = te.SendRespValCursor(&t.rows[r][col], &t.field.cursor)
			if e.sub.rebind {
				c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&t.rows[r][col])
			}
		})
	}
	return
}

// cellFieldWidth is the field's width: the column's where the text starts at
// its left edge. A field has no alignment of its own, so in a centred or a
// right-aligned column it is as wide as its text, with room for the next
// character, and the cell's layout puts it where the text was. At the right
// that room is the cell's padding, which the field reaches into by over.
func (e *Editor) cellFieldWidth(text string, view markdown.TableCells, col int, pad float32) (w, over float32) {
	w = view.Widths[col]
	if view.Leading(col) {
		return
	}
	if view.Trailing(col) {
		over = pad
	}
	pt := styletokens.ScaledPt(styletokens.BodyPt, styletokens.ActiveDensity())
	seq := e.ids.ProbeSeq("text-width")
	c.MeasureTextSizeBind(seq, seq+1, text, pt, false, &e.sub.tbl.field.textW, nil)
	return clampF32(float32(e.sub.tbl.field.textW)+max(over, pt/2), pt, w+over), over
}

func clampF32(v, lo, hi float32) float32 { return max(lo, min(v, hi)) }

// responseOf is last frame's response of a widget drawn under id.
func responseOf(id uint64) c.ResponseFlagsE {
	return c.CurrentApplicationState.StateManager.GetResponse(widgethandle.Make(id))
}
