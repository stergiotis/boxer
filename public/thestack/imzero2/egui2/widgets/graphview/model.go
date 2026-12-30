package graphview

import (
	"fmt"
	"math"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// LayoutE selects the node-placement algorithm. The first four values
// keep the numbering of the retired egui_graphs `Graph` binding's layout
// enum; LayoutRadial is graphview's own (ADR-0225 §SD6).
type LayoutE uint8

const (
	LayoutRandom          LayoutE = 0
	LayoutForceDirected   LayoutE = 1 // Fruchterman–Reingold
	LayoutForceDirectedCG LayoutE = 2 // Fruchterman–Reingold plus centre gravity
	LayoutHierarchical    LayoutE = 3
	LayoutRadial          LayoutE = 4 // rings by hop distance from RadialParams.Centers
)

// IsAnimated reports whether the layout advances every frame.
func (inst LayoutE) IsAnimated() bool {
	return inst == LayoutForceDirected || inst == LayoutForceDirectedCG
}

// OrientationE is the growth direction of the hierarchical layout.
type OrientationE uint8

const (
	OrientationTopDown   OrientationE = 0
	OrientationLeftRight OrientationE = 1
)

// EventKindE discriminates [Event]. The numbering is the `Graph` binding's
// GraphEventKindE so a migrating consumer's switch keeps its cases.
type EventKindE uint8

const (
	EventKindNodeClick       EventKindE = 1
	EventKindNodeDoubleClick EventKindE = 2
	EventKindNodeSelect      EventKindE = 3
	EventKindNodeDeselect    EventKindE = 4
	EventKindNodeDragStart   EventKindE = 5
	EventKindNodeDragEnd     EventKindE = 6
	EventKindNodeHoverEnter  EventKindE = 7
	EventKindNodeHoverLeave  EventKindE = 8
	EventKindEdgeClick       EventKindE = 9
	EventKindEdgeSelect      EventKindE = 10
	EventKindEdgeDeselect    EventKindE = 11
	// EventKindAuraToggle is a legend click that hid or showed an aura
	// (ADR-0224 §SD11); Event.Aura names it. Not a binding kind.
	EventKindAuraToggle EventKindE = 12
	// The kinds below are graphview's own (ADR-0224 §SD12), past the
	// binding's numbering. A secondary click is the right button or a long
	// touch. The background kinds fire for a click on empty canvas and
	// carry the world position of the click in X and Y.
	EventKindNodeSecondaryClick       EventKindE = 13
	EventKindEdgeSecondaryClick       EventKindE = 14
	EventKindEdgeDoubleClick          EventKindE = 15
	EventKindEdgeHoverEnter           EventKindE = 16
	EventKindEdgeHoverLeave           EventKindE = 17
	EventKindBackgroundClick          EventKindE = 18
	EventKindBackgroundDoubleClick    EventKindE = 19
	EventKindBackgroundSecondaryClick EventKindE = 20
)

// IsNode reports whether the kind refers to a node.
func (inst EventKindE) IsNode() bool {
	return (inst >= EventKindNodeClick && inst <= EventKindNodeHoverLeave) || inst == EventKindNodeSecondaryClick
}

// IsEdge reports whether the kind refers to an edge.
func (inst EventKindE) IsEdge() bool {
	return (inst >= EventKindEdgeClick && inst <= EventKindEdgeDeselect) ||
		(inst >= EventKindEdgeSecondaryClick && inst <= EventKindEdgeHoverLeave)
}

// IsBackground reports whether the kind is a click on empty canvas.
func (inst EventKindE) IsBackground() bool {
	return inst >= EventKindBackgroundClick && inst <= EventKindBackgroundSecondaryClick
}

// String names the kind as the binding's demo did, for logs and readouts.
func (inst EventKindE) String() string {
	switch inst {
	case EventKindNodeClick:
		return "NodeClick"
	case EventKindNodeDoubleClick:
		return "NodeDoubleClick"
	case EventKindNodeSelect:
		return "NodeSelect"
	case EventKindNodeDeselect:
		return "NodeDeselect"
	case EventKindNodeDragStart:
		return "NodeDragStart"
	case EventKindNodeDragEnd:
		return "NodeDragEnd"
	case EventKindNodeHoverEnter:
		return "NodeHoverEnter"
	case EventKindNodeHoverLeave:
		return "NodeHoverLeave"
	case EventKindEdgeClick:
		return "EdgeClick"
	case EventKindEdgeSelect:
		return "EdgeSelect"
	case EventKindEdgeDeselect:
		return "EdgeDeselect"
	case EventKindAuraToggle:
		return "AuraToggle"
	case EventKindNodeSecondaryClick:
		return "NodeSecondaryClick"
	case EventKindEdgeSecondaryClick:
		return "EdgeSecondaryClick"
	case EventKindEdgeDoubleClick:
		return "EdgeDoubleClick"
	case EventKindEdgeHoverEnter:
		return "EdgeHoverEnter"
	case EventKindEdgeHoverLeave:
		return "EdgeHoverLeave"
	case EventKindBackgroundClick:
		return "BackgroundClick"
	case EventKindBackgroundDoubleClick:
		return "BackgroundDoubleClick"
	case EventKindBackgroundSecondaryClick:
		return "BackgroundSecondaryClick"
	}
	return fmt.Sprintf("EventKind(%d)", uint8(inst))
}

// Event is one interaction reported by [View.Events] (ADR-0224 §SD5). Node
// carries the node id for node kinds, with X and Y the node's world position
// at the event — on NodeDragEnd, where the user left it; From, To and Edge
// carry the edge for edge kinds, Edge being the EdgeSpec.Id or 0; X and Y
// carry the world position of a background click; Aura carries the aura id
// of an AuraToggle. The fields of the other kinds are zero, as are X and Y
// on a HoverLeave for a node the declaration has since dropped.
type Event struct {
	Kind EventKindE
	Node uint64
	X, Y float32
	From uint64
	To   uint64
	Edge uint64
	Aura string
}

// EdgeRef names one edge: its endpoints and its EdgeSpec.Id, 0 when the
// declaration gave none. Parallel edges of one ordered pair share a ref —
// and so hover and select together — unless they carry distinct ids.
type EdgeRef struct {
	From uint64
	To   uint64
	Id   uint64
}

// NodeSpec is one node of the frame's declaration, the row form. A zero
// Color or Radius takes the style default; zero is the unset value of every
// numeric field here, so a declared zero has no spelling in this form. The
// columnar form, [NodeColumns], has one — NaN is unset there and a zero is a
// zero (ADR-0232 §SD4) — and the two forms reconcile to the same retained
// state.
type NodeSpec struct {
	Id     uint64
	Label  string
	Color  color.Color
	Radius float32 // world units
	Donut  Donut   // a ring of proportional slices around the node; zero draws none
	// Pinned fixes the node at (PinX, PinY) in world units (ADR-0224 §SD10):
	// the layout leaves it there and a drag reports where the user took it
	// without moving the pin — the caller decides whether to follow.
	Pinned     bool
	PinX, PinY float32
	// Auras names the aura groups the node belongs to (ADR-0224 §SD11);
	// nodes sharing an id are drawn over one blob when Options.Auras is
	// enabled. The slice is read during Render and not retained.
	Auras []string
	// Opacity fades the node's own paint — fill, stroke, donut and label —
	// to this fraction of its declared alpha (ADR-0224 §SD14). Zero, the
	// unset value, and anything at or above 1 paint it as declared. The
	// widget's own state paint, the pin, selection and hover rings, keeps
	// full strength so a dimmed node still shows what it is doing. There is
	// no spelling for fully transparent: a node that should not be seen is
	// one the declaration leaves out.
	Opacity float32
	// NoPick lets the pointer pass through the node: no hover, no click, no
	// drag, and no rectangle selection (ADR-0224 §SD14). It says nothing
	// about how the node looks, and SelectNode still selects it — the caller
	// asked. Set it with Opacity for the dimmed-and-inert pair, or alone for
	// a node that is scaffolding rather than content.
	NoPick bool
	// Pull draws the node toward a place in the force layout without holding
	// it there (ADR-0224 §SD16); the zero value pulls nothing.
	Pull Pull
	// LabelAlways paints this node's label whatever the hover and selection
	// state — the per-node form of Options.LabelsAlways, for the few nodes
	// that should stay named when a caller's label budget silences the rest
	// (ADR-0232 §SD5).
	LabelAlways bool
}

// Pull is a soft pin: a target the force step draws a node toward, with a
// strength per axis (ADR-0224 §SD16). It is the same term ForceParams'
// CenterGravity applies to every node at the canvas centre, made per node and
// per axis — `displacement += (target − position) · strength`, before the
// step's Dt, Damping and MaxStep — so a strength reads on the same scale as
// CenterGravity's 0.3 rather than on a new one.
//
// A zero strength on an axis pulls nothing there, which is the point of
// having two: pulling on X alone holds a node near a column and leaves the
// layout free to settle it vertically, which is how a level is expressed
// without making it a placement. The pull is a spring, not a pin: the node
// rests where the pull balances the other forces, near the target rather than
// on it. For exactly at, declare NodeSpec.Pinned, which the force step skips
// altogether — a pinned or dragged node ignores its Pull.
//
// The static layouts ignore it, as they ignore every other force parameter.
type Pull struct {
	X, Y                 float32 // target, in world units
	StrengthX, StrengthY float32 // 0 pulls nothing on that axis
}

// IsZero reports whether the pull draws nothing.
func (inst Pull) IsZero() bool { return inst.StrengthX == 0 && inst.StrengthY == 0 }

// EdgeSpec is one directed edge of the frame's declaration. Parallel edges
// between the same ordered pair are drawn as curves of increasing bulge; a
// From == To edge is a self-loop. A zero Color or Width takes the style
// default.
//
// Id is optional and tells parallel edges apart in events, hover and
// selection (ADR-0224 §SD13); it need only be unique among the edges of one
// ordered pair. Length scales the force layout's ideal length for this edge
// and Strength its pull, both multipliers with 1 (or 0) meaning the default;
// neither affects the static layouts.
type EdgeSpec struct {
	From     uint64
	To       uint64
	Id       uint64
	Label    string
	Color    color.Color
	Width    float32 // screen pixels
	Length   float32
	Strength float32
	// Opacity fades the edge's line, arrow head and label to this fraction
	// of their declared alpha, under the same rule as NodeSpec.Opacity: zero
	// is unset, and a selected or hovered edge paints at full strength
	// (ADR-0224 §SD14).
	Opacity float32
	// NoPick lets the pointer pass through the edge (ADR-0224 §SD14).
	NoPick bool
}

// ForceParams tunes the Fruchterman–Reingold step. Zero fields take the
// defaults below, which are egui_graphs' — a consumer's tuned values keep
// their meaning. Paused freezes the simulation without discarding it; the
// zero value runs.
type ForceParams struct {
	// Model selects the force law (ADR-0230 §SD2); the zero value is the
	// Fruchterman–Reingold step the widget shipped with.
	Model ForceModelE
	// Exaggeration multiplies the attraction under ForceModelNeighborEmbedding
	// — the attraction–repulsion ratio of Böhm, Berens & Kobak (2022): about 1
	// draws t-SNE, about 4 UMAP, about 30 ForceAtlas2. Default 1. Ignored by
	// ForceModelFR, whose CAttract and CRepulse play the part.
	Exaggeration float32
	// ExaggerationStart and ExaggerationSteps anneal the exaggeration from
	// Start down to Exaggeration, geometrically, over the first Steps steps
	// after a reset — early exaggeration read as a schedule. Either at zero
	// means no schedule. The layout does not report settled while the
	// schedule runs.
	ExaggerationStart float32
	ExaggerationSteps uint32
	Dt                float32 // integration step, default 0.05
	Damping           float32 // velocity damping, default 0.3
	Epsilon           float32 // settle threshold on the average displacement, default 1e-3
	MaxStep           float32 // per-node displacement clamp in world units, default 10
	KScale            float32 // scales the ideal edge length k = sqrt(area/n), default 1
	CAttract          float32 // attraction strength, default 1
	CRepulse          float32 // repulsion strength, default 1
	CenterGravity     float32 // pull toward the canvas centre, LayoutForceDirectedCG only, default 0.3
	// Theta is the Barnes–Hut opening angle used above a few hundred nodes:
	// smaller is closer to the exact sum and slower. Default 0.9.
	Theta float32
	// Exact forces the O(n²) pair sum at any size — for comparison and
	// tests, not for graphs a user waits on.
	Exact  bool
	Paused bool
	// PauseOnSettle stops stepping once the average displacement is at or
	// under Epsilon, and resumes when something moves it: a topology
	// change, a changed pull or edge length or strength, a drag, a pin or
	// position set, FastForward, ResetLayout or a change of these
	// parameters. Saves the per-frame step on a graph that
	// has come to rest.
	PauseOnSettle bool
}

func (inst ForceParams) withDefaults() ForceParams {
	def := func(v *float32, d float32) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&inst.Dt, 0.05)
	def(&inst.Damping, 0.3)
	def(&inst.Epsilon, 1e-3)
	def(&inst.MaxStep, 10)
	def(&inst.KScale, 1)
	def(&inst.CAttract, 1)
	def(&inst.CRepulse, 1)
	def(&inst.CenterGravity, 0.3)
	def(&inst.Theta, defaultTheta)
	def(&inst.Exaggeration, 1)
	return inst
}

