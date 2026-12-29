---
type: adr
status: accepted
date: 2026-07-29
reviewed-by: "p@stergiotis"
reviewed-date: 2026-07-29
---

# ADR-0149: porting the ImPlot core to Go on the painter lane

## Context

Charting in imzero2 lives on two substrates today, and both are showing their
limits from opposite directions.

**The egui_plot bridge is narrow and grows by seam work.**
`egui2_definition_d_plot.go` bridges eight elements (line, scatter, bars,
h/v-line, boxes, polygon, text) into a Rust-side `egui_plot` drain. Roughly
eight call sites use it (imztop's cpu/gpu/mem/rate panels, imzrt's sched/heap
panels, play's projection pane, fibscope, terrainscope, the ecdf widget). Every
missing feature — heatmaps, error bars, annotations, drag tools, subplots,
linked axes, legend interaction readback — costs a bespoke IDL element plus a
bespoke readback channel, and the plotting logic accumulates in the Rust layer
that the architecture otherwise keeps thin. `egui_plot` itself is a
community-maintained crate since its split from egui, on a slower cadence than
egui proper.

**The canvas widget zoo re-rolls plot machinery.** The widget layer holds ~48
Go widgets on the painter lane; among them `axisruler`, `ecdf`, `boxenplot`,
`distsummary`, `spectrumdisplay` and `timeline` each hand-roll some subset of
axes, tick placement, zooming and legends. The duplication is visible and the
interaction idioms have started to diverge.

What is missing is a shared plotting *core* — transforms, axis/tick machinery,
an interaction state machine, legends, and a breadth of item renderers — in Go,
where every other widget already lives. Rather than design one from scratch,
this ADR proposes porting the core of [ImPlot](https://github.com/epezent/implot)
(MIT, Evan Pezent), chosen because it is single-author consistent, proven, and
immediate-mode first — its frame protocol maps onto imzero2's per-frame
declaration model as a transliteration, not a paradigm inversion.

Load-bearing findings, measured against upstream ImPlot v1.1-WIP (commit
`d65a2be`) and the current tree:

- ImPlot is ~12.6k LOC of C++ excluding its demo (`implot.h` 1.4k, internal
  header 1.7k, core 5.9k, items 3.5k) with 159 public entry points, most
  instantiated over ten scalar types by macro — a surface Go generics collapse
  to one implementation each.
- Its Dear-ImGui contract is four seams: raw triangle emission (the item
  renderers write vertices directly; 111 `_VtxWritePtr` / 72 `_IdxWritePtr`
  sites), text draw + measure (23 `CalcTextSize` sites), mouse input with
  anchored wheel and cursor shape (15 `SetMouseCursor` sites), and ID-keyed
  per-plot state (`ImPool`/`ImGuiStorage` — plain maps in Go). There is no
  draw-list splitter; series drag-drop is an optional feature (18 sites).
- A large share of `implot.cpp` (estimated ~40%) is chrome, not core: the
  style editor, metrics window, user guide, and ImGui-widget context menus.
- The painter lane (`egui2_definition_d_painter.go`) already carries
  implot-shaped primitives: polyline and filled polygon **with homogeneous
  array arguments**, line/dashed line, rect, circle, ellipse, bezier, anchored
  text, sense regions — accumulated Rust-side and drained by `paintCanvas`
  into an `allocate_painter` canvas in relative coordinates.
- Input readback is essentially complete for a plot: per-canvas hover (r14),
  response flags (r7), and hover-scoped wheel scroll/zoom **with the hover
  anchor** (r23, [ADR-0140](./0140-imzero2-hover-scoped-wheel-capture.md)) —
  the anchored-zoom primitive ImPlot's pan/zoom needs. Modifier and pointer
  fetchers exist; cursor-shape control shipped separately.
- Two gaps are real: `drain_paint_cmds_to_painter` applies no per-command clip
  (ImPlot needs an inner plot-area clip with tick labels outside it), and no
  text-measurement channel exists — widgets estimate character widths
  (`timeline.go`'s ASCII-only estimate, documented as underestimating CJK
  2–4×). For numeric tick labels the estimation idiom is nearly exact.
- In-plot raster composition has one in-tree precedent, and it is not
  general: the play map's `MapRaster` overlay (bounds-pinned texture,
  version bump + starved-texture re-ship) drains inside the walkers widget
  only; the painter lane has no textured-image command. Complex (concave,
  holed) polygon fill is likewise served today by CPU rasterization in the
  `worldmap` widget — supersampled scanline even-odd fill plus a per-pixel
  index buffer for O(1) hover picking — precisely because egui's polygon
  fill is convex-only.
- The mesh draw-stream lane
  ([ADR-0128](./0128-imzero2-mesh-draw-stream-codec-lane.md)) is the
  remote-access *output* codec (egui → viewer). It is not a Go-side triangle
  API and does not serve as the ImDrawList replacement.
- An ImGui-based predecessor of imzero2 bound ImPlot's C++ API to Go over
  generated FFI wrappers, so the API surface is familiar territory; that
  approach's premise (a live Dear ImGui context) vanished with the move to
  egui.

## Design space (QOC)

**Question.** Where does the plotting engine live, and where does its design
come from?

**Options.**

- **O1** — **Deep-bridge `egui_plot`.** Keep the engine Rust-side; extend the
  IDL element-by-element toward ImPlot's feature set.
- **O2** — **Port the ImPlot core to Go** on the painter lane; re-idiomize the
  API, preserve the frame protocol and interaction model.
- **O3** — **Continue the organic widget zoo**, extracting shared axis/scale
  packages opportunistically (`axisruler` as the seed).
- **O4** — **Adopt a retained-mode Go library** (gonum/plot or similar).
- **O5** — **Render-to-texture** via a Rust plotting backend, shown as an
  image.
- **O6** — **FFI-bind ImPlot's C++** as the predecessor did.

**Criteria.** Seam tax per new feature; where logic accumulates (Go-first
doctrine); interaction fidelity (hover, anchored zoom, box-select, legend
interaction); immediate-mode fit; performance ceiling; dependency sovereignty;
effort.

## Decision

Adopt **O2**: port the ImPlot core to a new Go package on the painter lane.

### SD1 — Port, don't bind

ImPlot cannot run without a live Dear ImGui context (`GetCurrentWindow`,
`ButtonBehavior`, IO, font atlas). Binding it beside egui means embedding a
second UI runtime — second input pipeline, second font atlas, second draw
list — inside one surface. The predecessor's binding was sound *under ImGui*;
under egui the approach is structurally dead. The port carries the design, not
the object code.

### SD2 — Port contract: core, not chrome; protocol, not API

Ported: the plot frame (`BeginPlot`/`Setup*`/`Plot*`/`EndPlot` ordering
semantics), f64 transforms, axis/tick locators and formatters, the interaction
state machine (pan, anchored zoom, box-select, double-click fit,
axis-constrained variants), legends, and the item renderers.

Not ported: the style editor, metrics window, user guide, demo shell, and the
ImGui-widget context menus — menus are re-expressed with native egui2 widgets
in a later milestone; series drag-drop is deferred (SD6).

The public API is re-idiomized Go, not a mirror: generics replace the
ten-type macro instantiation, option builders replace flag soup, `c.IdScope`
carries the id discipline. What is preserved verbatim is the *frame protocol*
and interaction semantics — that is the proven part.

### SD3 — Substrate prerequisites (M0)

Two small painter-lane additions, both generally useful beyond plotting:

- **Clip push/pop opcode** (`PaintCmd::PushClip`/`PopClip` over
  `Painter::with_clip_rect`) — the inner plot-area clip. Also retires the
  manual overflow workarounds in existing canvas widgets.
- **Batched markers and rects** (`paintMarkers(xs, ys, shape, size, col)`,
  `paintRectsFilled(...)` with homogeneous arrays) — scatter and small
  heatmaps at one opcode per series instead of one per point.

### SD4 — Precision split: f64 plot space, f32 emission

Plot-space math stays `float64` Go-side; projection to `f32` happens only at
paint-command emission. This is ImPlot's own double/float split and is what
keeps deep zoom correct; the painter lane's f32 relative coordinates are
post-projection, so nothing is lost.

### SD5 — Dense-raster routing and in-plot image composition

Small heatmaps draw as batched rects; above a cell-count threshold they route
to a texture (the spectrogram and play-map rasters are the data-path
precedents). The threshold is measured, not guessed, during M4.

The texture route needs raster, vector and axes composited inside one plot,
and no general primitive exists for that today (see Context: `MapRaster` is
walkers-only). M4 therefore adds a **`paintImage` opcode** — a textured rect
by texture id, clipped like any other paint command — generalizing the
`MapRaster` protocol (version bump + starved-texture re-ship) rather than
inventing a new one. The same opcode serves `PlotImage` and future raster
underlays (maps, geo panels). It is deliberately not in M0: M0 carries only
what M1–M2 consume, and `paintImage`'s first consumer is M4.

### SD6 — Deferrals, recorded

- **Text-measurement fetcher.** Numeric ticks are served by the estimation
  idiom; a frame-lagged `fetchTextSize` would polish legend sizing. Deferred.
- **Per-vertex-color mesh opcode** (`paintMesh` over `epaint::Mesh`) — needed
  only for colormap-gradient fills (two call sites upstream), concave fills,
  and a future ImPlot3D port. Deferred, with a proven fallback: the
  `worldmap` widget already CPU-rasterizes concave, holed polygons
  (supersampled scanline fill plus a per-pixel index buffer for picking)
  because egui's fill is convex-only. Filled contours and similar geoms take
  that path — rendered through SD5's `paintImage` — until a tessellating
  opcode exists.
- **Series drag-drop** and the re-expressed context menus follow the core.

### SD7 — Coexistence and migration

The egui_plot bridge stays untouched while the port lands. New chart work
targets the port once M1 ships; the existing bridge users migrate
opportunistically; bespoke widgets (`axisruler` first) adopt the shared core
where it pays. Deprecating the bridge is a separate later decision, taken only
when the port covers the subset actually in use.

### SD8 — Home, license, provenance

Package `implot` under `public/thestack/imzero2/egui2/widgets/implot` — the
name states the provenance honestly. The port is a derivative work: it carries
upstream's MIT license text and attribution in-package. Authorship provenance
follows the git-trailer discipline
([ADR-0083](./0083-retire-llm-generated-build-tags.md)); no in-file markers.

### Milestones

- **M0 — SD3 primitives in the painter IDL + regen.** ✓
- **M1 — Plot frame core.** ✓ Transforms, linear axes, tick locator/formatter,
  grid, line series, pan / anchored zoom / box-select / double-click fit,
  hover readout.
- **M2 — Legend + item breadth.** ✓ Toggle, hover-highlight; scatter/markers,
  bars, shaded, stairs, stems, infinite lines.
- **M3 — Scales and time.** ✓ Log/symlog, time-axis locators and formatting
  (Go `time` replaces the C localtime machinery).
- **M4 — Heatmap + histograms (1D/2D) with SD5 routing.** ✓ The `paintImage`
  opcode lands here with its first consumer; colormap integration with the
  existing `colormap`/`colorscale` widgets.
- **M5 — Tools.** ✓ Drag lines/points/rects, annotations, tags; native context
  menus.
- **M6 — Subplots and linked axes.** ✓
- **M7 — Remainder.** ✓ Error bars, pie, digital, images; bridge-user migration
  begins.

Each milestone ports its sections of `implot_demo.cpp` (3k lines — the de
facto spec) into the demo registry
([ADR-0057](./0057-demo-registry-and-drivers.md)) as the acceptance corpus,
with TestDriver screenshot goldens.

## Alternatives

- **O1 — deep-bridge `egui_plot`.** Cheapest per *element*, but every
  interactive feature (legend clicks, drag tools, linked axes, subplots)
  needs its own IDL seam and readback channel; the seam tax compounds, and
  plotting logic accumulates Rust-side against the Go-first doctrine, in a
  community crate on a slower cadence. Killed as the growth path; the
  existing bridge is retained as-is during migration (SD7).
- **O6 — FFI-bind ImPlot C++.** Requires a Dear ImGui runtime beside egui:
  two input pipelines, two font atlases, two draw lists. Structurally dead
  since the ImGui→egui move. Killed.
- **O4 — retained-mode Go libraries (gonum/plot et al.).** Figure-oriented,
  allocation-per-frame, no interaction model; inverting them to immediate
  mode discards the thing adopted. Killed.
- **O5 — render-to-texture backends.** Forfeits per-element hover and
  interaction granularity, is resolution-coupled, and reintroduces a
  Rust-side plotting dependency. Killed as a general path; the texture lane
  remains exactly for dense rasters where interaction is per-region anyway
  (SD5).
- **O3 — organic widget zoo only.** Bespoke widgets stay right for bespoke
  domains, but as the *only* path it keeps re-rolling axes/zoom/legend with
  diverging idioms. Not killed — demoted from only path to sibling path; the
  ported core becomes its shared substrate.
- **Other port sources.** ImPlot3D: same author family, plausible follow-on,
  blocked on the deferred mesh opcode (SD6) — deferred, not killed. uPlot /
  ECharts and similar: wrong substrate (DOM/JS) and wrong paradigm. Killed.

## Consequences

### Positive

- One coherent, Go-native plotting layer with a proven interaction model;
  the hard-to-design part (zoom/fit/select/legend semantics) arrives
  pre-designed and battle-tested.
- Consolidation target for the axis/tick/zoom machinery currently re-rolled
  across the chart-like widgets.
- Sovereignty: the plot engine moves out of a community Rust crate into code
  governed by the repo's own tooling; upstream ImPlot is stable and
  slow-moving, so the port does not chase a target.
- The M0 primitives (clip, batched markers/rects) benefit every canvas
  widget, not just plots.
- Go generics land the core meaningfully smaller than the C++ it ports.
- The demo corpus doubles as an acceptance suite that slots directly into
  the demo-registry screenshot pipeline.

### Negative

- A substantial port: estimated 8–12k LOC of Go across the milestones
  (roughly five timeline-widgets); each milestone ships usable value, but
  the total is real.
- Performance ceiling: the port inherits epaint tessellation rather than
  ImPlot's raw pre-tessellated vertex path. This matches the status quo
  (the egui_plot bridge pays the same cost) but not native C++ ImPlot;
  very large series need Go-side decimation (min-max/LTTB), which is
  desirable anyway. Estimated wire cost is not the bottleneck (a 100k-point
  polyline is ~800 KB/frame of bulk f32 copy during interaction).
- Two plotting systems coexist until migration completes (SD7).
- Chrome re-expression (context menus, legend popups) is a second pass;
  part of ImPlot's feel lives there and M1–M4 will feel spartan.
- MIT attribution and derivative-work bookkeeping must be carried
  in-package (SD8).

### Neutral

- The egui_plot bridge and its call sites are untouched short-term.
- ADR-0128's mesh lane is unaffected; it remains the remote-access codec.
- The `axisruler`/`colormap`/`colorscale` widgets continue to work; they
  become adoption candidates, not casualties.

## Status

Accepted (2026-07-29). The upstream dependency profile and the
painter-lane/readback inventory above are measured against the tree; the
port-size, chrome-share, and wire-cost figures are estimates. Next concrete
step: M0 (SD3) — the clip and batch opcodes — which is small, independently
useful, and de-risks the item-renderer wire costs before M1 commits to them.

## Update 2026-07-30 — M0 and M1 landed; the substrate grew a per-canvas pointer register

M0 shipped as specified (commit fd225712): the clip stack, marker batch and
rect batch opcodes, with a `painter_m0` gallery demo as the acceptance
capture. M1 shipped as `widgets/implot`: the Begin/Setup*/items/End protocol
with setup locking, the ported nice-number locator and step-precision
formatter, the f64→f32 transform split, layout/grid/ticks/border, NaN-split
line series clipped by the M0 stack, and the four gestures — drag pan,
pointer-anchored wheel zoom, double-click fit, Shift+drag box-zoom — all
verified interactively (egui-mcp driving; the box transform additionally
verified numerically against a logged probe).

Implementing the gestures surfaced substrate needs beyond SD3, now part of
the painter lane:

- **R24, a per-canvas pointer register.** The existing R14 canvas pointer is
  a single-slot, last-canvas-wins register — workable only while one canvas
  renders per interpreted frame. R24 mirrors ADR-0140's R23 shape: every
  `paintCanvas` and every `paintSenseRegion` stamps a row keyed by its
  widget id — screen origin, canvas-relative pointer, and a modifier
  bitmask — drained by `fetchR24CanvasPointers` into
  `StateManager.GetCanvasCursor`.
- **Event-exact anchoring.** Machine-speed input batches press, moves and
  release into one or two frames, which breaks frame-end sampling twice
  over: a gesture position read at frame end starts mid-drag, and a
  modifier pressed and released within a batch is invisible to the
  frame-end modifier state. The sense-region row therefore reports the
  press origin (`pointer.press_origin`) and the press event's own
  modifiers on the drag-started frame. Human-speed input never notices;
  driven input requires it.
- **u8h wire write.** The modifier column is the first u8 array a fetcher
  returns; the FFFI io layer gained `write_plain_u8h` and the Go runtime
  the matching slice iterator.

Deviations recorded in the package doc: box-zoom is Shift+drag rather than
upstream's right-drag (the R7 response flags do not say which button
dragged; a `DraggedBy` flag is a candidate substrate addition), and the
y-axis label renders horizontally (no rotated-text paint command). One
verification caveat: the egui-mcp driver does not stamp modifiers onto
synthesized pointer events, so the Shift-gated path itself was verified by
temporarily inverting the gesture mapping; the modifier routing is
code-reviewed for held-shift input but has not been exercised by a real
hand.

