---
type: how-to
audience: app author showing an Arrow record as a table
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Written against
> `widgets/recordtable` as play's results grid uses it (2026-10-14).

# Showing an Arrow record as a table

[`widgets/recordtable`](../../public/thestack/imzero2/egui2/widgets/recordtable)'s
`Render` (also exported as `RenderGrid`) draws a record as an egui_table grid:
a row-number column, sortable headers, cells whose whole rect selects the row,
and column widths the user drags and keeps. Its package doc has the minimal
call. This page is the wiring around it and the two choices the call cannot
make for you.

## Keep the state where it survives the frame

The grid is immediate-mode: everything it remembers lives in values you own.
Make them fields of your app, never locals of the render function:

```go
type App struct {
    grid     recordtable.State     // the fit, the width read-back, the cell replay
    sort     recordtable.SortState // which column, which way
    selected int64                 // a record row, -1 for none
}
```

A `State` or `SortState` built per frame compiles and renders, then forgets:
the sort resets on every frame and the grid fits its columns on every frame.

## Acquire the width resolver on the first frame

The store is a mount value the host hands the app (`colwidth.StoreOf`).
An app with a single grid lets `State` acquire and latch its resolver on the
first frame:

```go
Widths: inst.grid.Widths(ctx),
```

When an app surfaces load errors as problems, `inst.grid.AcquireWidths(ctx)`
returns `(res, err)` with the error non-nil on the first call only (a failed
load still caches and returns `res` so drags work for the session). When
several grids in one app share a single resolver, acquire it once on the app
with `recordtable.AcquireWidths(ctx)` (or `recordtable.AcquireInstanceWidths(ctx)`
when widths should stay isolated to that window instance):

```go
if !inst.widthsInit {
    inst.widthsInit = true
    inst.widths, _ = recordtable.AcquireWidths(ctx)
}
```

All three helpers supply the grid's own drag bounds (`DragMinWidth` and
`MaxColumnWidth`, so a stored floor and a live drag floor cannot disagree) and
return `(nil, nil)` when `ctx` carries no column-width store. When sharing one
resolver across grids, give each grid its own `TableTag` (or `ScopeKey`, which
the tag defaults to) and keep it stable, because stored widths are filed under
it. [table-column-widths](./table-column-widths.md) explains the tiers and what
the resolver does with a drag. With a resolver, every resizable header also
carries the reset gesture: a context menu that returns the column, or all of
them, to its default width.

## Describe the columns

A `Column` names an Arrow column and how to show it. The defaults cover a
plain value: the field name as the caption, `name — type` on hover, the
un-glossed value as the text, left-aligned for strings and at the right edge
for numbers.

- **A caption that is not the field name** goes in `Header`; small tags
  beside it (a type tag, a unit) in `Sub`. Stored widths stay keyed on the
  field name, so renaming a caption does not lose them.
- **A column whose alignment differs from its schema default** — centring a
  numeric code or status column, or right-aligning a computed numeric column
  once rather than on every cell — sets `Column.Align` (`AlignLeft`,
  `AlignCenter`, `AlignRight`; zero is `AlignAuto`), which governs its header,
  group aggregates and leaf cells together.
- **A cell that needs formatting, a colour or a link** gets a `Cell`
  function. It receives the record row and returns the text and the look;
  the grid sets selection and truncation itself. Per-cell `Cell.Align` (or
  `LeftAlign` / `RightAlign`) overrides `Column.Align` when individual rows
  differ, and the grid shows a cell's whole text on hover where the column cuts
  it and the function set no `Hover`.
- **A computed column** has `Arrow: -1`, a `Header` and a `Cell`. It is
  never sortable.
- **A column rendered two ways in two grids** needs `WidthView` (one per
  grid) or `WidthType`, or a width fitted to one view is carried to the
  other through the column tier.
- **A column whose interesting end is the top** (CPU, memory, a count)
  sets `DescFirst`, so its first click sorts descending; one that should
  not sort sets `NoSort`.
- **A cell that carries a heat tint** sets `Fill`/`Filled` from its
  `Cell` function — imztop tints the CPU column the list is ordered by.

### Fit the columns to the pane

Without more, each column is fitted to its content and a grid wider than its
pane scrolls sideways. To make the columns follow the pane, give the grid its
width and say which columns may leave and which ones stretch:

