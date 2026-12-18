package h3

import (
	"context"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Compact return codes in lock-step with rust/h3bridge/src/lib.rs.
const (
	compactOK               uint32 = 0
	compactMixedResolution  uint32 = 1
	compactDuplicate        uint32 = 2
	compactInvalidCellInput uint32 = 3
)

// CompactCells collapses a set of H3 cells at a single resolution into the
// smallest equivalent set possible at mixed (coarser) resolutions. Input
// cells must all be at the same resolution and must be unique; both
// conditions surface as [ErrCompactMixedResolution] or
// [ErrCompactDuplicateInput] respectively.
//
// No per-element status slice: compact has no stable 1:1 mapping from input
// to output.
func (inst *Handle) CompactCells(
	ctx context.Context,
	cells []uint64,
	compactedDst []uint64,
) (compacted []uint64, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	if n == 0 {
		compacted = compactedDst[:0]
		return
	}

	// Scratch layout: cells(8n) | out(8n) | count(4).
	var layout scratchLayout
	cellsRel := layout.alloc(n, 8)
	outRel := layout.alloc(n, 8)
	countRel := layout.alloc(1, 4)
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
	outOff := base + outRel
	countOff := base + countRel

	err = inst.writeU64s(cellsOff, cells)
	if err != nil {
		return
	}

	var rc uint32
	rc, err = inst.call(ctx, inst.fnCompactCells,
		uint64(cellsOff), uint64(uint32(n)),
		uint64(outOff), uint64(countOff),
	)
	if err != nil {
		err = eh.Errorf("h3_compact_cells: %w", err)
		return
	}

	switch rc {
	case compactOK:
		var count uint32
		count, err = inst.readU32(countOff)
		if err != nil {
			return
		}
		if int(count) > n {
			count = uint32(n)
		}
		compacted = slices.Grow(compactedDst[:0], int(count))[:count]
		err = inst.readU64s(outOff, compacted)
		return
	case compactMixedResolution:
		err = eb.Build().Int("n", n).Errorf("%w", ErrCompactMixedResolution)
		return
	case compactDuplicate:
		err = eb.Build().Int("n", n).Errorf("%w", ErrCompactDuplicateInput)
		return
	case compactInvalidCellInput:
		err = eb.Build().Int("n", n).Errorf("h3: compact input contains a non-H3 cell")
		return
	default:
		err = eb.Build().Uint32("rc", rc).Errorf("h3_compact_cells: unknown return code")
		return
	}
}

// UncompactCells expands a (possibly mixed-resolution) set of cells into
// a flat set of cells at the target resolution res. Each input cell whose
// resolution is finer than res is skipped and flagged
// [StatusInvalidResolution] in statusDst; invalid cell inputs are flagged
// [StatusInvalidCell]. The output is flat — not CSR — so consumers lose
// per-input provenance; use [Handle.CellsToChildren] when provenance
// matters.
//
// Uses the one-retry grow protocol identical to [Handle.CellsToChildren].
func (inst *Handle) UncompactCells(
	ctx context.Context,
	res ResolutionE,
	cells []uint64,
	expandedDst []uint64,
	statusDst []StatusE,
) (expanded []uint64, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	status = slices.Grow(statusDst[:0], n)[:n]
	if n == 0 {
		expanded = expandedDst[:0]
		return
	}

	outCap := heuristicCap(cap(expandedDst), n, 49, 0, 8, inst.testInitCap)

	for attempt := range 2 {
		var layout scratchLayout
		cellsRel := layout.alloc(n, 8)
		outRel := layout.alloc(outCap, 8)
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
		outOff := base + outRel
		neededOff := base + neededRel
		statusOff := base + statusRel

		err = inst.writeU64s(cellsOff, cells)
		if err != nil {
			return
		}

		var rc uint32
		rc, err = inst.call(ctx, inst.fnUncompactCells,
			uint64(cellsOff), uint64(uint32(n)),
			uint64(uint32(res)),
			uint64(outOff),
			uint64(uint32(outCap)),
			uint64(neededOff), uint64(statusOff),
		)
		if err != nil {
			err = eh.Errorf("h3_uncompact_cells: %w", err)
			return
		}

		switch rc {
		case growOK:
			var needed uint32
			needed, err = inst.readU32(neededOff)
			if err != nil {
				return
			}
			err = inst.readStatus(statusOff, status)
			if err != nil {
				return
			}
			count := min(int(needed), outCap)
			expanded = slices.Grow(expandedDst[:0], count)[:count]
			err = inst.readU64s(outOff, expanded)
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

		case growBadResolution:
			err = eb.Build().Uint8("res", uint8(res)).Errorf("h3_uncompact_cells: %w", ErrInvalidResolution)
			return

		default:
			err = eb.Build().Uint32("rc", rc).Errorf("h3_uncompact_cells: unknown return code")
			return
		}
	}
	return
}
