package play

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// clickEmptyCanvas scripts a click in the corner of the layeredgraph drawing
// with this id seed, where a fitted drawing has its margin.
func clickEmptyCanvas(seed uint64) {
	var canvas widgethandle.WidgetHandle
	wis := c.NewWidgetIdStack()
	for range c.IdScope(wis.PrepareHighEntropy(seed)) {
		for range c.IdScope(wis.PrepareStr("keys")) {
			canvas = widgethandle.Make(wis.PrepareStr("canvas").Derive())
		}
	}
	sm := c.CurrentApplicationState.StateManager
	sm.ScriptCanvasCursor(canvas, c.CanvasCursorValue{})
	sm.ScriptPointer(c.PointerValue{X: 1, Y: 1, Valid: true})
	sm.ScriptResponse(canvas, c.ContainsPointerResponseFlags|c.PrimaryClickedResponseFlags)
}

func TestNetworkAClickOnEmptyCanvasClearsTheSelection(t *testing.T) {
	t.Cleanup(egui2test.Install())
	d := NewNetworkDriver(c.NewWidgetIdStack(), nil)
	er := netEdges(t, []string{"a", "b"}, []string{"b", "c"}, nil)
	t.Cleanup(er.Release)
	ec, reason := resolveNetworkEdges(er.Schema())
	require.Empty(t, reason)
	d.selectedID = "b"
	d.render(er, ec, nil, networkVerticesClaim{}, nil)
	require.NoError(t, d.layoutErr)
	require.Equal(t, "b", d.selectedID)

	em := &recordingEmitter{}
	clickEmptyCanvas(networkIDSalt + d.idSeed)
	d.render(er, ec, nil, networkVerticesClaim{}, em)
	require.Empty(t, d.selectedID)
	require.Contains(t, em.scalars, signalSelectionKey, "the queries reading it are told")
}

func TestFlowAClickOnEmptyCanvasClearsTheSelection(t *testing.T) {
	t.Cleanup(egui2test.Install())
	d := newFlowDriver(c.NewWidgetIdStack(), nil)
	d.ensure(splitNode{ID: "main", SQL: "SELECT a FROM t WHERE a > 0"})
	d.selectedID = "q:where"
	d.renderGraph(d.graph)
	require.NoError(t, d.layoutErr)
	require.Equal(t, "q:where", d.selectedID)
	clickEmptyCanvas(flowIDSalt + d.idSeed)
	d.renderGraph(d.graph)
	require.Empty(t, d.selectedID)
}

// The clusters are told apart by colour, which a receding remainder would mute.
func TestProjectionKeepsItsColoursUnderASelection(t *testing.T) {
	require.True(t, NewProjector(c.NewWidgetIdStack(), nil).view.Opts.NoSelectionFocus)
}
