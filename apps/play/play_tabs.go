package play

import (
	"slices"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// play_tabs.go is ADR-0097 slice 6a: the tab registry — every dock tab is a
// registered TabSpec, and Render's dock block is one loop over the set. Result
// panels are the specs carrying a PanelI; chrome registers with a nil Panel
// (SD7 preserved structurally, D1). The set is instance-scoped and frozen at
// the first Render (D4) so an embedder customizes it between construction and
// mounting, the same window SetDetailContent uses. Dock ids are frozen (D3):
// the Rust-side persisted dock layout keys on them — built-ins keep 1..13,
// embedder tabs allocate ≥64.

// TabZoneE places a tab in the initial dock layout (before the user drags —
// the persisted dock state wins afterwards). The zero value is the body zone,
// where embedder tabs land by default.
type TabZoneE uint8

const (
	TabZoneBody   TabZoneE = iota // the main body leaf (result views)
	TabZoneEditor                 // the editor leaf (Editor, History)
	// TabZoneTools is the leaf split right of the editor: the tool panes,
	// read WHILE editing. A tool pane is chrome (nil Panel) whose input is
	// the buffer or what is derived from it — the caret, the split, the
	// pre-execute pipeline — as opposed to a result panel, which is fed the
	// query result over a channel (ADR-0097 Update 2026-08-01). It was
	// TabZonePreview when Preview was its only occupant.
	TabZoneTools
	TabZoneSide // split right of the body leaf (Detail)
	// TabZoneBottom is the leaf split BELOW the body: a pane read alongside
	// the body rather than instead of it, spanning the full width because the
	// split is taken before the side zone narrows the body.
	//
	// Nothing registers here by default, so play's own layout is unchanged; it
	// exists for a document that says where its panes go (ADR-0132's `tabs:`
	// zone suffix). The three-pane shape it buys — a picture, its detail
	// beside it, the rows underneath — is what a corpus browser is, and it was
	// not expressible while every result panel landed in one leaf of tabs.
	TabZoneBottom
	// TabZoneViews is the leaf split left of the body: the list of views
	// (play_view_list.go).
	TabZoneViews
)

// TabFrame is the per-frame view a tab body renders from: the active result
// snapshot plus the frame's signal env and emitter. It decouples tab bodies
// from Render's locals; per-tab STATE stays wherever it lives today and
// migrates behind factories opportunistically (slice-6 D2).
type TabFrame struct {
	Rec      arrow.RecordBatch
	Schema   *arrow.Schema
	NumRows  int64
	Loading  bool
	Elapsed  time.Duration
	Summary  Summary
	Executed time.Time
	Err      error
	// Result identifies the delivered result Rec belongs to (ADR-0219 SD8):
	// the key for a per-result cache. Zero until a result lands.
	Result ResultID
	Sig    SignalEnvI
	Emit   SignalEmitterI
}

// TabSpec declares one dock tab. ID is the stable human slug ("table",
// "map") keying the focus knobs and, later, per-channel bindings; DockID is
// the frozen dock identity (D3). Panel is the PanelI for result panels and
// nil for chrome. NoScroll opts out of the dock's default per-tab
// ScrollArea — for panes that consume wheel/zoom gestures themselves (Map)
// or size from the available remainder (World). Lazy routes the body
// through a widgets/lazypane gate: while the host discards the tab's
// buffer (inactive tab), only a probe + loading placeholder is emitted;
// the real body lands one frame after activation. Opt in for heavy bodies
// only — a lazy tab shows a one-frame loading tick on switch.
type TabSpec struct {
	ID       string
	DockID   uint64
	Title    string
	Zone     TabZoneE
	NoScroll bool
	Lazy     bool
	Panel    PanelI
	Render   func(f *TabFrame)
	// Group lists the tab in the view list, under the question it answers.
	// Such a tab is on the strip only while it is open.
	Group ViewGroupE

	// ShapeContract marks a panel whose acceptance turns on the RESULT'S
	// COLUMN SHAPE — the Timeline's `_tl_*` contract, the World's country
	// column, the Kanban's `lane`+`title`, the Network's `edges` CTE. Their
	// rejection is worth advertising on the dock strip (the `×` mark of the
	// 2026-07-27 Update); the universal panes accept any schema and reject
	// only on interaction state ("select a row"), where a mark would be
	// permanent and carry no information.
	ShapeContract bool
	// Contributed marks a tab an out-of-tree registration put on every
	// window — today a snippet library (SnippetLibrary, ADR-0097). Its ID is
	// the contributor's, so an embedder attenuating play's surface by naming
	// built-in slugs has no name to remove it by; the mark is that name. An
	// applet window drops the contributed panes with the built-in Snippets
	// tab it is a sibling of (ADR-0132 §SD3).
	Contributed bool
	// Writes are the signal names this tab may publish — the write-back half
	// of the reactive surface, declared so the strip can mark a pane that
	// drives the current query BEFORE the first interaction (provenance knows
	// a writer only afterwards). It lives here rather than on PanelI because
	// the Map writes `vp_*` without being a PanelI at all. The companions the
	// dispatcher stamps (`selection_node`, `selection_id`) are implied by
	// declaring `selection` — see declaredWrites.
	Writes []SignalID
	// Frameless marks a panel that reads its named CTEs off the split and
	// ignores the frame it is handed — Network, Graphview, Sankey, Vector
	// field. A binding would not reach what it draws, so bind_pane refuses
	// one and the Graph pane offers none (ADR-0270, update of 2026-10-05).
	Frameless bool
	// Status is the pane's own reading of what it last drew: its status
	// line, and the reason it drew nothing when the data — not the schema —
	// broke its contract (a repeated heatmap cell, no country column that
	// resolves). It is called on the render goroutine between frames, so it
	// reads the driver's state as the last draw left it. Nil for a pane
	// without one; list_panes then reports no status (ADR-0270, update of
	// 2026-10-05).
	Status func() (line string, reject string)
}

// TabRegistry is a PlayApp instance's tab set (D4): mutate between
// construction and the first Render via Add/Replace/Remove; the first Render
// freezes it. Not safe for concurrent use — it is render-thread state.
type TabRegistry struct {
	specs  []TabSpec
	frozen bool
}

func (inst *TabRegistry) validate(spec TabSpec, replaceIdx int) (err error) {
	if spec.ID == "" || spec.DockID == 0 || spec.Render == nil {
		err = eb.Build().Str("id", spec.ID).Errorf("tab: ID, a non-zero DockID, and Render are required")
		return
	}
	for i := range inst.specs {
		if i == replaceIdx {
			continue
		}
		if inst.specs[i].ID == spec.ID {
			err = eb.Build().Str("id", spec.ID).Errorf("tab: duplicate ID")
			return
		}
		if inst.specs[i].DockID == spec.DockID {
			err = eb.Build().Str("tab", spec.ID).Uint64("dockID", spec.DockID).Str("takenBy", inst.specs[i].ID).Errorf("tab DockID is already taken")
			return
		}
	}
	return
}

func (inst *TabRegistry) mutable(op string) (err error) {
	if inst.frozen {
		err = eb.Build().Str("op", op).Errorf("tab registry: mutated after the first Render — customize between construction and mounting")
	}
	return
}

// Add appends a tab. New body-zone tabs render after the built-ins.
func (inst *TabRegistry) Add(spec TabSpec) (err error) {
	if err = inst.mutable("Add"); err != nil {
		return
	}
	if err = inst.validate(spec, -1); err != nil {
		return
	}
	inst.specs = append(inst.specs, spec)
	return
}

// Replace swaps the tab with spec.ID == id, keeping its position. The
// replacement may change every field including DockID (a different pane
// identity for the persisted layout).
func (inst *TabRegistry) Replace(id string, spec TabSpec) (err error) {
	if err = inst.mutable("Replace"); err != nil {
		return
	}
	for i := range inst.specs {
		if inst.specs[i].ID != id {
			continue
		}
		if err = inst.validate(spec, i); err != nil {
			return
		}
		inst.specs[i] = spec
		return
	}
	err = eb.Build().Str("id", id).Errorf("tab: not registered")
	return
}

// SetZone moves a registered tab to another layout zone, leaving the rest of
// its spec alone.
//
// It exists so an embedder can place a pane without rebuilding the spec that
// declares it: a document says where its panes go, and everything else about
// them — the panel, the dock identity, the shape contract — belongs to
// whoever registered the tab. Replace would make the caller restate all of it,
// and a caller restating a spec it did not author is a caller that will
// eventually restate it wrongly.
//
// Like the other mutators, valid only before the first Render.
func (inst *TabRegistry) SetZone(id string, z TabZoneE) (err error) {
	if err = inst.mutable("SetZone"); err != nil {
		return
	}
	for i := range inst.specs {
		if inst.specs[i].ID == id {
			inst.specs[i].Zone = z
			return
		}
	}
	err = eb.Build().Str("id", id).Errorf("tab: not registered")
	return
}

// Remove drops the tab with the given id.
func (inst *TabRegistry) Remove(id string) (err error) {
	if err = inst.mutable("Remove"); err != nil {
		return
	}
	for i := range inst.specs {
		if inst.specs[i].ID == id {
			inst.specs = append(inst.specs[:i], inst.specs[i+1:]...)
			return
		}
	}
	err = eb.Build().Str("id", id).Errorf("tab: not registered")
	return
}

func (inst *TabRegistry) freeze() { inst.frozen = true }

// all returns the specs in registration order. Callers must not mutate.
func (inst *TabRegistry) all() []TabSpec { return inst.specs }

// Specs returns a copy of the registered tabs in registration order — the
// read surface for embedders (asserting their registrations) and, later, the
// binding UI. Mutate the set only through Add/Replace/Remove.
func (inst *TabRegistry) Specs() (out []TabSpec) {
	out = make([]TabSpec, len(inst.specs))
	copy(out, inst.specs)
	return
}

// byZone returns the specs of one layout zone, in registration order.
func (inst *TabRegistry) byZone(z TabZoneE) (out []TabSpec) {
	out = make([]TabSpec, 0, len(inst.specs))
	for i := range inst.specs {
		if inst.specs[i].Zone == z {
			out = append(out, inst.specs[i])
		}
	}
	return
}

// panels returns the registered PanelI values in registration order — the
// channel inventory and (later) the binding UI read this.
func (inst *TabRegistry) panels() (out []PanelI) {
	out = make([]PanelI, 0, len(inst.specs))
	for i := range inst.specs {
		if inst.specs[i].Panel != nil {
			out = append(out, inst.specs[i].Panel)
		}
	}
	return
}

// builtinTabDef is the static half of a built-in tab — shared by defaultTabs
// (which attaches the per-instance closures) and the focus-knob derivation
// (package init). Listing order is presentation order per zone.
type builtinTabDef struct {
	id       string
	dockID   uint64
	title    string
	zone     TabZoneE
	noScroll bool
	lazy     bool
	// shapeContract / writes are the strip-mark declarations (TabSpec's
	// fields of the same name).
	shapeContract bool
	writes        []SignalID
	group         ViewGroupE
}

// Lazy marks (see TabSpec.Lazy): heavy bodies whose per-frame cost is wasted
// while their tab is hidden — rasters (map, world), plots (timeline), the
// etable-backed projection, the graph view, the schema inspector, and the
// text-heavy history/diagnostics panes. Deliberately eager: editor (the
// snippet-insert delivery target), table (the most-trafficked result view,
// spared the one-frame loading tick), snippets (trivial body), and the
// preview/detail tabs. Detail is alone in its leaf, so a gate would never
// fire; Preview shares one and so CAN be hidden, but its body
// is a memoised CodeView over already-computed text — cheap enough that the
// one-frame tick a gate costs would be the more visible of the two. Data pipelines are unaffected either
// way: lane demand, updatePreview and the diagnostics probe run before the
// tab bodies (see Render), so a lazy tab reveals with fresh data.
var builtinTabDefs = []builtinTabDef{
	{id: "editor", dockID: dockTabEditor, title: "Editor", zone: TabZoneEditor},
	{id: "history", dockID: dockTabHistory, title: "History", zone: TabZoneEditor, lazy: true},
	// The session data sets the window's runs read and the ad-hoc datasets
	// it binds (ADR-0406), beside the history the statements made.
	{id: "datasets", dockID: dockTabDatasets, title: "Data sets", zone: TabZoneEditor, lazy: true},

	// The tool panes, in the leaf right of the editor (ADR-0097 Update
	// 2026-08-01). Each is chrome fed by the buffer or by what is derived
	// from it, so none carries a PanelI, and each is read while editing
	// rather than while looking at rows. Docs is listed first, so a fresh
	// layout opens on it; the dock keeps whichever the user then picks.
	//
	// Docs reads the editor's caret. Lazy because a hidden pane must not
	// keep asking the server what the caret is on.
	{id: "docs", dockID: dockTabDocs, title: "Docs", zone: TabZoneTools, lazy: true},
	{id: "preview", dockID: dockTabPreview, title: "Preview", zone: TabZoneTools},
	// Flow draws the ACTIVE node's clause-level dataflow derived from the SQL
	// itself (ADR-0153) — inside one statement, where the Graph tab's boxes
	// end. It follows the split or, in caret mode, the statement under the
	// cursor: the same input as Docs. Selection is local to the driver, so it
	// writes nothing.
	{id: "flow", dockID: dockTabFlow, title: "Flow", zone: TabZoneTools, lazy: true},
	// Passes draws the pre-execute rewrite pipeline over the statement Run
	// would ship — keyed on the buffer and the passreg catalog, never on a
	// row (ADR-0119 M3).
	{id: "passes", dockID: dockTabPasses, title: "Passes", zone: TabZoneTools, lazy: true},
	// Diagnostics is six buffer-fed sections (statement, rewrites, column
	// resolution, security context, split, signal emits) and one that reports
	// the last run. It moves whole: a run error is read while fixing the SQL
	// that caused it, and Preview and Graph both point here for prose they
	// decline to own.
	{id: "diagnostics", dockID: dockTabDiagnostics, title: "Diagnostics", zone: TabZoneTools, lazy: true},
	// Snippets is an editor tool: its input is the help corpus and its output
	// is the buffer. Its splice needs the editor visible, which this leaf
	// satisfies — it is a SIBLING of the editor leaf, not the same one, and
	// the delivery ops raise the editor leaf, so Snippets cannot hide itself
	// with its own click.
	//
	// Lazy, and of the panes in this leaf it is the one that most needed to
	// be: the body is a whole markdown book whose SQL blocks each splice
	// their retained CodeView into the frame, which measured as the largest
	// per-frame allocation left in the app — and it measured THE SAME with
	// the tab hidden as with it open, because that is what building a
	// discarded tab buffer costs. Its one-shot ops travel outward (a click
	// here inserts into the editor), so a skipped body drops no delivery:
	// there is no click in a body that did not render, and the ops raise the
	// editor themselves. Nothing drives this body from outside today; a
	// caller that ever does owes it the ActivateTab-then-queue pattern the
	// lazypane docs describe, because a skipped body runs no delivery.
	{id: "snippets", dockID: dockTabSnippets, title: "Snippets", zone: TabZoneTools, lazy: true},
	// Vocabulary is Snippets' sibling: same zone, same filter language, same
	// Insert seam — a snippet is a statement you want, a vocabulary entry is a
	// name you can use. Lazy, so a session that never opens it never runs the
	// system.functions probe (ADR-0174 §SD2).
	//
	// NoScroll: the body's outline is an etable, which scrolls itself and
	// culls the rows outside its viewport. Under the dock's default body
	// ScrollArea it would have two scrollbars and an unbounded parent — the
	// case the table's own auto-fit cap exists for. The chrome above it is
	// fixed-height and the table is sized from the pane probe, so there is
	// nothing for the clip this costs to take.
	{id: "vocabulary", dockID: dockTabVocabulary, title: "Vocabulary", zone: TabZoneTools, lazy: true, noScroll: true},
	// Completion is the caret-side companion of Vocabulary (ADR-0190 §SD8):
	// the same table substrate and the same declared-function registry, showing
	// what may stand at the caret instead of everything this build declares.
	//
	// Lazy like its siblings. The engine runs from the editor's Bind whether
	// the tab is open or not, because the editor's own resolved-token tint
	// reads the same answer, so the gate skips only the body. The host drops a
	// hidden tab's buffer but Go still builds it, and the candidate table is
	// a frame's worth of rows, cells and hover text even when bounded to a
	// screenful (ADR-0176 Update 2026-10-30).
	//
	// NoScroll for the Vocabulary tab's reason: the body's table brings its own
	// scroll and culls the rows outside it.
	{id: "completion", dockID: dockTabCompletion, title: "Completion", zone: TabZoneTools, lazy: true, noScroll: true},
	// Glosses is the result-side sibling of Vocabulary (ADR-0186 §SD6): the
	// catalog of value renderings, the buffer's effective rules, and how each
	// column of the current result resolved. Lazy — its body walks the
	// resolution and the catalog, and a session that never opens it needs
	// neither on screen.
	{id: "glosses", dockID: dockTabGlosses, title: "Glosses", zone: TabZoneTools, lazy: true},

	{id: "table", dockID: dockTabTable, title: "Table", group: ViewGroupRows, writes: []SignalID{signalSelection}},
	{id: "projection", dockID: dockTabProjection, title: "Projection", group: ViewGroupRows, lazy: true,
		writes: []SignalID{signalSelection}},
	{id: "timeline", dockID: dockTabTimeline, title: "Timeline", group: ViewGroupTrends, lazy: true, shapeContract: true,
		writes: append([]SignalID{signalSelection}, signalsWrittenBy("timeline")...)},
	// NoScroll: the map reads wheel/zoom input globally (no
	// consumption), so the dock's default body ScrollArea would scroll the
	// panel in the same gesture that pans/zooms the map.
	// The Map is chrome (no PanelI) that nonetheless publishes its viewport —
	// the case that puts Writes on the spec rather than on the panel.
	{id: "map", dockID: dockTabMap, title: "Map", group: ViewGroupPlaces, noScroll: true, lazy: true,
		writes: signalsWrittenBy("map")},
	// Vector field draws the `vector_field` CTE as particles drifting on a
	// map (ADR-0250). NoScroll for the Map's reason: the map fills the leaf.
	// Its channel is the CTE's schema, so it has a shape verdict like the
	// other named-CTE panes and ignores the active result.
	{id: "vectorfield", dockID: dockTabVectorField, title: "Vector field", group: ViewGroupPlaces, noScroll: true, lazy: true, shapeContract: true,
		writes: signalsWrittenBy("vectorfield")},
	// Scrolls, unlike Map: the world choropleth now draws into a canvas it
	// sizes from a ui-rect probe of the pane width (ADR-0114 Update
	// 2026-08-01), so it no longer needs a bounded leaf to read an available
	// size from — and a canvas is a fixed box, so a pane too short for the
	// map's aspect scrolls instead of clipping its southern hemisphere.
	{id: "world", dockID: dockTabWorld, title: "World", group: ViewGroupPlaces, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection, signalSelectionCountry}},
	{id: "kanban", dockID: dockTabKanban, title: "Kanban", group: ViewGroupItems, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// The Bow-tie tab draws the result as threats, barriers, a top event and
	// consequences (ADR-0122's 2026-11-01 update): named columns, one row per
	// element of a path. Barrier and path rows ARE result rows, so a click
	// writes the ordinary row cursor.
	{id: "bowtie", dockID: dockTabBowtie, title: "Bow-tie", group: ViewGroupRisk, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// The Risk matrix and Impact tolerance tabs draw a risk register and a
	// services-under-scenarios table (ADR-0122's 2026-11-01 update): named
	// columns, a risk or an estimate per row, so a click writes the ordinary
	// row cursor.
	{id: "riskmatrix", dockID: dockTabRiskMatrix, title: "Risk matrix", group: ViewGroupRisk, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	{id: "tolerance", dockID: dockTabTolerance, title: "Impact tolerance", group: ViewGroupRisk, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// The Chat tab draws the result as a message transcript (ADR-0239): a
	// named-column contract like the board's, with two optional CTEs.
	{id: "chat", dockID: dockTabChat, title: "Chat", group: ViewGroupItems, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// The Cards tab draws the result as a paged grid of cards (ADR-0245):
	// `card_*` slot columns, every other column a fact, glosses per row.
	{id: "cards", dockID: dockTabCards, title: "Cards", group: ViewGroupItems, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// The Network tab draws the result as a node-link graph (ADR-0129). Its
	// title is deliberately not "Graph" — that is the dataflow chrome below.
	// It publishes the clicked vertex id as `selection_key` (a value); the
	// row-index `selection` stays local to the driver, per ADR-0129 §SD4.
	{id: "network", dockID: dockTabNetwork, title: "Network", group: ViewGroupFlows, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelectionKey}},
	// Graphview is the LIVE reading of the Network's contract (ADR-0227): the
	// same `edges`/`vertices` CTEs on the same lanes, laid out by a force
	// simulation or a tree walk instead of by Graphviz. Two tabs rather than
	// one tab with a mode, because the ranked reading and the clustered one
	// are most useful side by side. Its selection is local for the Network's
	// reason, and it publishes the clicked vertex id.
	{id: "graphview", dockID: dockTabGraphview, title: "Graphview", group: ViewGroupFlows, lazy: true, shapeContract: true,
		writes: append([]SignalID{signalSelectionKey}, signalsWrittenBy("graphview")...)},
	// The Sankey tab draws the result as a flow-quantity diagram (ADR-0159).
	// Its inputs are the `flows`/`nodes` CTEs, so its selection is local for
	// the same reason the Network's is; a pinned node publishes its id.
	{id: "sankey", dockID: dockTabSankey, title: "Sankey", group: ViewGroupFlows, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelectionKey}},
	// Distribution observes the active result like Table and Kanban; its rows
	// ARE result rows, so a series click writes the ordinary row cursor.
	{id: "dist", dockID: dockTabDist, title: "Distribution", group: ViewGroupTrends, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// The Icicle tab draws the result as an icicle plot or a flamegraph
	// (ADR-0160). It observes the active result, but its frames are path
	// PREFIXES rather than rows, so — like Network and Sankey — its selection
	// stays local and a pinned frame publishes its label as a value.
	{id: "icicle", dockID: dockTabIcicle, title: "Icicle", group: ViewGroupStructure, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelectionKey}},
	// Series draws numbers against a time axis (ADR-0163) — the chart play
	// had no carrier for. Its claim is TYPED rather than named, the one
	// carve-out from the named-columns doctrine (§SD1): `SELECT t, v` is
	// unambiguous, so requiring ceremony on it would buy nothing. Its rows
	// ARE result rows, so a point click writes the ordinary row cursor.
	{id: "series", dockID: dockTabSeries, title: "Series", group: ViewGroupTrends, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// The Treemap tab draws the result as nested areas (ADR-0166), over the
	// same hierarchy contract the Icicle tab reads. Its drill position is a
	// place in a view and is not published; a pinned LEAF publishes its label,
	// for the Icicle's reason — a cell is a path prefix, not a row.
	{id: "treemap", dockID: dockTabTreemap, title: "Treemap", group: ViewGroupStructure, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelectionKey}},
	// Chart draws the plain chart the specialised panes left uncovered
	// (ADR-0172): a category against a count, a number against a number, a
	// two-key grid against a third value. Like Table and Distribution its rows
	// ARE result rows, so a click writes the ordinary row cursor.
	{id: "chart", dockID: dockTabChart, title: "Chart", group: ViewGroupTrends, lazy: true, shapeContract: true,
		writes: []SignalID{signalSelection}},
	// Files browses the result as a tree of paths (ADR-0200): one required
	// `path` column, the rest of the projection as columns beside name, size
	// and modified. NoScroll, for the Vocabulary tab's reason — the browser's
	// body is an etable that scrolls and culls itself, and the dock's own
	// ScrollArea would give it a second scrollbar and an unbounded parent.
	// It publishes twice because the tree it draws is wider than the result:
	// `selection_key` is the path of whatever was clicked, `selection` the
	// row behind it, which a synthesised directory does not have.
	{id: "files", dockID: dockTabFiles, title: "Files", group: ViewGroupStructure, lazy: true, noScroll: true, shapeContract: true,
		writes: []SignalID{signalSelection, signalSelectionKey}},
	// Graph stays in the body against its classification: its input is the
	// split and the signal store, so by the criterion above it is a tool pane,
	// but its subject is the SESSION's reactive wiring rather than the
	// statement being typed, and it is a canvas plus the Signals section — it
	// wants more room than the tools leaf has (ADR-0097 Update 2026-08-01).
	{id: "graph", dockID: dockTabGraph, title: "Graph", group: ViewGroupQuery, lazy: true},
	// Schema reads like a tool pane and is not one: its input is the RESULT's
	// Arrow schema, which is why it carries a PanelI at all.
	{id: "schema", dockID: dockTabSchema, title: "Schema", group: ViewGroupRows, lazy: true},
	{id: viewsTabID, dockID: dockTabViews, title: "Views", zone: TabZoneViews},
	{id: "detail", dockID: dockTabDetail, title: "Detail", zone: TabZoneSide},
}

// TabZoneNames spells each zone the way a layout knob or a document names it.
var TabZoneNames = map[string]TabZoneE{
	"body":   TabZoneBody,
	"editor": TabZoneEditor,
	"tools":  TabZoneTools,
	"side":   TabZoneSide,
	"bottom": TabZoneBottom,
	"views":  TabZoneViews,
}

// TabZonesOverride is the launch-time re-zoning knob. Its use is a scripted
// capture that needs one pane large: "*=body" puts every tab in one leaf, the
// whole central panel, and a BOXER_PLAY_FOCUS_* knob raises the pane to draw.
var TabZonesOverride = env.NewString(env.Spec{
	Name:        "BOXER_PLAY_TAB_ZONES",
	Description: "re-zone tabs at launch, as comma-separated id=zone pairs (zones: body, editor, tools, side, bottom, views; id * names every tab; later pairs win), e.g. \"*=body\" for one full-panel leaf; a pair naming an unknown tab or zone fails the mount",
	Category:    env.CategoryE("boxer-play"),
})

// ApplyTabZones re-zones registered tabs from a BOXER_PLAY_TAB_ZONES value.
// Pairs apply in order, so a wildcard first and exceptions after reads as it
// is written. Valid only before the first Render, like SetZone.
func (inst *TabRegistry) ApplyTabZones(spec string) (err error) {
	for pair := range strings.SplitSeq(spec, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		id, zoneName, ok := strings.Cut(pair, "=")
		id, zoneName = strings.TrimSpace(id), strings.TrimSpace(zoneName)
		if !ok || id == "" {
			return eb.Build().Str("pair", pair).Errorf("tab zone pair is not id=zone")
		}
		zone, known := TabZoneNames[zoneName]
		if !known {
			return eb.Build().Str("pair", pair).Str("zone", zoneName).Errorf("unknown tab zone")
		}
		if id != "*" {
			if err = inst.SetZone(id, zone); err != nil {
				return err
			}
			continue
		}
		for _, spec := range inst.all() {
			if err = inst.SetZone(spec.ID, zone); err != nil {
				return err
			}
		}
	}
	return nil
}

// focusVars are the BOXER_PLAY_FOCUS_<ID> scripted-screenshot knobs, one per
// built-in tab, derived from the tab definitions (slice 6a — this replaces six
// hand-registered specs and their hand-permuted reorder blocks).
//
// The derivation covers every zone, not just the body (ADR-0097 Update
// 2026-08-01): a knob that exists only while its tab happens to sit in the body
// leaf is a knob that disappears when the tab is re-zoned, which is how the
// Preview tab came to have none. Two of them are inert — Editor and Detail are
// each first in their leaf already — and registering them anyway is what keeps
// the set from needing a hand-maintained exception list.
var focusVars = registerFocusVars()

func registerFocusVars() (out map[string]*env.StringVar) {
	out = make(map[string]*env.StringVar, len(builtinTabDefs))
	for _, def := range builtinTabDefs {
		out[def.id] = env.NewString(env.Spec{
			Name:        "BOXER_PLAY_FOCUS_" + strings.ToUpper(def.id),
			Description: "non-empty makes " + def.title + " the default-active tab in its dock leaf (scripted screenshots)",
			Category:    env.CategoryE("boxer-play"),
		})
	}
	return
}

// focusedTabIDs returns the ids whose BOXER_PLAY_FOCUS_* knob is set, in
// definition order. One takes effect per leaf: zoneTabOrder raises the earliest
// of its own zone's specs named here, so knobs set in two zones focus a tab in
// each rather than contending. Within one zone the tab earliest in definition
// order picks — a degenerate scripting case either way.
func focusedTabIDs() (out []string) {
	for _, def := range builtinTabDefs {
		if v, ok := focusVars[def.id]; ok && v.Get() != "" {
			out = append(out, def.id)
		}
	}
	return
}

// launchTabActivates decides whether a launch config's Tab tier (ADR-0148 §SD8)
// raises its tab, given how the window was opened and which BOXER_PLAY_FOCUS_*
// knobs are set.
//
// The tiers are the SQL buffer's, and the answer is the same one: a CALLER's
// config states this window's whole opening intent and outranks the env, but a
// RESTORED record is ambient state the user did not ask for on this launch, so
// an explicit override outranks IT. The tab tier was missing that second half —
// it activated unconditionally — which let a workingset written when the reader
// happened to be on some pane silently beat the focus knobs. That is not a
// cosmetic loss: the knobs are how the screenshot tour chooses a pane at all,
// so every scene captured whatever tab the last session left behind, and the
// panel that should have been on screen looked broken instead of absent.
//
// Pure; the env read stays in focusedTabIDs.
func launchTabActivates(tab string, restored bool, focused []string) (activate bool) {
	if tab == "" {
		return false
	}
	return !(restored && len(focused) > 0)
}

// zoneTabOrder maps one zone's specs to their dock ids with the first focused
// tab among them moved to the front — a fresh dock leaf activates its first
// tab. Pure; the env read stays in focusedTabIDs.
func zoneTabOrder(specs []TabSpec, focused []string) (out []uint64) {
	out = make([]uint64, 0, len(specs))
	raise := indexOfFirstFocused(specs, focused)
	if raise >= 0 {
		out = append(out, specs[raise].DockID)
	}
	for i := range specs {
		if i != raise {
			out = append(out, specs[i].DockID)
		}
	}
	return
}

// indexOfFirstFocused returns the position of the earliest spec named by
// focused, or -1 when this zone holds none of them. It scans the zone rather
// than the knob list, so the result turns on the SET of focused ids and not on
// the order they arrive in.
func indexOfFirstFocused(specs []TabSpec, focused []string) (idx int) {
	for i := range specs {
		if slices.Contains(focused, specs[i].ID) {
			return i
		}
	}
	return -1
}

// dockIDForSlug resolves a tab's human slug to its frozen DockID (D3) — the
// editor-delivery seam's ActivateTab reads it. ok is false for an unknown slug.
func (inst *TabRegistry) dockIDForSlug(id string) (dockID uint64, ok bool) {
	for i := range inst.specs {
		if inst.specs[i].ID == id {
			return inst.specs[i].DockID, true
		}
	}
	return
}

// specForSlug returns the spec a tab's slug names; ok is false for an
// unknown slug.
func (inst *TabRegistry) specForSlug(id string) (spec TabSpec, ok bool) {
	for i := range inst.specs {
		if inst.specs[i].ID == id {
			return inst.specs[i], true
		}
	}
	return
}

// slugForDockID is dockIDForSlug's inverse — the workingset composer maps
// the last tab play raised back to the slug a PlayLaunch names it by
// (ADR-0148 §SD8). ok is false for 0 (nothing raised) and for a dock id no
// registered tab claims.
func (inst *TabRegistry) slugForDockID(dockID uint64) (id string, ok bool) {
	if dockID == 0 {
		return
	}
	for i := range inst.specs {
		if inst.specs[i].DockID == dockID {
			return inst.specs[i].ID, true
		}
	}
	return
}

// dockIDsOf projects specs onto their dock ids, in order.
func dockIDsOf(specs []TabSpec) (out []uint64) {
	out = make([]uint64, len(specs))
	for i := range specs {
		out[i] = specs[i].DockID
	}
	return
}

// scrollTab wraps a chrome body in the vertical ScrollArea the dock call
// sites used to add — moved into the tab bodies so the registry loop stays
// uniform (slice 6a).
func scrollTab(body func()) {
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		body()
	}
}

// defaultTabs builds the built-in tab set over a PlayApp: the static defs
// plus per-instance Render closures and PanelI values (D2 — state stays on
// PlayApp for now; ownership migrates per tab when something needs it).
// Called at the end of NewPlayApp, after the drivers exist.
func defaultTabs(inst *PlayApp) (reg *TabRegistry) {
	reg = &TabRegistry{specs: make([]TabSpec, 0, len(builtinTabDefs))}
	for _, def := range builtinTabDefs {
		spec := TabSpec{ID: def.id, DockID: def.dockID, Title: def.title, Zone: def.zone,
			NoScroll: def.noScroll, Lazy: def.lazy,
			ShapeContract: def.shapeContract, Writes: def.writes, Group: def.group}
		switch def.id {
		case "editor":
			spec.Render = func(f *TabFrame) { inst.renderEditorTab() }
		case "history":
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderHistoryTab) }
		case "datasets":
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderDatasetsTab) }
		case "preview":
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderPreviewTab) }
		case viewsTabID:
			spec.Render = func(f *TabFrame) { inst.renderViewList(f) }
		case "table":
			spec.Panel = tablePanel{app: inst}
			spec.Render = func(f *TabFrame) {
				inst.renderTableTab(f.Rec, f.Schema, f.NumRows, f.Loading, f.Err, f.Executed, f.Result)
			}
		case "projection":
			spec.Panel = projectionPanel{app: inst}
			spec.Render = func(f *TabFrame) { inst.renderProjectionTab(f.Rec, f.Loading, f.Err) }
		case "timeline":
			spec.Panel = timelinePanel{driver: inst.timeline}
			spec.Render = func(f *TabFrame) { inst.renderTimelineTab(f.Rec, f.Schema, f.Loading, f.Err) }
		case "snippets":
			spec.Render = func(f *TabFrame) { inst.renderSnippetsTab() }
		case "map":
			// The Map is a panel-authored node on its own lane (5c), not a
			// PanelI: it renders the driver directly.
			spec.Render = func(f *TabFrame) { inst.mapDriver.Render(f.Sig, inst.sigEmit.as(inst.mapDriver.emitWriter())) }
		case "vectorfield":
			spec.Panel = vectorFieldPanel{driver: inst.vectorFieldDriver}
			spec.Render = func(f *TabFrame) { inst.renderVectorFieldTab() }
			spec.Frameless = true
		case "world":
			spec.Panel = worldPanel{driver: inst.worldDriver}
			spec.Render = func(f *TabFrame) { inst.renderWorldTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) }
		case "kanban":
			spec.Panel = kanbanPanel{driver: inst.kanbanDriver}
			spec.Render = func(f *TabFrame) { inst.renderKanbanTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) }
		case "bowtie":
			// Scrolled, for the Network tab's reason: the canvas is sized from
			// the pane probe, and a pane shorter than the drawing's floor
			// scrolls rather than clips.
			spec.Panel = bowtiePanel{driver: inst.bowtieDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderBowtieTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "riskmatrix":
			// Scrolled: the canvas is sized from the pane probe with a floor,
			// and a pane shorter than the floor scrolls rather than clips.
			spec.Panel = riskMatrixPanel{driver: inst.riskMatrixDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderRiskMatrixTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "tolerance":
			// Scrolled: the chart's height follows its rows, not the pane.
			spec.Panel = tolerancePanel{driver: inst.toleranceDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderToleranceTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "chat":
			spec.Panel = chatPanel{app: inst}
			spec.Render = func(f *TabFrame) { inst.renderChatTab(f.Rec, f.Schema, f.Loading, f.Err, f.Result) }
		case "cards":
			spec.Panel = cardgridPanel{app: inst}
			spec.Render = func(f *TabFrame) { inst.renderCardgridTab(f.Rec, f.Schema, f.Loading, f.Err, f.Result) }
		case "network":
			// The panel reads its two named CTEs off the split (not the active
			// result), so the body ignores the frame; scrollTab mirrors the
			// System graph chrome, whose view.Render canvas pans/zooms inside a
			// ScrollArea.
			spec.Panel = layeredGraphPanel{driver: inst.networkDriver}
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderNetworkTab) }
			spec.Frameless = true
		case "graphview":
			// Reads the same two named CTEs off the split as the Network tab,
			// so the body ignores the frame. Scrolled for the Network tab's
			// reason — the canvas is a fixed box sized from the pane probe —
			// and the two do not fight over the wheel: graphview takes it only
			// while the pointer is over its canvas (ADR-0140).
			spec.Panel = graphviewPanel{driver: inst.graphviewDriver}
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderGraphviewTab) }
			spec.Frameless = true
		case "sankey":
			// Reads its two named CTEs off the split, not the active result, so
			// the body ignores the frame. Scrolled, like the Network tab: the
			// plot is a fixed box sized from the pane WIDTH (the only dimension
			// a non-contending probe yields), so a short leaf has to scroll
			// rather than clip. The two do not fight over the wheel — implot
			// captures scroll only while the pointer is over the plot, and
			// zeroes the delta the ScrollArea would read (ADR-0140).
			spec.Panel = sankeyPanel{driver: inst.sankeyDriver}
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderSankeyTab) }
			spec.Frameless = true
		case "dist":
			// Scrolled like its neighbours, but it does NOT rely on the scroll
			// to reach its own content: the plot box is sized from the pane's
			// HEIGHT as well as its width, because implot draws the x tick
			// labels along the bottom of the box and a box taller than its
			// pane loses them. Scrolling would not have rescued that — implot
			// captures the wheel while the pointer is over the plot
			// (ADR-0140), so the reader has to move off the chart first. The
			// ScrollArea remains for the chrome above.
			spec.Panel = distPanel{driver: inst.distDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderDistTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "icicle":
			// Scrolled, for the Sankey tab's reason: the plot is a fixed box
			// sized from the pane WIDTH (the only dimension a non-contending
			// probe yields), so a short leaf scrolls rather than clips. The two
			// do not fight over the wheel — implot captures scroll only while
			// the pointer is over the plot, and zeroes the delta the ScrollArea
			// would read (ADR-0140).
			spec.Panel = iciclePanel{driver: inst.icicleDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderIcicleTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "series":
			// Scrolled for the Distribution tab's reason, and sized like it:
			// the plot boxes follow the pane's HEIGHT as well as its width,
			// because implot draws the x tick labels along the bottom of each
			// box. This leaf can hold TWO — the series and its linked score
			// plot — so the pane height is a budget they split rather than a
			// value either takes. The ScrollArea does not rescue an overflow
			// here either: implot zeroes the wheel delta while the pointer is
			// over a plot (ADR-0140), so the reader has to move off it first.
			spec.Panel = seriesPanel{driver: inst.seriesDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderSeriesTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "treemap":
			// Scrolled for the same reason as its neighbours: the canvas is a
			// fixed box sized from the pane WIDTH (the only dimension a
			// non-contending probe yields), so a short leaf scrolls rather than
			// clips. Unlike the plot panes there is no wheel contention to
			// worry about — the cells are egui Frames, which do not capture
			// scroll.
			spec.Panel = treemapPanel{driver: inst.treemapDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderTreemapTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "chart":
			// Scrolled like its neighbours, but it does NOT rely on the
			// scroll to reach its own content: the plot box is sized from the
			// pane's height as well as its width, because implot draws the x
			// tick labels along the bottom of the box and a box taller than
			// its pane loses them. Scrolling would not have rescued that —
			// implot captures the wheel while the pointer is over the plot
			// (ADR-0140), so the reader has to move off the chart first. The
			// ScrollArea remains for the chrome above and the colorbar below.
			spec.Panel = chartPanel{driver: inst.chartDriver}
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderChartTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed) })
			}
		case "files":
			// No scrollTab: the browser's list and outline are both etables,
			// which scroll and cull themselves (the Vocabulary tab's reason,
			// declared as NoScroll above).
			spec.Panel = filesPanel{driver: inst.filesDriver}
			spec.Render = func(f *TabFrame) {
				inst.renderFilesTab(f.Rec, f.Schema, f.Loading, f.Err, f.Executed)
			}
		case "graph":
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderGraphTab) }
		case "schema":
			spec.Panel = schemaPanel{app: inst}
			spec.Render = func(f *TabFrame) { inst.renderSchemaTab(f.Rec, f.Schema, f.Loading, f.Err) }
		case "diagnostics":
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderDiagnosticsTab(f.NumRows, f.Elapsed, f.Summary, f.Executed, f.Err) })
			}
		case "passes":
			spec.Render = func(f *TabFrame) {
				scrollTab(func() { inst.renderPassesTab(f.Elapsed, f.Summary) })
			}
		case "vocabulary":
			// No scrollTab: the body's outline is an etable, which brings its
			// own scroll and culls the rows outside it. Wrapping it would give
			// the tab two scrollbars and hand the table an unbounded parent.
			spec.Render = func(f *TabFrame) { inst.renderVocabularyTab() }
		case "completion":
			// No scrollTab: the pane's table scrolls itself, as Vocabulary's
			// does.
			spec.Render = func(f *TabFrame) { inst.renderCompletionTab() }
		case "glosses":
			spec.Render = func(f *TabFrame) { scrollTab(func() { inst.renderGlossesTab(f.Schema) }) }
		case "flow":
			spec.Render = func(f *TabFrame) { scrollTab(inst.renderFlowTab) }
		case "docs":
			// No scrollTab: the body scrolls its own markdown, below a header
			// that must stay put while the document under it moves.
			spec.Render = func(f *TabFrame) { inst.renderDocsTab() }
		case "detail":
			spec.Panel = detailPanel{app: inst}
			spec.Render = func(f *TabFrame) { inst.renderDetailTab(f.Rec, f.Schema, f.Executed, f.Result) }
		}
		attachPaneStatus(inst, &spec)
		if err := reg.Add(spec); err != nil {
			// The defs are a static table; a duplicate here is a
			// programming error, not a runtime condition.
			panic(err)
		}
	}
	return
}
