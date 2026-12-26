package graphview

import (
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/camera"
)

// scene is a headless widget under a scripted state manager (package
// egui2test): the handles are the widget's own, so a scripted register
// lands on its canvas and area.
type scene struct {
	t      *testing.T
	ids    *c.WidgetIdStack
	sm     *c.StateManager
	v      *View
	canvas widgethandle.WidgetHandle
	area   widgethandle.WidgetHandle
	w, h   float32
}

func newScene(t *testing.T, key string, o Options, w, h float32) *scene {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	s := &scene{t: t, ids: ids, sm: c.CurrentApplicationState.StateManager, w: w, h: h}
	s.canvas, s.area = egui2test.Handles(ids, key)
	s.v = New(ids, key, o)
	return s
}

// frame renders one frame against the scripted registers, then clears them
// as the frame boundary would, and returns the events the frame produced.
func (s *scene) frame(nodes []NodeSpec, edges []EdgeSpec) []Event {
	ev := s.v.Render(nodes, edges, s.w, s.h)
	require.False(s.t, typed.HasErrors(), typed.GetError())
	s.sm.ScriptReset()
	return slices.Clone(ev)
}

// pointerAt scripts the pointer over the canvas at canvas pixel (x, y): the
// canvas's R24 row with its origin at the screen origin, the global pointer,
// and the canvas containing the pointer.
func (s *scene) pointerAt(x, y float32, area c.ResponseFlagsE) {
	nan := float32(math.NaN())
	s.sm.ScriptCanvasCursor(s.canvas, c.CanvasCursorValue{OriginX: 0, OriginY: 0, PosX: nan, PosY: nan})
	s.sm.ScriptPointer(c.PointerValue{X: x, Y: y, Valid: true})
	s.sm.ScriptResponse(s.canvas, c.ContainsPointerResponseFlags)
	s.sm.ScriptResponse(s.area, area)
}

