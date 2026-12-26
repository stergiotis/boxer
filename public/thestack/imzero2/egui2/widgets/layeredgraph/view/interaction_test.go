package view

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
)

// diamondLay is a over b and c over d, fitted at scale 0.88 into 400×400.
func diamondLay() *layeredgraph.Layout {
	pt := func(x, y float64) layeredgraph.Point { return layeredgraph.Point{X: x, Y: y} }
	line := func(id, from, to string, a, b layeredgraph.Point) layeredgraph.EdgeLayout {
		return layeredgraph.EdgeLayout{ID: id, From: from, To: to, Points: []layeredgraph.Point{a, b}}
	}
	return &layeredgraph.Layout{Width: 400, Height: 400, FontSize: 14,
		Nodes: []layeredgraph.NodeLayout{
			{ID: "a", Label: "Alpha\nroot", Center: pt(200, 50), W: 60, H: 30},
			{ID: "b", Label: "Beta", Center: pt(80, 200), W: 60, H: 30},
			{ID: "c", Label: "Gamma", Center: pt(320, 200), W: 60, H: 30},
			{ID: "d", Label: "Delta", Center: pt(200, 350), W: 60, H: 30},
		},
		Edges: []layeredgraph.EdgeLayout{
			line("ab", "a", "b", pt(200, 65), pt(80, 185)),
			line("ac", "a", "c", pt(200, 65), pt(320, 185)),
			line("bd", "b", "d", pt(80, 215), pt(200, 335)),
			line("cd", "c", "d", pt(320, 215), pt(200, 335)),
		},
	}
}

type rig struct {
	t            *testing.T
	sm           *c.StateManager
	keys, canvas widgethandle.WidgetHandle
	lay          *layeredgraph.Layout
	opts         RenderOpts
}

func newRig(t *testing.T) *rig {
	t.Cleanup(egui2test.Install())
	r := &rig{t: t, sm: c.CurrentApplicationState.StateManager, lay: diamondLay(),
		opts: RenderOpts{CanvasW: 400, CanvasH: 400, State: &ViewState{}}}
	wis := c.NewWidgetIdStack()
	for range c.IdScope(wis.PrepareHighEntropy(42)) {
		r.keys = widgethandle.Make(wis.PrepareStr("keys").Derive())
		for range c.IdScope(wis.PrepareStr("keys")) {
			r.canvas = widgethandle.Make(wis.PrepareStr("canvas").Derive())
		}
	}
	return r
}

func (r *rig) frame() RenderResult {
	res := Render(42, r.lay, r.opts)
	require.False(r.t, typed.HasErrors(), typed.GetError())
	r.sm.ScriptReset()
	return res
}

func (r *rig) pointer(x, y float32, flags c.ResponseFlagsE) {
	r.sm.ScriptCanvasCursor(r.canvas, c.CanvasCursorValue{})
	r.sm.ScriptPointer(c.PointerValue{X: x, Y: y, Valid: true})
	r.sm.ScriptResponse(r.canvas, c.ContainsPointerResponseFlags|flags)
}

func (r *rig) press(codes ...keycodes.Code) RenderResult {
	r.sm.ScriptResponse(r.keys, c.HasFocusResponseFlags)
	var ks []c.CapturedKey
	for _, k := range codes {
		ks = append(ks, c.CapturedKey{Code: k})
	}
	r.sm.ScriptCapturedKeys(r.keys, ks)
	return r.frame()
}

func TestZoomKeepsThePlaceUnderThePointer(t *testing.T) {
	vs := &ViewState{Zoom: 1.5, PanX: 30, PanY: -20}
	// Where the fitted point q is drawn, by the composition Render uses.
	screen := func(q, cc, pan float64) float64 { return (q-cc)*vs.Zoom + cc + pan }
	qx, qy := (90-200-vs.PanX)/vs.Zoom+200, (310-150-vs.PanY)/vs.Zoom+150
	for _, f := range []float64{1.2, 0.5, 100, 0.001} { // the last two run into the limits
		vs.zoomAt(f, 90, 310, 200, 150)
		require.InDelta(t, 90, screen(qx, 200, vs.PanX), 1e-6, "factor %v", f)
		require.InDelta(t, 310, screen(qy, 150, vs.PanY), 1e-6, "factor %v", f)
	}
	require.Equal(t, minUserZoom, vs.Zoom)
}