## Update 2026-07-30 (2) — M1 through M6 landed; the estimate was high

The remaining structural milestones shipped the same day, one commit each:
M2 items + interactive legend (03cae65e), M3 time/log/symlog scales
(c5a43940), M4 heatmaps/histograms + the `paintImage` opcode (afa77f85),
M5 drag tools, annotations, tags and the native context menu (fd03b35c),
M6 subplots + linked axes via the upstream `SetupAxisLinks` pointer
contract (06d5020f). Each milestone landed with unit tests, a gallery
demo captured by the tour, and — for every interactive feature — an
egui-mcp driving session against the live app; the driving sessions
caught three real gesture bugs the tour structurally cannot see.

Calibration against the proposal: the estimate of 8–12k lines of Go was
high by roughly 4×. The package stands at ~2.3k lines including tests
for the M0–M6 feature set, because the painter lane and egui absorb what
`implot.cpp` spends most of its bulk on (draw-list management, text
shaping, input plumbing) and Go generics collapse the ten-type getter
expansion to nothing. One design change earned its keep beyond the
port: gestures compose in a pixel-space window inverted through the
transform once, which made pan/zoom/box-zoom scale-agnostic — log and
symlog axes got correct interaction with zero scale-specific gesture
code.

Two repo-level cautions surfaced en route, neither implot-specific:
widgets addressed by absolute ids render and take clicks but do not
read back through `SendResp` (the context menu uses relative ids; the
bindings quirk deserves a root-cause pass), and a committed hand-patch
was found living inside interpreter.rs's generated region
(`WINDOW_TOPMOST`), which every regen silently deletes — re-applied and
flagged in afa77f85; it needs a home in the IDL or the hand-maintained
section.

Remaining: M7 (error bars, pie, digital, image items; the egui_plot
bridge call-site migration begins) and the deferred set of SD6 — all
still descoped, none blocking. Accrued contract deviations live in the
package doc.

## Update 2026-07-30 (3) — M7 landed; bridge migration opened; a legend hit-test bug found and fixed

M7 shipped the remaining items: vertical and horizontal error bars
(asymmetric; symmetric by passing the same slice twice), pie charts
(plot-space geometry like upstream, so anisotropic axes render an
ellipse; slices wider than a half circle are split so the painter's
convex-only fill renders them correctly, where upstream accepts the
artifact), digital channels (bottom-pinned in pixel space, x-fit only,
visible channels stack in declaration order), and the image item on the
M4 `paintImage` opcode (caller-owned RGBA pixels plus a content version
driving the ship-once protocol — the substrate has no GPU texture
handles to pass, so upstream's texture-id parameter re-expresses as
pixels + version). The `implot_m7` gallery demo is the acceptance
capture; unit tests cover the new pure logic (pie spans, arc chunking,
digital run merging, error-bar fit).

Three API additions came from porting fidelity rather than new scope:
same-label items now share one palette slot and one legend entry (the
upstream label→item registry semantics — error bars merge into the
series they decorate), `SetNextColor`/`SetNextWeight` port the two
halves of upstream's `SetNextLineStyle`, and `Begin` honors the
ImGui-family `"##id"` hidden-title convention.