// ForceModelE selects the force law of the force-directed layouts
// (ADR-0230 §SD2). Both share the integrator, the Barnes–Hut tree, the pins
// and the settle logic; only the kernel differs.
type ForceModelE uint8

const (
	// ForceModelFR is Fruchterman–Reingold: attraction d²/k along edges,
	// repulsion k²/d between all pairs, k the ideal edge length (ADR-0224
	// §SD2, §SD6).
	ForceModelFR ForceModelE = 0
	// ForceModelNeighborEmbedding is the t-SNE kernel: attraction
	// Strength·q along edges, repulsion q²/Z between all pairs, with
	// q = 1/(1 + (d/k)²) and Z the sum of q over all pairs, the attraction
	// scaled by Exaggeration. Edge strengths are normalised to sum to one,
	// so a neighbour graph's membership weights are its affinities. A graph
	// laid out under it is a neighbour embedding of its topology; with the
	// neighbour graph of a feature matrix it is UMAP, t-SNE or ForceAtlas2
	// by the value of Exaggeration.
	ForceModelNeighborEmbedding ForceModelE = 1
)

// HierParams tunes the hierarchical layout. RowDist steps between levels
// and ColDist between siblings, both in world units; zero takes 50. A
// change re-runs the layout on the next Render.
type HierParams struct {
	RowDist      float32
	ColDist      float32
	CenterParent bool // place a parent over the span of its children (the crate declared but never applied this)
	Orientation  OrientationE
}

