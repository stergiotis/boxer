package runtime

import (
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl/clickhouse/arrowbridge"
)

type RecordI interface {
	ReferenceCountingI
	Schema() *arrow.Schema

	NumRows() int64
	NumCols() int64

	Column(i int) arrow.Array
}

type ArrayDataI interface {
	arrow.ArrayData
	//ReferenceCountingI
	//DataType() arrow.DataType
	//Len() int
}

func LoadAccelFieldFromRecord[F, B IndexConstraintI](idx uint32, rec RecordI, dest *RandomAccessTwoLevelLookupAccel[F, B, int, int64]) (err error) {
	err = checkColumnIndex(rec, idx)
	if err != nil {
		return
	}
	c := rec.Column(int(idx))
	if c.DataType().ID() != arrow.LIST {
		err = unexpectedDataType(rec.Schema(), idx, c.DataType(), arrow.LIST)
		return
	}
	d := array.NewListData(c.Data())
	if d.ListValues().DataType().ID() != arrow.UINT64 {
		err = unexpectedDataType(rec.Schema(), idx, d.ListValues().DataType(), arrow.UINT64)
		d.Release()
		return
	}
	e := array.NewUint64Data(d.ListValues().Data())
	// The values stay valid after e is released: d, kept as the releaser,
	// holds the buffers.
	dest.LoadCardinalities(e.Values())
	e.Release()
	dest.SetRanger(d)
	dest.SetReleaser(d)
	return
}

// LoadAccelIdentityFromRecord loads the accel of a membership channel the
// schema declares single-instance (ADR-0213): there is no cardinality
// column, the membership column carries exactly one element per attribute,
// so the column's own list offsets are the per-entity attribute ranges and
// every per-attribute cardinality is 1. idx addresses the MEMBERSHIP column
// itself; only its list structure is read, never its values, so any element
// type qualifies.
func LoadAccelIdentityFromRecord[F, B IndexConstraintI](idx uint32, rec RecordI, dest *RandomAccessTwoLevelLookupAccel[F, B, int, int64]) (err error) {
	err = checkColumnIndex(rec, idx)
	if err != nil {
		return
	}
	c := rec.Column(int(idx))
	if c.DataType().ID() != arrow.LIST {
		err = unexpectedDataType(rec.Schema(), idx, c.DataType(), arrow.LIST)
		return
	}
	d := array.NewListData(c.Data())
	ones := make([]uint64, d.ListValues().Len())
	for i := range ones {
		ones[i] = 1
	}
	dest.LoadCardinalities(ones)
	dest.SetRanger(d)
	dest.SetReleaser(d)
	return
}

func LoadScalarValueFieldFromRecord[S any](idx uint32, expectedDatatype arrow.Type, rec RecordI, dest **S, ctor func(data arrow.ArrayData) *S) (err error) {
	err = checkColumnIndex(rec, idx)
	if err != nil {
		return
	}
	c := rec.Column(int(idx))
	if !arrowbridge.IsCompatibleWireType(expectedDatatype, c.DataType().ID()) {
		err = unexpectedDataType(rec.Schema(), idx, c.DataType(), expectedDatatype)
		return
	}
	if *dest != nil {
		if r, ok := any(*dest).(interface{ Release() }); ok {
			r.Release()
		}
	}
	*dest = ctor(c.Data())
	return
}
func LoadNonScalarValueFieldFromRecord[S any](idx uint32, expectedDatatype arrow.Type, rec RecordI, dest **array.List, destElementAccess **S, ctorElementAccess func(data arrow.ArrayData) *S) (err error) {
	err = checkColumnIndex(rec, idx)
	if err != nil {
		return
	}
	c := rec.Column(int(idx))
	if c.DataType().ID() != arrow.LIST {
		err = unexpectedDataType(rec.Schema(), idx, c.DataType(), arrow.LIST)
		return
	}
	d := array.NewListData(c.Data())
	if !arrowbridge.IsCompatibleWireType(expectedDatatype, d.ListValues().DataType().ID()) {
		err = unexpectedDataType(rec.Schema(), idx, d.ListValues().DataType(), expectedDatatype)
		d.Release()
		return
	}
	ReleaseIfNotNil(*dest)
	if *destElementAccess != nil {
		if r, ok := any(*destElementAccess).(interface{ Release() }); ok {
			r.Release()
		}
	}
	*dest = d
	*destElementAccess = ctorElementAccess(d.ListValues().Data())
	return
}

// ColumnIndexBinderI is satisfied by every generated readaccess entity and
// section reader.
type ColumnIndexBinderI interface {
	GetColumnIndices() []uint32
	SetColumnIndices([]uint32) []uint32
}

// BindBySchema remaps r's column indices from positions in want (its
// compile-time Arrow schema) to their positions in got (a runtime Arrow
// record schema), returning an error naming any missing columns.
func BindBySchema(r ColumnIndexBinderI, want, got *arrow.Schema) (err error) {
	wantFields := want.Fields()
	idx := r.GetColumnIndices()
	remapped := make([]uint32, len(idx))
	var missing []string
	seen := make(map[string]bool)
	for i, w := range idx {
		if int(w) >= len(wantFields) {
			return eb.Build().Uint32("index", w).Int("columns", len(wantFields)).Errorf("reader index outside expected schema")
		}
		name := wantFields[w].Name
		pos := got.FieldIndices(name)
		if len(pos) == 0 {
			if !seen[name] {
				seen[name] = true
				missing = append(missing, name)
			}
			continue
		}
		remapped[i] = uint32(pos[0])
	}
	if len(missing) > 0 {
		return eb.Build().Strs("columns", missing).Errorf("record schema is missing required columns")
	}
	_ = r.SetColumnIndices(remapped)
	return
}
