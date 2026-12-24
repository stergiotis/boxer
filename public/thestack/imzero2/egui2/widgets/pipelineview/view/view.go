// Package view renders a pipelineview.Layout into an imzero2 PaintCanvas
// using the existing painter binding — no new IDL/FFI surface, following the
// layeredgraph precedent (ADR-0069, ADR-0119). pipelineview stays UI-free;
// this package is the only half that imports the egui2 bindings.
//
// Layout coordinates are points, top-left origin, y-down. Render centres
// them in the target canvas at their own size, or scaled down where the
// canvas is smaller — never up, so a label is drawn at the size the layout
// was measured for. There is no pan or zoom: a pipeline wider than its pane
// is laid out in rows (pipelineview.LayoutOpts.MaxWidth), and [Size] says
// how much canvas a layout wants.
//
// It paints edges (orthogonal polylines with rounded corners, dashed for
// feedback, a filled arrow head at the target), stages (a box, or a
// chevron), endpoint glyphs (document, cylinder, parallelogram, discard, a
// queue's row of boxes), class-tinted port pins and labels. Every node,
// edge and port declares a hit region (ADR-0149): it has an accessible
// name, and a tooltip says what the drawing shows by position and colour
// alone — what a stage takes and gives, a port's class, an edge's volume.
// The reported interaction is from the previous frame (immediate-mode
// one-frame lag).
package view

