// Package view renders a layeredgraph.Layout into an imzero2 PaintCanvas using
// the existing painter binding — there is no new IDL/FFI surface (ADR-0069).
// It is the imzero2-facing half of the layered-graph widget: layeredgraph (the
// engine seam) and any engine that satisfies layeredgraph.Engine stay UI-free,
// and this package is the only one here that imports the egui2 bindings.
//
// layeredgraph coordinates are points, top-left origin, y-down. Render fits
// them into the target canvas (uniform scale, centred; optionally held at a
// minimum label size), composes the caller's pan and zoom when it passes a
// ViewState, then paints nodes, edges (cubic-Bézier splines plus a
// synthesised head) and labels, and hit-tests the pointer against the painted
// shapes in Go over the widget's one canvas, so hover and click on nodes and
// edges are reported back without a sense region per element (ADR-0228 §SD6).
// The reported interaction is from the previous frame (immediate-mode
// one-frame lag).
//
// With a ViewState the drawing is operated the way graphview is: a drag pans,
// ctrl+scroll zooms at the pointer, a double-click on empty canvas shows the
// whole graph again, and while it has the keyboard the arrows go from node to
// node, Space clicks one, Escape lets go of the selection and Home shows the
// whole graph (keys.go).
//
// The nodes of a graph that is not too large carry their labels as accessible
// names, and an edge says at the pointer which nodes it joins (regions.go). A host that has more to say about
// a node declares the regions itself, through RenderOpts.NodeRegion.
package view

import (
	"math"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	cam "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/camera"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/spatialnav"
)

// Style holds the colours and metrics used to paint a Layout. A zero Style is
// treated as DefaultStyle() (detected via a non-positive NodeFontSize), so
// RenderOpts{} renders with sensible defaults.
type Style struct {
	Background   color.Color // canvas background
	NodeFill     color.Color
	NodeStroke   color.Color
	NodeText     color.Color
	EdgeStroke   color.Color
	EdgeText     color.Color
	Highlight    color.Color // hovered-node border
	NodeStrokeW  float32
	EdgeStrokeW  float32
	Rounding     float32 // box-node corner rounding (points, pre-scale)
	NodeFontSize float32 // points, pre-scale; node-label fallback when Layout.FontSize == 0
	EdgeFontSize float32 // points, pre-scale; edge-label fallback when Layout.EdgeFontSize == 0
	// EdgeDash and EdgeGap are a dashed edge's drawn and skipped lengths, in
	// pixels like EdgeStrokeW, so a dash stays readable when the drawing is
	// scaled to fit. A non-positive value takes DefaultEdgeDash or
	// DefaultEdgeGap.
	EdgeDash float32
	EdgeGap  float32
	// TitleFill is the band behind a row node's title line, and TitleText its
	// ink; the band sets the title apart, where a heavier weight would, since
	// the painter draws one weight. A zero TitleFill draws no band, a zero
	// TitleText takes NodeText.
	TitleFill color.Color
	TitleText color.Color
	// RowPadX is the gap between a row node's border and its left-aligned
	// text (and its right-aligned subtitle), in points before scaling.
	RowPadX float32
}

// Default dash pattern of a dashed edge, in pixels.
const (
	DefaultEdgeDash = 5.0
	DefaultEdgeGap  = 3.0
)

// DefaultStyle returns the IDS-token-based default appearance.
func DefaultStyle() Style {
	hex := func(t styletokens.RGBA8) color.Color { return color.Hex(t.AsHex()) }
	return Style{
		Background:   hex(styletokens.NeutralBgPanel),
		NodeFill:     hex(styletokens.NeutralBgSurface),
		NodeStroke:   hex(styletokens.NeutralBorderDefault),
		NodeText:     hex(styletokens.NeutralTextPrimary),
		EdgeStroke:   hex(styletokens.NeutralBorderDefault),
		EdgeText:     hex(styletokens.NeutralTextSecondary),
		Highlight:    hex(styletokens.AccentDefault),
		NodeStrokeW:  1.0,
		EdgeStrokeW:  1.25,
		Rounding:     4.0,
		NodeFontSize: 14.0,
		EdgeFontSize: layeredgraph.DefaultEdgeFontPt,
		EdgeDash:     DefaultEdgeDash,
		EdgeGap:      DefaultEdgeGap,
		TitleFill:    hex(styletokens.NeutralBgFaint),
		TitleText:    hex(styletokens.NeutralTextExtreme),
		RowPadX:      6.0,
	}
}

