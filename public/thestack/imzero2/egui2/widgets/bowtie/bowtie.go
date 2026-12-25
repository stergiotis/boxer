package bowtie

import (
	"context"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph/goccyengine"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph/view"
)

// Options configures a Diagram. Every zero value is a default, and the
// Diagram re-reads Opts on every Render, so a change is an assignment.
type Options struct {
	// Engine lays the diagram out; nil takes goccyengine.Shared(). A change
	// takes effect at the next re-layout, which a model change triggers.
	Engine layeredgraph.Engine
	// FontSize is the node-label size in points; 0 takes 13.
	FontSize float64
	// HideLegend drops the status legend above the drawing.
	HideLegend bool
	// NoPanZoom keeps the drawing fitted to its box: no drag to pan, no
	// ctrl+scroll to zoom.
	NoPanZoom bool
	// Selected marks one element, for a host that keeps a selection: its box
	// is tinted and the path it is on is traced in the accent colour from end
	// to end. The zero value, ElementNone, marks nothing.
	Selected Element
}

// Events is what one Render reports. Hovered and Clicked are from the
// previous frame's input (the canvas's one-frame lag); the zero Element,
// Kind ElementNone, is nothing.
type Events struct {
	Hovered Element
	Clicked Element
	// Err is why nothing was drawn: a layout failure. The message is drawn
	// in place as well.
	Err error
}

// Diagram is a bow-tie diagram, a semi-retained widget (ADR-0267): it keeps
// the layout of the last model it drew and the pan and zoom across frames.
// Construct with New, call Render every frame.
type Diagram struct {
	// Opts is re-read on every Render.
	Opts Options

	ids      *c.WidgetIdStack
	scopeKey string

	graph     diagramGraph
	layout    *layeredgraph.Layout
	layoutKey string
	layoutErr error
	viewState view.ViewState
}

// defaultScopeKey is the scope an empty scopeKey takes.
const defaultScopeKey = "bowtie"

// defaultFontPt is the node-label size when Options.FontSize is unset, and
// topEventScale how much larger the top event's label is.
const (
	defaultFontPt = 13.0
	topEventScale = 1.3
)

// New builds a Diagram whose ids are scoped under scopeKey on ids; empty
// takes "bowtie". Two diagrams under one stack differ by scope key alone.
func New(ids *c.WidgetIdStack, scopeKey string, opts Options) (inst *Diagram) {
	if scopeKey == "" {
		scopeKey = defaultScopeKey
	}
	inst = &Diagram{Opts: opts, ids: ids, scopeKey: scopeKey}
	return
}

// Render draws m into a w×h canvas, the legend above it unless hidden. A nil
// or empty model draws a short message. The layout is recomputed only when
// the model's structure, names or statuses change; evidence is read every
// frame.
func (inst *Diagram) Render(m *Model, w, h float32) (ev Events) {
	ev.Hovered, ev.Clicked = noElement, noElement
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		if m == nil || (m.TopEvent == "" && len(m.Threats) == 0 && len(m.Consequences) == 0) {
			weak("Nothing to draw: the bow-tie has no top event and no paths.")
			return
		}
		inst.ensureLayout(m)
		if inst.layout == nil {
			ev.Err = inst.layoutErr
			msg := "bow-tie layout unavailable"
			if inst.layoutErr != nil {
				msg += ": " + firstLine(inst.layoutErr.Error())
			}
			weak(msg)
			return
		}
		if !inst.Opts.HideLegend {
			inst.renderLegend(w)
		}
		res := view.Render(inst.ids.PrepareStr("canvas").Derive(), inst.layout, inst.renderOpts(m, w, h))
		ev.Hovered = inst.element(res.Hovered)
		ev.Clicked = inst.element(res.Clicked)
	}
	return
}

// RenderFill is Render sized to the pane: the room left in the enclosing Ui
// last frame, less the legend, with fallbackW × fallbackH until the probe
// answers.
func (inst *Diagram) RenderFill(m *Model, fallbackW, fallbackH float32) (ev Events) {
	w, h := fallbackW, fallbackH
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		if pw, ph, ok := c.CapturePaneSize(inst.ids.ProbeSeq("pane")); ok && pw > 0 {
			if chrome := inst.chromeH(pw); ph > chrome+minFillH {
				w, h = pw, ph-chrome
			}
		}
	}
	return inst.Render(m, w, h)
}

// legendH is what RenderFill holds back for the legend row and hintRowH for
// the gesture hint where that takes a row of its own; minFillH is the smallest
// drawing it will size to the pane rather than fall back.
const (
	legendH  float32 = 34
	hintRowH float32 = 24
	minFillH float32 = 80
)

// chromeH is the height above a drawing w wide.
func (inst *Diagram) chromeH(w float32) (h float32) {
	if inst.Opts.HideLegend {
		return 0
	}
	h = legendH
	if !inst.Opts.NoPanZoom && w < legendHintW {
		h += hintRowH
	}
	return
}