The egui-mcp driving pass for M7 caught a bug present since M2: the
legend's sense regions were emitted before the plot-area region, and
sense-region emission order is hit-test priority (later wins), so the
area region swallowed every legend click — the legend rendered but
never toggled. Legend regions now emit last, after the area and the
drag tools, matching upstream's z-order where the legend outranks plot
interaction. A second latent fit bug fell out of the new tests: the
shared fit loop keyed its bound to `len(xs)`, so `InfLinesH` (nil xs)
never contributed its y extent to auto-fit.

SD7 migration opened with fibscope: its egui_plot-bridge trade-off plot
now renders through the port (the advisor's pick line became
`InfLinesV`; the pinned series colors ride `SetNextColor`). Seven-ish
bridge call sites remain (imztop cpu/gpu/mem/rate, imzrt sched/heap/gc,
play's projection pane, terrainscope, the ecdf widget); bridge
deprecation remains a separate later decision per SD7.

## Update 2026-07-30 (4) — SD7 migration complete: the bridge has no consumer left but its own demo

Every remaining egui_plot-bridge call site moved onto the port in one
arc: imzrt's seven history plots (sched ×2, heap ×2 including the
stacked memory-class bands and the GOMEMLIMIT reference line, gc ×3),
imztop's panels (network/disk rate plots, gpu busy, memory history, and
the per-core sparkline grid), terrainscope's sweep and distribution
plots, play's UMAP projection pane with its click-to-select readback,
the ecdf and boxenplot widgets with their distsummary host (both
inspector tabs) and ecdfdigest adapter, and the IDS showcase's
data-encoding plot. The bridge (`egui2_definition_d_plot.go` and its
Rust drain) now has exactly one in-tree consumer: its own gallery demo.
Deprecating it remains a separate decision per SD7 — but that decision
is now unblocked.

The migrations pulled a second batch of ports and house extensions into
implot, each named for what it is:

- Upstream API ports: two-curve `ShadedBetween` (terrainscope's
  uncertainty envelopes; the ecdf band as step-expanded plateau
  rectangles), `SetupAxisTicks` (imztop's Talbot y-ticks; the fixed
  quarter-point F(x) marks), `SetupAxisLimitsConstraints` (the ecdf
  popups' clamped viewports), `NoInputs` (sparklines and inert popups —
  hover sensing stays on so crosshair readers keep working), `NoLegend`,
  `Text` (upstream PlotText; the boxenplot "+N" outlier labels), and
  `FitNext` (the programmatic reset-zoom fit).