// RenderOpts configures one Render call. The zero value is valid: default
// style, natural size (1 point = 1 pixel), no per-element overrides.
type RenderOpts struct {
	Style Style
	// CanvasW/CanvasH: target canvas size in pixels. When both are > 0 the
	// layout is scaled uniformly to fit and centred, but enlarged no further
	// than maxFitLabelPx. When 0, the canvas is the layout's natural bounding
	// box.
	CanvasW, CanvasH float32
	// MinLabelPx, when > 0, stops fitting from shrinking node labels below
	// this many pixels: a layout that would be fitted smaller is drawn at the
	// scale where its labels reach MinLabelPx, from the canvas's top-left,
	// and runs past the canvas. Pair it with State so the rest can be panned
	// to. It applies only when CanvasW and CanvasH are set.
	MinLabelPx float32
	// NodeFill overrides a node's fill by id (e.g. to mark the current FSM
	// state). Returning ok=false keeps the style default. Optional.
	NodeFill func(id string) (col color.Color, ok bool)
	// NodeText overrides a node's label colour by id, paired with NodeFill so a
	// light fill can carry dark ink and a dark fill light ink — the single global
	// Style.NodeText cannot serve both. Returning ok=false keeps Style.NodeText.
	// Optional.
	NodeText func(id string) (col color.Color, ok bool)
	// RowFill gives a row of a row node a band of colour, by node and row id
	// (e.g. to mark a key field). Returning ok=false leaves the row on the
	// node's fill. Optional.
	RowFill func(nodeID, rowID string) (col color.Color, ok bool)
	// EdgeStroke overrides an edge's stroke colour (e.g. to mark the active
	// transition). It is given the laid-out edge — its ID, endpoints and
	// weight — so parallel edges can be told apart, and must not modify it.
	// Returning ok=false keeps the style default. Optional.
	EdgeStroke func(e *layeredgraph.EdgeLayout) (col color.Color, ok bool)
	// EdgeWidth overrides an edge's stroke width in pixels, typically from the
	// ordinal quantity the layout carried through on e.Weight (0 when the edge
	// has none). It is given the laid-out edge and must not modify it.
	// Returning ok=false keeps Style.EdgeStrokeW.
	//
	// This is the magnitude seam (ADR-0167 §SD2): a host that knows what its
	// numbers mean chooses the mapping, and WeightWidth is a ready-made one.
	// Widths are pixels, not layout units — like Style.EdgeStrokeW and unlike
	// Style.Rounding, so a hairline stays a hairline when the drawing is
	// scaled down to fit. Optional.
	EdgeWidth func(e *layeredgraph.EdgeLayout) (w float32, ok bool)
	// Selected is the id of the node the host has selected, "" for none. The
	// node, the edges that meet it and the nodes at their other ends keep
	// their strength and everything else recedes, so that a selection in a
	// dense graph can be read; a node without edges makes nothing recede. The
	// node's own mark is the host's, through NodeFill, and an edge that
	// EdgeStroke gives a colour keeps it.
	Selected string
	// SpreadRanks moves the ranks apart where the canvas has room to spare in
	// the direction the graph grows in (layeredgraph.Spread). It applies only
	// when CanvasW and CanvasH are set, and is not meant for use with
	// MinLabelPx, whose drawing runs past the canvas as it is.
	SpreadRanks bool
	// State, when non-nil, enables interactive pan/zoom: Render reads pointer
	// drag (pan), the zoom gesture (Ctrl+scroll / pinch / +/-) and the
	// double-click over the canvas, and the keys while the drawing is focused,
	// and updates it in place. The caller holds one ViewState per graph across
	// frames and passes its address. Nil keeps the static fit-to-view.
	State *ViewState
	// NodeRegion, when set, gives each node it answers for a hit region over
	// the node's painted shape (ADR-0149's hit regions): the region's Label
	// is the node's accessible name and its tooltip's first line, Tooltip
	// the tooltip's body, and Focusable makes the node a Tab stop. The host
	// shows the tooltip at the pointer, above the page. Regions sense hover
	// only, so the pick above still reports Hovered and Clicked, and a drag
	// still pans; Enter or Space on a focused node is reported as a click on
	// it. Returning ok=false declares none for that node. It replaces the
	// names, the edge tooltip and all keys of this package, so the drawing has
	// no keyboard then unless the host makes nodes Focusable. Optional.
	NodeRegion func(id string) (r NodeRegion, ok bool)
}

// NodeRegion is what RenderOpts.NodeRegion declares for one node.
type NodeRegion struct {
	Label     string
	Tooltip   string
	Focusable bool
}

// ViewState carries interactive pan/zoom across frames for one graph. The
// caller owns it (one per graph instance) and passes &it via RenderOpts.State;
// Render mutates Zoom/PanX/PanY from user input. Zoom 0 is treated as 1, so the
// zero value starts at the fitted view — reset to the zero value to recentre.
type ViewState struct {
	Zoom       float64 // multiplicative, composed on top of fit-to-view (0 → 1)
	PanX, PanY float64 // screen-pixel offset

	lastPtrX float32
	lastPtrY float32
	dragging bool

	// cursor is the node the keyboard is on, by id so that it survives a new
	// layout. byClick says that a click put it there and no key has been
	// pressed since.
	cursor  string
	byClick bool
	focused bool
	spread  spreadCache
}

// showAll goes back to the fitted view.
func (vs *ViewState) showAll() { vs.Zoom, vs.PanX, vs.PanY = 1, 0, 0 }

// zoomAt multiplies the zoom by factor, within its limits, and keeps the canvas
// point (x, y) over the same place of the drawing in a canvas centred on
// (ccx, ccy).
func (vs *ViewState) zoomAt(factor, x, y, ccx, ccy float64) {
	z := vs.Zoom
	vs.Zoom = min(max(z*factor, minUserZoom), maxUserZoom)
	f := vs.Zoom / z
	vs.PanX = (x-ccx)*(1-f) + vs.PanX*f
	vs.PanY = (y-ccy)*(1-f) + vs.PanY*f
}

// minUserZoom and maxUserZoom bound the user's zoom, a multiple of the fit.
const (
	minUserZoom = 0.2
	maxUserZoom = 5.0
)

// spreadCache is the last spread layout: Spread copies the layout, and its
// inputs change only with a new layout or a resized pane.
type spreadCache struct {
	src  *layeredgraph.Layout
	w, h float32
	out  *layeredgraph.Layout
}

func (sc *spreadCache) of(lay *layeredgraph.Layout, w, h float32) *layeredgraph.Layout {
	if sc.out == nil || sc.src != lay || sc.w != w || sc.h != h {
		*sc = spreadCache{src: lay, w: w, h: h, out: layeredgraph.Spread(lay, float64(w), float64(h))}
	}
	return sc.out
}

// Magnitude stroke widths, in pixels. The minimum is the default edge stroke,
// so the thinnest carrying edge looks like an ordinary one.
const (
	DefaultWeightMinW = 1.25
	DefaultWeightMaxW = 8.0
)

