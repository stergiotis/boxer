---
type: adr
status: accepted
date: 2026-12-13
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0419: Text measured on the Go side — shaped with the host's font files, in the canvas's vocabulary, with an estimate that says it is one

## Context

Go layout code makes sizing decisions within each frame based on how wide drawn
text appears: placing point labels, choosing which tick labels fit, deciding
where to elide text, and sizing gutters. Previously, it relied on two sources:

- **The fixed estimate**: 0.62 em per glyph and 1.0 em for East Asian wide
  characters. It is synchronous, but its error varies with the text (too narrow
  for uppercase letters, too wide for lowercase text and digits). Several
  widgets kept ad-hoc ratios beside it.
- **Host measurements** (`MeasureText`, `MeasureTextSize`): exact values
  written into a databinding at the end of the frame. Because answers arrive a
  frame late and rebind every frame, widgets using them lay out twice, starting
  with a guess.

Three facts enable synchronous exact measurement in Go.

First, the host does not sum fixed per-character widths. It selects a font face
per grapheme from the family's fallback chain, shapes each same-face run
(applying kerning, ligatures, and mark attachment), and rounds to 1/32 of a
point. A flat table of character advances cannot match that result.

Second, the Go process already has the font files. The launcher resolves them
for the client via
[`public/thestack/imzero2/hostfonts`](../../public/thestack/imzero2/hostfonts),
and a Go port of the HarfBuzz shaper is already in `go.mod`.

Third, HTML Canvas defines a standard vocabulary (`TextMetrics`) that separates
advance width, ink bounding box, and font box. A draft extension (unshipped in
browsers as of 2026-12) adds shaped cluster spans and offset-to-advance
mappings.

The investigation also surfaced a bug: monospace text (tick labels, ids, and
numeric readouts) was being sized with the proportional estimate.

## Design space (QOC)

**Question.** How should Go layout code obtain text metrics within the current
frame?

**Options.**

- **O1**: keep the fixed estimate.
- **O2**: cache host measurements, accepting one-frame latency.
- **O3**: fetch a per-character advance table from the host once and sum in Go.
- **O4**: shape text in Go using the host's font files.
- **O5**: add a synchronous host RPC that measures text mid-frame.

**Criteria.**

- **C1**: accurate metrics are available on the first frame.
- **C2**: metrics match host rendering (kerning, ligatures, fallback faces).
- **C3**: exposes cluster boundaries and ink extents in addition to width.
- **C4**: works on every host regardless of which fonts it uses.
- **C5**: adds zero per-frame traffic between Go and the host.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 | O5 |
|----|----|----|----|----|----|
| C1 | ++ | −− | +  | ++ | −− |
| C2 | −− | ++ | −  | ++ | ++ |
| C3 | −− | −  | −  | ++ | +  |
| C4 | ++ | ++ | +  | −  | ++ |
| C5 | ++ | ++ | −  | ++ | −− |

O4 is chosen, with O1 as an explicit fallback when shaping cannot answer and O2
kept for callers that already use it. O5 violates the render loop: frame
commands stream asynchronously to the host, so blocking mid-frame breaks the
non-blocking render rule. O3 improves constants over O1 but misses all shaping.
SD4 and SD5 address O4's cost on C4.

## Decision

### SD1 — One package answers, with no external dependencies ✓

Layout code imports
[`public/thestack/imzero2/textmetrics`](../../public/thestack/imzero2/textmetrics).
It computes text width for a face and size, shapes a line into clusters and ink
bounds, exposes font ascent, descent, and line height, and elides text to a
width. It imports only the Go standard library plus repository metadata
([`public/packageprops`](../../public/packageprops)), with zero external or
runtime dependencies, so widgets of any tier and target can import it.

Exact measurements come from a `MeasurerI` installed at runtime. Without one
(for example, in unit tests), the package falls back to its built-in estimate.

### SD2 — The vocabulary is the canvas's ✓

Names and concepts match Canvas `TextMetrics`: advance width, ink extents, and
font ascent/descent stay distinct, and a shaped line exposes clusters plus
bidirectional position-to-advance mappings. Package documentation lists the
exact mapping so layout code written for Canvas translates directly.

Two differences are intentional:

- positions are UTF-8 byte offsets into Go strings instead of UTF-16 code
  units;
- the alignment origin is always the start of the text on the alphabetic
  baseline instead of following `textAlign` and `textBaseline` (callers compute
  anchor offsets from width, matching `PaintText`).

Features with no host counterpart are omitted: letter and word spacing, font
features, variations, and bidirectional reordering. Multi-line layout stays
outside the package: `textmetrics` measures multi-line input as its widest
line, and callers build wrapping on top.

### SD3 — The shaper repeats the client's steps over the client's files ✓

