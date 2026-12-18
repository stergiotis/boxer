package h3

import (
	"context"
	"slices"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// GridDisks returns the k-ring neighbourhood of each input cell in CSR
// layout: outCells holds all neighbours concatenated, offsets has length
// N+1 with offsets[0]==0 and offsets[i+1]-offsets[i] == ringSize(cells[i]).
// Row i's neighbours occupy outCells[offsets[i]:offsets[i+1]].
//
// k==0 returns each cell itself.
//
// Uses the one-retry grow protocol.
func (inst *Handle) GridDisks(
	ctx context.Context,
	k uint8,
	cells []uint64,
	outCellsDst []uint64,
	offsetsDst []int32,
	statusDst []StatusE,
) (outCells []uint64, offsets []int32, status []StatusE, err error) {
	if err = inst.checkOpen(); err != nil {
		return
	}
	n := len(cells)
	offsets = slices.Grow(offsetsDst[:0], n+1)[:n+1]
	status = slices.Grow(statusDst[:0], n)[:n]
	if n == 0 {
		outCells = outCellsDst[:0]
		offsets[0] = 0
		return
	}

	// Per-cell upper bound (non-pentagon): 3k(k+1)+1.
	perCellMax := int64(3)*int64(k)*(int64(k)+1) + 1
	if int64(n) > int64(maxScratchBytes)/8/perCellMax {
		err = eb.Build().Int("n", n).Uint8("k", k).Int("limit", maxScratchBytes).Errorf("%w", ErrScratchTooLarge)
		return
	}
	outCap := int(int64(n) * perCellMax)
	if inst.testInitCap > 0 && inst.testInitCap < outCap {
		outCap = inst.testInitCap
	}

	for attempt := range 2 {
		var layout scratchLayout
		cellsRel := layout.alloc(n, 8)
		offsetsRel := layout.alloc(n+1, 4)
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
		offsetsOff := base + offsetsRel
		outOff := base + outRel
		neededOff := base + neededRel
		statusOff := base + statusRel

		err = inst.writeU64s(cellsOff, cells)
		if err != nil {
			return
		}

		var rc uint32
		rc, err = inst.call(ctx, inst.fnGridDisk,
			uint64(cellsOff), uint64(uint32(n)),
			uint64(uint32(k)),
			uint64(outOff), uint64(offsetsOff),
			uint64(uint32(outCap)),
			uint64(neededOff), uint64(statusOff),
		)
		if err != nil {
			err = eh.Errorf("h3_grid_disk: %w", err)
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
			count := min(int(needed), outCap)
			outCells = slices.Grow(outCellsDst[:0], count)[:count]
			err = inst.readU64s(outOff, outCells)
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

		default:
			err = eb.Build().Uint32("rc", rc).Errorf("h3_grid_disk: unknown return code")
			return
		}
	}
	return
}
