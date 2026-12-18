package h3

import (
	"context"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Polyfill-specific return codes, in lock-step with rust/h3bridge/src/lib.rs.
const (
	polyfillBadMode       uint32 = 2
	polyfillBadGeometry   uint32 = 3
	polyfillBadResolution uint32 = 4
)

// PolygonToCells returns the H3 cells at res that cover the given polygon
// under the requested containment mode. vertsLat and vertsLng are parallel
// []float64 slices of all vertices across all rings; ringOffsets has
// length ringCount+1, with ringOffsets[0] == 0, ringOffsets[ringCount] ==
// len(vertsLat), and monotone non-decreasing. The first ring is the
// exterior boundary; subsequent rings (if any) are holes.
//
// Ring winding is agnostic: both clockwise and counter-clockwise rings are
// accepted and yield identical coverage; holes are always subtracted from the
// exterior. Coordinates must be finite degrees (NaN/Inf fails with
// [ErrBadPolygonGeometry]). h3o's transmeridian heuristic is enabled, so edges
// spanning more than 180° in longitude are treated as crossing the ±180°
// antimeridian and split accordingly; callers with non-antimeridian edges
// wider than 180° must subdivide them first.
//
// Single-polygon API: callers with multiple polygons loop. Variable-arity
// output uses the one-retry grow protocol.
func (inst *Handle) PolygonToCells(
	ctx context.Context,
	res ResolutionE,
	mode ContainmentModeE,
	vertsLat []float64,
	vertsLng []float64,
	ringOffsets []int32,
	cellsDst []uint64,
) (cells []uint64, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	if len(vertsLat) != len(vertsLng) {
		err = eb.Build().Int("lats", len(vertsLat)).Int("lngs", len(vertsLng)).Errorf("h3: vert lat/lng length mismatch")
		return
	}
	if len(ringOffsets) < 2 {
		err = eb.Build().Int("ringOffsets", len(ringOffsets)).Errorf("h3: PolygonToCells needs at least one ring (ringOffsets length >= 2)")
		return
	}
	ringCount := len(ringOffsets) - 1
	totalVerts := len(vertsLat)
	if int(ringOffsets[0]) != 0 || int(ringOffsets[ringCount]) != totalVerts {
		err = eb.Build().Int("total", totalVerts).Int32("first", ringOffsets[0]).Int32("last", ringOffsets[ringCount]).Errorf("h3: ring offsets do not bound vert slice")
		return
	}
	for i := range ringCount {
		if ringOffsets[i] < 0 || ringOffsets[i+1] < ringOffsets[i] {
			err = eb.Build().Int("ring", i).Int32("start", ringOffsets[i]).Int32("end", ringOffsets[i+1]).Errorf("%w", ErrBadPolygonGeometry)
			return
		}
	}

	// Heuristic initial output cap: 8 cells per vertex, at least 64.
	// Grown via one-retry on need-more.
	outCap := heuristicCap(cap(cellsDst), totalVerts, 8, 64, 8, inst.testInitCap)

	for attempt := range 2 {
		// Scratch layout: lats(8n) | lngs(8n) | ringOffsets(4(rc+1)) |
		// cells(8*outCap) | needed(4).
		var layout scratchLayout
		latsRel := layout.alloc(totalVerts, 8)
		lngsRel := layout.alloc(totalVerts, 8)
		ringRel := layout.alloc(ringCount+1, 4)
		cellsRel := layout.alloc(outCap, 8)
		neededRel := layout.alloc(1, 4)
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
		ringOff := base + ringRel
		cellsOff := base + cellsRel
		neededOff := base + neededRel

		err = inst.writeF64s(latsOff, vertsLat)
		if err != nil {
			return
		}
		err = inst.writeF64s(lngsOff, vertsLng)
		if err != nil {
			return
		}
		err = inst.writeI32s(ringOff, ringOffsets)
		if err != nil {
			return
		}

		var rc uint32
		rc, err = inst.call(ctx, inst.fnPolygonToCells,
			uint64(latsOff), uint64(lngsOff),
			uint64(ringOff), uint64(uint32(ringCount)),
			uint64(uint32(res)), uint64(uint32(mode)),
			uint64(cellsOff),
			uint64(uint32(outCap)),
			uint64(neededOff),
		)
		if err != nil {
			err = eh.Errorf("h3_polygon_to_cells: %w", err)
			return
		}

		switch rc {
		case growOK:
			var needed uint32
			needed, err = inst.readU32(neededOff)
			if err != nil {
				return
			}
			count := min(int(needed), outCap)
			cells = slices.Grow(cellsDst[:0], count)[:count]
			err = inst.readU64s(cellsOff, cells)
			return

		case growNeedMore:
			if attempt == 1 {
				err = eb.Build().Int("cap", outCap).Errorf("%w", ErrGrowProtocol)
				return
			}
			var needed uint32
			needed, err = inst.readU32(neededOff)
			if err != nil {
				return
			}
			outCap, err = checkedCap(needed, 8)
			if err != nil {
				return
			}
			inst.growRetries++

		case polyfillBadMode:
			err = eb.Build().Uint8("mode", uint8(mode)).Errorf("%w", ErrBadContainmentMode)
			return

		case polyfillBadResolution:
			err = eb.Build().Uint8("res", uint8(res)).Errorf("%w", ErrInvalidResolution)
			return

		case polyfillBadGeometry:
			err = eb.Build().Int("rings", ringCount).Int("verts", totalVerts).Errorf("%w", ErrBadPolygonGeometry)
			return

		default:
			err = eb.Build().Uint32("rc", rc).Errorf("h3_polygon_to_cells: unknown return code")
			return
		}
	}
	return
}
