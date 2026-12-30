---
type: adr
status: accepted
date: 2026-08-02
reviewed-by: "p@stergiotis"
reviewed-date: 2026-08-02
---

# ADR-0161: a Distribution panel for play — result contract + `descriptiveStatistics` macro

## Context

play renders results as table, board, map, and flow — but not as a
distribution; the only distribution machinery in the tree is in-process
(`distsummary` over a caller-owned t-digest). The
[background survey](../adr-background-work/play-distribution-panel-survey.md)
carries the analysis, measurements, and literature; its design dialogue
(2026-08-02) settled the framing: play is one substrate serving three roles —
feature foundry, human-on-the-loop viewer, agentic surface — and
**comparison, not portraiture, is the primary view**.

Three verified facts enable a thin cut:

- The widget stack needs no raw data and no t-digest: `ecdf.RenderGrid`
  takes `(xs, fnAt, n)`; `letterval.Levels` takes any `QuantileOracle`;
  a quantile grid plus a count feeds everything, bands calibrated at true n.
- ClickHouse returns that grid in one aggregate call (`quantiles*` →
  `Array(Float64)`); play's Arrow path already folds `Array` columns.
- grammar1 parses `descriptiveStatistics(a, b)` today, and the pass
  pipeline already hosts statement-level rewrites (`CanonicalizeFull` @ 50)
  and registered macro expansion (`LW_ID_*`, ADR-0106 §SD5).

This ADR decides three things and nothing else: the **result-shape
contract**, the **macro** that emits it, and the **panel** that renders it.
The adjacent tracks (time-uniform bands, conformal readout, lineup protocol,
agent surface) are not gated here.

## Design space (QOC)

**Q1 — how a user asks.** Table-function spelling: killed — new FROM grammar
surface, no prior art. Panel-authored follow-up queries: killed — ADR-0141's
single dispatch seam and ADR-0122 §SD1's no-guessing rule. **Chosen:
contract first, macro as sugar over it** — the panel cannot tell macro
output from hand-written SQL, which is what makes the contract the real
interface.

**Q2 — what crosses the wire.** Long form `(series, p, q)`: killed — scalar
stats need a second shape, and the Table fallback is noise. Private-lane
CTEs (the Sankey style): killed — the summary *is* the user's result, not an
auxiliary structure. **Chosen: wide form**, one row per series with
`Array(Float64)` grid columns — what `quantiles*` natively returns.

**Q3 — default estimator.** `exact`: killed as default — O(n) state per
group. `gk`: formally best (rank error composes with F-space bands) but its
`accuracy`→ε mapping is unverified — opt-in until pinned. `dd`: value-space
error, orthogonal to the bands — opt-in. Plain `quantile()`: excluded —
documented nondeterminism, no error model. **Chosen: `tdigest` default**,
estimator always named in the result.

**Q4 — how comparison enters v1.** SQL baseline marker: killed for v1 — a
baseline is a choice the macro cannot know; the column is an additive later
extension. Two-group `ks_*` columns: killed — a pair statistic has no honest
home in per-series rows and changes shape with group count. **Chosen:
panel-side baseline selection**; everything comparison-shaped in v1 derives
from the grids alone.

## Decision

### §SD1 — the result-shape contract

A body-zone tab claims the active main-channel result when the required
columns are present and valid — named columns rather than detection
(ADR-0122). Names are bare; validation makes accidental claims implausible.

| Column | Type | Required | Meaning |
| --- | --- | --- | --- |
| `series` | String | yes | display label; one row per series |
| `n` | UInt64 | yes | non-null count behind the quantiles — the band-calibration n |
| `ps` | Array(Float64) | yes | probability grid, strictly ascending, each in (0, 1) |
| `qs` | Array(Float64) | yes | `Q(p)` per grid point, non-decreasing, `len(qs) == len(ps)` |
| `n_null` | UInt64 | no | NULL-row count |
| `x_min`, `x_max` | Float64 | no | exact extremes |
| `mean`, `sd`, `skew`, `kurt` | Float64 | no | sample moments; shown with n, never alone |
| `hist_lo`, `hist_hi`, `hist_w` | Array(Float64) | no | histogram triplet — all three or none, equal lengths |
| `estimator` | String | no | provenance token (`tdigest`, `exact-hf7`, `gk:1000`, …); absent ⇒ unlabelled-approximate |

Violations (grid not ascending or out of range, length mismatch, non-monotone
`qs`, partial histogram triplet) reject loudly with the reason — never a
silently empty plot. `series_baseline` (UInt8) is reserved, unconsumed in v1.