func TestWheelZoomsAtThePointerAndADoubleClickShowsAll(t *testing.T) {
	r := newRig(t)
	r.frame()
	r.pointer(100, 100, 0)
	r.sm.ScriptCanvasWheel(r.canvas, c.CanvasWheelValue{Zoom: 2})
	r.frame()
	require.Equal(t, 2.0, r.opts.State.Zoom)
	require.InDelta(t, 100, r.opts.State.PanX, 1e-6, "zoomed at (100,100), not at the centre")

	r.pointer(5, 395, c.PrimaryClickedResponseFlags|c.DoubleClickedResponseFlags)
	res := r.frame()
	require.Equal(t, ViewState{Zoom: 1}, *r.opts.State)
	require.False(t, res.Cleared, "nothing was selected")
}

func TestAClickOnEmptyCanvasLetsGoOfTheSelection(t *testing.T) {
	r := newRig(t)
	r.opts.Selected = "b"
	r.pointer(5, 395, c.PrimaryClickedResponseFlags)
	require.Equal(t, RenderResult{Cleared: true}, r.frame())
	r.pointer(200, 68, c.PrimaryClickedResponseFlags)
	res := r.frame()
	require.Equal(t, "a", res.Clicked)
	require.False(t, res.Cleared)
}

func TestTheArrowsWalkTheGraph(t *testing.T) {
	r := newRig(t)
	require.Empty(t, r.press(keycodes.ArrowDown, keycodes.ArrowLeft).Clicked)
	require.Equal(t, "b", r.opts.State.cursor)
	require.Equal(t, "c", r.press(keycodes.ArrowRight, keycodes.Space).Clicked)
	r.opts.Selected = "c"
	require.True(t, r.press(keycodes.Escape).Cleared)
	r.opts.Selected = ""
	require.False(t, r.press(keycodes.Escape).Cleared)

	// The drawing follows the keyboard to a node out of sight, and Home goes
	// back to all of it.
	r.opts.State.Zoom = 4
	r.press(keycodes.ArrowUp)
	require.Equal(t, "a", r.opts.State.cursor)
	require.Greater(t, r.opts.State.PanY, 0.0)
	r.press(keycodes.Home)
	require.Equal(t, 1.0, r.opts.State.Zoom)
	require.Zero(t, r.opts.State.PanY)

	// The keyboard enters at the selection, also when it was elsewhere before.
	r.frame()
	r.opts.Selected = "d"
	require.Equal(t, "d", r.press(keycodes.Space).Clicked)
}

func TestAClickTakesTheKeyboardAndShowsNoCursor(t *testing.T) {
	r := newRig(t)
	take, reset := egui2test.InstallTracing()
	t.Cleanup(reset)
	r.sm = c.CurrentApplicationState.StateManager
	r.frame()
	require.Zero(t, egui2test.CountSent(take(), c.FuncProcIdRequestFocus))
	r.pointer(200, 68, c.PrimaryClickedResponseFlags)
	require.Equal(t, "a", r.frame().Clicked)
	sent := take()
	require.Equal(t, 1, egui2test.CountSent(sent, c.FuncProcIdRequestFocus))
	require.Equal(t, 5, egui2test.CountSent(sent, c.FuncProcIdPaintHitRect), "a name per node and the tooltip")
	ki := func(codes ...keycodes.Code) keyInput {
		r.sm.ScriptResponse(r.keys, c.HasFocusResponseFlags)
		var ks []c.CapturedKey
		for _, k := range codes {
			ks = append(ks, c.CapturedKey{Code: k})
		}
		r.sm.ScriptCapturedKeys(r.keys, ks)
		return r.opts.State.applyKeys(r.keys.Resolve(), r.lay, "")
	}
	require.False(t, ki().shown, "the pointer shows where it is")
	k := ki(keycodes.ArrowDown)
	require.True(t, k.shown)
	require.NotZero(t, k.cursor, "the arrows go on from the clicked node")
}

func TestWalkingAFittedDrawingDoesNotMoveIt(t *testing.T) {
	r := newRig(t)
	r.lay.Nodes[0].Center.Y, r.lay.Nodes[3].Center.Y = 15, 385
	r.press(keycodes.ArrowDown, keycodes.ArrowDown)
	require.Equal(t, "d", r.opts.State.cursor)
	require.Zero(t, r.opts.State.PanY)
}

