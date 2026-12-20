package h3cell_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/science/geo/h3"
	"github.com/stergiotis/boxer/public/science/geo/h3/h3cell"
)

func TestAKnownCell(t *testing.T) {
	const cell = uint64(0x8928308280fffff) // resolution 9, as H3's documentation gives it
	res, ok := h3cell.CellResolution(cell)
	require.True(t, ok)
	assert.Equal(t, 9, res)
	s, ok := h3cell.CellString(cell)
	require.True(t, ok)
	assert.Equal(t, "8928308280fffff", s)
	for _, text := range []string{"8928308280fffff", "0x8928308280FFFFF", "0X8928308280fffff"} {
		h, err := h3cell.ParseCellString(text)
		require.NoError(t, err, text)
		assert.Equal(t, cell, h, text)
	}
}

func TestNotACell(t *testing.T) {
	for _, h := range []uint64{
		0,
		0x8628308280fffff, // resolution 6 with digits written beyond it
		0x8928308280ffff7, // an unused digit that is not 7
		0x1128308280fffff, // mode 2, an edge
		0x8f28308280fffff&^(0x7f<<45) | (122 << 45), // base cell 122
		0x8008000000000000 | 0x08928308280fffff,     // reserved bit
	} {
		assert.False(t, h3cell.IsCell(h), "%x", h)
		_, ok := h3cell.CellString(h)
		assert.False(t, ok, "%x", h)
	}
	for _, text := range []string{"", "0x", "0X", "0x0X8928308280fffff", "0X0x8928308280fffff", "zz", "8628308280fffff", "18928308280fffff0"} {
		_, err := h3cell.ParseCellString(text)
		assert.Error(t, err, text)
	}
}

// The structural check is the runtime's validity predicate: over random
// cells of every resolution, those cells mutated in one digit, and random
// words, the two agree.
func TestAgreesWithTheRuntime(t *testing.T) {
	rt, err := h3.NewRuntime(context.Background(), h3.RuntimeConfig{PoolSize: 1})
	if err != nil {
		if errors.Is(err, h3.ErrExportNotFound) || errors.Is(err, h3.ErrNoWasmBytes) {
			t.Skipf("h3 wasm bridge not built: %v", err)
		}
		require.NoError(t, err)
	}
	defer func() { _ = rt.Close() }()
	ctx := context.Background()
	hd, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer hd.Release()

	rnd := rand.New(rand.NewPCG(1, 2))
	var words []uint64
	for range 20000 {
		words = append(words, rnd.Uint64())
	}
	// Cells: a mode-1 header over every base cell (pentagons included)
	// and resolution, then digits 0..6, some all zero so the pentagon rule
	// is reached, then the same with one digit changed to any value.
	for range 50000 {
		res := uint64(rnd.IntN(16))
		base := uint64(rnd.IntN(122))
		h := uint64(1)<<59 | res<<52 | base<<45
		allZero := rnd.IntN(3) == 0
		for r := uint64(1); r <= 15; r++ {
			d := uint64(7)
			if r <= res {
				d = uint64(rnd.IntN(7))
				if allZero && r < res {
					d = 0
				}
			}
			h |= d << ((15 - r) * 3)
		}
		words = append(words, h)
		r := uint64(1 + rnd.IntN(15))
		words = append(words, h&^(7<<((15-r)*3))|uint64(rnd.IntN(8))<<((15-r)*3))
	}
	valid, err := hd.AreValidCells(ctx, words, nil)
	require.NoError(t, err)
	var cells int
	for i, h := range words {
		if valid[i] {
			cells++
		}
		if !assert.Equal(t, valid[i], h3cell.IsCell(h), "%x", h) {
			return
		}
	}
	assert.Greater(t, cells, 10000, "the sample holds cells, not only noise")
}
