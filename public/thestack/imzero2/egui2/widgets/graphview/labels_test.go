package graphview

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
)

// labelGrid declares cols×rows pinned nodes pitch apart, each named, joined
// along the rows.
func labelGrid(cols, rows int, pitch float32, name string) (nodes []NodeSpec, edges []EdgeSpec) {
	for r := range rows {
		for q := range cols {
			id := uint64(r*cols + q + 1)
			nodes = append(nodes, NodeSpec{Id: id, Label: fmt.Sprintf("%s %d", name, id), Pinned: true, PinX: float32(q) * pitch, PinY: float32(r) * pitch})
			if q > 0 {
				edges = append(edges, EdgeSpec{From: id - 1, To: id})
			}
		}
	}
	return
}

// labelScene renders nodes and edges at zoom 1 until the picture is at rest.
func labelScene(t *testing.T, key string, o Options, nodes []NodeSpec, edges []EdgeSpec) *scene {
	o.Layout = LayoutRandom
	s := newScene(t, key, o, 600, 400)
	s.frame(nodes, edges)
	s.v.SetCamera(1, 40, 40)
	for range 3 {
		s.frame(nodes, edges)
	}
	return s
}

type labelBox struct{ x0, y0, x1, y1 float32 }

// labelBoxes returns the text box of every placed label, by node slot.
func labelBoxes(v *View) map[int32]labelBox {
	out := map[int32]labelBox{}
	size := v.style.LabelFontSize
	for i := range v.lab.place {
		pl := &v.lab.place[i]
		s := v.lab.slot[v.lab.order[pl.Index]]
		w, h := pointlabel.TextWidth(v.g.label[s], size), labelHeight(size)
		x0 := pl.X - float32(pl.AnchorH)*w/2
		y0 := pl.Y - float32(pl.AnchorV)*h/2
		out[s] = labelBox{x0, y0, x0 + w, y0 + h}
	}
	return out
}

func TestLabelsKeepClearOfNodesAndOfEachOther(t *testing.T) {
	// Nodes 34 px apart under names some 50 px wide: drawn above their
	// nodes the names would run into each other all along a row.
	nodes, edges := labelGrid(12, 6, 34, "node")
	s := labelScene(t, "clear", Options{LabelsAlways: true}, nodes, edges)
	v := s.v
	boxes := labelBoxes(v)
	st := v.PaintStats()
	require.Equal(t, len(boxes), st.Labels)
	assert.Equal(t, len(nodes), st.Labels+st.LabelsLeft, "every node on the canvas is counted, placed or not")
	assert.Greater(t, st.Labels, len(nodes)/4, "a good part of them has a place")
	assert.Positive(t, st.LabelsLeft, "and at this pitch not all")

	for a, ba := range boxes {
		for b, bb := range boxes {
			if a < b {
				assert.False(t, ba.x0 < bb.x1 && bb.x0 < ba.x1 && ba.y0 < bb.y1 && bb.y0 < ba.y1, "labels of slots %d and %d overlap: %+v %+v", a, b, ba, bb)
			}
		}
		for i := range v.g.ids {
			sx, sy := v.cam.ToScreen(v.g.x[i], v.g.y[i])
			r := v.nodeOuterPx(i)
			nx, ny := min(max(sx, ba.x0), ba.x1), min(max(sy, ba.y0), ba.y1)
			d2 := (nx-sx)*(nx-sx) + (ny-sy)*(ny-sy)
			assert.GreaterOrEqual(t, d2, r*r, "the label of slot %d covers node %d", a, i)
		}
	}
	for s, ok := range v.lab.placed {
		_, has := boxes[int32(s)]
		assert.Equal(t, has, ok)
	}
}

func TestLabelsFixedAreDrawnWhereTheNodesAre(t *testing.T) {
	nodes, edges := labelGrid(12, 6, 34, "node")
	s := labelScene(t, "fixed", Options{LabelsAlways: true, Labels: LabelParams{Fixed: true}}, nodes, edges)
	st := s.v.PaintStats()
	assert.Equal(t, len(nodes), st.Labels)
	assert.Zero(t, st.LabelsLeft)
	assert.Zero(t, s.v.lab.solves, "nothing is laid out")
}