// ensureLayout re-lays-out when the graph's fingerprint moved. A failed
// layout is remembered under its key, so a broken engine is not retried
// every frame.
func (inst *Diagram) ensureLayout(m *Model) {
	g := buildGraph(m)
	fontPt := inst.Opts.FontSize
	if fontPt <= 0 {
		fontPt = defaultFontPt
	}
	key := g.key + "|" + formatFloat(fontPt)
	inst.graph = g
	if key == inst.layoutKey {
		return
	}
	inst.layoutKey = key
	inst.layout, inst.layoutErr = nil, nil
	eng := inst.Opts.Engine
	if eng == nil {
		shared, err := goccyengine.Shared()
		if err != nil {
			inst.layoutErr = err
			return
		}
		eng = shared
	}
	inst.layout, inst.layoutErr = eng.Layout(context.Background(), g.model, layeredgraph.LayoutOpts{
		RankDir:  layeredgraph.RankDirLeftRight,
		RankSep:  0.3,
		NodeSep:  0.45,
		FontSize: fontPt,
		NodeFontSize: func(weight float64) (pt float64, ok bool) {
			if weight > 0 {
				return fontPt * topEventScale, true
			}
			return
		},
	})
	if inst.layoutErr != nil {
		inst.layout = nil
	}
}

// element maps a node id the view reported back to the model.
func (inst *Diagram) element(id string) Element {
	if id == "" {
		return noElement
	}
	if el, ok := inst.graph.elementOf[id]; ok {
		return el
	}
	return noElement
}

// renderOpts styles the drawing: neutral nodes, the top event inverted, and
// each barrier's status line filled in its status tone with the ink that
// reads on it — the badge's solid look — above its name on the node's own fill.
func (inst *Diagram) renderOpts(m *Model, w, h float32) (opts view.RenderOpts) {
	hex := func(t styletokens.RGBA8) color.Color { return color.Hex(t.AsHex()) }
	st := view.DefaultStyle()
	// A barrier's title is its status. The view has one title band for the
	// whole drawing, so the band is left out and the node's own fill is the
	// tone, which the name's rows then cover.
	st.TitleFill = color.Color{}
	st.TitleText = hex(styletokens.ToneNeutral.TextOnFill())
	nameFill, pathFill := st.NodeFill, hex(styletokens.NeutralBgFaint)
	openFill := hex(styletokens.ToneError.Soft())
	selFill := hex(styletokens.AccentSubtle)
	sel := inst.Opts.Selected
	accent := hex(styletokens.AccentDefault)
	topFill, topInk := hex(styletokens.NeutralTextPrimary), hex(styletokens.NeutralBgPanel)
	opts = view.RenderOpts{
		Style:   st,
		CanvasW: w,
		CanvasH: h,
		NodeFill: func(id string) (col color.Color, ok bool) {
			el := inst.graph.elementOf[id]
			switch el.Kind {
			case ElementTopEvent:
				return topFill, true
			case ElementPath:
				if el == sel {
					return selFill, true
				}
				if p, found := pathOf(m, el); found && p.Open() {
					return openFill, true
				}
				return pathFill, true
			case ElementBarrier:
				if b, found := barrierOf(m, el); found {
					return hex(b.Status.Tone().Fill()), true
				}
			}
			return
		},
		NodeText: func(id string) (col color.Color, ok bool) {
			if inst.graph.elementOf[id].Kind == ElementTopEvent {
				return topInk, true
			}
			return
		},
		RowFill: func(nodeID, rowID string) (col color.Color, ok bool) {
			if inst.graph.elementOf[nodeID] == sel {
				return selFill, true
			}
			return nameFill, true
		},
		EdgeStroke: func(e *layeredgraph.EdgeLayout) (col color.Color, ok bool) {
			return accent, inst.onPath(e, sel)
		},
		EdgeWidth: func(e *layeredgraph.EdgeLayout) (w float32, ok bool) {
			return tracedEdgeW, inst.onPath(e, sel)
		},
		NodeRegion: func(id string) (r view.NodeRegion, ok bool) {
			return regionFor(m, inst.graph.elementOf[id])
		},
	}
	if !inst.Opts.NoPanZoom {
		opts.State = &inst.viewState
	}
	return
}

// tracedEdgeW is the width of the selected path's edges, in pixels: the path
// is told by its width as well as by the accent colour.
const tracedEdgeW float32 = 3

// onPath reports whether e is an edge of the path the element sel is on or
// is. Every edge has at least one end that is not the top event, and that end
// names the path.
func (inst *Diagram) onPath(e *layeredgraph.EdgeLayout, sel Element) bool {
	if sel.Kind != ElementPath && sel.Kind != ElementBarrier {
		return false
	}
	el := inst.graph.elementOf[e.From]
	if el.Kind == ElementTopEvent {
		el = inst.graph.elementOf[e.To]
	}
	return el.Kind != ElementNone && el.Kind != ElementTopEvent && el.Side == sel.Side && el.Path == sel.Path
}

// Widths under which the legend row has no room for its trailing notes: the
// gesture hint then takes a row of its own, since a narrow pane is where the
// drawing is small, and the reading direction is left out.
const (
	legendHintW      float32 = 720
	legendDirectionW float32 = 1200
)

