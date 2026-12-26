package graphview

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/spatialnav"
)

// The view is one stop of the Tab key, not one per node (ADR-0177 SD9), and
// gets the keyboard by Tab or by a click on a node. The keys are captured by a
// Frame around the canvas, which does not sense clicks, so the canvas keeps
// them. A hosted view has no keys: the focus is its host's.

// takesKeys says whether nodes can be clicked or selected, which is what the
// keys are for; a view that is only panned and zoomed is no Tab stop.
func (v *View) takesKeys() bool { return v.Opts.NodeClicking || v.Opts.NodeSelection }

func (v *View) keyMask() keycodes.Mask {
	return spatialnav.KeyMask(!v.Opts.NoZoomAndPan, len(v.selNodes)+len(v.selEdges) > 0)
}

func (v *View) setCursor(s int32) { v.cursor, v.cursorOk = v.g.ids[s], true }

// keySlot is the node the keyboard is on, or was on last, or -1.
func (v *View) keySlot() int32 {
	if s, ok := v.g.slot[v.cursor]; ok && v.cursorOk {
		return s
	}
	return -1
}

// cursorSlot is the node the keyboard's cursor is drawn on, or -1. After a click
// there is none until a key is pressed: the pointer shows where it is.
func (v *View) cursorSlot() int32 {
	if !v.focused || v.byClick {
		return -1
	}
	return v.keySlot()
}

// applyKeys reads the keys the Frame behind h captured since the last frame.
// The keyboard enters at the clicked node, a selected one, the one it was on
// last, or the one nearest the middle of the canvas.
func (v *View) applyKeys(h widgethandle.WidgetHandle, cw, ch float32) {
	sm := c.CurrentApplicationState.StateManager
	had := v.focused
	v.focused = v.takesKeys() && sm.GetResponse(h).HasFocus()
	if had && !v.focused {
		v.byClick = false
	}
	if !v.focused || v.g.n() == 0 {
		return
	}
	at := func(i int) (x, y float32, ok bool) { return v.g.x[i], v.g.y[i], !v.g.noPick[i] }
	s := v.keySlot()
	if s < 0 || (!had && !v.byClick && !v.nodeSelected(s)) {
		for id := range v.SelectedNodes() {
			if sel, ok := v.g.slot[id]; ok {
				s = sel
				break
			}
		}
	}
	if s < 0 {
		mx, my := v.cam.ToWorld(cw/2, ch/2)
		s = int32(spatialnav.Nearest(v.g.n(), at, mx, my))
	}
	if s < 0 {
		return // no node can be picked
	}
	v.setCursor(s)
	for _, k := range sm.GetCapturedKeys(h) {
		v.byClick = false
		switch k.Code {
		case keycodes.Home:
			v.FitNow()
		case keycodes.Escape:
			v.deselectAll()
		case keycodes.Space:
			v.clickNode(s)
		default:
			if to := int32(spatialnav.Next(v.g.n(), at, int(s), k.Code)); to != s {
				s = to
				v.setCursor(s)
				v.reveal(s, cw, ch)
			}
		}
	}
}

// reveal pans so that a node a zoom or a pan had put out of sight is in it.
func (v *View) reveal(s int32, cw, ch float32) {
	x, y := v.cam.ToScreen(v.g.x[s], v.g.y[s])
	r := v.nodeOuterPx(int(s))
	dx, dy := spatialnav.Reveal(x, r, cw), spatialnav.Reveal(y, r, ch)
	if v.Opts.NoZoomAndPan || (dx == 0 && dy == 0) {
		return
	}
	v.cam.Translate(dx, dy)
	v.fitPending = false
}
