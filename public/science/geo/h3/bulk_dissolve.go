package h3

import (
	"context"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Dissolve return codes, in lock-step with rust/h3bridge/src/lib.rs. 0 and
// 1 are growOK / growNeedMore.
const (
	dissolveInvalidCell     uint32 = 2
	dissolveMixedResolution uint32 = 3
	dissolveDuplicate       uint32 = 4
	dissolveInternal        uint32 = 5
)

// Dissolve returns the multipolygon covered by the union of cells — the
// outline rings with their holes — as a two-level CSR: latsDeg and lngsDeg
// are parallel flat vertex slices in degrees; ringOffsets has one entry per
// ring plus one and indexes vertices; polygonOffsets has one entry per
// polygon plus one and indexes rings. Polygon p owns rings
// polygonOffsets[p] to polygonOffsets[p+1]-1, the first of which is its
// exterior and the rest its holes; ring r's vertices are
// latsDeg[ringOffsets[r]:ringOffsets[r+1]] / lngsDeg[...]. Rings are open,
// as in [Handle.CellsToBoundaries] — append the first vertex for a closed
// ring. Vertex order is h3o's: exteriors wind counter-clockwise and holes
// clockwise, the winding the cell edges carry.
//
// The cells must share one resolution and be unique. A non-H3 cell, mixed
// resolutions or a duplicate fail the whole call with
// [ErrDissolveInvalidCell], [ErrDissolveMixedResolution] or
// [ErrDissolveDuplicateInput]; like [Handle.CompactCells] there is no
// per-element status, because the output has no per-input row. An empty
// input yields no polygon and offsets of length one.
//
// For slice reuse across calls, see [Handle.DissolveInto].
func (inst *Handle) Dissolve(
	ctx context.Context,
	cells []uint64,
) (latsDeg []float64, lngsDeg []float64, ringOffsets []int32, polygonOffsets []int32, err error) {
	return inst.DissolveInto(ctx, cells, nil, nil, nil, nil)
}

// DissolveInto is [Handle.Dissolve] with reusable destination slices grown
// via [slices.Grow].
//
// Uses the one-retry grow protocol on three sizes at once (vertices, rings,
// polygons); they are known only after the dissolve, so a retry dissolves
// again. The initial caps are 6*n vertices, n rings and n polygons (or the
// caller's destination capacities when larger).
func (inst *Handle) DissolveInto(
	ctx context.Context,
	cells []uint64,
	latsDegDst []float64,
	lngsDegDst []float64,
	ringOffsetsDst []int32,
	polygonOffsetsDst []int32,
) (latsDeg []float64, lngsDeg []float64, ringOffsets []int32, polygonOffsets []int32, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	if n == 0 {
		latsDeg = latsDegDst[:0]
		lngsDeg = lngsDegDst[:0]
		ringOffsets = slices.Grow(ringOffsetsDst[:0], 1)[:1]
		ringOffsets[0] = 0
		polygonOffsets = slices.Grow(polygonOffsetsDst[:0], 1)[:1]
		polygonOffsets[0] = 0
		return
	}

	vertexCap := heuristicCap(max(cap(latsDegDst), cap(lngsDegDst)), n, 6, 0, 16, inst.testInitCap)
	ringCap := heuristicCap(max(cap(ringOffsetsDst)-1, 0), n, 1, 0, 4, inst.testInitCap)
	polygonCap := heuristicCap(max(cap(polygonOffsetsDst)-1, 0), n, 1, 0, 4, inst.testInitCap)

	for attempt := range 2 {
		// Scratch layout: cells(8n) | lats(8*vertexCap) | lngs(8*vertexCap) |
		// ringOffsets(4*(ringCap+1)) | polygonOffsets(4*(polygonCap+1)) |
		// needed(3*4).
		var layout scratchLayout
		cellsRel := layout.alloc(n, 8)
		latsRel := layout.alloc(vertexCap, 8)
		lngsRel := layout.alloc(vertexCap, 8)
		ringRel := layout.alloc(ringCap+1, 4)
		polyRel := layout.alloc(polygonCap+1, 4)
		neededRel := layout.alloc(3, 4)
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
		ringOff := base + ringRel
		polyOff := base + polyRel
		neededOff := base + neededRel

		err = inst.writeU64s(cellsOff, cells)
		if err != nil {
			return
		}

		var rc uint32
		rc, err = inst.call(ctx, inst.fnDissolve,
			uint64(cellsOff), uint64(uint32(n)),
			uint64(latsOff), uint64(lngsOff),
			uint64(ringOff), uint64(polyOff),
			uint64(uint32(vertexCap)), uint64(uint32(ringCap)), uint64(uint32(polygonCap)),
			uint64(neededOff),
		)
		if err != nil {
			err = eh.Errorf("h3_dissolve: %w", err)
			return
		}

		switch rc {
		case growOK, growNeedMore:
			var neededVertices, neededRings, neededPolygons uint32
			neededVertices, err = inst.readU32(neededOff)
			if err != nil {
				return
			}
			neededRings, err = inst.readU32(neededOff + 4)
			if err != nil {
				return
			}
			neededPolygons, err = inst.readU32(neededOff + 8)
			if err != nil {
				return
			}
			if rc == growNeedMore {
				if attempt == 1 {
					err = eb.Build().Int("vertexCap", vertexCap).Int("ringCap", ringCap).Int("polygonCap", polygonCap).Errorf("%w", ErrGrowProtocol)
					return
				}
				vertexCap, err = checkedCap(neededVertices, 16)
				if err != nil {
					return
				}
				ringCap, err = checkedCap(neededRings, 4)
				if err != nil {
					return
				}
				polygonCap, err = checkedCap(neededPolygons, 4)
				if err != nil {
					return
				}
				inst.growRetries++
				continue
			}
			nVertices := min(int(neededVertices), vertexCap)
			nRings := min(int(neededRings), ringCap)
			nPolygons := min(int(neededPolygons), polygonCap)
			latsDeg = slices.Grow(latsDegDst[:0], nVertices)[:nVertices]
			lngsDeg = slices.Grow(lngsDegDst[:0], nVertices)[:nVertices]
			ringOffsets = slices.Grow(ringOffsetsDst[:0], nRings+1)[:nRings+1]
			polygonOffsets = slices.Grow(polygonOffsetsDst[:0], nPolygons+1)[:nPolygons+1]
			err = inst.readF64s(latsOff, latsDeg)
			if err != nil {
				return
			}
			err = inst.readF64s(lngsOff, lngsDeg)
			if err != nil {
				return
			}
			err = inst.readI32s(ringOff, ringOffsets)
			if err != nil {
				return
			}
			err = inst.readI32s(polyOff, polygonOffsets)
			return

		case dissolveInvalidCell:
			err = eb.Build().Int("n", n).Errorf("%w", ErrDissolveInvalidCell)
			return

		case dissolveMixedResolution:
			err = eb.Build().Int("n", n).Errorf("%w", ErrDissolveMixedResolution)
			return

		case dissolveDuplicate:
			err = eb.Build().Int("n", n).Errorf("%w", ErrDissolveDuplicateInput)
			return

		case dissolveInternal:
			err = eb.Build().Int("n", n).Errorf("h3_dissolve: dissolution failed")
			return

		default:
			err = eb.Build().Uint32("rc", rc).Errorf("h3_dissolve: unknown return code")
			return
		}
	}
	return
}
