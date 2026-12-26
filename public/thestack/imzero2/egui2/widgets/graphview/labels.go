package graphview

import (
	"math"
	"slices"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/legend"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// Node labels are placed, not just drawn (ADR-0224, update of 2026-12-12).
//
// A label is a fixed size on screen (§SD7) and a graph's nodes are not, so
// labels drawn where the nodes are run into each other as soon as the nodes
// are near. The labels go through the layout a plot's point labels use
// (pointlabel.Layout): each takes a free place beside its node — right of
// it, above, below, left — or a place a short way off, tied back by a dotted
// leader, and one with no place is left out until the view has room for it.
// Nodes are what a label may not cover, edges what it stays off while it
// can.
//
// The labels of edges are offered to the same layout after the nodes': an
// edge's label has a place of its own, beside the middle of its stroke on
// the side that faces up, and takes it unless something is there; then the
// other side of the stroke, then a place near the middle as a node's label
// would, and with no place it is left out as a node's is.
//
// What a graph adds to a plot is that its points move on their own. While
// the simulation is moving the nodes a label holds the place it has for as
// long as nothing is in it; every so often the layout takes a turn as for a
// still picture, which is when the labels without a place are tried and a
// label may move to a better one; and the frame the picture comes to rest
// is solved as a still one. Without that the labels at the margin would
// come and go with every pixel a node drifts.

// LabelParams tune where the labels of nodes go. The zero value places
// them.
type LabelParams struct {
	// Fixed paints every label centred above its node, whatever is there:
	// labels then overlap where nodes are near, and none is left out.
	Fixed bool
	// LeaderMax is how far from its node a label may be put, in screen
	// pixels, on a leader line. Default 30: a line in a graph reads as an
	// edge, so a leader stays short, and it is dotted. A negative value
	// keeps every label beside its node.
	LeaderMax float32
}

const (
	labelLeaderMax = 30
	// labelEdgeMax is the number of edges on the canvas past which labels
	// no longer keep off them: a picture with that many strokes has no
	// room between them to find.
	labelEdgeMax = 4000
	// labelOfferMax is the number of labels offered to the layout in one
	// frame, the first in priority; the rest wait for a view with fewer
	// nodes in it.
	labelOfferMax = 2000
	// labelCurveParts is the number of straight pieces a curved edge is
	// told to the layout in.
	labelCurveParts = 8
	// labelAdmitFrames is the number of frames between two tries for the
	// labels without a place, while the simulation moves the nodes.
	labelAdmitFrames = 30
	// labelZoomJump is the change in zoom between two solves past which
	// the picture is a new one and no place is carried over.
	labelZoomJump = 2.0
	// labelLeaderAlpha is the leader's opacity against the label's.
	labelLeaderAlpha = 0.7
	// labelBackingAlpha is the opacity of the backing under a label drawn
	// over whatever is there: a hovered or selected node's without a place.
	labelBackingAlpha = 0xD8
	// labelEdgeGapPx is the room between a stroke and the label placed
	// beside it: the layout's own padding and a pixel, so the stroke the
	// label belongs to is not what keeps it from its place.
	labelEdgeGapPx = 4
)

// labelState is what the view keeps of its node labels between frames.
type labelState struct {
	layout pointlabel.Layout
	// prio is every node slot in the order labels are offered: the nodes
	// that carry their label always, then the larger, then the declaration's
	// order. It is a function of the declaration, rebuilt when prioSig says
	// that changed.
	prio    []int32
	prioSig uint64
	// The frame's nodes on the canvas, in prio order: slot, centre, outer
	// radius.
	slot       []int32
	sx, sy, sr []float32
	order      []int32 // indexes into slot of the labels offered, as added
	wanted     int     // labels wanted by nodes on the canvas
	placed     []bool  // per node slot: its label has a place
	// The edge labels offered, as added after the nodes': the edge, the
	// middle of its stroke and the centre of the place of its own.
	eIdx               []int32
	emx, emy, ehx, ehy []float32
	eWanted            int    // labels wanted by edges on the canvas, as of the last solve
	ePlaced            []bool // per edge: its label has a place
	nEPlaced           int
	place              []pointlabel.Placement
	sig                uint64     // the geometry the last solve was for
	ident              uint64     // the labels it was for
	cam                [3]float32 // zoom and pan of the last frame
	valid              bool
	settled            bool // the layout is the one for the picture at rest
	afterSim           bool // the simulation moved the nodes since the last solve at rest
	frames             uint32
	solves             uint32 // solves so far, for the tests
	admitted           bool   // the last solve offered every label, not just the placed
	holding            bool   // the simulation is moving the nodes under a layout that is kept
	nPlaced            int
	stats              pointlabel.Stats
}

// labelsPlaced reports whether node labels go through the layout.
func (v *View) labelsPlaced() bool { return !v.Opts.Labels.Fixed }

// layoutLabels places the labels of the nodes that carry one always, or
// keeps the layout of the frame before where nothing has changed.
func (v *View) layoutLabels(w, h float32) {
	ls := &v.lab
	o := &v.Opts
	style := &v.style
	n := v.g.n()
	if cap(ls.placed) < n {
		ls.placed = make([]bool, n)
	}
	ls.placed = ls.placed[:n]
	v.labelPriority()

	ls.slot, ls.sx, ls.sy, ls.sr, ls.order = ls.slot[:0], ls.sx[:0], ls.sy[:0], ls.sr[:0], ls.order[:0]
	ls.wanted = 0
	sig, ident := uint64(labelSigSeed), uint64(labelSigSeed)
	ident = labelMix(ident, uint64(v.g.slotGen))
	ident = labelMix(ident, uint64(math.Float32bits(style.LabelFontSize)))
	for _, s := range ls.prio {
		i := int(s)
		sx, sy := v.cam.ToScreen(v.g.x[i], v.g.y[i])
		r := v.nodeOuterPx(i)
		if !onCanvas(sx, sy, r, w, h) {
			continue
		}
		k := int32(len(ls.slot))
		ls.slot = append(ls.slot, s)
		ls.sx, ls.sy, ls.sr = append(ls.sx, sx), append(ls.sy, sy), append(ls.sr, r)
		sig = labelMix(sig, uint64(uint32(roundPx(sx)))<<32|uint64(uint32(roundPx(sy))))
		sig = labelMix(sig, uint64(math.Float32bits(r)))
		lbl := v.g.label[i]
		if lbl == "" || !(o.LabelsAlways || v.g.labelAlways[i] || v.labelNear(i)) {
			continue
		}
		ls.wanted++
		if len(ls.order) < labelOfferMax {
			ls.order = append(ls.order, k)
			ident = labelMix(ident, uint64(s)<<32|uint64(len(lbl)))
			ident = labelMix(ident, hashText(lbl))
		}
	}
	// The labelled edges, by what their labels say: where they are follows
	// from the nodes, which the signature already holds.
	ne := len(v.g.eFrom)
	if cap(ls.ePlaced) < ne {
		ls.ePlaced = make([]bool, ne)
	}
	ls.ePlaced = ls.ePlaced[:ne]
	eLabels := 0
	if !o.HideEdges {
		for i, lbl := range v.g.eLabel {
			if lbl == "" {
				continue
			}
			if eLabels++; eLabels > labelOfferMax {
				break
			}
			ident = labelMix(ident, uint64(i)<<32|uint64(len(lbl)))
			ident = labelMix(ident, hashText(lbl))
		}
		ident = labelMix(ident, uint64(math.Float32bits(style.EdgeLabelFontSize)))
	}
	if ls.wanted == 0 && eLabels == 0 {
		ls.place, ls.valid, ls.nPlaced, ls.nEPlaced, ls.eWanted = nil, false, 0, 0, 0
		clear(ls.placed)
		clear(ls.ePlaced)
		return
	}
	sig = labelMix(sig, v.g.topoHash)
	sig = labelMix(sig, uint64(math.Float32bits(w))<<32|uint64(math.Float32bits(h)))
	if o.HideEdges {
		sig = labelMix(sig, 1)
	}
	lx0, ly0, lx1, ly1, legendIn := v.legendBox(w, h)
	if legendIn {
		sig = labelMix(sig, uint64(math.Float32bits(lx0))<<32|uint64(math.Float32bits(ly0)))
		sig = labelMix(sig, uint64(math.Float32bits(lx1))<<32|uint64(math.Float32bits(ly1)))
	}
	leaderMax := o.Labels.LeaderMax
	if leaderMax == 0 {
		leaderMax = labelLeaderMax
	}
	ident = labelMix(ident, uint64(math.Float32bits(leaderMax)))

	cam := [3]float32{v.cam.Zoom, v.cam.PanX, v.cam.PanY}
	camMoved := ls.valid && cam != ls.cam
	jumped := ls.valid && (cam[0] > ls.cam[0]*labelZoomJump || cam[0] < ls.cam[0]/labelZoomJump)
	ls.cam = cam
	// The simulation is moving the nodes: by more than it does at rest,
	// where a step still shifts them by less than its epsilon.
	sim := v.stepping && !v.IsSettled()
	moving := sim || v.drag.active || v.fitPending || camMoved || sig != ls.sig
	same := ls.valid && ident == ls.ident && !jumped
	if same && !moving && ls.settled {
		return
	}

	l := &ls.layout
	l.Opts.LeaderMax = leaderMax
	if !same {
		l.Forget()
		clear(ls.placed)
		clear(ls.ePlaced)
	}
	ls.holding = sim && same
	ls.frames++
	// A person zooming in is shown the labels the zoom makes room for at
	// once; a host's camera is a person's too.
	byHand := v.camByHand || (v.hosted && camMoved)
	ls.admitted = !(ls.holding && !byHand && ls.frames%labelAdmitFrames != 0)
	// Every so often, while the simulation is all that moves the picture,
	// the layout takes a turn as for a still one: a label goes back beside
	// its node where that has come free, and one without a place may take
	// the place of a label that has another to go to. Between the turns
	// every label holds. A settling can last long, and without the turns
	// the picture would keep the places it found while the nodes were
	// still in a heap.
	turn := ls.holding && ls.admitted && !byHand && !v.drag.active
	l.Hold = ls.holding && !turn
	switch {
	case turn:
		l.Hand = pointlabel.HandOff
	case moving:
		l.Hand = pointlabel.HandOn
	case !same || ls.afterSim:
		// A still picture with nothing to keep, or the one a simulation
		// came to rest in: labels may move to a better place.
		l.Hand = pointlabel.HandOff
	default:
		l.Hand = pointlabel.HandLetGo
	}
	ls.afterSim = moving && (sim || ls.afterSim)
	ls.settled = !moving
	ls.sig, ls.ident, ls.valid = sig, ident, true
	if !ls.admitted {
		// Only the labels that hold a place: one without waits its turn.
		kept := ls.order[:0]
		for _, k := range ls.order {
			if ls.placed[ls.slot[k]] {
				kept = append(kept, k)
			}
		}
		ls.order = kept
	}

	refX, refY := v.cam.ToScreen(0, 0)
	l.Begin(0, 0, w, h, refX, refY)
	for k := range ls.slot {
		l.Mark(ls.sx[k], ls.sy[k], ls.sr[k])
	}
	ls.eIdx, ls.emx, ls.emy, ls.ehx, ls.ehy = ls.eIdx[:0], ls.emx[:0], ls.emy[:0], ls.ehx[:0], ls.ehy[:0]
	ls.eWanted = 0
	if !o.HideEdges {
		v.labelEdges(l, w, h, labelOfferMax-len(ls.order))
	}
	if legendIn {
		l.Block(lx0, ly0, lx1, ly1)
	}
	lh := labelHeight(style.LabelFontSize)
	for _, k := range ls.order {
		s := ls.slot[k]
		l.Add(uint32(s), ls.sx[k], ls.sy[k], ls.sr[k], v.textWidth(v.g.label[s], style.LabelFontSize), lh)
	}
	// The edges' labels after the nodes', so a node is named first. Their
	// keys follow the nodes' slots.
	eh := labelHeight(style.EdgeLabelFontSize)
	for k, e := range ls.eIdx {
		ew := v.textWidth(v.g.eLabel[e], style.EdgeLabelFontSize)
		l.AddAt(uint32(n)+uint32(e), ls.emx[k], ls.emy[k], 0, ew, eh, ls.ehx[k], ls.ehy[k])
	}
	ls.place = l.Solve()
	ls.solves++
	ls.stats = l.Stats()
	ls.nPlaced, ls.nEPlaced = 0, 0
	clear(ls.placed)
	clear(ls.ePlaced)
	for i := range ls.place {
		if k := int(ls.place[i].Index); k < len(ls.order) {
			ls.placed[ls.slot[ls.order[k]]] = true
			ls.nPlaced++
		} else {
			ls.ePlaced[ls.eIdx[k-len(ls.order)]] = true
			ls.nEPlaced++
		}
	}
}

// labelPriority keeps prio in step with the declaration and the selection,
// whose neighbours come first: they are what it is there to show.
func (v *View) labelPriority() {
	ls := &v.lab
	n := v.g.n()
	sig := labelMix(labelSigSeed, uint64(v.g.slotGen)<<32|uint64(n))
	for i := range n {
		b := uint64(math.Float32bits(v.nodeRadius(i)))
		if v.g.labelAlways[i] {
			b |= 1 << 32
		}
		if v.labelNear(i) {
			b |= 1 << 33
		}
		sig = labelMix(sig, b)
	}
	if sig == ls.prioSig && len(ls.prio) == n {
		return
	}
	ls.prioSig = sig
	ls.prio = ls.prio[:0]
	for i := range n {
		ls.prio = append(ls.prio, int32(i))
	}
	slices.SortFunc(ls.prio, func(a, b int32) int {
		if na, nb := v.labelNear(int(a)), v.labelNear(int(b)); na != nb {
			if na {
				return -1
			}
			return 1
		}
		if la, lb := v.g.labelAlways[a], v.g.labelAlways[b]; la != lb {
			if la {
				return -1
			}
			return 1
		}
		if ra, rb := v.nodeRadius(int(a)), v.nodeRadius(int(b)); ra != rb {
			if ra > rb {
				return -1
			}
			return 1
		}
		return int(a - b)
	})
}

// labelEdges tells the layout the frame's edges, which a label stays off
// while it can, and collects the edges' own labels, up to room of them, for
// the layout to place after the nodes'. While the simulation holds the
// layout and this is not a frame that admits newcomers, only the edge
// labels that have a place are collected.
func (v *View) labelEdges(l *pointlabel.Layout, w, h float32, room int) {
	ls := &v.lab
	shown := 0
	for i := range v.g.eFrom {
		if v.edgeMayShow(i, w, h) {
			shown++
		}
	}
	strokes := shown <= labelEdgeMax
	size := v.style.EdgeLabelFontSize
	hh := labelHeight(size) / 2
	for i := range v.g.eFrom {
		lbl := v.g.eLabel[i]
		if !(strokes || lbl != "") || !v.edgeMayShow(i, w, h) {
			continue
		}
		geo := v.edgeGeometry(i)
		if geo.hidden {
			continue
		}
		if strokes {
			if geo.kind == edgeKindStraight {
				ex, ey := geo.x[3], geo.y[3]
				if geo.hasTip {
					ex, ey = geo.tipX, geo.tipY
				}
				l.Segment(geo.x[0], geo.y[0], ex, ey)
			} else {
				px, py := geo.x[0], geo.y[0]
				for k := 1; k <= labelCurveParts; k++ {
					qx, qy := bezierAt(geo.x, geo.y, float32(k)/labelCurveParts)
					l.Segment(px, py, qx, qy)
					px, py = qx, qy
				}
			}
		}
		if lbl == "" {
			continue
		}
		mx, my, hx, hy := edgeLabelBeside(geo, v.textWidth(lbl, size)/2, hh, labelEdgeGapPx)
		if !onCanvas(mx, my, 0, w, h) {
			continue
		}
		ls.eWanted++
		if len(ls.eIdx) >= room || (!ls.admitted && !ls.ePlaced[i]) {
			continue
		}
		ls.eIdx = append(ls.eIdx, int32(i))
		ls.emx, ls.emy = append(ls.emx, mx), append(ls.emy, my)
		ls.ehx, ls.ehy = append(ls.ehx, hx), append(ls.ehy, hy)
	}
}

// legendBox is the aura legend's box where the view paints it in its own
// canvas, from the rows of the frame before: this frame's are built after
// the paint.
func (v *View) legendBox(w, h float32) (x0, y0, x1, y1 float32, ok bool) {
	ap := v.Opts.Auras.withDefaults()
	if v.hosted || !ap.Enabled || ap.Legend != AuraLegendInside || len(v.legendItems) == 0 {
		return
	}
	x0, y0 = legendOrigin(v.legendItems, ap, w, h)
	lw, lh := legend.Measure(v.legendItems, ap.LegendStyle)
	return x0, y0, x0 + lw, y0 + lh, true
}

// paintPlacedLabels draws the labels the layout placed: every leader, then
// every text, so no leader runs over a label.
func (v *View) paintPlacedLabels() {
	ls := &v.lab
	style := &v.style
	nNode := len(ls.order)
	for i := range ls.place {
		pl := &ls.place[i]
		if pl.Leader < 2 {
			continue
		}
		// Dotted: a solid line from a node is an edge.
		if k := int(pl.Index); k < nNode {
			s := ls.slot[ls.order[k]]
			pl.PaintLeaderDotted(fade(style.LabelColor, labelLeaderAlpha*v.nodeOpacity(int(s))))
		} else {
			e := ls.eIdx[k-nNode]
			pl.PaintLeaderDotted(fade(style.EdgeLabelColor, labelLeaderAlpha*v.edgeOpacity(int(e))))
		}
	}
	for i := range ls.place {
		pl := &ls.place[i]
		if k := int(pl.Index); k < nNode {
			s := ls.slot[ls.order[k]]
			v.paintLabel(pl.X, pl.Y, pl.AnchorH, pl.AnchorV, v.g.label[s], style.LabelFontSize, fade(style.LabelColor, v.nodeOpacity(int(s))))
		} else {
			e := ls.eIdx[k-nNode]
			v.paintLabel(pl.X, pl.Y, pl.AnchorH, pl.AnchorV, v.g.eLabel[e], style.EdgeLabelFontSize, fade(style.EdgeLabelColor, v.edgeOpacity(int(e))))
		}
	}
}

// paintEdgeLabelOver draws an edge's label beside the middle of its stroke
// over whatever is there, on a backing: the label of a hovered or selected
// edge that has no place of its own.
func (v *View) paintEdgeLabelOver(geo edgeGeo, text string, col color.Color) {
	size := v.style.EdgeLabelFontSize
	hw, hh := v.textWidth(text, size)/2, labelHeight(size)/2
	_, _, x, y := edgeLabelBeside(geo, hw, hh, labelEdgeGapPx)
	if bg := v.style.Background; !isUnset(bg) {
		c.PaintRectFilled(x-hw-3, y-hh-1, x+hw+3, y+hh+1, 2, color.Hex(bg.Literal()&^0xff|labelBackingAlpha)).Send()
	}
	v.paintLabel(x, y, 1, 1, text, size, col)
}

// paintLabelOver draws a label centred above its node over whatever is
// there, on a backing: the label of a hovered or selected node that has no
// place of its own.
func (v *View) paintLabelOver(sx, sy, r float32, text string, col color.Color) {
	size := v.style.LabelFontSize
	hw := v.textWidth(text, size)/2 + 3
	y1 := sy - r - 2
	if bg := v.style.Background; !isUnset(bg) {
		c.PaintRectFilled(sx-hw, y1-labelHeight(size)-1, sx+hw, y1+1, 2, color.Hex(bg.Literal()&^0xff|labelBackingAlpha)).Send()
	}
	v.paintLabel(sx, y1, 1, 2, text, size, col)
}

// labelHeight is the height of a label's line of text.
func labelHeight(fontSize float32) float32 { return fontSize + 2 }

// textWidth is the width of a label in the face the view draws its text in
// (package textmetrics, ADR-0419).
func (v *View) textWidth(text string, size float32) float32 {
	if v.style.Monospace {
		return textmetrics.Width(text, textmetrics.Monospace(size))
	}
	return pointlabel.TextWidth(text, size)
}

func roundPx(f float32) int32 { return int32(math.Round(float64(f))) }

const labelSigSeed = 0x9E3779B97F4A7C15

func labelMix(h uint64, v uint64) uint64 {
	h ^= v + 0x9E3779B97F4A7C15 + h<<6 + h>>2
	return h
}

func hashText(s string) (h uint64) {
	h = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * 1099511628211
	}
	return
}
