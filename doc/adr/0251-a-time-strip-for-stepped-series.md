---
type: adr
status: accepted
date: 2026-09-20
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0251: a time strip for stepped series

## Context

A vector-field flow layer ([ADR-0249](./0249-vector-fields-on-the-map-particles-over-a-batched-segment-opcode.md))
displays one instant from a multi-step time series. The initial control in the
gallery demo and in play's Vector field pane
([ADR-0250](./0250-a-sql-backed-vector-field-source-and-plays-vector-field-pane.md))
was a step-index slider paired with a play checkbox. That control hid three
facts users need when inspecting a lazily loaded series:

- **Which steps merit inspection:** forecasts span dozens of steps, and peaks
  such as an arriving weather front can only be found by visiting every step.
  Against a database-backed source, each visit triggers a query.
- **Whether a step is already loaded:** the flow layer caches only the two
  steps bracketing the current display time and drops the rest. The layer knew
  whether each step was cached, loading, or missing, but showed none of that on
  the control.
- **How steps are spaced in time:** forecast cadences change over the horizon
  (ADR-0249 §SD1: hourly early on, then three-hourly). An index slider spaces
  steps uniformly, so identical pointer drags cover different durations.

Playback had a separate bug: it advanced on wall time even when the next step's
data had not arrived. Against a slow source, the map rendered only one side of
a two-step blend and jumped once the other arrived.

Boxer already had several pieces needed for a dedicated control: a calendar tick
layout ([`public/math/numerical/timeticks`](../../public/math/numerical/timeticks)),
an axis painter, and the painter-lane input handling of the audio waveform
player ([ADR-0208](./0208-audio-waveform-player-widget.md)). Existing widgets
did not fit directly: the timeline widget
([ADR-0043](./0043-imzero2-timeline-widget.md)) plots continuous events on a
zoomable axis without a playhead, while the waveform player's transport is tied
to an audio sink.

A comparative [time-scrubber survey](../adr-background-work/time-scrubber-survey.md)
of meteorological loops, scientific visualizers, GIS viewers, and robotics
timelines catalogues recurring scrubbing, playback, and accessibility failures;
its §6 defect table informs the requirements in SD2 through SD10.

## Decision

We will add a reusable widget, **timescrubber**, that plots a stepped series on
a true time axis with per-step load states and optional per-step value bars,
owns the playback transport, and remains agnostic to what each step represents.
The flow gallery demo and play's Vector field pane adopt it, with play supplying
per-step speed summaries computed over the current map viewport.

### Subsidiary design decisions

#### SD1 — steps sit at their own instants ✓

Steps are positioned at their true timestamps along a calendar axis, with the
coarser time unit labelled at the start of the strip. The playhead position
stays a fractional step index matching the flow layer, interpolated linearly in
time between adjacent steps so the strip and flow layer agree on fractional
progress across each interval. Series whose timestamps do not strictly increase
have no time axis and fall back to uniform spacing by index.

#### SD2 — the caller describes the steps every frame; the widget holds no data ✓

Each step consists of a timestamp, a load state (`idle`, `held`, `loading`, or
`missing`), and optional `Value` and `Peak` floats. The caller passes a fresh
slice every frame. Because the widget caches no caller data, it requires no
invalidation protocol, and consumers with different data (or none, as in the
gallery demo) need no adapter layer.

Bar heights scale to the largest `Value` in the series so users can spot where
the series peaks relative to itself. Absolute magnitudes come from the bar
colour (via a caller-supplied palette function, allowing play to reuse the map's
speed palette) and from the hover readout. A `Peak` exceeding the maximum
`Value` is drawn clipped at the top with a cap marker, and the hover readout
displays its exact number. Scaling bars to `Peak` instead of `Value` would push
mean bars down to the bottom of the strip whenever gusts far exceed averages.