### §SD2 — the probability grid

The macro emits one fixed grid; the panel decides post-hoc what is
trustworthy (resolving "the macro cannot know n" without a second round
trip): dyadic ladder `2^-k`, `1−2^-k` for k = 1…16 (what `letterval`
consumes) ∪ uniform `j/64` ∪ tails `10^-3`, `10^-4` and mirrors — **87
levels**, exported as a generated constant. The panel clamps letter-value
depth via `letterval.RecommendedDepth(n)`. The contract accepts any valid
grid; this one is the macro's choice, not the panel's demand.

### §SD3 — the macro

```sql
SELECT descriptiveStatistics(['exact' | 'gk' | 'dd' | 'tdigest',] col1 [, col2 …])
FROM …  [WHERE …]  [GROUP BY k1 [, k2 …]]
```

- Canonical name `descriptiveStatistics`, matched case-insensitively. The
  optional first string literal selects the estimator (default `tdigest`).
- **Sole-select-item rule**: mixing with other select expressions is a loud
  pass error — a merged output shape does not exist. Misuse errors at
  expansion time; a malformed macro never reaches the server (LW_ID
  precedent).
- Expansion: one `UNION ALL` branch per argument column over the original
  FROM/WHERE/GROUP BY, emitting §SD1 columns. `series` = argument text with
  GROUP BY key values folded via `toString` (NULL → placeholder); typed
  keys are deliberately not carried. `n` = `count(col)` (non-null — the
  honest calibration count); `n_null` = `count() − count(col)`; moments via
  `stddevSamp`/`skewSamp`/`kurtSamp`; `qs` from the chosen `quantiles*`
  family over the §SD2 grid. SETTINGS/parameters preserved; output not
  re-canonicalised (existing macro-family consequence).
- No histogram emission in v1 — `hist_*` stays contract-only until M2;
  hand SQL can ship it earlier.

### §SD4 — code home and pass registration

New package `public/analytics/stats/distsql`: grid constant + generator,
contract-name constants, claim validator, `QuantileOracle` adapter over
`(ps, qs, n)`, and the expansion pass. The statistics domain stays beside
`letterval`/`ecdfbands`; play imports it, not the reverse. The pass
registers in the keelson passreg defaults beside `ExpandLwIdMacros`
(`StagePreExecute`, after `CanonicalizeFull` @ 50), declares Idempotent,
is corpus-checked via `AssertProperties`; the play ordering pin
(`TestRegisterPassesOrdering`) grows one entry.

### §SD5 — the panel

`TabSpec{id: "dist", title: "Distribution", body zone, lazy,
shapeContract, writes: [selection]}`. Tabs stay independent — claiming
never affects Table. A series click writes the ordinary row cursor (this is
a main-result panel; the Sankey/ADR-0159 selection lesson in reverse).

Sub-views over implot, one claim, comparison-first:

- **ECDF** — all series via `RenderGrid(qs, ps, n)`, ADR-0156 palette;
  bands on all series when ≤ 3, otherwise focused series only.
- **Shift** (≥ 2 series) — Δ(p) = `Q_s(p) − Q_baseline(p)` per non-baseline
  series; baseline = panel-selected series (default: first row); band by
  conservative α/2 + α/2 combination; Wasserstein-1 readout (trapezoid
  over |Δq| dp) on the status line. Formal test labels are deferred to the
  comparison sibling spelling, where a baseline exists in SQL.
- **Boxen** — one letter-value column per series, depth clamped by n.
- **Histogram** — only when `hist_*` present; density-normalised (height =
  weight/width — the verified fractional-weight server output misleads
  otherwise), labelled a streaming approximation.

The honesty line is always visible: n, null count, estimator, band
method + α, and — under a sketch estimator — that the band excludes sketch
error. Degenerates are decisions: n = 0 renders "empty"; `min == max`
labels the collapse; few distinct `qs` values hint at GROUP BY.

## Surfaces

| Surface | Change | Moves with it |
| --- | --- | --- |
| User-facing SQL vocabulary | new macro `descriptiveStatistics` | editor docs/snippets; sqleditor completion corpus (ADR-0147); play help pages |
| keelson passreg defaults | new `StagePreExecute` entry | Passes tab listing; `TestRegisterPassesOrdering` pin; every defaults host (applets included) |
| Result-contract names | `series`, `n`, `ps`, `qs` + optionals (§SD1) | panel claim code; applet/gallery examples; future consumers of the shape |
| Exported Go API | new pkg `public/analytics/stats/distsql` | godoc; downstream modules |
| play tab registry | new `TabSpec` id `dist` | dock layout; `BOXER_PLAY_FOCUS_DIST` env knob (ADR-0009 registry); help corpus test |
| Widgets | none — consumed as-is | — |