func TestSceneRendersFitsClicksAndZooms(t *testing.T) {
	s := newScene(t, "scene", Options{
		Layout: LayoutRandom, NodeClicking: true, NodeSelection: true, EdgeClicking: true, BackgroundClicking: true,
	}, 400, 300)
	nodes := []NodeSpec{{Id: 1, Label: "a"}, {Id: 2, Label: "b"}, {Id: 3, Label: "c"}}
	edges := []EdgeSpec{{From: 1, To: 2, Id: 5}, {From: 2, To: 3}}

	// Frame 1: placement and the one-shot fit; no input.
	evs := s.frame(nodes, edges)
	require.Empty(t, evs)
	m := s.v.Metrics()
	require.Equal(t, uint32(3), m.NodeCount)
	require.Equal(t, uint32(2), m.EdgeCount)
	require.True(t, m.CameraMoved, "the first frame fits")
	_, _, ok := s.v.CanvasScreenOrigin()
	require.False(t, ok, "no canvas row has been scripted yet")

	// Frame 2: click node 1 where the last frame painted it.
	x1, y1, ok := s.v.NodeCanvasPosition(1)
	require.True(t, ok)
	s.pointerAt(x1, y1, c.PrimaryClickedResponseFlags)
	evs = s.frame(nodes, edges)
	require.Equal(t, []EventKindE{EventKindNodeHoverEnter, EventKindNodeClick, EventKindNodeSelect}, kinds(evs))
	require.Equal(t, uint64(1), evs[1].Node)
	require.Equal(t, []uint64{1}, slices.Collect(s.v.SelectedNodes()))
	_, _, ok = s.v.CanvasScreenOrigin()
	require.True(t, ok)
	id, ok := s.v.HoveredNode()
	require.True(t, ok)
	require.Equal(t, uint64(1), id)

	// Frame 3: a secondary click on empty canvas reports the world position
	// and leaves the selection alone.
	x1, y1, _ = s.v.NodeCanvasPosition(1)
	bx, by := float32(2), float32(2)
	if math.Hypot(float64(bx-x1), float64(by-y1)) < 20 {
		bx, by = s.w-2, s.h-2
	}
	s.pointerAt(bx, by, c.SecondaryClickedResponseFlags)
	evs = s.frame(nodes, edges)
	require.Equal(t, []EventKindE{EventKindNodeHoverLeave, EventKindBackgroundSecondaryClick}, kinds(evs))
	wx, wy := s.v.CanvasToWorld(bx, by)
	require.Equal(t, [2]float32{wx, wy}, [2]float32{evs[1].X, evs[1].Y})
	require.Equal(t, []uint64{1}, slices.Collect(s.v.SelectedNodes()))

	// Frames 4 to 12: the fit latch is still armed on a static layout until
	// fitMinFrames have passed; a wheel zoom releases it and doubles the
	// zoom around the pointer.
	for range fitMinFrames {
		s.frame(nodes, edges)
	}
	zoom0, _, _ := s.v.Camera()
	s.pointerAt(200, 150, 0)
	s.sm.ScriptCanvasWheel(s.canvas, c.CanvasWheelValue{Zoom: 2, HoverX: 200, HoverY: 150})
	s.frame(nodes, edges)
	zoom1, _, _ := s.v.Camera()
	require.InDelta(t, zoom0*2, zoom1, 1e-5)
	require.True(t, s.v.Metrics().CameraMoved)
	s.frame(nodes, edges)
	zoom2, _, _ := s.v.Camera()
	require.Equal(t, zoom1, zoom2, "manual zoom sticks: the latch is released")
	require.False(t, s.v.Metrics().CameraMoved)

	// FitNodes frames node 2 at the canvas centre on the next frame.
	s.v.FitNodes([]uint64{2})
	s.frame(nodes, edges)
	x2, y2, _ := s.v.NodeCanvasPosition(2)
	require.InDelta(t, 200, x2, 1e-2)
	require.InDelta(t, 150, y2, 1e-2)

	// A node that vanishes leaves the selection; the survivors keep their
	// positions.
	px, py, _ := s.v.NodePosition(2)
	s.frame(nodes[1:], edges[1:])
	require.Empty(t, slices.Collect(s.v.SelectedNodes()))
	qx, qy, ok := s.v.NodePosition(2)
	require.True(t, ok)
	require.Equal(t, [2]float32{px, py}, [2]float32{qx, qy})
}

func TestSceneForceLayoutSettlesAndPauses(t *testing.T) {
	s := newScene(t, "force", Options{
		Layout: LayoutForceDirectedCG,
		Force:  ForceParams{PauseOnSettle: true, Epsilon: 0.5},
	}, 500, 500)
	var nodes []NodeSpec
	var edges []EdgeSpec
	for i := uint64(1); i <= 12; i++ {
		nodes = append(nodes, NodeSpec{Id: i})
		if i > 1 {
			edges = append(edges, EdgeSpec{From: (i-1)/2 + 1, To: i})
		}
	}
	s.v.FastForward(50)
	for range 400 {
		s.frame(nodes, edges)
		if s.v.Metrics().Paused {
			break
		}
	}
	m := s.v.Metrics()
	require.True(t, m.Paused, "the tree came to rest and was held")
	require.True(t, m.Settled)
	steps := m.Steps
	s.frame(nodes, edges)
	require.Equal(t, steps, s.v.Metrics().Steps, "held: no step per frame")

	// A drag on a node wakes it: press, move, release over three frames.
	x, y, _ := s.v.NodeCanvasPosition(3)
	down := c.IsPointerButtonDownResponseFlags
	s.pointerAt(x, y, c.DragStartedResponseFlags|down)
	evs := s.frame(nodes, edges)
	require.Contains(t, kinds(evs), EventKindNodeDragStart)
	s.pointerAt(x+30, y, c.DraggedResponseFlags|down)
	s.frame(nodes, edges)
	s.pointerAt(x+30, y, c.DragStoppedResponseFlags)
	evs = s.frame(nodes, edges)
	require.Contains(t, kinds(evs), EventKindNodeDragEnd)
	require.False(t, s.v.Metrics().Paused, "moving again after the drag")
	require.Greater(t, s.v.Metrics().Steps, steps)
}

