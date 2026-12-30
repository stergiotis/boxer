package view

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pipelineview"
)

// The renderer itself paints through the bindings and is verified by the
// gallery demo's tour capture. VolumeWidth is pure, and it is where the
// overlay's judgement calls live, so it is pinned here.

func layWith(volumes ...float64) *pipelineview.Layout {
	lay := &pipelineview.Layout{}
	for _, v := range volumes {
		lay.Edges = append(lay.Edges, pipelineview.EdgeLayout{Volume: v})
	}
	return lay
}

func TestVolumeWidthSpansTheBounds(t *testing.T) {
	const minW, maxW = 2.0, 8.0
	h := VolumeWidth(layWith(1, 100, 10_000), minW, maxW)
	got := make([]float32, 0, 3)
	for _, v := range []float64{1, 100, 10_000} {
		w, ok := h("", "", v)
		if !ok {
			t.Fatalf("volume %v declined", v)
		}
		got = append(got, w)
	}
	// The largest volume lands exactly on maxW, and widths increase with
	// volume — the ordering claim the overlay actually makes.
	if got[2] != maxW {
		t.Errorf("largest volume gave %v, want maxW %v", got[2], float32(maxW))
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Errorf("width %d (%v) not greater than width %d (%v)", i, got[i], i-1, got[i-1])
		}
	}
	if got[0] < minW {
		t.Errorf("smallest volume gave %v, below minW %v", got[0], float32(minW))
	}
	// Square root, not linear: a hundredth of the maximum is a tenth of the
	// span, which is the whole point of the curve.
	wantMid := float32(minW) + float32(maxW-minW)*float32(math.Sqrt(0.01))
	if diff := got[1] - wantMid; diff > 1e-5 || diff < -1e-5 {
		t.Errorf("mid volume gave %v, want %v (sqrt curve)", got[1], wantMid)
	}
}

// TestVolumeWidthDeclinesUnknown pins the distinction the model draws: 0 is
// "unknown", so such an edge keeps the default width rather than becoming a
// hairline that asserts "no flow".
func TestVolumeWidthDeclinesUnknown(t *testing.T) {
	h := VolumeWidth(layWith(0, 500), 0, 0)
	if _, ok := h("", "", 0); ok {
		t.Error("a zero volume was given a width")
	}
	if _, ok := h("", "", -1); ok {
		t.Error("a negative volume was given a width")
	}
	if _, ok := h("", "", 500); !ok {
		t.Error("a positive volume was declined")
	}
}

// TestVolumeWidthNoVolumesIsInert is what keeps existing consumers (the play
// Passes tab, the tour capture) pixel-identical: with nothing to show, the
// hook declines everything.
func TestVolumeWidthNoVolumesIsInert(t *testing.T) {
	for _, lay := range []*pipelineview.Layout{layWith(), layWith(0, 0, 0), nil} {
		h := VolumeWidth(lay, 0, 0)
		if _, ok := h("", "", 42); ok {
			t.Error("a hook built from a volume-free layout returned a width")
		}
	}
}

func TestVolumeWidthBoundsDefaultAndClamp(t *testing.T) {
	h := VolumeWidth(layWith(10), 0, 0)
	w, ok := h("", "", 10)
	if !ok || w != DefaultVolumeMaxW {
		t.Errorf("zero bounds gave (%v, %v), want the default max %v", w, ok, float32(DefaultVolumeMaxW))
	}
	// An inverted range must not produce a width below the floor.
	h = VolumeWidth(layWith(10), 6, 2)
	if w, _ := h("", "", 10); w != 6 {
		t.Errorf("inverted bounds gave %v, want the floor 6", w)
	}
	// Volumes above the observed maximum clamp rather than exceeding maxW.
	h = VolumeWidth(layWith(10), 1, 5)
	if w, _ := h("", "", 1e9); w != 5 {
		t.Errorf("over-max volume gave %v, want maxW 5", w)
	}
}

