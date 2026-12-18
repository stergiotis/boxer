package h3

import (
	"context"
	"slices"

	"github.com/stergiotis/boxer/public/science/geo/h3/h3cell"
)

// AreValidCells reports, for each input cell, whether it is a
// well-formed H3 index. Evaluated directly in Go via [h3cell.IsCell]
// without crossing the WASM boundary.
func (inst *Handle) AreValidCells(
	ctx context.Context,
	cells []uint64,
	validDst []bool,
) (valid []bool, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	valid = slices.Grow(validDst[:0], n)[:n]
	for i, c := range cells {
		valid[i] = h3cell.IsCell(c)
	}
	return
}

// GetResolutions returns the resolution of each input cell. Evaluated
// directly in Go via [h3cell.CellResolution] without crossing the WASM
// boundary.
func (inst *Handle) GetResolutions(
	ctx context.Context,
	cells []uint64,
	resDst []ResolutionE,
	statusDst []StatusE,
) (res []ResolutionE, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	res = slices.Grow(resDst[:0], n)[:n]
	status = slices.Grow(statusDst[:0], n)[:n]
	for i, c := range cells {
		if r, ok := h3cell.CellResolution(c); ok {
			res[i] = ResolutionE(r)
			status[i] = StatusOk
		} else {
			res[i] = 0
			status[i] = StatusInvalidCell
		}
	}
	return
}
