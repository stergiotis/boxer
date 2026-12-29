---
type: adr
status: accepted
date: 2026-08-06
reviewed-by: "p@stergiotis"
reviewed-date: 2026-08-27
---

# ADR-0172: a Chart panel for play — one contract, four marks

## Context

Every numeric picture `play` draws today comes from a panel that was built for
one *kind* of number:

- **Series** ([ADR-0163](./0163-play-timeseries-workbench.md)) — a value against
  a *time* axis. Its claim is typed: the first temporal column is x, every
  numeric column is a lane. A result whose x is a service name or a bucket index
  is rejected outright.
- **Distribution** ([ADR-0161](./0161-play-distribution-panel.md)) — the
  `series`/`n`/`ps`/`qs` quantile contract.
- **Projection** — a 2-D embedding scatter, fed by the UMAP lane.
- **Timeline** ([ADR-0043](./0043-imzero2-timeline-widget.md)) — events and
  spans, not magnitudes.

What is missing is the *plain* chart: a category against a count, a number
against a number, a two-key grid against a third value. That is the most
ordinary thing a `GROUP BY` produces, and the only way to read one in `play`
today is the Table tab.

The substrate arrived with [ADR-0149](./0149-implot-core-port-painter-lane.md):
`widgets/implot` ports `Bars`, `Line`, `Scatter` and `Heatmap` (with the
rect/texture routing of §SD5), `SetupAxisTicks` for a categorical axis,
`SetupAxisScale` for a log axis, and plot-space `Clicked()` readback. Nothing
new is needed below the panel — this ADR is a *binding*, not a widget.

## Design space (QOC)

| Question | Options | Criterion | Chosen |
| --- | --- | --- | --- |
| How is the result claimed? | typed detection · named columns · a `mark` column | ADR-0122 §SD1 — naming settles same-typed ambiguity | named, bare (`x`/`y`/`z`/`series`) |
| How are several series expressed? | wide (a column per series) · long (a `series` key) · both | both idioms reach a SQL result; neither converts in a line | both |
| And when there is no `x`? | reject · number the rows globally · number them inside each `series` | a result's row order is an order, and the alternative is a tab that refuses the commonest `SELECT` of all | numbered, restarting per `series` |
| Where does the mark come from? | chips · a `mark` column · inferred only | v1 wants no new contract surface | chips, seeded by type |
| Bars with several series | grouped · stacked · both | stacking has no base-aware bar in the port | grouped; stacking deferred |
| Heatmap cell geometry | ordinal keys · true numeric grid | a `GROUP BY x, y` result is a matrix, not a field | ordinal, said out loud |

## Decision

### SD1 — One contract, two readings, discriminated by `z`

The claim is **named columns**, bare, per the ADR-0122 §SD1 doctrine the Kanban
(`lane`+`title`), Distribution (`series`) and hierarchy (`value`) contracts
already follow. The presence of a numeric `z` switches which reading applies.
The grid reading requires `x`; the lanes reading numbers the rows when it is
absent (§SD2).

**Lanes** — no `z`:

| column | Arrow type | required | meaning |
| --- | --- | --- | --- |
| `x` | any | no — implied when absent | the abscissa key (see §SD2) |
| *any other numeric column* | Int8‥64, UInt8‥64, Float16/32/64 | ≥1 | one lane; **the column name is the legend label** |
| `series` | any | no | splits the rows into groups; stringified |

**Grid** — `z` present:

| column | Arrow type | required | meaning |
| --- | --- | --- | --- |
| `x` | any | yes | cell key along the columns |
| `y` | any | yes | cell key along the rows |
| `z` | numeric | yes | the cell value |

The names `x`, `y`, `z` and `series` are claimed *by name, not by type*: `series`
is never a lane even when it is numeric, and neither is `x`. In the lanes
reading a column named `y` is an ordinary lane — which is what makes the
degenerate `SELECT a AS x, b AS y` draw without ceremony.

Rejections are loud and name what *this* result carries, never a silent empty
plot:

- `z` present but not numeric, or a cell key absent → the grid reading is named
  and the fix is a cast or a rename. A missing grid key is **not** filled in by
  the row number the lanes reading uses: one cell key per row would put every
  row in a column of its own, which is a diagonal, not a grid.
- no numeric column at all → the lanes reading is named. With `x` present the
  message asks for a number *besides `x`*; without one it asks only for the
  number, because the abscissa is no longer the missing half and a reject that
  asked for both would be about the contract rather than about this query.
- in the grid reading, a repeated `(x, y)` pair → **the whole result is
  rejected**, naming the row and the duplicated cell, with `GROUP BY x, y` plus
  an aggregate as the fix. Last-wins would fabricate a matrix the query did not
  ask for.

A NULL value is not a rejection: it becomes NaN, and the port already emits one
polyline per NaN-free run (`render.go`), skips NaN markers, and skips NaN bars.
So a hole in a lane breaks the line rather than being interpolated across —
[ADR-0163](./0163-play-timeseries-workbench.md) §SD2's rule, inherited. A hole in
the grid is drawn in the colormap's `BadColor`, transparent by default, so the
plot's own grid lines show through it — a cell nothing filled must not read as
the low end of the ramp, which is a measurement.