[`public/thestack/imzero2/textmetrics/hostshape`](../../public/thestack/imzero2/textmetrics/hostshape)
implements `MeasurerI` when font bytes are available in Go. It mirrors client
layout step by step:

- pick the first face in the family chain containing each grapheme's leading
  character;
- shape each same-face run with default HarfBuzz features;
- scale advances by font size and the face's configured scale, rounding the sum
  to the client's 1/32 pt grid;
- size tabs and thin spaces as the client's multiples of a space advance.

Because the client uses a Rust port of HarfBuzz and `hostshape` uses a Go port,
agreement is tested directly in SD6 and checked at runtime in SD9.

### SD4 — A text the shaper cannot answer for is refused, and the estimate says so ✓

The shaper refuses instead of guessing whenever the client would render
something Go lacks. That covers characters missing from all loaded font files
(drawn from built-in client faces), a chain whose primary face has no file, and
invisible characters sized by client-specific rules. When refused,
`textmetrics` falls back to its estimate.

Every result type with room for metadata includes an `Exact` flag. Callers
fitting to the pixel inspect `Exact`; callers budgeting coarse space can ignore
it.

### SD5 — Whoever gives the client its faces installs the shaper over the same ones ✓

The launcher installs `hostshape` using the exact font files and scales it
passes to the client. When `IMZERO2_IDS_FONTS` instructs the client to use its
built-in fonts, the launcher installs no shaper because disk files no longer
match what the client draws.

Browser tabs have no launcher and no disk files: the page worker fetches the
bundle's font files, copies them into the Rust host, and copies the same bytes
into the Go module via a `font_buf` export before app setup. The tab program
then installs `hostshape` over those bytes. Both halves therefore share the
exact same faces, including missing faces or URL-overridden faces. A module
lacking `font_buf`, or a worker that skips it, stays on the estimate.

One process-wide measurer serves the process, matching the single client font
set.

### SD6 — The agreement with the host is a scene ✓

The gallery's `text-metrics` demo measures a curated test set both in Go and on
the host across proportional and monospace faces at multiple sizes, reporting
the maximum delta across texts Go marked exact. Its scene fails if any width or
row height differs by more than the client's rounding tolerance. The corpus
targets shaping edge cases: kerning pairs, ligatures, combining marks, fallback
faces, tabs and thin spaces, plus two inputs the shaper must refuse.

### SD7 — Shared width helpers answer from the package, and callers name the face ✓

`pointlabel.TextWidth`, `implot`'s `EstimateTextWidth`, `Elide`, and `Wrap`,
and default legend widths call `textmetrics` with the proportional face.
Monospace text measures against the monospace face: `implot` tick labels, tags,
and readouts, monospace legends, risk-matrix and impact-tolerance numbers, and
monospace graph views.

`implot` keeps `Estimate` in its exported names to avoid unnecessary churn.
`Elide` cuts on cluster boundaries and measures the result so elided labels fit
their allotted width accurately.

Widgets under
[`public/thestack/imzero2/egui2/widgets`](../../public/thestack/imzero2/egui2/widgets)
that previously held per-widget character ratios moved to `textmetrics` (M3).
This covers time-series and audio annotations (lanes, tooltips, scrubbers,
regions, gutters), map and lens overlays, and first-frame widths for gauges,
colour scales, and callout notes before host measurements replace them a frame
later. `cardgrid` also moved to `textmetrics` for width-based wrapping and
elision.

Two kinds of estimate remain, each for a distinct reason:

- `chatview` estimates row height from wrapped line counts before host
  measurement corrects it; pre-wrapping long messages in Go would cost more
  than the initial estimate saves.
- `sqledit` intentionally over-reserves horizontal scroll width because the
  host selects the editor's font face.

### SD8 — A row's height is the line height on the pixel grid ✓

The client rounds single-line row height to whole device pixels, so rendered
height depends on screen scale while raw font metrics do not. `FontMetrics`
exposes the unrounded `LineHeight` alongside a method that rounds it for a
given scale factor.

### SD9 — A running host is asked once whether it agrees ✓

SD6 runs where scenes run. On every live host (desktop, headless, and browser
tab),
[`public/thestack/imzero2/textmetrics/hostcheck`](../../public/thestack/imzero2/textmetrics/hostcheck)
uses the first frames to ask the client for measurements on a small probe set
in proportional and monospace faces at two sizes. It compares both widths and
single-line heights (`MeasureTextSizeBind` against `LineHeight`) with the
shaper's output.

If any probe differs by more than the client's tolerance, `hostcheck` uninstalls
the measurer and logs a warning naming the text: layouts tolerate marked
estimates better than wrong values claimed to be exact. Agreement logs at info
level. The check sends only a handful of measurement commands before the first
answer and costs nothing afterwards. It is a runtime spot check over its sample
texts, not an exhaustive proof.

## Alternatives