Because the caller supplies the full step slice every frame, the widget detects
when step timestamps change. When a series reloads or shifts, the widget moves
the playhead back to the timestamp it was previously showing (snapping to the
nearest step while paused, or keeping its fractional position while playing). A
series refresh therefore preserves the viewed instant instead of jumping to an
unrelated index (preventing step-list refresh resets, survey §6 row 41).

#### SD3 — the transport is a value type, and playback waits for data ✓

`Transport` is a pure value struct holding position, playback rate (in steps per
second), mode (`loop`, `bounce`, or `once`), and optional loop range. It reads
no system clock and performs no drawing; the widget advances it by measured
frame delta time, and unit tests drive it directly with numeric deltas.

Playback enters the interval between two steps only when both endpoints are
ready, waiting otherwise. While waiting, the playhead holds *just inside* the
interval instead of sitting exactly on the current step: an exact-step position
asks the flow layer for only that single step, which would deadlock waiting for
the next step to load. Holding just inside requests the two-step bracket while
continuing to display the current step. Once playback enters a bracket with both
ends ready, it finishes the bracket without stopping if an endpoint is evicted
mid-blend.

Dragging or stepping the playhead stops playback, following the waveform player
(ADR-0208): users seeking a discrete step want to inspect where they released
it, whereas resuming playback immediately would advance past their target. The
readiness check applies wherever playback starts, including mid-bracket starts
whose far endpoint is still loading.

- **Dwell:** playback pauses on the final step for `Dwell` seconds before
  wrapping in `loop` mode or reversing at either end in `bounce` mode, so the
  endpoint stays visible for more than one frame. Meteorological loop viewers
  typically cap dwell around 2.5 s; the default here is 1 s.
- **Look-ahead enumeration:** `Transport.Ahead` lists upcoming steps in exact
  playback order across loop wraps and bounce turns using the same stepping
  logic as `Advance`, preventing loader and playhead order mismatches (survey §6
  row 3). SD9 consumes this list.
- **Settled position events:** `Events.Settled` fires on the frame the position
  comes to rest after a drag release, click, key press, button click, or whole
  step reached during playback. Query-backed consumers act on `Settled` without
  adding separate debounce timers, and updating it across every input path keeps
  consumers synchronized after programmatic or keyboard moves (survey §6 row
  43).
- **Explicit wait status:** while waiting for data, the readout names the
  awaited step, shows wait duration, and displays the achieved step rate when
  waiting pulls it below the selected rate. The widget imposes no timeout of its
  own; only the caller marks a step `missing`, and playback skips missing steps
  without stalling.

#### SD4 — play's bars are the field's speed inside the view ✓

`sqlfield.Source.Summarize` computes a per-step mean and maximum speed inside
the current map bounds in a single SQL statement, prepared per relation
alongside the window query (ADR-0250 §SD3). The mean is weighted by the cosine
of latitude so denser high-latitude grid cells do not dominate the average.
Because the summary reads every step while a window query reads one, grid nodes
are decimated to match the map viewport. The reported maximum therefore
reflects those sampled nodes instead of the full un-decimated grid.

Play requests one summary each time the map viewport settles. The source tags
each statement context with its query purpose so play's query executor
(which supersedes in-flight queries by stable identity) never lets a summary
cancel a window fetch or vice versa.

#### SD5 — a range is local to playback ✓

Dragging along the top band of the strip sets a loop range that bounds playback
and the First/Last controls; double-clicking the band clears the range. The
initial press position decides whether a drag edits the range or scrubs the
playhead. The range stays local to the widget and is not published as a reactive
signal (see *Deferred*).

The top band handles range gestures exclusively. Clicking the band never seeks
the playhead, so a double click to clear the range cannot trigger an unintended
seek (avoiding click/double-click collisions, survey §6 row 31). A drag shorter
than one step neither creates a sliver range nor clears an existing one (survey
§6 row 32). Existing ranges can be adjusted by dragging either edge (clamped at
the opposite edge without swapping handles) or by dragging the interior body to
slide the whole span; pressing Escape restores the prior range.

