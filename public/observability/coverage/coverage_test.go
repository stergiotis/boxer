package coverage

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stergiotis/boxer/public/observability/coverage/covsnap"
	"github.com/stretchr/testify/require"
)

// The probe must error in every test-binary flavor: uninstrumented and
// set/count-mode runs fail WriteCounters' covermode gate, and atomic-mode
// runs (e.g. -race -cover in CI) fail on meta-data finalization, which test
// binaries defer to an exit hook. If a toolchain bump ever makes this pass,
// the probe's contract changed — re-check ProbeRuntimeSupport's doc and the
// cover lane script before loosening the assertion.
func TestProbeRuntimeSupportErrsInTestBinaries(t *testing.T) {
	require.Error(t, ProbeRuntimeSupport())
}

func smallTestMeta() *covsnap.MetaProfile {
	return &covsnap.MetaProfile{
		Hash:       [16]byte{1, 2, 3},
		TotalUnits: 3,
		TotalStmts: 10,
		Pkgs: []covsnap.PkgMeta{
			{
				Path:     "pkg",
				UnitBase: 0,
				NumUnits: 3,
				NumStmts: 10,
				Funcs: []covsnap.FuncMeta{
					{
						Name:     "f0",
						UnitBase: 0,
						NumStmts: 6,
						Units:    []covsnap.UnitMeta{{NxStmts: 2}, {NxStmts: 4}},
					},
					{
						Name:     "f1",
						UnitBase: 2,
						NumStmts: 4,
						Units:    []covsnap.UnitMeta{{NxStmts: 4}},
					},
				},
			},
		},
	}
}

func TestAccumulatorFold_AtomicValidationOnError(t *testing.T) {
	meta := smallTestMeta()
	acc := NewAccumulator(meta, AccumulatorOptions{})

	// First entry valid, second entry invalid — Fold must fail without mutating seq or covered set.
	_, err := acc.Fold(&covsnap.CounterSnapshot{
		MetaHash: meta.Hash,
		Funcs: []covsnap.FuncCounters{
			{PkgIdx: 0, FuncIdx: 0, Counters: []uint32{1, 0}},
			{PkgIdx: 0, FuncIdx: 99, Counters: []uint32{1}},
		},
	}, 100)
	require.Error(t, err)
	require.Equal(t, uint64(0), acc.Seq())
	require.Equal(t, uint32(0), acc.Status().CoveredUnits)
	require.True(t, acc.CoveredBitmap().IsEmpty())
}

func TestAccumulatorFold_MultiSegmentAndPostClearDisjointUnits(t *testing.T) {
	meta := smallTestMeta()
	acc := NewAccumulator(meta, AccumulatorOptions{RestateEvery: 10})

	// Multi-segment snapshot: same function appears twice with disjoint units.
	upd1, err := acc.Fold(&covsnap.CounterSnapshot{
		MetaHash: meta.Hash,
		Funcs: []covsnap.FuncCounters{
			{PkgIdx: 0, FuncIdx: 0, Counters: []uint32{1, 0}},
			{PkgIdx: 0, FuncIdx: 0, Counters: []uint32{0, 1}},
		},
	}, 100)
	require.NoError(t, err)
	require.Equal(t, uint32(2), upd1.Status.CoveredUnits)
	require.Equal(t, uint32(6), upd1.Status.CoveredStmts)
	require.Equal(t, uint32(1), upd1.Status.CoveredFuncs)
	require.Len(t, upd1.Funcs, 1)
	require.Equal(t, uint32(2), upd1.Funcs[0].CoveredUnits)

	// Separate accumulator testing post-clear: unit 0 first, then unit 1 alone (nonzero == before == 1).
	acc2 := NewAccumulator(meta, AccumulatorOptions{RestateEvery: 10})
	_, err = acc2.Fold(&covsnap.CounterSnapshot{
		MetaHash: meta.Hash,
		Funcs:    []covsnap.FuncCounters{{PkgIdx: 0, FuncIdx: 0, Counters: []uint32{1, 0}}},
	}, 100)
	require.NoError(t, err)

	upd2, err := acc2.Fold(&covsnap.CounterSnapshot{
		MetaHash: meta.Hash,
		Funcs:    []covsnap.FuncCounters{{PkgIdx: 0, FuncIdx: 0, Counters: []uint32{0, 1}}},
	}, 200)
	require.NoError(t, err)
	require.Equal(t, uint32(2), upd2.Status.CoveredUnits)
	require.Equal(t, uint32(6), upd2.Status.CoveredStmts)
	require.Equal(t, []uint32{1}, upd2.Units.ToArray())
	require.Len(t, upd2.Funcs, 1)
	require.Equal(t, uint32(2), upd2.Funcs[0].CoveredUnits)
}

func TestDiffCounters_ValidatesBeforeAndMergesSegments(t *testing.T) {
	meta := smallTestMeta()
	_, err := DiffCounters(meta,
		&covsnap.CounterSnapshot{
			MetaHash: meta.Hash,
			Funcs:    []covsnap.FuncCounters{{PkgIdx: 0, FuncIdx: 99, Counters: []uint32{1}}},
		},
		&covsnap.CounterSnapshot{MetaHash: meta.Hash},
	)
	require.Error(t, err)

	// Multi-segment after snapshot repeating (0,0) must count the function once.
	d, err := DiffCounters(meta,
		&covsnap.CounterSnapshot{MetaHash: meta.Hash},
		&covsnap.CounterSnapshot{
			MetaHash: meta.Hash,
			Funcs: []covsnap.FuncCounters{
				{PkgIdx: 0, FuncIdx: 0, Counters: []uint32{1, 0}},
				{PkgIdx: 0, FuncIdx: 0, Counters: []uint32{0, 1}},
			},
		},
	)
	require.NoError(t, err)
	require.Equal(t, uint32(1), d.Funcs)
	require.Equal(t, []uint32{0, 1}, d.Units.ToArray())
}

func TestByteReader_UlebRejects63BitOverflow(t *testing.T) {
	// 10th byte with value 0x02 sets bit 64 and overflows uint64.
	r := &byteReader{b: []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x02}}
	_, err := r.uleb()
	require.Error(t, err)

	// MaxUint64 (10th byte == 0x01) must succeed.
	r2 := &byteReader{b: []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}}
	v, err := r2.uleb()
	require.NoError(t, err)
	require.Equal(t, ^uint64(0), v)
}

func TestSetupSignalTrap_StopAndErrorWrap(t *testing.T) {
	c := NewCollector()
	dir := t.TempDir()
	stop, err := c.SetupSignalTrap(filepath.Join(dir, "counters"), filepath.Join(dir, "meta"), syscall.SIGUSR2)
	require.NoError(t, err)
	require.NotNil(t, stop)
	stop()
	stop() // idempotent

	// Create a regular file to force MkdirAll failure and verify wrapped os error.
	blocker := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
	_, err = c.SetupSignalTrap(filepath.Join(blocker, "sub"), "", syscall.SIGUSR2)
	require.Error(t, err)
}
