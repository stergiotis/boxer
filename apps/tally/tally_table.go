package tally

import (
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// cellKindE is what a result column holds: how its cells read and what the
// header sort compares.
type cellKindE uint8

const (
	cellText  cellKindE = iota
	cellPath            // text whose end tells more than its start
	cellBytes           // a byte count
	cellCount           // a whole number
	cellTime            // an instant, shown to the minute in UTC
)

// numeric says whether the header sort compares numbers.
func (k cellKindE) numeric() bool { return k == cellBytes || k == cellCount || k == cellTime }

// tableColumn is one column of a result table: the result field it shows and
// how: from leaves it out of a pane narrower than that; share gives it that
// part of the width the others leave.
type tableColumn struct {
	field  string
	header string
	hover  string
	kind   cellKindE
	width  float32
	share  float32
	from   float32
}

// stringTable is a small result table: the columns a tab chose of a lane's
// result, an optional tone per row, and a click report. It is what the
// History, Compare, Search, Disk usage and Integrity tabs render their lanes
// into — the rows are already strings (gloss.FormatArrowElem did the work) —
// drawn by recordtable.RenderGrid over a record that keeps numbers and times
// as numbers, so that a header sorts by the value and not by its text. A
// column whose field the result does not have is left out.
type stringTable struct {
	scopeKey string
	columns  []tableColumn
	headers  []string // the result's field names
	rows     [][]string
	// tone colours the cells of toned per row; nil or color.Transparent
	// leaves them as they are.
	tone     []color.Color
	toned    string // the field tone colours, "" for the first column
	selected int
	// maxHeight bounds the table (0 = let the pane decide); key remembers
	// which result the selection belongs to, so a new result drops it.
	maxHeight float32
	key       string
	// paneW is the width of the table's pane, 0 until it is measured.
	paneW float32
	// res persists the column widths (ADR-0151) under scopeKey as the table
	// tag, the fields as column names and the table's own view as the
	// type; nil keeps the widths as given.
	res *colwidth.Resolver
	// grid and sort are the grid's own state; rec the record of rows it
	// draws, rebuilt when the rows or the headers change.
	grid       recordtable.State
	sort       recordtable.SortState
	rec        arrow.RecordBatch
	recRows    *[]string
	recN       int
	recHeaders string
}

// widthView is the table's view tag: the scope, so a "path" column in the
// Compare table and one in the Search table can hold different widths.
func (t *stringTable) widthView() string {
	return ";view=" + t.scopeKey
}

// shown is the columns the result has a field for, with the field's index.
func (t *stringTable) shown() (cols []tableColumn, at []int) {
	for _, col := range t.columns {
		if i := columnIndex(t.headers, col.field); i >= 0 {
			cols, at = append(cols, col), append(at, i)
		}
	}
	return
}

// gridColumns lays the shown columns out for the grid.
func (t *stringTable) gridColumns() (cols []recordtable.Column) {
	shown, at := t.shown()
	cols = make([]recordtable.Column, len(shown))
	for i, col := range shown {
		w := tableDefaultWidth
		if col.width > 0 {
			w = col.width
		}
		field := at[i]
		toned := col.field == t.toned || (t.toned == "" && i == 0)
		cols[i] = recordtable.Column{
			Arrow: i, Header: col.header, Hover: col.hover, Width: w, Share: col.share, From: col.from,
			WidthType: "text", DescFirst: col.kind == cellBytes || col.kind == cellCount || col.kind == cellTime,
			Cell: func(row int64) (cell recordtable.Cell) {
				if r := t.rows[row]; field < len(r) {
					cell = cellOf(col.kind, r[field])
				}
				if col.kind == cellBytes || col.kind == cellCount {
					cell.RightAlign = true
				} else {
					cell.LeftAlign = true
				}
				if toned && int(row) < len(t.tone) && t.tone[row] != color.Transparent {
					cell.Tone, cell.Toned = t.tone[row], true
				}
				return
			},
		}
	}
	return
}

// cellOf is a raw value as its column shows it, with what that shortens on
// the hover.
func cellOf(kind cellKindE, raw string) (cell recordtable.Cell) {
	cell.Text = raw
	switch kind {
	case cellText:
		cell.Elide = recordtable.ElideEnd
	case cellPath:
		cell.Elide = recordtable.ElideStart
	case cellBytes:
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			cell.Text = humanfmt.Bytes(v)
			if v >= 1024 {
				cell.Hover = grouped(v) + " bytes"
			}
		}
	case cellCount:
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			cell.Text = grouped(v)
		}
	case cellTime:
		if t, ok := parseSnapText(raw); ok {
			cell.Text, cell.Hover = minuteText(t), t.UTC().Format(time.RFC3339Nano)
		}
	}
	return
}