func TestSceneAurasAndLegendRender(t *testing.T) {
	s := newScene(t, "auras", Options{
		Layout: LayoutRandom,
		Auras:  AuraParams{Enabled: true, Legend: AuraLegendInside},
	}, 400, 300)
	nodes := []NodeSpec{{Id: 1, Auras: []string{"a"}}, {Id: 2, Auras: []string{"a", "b"}}, {Id: 3, Auras: []string{"b"}}}
	s.frame(nodes, nil)
	require.Equal(t, []string{"a", "b"}, slices.Collect(s.v.AuraIds()))
	require.Greater(t, len(s.v.auraOrder), 0, "two auras were contoured")
	s.v.HideAura("b")
	s.frame(nodes, nil)
	require.True(t, s.v.AuraHidden("b"))
	require.Equal(t, 1, len(s.v.legendItems)-1, "both rows are listed, the hidden one dimmed")
}

func TestSceneStaticLayoutRerunsAfterALayoutSwitch(t *testing.T) {
	s := newScene(t, "switch", Options{Layout: LayoutRadial, Radial: RadialParams{Centers: []uint64{1}}}, 400, 300)
	nodes := []NodeSpec{{Id: 1}, {Id: 2}, {Id: 3}}
	edges := []EdgeSpec{{From: 1, To: 2}, {From: 1, To: 3}}
	s.frame(nodes, edges)
	x2, y2, _ := s.v.NodePosition(2)
	s.v.Opts.Layout = LayoutForceDirectedCG
	for range 5 {
		s.frame(nodes, edges)
	}
	fx, fy, _ := s.v.NodePosition(2)
	require.NotEqual(t, [2]float32{x2, y2}, [2]float32{fx, fy}, "the force step moved it")
	s.v.Opts.Layout = LayoutRadial
	s.frame(nodes, edges)
	rx, ry, _ := s.v.NodePosition(2)
	require.Equal(t, [2]float32{x2, y2}, [2]float32{rx, ry}, "back on radial, the layout re-ran with unchanged topology and centres")
	s.v.Opts.Layout = LayoutHierarchical
	s.frame(nodes, edges)
	hx, hy, _ := s.v.NodePosition(2)
	s.v.Opts.Layout = LayoutForceDirectedCG
	s.frame(nodes, edges)
	s.v.Opts.Layout = LayoutHierarchical
	s.frame(nodes, edges)
	hx2, hy2, _ := s.v.NodePosition(2)
	require.Equal(t, [2]float32{hx, hy}, [2]float32{hx2, hy2}, "the hierarchical layout too")
}

// A neighbour-embedding layout under an exaggeration schedule reports the
// schedule's value, does not settle before the schedule ends, and is held by
// PauseOnSettle after it (ADR-0230 §SD2).
func TestSceneNeighborEmbeddingSettlesAfterTheSchedule(t *testing.T) {
	s := newScene(t, "ne", Options{
		Layout: LayoutForceDirected,
		Force: ForceParams{
			Model: ForceModelNeighborEmbedding, Exaggeration: 1,
			ExaggerationStart: 12, ExaggerationSteps: 40,
			PauseOnSettle: true, Epsilon: 0.5,
		},
	}, 500, 500)
	var nodes []NodeSpec
	var edges []EdgeSpec
	for i := uint64(1); i <= 30; i++ {
		nodes = append(nodes, NodeSpec{Id: i})
		edges = append(edges, EdgeSpec{From: i, To: i%30 + 1, Strength: 0.5}) // a ring
	}
	s.frame(nodes, edges)
	m := s.v.Metrics()
	require.InDelta(t, 12, m.Exaggeration, 1e-4, "the first step runs at the schedule's start")
	require.False(t, m.Settled)
	s.v.FastForward(20)
	s.frame(nodes, edges)
	m = s.v.Metrics()
	require.Less(t, m.Exaggeration, float32(12))
	require.Greater(t, m.Exaggeration, float32(1))
	require.False(t, m.Settled, "not settled while the schedule runs")
	require.False(t, m.Paused)
	for range 600 {
		s.frame(nodes, edges)
		if s.v.Metrics().Paused {
			break
		}
	}
	m = s.v.Metrics()
	require.Equal(t, float32(1), m.Exaggeration, "the schedule ended at Exaggeration")
	require.GreaterOrEqual(t, m.Steps, uint64(40))
	require.True(t, m.Paused, "held once settled after the schedule")
	require.True(t, m.Settled)

	// ResetLayout restarts the schedule.
	s.v.ResetLayout()
	s.frame(nodes, edges)
	require.InDelta(t, 12, s.v.Metrics().Exaggeration, 1e-4)
}

