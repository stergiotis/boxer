package graphview

import (
	"strings"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// maxNamedNodes bounds the hit regions, one per node, that give the nodes their
// accessible names; each costs an interaction per frame, and a graph past this
// is not read node by node.
const maxNamedNodes = 300

// declareRegions gives the labelled nodes their accessible names and the hovered
// edge its tooltip. The tooltip's region covers the canvas and comes last, so
// that it, and not a node's region, whose tooltip would repeat the label, is
// under the pointer; with no text it shows nothing.
func (v *View) declareRegions(w, h float32) {
	if v.g.n() <= maxNamedNodes {
		for range c.IdScope(v.ids.PrepareStr("graphview-names")) {
			for i, id := range v.g.ids {
				name := oneLine(v.g.label[i])
				sx, sy := v.cam.ToScreen(v.g.x[i], v.g.y[i])
				r := max(v.nodeOuterPx(i), pickMinPx)
				if name == "" || v.g.noPick[i] || !onCanvas(sx, sy, r, w, h) {
					continue
				}
				c.PaintHitCircle(v.ids.PrepareHighEntropy(id), sx, sy, r).Label(name).Send()
			}
		}
	}
	c.PaintHitRect(v.ids.PrepareStr("graphview-tip"), 0, 0, w, h).Tooltip(v.edgeTip()).Send()
}

// edgeTip names the two ends of the hovered edge, or is empty.
func (v *View) edgeTip() string {
	e := v.hoveredEdge
	if e < 0 || v.drag.active || int(e) >= len(v.g.eFrom) {
		return ""
	}
	from, to := oneLine(v.g.label[v.g.eFrom[e]]), oneLine(v.g.label[v.g.eTo[e]])
	if from == "" || to == "" {
		return ""
	}
	if v.Opts.Undirected {
		return from + " – " + to
	}
	return from + " → " + to
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