func (inst HierParams) withDefaults() HierParams {
	if inst.RowDist <= 0 {
		inst.RowDist = 50
	}
	if inst.ColDist <= 0 {
		inst.ColDist = 50
	}
	return inst
}

// Options configures a [View]. The zero value is a random layout with
// dragging, hover, pan and zoom on, no selection, and the default style —
// the `Graph` binding's defaults. Fields are read every frame, so a caller
// may change them between renders.
type Options struct {
	Layout LayoutE
	Force  ForceParams
	Hier   HierParams
	Radial RadialParams

	NoDragging   bool // a drag on a node is a background drag: a pan, or nothing under NoZoomAndPan
	NoHover      bool // no hover highlight or hover events
	NoZoomAndPan bool // wheel and background drag are inert
	// WheelScrollsPane leaves the plain mouse wheel to a surrounding scroll
	// pane instead of panning the graph; Ctrl+wheel / pinch zoom and
	// background dragging still work unless NoZoomAndPan is also set.
	WheelScrollsPane bool
	// NodeClicking emits node click and double-click events, NodeSelection
	// makes a node click toggle the selection. Either makes an unhosted view a
	// Tab stop that takes the arrows, Space, Home and, with a selection, Escape.
	NodeClicking       bool
	NodeSelection      bool
	NodeSelectionMulti bool // selection accumulates instead of replacing
	EdgeClicking       bool
	EdgeSelection      bool
	EdgeSelectionMulti bool
	// BackgroundClicking emits the Background* events for clicks on empty
	// canvas, with the world position (ADR-0224 §SD12).
	BackgroundClicking bool
	// RectSelection makes a Shift-drag on the background a rectangle
	// selection over the nodes (needs NodeSelection): the nodes whose
	// centres it covers are selected, replacing the selection unless
	// NodeSelectionMulti adds to it. A plain background drag still pans.
	RectSelection bool
	// NoSelectionFocus leaves the rest of the picture at its strength while
	// nodes are selected, and labels no neighbours for it; otherwise what is
	// neither selected nor next to a selected node recedes. For a view whose
	// colours have to be read against each other with a row selected.
	NoSelectionFocus bool
	// ZoomMin and ZoomMax bound the camera's zoom; zero takes 0.01 and 100.
	ZoomMin float32
	ZoomMax float32

	// FitToScreen re-fits the camera every frame. Off, the camera fits once
	// while a freshly laid-out graph settles and then latches off so manual
	// pan, zoom and drag stick (ADR-0224 §SD4); FitNow, ResetLayout and a
	// double-click on empty canvas re-arm it. A fit enlarges the discs to
	// fitMaxRadiusPx at most.
	FitToScreen bool
	// FitPadding is the fraction of the canvas kept clear on each side of
	// a fit, default 0.1. (The crate's fit_to_screen_padding scaled the
	// graph's diagonal instead; the same number frames a little tighter
	// here.)
	FitPadding float32
	// ZoomSpeed is an exponent on the host's wheel and pinch zoom factor:
	// 1 (or 0, the default) takes the gesture as delivered, 2 doubles its
	// effect, 0.5 halves it.
	ZoomSpeed float32
	// HideEdges paints no edges and picks none: they still drive the force
	// layout and the adjacency, and Metrics.EdgeCount still counts them. For
	// a dense neighbour graph, where the edges are the layout's input rather
	// than a reading (ADR-0230 §SD4).
	HideEdges bool
	// LabelsAlways labels every node that has room for its label; off, only
	// hovered, selected and dragged nodes carry one, and those declared
	// LabelAlways. Labels decides where the labels go, and PaintStats says
	// how many found no place.
	LabelsAlways bool
	// Labels tunes the placement of node labels; the zero value places
	// them clear of the nodes and of each other.
	Labels LabelParams
	// Undirected paints no arrow heads, so the picture is the graph an
	// undirected reading of it describes (ADR-0232 §SD5). Nothing else
	// changes: edges keep the ordered pair they were declared as in their
	// refs and events, hover and pick are unchanged, and the hierarchical
	// layout still walks the declared direction.
	Undirected bool
	// PinOnDrag holds a node where the user drops it, out of the force
	// layout's reach, until UnpinNode releases it (ADR-0224 §SD10).
	PinOnDrag bool
	// VertexBudget bounds the vertices the graph's own geometry may cost in
	// one frame (ADR-0338). Past it the picture drops its decorations before
	// its data — the pinned rings, then the arrow heads, then a stable 1-in-k
	// sample of the edges — and PaintStats says what went. 0 takes a share of
	// the host's budget, which shrinks while the host reports frames past it.
	VertexBudget int
	// Auras draws translucent group blobs beneath the nodes that name the
	// same aura id (ADR-0224 §SD11).
	Auras AuraParams

	Style Style
}

