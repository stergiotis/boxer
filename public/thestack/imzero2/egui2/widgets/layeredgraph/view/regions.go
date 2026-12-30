package view

import (
	"strings"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
)

// maxNamedNodes bounds the hit regions, one per node, that give the nodes their
// accessible names; each costs an interaction per frame, and a graph past this
// is not read node by node.
const maxNamedNodes = 300

// readableLabelPx is the size under which a node's label is repeated at the
// pointer, being there but too small to read.
const readableLabelPx = 9

// declareNames gives every node its label as its accessible name, or none of
// them in a graph of more than maxNamedNodes.
func declareNames(wis *c.WidgetIdStack, lay *layeredgraph.Layout, boxes []nodeBox) {
	if len(lay.Nodes) > maxNamedNodes {
		return
	}
	for range c.IdScope(wis.PrepareStr("regions")) {
		for i := range lay.Nodes {
			if name := nodeName(&lay.Nodes[i]); name != "" {
				declareRegion(wis.PrepareStr(lay.Nodes[i].ID), boxes[i], NodeRegion{Label: name})
			}
		}
	}
}

// declareTip shows tip at the pointer, or nothing where it is empty. Its region
// covers the canvas and comes last, so that it, and not a node's region, whose
// tooltip would repeat the name, is under the pointer.
func declareTip(wis *c.WidgetIdStack, w, h float32, tip string) {
	c.PaintHitRect(wis.PrepareStr("tip"), 0, 0, w, h).Tooltip(tip).Send()
}

// pointerTip is what the drawing cannot say by itself about the mark under the
// pointer: the name of a node whose label, laid out at fontPt unless the node
// has a size of its own, is too small to read at scale, and the two ends of an
// edge, which may lie anywhere.
func pointerTip(lay *layeredgraph.Layout, node, edge int, fontPt, scale float64) string {
	switch {
	case node >= 0:
		n := &lay.Nodes[node]
		if n.FontSize > 0 {
			fontPt = n.FontSize
		}
		if fontPt*scale < readableLabelPx {
			return nodeName(n)
		}
	case edge >= 0:
		e := &lay.Edges[edge]
		from, to := e.From, e.To
		for i := range lay.Nodes {
			n := &lay.Nodes[i]
			if n.ID == e.From && nodeName(n) != "" {
				from = nodeName(n)
			}
			if n.ID == e.To && nodeName(n) != "" {
				to = nodeName(n)
			}
		}
		join := " → "
		if e.Head == layeredgraph.EdgeHeadNone {
			join = " – "
		}
		tip := from + join + to
		if l := oneLine(e.Label); l != "" {
			tip += "\n" + l
		}
		return tip
	}
	return ""
}

// nodeName is a node's label on one line.
func nodeName(n *layeredgraph.NodeLayout) string { return oneLine(n.Label) }

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
