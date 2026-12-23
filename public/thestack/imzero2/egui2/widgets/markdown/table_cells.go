package markdown

import (
	east "github.com/yuin/goldmark/extension/ast"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// TableCells is a top-level table as [RenderBlock] draws it, for an editor
// that draws the same grid with one of its cells a field: the visible text
// of the cells, the width of each column and the cells' look. A table drawn
// from it stands where the rendered one stood.
type TableCells struct {
	// Cols is the number of columns, set by the delimiter row.
	Cols int
	// Header is the header row's text, Cells the body's row by row, Cols to
	// a row. Header is empty for a header row with no text in it.
	Header, Cells []string
	// Widths are the columns' text widths in points.
	Widths []float32

	aligns []east.Alignment
}

// TableCells describes the table at index into [Doc.Blocks]; ok is false for
// a block that is no table.
func (inst *Doc) TableCells(index int) (t TableCells, ok bool) {
	if index < 0 || index >= len(inst.segments) || blockKindOf(inst.segments[index].kind) != BlockTable {
		return
	}
	s := &inst.segments[index]
	t = TableCells{Cols: int(s.tableCols), Header: s.tableHeader, Cells: s.tableCells, aligns: s.tableAligns}
	t.Widths = tableWidths(s.tableColRunes, t.Cols)
	return t, t.Cols > 0
}

// tableWidths are the text widths of a flowing table's columns.
func tableWidths(runes []uint32, cols int) (widths []float32) {
	colCap := tableColumnCap(cols)
	widths = make([]float32, cols)
	for i := range widths {
		var n uint32
		if i < len(runes) {
			n = runes[i]
		}
		widths[i] = tableColumnWidth(n, colCap)
	}
	return
}

// Text is the visible text of the cell in row r, 0 the header.
func (inst TableCells) Text(r, col int) string {
	switch i := (r-1)*inst.Cols + col; {
	case col < 0 || col >= inst.Cols:
	case r == 0 && col < len(inst.Header):
		return inst.Header[col]
	case r > 0 && i < len(inst.Cells):
		return inst.Cells[i]
	}
	return ""
}

// Leading says the column's text starts at its left edge.
func (inst TableCells) Leading(col int) bool {
	a := inst.align(col)
	return a != east.AlignRight && a != east.AlignCenter
}

// Trailing says the column's text ends at its right edge.
func (inst TableCells) Trailing(col int) bool { return inst.align(col) == east.AlignRight }

func (inst TableCells) align(col int) east.Alignment {
	if col < 0 || col >= len(inst.aligns) {
		return east.AlignNone
	}
	return inst.aligns[col]
}

// Cell lays body out as the renderer lays out the text of a cell of column
// col: as wide as the column and on the side the delimiter row names.
func (inst TableCells) Cell(col int, body func()) {
	tableCellScope(inst.Widths[col], inst.align(col), body)
}

// Label draws a cell's text as the renderer does, inside [TableCells.Cell].
func (inst TableCells) Label(text string, header bool) { tableCellLabel(text, header) }

// TableCellPadding is the space around a cell's text.
func TableCellPadding() (x, y float32) {
	d := styletokens.ActiveDensity()
	return styletokens.PaddingDefault(d), styletokens.PaddingInner(d)
}

// TableRowGap is the space between two rows; columns have none.
func TableRowGap() float32 { return styletokens.GapInline(styletokens.ActiveDensity()) }

// TableHeaderFill is the ground of a header cell.
func TableHeaderFill() color.Color { return tableHeaderBg }