import (
	"math"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pipelineview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// Style holds the colours and metrics used to paint a Layout. A zero Style
// is treated as DefaultStyle() (detected via a non-positive StageFontSize).
type Style struct {
	Background     color.Color
	StageFill      color.Color
	StageStroke    color.Color
	StageText      color.Color
	EndpointFill   color.Color
	EndpointStroke color.Color
	EndpointText   color.Color
	EndpointSub    color.Color // endpoint sublabel ink (the detail line)
	SpineStroke    color.Color // primary flow (spine + skip edges)
	DiagStroke     color.Color // diagnostic pins + edges
	ConfigStroke   color.Color // config pins + edges
	ArtifactStroke color.Color // artifact pins + edges
	FeedbackStroke color.Color // feedback edges (drawn dashed)
	EdgeText       color.Color
	Highlight      color.Color // selected node's ring, and the halo along a pointed-at edge
	Hover          color.Color // hovered node's ring
	StageStrokeW   float32
	EdgeStrokeW    float32
	Rounding       float32 // stage-box corner rounding (points, pre-scale)
	CornerR        float32 // edge corner rounding (points, pre-scale)
	StageFontSize  float32 // fallback when Layout.FontSize == 0
	EdgeFontSize   float32
	PinRadius      float32 // port-pin dot radius (points, pre-scale)
}

// DefaultStyle returns the IDS-token-based default appearance. Side-channel
// classes reuse the semantic tones: diagnostics warning, config info,
// artifacts accent.
func DefaultStyle() Style {
	hex := func(t styletokens.RGBA8) color.Color { return color.Hex(t.AsHex()) }
	return Style{
		Background:     hex(styletokens.NeutralBgPanel),
		StageFill:      hex(styletokens.NeutralBgSurface),
		StageStroke:    hex(styletokens.NeutralBorderDefault),
		StageText:      hex(styletokens.NeutralTextPrimary),
		EndpointFill:   hex(styletokens.NeutralBgPanel),
		EndpointStroke: hex(styletokens.NeutralBorderDefault),
		EndpointText:   hex(styletokens.NeutralTextSecondary),
		EndpointSub:    hex(styletokens.NeutralTextSecondary),
		SpineStroke:    hex(styletokens.NeutralTextSecondary),
		DiagStroke:     hex(styletokens.WarningDefault),
		ConfigStroke:   hex(styletokens.InfoDefault),
		ArtifactStroke: hex(styletokens.AccentDefault),
		FeedbackStroke: hex(styletokens.NeutralTextSecondary),
		EdgeText:       hex(styletokens.NeutralTextSecondary),
		Highlight:      hex(styletokens.AccentDefault),
		Hover:          hex(styletokens.NeutralTextSecondary),
		StageStrokeW:   1.0,
		EdgeStrokeW:    1.25,
		Rounding:       4.0,
		CornerR:        8.0,
		StageFontSize:  14.0,
		EdgeFontSize:   11.0,
		PinRadius:      3.5,
	}
}

// RenderOpts configures one Render call. The zero value is valid: default
// style, natural size, no per-element overrides.
type RenderOpts struct {
	Style Style
	// CanvasW/CanvasH: target canvas size in pixels. When both are > 0 the
	// layout is centred in it, scaled down uniformly where it does not fit;
	// when 0 the canvas is the layout's natural bounding box.
	CanvasW, CanvasH float32
	// Selected is the id of the node to ring as the selected one; "" rings
	// none. It leaves the node's fill to NodeFill, so a stage's status stays
	// in sight while the stage is selected.
	Selected string
	// Focusable makes every node a Tab stop that Enter or Space clicks. Set
	// it where a click does something.
	Focusable bool
	// NodeTooltip adds lines to a node's tooltip, under what it takes and
	// gives: a stage's status, its description. "" adds nothing.
	NodeTooltip func(id string) (text string)
	// FormatVolume words an edge's volume for its tooltip, with the unit
	// only the host knows. Without it a volume is a width and no number.
	FormatVolume func(volume float64) (text string)
	// NodeFill overrides a node's fill by id (stage or endpoint) — the hook a
	// host uses to mark running/failed/selected stages. Returning ok=false
	// keeps the style default.
	NodeFill func(id string) (col color.Color, ok bool)
	// NodeText overrides a node's label colour by id, paired with NodeFill so
	// a light fill can carry dark ink.
	NodeText func(id string) (col color.Color, ok bool)
	// EdgeStroke overrides an edge's stroke colour by endpoint node ids.
	EdgeStroke func(from, to string) (col color.Color, ok bool)
	// EdgeWidth overrides an edge's stroke width in pixels, given the flow
	// quantity the layout carried through (0 when unknown). Returning
	// ok=false keeps Style.EdgeStrokeW.
	//
	// This is the seam for the volume overlay (ADR-0119 §SD5): a host that
	// knows what its volumes mean chooses the mapping, and VolumeWidth is a
	// ready-made one. Widths are pixels, not layout units — like
	// Style.EdgeStrokeW and unlike Style.CornerR, so a hairline stays a
	// hairline when the diagram is scaled down to fit.
	EdgeWidth func(from, to string, volume float64) (w float32, ok bool)
}

// Volume-overlay stroke widths, in pixels. The minimum is the default edge
// stroke, so the thinnest carrying edge looks like an ordinary one.
const (
	DefaultVolumeMinW = 1.25
	DefaultVolumeMaxW = 7.0
)

// VolumeWidth returns an EdgeWidth hook mapping each edge's volume onto
// [minW, maxW], scaled against the largest volume in lay. Either bound may be
// 0 for its default.
//
// The curve is a square root, and the reason is worth stating plainly: this is
// a schematic, not a Sankey. Its edges share no baseline and its stages do not
// conserve, so width here orders and emphasises — it is not something to read
// a quantity off. A linear map would additionally collapse every edge but the
// largest to a hairline as soon as the volumes span orders of magnitude, which
// byte counts usually do.
//
// An edge whose volume is not positive keeps the default width, because the
// model documents 0 as *unknown* rather than *none* — drawing it as a hairline
// would assert something the caller did not say. If no edge carries a volume
// the hook declines every edge, so a diagram without volumes renders exactly
// as it did before.
func VolumeWidth(lay *pipelineview.Layout, minW float32, maxW float32) func(from string, to string, volume float64) (float32, bool) {
	if minW <= 0 {
		minW = DefaultVolumeMinW
	}
	if maxW <= 0 {
		maxW = DefaultVolumeMaxW
	}
	if maxW < minW {
		maxW = minW
	}
	maxV := 0.0
	if lay != nil {
		for i := range lay.Edges {
			if v := lay.Edges[i].Volume; v > maxV {
				maxV = v
			}
		}
	}
	return func(_ string, _ string, volume float64) (float32, bool) {
		if maxV <= 0 || volume <= 0 {
			return 0, false
		}
		t := math.Sqrt(math.Min(volume, maxV) / maxV)
		return minW + (maxW-minW)*float32(t), true
	}
}

// RenderResult reports hit-testing from the previous frame: the node
// currently hovered and the node a primary click landed on (empty if none).
// BackgroundClicked is a click that landed on no node, by which a host lets
// go of its selection.
type RenderResult struct {
	Hovered           string
	Clicked           string
	BackgroundClicked bool
}

// MeasureText sizes a label as the host will draw it
// (pipelineview.LayoutOpts.MeasureText): boxes laid out with it are as wide
// as their text needs, where the default estimate runs wide.
func MeasureText(text string, fontSize float64) (w, h float64) {
	f := textmetrics.Proportional(float32(fontSize))
	return float64(textmetrics.Width(text, f)), 1.45 * fontSize
}

// Size is the canvas lay is drawn in at its own size, scaled down to maxW
// where it is wider; maxW 0 sets no bound.
func Size(lay *pipelineview.Layout, maxW float32) (w, h float32) {
	w, h = max(float32(lay.Width), 1), max(float32(lay.Height), 1)
	if maxW > 0 && w > maxW {
		h *= maxW / w
		w = maxW
	}
	return
}

// Render paints lay and returns hover/click hit-testing. idBase namespaces
// this widget's canvas and hit-region ids; pass a stable
// per-instance high-entropy constant so two pipelines on screen do not
// collide.
func Render(idBase uint64, lay *pipelineview.Layout, opts RenderOpts) RenderResult {
	st := opts.Style
	if st.StageFontSize <= 0 {
		st = DefaultStyle()
	}

	sm := c.CurrentApplicationState.StateManager
	scale, offX, offY, canvasW, canvasH := fit(lay, opts.CanvasW, opts.CanvasH)
	tf := func(p pipelineview.Point) (x, y float32) {
		return float32(p.X*scale + offX), float32(p.Y*scale + offY)
	}
	fscale := float32(scale)

	wis := c.NewWidgetIdStack()
	var res RenderResult
	for range c.IdScope(wis.PrepareHighEntropy(idBase)) {
		// Previous-frame interaction drives this frame's highlight.
		for range c.IdScope(wis.PrepareStr("nodes")) {
			for _, n := range lay.Nodes {
				resp := sm.GetResponse(widgethandle.Make(wis.PrepareStr(n.ID).Derive()))
				if resp.HasHovered() {
					res.Hovered = n.ID
				}
				if resp.HasPrimaryClicked() {
					res.Clicked = n.ID
				}
			}
		}
		hoveredEdge := -1
		for range c.IdScope(wis.PrepareStr("edges")) {
			for i := range lay.Edges {
				if sm.GetResponse(widgethandle.Make(wis.PrepareSeq(uint64(i)).Derive())).HasHovered() {
					hoveredEdge = i
				}
			}
		}
		res.BackgroundClicked = res.Clicked == "" &&
			sm.GetResponse(widgethandle.Make(wis.PrepareStr("canvas").Derive())).HasPrimaryClicked()

		// Edges first, so nodes paint over the line ends; the halos of the
		// edges pointed at, directly or through one of their nodes, under
		// all of them.
		widths := make([]float32, len(lay.Edges))
		for i, e := range lay.Edges {
			widths[i] = st.EdgeStrokeW
			if opts.EdgeWidth != nil {
				if w, ok := opts.EdgeWidth(e.From.Key(), e.To.Key(), e.Volume); ok {
					widths[i] = w
				}
			}
			touched := res.Hovered != "" && (e.From.Key() == res.Hovered || e.To.Key() == res.Hovered)
			if i == hoveredEdge || touched {
				drawHalo(e.Points, tf, mix(st.Background, st.Highlight, haloShare), widths[i]+haloExtraW, st.CornerR*fscale)
			}
		}
		for i, e := range lay.Edges {
			col := edgeColor(st, e)
			if opts.EdgeStroke != nil {
				if c2, ok := opts.EdgeStroke(e.From.Key(), e.To.Key()); ok {
					col = c2
				}
			}
			ew := widths[i]
			drawOrtho(e.Points, tf, col, ew, st.CornerR*fscale, e.Dashed)
			if e.LabelPos != nil && e.Label != "" {
				lx, ly := tf(*e.LabelPos)
				if e.Kind == pipelineview.EdgeSide {
					// Side edges are short vertical drops in a tight band —
					// a centred-above label collides with the boxes. Set it
					// beside the wire instead, like a schematic net label.
					c.PaintText(lx+4*fscale+ew/2, ly, 0, 1, e.Label, st.EdgeFontSize*fscale, st.EdgeText).Send()
				} else {
					c.PaintText(lx, ly-3*fscale-ew/2, 1, 2, e.Label, st.EdgeFontSize*fscale, st.EdgeText).Send()
				}
			}
		}

		stageFontPt := st.StageFontSize
		if lay.FontSize > 0 {
			stageFontPt = float32(lay.FontSize)
		}
		endFontPt := stageFontPt * 0.85
		for _, n := range lay.Nodes {
			cx, cy := tf(n.Center)
			w := float32(n.W * scale)
			h := float32(n.H * scale)
			fill := st.StageFill
			txt := st.StageText
			fontPt := stageFontPt
			if n.Kind == pipelineview.NodeEndpoint {
				fill = st.EndpointFill
				txt = st.EndpointText
				fontPt = endFontPt
			}
			if opts.NodeFill != nil {
				if c2, ok := opts.NodeFill(n.ID); ok {
					fill = c2
				}
			}
			if opts.NodeText != nil {
				if c2, ok := opts.NodeText(n.ID); ok {
					txt = c2
				}
			}
			isQueue := n.Kind == pipelineview.NodeEndpoint && n.EKind == pipelineview.EndpointQueue
			switch {
			case n.Kind == pipelineview.NodeStage && n.Shape == pipelineview.StageChevron:
				xs, ys := chevronOutline(cx-w/2, cy-h/2, cx+w/2, cy+h/2, float32(pipelineview.ChevronInset*scale))
				c.PaintPolygonFilled(xs, ys, fill).Concave().Send()
				c.PaintPolyline(append(xs, xs[0]), append(ys, ys[0]), st.StageStroke, st.StageStrokeW).Send()
			case n.Kind == pipelineview.NodeStage:
				minX, minY, maxX, maxY := cx-w/2, cy-h/2, cx+w/2, cy+h/2
				c.PaintRectFilled(minX, minY, maxX, maxY, st.Rounding, fill).Send()
				c.PaintRectStroke(minX, minY, maxX, maxY, st.Rounding, st.StageStroke, st.StageStrokeW).Send()
			case isQueue:
				side := float32(pipelineview.QueueCellSize * scale)
				for _, x := range queueCells(cx, fscale) {
					c.PaintRectFilled(x, cy-side/2, x+side, cy+side/2, side*queueCellRounding, fill).Send()
					c.PaintRectStroke(x, cy-side/2, x+side, cy+side/2, side*queueCellRounding, st.EndpointStroke, st.StageStrokeW).Send()
				}
			default:
				drawEndpointGlyph(n.EKind, cx, cy, w, h, fill, st.EndpointStroke, st.StageStrokeW)
			}
			switch {
			case n.ID == opts.Selected:
				c.PaintRectStroke(cx-w/2-3, cy-h/2-3, cx+w/2+3, cy+h/2+3, st.Rounding+3, st.Highlight, styletokens.StrokeStrong).Send()
			case n.ID == res.Hovered:
				c.PaintRectStroke(cx-w/2-2, cy-h/2-2, cx+w/2+2, cy+h/2+2, st.Rounding+2, st.Hover, styletokens.StrokeRegular).Send()
			}
			if isQueue {
				// The boxes hold the centre line; the label goes over them
				// and the sublabel under them.
				off := float32((pipelineview.QueueCellSize/2 + pipelineview.QueueTextGap) * scale)
				c.PaintText(cx, cy-off, 1, 2, n.Label, fontPt*fscale, txt).Send()
				if n.Sublabel != "" {
					c.PaintText(cx, cy+off, 1, 0, n.Sublabel, fontPt*0.85*fscale, st.EndpointSub).Send()
				}
			} else if n.Sublabel != "" {
				// Stack the two lines around the centre: label bottom-anchored
				// just above it, sublabel top-anchored just below.
				c.PaintText(cx, cy+1*fscale, 1, 2, n.Label, fontPt*fscale, txt).Send()
				c.PaintText(cx, cy+1*fscale, 1, 0, n.Sublabel, fontPt*0.85*fscale, st.EndpointSub).Send()
			} else {
				c.PaintText(cx, cy, 1, 1, n.Label, fontPt*fscale, txt).Send()
			}
		}

		// Port pins on top of the stage borders, class-tinted.
		for _, pin := range lay.Pins {
			px, py := tf(pin.Pos)
			c.PaintCircleFilled(px, py, st.PinRadius*fscale, classColor(st, pin.Class)).Send()
		}

		// Hit regions, of which the last declared under the pointer wins:
		// a port over its stage, a stage over the edges that end at it.
		for range c.IdScope(wis.PrepareStr("edges")) {
			for i := range lay.Edges {
				e := &lay.Edges[i]
				xs, ys := bandOutline(e.Points, tf, max(widths[i]/2+2, minEdgeGrab))
				c.PaintHitPolygon(wis.PrepareSeq(uint64(i)), xs, ys).
					Label(edgeName(lay, e)).Tooltip(edgeTip(e, opts.FormatVolume)).Send()
			}
		}
		for range c.IdScope(wis.PrepareStr("nodes")) {
			for i := range lay.Nodes {
				n := &lay.Nodes[i]
				cx, cy := tf(n.Center)
				w, h := float32(n.W*scale), float32(n.H*scale)
				tip := nodeTip(lay, n)
				if opts.NodeTooltip != nil {
					tip = joinLines(tip, opts.NodeTooltip(n.ID))
				}
				hit := c.PaintHitRect(wis.PrepareStr(n.ID), cx-w/2, cy-h/2, cx+w/2, cy+h/2).Label(n.Label).Tooltip(tip)
				if opts.Focusable {
					hit = hit.Focusable()
				}
				hit.Send()
			}
		}
		for range c.IdScope(wis.PrepareStr("ports")) {
			for i, pin := range lay.Pins {
				px, py := tf(pin.Pos)
				c.PaintHitCircle(wis.PrepareSeq(uint64(i)), px, py, st.PinRadius*fscale+2).
					Label(pin.Port).Tooltip(className(pin.Class) + " of " + lay.LabelOf(pin.Stage)).Send()
			}
		}

		c.PaintCanvas(wis.PrepareStr("canvas"), canvasW, canvasH).
			Background(st.Background).Sense(true, false, true).Send()
	}
	return res
}

func classColor(st Style, cl pipelineview.PortClass) color.Color {
	switch cl {
	case pipelineview.PortDiagnostic:
		return st.DiagStroke
	case pipelineview.PortConfig:
		return st.ConfigStroke
	case pipelineview.PortArtifact:
		return st.ArtifactStroke
	}
	return st.SpineStroke
}

func edgeColor(st Style, e pipelineview.EdgeLayout) color.Color {
	switch e.Kind {
	case pipelineview.EdgeFeedback:
		return st.FeedbackStroke
	case pipelineview.EdgeSide:
		return classColor(st, e.Class)
	}
	return st.SpineStroke
}

// What a person points at on an edge: half the band around its line that
// answers, and the halo that shows the edge along its whole length.
const (
	minEdgeGrab float32 = 5
	haloExtraW  float32 = 6
	haloShare   float32 = 0.33
)

// mix is an opaque colour between two: a translucent halo would show every
// joint of its polyline as a darker spot.
func mix(from color.Color, to color.Color, share float32) color.Color {
	a, b := from.Literal(), to.Literal()
	var out uint32 = 0xff
	for shift := 8; shift <= 24; shift += 8 {
		ca, cb := float32(a>>shift&0xff), float32(b>>shift&0xff)
		out |= uint32(ca+(cb-ca)*share+0.5) << shift
	}
	return color.Hex(out)
}

// nodeTip says what a node takes and gives, and for an endpoint what it is.
func nodeTip(lay *pipelineview.Layout, n *pipelineview.NodeLayout) (tip string) {
	if n.Kind == pipelineview.NodeEndpoint {
		tip = endpointName(n.EKind)
	}
	in, out := lay.Links(n.ID)
	var from, to, loops []string
	for _, l := range in {
		if l.Node != n.ID {
			from = append(from, linkText(l))
		}
	}
	for _, l := range out {
		if l.Node == n.ID {
			loops = append(loops, l.Via)
			continue
		}
		to = append(to, linkText(l))
	}
	if len(from) > 0 {
		tip = joinLines(tip, "from "+strings.Join(from, ", "))
	}
	if len(to) > 0 {
		tip = joinLines(tip, "to "+strings.Join(to, ", "))
	}
	for _, l := range loops {
		tip = joinLines(tip, withVia("runs again on its own output", l))
	}
	return
}

func linkText(l pipelineview.Link) string { return withVia(l.Label, l.Via) }

func withVia(s string, via string) string {
	if via == "" {
		return s
	}
	return s + " (" + via + ")"
}

func edgeName(lay *pipelineview.Layout, e *pipelineview.EdgeLayout) string {
	return lay.LabelOf(e.From.Key()) + " → " + lay.LabelOf(e.To.Key())
}

// edgeTip is what an edge's label, width, colour and dashes stand for, in
// words.
func edgeTip(e *pipelineview.EdgeLayout, format func(volume float64) string) (tip string) {
	tip = e.Label
	if e.Volume > 0 && format != nil {
		tip = joinLines(tip, format(e.Volume))
	}
	switch {
	case e.Kind == pipelineview.EdgeSide:
		tip = joinLines(tip, withVia(className(e.Class), e.From.Port+e.To.Port))
	case e.Kind == pipelineview.EdgeSkip:
		tip = joinLines(tip, "passes the stages between")
	case e.From.Key() == e.To.Key():
		tip = joinLines(tip, "runs again on its own output")
	case e.Kind == pipelineview.EdgeFeedback:
		tip = joinLines(tip, "goes back to an earlier stage")
	}
	return
}

func className(cl pipelineview.PortClass) string {
	switch cl {
	case pipelineview.PortDiagnostic:
		return "diagnostic output"
	case pipelineview.PortConfig:
		return "configuration input"
	case pipelineview.PortArtifact:
		return "written result"
	}
	return "main flow"
}

func endpointName(kind pipelineview.EndpointKind) string {
	switch kind {
	case pipelineview.EndpointStore:
		return "store"
	case pipelineview.EndpointStream:
		return "stream"
	case pipelineview.EndpointNull:
		return "discarded"
	case pipelineview.EndpointQueue:
		return "queue"
	}
	return "file"
}

func joinLines(a string, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n" + b
}

// bandOutline is the closed outline of the band of the given half width
// around an orthogonal polyline: out along one side, back along the other,
// mitred at the corners.
func bandOutline(pts []pipelineview.Point, tf func(pipelineview.Point) (float32, float32), half float32) (xs []float32, ys []float32) {
	n := len(pts)
	if n < 2 {
		return
	}
	px, py := make([]float32, n), make([]float32, n)
	for i, p := range pts {
		px[i], py[i] = tf(p)
	}
	xs, ys = make([]float32, 2*n), make([]float32, 2*n)
	for i := range n {
		// The offset to the left of the way: the sum of both runs' normals
		// at a right-angled corner, one run's where the line is straight or
		// ends.
		var ox, oy float32
		if i > 0 {
			dx, dy := norm(px[i]-px[i-1], py[i]-py[i-1])
			ox, oy = -dy, dx
		}
		if i+1 < n {
			dx, dy := norm(px[i+1]-px[i], py[i+1]-py[i])
			if i == 0 || ox*-dy+oy*dx < 0.5 {
				ox, oy = ox-dy, oy+dx
			}
		}
		xs[i], ys[i] = px[i]+ox*half, py[i]+oy*half
		xs[2*n-1-i], ys[2*n-1-i] = px[i]-ox*half, py[i]-oy*half
	}
	return
}

func fit(lay *pipelineview.Layout, targetW, targetH float32) (scale, offX, offY float64, canvasW, canvasH float32) {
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
	scale = min(float64(targetW)/w, float64(targetH)/h, 1)
	offX = (float64(targetW) - w*scale) / 2
	offY = (float64(targetH) - h*scale) / 2
	return scale, offX, offY, targetW, targetH
}

// drawOrtho paints an orthogonal polyline with rounded interior corners (a
// quarter cubic Bézier per corner) and a filled arrow head on the final
// segment. Dashed edges keep sharp corners — a dash pattern cannot follow a
// Bézier — and use the dashed-line primitive per segment.
func drawOrtho(pts []pipelineview.Point, tf func(pipelineview.Point) (float32, float32), col color.Color, strokeW float32, cornerR float32, dashed bool) {
	if len(pts) < 2 {
		return
	}
	xs := make([]float32, len(pts))
	ys := make([]float32, len(pts))
	for i, p := range pts {
		xs[i], ys[i] = tf(p)
	}
	// The stroke ends at the head's base, not at the tip: a stroke drawn to
	// the tip is wider than the triangle near its point, so a thick edge
	// would show its own blunt end there and the head would read as sitting
	// back from the target.
	last := len(xs) - 1
	dx, dy := norm(xs[last]-xs[last-1], ys[last]-ys[last-1])
	if dx == 0 && dy == 0 {
		return
	}
	headLen, headHalfW := headSize(strokeW)
	tipX, tipY := xs[last], ys[last]
	xs[last], ys[last] = headBase(xs[last-1], ys[last-1], tipX, tipY, headLen)
	if dashed {
		for i := 0; i+1 < len(xs); i++ {
			c.PaintDashedLine(xs[i], ys[i], xs[i+1], ys[i+1], 6, 4, col, strokeW).Send()
		}
	} else {
		strokeOrtho(xs, ys, col, strokeW, cornerR)
	}
	// Arrow head: a solid triangle whose tip is the final point, oriented
	// along the final segment, standing on the base the stroke ends at.
	bxp, byp := xs[last], ys[last]
	px, py := -dy*headHalfW, dx*headHalfW
	c.PaintPolygonFilled(
		[]float32{tipX, bxp + px, bxp - px},
		[]float32{tipY, byp + py, byp - py}, col).Send()
}

// strokeOrtho strokes an orthogonal polyline with rounded interior corners.
func strokeOrtho(xs []float32, ys []float32, col color.Color, strokeW float32, cornerR float32) {
	last := len(xs) - 1
	curX, curY := xs[0], ys[0]
	for i := 1; i+1 < len(xs); i++ {
		inDX, inDY := norm(xs[i]-xs[i-1], ys[i]-ys[i-1])
		outDX, outDY := norm(xs[i+1]-xs[i], ys[i+1]-ys[i])
		inLen := hyp(xs[i]-curX, ys[i]-curY)
		outLen := hyp(xs[i+1]-xs[i], ys[i+1]-ys[i])
		r := cornerR
		if inLen/2 < r {
			r = inLen / 2
		}
		if outLen/2 < r {
			r = outLen / 2
		}
		ax, ay := xs[i]-inDX*r, ys[i]-inDY*r
		bx, by := xs[i]+outDX*r, ys[i]+outDY*r
		if hyp(ax-curX, ay-curY) > 0.5 {
			c.PaintLine(curX, curY, ax, ay, col, strokeW).Send()
		}
		if r > 0.5 {
			c.PaintCubicBezier(ax, ay, xs[i], ys[i], xs[i], ys[i], bx, by, col, strokeW).Send()
		}
		curX, curY = bx, by
	}
	if hyp(xs[last]-curX, ys[last]-curY) > 0.5 {
		c.PaintLine(curX, curY, xs[last], ys[last], col, strokeW).Send()
	}
}

// drawHalo marks an edge along its whole length, under its own stroke.
func drawHalo(pts []pipelineview.Point, tf func(pipelineview.Point) (float32, float32), col color.Color, strokeW float32, cornerR float32) {
	if len(pts) < 2 {
		return
	}
	xs, ys := make([]float32, len(pts)), make([]float32, len(pts))
	for i, p := range pts {
		xs[i], ys[i] = tf(p)
	}
	strokeOrtho(xs, ys, col, strokeW, cornerR)
}

// headSize is the arrow head's length along the edge and half its width
// across it, for a stroke width. The head grows with the stroke, so a
// volume-thickened edge does not end in a pin; at the default stroke width
// both clamp to their floors.
func headSize(strokeW float32) (headLen, headHalfW float32) {
	headLen = max(float32(8.0), strokeW*3.5)
	headHalfW = max(float32(3.6), strokeW*1.7)
	return
}

// headBase is the point headLen before the tip along the final segment
// from (x0, y0) to the tip: where the stroke ends and the head begins. A
// segment shorter than the head yields its own start, so the head never
// reaches back past the previous corner.
func headBase(x0, y0, tipX, tipY, headLen float32) (bx, by float32) {
	segLen := hyp(tipX-x0, tipY-y0)
	if segLen <= headLen {
		return x0, y0
	}
	dx, dy := norm(tipX-x0, tipY-y0)
	bx, by = tipX-dx*headLen, tipY-dy*headLen
	return
}

func hyp(dx, dy float32) float32 {
	return float32(math.Hypot(float64(dx), float64(dy)))
}

func norm(dx, dy float32) (nx, ny float32) {
	l := hyp(dx, dy)
	if l == 0 {
		return 0, 0
	}
	return dx / l, dy / l
}

// queueCellRounding is the corner radius of a queue endpoint's box, as a
// fraction of its side.
const queueCellRounding = 0.3

// chevronOutline is a chevron stage's outline inside the box (l, t)-(r, b),
// clockwise from its north-west corner: the east edge comes to a point at
// mid-height and the west edge is notched to the same depth. inset is
// clamped so the notch and the point never cross.
func chevronOutline(l, t, r, b float32, inset float32) (xs []float32, ys []float32) {
	inset = min(inset, (r-l)/3)
	cy := (t + b) / 2
	xs = []float32{l, r - inset, r, r - inset, l, l + inset}
	ys = []float32{t, t, cy, b, b, cy}
	return
}

// queueCells is the west edge of each box of a queue endpoint centred on
// cx, at the fit scale.
func queueCells(cx float32, scale float32) (lefts []float32) {
	side := float32(pipelineview.QueueCellSize) * scale
	step := side + float32(pipelineview.QueueCellGap)*scale
	x := cx - float32(pipelineview.QueueRowWidth())*scale/2
	lefts = make([]float32, pipelineview.QueueCells)
	for i := range lefts {
		lefts[i] = x + float32(i)*step
	}
	return
}

// drawEndpointGlyph paints the endpoint shape for kind at centre (cx, cy)
// with full size (w, h): document (dog-eared rectangle), cylinder,
// parallelogram, or discard (circle + slash).
func drawEndpointGlyph(kind pipelineview.EndpointKind, cx, cy, w, h float32, fill, stroke color.Color, strokeW float32) {
	l, t, r, b := cx-w/2, cy-h/2, cx+w/2, cy+h/2
	switch kind {
	case pipelineview.EndpointStore:
		// Cap the ellipse caps so a taller cylinder grows its body (where the
		// text lives), not its lids.
		ry := min(h*0.16, 7)
		c.PaintEllipseFilled(cx, b-ry, w/2, ry, fill).Send()
		c.PaintEllipseStroke(cx, b-ry, w/2, ry, stroke, strokeW).Send()
		c.PaintRectFilled(l, t+ry, r, b-ry, 0, fill).Send()
		c.PaintLine(l, t+ry, l, b-ry, stroke, strokeW).Send()
		c.PaintLine(r, t+ry, r, b-ry, stroke, strokeW).Send()
		c.PaintEllipseFilled(cx, t+ry, w/2, ry, fill).Send()
		c.PaintEllipseStroke(cx, t+ry, w/2, ry, stroke, strokeW).Send()
	case pipelineview.EndpointStream:
		s := w * 0.10
		xsP := []float32{l + s, r, r - s, l}
		ysP := []float32{t, t, b, b}
		c.PaintPolygonFilled(xsP, ysP, fill).Send()
		c.PaintPolyline([]float32{l + s, r, r - s, l, l + s}, []float32{t, t, b, b, t}, stroke, strokeW).Send()
	case pipelineview.EndpointNull:
		rad := h / 2
		c.PaintCircleFilled(cx, cy, rad, fill).Send()
		c.PaintCircleStroke(cx, cy, rad, stroke, strokeW).Send()
		k := rad * 0.7071
		c.PaintLine(cx-k, cy+k, cx+k, cy-k, stroke, strokeW).Send()
	default: // EndpointFile
		ear := h * 0.30
		xsP := []float32{l, r - ear, r, r, l}
		ysP := []float32{t, t, t + ear, b, b}
		c.PaintPolygonFilled(xsP, ysP, fill).Send()
		c.PaintPolyline([]float32{l, r - ear, r, r, l, l}, []float32{t, t, t + ear, b, b, t}, stroke, strokeW).Send()
		c.PaintPolyline([]float32{r - ear, r - ear, r}, []float32{t, t + ear, t + ear}, stroke, strokeW).Send()
	}
}
