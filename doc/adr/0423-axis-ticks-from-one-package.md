---
type: adr
status: proposed
date: 2026-12-13
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0423: Axis ticks come from one package — a fitted search for an axis sized to its data, a viewport search for an axis a person moves

## Context

Where an axis puts its ticks, and how it writes their numbers, is decided
in several places.

- [The `finddivisions` package](../../public/math/numerical/finddivisions/)
  holds the extended Wilkinson search of Talbot, Lin and Hanrahan, with
  Heckbert's and Nelder's rules beside it, a legibility scorer that tries
  several notations, and a seam for a text measurer. The colour scale,
  the spectrum display, the resource monitor and one chart in the SQL
  playground call it.
- [The `timeticks` package](../../public/math/numerical/timeticks/) holds
  a ladder of calendar steps. The timeline, the time scrubber and the
  waveform player call it.
- The plot widget calls neither for an axis it locates itself. Its linear
  rule is its own since [ADR-0149](./0149-implot-core-port-painter-lane.md)
  update 2026-12-13 (3); its log and time rules are ports of upstream's.
  Its time ladder stops at one second and has no second row of context
  labels; `timeticks` has both.
- Numbers are written with a unit letter by three formatters: the
  notations of the `finddivisions` scorer, the engineering format of the
  spectrum display, and one in the plot (ADR-0149 update 2026-12-13 (7)).
  They disagree on where a unit starts and on the decimals a label gets.

Update (3) of ADR-0149 rejected `finddivisions` for the plot with a
reason: the search scores how well the ticks cover the range it is given,
so its step can change while a view slides at a constant span, and ticks
jump under the hand. The reason is about the search, not about the
package. The search picks the extents, the step and the phase of the ticks
together; on an axis a person pans, the extents are not its to pick.

A check on 2026-12-13 put a size on this. It was one run on one machine
and is not a trial: six spans from 0.013 to 44,000, tick targets of 4, 6
and 8, each view slid across three times its span in 2,000 steps.

- The Talbot search changed its step during the slide in 11 of the 18
  cases, up to 42 times in one, moving among steps such as 2, 2.5, 3
  and 4.
- Heckbert's rule changed its step in 2 of the 18.

A call cost in the order of microseconds with the plain scorer and some
ten times that, with about a thousand allocations, with the scorer that
tries every notation.

So the package fits an axis that is sized once to its data, and does not
fit one that is redrawn every frame under a pointer. The plot's rule fits
the second and knows nothing of notations or measured widths.

## Decision

Tick policy has one home for numbers and one for calendar time. A widget
asks for ticks and labels, and decides only where they are drawn.

### SD1 — Two packages hold the policy, and widgets hold placement

`finddivisions` decides the step, the tick values and the text of each
label of a numeric axis. `timeticks` does the same for an axis of calendar
time, as it does now. A widget keeps what depends on its own drawing: the
gutters, the band that slides, stacks, turns and thins labels, and the
least distance below which it leaves minor ticks out. A widget does not
format a tick's number.

### SD2 — One objective, two searches

The package gains a second search beside the one it has.

- **Fitted** is the existing search. It is given the range of the data and
  picks extents, step and phase. It is for an axis sized once to what it
  shows: a colour scale, a chart in an export, a panel that fits its data.
- **Viewport** is new. The extents are the view and are not changed. The
  ticks are the multiples of the step that fall inside the view. The
  search scores the step and the notation only:
  - *simplicity*, the place of the step's leading number in the step set;
  - *density*, the number of ticks the view holds against the number the
    axis has room for, taken as a real number so that a tick entering or
    leaving the view does not move it;
  - *legibility*, the score of the notation and the room the widest label
    has within the distance between two ticks.

  It has no coverage term, since the view is covered by construction, no
  search over phase, and no bonus for a tick at zero. Before the score
  comes a rank: two labels that clear each other wherever the view lies,
  then two that clear by half the gap asked for, then one, then crowded
  ones, then a step that may leave the view without any.

The viewport search answers from the span, the length of the axis, the
face and the notation. It depends on where the view lies only through the
width of its widest label and the unit that label is written in, so a
slide at a constant span changes the step where a label gains or loses a
character and nowhere else.

The plot's linear rule is this search with a step set of 1, 2 and 5 and
with density as its only term. It moves into the package as that case and
is not discarded.