```go
w, _, _ := c.CapturePaneSize(paneSeq) // one frame late; 0 at first
recordtable.Render(recordtable.Input{
    // …
    PaneWidth: w,
    Columns: []recordtable.Column{
        {Arrow: 0, Header: "id", Width: 90},
        {Arrow: 1, Header: "title", Share: 3, Width: 160}, // at least 160
        {Arrow: 2, Header: "owner", Share: 1},
        {Arrow: 3, Header: "files", Width: 60, From: 700}, // left out below 700
    },
})
```

- `From` is the width of the pane, not of the window. Give the least needed
  column the highest one.
- `Share` divides what the columns without one leave. A column with a share
  never gets less than its `Width`, or `MinSharedWidth` when it has none; if
  that is still too much, the grid scrolls.
- As soon as one column has a share, the others keep the `Width` they name
  and are not fitted to their content.
- The grid fits again when `PaneWidth` changes; no `Refit` is needed. A width
  the person dragged stays.
- A path in a narrow column sets `Elide: recordtable.ElideStart` in its
  `Cell`: paths are alike at the front, so the file name stays. The whole
  text is on hover.
- What a left-out column says should be reachable elsewhere: in the row's
  hover, or in the detail pane.

### Rows without numbers, and height

Rows that carry their own identity (a path, a PID) can drop the "#" column
with `NoRowNumbers`. When `RowHeight` is zero, the grid takes `RowHeight(d)`
for the active density (16 / 18 / 22 pt across Tight / Standard / Roomy) and
stripes rows in Standard density only. A grid that is not the last thing in
its pane caps itself with `MaxHeight`; without it the grid fills the rest of
the pane.

## Rows that are Go values, not a record

