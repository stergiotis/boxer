package h3

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

type gridDiskRecord struct {
	Name       string   `json:"name"`
	Cell       uint64   `json:"cell"`
	K          uint32   `json:"k"`
	Neighbours []uint64 `json:"neighbours"`
}

func TestGridDisks_Golden(t *testing.T) {
	recs := readNDJSON[gridDiskRecord](t, "golden_grid_disk.ndjson")
	require.NotEmpty(t, recs)

	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	byK := make(map[uint32][]gridDiskRecord, 4)
	for _, r := range recs {
		byK[r.K] = append(byK[r.K], r)
	}
	for k, group := range byK {
		cells := make([]uint64, len(group))
		for i, r := range group {
			cells[i] = r.Cell
		}
		out, offsets, status, err := h.GridDisks(ctx, uint8(k), cells, nil, nil, nil)
		require.NoError(t, err)
		requireCSRInvariants(t, offsets, len(cells), len(out))
		for i, r := range group {
			require.Equal(t, StatusOk, status[i], "name=%s k=%d", r.Name, k)
			got := out[offsets[i]:offsets[i+1]]
			gotSorted := append([]uint64(nil), got...)
			wantSorted := append([]uint64(nil), r.Neighbours...)
			slices.Sort(gotSorted)
			slices.Sort(wantSorted)
			require.Equal(t, wantSorted, gotSorted, "name=%s k=%d", r.Name, k)
		}
	}
}

func TestGridDisks_KZeroReturnsCellItself(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	lats := []float64{0.0, 37.7749, 48.8566}
	lngs := []float64{0.0, -122.4194, 2.3522}
	cells, _, err := h.LatLngsToCells(ctx, ResolutionR5, lats, lngs, nil, nil)
	require.NoError(t, err)

	out, offsets, status, err := h.GridDisks(ctx, 0, cells, nil, nil, nil)
	require.NoError(t, err)
	requireCSRInvariants(t, offsets, len(cells), len(out))
	for i, c := range cells {
		require.Equal(t, StatusOk, status[i])
		row := out[offsets[i]:offsets[i+1]]
		require.Equal(t, []uint64{c}, row)
	}
}

func TestGridDisks_GrowProtocol(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	lats := []float64{37.7749}
	lngs := []float64{-122.4194}
	cells, _, err := h.LatLngsToCells(ctx, ResolutionR5, lats, lngs, nil, nil)
	require.NoError(t, err)

	// Force attempt 0 to under-provision capacity so h3_grid_disk returns
	// GROW_NEED_MORE and exercises the retry path.
	h.testInitCap = 1
	defer func() { h.testInitCap = 0 }()
	before := h.growRetries

	undersized := make([]uint64, 0, 1)
	out, offsets, _, err := h.GridDisks(ctx, 2, cells, undersized, nil, nil)
	require.NoError(t, err)
	require.Equal(t, before+1, h.growRetries, "expected GROW_NEED_MORE retry")
	require.Equal(t, int32(len(out)), offsets[1])
	require.GreaterOrEqual(t, len(out), 15)
}