> **Fixed en route, 2026-08-06.** That last sentence was not true when it was
> written. `colormap.Config.At` — the scalar path both of implot's heatmap
> routes take — did not share `Map`'s substitution of a non-number, so a NaN
> reached `paletteLerp` as a NaN palette position, where `int(NaN)` is
> `math.MinInt64` and the palette index panicked. **Any** sparse grid crashed
> the host, which the dense 24 × 7 tour scene could not reach. `At` now
> substitutes `BadColor` for NaN and ±Inf; out-of-range values still clamp to
> the palette endpoints there rather than substituting, because `At` is also
> the gradient sampler a legend walks and a treemap cell's fill, and the
> substitution colours default to transparent. `paletteLerp`'s low guard is now
> spelled `!(t > 0)` so a NaN lands on the first stop instead of indexing out
> of range — the same branch, identical for every non-NaN input.

### SD2 — The abscissa's type picks the axis; row order is the category order

- `x` **numeric** → a continuous axis on the raw values.
- `x` **temporal** (`TIMESTAMP`, `DATE32`, `DATE64`) → a continuous axis in
  `ScaleTime` (Unix seconds, UTC labels). Free from the port; the alternative
  would be stringifying a timestamp into a category, which sorts wrong.
- `x` **anything else** → a **categorical** axis: the distinct values in
  **first-appearance order** take positions 0, 1, 2, …, labelled through
  `SetupAxisTicks`.
- **no `x` at all** → an implicit continuous axis: the rows are **numbered
  1, 2, 3 … ascending in the order the query returned them**.

First-appearance order rather than a sort, because a string has no intrinsic
order and the query's `ORDER BY` is the only order it *does* have — sorting would
silently override the author. Past `chartMaxTickLabels` distinct values the
labels are dropped (they would overplot into an unreadable band) and the status
line says so.

**The implicit abscissa** is the same argument taken one step further: the row
order is an order the result *has*, and a panel that refuses to draw without a
column named `x` refuses `SELECT count() AS n … ORDER BY n DESC LIMIT 20` — a
ranking, whose picture is the curve of its values against their rank. Aliasing a
key `AS x` remains the way to get *labels*; the numbering is what happens when
there is nothing to label with. Three properties make it honest rather than
convenient:

- It is **1-based**, because Detail names the same row `row 1 / N`. The number
  on the axis is then the number a click leads to, and the alternative — the
  0-based index the panel's own internals and its duplicate-cell reject use —
  would have made the axis disagree with the pane the click opens.
- It is **said out loud**: the status line reads `x: the row number, in result
  order (implicit — the result has no \`x\`)`, and the axis title is `row` rather
  than a backticked column name, because there is no such column to go looking
  for in the result. An abscissa the panel invented must not read as one the
  query supplied.
- With a `series` column the numbering **restarts inside each group**, so the
  groups overlay on one abscissa the way they would on a real key. A single
  global counter would lay them end to end and draw the row order rather than
  the groups. The cost is an alignment nothing measured — row 3 of one group is
  drawn beside row 3 of another because they are both third — so the status line
  says *that* instead: `the row number inside each \`series\``. Rejecting the
  combination was the third option and is worse than either: `series` plus a
  value is a shape a `GROUP BY` produces without effort, and refusing it teaches
  nothing the disclosure does not.

The **grid** reading does not participate. Numbering the rows there would make
every row its own column — a diagonal matrix — so a missing `x` stays a reject
(§SD1), naming that reason rather than the generic contract.

Grid keys follow the same rule with one exception: **numeric and temporal keys
sort ascending**, because they *do* have an intrinsic order and a `GROUP BY x, y`
without an `ORDER BY` arrives shuffled. Either way the cells are **ordinal** —
equal width over the distinct keys, not placed at their numeric positions. A
heatmap built from a two-key `GROUP BY` is a matrix; drawing it as a field would
imply a spacing the result does not carry. The status line states the shape
(`24 × 7 cells over the distinct x and y`) so the reading is never inferred from
the picture alone.

### SD3 — Marks are chips, gated and seeded by the resolved types

| reading | chips offered | default |
| --- | --- | --- |
| lanes, `x` categorical | Bar · Line · Scatter | Bar |
| lanes, `x` continuous | Line · Bar · Scatter | Line |
| lanes, `x` implicit (§SD2) | Line · Bar · Scatter | Line |
| grid | Heatmap | Heatmap |

The implicit abscissa takes the continuous row rather than the categorical one,
which is a claim about what a numbered result *is*: with no key to label them,
what the rows show is the shape of an ordered sequence. Bars are one click away
and right for a short ranking; they are the wrong default for the hundred
thousand the row cap allows, where one bar per row is a filled rectangle.

Plus a `log y` **checkbox** (`log colour` in the grid reading), offered only when
every drawn value is strictly positive — a log axis over a zero is a picture of
nothing, and an absent affordance is cheaper to understand than a plot that
silently drops points.

The choice outlives the result it was made on, so it can survive into a result
the control is withdrawn from; the withdrawal then has to reach the *drawing*
too, or the reader gets the log axis without the checkbox that would undo it.
Every consumer therefore reads the choice **and** the offer together
(`ChartDriver.logActive`), which keeps the choice for a later result that can
carry it without asserting it over one that cannot.

The marks are chips because they are a mutually-exclusive set; the log scale is
a checkbox because it is an independent boolean. It shipped as a fourth chip and
was reported as *not toggling* — it did toggle, but a pressed-button state is
too weak a signal to read a boolean off, so the control looked inert while
working. The affordance now carries its own state.

