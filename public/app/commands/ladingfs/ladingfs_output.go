package ladingfs

import (
	"bytes"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// defaultLimit is how many rows a listing prints unless told otherwise.
const defaultLimit = 1000

// jsonHelp is what a listing's description says of its machine form.
const jsonHelp = " With --json each row is one JSON object on a line of its own: times are RFC 3339 in UTC, mount ids 0x-prefixed hex, " +
	"and an integer too large for a JSON number is a string."

func jsonFlag() cli.Flag {
	return &cli.BoolFlag{Name: "json", Usage: "print one JSON object per row instead of a table"}
}

func limitFlag() cli.Flag {
	return &cli.IntFlag{Name: "limit", Value: defaultLimit, Usage: "print at most this many rows; 0 prints all. A listing that was cut says so on stderr"}
}

// listing prints rows of named columns, as a table for a person or as JSON
// lines. The table holds its rows until [listing.close], which aligns them.
type listing struct {
	cmd     *cli.Command
	json    bool
	limit   int
	columns []string
	// ids marks the columns of an answer that hold mount ids.
	ids []bool
	// shown are the columns the table has, where that is not all of them.
	shown []string
	// line prints a row as one line of text in place of the table.
	line func(values []any) string
	tw   *tabwriter.Writer
	rows int
	cut  bool
}

// newListing starts a listing under the command's --json and --limit. The
// columns may be given later, with the first row's batch.
func newListing(cmd *cli.Command, columns ...string) *listing {
	return &listing{
		cmd: cmd, json: cmd.Bool("json"), limit: cmd.Int("limit"), columns: columns,
		tw: tabwriter.NewWriter(cmd.Root().Writer, 0, 8, 2, ' ', 0),
	}
}

// table narrows the table, not the JSON, to the named columns.
func (inst *listing) table(columns ...string) *listing {
	inst.shown = columns
	return inst
}

// ask is how many rows a statement is asked for, one more than is printed, so
// a full page can be told from a cut one.
func (inst *listing) ask() int {
	if inst.limit <= 0 {
		return 0
	}
	return inst.limit + 1
}

// row prints one row, a value per column. more is false when the listing
// takes no further ones.
func (inst *listing) row(values ...any) (more bool, err error) {
	if inst.limit > 0 && inst.rows == inst.limit {
		inst.cut = true
		return false, nil
	}
	if inst.json {
		err = inst.jsonRow(values)
	} else {
		err = inst.tableRow(values)
	}
	inst.rows++
	return err == nil, err
}

func (inst *listing) jsonRow(values []any) (err error) {
	var buf bytes.Buffer
	for i, name := range inst.columns {
		sep := byte(',')
		if i == 0 {
			sep = '{'
		}
		buf.WriteByte(sep)
		if err = marshalTo(&buf, name); err != nil {
			return
		}
		buf.WriteByte(':')
		if err = marshalTo(&buf, jsonValue(values[i])); err != nil {
			return
		}
	}
	buf.WriteString("}\n")
	_, err = inst.cmd.Root().Writer.Write(buf.Bytes())
	return
}

func marshalTo(w io.Writer, v any) (err error) {
	err = json.MarshalWrite(w, v, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		err = eh.Errorf("encode a value: %w", err)
	}
	return
}

func (inst *listing) tableRow(values []any) (err error) {
	if inst.line != nil {
		_, err = fmt.Fprintln(inst.cmd.Root().Writer, inst.line(values))
		return
	}
	if inst.rows == 0 {
		err = inst.tableLine(func(i int) string { return strings.ToUpper(inst.columns[i]) })
		if err != nil {
			return
		}
	}
	return inst.tableLine(func(i int) string { return textValue(values[i]) })
}

func (inst *listing) tableLine(cell func(i int) string) (err error) {
	var cells []string
	if len(inst.shown) == 0 {
		for i := range inst.columns {
			cells = append(cells, cell(i))
		}
	}
	for _, name := range inst.shown {
		if i := slices.Index(inst.columns, name); i >= 0 {
			cells = append(cells, cell(i))
		}
	}
	_, err = fmt.Fprintln(inst.tw, strings.Join(cells, "\t"))
	return
}

// batch prints an answer's rows under the answer's own column names. A name's
// `@gloss/…` suffix tells a grid how to draw the column and is left off; a
// column named or glossed as a mount prints as an id.
func (inst *listing) batch(rec arrow.RecordBatch) (more bool, err error) {
	if inst.columns == nil {
		for _, f := range rec.Schema().Fields() {
			name, drawnAs, _ := strings.Cut(f.Name, "@gloss/")
			inst.columns = append(inst.columns, name)
			inst.ids = append(inst.ids, name == "mount" || drawnAs == "taggedid")
		}
	}
	values := make([]any, rec.NumCols())
	for r := range int(rec.NumRows()) {
		for i := range values {
			values[i] = arrowValue(rec.Column(i), r)
			if id, ok := values[i].(uint64); ok && inst.ids[i] {
				values[i] = identifier.TaggedId(id)
			}
		}
		if more, err = inst.row(values...); !more {
			return
		}
	}
	return true, nil
}

// close writes the table out and says whether the listing was cut.
func (inst *listing) close() (err error) {
	if err = inst.tw.Flush(); err != nil {
		return
	}
	if inst.cut {
		_, _ = fmt.Fprintf(inst.cmd.Root().ErrWriter, "only the first %d rows are listed; --limit raises that, --limit 0 lists all\n", inst.limit)
	}
	return
}

// arrowValue is one cell of an answer as a Go value. Bytes that are text come
// back as a string and bytes that are not as a []byte; a type with no plain
// form comes back as the text the grids show for it.
func arrowValue(arr arrow.Array, row int) any {
	if arr.IsNull(row) {
		return nil
	}
	switch a := arr.(type) {
	case *array.Boolean:
		return a.Value(row)
	case *array.Float32, *array.Float64:
		v, _ := chrows.Float64(arr, row)
		return v
	case *array.FixedSizeBinary:
		return slices.Clone(a.Value(row))
	case *array.Timestamp:
		return a.Value(row).ToTime(a.DataType().(*arrow.TimestampType).Unit).UTC()
	case *array.List:
		lo, hi := a.ValueOffsets(row)
		out := make([]any, 0, hi-lo)
		for i := lo; i < hi; i++ {
			out = append(out, arrowValue(a.ListValues(), int(i)))
		}
		return out
	}
	if chrows.IsInteger(arr.DataType()) {
		if v, ok := chrows.Uint64(arr, row); ok {
			return v
		}
		v, _ := chrows.Int64(arr, row)
		return v
	}
	if v, ok := chrows.String(arr, row); ok {
		if !utf8.ValidString(v) {
			return []byte(v)
		}
		return strings.Clone(v)
	}
	return gloss.FormatArrowElem(arr, int64(row))
}

// maxSafeInteger is the largest integer every JSON reader takes as written.
const maxSafeInteger = 1 << 53

// jsonValue is a cell as the JSON form carries it.
func jsonValue(v any) any {
	switch v := v.(type) {
	case uint64:
		if v > maxSafeInteger {
			return strconv.FormatUint(v, 10)
		}
	case int64:
		if v > maxSafeInteger || v < -maxSafeInteger {
			return strconv.FormatInt(v, 10)
		}
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return strconv.FormatFloat(v, 'g', -1, 64)
		}
	case identifier.TaggedId, time.Time, []byte:
		return textValue(v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = jsonValue(v[i])
		}
		return out
	}
	return v
}

// textValue is a cell as the table shows it.
func textValue(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return quoted(v)
	case identifier.TaggedId:
		return fmt.Sprintf("0x%X", v.Value())
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	case []byte:
		return hex.EncodeToString(v)
	case []any:
		parts := make([]string, len(v))
		for i := range v {
			parts[i] = textValue(v[i])
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

// quoted is s as a terminal can show it: a string with a control character or
// bytes that are not text comes back as a Go literal. A file's name is
// whatever the tree had, and it may hold an escape sequence.
func quoted(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	return strconv.Quote(s)
}

// printable is a line of a file as a terminal can show it. Tabs stay; any
// other control character is written out.
func printable(line string) string {
	if utf8.ValidString(line) && !strings.ContainsFunc(line, isUnprintable) {
		return line
	}
	var b strings.Builder
	for i, r := range line {
		switch {
		case r == utf8.RuneError || isUnprintable(r):
			_, n := utf8.DecodeRuneInString(line[i:])
			for _, c := range []byte(line[i : i+n]) {
				fmt.Fprintf(&b, `\x%02x`, c)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isUnprintable(r rune) bool { return r != '\t' && unicode.IsControl(r) }
