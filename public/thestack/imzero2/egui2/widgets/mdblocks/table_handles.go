package mdblocks

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// What hangs on the open table's edge (ADR-0437): a handle at the left of
// the current row and one above the current column — a click opens its menu, a
// drag moves the row or the column — and a plus below the last row and beside
// the last column. They are drawn after every block, at the place the cells
// had last frame, so they take no room in the document; and relative to the
// Ui they are drawn in, probed the same frame, so a scroll moves them with
// the table.
//
// A handle is one frame that senses a click and a drag. A menu button would
// not do: a frame that senses a drag over it takes the click as well. So the
// menu is a popup of the editor's, like the slash menu, and its keys arrive
// through the current cell, which keeps the keyboard.

type tableMenuE uint8

const (
	tableMenuRow tableMenuE = iota
	tableMenuColumn
	tableMenuCell
)

// tableMenu is the open menu and its highlighted item.
type tableMenu struct {
	kind   tableMenuE
	anchor anchorSeq
	x, y   float32
	open   bool
	sel    int
}

func (m *tableMenu) close() {
	m.open = false
	m.anchor.hide()
}

// tableDrag is a row or a column on its way to another gap.
type tableDrag struct {
	row    bool
	from   int
	gap    int
	active bool
}

// tableMenuItem is one item: disabled while why is set, which says why.
type tableMenuItem struct {
	key, label, shortcut, why string
	checked                   bool
	// section starts a group of items.
	section bool
	do      func()
}

func (e *Editor) openTableMenu(kind tableMenuE, x, y float32) {
	e.menu.close()
	e.menu = tableMenu{kind: kind, anchor: e.menu.anchor, x: x, y: y, open: true, sel: -1}
	// The click took the keyboard from the cell; the menu's keys come
	// through it.
	t := &e.sub.tbl
	if !t.focus {
		lo, _ := c.UnpackCursorRange(t.field.cursor)
		t.setFocus(t.focusR, t.focusC, int(lo))
	}
	c.RequestRepaint()
}

const (
	whyHeaderAbove = "The header is always the first row."
	whyHeaderMove  = "The header stays the first row."
	whyFirst       = "It is already the first."
	whyLast        = "It is already the last."
	whyOnlyRow     = "A table keeps at least one row."
	whyOnlyColumn  = "A table keeps at least one column."
	whyNothingSort = "There are no rows to order yet."
)

// tableMenuItems lists the menu of the current cell's row, column or both.
// Every item is listed in every state.
func (e *Editor) tableMenuItems(kind tableMenuE) (items []tableMenuItem) {
	if kind != tableMenuColumn {
		items = e.rowMenuItems()
	}
	if kind != tableMenuRow {
		cols := e.columnMenuItems()
		cols[0].section = len(items) > 0
		items = append(items, cols...)
	}
	t := &e.sub.tbl
	return append(items, tableMenuItem{key: "copy-table", label: "Copy table", section: true, do: func() { e.copyRequest = tsv(t.rows) }})
}

// structural is an operation on the rows, applied at the start of the next
// frame.
func (e *Editor) structural(op func() bool) func() {
	return func() { e.sub.tbl.op = op }
}