// HideEdges paints no edge and picks none, while the declaration keeps its
// edges for the layout and the count.
func TestSceneHideEdgesPicksNoEdge(t *testing.T) {
	s := newScene(t, "hide-edges", Options{Layout: LayoutRandom, EdgeClicking: true, HideEdges: true}, 400, 300)
	nodes := []NodeSpec{{Id: 1}, {Id: 2}}
	edges := []EdgeSpec{{From: 1, To: 2}}
	s.frame(nodes, edges)
	require.Equal(t, uint32(1), s.v.Metrics().EdgeCount)
	x1, y1, _ := s.v.NodeCanvasPosition(1)
	x2, y2, _ := s.v.NodeCanvasPosition(2)
	s.pointerAt((x1+x2)/2, (y1+y2)/2, c.ContainsPointerResponseFlags)
	evs := s.frame(nodes, edges)
	for _, ev := range evs {
		require.False(t, ev.Kind.IsEdge(), "no edge event under HideEdges: %v", ev.Kind)
	}
	_, ok := s.v.HoveredEdge()
	require.False(t, ok)
	// The same pointer with edges shown hovers the edge.
	s.v.Opts.HideEdges = false
	s.pointerAt((x1+x2)/2, (y1+y2)/2, c.ContainsPointerResponseFlags)
	s.frame(nodes, edges)
	_, ok = s.v.HoveredEdge()
	require.True(t, ok)
}

// pathGraph is the path 1–2–3–4 along the x axis, 100 world units apart.
func pathGraph() (nodes []NodeSpec, edges []EdgeSpec) {
	for i := uint64(1); i <= 4; i++ {
		nodes = append(nodes, NodeSpec{Id: i, Label: string(rune('a' + i - 1)), Pinned: true, PinX: float32(i) * 100})
		if i > 1 {
			edges = append(edges, EdgeSpec{From: i - 1, To: i})
		}
	}
	return
}

func (s *scene) press(nodes []NodeSpec, edges []EdgeSpec, codes ...keycodes.Code) []Event {
	var h widgethandle.WidgetHandle
	for range c.IdScope(s.ids.PrepareStr(s.v.key)) {
		h = widgethandle.Make(s.ids.PrepareStr("graphview-keys").Derive())
	}
	var ks []c.CapturedKey
	for _, k := range codes {
		ks = append(ks, c.CapturedKey{Code: k})
	}
	s.sm.ScriptResponse(h, c.HasFocusResponseFlags)
	s.sm.ScriptCapturedKeys(h, ks)
	return s.frame(nodes, edges)
}