Which search an axis takes follows from who sets its limits: an axis a
person pans or zooms, or one that follows live data frame by frame, takes
the viewport search; an axis whose limits are computed once from the data
takes the fitted one.

An axis that follows live data may ask the viewport search to widen the view
outward to whole steps once the step is chosen, so that the axis ends on a
tick. The resource monitor does: the top of a rate plot can then be read, and
moves in whole steps while the peak moves freely. The spectrum display and the
playground's cost chart keep their limits, and have ticks only inside them.

### SD3 — A moved axis steps by 1, 2 and 5

The viewport search's default step set is 1, 2 and 5 times a power of ten.
A caller may name another set, and 2.5 is the candidate for a fourth
member. The fitted search keeps its set, which also holds 3 and 4.

A reader of a moving axis estimates values between two ticks, and does so
by halving and by tenths. Steps of 3 and 4 serve an axis that is read
once at its ticks.

### SD4 — A step is kept until another is clearly better

The viewport search takes the step it chose last and a fraction. It keeps
that step while its score is within the fraction of the best one. Without
a last step the answer depends on the arguments alone.

Two things make a step flicker without this. A zoom may rest at the span
where two steps score alike. And a plot's axis lengths depend on its
gutters, which depend on the labels, which depend on the steps, so a
change of one pixel can travel round. `timeticks` already takes a last
step and a fraction for the same reason.

### SD5 — One notation per axis, and the layout carries it

The notation is chosen by the search, as part of legibility, and is one
for the whole axis:

- plain decimals, with the decimals the step needs;
- one unit letter for every label, with the decimals the step needs in
  that unit;
- an exponent, where neither reads.

The caller names the family of units: none, a count (k, M, G, T), or a
unit with a symbol and its prefixes in both directions (Hz; s with m, µ
and n). A caller may hand in a notation of its own. The thresholds of
ADR-0149 update (7) — a unit from five digits, zero without a letter, an
exponent from 1e15 — become the count family's.

The layout a search returns carries the notation it chose. A widget writes
a value that stands alone — a hover readout, an axis tag, the value beside
a line's name — through it, so the value is in the axis's unit, with as
many more decimals as the widget asks for.

A readout or a tag far from that unit — 1200 on an axis in millions — takes
the unit of its own magnitude instead, since "0.0012M" is read digit by
digit. The values beside line names form a column and keep one unit.

The three formatters of the context become this one.

### SD6 — Widths come from the caller's measurer

The measurer seam of `finddivisions` stays as it is, and the package does
not import a GUI package. A widget hands in an adapter over the exact
widths of [ADR-0419](./0419-text-measured-on-the-go-side-shaped-with-the-hosts-font-files-in-the-canvas-vocabulary.md)
(proposed). The fit of labels on an axis is then decided once, inside the
search, with the widths the host will draw.

The plot's loop that locates ticks, measures them and locates again
against a shorter axis goes, and so does the colour scale's cache of widths
it asked the host for.

### SD7 — Time and log axes of the plot

A time axis of the plot takes its ticks from `timeticks`. It gains the
steps below a second and the row of context labels, which the plot's
package doc lists as deferred, and the plot's own ladder is removed.

The row is a single one: the date for steps below a day, the year for days
and months. The finer rows `timeticks` offers repeat what the tick labels
of those steps show. A plot too short for the row, and a time axis that
stands upright, write the context into the labels: the first tick of a new
date or year shows that in place of "00:00" or "Jan".

What the plot's walk did better moves into `timeticks`, for all its
callers: steps of several hours keep to the same wall-clock hours across a
clock change, no tick is left out in the hour the clocks repeat, steps of
several days count from a fixed Monday and not from the first of January,
and a view always has a tick. Its ladder gains 2 seconds and 2 minutes, and
of the steps of several days keeps 2, 3, 7 and 14, since ticks 4 or 9 days
apart fall on dates that say nothing.

A log axis takes a viewport search of its own over exponents
(`ViewportLog10`), with a ladder in place of a score:

- whole decades, labelled while they stand at least half the wanted
  distance apart, with the marks from 2 to 9 between them as minor ticks;
- a step of several decades where single ones are too close. The ladder
  holds 3 and 6 rather than 5, so that the labels fall on the thousands and
  millions at which the unit letters change;
- 2 and 5 of each decade labelled too where there is room, and in a view of
  less than two decades, which may hold a single power of ten;
- the ticks of the linear search in a view narrower than a decade, with the
  room for labels taken at its upper end, where they stand closest. Labels
  at 2 and 5 alone would leave a view between two of them empty, so a
  linear step is needed below some span in any case.

