package legend

import (
	"math"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// Cell is one value in a table legend's row: the text drawn, and the number
// the row sorts by under its column. NaN sorts last either way.
type Cell struct {
	Text  string
	Value float64
}

// MakeCell is a Cell of text that sorts by value.
func MakeCell(text string, value float64) Cell { return Cell{Text: text, Value: value} }

// PaintText's horizontal anchors.
const (
	anchorLeft  uint8 = 0
	anchorRight uint8 = 2
)

// minTableRows is the fewest rows a capped table still shows, the "+N more"
// line included.
const minTableRows = 3

// tableGeom is a table legend's layout, relative to the box's top-left. The
// first row is the header; item rows follow; a last line says how many
// items did not fit.
type tableGeom struct {
	w, h   float32
	labelW float32   // the label column, without the swatch and padding
	colX   []float32 // each value column's right edge
	colW   []float32
	shown  int // items drawn; the rest are summarised by the "+N more" line
}

// tableLayout measures a table legend: a header of st.Columns, then one row
// per item with its swatch, label and cells. The label column shrinks, its
// labels shortened with "…", to keep the box within MaxWidth; rows past
// MaxHeight become a "+N more" line. st must have its defaults filled in.
func tableLayout(items []Item, st Style) (g tableGeom) {
	if len(items) == 0 {
		return
	}
	cw := func(s string) float32 { return st.TextWidth(s, st.FontSize) }
	g.colW = make([]float32, len(st.Columns))
	for k, h := range st.Columns {
		g.colW[k] = cw(h + " " + icons.PhCaretDown)
	}
	for i := range items {
		g.labelW = max(g.labelW, cw(items[i].Label))
		for k := range min(len(items[i].Cells), len(g.colW)) {
			g.colW[k] = max(g.colW[k], cw(items[i].Cells[k].Text))
		}
	}
	lead := st.Padding*3 + st.Swatch
	values := float32(0)
	for _, w := range g.colW {
		values += st.Padding*itemGap + w
	}
	if st.MaxWidth > 0 {
		g.labelW = max(min(g.labelW, st.MaxWidth-lead-values-st.Padding), cw("…")*3)
	}
	x := lead + g.labelW
	g.colX = make([]float32, len(g.colW))
	for k, w := range g.colW {
		x += st.Padding*itemGap + w
		g.colX[k] = x
	}
	g.w = x + st.Padding

	g.shown = len(items)
	lines := 1 + g.shown
	if st.MaxHeight > 0 {
		fit := int((st.MaxHeight - st.Padding*2) / st.RowHeight)
		fit = max(fit, minTableRows+1)
		if lines > fit {
			g.shown = fit - 2 // the header and the "+N more" line
			lines = fit
		}
	}
	g.h = st.Padding*2 + float32(lines)*st.RowHeight
	return
}

// rowY is the top of item row i (0-based), below the header.
func (g tableGeom) rowY(st Style, i int) float32 {
	return st.Padding + float32(i+1)*st.RowHeight
}

// shorten cuts s with "…" to fit w at the style's font size.
func shorten(s string, w float32, st Style) string {
	if st.TextWidth(s, st.FontSize) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 && st.TextWidth(string(r)+"…", st.FontSize) > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// paintTable is Paint for a table legend.
func paintTable(items []Item, x, y float32, st Style) (w, h float32) {
	g := tableLayout(items, st)
	if len(items) == 0 {
		return
	}
	c.PaintRectFilled(x, y, x+g.w, y+g.h, st.Rounding, st.Background).Send()
	c.PaintRectStroke(x, y, x+g.w, y+g.h, st.Rounding, st.Border, styletokens.StrokeHair).Send()
	text := func(tx, ty float32, ax uint8, s string, col color.Color) {
		t := c.PaintText(tx, ty, ax, 1, s, st.FontSize, col)
		if st.Monospace {
			t = t.Monospace()
		}
		t.Send()
	}
	// The header: the column names, the sorted one marked.
	hy := y + st.Padding + st.RowHeight/2
	for k, name := range st.Columns {
		if st.SortColumn == k+1 {
			if st.SortDesc {
				name += " " + icons.PhCaretDown
			} else {
				name += " " + icons.PhCaretUp
			}
		}
		text(x+g.colX[k], hy, anchorRight, name, st.TextHidden)
	}
	sepY := y + st.Padding + st.RowHeight
	c.PaintLine(x+st.Padding, sepY, x+g.w-st.Padding, sepY, st.Border, styletokens.StrokeHair).Send()
	for i := range g.shown {
		it := &items[i]
		ry := y + g.rowY(st, i)
		sw, txt := it.Color, st.Text
		if it.Hidden {
			sw, txt = dimmed(it.Color), st.TextHidden
		}
		c.PaintRectFilled(x+st.Padding, ry+(st.RowHeight-st.Swatch)/2, x+st.Padding+st.Swatch, ry+(st.RowHeight+st.Swatch)/2, min(st.Rounding, st.Swatch/2), sw).Send()
		text(x+st.Padding*2+st.Swatch, ry+st.RowHeight/2, anchorLeft, shorten(it.Label, g.labelW, st), txt)
		for k := range min(len(it.Cells), len(g.colX)) {
			text(x+g.colX[k], ry+st.RowHeight/2, anchorRight, it.Cells[k].Text, txt)
		}
	}
	if more := len(items) - g.shown; more > 0 {
		ry := y + g.rowY(st, g.shown)
		text(x+st.Padding*2+st.Swatch, ry+st.RowHeight/2, anchorLeft, "+"+strconv.Itoa(more)+" more", st.TextHidden)
	}
	return g.w, g.h
}

// emitTableSense is EmitSense for a table legend: a sense region and a
// naming hit region per drawn row, as the list has, and one per column
// header, which a click sorts by.
func emitTableSense(ids *c.WidgetIdStack, prefix string, items []Item, x, y float32, st Style) {
	g := tableLayout(items, st)
	for i := range g.shown {
		it := &items[i]
		ry := y + g.rowY(st, i)
		c.PaintSenseRegion(ids.PrepareStr(prefix+it.key()), x, ry, g.w, st.RowHeight).Send()
		if it.Label != "" {
			c.PaintHitRect(ids.PrepareStr(prefix+it.key()+nameSuffix), x, ry, x+g.w, ry+st.RowHeight).
				Label(it.Label).Tooltip(cellsTip(st.Columns, it.Cells) + rowTip(it.Hidden)).Send()
		}
	}
	left := x + st.Padding*2 + st.Swatch + g.labelW
	for k, name := range st.Columns {
		ky := columnKey(prefix, k)
		c.PaintSenseRegion(ids.PrepareStr(ky), left, y+st.Padding, x+g.colX[k]-left, st.RowHeight).Send()
		c.PaintHitRect(ids.PrepareStr(ky+nameSuffix), left, y+st.Padding, x+g.colX[k], y+st.Padding+st.RowHeight).
			Label("sort by " + name).Tooltip("Click to sort by " + name + ".").Send()
		left = x + g.colX[k]
	}
}

// columnKey keys column k's header region under prefix. The unit separator
// keeps it apart from any row's key.
func columnKey(prefix string, k int) string {
	return prefix + "\x1fcol" + strconv.Itoa(k)
}

// cellsTip spells a row's cells for its tooltip and accessibility node:
// "Min 1.2 ms · Max 9.8 ms. ".
func cellsTip(columns []string, cells []Cell) string {
	if len(cells) == 0 || len(columns) == 0 {
		return ""
	}
	var b strings.Builder
	for k := range min(len(cells), len(columns)) {
		if k > 0 {
			b.WriteString(" · ")
		}
		b.WriteString(columns[k])
		b.WriteByte(' ')
		b.WriteString(cells[k].Text)
	}
	b.WriteString(". ")
	return b.String()
}

// ReadColumn returns the header column (0-based) the previous frame's input
// clicked in a table legend stamped under ids and prefix, or -1.
func ReadColumn(sm *c.StateManager, ids *c.WidgetIdStack, prefix string, columns int) (clicked int) {
	for k := range columns {
		if sm.GetResponse(widgethandle.Make(ids.PrepareStr(columnKey(prefix, k)).Derive())).HasPrimaryClicked() {
			return k
		}
	}
	return -1
}

// NextSort is the sort a click on column k (1-based) moves to from (column,
// desc): a new column sorts ascending, then descending, then not at all.
func NextSort(column int, desc bool, k int) (nextColumn int, nextDesc bool) {
	switch {
	case column != k:
		return k, false
	case !desc:
		return k, true
	default:
		return 0, false
	}
}

// SortItems orders items by their cell under column (1-based), descending
// when desc, keeping the given order among equal values; NaN and a missing
// cell go last. Column 0 leaves the order alone.
func SortItems(items []Item, column int, desc bool) {
	if column <= 0 {
		return
	}
	val := func(it *Item) float64 {
		if column > len(it.Cells) {
			return math.NaN()
		}
		return it.Cells[column-1].Value
	}
	// An insertion sort: stable, allocation-free, and a legend is short.
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && before(val(&items[j]), val(&items[j-1]), desc); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// before says whether a sorts strictly ahead of b.
func before(a, b float64, desc bool) bool {
	switch {
	case math.IsNaN(a):
		return false
	case math.IsNaN(b):
		return true
	case desc:
		return a > b
	default:
		return a < b
	}
}