func TestLabelsOnlyOfTheNodesThatCarryOne(t *testing.T) {
	nodes, edges := labelGrid(4, 2, 120, "n")
	nodes[2].LabelAlways = true
	nodes[5].Label = ""
	s := labelScene(t, "some", Options{}, nodes, edges)
	st := s.v.PaintStats()
	assert.Equal(t, 1, st.Labels, "the one declared LabelAlways")
	assert.Zero(t, st.LabelsLeft)

	s = labelScene(t, "all", Options{LabelsAlways: true}, nodes, edges)
	st = s.v.PaintStats()
	assert.Equal(t, len(nodes)-1, st.Labels, "all but the one without a name")
}

func TestLabelsStayOffAnEdge(t *testing.T) {
	// Two nodes on a horizontal edge: right of the first, the first place
	// on the ladder, lies along the edge.
	nodes := []NodeSpec{
		{Id: 1, Label: "left", Pinned: true, PinX: 0, PinY: 100},
		{Id: 2, Label: "right", Pinned: true, PinX: 300, PinY: 100},
	}
	edges := []EdgeSpec{{From: 1, To: 2}}
	s := labelScene(t, "edge", Options{LabelsAlways: true}, nodes, edges)
	pl := s.v.lab.place
	require.Len(t, pl, 2)
	for i := range pl {
		if s.v.lab.slot[s.v.lab.order[pl[i].Index]] == 0 {
			assert.True(t, pl[i].AnchorH == 1 && pl[i].AnchorV == 2, "the label sits above its node: %+v", pl[i])
			assert.False(t, pl[i].Crossed)
		}
	}

	// With the edges not drawn there is nothing to stay off.
	s = labelScene(t, "noedge", Options{LabelsAlways: true, HideEdges: true}, nodes, edges)
	pl = s.v.lab.place
	require.Len(t, pl, 2)
	for i := range pl {
		assert.True(t, pl[i].AnchorH == 0 && pl[i].AnchorV == 1, "beside its node, to the right: %+v", pl[i])
	}
}

func TestLabelsAreSolvedOnlyWhenThePictureChanged(t *testing.T) {
	nodes, edges := labelGrid(12, 6, 34, "node")
	s := labelScene(t, "rest", Options{LabelsAlways: true}, nodes, edges)
	v := s.v
	at := v.lab.solves
	before := labelBoxes(v)
	for range 5 {
		s.frame(nodes, edges)
	}
	assert.Equal(t, at, v.lab.solves, "a picture at rest is laid out once")

	// A pan lays out again, and moves no label against its node.
	v.SetCamera(1, 40+7, 40-5)
	s.frame(nodes, edges)
	assert.Greater(t, v.lab.solves, at)
	after := labelBoxes(v)
	moved := 0
	for k, b := range before {
		a, ok := after[k]
		if ok && (a.x0 != b.x0+7 || a.y0 != b.y0-5) {
			moved++
		}
	}
	assert.Zero(t, moved, "labels that changed place under a pan")

	// A changed name is a changed picture.
	at = v.lab.solves
	for range 3 {
		s.frame(nodes, edges)
	}
	at2 := v.lab.solves
	nodes[0].Label = "another name"
	s.frame(nodes, edges)
	assert.Greater(t, v.lab.solves, at2)
	_ = at
}