## Alternatives

Structural kills live in §Design space. Additionally rejected:

- **Prefixed contract names** (`dist_*`) — hand SQL is first-class and §SD1
  validation already makes accidental claims implausible.
- **A short macro alias** — two names for one expansion; the macro-family
  precedent is one canonical name.
- **Parametric spelling** `descriptiveStatistics('gk')(…)` — parses, but a
  second CST shape for zero added expressiveness.
- **Histogram from the macro in v1** — bin-count and normalisation defaults
  deserve their own look (M2); descope over gate.
- **Single-scan expansion** (tuple aggregation instead of `UNION ALL`) —
  deferred, not rejected: surface-invisible optimisation, can land without
  an Update.

## Consequences

### Positive

- The contract works the day the panel lands — before the macro, and for
  producers the macro will never cover.
- Widgets are consumed unmodified; their existing seams are the wire shape.
- The macro is a stable one-line vocabulary: emit-able by an agent,
  verifiable by a human, graduating to scheduled execution unchanged.

### Negative

- `UNION ALL` scans the relation k times for k columns (until the deferred
  single-scan rewrite).
- `series` folding loses group-key types; typed keys require hand-written
  contract SQL.
- Under `tdigest`, sketch error is disclosed but unquantified; the
  quantified path (`gk` + band inflation) waits on the accuracy→ε gap.

### Neutral

- The survey ages into a background snapshot once this is accepted.
- The grid constant is API; changing it moves goldens, not correctness.

## Migration

- **Breaks.** None — every surface is new; a query already naming
  `descriptiveStatistics` previously failed with `UNKNOWN_FUNCTION`.
- **Path.** (1) `distsql` package + unit tests. (2) Panel M0 against
  hand-written contract SQL. (3) Expansion pass + defaults registration +
  goldens; ordering pin updated. (4) M2: histogram emission + view; gallery
  applet + docs. Each step leaves the tree green.
- **Regeneration.** None — no IDL, codec, or FFFI2 boundary.
- **Old shape.** n/a; the in-process `distsummary` path is untouched.

## Verification plan

- **Unit lane.** Expansion goldens (spellings, estimator tokens, GROUP BY
  folding, SETTINGS survival, sole-select-item and arity rejects); grid
  constant pinned against its generator; oracle round-trips; claim
  accept/reject fixtures with pinned messages; `AssertProperties`
  (idempotent). Contract drift, pass reorder, or a grid change each redden
  a named test here.
- **Integration lane** (`CLICKHOUSE_ENDPOINT`-gated). Expanded SQL executes
  live; the Hyndman–Fan fixture (`[1,2,3,4]`, p=0.25 → 1.75/1.25
  inclusive/exclusive) pins estimator semantics against server upgrades;
  `Array` columns arrive as Arrow lists through the play client.
- **GUI.** One ADR-0154 tour scene (seeded multi-group dataset: ECDF
  overlay + shift + honesty line) plus an egui-mcp drive for claim, loud
  reject, baseline click, and the 4-series band policy.
- **Gap.** The `gk` accuracy→ε mapping is unverified — blocks flipping the
  default and the band-inflation feature. Server-tdigest ≙ in-process
  tdigest is not verified — acceptable, the token names a family, not an
  implementation. Whether 87 levels look sufficient at every zoom is
  review judgement.

## Update 2026-08-06 — the plot box follows the pane, not a fixed height

§SD5's sub-views were drawn in a fixed 420pt box whose width followed the
pane. That is a bug, and it is the one [ADR-0172](./0172-play-chart-panel.md)
found on the Chart tab: implot draws the x tick labels along the *bottom* of
the plot box, so a box taller than its pane loses them, and the part of the y
range below the clip reads as missing data rather than as a cropped view. In an
applet window — ~900×660, and not resizable out of — a 420pt box had barely
half a pane to sit in. The surrounding `ScrollArea` does not rescue it: implot
captures the wheel while the pointer is over the plot (ADR-0140), so the labels
cannot be scrolled to without first moving the pointer off the chart.

All four views now take one computed height — one is drawn at a time — and the
Chart tab's shape is copied wholesale: the preferred height, the pane when the
pane is shorter, a floor set far below anything *comfortable* (a floor placed
where a plot stops being readable would itself overshoot a small pane and
re-clip the labels), and the probe's last good answer held on the driver
because it reports nothing on the frame this `Lazy` tab comes back.

