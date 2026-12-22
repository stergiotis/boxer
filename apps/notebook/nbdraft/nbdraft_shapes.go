package nbdraft

import (
	"strings"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// The bounds of what a run keeps of a record beside the drawing: enough for
// a writer to name its columns and see what they hold.
const (
	// ShapeSampleRows bounds a record's sampled rows.
	ShapeSampleRows = 20
	// ShapeMaxColumns bounds the columns a shape lists and samples.
	ShapeMaxColumns = 128
	// ShapeCellMaxBytes bounds one sampled cell's text.
	ShapeCellMaxBytes = 256
	// shapeSampleMaxBytes bounds one record's sampled text.
	shapeSampleMaxBytes = 16 << 10
)

// RecordColumn is one column of a record.
type RecordColumn struct {
	Name string `desc:"the column's name, as a presentation cell or a figure names it"`
	Type string `desc:"its Arrow type"`
}

// RecordShape is one record as a live run computed it: its columns, its
// row count and its first rows as text. It is what whoever writes the cells
// and figures over a record reads; the rows themselves are the drawing's.
type RecordShape struct {
	Name    string         `desc:"the record's name"`
	Rows    int64          `desc:"how many rows the record has"`
	Columns []RecordColumn `desc:"the record's columns, in order"`
	// ColumnsCut says the record has more columns than Columns lists.
	ColumnsCut bool `json:",omitzero" desc:"the record has more columns than are listed"`
	// Sample is the first rows, a row a slice parallel to Columns; a NULL
	// cell is empty text and listed in Nulls.
	Sample [][]string `json:",omitzero" desc:"the first rows as cell text, each parallel to Columns; a long cell is cut and ends in …"`
	Nulls  [][]int32  `json:",omitzero" desc:"per row of Sample, the indexes into Columns of the cells that are NULL"`
}

// FigureValue is one figure of the text over the records of a run: what
// the link's label holds as written, and the value the notebook shows in
// its place.
type FigureValue struct {
	Cell    int    `desc:"the cell the figure stands in"`
	Record  string `desc:"the record it reads"`
	Column  string `desc:"the column"`
	Format  string `json:",omitzero" desc:"the format the link asks for, as its title"`
	Written string `desc:"the link's text as the draft holds it: a placeholder"`
	Value   string `json:",omitzero" desc:"the value the run computed, through the format: what the window, an export and collection show in place of Written"`
	Problem string `json:",omitzero" desc:"why there is no value"`
}

// FiguresOf reads every figure of nb in records, in document order.
func FiguresOf(nb *mdnotebook.Notebook, records map[string]arrow.RecordBatch) (figures []FigureValue) {
	if len(nb.Vals) == 0 {
		return nil
	}
	cat := gloss.Default()
	for _, ref := range nb.Vals {
		f := FigureValue{Cell: ref.Cell, Record: ref.Record, Column: ref.Column, Format: ref.Gloss, Written: ref.Label}
		if v, err := mdnotebook.ValueOf(cat, records, ref.Record, ref.Column, ref.Gloss); err != nil {
			f.Problem = err.Error()
		} else {
			f.Value = cutCell(v.Face.Text)
		}
		figures = append(figures, f)
	}
	return
}

// ShapesOf describes the records a run computed, in document order. It
// reads the first ShapeSampleRows rows of each, so its cost does not grow
// with a record's size.
func ShapesOf(nb *mdnotebook.Notebook, records map[string]arrow.RecordBatch) (shapes []RecordShape) {
	for _, name := range RecordNames(nb) {
		rec, ok := records[name]
		if !ok || rec == nil {
			continue
		}
		shapes = append(shapes, ShapeOf(name, rec))
	}
	return
}

// ShapeOf describes one record under its name.
func ShapeOf(name string, rec arrow.RecordBatch) (sh RecordShape) {
	sh = RecordShape{Name: name, Rows: rec.NumRows()}
	fields := rec.Schema().Fields()
	if len(fields) > ShapeMaxColumns {
		fields, sh.ColumnsCut = fields[:ShapeMaxColumns], true
	}
	for _, f := range fields {
		sh.Columns = append(sh.Columns, RecordColumn{Name: f.Name, Type: f.Type.String()})
	}
	bytes, anyNull := 0, false
	for row := int64(0); row < rec.NumRows() && row < ShapeSampleRows && bytes < shapeSampleMaxBytes; row++ {
		cells := make([]string, len(fields))
		nulls := []int32{}
		for col := range fields {
			arr := rec.Column(col)
			if arr.IsNull(int(row)) {
				nulls = append(nulls, int32(col))
				continue
			}
			cells[col] = cutCell(gloss.FormatArrowElem(arr, row))
			bytes += len(cells[col])
		}
		sh.Sample = append(sh.Sample, cells)
		sh.Nulls = append(sh.Nulls, nulls)
		anyNull = anyNull || len(nulls) > 0
	}
	if !anyNull {
		sh.Nulls = nil
	}
	return
}

// cutCell is a cell's text bounded to ShapeCellMaxBytes on a character
// boundary, a cut one ending in an ellipsis. The text is copied: it does
// not keep the record's buffer alive.
func cutCell(s string) string {
	if len(s) <= ShapeCellMaxBytes {
		return strings.Clone(s)
	}
	n := ShapeCellMaxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// RecordNames are the names of nb's records, in document order.
func RecordNames(nb *mdnotebook.Notebook) (names []string) {
	if nb == nil {
		return
	}
	for i := range nb.Cells {
		if cell := &nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord {
			names = append(names, cell.Name)
		}
	}
	return
}
