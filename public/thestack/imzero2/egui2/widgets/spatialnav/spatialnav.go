// Package spatialnav moves a keyboard cursor over painted marks that lie where
// a layout put them rather than in rows: an arrow key goes to the nearest mark
// in its direction. The graph widgets share it, so that the keys do the same
// thing in both.
package spatialnav

import (
	"math"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// KeyMask is what a canvas of marks captures while it has the keyboard: the
// arrows, Space to select, Home where the view can move, and Escape only while
// there is a selection to let go of, since otherwise it belongs to whatever the
// canvas is inside. Enter is left out: a capture takes a key whatever its
// modifiers (ADR-0177 SD5), and with it an app's Ctrl+Enter.
func KeyMask(moves, selected bool) keycodes.Mask {
	m := keycodes.MaskOf(
		keycodes.ArrowUp, keycodes.ArrowDown, keycodes.ArrowLeft, keycodes.ArrowRight,
		keycodes.Space,
	)
	if moves {
		m |= keycodes.MaskOf(keycodes.Home)
	}
	if selected {
		m |= keycodes.MaskOf(keycodes.Escape)
	}
	return m
}

// acrossCost is how much more a unit across the direction of an arrow counts
// than one along it: a mark straight ahead wins over a nearer one far to the
// side.
const acrossCost = 2.5

// Next is the index of the mark an arrow key goes to from the mark at from, or
// from itself where there is none in that direction or code is not an arrow.
// at gives the centre of mark i of n, in any unit and y growing downwards;
// ok=false leaves a mark out.
func Next(n int, at func(i int) (x, y float32, ok bool), from int, code keycodes.Code) (to int) {
	var dirX, dirY float64
	switch code {
	case keycodes.ArrowLeft:
		dirX = -1
	case keycodes.ArrowRight:
		dirX = 1
	case keycodes.ArrowUp:
		dirY = -1
	case keycodes.ArrowDown:
		dirY = 1
	default:
		return from
	}
	x0, y0, _ := at(from)
	to = from
	best := math.Inf(1)
	for i := range n {
		x, y, ok := at(i)
		dx, dy := float64(x-x0), float64(y-y0)
		along, across := dx*dirX+dy*dirY, math.Abs(dx*dirY-dy*dirX)
		if !ok || along <= across/100 { // behind, or beside it but for rounding
			continue
		}
		if cost := along + acrossCost*across; cost < best {
			to, best = i, cost
		}
	}
	return
}

// Nearest is the index of the mark nearest to (x0, y0), or -1.
func Nearest(n int, at func(i int) (x, y float32, ok bool), x0, y0 float32) (to int) {
	to = -1
	best := math.Inf(1)
	for i := range n {
		x, y, ok := at(i)
		if d := math.Hypot(float64(x-x0), float64(y-y0)); ok && d < best {
			to, best = i, d
		}
	}
	return
}

// revealMargin is how far from the border of the canvas Reveal brings a mark,
// in pixels.
const revealMargin = 60

// Reveal is how far to pan along one axis to bring a mark centred at p, which
// reaches half to either side, inside a canvas of that extent. It is 0 where the
// whole mark is there already, so that walking over a fitted drawing does not
// move it.
func Reveal(p, half, extent float32) float32 {
	if p-half >= 0 && p+half <= extent {
		return 0
	}
	m := min(max(revealMargin, half), extent/2)
	return min(max(p, m), extent-m) - p
}
