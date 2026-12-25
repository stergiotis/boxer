// Package view draws a sankey.Layout as implot custom items (ADR-0159).
// It is the imzero2-facing half of the flow widget: the sankey package stays
// UI-free, and this package is the only one that imports the egui2 bindings.
//
// implot owns the frame. The layout lives in a unit box, both axes are pinned
// to [0,1], and every mark is projected through the frame transform inside a
// Custom closure — so pan, pointer-anchored wheel zoom, box-zoom and
// double-click fit all work without this package implementing any of them.
// The one thing it does owe the lane is the diagram's extent: custom items do
// not contribute to auto-fit, so Draw declares the unit box with IncludeX /
// IncludeY, without which a fit would silently fit to nothing.
//
// Hit tests are in plot space for the same reason: they read HoverPlotPos and
// Clicked and probe the layout directly, so they stay correct at any zoom.
//
// There is no new IDL surface. Ribbons take one of two existing routes —
// a concave filled polygon per ribbon, or the whole diagram as one batched
// rect call (see FillMode) — and both sample the same geometry the hit test
// uses.
package view

import (
	"math"
	"slices"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sankey"
)

// FillMode selects how ribbons reach the painter. Both routes draw the same
// sampled geometry (ADR-0159 SD2).
type FillMode uint8

const (
	// FillPolygon emits one concave filled polygon per ribbon, outlined with
	// a hairline of its own colour. The hairline is not decoration: a mesh
	// fill bypasses epaint's feathering, so without it the ribbon edge is
	// unantialiased.
	//
	// A concave fill becomes an egui Mesh. The screenshot tour's SVG
	// exporter handles that (one polygon per triangle), but the headless
	// scene lane does not, so a ribbon drawn this way leaves no geometry
	// there — use FillColumns when the output is headed for that lane
	// (ADR-0159 SD5).
	FillPolygon FillMode = iota
	// FillColumns rasterizes every ribbon in the diagram as ~2 px vertical
	// strips in a single batched rect call, which is also what carries a
	// source-to-target gradient at no extra cost. It stair-steps where a
	// ribbon edge is steep, so the two boundary curves are stroked over it:
	// the fill is one opcode for the whole diagram, the outlines two more per
	// ribbon.
	//
	// Everything it emits is ordinary rects and polylines, so unlike
	// FillPolygon it renders in every export lane (ADR-0159 SD5).
	FillColumns
)

// HitKind says what a Hit refers to. HitNone is the zero value, so a Hit that
// nobody set means "nothing" — which is what keeps index 0 addressable
// without a sentinel. A pair of -1-defaulted indices cannot: its zero value
// reads as "node 0", and every consumer then has to remember to fold that
// away. icicle/view avoids the same trap with an Ok bool for its single kind.
type HitKind uint8

const (
	// HitNone is nothing under the pointer.
	HitNone HitKind = iota
	// HitNode is a node bar. A bar wins over a ribbon underneath it.
	HitNode
	// HitLink is a ribbon.
	HitLink
)

// Hit is what a pointer is over, in layout terms. The zero value is nothing.
type Hit struct {
	Kind HitKind
	// Index is into Layout.Nodes or Layout.Links according to Kind, and is
	// meaningless when Kind is HitNone.
	Index int32
}

// NodeHit and LinkHit name the two things a pointer can be over. The
// constructor idiom mirrors icicle/view's NodeHit, so the two widgets on this
// lane read the same way.
func NodeHit(i int) Hit { return Hit{Kind: HitNode, Index: int32(i)} }

// LinkHit is NodeHit for a ribbon.
func LinkHit(i int) Hit { return Hit{Kind: HitLink, Index: int32(i)} }

// Node returns the node index this hit refers to, or -1 when it refers to
// something else.
func (h Hit) Node() int {
	if h.Kind == HitNode {
		return int(h.Index)
	}
	return -1
}

// Link returns the link index this hit refers to, or -1.
func (h Hit) Link() int {
	if h.Kind == HitLink {
		return int(h.Index)
	}
	return -1
}

// None reports that nothing is under the pointer.
func (h Hit) None() bool { return h.Kind == HitNone }