// TestHeadBaseKeepsTheTipAndEndsTheStrokeBeforeIt pins where the stroke
// stops: the head's base is headLen before the tip along the segment, so
// the tip is the edge's final point at every stroke width, and a segment
// shorter than the head gives up the whole segment to it.
func TestHeadBaseKeepsTheTipAndEndsTheStrokeBeforeIt(t *testing.T) {
	for _, strokeW := range []float32{1.25, 4, 7} {
		headLen, headHalfW := headSize(strokeW)
		require.GreaterOrEqual(t, headLen, float32(8))
		require.GreaterOrEqual(t, headHalfW, strokeW, "the head must be at least as wide as the stroke it ends")
		bx, by := headBase(0, 50, 100, 50, headLen)
		require.InDelta(t, 100-headLen, bx, 1e-4)
		require.InDelta(t, 50, by, 1e-4)
	}
	headLen, _ := headSize(7)
	bx, by := headBase(90, 50, 100, 50, headLen)
	require.Equal(t, float32(90), bx, "a short final segment is all head")
	require.Equal(t, float32(50), by)
	// A vertical segment ends short of its tip by the same length.
	bx, by = headBase(30, 0, 30, 40, 8)
	require.InDelta(t, 30, bx, 1e-4)
	require.InDelta(t, 32, by, 1e-4)
}

// A chevron comes to a point on its east edge and is notched to the same
// depth on its west edge, both at mid-height, inside its box.
func TestChevronOutlineIsNotchedWestAndPointedEast(t *testing.T) {
	xs, ys := chevronOutline(10, 20, 110, 60, 12)
	require.Equal(t, []float32{10, 98, 110, 98, 10, 22}, xs)
	require.Equal(t, []float32{20, 20, 40, 60, 60, 40}, ys)

	// A stage too narrow for the inset keeps a body between notch and point.
	xs, _ = chevronOutline(0, 0, 30, 20, 25)
	require.Less(t, xs[5], xs[1], "the notch stays west of the point's shoulder")
}

// A queue's boxes are centred on the node and evenly spaced.
func TestQueueCellsAreCentredAndEvenlySpaced(t *testing.T) {
	lefts := queueCells(200, 1)
	require.Len(t, lefts, pipelineview.QueueCells)
	side := float32(pipelineview.QueueCellSize)
	require.InDelta(t, 200, (lefts[0]+lefts[len(lefts)-1]+side)/2, 1e-4, "the row is centred")
	for i := 1; i < len(lefts); i++ {
		require.InDelta(t, pipelineview.QueueCellSize+pipelineview.QueueCellGap, lefts[i]-lefts[i-1], 1e-4)
	}
	half := queueCells(200, 0.5)
	require.InDelta(t, (lefts[len(lefts)-1]-lefts[0])/2, half[len(half)-1]-half[0], 1e-4, "the row scales with the fit")
}

func shellLayout(t *testing.T) (lay *pipelineview.Layout) {
	t.Helper()
	lay, err := pipelineview.Compute(pipelineview.Pipeline{
		Root: pipelineview.Group{Children: []pipelineview.Element{
			pipelineview.Stage{ID: "a", Label: "fetch", Ports: []pipelineview.Port{{Name: "stderr", Class: pipelineview.PortDiagnostic}}},
			pipelineview.Stage{ID: "b", Label: "parse"},
			pipelineview.Stage{ID: "c", Label: "load"},
		}},
		Endpoints: []pipelineview.Endpoint{{ID: "log", Label: "errors.log"}},
		Edges: []pipelineview.Edge{
			{From: pipelineview.Ref{Stage: "a", Port: "stderr"}, To: pipelineview.Ref{Endpoint: "log"}, Volume: 7},
			{From: pipelineview.Ref{Stage: "a"}, To: pipelineview.Ref{Stage: "c"}, Label: "manifest"},
			{From: pipelineview.Ref{Stage: "b"}, To: pipelineview.Ref{Stage: "b"}, Label: "fixed point"},
			{From: pipelineview.Ref{Stage: "c"}, To: pipelineview.Ref{Stage: "a"}},
		},
	}, pipelineview.LayoutOpts{})
	require.NoError(t, err)
	return lay
}

