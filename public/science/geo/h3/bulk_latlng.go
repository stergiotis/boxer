package h3

import (
	"context"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// LatLngsToCells converts parallel latitude/longitude slices (degrees)
// into H3 cell indices at the given resolution. Per-element validity is
// reported in statusDst. Bulk-level error is reserved for WASM traps and
// memory-bound violations.
//
// latsDeg and lngsDeg must have the same length. cellsDst and statusDst
// are grown via [slices.Grow] and returned.
func (inst *Handle) LatLngsToCells(
	ctx context.Context,
	res ResolutionE,
	latsDeg []float64,
	lngsDeg []float64,
	cellsDst []uint64,
	statusDst []StatusE,
) (cells []uint64, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	if len(latsDeg) != len(lngsDeg) {
		err = eb.Build().Int("lats", len(latsDeg)).Int("lngs", len(lngsDeg)).Errorf("h3: lat/lng length mismatch")
		return
	}
	n := len(latsDeg)
	cells = slices.Grow(cellsDst[:0], n)[:n]
	status = slices.Grow(statusDst[:0], n)[:n]
	if n == 0 {
		return
	}

	// Scratch layout: lats(8n) | lngs(8n) | cells(8n) | status(n).
	var layout scratchLayout
	latsRel := layout.alloc(n, 8)
	lngsRel := layout.alloc(n, 8)
	cellsRel := layout.alloc(n, 8)
	statusRel := layout.alloc(n, 1)
	var total int
	total, err = layout.total()
	if err != nil {
		return
	}

	var base uint32
	base, err = inst.ensureScratch(ctx, total)
	if err != nil {
		return
	}
	latsOff := base + latsRel
	lngsOff := base + lngsRel
	cellsOff := base + cellsRel
	statusOff := base + statusRel

	err = inst.writeF64s(latsOff, latsDeg)
	if err != nil {
		return
	}
	err = inst.writeF64s(lngsOff, lngsDeg)
	if err != nil {
		return
	}
	_, err = inst.call(ctx, inst.fnLatLngToCell,
		uint64(latsOff), uint64(lngsOff),
		uint64(uint32(n)),
		uint64(uint32(res)),
		uint64(cellsOff), uint64(statusOff),
	)
	if err != nil {
		err = eh.Errorf("h3_latlng_to_cell: %w", err)
		return
	}
	err = inst.readU64s(cellsOff, cells)
	if err != nil {
		return
	}
	err = inst.readStatus(statusOff, status)
	return
}

// CellsToLatLngs returns the lat/lng (in degrees) of each H3 cell's center
// point. latsDegDst and lngsDegDst are grown via [slices.Grow] and returned.
func (inst *Handle) CellsToLatLngs(
	ctx context.Context,
	cells []uint64,
	latsDegDst []float64,
	lngsDegDst []float64,
	statusDst []StatusE,
) (latsDeg []float64, lngsDeg []float64, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	latsDeg = slices.Grow(latsDegDst[:0], n)[:n]
	lngsDeg = slices.Grow(lngsDegDst[:0], n)[:n]
	status = slices.Grow(statusDst[:0], n)[:n]
	if n == 0 {
		return
	}

	// Scratch layout: cells(8n) | lats(8n) | lngs(8n) | status(n).
	var layout scratchLayout
	cellsRel := layout.alloc(n, 8)
	latsRel := layout.alloc(n, 8)
	lngsRel := layout.alloc(n, 8)
	statusRel := layout.alloc(n, 1)
	var total int
	total, err = layout.total()
	if err != nil {
		return
	}

	var base uint32
	base, err = inst.ensureScratch(ctx, total)
	if err != nil {
		return
	}
	cellsOff := base + cellsRel
	latsOff := base + latsRel
	lngsOff := base + lngsRel
	statusOff := base + statusRel

	err = inst.writeU64s(cellsOff, cells)
	if err != nil {
		return
	}
	_, err = inst.call(ctx, inst.fnCellToLatLng,
		uint64(cellsOff), uint64(uint32(n)),
		uint64(latsOff), uint64(lngsOff), uint64(statusOff),
	)
	if err != nil {
		err = eh.Errorf("h3_cell_to_latlng: %w", err)
		return
	}
	err = inst.readF64s(latsOff, latsDeg)
	if err != nil {
		return
	}
	err = inst.readF64s(lngsOff, lngsDeg)
	if err != nil {
		return
	}
	err = inst.readStatus(statusOff, status)
	return
}
