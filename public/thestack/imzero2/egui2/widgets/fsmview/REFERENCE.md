---
type: reference
audience: package consumer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Public API surfaces and field shapes may change. Pin a commit if you depend on them.

# widgets/fsmview — public API reference

Two-level finite-state-machine viewer for the ImZero2 framework. Level 1 is a compact chip showing the current state; level 2 is a click-to-pin floating popup with Table / Graph (static Graphviz layered layout, in-process WASM — [ADR-0069](../../../../../../doc/adr/0069-imzero2-layeredgraph-widget.md)) / History views. Couples tightly to [`hishamk/statetrooper`](https://pkg.go.dev/github.com/hishamk/statetrooper) through a thin `Machine[T comparable]` wrapper — see [ADR-0045](../../../../../../doc/adr/0045-imzero2-fsmview-widget.md) for the design rationale and milestone plan.

## Types

| Type | Role |
|---|---|
| [`Machine[T comparable]`](./machine.go) | Visualization-aware wrapper around `*statetrooper.FSM[T]`. Owns rule mirror, display labels, edge labels, per-state colours, stable node ids. |
| [`View[T comparable]`](./widget.go) | The two-level composite, a semi-retained widget (ADR-0267). Holds popup-open / selected-renderer / cached-graph-layout state on the receiver pointer; its `Opts` are re-read every frame. |
| [`Options[T comparable]`](./widget.go) | The view's configuration: title, subscript, auto-anchor, tethering, initial renderer, provenance, badge tone, the host-drawn summary, history footer and popup details, and the chip's own label and hover text. Zero values are defaults. |
| [`Events`](./widget.go) | What one render reports: `Toggled` (the user opened or closed the popup), `Driven` (a graph-node click drove the machine). |
| [`MachineOptions[T comparable]`](./machine.go) | Construction-time configuration of a [`Machine`]: display label, pinned state order, per-state colour. Zero values are defaults. |
| [`StateColorFn[T comparable]`](./machine.go) | `func(state T, isCurrent bool) styletokens.RGBA8`. Hook for [`MachineOptions.StateColor`] — domain-specific per-state colouring. |
| [`EdgeKey[T comparable]`](./machine.go) | `struct { From, To T }`. Comparable map key over arbitrary state types. Used by [`Machine.Edges`] iteration. |
| [`Transition[T comparable]`](./machine.go) | A recorded state change `{From, To, At, Metadata}`. Defined locally so the public API does not leak `statetrooper.Transition`. |
| [`RendererE`](./widget.go) | `uint8` enum: `RendererTable` (default), `RendererGraph`, `RendererHistory`. |

## Constructors

### `NewMachine[T comparable](initial T, maxHistory int, opts MachineOptions[T]) *Machine[T]`

Build a fresh machine. `maxHistory` caps the [`statetrooper.FSM`] transition history; pass `0` to disable history tracking (the History tab then renders "no transitions yet" indefinitely, and the [`Options.ShowSubscript`] readout reads "").

### `New[T comparable](ids *c.WidgetIdStack, scopeKey string, m *Machine[T], opts Options[T]) *View[T]`

Build a viewer bound to the given machine. Panics on nil `ids` or nil `m` — programmer errors; an empty `scopeKey` takes `"fsmview"`. Every emitted id is relative under one `IdScope(scopeKey)`, so two viewers on the same id stack differ by scope key alone; the popup window is the one absolute id, derived from the scope.

## `MachineOptions[T]` fields

| Field | Default | Purpose |
|---|---|---|
| [`Label func(T) string`](./machine.go) | `fmt.Sprint` | Display label per state. Set for struct states. |
| [`StateOrder []T`](./machine.go) | first-seen via `AddRule` | Pin the table-display order. Useful when alphabetic order hides the FSM's natural flow. |
| [`StateColor StateColorFn[T]`](./machine.go) | `AccentDefault` if current, `NeutralSubtle` otherwise | Override per-state colouring. Domain-specific (error states red, terminal states muted, …). |

## `Machine[T]` methods

### Mutators (call at setup or between frames)

| Method | Notes |
|---|---|
| `AddRule(from T, to ...T) *Machine[T]` | Forwards to [`statetrooper.FSM.AddRule`] **and** mirrors the rule locally. statetrooper's `ruleset` field is unexported, so the widget cannot enumerate transitions from the FSM alone. Returns the receiver for chaining. |
| `EdgeLabel(from, to T, label string) *Machine[T]` | Attach a display label to one transition. Surfaces in the table column and as a `c.GraphEdge.Label(...)` on the graph view. Empty string clears. |
| `Transition(target T) error` | Delegates to [`statetrooper.FSM.Transition`]. Records timestamped history when `maxHistory > 0`. The widget reads the new state on the next frame via [`Current`]; no event fires. |
| `Mirror(target T) (declared bool)` | Never-failing variant of `Transition`, for a machine that MIRRORS state owned elsewhere (a per-frame projection of async data). Follows an undeclared edge instead of rejecting it — a rejection would wedge a memoryless producer, which re-proposes the same target every frame — and reports `declared=false` so the caller can log it. The forced edge is taught to the underlying FSM (once) and its target becomes a known node, but it stays out of the drawn graph (`Edges`) and out of `CanReach`. Same-state calls are no-ops. |
| `MirrorWithMetadata(target T, md map[string]string) (declared bool)` | `Mirror` plus metadata on the recorded transition — the History view's "why did this fire" column. `md` may be nil. |

### Read accessors (frame-safe; the widget calls these per frame)

| Method | Returns |
|---|---|
| `Current() T` | The current FSM state. |
| `CanTransition(target T) bool` | Whether `target` is reachable in one step from the current state. |
| `CanReach(from, to T) bool` | Whether `to` is reachable from `from` over one or more DECLARED rules — the transitive closure, where `CanTransition` is the single step. Excludes edges taught by `Mirror`. Lets a per-frame mirror separate "the sampler missed the states in between" from "the model says this cannot happen". `CanReach(s, s)` holds only when `s` sits on a cycle. |
| `Label(state T) string` | The display label, via `MachineOptions.Label` (or `fmt.Sprint` default). |
| `Color(state T) styletokens.RGBA8` | The IDS palette colour, via `MachineOptions.StateColor` (or the default scheme). |
| `States() iter.Seq[T]` | Display-ordered states (pinned via `MachineOptions.StateOrder`, then `AddRule` insertion order). |
| `Edges() iter.Seq2[EdgeKey[T], string]` | All declared transitions with their labels (empty string when unlabelled). |
| `History() iter.Seq[Transition[T]]` | Recorded transitions, oldest first. |
| `HistoryReverse() iter.Seq[Transition[T]]` | Recorded transitions, newest first — drives the History tab and the chip subscript. |
| `LastTransition() (Transition[T], bool)` | Most recent recorded transition, or `ok=false` for a fresh machine / `maxHistory=0`. |
| `HistoryLen() int` | Cap-bounded count of retained transitions. |
| `NodeId(state T) uint64` | Stable FNV-derived `u64` for `c.GraphNode`. Two states with identical labels collide intentionally (the operator can't tell them apart visually either). |

## `View[T]`

### `Options[T]` fields (re-read every frame through `View.Opts`)

| Field | Default | Purpose |
|---|---|---|
| `Title string` | `scopeKey` | Human-facing FSM name shown in the level-2 popup header (`"<Name> · <CurrentState>"`) and the chip's hover-tooltip. Set when `scopeKey` is a terse id and the operator-facing label needs to read differently. |
| `ShowSubscript bool` | `false` | Render the "Xs ago" subscript next to the chip (sourced from [`Machine.LastTransition`] via `dustin/go-humanize`; switches to absolute UTC for transitions older than 24h). |
| `AutoAnchor bool` | `false` | Capture the cursor position the frame the chip is clicked (via [`StateManager.GetPointer`] / R20) and pin the popup there, so it pops where the click landed. Overrides any prior manual anchor on the click frame. |
| `Tethered bool` | `false` | Promote the chip to a tethered inspector summary (ADR-0046): anchor toggle + bezier to the window. |
| `Renderer RendererE` | `RendererTable` | The level-2 view a fresh View opens on; read once at `New`. |
| `Provenance inspector.Provenance` | zero (no chip) | The source value's identity card, drawn in the popup header. |
| `BadgeTone func(T) badge.ToneE` | `nil` (TonePrimary) | Colour the level-1 badge by state severity. |
| `ChipIcon func(T) string` | `nil` (no glyph) | The glyph before the level-1 badge's label, so the state is not told by the tone alone. |
| `Summary func()` | `nil` | Caller-drawn addendum right of the badge in tethered mode; inline widgets only. |
| `HistoryFooter func()` | `nil` (no footer, no separator) | Caller-owned action row under the History tab's table — the seam for exporting the log (publish it, copy it, hand it to a playground). Runs inside a `c.Horizontal`, so emit inline widgets only. The widget supplies no action of its own: what a log is worth exporting *to* depends on the host's capabilities, which a widget cannot know. |

### Anchoring

| Method | Effect |
|---|---|
| `PopupAnchor(x, y float32)` | Pin the level-2 Window's `default_pos` to `(x, y)` in egui logical pixels. Applies on the first open of a fresh view; egui retains the user's dragged position thereafter. |
| `ClearPopupAnchor()` | Revert to egui's default cascade positioning. |

### Per-frame state

| Method | Effect |
|---|---|
| `Render() Events` | Emit the chip + (when open) the popup and report the frame's events. Call once per frame inside an active egui surface. The chip renders inline at the current cursor; embed inside a `c.Horizontal` flow or a panel. `RenderChip()` / `RenderPopup()` are the two halves for a chip inside a dock tab and a window after the DockArea. |
| `IsOpen() bool` | Whether the popup is currently open. |
| `Open()` / `Close()` | Programmatically toggle the popup. |
| `SelectedRenderer() RendererE` | Current level-2 view. |
| `SetRenderer(r RendererE)` | Pin which view shows next. |
| `HistorySnapshot() []Transition[T]` | Freshly allocated copy of the retained log, newest-first — the order the History tab shows. Unlike [`Machine.HistoryReverse`] it hands back plain data that outlives the frame, so it is safe to pass to a worker goroutine. Allocates per call: use it in a click branch, not per frame. |

## Affordances

| Affordance | Mechanism | Lag |
|---|---|---|
| Chip click | `widgets/badge` `.SendResp().HasPrimaryClicked()`; toggles `popupOpen`. | one frame |
| Popup title-bar X | `c.Window.OpenBound(win.Id())` + per-frame `StateManager.AddR10Databinding(win.Id(), &popupOpen)`. egui-native two-way binding (per `feedback_egui_native_affordances`). | one frame |
| Tab switch | `c.SelectableLabel(...).SendResp().HasPrimaryClicked()`. | one frame |
| Graph node hover / click | per-node `PaintSenseRegion` in `layeredgraph/view`; clicking a state drives the FSM there when that transition is declared. | one frame |
| Graph pan / zoom | drag (global pointer) + zoom gesture (`GetZoomDelta`) over the painter canvas. | one frame |
| Active state highlight | `defaultStateColor` returns `AccentDefault` for current, `NeutralSubtle` otherwise. Overridable via `MachineOptions.StateColor`. | none |
| Next-possible edge highlight | Edges leaving the current state are tinted `AccentSubtle`; others tinted `NeutralBorderFaint`. | none |
| Graph layout | Static Graphviz layout computed once via `layeredgraph`/`goccyengine`, cached on the Widget and recomputed only when the state/edge count changes. | none |
| History scroll | The History tab is a `c.EndETable` (`#` / From / To / When / Dwell, plus Reason when some retained row carries one), so it bounds its own height and scrolls internally instead of growing the popup. Rows are emitted only inside `et.VisibleRange()`. | one frame (the visible window is the previous frame's) |
| History dwell | Per row, the gap to the preceding transition's timestamp — how long the machine sat in that row's `From` state. Renders `—` for the oldest retained row (its predecessor was evicted), a missing timestamp, or a backwards pair. | none |

## Conventions

- **Receivers**: pointer (`*View[T]`) for the stateful composite; pointer (`*Machine[T]`) so callers can pass the machine to multiple widgets without copying.
- **Build tag**: none — the widget compiles unconditionally.
- **IDS tokens**: `AccentDefault` for the active state, `AccentSubtle` for next-possible edges, `NeutralBorderFaint` / `NeutralSubtle` / `NeutralTextSecondary` for resting affordances. No raw hex; everything goes through `styletokens.*.AsHex()` + `widgets/color.Hex` per ADR-0031 §SD2.
- **One-frame lag**: chip click, tab switch, popup-X — all reflect the previous frame's input, like every other R7/R10-backed widget in the framework.

## Example

```go
m := fsmview.NewMachine("idle", 32, fsmview.MachineOptions[string]{
    StateOrder: []string{"idle", "running", "cancelling", "cancelled", "done"},
    Label:      strings.ToUpper,
})
m.AddRule("idle", "running").
    AddRule("running", "cancelling", "done").
    AddRule("cancelling", "cancelled").
    EdgeLabel("running", "cancelling", "cancel()").
    EdgeLabel("running", "done", "complete")

view := fsmview.New(ids, "projector", m, fsmview.Options[string]{ShowSubscript: true})

for range c.Window(...).KeepIter() {
    for range c.Horizontal().KeepIter() {
        c.Label("Projector:").Send()
        view.Render()
    }
}
```

## Limitations & milestone deferrals

- **AutoAnchor follows the cursor, not the chip's bottom-left** — the R20 pointer fetcher gives us the click position, which is *near* the chip but not its precise bottom-left corner. True bottom-left anchoring would need a widget-rect fetcher (recording every widget's `response.rect` keyed by id) — substantial Rust-side change; not yet scoped.
- **statetrooper is not hierarchical** — surfaces that need substates (nested workflows) will either fork statetrooper locally or migrate to a richer FSM lib. M4 in the ADR.
- **Graph layout is static** — the Graph tab lays out via Graphviz (in-process WASM) once and caches it, recomputing only when the topology (state/edge count) changes; there is no per-frame simulation. Pan/zoom is interactive; states sharing a label merge to one node (see [ADR-0069](../../../../../../doc/adr/0069-imzero2-layeredgraph-widget.md)).
- **The Table tab is still unbounded** — the popup `c.Window` has no scroll of its own (egui's window does not scroll by default and the binding exposes no option), and only the History tab bounds itself. A machine with many states therefore grows the popup the way the History tab used to. States are few in every current call site, so this is recorded rather than fixed.
- **History `#` counts the retained window, not the machine's lifetime** — it restarts at 1 at whatever the ring still holds, and every row's number shifts down by one on each eviction. `Machine` keeps no lifetime transition counter.
- **The History footer is a seam, not a feature** — `HistoryFooter` gives a host somewhere to put an export action; the widget ships none, because publishing anywhere (e.g. an ad-hoc dataset per [ADR-0134](../../../../../../doc/adr/0134-adhoc-datasets.md)) needs capabilities declared on the *host's* manifest.

## See also

- [ADR-0045](../../../../../../doc/adr/0045-imzero2-fsmview-widget.md) — design rationale and milestone plan
- [ADR-0013](../../../../../../doc/adr/0013-imzero2-stateful-widget-contract.md) — composite-widget pattern (fsmview is **not** an FFFI2 primitive; state lives on the receiver)
- [ADR-0021](../../../../../../doc/adr/0021-imzero2-snarl-node-editor-binding.md) — egui-snarl (manual node editor; complementary, for editing FSM topology rather than visualising it)
- [ADR-0026](../../../../../../doc/adr/0026-app-runtime-and-capability-subjects.md) — native title-bar X via `.OpenBound`/R10 (M2 lands the same pattern here)
- [`github.com/hishamk/statetrooper`](https://pkg.go.dev/github.com/hishamk/statetrooper) — the chosen FSM library