// moved reports whether the person panned or zoomed the drawing.
func (inst *Diagram) moved() bool {
	v := &inst.viewState
	return (v.Zoom != 0 && v.Zoom != 1) || v.PanX != 0 || v.PanY != 0
}

// renderLegend names the four statuses as badges, in the colours, icons and
// labels the barriers carry; then the gestures, or, once the drawing has been
// moved, the way back to all of it; then the reading direction.
func (inst *Diagram) renderLegend(w float32) {
	for range c.HorizontalTop().KeepIter() {
		for _, s := range [...]StatusE{StatusEffective, StatusDegraded, StatusFailed, StatusUntested} {
			for range c.IdScope(inst.ids.PrepareSeq(uint64(s))) {
				badge.New(inst.ids.PrepareStr("status"), s.Label()).
					Tone(s.Tone()).Variant(badge.VariantSoft).Size(badge.SizeSm).Icon(s.Icon()).Send()
			}
		}
		if w >= legendHintW {
			inst.renderGestures()
		}
		if w >= legendDirectionW {
			weak("threats → prevention barriers → top event → mitigation barriers → consequences")
		}
	}
	if w < legendHintW && !inst.Opts.NoPanZoom {
		for range c.Horizontal().KeepIter() {
			inst.renderGestures()
		}
	}
}

// renderGestures names the gestures, or, once the drawing has been moved,
// offers the way back to all of it.
func (inst *Diagram) renderGestures() {
	switch {
	case inst.Opts.NoPanZoom:
	case inst.moved():
		if c.Button(inst.ids.PrepareStr("fit"), c.Atoms().Text("Fit").Keep()).Small().
			HoverText("Show the whole bow-tie again").SendResp().HasPrimaryClicked() {
			inst.viewState = view.ViewState{}
		}
	default:
		weak("drag to pan, ctrl+scroll to zoom")
	}
}

// pathOf resolves an element to the path it is, or is on.
func pathOf(m *Model, el Element) (p Path, ok bool) {
	if el.Kind != ElementPath && el.Kind != ElementBarrier {
		return
	}
	paths := m.Paths(el.Side)
	if el.Path < 0 || el.Path >= len(paths) {
		return
	}
	return paths[el.Path], true
}

// barrierOf resolves an element to its barrier.
func barrierOf(m *Model, el Element) (b Barrier, ok bool) {
	if el.Kind != ElementBarrier {
		return
	}
	p, ok := pathOf(m, el)
	if !ok || el.Barrier < 0 || el.Barrier >= len(p.Barriers) {
		return b, false
	}
	return p.Barriers[el.Barrier], true
}

// ---- hover, tooltip and accessible names

// regionFor is the hit region a node declares (view.RenderOpts.NodeRegion):
// its accessible name, which is the tooltip's first line, and the tooltip's
// body. A barrier is named by its name and says its status, evidence and
// place, a path its name and each of its barriers with its status, the top
// event its name and how many paths are open. Every element is
// a Tab stop; ok is false for a node that maps to no element.
func regionFor(m *Model, el Element) (r view.NodeRegion, ok bool) {
	switch el.Kind {
	case ElementBarrier:
		b, found := barrierOf(m, el)
		if !found {
			return
		}
		r.Label, r.Tooltip = b.Name, b.Status.Label()
		if b.Evidence != "" {
			r.Tooltip += "\n" + b.Evidence
		} else if b.Status != StatusUntested {
			r.Tooltip += "\nNo evidence recorded"
		}
		if p, _ := pathOf(m, el); len(p.Barriers) > 1 {
			r.Tooltip += "\nBarrier " + strconv.Itoa(el.Barrier+1) + " of " + strconv.Itoa(len(p.Barriers)) + " on " + p.Name
		}
	case ElementPath:
		p, found := pathOf(m, el)
		if !found {
			return
		}
		r.Label, r.Tooltip = p.Name, pathTip(p, el.Side)
	case ElementTopEvent:
		r.Label, r.Tooltip = m.TopEvent, "Top event"
		if n := m.OpenPaths(); n > 0 {
			r.Tooltip += "\n" + strconv.Itoa(n) + " of " + plural(len(m.Threats)+len(m.Consequences), "path") + " with no effective barrier"
		}
	default:
		return
	}
	r.Focusable, ok = true, true
	return
}

// pathTip is a path's tooltip: what it is, whether anything on it holds, and
// its barriers in the order the path meets them.
func pathTip(p Path, side SideE) string {
	what := "Threat"
	if side == SideMitigation {
		what = "Consequence"
	}
	if len(p.Barriers) == 0 {
		return what + " · no barrier on its path"
	}
	tip := what + " · " + plural(len(p.Barriers), "barrier") + " in series"
	if p.Open() {
		tip += ", none effective"
	}
	for i, b := range p.Barriers {
		tip += "\n" + strconv.Itoa(i+1) + ". " + b.Name + ": " + strings.ToLower(b.Status.Label())
	}
	return tip
}

// ---- small helpers

// weak draws a one-line note in the weak small style the panes use for an
// empty or failed state.
func weak(msg string) {
	for rt := range c.RichTextLabel(msg) {
		rt.Small().Weak()
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func formatFloat(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}
