package pipelineview

// Link is one edge seen from one of its ends: what a person asks of a stage
// or an endpoint is what it takes and what it gives.
type Link struct {
	// Edge is the edge's index in Layout.Edges.
	Edge int
	// Node is the other end's id and Label its drawn text.
	Node  string
	Label string
	// Via is the side port the edge uses, else the edge's own label; "" for
	// a plain spine edge.
	Via string
	// Kind and Volume are the edge's.
	Kind   EdgeKind
	Volume float64
}

// Links lists the edges arriving at a node and the ones leaving it, in
// layout order. A stage fed back into itself is in both.
func (inst *Layout) Links(id string) (in []Link, out []Link) {
	for i := range inst.Edges {
		e := &inst.Edges[i]
		if e.To.Key() == id {
			in = append(in, inst.link(i, e, e.From.Key()))
		}
		if e.From.Key() == id {
			out = append(out, inst.link(i, e, e.To.Key()))
		}
	}
	return
}

func (inst *Layout) link(i int, e *EdgeLayout, other string) (l Link) {
	return Link{Edge: i, Node: other, Label: inst.LabelOf(other), Via: e.Via(), Kind: e.Kind, Volume: e.Volume}
}

// Via names the side port an edge uses, else its label.
func (inst *EdgeLayout) Via() (s string) {
	switch {
	case inst.From.Port != "":
		return inst.From.Port
	case inst.To.Port != "":
		return inst.To.Port
	}
	return inst.Label
}

// LabelOf is the drawn text of a node, or the id itself for one the layout
// does not hold.
func (inst *Layout) LabelOf(id string) (label string) {
	for i := range inst.Nodes {
		if inst.Nodes[i].ID == id {
			return inst.Nodes[i].Label
		}
	}
	return id
}
