package bindings

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A table that has reported no visible range emits a screenful, never the
// whole table: one that never reaches the screen reports nothing for as long
// as it stays hidden.
func TestEtFallbackRows(t *testing.T) {
	type rows struct{ lo, hi uint64 }
	got := func(n, screenful uint64, anchor int64) rows {
		lo, hi := EtFallbackRows(n, screenful, anchor)
		return rows{lo, hi}
	}
	assert.Equal(t, rows{0, 30}, got(5000, 30, -1), "no anchor: the first screenful")
	assert.Equal(t, rows{0, 10}, got(10, 30, -1), "a short table: all of it")
	assert.Equal(t, rows{0, 0}, got(0, 30, -1), "an empty table: nothing")
	assert.Equal(t, rows{4970, 5000}, got(5000, 30, 4999), "anchored at the tail: the last screenful")
	assert.Equal(t, rows{2471, 2530}, got(5000, 30, 2500), "anchored mid-table: a screenful either side")
	assert.Equal(t, rows{0, 31}, got(5000, 30, 1), "anchored near the top: clamped at 0")
	assert.Equal(t, rows{0, 10}, got(10, 30, 99), "an anchor past the end is the last row")
}

func TestEtScreenfulRows(t *testing.T) {
	assert.Equal(t, uint64(21), EtScreenfulRows(400, 20), "whole rows plus one cut by the edge")
	assert.Equal(t, uint64(22), EtScreenfulRows(410, 20), "a partial row rounds up")
	assert.Equal(t, uint64(etUnreportedPaneHeight/20+1), EtScreenfulRows(0, 20), "no height: a tall display's")
	assert.Equal(t, uint64(etUnreportedPaneHeight+1), EtScreenfulRows(0, 0), "a degenerate row height stays bounded")
	assert.Equal(t, uint64(etUnreportedPaneHeight/20+1), EtScreenfulRows(float32(math.NaN()), 20), "NaN pane height falls back cleanly")
	assert.Equal(t, uint64(etUnreportedPaneHeight/20+1), EtScreenfulRows(float32(math.Inf(1)), 20), "+Inf pane height falls back cleanly")
	assert.Equal(t, uint64(400+1), EtScreenfulRows(400, float32(math.NaN())), "NaN row height falls back to 1pt cleanly")
	assert.LessOrEqual(t, EtScreenfulRows(1e30, 1), uint64(math.MaxUint32)+1, "huge pane height must not overflow uint64")
}
