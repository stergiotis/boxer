package h3

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type validateRecord struct {
	Name  string `json:"name"`
	Cell  uint64 `json:"cell"`
	Res   uint8  `json:"res"`
	Valid bool   `json:"valid"`
}

func TestAreValidCells_Golden(t *testing.T) {
	recs := readNDJSON[validateRecord](t, "golden_validate.ndjson")
	require.NotEmpty(t, recs)

	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	cells := make([]uint64, len(recs))
	for i, r := range recs {
		cells[i] = r.Cell
	}
	valid, err := h.AreValidCells(ctx, cells, nil)
	require.NoError(t, err)
	for i, r := range recs {
		require.Equal(t, r.Valid, valid[i], "name=%s", r.Name)
	}
}

func TestGetResolutions_Golden(t *testing.T) {
	recs := readNDJSON[validateRecord](t, "golden_validate.ndjson")
	require.NotEmpty(t, recs)

	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	cells := make([]uint64, len(recs))
	for i, r := range recs {
		cells[i] = r.Cell
	}
	res, status, err := h.GetResolutions(ctx, cells, nil, nil)
	require.NoError(t, err)
	for i, r := range recs {
		if r.Valid {
			require.Equal(t, StatusOk, status[i], "name=%s", r.Name)
			require.Equal(t, ResolutionE(r.Res), res[i], "name=%s", r.Name)
		} else {
			require.Equal(t, StatusInvalidCell, status[i], "name=%s", r.Name)
		}
	}
}

func TestValidate_WasmParity(t *testing.T) {
	// Verify the pure-Go h3cell-backed AreValidCells and GetResolutions agree
	// with the WASM h3_are_valid and h3_get_resolution exports on all golden
	// records and edge cases.
	recs := readNDJSON[validateRecord](t, "golden_validate.ndjson")
	require.NotEmpty(t, recs)

	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	cells := make([]uint64, len(recs))
	for i, r := range recs {
		cells[i] = r.Cell
	}
	goValid, err := h.AreValidCells(ctx, cells, nil)
	require.NoError(t, err)
	goRes, goStatus, err := h.GetResolutions(ctx, cells, nil, nil)
	require.NoError(t, err)

	n := len(cells)
	var layout scratchLayout
	cellsRel := layout.alloc(n, 8)
	validRel := layout.alloc(n, 1)
	resRel := layout.alloc(n, 1)
	statusRel := layout.alloc(n, 1)
	total, err := layout.total()
	require.NoError(t, err)

	base, err := h.ensureScratch(ctx, total)
	require.NoError(t, err)
	require.NoError(t, h.writeU64s(base+cellsRel, cells))

	_, err = h.call(ctx, h.fnAreValid, uint64(base+cellsRel), uint64(uint32(n)), uint64(base+validRel))
	require.NoError(t, err)
	rawValid, err := h.readBytes(base+validRel, n)
	require.NoError(t, err)
	for i, b := range rawValid {
		require.Equal(t, b != 0, goValid[i], "AreValidCells mismatch at idx=%d", i)
	}

	_, err = h.call(ctx, h.fnGetResolution, uint64(base+cellsRel), uint64(uint32(n)), uint64(base+resRel), uint64(base+statusRel))
	require.NoError(t, err)
	rawRes, err := h.readBytes(base+resRel, n)
	require.NoError(t, err)
	wasmStatus := make([]StatusE, n)
	require.NoError(t, h.readStatus(base+statusRel, wasmStatus))
	for i := range n {
		require.Equal(t, wasmStatus[i], goStatus[i], "GetResolutions status mismatch at idx=%d", i)
		require.Equal(t, ResolutionE(rawRes[i]), goRes[i], "GetResolutions value mismatch at idx=%d", i)
	}
}