// Opts configures one draw. The zero value is usable: concave-polygon
// ribbons, no legend, labels shown, default palette, nothing highlighted.
type Opts struct {
	// Fill selects the ribbon route.
	Fill FillMode
	// Samples is how finely each ribbon edge is sampled. 0 means
	// sankey.DefaultSamples. FillColumns raises it to about one strip every
	// two pixels, so this is effectively a floor there.
	Samples int
	// Gradient tints each ribbon from its source colour to its target
	// colour. FillColumns only — a single polygon has one colour.
	Gradient bool
	// Hover is what Probe returned this frame. Hovering emphasises a ribbon
	// and dims the rest. The zero value is "nothing", so Opts{} highlights
	// nothing rather than node 0.
	Hover Hit
	// Selected stays emphasised regardless of the pointer — hosts use it for
	// click-to-pin.
	Selected Hit
	// Layers gives the three drawing layers (flows, nodes, labels) labelled
	// custom items, so implot's legend renders a row per layer with a
	// visibility toggle. Off by default: the legend costs plot area, and a
	// flow diagram is largely self-labelling.
	Layers bool
	// HideLabels suppresses the node labels entirely.
	HideLabels bool
	// FontSize for node labels; 0 means defaultFontSize.
	FontSize float32
	// FormatValue writes a value, unit included, "45.2 TWh". With it set a
	// node's label carries the node's value where there is room for both,
	// and the tooltip uses it too; nil keeps labels to names and makes the
	// tooltip write the number and the layout's unit.
	FormatValue func(float64) string
	// NoTooltip suppresses the tooltip of the bar or ribbon under the
	// pointer, and with it the regions that give them accessible names.
	NoTooltip bool
	// ResetView puts the whole diagram back in view this frame, discarding a
	// pan or zoom — what a host's own button sets. Renderer.Zoomed says
	// whether there is one to discard.
	ResetView bool
	// RibbonAlpha is the alpha applied to ribbon fills, 0 meaning
	// defaultRibbonAlpha. Ribbons overlap, so they are translucent by
	// default.
	RibbonAlpha uint8
	// NodeColor overrides a node's colour; ok=false falls back to
	// NodeLayout.Color, then to the qualitative palette (ADR-0156).
	NodeColor func(n *sankey.NodeLayout) (rgba uint32, ok bool)
	// LinkColor overrides a ribbon's colour; ok=false falls back to
	// LinkLayout.Color, then to the source node's colour.
	LinkColor func(l *sankey.LinkLayout) (rgba uint32, ok bool)
}

const (
	defaultFontSize    = 11.0
	defaultRibbonAlpha = 0x99
	// dimAlpha is what a ribbon fades to while another one is emphasised.
	dimAlpha = 0x33
	// hairlineWeight is the ribbon outline's stroke, declared through
	// SetNextWeight so the lane can double it on legend hover.
	hairlineWeight = 1.0
	// labelGapPx is the space between a node bar and its label.
	labelGapPx = 5.0
	// minLabelBarPx is the shortest bar that still gets a label. Short bars
	// may be labelled because planLabels leaves out a label that would run
	// into one already placed; below this the bar itself is hard to see.
	minLabelBarPx = 2.0
	// labelRowFactor is a label's row height over its font size.
	labelRowFactor = 1.3
	// labelPadPx is how far the ground behind a label reaches past its text.
	labelPadPx = 2.0
	// labelGroundAlpha lets the ribbons show through that ground while the
	// text keeps its contrast on them.
	labelGroundAlpha = 0xb8
)

// Show opens a plot sized w×h, pins it to the unit box, probes the pointer,
// draws lay, and returns what the pointer was over. It is the straight-line
// entry point; a host that wants to add its own items to the same plot should
// drive implot itself and call Probe and Draw.
//
// clicked distinguishes a click that landed on nothing (click.None(), clicked
// true) from no click at all (clicked false) — the difference a host needs to
// implement click-to-pin with click-away-to-clear.
//
// The returned hover and click are one frame behind, like every register read.
func Show(ids *c.WidgetIdStack, title string, w float32, h float32, lay *sankey.Layout, opts Opts) (hover Hit, click Hit, clicked bool) {
	var r Renderer
	return r.Show(ids, title, w, h, lay, opts)
}