`In` and `Out` buttons and keyboard shortcuts set range endpoints at the
playhead, offering a non-drag pointer path (WCAG 2.5.7) and a visible entry
point (survey §6 row 33). Setting a range that already encloses the playhead
leaves the playhead untouched (survey §6 row 26).

#### SD6 — load state by shape, labels by spacing ✓

Bar colour encodes data magnitude, so step load state uses distinct geometric
markers below the baseline (WCAG 1.4.1 and the scented-widgets rule against
overloading colour). `held` draws a filled notch, `idle` a short tick, `loading`
an outlined notch, and `missing` a cross. Loads younger than a few hundred
milliseconds omit the `loading` indicator to avoid flicker on fast fetches.

Every standalone timestamp label includes the time zone, and label precision
derives from the series' smallest step spacing instead of the current value.
Fixed precision prevents label widths from jittering during scrubbing and
guarantees that adjacent steps print distinct labels (survey §6 rows 11, 12, and
57).

Inapplicable buttons stay visible in disabled state so the row layout never
shifts; series with fewer than two steps disable the entire transport (survey §6
rows 59 and 61). A legend at the end of the label row names the bar and cap
quantities.

#### SD7 — keys, and an exact entry ✓

When focused, the strip handles the following keyboard shortcuts:

- `Space`: play or pause.
- `Left` / `Right`: step backward or forward by one step.
- `Shift+Left` / `Shift+Right`, or `PageUp` / `PageDown`: step by a larger
  stride (matching the ARIA slider large-step pattern).
- `Home` / `End`: jump to the first or last step of the active range.
- `Ctrl+Left` / `Ctrl+Right`: jump to the previous or next day boundary.
- `Alt+Left` / `Alt+Right`: jump to the previous or next caller-supplied mark.
- `Shift+Home` / `Shift+End`: set the range `In` or `Out` bound at the playhead.
- `Delete`: clear the playback range.
- `Escape`: cancel an in-progress drag.

`Up` and `Down` remain free for focus traversal. Every button tooltip states its
action and keyboard shortcut.

The readout includes an editable time field applied on `Enter`, snapping to the
nearest step and parsing every timestamp format the strip prints (round-trip
parsing, survey §6 row 58).

Inspecting the strip triggers no data loads: hover previews, snap previews, and
rendering read only the caller's current slice (avoiding hover-triggered fetch
side effects, survey §6 row 48). While dragging the playhead, the strip marks
the step that release will select and displays its value in the readout so
snapping is previewed live instead of jumping unexpectedly on release.

#### SD8 — what a forecast needs from the strip ✓

The strip tints the region before the wall-clock `now` line. The readout prints
the offset from `now` and the duration of the bracket under the playhead (for
example, `"3 h step"`). Playback rate is measured in steps per second, so the
playhead moves faster across a true time axis where step spacing widens. The
readout notes the step unit explicitly so users do not mistake uneven cadence
for speed jitter (survey §6 row 22). A time-proportional playback rate is
deferred.

Alternate calendar days use subtle background shading to show diurnal cycles
along the linear strip. Callers can also supply named timestamp marks (such as a
model run start or analysis cutoff) drawn in the label row and reachable with
`Alt+Left` / `Alt+Right`.

#### SD9 — the flow layer fetches ahead ✓

Originally, `flowoverlay.Layer` held only the two steps around the display time
and discarded all others, forcing a data wait at the start of every new bracket
against a database source. `Layer.SetAhead` accepts the upcoming step list from
`Transport.Ahead`, retains their windows alongside the active bracket, prefetches
them in playback order after the active bracket finishes, and evicts windows
outside both sets. In-flight fetches matching a newly reached display time run
to completion instead of being cancelled. With an empty look-ahead list, the
layer reverts to bracket-only retention. This resolves the `Prefetch` deferral
from ADR-0250.

#### SD10 — many steps, and little room ✓