Sizing to the pane is only half of it. There are **two** ways a pane-following
plot loses its x tick labels, and they pull in opposite directions:

- a box **taller** than its pane — the pane clips the box;
- a box **shorter** than `implot.MinBoxHeight` — the box clips itself, because
  the gutters carrying the labels come out of the box height rather than from
  space outside it, and below that the layout simply exceeds its own canvas.

An intermediate version of this fix charged the budget a second time for that
chrome, on the theory that the axis title sat *outside* the box. It does not,
and the extra charge pushed the box under the minimum — buying the second clip
to avoid the first. The floor is now read from the widget
(`implot.MinBoxHeight`, 76pt for these axes) instead of being a round number
chosen for comfort, and the budget is simply the pane less the edge slack.

`08_distribution_small_pane` pins a 900×640 window and charts two arms whose
values sit around 420 kB, so nothing approaches zero: a distribution whose
values reach the axis bottom hides a clipped box, which is why this went
unnoticed. The rest of the tour runs at 1920×1200 where a fixed box always
fits, so every scene is a picture of a *roomy* pane unless one is written
otherwise.

## Update 2026-12-14 — the series label is the argument's short name

§SD3 had `series` be the argument's text. Play canonicalises a statement
before the macro runs, so a plain column was labelled with its quotes
(`"x"`). The label is now the argument's short text: each quoted
identifier written as the name it denotes (`nanopass.NodeShortText`). A
leeway column handle labels its series as written, since the macro is
ordered before the handle resolver
([ADR-0425](./0425-notebook-records-sent-as-play-sends.md) §SD7,
proposed). The column the statistics are computed over is unchanged.

## Update 2026-12-22 — what the bands claim

§SD5's bands were narrower than what they stand for in two places.

- **ECDF.** Between two grid points the band now spans the lower bound of the
  one and the upper bound of the other. It held the left point's bounds before,
  and with a large `n` the curve left its own band.
- **Shift.** Where `p ± ε` leaves the grid, the quantile has no known bound. The
  band clamped to the grid's end value and so closed towards `p` = 0 and 1. It
  now runs to the edge of the plot there. Between two levels, band and curve
  stay interpolated: outward rounding would hold for any distribution, but at
  large `n` it widens the band to a multiple of the sampling error.

The honesty line names a band on the two views that shade one, and says whether
it stands for a series or for a comparison.

## Update 2026-12-25 — reading the plot

- **A line under the plot** reads it at the pointer: the share of each series at
  or below a value, the difference and its band at a quantile, a letter-value
  box, a bin. Unhovered it summarises the selected series, and on Shift it gives
  W1 against the baseline, which was in the legend.
- **The chips are the legend.** Each has its series' colour, the same in all four
  views, and hovering one brings its curve forward. The plot's own legend covered
  the curves and is off, and with it hiding a series by a click. A click on a
  curve or a column selects its series, as a click on the chip does.
- **Long tails.** Where a few far values would take most of the value axis, the
  first fit leaves them out and the pane says so; a double-click shows all. The
  axes are fitted again for a new result and, on Shift, for another baseline.
- **Shift with more than three comparisons** shades only the one whose chip is
  hovered, as §SD5 has it for the selected series on ECDF.
- **Constant series** are drawn (a step, a median without boxes) instead of
  skipped.
- **Histogram** heights are divided by the series' total weight, so that series
  of unequal size compare by area.
- **Labels** drop the column name they all start with; it titles the value axis.

## Status

Accepted 2026-08-02. Milestones in §Migration; the four adjacent
tracks are deliberately not gated by this ADR.

## References

- [Background survey](../adr-background-work/play-distribution-panel-survey.md) — measurements, literature, kill detail.
- [ADR-0122](./0122-play-kanban-panel.md) — named-column claim contract.
- [ADR-0159](./0159-imzero2-sankey-flow-widget.md) — the private-lane style not used here.
- [ADR-0106](./0106-identity-fibonacci-tags-build-tag-retirement.md) §SD5 — macro-family precedent.
- [ADR-0141](./0141-play-endpoint-dispatch-seam.md) — the single dispatch seam.
- [ADR-0149](./0149-implot-core-port-painter-lane.md), [ADR-0156](./0156-qualitative-palette-dark-surface.md) — rendering substrate, palette.
- [ADR-0009](./0009-environment-variable-registry.md) — env-var registry for the focus knob.