// Show is the Renderer method behind the free function, reusing this
// Renderer's buffers across frames.
func (r *Renderer) Show(ids *c.WidgetIdStack, title string, w float32, h float32, lay *sankey.Layout, opts Opts) (hover Hit, click Hit, clicked bool) {
	hover, click = Hit{}, Hit{}
	if lay == nil {
		return
	}
	for p := range implot.Scoped(ids, title, w, h) {
		Setup(p, opts)
		hover, click, clicked = r.Probe(p, lay, opts.Samples)
		r.zoomed = zoomed(p)
		opts.Hover = hover
		r.Draw(p, lay, opts)
	}
	return hover, click, clicked
}

// Zoomed reports whether the last Show drew less than the whole diagram.
func (r *Renderer) Zoomed() bool { return r.zoomed }

func zoomed(p *implot.Plot) bool {
	const eps = 1e-4
	for _, axis := range [2]implot.AxisE{implot.AxisX1, implot.AxisY1} {
		if lo, hi, ok := p.AxisLimits(axis); ok && (lo > eps || hi < 1-eps) {
			return true
		}
	}
	return false
}

// noTicks are ticks outside the unit box: the axes carry no quantity, so any
// drawn mark would be one to wonder about.
var (
	noTicks      = []float64{-1}
	noTickLabels = []string{""}
)

// Setup applies the axis configuration a flow diagram needs: both axes pinned
// to the unit box and their grid and labels suppressed. CondOnce, not
// CondAlways, so a pan or zoom sticks. Call it before Draw when driving
// implot yourself.
//
// The constraints bound where a gesture can go. All the geometry is inside
// the unit box, so there is nothing to see outside it, and without a bound a
// pan can leave the pane blank — which pairs badly with a fit that only works
// because Draw declares the extent for it.
func Setup(p *implot.Plot, opts Opts) {
	hidden := implot.AxisFlagsNoGrid | implot.AxisFlagsNoTickLabels
	p.SetupAxes("", "", hidden, hidden)
	p.SetupAxisTicks(implot.AxisX1, noTicks, noTickLabels)
	p.SetupAxisTicks(implot.AxisY1, noTicks, noTickLabels)
	cond := implot.CondOnce
	if opts.ResetView {
		cond = implot.CondAlways
	}
	p.SetupAxisLimits(implot.AxisX1, 0, 1, cond)
	p.SetupAxisLimits(implot.AxisY1, 0, 1, cond)
	p.SetupAxisLimitsConstraints(implot.AxisX1, 0, 1)
	p.SetupAxisLimitsConstraints(implot.AxisY1, 0, 1)
	if !opts.Layers {
		p.NoLegend()
	}
	// The corner readout would be a position in the unit box.
	p.NoMouseText()
}

// Probe resolves the pointer against the layout, in plot space. A node bar
// wins over a ribbon underneath it.
//
// clicked reports that a click happened at all, which is not the same as the
// click having hit something: a click on empty plot area returns an empty Hit
// with clicked true, and that is what clears a pinned selection.
func Probe(p *implot.Plot, lay *sankey.Layout, samples int) (hover Hit, click Hit, clicked bool) {
	var r Renderer
	return r.Probe(p, lay, samples)
}

// Probe is the Renderer method behind the free function. It samples every
// ribbon to resolve the pointer, so going through a Renderer kept across
// frames is what keeps that off the allocator — the free function builds a
// throwaway one and pays per frame.
func (r *Renderer) Probe(p *implot.Plot, lay *sankey.Layout, samples int) (hover Hit, click Hit, clicked bool) {
	hover, click = Hit{}, Hit{}
	if p == nil || lay == nil {
		return
	}
	scratch := &r.s.ribbon
	resolve := func(x float64, y float64) Hit {
		if n := lay.NodeAt(x, y); n >= 0 {
			return NodeHit(n)
		}
		if l := lay.LinkAt(x, y, samples, scratch); l >= 0 {
			return LinkHit(l)
		}
		return Hit{}
	}
	if x, y, ok := p.HoverPlotPos(); ok {
		hover = resolve(x, y)
	}
	if x, y, ok := p.Clicked(); ok {
		click, clicked = resolve(x, y), true
	}
	return hover, click, clicked
}

