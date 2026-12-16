---
type: adr
status: accepted
date: 2026-08-02
reviewed-by: "p@stergiotis"
reviewed-date: 2026-08-05
---

# ADR-0163: play timeseries workbench — Series panel and the `ts*` client vocabulary

## Context

The tree carries a timeseries substrate — matrix profile, streaming left
discords, an honest scorer with flaw-avoiding fixtures, modified-sinc
smoothing ([ADR-0150](./0150-timeseries-subsequence-anomaly-detection.md),
[ADR-0152](./0152-modified-sinc-smoothing.md)) — and none of it is reachable
from play. play also has no numeric series-over-time chart at all: Timeline
renders events and spans, Projection a scatter, and the shape panels their
own contracts.

The design space, the comparator analysis (Grafana's four smoothing layers,
its implicit stance on non-equidistant data), the scientific commitments
(S1–S8) and nine settled dialogue questions (Q1–Q9) live in the
[background survey](../adr-background-work/play-timeseries-analysis-survey.md);
its §9 pipeline diagram is this ADR's context sketch. Framing settled there:
the exposure is a workbench for algorithm evaluation, a data-quality
assessment surface and an education tool — comparator parity is the floor.
This ADR records only the resulting decisions; arguments stay in the survey.

## Design space — settled by dialogue

| Q | Outcome (survey §8) |
|---|---|
| Q1 | Invocation = buffer vocabulary (O4), client nodes are terminal-leaf CTEs; `ts*` family reserved (Q7) |
| Q2 | Series panel: typed claim + row-cursor selection; brush-to-signals deferred |
| Q3 | Causal backtest in v1 as vocabulary (`tsAnomalyScores` = DAMP exact) |
| Q4 | Motif UI held for the motif-set follow-up ADR; names stay reserved |
| Q5 | Grid refusals plus scaffold affordances that write the SQL idiom |
| Q6 | Adjudication v1: minimal mark UI into a keelson-style labels table |
| Q8 | Fixtures publish as per-session ad-hoc datasets; build is M4 |
| Q9 | Render decimation = per-pixel min/max envelope; SQL `lttb` documented |

## Decision

### §SD1 — the Series carrier tab

A new body tab `series` (Title "Series", DockID **23**, lazy). Claim is
**typed**: x = the first temporal column, one lane per numeric column,
anything else ignored; no temporal or no numeric column rejects with a
reason. This is detection where *types* disambiguate — the named-columns
doctrine ([ADR-0122](./0122-play-kanban-panel.md) §SD1) was motivated by
same-typed ambiguity, which a time axis plus numeric lanes does not have.
The panel is multi-channel: `chMain` (required, the charted result),
`chScores` and `chSpans` (optional), filled **by CTE name** — `scores`
and `spans` — the way the Sankey panel takes its `flows` and `nodes`.
Shape-matched auto-suggestion is rejected: choosing between two CTEs that
are both `(t, score, warm_up)` is exactly the same-typed ambiguity the
named-columns doctrine exists for, and the typed claim above carves out
of that doctrine only where types genuinely disambiguate. Naming the CTEs
also needs no per-channel binding override, which does not exist —
`bindTab` binds a tab's primary channel only, and the Graph-view channel
UI is ADR-0097 slice 4c, unbuilt. Point click publishes the ordinary
selection row cursor; box-zoom stays implot-native and re-renders from
the client-held series. Irregular series render time-true. Display
smoothing is `trendsmooth` (raw underlay, degree fixed at 4, half-width
the only knob) with the extrapolation-backed
live edge rendered distinctly (S1). Rendering decimates through a
per-pixel min/max envelope — render-only; hover, selection and analysis
always read the full series (Q9).

### §SD2 — grid validation and scaffolds

