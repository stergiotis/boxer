package graphview

import "math"

// Emphasis: what stands out this frame. The edges of the node under the
// pointer, or under the keyboard's cursor, are brought out and nothing
// recedes, since a picture that dims with every move of the pointer flickers.
// A selection stays, so what has nothing to do with it recedes: every node
// that is neither selected nor next to a selected one, and every edge that
// meets none (Options.NoSelectionFocus turns that off).

// recedeOpacity is what a receding node or edge keeps of its opacity: enough
// to stay a landmark, too little to compete.
const recedeOpacity = 0.25

// emphMaxEdges bounds the edges brought out for one node, each being a shape
// of its own over the batches.
const emphMaxEdges = 500

// emphMaxLabels is up to how many neighbours of the selection are labelled
// whatever Options.LabelsAlways says.
const emphMaxLabels = 40

// edgeOutWiden is what an edge that is brought out gains in width, in pixels.
const edgeOutWiden = 0.75

const (
	edgeOutNone     = uint8(iota)
	edgeOutSelected // meets a selected node
	edgeOutHovered  // meets the node under the pointer or the keyboard
)

type emphasis struct {
	focus bool    // the rest recedes
	near  []bool  // per node: selected or next to a selected node
	nNear int     // how many
	out   []uint8 // per edge
	any   bool    // some edge is brought out
}

// updateEmphasis resolves the emphasis for the frame's selection and hover.
func (v *View) updateEmphasis() {
	em, g := &v.em, &v.g
	em.focus, em.any, em.nNear = false, false, 0
	hov := v.hoverSlot()
	if len(v.selNodes) == 0 && hov < 0 {
		return
	}
	em.near = growTo(em.near, g.n())
	clear(em.near)
	em.out = growTo(em.out, len(g.eFrom))
	clear(em.out)
	bringOut := func(s int32, how uint8) {
		lo, hi := g.adjStart[s], g.adjStart[s+1]
		if hi-lo > emphMaxEdges {
			return
		}
		for _, e := range g.adjEdge[lo:hi] {
			if g.eOpacity[e] > 0 {
				em.out[e], em.any = how, true
			}
		}
	}
	mark := func(s int32) {
		if !em.near[s] {
			em.near[s] = true
			em.nNear++
		}
	}
	for id := range v.selNodes {
		s, ok := g.slot[id]
		if !ok {
			continue
		}
		mark(s)
		for k := g.adjStart[s]; k < g.adjStart[s+1]; k++ {
			if g.eOpacity[g.adjEdge[k]] <= 0 {
				continue // declared, but not drawn
			}
			mark(g.adjList[k])
			// A selected node without an edge singles nothing out.
			em.focus = !v.Opts.NoSelectionFocus
		}
		bringOut(s, edgeOutSelected)
	}
	if hov >= 0 && !v.nodeSelected(hov) {
		bringOut(hov, edgeOutHovered)
	}
}

// hoverSlot is the node the pointer is on, or the one the keyboard is on, or -1.
func (v *View) hoverSlot() int32 {
	if v.hoveredOk {
		if s, ok := v.g.slot[v.hoveredId]; ok {
			return s
		}
	}
	return v.cursorSlot()
}

func (v *View) edgeOut(i int) uint8 {
	if !v.em.any {
		return edgeOutNone
	}
	return v.em.out[i]
}

// labelNear says that node i carries its label for being next to the selection.
func (v *View) labelNear(i int) bool {
	return v.em.focus && v.em.nNear <= emphMaxLabels && v.em.near[i]
}

// nodeOpacity is the node's declared opacity, less where it recedes.
func (v *View) nodeOpacity(i int) float32 {
	op := v.g.opacity[i]
	if v.em.focus && !v.em.near[i] && int32(i) != v.hoverSlot() {
		op *= recedeOpacity
	}
	return op
}

// edgeOpacity is nodeOpacity for an edge.
func (v *View) edgeOpacity(i int) float32 {
	op := v.g.eOpacity[i]
	if v.em.focus && v.em.out[i] == edgeOutNone && int32(i) != v.hoveredEdge &&
		!v.nodeSelected(v.g.eFrom[i]) && !v.nodeSelected(v.g.eTo[i]) && !v.edgeSelected(i) {
		op *= recedeOpacity
	}
	return op
}

func (v *View) nodeSelected(s int32) bool {
	_, sel := v.selNodes[v.g.ids[s]]
	return sel
}

func (v *View) edgeSelected(i int) bool {
	_, sel := v.selEdges[v.g.edgeRef(int32(i))]
	return sel
}

// markZoom is the scale the marks — discs, arrow heads, edge strokes — are
// drawn at, resolved before the paint (markZoomAt).
func (v *View) markZoom() float32 {
	if v.markZ > 0 {
		return v.markZ
	}
	return v.cam.Zoom
}

// markZoomAt is the scale of the marks at camera zoom z: z itself, held up
// where the fit of a wide graph would make specks of the discs. The scale is
// held rather than the size, so that discs that carry a value stay in
// proportion, and by the room a node has, so that a graph of thousands is still
// dots and one zoomed out from shrinks. A hosted view keeps the camera's scale:
// its host sized the radii against it (ADR-0228 §SD3a).
func (v *View) markZoomAt(z float32) float32 {
	minX, minY, maxX, maxY, ok := v.g.bounds(v.style.NodeRadius)
	if v.hosted || !ok || v.style.NodeRadius <= 0 || v.lastW <= 0 || v.lastH <= 0 {
		return z
	}
	share := min(max((maxX-minX)*z/v.lastW, (maxY-minY)*z/v.lastH), 1)
	room := share * float32(math.Sqrt(float64(v.lastW)*float64(v.lastH)/float64(v.g.n())))
	return max(z, min(room*markRoomShare, markRadiusPx)/v.style.NodeRadius)
}

const (
	// markRoomShare is the radius of the default disc as a share of the
	// distance between nodes spread evenly over the canvas.
	markRoomShare = 0.05
	// markRadiusPx is the radius the default disc is held at where there is
	// room for it.
	markRadiusPx = 5
)
