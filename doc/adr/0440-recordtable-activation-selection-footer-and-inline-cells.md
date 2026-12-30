---
type: adr
status: proposed
date: 2026-12-26
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0440: recordtable activation, multi-row selection, sticky footer, and inline cell faces

## Context

`widgets/recordtable` renders an Arrow `RecordBatch` over `EndETable` with
single-column view sorting ([ADR-0151](./0151-table-column-width-overrides.md)
widths) and composable row grouping
([ADR-0336](./0336-recordtable-row-grouping-a-line-sequence-over-the-permutation.md)).
Several capabilities deferred across the table design documents and sibling
widget contracts have accumulated concrete consumers:

1. **Row activation and clipboard copy.** `widgets/tree` and
   `widgets/fsbrowser` report `Activated` on double-click or `Enter`;
   `recordtable` reports only `Clicked` and context-menu coordinates. Cells are
   frameless `egui::Button` widgets rather than selectable labels, so pressing
   the platform copy shortcut (`Ctrl+C` / `Cmd+C`) copies nothing, and desktop
   and browser hosts translate that shortcut into `egui::Event::Copy` before key
   events reach widgets ([ADR-0242](./0242-imzero2-session-and-stream-lifetimes.md)).
2. **Column pinning, headerless tables, and fixed columns.** `EndETable`
   already accepts `numStickyCols` and omits headers when none are emitted,
   while `recordtable` pins only the leading `#` column, always emits a header
   row, and makes every data column drag-resizable.
3. **Keyboard folding on grouped grids.** [ADR-0336](./0336-recordtable-row-grouping-a-line-sequence-over-the-permutation.md)
   §SD11 deferred `ArrowLeft` / `ArrowRight` disclosure from the keyboard.
4. **Non-scrolling summary footer.** The design-system table pattern
   ([tables.md](../design-system/patterns/tables.md)) specifies an optional
   non-scrolling footer for totals and counts, and `Layout.Total` already folds
   composable root aggregates for grouped tables, while neither `EndETable` nor
   `recordtable` renders a footer row that stays pinned vertically and scrolls
   horizontally in lockstep with body columns.
5. **Multi-row selection and stable row identity.** Apps over polled snapshots
   ([ADR-0348](./0348-a-running-page-in-the-app-center-open-windows-what-they-cost-raise-and-close.md))
   need `Shift`-range and `Command`-toggle selection and re-scan each refreshed
   batch by hand to recover the selected domain entity's new row ordinal, while
   per-row widget IDs keyed by ordinal shift when rows insert above.
6. **Proportional prose columns and inline data bars / sparklines.** The table
   pattern specifies proportional `Body` typography for descriptive prose and
   monospace tabular figures for identifiers and numbers
   ([ADR-0030](./0030-imzero2-design-system-typography.md)), and
   [ADR-0186](./0186-play-gloss-catalog.md) §SD8 deferred inline bar and
   sparkline cell faces.

## Decision

We extend `widgets/recordtable` and its thin `egui2` / `egui_table` seams with
six additive, opt-in capabilities that preserve the immediate-mode contract
([ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md))
and leave existing `Input` callers unchanged.

### SD1 — Row activation and clipboard TSV copy ✓

`Result.Activated` (`-1` when none) reports the record row whose cell was
double-clicked or activated with `Enter` while selected and visible.

On the Rust host, `capture_keys_from_ctx` translates `egui::Event::Copy` into a
captured `(keycodes.KeyC, keycodes.ModCommand)` R26 event whenever a focused
widget's chord mask requests `KeyC` with `ModCommand`
([ADR-0334](./0334-mdedit-blocks-over-the-source.md) §SD7), leaving `Event::Copy`
untouched for widgets (such as `TextEdit`) that do not capture that chord. Unless
`Input.NoCopy` is set, `recordtable` captures `Command+C`, formats the selected
row(s) in current display order as tab-separated values across the drawn data
columns (normalising embedded tabs and line breaks to spaces), and reports the
text in `Result.CopyRequest` alongside the formatted row count in `Result.Copied`
(matching `widgets/mdblocks`: the widget holds no clipboard capability and never
emits `CopyTextToClipboard` directly, leaving the host to write `CopyRequest`
through `clipboardbroker.Write` with its taint label). `FormatTSV` exposes the
same formatting for host context menus.