// Style holds colours and metrics. A zero Style is DefaultStyle().
type Style struct {
	Background     color.Color
	NodeFill       color.Color // default when a NodeSpec carries none
	NodeStroke     color.Color
	LabelColor     color.Color
	LabelHalo      color.Color // outline behind node and edge labels, default Background; fully transparent draws none
	EdgeColor      color.Color // default when an EdgeSpec carries none
	EdgeLabelColor color.Color
	Highlight      color.Color // hovered node or edge
	Selected       color.Color // selected node or edge
	SelectionBox   color.Color // fill of the rectangle-selection box, default Selected at low alpha

	NodeRadius        float32     // world units, default 5; on screen held up where the zoom would leave specks (markZoom), and never under nodeMinRadiusPx
	NodeStrokeW       float32     // screen pixels at zoom 1, following the zoom below it (decorScale); 0 (the default) draws no per-node outline, which keeps a node one batched marker
	EdgeWidth         float32     // screen pixels at zoom 1, following the zoom below it (decorScale), default 1.5
	TipSize           float32     // arrow head length in screen pixels at zoom 1, following the zoom below it (decorScale), default 10
	LabelFontSize     float32     // screen points, default 12 (ADR-0224 §SD7)
	EdgeLabelFontSize float32     // screen points, default 10
	CurveSize         float32     // bulge per parallel-edge order in world units, default 20
	LoopSize          float32     // self-loop radius as a multiple of the node radius, default 3
	DonutWidth        float32     // ring thickness in screen pixels, default 5
	DonutTrack        color.Color // the unfilled remainder when Donut.Total exceeds the values
	PinnedStroke      color.Color // hairline ring marking a pinned or held node
	Monospace         bool
}