func TestTheArrowsWalkTheGraph(t *testing.T) {
	s := newScene(t, "keys", Options{NodeClicking: true, NodeSelection: true}, 400, 300)
	nodes, edges := pathGraph()
	for range fitMinFrames + 1 {
		s.frame(nodes, edges)
	}
	s.v.SelectNode(1)
	require.Equal(t, int32(-1), s.v.cursorSlot(), "no cursor without the keyboard")
	evs := s.press(nodes, edges, keycodes.ArrowRight, keycodes.ArrowRight, keycodes.Space)
	require.Equal(t, []EventKindE{EventKindNodeClick, EventKindNodeDeselect, EventKindNodeSelect}, kinds(evs))
	require.Equal(t, uint64(3), evs[0].Node, "from the selected node, two to the right")
	require.Equal(t, []EventKindE{EventKindNodeDeselect}, kinds(s.press(nodes, edges, keycodes.Escape)))
	require.False(t, s.v.keyMask().Has(keycodes.Escape), "nothing left to let go of")

	// The picture follows the keyboard to a node out of sight; Home shows all.
	fit, _, _ := s.v.Camera()
	s.v.SetCamera(5, -5*300+200, 150)
	s.press(nodes, edges, keycodes.ArrowRight)
	x, _, _ := s.v.NodeCanvasPosition(4)
	require.InDelta(t, 340, x, 1e-2)
	s.press(nodes, edges, keycodes.Home)
	z, _, _ := s.v.Camera()
	require.Equal(t, fit, z)
}

func TestADoubleClickOnEmptyCanvasShowsTheWholeGraph(t *testing.T) {
	for _, own := range []bool{true, false} {
		s := newScene(t, "dbl", Options{NoZoomAndPan: !own}, 400, 300)
		nodes, edges := pathGraph()
		s.frame(nodes, edges)
		fit, _, _ := s.v.Camera()
		s.v.SetCamera(5, 0, 0)
		s.pointerAt(5, 290, c.PrimaryClickedResponseFlags|c.DoubleClickedResponseFlags)
		s.frame(nodes, edges)
		z, _, _ := s.v.Camera()
		require.Equal(t, own, z == fit)
	}
}

func TestASelectionKeepsItsNeighboursAndTheRestRecedes(t *testing.T) {
	s := newScene(t, "focus", Options{NodeSelection: true}, 400, 300)
	nodes, edges := pathGraph()
	op := func() (out []float32) {
		s.frame(nodes, edges)
		for i := range nodes {
			out = append(out, s.v.nodeOpacity(i))
		}
		for i := range edges {
			out = append(out, s.v.edgeOpacity(i))
		}
		return
	}
	const q = recedeOpacity
	require.Equal(t, []float32{1, 1, 1, 1, 1, 1, 1}, op())
	s.v.SelectNode(1)
	require.Equal(t, []float32{1, 1, q, q, 1, q, q}, op())
	require.True(t, s.v.lab.placed[1], "a neighbour is labelled without LabelsAlways")
	require.False(t, s.v.lab.placed[3])
	s.v.Opts.NoSelectionFocus = true
	require.Equal(t, []float32{1, 1, 1, 1, 1, 1, 1}, op())

	// Hovering brings a node's edges out and dims nothing.
	s.v.ClearSelection()
	x, y, _ := s.v.NodeCanvasPosition(2)
	s.pointerAt(x, y, 0)
	require.Equal(t, []float32{1, 1, 1, 1, 1, 1, 1}, op())
	require.Equal(t, []uint8{edgeOutHovered, edgeOutHovered, edgeOutNone}, s.v.em.out)
}

func TestTheHoveredEdgeNamesItsEnds(t *testing.T) {
	s := newScene(t, "tip", Options{}, 400, 300)
	nodes, edges := pathGraph()
	s.frame(nodes, edges)
	x1, y1, _ := s.v.NodeCanvasPosition(1)
	x2, _, _ := s.v.NodeCanvasPosition(2)
	s.pointerAt((x1+x2)/2, y1, 0)
	s.frame(nodes, edges)
	require.Equal(t, "a → b", s.v.edgeTip())
	s.v.Opts.Undirected = true
	require.Equal(t, "a – b", s.v.edgeTip())
}