The claim validator computes the Δt distribution and sorts every series
into three classes: *regular with jitter* (grid declared at the median Δt;
a deviation beyond ±20% of the median — an initial, property-tested
constant — opens a gap), *regular with gaps* (segment at gaps, analyse per
segment), *genuinely irregular* (charted time-true; analysis refuses and
points at aggregation). Fill is never applied client-side; the two
refusal hints carry one-click scaffolds written into the buffer via the
delivery ops — `GROUP BY toStartOfInterval(…)` and
`ORDER BY t WITH FILL STEP …` (explicit NULL gaps) — with the measured Δt
substituted. Timestamps are read back forced-UTC. The claim carries **no
length limit**: the §SD1 envelope exists precisely to draw long series,
and capping the display lane on an analysis constraint would cross the
one-way analysis→display contract (S1). The ~500k ceiling is
`matrixprofile`'s, and it binds the `ts*` functions (§SD3), which refuse
with the limit named.

### §SD3 — the `ts*` vocabulary, v1 roster

Client-executed functions spelled in the buffer, recognised only as the
**sole select item** of a CTE body; arguments are column identifiers,
integer literals, or `{name:Type}` param slots (which thereby become live
signals). Exact-case names; the family is reserved, including unshipped
motif names (Q4/Q7). One algorithm per name today; variants arrive as new
names, additive-only (the [ADR-0162](./0162-leeway-co-ragged-function-pack.md)
discipline). v1 ships four:

| Function | Output columns | Notes |
|---|---|---|
| `tsSmooth(t, v, halfWidth)` | `t, smooth` | MS kernel, degree 4; conditioning use (S8), not display |
| `tsProfile(t, v, window)` | `t, profile` | z-normalised matrix profile; centre-attributed; two-sided |
| `tsAnomalyScores(t, v, window)` | `t, score, warm_up` | DAMP `Config.Exact` left discords; **causal**; centre-attributed |
| `tsAnomalySpans(t, v, window, k)` | `_tl_band_from, _tl_band_to, _tl_band_label, _tl_band_color, score` | top-k plateau extents; colour **token names** (below) |

Outputs speak the consuming contract *directly* — under the terminal-leaf
rule no downstream SQL can rename them, so `tsAnomalySpans` emits the
Timeline band columns itself and its result feeds Timeline, chart overlays
and Table unchanged. Three details of that contract bind the transform:
`_tl_band_from` / `_tl_band_to` must be Arrow **Timestamp** arrays;
`_tl_band_color` carries an **IDS dot-notation token name**
(`warning.default`, `error.strong` — [ADR-0031](./0031-imzero2-design-system-color.md)
§SD2, the vocabulary `apps/play/help/snippets.md` already documents for
SQL authors), never a hex literal, because the reader resolves names
against a fixed token map and drops a row whose colour misses — counted
in the bands status line, but drawing nothing. The extra `score` column
is safe: the reader indexes by name, so columns beyond the contract ride
along untouched, and that tolerance is what makes the reuse work. One
value column per call in v1; multivariate waits for ADR-0150 M4. The
registry (name → transform, output schema, causality flag, param spec)
is play-local; a second consumer is the lift trigger.

### §SD4 — client nodes on the graph

Classification happens at split time on the parsed body. A client node
must read exactly one CTE (`FROM <cte>`); it is a **terminal leaf** — a
client name in any node's `DependsOn`, or a client call in sink position,
is a loud error naming the fix ("bind a pane to the CTE"). Execution: a
`tsExecutor` implementing `nodeExecutorI` wraps the wire executor — its
`compiledNode.SQL` is the fused input CTE, so it executes the input on
ClickHouse, transforms in Go, and returns Arrow. It is built **per node**,
carrying that node's parsed call: `execute` receives only a `compiledNode`,
which cannot name a transform, so one shared executor could not route.
The lane's memo key must **fold the call text in**. Keying on (SQL, params)
alone would alias `tsProfile(t, v, 64)` and `tsProfile(t, v, 128)` over an
unchanged input to a single entry — the fused SQL is the input CTE, and the
integer literals §SD3 permits never reach the params — so a re-parameterised
call would read the previous window's result straight off the memo. (Run
forgets bound lanes, which masks it there; the live recompute path this
section relies on does not.) Supersession, staleness and last-good come
with the lane unchanged. Computation is asynchronous with the lane's
loading state. At classify time a cached `system.functions` probe warns
when a `ts*` name shadows a real server UDF; the buffer vocabulary wins
inside play.