// A layout is never drawn larger than it was measured for, and Size gives
// the canvas it fills.
func TestSizeAndFitNeverScaleUp(t *testing.T) {
	lay := &pipelineview.Layout{Width: 400, Height: 100}
	scale, offX, offY, _, _ := fit(lay, 1200, 300)
	require.InDelta(t, 1, scale, 0)
	require.InDelta(t, 400, offX, 0, "centred")
	require.InDelta(t, 100, offY, 0)
	scale, _, _, _, _ = fit(lay, 200, 300)
	require.InDelta(t, 0.5, scale, 1e-9)

	w, h := Size(lay, 1200)
	require.Equal(t, [2]float32{400, 100}, [2]float32{w, h})
	w, h = Size(lay, 200)
	require.Equal(t, [2]float32{200, 50}, [2]float32{w, h})
	w, h = Size(lay, 0)
	require.Equal(t, [2]float32{400, 100}, [2]float32{w, h})
}

// The tooltips put in words what the drawing says by place, colour, dashes
// and width.
func TestTooltipsSayWhatTheDrawingShows(t *testing.T) {
	lay := shellLayout(t)
	tip := func(id string) string {
		for i := range lay.Nodes {
			if lay.Nodes[i].ID == id {
				return nodeTip(lay, &lay.Nodes[i])
			}
		}
		t.Fatalf("no node %q", id)
		return ""
	}
	require.Equal(t, "from load\nto parse, errors.log (stderr), load (manifest)", tip("a"))
	require.Equal(t, "from fetch\nto load\nruns again on its own output (fixed point)", tip("b"))
	require.Equal(t, "file\nfrom fetch (stderr)", tip("log"))

	bytes := func(v float64) string { return "7 bytes" }
	want := map[string]string{
		"fetch → parse":      "",
		"parse → load":       "",
		"fetch → errors.log": "7 bytes\ndiagnostic output (stderr)",
		"fetch → load":       "manifest\npasses the stages between",
		"parse → parse":      "fixed point\nruns again on its own output",
		"load → fetch":       "goes back to an earlier stage",
	}
	require.Len(t, lay.Edges, len(want))
	for i := range lay.Edges {
		e := &lay.Edges[i]
		text, ok := want[edgeName(lay, e)]
		require.True(t, ok, edgeName(lay, e))
		require.Equal(t, text, edgeTip(e, bytes), edgeName(lay, e))
	}
}

// The band around an edge holds the line and nothing far from it: at a
// corner it is mitred, along a straight run it is as wide as asked.
func TestBandOutlineFollowsTheCorners(t *testing.T) {
	id := func(p pipelineview.Point) (float32, float32) { return float32(p.X), float32(p.Y) }
	xs, ys := bandOutline([]pipelineview.Point{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 50}, {X: 100, Y: 80}}, id, 5)
	require.Equal(t, []float32{0, 95, 95, 95, 105, 105, 105, 0}, xs)
	require.Equal(t, []float32{5, 5, 50, 80, 80, 50, -5, -5}, ys)
	xs, _ = bandOutline(nil, id, 5)
	require.Empty(t, xs)
}

// A click is reported on the node it lands on, else as one on the
// background; pointing at an edge is neither.
func TestRenderReportsNodesAndBackground(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	lay := shellLayout(t)
	const base = 0x1234
	handle := func(keys ...string) (h widgethandle.WidgetHandle) {
		ids := c.NewWidgetIdStack()
		for range c.IdScope(ids.PrepareHighEntropy(base)) {
			if len(keys) == 1 {
				h = widgethandle.Make(ids.PrepareStr(keys[0]).Derive())
				continue
			}
			for range c.IdScope(ids.PrepareStr(keys[0])) {
				h = widgethandle.Make(ids.PrepareStr(keys[1]).Derive())
			}
		}
		return
	}
	require.Equal(t, RenderResult{}, Render(base, lay, RenderOpts{}))

	sm.ScriptReset()
	sm.ScriptResponse(handle("nodes", "b"), c.HoveredResponseFlags|c.PrimaryClickedResponseFlags)
	sm.ScriptResponse(handle("canvas"), c.PrimaryClickedResponseFlags)
	require.Equal(t, RenderResult{Hovered: "b", Clicked: "b"}, Render(base, lay, RenderOpts{Selected: "a", Focusable: true}))

	sm.ScriptReset()
	sm.ScriptResponse(handle("canvas"), c.PrimaryClickedResponseFlags)
	require.Equal(t, RenderResult{BackgroundClicked: true}, Render(base, lay, RenderOpts{}))
	require.False(t, typed.HasErrors(), typed.GetError())
}
