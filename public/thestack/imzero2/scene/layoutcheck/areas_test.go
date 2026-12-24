package layoutcheck

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainIsACentralPanelLeftWithoutRoom(t *testing.T) {
	// The host's central panel, the app's side and top panels in it, and
	// what the app's own central panel got.
	window := func(main Node) []Node {
		main.ID, main.Role, main.Depth = 9, "main", 2
		return []Node{
			{ID: 1, Role: "window", Name: " Trail viewer", W: 1200, H: 720},
			{ID: 2, Role: "main", Y: 30, W: 1200, H: 690, Depth: 1},
			{ID: 3, Role: "pane", Y: 30, W: 1200, H: 430, Depth: 2},
			main,
			{ID: 10, Role: "button", Name: "Table", Y: 460, W: 60, H: 24, Depth: 3},
		}
	}
	fs := Check(window(Node{Y: 460, W: 900}), Options{ViewportW: 1600, ViewportH: 1000})
	require.Len(t, fs, 1)
	assert.Equal(t, InvariantMain, fs[0].Invariant)
	assert.Equal(t, `900×0 of window "Trail viewer" 1200×720`, fs[0].Detail)
	assert.Equal(t, "Trail viewer", fs[0].Window)
	assert.Len(t, Check(window(Node{Y: 30, W: 90, H: 690}), Options{}), 1, "squeezed from the side")
	assert.Empty(t, Check(window(Node{Y: 460, W: 900, H: 260}), Options{}))
	// A node the host gave no rectangle says nothing.
	assert.Empty(t, Check(window(Node{}), Options{}))

	// A central panel in a side pane is measured against the pane.
	inPane := []Node{
		{ID: 1, Role: "window", W: 1200, H: 1000},
		{ID: 2, Role: "pane", W: 1200, H: 180, Depth: 1},
		{ID: 3, Role: "main", W: 1200, H: 150, Depth: 2},
	}
	assert.Empty(t, Check(inPane, Options{}))
	inPane[2].H = 20
	assert.Len(t, Check(inPane, Options{}), 1)
	// The desktop's own central panel is in no window.
	assert.Empty(t, Check([]Node{{ID: 1, Role: "main", W: 1600, H: 1}}, Options{}))
}

func TestMenuIsWhollyInTheViewport(t *testing.T) {
	menu := []Node{{ID: 1, Role: "menu", X: 100, Y: 0, W: 240, H: 1300}}
	fs := Check(menu, Options{ViewportW: 1600, ViewportH: 1200})
	require.Len(t, fs, 1)
	assert.Equal(t, InvariantMenu, fs[0].Invariant)
	assert.Contains(t, fs[0].Detail, "over by 100")
	assert.Empty(t, Check(menu, Options{ViewportW: 1600, ViewportH: 1400}))
	assert.Empty(t, Check(menu, Options{ViewportW: 1600}), "no height given")
	assert.Len(t, Check(menu, Options{ViewportW: 300, ViewportH: 1400}), 1)
}

func TestRowIsNeighboursOnOneLine(t *testing.T) {
	row := func(nodes ...Node) []Finding { return byInvariant(Check(nodes, Options{}), InvariantRow) }
	label := Node{ID: 1, Role: "label", Value: "Tool", X: 10, Y: 100, W: 30, H: 14}
	first := Node{ID: 2, Role: "button", Name: "select", X: 48, Y: 103, W: 50, H: 23}
	second := Node{ID: 3, Role: "combo_box", Name: "band", X: 106, Y: 108, W: 90, H: 23}

	fs := row(label, first, second)
	require.Len(t, fs, 2)
	assert.Equal(t, uint64(1), fs[0].Node.ID)
	assert.Equal(t, uint64(2), fs[0].Other.ID, "the nearest neighbour, not every one to the right")
	assert.Equal(t, "the second is 7.5 lower", fs[0].Detail)
	assert.Equal(t, "the second is 5 lower", fs[1].Detail)

	centred := first
	centred.Y = 95.5
	assert.Empty(t, row(label, centred))

	other := label
	other.ID, other.X, other.Y, other.Role = 4, 48, 104, "heading"
	assert.Empty(t, row(label, other), "two texts have no line to keep but their baseline")
	far := first
	far.X = 80
	assert.Empty(t, row(label, far))
	below := first
	below.Y = 112
	assert.Empty(t, row(label, below), "the next line, not this one")
	tall := first
	tall.H = 60
	assert.Empty(t, row(label, tall), "a button of three lines is not a row's")

	// The edge of a pane ends a row.
	assert.Empty(t, row(
		Node{ID: 7, Role: "pane", W: 45, H: 400}, Node{ID: 1, Role: "label", Value: "Tool", X: 10, Y: 100, W: 30, H: 14, Depth: 1},
		Node{ID: 8, Role: "main", X: 45, W: 400, H: 400}, Node{ID: 2, Role: "button", Name: "select", X: 48, Y: 103, W: 50, H: 23, Depth: 1}))
}

func TestAnAreaDoesNotHideAnOverlap(t *testing.T) {
	fs := byInvariant(Check([]Node{
		{ID: 1, Role: "button", Name: "Send", X: 100, Y: 10, W: 60, H: 24},
		{ID: 2, Role: "pane", X: 120, W: 300, H: 400},
		{ID: 3, Role: "button", Name: "Texts", X: 130, Y: 12, W: 60, H: 24, Depth: 1},
	}, Options{}), InvariantOverlap)
	assert.Len(t, fs, 1)
}
