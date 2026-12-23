// Package capinspector renders the capability detail / schematic that
// the items of the desktop's System menu open on click. One App per
// window; the carousel pushes a selectedCap onto an internal queue
// before opening so the next-allocated App captures the right
// initial selection.
//
// Phase 1 (this package): static descriptions per cap + a schematic of
// the App over one card per capability listing its backends, sized by
// Graphviz dot in-process, packed into a grid as wide as the panel and
// painted through the layeredgraph widget (ADR-0069, see archgraph.go).
// The layouts are cached (the cap registry is closed); only the per-frame
// colours — selected cap, effective backend, degraded cap — vary. Live audit activity renders as a
// companion sparkline strip beneath the schematic.
package capinspector

import (
	"embed"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"slices"
	"sort"
	"sync"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/schemaview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// capDocsFS holds the per-cap explanation files. One markdown file
// per CapId (caps/<id>.md). Parsed once at init and rendered
// in-place every frame.
//
//go:embed caps/*.md
var capDocsFS embed.FS

// capDocs is the parse-once / render-many cache of the per-cap
// markdown explanations. Populated at init from capDocsFS; a
// missing entry means the inspector falls back to spec.Description
// for that cap.
var capDocs = map[CapId]*markdown.Doc{}

func init() {
	for _, capId := range allCapIdsOrdered() {
		path := "caps/" + string(capId) + ".md"
		body, err := capDocsFS.ReadFile(path)
		if err != nil {
			log.Warn().Err(err).Str("path", path).Msg("capinspector: cap doc missing")
			continue
		}
		capDocs[capId] = markdown.Parse(body)
	}
}

// pendingMu guards pendingSelections — the FIFO queue of cap ids the
// System menu clicks push into before opening (or raising) an
// inspector. A fresh open pops the head at newApp(); a raise pops it
// at the live instance's next Frame. Either way the click's selection
// reaches the window the click produced.
var (
	pendingMu         sync.Mutex
	pendingSelections []CapId
)

// PushSelection enqueues a capId for the inspector to consume. The
// carousel calls this immediately before host.OpenOrRaise(ManifestId),
// and the two halves of that call consume differently: a fresh open
// pops at newApp() so the window opens already pointing at the right
// cap, while a raise leaves construction to the past and the LIVE
// instance drains the queue at its next Frame
// (consumePendingSelection) — the raised inspector navigates to the
// chip that was just clicked. The queue stays FIFO, so rapid clicks
// retarget the one window in click order, converging on the last.
func PushSelection(capId CapId) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	pendingSelections = append(pendingSelections, capId)
}

// popSelection returns the head of the queue, or "" when empty. An
// empty pop is the "user opened the inspector from the Apps menu
// without a prior System menu click" case — Frame renders a cap
// picker instead of a detail page.
func popSelection() (capId CapId) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	if len(pendingSelections) == 0 {
		return
	}
	capId = pendingSelections[0]
	pendingSelections = pendingSelections[1:]
	return
}

// App is the per-window inspector instance. selectedCap stays
// mutable so the in-window picker can switch caps without opening
// another window.
type App struct {
	// ids is the per-instance WidgetIdStack. The host pre-pushes a
	// window-unique salt onto it before every Frame() call (ADR-0026
	// §SD9, windowhost.renderWindowBody), so every widget id the app
	// derives is unique across all concurrently open instances. Captured
	// from ctx.Ids() in Mount; the app must NOT Reset() it.
	ids *c.WidgetIdStack

	selectedCap CapId
	// density resolves IDS spacing tokens at the active preset
	// (ADR-0032 §SD2); cached once at newApp.
	density styletokens.DensityE

	// schemaModel is the schemaview inspector's state for the storage
	// schema of the selected cap (CapSpec.Schema, rendered by
	// capinspector_schema.go). Per-window because the widget mutates selection,
	// filter and outline expansion in it; the TableDesc behind it is
	// process-wide and read-only. schemaCap records which cap the model
	// is bound to so the picker rebinds exactly once per switch; a failed
	// build is the board's "schema" condition, so the section can say so
	// instead of rendering an empty pane. schemaScope is the per-window
	// half of the widget's scope key, derived lazily — see
	// schemaScopePrefix.
	schemaTable *common.TableDesc
	schemaState schemaview.State
	schemaCap   CapId
	schemaScope string

	// problems is the instance's problem board (ADR-0413): the schema
	// section's and the wiring graph's failures, each a condition anchored
	// to its section and drawn there.
	problems *problems.Board

	// archDrawn and archEdges are the per-frame copy of the schematic's
	// cached layout with the selected cap's edge reordered last
	// (archSelectedLast); held here so the copy allocates once per window.
	archDrawn layeredgraph.Layout
	archEdges []layeredgraph.EdgeLayout

	// frameCtx is the current frame's context, through which the picker
	// routes as the person's gesture (capinspector_ops.go, ADR-0345).
	frameCtx app.FrameContextI
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{
		ids:         c.NewWidgetIdStack(),
		selectedCap: popSelection(),
		density:     styletokens.ActiveDensity(),
	}
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.problems = problems.Attach(ctx)
	return
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) { return }