func TestHoveringANodeWithoutAPlaceMovesNoLabel(t *testing.T) {
	nodes, edges := labelGrid(12, 6, 34, "node")
	s := labelScene(t, "hover", Options{LabelsAlways: true}, nodes, edges)
	v := s.v
	left := -1
	for i, ok := range v.lab.placed {
		if !ok {
			left = i
			break
		}
	}
	require.GreaterOrEqual(t, left, 0, "some label has no place")
	before, at := labelBoxes(v), v.lab.solves

	// Its node hovered, the label is drawn over what is there; the layout
	// is not asked again and no other label gives way.
	x, y, ok := v.NodeCanvasPosition(v.g.ids[left])
	require.True(t, ok)
	s.pointerAt(x, y, 0)
	s.frame(nodes, edges)
	s.pointerAt(x, y, 0)
	s.frame(nodes, edges)
	id, ok := v.HoveredNode()
	require.True(t, ok)
	require.Equal(t, v.g.ids[left], id)
	assert.Equal(t, at, v.lab.solves)
	assert.Equal(t, before, labelBoxes(v))
	assert.False(t, v.lab.placed[left])
}

func TestLabelPriorityIsDeclaredThenSizeThenOrder(t *testing.T) {
	nodes := []NodeSpec{
		{Id: 1, Label: "a"},
		{Id: 2, Label: "b", Radius: 12},
		{Id: 3, Label: "c", LabelAlways: true},
		{Id: 4, Label: "d", Radius: 12},
	}
	s := labelScene(t, "prio", Options{LabelsAlways: true}, nodes, nil)
	assert.Equal(t, []int32{2, 1, 3, 0}, s.v.lab.prio)
}

func TestLabelsBesideTheirNodesOnlyWhenLeadersAreOff(t *testing.T) {
	nodes, edges := labelGrid(12, 6, 34, "node")
	s := labelScene(t, "led", Options{LabelsAlways: true}, nodes, edges)
	led := 0
	for _, pl := range s.v.lab.place {
		if pl.Leader > 0 {
			led++
		}
	}
	assert.Positive(t, led, "in a crowd some labels go on a leader")
	with := s.v.PaintStats().Labels

	s = labelScene(t, "noled", Options{LabelsAlways: true, Labels: LabelParams{LeaderMax: -1}}, nodes, edges)
	for _, pl := range s.v.lab.place {
		assert.Zero(t, pl.Leader)
	}
	assert.Less(t, s.v.PaintStats().Labels, with, "and without one fewer have a place")
}

func TestLabelsWithoutAPlaceWaitWhileTheLayoutSettles(t *testing.T) {
	// A force layout of small hubs, under names too wide for all to fit.
	var nodes []NodeSpec
	var edges []EdgeSpec
	for i := range 240 {
		nodes = append(nodes, NodeSpec{Id: uint64(i + 1), Label: fmt.Sprintf("a node named %d", i)})
		if hub := i / 6 * 6; i != hub {
			edges = append(edges, EdgeSpec{From: uint64(hub + 1), To: uint64(i + 1)})
		} else if hub > 0 {
			edges = append(edges, EdgeSpec{From: uint64(hub - 5), To: uint64(i + 1)})
		}
	}
	s := newScene(t, "settle", Options{Layout: LayoutForceDirectedCG, LabelsAlways: true, FitToScreen: true}, 700, 420)
	v := s.v
	prev := map[int32]bool{}
	held, admitted, simFrames := 0, 0, 0
	for range 400 {
		s.frame(nodes, edges)
		cur := map[int32]bool{}
		for i := range v.lab.place {
			cur[v.lab.slot[v.lab.order[v.lab.place[i].Index]]] = true
		}
		if v.lab.layout.Hold {
			simFrames++
			news := 0
			for k := range cur {
				if !prev[k] {
					news++
				}
			}
			if !v.lab.admitted {
				assert.Zero(t, news, "a label took a place between two turns")
				held++
			} else {
				admitted += news
			}
		}
		prev = cur
	}
	require.Greater(t, simFrames, 100, "the layout was still moving")
	assert.Positive(t, held)
	assert.Positive(t, admitted, "the labels without a place get their turn")
	st := v.PaintStats()
	t.Logf("sim frames %d, held %d, admitted %d, labels %d, left %d", simFrames, held, admitted, st.Labels, st.LabelsLeft)
	assert.Positive(t, st.Labels)
	assert.Positive(t, st.LabelsLeft)
}