func TestSelectionKeepsItsNeighboursAndTheRestRecedes(t *testing.T) {
	lay := diamondLay()
	em := newEmphasis(lay, "b", -1, -1)
	require.Equal(t, []bool{true, false, true, false}, em.edge)
	require.Equal(t, []bool{true, true, false, true}, em.node)
	require.True(t, em.quietNode(2))
	require.True(t, em.quietEdge(1))

	em = newEmphasis(lay, "", 0, -1) // hovering brings out and dims nothing
	require.True(t, em.edgeOut(0))
	require.False(t, em.quietEdge(2))
	require.False(t, em.quietNode(3))

	em = newEmphasis(lay, "gone", -1, -1)
	require.False(t, em.quietEdge(0), "a selection the layout does not have")
	lay.Nodes = append(lay.Nodes, layeredgraph.NodeLayout{ID: "alone"})
	em = newEmphasis(lay, "alone", -1, -1)
	require.False(t, em.quietNode(0), "a node without edges singles nothing out")
}

func TestADeclaredEdgeColourOutlivesTheSelection(t *testing.T) {
	st := DefaultStyle()
	red := color.Hex(0xff0000ff)
	em := newEmphasis(diamondLay(), "b", -1, 3) // the hovered edge meets neither
	require.False(t, em.quietEdge(3), "nor does its label recede")
	col, w := em.edgeStroke(0, red, 1, true, false, st)
	require.Equal(t, red, col)
	require.InDelta(t, 1+edgeOutWiden, w, 1e-6)
	col, _ = em.edgeStroke(0, st.EdgeStroke, 1, false, false, st)
	require.Equal(t, st.Highlight, col)
	col, _ = em.edgeStroke(3, red, 1, true, true, st)
	require.Equal(t, st.Highlight, col, "the edge under the pointer")
	col, w = em.edgeStroke(1, red, 1, true, false, st)
	require.Equal(t, recede(red, st.Background), col)
	require.InDelta(t, 1, w, 1e-6)
}

func TestRecedeMixesWithTheBackground(t *testing.T) {
	require.Equal(t, uint32(0x4d0000ff), recede(color.Hex(0xff0000ff), color.Hex(0x000000ff)).Literal())
	require.Equal(t, uint32(0xff00004d), recede(color.Hex(0xff0000ff), color.Hex(0)).Literal())
	require.Equal(t, color.Color{}, recede(color.Color{}, color.Hex(0x000000ff)))
}

func TestPointerTip(t *testing.T) {
	lay := diamondLay()
	require.Empty(t, pointerTip(lay, 0, -1, 12, 1), "the node says it itself")
	require.Equal(t, "Alpha root", pointerTip(lay, 0, -1, 12, 0.5))
	lay.Nodes[0].FontSize = 24
	require.Empty(t, pointerTip(lay, 0, -1, 12, 0.5), "a size of its own")
	require.Equal(t, "Alpha root → Beta", pointerTip(lay, -1, 0, 12, 1))
	lay.Edges[0].Label, lay.Edges[0].Head = "calls", layeredgraph.EdgeHeadNone
	require.Equal(t, "Alpha root – Beta\ncalls", pointerTip(lay, -1, 0, 12, 1))
	require.Empty(t, pointerTip(lay, -1, -1, 12, 1))
}

func TestAFitDoesNotBlowUpASmallGraph(t *testing.T) {
	r := newRig(t)
	r.lay = &layeredgraph.Layout{Width: 40, Height: 20, FontSize: 12,
		Nodes: []layeredgraph.NodeLayout{{ID: "a", Label: "a", Center: layeredgraph.Point{X: 20, Y: 10}, W: 40, H: 20}}}
	// At twice its size, in the middle: 80 px wide, not the canvas's 400.
	r.pointer(200+35, 200, 0)
	require.Equal(t, "a", r.frame().Hovered)
	r.pointer(200+45, 200, 0)
	require.Empty(t, r.frame().Hovered)
	require.InDelta(t, 20*2/(1-2*fitPad), FullHeight(r.lay, 400), 1e-3)
	require.InDelta(t, 25, FullHeight(r.lay, 50), 1e-3, "a narrow canvas decides")
}
