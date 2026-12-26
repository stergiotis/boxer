package layeredgraph

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// twoRanks is a wide, shallow layout: a over b and c, 30 points between.
func twoRanks() *Layout {
	return &Layout{Width: 400, Height: 70,
		Nodes: []NodeLayout{
			{ID: "a", Center: Point{200, 10}, W: 60, H: 20},
			{ID: "b", Center: Point{40, 60}, W: 60, H: 20},
			{ID: "c", Center: Point{360, 60}, W: 60, H: 20},
		},
		Edges: []EdgeLayout{{From: "a", To: "b",
			Points:    []Point{{190, 20}, {150, 26}, {80, 36}, {50, 40}},
			ArrowHead: &Point{40, 50}, LabelPos: &Point{100, 35}}},
	}
}

func TestSpreadUsesTheRoomOfTheCanvas(t *testing.T) {
	lay := twoRanks()
	got := Spread(lay, 800, 400) // twice as wide as high: 200 points
	require.InDelta(t, 200, got.Height, 1e-9)
	require.InDelta(t, 400, got.Width, 1e-9)
	require.InDelta(t, 10, got.Nodes[0].Center.Y, 1e-9, "the first rank stays")
	require.InDelta(t, 190, got.Nodes[1].Center.Y, 1e-9)
	require.InDelta(t, 190, got.Nodes[2].Center.Y, 1e-9)
	e := got.Edges[0]
	require.Equal(t, Point{190, 20}, e.Points[0], "leaves its node where it did")
	require.InDelta(t, 180, e.ArrowHead.Y, 1e-9, "ends on the border of its node")
	require.InDelta(t, 100, e.LabelPos.Y, 1e-9, "a point midway stays midway")
	end := e.Points[len(e.Points)-1]
	require.InDelta(t, math.Hypot(10, 10), math.Hypot(end.X-e.ArrowHead.X, end.Y-e.ArrowHead.Y), 1e-9, "the head keeps its length")
	require.Equal(t, twoRanks(), lay, "the input is not changed")
}

func TestSpreadIsBoundedAndLeavesATallGraphAlone(t *testing.T) {
	lay := twoRanks()
	require.InDelta(t, 40+maxSpreadGap, Spread(lay, 100, 1000).Height, 1e-9)
	require.Same(t, lay, Spread(lay, 800, 100), "already as tall as the canvas")
	one := &Layout{Width: 100, Height: 20, Nodes: lay.Nodes[:1]}
	require.Same(t, one, Spread(one, 100, 100), "one rank has no gap")
	require.Nil(t, Spread(nil, 1, 1))
}

func TestSpreadMovesTheRowsOfARowNode(t *testing.T) {
	lay := twoRanks()
	lay.Nodes[1].Title = Rect{Point{10, 50}, Point{70, 60}}
	lay.Nodes[1].Rows = []RowLayout{{ID: "r", Rect: Rect{Point{10, 60}, Point{70, 70}}}}
	got := Spread(lay, 800, 400).Nodes[1]
	require.InDelta(t, got.Center.Y-10, got.Title.Min.Y, 1e-9)
	require.InDelta(t, got.Center.Y+10, got.Rows[0].Rect.Max.Y, 1e-9)
	require.InDelta(t, 60, lay.Nodes[1].Rows[0].Rect.Min.Y, 1e-9)
}

func TestSpreadSideways(t *testing.T) {
	lay := &Layout{RankDir: RankDirRightLeft, Width: 100, Height: 300, Nodes: []NodeLayout{
		{ID: "a", Center: Point{20, 150}, W: 40, H: 20}, {ID: "b", Center: Point{80, 150}, W: 40, H: 20}}}
	got := Spread(lay, 200, 300)
	require.InDelta(t, 200, got.Width, 1e-9)
	require.InDelta(t, 300, got.Height, 1e-9)
	require.InDelta(t, 180, got.Nodes[1].Center.X, 1e-9)
}

func TestSpreadKeepsAnEdgeSmooth(t *testing.T) {
	// A joint just inside the lower gap, its handles in line but in parts that
	// are stretched differently.
	lay := &Layout{Width: 400, Height: 100, Nodes: []NodeLayout{
		{ID: "a", Center: Point{20, 10}, W: 40, H: 20},
		{ID: "b", Center: Point{200, 50}, W: 40, H: 20},
		{ID: "c", Center: Point{380, 90}, W: 40, H: 20}},
		Edges: []EdgeLayout{{ID: "e", From: "a", To: "c", Points: []Point{
			{40, 20}, {60, 30}, {80, 48}, {100, 58}, {120, 68}, {300, 75}, {360, 80}}}}}
	pts := Spread(lay, 400, 400).Edges[0].Points
	ax, ay, _ := unit(pts[2], pts[3])
	bx, by, _ := unit(pts[3], pts[4])
	require.InDelta(t, 1, ax*bx+ay*by, 1e-9)
	corner := []Point{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {1, 3}, {2, 3}, {3, 3}}
	was := append([]Point(nil), corner...)
	smoothJoints(corner, was)
	require.Equal(t, was, corner, "a corner of the layout's stays")
}