// DefaultStyle returns the design-token default appearance. It follows the
// IDS scheme widgets/implot draws with, so a graph sits beside a plot as the
// same kind of surface: the canvas is implot's plot-area fill, an undeclared
// node takes the colour of implot's first series (the qualitative cycle's
// first entry), and the selection is the accent role implot gives its
// box-zoom rectangle.
func DefaultStyle() Style {
	hex := func(t styletokens.RGBA8) color.Color { return color.Hex(t.AsHex()) }
	return Style{
		Background:        hex(styletokens.NeutralBgSurface),
		NodeFill:          hex(styletokens.QualitativeCycle(0)),
		NodeStroke:        hex(styletokens.NeutralBorderDefault),
		LabelColor:        hex(styletokens.NeutralTextPrimary),
		LabelHalo:         hex(styletokens.NeutralBgSurface),
		EdgeColor:         hex(styletokens.NeutralBorderDefault),
		EdgeLabelColor:    hex(styletokens.NeutralTextSecondary),
		Highlight:         hex(styletokens.NeutralTextPrimary),
		Selected:          hex(styletokens.AccentDefault),
		SelectionBox:      color.Hex(styletokens.AccentDefault.AsHex()&^0xff | selectionBoxAlpha),
		NodeRadius:        5,
		EdgeWidth:         1.5,
		TipSize:           10,
		LabelFontSize:     12,
		EdgeLabelFontSize: 10,
		CurveSize:         20,
		LoopSize:          3,
		DonutWidth:        5,
		DonutTrack:        hex(styletokens.NeutralBorderDefault),
		PinnedStroke:      hex(styletokens.NeutralTextSecondary),
	}
}