// WeightWidth is a ready-made RenderOpts.EdgeWidth: it maps each edge's
// ordinal weight onto [minW, maxW] against the heaviest edge in lay. Pass 0
// for either bound to take the default above.
//
// The curve is a square root, and the reason is worth stating plainly: this is
// a structure drawing, not a Sankey. Its edges share no baseline and its nodes
// do not conserve, so width here orders and emphasises — it is not something
// to read a quantity off (ADR-0167 §SD1). A linear map would additionally
// collapse every edge but the largest to a hairline as soon as the weights
// span orders of magnitude, which CPU nanoseconds and byte counts usually do.
//
// An edge whose weight is not positive keeps the default width, because the
// model documents 0 as *unknown* rather than *none* — drawing it as a hairline
// would assert something the caller did not say. If no edge carries a weight
// the hook declines every edge, so a graph without weights renders exactly as
// it did before.
//
// This is deliberately a near-copy of pipelineview/view.VolumeWidth rather
// than a shared helper: the two widgets share an idiom and nothing else, and
// coupling them for a few lines of curve would be the more expensive mistake.
func WeightWidth(lay *layeredgraph.Layout, minW float32, maxW float32) func(e *layeredgraph.EdgeLayout) (float32, bool) {
	if minW <= 0 {
		minW = DefaultWeightMinW
	}
	if maxW <= 0 {
		maxW = DefaultWeightMaxW
	}
	if maxW < minW {
		maxW = minW
	}
	maxV := 0.0
	if lay != nil {
		for i := range lay.Edges {
			if v := lay.Edges[i].Weight; v > maxV {
				maxV = v
			}
		}
	}
	return func(e *layeredgraph.EdgeLayout) (float32, bool) {
		if e == nil {
			return 0, false
		}
		weight := e.Weight
		if maxV <= 0 || weight <= 0 {
			return 0, false
		}
		t := math.Sqrt(math.Min(weight, maxV) / maxV)
		return minW + (maxW-minW)*float32(t), true
	}
}

// RenderResult reports hit-testing from the previous frame: the node currently
// hovered (empty if none) and the node a primary click landed on this frame
// (empty if none); and, when the pointer is on no node, the same two for the
// edge nearest it within a few pixels of its stroke, by edge ID.
type RenderResult struct {
	Hovered string
	Clicked string
	// HoveredEdge and ClickedEdge are edge IDs (layeredgraph.EdgeLayout.ID).
	HoveredEdge string
	ClickedEdge string
	// Cleared reports a click on empty canvas, or Escape, while
	// RenderOpts.Selected named a node: the gesture that lets go of it.
	Cleared bool
}

// Render paints lay and returns hover/click hit-testing. idBase namespaces
// this widget's canvas id; pass a stable per-instance high-entropy constant so
// two layered graphs on screen do not collide.
//
// Hit-testing is done in Go over the one canvas rather than with a sense
// region per node (ADR-0228 §SD6): the region form costs a ui.interact per
// node per frame and settles priority by emission order. One consequence is
// visible to a host that enables pan — a drag now pans wherever it starts,
// including on a node, where a node's region used to swallow it. This widget
// does not move nodes, the layout being the engine's, so there was nothing
// for that drag to mean.
func Render(idBase uint64, lay *layeredgraph.Layout, opts RenderOpts) RenderResult {
	st := opts.Style
	if st.NodeFontSize <= 0 {
		st = DefaultStyle()
	}

	if opts.SpreadRanks {
		if opts.State != nil {
			lay = opts.State.spread.of(lay, opts.CanvasW, opts.CanvasH)
		} else {
			lay = layeredgraph.Spread(lay, float64(opts.CanvasW), float64(opts.CanvasH))
		}
	}

	// Wrap the whole render pass in an IdScope so canvas + per-node ids are
	// regular stack-derived ids (not absolute ids). PaintCanvas/PaintSenseRegion
	// consume a *WidgetIdStack directly and call Derive() themselves.
	wis := c.NewWidgetIdStack()
	var res RenderResult
	for range c.IdScope(wis.PrepareHighEntropy(idBase)) {
		if opts.State == nil || opts.NodeRegion != nil {
			res = renderCanvas(wis, lay, &opts, st, keyInput{cursor: -1})
			continue
		}
		kf := c.Frame(wis.PrepareStr("keys")).CaptureKeys(uint64(spatialnav.KeyMask(true, opts.Selected != "")))
		ki := opts.State.applyKeys(kf.Id(), lay, opts.Selected)
		for range kf.KeepIter() {
			res = renderCanvas(wis, lay, &opts, st, ki)
		}
		if res.Clicked != "" && ki.clicked == "" {
			// The Frame does not sense clicks, which would take them from the
			// canvas, so the keyboard is asked for here.
			opts.State.cursor, opts.State.byClick = res.Clicked, true
			c.RequestFocus(kf.Id())
		}
	}
	return res
}