// minuteText is an instant to the minute, in UTC; the reader of it says the
// zone once, in a header or beside it.
func minuteText(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") }

// grouped writes a count with its thousands separated.
func grouped(v uint64) string {
	s := strconv.FormatUint(v, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// counted is a count with its noun in the right number.
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return grouped(uint64(max(n, 0))) + " " + many
}

// schema is the record's shape: a field per shown column, named as the
// result names it, so a stored width belongs to the field.
func (t *stringTable) schema() *arrow.Schema {
	shown, _ := t.shown()
	fields := make([]arrow.Field, len(shown))
	for i, col := range shown {
		typ := arrow.DataType(arrow.BinaryTypes.String)
		if col.kind.numeric() {
			typ = arrow.PrimitiveTypes.Int64
		}
		fields[i] = arrow.Field{Name: col.field, Type: typ, Nullable: true}
	}
	return arrow.NewSchema(fields, nil)
}

// widthColumns keys the table's columns for the resolver: the field is the
// name, "text" plus the table's view the type.
func (t *stringTable) widthColumns() []colwidth.Column {
	return recordtable.WidthColumns(t.schema(), t.gridColumns(), t.widthView(), false)
}

// resetFor drops the selection when the table shows a new result.
func (t *stringTable) resetFor(key string) {
	if t.key != key {
		t.key, t.selected = key, -1
	}
}

// show points the table at a lane's result, dropping the selection when it
// is another result than the last.
func (t *stringTable) show(key string, res tableResult) {
	t.resetFor(key)
	t.headers, t.rows = res.headers, res.rows
}

// record returns the record of t.rows, rebuilding it when the rows or the
// headers changed since the last frame.
func (t *stringTable) record() (rec arrow.RecordBatch) {
	var first *[]string
	if len(t.rows) > 0 {
		first = &t.rows[0]
	}
	headers := strings.Join(t.headers, "\x00")
	if t.rec != nil && t.recRows == first && t.recN == len(t.rows) && t.recHeaders == headers {
		return t.rec
	}
	if t.rec != nil {
		t.rec.Release()
	}
	shown, at := t.shown()
	arrs := make([]arrow.Array, len(shown))
	for i, col := range shown {
		arrs[i] = sortKeys(col.kind, t.rows, at[i])
	}
	t.rec = array.NewRecordBatch(t.schema(), arrs, int64(len(t.rows)))
	for _, a := range arrs {
		a.Release()
	}
	t.recRows, t.recN, t.recHeaders = first, len(t.rows), headers
	return t.rec
}

// sortKeys is one column of the record: what the header sort compares.
func sortKeys(kind cellKindE, rows [][]string, field int) arrow.Array {
	mem := memory.DefaultAllocator
	if !kind.numeric() {
		b := array.NewStringBuilder(mem)
		defer b.Release()
		for _, row := range rows {
			b.Append(cell(row, field))
		}
		return b.NewArray()
	}
	b := array.NewInt64Builder(mem)
	defer b.Release()
	for _, row := range rows {
		raw := cell(row, field)
		if kind == cellTime {
			if t, ok := parseSnapText(raw); ok {
				b.Append(t.UnixNano())
				continue
			}
		} else if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			b.Append(v)
			continue
		}
		b.AppendNull()
	}
	return b.NewArray()
}

const (
	tableRowHeight    float32 = 22
	tableDefaultWidth float32 = 140
	// The widths of the columns several tables have.
	widthBytes float32 = 96
	widthCount float32 = 72
	widthTime  float32 = 140
)

// render draws the table and returns the clicked row, -1 for none; the
// clicked row becomes the selection.
func (t *stringTable) render(ids *c.WidgetIdStack) (clicked int) {
	clicked = -1
	if len(t.headers) == 0 {
		return
	}
	rec := t.record()
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: ids, ScopeKey: t.scopeKey, Record: rec, Columns: t.gridColumns(),
		Widths: t.res, TableTag: t.scopeKey, WidthView: t.widthView(),
		Sort: &t.sort, Order: t.sort.OrderFor(rec, rec.NumRows()),
		Selected: int64(t.selected), HasSelection: t.selected >= 0,
		RowHeight: tableRowHeight, NoRowNumbers: true, PaneWidth: t.paneW,
		// A caller-supplied ceiling: the table takes what its rows need and
		// stops there. Without one it takes the rest of its tab.
		MaxHeight: t.maxHeight,
		State:     &t.grid,
	})
	t.sort.Apply(res)
	if res.Clicked >= 0 {
		clicked = int(res.Clicked)
		t.selected = clicked
	}
	return
}
