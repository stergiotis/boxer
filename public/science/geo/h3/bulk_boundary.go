package h3

import (
	"context"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// CellsToBoundaries returns the polygonal boundary of each H3 cell in CSR
// layout: latsDeg and lngsDeg are parallel flat []float64 slices of
// vertices, offsets has length N+1 with offsets[0]==0 and
// offsets[N]==len(latsDeg). Row i's open ring is
// latsDeg[offsets[i]:offsets[i+1]] / lngsDeg[offsets[i]:offsets[i+1]];
// append latsDeg[offsets[i]] and lngsDeg[offsets[i]] if a closed ring is
// needed. Invalid input cells flag [StatusInvalidCell] and produce a
// zero-length row.
//
// Typical vertex count is 6 (hexagon) or 5 (pentagon); pentagons whose
// boundary crosses an icosahedron face edge can reach up to 10. Uses the
// one-retry grow protocol; the initial heuristic cap is 6*n vertices.
func (inst *Handle) CellsToBoundaries(
	ctx context.Context,
	cells []uint64,
	latsDegDst []float64,
	lngsDegDst []float64,
	offsetsDst []int32,
	statusDst []StatusE,
) (latsDeg []float64, lngsDeg []float64, offsets []int32, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	offsets = slices.Grow(offsetsDst[:0], n+1)[:n+1]
	status = slices.Grow(statusDst[:0], n)[:n]
	if n == 0 {
		latsDeg = latsDegDst[:0]
		lngsDeg = lngsDegDst[:0]
		offsets[0] = 0
		return
	}

	vertexCap := heuristicCap(max(cap(latsDegDst), cap(lngsDegDst)), n, 6, 0, 16, inst.testInitCap)

	for attempt := range 2 {
		var layout scratchLayout
		cellsRel := layout.alloc(n, 8)
		latsRel := layout.alloc(vertexCap, 8)
		lngsRel := layout.alloc(vertexCap, 8)
		offsetsRel := layout.alloc(n+1, 4)
		neededRel := layout.alloc(1, 4)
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
		offsetsOff := base + offsetsRel
		neededOff := base + neededRel
		statusOff := base + statusRel

		err = inst.writeU64s(cellsOff, cells)
		if err != nil {
			return
		}

		var rc uint32
		rc, err = inst.call(ctx, inst.fnCellToBoundary,
			uint64(cellsOff), uint64(uint32(n)),
			uint64(latsOff), uint64(lngsOff), uint64(offsetsOff),
			uint64(uint32(vertexCap)),
			uint64(neededOff), uint64(statusOff),
		)
		if err != nil {
			err = eh.Errorf("h3_cell_to_boundary: %w", err)
			return
		}

		switch rc {
		case growOK:
			var needed uint32
			needed, err = inst.readU32(neededOff)
			if err != nil {
				return
			}
			err = inst.readI32s(offsetsOff, offsets)
			if err != nil {
				return
			}
			err = inst.readStatus(statusOff, status)
			if err != nil {
				return
			}
			count := min(int(needed), vertexCap)
			latsDeg = slices.Grow(latsDegDst[:0], count)[:count]
			lngsDeg = slices.Grow(lngsDegDst[:0], count)[:count]
			err = inst.readF64s(latsOff, latsDeg)
			if err != nil {
				return
			}
			err = inst.readF64s(lngsOff, lngsDeg)
			return

		case growNeedMore:
			if attempt == 1 {
				err = eb.Build().Int("cap", vertexCap).Errorf("%w", ErrGrowProtocol)
				return
			}
			var needed uint32
			needed, err = inst.readU32(neededOff)
			if err != nil {
				return
			}
			vertexCap, err = checkedCap(needed, 16)
			if err != nil {
				return
			}
			inst.growRetries++

		default:
			err = eb.Build().Uint32("rc", rc).Errorf("h3_cell_to_boundary: unknown return code")
			return
		}
	}
	return
}