// renderCanvas is Render inside the widget's scope: the input, the painting
// and the canvas itself.
func renderCanvas(wis *c.WidgetIdStack, lay *layeredgraph.Layout, opts *RenderOpts, st Style, ki keyInput) (res RenderResult) {
	sm := c.CurrentApplicationState.StateManager
	// The floor is the scale at which a node label of the layout's font —
	// the smallest a node is laid out at — reaches MinLabelPx.
	var minScale float64
	if opts.MinLabelPx > 0 {
		minScale = float64(opts.MinLabelPx) / labelPt(lay, st)
	}
	scale, offX, offY, canvasW, canvasH := fitFloor(lay, opts.CanvasW, opts.CanvasH, minScale)
	if m := max(maxFitLabelPx/labelPt(lay, st), minScale); opts.CanvasW > 0 && opts.CanvasH > 0 && scale > m {
		scale = m
		offX, offY = (float64(canvasW)-lay.Width*m)/2, (float64(canvasH)-lay.Height*m)/2
	}

	// User pan/zoom (opt-in via opts.State) composes on top of fit-to-view as a
	// single affine: screen = p*(scale*zoom) + offset, zoom about the canvas
	// centre, then panned; a zoom at the pointer is one that also pans. Input
	// is read from the previous frame's canvas response (drag) and the
	// zoom-gesture register, both scoped to the canvas.
	canvasHandle := widgethandle.Make(wis.PrepareStr("canvas").Derive())
	canvasResp := sm.GetResponse(canvasHandle)
	zoom, panX, panY := 1.0, 0.0, 0.0
	ccx, ccy := float64(canvasW)/2, float64(canvasH)/2
	px, py, posOk := canvasPointer(sm, canvasHandle)
	if vs := opts.State; vs != nil {
		if vs.Zoom <= 0 {
			vs.Zoom = 1
		}
		resp := canvasResp
		// ADR-0140: the wheel is scoped to this canvas by the .CaptureZoom() on
		// the PaintCanvas below — GetCanvasWheel is non-identity only when the
		// pointer was over us last frame, so there is no separate
		// contains-pointer gate and no read of the global zoom register that a
		// sibling canvas would also see.
		if zd := sm.GetCanvasWheel(canvasHandle).Zoom; zd > 0 && zd != 1 {
			x, y := ccx, ccy
			if posOk {
				x, y = float64(px), float64(py)
			}
			vs.zoomAt(float64(zd), x, y, ccx, ccy)
		}
		// Pan while the primary button is held after a press that began on this
		// canvas. HasIsPointerButtonDown stays true even once the cursor leaves
		// the rect, and we track the GLOBAL pointer (GetPointer) — not the
		// per-canvas hover register — so the drag continues past the canvas edge
		// and isn't clobbered by another canvas drained later in the frame.
		gp := sm.GetPointer()
		if resp.HasIsPointerButtonDown() && gp.Valid {
			if vs.dragging {
				vs.PanX += float64(gp.X - vs.lastPtrX)
				vs.PanY += float64(gp.Y - vs.lastPtrY)
			}
			vs.dragging = true
			vs.lastPtrX, vs.lastPtrY = gp.X, gp.Y
		} else {
			vs.dragging = false
		}
		zoom, panX, panY = vs.Zoom, vs.PanX, vs.PanY
	}
	// The fitted placement, the user's zoom about the canvas centre and
	// the user's pan are one affine, which is what the shared camera is
	// (ADR-0228 §SD5). The limits are opened wide because the fit and the
	// user's zoom are bounded above.
	cm := cam.Camera{
		Zoom: float32(scale), PanX: float32(offX), PanY: float32(offY),
		MinZoom: unboundedMinZoom, MaxZoom: unboundedMaxZoom,
	}
	cm.ZoomAround(float32(zoom), float32(ccx), float32(ccy))
	cm.Translate(float32(panX), float32(panY))
	if ki.moved {
		// The keyboard may be on a node that is out of sight: follow it.
		n := &lay.Nodes[ki.cursor]
		x, y := cm.ToScreen(float32(n.Center.X), float32(n.Center.Y))
		dx := spatialnav.Reveal(x, float32(n.W)*cm.Zoom/2, canvasW)
		dy := spatialnav.Reveal(y, float32(n.H)*cm.Zoom/2, canvasH)
		opts.State.PanX, opts.State.PanY = opts.State.PanX+float64(dx), opts.State.PanY+float64(dy)
		cm.Translate(dx, dy)
	}
	escale := float64(cm.Zoom)
	tf := func(p layeredgraph.Point) (x, y float32) {
		return cm.ToScreen(float32(p.X), float32(p.Y))
	}
	// The painted extent of every node, which the pick tests and the paint
	// below reuses (ADR-0228 §SD6).
	boxes := make([]nodeBox, len(lay.Nodes))
	for i, n := range lay.Nodes {
		cx, cy := tf(n.Center)
		boxes[i] = nodeBox{
			shape: n.Shape, cx: cx, cy: cy,
			w: float32(n.W * escale), h: float32(n.H * escale),
		}
	}

	// Hit-test in Go against the previous frame's input, over the one
	// canvas, rather than with a sense region per node: the region form
	// costs a ui.interact per node per frame and puts the priority rule in
	// an emission order (ADR-0224 §SD3's reasoning, applied here by
	// ADR-0228 §SD6). A widget that picks from registers is also one that
	// can be hosted in a canvas it does not own.
	//
	// Each edge's colour and width come from the hooks first: the pick
	// tolerates a wide stroke more, and the paint uses both.
	edgeCols := make([]color.Color, len(lay.Edges))
	edgeWidths := make([]float32, len(lay.Edges))
	declared := make([]bool, len(lay.Edges)) // the host gave it a colour
	for i := range lay.Edges {
		e := &lay.Edges[i]
		edgeCols[i] = st.EdgeStroke
		if opts.EdgeStroke != nil {
			if c2, ok := opts.EdgeStroke(e); ok {
				edgeCols[i], declared[i] = c2, true
			}
		}
		edgeWidths[i] = st.EdgeStrokeW
		if opts.EdgeWidth != nil {
			if w, ok := opts.EdgeWidth(e); ok {
				edgeWidths[i] = w
			}
		}
	}

	hovered, hoveredEdge, sharedEdge := -1, -1, false
	if posOk && canvasResp.HasContainsPointer() {
		hovered, hoveredEdge, sharedEdge = pickAt(boxes, lay.Edges, edgeWidths, tf, px, py)
	}
	clicked := canvasResp.HasPrimaryClicked()
	if hovered >= 0 {
		res.Hovered = lay.Nodes[hovered].ID
		if clicked {
			res.Clicked = res.Hovered
		}
	}
	if hoveredEdge >= 0 {
		res.HoveredEdge = lay.Edges[hoveredEdge].ID
		if clicked {
			res.ClickedEdge = res.HoveredEdge
		}
	}
	if clicked && hovered < 0 && hoveredEdge < 0 {
		res.Cleared = opts.Selected != ""
		if vs := opts.State; vs != nil && canvasResp.HasDoubleClicked() {
			vs.showAll()
			c.RequestRepaint() // this frame is already placed
		}
	}
	if ki.clicked != "" && res.Clicked == "" {
		res.Clicked = ki.clicked
	}
	res.Cleared = res.Cleared || ki.cleared

	// The keyboard's cursor stands in for the pointer.
	on := hovered
	if on < 0 && ki.shown {
		on = ki.cursor
	}
	em := newEmphasis(lay, opts.Selected, on, hoveredEdge)

	// Edge labels paint at the size the layout reserved for them, as
	// node labels do; Style.EdgeFontSize is the fallback.
	edgeFontPt := st.EdgeFontSize
	if lay.EdgeFontSize > 0 {
		edgeFontPt = float32(lay.EdgeFontSize)
	}

	// Edges first, so nodes paint over the spline ends; of the edges, those
	// brought out last, so that none of the others crosses over them.
	for _, front := range [...]bool{false, true} {
		for i := range lay.Edges {
			if em.edgeOut(i) != front {
				continue
			}
			e := &lay.Edges[i]
			col, w := em.edgeStroke(i, edgeCols[i], edgeWidths[i], declared[i], i == hoveredEdge, st)
			drawEdge(e, tf, col, w, st)
			// The middle label has room reserved for it by the layout, so
			// it paints with its edge, under the nodes.
			if e.LabelPos != nil && e.Label != "" {
				lx, ly := tf(*e.LabelPos)
				paintLabel(lx, ly, 1, e.Label, edgeFontPt*float32(escale), em.edgeInk(i, st))
			}
		}
	}

	// Nodes. Paint node labels at the layout's font size when the engine
	// reported one, so the text matches the boxes it was sized to fit;
	// Style.NodeFontSize is the fallback for a Layout without one.
	nodeFontPt := st.NodeFontSize
	if lay.FontSize > 0 {
		nodeFontPt = float32(lay.FontSize)
	}
	for i, n := range lay.Nodes {
		b := boxes[i]
		cx, cy, w, h := b.cx, b.cy, b.w, b.h
		// A node whose weight scaled its font was laid out at that size,
		// so paint it there — the same no-drift reason the layout-wide
		// size wins over the style's (ADR-0167 §SD3).
		fontPt := nodeFontPt
		if n.FontSize > 0 {
			fontPt = float32(n.FontSize)
		}
		fill := st.NodeFill
		if opts.NodeFill != nil {
			if c2, ok := opts.NodeFill(n.ID); ok {
				fill = c2
			}
		}
		txt := st.NodeText
		if opts.NodeText != nil {
			if c2, ok := opts.NodeText(n.ID); ok {
				txt = c2
			}
		}
		nst, rowFill := st, opts.RowFill
		if em.quietNode(i) {
			fill, txt = recede(fill, st.Background), recede(txt, st.Background)
			nst = st.receded()
			if rowFill != nil {
				rowFill = func(nodeID, rowID string) (col color.Color, ok bool) {
					col, ok = opts.RowFill(nodeID, rowID)
					return recede(col, st.Background), ok
				}
			}
		}
		ring := i == on
		if n.IsRowNode() {
			drawRowNode(&lay.Nodes[i], b, tf, fontPt*float32(escale), float32(escale), nst, rowFill, fill, txt, ring)
			continue
		}
		drawNode(n.Shape, cx, cy, w, h, nst, fill, ring)
		paintLabel(cx, cy, 1, n.Label, fontPt*float32(escale), txt)
	}

	// End labels last: the engine places them without reserving room, so
	// one may overlap a node, and painted under it it would be cut off.
	for i := range lay.Edges {
		e := &lay.Edges[i]
		for _, l := range [...]struct {
			pos  *layeredgraph.Point
			text string
		}{{e.HeadLabelPos, e.HeadLabel}, {e.TailLabelPos, e.TailLabel}} {
			if l.pos != nil && l.text != "" {
				lx, ly := tf(*l.pos)
				paintLabel(lx, ly, 1, l.text, edgeFontPt*float32(escale), em.edgeInk(i, st))
			}
		}
	}

	// Hit regions, keyed on the node id so focus survives a re-layout
	// that reorders the nodes. They are resolved after the last paint
	// command, so declaring them here, after the paint, changes no
	// z-order.
	if opts.NodeRegion != nil {
		for range c.IdScope(wis.PrepareStr("regions")) {
			for i, n := range lay.Nodes {
				r, ok := opts.NodeRegion(n.ID)
				if !ok {
					continue
				}
				if declareRegion(wis.PrepareStr(n.ID), boxes[i], r).HasPrimaryClicked() && res.Clicked == "" {
					res.Clicked = n.ID
				}
			}
		}
	} else {
		dragging := opts.State != nil && opts.State.dragging
		declareNames(wis, lay, boxes)
		tip := ""
		if !dragging && !sharedEdge {
			tip = pointerTip(lay, hovered, hoveredEdge, labelPt(lay, st), escale)
		}
		declareTip(wis, canvasW, canvasH, tip)
	}

	// Drain into the canvas, which senses in every case: it carries the
	// hover and the click the per-node regions used to, and the drag and
	// the wheel when pan/zoom is on.
	cv := c.PaintCanvas(wis.PrepareStr("canvas"), canvasW, canvasH).
		Background(st.Background).Sense(true, true, true)
	if opts.State != nil {
		// CaptureZoom (ADR-0140) scopes the zoom gesture to this canvas; Render
		// reads it back via GetCanvasWheel. Scroll is left uncaptured — pan is
		// drag-based, so plain wheel stays free for an enclosing pane.
		cv = cv.CaptureZoom()
	}
	cv.Send()
	return res
}

