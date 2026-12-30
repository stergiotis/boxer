package view

import (
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
)

// recedeKeep is how much of its colour a mark keeps when a selection elsewhere
// makes it recede: enough to stay a landmark, too little to compete.
const recedeKeep = 0.3

// edgeOutWiden is what an edge that is brought out gains in width, in pixels.
const edgeOutWiden = 0.75

// emphasis is which nodes and edges stand out this frame. The edges of the node
// under the pointer are brought out and nothing recedes, since a drawing that
// dims with every move of the pointer flickers; a selection stays, so what has
// nothing to do with it recedes.
type emphasis struct {
	focus bool   // the rest recedes
	node  []bool // the selected node and those next to it
	edge  []bool // the hovered edge and those that meet the selected or hovered node
}

// newEmphasis resolves the emphasis for the selected node, "" for none, and the
// hovered node and edge, -1 for none.
func newEmphasis(lay *layeredgraph.Layout, selected string, hovered, hoveredEdge int) (em emphasis) {
	if selected == "" && hovered < 0 && hoveredEdge < 0 {
		return
	}
	hoveredID := ""
	if hovered >= 0 {
		hoveredID = lay.Nodes[hovered].ID
	}
	near := map[string]bool{}
	em.edge = make([]bool, len(lay.Edges))
	for i := range lay.Edges {
		e := &lay.Edges[i]
		em.edge[i] = i == hoveredEdge || (hovered >= 0 && (e.From == hoveredID || e.To == hoveredID))
		if selected != "" && (e.From == selected || e.To == selected) {
			// A selected node without an edge, or one the layout does not
			// have, singles nothing out.
			em.edge[i], em.focus, near[e.From], near[e.To] = true, true, true, true
		}
	}
	if em.focus {
		em.node = make([]bool, len(lay.Nodes))
		for i := range lay.Nodes {
			em.node[i] = near[lay.Nodes[i].ID] || i == hovered
		}
	}
	return
}

// edgeStroke is the colour and width edge i is painted with, given what the
// style or the host chose. A colour the host declared says something of its own
// and stays, except on the hovered edge.
func (em *emphasis) edgeStroke(i int, col color.Color, w float32, declared, hovered bool, st Style) (color.Color, float32) {
	switch {
	case em.edgeOut(i):
		if !declared || hovered {
			col = st.Highlight
		}
		return col, w + edgeOutWiden
	case em.quietEdge(i):
		return recede(col, st.Background), w
	}
	return col, w
}

func (em *emphasis) edgeOut(i int) bool   { return em.edge != nil && em.edge[i] }
func (em *emphasis) quietEdge(i int) bool { return em.focus && !em.edge[i] }
func (em *emphasis) quietNode(i int) bool { return em.focus && !em.node[i] }

// edgeInk is the colour of an edge's labels.
func (em *emphasis) edgeInk(i int, st Style) color.Color {
	if em.quietEdge(i) {
		return recede(st.EdgeText, st.Background)
	}
	return st.EdgeText
}

// receded is the style a receding node is painted in.
func (st Style) receded() Style {
	st.NodeStroke = recede(st.NodeStroke, st.Background)
	st.TitleFill = recede(st.TitleFill, st.Background)
	st.TitleText = recede(st.TitleText, st.Background)
	st.EdgeText = recede(st.EdgeText, st.Background)
	return st
}

// recede moves col most of the way to the canvas's background. It mixes rather
// than thins the colour, so that a receding node still covers the ends of its
// edges; over a background that is itself see-through there is nothing to mix
// with, and the colour is thinned. The unset colour stays unset.
func recede(col, bg color.Color) color.Color {
	if col == (color.Color{}) {
		return col
	}
	a, b := col.Literal(), bg.Literal()
	if b&0xff != 0xff {
		return color.Hex(a&^0xff | uint32(float32(a&0xff)*recedeKeep+0.5))
	}
	alpha := float32(a&0xff) / 255 * recedeKeep
	out := uint32(0xff)
	for shift := 8; shift <= 24; shift += 8 {
		x, y := float32(a>>shift&0xff), float32(b>>shift&0xff)
		out |= uint32(y+(x-y)*alpha+0.5) << shift
	}
	return color.Hex(out)
}