**The auto-fit is padded** by `chartFitMargin` (5% of each axis's data span),
applied through `IncludeX`/`IncludeY` so a double-click refit and a legend
toggle still take the ordinary path. The port fits tight, as upstream does,
which puts the extreme sample exactly *on* the plot border — a scatter marker
there is drawn half outside and the tallest bar merges into the frame, which is
how it was reported. Two carve-outs, both about not asserting something the data
does not: a bar chart keeps its **baseline** (padding below would float the bars
and read as a truncated scale, so only the free end moves), and a log axis pads
**multiplicatively** (subtracting a linear margin from a log minimum walks
toward zero, which has no position on that axis).

The grid reading also carries a `colorscale` legend bound to the *same*
`colormap.Config` the heatmap colorizes through, which is that widget's
documented pairing. It takes its height out of the plot rather than adding it
below, so both readings occupy one vertical budget and the key never lands under
the leaf's fold — cells with no readable magnitude are a picture of nothing
either.

Line and Scatter stay available on a categorical axis. With the ticks labelled,
a line across categories is exactly as meaningful as the row order it follows,
and "line chart of the twelve months" is a chart people legitimately want.

The mark is panel-local state. A `mark` column that lets the SQL pin it is
attractive for the agentic surface [ADR-0161](./0161-play-distribution-panel.md)'s
dialogue named as the strategic goal, and is deferred (§SD6) rather than
guessed at.

### SD4 — Bars are grouped; stacking is deferred

With S series on a bar chart, each x slot of width W gives every series a bar of
width 0.8·W/S, series s centred at x + (s + ½)·(0.8W/S) − 0.4W. W is 1 on a
categorical axis and the smallest positive gap between distinct x values on a
continuous one.

Stacking is **not** in v1. `implot`'s `Bars` draws from y=0 with no base
parameter, so a stack must go through the custom-item lane — and that lane's
closures are invoked during `End`, after legend visibility is known, while the
*bases* would have to be computed at declaration time, before it. Hiding a middle
series would leave a gap under the ones above it. Fixing that means either a
base-aware bar item or hidden-state feedback in the port; both are widget work,
and neither should gate a chart panel (AGENTS.md — descope rather than gate).

### SD5 — The panel binds the active result; a click publishes the row cursor

`chartPanel` is a `PanelI` on `chMain` alone, an observer of the active result
like Table, Kanban and Distribution — no private lane, nothing to `Close`. The
fold is cached on `(executed, schema pointer)`, the Distribution panel's key.

Its rows **are** result rows, so a click publishes the ordinary `signalSelection`
row cursor and Detail follows it — unlike Network/Sankey/Treemap, whose marks are
path prefixes or vertices and which therefore publish a value instead. The
nearest point is taken in axis-normalised plot space (each axis divided by its
visible range) so "nearest" means nearest *on screen* at any zoom; in the grid
reading it is the cell under the click. Past a tolerance nothing is picked: a
click on empty space must not drag the whole dock's cursor to a far-off row.

The traffic runs both ways. Whatever row the shared cursor names is echoed as a
cross marker on the point that carries it, sharing the series' legend entry and
palette slot rather than adding one — so a row selected in the Table is findable
in the plot, not only the reverse.

**The grid answers to hover per CELL.** The port expresses the built-in legend
hover as a stroke-weight multiplier, and a heatmap has no stroke to thicken — it
is one legend entry standing for the whole grid, so hovering it has nothing to
single out, and it read as a dead affordance. The cell is the unit a reader is
actually pointing at, so it is what answers: the cell under the pointer is
outlined and annotated with both keys and the value. A cell no row filled says
`no row` rather than reporting one, the same distinction its transparent fill
makes. The outline is an anonymous `Custom` item — no legend row, no palette
slot, and no contribution to auto-fit, so a hover cannot move the axes.

> **Driver gap closed en route.** No hover affordance in *any* imzero2 app was
> reachable from an ADR-0154 trace: the carrier client had `MoveMouse` but the
> trace vocabulary never exposed it, so a scene could click a painter-lane
> target by coordinate and never point at one. A `hover` verb now wires it
> through (`carrierclient/trace.go`), which is what makes this capturable — and
> is why the heatmap shipped with no hover affordance at all.

Registration: tab `chart`, DockID 25, body zone, `Lazy` (a plot is a heavy body),
`ShapeContract: true` (its rejection is worth the dock strip's `×` mark),
`Writes: [signalSelection]`.

**The plot box is sized from the pane's HEIGHT as well as its width.** A fixed
height is what the Distribution and Series tabs use, and it is wrong: implot
draws the x tick labels along the *bottom* of the box, so a box taller than its
pane loses them, and the part of the y range below the clip reads as missing
data rather than as a cropped view. In an applet window — ~900×660, and not
resizable out of — a 380pt box in a ~255pt pane made a top-N ranking look like
it had dropped two thirds of its bars and raised its baseline off zero. The
surrounding `ScrollArea` does not rescue it either: implot captures the wheel
while the pointer is over the plot (ADR-0140), so the labels cannot be scrolled
to without first moving the pointer off the chart. The floor is set far below
anything comfortable rather than at it, because a floor placed where a plot
stops being *readable* would itself overshoot a small pane and re-clip the
labels this sizing exists to keep.

**The floor is the widget's own minimum, not a round number.** Giving the
Distribution and Series tabs this same treatment (ADR-0161, ADR-0163) turned up
a second way to lose these labels, pulling the opposite way: implot's gutters
come out of the box height rather than from space outside it, so a box *shorter*
than gutters-plus-minimum-area leaves the layout taller than its canvas, and
what the canvas clips is the bottom gutter — the tick labels again. This panel's
original 80 was chosen as "far below comfortable" without knowing where that
bound sat, and cleared it by luck. `implot.MinBoxHeight` reports it (76pt for a
both-axes-labelled plot), and all three tabs now floor at it.

### SD6 — Deferred, deliberately

Stacked bars (§SD4) · a `mark` column (§SD3) · error bars and a second value
channel · reader-chosen colormap palettes (v1 pins Viridis) · the Series tab's
envelope decimator, in place of which the caps of §SD1 truncate and *count* ·
faceting into `implot` Subplots · a `chart(...)` macro in the
[ADR-0161](./0161-play-distribution-panel.md) `descriptiveStatistics` mould.

## Surfaces — Tier 1

| Surface | Change |
| --- | --- |
| SQL result contract | new: any numeric column (+ optional `x`, optional `series`), or `x`/`y`/`z` |
| Dock tab | new `chart` / DockID 25 / "Chart", body zone |
| Env | `BOXER_PLAY_FOCUS_CHART` (derived from the tab def; `doc/env-vars.md` regenerates) |
| Signals | writes `selection` (+ the dispatcher's `selection_node` / `selection_id`) |
| Go API | `NewChartDriver(ids)`, `PlayApp.chartDriver` — the sibling drivers' shape |

No existing surface changes; no column name in the new contract collides with a
claimed one (`series` is shared with ADR-0161 by *name* only — that contract also
requires `n`/`ps`/`qs`, so no result satisfies both by accident).

## Alternatives

- **Extend the Series tab to a non-temporal x.** Rejected: its typed claim is
  load-bearing (§SD1 there), and widening it to "the first column, whatever it
  is" reintroduces exactly the same-typed ambiguity the typed claim avoids.
- **A `chart_*` prefix** (the Timeline's `_tl_*` style). Rejected in dialogue:
  six characters of ceremony on the most ordinary query shape in the app, to
  prevent an "accidental" claim that — for a result which really does carry x and
  y — draws the right picture anyway.
- **Wide-only or long-only.** Rejected: a `GROUP BY k` with several aggregates is
  natively wide, a `GROUP BY k, g` natively long, and forcing either through a
  pivot is work the panel can simply not require.
- **Inferring the mark with no chips.** Rejected: bar-vs-line over the same
  columns is a reader's judgement about what the numbers *mean*, not a fact about
  their types.

## Consequences

### Positive

- The commonest `GROUP BY` result becomes a picture with one alias, and the same
  query drives Table and Chart without restructuring.
- Nothing new below the panel: every mark, the categorical ticks, the log scale
  and the click readback are existing, demo-covered `implot` surface.
- The contract is small enough to state in the reject message itself, which is
  how the other shape-contract panels teach theirs.

### Negative

- The claim is now **wide**: with `x` optional, every result carrying a number
  satisfies the lanes reading, which is most of them. A `system.tables` listing
  charts its byte counts against nothing in particular. This is the price of
  §SD2's numbering and it is not a small one — the schema-level reject, which
  was the commonest thing the tab said, is now reachable only by a result with
  no number in it at all. Mitigated by the tab being one of many, by its mark
  being informative rather than modal, and by the status line disclosing an
  invented abscissa; **not** mitigated by anything that would make it narrower.
- `x` and `y` are common column names, so results that never meant to be charted
  claim the tab under a reading they did not intend.
- Caps truncate rather than decimate, so a very large result is drawn partially
  and *counted*, where the Series tab would have drawn an envelope of all of it.
- No stacked bars, which is the second thing a reader asks a bar chart for.
- The grid reading rejects the whole result on a duplicated cell — strict, and
  deliberately so, but it will surprise someone whose `GROUP BY` was incomplete.

### Neutral

- A temporal `x` makes Chart and Series both claim the same result. That is a
  feature (two readings of one shape) and costs nothing: the claims are
  independent and neither tab is modal.
- The mark and the log toggle are session state, not persisted with the layout.

## Migration — Tier 1

None. The panel is additive: a new tab, a new driver field, and four roster pins
(`play_tabs_test.go` ×2, `play_panes_menu_test.go`, `play_tab_marks_test.go`)
that enumerate the built-in tabs and must grow with it. No existing query,
layout or contract changes meaning. DockID 25 is unused, so a persisted dock
layout from an older build opens unchanged and gains the tab.

§SD2's implicit abscissa is additive over the panel's own first cut in the same
direction: a result the tab used to refuse now draws, and none that drew before
draws differently — the numbering applies only where there was no `x` to project.
The one thing it does change is a *reason* recorded elsewhere. `sqlapplet`'s
`autoOffResultTabIDs` (ADR-0132) keeps Chart off the auto-shown set because "no
corpus query produces a column literally named `x` by accident"; that premise is
gone, and the conclusion is only stronger — an applet whose result carries any
number would otherwise gain a chart tab it never asked for.

## Verification plan — Tier 1

Unit (pure, no Arrow, no rendering where possible):

1. `resolveChartColumns` over a schema table — lanes accepted, grid accepted,
   every reject message reached, `series`/`x` never becoming lanes. Including
   §SD2's asymmetry: a missing `x` is accepted in the lanes reading and refused
   in the grid one, each with its own message.
2. Category interning: first-appearance order, positions dense from 0, tick
   labels dropped past the cap. And the implicit abscissa: 1-based, in row
   order, restarting inside each `series` group over interleaved rows, with the
   status line naming it as the panel's rather than the query's.
3. Grid keys: numeric ascending, string first-appearance, row 0 = the top =
   the last y key, holes NaN.
4. Duplicate-cell rejection names the row and the cell.
5. Grouped-bar geometry: S bars fit inside 0.8·W, centred on the slot, and the
   ordering is stable in series order.
6. Nearest-point selection under axis normalisation picks the on-screen nearest,
   not the raw-distance nearest, on an anisotropic range.
7. Fold caching: same `(executed, schema)` does not re-fold; either moving does.

Live, through the ADR-0154 headless carrier — no compositor, so it runs where
the tour does. Six scenes were added to the play tour (`apps/play/scenes`)
(`08_chart_bars`, `_series`, `_heatmap`, `_numeric`, `_reject`, `_duplicate`),
nine captures in all, which is also what keeps the panel in the gallery as it
changes:

8. **Done 2026-08-06.** `08_chart_bars` — the wide idiom over a
   `LowCardinality(String)` key: two lanes labelled by their own column names,
   grouped bars inside each category slot, the categorical axis labelled in row
   order, and the status line reporting `2 series · 24 points · x: \`x\`
   (12 categories, in row order)`. Its trace then clicks the **Line** chip and
   re-captures, which exercises §SD3's chip state on the same claim.
9. **Done 2026-08-06.** `08_chart_series` — the long idiom: three groups off a
   `series` column, each its own legend entry, over a `DateTime64` x that takes
   `ScaleTime` and labels UTC. Detail followed the cursor into the row, showing
   `x`, `series` and `y`.
10. **Done 2026-08-06.** `08_chart_heatmap` — a 24 × 7 grid with numeric keys
    ascending, key index 0 at the BOTTOM, the colorscale legend reading
    `0 … 6000`, and the ordinal-cells caveat in the status line. Detail resolved
    a cell to its result row.
11. **Done 2026-08-06.** `08_chart_numeric` — the continuous axis the two above
    cannot show: bar slots from the smallest gap, a real hole on the axis where
    a band is missing, and two `NULL`s ending a lane rather than dropping it to
    zero, counted in the status line as `2 nulls (the line breaks; nothing is
    interpolated)`. Its trace then clicks **Scatter** and **log y**, each one
    capture apart, which is where §SD3's remaining two chips are evidenced —
    the log axis over lanes spanning two orders of magnitude being the case it
    exists for.
12. **Done 2026-08-06; scene re-cut when §SD2 landed.** The two reject TIERS,
    deliberately as separate scenes because they behave differently.
    `08_chart_reject` is schema-level: a result with **no number in it at all**,
    so the panel never claims, the pane draws the contract plus the result's own
    columns back, and the dock strip carries the **`Chart -`** shape mark. It
    used to be "numbers but no `x`", which is the shape §SD2 now numbers and
    draws — the scene had to move to keep showing a reject, and that move is
    itself the measure of how much wider the claim got. `08_chart_duplicate` is
    data-level: an incomplete `GROUP BY`
    repeating every cell, where the panel DOES claim on the schema and then
    refuses the whole result in-pane — naming the row, the cell and the
    `GROUP BY x, y` that fixes it — with **no** strip mark, because the shape
    was never the problem.
13. **Done 2026-08-06, after the crash above.** `08_chart_heatmap_sparse` — 40
    of 112 cells with no row, held as holes and counted in the status line.
    This is the shape the dense grid scene could not reach and that no unit
    test covered until `TestChartGridHolesAreColourable`, which is why the
    panic reached a user rather than the tour. A capture of it is now a
    regression as much as a feature.
14. **Done 2026-08-06, from three use reports.** The padded auto-fit is visible
    in `08_chart_numeric` and its two chip captures — every extreme sample now
    sits inside the frame, including the log axis's minimum at y = 1, and the
    bar baseline stays welded to the axis. The log control appears as a
    checkbox, unchecked then checked, in the same pair. `08_chart_heatmap_sparse`
    gained two hover captures: a filled cell reading
    `x = 12 · y = 5 · z = 12` and a hole reading `x = 13 · y = 4 · no row`.
15. **Done 2026-08-06.** `08_chart_small_pane` pins a 900×640 window through
    `BOXER_PLAY_WINDOW_SIZE` and charts a top-N ranking, which is the pair of
    conditions the bug needed: a pane shorter than the box, and data whose
    values never approach zero. The rest of the tour runs at 1920×1200 where a
    fixed-height box always fits, so the whole class was invisible to it —
    every scene is a picture of a *roomy* pane unless one is written otherwise.
16. Still open: the log control's *negative* case (absent when a non-positive
    value is present), a click landing outside the selection tolerance, the
    caps (row truncation, series cap, the 40k-cell reject), and tick labels
    crowding when many long categories share a narrow pane — the cap is a
    count (40) where the constraint is really width.
17. **Done 2026-08-15, from a use report.** The log control was driven **off**
    as well as on, which no scene had done: item 11 above clicks `log y` once
    and captures, and one click only ever exercises the direction that works.
    Unchecking it put the checkbox back and left the plot logarithmic. The
    checkbox was innocent — the port held the axis scale in a plot's *retained*
    state with `SetupAxisScale` its only writer, so the last frame that asked
    for log stood for every frame after it. Scale is per-frame Setup state and
    now resets each `Begin`, which fixes the same latent trap for a temporal
    `x`: one time-typed result would otherwise have kept formatting every later
    numeric one as dates, in this panel and any other caller. `08_chart_numeric`
    now clicks the control a second time and captures `08_chart_logy_off`, so
    the direction that was never driven is a scene rather than a one-off.

    The panel's own half of it — a log axis surviving into a result whose
    values reach zero, where there is no control on screen to undo it — is the
    `logActive` gate above; it is unit-tested rather than driven, the scene for
    it being item 16's still-open negative case.
18. **Done 2026-08-06.** `08_chart_rownumber` — §SD2's implicit abscissa on the
    shape that motivated it: a 30-row `GROUP BY` ranked by its own aggregate,
    drawn as the curve of its values against their rank, axis titled `row` and
    the status line reading `x: the row number, in result order (implicit — the
    result has no \`x\`)`. Detail followed the cursor to `row 1 / 30`, which is
    the point at x = 1 — the 1-based numbering agreeing with the pane a click
    opens is the whole of that decision, and it is visible in the pair. Its
    trace then clicks **Bar** and re-captures, the reading a short ranking
    usually wants and the reason the chips stay offered on an invented axis.
19. **Done 2026-08-06.** `08_chart_rownumber_series` — the same rule with a
    `series` column: two interleaved runs of unequal length, numbered 1‥6 and
    1‥4 inside their own groups, overlaid rather than laid end to end, with the
    shorter run ENDING rather than being padded. Axis `row in series`, status
    line `x: the row number inside each \`series\``.
20. **Re-driven 2026-08-06.** `08_chart_bars` and `08_chart_heatmap` as controls
    on the paths §SD2 restructured — the categorical status line and the 24 × 7
    grid are unchanged, which is what says the optional `x` cost the explicit
    one nothing.

## Status

Accepted 2026-08-27. M0 is the whole panel as described — there is no useful smaller cut,
the contract being what makes it useful at all. Implemented and driven
2026-08-06 ahead of review, per the verification items above.

## Updates

### 2026-12-07 — stacked bars, and a cell's `chart_opts` names the mark

§SD4 deferred stacking because `Bars` had no base and hiding a middle series
would leave a gap. implot's `BarGroups` now carries a per-bar base and
restacks the visible series itself (`BarGroupsStacked`), so both reasons are
gone. A fifth mark, **Stacked**, is offered after Bar once the lanes reading
has two or more series. It draws one bar per distinct `x`, 0.8 of the slot
wide (the slot of §SD4), with the series on it in legend order: positive
values upward from zero and negative ones downward, each sign on its own
stack, as upstream does. A `NULL` draws no segment and does not move the
stack, and two values of one series at the same `x` add up.

- **Fit:** the baseline carve-out of §SD3 covers Stacked as it covers Bar,
  over the stack ends instead of the single values.
- **Log axis:** a stack has none. Its segments are differences between sums,
  which a log axis does not preserve, so the `log y` checkbox is withdrawn
  under Stacked and `logActive` is false there. The reader's choice is kept
  for the other marks.
- **Selection:** the hit test and the selection echo use the top of each
  point's segment with every series shown. A series hidden in the legend
  restacks the drawing but not the hit test.

§SD3 deferred a `mark` column. A presentation cell of a sealed notebook
(ADR-0371) has no reader to pick a chip before it is read, so the chart
takes an optional settings member, `chart_opts`, as graphview takes
`graph_opts` (ADR-0231 §SD5): its first row's `mark` (`bar`, `stacked`,
`line`, `scatter`) is the default in place of the one the types seed. The
reader's pick still wins. A name that is no mark, or a mark the result does
not offer, leaves the default and is said on the status line. Play's Chart
tab reads a `chart_opts` CTE of the buffer the same way, on its own lane as
the Series tab runs `scores`, so a settings row that changes does not rerun
the chart's result. `set_chart_options` and `get_chart` know `stacked`.

**Orientation.** `chart_opts.orientation` (`vertical`, the default, or
`horizontal`) lays the two bar marks on their side: the `x` values down the
left, the values along the bottom, through `BarsH` and
`BarGroupsHorizontal`. A categorical `x` lists its first category at the
top, as a list reads; a numeric or time `x` keeps rising upward. Line and
Scatter keep `x` along the bottom whatever is asked, and the status line
says so when `chart_opts` asked. The reader changes it with a `horizontal`
box shown under the bar marks, and an agent with `set_chart_options`'
`horizontal`; either outranks `chart_opts`, as the mark's pick does.
`get_chart` reports what is asked (`horizontal`) apart from what is drawn
(`horizontal_drawn`), as it does for the log axis.

**Refit.** The axes refit when the plot's shape changes: stacked or not,
upright or on its side. Fitted to the old shape, the ranges no longer hold
the bars (a stack is taller than its segments, and the axes trade places).
Switching among Bar, Line and Scatter keeps the reader's zoom.

### 2026-12-08 — point labels, `chart_opts.log`, the Range mark, and step lines

A report that plots one point per thing (a model against its cost, say)
needs the points named: an unnamed dot can only be told apart by clicking
it in play, and a notebook cell has no Detail to show the row.

- **`label`.** A third claimed column of the lanes reading, beside `x`
  and `series`, never a lane, whatever its type. Under Line, Scatter and Range
  each point's label is drawn beside it, right of it or else left of it,
  inside the plot area. Labels are placed in the result's row order across
  every lane, so the query decides which labels win by its `ORDER BY`, and
  one that would overlap a label placed before it is left out. Every
  labelled point in the plot area also carries a hover region (implot's
  `Custom` hit regions) that names it and reads its `x`, as its axis shows
  it, and its value; that is where a label left out is found. A series
  hidden from the legend draws neither. The hover text and the label
  widths are built once per fold; past 2,000 labelled points no label is
  drawn and the status line says so, since the labels could not be read
  and the hover regions would cost every frame. Bars draw no labels:
  their category is already the axis tick.
- **`chart_opts.log`.** `true` (also `1`, `y`) starts the value axis, or a
  heatmap's colour, on a log scale; `false` (`0`, `none`) starts it linear.
  The reader's box and `set_chart_options`' `log` outrank it from their
  first use, as they do for `mark` and `orientation`; a result with a value
  at or below zero still offers no log axis, and the status line says so.
  `get_chart`'s `log` reports what is asked, the setting included; the
  ops-catalog digest of the Chart resource holds only the reader's own
  pick, so a query's setting is not recorded as a change the person
  made.
- **`lo`, `hi` and the Range mark.** A ranking of repeated runs reads as
  a value with its spread: each run's mean as a dot on a whisker from its
  lowest run to its highest. `lo` and `hi` are claimed columns of the
  lanes reading, never lanes, and come together; one alone, or one that is
  not numeric, rejects the result with the reason, as a `z` that cannot be
  a cell value does, and so does a result whose only numbers are `lo` and
  `hi`, which leaves them no value to bound. With both, the chart offers
  Range, first and so the default. Each lane draws, for every row with a
  value and both bounds, a whisker from the smaller bound to the larger in
  the series' color (implot's error bars, colored through the new
  `Plot.SeriesColor`, which takes a label's palette slot ahead of its
  first item), and every value as a dot over it. A value without both
  bounds, a run measured once, keeps its dot; a value outside its bounds
  stays apart from its whisker rather than stretching it; a `lo` above its
  `hi` is drawn the right way round and counted in the status line. The
  bounds widen the fit and, at or below zero, withdraw the log axis under
  Range only; the other marks do not draw them. Range has an orientation,
  as Bar and Stacked do, so a ranking can run down the left, with each
  category given a row of its own so every tick label is drawn; a label
  then sits raised above its point, clear of the whisker. Hovering a point
  reads its value and its bounds where it has them, up to the 2,000 points
  the label hovers are capped at. Range does not dodge: two series with a
  value at the same `x` draw over each other, so a ranking puts each row's
  value in one series.
- **`chart_opts.step`.** A best-so-far over time — the highest score
  reached by each date — is a step line beside the points it is the best
  of, and the mark applies to every series alike. `step` names, as one
  string separated by commas as `cell_opts.heat` does, the series drawn
  as step lines: a series' column, or its legend label where a `series`
  column splits the rows. Under Line and Scatter each named series is
  drawn with implot's stairs, step-after: its points with a value, sorted
  by `x`, each held until the next, a `NULL` holding the value before it,
  and the last value carried on to the chart's last `x`, so a running best
  reaches the end of the result. The line is built on first use once per
  fold. Its points repeat values held from other rows, so they draw no
  label or hover, the selection echo prefers another series' point, and
  the labels of the other points sit raised above them, clear of the step
  through a point that sets a new level. The bar and range marks draw the
  named series as they draw the rest, and the status line says so; a name
  no series carries is reported there too. `get_chart` lists the series
  drawn as steps; the reader has no control for them, so the digest is
  unchanged.
- **A log axis refits.** The chart's shape, a change of which refits the
  axes, now includes a log value axis: a range fitted on a linear axis
  reaches toward zero on a log one. A `chart_opts.log` that arrives a
  frame after the result it sets, as the settings lane does, otherwise
  left the axis fitted down to a thousandth of the smallest value. Its
  margin is now the linear margin's share of the span in decades, where a
  flat five per cent of the value left the extreme points, and their
  labels, on the border of an axis spanning several decades.

### 2026-12-09 — axis titles and point tips

A report read away from its query needs the axes named and a point's hover
to say what the point is. The x axis was titled after its column, always
`x`, and the value axis only when there was one lane; a hover read one
line of `label · x = … · lane = …`.

- **`chart_opts.x_title` and `chart_opts.y_title`.** Strings that replace
  the titles taken from the columns: the x axis (a heatmap's column key)
  and the value axis (a heatmap's row key). They name the data's axes, so
  a horizontal chart draws `x_title` down the left. Empty keeps the
  column's title. They are the query's alone; the reader has no control
  for them, and `get_chart` still reads the columns' names.
- **`tip`.** A claimed column of the lanes reading, beside `label`, never
  a lane, whatever its type. Its text is added to the point's hover; a
  point with a tip and no label gets a hover too, so a chart can carry the
  facts a reader asks of a point without drawing a name beside every one.
- **The hover reads one fact a line** under the label, its title: the
  `x` under the x axis's title, the value under the lane's label (the y axis's title in a
  chart of one lane), the range, and the tip. The texts are built once
  per fold and again when the titles change, since `chart_opts` arrives on
  its own lane, often after the fold.

Deferred: a mark for a change between two values (an arrow from one to
the other). It is drawable from the lanes reading with two value columns,
but has no contract yet; until then a report shows the change in a
table.

### 2026-12-10 — labels move to free space on a leader line

The placement of 2026-12-08, right of the point or else left of it, left
most labels of a cluster out and tested only against other labels, so a
label could sit on another point's mark.

Labels now go through implot's point labels (ADR-0149, update of
2026-12-10). A label is drawn beside its point where there is room, and
otherwise in free space near it, joined to the point by a leader line; it
stays off every point's mark, off the legend, and off a drawn line while a
place near the point allows. One with no room within reach is still left
out, and its point's hover still names it. Row order remains the priority
among labels placed afresh; a label already on screen keeps its place
while the chart is panned or zoomed, ahead of a row that comes before it.
The hover regions, the 2,000-point bound and the rule that a hidden series
and a step lane draw none are as they were.

### 2026-12-12 — the status line says how many labels have no room

A scatter with a few labels missing read as a scatter with every point
named. implot now gives a label that was left out a second turn
([ADR-0149](./0149-implot-core-port-painter-lane.md), update of
2026-12-12), which names every point in the charts that had room for it;
where the plot is too crowded for that, the status line says so — `no room
for 3 of the labels (hover a point to read its name, or zoom in)` — from
the count the plot reports. Consequently `ORDER BY` decides which label has
the first choice of place, and no longer alone which is left out.

### 2026-12-13 — a line chart names its lines where they end

Under the Line mark the series are named at their lines' ends, in a gutter
right of the plot, in place of the legend
([ADR-0149](./0149-implot-core-port-painter-lane.md), update of 2026-12-13
(2)). A click on a name hides or shows its series as a click on a legend
row did. A chart with more lines than rows for names keeps its legend, and
so does every other mark.

The fit margin is not applied at the far end of the position axis under
this mark: the lines run to the plot's edge, where their names are, and a
margin there put a gap between every line and its name. The near end and
the value axis keep their margins. The fitted range is not refitted when
the mark changes, so a chart switched to Line from another mark keeps the
margin it was fitted with until it is fitted again.

### 2026-12-13 — the names carry the value each line ends at

Each name is followed by the value where its line is last seen
([ADR-0149](./0149-implot-core-port-painter-lane.md), update of 2026-12-13
(5)), in a column, so the lines' ends can be compared as numbers. A line
whose values stop early is named beside its last point where the name fits
clear of the other lines, with its value after it. The panel has no switch
for either.

### 2026-12-20 — static export mode, log x, bounds, legends and categorical grid order

- **Static export mode:** When `notebookview.Exporting()` is true, the chart
  and kanban panels omit the interactive mark/scale toolbar and routine
  diagnostic status text, printing only user-facing warnings (such as omitted
  point labels or row truncation).
- **`chart_opts` extensions:** `log` now accepts `'x'` and `'xy'` in addition
  to `'y'`/`'true'` and `'none'`/`'false'`; optional `x_min`, `x_max`, `y_min`,
  `y_max`, `z_min`, `z_max` anchor axis and colormap bounds; `legend` selects
  `'auto'`, `'inside'`, `'below'`, `'right'`, or `'none'`; `y_int` restricts
  linear value ticks to whole numbers; and `step` accepts `lane=source` entries
  so a step overlay shares another series' palette slot.
- **Legend defaults and heatmaps:** Heatmaps call `NoLegend()` (relying on the
  colorbar below), expand `plotHeight()` per row so labels are not thinned,
  and lay categorical `y` keys out top-down in query order to match horizontal
  bars and tables. Single-series bar/line charts with a `y_title` suppress
  their redundant legend, and multi-series horizontal bars default to
  `LegendBelow` so legends do not cover bar ends.

### 2026-12-28 — ringed points, fixed series colors, inert pictures

- **Points.** A scatter of up to 500 points draws them larger, each with a
  ring in the background's color and over the chart's lines, so that points
  that overlap or lie on a step line can be told apart. A denser one keeps
  the small plain dot. The labels keep clear of the visible dot, not the ring.
- **`chart_opts.colors`.** Palette colors go to series in declaration order,
  so "best so far" had one color in one chart and another in the next.
  `colors` names series and palette colors (`frontier=3, best so far=3`),
  counted from 1; the others take the colors left. Colors by number and not
  by name or hex value, so that a chart stays within the palette of
  [ADR-0156](./0156-qualitative-palette-dark-surface.md). It takes precedence over the source of a
  `step` entry.
- **Static export.** The chart, series and dist plots take no input in an
  export: their legend no longer offers a click that a file cannot follow.
  They also use the page's full width.

*Caveat.* A chart's plot is still at most 380 points high, whatever
`cell_opts.height` asks for, which limits the room for labels.

## References

### Related ADRs

- [ADR-0149](./0149-implot-core-port-painter-lane.md) — the implot port this binds.
- [ADR-0122](./0122-play-kanban-panel.md) §SD1 — the named-columns doctrine.
- [ADR-0163](./0163-play-timeseries-workbench.md) — the temporal sibling, and the
  no-fabrication rule inherited here.
- [ADR-0161](./0161-play-distribution-panel.md) — the panel shape (chips, fold
  cache, loud data-level reject) this one follows.
- [ADR-0097](./0097-play-reactive-query-graph.md) — the tab registry and channel
  dispatch.