// fitPad is the fraction of the canvas kept clear on each side when fitting,
// so node strokes, the self-loop and edge labels (whose egui font metrics
// differ slightly from Graphviz's layout estimate) don't clip at the edges.
const fitPad = 0.06

// unboundedMinZoom and unboundedMaxZoom open the shared camera's limits wide
// enough that they never bind here: this view fits whatever it is given, and
// bounds the user's zoom multiplier rather than the resulting scale.
const (
	unboundedMinZoom = 1e-9
	unboundedMaxZoom = 1e9
)

// fit computes the uniform scale + centring offset to map the layout's bounding
// box into the target canvas (less a fitPad margin), and the resulting canvas
// size. A non-positive or degenerate target falls back to the layout's natural
// size at 1:1.
func fit(lay *layeredgraph.Layout, targetW, targetH float32) (scale, offX, offY float64, canvasW, canvasH float32) {
	return fitFloor(lay, targetW, targetH, 0)
}

// fitFloor is fit with the scale held at or above minScale: when fitting
// would scale the layout smaller, it is drawn at minScale instead, anchored at
// the canvas's top-left margin rather than centred, since a drawing larger
// than the canvas has nothing to centre in it and its start is where reading
// begins. A non-positive minScale is no floor.
func fitFloor(lay *layeredgraph.Layout, targetW, targetH float32, minScale float64) (scale, offX, offY float64, canvasW, canvasH float32) {
	w, h := lay.Width, lay.Height
	if targetW <= 0 || targetH <= 0 || w <= 0 || h <= 0 {
		if w <= 0 {
			w = 1
		}
		if h <= 0 {
			h = 1
		}
		return 1, 0, 0, float32(w), float32(h)
	}
	scale = min(float64(targetW)/w, float64(targetH)/h)
	scale *= 1 - 2*fitPad // leave a margin on every side
	if minScale > 0 && scale < minScale {
		return minScale, float64(targetW) * fitPad, float64(targetH) * fitPad, targetW, targetH
	}
	// Centring uses the padded scale, so the margin is split evenly.
	offX = (float64(targetW) - w*scale) / 2
	offY = (float64(targetH) - h*scale) / 2
	return scale, offX, offY, targetW, targetH
}

