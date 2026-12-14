package windowhost

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A window whose corner is another's moves down the diagonal to the first
// clear corner, and slides along the edge where the work area ends.
func TestUnstackRect(t *testing.T) {
	work := Rect{MinX: 0, MinY: 100, MaxX: 1600, MaxY: 1000}
	at := func(x, y float32) Rect { return Rect{MinX: x, MinY: y, MaxX: x + 900, MaxY: y + 640} }

	r, moved := unstackRect(at(16, 140), nil, work, 28)
	assert.False(t, moved)
	assert.Equal(t, at(16, 140), r)

	r, moved = unstackRect(at(16, 140), []Rect{at(400, 140)}, work, 28)
	assert.False(t, moved, "another corner is not this one")
	assert.Equal(t, at(16, 140), r)

	r, moved = unstackRect(at(16, 140), []Rect{at(16, 140)}, work, 28)
	assert.True(t, moved)
	assert.Equal(t, at(44, 168), r)

	r, moved = unstackRect(at(18, 139), []Rect{at(16, 140), at(46, 167)}, work, 28)
	assert.True(t, moved, "near is taken too")
	assert.Equal(t, at(74, 195), r)

	// 220 points of room down: the ninth window slides right along the bottom.
	var taken []Rect
	for i := 0; i < 8; i++ {
		taken = append(taken, at(16+float32(i)*28, 140+float32(i)*28))
	}
	taken = append(taken, at(16+8*28, 360))
	r, moved = unstackRect(at(16, 140), taken, work, 28)
	assert.True(t, moved)
	assert.Equal(t, at(16+9*28, 360), r)

	// A window that reaches the bottom moves up, so both title bars show.
	tall := func(x, y float32) Rect { return Rect{MinX: x, MinY: y, MaxX: x + 1180, MaxY: y + 860} }
	r, moved = unstackRect(tall(16, 140), []Rect{tall(16, 140)}, work, 28)
	assert.True(t, moved)
	assert.Equal(t, tall(44, 112), r)
	// And one that reaches the right edge too moves up and left.
	wide := func(x, y float32) Rect { return Rect{MinX: x, MinY: y, MaxX: x + 1500, MaxY: y + 860} }
	r, moved = unstackRect(wide(100, 140), []Rect{wide(100, 140)}, work, 28)
	assert.True(t, moved)
	assert.Equal(t, wide(72, 112), r)

	// No room at all: it stays.
	full := Rect{MinX: 0, MinY: 100, MaxX: 1600, MaxY: 1000}
	r, moved = unstackRect(full, []Rect{full}, work, 28)
	assert.False(t, moved)
	assert.Equal(t, full, r)

	// No work area known: the diagonal alone.
	r, moved = unstackRect(at(16, 140), []Rect{at(16, 140)}, Rect{}, 28)
	assert.True(t, moved)
	assert.Equal(t, at(44, 168), r)
}
