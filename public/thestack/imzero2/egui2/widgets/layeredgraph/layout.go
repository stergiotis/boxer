// Package layeredgraph defines the engine-neutral seam for static, layered
// (hierarchical / Sugiyama) layout of directed flow graphs — state machines,
// DAGs, the leeway pipeline. It declares the graph a caller supplies and the
// positioned geometry an engine returns; concrete layout engines (e.g.
// ./goccyengine) live behind the Engine interface.
//
// This is option C from ADR-0069: layout runs host-side, only coordinates
// cross the FFI, and the imzero2 painter draws them. Keeping the contract
// here — independent of any layout backend — is what lets the backend be
// swapped without touching the widget, the FFI payload or the painter.
//
// Coordinates in the result are in the imzero2 painter's space: pixels (equal
// to Graphviz points, 1/72 inch), top-left origin, y increasing downward. The
// caller is free to fit/scale/translate them; nothing here assumes a viewport.
package layeredgraph

import (
	"context"
	"math"
	"strconv"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// NodeShape is the drawn boundary of a node, rendered by the imzero2 painter.
type NodeShape uint8

const (
	// NodeShapeBox is a (rounded) rectangle — the natural default for states
	// and boxes.
	NodeShapeBox NodeShape = iota
	// NodeShapeCircle is a circle.
	NodeShapeCircle
	// NodeShapeEllipse is an oval — Graphviz's natural node shape, which fits a
	// label more compactly than a circle.
	NodeShapeEllipse
	// NodeShapeDiamond is a rhombus with its corners at the middle of each
	// side of the box — the ER symbol for a relationship and the flowchart
	// one for a decision. Graphviz makes it about twice as wide as a box
	// around the same label, so a long name makes a large diamond.
	NodeShapeDiamond
)

// RankDir is the primary flow direction of the layered layout: the axis along
// which ranks (levels) are stacked.
type RankDir uint8

const (
	// RankDirTopBottom stacks ranks top→bottom (Graphviz "TB"), the default.
	RankDirTopBottom RankDir = iota
	// RankDirLeftRight stacks ranks left→right (Graphviz "LR").
	RankDirLeftRight
	// RankDirBottomTop stacks ranks bottom→top (Graphviz "BT").
	RankDirBottomTop
	// RankDirRightLeft stacks ranks right→left (Graphviz "RL").
	RankDirRightLeft
)

// Node is one vertex of the input graph. ID is caller-assigned, must be
// unique, and is echoed back on the matching NodeLayout so the caller can
// correlate geometry with its own model.
type Node struct {
	ID    string
	Label string // drawn text; empty means the ID is used
	Shape NodeShape
	// Weight is an optional ORDINAL quantity carried by this node, read the
	// same way as Edge.Weight: it orders and emphasises, and 0 means
	// *unknown* rather than *none* (ADR-0167 §SD1).
	//
	// Unlike an edge's, a node's weight DOES reach layout: it scales the font
	// its label is laid out at (LayoutOpts.NodeFontSize), and the engine then
	// fits the box to the scaled label as it always has. So a weighted graph
	// and its weightless twin do not lay out identically, and a caller that
	// caches layouts must key on the weights.
	Weight float64
	// Subtitle and Rows make the node a row node (see IsRowNode): a title
	// line — Label, with Subtitle beside it — above one row per entry of
	// Rows, as a record or a class with its fields is drawn. A row node
	// must be a NodeShapeBox, and its title, subtitle and rows are one line
	// each; the engine rejects anything else. Every line of a row node is
	// laid out at the node's one font size.
	Subtitle string
	Rows     []Row
	// Rank, when non-zero, pins the node to a layer instead of leaving the
	// layer to the engine. Nodes sharing a Rank share one layer, and an edge
	// from a pinned node to one with a higher Rank spans at least the
	// difference of the two — exactly that, unless an unpinned node on
	// another path between them needs more room. A connected graph whose
	// nodes are all pinned is therefore laid out on exactly its Ranks, up
	// to a shift: Ranks are relative, so only their differences count, and
	// two pinned parts of the graph that no edge joins are not placed
	// relative to each other unless they share a Rank. An edge from a higher
	// Rank to a lower one constrains nothing and is drawn running backwards.
	//
	// 0, the zero value, is the engine's own choice, so a graph that sets no
	// Rank lays out exactly as before.
	Rank int
}

// Row is one line of a row node: an ID the caller can correlate (unique
// within the node) and the text drawn.
type Row struct {
	ID   string
	Text string
}

// IsRowNode reports whether n is laid out as a row node: it has rows, or a
// subtitle. A title with neither is an ordinary box.
func (n Node) IsRowNode() bool {
	return len(n.Rows) > 0 || n.Subtitle != ""
}

// EdgeHead is the mark drawn where an edge meets its To node.
type EdgeHead uint8

const (
	// EdgeHeadSolid is a filled arrowhead — the default.
	EdgeHeadSolid EdgeHead = iota
	// EdgeHeadNone draws no head: the edge reads as undirected. It changes
	// how the edge is drawn, not how the graph is ranked; From still ranks
	// before To.
	EdgeHeadNone
	// EdgeHeadOpen is an unfilled triangle, as UML draws a realization or a
	// generalization.
	EdgeHeadOpen
)

// Edge is one directed arc. From and To reference Node.ID values. Several
// edges may join the same ordered (From, To) pair, a node to itself included;
// each is laid out, routed and drawn as an edge of its own.
type Edge struct {
	// ID is caller-assigned and unique among the model's edges; it is echoed
	// back on the matching EdgeLayout. Empty means the edge's index in
	// GraphModel.Edges, written in decimal (see EdgeIDs).
	ID       string
	From, To string
	Label    string
	// Head is the mark at the To end; the zero value is a solid arrowhead.
	Head EdgeHead
	// Dashed draws the edge's line dashed; its head stays solid-lined. What
	// a dash means is the caller's to decide.
	Dashed bool
	// HeadLabel and TailLabel are optional labels drawn near the To and the
	// From end, beside Label at the middle — the roles at a relation's ends.
	// The engine places them after layout without reserving room for them,
	// so on a dense graph they can overlap nodes and other labels.
	HeadLabel, TailLabel string
	// Weight is an optional ORDINAL quantity carried by this edge: it orders
	// and emphasises, and nothing here treats it as conserved or as comparable
	// across drawings (ADR-0167 §SD1). 0 means *unknown*, not *none* — a
	// renderer must not draw an unweighted edge as the thinnest one.
	//
	// The layout passes it through untouched: it does not influence rank
	// assignment, ordering or routing, so a weighted graph and its weightless
	// twin lay out identically. Rendering it is the view's business
	// (view.RenderOpts.EdgeWidth).
	Weight float64
}

// GraphModel is the directed graph to lay out.
type GraphModel struct {
	Nodes []Node
	Edges []Edge
}

// EdgeIDs resolves the ID of every edge in m, in model order: the edge's own
// ID, or its index in m.Edges written in decimal when that is empty. Two edges
// resolving to the same ID are an error, since an ID is how a caller tells
// parallel edges apart.
func EdgeIDs(m GraphModel) (ids []string, err error) {
	ids = make([]string, len(m.Edges))
	seen := make(map[string]int, len(m.Edges))
	for i := range m.Edges {
		id := m.Edges[i].ID
		if id == "" {
			id = strconv.Itoa(i)
		}
		if prev, dup := seen[id]; dup {
			err = eb.Build().Str("id", id).Int("edge", i).Int("previous", prev).Errorf("duplicate edge id")
			return
		}
		seen[id] = i
		ids[i] = id
	}
	return
}

// LayoutOpts tunes the layout. A zero value means "engine default" for each
// field, so the zero LayoutOpts is a sensible top-down layout.
type LayoutOpts struct {
	RankDir  RankDir
	RankSep  float64 // inches between adjacent ranks (levels); 0 = engine default
	NodeSep  float64 // inches between nodes within a rank;       0 = engine default
	FontSize float64 // points, used to size node labels;         0 = engine default
	// NodeFontSize maps a node's ordinal Weight to the font size its label is
	// laid out at, in points. Returning ok=false — or leaving this nil — keeps
	// FontSize, so an unweighted graph is laid out exactly as before.
	//
	// It is a caller-supplied mapping for the same reason the edge width is
	// (ADR-0167 §SD1/§SD3): only the caller knows what its numbers mean.
	// WeightFontSize is a ready-made one. It lives here rather than in the
	// view because a node's size has to be decided before layout runs, where
	// an edge's width is chosen when the edge is stroked.
	NodeFontSize func(weight float64) (pt float64, ok bool)
	// EdgeFontSize is the size, in points, edge labels — middle and end — are
	// painted at; 0 takes DefaultEdgeFontPt. The engine reserves room for a
	// middle label at this size, so two labels side by side (parallel edges)
	// do not overlap once painted, and reports the size as
	// Layout.EdgeFontSize for the renderer to paint at.
	EdgeFontSize float64
}

// DefaultEdgeFontPt is the edge-label size, in points, when
// LayoutOpts.EdgeFontSize is unset.
const DefaultEdgeFontPt = 11.0

// Magnitude font sizes, in points. The minimum is Graphviz's own default node
// font size, so the lightest carrying node looks like an ordinary one.
const (
	DefaultWeightMinPt = 14.0
	DefaultWeightMaxPt = 34.0
)

// WeightFontSize is a ready-made LayoutOpts.NodeFontSize: it maps each node's
// ordinal weight onto [minPt, maxPt] against the heaviest node in m. Pass 0
// for either bound to take the default above.
//
// The curve, the unknown-vs-none reading and the decline-everything case are
// the same three judgements view.WeightWidth makes, for the same reasons; see
// its doc comment. One difference is worth stating: a font size has a floor
// the eye imposes rather than the design imposes, so minPt is Graphviz's
// default rather than something smaller. Nodes below the mid-range therefore
// order less finely than edges do — they cannot shrink, only fail to grow.
func WeightFontSize(m GraphModel, minPt float64, maxPt float64) func(weight float64) (float64, bool) {
	if minPt <= 0 {
		minPt = DefaultWeightMinPt
	}
	if maxPt <= 0 {
		maxPt = DefaultWeightMaxPt
	}
	if maxPt < minPt {
		maxPt = minPt
	}
	maxV := 0.0
	for i := range m.Nodes {
		if v := m.Nodes[i].Weight; v > maxV {
			maxV = v
		}
	}
	return func(weight float64) (float64, bool) {
		if maxV <= 0 || weight <= 0 {
			return 0, false
		}
		t := math.Sqrt(math.Min(weight, maxV) / maxV)
		return minPt + (maxPt-minPt)*t, true
	}
}

// Point is a 2-D coordinate in the output space (see the package doc):
// pixels, top-left origin, y increasing downward.
type Point struct{ X, Y float64 }

// Rect is an axis-aligned rectangle in the output space, Min its top-left
// corner and Max its bottom-right.
type Rect struct{ Min, Max Point }

// RowLayout is a placed row of a row node: the input Row and the rectangle
// the engine laid it out in.
type RowLayout struct {
	ID   string
	Text string
	Rect Rect
}

// NodeLayout is a placed node. Center is the node centre; W and H are its full
// bounding-box width and height.
type NodeLayout struct {
	ID     string
	Label  string
	Shape  NodeShape
	Center Point
	W, H   float64
	// FontSize is the size this node's label was laid out at, in points, when
	// it differs from Layout.FontSize — i.e. when a weight scaled it. 0 means
	// the layout-wide size applies, which is the case for every node of an
	// unweighted graph. A renderer paints the label at this size when set, for
	// the same reason it honours Layout.FontSize: the box was fitted to it.
	FontSize float64
	// For a row node (see IsRowNode): Title is the rectangle of the title
	// line, which holds Label and Subtitle, and Rows the placed rows, in
	// input order, stacked below it inside the box. All three are zero for
	// any other node.
	Subtitle string
	Title    Rect
	Rows     []RowLayout
}

// IsRowNode reports whether n was laid out as a row node.
func (n NodeLayout) IsRowNode() bool {
	return n.Title != (Rect{})
}

// EdgeLayout is a routed edge. Points are the control points of the routed
// spline as Graphviz produces it: 1 + 3k points, i.e. a start point followed
// by groups of three defining successive cubic Bézier segments (so a painter
// emits one cubic per group of three after the first). ArrowHead, when
// non-nil, is the point the head arrow's tip lands on. LabelPos, when non-nil,
// is the anchor for Label.
type EdgeLayout struct {
	// ID is the edge's resolved ID (see EdgeIDs), and Index its position in
	// the input GraphModel.Edges.
	ID        string
	Index     int
	From, To  string
	Label     string
	Points    []Point
	ArrowHead *Point
	LabelPos  *Point
	// Head and Dashed are the input edge's notation, carried through for the
	// renderer. An EdgeHeadNone edge has no ArrowHead.
	Head   EdgeHead
	Dashed bool
	// HeadLabel and TailLabel are the input edge's end labels; HeadLabelPos
	// and TailLabelPos, when non-nil, are their anchors (label centres).
	HeadLabel, TailLabel       string
	HeadLabelPos, TailLabelPos *Point
	// Weight is the input Edge.Weight, carried through untouched so a renderer
	// can map it without holding the input model alongside the layout.
	Weight float64
}

// Layout is the positioned result. Width and Height are the overall bounding
// box; every coordinate produced falls within [0,Width] × [0,Height]. Edges
// holds one EdgeLayout per input edge, in model order.
type Layout struct {
	Nodes  []NodeLayout
	Edges  []EdgeLayout
	Width  float64
	Height float64
	// RankDir is the direction the ranks follow each other in.
	RankDir RankDir
	// FontSize is the node-label font size (points) the engine sized the boxes
	// to fit. A renderer should paint node labels at this size (before its own
	// fit scale) so the text matches the boxes — this is what keeps the layout
	// font and the render font from drifting apart. 0 means the engine reported
	// none (e.g. a hand-built Layout); a renderer then falls back to its style.
	FontSize float64
	// EdgeFontSize is the edge-label font size (points) the engine reserved
	// room for, for the same reason and with the same 0. A renderer paints
	// middle and end labels at it.
	EdgeFontSize float64
}

// Engine computes a static layered layout for a GraphModel. Implementations
// are not required to be safe for concurrent use — callers serialise (the
// imzero2 render loop is single-threaded). ctx bounds the call (engines may
// run a WebAssembly runtime under the hood). See ADR-0069 for the rationale
// behind this seam.
type Engine interface {
	Layout(ctx context.Context, model GraphModel, opts LayoutOpts) (*Layout, error)
}