### SD2 — Sticky data columns, headerless mode, and fixed-width columns ✓

- `Input.StickyColumns` pins the first `N` drawn data columns after `#` on flat
  grids via `EndETable`'s `numStickyCols`. Grouped grids keep `numStickyCols` at
  the `#` gutter so full-width group bands are not split across `egui_table`'s
  sticky/scrolling seam.
- `Input.NoHeader` omits the header row (`numStickyHeaders = 0`, no header
  blocks), leaving `EndETable`'s header height at zero while keeping upfront
  column alignment resolution for body cells, group aggregates, and footers.
- `Column.NoResize` emits `EtColumn.Resizable(false)` independently of
  `Column.NoFit` and omits the single-column width-reset item on that column's
  header context menu.

### SD3 — Keyboard group disclosure ✓

While `Input.Groups` is active, the grid's key-capture mask includes
`keycodes.ArrowLeft` and `keycodes.ArrowRight`:

- `ArrowLeft` folds the selected visible leaf's enclosing open group (or, when
  the selected row is already inside a folded ancestor or a `KeyIsRow` band is
  selected, folds that band or its open parent), reporting the group index in
  `Result.GroupToggled`.
- `ArrowRight` unfolds the folded ancestor band hiding the selected row (or an
  unopened selected `KeyIsRow` band) via `Result.GroupToggled`.

Flat grids omit horizontal arrows from their capture mask.

### SD4 — Non-scrolling horizontally-synced summary footer ✓

`egui_table::Table` gains `.footer_height(f32)` and
`TableDelegate::footer_cell_ui`, reserving a fixed bottom strip inside
`SplitScroll` below the vertically scrolled body: leading sticky columns stay
fixed on the left, remaining columns translate by `-scroll_offset.x` and clip to
the right viewport, and `max_column_widths` includes footer cell intrinsic widths
during auto-fit passes. `EndETable` exposes a `footers` deferred block map keyed
by column ordinal (`u32`) and `.FooterHeight(f32)`.

In `recordtable`, setting `Input.ShowFooter` (or any `Column.FooterCell`) emits
the footer row:

- Grouped grids read root totals directly from `Layout.Total`.
- Flat grids cache one accumulator pass over the active `(Record, Order)` slice
  on `State`, reusing the same typed Arrow fold as `GroupState`.
- `Column.FooterCell` overrides a column's built-in `Column.Agg` text;
  `Input.FooterLabel` labels the first non-aggregating column when no custom
  `FooterCell` occupies it.

### SD5 — Multi-row `SelectionState` and stable `RowKey` identity ✓

`SelectionState` is an optional caller-owned state value (`Input.Selection`,
applied via `SelectionState.Apply(res)` parallel to `SortState` and
`GroupState`) supporting single-row and multi-row (`SelectionState.Multi`)
selection:

- Plain click or unmodified navigation selects one row and anchors the range.
- With `Multi` enabled, `Command+Click` toggles one row, `Shift+Click` and
  `Shift` + navigation keys select the contiguous display-order leaf range from
  the anchor to the target row, and `Command+A` selects all leaves in the active
  view.
- Single-row selections continue to paint via `EndETable.SelectedRow` on flat
  grids; multi-row selections paint `Cell.SelectedFill` across every cell of
  each selected row so sticky and scrolling regions highlight uniformly.
- `Input.RowKey` (with `RowKeyColumn(rec, col)` for Arrow key columns) scopes
  per-row cell widget IDs by domain key instead of row ordinal (`CellHandleForKey`
  mirrors `CellHandle`) and lets `SelectionState` re-resolve selected keys and
  the range anchor across replaced `RecordBatch` values without manual host
  rescans.