- House extensions, documented as such: a `Boxes` letter-value series
  (upstream has no box item; per-box fills), `IncludeX`/`IncludeY`
  (egui_plot's include, natural on the existing fit machinery),
  `TimeTicksLocal` (local-calendar ticks the monitoring apps want;
  upstream's time locator is UTC), `AxisFlagsFollow`
  (follow-the-rolling-window-until-touched, the egui_plot auto-bounds
  model; a double-click resumes following — verified live on imzrt's GC
  sawtooth), `Clicked`/`HoverPlotPos` accessors (plot-space readback:
  play's nearest-point selection, the ecdf/boxenplot crosshairs), and
  `NewDetached` for headless widget tests. Gutters collapse under
  NoTickLabels so 88×44 sparklines keep a usable plot area; plots that
  filled their pane on the bridge now size from the R18 available-size
  register (one frame behind).

Verified by the widgets tour (ecdf, boxenplot, distsummary,
terrainscope, fibscope captures) and live egui-mcp sessions against
real data: imztop's network rate plot with local-time ticks and
per-device legend, the per-core sparkline grid, imzrt's GC sawtooth
(including the follow/freeze/resume interaction contract), and
distsummary's both inspector tabs — the boxenplot tab's hover readout
exercising HoverPlotPos on a NoInputs plot. Play's projection pane
compiles and is code-reviewed but was not driven live (it needs a
ClickHouse-backed query run plus a UMAP fit); its Clicked() path is the
same register mechanism the drag tools use. Known visual deltas, all
accepted: the boxenplot popup no longer hides its plot background, the
per-box hover highlight of egui_plot's BoxPlot is replaced by the
crosshair + status-line affordance, and pan is now enabled on the ecdf
plots (constraints bound it).

## Update 2026-07-30 (5) — the egui_plot bridge is retired

With the in-tree call sites migrated (Update 4) and the remaining
out-of-tree consumers ported by hand, the SD7 deprecation decision is
taken: the bridge is removed. Gone are the plot IDL definition (eight
elements plus the ~30-option drain node), the generated Go and Rust
surfaces it produced, the hand-maintained Rust element structs and
per-frame registers, the R15 plot-pointer register with its
`PlotFluid.SendResp` click readback, the bridge's own gallery demo, and
the `egui_plot` crate dependency. The walkers camera register (the
other R15 family) and the register-drain pattern itself — still used by
the table, tree and graph drains — are untouched; the skills documents
now cite those as the pattern's live examples.

Removal mechanics worth recording: the regen deleted the
`WINDOW_TOPMOST` hand-patch from `interpreter.rs`'s generated region
for the second time — that patch has since been moved into the Window
block's IDL snippet (commit `c00ae94d`), so it now regenerates rather
than needing re-application — and the plot element structs, state
fields, constructor inits and per-frame clears all lived in the
hand-maintained region and were removed by hand ahead of the regen —
`egui2gen` type-checks the bindings package before writing, so the
hand-written `PlotResponse`/`GetPlotPointer` plumbing had to go first.

## Update 2026-07-31 — the custom-item lane (adoption-survey P2)

The [adoption survey](../explanation/implot-adoption-survey.md) identified
one gap blocking the second adoption wave (bespoke widgets adopting the
plot frame while keeping their own items): upstream's custom-rendering
idiom — `GetPlotDrawList` + `PushPlotClipRect` + `PlotToPixels` — was
never ported. It now is, with one structural change forced by the port's
own architecture, agreed in a design dialogue before code.

Upstream locks axes at the first item, so `PlotToPixels` works
immediately; this port defers emission to `End` so auto-fit resolves
against the whole frame's data first (an M1 design choice that removed
upstream's one-frame fit lag). The frame transform therefore does not
exist between `Begin` and item declarations — an exported
`PlotToPixels` could only return last frame's transform and would smear
custom drawing by one frame during pan/zoom, and painting after `End`
lands in the next widget's canvas (the `PaintCanvas` drain has already
been emitted). The literal upstream API shape is structurally dead here;
custom drawing became a closure the plot invokes during emission:

- **`Custom(label, fn)` / `CustomUnclipped(label, fn)`** record a
  `kindCustom` item; the closure runs inside `End` with a `DrawCtx` —
  the exported frame `Transform` (`PxX/PxY/PlotX/PlotY`, the
  axis-separated `PlotToPixels`/`PixelsToPlot`), the plot-area rect,
  canvas size, and the item's resolved color/weight/legend-hover state.
  Because items emit in declaration order from one list, custom items
  inherit upstream's call-order z-model, palette-slot assignment, legend
  rows with visibility toggles (a hidden custom's closure is not
  invoked), and same-label merging — the internal `BeginItem`/`EndItem`
  protocol upstream custom plotters use, re-expressed for free.
- **Clipping**: clipped to the plot area by default; the unclipped
  variant lifts the clip for gutter spill (callouts, gutter
  decorations), restoring the M0 clip stack around the call.
- **Fit**: custom items declare their extent via the existing
  `IncludeX`/`IncludeY`; they contribute nothing implicitly.
- **Pixel readbacks** (house extensions): `HoverPixelPos`,
  `ClickedPixelPos` and `PlotAreaPrev` complement the plot-space
  readbacks for hit-testing pixel-pinned custom geometry (lane rows —
  the Digital-item pattern), one frame behind like every register read.
- **Guard**: item declarations from inside a closure are debug-logged
  no-ops (they would silently never render mid-iteration); sense-region
  emission stays plot-owned (the M7 hit-test-priority lesson).

Not included, recorded as deferred: a gutter-reservation knob
(`SetupExtraGutter`) — unclipped drawing borrows existing gutter space;
whether the timeline adoption needs reserved space is that dialogue's
question, not this one's.

The same arc surfaced and fixed a fleet bug the two demos exposed when
open together: `colorscale` and `timeline` were the last widgets reading
the single-slot R14 canvas-pointer register — last-canvas-wins, so their
hover went blind whenever a second canvas rendered in the same frame.
Both moved to the per-canvas R24 row (the register this port was born
on); R14 is left with no widget reader in the tree.

**Chrome palette.** The port's chrome constants were a hand-matched
near-IDS palette predating token sourcing. The chrome now derives from
the IDS semantic palette (styletokens: neutral spine, accent role for
the box-zoom selection) by default, with the original palette kept
selectable at runtime — `SetChrome(ChromeClassic)` — as the port's
first, deliberately tiny style knob (`chrome.go`). A `//go:build` fork
was considered and killed: the untagged variant would be an untested
build configuration that rots silently, it forks the screenshot-tour
goldens, and every tag in `./tags` today is a functional lane, not a
preference. Both palettes compile always and are pinned by a unit test.
The data-series palette (`paletteDeep`) is not chrome and does not
switch. Custom-item consumers (the demos) source their own chrome from
styletokens directly.

Acceptance: `implot_custom`, a mini interval-lane chart exercising every
piece (time axis with pinned y, pixel-space lanes under implot pan/zoom,
band-under-series vs flags-over-series declaration order, legend-toggled
customs, an unclipped selection callout, lane hit tests over the pixel
readbacks) — deliberately shaped as a prototype of the survey's P3
timeline adoption. The survey's P1 landed alongside as
`implot_colorbar`: an implot heatmap and a `colorscale` legend sharing
one `colormap.Config`, with the colorscale's hover dimming out-of-band
cells through a `Custom` overlay — the visible half of M4's colormap
integration, plus the first outside consumer of the custom lane.

## Update 2026-07-31 (2) — the series palette gets the same knob

The chrome update above kept the data-series palette on upstream's Deep
colormap, reasoning that series colors are part of the port's ImPlot
identity. A design-system review pointed out that this left two accepted
ADRs contradicting each other in the tree:
[ADR-0031](./0031-imzero2-design-system-color.md) §SD7 makes
`QualitativeCycle` the source of series identity, and the plots pattern
carries it as an invariant.

Resolved symmetrically rather than by carve-out: the series palette now
has its own runtime selector (`SetSeriesPalette`, `palette.go`), shaped
exactly like `SetChrome` and equally independent of it. `PaletteIDS`
cycles `styletokens.QualitativeCycle` and is the default; `PaletteDeep`
restores upstream's table. Both compile always and are pinned by a unit
test, for the same anti-rot reason the chrome pair is. Upstream's Deep
therefore survives as an opt-in rather than a default nobody could turn
off — the fleet's plots read their qualitative colors from the same
source as everything else, and the batlowS entries are CVD-safe where
Deep's are not.

Practical impact is small: every consumer in the tree already overrode
the default per series with `SetNextColor`, most of them from
`styletokens` (`imztop`/`imzrt` theme files, `play`'s projection panel,
the IDS showcase's own data-encoding panel). What changes is what a new
caller gets for free.

The review also found a contrast bug the chrome commit had propagated
rather than introduced: axis tags and annotations painted their label in
the chrome's dark contrast color unconditionally, on a plate filled with
the *caller's* color. `contrastText` — used by pie slices since M4 —
now picks the branch at all three sites, so a caller passing a dark
annotation color (the `*Subtle` semantic roles the plots pattern
recommends for exactly this) no longer gets near-black text on a
near-black plate.

Still outside the token system and recorded here as known: the type
sizes (`10.5 / 12 / 13.5`, off the ADR-0030 ladder), the layout literals
in `render.go`, stroke and rounding values, and the widget's
density-blindness — `Begin` neither takes nor derives a `DensityE`.
Those are a larger change than a palette swap and want their own pass.

## References

- Upstream: [ImPlot](https://github.com/epezent/implot) v1.1-WIP, commit
  `d65a2be`, MIT — Evan Pezent.
- Painter lane: `public/thestack/imzero2/egui2/definition/egui2_definition_d_painter.go`;
  drain: `rust/imzero2/src/imzero2/interpreter.rs`
  (`drain_paint_cmds_to_painter`).
- egui_plot bridge: `public/thestack/imzero2/egui2/definition/egui2_definition_d_plot.go`.
- In-plot raster precedent: `apps/play/play_map.go` (`MapRaster` overlay,
  viewport raster node); concave-fill precedent:
  `public/thestack/imzero2/egui2/widgets/worldmap/raster.go`.

### Related ADRs

- [ADR-0140](./0140-imzero2-hover-scoped-wheel-capture.md) — hover-scoped
  wheel capture; supplies the anchored-zoom input this port consumes.
- [ADR-0128](./0128-imzero2-mesh-draw-stream-codec-lane.md) — mesh
  draw-stream codec lane; disambiguated: outward codec, not a drawing API.
- [ADR-0057](./0057-demo-registry-and-drivers.md) — demo registry; the
  acceptance-corpus vehicle.
- [ADR-0083](./0083-retire-llm-generated-build-tags.md) — provenance via git
  trailers.

## Update 2026-07-31 (3) — the IDS series palette is seven entries, and the table stopped being fixed at ten

The palette update above said the chrome and series pairs are "both
ten-entry cycles, so a slot maps the same way under either". That stopped
being true the same day:
[ADR-0156](./0156-qualitative-palette-dark-surface.md) took
`styletokens.QualitativeCycle` from Crameri `batlowS` to Okabe-Ito and from
ten entries to seven, because four of the ten measured below WCAG 1.4.11's
3:1 against the plot-area fill — one of them at the fill's own luminance.

The open question that update left — whether to revert implot's default to
`PaletteDeep` as an interim, or hold the IDS default and fix the token layer
— was resolved by fixing the token layer. `PaletteIDS` was never reverted and
remains the default. Measurement supports that outcome more strongly than
expected: `PaletteDeep` clears contrast at every slot but its worst pair is
ΔE 1.7 under protanopia and 2.1 under deuteranopia, so an interim revert
would have traded a contrast bug for a CVD bug rather than buying safety.

One implementation change followed. `seriesPalette` was a fixed
`[10]uint32` filled by cycling the token accessor; against a seven-entry
cycle that would have made implot's slot 7 alias slot 0 while
`QualitativeCycle(7)` aliased it one wrap earlier, so the two agreed up to
slot 9 and disagreed after. The table is now sized per palette — seven under
`PaletteIDS`, ten under `PaletteDeep` — and the unit test asserts agreement
with the accessor across the wrap rather than only within the first ten
slots. A slot therefore does *not* map to the same colour under both
palettes, which the previous update's symmetry claim implied it would.

## Update 2026-08-06 — tick labels are placed, not just drawn

The port drew a tick label centred on its tick and left it there. That is
what upstream does, and on a located numeric axis it is fine: the locator
picks a tick count from the pixel density, and `formatTick`'s exponent form
keeps labels short enough that they clear. On a *caller-supplied* axis it is
not fine. `SetupAxisTicks` labels are data — a category axis names its bars —
and `filterTicksInRange` drew every one that fell in range, at whatever
spacing the range implied. Fifteen module names across the width the play
Chart panel gives them is 56px a label against ~85px of text, and the band
renders as a smear.

Consumers had begun working around it in two directions at once: the Chart
panel drops every categorical tick label past a `chartMaxTickLabels = 40`
cap (and says so in its status line), and the data-catalog books shorten
labels in SQL before the axis ever sees them
(`apps/sqlapplet/bookcodevol/vol-top.md` truncates a module path to its last
meaningful segment). Both are the widget's problem solved in the caller.

**What lands.** A placement pass (`ticklabels.go`), applied per band — the
strip under the plot area, the column beside it — with three answers tried
in the order of what they cost the reader:

1. **Locate fewer ticks.** For a located axis only, since there a tick is a
   choice rather than data: `locateTicksFitted` re-runs the scale's locator
   against a narrower effective axis until the widest label clears its slot.
   Convergence comes from both ends, because a coarser step also carries
   fewer digits. The loop is capped, which is what catches the locators that
   ignore the size hint (log10 walks decades regardless).
2. **Move the label and say where it came from.** Labels slide along the
   band to the nearest arrangement that does not overlap and keeps their
   order, stacking into extra lanes when one is not enough, each moved label
   drawing a leader line back to its tick — Wolfram's `Callout` idiom. Three
   lanes is the ceiling, and a short plot gets fewer: the band may take at
   most a quarter of the canvas, because a caller that sizes a plot to its
   pane can hand this one 80pt (ADR-0172) and a deep band would leave that
   box a plot area of a few pixels.
   The solver is the block-merge solution to ordered separation: a run of
   colliding labels is merged into one rigid body and re-centred on the mean
   of what its members wanted, which shares the correction instead of
   pushing it all onto the later label (a greedy push walks a whole run off
   to the right of the ticks it names).
3. **Drop labels.** Only when no stacking fits: every k-th survives. Tick
   marks and grid lines are never dropped, so the positions stay readable
   where the names cannot.

A band whose labels already fit is untouched — same text, same positions, no
leader lines — which is the property that let the change land under an
existing acceptance corpus rather than beside a new one.

**Two things the implementation had to get right.** The bottom gutter grows
with the lanes, and the gutter is upstream of the plot area the band is
measured against, so `End` now runs the (pure) layout arithmetic twice when
the band stacks — capped at the depth the first pass asked for, so the two
passes cannot disagree. And the solver walks the band from one end to the
other, so its candidates must arrive in *band* order: the y axis hands them
over with pixels descending as values ascend, and read as one long overlap
that folded the whole column into a single block at its mean. Caught by the
first end-to-end layout test, which is also why `layoutFrame` was factored
to paint nothing — it is now testable without a live StateManager.

**Surfaces.** No exported API changed: no new flag, no new option, nothing
for a caller to opt into or out of. `AxisFlagsNoTickLabels` remains the way
to say "no labels here". The behaviour change is confined to where labels
would otherwise have overlapped.

**Verification.** Unit tests over the band (fitting bands untouched,
displacement shared and symmetric, stacking preferred to thinning, thinning
a plain stride, clamping, the degenerate over-wide label, band-order
sorting, and a 4000-tick axis for the stride search) plus `layoutFrame`
tests for the gutter feedback and the y gutter sized by surviving labels. A
new gallery demo, `implot_tick_labels`, shows all three rungs in one static
frame.

The screenshot tour was run from two detached worktrees, pristine HEAD and
HEAD plus the change, and diffed PNG by PNG. Of the 85 shared demos, three
differ systematically — `boxenplot`, `icicle`, `terrainscope-sweep` — and
all three differ in the same 20-to-27-pixel box: the label on the last x
tick, which was being drawn past the canvas edge and losing its final glyph
(`1200` rendering as `120` and a sliver), now sits a few pixels in and
whole. The band clamps to the canvas, which is where that came from. The
rest of the diff is a run-to-run noise floor of about five demos, measured
by running the *same* binary twice under the same conditions; the noisy set
is different every run and none of it is plot chrome.

Two calibrations came out of looking at those diffs rather than from
reasoning. The band's `lo`/`hi` bound the labels' *ink*, not their boxes —
charging an edge label for the gap it keeps from a neighbour it does not
have was displacing labels that fit. And a leader line is drawn only past a
displacement of one glyph, because annotating a two-pixel edge clamp is
noise; a label in a stacked lane draws one regardless, since the lane alone
makes it ambiguous.

**Not included.** Rotated tick labels, the conventional answer for a
category axis, need an angle on the `paintText` opcode — an egui2 IDL
change, so a Tier-1 decision of its own, and it would also retire the
horizontal-y-label deviation. Recorded as deferred, not killed. The other
label surfaces this pass did not touch: an axis tag paints over the tick
label it covers, the horizontal y axis label and the title share the top
gutter without arbitration, pie slice labels draw regardless of slice size,
and annotations, inlay text and the legend place where the caller says.

## Update 2026-08-06 (2) — the box's own minimum height is exported

The gutters are taken out of the box, not added around it: `layoutFrame`
subtracts them from `p.h` and floors the plot area, so a box shorter than
gutters-plus-that-floor produces a layout taller than its canvas, and the canvas
clips the bottom gutter — the x tick labels. That has always been true here and
was never stated, which is how it was paid for twice.

It surfaced through the callers. play's Chart, Distribution and Series tabs size
their plot boxes to the pane so a box is never *taller* than what it is drawn in
(ADR-0172), and giving the latter two that treatment produced a box that was
*shorter* than this bound instead: a measured 124pt pane split into 62 and 46pt
boxes, comfortably inside the pane by every check the caller could make, and the
lower plot still lost its whole time axis. The reading taken at the time — that
the axis titles sit outside the box and the caller owed extra room for them —
was wrong, and the correction it motivated made every box smaller, which is the
direction that causes this clip rather than avoids it.

So `MinBoxHeight(hasTitle, hasXLabel, hasYLabel, lanes)` now reports the bound
(`boxheight.go`), and `layoutFrame` computes its gutters from the same two
helpers, so the answer cannot drift from the layout it describes. 60pt for a
plot labelling y only, 76pt with both axes labelled, and 12 more per extra
x-label lane — which is the arithmetic the pass above added, so a caller that
floors at this figure is also proof against a stacked axis asking for more.
`boxheight_test.go` pins it against the real `layoutFrame` rather than against a
copy of the sums, including that `maxBandLanes`' quarter-of-the-canvas bound
keeps stacking inside the box it stacks into.

A caller may of course floor higher for readability. It must not floor lower,
and a round number chosen for comfort is not evidence that it does not — the
Chart tab's original 80 cleared the real 76 by luck.

## Update 2026-11-01 — horizontal bars, and bars from a base value

`Bars` drew vertical bars from y=0 and nothing else, although the port
already carried the horizontal counterparts of other items (`ErrorBarsH`,
`InfLinesH`). A tornado chart — diverging horizontal bars around a baseline
— therefore had to be painted on a bare canvas, re-implementing the scale,
ticks and gestures the plot already provides.

Four items now cover it, all emitted from Go as one `paintRectsFilled` per
series like `Bars`, so no IDL, binding or host change:

- `BarsH(label, xs, ys, height)` — bars centred on `ys`, running from x=0 to
  `xs[i]`. The slices keep the `(xs, ys)` order of every other item, so the
  values come first: upstream's `PlotBars` with `ImPlotBarsFlags_Horizontal`
  orders them the same way, as does `ErrorBarsH`.
- `BarsRef(..., yref)` and `BarsHRef(..., xref)` — the same bars drawn from a
  reference value instead of 0, a house extension (upstream's bars always
  start at 0). A value below the reference draws toward
  lower values, so a tornado is two `BarsHRef` series around one baseline.
  `Bars` and `BarsH` are the `Ref` forms at 0; `Bars` keeps its signature and
  output.

A separate `H` function was chosen over an orientation flag because that is
how the port already spells orientation; a `Ref` twin over a base parameter
on `BarsH` because it keeps the two orientations symmetric and `Bars`
unchanged. Auto-fit covers each bar's body (position ± size/2) and the
reference value, which every bar touches. Bars still contribute their body
and reference to the fit while hidden from the legend, as `Bars` always did;
`ErrorBars` and `ShadedBetween` do not. That inconsistency predates this
entry and is left as it was.

**Deferred, not killed:** a per-point radius for `Scatter`, so that
count-sized points need no `Custom` closure. `paintMarkers` carries one
radius per opcode, so doing it in Go means one opcode per distinct radius;
doing it properly means a radius slice on the opcode, which is an IDL change
and a decision of its own.

## Update 2026-11-01 (2) — hit regions: hover, tooltip and an accessibility node per painted mark

A mark painted on the painter lane — by a bare `PaintCanvas` or by a `Custom`
item — had no hover of its own. A caller re-derived the canvas id, read last
frame's cursor back, hit-tested every mark's geometry a second time in Go and
painted the tooltip into the canvas, where the canvas clip cut it off; a
`Custom` item needed a second `CustomUnclipped` closure that recomputed the
pixel geometry. The marks had no accessibility nodes. An exploratory port of
nine risk views (2026-11-01) found this the costliest gap: thirteen tooltip
sites, each stating its geometry twice, and a tooltip taller than the 46 px
canvas it was clamped into.

**Decision.** Three opcodes — `paintHitRect`, `paintHitCircle`,
`paintHitPolygon` — declare a mark's geometry under a widget id, beside the
paint commands that draw it, with `label` (the accessible name and the
tooltip's first line), `tooltip` (a plain-text body), a `tip` deferred block
(a rich body, `TooltipUi` in Go) and `focusable`. The canvas collects them
while draining and resolves them after its last paint command, in the host:

- the hover winner is the last-declared region whose shape contains the
  pointer, within the clip in effect where it was declared, on the topmost
  layer; none while anything is being dragged;
- the winner's tooltip goes through egui's tooltip layer at the pointer, so
  it is drawn above the page and not clipped by the canvas; a focused region
  shows its tooltip beside its bounds and a focus ring;
- every region pushes response flags under its id (`HOVERED`,
  `PRIMARY_CLICKED`/`SECONDARY_CLICKED`, Enter/Space while focused, the focus
  bits), read back with `SendResp` like a widget;
- a labelled or focusable region is registered as a hover-only egui widget
  over its visible bounds, which is what gives it an AccessKit node (role
  unknown, the label as name) and, when focusable, a Tab stop.

`DrawCtx.Ids` hands a `Custom` closure the id stack scoped to that item, so
its regions number from zero without colliding with another item's. The
painter-side type and resolution are in
[`hit_regions.rs`](../../rust/imzero2/src/imzero2/interpreter/hit_regions.rs);
the Go surface is in
[`egui2_hit_regions.go`](../../public/thestack/imzero2/egui2/bindings/egui2_hit_regions.go).

**Alternatives, and why not.**

- *A Go helper over the cursor readback* — what callers did by hand. It
  cannot remove the frame of lag or the clip: the tooltip would still be
  paint commands inside the canvas. It cannot produce an accessibility node
  either.
- *One egui widget per mark with `on_hover_ui_at_pointer`* — egui hit-tests
  rectangles, so neighbouring dots and rotated or concave marks steal each
  other's pointer through their bounding boxes, and a hover-only widget is
  only `hovered()` above the topmost interactive one (the overlay rule in the
  imzero2 skill §12). The region test runs against the shape instead; an egui
  widget is created only where it buys a node or a Tab stop.
- *Sense regions with a tooltip attached* — `paintSenseRegion` senses click
  and drag, so a region per mark would take the plot area's pan and box-zoom
  away; hit regions sense hover only and leave gestures where they were.
- *The tooltip as an `Atoms` argument* — atoms lay out on one line; a title
  over detail lines needs either plain text or a block of widgets, so it is
  both.

**Consequences.** A tooltip shows on the frame the pointer reaches the mark,
with no tooltip delay; the read-back flags carry the usual one-frame lag.
Regions declared inside a `paintAbsoluteOverlay` are dropped with a warning,
like sense regions. Focus is opt-in because a dot plot would otherwise add
dozens of Tab stops. A region costs its bytes on the wire, an r7 entry and,
when labelled, an egui widget — sized for marks a reader points at, not for
every point of a dense scatter.

A widget that picks in Go for its own reasons keeps its pick and adds
regions for the tooltip, the name and the focus: `layeredgraph/view` does so
through `RenderOpts.NodeRegion` (ADR-0069's 2026-11-01 update). The risk
matrix and impact-tolerance widgets, which picked only to show a tooltip,
dropped their pick and read hover and click back from the regions.

**Deferred, not killed:** hit regions emitted by the built-in items
(`Scatter`, `Bars`) without a `Custom` closure; arrow-key movement between
the marks of one canvas; an AccessKit Click action on a region (its node
offers Focus only, since the region does not sense clicks); a role richer
than unknown (AccessKit has `GraphicsSymbol`, egui's `WidgetType` does not).

## Update 2026-11-15 — range gestures, zoned time axes, an outside legend, and a per-series hover readout

Four requests from a downstream dashboard viewer, which draws Grafana-style
time series panels on this port, each for something it had to report as
unsupported. All four are Go-side; no IDL, binding or host change.

**Range gestures** (`RangeGesture`, `gesture.go`). An app whose data depends
on the range could poll the limits, but a change there may as well come from
an auto-fit, a link or its own `SetupAxisLimits`, and a wheel zoom moves the
range on every notch. The plot now records what the person did — a released
box, a pan, a double-click fit, a run of wheel steps — per axis, and hands
each one to exactly one handle: the next frame's, from `Begin` to `End`. The
wheel has no release, so a run finishes after it has rested for 300 ms, and
the plot books a repaint for that moment, since an idle window draws no
frame of its own. The reported range is the one the gesture asked for, held
to the constraints, not the one the axis settled on: a viewer that pins its
time axis every frame and sets the dashboard range from the gesture has to
read the person's choice past its own pin. *Rejected:* a callback (the rest
of the API is readback); reporting from the frame the gesture finished in
(a fit's range is only known at `End`, which a `Scoped` body cannot read
past). *Not ported:* upstream's query rectangle, which upstream itself
replaced with `DragRect`, also not ported.

**Time zones** (`SetupAxisTimeZone`, `TimeTicksIn`). A `ScaleTime` axis
takes a `*time.Location` for its ticks, labels, hover readout and tags.
Calendar rungs walk the zone's calendar, so a day across a DST change is 23
or 25 hours long; rungs of several hours keep the same wall-clock hours; rungs
of an hour or less step evenly from a local hour boundary, so the hour the
clocks go back over is labelled twice rather than skipped, and the readout
carries the zone's abbreviation to tell its two readings apart. Under UTC
the located ticks are what they were. *Rejected:* upstream's `UseLocalTime`
flag, which covers the machine's zone and not the one a dashboard names.

**The legend's placement and hidden set** (`SetupLegend`,
`SeriesHidden`/`SetSeriesHidden`). The legend goes inside (the default), to
the right of the plot area, or below it as a wrapping row — the shared
`legend` package gained the horizontal layout — and the plot area shrinks
by what it takes. The hidden set, which only clicks on the legend changed,
is readable and settable, so a legend the caller draws or restores toggles
the same series. Every legend row now also emits a labelled hit region (the
2026-11-01 (2) update), so it is a named node a scene or an agent can find;
it is clicked by name with a pointer press, the region offering no AccessKit
Click. *Deferred, not killed:* a table legend with a value column per series
(a viewer can build one from `SeriesReadout` and the hidden set), and
upstream's other locations.

**Per-series readout and a shared crosshair** (`HoverSeries`,
`SeriesReadout`, `CrosshairLink`, `seriesreadout.go`). While hovered, a plot
with `HoverSeries` marks every visible labelled line, scatter, stairs, stems
or shaded series at its sample nearest the pointer's x — for stairs, the last
sample at or before it — and lists them in a box beside a vertical line;
`SeriesReadout` hands the same rows to the caller. Plots that join one
`CrosshairLink` draw the line, and their readouts, at the x the pointer is
over in any of them; the caller holds the link, as it holds the range-link
endpoints. The nearest sample is found by a scan rather than a binary
search: whether x is sorted is itself an O(n) question, and drawing the
series already walks every sample each frame. A link not refreshed for a
second reads as empty, so a hovered plot that stops being drawn does not
leave its line in the others. *Rejected:* a group registry inside the
package (it would need its own lifetime rules, where a caller-held value
has the caller's).

## Update 2026-11-17 — a drag that selects instead of panning

The same downstream viewer's second ask, left out of the 2026-11-15 update:
a selection that does not zoom. A Grafana time series panel takes a plain
drag as "set the dashboard's time range to this"; the port's only way there
was the Shift+drag box zoom, which also magnified the panel's own view for a
frame before the new data arrived.

`DragSelects(SelectX | SelectY | SelectXY)` makes a plain drag select for the
frame. The band or rectangle is drawn while the drag lasts, held to the plot
area, and on release `RangeGesture` reports it once as `GestureSelect`, on the
axes it selects. The view does not move, so the axis locks do not apply, and
the range is not held to the viewport constraints: it lies inside a view
that already is. Shift+drag still box-zooms and a double-click still fits;
there is no pan under the mode. A drag takes the mode in force on the frame
it starts, so a caller that turns the mode off mid-drag does not turn a
selection into a pan.

*Rejected:* a modifier that selects in every plot (Alt+drag) — the
selection is a choice of the app, which knows whether a range means
anything, and a gesture that means nothing in most plots is one people
learn not to trust; a selection kept after the release, movable and
resizable — that is upstream's `DragRect`, a tool the caller owns, and
nothing here needs one yet. *Deferred:* `DragRect`, until a caller needs
a selection that stays.

## Update 2026-11-29 — the legend as a table with a value column per series

The third part of the outside-legend ask, deferred on 2026-11-15: a
Grafana time series panel's `displayMode: table`, which shows per series
the calcs its reducers computed (min, max, mean, last) and sorts by one of
them.

`SetupLegendTable(columns...)` draws the legend as a table: a header of the
columns, then per series its swatch, its label and the cells
`LegendCells(label, cells...)` gave it, right-aligned. A cell is text and a
number: the caller formats the text, so units and precision stay with the
caller, and the number is what the row sorts by. The table is the plot's
own legend in another layout, drawn on the plot's canvas by the shared
`legend` package, so it keeps what the list has: the placements and the
room they take from the plot area, a row click that hides the series, a
hover that highlights it, and a named node per row, whose description now
carries the row's cells. A header click sorts the rows by that column,
ascending, then descending, then in declaration order; NaN sorts last.
The sort is retained like the hidden set, and `LegendSort` /
`SetLegendSort` read and set it for a caller restoring a panel's
`sortBy`. Below the plot the table takes at most a third of the canvas
height, to the right at most half its width; rows past the bound are
summed up in a "+N more" line, and labels are shortened with "…".

*Rejected:* a table widget the caller places beside the plot over the
hidden-set API — it would need a series-colour accessor and a highlight
API, the caller would split the space, and every dashboard panel would
assemble two widgets. *Deferred:* calcs the plot computes from the data
it holds; a column for the value under the pointer; scrolling a long
table with the wheel, which over the plot area zooms.

## Update 2026-12-10 — point labels are placed as callouts

A plot that names its points — one dot per model, per car, per service —
had no item for it. A caller drew the texts from a `Custom` closure and
placed them itself; play's chart tried right of the point, then left, and
left the label out otherwise, which in a cluster leaves most of them out
and sets the rest on other points' marks.

`PointLabels(xs, ys, texts, radius)` declares the labels, and the plot
places them when it ends, where the transform and every mark of the frame
are known. A label sits beside its point where there is room — right,
above, below, left — and otherwise moves to free space on a leader line
with a short neck at the label, after Wolfram's `Callout`. A label with no
room within reach is left out. `SetupPointLabels(CalloutOptions)` sets the
gap, the longest leader (negative: beside the point only) and the work
budget. The solver, `CalloutLayout`, is exported with its obstacle calls so
a `Custom` item or another widget can place labels of its own with it.

What the placement holds to, checked by an independent geometric verifier
in the package's tests over fixed and generated crowds: no label over
another label or over a mark, no label or leader outside the plot area, no
leader through a label, no two leaders crossing. Lines, stairs and error
bars are avoided while a slot near the point allows and crossed otherwise;
a legend inside the plot area is kept clear. Declaration order is priority.

The method is a greedy pass over an occupancy bitmap with a fixed ladder of
candidate slots; `callout.go` carries the reasoning, and
[the survey](../adr-background-work/point-label-placement-survey.md) the
literature it comes from. Three choices are particular to a plot that is
laid out on every frame and moved by hand:

- **A pan decides nothing.** Positions are rasterised relative to a point
  of the data, so a pan shifts obstacles and candidates alike by whole
  pixels and every label keeps its slot.
- **A label on screen keeps its place.** Slots are remembered across
  frames, and labels whose slot is still free are seated before the others,
  whatever their priority. A label leaves its slot when a slot a ring
  nearer its point opens, or when a line now runs under it. The cost is
  that a view's layout depends for a while on the views before it; a view
  that jumps (a fit, a box zoom) or a changed number of labels forgets the
  slots, so that case is laid out from the view alone.
- **Every frame is solved whole**, within a counted budget of candidate
  tests, without allocation once the buffers have grown. Past the budget
  the remaining labels try only the slots beside their points.

*Rejected:* force-directed placement, including the repo's own graph
layout engine with labels as nodes tied to pinned anchors — its bodies are
points, so labels ended far from their points, outside the area and still
overlapping, and an iterated solver's result depends on when it stopped;
simulated annealing and integer programming, for their cost per layout;
learned placers, for the same reason and a model to ship; a greedy without
memory, which re-decides every label on every frame of a zoom.

*Deferred:* a layout cache for a view that does not move; eased movement
when a label changes slot; emphasis of a label and its leader on hover;
ordering that weighs the slots a placement takes from labels still to come
(a label placed early can box in a later one, which is then left out);
bars as obstacles; curved leaders and framed or balloon callouts; measured
rather than estimated text widths.

## Update 2026-12-10 (2) — point labels remember their places only under the hand

The update above let a label keep its slot across any frames whose view
moved in small steps, and forgot the slots when the number of labels
changed. Two things followed that a stored or exported picture cannot
have. The layout of a plot at rest depended on the frames that led to it:
a pane animating open, or data arriving in two parts, could leave other
labels in other places than a plot shown that view at once. And a query
run again that returned as many rows in another order handed the slots
remembered by position to other points.

The rule now: a layout is made from nothing — a function of the frame's
view, labels, obstacles and options — unless the person's own drag or
wheel moved the range in this frame, or did so earlier and nothing has
changed since. Only there are slots carried over. A fit, a box zoom, a
linked axis, a resize, a changed label, point, series count or option all
start from nothing again, and so does every frame before the first pan or
zoom. What a person arrives at by hand stays on screen until one of those
happens; after the hand lets go it may take a few frames to come to rest,
since a label that newly found room is seated before the others in the
next frame. `CalloutOptions.NoMemory` turns the carrying-over off
altogether, for a caller that wants every frame to be reproducible even
under the hand. This replaces the second of the three choices above and
its sentence on a changed number of labels.

*Deferred:* a plot that follows another through a linked axis lays out
from nothing while the other is zoomed, so its labels may change slot at
each step; a pan is unaffected, since a pan decides nothing either way.

## Update 2026-12-12 — a label left out gets a second turn, and a layout at rest is kept

A plot with room to spare still left labels out. The pass in priority
order gives an early label its first choice of slot even where that slot is
the only one a later label has — the ordering question the first update
deferred — and a point at the corner of the area or inside a cluster has
few slots to begin with.

**Tries.** A solve now makes up to four passes. Where a pass leaves labels
out, the next takes those first, so a boxed-in label has its slot before
its neighbours and they go round it; the pass that places the most labels
is the layout, and among equals the earliest. This is circuit routing's
rip-up and reroute applied to labels. It is for a plot where most labels
fit: where a pass leaves out more than a handful and more than a third as
many as it places, the area is full, another order would trade one set of
labels for another, and no further pass is made. All passes share the one
budget of candidate tests. Declaration order still decides who has the
first choice of slot; it no longer strictly decides who is left out.

**The hand.** `CalloutLayout.Hand` carries what the person is doing to the
view. While a drag is under way or a run of wheel steps is not over, a
solve is one pass: no label gives up a slot it holds to one that is left
out. When the hand lets go and labels are left out, the same view is
solved once more, and the layout on screen stays unless another places
more labels. So labels change place after a gesture only where that names
a point that had no name.

**A layout at rest is kept.** The plot solves when what the layout is made
of changes — the view, the options, the legend's box, any label, and now
every obstacle by its coordinates, not its count — and when the hand lets
go; the frames between draw the layout again as it is. This takes up the
layout cache the first update deferred, replaces its "every frame is
solved whole", and replaces the second update's sentence on a layout
taking a few frames to come to rest: it is solved once, then held.

Two smaller things. A point on the area's edge, which projects a rounding
error to either side of it, is labelled. And `PointLabelStats` reports how
many labelled points in view have no label, for the application to say so;
a reader should not take the labels drawn for all there are.

*Caveat.* Layouts made from nothing for successive views — a linked axis,
data arriving in parts — can differ more from one to the next than single
passes would, where a second pass wins for one view and not for its
neighbour.

*Tried and not kept,* in exploratory runs over a few fixed scenes: a finer
grid of leader slots past the ladder, with the text sliding along the edge
its leader meets; leaders up to three times as long; and letting a leader
cross another leader as a last resort. Each placed a few more labels in
crowded scenes for several times the candidate tests. The labels still
left out after the tries are mostly ones no box fits for within reach, not
ones an order or a crossing would free.

## Update 2026-12-12 (2) — a label that has to sit on a line

Labels on a line chart were drawn across the line. They stayed off a line,
a stair or an error bar only up to the fourth ring of the ladder, and a
label with no clear slot there took its first free one, which is the slot
right of its point — where a line that leaves the point to the right runs
along the whole text.

Now a label stays off the frame's lines while any slot of its ladder is
clear of them. One with no such slot takes the slot whose box covers the
least of a line, and among equals the nearest: a line that clips a corner
hides little, one that runs along the text strikes it through. Such a
placement is marked (`CalloutPlacement.Crossed`, counted in the stats), and
the plot draws its text on a backing in the area's colour, a little short
of opaque, so the text reads and the line is still seen to go on under it.

*Caveat.* This lessens the overlap; it does not rule it out. A line that
zigzags through a cluster leaves some labels no clear slot within reach,
and a label that goes further out to avoid a line takes room: in the
exploratory runs for this change a line chart now and then named one point
fewer than before. Leaders still cross lines, as before.

*Not done:* treating a line as a hard obstacle, which leaves out every
label that cannot avoid it.

## Update 2026-12-12 (3) — the label layout has a second user

`graphview` places its node labels with `CalloutLayout` (ADR-0224, update
of the same date). Two things were added for it, and neither changes what a
plot draws.

- `CalloutLayout.Hold`: a label stays in the slot it is remembered at for
  as long as that slot is free, whatever nearer slot has opened and
  whatever line has come to run under it. It is for pictures whose points
  move on their own, where the next frame would take the move back.
- Leader rings are measured from the rim of a mark larger than a plot's
  usual one, and marks are rasterised up to the size of a graph's node
  under a deep zoom. A ring's length for a small mark is what it was.

The layout stays in this package. Moving it to one of its own is deferred
until a third user wants it without the plot.

## Update 2026-12-12 (4) — the label layout moves to a package of its own

The update before this one deferred the move until a third user wanted the
layout without the plot. Three came the same day: the graph view's edge
labels, the risk matrix's dot labels, and the names of points on a map. The
map's overlay should not rest on the plot package, and the graph view may
not: it is a Stable package (ADR-0389) and this one is Experimental, an
edge the packageprops gate refuses. The change the update before this one
records had introduced that edge, and the gate had not been run on it.

- The layout and the painters of a placement are package
  `widgets/pointlabel` (`Layout`, `Options`, `Placement`, `Stats`, the
  `Hand*` states). The names lose their `Callout` prefix; nothing else about
  them changes. `PointLabels`, `SetupPointLabels` and `PointLabelStats` stay
  here and take and return the new package's types.
- The arithmetic of `EstimateTextWidth` and `EstimateRuneWidth` moves with
  it (`pointlabel.TextWidth`, `pointlabel.RuneWidth`), because a layout's
  callers size their boxes with it and two of them cannot import this
  package. The functions here forward to it; `Elide`, `Wrap` and the
  reasoning for estimating at all stay in `text.go`.
- `Layout.AddAt` offers a label a place of the caller's choosing before the
  ladder: the text centred at a given point, then the place opposite it
  across the label's point. An edge's label has such a place beside the
  middle of its stroke, a risk's label past its dot on the arrow's line.
  A plot's labels do not use it.

`pointlabel` declares no stability tier: it is outside the compatibility
promise, and a Stable package importing an untiered one is advisory under
ADR-0389 rather than refused.

## Update 2026-12-13 — widths are measured where the host's faces are known

§SD6 deferred measuring text for this package's own tick and legend
sizing, and `text.go` sized everything with the house estimate. The
figures now come from package `textmetrics`
([ADR-0419](./0419-text-measured-on-the-go-side-shaped-with-the-hosts-font-files-in-the-canvas-vocabulary.md),
proposed): the width the host will draw where the launcher has told the Go
side which font files the host draws in, the estimate elsewhere, a unit
test included.

- `EstimateTextWidth`, `Elide` and `Wrap` keep their names and measure the
  proportional face. `Elide` and `Wrap` cut between clusters.
- Tick labels, tags, annotations, the series readout and the legend are
  drawn in the monospace face and were sized as proportional text. They
  are measured in the face they are drawn in.
- `EstimateRuneWidth` stays an estimate on every host: a rune's width in a
  text depends on its neighbours.

## Update 2026-12-13 (2) — lines are named where they end

A legend makes the reader carry a colour from a key to a curve and back.
`SetupSeriesLabels` names each line at the line instead, as Wolfram's
`PlotLabels` and ggplot's directlabels do. It is a house extension;
upstream has the legend only.

- **Where.** A gutter right of the plot area, each name at the height at
  which its line is last seen in the view: where the line crosses the right
  edge, where it leaves through the top or bottom, or where its data ends.
  A line that ends short of the edge gets a dotted run from its end to the
  gutter. A line that is not in the view has no name.
- **The gutter is measured.** It is as wide as its widest name (the update
  above), capped at a third of the plot's width, past which a name is cut
  and keeps its full text in a tooltip. The width comes from the series
  declared, not from the view, so the plot area does not change width
  under a pan.
- **Names that would overlap** are moved apart by the block merge the tick
  bands use: least total displacement, order kept. A short stroke in the
  line's colour joins each name to its line, so a name that moved is still
  read as that line's.
- **Colour.** A name is drawn in its line's colour where that reads on the
  background at WCAG's 4.5:1, and otherwise darkened on a light background,
  or lightened on a dark one, until it does. Moving it towards the grey text
  colour instead was tried and gave every pale line the same grey name.
- **The legend.** Series named at their lines leave it, so no name is drawn
  twice; series that are not lines keep their rows. The names take over
  what the rows did: a click hides or shows the series, and a hidden series
  keeps its name, greyed, where its line would end. A legend table keeps
  every row, since its cells are not repeated at the lines.
- **When not to.** A plot with more lines than its height has rows for
  names, or narrower than a gutter needs, is drawn with its legend as if
  the call had not been made, and `SeriesLabelStats` says so. Naming the
  lines declared first and counting the rest was tried first: the names of
  seven lines that ended low filled the whole gutter and stood far from
  their lines. The decision is made from the plot's size and its series,
  not from the view, so a pan or a zoom does not swap names for a legend.
  The count remains for the frames in which the layout leaves fewer rows
  than expected.

*Not done.* A name beside the end of a line that stops inside the plot
area, in place of the dotted run; a value after the name; names for lines
that run up the plot, which end at one height; a name along its line, for
which the painter lane has no rotated text.

## Update 2026-12-13 (3) — a linear axis carries as many labels as it has room for

A y axis from 5 to 62 on a plot 335 points high was drawn with the one
label "50". The locator was upstream's, which sizes its step for the span
rounded up to a round number and so yields few major ticks, and upstream
then labels its minor ticks too. This port labels major ticks only, which
left most axes with one or two labels.

The linear locator is now this package's own. The step is the number of the
form 1, 2 or 5 times a power of ten nearest, as a ratio, to the span over
the number of labels the axis has room for; the room is a fixed distance per
label, larger along x, where a label lies along the axis and the fitting
pass of the 2026-08-06 update still thins what does not fit. An axis whose
step would leave it fewer than two labels takes the next finer step. Minor
ticks divide a major interval into a round number of parts and are left out
below a least distance.

- **Kept from the old rule:** the step depends on the span and the axis's
  length only, so a pan does not change it and ticks do not jump under the
  hand.
- **Rejected:** the search of package `finddivisions` (extended Wilkinson),
  which scores coverage of the range. Its step can change as the range
  slides at a constant span. It stays the locator of widgets whose axis is
  not panned.

*Not done.* The format of large values, which switches to exponent form at
1e5; the time and log locators, which are unchanged.

## Update 2026-12-13 (4) — text at an angle, and the y-axis label turned

The 2026-08-06 update recorded rotated text as deferred because it needs an
angle on the `paintText` opcode, a change to the IDL. It is made here.

- **Surfaces.** `paintText` gains an optional builder method, `angle`, in
  radians clockwise. The point the text is anchored at stays where it is
  and the text turns about it, so a caller that centres a text on a point
  keeps it centred at any angle. Without the method the command is as
  before. The IDL fingerprint changes, as it does for any added method.
- **Migration.** A host built before the change refuses the new
  fingerprint; hosts are rebuilt with the bindings, and the browser-tab
  host's digest is refreshed in the same commit. No caller changes.
- **Verification.** The gallery demo `painter_text_angle` draws texts at
  several angles and anchors inside the boxes the Go side computes from
  package `textmetrics`, and its scene captures them in both themes; the
  SVG exporter has a unit test for the turned group, and the CPU
  rasterizer one for a turned glyph quad
  ([ADR-0205](./0205-imzero2-cpu-rasterized-pixel-host.md), update of the
  same day).

The SVG exporter writes turned text as the same `<text>` in a group that
carries the turn, with the angle as a data attribute, so a reader of the
SVG still finds the string in one piece.

In this package the y-axis label is turned a quarter and reads upwards, in
a column of its own at the box's left edge, centred on the plot area and
elided to its height. It no longer shares the top gutter with the title,
which closes the horizontal-y-label deviation and the arbitration gap the
2026-08-06 update listed. `MinBoxHeight` keeps its signature; whether the
plot has a y label no longer changes its result.

*Not done.* Slanted tick labels on a category axis, and a name drawn along
its line or edge. Both can now be built on the angle; neither is.

## Update 2026-12-13 (5) — a name beside a line that stops early, and the value after the name

The update before last left two things undone that are done here.

- **Beside the end.** A line whose data ends inside the plot area was named
  in the gutter and joined to its end by a dotted run across the empty part
  of the plot. Its name now stands directly beside its end when all of
  these hold: another named line reaches further right, so the plot has a
  gutter either way and the name is not simply short of it; the name fits
  between the end and the area's right edge; no other drawn line or stairs
  crosses the name's box; no name placed beside an end earlier overlaps it;
  and it does not stand in the dotted run of a line that is named in the
  gutter. A name that fails any of these keeps the gutter and the dotted
  run. Lines that all end at one x are named in the gutter as before.
- **Values.** `SeriesLabelOptions.Values` writes, after each name, the
  value where the line is last seen, in the monospace face, right-aligned
  in a column as wide as the widest value the y range can produce, so the
  column does not change width as values change. The precision is one
  digit more than the y ticks'. A line that leaves the view through its
  top or bottom gets no value, since the view shows none for it; bands and
  hidden series get none either.

`SeriesLabelStats` counts the names placed beside an end.

*Not done.* The option is not turned on in the SQL playground's charts.
Names for lines that run up the plot remain undone.

## Update 2026-12-13 (6) — an inside legend takes the corner with the fewest marks

An inside legend stood in the top-left corner of the plot area and was
drawn over whatever the plot had there. It now stands in the corner where
its box covers the fewest marks: points of scatters, stems, error bars and
text items, pieces of lines and stairs, bars that reach in, and infinite
lines. Fills, images and heatmaps are not counted, since they cover areas a
legend cannot avoid.

- Corners that cover equally little are preferred in the order top-left,
  top-right, bottom-left, bottom-right, so a plot with a free top-left
  corner is drawn as before.
- A corner once taken is kept across frames and given up only for a corner
  that covers nothing or less than half as much, and never during a drag,
  so the legend does not move while data streams in or the view is panned.
- The outside and below placements, and a legend table, are unchanged.

*Not done.* A caller cannot pin the corner, and positions other than the
four corners are not tried.

## Update 2026-12-13 (7) — large values are written in thousands and millions

Update (3) left the format of large values as it was: fixed digits below
1e5 and an exponent from there, decided per label, so one axis could carry
"80000" and "1e+05" side by side.

An axis whose labels reach five digits is now written in one unit — k, M,
G or T after the digits — chosen from its largest label, with the decimals
its step needs in that unit: "0 0.2M 0.4M … 1.2M". Zero carries no letter.
From 1e15 the exponent form returns. A value that stands alone takes the
unit of its own magnitude: a log axis's decades, the hover readout, an
axis tag, and the values beside line names on an axis that runs over
magnitudes; on a linear axis those values take the axis's unit.

- **Why letters and not separators.** Grouped digits ("1 200 000") keep
  every label as wide as the number is long, on the axis where width costs
  plot area; the letters are upstream's own metric formatter example.
- **Why one unit per axis.** Labels that change unit along the axis are
  compared by their letters before their digits. The price is a label such
  as "0.2M" where "200k" would be shorter.
- **Why five digits.** Four are read at a glance and are also what a year
  has; five without a separator are counted.

*Not done.* Small values keep the exponent form below 1e-4. A caller cannot
install a formatter of its own (upstream's `SetupAxisFormat`), which is
what a unit such as bytes, with its own steps, would need.

## Update 2026-12-13 (8) — names that two lanes do not hold are turned

The 2026-08-06 update placed category names by sliding and stacking them
into up to three lanes, and dropped every k-th when those did not hold
them all. It deferred rotated labels for want of an angle on the painter's
text, which update (4) added.

Turning is now a rung of that ladder, for the caller's labels only: each
name stands on its own tick and ends there, slanted by an eighth of a turn
where the ticks leave a slanted line room, and turned a quarter where they
are closer than that. A turned line takes its height along the axis in
place of its width, so several times as many names fit.

The order of the rungs follows from two rules: level text before turned
text, and no name cut or dropped while some arrangement shows them all in
full.

- **Two lanes of level text** are drawn as before.
- **Past two lanes, turned names in full**, where the ticks and the depth
  allow it. A third lane was the densest arrangement the old ladder had,
  with leader lines crossing the two lanes above it.
- **A third lane** where turning would cut a name short.
- **Turned names, cut with an ellipsis** to the depth the band may take,
  where the lanes would drop names — and only where turning shows more of
  them, and at least six letters of each.
- **Every k-th name**, level, otherwise.

Turned names may take a third of the box, more than the lanes' quarter,
since the alternative to depth is a name cut short. The depth is counted
in lanes, so `MinBoxHeight` is unchanged.

*Not done.* A cut name has no tooltip with its full text. Located axes do
not turn their labels: they locate fewer ticks.

## Update 2026-12-13 (9) — the corner of an inside legend can be named

Update (6) left the corner to the plot. `SetupLegendCorner` names it, for
a plot whose reader has learnt where its legend is and for plots side by
side whose legends should line up; `LegendCornerAuto` gives the choice
back, and the frame after a pin is lifted chooses afresh.

## Update 2026-12-13 (10) — a proposed record would move tick location out of the plot

Update (3) kept the linear locator in this package because the search of
`finddivisions` changes its step under a pan, and update (7) put a
formatter for unit letters beside it.
[ADR-0423](./0423-axis-ticks-from-one-package.md) (proposed) would add to
`finddivisions` a search that takes the view as given, of which the
locator of update (3) is one case, and one notation shared by every axis.
The plot's linear, time and log locators and its formatter would move
there and to `timeticks`. Nothing in this package has changed for it.

## Update 2026-12-16 — linear ticks and their notation come from `finddivisions`

The second milestone of [ADR-0423](./0423-axis-ticks-from-one-package.md)
(proposed) moved the linear locator of update 2026-12-13 (3) and the
formatter of (7) out of this package. The step rule is the same one, so an
axis with room for its labels keeps its ticks. What changes on a plot:

- an axis keeps its step through a small zoom (a last step is held until
  another is clearly nearer);
- a short axis carries two labels wherever the view lies, where it had two
  only while they happened to be in view;
- labels below 1e-4 share one exponent ("1.0e-5 1.5e-5") in place of one
  each;
- a hover readout and an axis tag are written in the axis's unit, at least
  two decimals past its ticks, without trailing zeros.

The time and log locators are unchanged.

## Update 2026-12-16 (2) — time ticks come from `timeticks`

The third milestone of [ADR-0423](./0423-axis-ticks-from-one-package.md)
(proposed) removed the time ladder of this package. What changes on a time
axis:

- steps go below a second, to a millisecond, and the readout follows;
- no label carries the date beside a time, or a year beside a month; a row
  under the labels names the date or the year once, where the box has the
  height for it, and otherwise the first tick of a new date or year shows it;
- the ladder has more steps between an hour and a month, so the labels stand
  nearer to the distance asked for.

The log locator is unchanged.

## Update 2026-12-16 (3) — log ticks come from `finddivisions`

The fourth milestone of [ADR-0423](./0423-axis-ticks-from-one-package.md)
(proposed) removed the port of upstream's log locator. What changes on a
log axis:

- where powers of ten are too close for their labels, every second, third or
  sixth is labelled, at even steps, in place of whichever the label band had
  room for;
- 2 and 5 of each decade are labelled where there is room, and in a view of
  less than two decades;
- a view narrower than a decade has linear ticks, sized for the length of the
  axis, and its readout is in the unit of those ticks;
- the marks from 2 to 9 are left out where they would run together.

The locators of this package are now placement only. A symmetric log axis
still has linear ticks.

## Update 2026-12-16 (4) — an axis can name its unit

`SetupAxisNotation` is the last milestone of
[ADR-0423](./0423-axis-ticks-from-one-package.md) (proposed), and stands in
for upstream's `SetupAxisFormat`. It takes a unit family of `finddivisions` or
a notation of the caller's, where upstream takes a format string or a callback
for the tick labels: the hover readout, the tags and the values beside line
names are written through it too, so that they agree with the axis. It is
per-frame Setup state, and a time axis ignores it.

A notation that is a function cannot be compared with the one of the frame
before, so an axis that has one is laid out every frame.

The history plots of the two monitors are time axes in local time. They had
calendar ticks of their own on a linear axis, whose readout printed the time
as a number of seconds. `TimeTicksLocal` and `TimeTicksIn` stay for a caller
that keeps its own ticks.

## Update 2026-12-16 (5) — the hover readout keeps clear of the legend

An inside legend covered the hover readout when it stood bottom-right, and the
box of series values when the pointer was beside it. The readout now takes the
first corner the legend leaves free, in the order bottom-right, bottom-left,
top-right, top-left. The legend does not give way instead: its corner is the
one that covers the fewest marks, and it would move when a pointer enters the
plot. Both readouts are drawn after the legend, so the box, and a readout in a
plot too small for any free corner, are over it.

## Update 2026-12-21 — a leader never runs over another point

A leader could run over the mark of a point other than its own, and so read
as that point's. Within a ring the layout took the free slot whose leader
crossed the fewest marks, even where a longer ring had a leader that crossed
none. A label that had to sit on a line took the slot covering the least of
the line and did not count the marks under its leader at all. Two points a
few pixels apart, each labelled, then had leaders through each other's mark.
In the package's random crowd scenes about a quarter of the leaders in
clumps ran over another point. A leader that only grazed a point was the
other fault: in a release-date chart of a benchmark notebook, one ran
straight down a few pixels from a neighbouring point. That walled in the
neighbour's only free slot, and its label was left out with room to spare.

In `pointlabel`, a leader now never runs over another point's mark. A mark
that overlaps the leader's own is drawn as one with it, and does not count.
Leaders also keep two pixels of clearance to the marks they pass. A leader
inside that clearance is taken only where no slot on any ring has one clear
of it, and a label on a line now prefers a leader clear of marks to a box
clear of the line. A label whose every way out runs over another point is
left out. Then, where a few labels are left out after the tries, each one
gets a last attempt: one neighbour's label at a time is taken out, the
left-out label placed, and the neighbour placed again elsewhere. The change
stays where both find a slot.

*Caveat.* Fewer labels are placed in dense clumps. Each label left out there
would otherwise have had a leader running over a neighbour. In the crowd
scenes of the package's tests, clumped plots place 1 to 17 % fewer labels,
by the scene. Sparse ones place as many as before, and the benchmark notebook's
charts as many or more. A point boxed in by marks closer together than a
leader can pass is no longer labelled. Leaders still cross lines, as before.

## Update 2026-12-28 — labels leave lines, keys look like marks, slots can be fixed

A label that found no place off a drawn line was put over it for good, even
where one neighbour stepping aside would have made room. The local move that
helps a label left out now also serves the labels placed over a line, as a
last step and with the picture at rest. A change stays only where it takes
the label off the line and puts its neighbour on none, so it costs no label.
In the crowds of `TestCalloutClearingLinesCostsNoLabel` 13 labels lie over a
line, against 21 without the step.

A legend key has the shape of the mark it stands for: a marker for a
scatter, a stroke for a line, a swatch for filled marks. Every key was a
swatch, so points and the line through them differed by color alone.

`SetupSeriesSlot` gives a series a palette slot of the caller's choosing,
and `SetNextOutline` rings the markers of a scatter, which is then drawn
over the other series.

*Caveat.* The step moves one neighbour at a time. A label boxed in by two or
more stays on the line, on its backing.