### §SD5 — honesty chrome

Graph view badges client nodes with their engine; the Preview/as-sent pane
captions them ("computed client-side — not sent to ClickHouse") and shows
only the CH part as sent. Score lanes render exact-mode values only, with
the `warm_up` region shaded (S1/S2); span extents are plateaus, not
argmaxes. When a score channel is filled, the Series panel renders the
moving-average-residual baseline beside it **by default**, computed
in-panel via `adscore.BaselineScores` on the same input and window and
labelled as the baseline (S3 — the baseline is mandated chrome, not an
optional feature, which is the kill for spelling it in SQL). Threshold
affordances are labelled as reference-window quantiles, not guarantees
(S4); calibrated flagging (conformal, anytime-valid) stays a directed
track.

### §SD6 — labels and the backtest readout

A minimal adjudication affordance (mark a flagged span
confirmed/false-alarm) writes an append-only keelson table `tslabels`
(the [ADR-0148](./0148-app-workingsets.md) pattern): `created_at`,
`span_from`, `span_to` (all UTC), `verdict`, `input_hash` (hash of the
input node's compiled SQL and params), `detector`, `window`, `note`;
latest verdict per (`input_hash`, span) read via `argMax`. When labels
exist for the current input, the panel shows VUS-PR (and VUS-ROC with its
usable-band annotation) for detector *and* baseline via `adscore` —
"beats the one-liner on adjudicated spans" becomes a displayed,
falsifiable claim. Modelling adjudications as facts is deferred to its
own dialogue (identity via pinned QueryRuns).

### §SD7 — fixtures as ad-hoc datasets

The M2 generator publishes per-session ad-hoc datasets
([ADR-0134](./0134-adhoc-datasets.md) route): `fixture_series(t, v)` plus
`fixture_truth(span_from, span_to, kind)`, queryable like any data — the
workbench runs on fixtures with no demo mode. A minimal affordance (kind,
seed) lands in M4.

### §SD8 — deferrals, each with a trigger

- **Client-sink sugar** (auto-observe when the sink is a client call) —
  trigger: recurring hits on the §SD4 sink error.
- **Brush → `{sel_from}`/`{sel_to}` signals** — first cross-filter-by-time
  request.
- **Downstream SQL over client output** — ADR-0097 SD13 materialization;
  first buffer that needs it.
- **Motif vocabulary and UI** — the motif-set follow-up ADR (Q4).
- **Labels as facts** — the identity dialogue (pinned QueryRuns).
- **Server-side execution of `ts*` (O5)** — first non-play or native-TCP
  consumer.
- **Multivariate calls** — ADR-0150 M4 landing.
- **Conformal / anytime-valid flagging** — the directed track's own
  dialogue.
- **ACF-suggested `trendsmooth` half-width** — once the §SD2 period probe
  exists (the ASAP idea on the better kernel, survey §3.1).

## Milestones

| Milestone | Content |
|---|---|
| **M0** | Series tab: typed claim, channels, envelope decimation, trendsmooth + live edge, row cursor; Δt validator, refusals, scaffold affordances |
| **M1** | Vocabulary: registry, split classification, terminal-leaf errors, `tsExecutor` (per-node, call folded into the memo key), the four functions and their length ceiling, engine chrome, collision warn, pass-through pin |
| **M2** | Overlays and honesty: score/span channels rendered, baselines default-on, warm-up shading, spans on Timeline via the existing contract |
| **M3** | `tslabels` + adjudication UI + the VUS readout with usable-band annotation |
| **M4** | Fixture lab: generator → ad-hoc dataset affordance |

M0 and M1 are independent (M1's outputs render as plain tables until M2).

## Surfaces

- Tab slug `series`, DockID 23 (frozen; built-ins stay < 64), and the
  derived `BOXER_PLAY_FOCUS_SERIES` knob ([ADR-0009](./0009-environment-variable-registry.md)
  registry, `env-vars.md` regen).
- The `ts*` names — user-visible, recorded in buffers, snippets and
  history; reserved as a family including unshipped motif names.
- Output contract columns (`t, smooth / profile / score, warm_up`; the
  reused `_tl_band_*` set).
- The keelson table `tslabels`.
- Help book sections and snippets-corpus entries (vocabulary, scaffolds,
  the SQL `lttb` idiom).

## Alternatives

- **Panel-side analysis controls (O1/O3-as-primary).** Rejected: violates
  all three settled roles — invocations unrecorded, unreplayable,
  agent-invisible (the Projection counter-precedent); the shared executor
  work makes its cost advantage illusory (survey §5.2).
- **CH-executed contract + macro only (O2).** Rejected as the primary
  route: ClickHouse cannot express the matrix profile or DAMP at all.
- **Server executable UDFs now (O5).** Deferred: the only option touching
  server configuration and binary lifecycle; wanted only by consumers
  that do not yet exist.
- **Named `_ts_*` claim contract.** Rejected: ceremony on `SELECT t, v`,
  the most ordinary result shape SQL produces, with no ambiguity for
  names to resolve.
- **LTTB as the automatic decimator.** Rejected: selection-based
  decimation can drop a narrow extreme; the envelope cannot. LTTB remains
  the documented SQL option for huge-range viewing.
- **Silent client-side resampling / interpolation.** Rejected: fabricated
  samples are data the detector then scores (the loadstudy invariant).
- **Shipping the motif pair+radius promotion.** Held (Q4): the radius
  promotion's known weakness stays out of recorded artifacts; the
  set-discovery ADR is the real answer.
- **Session-only or facts-first adjudication.** Rejected v1: the former
  loses the labels bootstrap, the latter gates v1 on the facts-identity
  dialogue.

## Consequences

### Positive

- One recorded SQL artifact carries query, gridding and analysis —
  replayable, pinnable, agent-callable from day one; parameters are live
  signals with no new machinery.
- Detector output renders through existing contracts (Timeline bands,
  Table) and the new carrier; the honesty apparatus (baselines, warm-up,
  usable-band scoring) ships as product, not documentation.
- The labels loop makes "beats the one-liners on this host" a measurable,
  displayed claim — closing the gap ADR-0150's loadstudy named.

### Negative

- A play buffer using `ts*` no longer runs on bare ClickHouse; the engine
  split must be visible chrome forever.
- Two engines and a vocabulary to document and complete against
  (ADR-0147's completion seam eventually wants the registry).
- O(n²) profile latency on long inputs is real; the lane hides it behind
  last-good, not away.
- The Series panel is the largest single build item and the least
  pre-specified surface here; M0 carries most schedule risk.

### Neutral

- The registry stays play-local until a second consumer.
- Motif capability remains dark until the follow-up ADR, by choice (Q4).
- `dockTab` numbering grows to 23; the frozen-ID discipline is unchanged.

## Migration

Additive throughout: no existing panel changes contract (Timeline merely
gains eligible span sources), the dock layout is not persisted across runs
(ADR-0097 slice-6 record), and `env-vars.md` regenerates. A user UDF named
like a `ts*` function keeps working outside play; inside play the
vocabulary wins and the collision warning names the shadowing.

## Verification plan

- **Unit.** Split classification and terminal-leaf errors (sink position,
  downstream reference, multi-input); transform outputs checked against
  the `matrixprofile`/`damp`/`mssmooth`/`adscore` packages through the
  executor (never oracling a function with itself); output-schema goldens;
  Δt classifier property tests including the jitter tolerance.
- **Memo-key distinctness.** Two calls differing only in a literal
  argument, over one unchanged input CTE, must not share a lane entry —
  the §SD4 aliasing trap as a test. Paired with a band-contract case
  asserting Timestamp extents and a colour token that resolves.
- **Pass-through pin.** A corpus case proving CanonicalizeFull and the
  default pass registry leave `ts*` calls intact.
- **Envelope property.** Per pixel bucket, rendered min/max equals source
  min/max — the cannot-drop-extremes claim as a test.
- **Benchmarks.** Dense-series render (10⁶ points) with envelope on/off;
  documented `tsProfile` latency at 10⁴–10⁵ samples.
- **Live.** Tour scenes for the Series tab via `BOXER_PLAY_FOCUS_SERIES`
  ([ADR-0154](./0154-headless-carrier-tree-and-driver.md) lane); an
  integration-lane probe for the `system.functions` collision warning.

## Update 2026-08-05 — the typed claim needs `DateTime64`, not `DateTime`

Building M0 turned up a transport fact §SD1 had assumed away. A ClickHouse
`DateTime` reaches Arrow as a bare **`uint32`** of epoch seconds — verified
against a live server under both `output_format_arrow_use_native_writer=1`
and `=0`, with no field metadata naming the source type. `DateTime64` arrives
as a `timestamp` and `Date` as a `date32`; only the 32-bit `DateTime` loses
its identity.

That is decisive for §SD1's carve-out. The typed claim was justified on the
grounds that a time axis plus numeric lanes carries no same-typed ambiguity —
but accepting `uint32` as a time axis would make `SELECT id, count()` draw an
id as time, which is exactly the ambiguity the named-columns doctrine exists
for. So the claim accepts `DateTime64` / `Date` / Arrow `timestamp` only, and
the reject names the cast (`toDateTime64(toStartOfMinute(t), 3)`) rather than
a rename. The Timeline's shipped rule — "timestamps must be `DateTime64`" —
turns out to be the same constraint, met earlier.

The §SD2 scaffolds are affected and were corrected with it: the aggregation
scaffold emits `toDateTime64(toStartOfInterval(…), 3)`, since without the
cast the scaffold would have written SQL this panel then refuses. Nothing
else in the decision moves — this narrows *which types* satisfy the claim,
not what the claim is.

## Update 2026-08-06 — the pane height is a budget the two plots split

The Series plot was drawn in a fixed box: 340pt alone, 200pt with the M2 score
plot's fixed 150pt below it. That is the clipping bug
[ADR-0172](./0172-play-chart-panel.md) found on the Chart tab and
[ADR-0161](./0161-play-distribution-panel.md) shares — implot draws the x tick
labels along the *bottom* of the box, so a box taller than its pane loses them,
and here those labels are the UTC time axis. A series with no readable x axis
is a shape with no *when*, and the y range below the clip reads as missing
samples. The `ScrollArea` does not rescue it (ADR-0140: implot captures the
wheel while the pointer is over the plot).

This leaf is the harder case, because it can hold **two** plots, so what the
pane answers is a budget to divide rather than a height to assign — stacked
boxes clip the moment their *sum* exceeds the pane, and the lower plot's axis
goes first. `seriesPlotHeightWithScores` is therefore gone, replaced by a share
of the budget (0.43, the ratio the two fixed heights had). The series keeps the
larger part: a score is read for *where* its peaks fall, which needs less
height than reading a shape does.

Splitting the pane is only half of it, and the other half took two wrong turns
worth recording, because both looked right and both were checked by screenshot:

- A measured 124pt pane split 62/46 summed to 108 — inside the pane by every
  check — and still clipped the score plot's time axis. The inference drawn was
  that each plot spends a title row *outside* its box, and the budget was
  charged a per-plot allowance for it.
- That was wrong. implot's gutters come out of the box height, not from space
  around it (`layoutFrame`), so the 46pt box was simply **under the height
  below which a plot clips its own labels** — and charging the budget twice
  made every box smaller, which is the direction that causes the clip rather
  than avoids it.

So there are two bounds, not one: a box taller than its pane is cut by the
pane, and a box shorter than `implot.MinBoxHeight` is cut by its own canvas.
Both floors are now read from the widget (60pt for these axes, which label y
only) rather than guessed, and splitting past the floor is not attempted —
implot lays its gutters out at that size whatever height it is handed, so a
smaller box does not yield a smaller plot, only a clipped one. When the pane
cannot hold two floored boxes the pair overflows and the leaf's ScrollArea
takes over; dropping the score plot to fit would hide data rather than cramp
it.

`08_series_small_pane` pins 900×900 rather than the 900×640 its Distribution
and Chart siblings use, and the difference is measured. This tab spends ~210pt
above its plots — status line, smoothing controls, the score's honesty
paragraph, the fixture-lab row — so the probe reports 124pt of pane at 900×820
and about 25pt at 900×640, where two floored boxes plus the slack (128pt) do
not fit however they are split, and the scene would picture the ScrollArea
fallback rather than the fix. At 900×900 the probe reports 168pt, still far
under the 350pt the two fixed boxes wanted: the bug reproduces there, it is
simply also legible there.

## Update 2026-11-11 — change points join the vocabulary

The survey listed change point and drift detection as a non-goal of this
exposure (§5.8), on the grounds that no series had asked for it. That is
reversed here by request rather than by a measured series: the roster below
ships without a boxer recording that needed it, and the first one that does is
what should test its defaults.

**Substrate.** `public/analytics/timeseries/changepoint`, a leaf package in
the ADR-0150 mould (standard library only, freestanding WASM). Its package
comment carries the methods, citations and the assumptions; this entry
records only what binds play.

**Roster.** Ten names, one algorithm each (§SD3); the registry `tsFuncs`
holds each one's arguments, output contract and causality.

- Penalised segmentations, two-sided: `tsPeltMean`, `tsPeltMeanVar`,
  `tsPeltRank`, `tsBinSegMean`, and the penalty path `tsPeltMeanPath`.
- The moving-sum test, two-sided: `tsMosumScores`, `tsMosumSegments`.
- Sequential, causal: `tsCusumScores`, `tsCusumAlarms`, `tsBocpdScores`.

**Decisions.**

- **A third argument kind, a non-negative decimal.** §SD3 allowed columns,
  integers and slots. A penalty is a scale, and rounding it to a whole number
  removes the useful part of its range. The kind takes a plain decimal literal
  or a slot; signs, exponents and expressions stay refused, since arguments
  are read and never evaluated.
- **`penalty` is in multiples of BIC.** A penalty in cost units depends on the
  series length and the cost, which a person typing it does not have in view.
  One is the convention; `tsPeltMeanPath` reports in the same unit, so a
  row's `penalty` can be typed back as an argument. The path is found with a
  bounded number of runs; when the bound ends the search the rows say so and
  claim no range, since a range read off a neighbour that may be missing is
  too wide.
- **Segments are bands, and bands now say what they are.** A segmentation
  speaks the Timeline band contract so it draws on the Series pane and the
  Timeline unchanged. The registry entry carries the kind — flagged extent,
  segment, alarm — because the pane's reading differs: the inventory line is
  worded per kind, and the adjudication row of §SD6 is withheld for segments,
  which tile the series and are not detections.
- **No baseline beside a change score.** §SD5 mandates the moving-average
  residual beside a score. It answers whether a sample is unlike its
  neighbours, which a lasting shift stops being after one window, so drawing
  it would present a comparison that is not one. The caption says so through
  the same "no baseline, because" line §SD5 already requires.
- **A threshold is drawn when the method supplies one, with its condition.**
  The MOSUM critical value and the CUSUM decision interval are drawn as a
  line; the caption states the condition each holds under (S4). `tsBocpdScores`
  supplies none and gets no line.
- **The parameters a name fixes.** MOSUM at 5% with a 0.4-bandwidth
  neighbourhood; CUSUM at an allowance of 0.5σ and a decision interval of 5σ;
  the run-length prior from the first 50 samples, which are then not scored,
  and at most 2,000 run lengths followed at once. A different setting is a
  new name.
- **A menu that writes SQL.** The Series toolbar's *Change points* menu
  inserts a scaffold per question, in the §SD2 manner, and `get_series`
  returns the same scaffolds. It holds no parameters and runs nothing; the
  panel-side analysis controls this ADR rejected stay rejected.
- **Ceilings by method.** PELT is linear while it finds changes and quadratic
  over a stretch with none, which is the ordinary input. Each PELT name
  refuses at the length where that worst case is a wait of a few seconds, and
  the run-length posterior likewise; the constants and the dated measurements
  are beside them in the registry.

**Deferred, each with a trigger.**

- **A baseline for change scores** — the first labelled series with regime
  changes, which is also what would let §SD6's readout score them. A
  difference of adjacent window means is the candidate one-liner.
- **Vertical change markers as a channel of their own** — the first reader
  for whom band boundaries are not legible enough.
- **A change point fixture** in the §SD7 lab — with the baseline above; the
  generator's kinds are anomaly kinds.
- **Wild binary segmentation, kernel and energy costs, classifier-based
  detection, BEAST, regression breaks, multivariate input** — each with the
  series that needs it. The kernel and energy costs are quadratic in memory or
  time as usually implemented and would need their own ceilings.
- **Functional pruning (FPOP)**, which removes PELT's quadratic case for the
  mean cost — the first series refused at the ceiling that aggregation does
  not serve.

## Update 2026-12-13 — a series is named where it ends

The series plot names each lane at its line's end, in a gutter right of
the plot, in place of the legend
([ADR-0149](./0149-implot-core-port-painter-lane.md), update of 2026-12-13
(2)). On a time axis the end of a line is its latest value, so the name
sits where the reader looks for the current state. A lane drawn as a faint
trace under its smoothed line, or in several runs around gaps, has one
name. A plot with more lanes than rows for names keeps its legend.

## Update 2026-12-13 (2) — the name carries the latest value

Each name is followed by the value its line ends at
([ADR-0149](./0149-implot-core-port-painter-lane.md), update of 2026-12-13
(5)): on a time axis that is the latest value, the number a series is most
often opened for, and it was otherwise read off the axis or by hovering
the last point. The gutter is wider by the value column.

## Status

Accepted 2026-08-05. Consumes the survey's settled dialogue (Q1–Q9);
supersedes nothing.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way)
for the edit-policy tiers. Subsequent refinements land as dated `## Updates`
entries, not as silent rewrites.

## References

- [Background survey — timeseries analysis in play](../adr-background-work/play-timeseries-analysis-survey.md)
  (design space, comparator analysis, S1–S8, Q1–Q9, the §9 pipeline)
- [ADR-0150](./0150-timeseries-subsequence-anomaly-detection.md) and the
  [motif and anomaly survey](../explanation/timeseries-motif-anomaly-survey.md)
- [ADR-0152 — modified-sinc smoothing](./0152-modified-sinc-smoothing.md)
- [ADR-0097 — play reactive query graph](./0097-play-reactive-query-graph.md)
- [ADR-0161 — play distribution panel](./0161-play-distribution-panel.md)
  (contract and macro precedent)
- [ADR-0162 — leeway function pack](./0162-leeway-co-ragged-function-pack.md)
  (vocabulary discipline)
- [ADR-0122](./0122-play-kanban-panel.md) ·
  [ADR-0134](./0134-adhoc-datasets.md) ·
  [ADR-0148](./0148-app-workingsets.md) ·
  [ADR-0149](./0149-implot-core-port-painter-lane.md) ·
  [ADR-0156](./0156-qualitative-palette-dark-surface.md) ·
  [ADR-0009](./0009-environment-variable-registry.md)