func TestMarksKeepASizeWhereThereIsRoom(t *testing.T) {
	v := twoNodeView(Options{})
	v.style = DefaultStyle()
	v.g.x[0], v.g.x[1] = 0, 9000
	v.g.radius[1] = 10
	at := func(w, h, z float32) (small, large float32) {
		v.lastW, v.lastH, v.cam.Zoom = w, h, z
		v.markZ = v.markZoomAt(z)
		return v.nodeRadiusPx(0), v.nodeRadiusPx(1)
	}
	small, large := at(1000, 700, 0.1)
	require.InDelta(t, markRadiusPx, small, 1e-5, "two nodes in a pane")
	require.InDelta(t, 2*markRadiusPx, large, 1e-5, "sizes stay in proportion")
	small, _ = at(60, 40, 0.006)
	require.InDelta(t, nodeMinRadiusPx, small, 1e-5, "crowded: dots")
	small, _ = at(1000, 700, 0.005)
	require.InDelta(t, nodeMinRadiusPx, small, 1e-5, "zoomed out from, they shrink")
	small, _ = at(1000, 700, 3)
	require.InDelta(t, 15, small, 1e-5, "zoomed in, the camera decides")
	v.hosted = true
	small, _ = at(1000, 700, 0.1)
	require.InDelta(t, nodeMinRadiusPx, small, 1e-5, "a host sized its own")
}

func TestAFitDoesNotBlowUpASmallGraph(t *testing.T) {
	s := newScene(t, "one", Options{}, 400, 300)
	s.frame([]NodeSpec{{Id: 1, Pinned: true, PinX: 70}}, nil)
	r, _ := s.v.NodeScreenRadius(1)
	require.InDelta(t, fitMaxRadiusPx, r, 1e-3)
	x, y, _ := s.v.NodeCanvasPosition(1)
	require.InDelta(t, 200, x, 1e-2)
	require.InDelta(t, 150, y, 1e-2)
}

func TestAFitLeavesALargeDiscItsRoom(t *testing.T) {
	at := func(id uint64, x, y, r float32) NodeSpec {
		return NodeSpec{Id: id, Pinned: true, PinX: x, PinY: y, Radius: r}
	}
	for _, r := range []float32{5, 44, 100} {
		s := newScene(t, "big", Options{}, 600, 400)
		s.frame([]NodeSpec{at(1, 0, 0, r), at(2, -150, 0, 0), at(3, 150, 0, 0), at(4, 0, -110, 0), at(5, 0, 110, 0)}, nil)
		x1, _, _ := s.v.NodeCanvasPosition(1)
		x3, _, _ := s.v.NodeCanvasPosition(3)
		px, _ := s.v.NodeScreenRadius(1)
		require.Greater(t, x3-x1, px, "radius %v: the neighbour is not under the disc", r)
		require.GreaterOrEqual(t, x3-x1, float32(149), "radius %v: nor is the graph drawn smaller for it", r)
	}
	// A large node elsewhere has no say in what a pair is framed at, and one at
	// the edge of a wide graph stays on the canvas.
	s := newScene(t, "far", Options{}, 600, 400)
	n := []NodeSpec{at(1, 0, 0, 100), at(2, 5900, 0, 0), at(3, 6000, 0, 0)}
	s.frame(n, nil)
	x, _, _ := s.v.NodeCanvasPosition(1)
	px, _ := s.v.NodeScreenRadius(1)
	require.GreaterOrEqual(t, x-px, float32(0))
	s.v.FitNodes([]uint64{2, 3})
	s.frame(n, nil)
	x2, _, _ := s.v.NodeCanvasPosition(2)
	x3, _, _ := s.v.NodeCanvasPosition(3)
	require.Greater(t, x3-x2, float32(300))
}