// withDefaults fills every unset colour and non-positive metric from
// DefaultStyle, so a caller may set the few fields it cares about.
// NodeStrokeW is the exception: its default is 0.
func (inst Style) withDefaults() Style {
	d := DefaultStyle()
	col := func(v *color.Color, dv color.Color) {
		if isUnset(*v) {
			*v = dv
		}
	}
	num := func(v *float32, dv float32) {
		if *v <= 0 {
			*v = dv
		}
	}
	col(&inst.Background, d.Background)
	col(&inst.NodeFill, d.NodeFill)
	col(&inst.NodeStroke, d.NodeStroke)
	col(&inst.LabelColor, d.LabelColor)
	col(&inst.LabelHalo, inst.Background)
	col(&inst.EdgeColor, d.EdgeColor)
	col(&inst.EdgeLabelColor, d.EdgeLabelColor)
	col(&inst.Highlight, d.Highlight)
	col(&inst.Selected, d.Selected)
	col(&inst.SelectionBox, d.SelectionBox)
	col(&inst.DonutTrack, d.DonutTrack)
	col(&inst.PinnedStroke, d.PinnedStroke)
	num(&inst.NodeRadius, d.NodeRadius)
	num(&inst.DonutWidth, d.DonutWidth)
	num(&inst.EdgeWidth, d.EdgeWidth)
	num(&inst.TipSize, d.TipSize)
	num(&inst.LabelFontSize, d.LabelFontSize)
	num(&inst.EdgeLabelFontSize, d.EdgeLabelFontSize)
	num(&inst.CurveSize, d.CurveSize)
	num(&inst.LoopSize, d.LoopSize)
	return inst
}

