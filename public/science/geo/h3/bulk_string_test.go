package h3

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type stringRecord struct {
	Name   string `json:"name"`
	Cell   uint64 `json:"cell"`
	Res    uint8  `json:"res"`
	String string `json:"string"`
}

func TestCellsToStrings_Golden(t *testing.T) {
	recs := readNDJSON[stringRecord](t, "golden_strings.ndjson")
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
	buf, offsets, status, err := h.CellsToStrings(ctx, cells, nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, int32(0), offsets[0])
	require.Equal(t, int32(len(buf)), offsets[len(cells)])
	for i, r := range recs {
		require.Equal(t, StatusOk, status[i], "name=%s", r.Name)
		got := string(buf[offsets[i]:offsets[i+1]])
		require.Equal(t, r.String, got, "name=%s", r.Name)
	}
}

func TestStringsToCells_RoundTrip(t *testing.T) {
	recs := readNDJSON[stringRecord](t, "golden_strings.ndjson")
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

	buf, offsets, _, err := h.CellsToStrings(ctx, cells, nil, nil, nil)
	require.NoError(t, err)

	decoded, status, err := h.StringsToCells(ctx, buf, offsets, nil, nil)
	require.NoError(t, err)
	for i, r := range recs {
		require.Equal(t, StatusOk, status[i], "name=%s", r.Name)
		require.Equal(t, r.Cell, decoded[i], "name=%s", r.Name)
	}
}

func TestStringsToCells_InvalidInputFlagsStatus(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	buf := []byte("garbage!")
	offsets := []int32{0, int32(len(buf))}
	_, status, err := h.StringsToCells(ctx, buf, offsets, nil, nil)
	require.NoError(t, err)
	require.Equal(t, StatusInvalidString, status[0])
}

func TestStringsToCells_InvalidCSROffsets(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	buf := []byte("8928308280fffff8928308280fffff")

	// Empty offsets
	_, _, err = h.StringsToCells(ctx, nil, nil, nil, nil)
	require.Error(t, err)

	// Non-zero offsets[0]
	_, _, err = h.StringsToCells(ctx, buf, []int32{1, int32(len(buf))}, nil, nil)
	require.Error(t, err)

	// Non-monotone offsets
	_, _, err = h.StringsToCells(ctx, buf, []int32{0, 15, 10, int32(len(buf))}, nil, nil)
	require.Error(t, err)

	// Terminating offset != len(buf)
	_, _, err = h.StringsToCells(ctx, buf, []int32{0, 15}, nil, nil)
	require.Error(t, err)

	// Negative offset
	_, _, err = h.StringsToCells(ctx, buf, []int32{0, -1, int32(len(buf))}, nil, nil)
	require.Error(t, err)
}

func TestCellsToStrings_WasmParity(t *testing.T) {
	// Exercise the WASM h3_cell_to_string export directly (including the stack
	// hex formatter) and verify 100% parity with the pure-Go CellsToStrings path.
	recs := readNDJSON[stringRecord](t, "golden_strings.ndjson")
	require.NotEmpty(t, recs)

	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	cells := make([]uint64, len(recs)+2)
	for i, r := range recs {
		cells[i] = r.Cell
	}
	cells[len(recs)] = 0
	cells[len(recs)+1] = 0xdeadbeef_cafebabe

	goBuf, goOffsets, goStatus, err := h.CellsToStrings(ctx, cells, nil, nil, nil)
	require.NoError(t, err)

	n := len(cells)
	outCap := n * 16
	var layout scratchLayout
	cellsRel := layout.alloc(n, 8)
	offsetsRel := layout.alloc(n+1, 4)
	bufRel := layout.alloc(outCap, 1)
	neededRel := layout.alloc(1, 4)
	statusRel := layout.alloc(n, 1)
	total, err := layout.total()
	require.NoError(t, err)

	base, err := h.ensureScratch(ctx, total)
	require.NoError(t, err)
	require.NoError(t, h.writeU64s(base+cellsRel, cells))

	rc, err := h.call(ctx, h.fnCellToString,
		uint64(base+cellsRel), uint64(uint32(n)),
		uint64(base+bufRel), uint64(base+offsetsRel),
		uint64(uint32(outCap)),
		uint64(base+neededRel), uint64(base+statusRel),
	)
	require.NoError(t, err)
	require.Equal(t, growOK, rc)

	needed, err := h.readU32(base + neededRel)
	require.NoError(t, err)
	wasmOffsets := make([]int32, n+1)
	require.NoError(t, h.readI32s(base+offsetsRel, wasmOffsets))
	wasmStatus := make([]StatusE, n)
	require.NoError(t, h.readStatus(base+statusRel, wasmStatus))
	wasmBuf, err := h.readBytes(base+bufRel, int(needed))
	require.NoError(t, err)

	require.Equal(t, wasmStatus, goStatus)
	require.Equal(t, wasmOffsets, goOffsets)
	require.Equal(t, wasmBuf, goBuf)
}