The grid draws a record, and the sort compares its columns. When your rows
are a slice of structs, build a record that holds what each column *sorts
by* — a string, or a number where the shown text does not sort (`3/5`
attempts, a formatted time) — with row `i` being element `i`. Show the
struct's own text through `Column.Cell`, which receives that row index.
Rebuild the record only when the slice changes, keyed on whatever replaces
it (watchbill keys on its snapshot's refresh time and its filter), and
release the old one. `apps/watchbill/watchbill_table.go` is the worked
example.

Rows that are already formatted text can go through `StringRecord`, which
makes one string column per header. The text is
then also what a sort compares, so a column of sizes or counts orders "10"
before "9" — mark such columns `NoSort`, or build a typed record as
`apps/tally/tally_table.go` does.

## Render, then act on what came back

```go
res := recordtable.Render(recordtable.Input{
    Ids: ids, ScopeKey: "jobs", Record: rec, Columns: cols,
    Widths: inst.grid.Widths(ctx),
    Sort: &inst.sort, Order: inst.sort.Order(rec),
    Selected: inst.selected, HasSelection: inst.selected >= 0,
    State: &inst.grid,
})
inst.sort.Apply(res)
if res.Clicked >= 0 {
    inst.selected = res.Clicked
}
```

The grid reports a header click and a row click; it applies neither. A host
that skips `Apply` has headers that show "click to sort" and do nothing.
The cycle is ascending, descending, back to record order — or, with the
column's `DescFirst`, descending first. A list with no order of its own
worth returning to sets `NoUnsorted` on its `SortState` and flips between
the two directions; `NullsLast` keeps null and `NaN` cells at the trailing
end on descending sorts too, so top-of-list metrics stay at the top. A host
whose order lives elsewhere (an operation that
sets it, a model another panel reads) reads `res.SortClicked`, routes it,
and sets the `SortState` fields from its own model each frame: imztop sorts
its processes itself and passes the result as `Order`. Both clicks, like the widths, are read back from the host, so
they arrive one frame after they were made.

`Selected` and `Clicked` are record rows, not display positions, so a
selection stays on its row across a sort and a page turn. `Selected` is read
only while `HasSelection` is set, so an `Input` that leaves both out selects
nothing rather than row 0. `Order` can be a
filter's rows instead of the sort's; `PageStart` and `PageEnd` window it for
a pager.

After a click in it the grid has the keyboard: the arrow keys, Home, End,
Page Up and Page Down move from the selected row, stepping over group lines,
and arrive as `Clicked`. A host needs no code for them, but its handling of
`Clicked` runs once per key press, so it should be as cheap as a selection.
The keys stop at the ends of the page, enter at the first or last visible
leaf when nothing on the page is selected, and step from the folded ancestor
band when the selected row is inside a collapsed group.

A right-click on a cell, or a long touch, arrives as `MenuRow` and
`MenuColumn`: the record row and the index into the `Columns` you passed, with
-1 for the "#" column. The grid does not select the row for it, so a host that
acts on the cell usually sets its selection too. Do not derive a cell's id to
read its response yourself: the scopes the grid draws under are its own and
change. A test that scripts a click takes the id from
`recordtable.CellHandle`.

## Two choices the grid cannot make for you

**`Refit` — when the columns should fit their content again.** The grid fits
once per column set, on the first frame with rows, and again while that fit
had only a few rows in view to measure. Set `Refit` on a frame
whose content is a new answer — play sets it on every new query result, so
the widths belong to the result on screen. Leave it off for a table that is
polled or appended to: there the content changes under the reader, and a
fit on each change moves the columns while they read. A width the user
dragged sits every fit out.

**`CellsKey` — whether unchanged cells may be replayed.** By default the grid
rebuilds its cells every frame, which is cheap for a few hundred rows on a
desktop. Where the cells show up in a profile — play's did, on a handheld
and under wasm — pass a `CellsKey`: a comparable value that changes whenever
anything the cells read changes that the grid cannot see itself. The grid
already accounts for the window, the selection, the sort and the columns;
the key must cover the rest — the record, the order, and everything a
`Cell` function reads (a display option, a background job's progress). A
key that misses one shows stale cells until something else moves. Leave it
nil unless you have measured a reason.

## Group the rows

A `GroupState` beside the `SortState` groups the rows
([ADR-0336](../adr/0336-recordtable-row-grouping-a-line-sequence-over-the-permutation.md)).
It is the host's, kept at one address like the other state, and set once:

```go
inst.groups.SetLevels([]recordtable.GroupLevel{
    {Arrow: 2},                                  // one group per distinct value, typed order
    {Segments: func(row int64) []recordtable.Key { // a path: one group per prefix
        return segmentsOf(rec, row)
    }},
})
cols[3].Agg = recordtable.AggSum                  // a built-in, merged upward
res := recordtable.Render(recordtable.Input{ /* as above */, Groups: &inst.groups })
inst.sort.Apply(res)
inst.groups.Apply(res)
```

What the grid then draws: a band per group with a chevron, the key and a
leaf count, inset by depth; the aggregates of the columns that declare one,
under their headers on the band's line; the leaves beneath, in the sort's
order within their group. The sort still sorts the leaves; the header of a
grouped column reverses that level's groups instead. A click on a band or
its chevron reports `GroupToggled`, and `Apply` folds the group; nothing is
applied by the grid itself, so a host that routes gestures reads the
`Result` as it does the sort's. Expansion is keyed by the group's key path,
so it survives a new record with the same keys; `Reveal(row)` opens a
row's ancestors and the grid scrolls to it once.

Three things to know. A level's `Key` is the one seam for bucketing (a
timestamp to its day): the grid never parses a value. The band's label
starts after the row-number column and is clipped at the first column that
aggregates, so put the aggregating columns to the right. And a level whose
key is a record row of another record —
the source row of a record you exploded — sets `KeyIsRow`: the band's click
then reports `GroupClicked` for the host to select, the chevron still
toggles, and `SelectedKeyRow` paints the selected band.

The cells cache folds the grouping in; a `CellsKey` need not name it.
The gallery's `recordtable` demo
(`demo/apps/widgets/egui2_hl_recordtable_demo.go`) is the worked example:
both level kinds, the host's controls, and a readout its scene asserts.

## When not to use Render

`Render` draws one grid row per record row, or a group line — exploding
nested entities into an Arrow record and grouping with `GroupState`
([`apps/play/play_table_attr.go`](../../apps/play/play_table_attr.go)) keeps a
multi-row-per-entity view on `Render`. A table that does not hold an Arrow
record at all, or whose row identity cannot map to record rows, can still share
the lower parts directly: `SortState` for a view permutation, `Chrome` for the
inset cells and headers, and `DragMinWidth` for the resize floor.

## See also

- The [recordtable package doc](../../public/thestack/imzero2/egui2/widgets/recordtable/doc.go)
  — the minimal call.
- [table-column-widths](./table-column-widths.md) — the resolver, its tiers,
  and resetting a width.
- [ADR-0151](../adr/0151-table-column-width-overrides.md) — why widths are
  Go's and how they are keyed.
- [ADR-0267](../adr/0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md)
  — the immediate-mode widget contract the grid follows.