When steps outnumber horizontal pixel columns, each pixel column aggregates its
covered steps into one bar (tallest `Value`), one cap (tallest `Peak`), and the
worst load state present. Switching between per-step bars and per-column
aggregates depends strictly on strip width and step count, never on playhead
position, and preserves mark semantics across zoom/width changes (survey §6 row
60). `Options.ByIndex` spreads steps evenly regardless of timestamps for series
whose dense region would otherwise be compressed by sparse intervals.

Several options tailor the widget for hosts with tighter space or custom
semantics:

- `Options.Compact`: draws a single horizontal line containing play/pause, the
  state lane with playhead and range, and the compact time readout. It omits
  `Options.Controls` and shows no mode toggle (preserving whatever mode the host
  configured in `Transport`, noting survey §6 row 63 on compact mode
  visibility).
- `Options.Hide`: bitmask hiding individual control groups (stepping buttons,
  play, rate, mode, range buttons, `Now`, time field, and readout). Hiding a
  control group disables its corresponding keyboard shortcuts as well, so a host
  that hides *Clear range* to repurpose the range is not undone by `Delete`;
  pointer gestures on the strip and `Escape` stay active. Rows with no visible
  controls are omitted; `Compact` honours the same bitmask.
- `Options.NoIndices`: removes step and range index numbers (such as `"step 28
  of 40"`) from the readout for hosts whose buckets are not numbered steps (such
  as audit-trail buckets). Timestamps, values, offset from `now`, and step
  length remain, ranges display as timestamps, and series without ordered
  timestamps keep index numbers as their sole identifier. The readout formats
  the range only while range controls are visible.
- `Options.Controls`: injects a host callback at the start of the wrapping
  readout row under the strip (omitted when `Options.Compact` is enabled), for
  hosts that hide the built-in transport because users step through sub-bucket
  items.
- `Options.Unplaced`: hides the playhead marker and clears the time field when
  no item is selected (such as an audit trail with no selected row), preventing
  an unselected state from looking like step zero. Pointer gestures still work
  and reveal the playhead during a drag.

### Milestones

- **M1 — the widget.** ✓ Axis mapping, transport, strip, transport row, keys.
- **M2 — what feeds it.** ✓ `Layer.StepState`, `Summarize` in both test lanes,
  the purpose tag.
- **M3 — adoption.** ✓ The gallery demo and its scene; play's pane, its scene,
  and its help page.
- **M4 — the transport after the survey.** ✓ Dwell, readiness at any start,
  `Ahead`, settled-position events, pure range-editing operations, and timestamp
  preservation across step-list changes.
- **M5 — the strip after the survey.** ✓ SD5's dedicated range band, SD6, SD7,
  SD8, and SD10.
- **M6 — look-ahead.** ✓ `Layer.SetAhead`; adopted by the demo and play's pane.

### Deferred

- **Publishing the range as reactive signals** (`vf_t_from`, `vf_t_to`) so SQL
  queries can aggregate over the chosen span as they do for the Timeline pane.
- **Zooming and panning the strip:** SD10's per-column aggregation handles
  several hundred steps; larger series require a zoomable viewport. That
  viewport needs hard min/max zoom limits, normalized wheel deltas, a
  modifier-free zoom path, an edge marker when the playhead leaves view, and
  follow-scroll that yields during drags (survey §6 rows 36–39, 64, and 65).
- **Accessible slider role on the painted strip:** egui's accessibility tree
  supports slider roles and value text, but imzero2's painter lane exposes no
  way to emit them. Until the IDL adds slider metadata, the transport buttons,
  editable time field, and range buttons provide keyboard and screen-reader
  access.
- **Printable letter shortcuts** (`I`/`O`, `[`/`]`): `keycodes` gained printable
  key capture in [ADR-0279](./0279-imzero2-key-capture-edges-and-printable-keys.md);
  deciding which letters the widget claims from enclosing hosts remains open.
