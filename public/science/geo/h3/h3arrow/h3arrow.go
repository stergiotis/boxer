package h3arrow

import (
	"errors"
	"unsafe"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/science/geo/h3"
)

// Sentinel errors.
var (
	// ErrEmptyOffsets is returned by the CSR adapters when the offsets
	// slice is empty (it must have at least one element — the terminating
	// offsets[N]).
	ErrEmptyOffsets = errors.New("h3arrow: CSR offsets must be non-empty (len(offsets) == N+1)")

	// ErrOffsetsOutOfRange is returned when offsets[N] exceeds len(values)
	// or is negative.
	ErrOffsetsOutOfRange = errors.New("h3arrow: CSR offsets[N] exceeds len(values)")

	// ErrInvalidOffsets is returned when offsets[0] != 0, offsets are not
	// monotone non-decreasing, or offsets[N] != len(values).
	ErrInvalidOffsets = errors.New("h3arrow: CSR offsets must start at 0, be monotone non-decreasing, and end at len(values)")

	// ErrStatusLengthMismatch is returned when a status slice length does
	// not match the number of rows in the adapted array.
	ErrStatusLengthMismatch = errors.New("h3arrow: status slice length does not match row count")
)

type numericElementI interface {
	~uint64 | ~float64 | ~int32
}

// bytesOf returns a zero-copy []byte view over a numeric slice backing array.
// Assumes little-endian host (documented at package h3).
func bytesOf[T numericElementI](vals []T) (out []byte) {
	if len(vals) == 0 {
		return
	}
	var zero T
	out = unsafe.Slice((*byte)(unsafe.Pointer(&vals[0])), len(vals)*int(unsafe.Sizeof(zero)))
	return
}

// ValidityBitmapFromStatuses builds an Arrow LSB-first validity bitmap where
// bit i is 1 iff statuses[i] == [h3.StatusOk] and 0 otherwise. Returns
// (nil, 0) when every entry is [h3.StatusOk], matching Arrow's convention
// that a nil validity buffer represents an all-valid array.
func ValidityBitmapFromStatuses(statuses []h3.StatusE) (bitmap []byte, nullCount int) {
	for _, s := range statuses {
		if s != h3.StatusOk {
			nullCount++
		}
	}
	if nullCount == 0 {
		return nil, 0
	}
	bitmap = make([]byte, (len(statuses)+7)/8)
	for i, s := range statuses {
		if s == h3.StatusOk {
			bitmap[i>>3] |= 1 << (uint(i) & 7)
		}
	}
	return bitmap, nullCount
}

func validityBuffer(statuses []h3.StatusE) (buf *memory.Buffer, nullCount int) {
	if len(statuses) == 0 {
		return nil, 0
	}
	bitmap, nulls := ValidityBitmapFromStatuses(statuses)
	if nulls == 0 {
		return nil, 0
	}
	return memory.NewBufferBytes(bitmap), nulls
}

// CellsAsArrowUint64 zero-copy-wraps an h3 cell slice as an arrow Uint64
// array. The caller must keep cells reachable until the returned array is
// Released.
func CellsAsArrowUint64(cells []uint64) (out *array.Uint64) {
	out, _ = CellsAsArrowUint64WithStatus(cells, nil)
	return
}

// CellsAsArrowUint64WithStatus zero-copy-wraps an h3 cell slice as an arrow
// Uint64 array, projecting non-[h3.StatusOk] entries in statuses as Arrow
// nulls. A nil statuses slice marks all rows valid.
func CellsAsArrowUint64WithStatus(cells []uint64, statuses []h3.StatusE) (out *array.Uint64, err error) {
	if statuses != nil && len(statuses) != len(cells) {
		err = ErrStatusLengthMismatch
		return
	}
	validBuf, nullCount := validityBuffer(statuses)
	buf := memory.NewBufferBytes(bytesOf(cells))
	data := array.NewData(
		arrow.PrimitiveTypes.Uint64,
		len(cells),
		[]*memory.Buffer{validBuf, buf},
		nil,
		nullCount, 0,
	)
	defer data.Release()
	out = array.NewUint64Data(data)
	return
}

// Float64sAsArrowFloat64 zero-copy-wraps a []float64 as an arrow Float64
// array. The caller must keep vals reachable until the returned array is
// Released.
func Float64sAsArrowFloat64(vals []float64) (out *array.Float64) {
	out, _ = Float64sAsArrowFloat64WithStatus(vals, nil)
	return
}