From a decade up the step follows from the span in decades and the length
of the axis, and a pan keeps it. Below one the ticks are linear and the view
is not: a pan towards larger values widens the span the search is given, and
the step grows with it.

An axis whose ticks the caller supplies is unchanged.

### SD8 — Minor ticks are a property of the step

The layout says into how many parts a major interval divides, which
follows from the step's leading number. The widget draws them where they
are far enough apart.

### SD9 — What a frame pays

The viewport search looks at a handful of steps and one notation for each,
and writes into slices the caller hands in. The texts of the labels are
allocated. A widget keeps the layout while the view, the axis length and
the face are unchanged, so a plot at rest searches nothing; under a pan or
a zoom each frame searches, at a cost in the order of a microsecond.

The fitted search with the scorer that tries every notation is not used
per frame until its allocations are removed. The colour scale runs the fitted
search with a scorer that measures the one notation its labels will have
(`NotationScorer`), when its range or size changes.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported API of `finddivisions` | Added: the viewport search and its options, notations and unit families. Reshaped: the layout gains the notation and the minor division | Existing callers compile unchanged |
| Plot widget | Internal locators and formatter removed; a setup call that names an axis's unit family or notation is added (`SetupAxisNotation`) | Tick positions and label texts on every plot; the plot's package doc; ADR-0149 gains a dated update |
| Spectrum display | Its engineering format is replaced by the shared notation; its exported unit enumeration maps onto the families | Label texts of its axes; [ADR-0091](./0091-imzero2-spectrumdisplay-widget.md) gains a dated update |
| Colour scale | Labels come from the shared notation; ticks outside the range are dropped | Label texts; scales whose ticker rounds the range outward lose a label at an end |
| Resource monitor, playground cost chart | Ticks and labels come from the viewport search | Tick positions and label texts |
| `timeticks` | None in shape; the ladder and the places of ticks of several hours or days change (SD7) | The plot becomes a caller; the timeline, the time scrubber and the monitors show other steps at some spans |
| Package properties | The plot imports `finddivisions` | The generated property table |

No IDL, wire encoding or host binary changes.

## Alternatives

- **The fitted search on every axis.** Its step changed under a slide in
  most of the cases checked. Lowering the weight of coverage does not
  remove the cause: the bonus for a tick at zero and the count of ticks
  inside the view still depend on where the view lies. This variant was
  reasoned about and not measured.
- **Heckbert's rule on every moved axis.** It held its step in 16 of the
  18 cases. It takes a count of ticks, not a width, so it cannot weigh a
  notation or a label that does not fit, and it rounds the extents
  outward, which a view does not want.
- **Keep the plot's locator and share only the formatter.** The smaller
  change. It leaves two step policies, and the next widget with a moved
  axis would copy one of them.
- **A tick package in the widget layer.** Ticks are also wanted where
  there is no widget — a command-line rendering, an export — and the
  measurer seam that keeps the policy free of GUI imports exists already.
- **Fold `timeticks` into `finddivisions`.** A calendar axis is a ladder
  of steps people read on a clock, not a search over a score; the package
  doc of `timeticks` gives the reason. They stay two.

## Consequences

### Positive

- A widget with a new axis has one call to make, and its labels agree
  with every other axis in a window.
- The plot's time axes gain steps below a second and context labels
  without work in the plot.
- A caller can say what unit an axis is in, which the plot lacks.
- The decision whether labels fit is made with measured widths in one
  pass.

### Negative

- The viewport search is this repository's own. It is not in the paper
  the package ports, and it needs tests of its own.
- `finddivisions` gains exported API that downstream modules may compile
  against, in a package that declares no stability level.
- Tick positions and label texts change on plots that exist. Every capture
  of a plot has to be looked at again, and a reader used to a chart may
  find a step moved.
- With a last step handed in, an axis's ticks depend on its history. A
  test or a capture that wants a fixed answer has to start without one, and
  two plots over one linked range may, near the turn between two steps,
  stand on different ones.
- The plot imports a package that also holds a font shaper and a command
  line. Whether those move out of `finddivisions` is not decided here.
- Four widgets and two apps move, each with its own captures.

### Neutral

- Heckbert's and Nelder's rules stay in the package, and the colour
  scale's choice among them is unchanged.
- An axis whose ticks the caller supplies is not touched.

## Migration — Tier 1