// Draw declares the diagram's custom items into p, in back-to-front order:
// ribbons, then node bars, then labels. Declaration order is z-order, so a
// host adding its own items can place them relative to these.
func Draw(p *implot.Plot, lay *sankey.Layout, opts Opts) {
	var r Renderer
	r.Draw(p, lay, opts)
}

// Draw is the Renderer method behind the free function, reusing this
// Renderer's buffers across frames.
func (r *Renderer) Draw(p *implot.Plot, lay *sankey.Layout, opts Opts) {
	if p == nil || lay == nil {
		return
	}
	st := &r.s
	st.prepare(lay, normalizeOpts(lay, opts))
	// Custom items do not contribute to auto-fit, so the extent has to be
	// declared or a double-click would fit to nothing — silently, leaving a
	// panned-away diagram with no way back.
	p.IncludeX(0)
	p.IncludeX(1)
	p.IncludeY(0)
	p.IncludeY(1)

	// A layer is anonymous unless the legend is on: label "" takes no legend
	// row. When it is on, the row's swatch is set from what the layer draws
	// rather than left on implot's series palette — these rows are toggles,
	// not series, and an unrelated palette slot beside "flows" says nothing.
	//
	// The diagram's own colours stay the diagram's: dc.Color arrives as the
	// swatch we just set and the closures ignore it, because a node's fill is
	// data (Opts.NodeColor, Node.Color, ADR-0156's palette) and not a slot
	// implot handed out.
	//
	// SetNextWeight pins the outline hairline at 1, which the lane doubles
	// while the layer's legend row is hovered — the built-in series emphasis,
	// for free, via dc.Weight.
	rep := st.representativeColor()
	layer := func(name string, swatch uint32, fn func(implot.DrawCtx)) {
		// The weight is set either way: without it an unlabelled item would
		// take the series default of 1.5 and the hairline would thicken
		// merely because the legend is off.
		p.SetNextWeight(hairlineWeight)
		if !opts.Layers {
			p.Custom("", fn)
			return
		}
		p.SetNextColor(swatch)
		p.Custom(name, fn)
	}
	layer("flows", withAlpha(rep, st.alpha), st.drawFlows)
	layer("nodes", withAlpha(rep, 0xff), st.drawNodes)
	if !opts.HideLabels {
		layer("labels", styletokens.NeutralTextPrimary.AsHex(), st.drawLabels)
	}
	if !opts.NoTooltip {
		p.Custom("", st.declareMarks)
	}
}

// representativeColor is the swatch a layer's legend row shows: the first
// node's resolved colour, so the row reflects whatever the caller's colour
// scheme actually produced rather than a fixed guess.
func (s *state) representativeColor() uint32 {
	if len(s.nodeCol) == 0 {
		return styletokens.NeutralTextPrimary.AsHex()
	}
	return s.nodeCol[0]
}

// normalizeOpts folds an out-of-range hit onto the empty one. A Selected
// pinned against a previous, larger layout would otherwise address whatever
// now sits at that index — a host swapping diagrams has to clear the pin, and
// this is what happens when it forgets. The zero Hit needs no folding: it
// already means nothing.
func normalizeOpts(lay *sankey.Layout, o Opts) Opts {
	o.Hover = normalizeHit(lay, o.Hover)
	o.Selected = normalizeHit(lay, o.Selected)
	return o
}

func normalizeHit(lay *sankey.Layout, h Hit) Hit {
	n := -1
	switch h.Kind {
	case HitNode:
		n = len(lay.Nodes)
	case HitLink:
		n = len(lay.Links)
	default:
		return Hit{}
	}
	if h.Index < 0 || int(h.Index) >= n {
		return Hit{}
	}
	return h
}

// Renderer owns the scratch buffers a draw needs, so a host that keeps one
// across frames allocates only on the first — the free Draw and Show
// functions build a throwaway Renderer per call, which is fine for a small
// diagram and wasteful for a large one in a render loop.
//
// One Renderer per diagram pane. The buffers are filled at declaration time
// and read by the Custom closures during End, so two diagrams sharing a
// Renderer in one frame would see the second overwrite the first's geometry.
type Renderer struct {
	s      state
	zoomed bool
}