// maxFitLabelPx is the size of a node's label past which fitting enlarges a
// layout no further, so that a graph of a node or two does not fill the canvas.
const maxFitLabelPx = 24

// labelPt is the font size the layout's node labels were laid out at.
func labelPt(lay *layeredgraph.Layout, st Style) float64 {
	if lay.FontSize > 0 {
		return lay.FontSize
	}
	return float64(st.NodeFontSize)
}

// FullHeight is the height past which a canvas of width w draws lay no larger,
// for a host that sizes the canvas by the layout. It assumes the default style.
func FullHeight(lay *layeredgraph.Layout, w float32) float32 {
	if lay == nil || lay.Width <= 0 || lay.Height <= 0 {
		return 0
	}
	largest := maxFitLabelPx / labelPt(lay, DefaultStyle()) / (1 - 2*fitPad)
	return float32(lay.Height * min(float64(w)/lay.Width, largest))
}

// nodeBox is one node's painted extent in canvas pixels. The pick tests the
// shape that was drawn, so what the pointer hits is what the eye sees.
type nodeBox struct {
	shape  layeredgraph.NodeShape
	cx, cy float32
	w, h   float32
}

// contains reports whether a canvas point is inside the painted shape; the
// geometry mirrors drawNode's.
func (b nodeBox) contains(x, y float32) bool {
	switch b.shape {
	case layeredgraph.NodeShapeCircle:
		r := b.w
		if b.h < b.w {
			r = b.h
		}
		r /= 2
		dx, dy := x-b.cx, y-b.cy
		return dx*dx+dy*dy <= r*r
	case layeredgraph.NodeShapeEllipse:
		rx, ry := b.w/2, b.h/2
		if rx <= 0 || ry <= 0 {
			return false
		}
		dx, dy := (x-b.cx)/rx, (y-b.cy)/ry
		return dx*dx+dy*dy <= 1
	case layeredgraph.NodeShapeDiamond:
		rx, ry := b.w/2, b.h/2
		if rx <= 0 || ry <= 0 {
			return false
		}
		dx, dy := (x-b.cx)/rx, (y-b.cy)/ry
		return abs32(dx)+abs32(dy) <= 1
	default: // box
		return x >= b.cx-b.w/2 && x <= b.cx+b.w/2 &&
			y >= b.cy-b.h/2 && y <= b.cy+b.h/2
	}
}

// declareRegion emits a hit region over the shape b paints and returns its
// response flags from the previous frame. A circle is declared as a circle,
// a diamond and an ellipse as polygons, anything else as its box.
func declareRegion(id *c.WidgetIdStack, b nodeBox, r NodeRegion) c.ResponseFlagsE {
	switch b.shape {
	case layeredgraph.NodeShapeCircle:
		h := c.PaintHitCircle(id, b.cx, b.cy, min(b.w, b.h)/2).Label(r.Label).Tooltip(r.Tooltip)
		if r.Focusable {
			h = h.Focusable()
		}
		return h.SendResp()
	case layeredgraph.NodeShapeDiamond, layeredgraph.NodeShapeEllipse:
		var xs, ys []float32
		if b.shape == layeredgraph.NodeShapeDiamond {
			xs, ys = diamondOutline(b.cx, b.cy, b.w/2, b.h/2, 0)
			xs, ys = xs[:4], ys[:4]
		} else {
			xs, ys = ellipseOutline(b.cx, b.cy, b.w/2, b.h/2)
		}
		h := c.PaintHitPolygon(id, xs, ys).Label(r.Label).Tooltip(r.Tooltip)
		if r.Focusable {
			h = h.Focusable()
		}
		return h.SendResp()
	}
	h := c.PaintHitRect(id, b.cx-b.w/2, b.cy-b.h/2, b.cx+b.w/2, b.cy+b.h/2).Label(r.Label).Tooltip(r.Tooltip)
	if r.Focusable {
		h = h.Focusable()
	}
	return h.SendResp()
}

// ellipseSegments is how many sides the polygon a hit region uses for an
// ellipse has; at 24 the polygon strays under 1% of a radius from the curve.
const ellipseSegments = 24

// ellipseOutline is the ellipse with centre (cx, cy) and radii rx, ry as an
// open polygon of ellipseSegments points.
func ellipseOutline(cx, cy, rx, ry float32) (xs, ys []float32) {
	xs, ys = make([]float32, ellipseSegments), make([]float32, ellipseSegments)
	for k := range ellipseSegments {
		a := 2 * math.Pi * float64(k) / ellipseSegments
		xs[k] = cx + rx*float32(math.Cos(a))
		ys[k] = cy + ry*float32(math.Sin(a))
	}
	return
}