- **Time-proportional playback rate** (advancing by fixed data-time per wall
  second instead of fixed steps per wall second).
- **Live-following playhead mode** that tracks the wall clock automatically,
  requiring explicit enter/leave rules (survey §6 rows 50 and 51).
- **Excluding individual steps** from playback, as in meteorological loop tools.
- **Precomputed summary tables** for `Summarize`, under the same trigger
  ADR-0250 defines for precomputed spatial levels.
- **Interval steps** rendered as duration spans instead of point instants.

## Alternatives

- **Keep the index slider and add transport buttons:** rejected because it
  answers none of the three Context gaps (peak discovery, load state, or uneven
  step spacing).
- **Extend the timeline widget (ADR-0043):** rejected because the timeline
  models continuous events, lanes, and brushing; bolting on discrete step
  states, a playhead, and playback transport would create two widgets inside one
  API.
- **Extend the waveform player (ADR-0208):** rejected because its transport is
  bound to an audio sink and its bars read a peaks pyramid. Only its
  painter-lane input handling was reused.
- **Space steps evenly and draw markers for uneven gaps:** rejected because it
  keeps the slider's flaw where equal pointer drags span unequal intervals.
- **Scale bar heights to the map palette range:** rejected because mean values
  far below the palette ceiling collapse every bar into the bottom fraction of
  the strip, hiding variation across the series.
- **Compute one global summary across the whole field:** rejected because global
  averages over wide meteorological fields vary little from step to step,
  weakening the cue where fields are largest.
- **Let the widget fetch summary values via callback:** rejected because it
  would duplicate query cancellation, request identity, and error handling that
  callers already own.

## Consequences

### Positive

- Users see per-step load state and speed variation across the horizon before
  triggering a query.
- Playback over slow sources displays complete two-step blends or waits with an
  explicit status readout.
- Any stepped series can reuse the widget by describing a slice of steps each
  frame.

### Negative

- Play issues one additional summary SQL statement per settled map viewport,
  scanning the viewport's portion of every step.
- The strip and transport rows consume vertical space above or below the map.
- Because `Summarize` decimates grid nodes, the cap represents a sampled maximum
  even though the strip labels it `"max"`; the help page documents this caveat.

### Neutral

- `flowoverlay.Layer` exposes `StepState`, surfacing cache state it already
  tracked internally.
- Play's Vector field pane replaces its bare step buttons with the transport
  row's named controls.

## Status

Accepted 2026-12-26. All milestones (M1–M6) and
subsidiary decisions (SD1–SD10) are implemented across
[`public/thestack/imzero2/egui2/widgets/timescrubber`](../../public/thestack/imzero2/egui2/widgets/timescrubber),
[`public/db/clickhouse/sqlfield`](../../public/db/clickhouse/sqlfield),
[`public/thestack/imzero2/egui2/widgets/portolan/flowoverlay`](../../public/thestack/imzero2/egui2/widgets/portolan/flowoverlay),
[`apps/play`](../../apps/play), and
[`public/keelson/runtime/trailviewer`](../../public/keelson/runtime/trailviewer).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0249](./0249-vector-fields-on-the-map-particles-over-a-batched-segment-opcode.md): vector-field flow layer and stepped series.
- [ADR-0250](./0250-a-sql-backed-vector-field-source-and-plays-vector-field-pane.md): SQL-backed vector-field source and play's Vector field pane.
- [ADR-0208](./0208-audio-waveform-player-widget.md): audio waveform player whose painter-lane input pattern this widget follows.
- [ADR-0043](./0043-imzero2-timeline-widget.md): continuous timeline widget.
- [ADR-0177](./0177-imzero2-focus-scoped-keyboard-capture.md) and [ADR-0279](./0279-imzero2-key-capture-edges-and-printable-keys.md): focus-scoped keyboard capture and printable key codes.
- [Time-scrubber survey](../adr-background-work/time-scrubber-survey.md): comparative survey and §6 defect catalogue behind SD2–SD10.