### SD6 — Proportional typography and inline bar / sparkline cell faces ✓

- `Column.Proportional` and `Cell.Proportional` render cell text in the
  proportional `Body` face instead of `Body.Mono` and switch Go-side width
  checks (`isCut`, `elide`) to `textmetrics.Proportional`.
- `Frame` gains `.FillBarLeft(width, col)` in the `egui2` block IDL, painting a
  left-anchored bar *before* the frame's inner body so cell text above it keeps
  full foreground contrast. `Cell.Bar` (`[0, 1]`, gated by `Cell.HasBar`, tinted
  with `Cell.BarColor` or a default translucent accent/info token) draws a
  proportional magnitude bar inside the cell inset.
- `Cell.Sparkline` (`[]float32`) renders a miniature polyline with subtle area
  fill and terminal point marker via `PaintCanvas` inside the cell inset (alone
  or beside `Cell.Text`), registering its wire ID with `Chrome.Note` and
  forwarding click, double-click, and secondary-click responses so row
  selection, activation, context menus, and `CellsKey` replay behave identically
  to text cells.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `rust/imzero2` `capture_keys_from_ctx` | matches `egui::Event::Copy` when `KeyC` + `MOD_COMMAND` is in `chord_mask` | `tabhost/browserhost.sum`, Rust unit test |
| `egui2` `Frame` IDL (`d_blocks.go`) | adds `.FillBarLeft(width, col)` painted before body | `egui2gen generate`, `tabhost/browserhost.sum` |
| `vendor/egui_table` & `EndETable` IDL (`d_table2.go`) | adds `footer_height` / `footer_cell_ui` and `footers` deferred block map | `egui2gen generate`, `tabhost/browserhost.sum` |
| `widgets/recordtable` (`Input`, `Column`, `Cell`, `Result`, `SelectionState`) | adds `Activated`, `CopyRequest`, `Copied`, `StickyColumns`, `NoHeader`, `NoResize`, `NoCopy`, `ShowFooter`, `FooterLabel`, `FooterCell`, `Selection`, `RowKey`, `RowKeyColumn`, `CellHandleForKey`, `FormatTSV`, `Proportional`, `Bar`/`HasBar`/`BarColor`, `Sparkline` | `doc/SURFACE.md` (if package synopsis changes), `doc/howto/recordtable-grids.md`, widget conformance & unit tests |

## Alternatives

- **Pure-Go footer outside `EndETable`.** Rejected: `EndETable.FillPane(true)`
  consumes the parent's remaining vertical height before later widgets run, and
  `EndETable` does not report sub-column horizontal `scroll_offset.x` to Go, so
  an external strip drifts out of column alignment during horizontal scrolling.
- **Reusing `Frame.EdgeBarLeft` for `Cell.Bar`.** Rejected: `EdgeBarLeft` paints
  after the frame's body, tinting over cell glyphs and lowering text contrast;
  painting before the body keeps foreground text crisp.
- **Embedding multi-selection slices and modifiers directly on `Input` without
  `SelectionState`.** Rejected: range extension over sorted or grouped display
  order requires an anchor row, modifier arbitration, and key-to-ordinal
  rebinding across new `RecordBatch` values; packaging that state beside
  `SortState` and `GroupState` avoids duplicating range math in every host while
  keeping gesture application explicit (`SelectionState.Apply`).
- **Capturing bare `KeyC` instead of translating `egui::Event::Copy`.**
  Rejected: both `egui-winit` and the browser input translator convert
  `Command+C` into `egui::Event::Copy`, so a key-only chord capture never fires
  on live desktop or browser windows.

## Consequences

### Positive

- Hosts get double-click/`Enter` activation, `Command+C` TSV copy, sticky data
  columns, headerless and fixed-column modes, keyboard group folding, sticky
  grand-total footers, multi-row selection with stable row keys, proportional
  prose columns, and inline bars/sparklines through one immediate-mode API.