// pickNode returns the index of the topmost node under the point, or -1.
// Nodes paint in the layout's order, so a later one covers an earlier one and
// the last match is the one on top: the priority rule is here, in one place,
// rather than in the order regions happened to be emitted.
//
// The scan is linear. This widget draws a host-laid-out graph of tens to a
// few hundred nodes; the spatial grid graphview needs at thousands (ADR-0224
// §SD3) would cost more than it saves here.
func pickNode(boxes []nodeBox, x, y float32) int {
	hit := -1
	for i := range boxes {
		if boxes[i].contains(x, y) {
			hit = i
		}
	}
	return hit
}

// canvasPointer is the pointer in canvas pixels, from the canvas's R24 origin
// row and the global pointer, as of the previous frame.
func canvasPointer(sm *c.StateManager, canvas widgethandle.WidgetHandle) (x, y float32, ok bool) {
	cur, live := sm.GetCanvasCursor(canvas)
	if !live || isNaN32(cur.OriginX) || isNaN32(cur.OriginY) {
		return 0, 0, false
	}
	ptr := sm.GetPointer()
	if !ptr.Valid || isNaN32(ptr.X) || isNaN32(ptr.Y) {
		return 0, 0, false
	}
	return ptr.X - cur.OriginX, ptr.Y - cur.OriginY, true
}

func isNaN32(f float32) bool { return f != f }

func abs32(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}

// diamondOutline is the closed outline of the rhombus with centre (cx, cy)
// and half-diagonals rx, ry, moved outward by d pixels along each side's
// normal: the first point repeats as the last, so a polyline closes it.
func diamondOutline(cx, cy, rx, ry, d float32) (xs, ys []float32) {
	if d != 0 && rx > 0 && ry > 0 {
		// A side moved out by d moves each corner out by d·|side|/(other
		// half-diagonal), |side| being the half-diagonals' hypotenuse.
		side := float32(math.Hypot(float64(rx), float64(ry)))
		rx, ry = rx+d*side/ry, ry+d*side/rx
	}
	xs = []float32{cx, cx + rx, cx, cx - rx, cx}
	ys = []float32{cy - ry, cy, cy + ry, cy, cy - ry}
	return
}

// drawRowNode paints a row node: the box's fill, the title band and any row
// bands, the rule under the title, the box's outline, and then the text — the
// title left-aligned in Style.TitleText, the subtitle right-aligned in
// Style.EdgeText, each row left-aligned in ink. Bands span the box's full
// width and meet its border; a band at the top or bottom of the box takes the
// box's rounded corners there and stays square elsewhere.
func drawRowNode(n *layeredgraph.NodeLayout, b nodeBox, tf func(layeredgraph.Point) (float32, float32),
	fontPx float32, escale float32, st Style, rowFill func(nodeID, rowID string) (color.Color, bool),
	fill color.Color, ink color.Color, hovered bool) {
	minX, minY, maxX, maxY := b.cx-b.w/2, b.cy-b.h/2, b.cx+b.w/2, b.cy+b.h/2
	c.PaintRectFilled(minX, minY, maxX, maxY, st.Rounding, fill).Send()

	spans := fieldSpans(n, minY, maxY, tf)
	last := len(spans) - 1
	titleTop, titleBottom := spans[0][0], spans[0][1]
	if st.TitleFill != (color.Color{}) {
		fillBand(minX, titleTop, maxX, titleBottom, st.Rounding, true, last == 0, st.TitleFill)
	}
	if rowFill != nil {
		for i, r := range n.Rows {
			if col, ok := rowFill(n.ID, r.ID); ok {
				fillBand(minX, spans[1+i][0], maxX, spans[1+i][1], st.Rounding, false, 1+i == last, col)
			}
		}
	}
	if last > 0 {
		c.PaintLine(minX, titleBottom, maxX, titleBottom, st.NodeStroke, st.NodeStrokeW).Send()
	}
	c.PaintRectStroke(minX, minY, maxX, maxY, st.Rounding, st.NodeStroke, st.NodeStrokeW).Send()
	if hovered {
		c.PaintRectStroke(minX-2, minY-2, maxX+2, maxY+2, st.Rounding, st.Highlight, st.NodeStrokeW+1.5).Send()
	}

	pad := st.RowPadX * escale
	titleInk := st.TitleText
	if titleInk == (color.Color{}) {
		titleInk = ink
	}
	titleY := (titleTop + titleBottom) / 2
	c.PaintText(minX+pad, titleY, 0, 1, n.Label, fontPx, titleInk).Send()
	if n.Subtitle != "" {
		c.PaintText(maxX-pad, titleY, 2, 1, n.Subtitle, fontPx, st.EdgeText).Send()
	}
	for i, r := range n.Rows {
		c.PaintText(minX+pad, (spans[1+i][0]+spans[1+i][1])/2, 0, 1, r.Text, fontPx, ink).Send()
	}
}

// fieldSpans returns the vertical extent on screen of each field of a row
// node — the title, then each row — as [top, bottom]. Each field runs from
// its own top to its own bottom, except that the first starts at the box's
// top (boxTop) and the last ends at its bottom (boxBottom), so no sliver of
// the node's fill shows between a band and the border.
func fieldSpans(n *layeredgraph.NodeLayout, boxTop, boxBottom float32, tf func(layeredgraph.Point) (float32, float32)) (spans [][2]float32) {
	spans = make([][2]float32, 1+len(n.Rows))
	for i := range spans {
		r := n.Title
		if i > 0 {
			r = n.Rows[i-1].Rect
		}
		_, spans[i][0] = tf(r.Min)
		_, spans[i][1] = tf(r.Max)
	}
	spans[0][0] = boxTop
	spans[len(spans)-1][1] = boxBottom
	return
}

