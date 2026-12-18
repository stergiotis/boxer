package h3

import (
	"context"
	"math"
	"slices"
	"strconv"
	"unsafe"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/geo/h3/h3cell"
)

// CellsToStrings encodes cell indices as their H3 hex-string form in CSR
// layout: buf holds all strings concatenated (no separators, no NUL),
// offsets has length N+1 with offsets[0]==0, string i occupying
// buf[offsets[i]:offsets[i+1]]. Evaluated directly in Go via [h3cell.IsCell]
// without crossing the WASM boundary.
func (inst *Handle) CellsToStrings(
	ctx context.Context,
	cells []uint64,
	bufDst []byte,
	offsetsDst []int32,
	statusDst []StatusE,
) (buf []byte, offsets []int32, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	if int64(n) > math.MaxInt32/16 {
		err = eb.Build().Int("n", n).Errorf("%w", ErrScratchTooLarge)
		return
	}
	offsets = slices.Grow(offsetsDst[:0], n+1)[:n+1]
	status = slices.Grow(statusDst[:0], n)[:n]
	buf = bufDst[:0]
	offsets[0] = 0
	if n == 0 {
		return
	}

	buf = slices.Grow(buf, n*15)
	for i, c := range cells {
		if h3cell.IsCell(c) {
			buf = strconv.AppendUint(buf, c, 16)
			status[i] = StatusOk
		} else {
			status[i] = StatusInvalidCell
		}
		offsets[i+1] = int32(len(buf))
	}
	return
}

// StringsToCells decodes cell indices from their H3 hex-string form in
// CSR layout. buf and offsets describe N strings exactly as
// [Handle.CellsToStrings] would emit them; offsets must have length N+1
// with offsets[0] == 0, monotone non-decreasing offsets[i] <= offsets[i+1],
// and offsets[N] == len(buf). Evaluated directly in Go via
// [h3cell.ParseCellString] without crossing the WASM boundary.
func (inst *Handle) StringsToCells(
	ctx context.Context,
	buf []byte,
	offsets []int32,
	cellsDst []uint64,
	statusDst []StatusE,
) (cells []uint64, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	if len(offsets) == 0 {
		err = eb.Build().Errorf("h3: StringsToCells requires offsets of length N+1 (got 0)")
		return
	}
	n := len(offsets) - 1
	if offsets[0] != 0 {
		err = eb.Build().Int32("first", offsets[0]).Errorf("h3: StringsToCells: offsets[0] must be 0")
		return
	}
	for i := range n {
		if offsets[i+1] < offsets[i] {
			err = eb.Build().Int("idx", i).Int32("start", offsets[i]).Int32("end", offsets[i+1]).Errorf("h3: StringsToCells: offsets must be monotone non-decreasing")
			return
		}
	}
	if int(offsets[n]) != len(buf) {
		err = eb.Build().Int("bufLen", len(buf)).Int32("offLast", offsets[n]).Errorf("h3: StringsToCells: offsets[N] != len(buf)")
		return
	}

	cells = slices.Grow(cellsDst[:0], n)[:n]
	status = slices.Grow(statusDst[:0], n)[:n]
	if n == 0 {
		return
	}

	for i := range n {
		slice := buf[offsets[i]:offsets[i+1]]
		s := unsafe.String(unsafe.SliceData(slice), len(slice))
		if c, parseErr := h3cell.ParseCellString(s); parseErr == nil {
			cells[i] = c
			status[i] = StatusOk
		} else {
			cells[i] = 0
			status[i] = StatusInvalidString
		}
	}
	return
}
