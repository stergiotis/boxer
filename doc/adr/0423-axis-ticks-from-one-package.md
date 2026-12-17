---
type: adr
status: accepted
date: 2026-12-13
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-16
---

# ADR-0423: Axis ticks come from one package, with one search for a fixed axis and one for a moving axis

## Context

An axis needs two things: places for its ticks, and text for their labels.
Before this decision several widgets each worked these out in their own way.

- The plot widget had its own rules for linear, logarithmic and time axes.
- The colour scale, the spectrum display, the resource monitor and the
  playground's cost chart used the tick search in
  [the `finddivisions` package](../../public/math/numerical/finddivisions/).
- The timeline, the time scrubber and the waveform player used the calendar
  steps in [the `timeticks` package](../../public/math/numerical/timeticks/).
- Three separate formatters shortened large numbers to forms like "250k".
  They disagreed on when to start shortening and on how many decimals to show.

The obvious step, using the existing search of `finddivisions` everywhere, has
a flaw. That search (Talbot, Lin and Hanrahan's) is made for an axis that is
laid out once. It chooses where the axis begins and ends together with the
step between ticks. When a person drags a plot sideways, the beginning and end
are not the search's to choose, and its answer can change from frame to frame.

The table shows a view of constant width sliding to the right, with both
searches asked for about five ticks. The middle column is the search this
record adds.

| View | Search for a moving axis | Existing search |
| --- | --- | --- |
| 0 to 10 | 0, 2, 4, 6, 8, 10 | 0, 2.5, 5, 7.5, 10 |
| 3 to 13 | 4, 6, 8, 10, 12 | 2.5, 5, 7.5, 10, 12.5 |
| 6 to 16 | 6, 8, 10, 12, 14, 16 | 6, 8, 10, 12, 14, 16 |
| 9 to 19 | 10, 12, 14, 16, 18 | 10, 12.5, 15, 17.5, 20 |

On the right, the step goes from 2.5 to 2 and back, so the ticks jump while
the person drags. This was not rare. In a check on 2026-12-13 of 18
combinations of view width and tick count, the existing search changed its step
during the slide in 11, and Heckbert's simpler rule in 2. It was one run and
not a trial. For this reason
[ADR-0149](./0149-implot-core-port-painter-lane.md), update 2026-12-13 (3),
had kept the plot's rule separate.

## Decision

Two packages decide ticks and labels for every widget: `finddivisions` for
numbers and `timeticks` for calendar time. `finddivisions` gains a second
search, for axes that move. A widget says what its axis is, and draws the
ticks it gets back.

Which function to use depends on the axis:

| The axis | Use | Example |
| --- | --- | --- |
| Can be dragged or zoomed, follows live data, or has limits that must not change | `finddivisions.Viewport` | linear plot axes |
| The same, on a logarithmic scale | `finddivisions.ViewportLog10` | log plot axes |
| Is laid out once for its data, and may be rounded outward | `finddivisions.Talbot` | horizontal colour scale |
| Has ticks already and needs only labels | `finddivisions.NotateTicks` | vertical colour scale, which places its ticks by Heckbert's rule |
| Shows calendar time | `timeticks.TimeTicks` | time plot axes, timeline |

On a plot this choice is already made. The caller picks the scale with
`SetupAxisScale` and, if the numbers have a unit, names it with
`SetupAxisNotation`.

The words used below:

- **View**: the range of values an axis shows at this moment.
- **Step**: the distance between two labelled ticks, in the axis's values.
- **Notation**: how the numbers of one axis are written, meaning the unit, its
  prefix and the number of decimals.

### SD1 — Packages decide ticks and labels, widgets draw them ✓

The packages return the step, the tick values and the label texts. The widget
keeps what depends on its drawing: the space around the plot, how crowded
labels are moved or turned, and how small a gap between minor ticks may get.

Ticks that a caller hands to a plot itself are drawn as given.

Two axes are not covered and still place their own ticks: the dial of the
gauge widget, and the latency axis of the Go runtime monitor's scheduler
picture.

### SD2 — A moving axis gets a search that leaves the view alone ✓

`Viewport` takes the view as given. Its ticks are the multiples of the step
that fall inside it. It picks the step in this order:

1. Prefer a step whose labels fit and that always shows at least two of them.
   If no step offers that, accept slightly crowded labels, and after that a
   single label.
2. Among equals, take the step that comes closest to the spacing the widget
   asked for.

The position of the view does not enter, except through the labels: a longer
label needs more room, and a larger number may need another prefix. So
dragging changes the step only where a label changes its length or its unit.

The search can also prefer rounder steps and notations that read more easily,
and by default it weighs all of these together. Every caller in this
repository switches that off (`ViewportDensityOnly`). Compared on the plot,
the mixed weights gave label counts further from the number asked for, and
steps that were no rounder.

An axis that follows live data can ask for a view widened to whole steps
(`Loose`). The rate plots of the resource monitor do, so their top edge is
always a labelled value. The spectrum display and the cost chart keep their
limits exactly.

### SD3 — A moving axis steps by 1, 2 or 5 ✓

Steps are 1, 2 or 5 times a power of ten. On a moving axis people estimate
values between ticks, by halves and tenths, and these steps make that easy.
The search for fixed axes also allows 2.5, 3 and 4, which suit an axis that is
read at its ticks. A caller can name another set.

### SD4 — A step is kept until another is clearly better ✓

A caller can pass in the step used last. The search keeps it unless another
one scores better by a margin.

Without this, an axis can flicker between two steps that are equally good. It
can also chase itself: the step decides the labels, the labels decide how much
room the plot has, and the room decides the step. `timeticks` has the same
safeguard.

### SD5 — One notation for a whole axis ✓

All labels of an axis share one unit and one number of decimals, so they can
be compared digit by digit. The caller names a family of units, and the search
picks the prefix:

| Family | For | Labels |
| --- | --- | --- |
| `UnitsCount` (default) | plain numbers | 0, 10k, 20k, 30k, 40k |
| `UnitsNone` | numbers without shortening | 0, 10000, 20000 |
| `UnitsSI("Hz")` | a unit with SI prefixes | 868.0 MHz, 868.5 MHz |
| `UnitsSeconds` | durations | 0 ms, 100 ms, 200 ms |
| `UnitsBinary("B")` | bytes | 0 GiB, 0.5 GiB, 1.0 GiB |
| `NotatorFunc` | anything else, by a function of the caller's | 0%, 20%, 40% |

`UnitsCount` starts shortening at five digits, so that 1000 and the year 2026
are written out. Values too large or too small for a family's prefixes are
written with an exponent, such as "1.5e16".

Single values follow the same rules:

- A hover readout, an axis tag or the value beside a line's name uses the
  axis's unit, with more decimals.
- A readout or tag far from that unit uses a closer one. On an axis in MiB, a
  value of 1200 bytes reads "1.17188 KiB" and not "0.00114441 MiB".
- On a log axis spanning a factor of ten or more, every label uses the prefix
  that suits it: 1, 1000, 1M.

**Bytes** are laid out in the prefix the axis is written in, which gives steps
such as 200 MiB or 0.5 GiB. Powers of two (128, 256, 512 MiB) were the other
candidate. They keep the same step when the axis passes from MiB to GiB, but
their labels grow long: 128 MiB is 0.125 GiB, and a close view near 2 GiB
would need up to ten decimals. The price is a small change of step at that
passage. On a log axis spanning a factor of ten or more, byte ticks stay at
powers of ten, which are not round in KiB or MiB. No axis here needs that yet.

### SD6 — The widget supplies the label widths ✓

Whether labels fit is decided inside the search, with the widths they will be
drawn in. The widget passes in something that measures text
(`TextMeasurerI`), and the package itself depends on no GUI code. The widgets
here use the widths of
[ADR-0419](./0419-text-measured-on-the-go-side-shaped-with-the-hosts-font-files-in-the-canvas-vocabulary.md)
(proposed).

### SD7 — Time and log axes follow the same split ✓

**Time axes** take their ticks from `timeticks`, down to steps of one
millisecond. The plot writes the date once, in a row below the labels, or the
year when the step is days or months. A plot too low for that row, and an
upright time axis, put the date or year into the first label it applies to.

The plot's old rule handled some cases better, and those moved into
`timeticks` for all its callers:

- Steps of several hours stay on the same clock hours when daylight saving
  time begins or ends.
- The hour that the clocks repeat keeps all its ticks.
- Steps of several days count from a fixed Monday, so dragging does not move
  them.
- Every view of a millisecond or more has at least one tick.
- Steps of 2 seconds and 2 minutes were added. Steps such as 4 or 9 days were
  removed, because they fall on dates that mean nothing.

**Log axes** use `ViewportLog10`, which chooses by the number of decades in
view, a decade being a factor of ten:

| In view | Labels | Example |
| --- | --- | --- |
| Too many decades to label each | every 2nd, 3rd, 6th and so on | 1, 100, 10k, 1M |
| A few decades | each power of ten | 1, 10, 100, 1000 |
| Under two decades, or plenty of room | 1, 2 and 5 of each decade | 1, 2, 5, 10, 20, 50 |
| Under one decade | the ticks of a linear axis | 20, 30, 40, 50 |

Every third or sixth decade is used rather than every fifth, so that labels
fall on thousands and millions, where the prefixes change.

### SD8 — The step says how it divides ✓

Minor ticks divide a step into round parts: fifths or halves for a step that
starts with 1, quarters or halves for 2, fifths for 5. The layout answers this
(`MinorParts`), given the least gap the widget allows.

### SD9 — An axis at rest costs nothing on a plot ✓

`Viewport` takes a few microseconds and reuses the caller's slices; only label
texts are allocated. The plot, the colour scale and the spectrum display keep
their last layout and search again only when something changed. The resource
monitor's rate plots and the cost chart search every frame.

A plot axis with a `NotatorFunc` is also searched every frame, because two
functions cannot be compared to see whether the notation changed.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported API of `finddivisions` | Added: the two viewport searches, notations, unit families, `NotateTicks`, `NotationScorer`. The layout also carries its step and notation | Nothing exported was removed |
| `timeticks` | Same API. Other steps, and other places for steps of several hours or days | Labels of the timeline, the time scrubber and the monitors |
| Plot widget | Its own tick rules and formatter are gone. Added: `SetupAxisNotation` | Ticks and labels of every plot; dated updates in ADR-0149 |
| Spectrum display | Its formatter is replaced by the shared notation | Its labels; a dated update in [ADR-0091](./0091-imzero2-spectrumdisplay-widget.md) |
| Colour scale | Labels use the shared notation, and ticks outside the range are dropped | Its labels; a scale may lose a label at one end |
| Resource monitor, Go runtime monitor, cost chart | Ticks and labels come from the shared packages, and memory and rates from `UnitsBinary` | Their labels. The resource monitor's operations still report MiB/s |
| Package properties | The plot imports `finddivisions` | The generated property table |

No IDL, wire encoding or host binary changes.

## Alternatives

- **Use the existing search everywhere.** Its ticks jump under a drag, as
  shown above. Asking it to care less about covering the data would not cure
  this, since it also favours a tick at zero and counts the ticks in view.
  This variant was reasoned about and not measured.
- **Use Heckbert's rule for moving axes.** It is steadier, but it counts ticks
  and knows nothing of label widths. It also rounds the ends of the axis
  outward, which a dragged view must not do.
- **Share only the formatter.** A smaller change, but it leaves two sets of
  rules for choosing steps, and the next widget would copy one of them.
- **Put the tick code beside the widgets.** Programs without a GUI, such as
  exports and command-line charts, want ticks too.
- **Merge `timeticks` into `finddivisions`.** Calendar steps are a fixed list
  people know from clocks. There is nothing to search, so the two stay apart.

## Consequences

### Positive

- A new widget makes one call and gets labels that agree with the rest of the
  window.
- Ticks move with the data while a plot is dragged.
- A caller can say what unit an axis is in, and the labels, the hover readout
  and the tags all follow.
- Time axes of plots gained steps below a second and a row for the date.

### Negative

- The search for moving axes is this repository's own. No paper vouches for
  it, so it rests on its tests.
- Ticks and labels changed on existing plots. A reader used to a chart may
  find a step moved.
- Because the last step is remembered, two plots showing the same range can,
  near a turning point, have different ticks. A test that needs a fixed answer
  must start without a last step.
- The plot now imports a package that also contains a font shaper and a
  command line. Whether those should move out is not decided here.
- `finddivisions` still contains an older scorer with its own number formats
  (`ExhaustiveTypesettingScorer`). Only the package's command line uses it.

### Neutral

- The rules of Heckbert and Nelder stay available, and the colour scale still
  offers them.
- A symmetric log axis keeps linear ticks, and time axes have no minor ticks.

## Migration — Tier 1

- **Breaks.** Nothing stops compiling. What changes is what is drawn.
- **Path.** None needed. A caller that converts its data to MiB or
  milliseconds by hand can pass the base unit and name it with
  `SetupAxisNotation`.
- **Regeneration.** The package property table. No FFI side.
- **Old shape.** Each widget's own rules were removed in the commit that moved
  it.

## Verification plan — Tier 1

- **Lane.** Default `go test`, for the rules themselves:
  - `TestViewportStepHoldsUnderASlide` slides a view and fails if the step
    changes without a change in the labels. `TestViewportLog10SlideKeepsTheStep`
    does this for log axes, and `TestTicksDoNotDependOnTheViewsStart` checks
    that calendar ticks stay in place.
  - `TestViewportBinary` covers bytes, and `TestAxisNotation` checks that a
    plot's labels and readout agree.
  - `BenchmarkViewport` reports time and allocations.
- **Lane.** Headless scenes of the widget gallery, the playground's charts and
  the two monitors. They show that the plots draw, and leave captures to look
  at.
- **What would fail.** The slide tests, if a step came to depend on where the
  view lies.
- **Gap.** Whether an axis reads well is judged by a person looking at the
  captures. No gate scores it.

## Milestones

- **M1 — The search for moving axes, and the notations** ✓
- **M2 — Linear plot axes** ✓
- **M3 — Time plot axes** ✓
- **M4 — Log plot axes** ✓
- **M5 — Spectrum display, colour scale, resource monitor, cost chart** ✓
- **M6 — Naming the unit of a plot axis, and time axes for the two monitors** ✓
- **M7 — Byte units** ✓

## Open questions

- **Which stability level should `finddivisions` declare?** It declares none,
  although other modules may compile against it. `timeticks` declares itself
  stable.

## Status

Accepted 2026-12-16. All milestones are built.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0149](./0149-implot-core-port-painter-lane.md) — the plot widget. Its updates of 2026-12-13 and 2026-12-16 say what changed on a plot.
- [ADR-0091](./0091-imzero2-spectrumdisplay-widget.md) — the spectrum display.
- [ADR-0043](./0043-imzero2-timeline-widget.md) — the timeline, the first user of `timeticks`.
- [ADR-0419](./0419-text-measured-on-the-go-side-shaped-with-the-hosts-font-files-in-the-canvas-vocabulary.md) (proposed) — exact label widths.
- J. Talbot, S. Lin, P. Hanrahan, *An Extension of Wilkinson's Algorithm for Positioning Tick Labels on Axes*, IEEE InfoVis 2010 — the search for fixed axes.
- P. Heckbert, *Nice Numbers for Graph Labels*, Graphics Gems, 1990.

## Updates

- **2026-12-17 — CLI, HarfBuzz text measurer, and exhaustive scorer moved out of `finddivisions`.** Per [ADR-0394](./0394-library-packages-do-not-import-the-app-platform.md), `NewCliCommand`, `TextMeasurerGoHarfbuzz`, `CachingTextMeasurer`, and `ExhaustiveTypesettingScorer` moved to `public/app/commands/finddivisions`, and dead `TypesettingScorer`, `TickResult`, and `GenerateTicksNaive` were removed. Core `finddivisions` retains only `TextMeasurerI` and drops its CLI, font-shaping, and raster-drawing dependencies. `NotationScorer` gained `LabelExtentPx` for vertical axes.