func TestWhatIsNotDrawnIsNotBroughtOut(t *testing.T) {
	s := newScene(t, "unseen", Options{NodeSelection: true}, 400, 300)
	nodes, _ := pathGraph()
	s.v.g.declN.fromSpecs(nodes)
	cols := &EdgeColumns{From: []uint64{1, 2, 3}, To: []uint64{2, 3, 4}, Opacity: []float32{0, 1, 1}}
	draw := func() {
		_, err := s.v.RenderColumns(&s.v.g.declN, cols, s.w, s.h)
		require.NoError(t, err)
		s.sm.ScriptReset()
	}
	draw()
	s.v.SelectNode(2)
	draw()
	require.Equal(t, uint8(edgeOutNone), s.v.edgeOut(0))
	require.Equal(t, float32(recedeOpacity), s.v.nodeOpacity(0), "nor is its far end a neighbour")
	require.Equal(t, uint8(edgeOutSelected), s.v.edgeOut(1))
}

func TestAnEdgePointedAtDoesNotRecede(t *testing.T) {
	s := newScene(t, "edge", Options{NodeSelection: true}, 400, 300)
	nodes, edges := pathGraph()
	s.frame(nodes, edges)
	s.v.SelectNode(1)
	x3, y, _ := s.v.NodeCanvasPosition(3)
	x4, _, _ := s.v.NodeCanvasPosition(4)
	s.pointerAt((x3+x4)/2, y, 0)
	s.frame(nodes, edges)
	require.Equal(t, float32(1), s.v.edgeOpacity(2))
	s.v.Opts.HideEdges = true
	s.frame(nodes, edges)
	require.Equal(t, float32(recedeOpacity), s.v.nodeOpacity(3), "hidden edges still say who the neighbours are")
}

func TestTheKeyboardEntersAtTheSelection(t *testing.T) {
	s := newScene(t, "enter", Options{NodeSelection: true}, 400, 300)
	take, reset := egui2test.InstallTracing()
	t.Cleanup(reset)
	s.sm = c.CurrentApplicationState.StateManager
	nodes, edges := pathGraph()
	nodes[0].Id, edges[0].From = 0, 0 // an id like any other
	s.frame(nodes, edges)
	s.press(nodes, edges)
	require.Contains(t, []uint64{2, 3}, s.v.cursor, "nothing selected: near the middle")
	s.frame(nodes, edges)
	s.v.SelectNode(3)
	s.press(nodes, edges, keycodes.ArrowRight)
	require.Equal(t, uint64(4), s.v.cursor)
	s.frame(nodes, edges) // the keyboard goes elsewhere, and the host selects
	s.v.ClearSelection()
	s.v.SelectNode(2)
	s.press(nodes, edges, keycodes.ArrowLeft)
	require.Equal(t, uint64(0), s.v.cursor)

	// A click takes the keyboard, and the pointer shows where it is.
	s.frame(nodes, edges)
	take()
	x, y, _ := s.v.NodeCanvasPosition(4)
	s.pointerAt(x, y, c.PrimaryClickedResponseFlags)
	s.frame(nodes, edges)
	sent := take()
	require.Equal(t, 1, egui2test.CountSent(sent, c.FuncProcIdRequestFocus))
	require.Equal(t, 4, egui2test.CountSent(sent, c.FuncProcIdPaintHitCircle), "a name per node")
	s.press(nodes, edges)
	require.Equal(t, uint64(4), s.v.cursor)
	require.Equal(t, int32(-1), s.v.cursorSlot())
	s.press(nodes, edges, keycodes.ArrowLeft)
	require.Equal(t, int32(2), s.v.cursorSlot())
}

func TestAHostedPickReadsTheHostsZoomOfThisFrame(t *testing.T) {
	s := newScene(t, "hosted-marks", Options{NodeClicking: true}, 400, 300)
	nodes, edges := pathGraph()
	for _, z := range []float32{2, 4} {
		s.v.HostedInput(HostCanvas{Canvas: s.canvas, Area: s.area, W: s.w, H: s.h, Camera: camera.Camera{Zoom: z}})
		if z == 4 { // before the paint, which is when the pointer is read
			r, _ := s.v.NodeScreenRadius(1)
			require.InDelta(t, 20, r, 1e-4)
		}
		s.v.HostedPaint(nodes, edges)
	}
}