// Float64sAsArrowFloat64WithStatus zero-copy-wraps a []float64 as an arrow
// Float64 array, projecting non-[h3.StatusOk] entries in statuses as Arrow
// nulls. A nil statuses slice marks all rows valid.
func Float64sAsArrowFloat64WithStatus(vals []float64, statuses []h3.StatusE) (out *array.Float64, err error) {
	if statuses != nil && len(statuses) != len(vals) {
		err = ErrStatusLengthMismatch
		return
	}
	validBuf, nullCount := validityBuffer(statuses)
	buf := memory.NewBufferBytes(bytesOf(vals))
	data := array.NewData(
		arrow.PrimitiveTypes.Float64,
		len(vals),
		[]*memory.Buffer{validBuf, buf},
		nil,
		nullCount, 0,
	)
	defer data.Release()
	out = array.NewFloat64Data(data)
	return
}

// CSRAsArrowListUint64 zero-copy-wraps CSR (values, offsets) as an arrow
// List<Uint64> array with N = len(offsets)-1 rows. offsets must satisfy
// offsets[0] == 0, monotone non-decreasing offsets[i] <= offsets[i+1], and
// offsets[N] == len(values); these are the standard CSR invariants emitted
// by the h3 package's variable-arity bulk methods (e.g.,
// [h3.Handle.CellsToChildren], [h3.Handle.GridDisks]).
//
// Returns the wrapped array or nil on invariant violation. The caller must
// keep values and offsets reachable until the array is Released.
func CSRAsArrowListUint64(values []uint64, offsets []int32) (out *array.List, err error) {
	return csrAsArrowList(values, offsets, arrow.PrimitiveTypes.Uint64, nil)
}

// CSRAsArrowListUint64WithStatus is [CSRAsArrowListUint64] with per-row
// null masking derived from statuses.
func CSRAsArrowListUint64WithStatus(values []uint64, offsets []int32, statuses []h3.StatusE) (out *array.List, err error) {
	return csrAsArrowList(values, offsets, arrow.PrimitiveTypes.Uint64, statuses)
}

// CSRAsArrowListFloat64 zero-copy-wraps CSR (values, offsets) as an arrow
// List<Float64> array with N = len(offsets)-1 rows. Used by consumers of
// [h3.Handle.CellsToBoundaries] to hand lat and lng ring rows into arrow
// pipelines.
func CSRAsArrowListFloat64(values []float64, offsets []int32) (out *array.List, err error) {
	return csrAsArrowList(values, offsets, arrow.PrimitiveTypes.Float64, nil)
}

// CSRAsArrowListFloat64WithStatus is [CSRAsArrowListFloat64] with per-row
// null masking derived from statuses.
func CSRAsArrowListFloat64WithStatus(values []float64, offsets []int32, statuses []h3.StatusE) (out *array.List, err error) {
	return csrAsArrowList(values, offsets, arrow.PrimitiveTypes.Float64, statuses)
}

func csrAsArrowList[T numericElementI](
	values []T,
	offsets []int32,
	dt arrow.DataType,
	statuses []h3.StatusE,
) (out *array.List, err error) {
	err = validateCSR(offsets, len(values))
	if err != nil {
		return
	}
	n := len(offsets) - 1
	if statuses != nil && len(statuses) != n {
		err = ErrStatusLengthMismatch
		return
	}

	validBuf, nullCount := validityBuffer(statuses)
	valuesBuf := memory.NewBufferBytes(bytesOf(values))
	valuesData := array.NewData(
		dt,
		len(values),
		[]*memory.Buffer{nil, valuesBuf},
		nil,
		0, 0,
	)
	defer valuesData.Release()

	offsetsBuf := memory.NewBufferBytes(bytesOf(offsets))
	listData := array.NewData(
		arrow.ListOf(dt),
		n,
		[]*memory.Buffer{validBuf, offsetsBuf},
		[]arrow.ArrayData{valuesData},
		nullCount, 0,
	)
	defer listData.Release()
	out = array.NewListData(listData)
	return
}

func validateCSR(offsets []int32, valuesLen int) (err error) {
	if len(offsets) == 0 {
		err = ErrEmptyOffsets
		return
	}
	if offsets[0] != 0 {
		err = ErrInvalidOffsets
		return
	}
	for i := 0; i < len(offsets)-1; i++ {
		if offsets[i+1] < offsets[i] {
			err = ErrInvalidOffsets
			return
		}
	}
	last := offsets[len(offsets)-1]
	if int(last) > valuesLen || last < 0 {
		err = ErrOffsetsOutOfRange
		return
	}
	if int(last) != valuesLen {
		err = ErrInvalidOffsets
	}
	return
}