The QOC table above compares the five main architectural options. Four narrower
choices were also rejected:

- **Rename `implot`'s `Estimate*` functions once they shape.** Touches every
  caller for zero behavioural gain. Rejected.
- **Use browser Canvas `measureText` in tabs.** Avoids copying font bytes into
  Go, but measures with the browser's shaper and rounding while the Rust client
  draws the pixels. Rejected.
- **Have the Go wasm module fetch font files itself.** Duplicates network
  fetches, misses URL-overridden faces known to the page, and delays the first
  frame. Rejected.
- **Reuse the single-face measurer in `finddivisions`.** Shapes only one face
  in one script without fallback chains, face scaling, or client grid rounding.
  Rejected.

## Consequences

### Positive

- Label boxes fit accurately on the first frame, removing estimate-then-reflow
  jitter.
- Boxes, gutters, and elisions match actual text width without padded slack for
  non-uniform estimate error.
- Layouts gain cluster boundaries, caret mapping, and ink bounds for advanced
  placement (M5).
- Monospace text measures as monospace.

### Negative

- `hostshape` duplicates the client's layout rules in Go. Any change to client
  text layout (new special cases, rounding changes, or letter spacing) causes
  drift. Scenes catch it in CI and SD9 catches sampled mismatches at runtime,
  but unsampled mismatches go unnoticed until seen.
- Browser tabs hold font bytes twice (once in Rust and once in Go), and Go
  parses the first face of each file, including large multi-script fallback
  collections.
- Default unit tests run against the estimate; exact widget layouts are
  verified by scenes and visual inspection.
- Switching from estimates to exact widths shifts label placement and updates
  committed plot captures.
- Shaping adds Go CPU work on the first frame of a crowded plot; subsequent
  frames hit the width cache.
- Because the measurer is process-global, a single process serving two hosts
  with different font sets measures accurately for only one.
- Emoji and other glyphs drawn from built-in client faces remain estimates on
  every host.

## Verification plan

- **Default lane.** `textmetrics` tests cover estimation, caching, line
  mappings, and elision against a stub measurer. `hostshape` tests verify
  shaper properties over repository fonts (monospace character linearity,
  cluster coverage, combining mark attachment, fallback chain order, and
  refusal cases), plus kerning when the standard system face is installed.
  `hostcheck` tests verify probe generation and mismatch handling using fake
  host answers.
- **Scene.** `text-metrics` in the widget gallery verifies SD6.
- **Integration lane.** Opens the browser tab bundle (built with repository
  fonts) in headless Chromium and waits for SD9's info log confirming all probe
  texts agree, verifying font transfer and cross-port HarfBuzz parity under
  wasm.
- **Gap.** The default lane does not compare against a live client. The
  `text-metrics` scene requires fontconfig-resolved font files and fails instead
  of skipping when absent.

## Milestones

- **M1 — The package, the shaper, and the launcher's install.** ✓
- **M2 — Shared width helpers and each caller's face.** ✓
- **M3 — Widgets that held a ratio of their own.** ✓ The two remaining estimate
  kinds named in SD7 (`chatview` and `sqledit`) stay as they are.
- **M4 — A measurer for the browser tab and a check on a running host.** ✓
- **M5 — Layouts that use clusters and ink.** Rotated tick labels in `implot`
  and cluster-based wrapping and elision in `cardgrid` and `implot` have
  landed; text along a path and ink-fitted boxes remain future work.
- **M6 — The bold face.** ✓ `FaceBold` is supported in `textmetrics` and
  `hostshape`; `hostcheck` and the `text-metrics` demo still probe proportional
  and monospace until `MeasureText` adds a bold parameter.

## Open questions

- **Q1: Whether existing callers of `MeasureText` migrate to `textmetrics`**
  (O2 remains in place for them), leaving the opcode solely for SD4 refusals
  and SD9 probes.
- **Q2: Whether a tab should avoid keeping a second copy of a large fallback
  face** by passing a character-coverage table instead of full font bytes,
  falling back to estimates for characters hitting that face.

## Status

Accepted 2026-12-26. Sub-decisions `SD1`–`SD9` and
milestones `M1`–`M4` and `M6` are implemented; `M5` is partial (rotated tick
labels in `implot` and cluster-based wrapping and elision in `cardgrid` and
`implot` are shipped, while text along a path and ink-fitted boxes remain
future work). Follow-up questions `Q1` and `Q2` remain deferred.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0149](./0149-implot-core-port-painter-lane.md): §SD6, the text measurement deferred by the plot port.
- [ADR-0248](./0248-imzero2-scenes-one-runner-and-assertions-in-the-trace.md): headless scenes and trace assertions.
- [ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md): §SD6, where launcher font files became exposed to Go.
- HTML Living Standard, *The canvas element*, `TextMetrics`: source vocabulary for SD2.