func (e *Editor) rowMenuItems() []tableMenuItem {
	t := &e.sub.tbl
	r, col := t.focusR, t.focusC
	last := len(t.rows) - 1
	above, up, down, del := "", "", "", ""
	switch {
	case r == 0:
		above, up, down = whyHeaderAbove, whyHeaderMove, whyHeaderMove
	case r == 1:
		up = whyFirst
	}
	if r == last && r > 0 {
		down = whyLast
	}
	if last == 0 {
		del = whyOnlyRow
	}
	insert := func(at int) func() {
		return e.structural(func() bool { t.insertRow(at); t.setFocus(at, col, -1); return true })
	}
	return []tableMenuItem{
		{key: "ins-above", label: "Insert row above", why: above, do: insert(r)},
		{key: "ins-below", label: "Insert row below", do: insert(r + 1)},
		{key: "move-up", label: "Move row up", shortcut: "Ctrl+↑", why: up, do: e.structural(func() bool { return t.moveCurrentRow(r, r-1) })},
		{key: "move-down", label: "Move row down", shortcut: "Ctrl+↓", why: down, do: e.structural(func() bool { return t.moveCurrentRow(r, r+2) })},
		{key: "copy-row", label: "Copy row", do: func() { e.copyRequest = tsv(t.rows[r : r+1]) }},
		{key: "del-row", label: "Delete row", why: del, do: e.structural(func() bool {
			ok := t.deleteRow(r)
			t.setFocus(min(r, len(t.rows)-1), col, -1)
			return ok
		})},
	}
}

func (e *Editor) columnMenuItems() (items []tableMenuItem) {
	t := &e.sub.tbl
	r, col := t.focusR, t.focusC
	left, right, del, sort := "", "", "", ""
	if col == 0 {
		left = whyFirst
	}
	if col == t.cols()-1 {
		right = whyLast
	}
	if t.cols() == 1 {
		del = whyOnlyColumn
	}
	if len(t.rows) <= 2 {
		sort = whyNothingSort
	}
	insert := func(at int) func() {
		return e.structural(func() bool { t.insertColumn(at); t.setFocus(r, at, -1); return true })
	}
	items = []tableMenuItem{
		{key: "ins-left", label: "Insert column left", do: insert(col)},
		{key: "ins-right", label: "Insert column right", do: insert(col + 1)},
		{key: "move-left", label: "Move column left", shortcut: "Ctrl+←", why: left, do: e.structural(func() bool { return t.moveCurrentColumn(col, col-1) })},
		{key: "move-right", label: "Move column right", shortcut: "Ctrl+→", why: right, do: e.structural(func() bool { return t.moveCurrentColumn(col, col+2) })},
	}
	cur := alignOf(t.align[col])
	for i, a := range [...]struct {
		key, label string
		al         alignE
	}{{"al-none", "Default alignment", alignNone}, {"al-left", "Align left", alignLeft}, {"al-center", "Align center", alignCenter}, {"al-right", "Align right", alignRight}} {
		items = append(items, tableMenuItem{key: a.key, label: a.label, checked: cur == a.al, section: i == 0,
			do: e.structural(func() bool { t.setAlign(col, a.al); return true })})
	}
	return append(items,
		tableMenuItem{key: "sort-asc", label: "Sort rows ascending", why: sort, section: true, do: e.structural(func() bool { t.sortBody(col, false); return true })},
		tableMenuItem{key: "sort-desc", label: "Sort rows descending", why: sort, do: e.structural(func() bool { t.sortBody(col, true); return true })},
		tableMenuItem{key: "del-col", label: "Delete column", why: del, section: true, do: e.structural(func() bool {
			ok := t.deleteColumn(col)
			t.setFocus(r, min(col, t.cols()-1), -1)
			return ok
		})})
}

// applyMenuKey is a key while the menu is open: the arrows move the
// highlight past the disabled items, Enter chooses, Escape closes. Any other
// key closes the menu and goes to the cell.
func (e *Editor) applyMenuKey(k c.CapturedKey) bool {
	m := &e.menu
	if !m.open {
		return false
	}
	items := e.tableMenuItems(m.kind)
	step := 0
	switch {
	case k.Command():
	case k.Code == keycodes.ArrowDown:
		step = 1
	case k.Code == keycodes.ArrowUp:
		step = -1
	case k.Code == keycodes.Escape:
		m.close()
		return true
	case k.Code == keycodes.Enter && m.sel >= 0 && m.sel < len(items):
		m.close()
		items[m.sel].do()
		return true
	}
	if step == 0 {
		m.close()
		return false
	}
	at := m.sel
	if at < 0 && step < 0 {
		at = 0
	}
	for range items {
		at = (at + step + len(items)) % len(items)
		if items[at].why == "" {
			m.sel = at
			break
		}
	}
	return true
}