// Frame renders the inspector body. The host has already pre-pushed a
// window-unique salt onto inst.ids via c.IdScope (windowhost.
// renderWindowBody, ADR-0026 §SD9), so widget ids derived from inst.ids
// are unique across all concurrently open instances — the app must not
// Reset() the stack or wrap the body in its own instance salt (doing so
// discards the host salt and collides with sibling apps that share a
// label string).
func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	// Re-resolve: the density preset is runtime-switchable (Layout ▸ Density).
	inst.density = styletokens.ActiveDensity()
	inst.frameCtx = ctx
	inst.consumePendingSelection()
	inst.renderBody()
	return
}

// consumePendingSelection adopts a System menu selection pushed while this
// instance was already showing — the OpenOrRaise half of the click flow,
// where no constructor runs. Without it the push would leak in the queue
// (a later fresh open would pop a stale cap) and the raised inspector
// would ignore the chip the user just clicked. The fresh-open half is
// covered by newApp()'s pop, which drains the queue before this ever
// sees it. With several inspectors open (the Apps menu opens freely) the
// first instance to Frame wins the pop; the System menu's OpenOrRaise
// keeps the steady state at one.
//
// An id the Registry does not know leaves the selection alone: the System
// menu names its items independently of this package, and an item
// without an entry here would otherwise blank the page it was clicked over.
func (inst *App) consumePendingSelection() {
	if capId := popSelection(); capId != "" {
		if _, ok := Registry[capId]; ok {
			inst.selectedCap = capId
		}
	}
}

func (inst *App) renderBody() {
	for range c.PanelTopInside(inst.ids.PrepareStr("hdr")).Resizable(false).KeepIter() {
		inst.renderPicker()
	}
	for range c.PanelCentralInside().KeepIter() {
		spec, ok := Registry[inst.selectedCap]
		if !ok {
			c.Label("Pick a capability above.").Send()
			return
		}
		inst.renderDetail(spec)
	}
}

// renderPicker draws a row of selectable buttons across the top of
// the inspector body. Clicking one swaps selectedCap without opening
// another window; the schematic and prose below update on the same
// frame. The change goes through the catalog as the person's gesture
// (ADR-0345 §SD3).
//
// The row wraps: thirteen caps do not fit one line at the window's
// preferred width, and a clipped row hides the caps past the edge.
func (inst *App) renderPicker() {
	picked := inst.selectedCap
	sel := selector.Segmented(inst.ids, "cap-picker", &picked).
		Style(selector.StyleSelectable).
		Inline()
	for _, capId := range allCapIdsOrdered() {
		sel = sel.Option(capId, Registry[capId].Display)
	}
	for range c.HorizontalWrapped().KeepIter() {
		sel.SendResp()
	}
	if picked != inst.selectedCap {
		inst.selectCapGesture(picked)
	}
}

func (inst *App) renderDetail(spec CapSpec) {
	// AutoShrink(false, false) is load-bearing — with default
	// horizontal auto-shrink the ScrollArea fits its width to its
	// widest child, which is usually our PaintCanvas. The canvas
	// then captures avail.W = its own previous width, paints at
	// avail.W - chromeW, the ScrollArea shrinks again, repeat until
	// the canvas is stuck small. Pinning the ScrollArea to its
	// parent's full width breaks that feedback loop so the canvas
	// always reads the panel's actual available width.
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		heading(spec.Display)
		// SubjectFamily and Backend are syntactic strings (NATS pattern
		// + Go import path); render the value half in monospace so the
		// dots / braces / slashes don't get eaten by the proportional
		// font's kerning.
		c.LabelAtoms(c.Atoms().
			BeginRichText("Subject family: ").End().
			BeginRichText(spec.SubjectFamily).Monospace().End().
			Keep()).Send()
		c.LabelAtoms(c.Atoms().
			BeginRichText("Backend: ").End().
			BeginRichText(spec.Backend).Monospace().End().
			Keep()).Send()
		sectionhead.New("Wiring").Send()
		inst.renderGraph(spec)
		c.AddSpace(styletokens.GapItems(inst.density))
		inst.renderLiveConsumers(spec)
		c.AddSpace(styletokens.PaddingOuter(inst.density))
		c.Separator().Horizontal().Send()
		c.AddSpace(styletokens.GapItems(inst.density))
		inst.renderCapDoc(spec)
		inst.renderCapSchema(spec)
	}
}

