package notebookview

import (
	"testing"

	"github.com/stretchr/testify/assert"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// A table fits its columns on a frame that saw it in view, and how much of
// it was in view says whether it fits again. One scrolled out of the page
// measures only its first row, and one whose top is above the view none of
// the rows that show, which a fit must not size a column to.
func TestTheShareOfATableInView(t *testing.T) {
	view := c.UiRectValue{MinX: 0, MinY: 100, MaxX: 1000, MaxY: 900}
	table := func(top, bottom float32) c.UiRectValue {
		return c.UiRectValue{MinX: 20, MinY: top, MaxX: 600, MaxY: bottom}
	}
	cases := []struct {
		name  string
		table c.UiRectValue
		min   float32
		max   float32
	}{
		{"whole", table(200, 500), 1, 1},
		{"its bottom margin cut", table(600, 910), 1, 1},
		{"taller than the view, filling it from its top", table(100, 1200), 1, 1},
		{"taller than the view, its top above it", table(50, 1200), 0, 0},
		{"its top cut", table(50, 400), 0, 0},
		{"below the fold", table(2000, 2300), 0, 0},
		{"above the view", table(-600, -300), 0, 0},
		{"beside the view", c.UiRectValue{MinX: 1200, MinY: 200, MaxX: 1500, MaxY: 500}, 0, 0},
		{"empty", table(300, 300), 0, 0},
		{"its top row only", table(860, 1160), 0.1, 0.2},
		{"more than half of it", table(700, 1000), 0.5, 0.99},
		{"taller than the view, half out", table(500, 1600), 0.5, 0.99},
	}
	for _, tc := range cases {
		got := shownShare(tc.table, view)
		assert.GreaterOrEqual(t, got, tc.min, tc.name)
		assert.LessOrEqual(t, got, tc.max, tc.name)
	}
	assert.Zero(t, shownShare(table(200, 500), c.UiRectValue{MinX: 0, MinY: 100, MaxX: 1000, MaxY: 100}), "a view of no height shows nothing")
}