var (
	atomsRowHandle    = c.Atoms().BeginRichText(icons.PhDotsSixVertical).Small().End().Keep()
	atomsColumnHandle = c.Atoms().BeginRichText(icons.PhDotsSix).Small().End().Keep()
	atomsPlus         = c.Atoms().BeginRichText(icons.PhPlus).Small().End().Keep()

	handleFill   = color.Hex(styletokens.NeutralBgSurface.AsHex())
	handleStroke = color.Hex(styletokens.NeutralBorderDefault.AsHex())
	dropLine     = color.Hex(styletokens.AccentStrong.AsHex())

	// The menu items' labels, retained on first use.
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

const (
	tipRowHandle    = "Row: click for its menu, drag to move it."
	tipColumnHandle = "Column: click for its menu, drag to move it."
	tipAddRow       = "Add a row at the end. Tab in the last cell does the same."
	tipAddColumn    = "Add a column at the end."
)

const tableMenuWidth float32 = 220

// The handles' sizes along and across the edge they sit on, and how much of
// them lies over the cells' padding.
const (
	rowHandleWidth  float32 = 14
	colHandleHeight float32 = 17
	handleLength    float32 = 24
	handleOverlap   float32 = 2
	// Above the table there may be no more than a paragraph's gap.
	colHandleOverlap float32 = 4
	// glyphHeight is about a small label's row height, to centre it by.
	glyphHeight float32 = 15
)

// renderTableHandles draws the handles, the pluses and the open menu for the
// open table. origin is the probe of the Ui it is called in.
func (e *Editor) renderTableHandles(origin uint64) {
	if e.sub.kind != subKindTable || !e.editing {
		e.menu.close()
		return
	}
	t, g := &e.sub.tbl, &e.grid
	o, ok := c.CurrentApplicationState.StateManager.GetUiRect(origin)
	first, ok1 := g.cellRect(0, 0)
	corner, ok2 := g.cellRect(g.rows-1, g.cols-1)
	cur, ok3 := g.cellRect(t.focusR, t.focusC)
	if !ok || !ok1 || !ok2 || !ok3 || g.rows != len(t.rows) || g.cols != t.cols() {
		return
	}
	for range c.IdScope(e.ids.PrepareStr("table-edge")) {
		// Read before the handles: a click on a handle is one outside the menu.
		wasOpen, kind := e.menu.open, e.menu.kind
		e.renderTableMenu()

		w, h := rowHandleWidth, colHandleHeight
		left, top := first.MinX-w+handleOverlap, first.MinY-h+colHandleOverlap
		midY := (cur.MinY + cur.MaxY) / 2
		row := e.handle("row", "Row menu", tipRowHandle, atomsRowHandle, o, left, midY-handleLength/2, w, handleLength, t.focusR > 0)
		midX := (cur.MinX + cur.MaxX) / 2
		addRow := e.handle("add-row", "Add row", tipAddRow, atomsPlus, o, (first.MinX+corner.MaxX)/2-handleLength/2, corner.MaxY, handleLength, h, false)
		addCol := e.handle("add-column", "Add column", tipAddColumn, atomsPlus, o, corner.MaxX, (first.MinY+corner.MaxY)/2-handleLength/2, w, handleLength, false)
		// Last: above a table that opens the text it reaches past the Ui's
		// origin, which every handle is placed from.
		col := e.columnHandle(o, midX-handleLength/2, top)

		switch {
		case row.HasPrimaryClicked() && !(wasOpen && kind == tableMenuRow):
			e.openTableMenu(tableMenuRow, left, midY+handleLength/2+linkDrop)
		case col.HasPrimaryClicked() && !(wasOpen && kind == tableMenuColumn):
			e.openTableMenu(tableMenuColumn, midX-handleLength/2, first.MinY+colHandleOverlap+linkDrop)
		case addRow.HasPrimaryClicked():
			t.op = func() bool { t.insertRow(len(t.rows)); t.setFocus(len(t.rows)-1, 0, -1); return true }
		case addCol.HasPrimaryClicked():
			t.op = func() bool { t.insertColumn(t.cols()); t.setFocus(0, t.cols()-1, -1); return true }
		}
		e.trackDrag(row, col, first, corner)
	}
}

// handlesBelow is how far the handles drawn this frame reach below the blocks.
func (e *Editor) handlesBelow(origin uint64) float32 {
	if e.sub.kind != subKindTable || !e.editing {
		return 0
	}
	o, ok := c.CurrentApplicationState.StateManager.GetUiRect(origin)
	corner, ok2 := e.grid.cellRect(e.grid.rows-1, e.grid.cols-1)
	if !ok || !ok2 {
		return 0
	}
	return max(corner.MaxY+colHandleHeight-o.MaxY, 0)
}

// columnHandle draws the current column's handle. Where it reaches above the
// blocks, a frame with that much negative margin keeps it from pushing up the
// top of what the host drew the editor in.
func (e *Editor) columnHandle(o c.UiRectValue, x, y float32) (resp c.ResponseFlagsE) {
	draw := func(o c.UiRectValue) c.ResponseFlagsE {
		return e.handle("column", "Column menu", tipColumnHandle, atomsColumnHandle, o, x, y, handleLength, colHandleHeight, true)
	}
	over := o.MinY - y
	if over <= 0 {
		return draw(o)
	}
	for range c.Frame(e.ids.PrepareStr("raise")).InnerMargin(0).OuterMarginSides(0, 0, -over, 0).KeepIter() {
		seq := e.ids.ProbeSeq("raised")
		raised, ok := c.CurrentApplicationState.StateManager.GetUiRect(seq)
		c.CaptureUiRect(seq)
		if !ok {
			c.RequestRepaint()
			continue
		}
		resp = draw(raised)
	}
	return
}

// handle draws one pill at (x, y) on screen and returns its response.
func (e *Editor) handle(key, name, tip string, glyph typed.RetainedFffiHolderTyped[c.AtomsS], o c.UiRectValue, x, y, w, h float32, drags bool) c.ResponseFlagsE {
	x, y = x-o.MinX, y-o.MinY
	var id uint64
	for range c.AllocateUiAtRect(x, y, x+w, y+h).KeepIter() {
		for range c.AccessibleRegion(name).KeepIter() {
			for range c.HoverText(tip).KeepIter() {
				f := c.Frame(e.ids.PrepareStr(key)).Fill(handleFill).Stroke(styletokens.StrokeHair, handleStroke).
					CornerRadius(styletokens.RoundingSm).InnerMargin(0).OuterMargin(0).SenseClick().HoverCursorPointer()
				if drags {
					f = f.SenseDrag()
				}
				id = f.Id()
				for range f.KeepIter() {
					// The stroke is outside the content.
					w, h := w-2*styletokens.StrokeHair, h-2*styletokens.StrokeHair
					c.UiSetMinWidth(w)
					c.UiSetMinHeight(h)
					if h > glyphHeight {
						c.AddSpace((h - glyphHeight) / 2)
					}
					for range c.UiWithLayout().MainDirTopDown().CrossAlignCenter().KeepIter() {
						c.LabelAtoms(glyph).Selectable(false).Send()
					}
				}
			}
		}
	}
	return c.CurrentApplicationState.StateManager.GetResponseByIdRaw(id)
}

func (e *Editor) renderTableMenu() {
	m := &e.menu
	if !m.open {
		return
	}
	items := e.tableMenuItems(m.kind)
	frameId := uint64(0)
	e.popup("table-menu", m.anchor.at(m.x, m.y), m.x, m.y, func() {
		f := c.Frame(e.ids.PrepareStr("body")).InnerMargin(0).OuterMargin(0)
		frameId = f.Id()
		for range f.KeepIter() {
			// A separator is as wide as it is let.
			c.UiSetMaxWidth(tableMenuWidth)
			for range c.Vertical().KeepIter() {
				for i, it := range items {
					if it.section && i > 0 {
						c.Separator().Send()
					}
					for range c.EnabledUi(it.why == "").KeepIter() {
						b := c.Button(e.ids.PrepareStr(it.key), tableItem(it.label)).Frame(true).FrameWhenInactive(false).ReserveFrame().Selected(i == m.sel)
						switch {
						case it.checked:
							b = b.ShortcutText(icons.PhCheck)
						case it.shortcut != "":
							b = b.ShortcutText(it.shortcut)
						}
						if it.why != "" {
							b = b.HoverText(it.why)
						}
						if b.SendResp().HasPrimaryClicked() && it.why == "" {
							it.do()
							m.close()
							c.RequestRepaint()
						}
					}
				}
			}
		}
	})
	if c.CurrentApplicationState.StateManager.GetResponseByIdRaw(frameId).HasClickedElsewhere() {
		m.close()
	}
}

// trackDrag follows a handle being dragged: a line marks the gap the row or
// the column would go to, and letting go moves it there. Dropping it beside
// itself changes nothing.
func (e *Editor) trackDrag(row, col c.ResponseFlagsE, first, corner c.UiRectValue) {
	t, g, d := &e.sub.tbl, &e.grid, &e.drag
	switch {
	case row.HasDragStarted():
		*d = tableDrag{row: true, from: t.focusR, gap: t.focusR, active: true}
		e.menu.close()
	case col.HasDragStarted():
		*d = tableDrag{from: t.focusC, gap: t.focusC, active: true}
		e.menu.close()
	}
	if !d.active {
		return
	}
	held := col
	if d.row {
		held = row
	}
	if p := c.CurrentApplicationState.StateManager.GetPointer(); p.Valid {
		n, at := g.cols, p.X
		if d.row {
			n, at = g.rows, p.Y
		}
		d.gap = gapNear(n, at, func(i int) (lo, hi float32) {
			if d.row {
				v, _ := g.cellRect(i, 0)
				return v.MinY, v.MaxY
			}
			v, _ := g.cellRect(0, i)
			return v.MinX, v.MaxX
		})
		if d.row {
			d.gap = max(d.gap, 1)
		}
	}
	if held.HasDragStopped() || !held.HasDragged() && !held.HasDragStarted() {
		from, gap := d.from, d.gap
		if d.row {
			t.op = func() bool { return t.moveCurrentRow(from, gap) }
		} else {
			t.op = func() bool { return t.moveCurrentColumn(from, gap) }
		}
		*d = tableDrag{}
		c.RequestRepaint()
		return
	}
	if d.row {
		y := corner.MaxY
		if v, ok := g.cellRect(d.gap, 0); ok {
			y = v.MinY
		}
		c.PaintLine(first.MinX, y, corner.MaxX, y, dropLine, styletokens.StrokeStrong).Send()
	} else {
		x := corner.MaxX
		if v, ok := g.cellRect(0, d.gap); ok {
			x = v.MinX
		}
		c.PaintLine(x, first.MinY, x, corner.MaxY, dropLine, styletokens.StrokeStrong).Send()
	}
	c.PaintAbsoluteOverlay()
	c.RequestRepaint()
}

// gapNear is the gap between n spans a position is nearest to: before the
// first span whose middle lies past it.
func gapNear(n int, at float32, span func(i int) (lo, hi float32)) int {
	for i := range n {
		if lo, hi := span(i); at < (lo+hi)/2 {
			return i
		}
	}
	return n
}