// state carries the per-draw scratch buffers.
type state struct {
	lay      *sankey.Layout
	opts     Opts
	samples  int
	fontSize float32
	alpha    uint8
	nodeCol  []uint32
	// paletteRepeats is how many bars had to reuse a hue; see PaletteRepeats.
	paletteRepeats int
	// slots is the palette slot of each label that reached the palette.
	slots map[string]int
	// labels, order and spans are planLabels' result and scratch.
	labels []nodeLabel
	order  []int
	spans  [][2]float32
	ribbon sankey.Ribbon
	xs, ys []float32
	// batched rect scratch, FillColumns only
	rMinX, rMinY, rMaxX, rMaxY []float32
	rCols                      []uint32
}

// prepare re-points the state at this frame's layout and options, resolving
// the option defaults and the per-node colours. Buffers are kept.
func (s *state) prepare(lay *sankey.Layout, opts Opts) {
	s.lay, s.opts = lay, opts
	s.samples, s.fontSize, s.alpha = opts.Samples, opts.FontSize, opts.RibbonAlpha
	if s.samples < 1 {
		s.samples = sankey.DefaultSamples
	}
	if s.fontSize <= 0 {
		s.fontSize = defaultFontSize
	}
	if s.alpha == 0 {
		s.alpha = defaultRibbonAlpha
	}
	s.nodeCol = fit(s.nodeCol, len(lay.Nodes))
	// One slot per label rather than per bar: a category that appears at
	// several stages is one thing, and in one colour it can be followed.
	if s.slots == nil {
		s.slots = make(map[string]int, len(lay.Nodes))
	}
	clear(s.slots)
	s.paletteRepeats = 0
	for i := range lay.Nodes {
		slot, seen := s.slots[lay.Nodes[i].Label]
		if !seen {
			slot = len(s.slots)
		}
		col, usedPalette := s.resolveNodeColor(i, slot)
		s.nodeCol[i] = col
		if !usedPalette {
			continue
		}
		s.slots[lay.Nodes[i].Label] = slot
		if slot >= styletokens.QualitativeCycleLen {
			s.paletteRepeats++
		}
	}
}

// newState is the test and one-shot entry point: a fresh state, prepared.
func newState(lay *sankey.Layout, opts Opts) *state {
	s := &state{}
	s.prepare(lay, opts)
	return s
}

// resolveNodeColor applies the colour precedence for node i. slot is the one
// its label has or would get: how many labels have already reached the
// palette, which is what the cycle advances on —
// counting every node instead would burn hues on the ones a caller has already
// coloured and wrap that much sooner.
//
// The cycle is not keyed on the within-stage index either — that gives every
// single-node stage slot 0, collapsing a whole spine to one hue.
func (s *state) resolveNodeColor(i int, slot int) (rgba uint32, usedPalette bool) {
	n := &s.lay.Nodes[i]
	if s.opts.NodeColor != nil {
		if col, ok := s.opts.NodeColor(n); ok {
			return col, false
		}
	}
	if n.Color != 0 {
		return n.Color, false
	}
	return styletokens.QualitativeCycle(slot).AsHex(), true
}

// PaletteRepeats reports how many node bars fall back to a hue a bar of
// another label already carries, because the qualitative palette ran out.
// Bars that share a label share a hue on purpose and are not counted.
//
// The palette is seven entries and says so: ADR-0156's own guidance is that a
// consumer needing more should vary a second channel or encode something
// meaningful, not expect an eighth hue. A flow diagram routinely has more than
// seven nodes, and since a ribbon defaults to its source's colour the repeat
// lands on the flows too.
//
// This widget will not invent a hue, and will not darken one either — a shade
// tier reads as "related", which is a claim about the data, and it is not
// checked against the palette's contrast floor. It reports instead, the way
// the layout reports thin links, and Opts.NodeColor is how a host answers.
// Zero means every label is distinguishable, either from the palette or because
// the caller coloured it.
func PaletteRepeats(lay *sankey.Layout, opts Opts) int {
	if lay == nil {
		return 0
	}
	return newState(lay, normalizeOpts(lay, opts)).paletteRepeats
}

func (s *state) linkColor(i int) uint32 {
	l := &s.lay.Links[i]
	if s.opts.LinkColor != nil {
		if col, ok := s.opts.LinkColor(l); ok {
			return col
		}
	}
	if l.Color != 0 {
		return l.Color
	}
	return s.nodeCol[l.Source]
}