- **Breaks.** Nothing stops compiling: the additions to `finddivisions`
  are new symbols and new fields, and the plot's setup calls keep their
  shape. What changes is what is drawn.
- **Path.** In the order of the milestones; each widget moves in a commit
  of its own with its captures reviewed.
- **Regeneration.** The package property table. No FFI side.
- **Old shape.** The plot's locators and formatter and the spectrum
  display's engineering format are removed in the commit that moves their
  widget.

## Verification plan — Tier 1

- **Lane.** Default `go test`.
  - A property test slides a view at a constant span and fails where the
    step changes while the widest label keeps its width and unit.
  - The expectations of the plot's existing locator tests are carried
    over as the 1-2-5, density-only case.
  - A benchmark of the viewport search reports allocations per call.
- **Lane.** Headless scenes: the plot scenes of the widget gallery and the
  playground's chart scenes are rerun and their captures read at each
  milestone.
- **What would fail.** The property test, on a step that depends on where
  the view lies. The carried-over table, on a change of the plot's linear
  ticks that M2 did not intend.
- **Gap.** Whether an axis reads well is judged by a person looking at
  captures; no gate scores it.

## Milestones

- **M1 — The viewport search and the notations** ✓ in `finddivisions`,
  with the property test and the benchmark.
- **M2 — The plot's linear axes** ✓. Its locator and formatter move;
  readouts, tags and values beside names are written through the layout;
  the locate-and-measure loop goes for them.
- **M3 — The plot's time axes** ✓ on `timeticks`, with the context row.
  Minor ticks on a time axis are not drawn.
- **M4 — The plot's log axes** ✓ on `ViewportLog10`. A symmetric log axis
  keeps linear ticks.
- **M5 — The other callers** ✓. The spectrum display, the resource monitor
  and the playground's cost chart take the viewport search; the colour
  scale takes the shared notation, and measures labels with the widths of
  ADR-0419 (proposed) in place of asking the host.
- **M6 — A setup call on the plot** ✓, `SetupAxisNotation`, that names an
  axis's unit family or hands in a notation. The plots of the two monitors
  move from caller-made calendar ticks to the plot's time axis.

## Open questions

- **Q1 — The weights of the viewport search.** Settled: every caller takes
  density alone, with the set 1, 2 and 5. Compared for the plot in M2 over
  spans and axis lengths, weighing simplicity in moved the number of labels
  further from the number asked for and shifted the ticks of plots that
  exist, for steps that are no rounder. The mixed weights stay the search's
  default, without a caller in this repository.
- **Q2 — A log view narrower than a decade.** Settled in M4: it takes the
  linear viewport ticks (SD7).
- **Q3 — Units that step by powers of two.** Settled: `UnitsBinary` is a
  unit family, and the viewport search runs on the view counted in the prefix
  of its largest value. The step is 1, 2 or 5 times a power of ten of that
  prefix: 200 MiB, 0.5 GiB. Steps of 1, 2, 4 and 8 times a power of 1024,
  the first idea, stay the same when the view slides into the next prefix,
  but their labels do not stay short: an eighth of a GiB takes three
  decimals and a close view at 2 GiB takes ten. The step found here changes
  a little at that point instead. A log axis of a decade or more keeps its
  ticks at powers of ten, which are not round in this family; that is left
  until a plot needs it. The monitors' memory and rate plots use the family.
- **Q4 — A stability level for `finddivisions`** once its callers have
  moved.

## Status

Proposed — awaiting review by the code owner.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0149](./0149-implot-core-port-painter-lane.md) — updates 2026-12-13 (3) and (7): the plot's own linear locator, the rejection this record revisits, and the unit letters.
- [ADR-0091](./0091-imzero2-spectrumdisplay-widget.md) — the spectrum display's ticks and its engineering format.
- [ADR-0043](./0043-imzero2-timeline-widget.md) — §SD6, calendar ticks from `timeticks` with a last step.
- [ADR-0419](./0419-text-measured-on-the-go-side-shaped-with-the-hosts-font-files-in-the-canvas-vocabulary.md) (proposed) — the exact widths a widget hands to the search.
- J. Talbot, S. Lin, P. Hanrahan, *An Extension of Wilkinson's Algorithm for Positioning Tick Labels on Axes*, IEEE InfoVis 2010 — the fitted search.
- P. Heckbert, *Nice Numbers for Graph Labels*, Graphics Gems, 1990.