// fillBand fills a full-width band of a rounded box: rounded at the top
// corners when roundTop, at the bottom ones when roundBottom, square
// otherwise. The rounded fill is squared off by a second, square fill over
// the half that must not be rounded.
func fillBand(minX, minY, maxX, maxY, rounding float32, roundTop, roundBottom bool, col color.Color) {
	if rounding <= 0 || (!roundTop && !roundBottom) {
		c.PaintRectFilled(minX, minY, maxX, maxY, 0, col).Send()
		return
	}
	c.PaintRectFilled(minX, minY, maxX, maxY, rounding, col).Send()
	mid := (minY + maxY) / 2
	if !roundTop {
		c.PaintRectFilled(minX, minY, maxX, mid, 0, col).Send()
	}
	if !roundBottom {
		c.PaintRectFilled(minX, mid, maxX, maxY, 0, col).Send()
	}
}

func drawNode(sh layeredgraph.NodeShape, cx, cy, w, h float32, st Style, fill color.Color, hovered bool) {
	switch sh {
	case layeredgraph.NodeShapeCircle:
		r := w
		if h < w {
			r = h
		}
		r /= 2
		c.PaintCircleFilled(cx, cy, r, fill).Send()
		c.PaintCircleStroke(cx, cy, r, st.NodeStroke, st.NodeStrokeW).Send()
		if hovered {
			c.PaintCircleStroke(cx, cy, r+2, st.Highlight, st.NodeStrokeW+1.5).Send()
		}
	case layeredgraph.NodeShapeEllipse:
		rx, ry := w/2, h/2
		c.PaintEllipseFilled(cx, cy, rx, ry, fill).Send()
		c.PaintEllipseStroke(cx, cy, rx, ry, st.NodeStroke, st.NodeStrokeW).Send()
		if hovered {
			c.PaintEllipseStroke(cx, cy, rx+2, ry+2, st.Highlight, st.NodeStrokeW+1.5).Send()
		}
	case layeredgraph.NodeShapeDiamond:
		xs, ys := diamondOutline(cx, cy, w/2, h/2, 0)
		c.PaintPolygonFilled(xs[:4], ys[:4], fill).Send()
		c.PaintPolyline(xs, ys, st.NodeStroke, st.NodeStrokeW).Send()
		if hovered {
			hx, hy := diamondOutline(cx, cy, w/2, h/2, 2)
			c.PaintPolyline(hx, hy, st.Highlight, st.NodeStrokeW+1.5).Send()
		}
	default: // box
		minX, minY, maxX, maxY := cx-w/2, cy-h/2, cx+w/2, cy+h/2
		c.PaintRectFilled(minX, minY, maxX, maxY, st.Rounding, fill).Send()
		c.PaintRectStroke(minX, minY, maxX, maxY, st.Rounding, st.NodeStroke, st.NodeStrokeW).Send()
		if hovered {
			c.PaintRectStroke(minX-2, minY-2, maxX+2, maxY+2, st.Rounding, st.Highlight, st.NodeStrokeW+1.5).Send()
		}
	}
}

func drawEdge(e *layeredgraph.EdgeLayout, tf func(layeredgraph.Point) (float32, float32), col color.Color, strokeW float32, st Style) {
	pts := e.Points
	switch {
	case e.Dashed:
		// One segment batch per dashed edge: a dash pattern along a spline
		// is many short strokes, which is what the batch is for. Feathered,
		// so a dashed edge is as wide and as smooth as the solid ones beside
		// it, which are epaint's own lines.
		dash, gap := st.EdgeDash, st.EdgeGap
		if dash <= 0 {
			dash = DefaultEdgeDash
		}
		if gap <= 0 {
			gap = DefaultEdgeGap
		}
		xs, ys := flattenEdge(pts, tf)
		x0s, y0s, x1s, y1s := dashSegments(xs, ys, dash, gap)
		if len(x0s) > 0 {
			cols := color.NewColors(len(x0s))
			for i := range cols {
				cols[i] = col.Literal()
			}
			c.PaintSegments(x0s, y0s, x1s, y1s, cols, strokeW).Feathered().Send()
		}
	case len(pts) >= 4:
		// Graphviz B-spline: start point then groups of three cubic controls.
		for i := 0; i+3 < len(pts); i += 3 {
			x0, y0 := tf(pts[i])
			x1, y1 := tf(pts[i+1])
			x2, y2 := tf(pts[i+2])
			x3, y3 := tf(pts[i+3])
			c.PaintCubicBezier(x0, y0, x1, y1, x2, y2, x3, y3, col, strokeW).Send()
		}
	case len(pts) >= 2:
		xs := make([]float32, len(pts))
		ys := make([]float32, len(pts))
		for i, p := range pts {
			xs[i], ys[i] = tf(p)
		}
		c.PaintPolyline(xs, ys, col, strokeW).Send()
	}
	// Arrow head: a triangle from the spline end (base) to the head tip —
	// filled for a solid head, outlined for an open one, absent for none.
	if e.Head != layeredgraph.EdgeHeadNone && e.ArrowHead != nil && len(pts) >= 1 {
		bx, by := tf(pts[len(pts)-1]) // spline end = arrow base
		hx, hy := tf(*e.ArrowHead)    // arrow tip
		dx, dy := hx-bx, hy-by
		l := float32(math.Hypot(float64(dx), float64(dy)))
		if l > 0.5 {
			ux, uy := dx/l, dy/l // shaft direction (unit)
			hw := l * 0.35       // half-width of the head base
			if hw < 2 {
				hw = 2
			}
			px, py := -uy*hw, ux*hw // perpendicular to the shaft
			if e.Head == layeredgraph.EdgeHeadOpen {
				// Closed outline, in the solid stroke whatever the line's dash.
				xs := []float32{hx, bx + px, bx - px, hx}
				ys := []float32{hy, by + py, by - py, hy}
				c.PaintPolyline(xs, ys, col, strokeW).Send()
			} else {
				xs := []float32{hx, bx + px, bx - px}
				ys := []float32{hy, by + py, by - py}
				c.PaintPolygonFilled(xs, ys, col).Send()
			}
		}
	}
}