- `CellsKey` replay remains sound across all new column and selection states by
  folding selection generation, footer state, and proportional/sticky column
  attributes into the cache key and registering sparkline canvas IDs with
  `Chrome.Note`.

### Negative

- `EndETable` carries one additional deferred block map (`footers`, empty 4-byte
  count when unused) and `vendor/egui_table` carries a small local delta for
  `footer_height` / `footer_cell_ui` alongside its existing `bare_rows` delta.

### Neutral

- Existing single-row hosts using `Input.Selected` and `Input.HasSelection`
  continue unchanged; `Input.Selection` takes precedence only when non-nil.

## Migration — Tier 1

- **Breaks.** Nothing in Go callers; all `recordtable` additions are opt-in
  zero-default struct fields, methods, and types. On the FFI wire, `Frame` and
  `EndETable` gain generated methods/block maps, which link into Go and Rust
  together.
- **Path.** Nothing to migrate for existing callers.
- **Regeneration.** Run `./boxer.sh egui2gen generate rust`,
  `./boxer.sh egui2gen generate go`, `./boxer.sh egui2gen generate doc`, and
  `go run -tags="$(cat ./tags)" ./public/thestack/cmd/imzero2tab hostdigest --write`
  in the same commit as the IDL and Rust edits.
- **Old shape.** `Input.Selected` / `Input.HasSelection` and `RenderGrid` remain
  supported indefinitely.

## Verification plan — Tier 1

- **Lane.** Default `go test -race` on `widgets/recordtable` and
  `widgets/conformance`; `cargo test --locked -p imzero2` and
  `scripts/ci/lint.sh idl-check rust_imzero2_check tab_build packageprops`.
- **What would fail.** Unit tests scripting double-click / `Enter` activation,
  `Command+C` TSV clipboard output, `ArrowLeft` / `ArrowRight` group toggles,
  sticky/headerless/non-resizable opcodes, flat and grouped footer totals,
  `SelectionState` (`Shift+Click`, `Command+Click`, `Shift+Arrow`, `Command+A`,
  and `RowKey` preservation across a re-indexed `RecordBatch`), proportional
  `isCut`/`elide` metrics, and `Cell.Bar` / `Cell.Sparkline` emission and
  `CellsKey` invalidation; Rust unit tests for `Event::Copy` chord capture and
  `egui_table` footer rendering.
- **Gap.** Visual pixel inspection of sparkline stroke weight across themes is
  covered by geometry/opcode assertions rather than a new golden PNG unless a
  demo scene is added later.

## Status

Proposed — awaiting review by `p@stergiotis`.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0030](./0030-imzero2-design-system-typography.md) — proportional and monospace table typography.
- [ADR-0031](./0031-imzero2-design-system-color.md) — semantic and data-encoding color tokens.
- [ADR-0151](./0151-table-column-width-overrides.md) — column-width persistence and non-resizable column fallback.
- [ADR-0176](./0176-native-tree-widget.md) — `EndETable` row blocks and sticky-region replay rules.
- [ADR-0177](./0177-imzero2-focus-scoped-keyboard-capture.md) — focus-scoped keyboard capture.
- [ADR-0186](./0186-play-gloss-catalog.md) — §SD8 deferred inline bar and sparkline cell faces.
- [ADR-0242](./0242-imzero2-session-and-stream-lifetimes.md) — `egui::Event::Copy` translation at the host input boundary.
- [ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md) — immediate-mode widget API contract.
- [ADR-0334](./0334-mdedit-blocks-over-the-source.md) — §SD7 `captureKeyChords` modifier matching.
- [ADR-0336](./0336-recordtable-row-grouping-a-line-sequence-over-the-permutation.md) — row grouping, `Layout.Total`, and deferred keyboard/footer/multi-select items.
- [tables.md](../design-system/patterns/tables.md) — IDS table anatomy, typography, footer, and multi-selection specification.