// emphasis reports the alpha a ribbon should carry: full while it is the
// pointer's or the selection's, dimmed while some other ribbon is, and the
// default otherwise. Hovering a node emphasises everything joined to it.
//
// layerHot is DrawCtx.Highlighted — the flows layer's own legend row is
// hovered, which asks for the whole layer at once. It wins over the dimming,
// since "show me the flows" is not a request to hide most of them.
func (s *state) emphasis(li int, layerHot bool) uint8 {
	if layerHot {
		return 0xff
	}
	return s.pointerEmphasis(li)
}

func (s *state) pointerEmphasis(li int) uint8 {
	l := &s.lay.Links[li]
	touches := func(h Hit) bool {
		switch h.Kind {
		case HitLink:
			return li == h.Link()
		case HitNode:
			return l.Source == h.Node() || l.Target == h.Node()
		}
		return false
	}
	if touches(s.opts.Hover) || touches(s.opts.Selected) {
		return 0xff
	}
	if s.focusActive() {
		return dimAlpha
	}
	return s.alpha
}

// focusActive reports whether anything is emphasised, which is what turns the
// dimming of everything else on.
func (s *state) focusActive() bool {
	return !s.opts.Hover.None() || !s.opts.Selected.None()
}

func withAlpha(rgba uint32, a uint8) uint32 { return (rgba &^ 0xff) | uint32(a) }

func (s *state) drawFlows(dc implot.DrawCtx) {
	if s.opts.Fill == FillColumns {
		s.drawFlowsColumns(dc)
		return
	}
	n := s.samples + 1
	s.xs = fit(s.xs, 2*n)
	s.ys = fit(s.ys, 2*n)
	for li := range s.lay.Links {
		s.lay.Links[li].Sample(s.samples, &s.ribbon)
		col := withAlpha(s.linkColor(li), s.emphasis(li, dc.Highlighted))
		// The outline runs along the top edge left to right, then back along
		// the bottom: one simple ring, which is what the ear clipper wants.
		for i := range n {
			s.xs[i] = dc.T.PxX(s.ribbon.Xs[i])
			s.ys[i] = dc.T.PxY(s.ribbon.Top[i])
			j := n + i
			k := n - 1 - i
			s.xs[j] = dc.T.PxX(s.ribbon.Xs[k])
			s.ys[j] = dc.T.PxY(s.ribbon.Bot[k])
		}
		c.PaintPolygonFilled(s.xs, s.ys, color.Hex(col)).
			Concave().
			Stroke(color.Hex(col), dc.Weight).
			Send()
	}
}

