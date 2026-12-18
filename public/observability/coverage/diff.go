package coverage

import (
	"bytes"
	"math"
	"runtime/coverage"

	"github.com/RoaringBitmap/roaring"
	"github.com/stergiotis/boxer/public/observability/coverage/covsnap"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ReadCounters snapshots the process's live counters into buf and decodes
// them. It is the side-effect-free read a bracket takes twice; unlike
// Sampler.Sample it folds nothing and consumes nothing from the published
// stream, so any number of readers may call it, each with a buffer of its own.
// It fails on a binary without -cover -covermode=atomic.
func ReadCounters(buf *bytes.Buffer) (snap *covsnap.CounterSnapshot, err error) {
	buf.Reset()
	err = coverage.WriteCounters(buf)
	if err != nil {
		return nil, eh.Errorf("unable to snapshot coverage counters: %w", err)
	}
	snap, err = DecodeCounters(buf.Bytes())
	if err != nil {
		return nil, eh.Errorf("unable to decode this binary's coverage counters: %w", err)
	}
	return
}

// Diff is what moved between two counter snapshots of one build.
type Diff struct {
	// Units holds the global unit ids whose counter differs between the two
	// snapshots.
	Units *roaring.Bitmap
	// Funcs counts the functions that own at least one changed unit.
	Funcs uint32
}

func mergeSnapshotCounters(meta *covsnap.MetaProfile, snap *covsnap.CounterSnapshot) (merged map[[2]uint32][]uint32, err error) {
	merged = make(map[[2]uint32][]uint32, len(snap.Funcs))
	for _, fc := range snap.Funcs {
		_, fn, ok := meta.LookupFunc(fc.PkgIdx, fc.FuncIdx)
		if !ok {
			return nil, eb.Build().Uint32("pkgIdx", fc.PkgIdx).Uint32("funcIdx", fc.FuncIdx).Errorf("counter snapshot references an unknown function")
		}
		if len(fc.Counters) != len(fn.Units) {
			return nil, eb.Build().Int("counters", len(fc.Counters)).Uint32("pkgIdx", fc.PkgIdx).Uint32("funcIdx", fc.FuncIdx).Int("units", len(fn.Units)).Errorf("counter snapshot has a different number of counters than the function has units")
		}
		key := [2]uint32{fc.PkgIdx, fc.FuncIdx}
		acc, exists := merged[key]
		if !exists {
			acc = make([]uint32, len(fc.Counters))
			copy(acc, fc.Counters)
			merged[key] = acc
			continue
		}
		for i, c := range fc.Counters {
			if uint64(acc[i])+uint64(c) > math.MaxUint32 {
				acc[i] = math.MaxUint32
			} else {
				acc[i] += c
			}
		}
	}
	return merged, nil
}

// DiffCounters returns the units whose counter changed from before to after.
// It is the attribution primitive: counters are monotone, so a unit whose
// counter moved between two reads executed between them, whether or not it had
// executed before — which is what the accumulator's 0→1 fold cannot say. A
// function absent from before is one that had not executed; every non-zero
// counter of its after entry counts as changed. Multi-segment snapshots that
// repeat a (PkgIdx, FuncIdx) are summed before diffing so each function is
// counted once. Both snapshots must belong to meta's build.
func DiffCounters(meta *covsnap.MetaProfile, before *covsnap.CounterSnapshot, after *covsnap.CounterSnapshot) (d Diff, err error) {
	if before.MetaHash != meta.Hash || after.MetaHash != meta.Hash {
		return Diff{}, eb.Build().Hex("beforeMetaHash", before.MetaHash[:]).Hex("afterMetaHash", after.MetaHash[:]).Hex("buildMetaHash", meta.Hash[:]).Errorf("counter snapshots do not belong to the build")
	}
	prev, err := mergeSnapshotCounters(meta, before)
	if err != nil {
		return Diff{}, err
	}
	curr, err := mergeSnapshotCounters(meta, after)
	if err != nil {
		return Diff{}, err
	}
	d.Units = roaring.New()
	for key, counters := range curr {
		_, fn, _ := meta.LookupFunc(key[0], key[1])
		was := prev[key]
		touched := false
		for i, c := range counters {
			if i < len(was) && was[i] == c {
				continue
			}
			if i >= len(was) && c == 0 {
				continue
			}
			d.Units.Add(fn.UnitBase + uint32(i))
			touched = true
		}
		if touched {
			d.Funcs++
		}
	}
	return
}
