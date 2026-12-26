---
type: adr
status: accepted
date: 2026-06-06
reviewed-by: "p@stergiotis"
reviewed-date: 2026-06-06
---

# ADR-0069: ImZero2 layered graph widget (`layeredgraph`) — static Graphviz layout via WASM

## Context

The existing ImZero2 `graph` widget ([`egui2_definition_d_graphs.go`](https://github.com/stergiotis/boxer/blob/ebb366850daa99711f2dbca044ec3b5f3dd31185/public/thestack/imzero2/egui2/definition/egui2_definition_d_graphs.go)) delegates everything to the `egui_graphs` crate and lays out **on the Rust client** with a force-directed simulation (Fruchterman–Reingold, optionally with centre gravity), plus egui_graphs' own basic random/hierarchical modes. [ADR-0062](0062-imzero2-render-cadence.md)/[ADR-0045](0045-imzero2-fsmview-widget.md) and the recent one-shot-fit work (`feat(imzero2/egui2): one-shot fit …`) made it behave, but they cannot change what it fundamentally is:

- **Force-directed is the wrong model for a directional graph.** A state machine (`fsmview`), a DAG, or the leeway describe→IR→map→DDL→marshal→query pipeline has an *inherent flow*. Force-directed optimises for even spacing and hides that flow; the operator sees a blob that has to be dragged into legibility. `egui_graphs`' built-in hierarchical mode is rudimentary — no cycle handling, self-loops, parallel-edge separation, or edge-label space reservation, all of which real state machines need.
- **Rendering quality is capped by `egui_graphs`' stock shapes** (`DefaultNodeShape`/`DefaultEdgeShape`): labels scale with zoom, arrowheads are crude, and the crate is effectively frozen at its current version. The fit-timing fix (option **A** from the prior analysis) did not touch this; options **B** (custom shapes) and **C** (a real layout engine + our own painter) were left open. This ADR is option **C**.

### Terminology

The class of layout `yFiles` (yWorks) is optimal for is the **layered layout** — yWorks brands it "**Hierarchical Layout**"; the algorithmic framework is the **Sugiyama** framework (cycle removal → layer assignment → crossing minimisation → coordinate assignment → edge routing). The graphs it suits are **directed graphs with an inherent flow/hierarchy** — **DAGs** in the acyclic case, cycles handled by temporary edge reversal. "**Static**" here means the layout is *computed once* (a batch/offline pass), as opposed to a force simulation that runs every frame. So the precise descriptor for this widget is **static layered (≡ hierarchical ≡ Sugiyama) layout for directed flow graphs** — hence the name `layeredgraph`.

`Graphviz` `dot` is the canonical, decades-refined implementation of exactly this — and the right baseline for flat directed graphs / state machines. (For *nested/compound* statecharts — composite states drawn as containers — ELK is arguably stronger on compound nodes + orthogonal routing; `yFiles` is the commercial quality ceiling. Both are out of scope; see Deferred.)

### What we already have to build on

- **A full immediate-mode painter.** [`egui2_definition_d_painter.go`](../../public/thestack/imzero2/egui2/definition/egui2_definition_d_painter.go) → the Rust `PaintCmd` enum exposes filled/stroked rounded rects, circles, lines, polylines, `CubicBezier`, `Arrow{ox,oy,dx,dy}`, `Text{px,py,anchor,font_size,monospace}`, and `SenseRegion` (hit-testing). This is the rendering substrate.
- **A DOT emitter.** [`pushoutgraph/dot/dot.go`](../../public/algebraicarch/pushout/pushoutgraph/dot/dot.go) already writes `digraph { … }`, and `doc/leeway-map/` already shells out to `fdp` — Graphviz is an accepted tool in the toolchain, just not yet in-process.
- **A cgo-free constraint.** The host builds with `CGO_ENABLED=0` ([`rust/imzero2/build_go.sh`](../../rust/imzero2/build_go.sh)). Any layout engine that runs in the Go host must be pure Go.
- **The register-drain + retained-state widget contract** ([ADR-0013](0013-imzero2-stateful-widget-contract.md)) and the demo-registry capture path ([ADR-0057](0057-demo-registry-and-drivers.md)).

This is a **sibling** to `graph` (not a replacement): `graph` stays for genuinely force-directed/live use; `layeredgraph` owns static layered layout.

## Design space (compact)

Three orthogonal questions:

**Q1 — Where does layout run?**
- **α (host-side, chosen):** the Go host computes the layout, ships *positioned geometry* over the FFI, the Rust client paints it. Reuses the painter; layout is deterministic and testable in Go; no graph engine in the client.
- **β (client-side):** ship the graph to Rust, run a layout engine (Graphviz-wasm via wasmtime, or a Rust crate like `layout-rs`) in the client. Duplicates capability the Go host can already host, and the DOT emitter is already in Go. Rejected.

**Q2 — Which engine, and dependency vs clean-room?**
- **D1 — `goccy/go-graphviz` (chosen):** Graphviz compiled to WebAssembly, executed via the `wazero` pure-Go runtime — **no cgo**, cross-platform, version-pinned by the embedded blob. Best-in-class layered layout immediately. (`rigtorp/go-graphviz` is a similar WASM-wrapping alternative; `goccy` is the more widely used.)
- **D2 — clean-room Sugiyama in Go:** sovereign, small, tailored. But layered layout done *well* (Brandes–Köpf coordinate assignment, crossing minimisation, spline routing, label-as-virtual-node placement) is a large, deep effort, and a v1 would ship visibly worse than Graphviz. Boxer's own bar is that reimplementations are justified by **isomorphism** (ImZero ⇄ ImGui) or **closed-loop observability** (spinnaker) — *not* sovereignty alone. Generic graph layout has neither hook, so a clean-room is **not** justified for v1.
- **D3 — small pure-Go Sugiyama dep** (e.g. [`gverger/go-graph-layout`](https://github.com/gverger/go-graph-layout)): no cgo, tiny — but immature and quality well below Graphviz.

**Q3 — What crosses the FFI / how is it drawn?**
- **R1 — layout coordinates → our primitives (chosen):** parse node centres + sizes, edge spline control points, and label positions; draw node = rounded `RectFilled`/`RectStroke` (box) or `CircleFilled`/`CircleStroke` (round); edge = `CubicBezier`/`Polyline`; arrowhead = the existing `Arrow` primitive synthesised from the spline's end tangent; label = `Text`. **This needs zero new `PaintCmd` types.**
- **R2 — replay Graphviz draw-ops (`xdot`/`_draw_`):** literal ellipses/polygons/beziers — higher fidelity but needs a filled-polygon and an ellipse primitive. Deferred fidelity, not v1.
- **R3 — render SVG/PNG, show as image:** simplest, but loses interactivity and needs an SVG/raster path in egui. A possible export/preview mode, not the primary widget.

## Decision

Build **`layeredgraph`**, a sibling widget to `graph`, with:

1. **Host-side layout (Q1-α) behind a `LayoutEngine` seam.** Define a Go interface roughly: `Layout(model GraphModel, opts LayoutOpts) (Layout, error)` where `Layout` carries per-node `{center, w, h, shape}`, per-edge an ordered list of points (straight or cubic-spline control points) + arrow tip + a label box, and an overall bounding box — all engine-neutral. The widget, the FFI payload, and the painter depend only on this interface.
2. **`goccy/go-graphviz` as the v1 engine (Q2-D1).** Build the graph via its `cgraph` API (avoids DOT-string escaping pitfalls) — optionally also accept a **raw DOT string** as a power-user input — run the `dot` engine, render the **`JSON`** format, and parse `pos`/spline/label coordinates into `Layout`. Pure-Go/cgo-free via `wazero`, satisfying the `CGO_ENABLED=0` constraint.
3. **Render from coordinates via the existing painter (Q3-R1).** No new `PaintCmd` variants for v1.
4. **Deterministic by construction.** The embedded Graphviz version is pinned, so layout is reproducible across machines → the demo registers *without* `DemoFlagNonDeterministic`, and `fsmview`'s graph tab (the first consumer — see below) becomes capture-stable.

The clean-room path (D2) and the small pure-Go Sugiyama dep (D3) are **explicitly deferred behind the seam**: because nothing above Graphviz's coordinates crosses the seam, swapping engines later (for blob-size or quality-of-nested-statecharts reasons) is non-breaking and touches only the `LayoutEngine` implementation.

## Subsidiary design decisions

- **Relationship to `graph`.** Sibling, not replacement. `graph` = client-side, live, force-directed (organic relationship graphs). `layeredgraph` = host-side, static, layered (flow graphs). They share the register-drain node/edge accumulator idiom but diverge on where layout runs and what crosses the FFI.
- **`fsmview` is the first consumer ([ADR-0045](0045-imzero2-fsmview-widget.md)).** ADR-0045 §M4 deferred "a richer FSM lib / layout if hierarchical use cases materialise" and chose `egui_graphs` force-directed for v1. This ADR realises the **layout** half of that, and `fsmview`'s Graph tab is the first surface to adopt `layeredgraph` — a state machine is the canonical directed-flow graph and the clearest demonstration. ADR-0045's core decision (two-level statetrooper-backed widget) stands; this is a cross-link and a layout upgrade for its Graph tab, not a supersession.
- **Node shapes (v1):** `box` (rounded rect) and `circle` only, both covered by existing primitives. True `ellipse` (Graphviz default) is deferred (would need an ellipse primitive); use `shape=box`/`shape=circle` in the meantime.
- **Arrowheads (v1):** synthesised with the existing `Arrow` primitive from the edge spline's terminal tangent, rather than replaying Graphviz's arrow polygons. Loses exact arrow-style fidelity (`vee`, `diamond`, …); acceptable for v1.
- **Edges:** Graphviz splines are piecewise cubic → emit one `CubicBezier` per segment; straight edges → `Polyline`. Edge labels → `Text` at the label box centre.
- **Interactivity (v1):** **fit-to-view**, plus node/edge **hover + click** via `SenseRegion` (same event surface as `graph`). **Pan/zoom is deferred to v2** (a client-side scene transform over the painted geometry). **Node dragging / topology editing is out** — a static layout is recomputed, not nudged (that is `egui-snarl`'s job, [ADR-0021](0021-imzero2-snarl-node-editor-binding.md)).
- **Re-layout / caching:** layout is recomputed only when the graph model or layout options change (keyed by a content hash); otherwise the cached `Layout` is reused. This bounds the host-side cost to topology changes, not every frame.
- **License (EPL) — resolved.** boxer is MIT; `goccy`'s embedded `graphviz.wasm` is Eclipse Public License. `goccy/go-graphviz` handles the EPL↔MIT boundary for us: the Go wrapper is MIT and bundles the EPL `graphviz.wasm` as an unmodified artifact, which is distribution-compatible with an MIT consumer (attribution preserved, no copyleft reaching boxer's own MIT code). The `LayoutEngine` seam remains the escape hatch (swap to D3/D2) if this stance ever changes.

## Deferred (defer until needed)

- **Nested / compound statecharts** (composite states as containers): ELK-class capability; Graphviz clusters are serviceable but not its strength. Revisit if hierarchical-state use cases land (ties to ADR-0045 §M4).
- **Higher-fidelity rendering** (R2): ellipse nodes, exact Graphviz arrow styles, filled-polygon arrowheads → add `Ellipse` + `PolygonFilled` `PaintCmd`s then.
- **Pan/zoom (v2)** and node drag-to-pin.
- **Engine swap** to a pure-Go Sugiyama (D3) or clean-room (D2) — gated on blob-size/quality pressure; non-breaking via the seam.
- **SVG/PNG export/preview mode** (R3) — cheap given `goccy` renders these directly; useful for docs/headless, not the interactive widget.

## Alternatives

The options are weighed per-question in [Design space (compact)](#design-space-compact); the rejected/deferred ones, and why:

- **Client-side layout** (Q1-β) — ship the graph to Rust and run a layout engine there. Rejected: it duplicates capability the Go host already has (the DOT emitter is in Go), and host-side layout is deterministic and testable in Go.
- **Clean-room Sugiyama in Go** (Q2-D2) — sovereign and tailored, but layered layout done *well* is a large, deep effort, and a v1 would ship visibly worse than Graphviz. Boxer's bar for reimplementation is isomorphism or closed-loop observability, neither of which generic graph layout has — so it is deferred behind the seam, not adopted for v1.
- **Small pure-Go Sugiyama dependency** (Q2-D3, e.g. `gverger/go-graph-layout`) — cgo-free and tiny, but immature and well below Graphviz quality. Kept as the fallback the `LayoutEngine` seam can swap to under blob-size/quality pressure.
- **Replay Graphviz draw-ops / `xdot`** (Q3-R2) — higher fidelity, but needs new filled-polygon and ellipse `PaintCmd`s; deferred as a fidelity upgrade.
- **Render SVG/PNG and show as an image** (Q3-R3) — simplest, but loses interactivity; a possible export/preview mode, not the primary widget.

## Consequences

- **+** Correct layout semantics for directed flow graphs (FSM, DAG, leeway pipeline) — the actual fix for "the state-machine view is hard to read", not just framing.
- **+** Deterministic, version-pinned layout → capture-stable demos; reuses the painter (no new primitives v1); cgo-free.
- **+** The seam keeps the engine swappable and confines the dependency to one implementation.
- **−** Embeds a multi-MB Graphviz wasm blob + `wazero` (host binary is already ~60 MB, so tolerable, but recorded). An opaque C-as-wasm dependency is a sovereignty/aesthetic cost the seam only partly mitigates.
- **−** Static: re-layout on topology change rather than live animation (intended for this class, but a behavioural difference from `graph`).
- **−** wazero-run Graphviz is slower than native `dot`; negligible at FSM/DAG scale (tens–hundreds of nodes), relevant only at thousands.

## Resolutions at acceptance (2026-06-06)

1. **Name** → `layeredgraph` (capability-honest; matches the "layered" terminology). `dotgraph` rejected as engine-locked; `hiergraph` considered as a shorter alias and set aside for clarity.
2. **First consumer** → `fsmview`'s Graph tab adopts `layeredgraph` (the canonical directed-flow demonstration).
3. **Interactivity** → v1 ships fit-to-view + hover/click; **pan/zoom deferred to v2**; node dragging out of scope.
4. **License** → accepted; `goccy/go-graphviz` handles the EPL↔MIT compatibility (MIT wrapper + unmodified EPL `graphviz.wasm` artifact).

## Status

Accepted (2026-06-06, reviewed by p@stergiotis). The decision is in force; the `LayoutEngine` seam keeps the engine choice (Graphviz → D3/D2) swappable without breaking consumers, and `fsmview`'s Graph tab is the first consumer (see [Resolutions at acceptance](#resolutions-at-acceptance-2026-06-06)). ADRs are append-only; a later engine or rendering change is a Tier 1/2 edit unless it reverses the decision, which would be a superseding ADR.

## Updates

### 2026-11-01 — a node can carry a hit region

`view.RenderOpts.NodeRegion` gives a node a hit region (ADR-0149's 2026-11-01
hit regions) over its painted shape, with a label, a tooltip and optionally a
Tab stop. The view keeps its Go pick (ADR-0228 §SD6) for Hovered, Clicked and
the hover outline; the region adds what the pick cannot — a tooltip at the
pointer, an accessible name, keyboard focus, whose Enter or Space the view
reports as a click. Regions sense hover only, so pan keeps its drag. The view
declares them rather than the caller because only the view knows each node's
painted geometry after fit, pan and zoom. The first consumer is the bow-tie
widget, whose barriers a scene now finds by name.

### 2026-11-01 — a node can be pinned to a layer

A caller can now fix a node's layer instead of leaving it to the engine:
`layeredgraph.Node.Rank`, zero meaning unpinned. The first consumer is the
bow-tie widget (`widgets/bowtie`), whose layers carry meaning — threats,
barrier columns, the top event, the mirrored right half — and so cannot be
whatever minimises edge length. Left to itself, `dot` ranks the threat of a
short path one layer closer to the top event than the threat of a long one,
which is the reverse of the diagram's convention.

Graphviz has no absolute rank, so `goccyengine` expresses a pin in two parts.
Nodes sharing a Rank go into one `rank=same` subgraph. An edge between two
pinned nodes gets `minlen` equal to their Rank difference, or
`constraint=false` when it runs from a higher Rank to a lower one, so it
cannot pull against the pins. What that guarantees, and what the field's doc
states: a connected graph whose nodes are all pinned is laid out on exactly
its Ranks, up to a shift; an unpinned node on a path between two pinned ones
can widen their gap; and two pinned parts no edge joins are placed relative
to each other only through a Rank they share.

The alternative was a chain of invisible anchor nodes, one per Rank, joined
by invisible edges. That is the usual way to give `dot` absolute ranks, and
it was rejected because each anchor takes room in its layer and in the
bounding box, which the layout reports and the view fits to. The parser would
then have had to drop the anchors and recompute the box without knowing the
extent of the edge labels.

A graph that sets no Rank emits the same DOT as before.

### 2026-10-24 — edge labels are measured as painted

Two parallel edges' middle labels overlapped once painted. Graphviz sets an
edge's middle label beside its neighbour with no gap, at the width it
measured, and it measured edge labels in its default Times at 14 pt while the
view painted them in the UI sans at `Style.EdgeFontSize`. Measured on
2026-10-24, the labels "first" and "second" of two parallel edges got centres
30.8 pt apart, and painted in Noto Sans at 13 pt they need 33.9 pt: the
narrow serif under-measured the sans by more than the 1 pt between the sizes.

Edge labels now take the node labels' arrangement from the 2026-06-07 note
below: `fontname=Helvetica` and a reported size the view paints at.
`LayoutOpts.EdgeFontSize` is the painted size (default
`layeredgraph.DefaultEdgeFontPt`, the view's former 11 pt), the engine
measures at that size times a headroom of 1.2, since Noto runs 3–17 % wider
than Graphviz's Helvetica on lowercase words, and `Layout.EdgeFontSize`
reports the painted size. The view paints middle and end labels at it, and
`Style.EdgeFontSize` becomes the fallback for a Layout without one, as
`Style.NodeFontSize` already was. A caller that set only
`Style.EdgeFontSize` paints at the layout's size until it passes the same
value as `LayoutOpts.EdgeFontSize`. End labels take the same font, though
Graphviz still reserves no room for them (ADR-0331 §SD4).

### 2026-10-15 — a multi-line label is painted at the pitch it was laid out at

A box sized for a label of several lines could be too short for the painted
text. Graphviz stacks a label's lines at 1.2 em when it sizes the box; the
painter drew the label as one egui galley, whose line pitch is wider —
about 1.37 em at 24 px — and wider still at small sizes, because egui
rounds line heights to whole pixels (about 1.47 em at 3.4 px). The
shortfall grows by a line's difference per line. Measured on the gallery's
multi-line view (2026-10-15), the free space between a five-line label's
ink and its box's bottom was 3.8 px at 24 px text, 0 px at 8.5 px, and
−0.3 px at 3.4 px — the overflow a fitted, dense graph shows.

The view now paints a multi-line label line by line, at Graphviz's 1.2 em
around the anchor. The layout is unchanged, and the painted lines span the
height the box was sized for at any scale: after the change the same
measurement gives a constant gap per scale, whatever the line count. Lines
are centred each, as Graphviz centres the lines of a `\n` label, where the
galley had left-aligned them as a block. The vertical metric difference
therefore needs no margin of its own, unlike the horizontal one the
2026-06-07 note below describes.

### 2026-10-15 — parallel edges are kept (ADR-0331)

[ADR-0331](./0331-layeredgraph-entity-diagrams.md) retires the
one-edge-per-ordered-pair contract. Every edge of the model is laid out and
returned, in model order, matched back to its model edge by its Graphviz name
rather than by its endpoints, so two edges between the same nodes — two loops
on one node included — come back as two `EdgeLayout`s. Each edge carries an
ID (`Edge.ID`, its index when empty), and the view's `EdgeStroke` and
`EdgeWidth` hooks take the laid-out edge instead of its endpoints. A consumer
that passed the same pair twice and saw one edge now sees both.

A correction to the body: §Subsidiary design decisions and
[Resolutions at acceptance](#resolutions-at-acceptance-2026-06-06) item 3 call
pan/zoom deferred to v2. It shipped on 2026-06-06 as an opt-in
`view.ViewState`, passed through `view.RenderOpts.State`; fit-to-view stays the
default.

### 2026-08-05 — an ordinal magnitude on both element types (ADR-0167)

[ADR-0167](./0167-layeredgraph-magnitude.md) adds the widget's first magnitude
vocabulary, additively: `Edge.Weight` and `Node.Weight`, an `EdgeWidth` hook on
`view.RenderOpts` beside the three colour hooks, `LayoutOpts.NodeFontSize`, and
a per-node `NodeLayout.FontSize`. Every existing consumer passes nothing, and
the mappings decline universally when no element carries a weight, so a
weightless graph lays out and renders exactly as before — asserted rather than
argued.

An edge's weight never reaches the DOT emission; a node's does, because
magnitude scales the font its label is laid out at and Graphviz then fits the
box to it. Two consequences for anyone caching layouts or reading this ADR's
own text:

- A caller that memoises a layout must key on **node** weights (play's Network
  panel does). Edge weights deliberately stay out of such a key.
- The note below on box metrics ends with "a gap the margin already hides".
  That stops being true once fonts scale: the estimator's error is proportional
  to the drawn text, so a scaled label outgrows a pad calibrated at the
  layout-wide size and the painter clips it. The pad now scales with each
  node's own font, *relative to the layout-wide size*, which leaves unweighted
  nodes on exactly the calibrated value. The deferral itself still stands —
  this widens the margin, it does not bypass the estimator.

### 2026-06-07 — why box metrics use Helvetica, not the render font

`goccyengine` lays out every node with `fontname=Helvetica` while the painter draws the label in the UI sans font (Noto Sans). This is a **constraint of the embedded engine, not a free choice** — recorded so it is not re-investigated:

- The embedded `graphviz.wasm` measures text during `dot` with its **built-in PostScript estimator**: average-character-width tables for the standard-35 PS families (Times, **Helvetica**, Courier, Symbol). `goccy` registers **no** Go-side text-layout engine (the `TextLayoutEngine` WASM bridge is generated but never wired), and no pango/cairo/gd plugin is compiled in — so nothing can make the WASM engine shape a real TrueType font; an unknown `fontname` (`NotoSans`) just maps back to a default PS family.
- `goccy`'s TrueType/freetype `FontLoader` lives only in the **PNG raster path** (`gvc/image_renderer.go`). We consume `XDOT` *geometry* (Q3-R1) and never call `RenderImage`, so a loaded font cannot reach our box sizes.
- Of the families the estimator knows, **Helvetica** (sans) is closest to Noto Sans; the default **Times** (a narrow serif) under-measures the wider sans and long labels overflow the box in the painter. A small node-`margin` bump absorbs the residual Helvetica↔Noto difference. See [`goccyengine.go`](../../public/thestack/imzero2/egui2/widgets/layeredgraph/goccyengine/goccyengine.go).

**Exact alignment would mean bypassing the estimator**: plumb the configured main-font TTF into the Go render loop (today it reaches only the Rust client, as a launch arg — [`application.go`](../../public/thestack/imzero2/application/application.go)), measure each label with a Go shaper matching egui's `ab_glyph`/`rustybuzz` advances (still approximate, cross-language), bake the variable font (`NotoSans[wght]`) to egui's weight, and feed Graphviz fixed `width`/`height` + `fixedsize=true`. A real project with cross-engine metric risk, for a gap the margin already hides — **deferred** behind the `LayoutEngine` seam (the natural home is a pure-Go Sugiyama that could share the renderer's shaper).

Also recorded (append-only, non-reversing): the view gained a per-node `NodeText` hook so a graph mixing light/dark node fills can pair label ink per node; `Layout` now reports the `FontSize` it sized boxes to and the view paints node labels at it — single-sourcing the box-metric and render font sizes so they cannot drift. `apps/capinspector`'s broker schematic is the **second consumer** after `fsmview`.

## Updates

### 2026-09-12 — the pick moved into Go

Hover and click were reported by one `PaintSenseRegion` per node, emitted
before the canvas so the regions won the hit test. They are now a Go-side
pick over the painted shapes, against the pointer the canvas's own registers
carry ([ADR-0228](./0228-hosted-canvas-rendering-and-graph-widget-sharing.md)
§SD6). The reasons are the ones ADR-0224 §SD3 gave for graphview and they
apply here at a smaller scale: one `ui.interact` per node per frame, and a
hit-test priority that lives in an emission order rather than in one place.
The pick tests what `drawNode` drew — a circle by its radius, an ellipse by
both, a box by its rect — and the last match wins, a later node being painted
over an earlier one.

The visible change is that a host with pan enabled now pans from a drag
starting anywhere, including on a node, where the node's region used to
swallow it; this widget does not move nodes, so that drag meant nothing. The
other reason for the change is that it is what a widget needs before it can be
drawn inside a canvas another widget owns, which is ADR-0228's subject.

### 2026-12-26 — selection, rank spacing and keys in `view.Render`

Changes for graphs too dense to read at a glance. The engine seam is as it was.

- **Selection.** `RenderOpts.Selected` names a node. It, its edges and its
  neighbours keep their strength and the rest recedes. Hovering a node only
  brings its edges out, since a drawing that dimmed with every move of the
  pointer would flicker. An edge whose colour the host declared keeps it when
  brought out, except the one under the pointer.
- **Rank spacing.** A graph with many nodes on few ranks is wide and shallow:
  its edges run nearly level while most of the canvas is empty.
  `layeredgraph.Spread` moves the ranks of a finished layout apart
  (`RenderOpts.SpreadRanks`). The engine's rank separation is not used for this
  because the right distance depends on the size of the canvas, and a resize
  should not run Graphviz. Edges are stretched with the gap they cross, not
  routed anew. `Layout.RankDir` records which way the ranks run.
- **View.** The zoom keeps the place under the pointer, a double-click on empty
  canvas shows the whole graph, and a fit no longer enlarges a graph of one node
  until it fills the canvas.
- **Keyboard and names.** With a `ViewState` the drawing is one Tab stop and the
  arrows go from node to node (package `spatialnav`, shared with graphview).
  Space clicks one. Enter does not: a captured key is taken with any modifier,
  and play runs its query on Ctrl+Enter.
  Nodes have accessible names, and a hovered edge says which nodes it joins. A
  host that passes `NodeRegion` still declares all of this itself.

## References

- Existing widget: [`egui2_definition_d_graphs.go`](https://github.com/stergiotis/boxer/blob/ebb366850daa99711f2dbca044ec3b5f3dd31185/public/thestack/imzero2/egui2/definition/egui2_definition_d_graphs.go); painter: [`egui2_definition_d_painter.go`](../../public/thestack/imzero2/egui2/definition/egui2_definition_d_painter.go); DOT emitter: [`pushoutgraph/dot/dot.go`](../../public/algebraicarch/pushout/pushoutgraph/dot/dot.go).
- [ADR-0045 fsmview](0045-imzero2-fsmview-widget.md), [ADR-0013 stateful-widget contract](0013-imzero2-stateful-widget-contract.md), [ADR-0057 demo registry & capture](0057-demo-registry-and-drivers.md), [ADR-0021 snarl node editor](0021-imzero2-snarl-node-editor-binding.md).
- `goccy/go-graphviz` (WASM/`wazero`, cgo-free): <https://github.com/goccy/go-graphviz>; `wazero`: <https://wazero.io/>; Graphviz JSON output (coordinates): <https://graphviz.org/docs/outputs/json/>.
- Layered layout background: yWorks "Layered Graph Layout" <https://www.yworks.com/pages/layered-graph-layout>; Sugiyama / layered graph drawing <https://en.wikipedia.org/wiki/Layered_graph_drawing>.
- Pure-Go Sugiyama alternative (D3): [`gverger/go-graph-layout`](https://github.com/gverger/go-graph-layout).