// drawFlowsColumns rasterizes every ribbon into one batched rect call. The
// sample count is raised so each strip is about two pixels wide, which is
// what keeps the stepped edge below notice.
func (s *state) drawFlowsColumns(dc implot.DrawCtx) {
	samples := s.samples
	if px := int(dc.AreaW / 2); px > samples {
		samples = min(px, 512)
	}
	s.rMinX, s.rMinY = s.rMinX[:0], s.rMinY[:0]
	s.rMaxX, s.rMaxY, s.rCols = s.rMaxX[:0], s.rMaxY[:0], s.rCols[:0]
	for li := range s.lay.Links {
		l := &s.lay.Links[li]
		l.Sample(samples, &s.ribbon)
		a := s.emphasis(li, dc.Highlighted)
		from := s.linkColor(li)
		to := from
		if s.opts.Gradient {
			to = s.nodeCol[l.Target]
			if s.opts.LinkColor == nil && l.Color == 0 {
				from = s.nodeCol[l.Source]
			}
		}
		for i := 0; i < samples; i++ {
			// Snap the column boundaries to whole pixels. Abutting rects at
			// fractional x each get a feathered edge, and at ribbon alpha the
			// half-covered seams read as vertical banding across the whole
			// diagram. Rounding is safe for tiling because neighbours share a
			// boundary value and so round identically; a column that collapses
			// to zero width simply drops out without opening a gap.
			x0 := float32(math.Round(float64(dc.T.PxX(s.ribbon.Xs[i]))))
			x1 := float32(math.Round(float64(dc.T.PxX(s.ribbon.Xs[i+1]))))
			if x1 <= x0 {
				continue
			}
			// Mid-segment edges: the strip is a rect standing in for a
			// trapezoid, so take the average of its two ends.
			top := (dc.T.PxY(s.ribbon.Top[i]) + dc.T.PxY(s.ribbon.Top[i+1])) / 2
			bot := (dc.T.PxY(s.ribbon.Bot[i]) + dc.T.PxY(s.ribbon.Bot[i+1])) / 2
			s.rMinX = append(s.rMinX, x0)
			s.rMaxX = append(s.rMaxX, x1)
			s.rMinY = append(s.rMinY, top) // plot y up, pixel y down
			s.rMaxY = append(s.rMaxY, bot)
			t := 0.0
			if samples > 1 {
				t = float64(i) / float64(samples-1)
			}
			s.rCols = append(s.rCols, withAlpha(lerpRGB(from, to, t), a))
		}
	}
	if len(s.rMinX) == 0 {
		return
	}
	c.PaintRectsFilled(s.rMinX, s.rMinY, s.rMaxX, s.rMaxY, color.ColorsFromU32(s.rCols)).Send()
	// Stroke the boundaries so the stepped fill edge reads as a curve.
	n := samples + 1
	s.xs = fit(s.xs, n)
	s.ys = fit(s.ys, n)
	for li := range s.lay.Links {
		s.lay.Links[li].Sample(samples, &s.ribbon)
		col := withAlpha(s.linkColor(li), s.emphasis(li, dc.Highlighted))
		for _, edge := range [2][]float64{s.ribbon.Top, s.ribbon.Bot} {
			for i := range n {
				s.xs[i] = dc.T.PxX(s.ribbon.Xs[i])
				s.ys[i] = dc.T.PxY(edge[i])
			}
			c.PaintPolyline(s.xs, s.ys, color.Hex(col), dc.Weight).Send()
		}
	}
}

func (s *state) drawNodes(dc implot.DrawCtx) {
	nn := len(s.lay.Nodes)
	s.rMinX, s.rMinY = fit(s.rMinX, nn), fit(s.rMinY, nn)
	s.rMaxX, s.rMaxY = fit(s.rMaxX, nn), fit(s.rMaxY, nn)
	s.rCols = fit(s.rCols, nn)
	for i := range s.lay.Nodes {
		n := &s.lay.Nodes[i]
		s.rMinX[i] = dc.T.PxX(n.X0)
		s.rMaxX[i] = dc.T.PxX(n.X1)
		s.rMinY[i] = dc.T.PxY(n.Y1) // plot top is the smaller pixel y
		s.rMaxY[i] = dc.T.PxY(n.Y0)
		s.rCols[i] = withAlpha(s.nodeCol[i], 0xff)
	}
	c.PaintRectsFilled(s.rMinX, s.rMinY, s.rMaxX, s.rMaxY, color.ColorsFromU32(s.rCols)).Send()
	// Selection is the accent role, not a bare white.
	ring := color.Hex(styletokens.AccentStrong.AsHex())
	for _, h := range [2]Hit{s.opts.Hover, s.opts.Selected} {
		// normalizeOpts has already dropped an index the layout cannot hold.
		if i := h.Node(); i >= 0 {
			c.PaintRectStroke(s.rMinX[i], s.rMinY[i], s.rMaxX[i], s.rMaxY[i], 0, ring, styletokens.StrokeRegular).Send()
		}
	}
}

// lerpRGB blends two 0xRRGGBBAA colours by t, keeping a's alpha channel
// (callers stamp the alpha afterwards).
func lerpRGB(a uint32, b uint32, t float64) uint32 {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b&^0xff | a&0xff
	}
	ch := func(shift uint) uint32 {
		av := float64((a >> shift) & 0xff)
		bv := float64((b >> shift) & 0xff)
		return uint32(av+(bv-av)*t) & 0xff
	}
	return ch(24)<<24 | ch(16)<<16 | ch(8)<<8 | a&0xff
}

// fit reslices s to length n, allocating only when its capacity cannot reach —
// the same scratch-buffer idiom the sampler runs on, which is what lets a
// Renderer kept across frames allocate only on its first. The contents are not
// cleared: every caller writes all n entries before reading any.
func fit[T any](s []T, n int) []T {
	return slices.Grow(s[:0], n)[:n]
}
