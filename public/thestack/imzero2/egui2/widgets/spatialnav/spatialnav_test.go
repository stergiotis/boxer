package spatialnav

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

func TestNextGoesToTheNearestMarkThatWay(t *testing.T) {
	// 0 1 2 in a row, 3 below 1 and a little to the right, 4 left out.
	xs := []float32{0, 100, 200, 110, 100}
	ys := []float32{0, 0, 0, 80, 40}
	at := func(i int) (float32, float32, bool) { return xs[i], ys[i], i != 4 }
	for _, tc := range []struct {
		from int
		code keycodes.Code
		want int
	}{
		{0, keycodes.ArrowRight, 1},
		{1, keycodes.ArrowRight, 2},
		{2, keycodes.ArrowRight, 2}, // nothing further right
		{1, keycodes.ArrowDown, 3},
		{3, keycodes.ArrowUp, 1},
		{1, keycodes.Enter, 1},
	} {
		require.Equal(t, tc.want, Next(len(xs), at, tc.from, tc.code), "%d %v", tc.from, tc.code)
	}
	require.Equal(t, 2, Nearest(len(xs), at, 190, 10))
	small := func(i int) (x, y float32, ok bool) { return float32(i) * 0.3, 0, true }
	require.Equal(t, 1, Next(3, small, 0, keycodes.ArrowRight), "no unit is assumed")
	require.Equal(t, -1, Nearest(0, at, 0, 0))
}

func TestRevealMovesOnlyWhatIsOutOfSight(t *testing.T) {
	require.Zero(t, Reveal(16, 15, 400), "near the border, but all of it there")
	require.InDelta(t, 60-10, Reveal(10, 15, 400), 1e-4)
	require.InDelta(t, 340-500, Reveal(500, 15, 400), 1e-4)
	require.InDelta(t, 50-90, Reveal(90, 200, 100), 1e-4, "larger than the canvas: centred")
}

func TestEnterStaysWithTheApp(t *testing.T) {
	m := KeyMask(true, false)
	require.False(t, m.Has(keycodes.Enter), "a capture would take Ctrl+Enter with it")
	require.False(t, m.Has(keycodes.Escape))
	require.True(t, KeyMask(false, true).Has(keycodes.Escape))
}