// renderCapDoc draws the per-cap markdown explanation embedded in
// caps/<id>.md. Falls back to the inline CapSpec.Description when no
// file is registered for that cap. The doc is parse-once / render-
// many — `capDocs` caches the parsed shape.
func (inst *App) renderCapDoc(spec CapSpec) {
	doc, ok := capDocs[spec.Id]
	if !ok {
		c.Label(spec.Description).Send()
		return
	}
	for range c.IdScope(inst.ids.PrepareStr(string(spec.Id))) {
		markdown.Render(markdown.Input{Ids: inst.ids, ScopeKey: "doc", Doc: doc})
	}
}

// diagramCapLabel returns the short label the painter writes inside a
// cap box. Different from spec.Display (which is the longer prose
// label rendered above the diagram) because the box has ~140px of
// usable width and Display strings overflow.
func diagramCapLabel(capId CapId) (s string) {
	switch capId {
	case CapRun:
		s = "Run identity"
	case CapFacts:
		s = "Audit + state"
	case CapBus:
		s = "Subject router"
	case CapFs:
		s = "runtime.fs.*"
	case CapPersist:
		s = "Persist state"
	case CapTask:
		s = "Background task"
	case CapWatchbill:
		s = "Durable work"
	case CapAppState:
		s = "App-state manager"
	case CapKeelsonQuery:
		s = "Table reads"
	case CapAdhoc:
		s = "Ad-hoc datasets"
	case CapLLM:
		s = "Model inference"
	case CapHTTP:
		s = "HTTP egress"
	case CapAgent:
		s = "App operations"
	}
	return
}

// renderLiveConsumers is a one-line footnote naming the apps in the
// current registry that exercise this cap. Kept compact on purpose
// — the inspector is about the cap-broker contract; the live
// consumer list is informational context, not the focus. Apps with
// no per-app filter (run, facts) get an explanatory line instead.
func (inst *App) renderLiveConsumers(spec CapSpec) {
	if spec.AppFilter == nil {
		c.Label("This capability is a runtime-level service; every app inherits it implicitly.").Send()
		return
	}
	apps := matchedApps(spec)
	if len(apps) == 0 {
		c.Label("Live consumers: (none — no registered app declares this cap yet).").Send()
		return
	}
	names := make([]string, 0, len(apps))
	for _, m := range apps {
		names = append(names, shortAppName(m))
	}
	c.Label("Live consumers in this registry: " + joinCommaSpace(names)).Send()
}

// joinCommaSpace joins a slice with ", " — strings.Join would do this
// too but keeping it inline saves a stdlib import for a one-call use.
func joinCommaSpace(parts []string) (s string) {
	for i, p := range parts {
		if i > 0 {
			s += ", "
		}
		s += p
	}
	return
}

// matchedApps returns every manifest in app.DefaultRegistry whose
// Caps include at least one filter matching the cap, or whose
// HostInjected pattern would fire. Sorted by AppId so the render
// order is stable across frames.
func matchedApps(spec CapSpec) (out []app.Manifest) {
	all := app.DefaultRegistry.AllManifests()
	for _, m := range all {
		hit := false
		if spec.AppFilter != nil {
			if slices.ContainsFunc(m.Caps, spec.AppFilter) {
				hit = true
			}
		}
		if !hit && spec.HostInjected != nil {
			if spec.HostInjected(m) != "" {
				hit = true
			}
		}
		if hit {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Id < out[j].Id })
	return
}

// shortAppName returns the last "/"-separated segment of an AppId so
// node labels stay readable. "github.com/.../play" → "play".
func shortAppName(m app.Manifest) (s string) {
	id := string(m.Id)
	if i := lastSlash(id); i >= 0 {
		s = id[i+1:]
		return
	}
	s = id
	return
}

// heading emits a heading-styled label without depending on a
// top-level c.Heading factory — the bindings expose Heading() on
// RichTextScope but not as a widget shortcut, so this wrapper
// keeps the renderer code readable.
func heading(text string) {
	c.LabelAtoms(c.Atoms().BeginRichText(text).Heading().End().Keep()).Send()
}

func lastSlash(s string) (idx int) {
	idx = -1
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			idx = i
		}
	}
	return
}

// renderSectionProblems draws the board's records about one section in
// place of the section's body; nothing when there are none. It reports
// whether it drew.
func (inst *App) renderSectionProblems(anchor string) (drawn bool) {
	ps := inst.problems.Snapshot().Anchored(anchor)
	if ps.Empty() {
		return
	}
	problemview.Render(problemview.Input{Ids: inst.ids, ScopeKey: "problems-" + anchor, Problems: ps, HideEmpty: true})
	drawn = true
	return
}
