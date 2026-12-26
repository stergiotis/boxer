package view

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/spatialnav"
)

// The drawing is one stop of the Tab key, not one per node (ADR-0177 SD9), and
// gets the keyboard by Tab or by a click on a node. The keys are captured by a
// Frame around the canvas, which does not sense clicks, so the canvas keeps
// them.

// keyInput is what the keyboard did since the last frame.
type keyInput struct {
	cursor  int  // the node the keyboard is on, -1 for none or without the keyboard
	shown   bool // the cursor is drawn: not after a click, which has the pointer there
	moved   bool
	clicked string
	cleared bool
}

// applyKeys reads the keys the Frame frameID captured and moves the cursor.
// The keyboard enters at the clicked node, the selected one, the one it was on
// last, or the first.
func (vs *ViewState) applyKeys(frameID uint64, lay *layeredgraph.Layout, selected string) (ki keyInput) {
	sm := c.CurrentApplicationState.StateManager
	h := widgethandle.Make(frameID)
	ki.cursor = -1
	had := vs.focused
	vs.focused = sm.GetResponse(h).HasFocus()
	if had && !vs.focused {
		vs.byClick = false
	}
	if !vs.focused || len(lay.Nodes) == 0 {
		return
	}
	last, sel := -1, -1
	for i := range lay.Nodes {
		if lay.Nodes[i].ID == vs.cursor {
			last = i
		}
		if lay.Nodes[i].ID == selected {
			sel = i
		}
	}
	ki.cursor = last
	if (!had && !vs.byClick && sel >= 0) || last < 0 {
		ki.cursor = max(sel, 0)
	}
	at := func(i int) (x, y float32, ok bool) {
		p := lay.Nodes[i].Center
		return float32(p.X), float32(p.Y), true
	}
	for _, k := range sm.GetCapturedKeys(h) {
		vs.byClick = false
		switch k.Code {
		case keycodes.Home:
			vs.showAll()
		case keycodes.Escape:
			ki.cleared = selected != ""
		case keycodes.Space:
			ki.clicked = lay.Nodes[ki.cursor].ID
		default:
			to := spatialnav.Next(len(lay.Nodes), at, ki.cursor, k.Code)
			ki.moved = ki.moved || to != ki.cursor
			ki.cursor = to
		}
	}
	vs.cursor, ki.shown = lay.Nodes[ki.cursor].ID, !vs.byClick
	return
}
