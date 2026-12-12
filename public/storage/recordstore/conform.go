package recordstore

import (
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ConformRecord is rec with the columns of want, in want's order and under
// want's types. A column of rec that want does not name is left out; one
// want names and rec does not hold exactly once is an error naming it.
//
// It is for a record whose columns are a store's by name and not by type: a
// server answers a store's rows with a byte-string column as text and a
// timestamp column with its zone, where the store's own records
// (`<Store>RecordSchema`) have bytes and no zone. A column's type is
// changed only where the two name the same bytes: text and bytes, which
// share one layout; a timestamp's zone, which is not in the values; and a
// list whose items differ in one of those ways. Nothing is copied,
// converted or checked: bytes taken as text are not looked at. Any other
// difference is an error.
//
// A record already of want's schema comes back with its columns as they
// are. The arrays share rec's buffers; the caller releases the result.
func ConformRecord(rec arrow.RecordBatch, want *arrow.Schema) (out arrow.RecordBatch, err error) {
	cols := make([]arrow.Array, 0, want.NumFields())
	defer func() {
		for _, c := range cols {
			c.Release()
		}
	}()
	have := rec.Schema()
	for _, f := range want.Fields() {
		idx := have.FieldIndices(f.Name)
		if len(idx) != 1 {
			err = eb.Build().Str("column", f.Name).Int("found", len(idx)).Errorf("the record does not hold the column exactly once")
			return
		}
		data, rerr := retype(rec.Column(idx[0]).Data(), f.Type)
		if rerr != nil {
			err = eb.Build().Str("column", f.Name).Errorf("conform the column: %w", rerr)
			return
		}
		cols = append(cols, array.MakeFromData(data))
		data.Release()
	}
	out = array.NewRecordBatch(want, cols, rec.NumRows())
	return
}

// retype is data under the type to, when the two differ only in how the
// same bytes are named (see [ConformRecord]).
func retype(data arrow.ArrayData, to arrow.DataType) (out arrow.ArrayData, err error) {
	from := data.DataType()
	if arrow.TypeEqual(from, to) {
		data.Retain()
		return data, nil
	}
	same := func() arrow.ArrayData {
		return array.NewData(to, data.Len(), data.Buffers(), data.Children(), data.NullN(), data.Offset())
	}
	switch t := to.(type) {
	case *arrow.BinaryType, *arrow.StringType:
		if from.ID() == arrow.BINARY || from.ID() == arrow.STRING {
			return same(), nil
		}
	case *arrow.LargeBinaryType, *arrow.LargeStringType:
		if from.ID() == arrow.LARGE_BINARY || from.ID() == arrow.LARGE_STRING {
			return same(), nil
		}
	case *arrow.TimestampType:
		if f, ok := from.(*arrow.TimestampType); ok && f.Unit == t.Unit {
			return same(), nil
		}
	case *arrow.ListType:
		if from.ID() == arrow.LIST {
			child, cerr := retype(data.Children()[0], t.Elem())
			if cerr != nil {
				return nil, cerr
			}
			out = array.NewData(to, data.Len(), data.Buffers(), []arrow.ArrayData{child}, data.NullN(), data.Offset())
			child.Release()
			return out, nil
		}
	}
	return nil, eb.Build().Stringer("type", from).Stringer("want", to).Errorf("the column's type is not a renaming of the wanted type")
}