// Metrics is the per-frame readback the settle logic of a consumer needs.
// Steps, LastDisplacement, Settled and Paused are meaningful for the force
// layouts only; LastDisplacement is NaN before the first step and 0 when
// every node was fixed. Settled is the convergence test — average
// displacement at or under Epsilon — without the paused and static cases
// View.IsSettled folds in; Paused is true under ForceParams.Paused or the
// PauseOnSettle hold. CameraMoved reports that the last Render changed the
// camera, by input, a fit or a setter.
type Metrics struct {
	NodeCount        uint32
	EdgeCount        uint32
	PinnedCount      uint32 // declared plus widget-side pins
	Steps            uint64
	LastDisplacement float32
	Settled          bool
	Paused           bool
	CameraMoved      bool
	// Exaggeration is the attraction multiplier the last step used under
	// ForceModelNeighborEmbedding, following the schedule; 0 under other
	// models or before the first step.
	Exaggeration float32
}

// defaultFitPadding is Options.FitPadding when left zero.
const defaultFitPadding = 0.1

// nodeMinRadiusPx is the smallest disc a node with a radius paints, in
// screen pixels, whatever the zoom.
const nodeMinRadiusPx = 2.5

// decorScaleMin bounds how far the edge decorations shrink with the zoom
// (View.decorScale): below it an arrow head is a smudge.
const decorScaleMin = 0.4

// edgeMinWidthPx is the thinnest an edge stroke gets under decorScale. It is
// under a pixel on purpose: a stroke thinner than a pixel is drawn a pixel
// wide and fainter in proportion, by the host's feathered mesh and by its
// line shapes alike, so a graph zoomed out to a mass of edges gets lighter
// instead of staying at a pixel an edge. Below this an edge is too faint to
// find.
const edgeMinWidthPx = 0.4

// edgeMinSolidPx is the thinnest stroke sent to a mesh that is not
// feathered (PaintStats.NoFeather): thinner, the quad falls between the
// pixel centres and the line breaks up.
const edgeMinSolidPx = 1

// tipPerStroke is the least an arrow head's length is of its stroke's
// width, so that a head is always some three times as wide as the line it
// ends: under that it reads as the line's end, not as a direction.
const tipPerStroke = 4

// tipOverlapPx is how far a stroke runs into its head's base, so that no
// seam shows between the two where both are feathered.
const tipOverlapPx = 0.75

// selectionBoxAlpha is the alpha of the default rectangle-selection fill,
// the one implot fills its box-zoom rectangle with.
const selectionBoxAlpha = 0x28

var nan32 = float32(math.NaN())

func isUnset(c color.Color) bool { return c.Kind() == color.ColorKindNone }
