---
type: adr
status: proposed
date: 2026-12-13
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0419: Text measured on the Go side — shaped with the host's font files, in the canvas's vocabulary, with an estimate that says it is one

## Context

Layout code on the Go side decides things that depend on how large a text
will be when the host draws it: where a point's label goes, which tick
labels a band keeps, where a label is cut, how wide a gutter is. It has to
decide within the frame, and it had two sources.

- **The house estimate**: 0.62 of the font size a glyph, a full em for an
  East Asian wide one. Synchronous, and wrong by an amount that depends on
  the text: narrow for capitals, wide for lower-case text and digits.
  Several widgets carry a ratio of their own beside it.
- **The host's measurement** (`MeasureText`, `MeasureTextSize`): the right
  figure, written into a databinding at the end of the frame, so a frame
  late, and bound again every frame. A widget that uses it lays out twice,
  once on an estimate.

Three facts shape what else is possible.

The host does not size a text as a sum of its characters. It picks a face
for each grapheme from the family's chain, shapes each run of one face —
pairs kern, sequences form ligatures, marks attach — and rounds the
result to 1/32 of a point. A table of per-character advances cannot
reproduce that.

The Go process knows the files. The launcher resolves the font files and
passes them to the client ([package `hostfonts`](../../public/thestack/imzero2/hostfonts)),
and a Go port of the shaper the client uses is already a dependency of
the module.

The browser canvas has a vocabulary for this that chart code elsewhere is
written against: `TextMetrics`, with the advance width, the box of the
ink and the box of the font as separate figures, and, as a proposal that
no browser ships as of 2026-12, a shaped text whose clusters, and the
mapping between a position in the text and an advance along it, can be
read.

A fourth fact is a defect the work found: texts drawn in the monospace
face — tick labels, ids, readouts — were sized with the estimate for the
proportional one.

## Design space (QOC)

**Question.** Where does a Go layout get a text's size within the frame?

**Options.**

- **O1** — the estimate, as before.
- **O2** — the host's measurement behind a cache, a frame late.
- **O3** — a table of each face's advances fetched from the host once,
  summed in Go.
- **O4** — the text shaped in Go with the host's font files.
- **O5** — a measuring call that the host answers within the frame.

**Criteria.**

- **C1** — the answer is there in the frame that asks, the first included.
- **C2** — the answer is what the host draws: kerning, ligatures, the face
  a character falls back to.
- **C3** — more than a width: where each cluster lies, how far the ink
  reaches.
- **C4** — works on every host, whatever faces it draws in.
- **C5** — no new traffic between Go and the host.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 | O5 |
|----|----|----|----|----|----|
| C1 | ++ | −− | +  | ++ | −− |
| C2 | −− | ++ | −  | ++ | ++ |
| C3 | −− | −  | −  | ++ | +  |
| C4 | ++ | ++ | +  | −  | ++ |
| C5 | ++ | ++ | −  | ++ | −− |

O4 is chosen, with O1 where O4 cannot answer and O2 left in place for the
callers that have it. O5 fails on the render loop: a frame's commands are
a stream the host replays, and a call that waits for the host inside the
frame is the wait the fetcher rule exists to forbid. O3 is O1 with better
constants: it has the advances and none of the shaping. O4's cost on C4 is
SD4 and SD5.

## Decision

### SD1 — One package answers, and it has no dependencies

[Package `textmetrics`](../../public/thestack/imzero2/textmetrics) is what
a layout imports. It answers the width of a text in a face at a size, lays
a line out into its clusters and its ink, gives a face's ascent, descent
and line height, and cuts a text to a width. It imports the standard
library only, so a widget of any tier and any target can use it.

Its source of exact figures is a `MeasurerI` installed at run time. Without
one it answers with the estimate, which is the whole of its behaviour in a
unit test.

### SD2 — The vocabulary is the canvas's

The names and the distinctions follow the canvas: the width is the
advance, the ink box is a separate figure from it, the font's ascent and
descent are separate from both, and a shaped line exposes clusters and the
two mappings between a position and an advance. The package's
documentation holds the table of correspondences. A layout written
against it reads the same against a canvas.

Two differences are deliberate: positions are byte offsets into the Go
string, where the canvas counts UTF-16 code units, and the alignment point
is always the text's start on its alphabetic baseline, where the canvas
has it follow `textAlign` and `textBaseline`. An anchor is the caller's
arithmetic over the width, as it is for `PaintText`.

Left out because the host has no counterpart: letter and word spacing,
font features, variations, and the reordering of bidirectional text.
Laying out more than one line is not the package's: it measures a text
with line breaks as its widest line, and wrapping is built on it by its
callers.

### SD3 — The shaper repeats the client's steps over the client's files

[Package `hostshape`](../../public/thestack/imzero2/textmetrics/hostshape)
is the `MeasurerI` for a host whose font files this process can read. It
does what the client does: the face of each grapheme is the first in the
family's chain that has its first character; each run of one face is
shaped on its own, with the shaper's default features; an advance is
scaled by the font size and the face's configured scale; the sum is
rounded to the client's grid. A tab and the two thin spaces take the
client's widths, which are multiples of a space and not the glyph's own.

The client shapes with a Rust port of HarfBuzz and this package with a Go
port. That the two agree is a property to test, and SD6 is the test.

### SD4 — A text the shaper cannot answer for is refused, and the estimate says so

The shaper refuses, and does not guess, when the client would draw
something this process does not hold: a character in none of the files,
which the client draws in a face built into it; a chain whose own face
has no file; and the invisible characters the client sizes by a rule of
its own. The package then answers with the estimate.

Every answer that has room for it carries `Exact`. A caller that fits to
the pixel checks it; a caller that budgets does not need to.

### SD5 — Whoever gives the client its faces installs the shaper over the same ones

The launcher that starts the client installs the shaper over the files
and scales it passes. It installs nothing when the client is told to draw
in the faces built into it (`IMZERO2_IDS_FONTS`), since the files are then
not what is drawn.

In a browser tab nothing is launched and there are no files: the page's
worker fetches the bundle's faces and copies them into the Rust host. It
copies the same bytes into the Go module, through an export the module
offers (`font_buf`), before the module is set up, and the tab's program
installs the shaper over them. The two halves therefore hold the same
set: a face the bundle lacks, or that the page's address replaces, is
missing or replaced for both. A module without the export, or a worker
that does not call it, leaves the tab on the estimate.

The measurer is one for the process, as the faces are.

### SD6 — The agreement with the host is a scene

The gallery's text metrics demo measures a set of texts both ways, in both
faces at several sizes, and states the widest difference over the texts Go
called exact; its scene fails when a width or a row height differs by more
than the client's rounding. The set is chosen for what makes a width more
than a sum: kerning pairs, ligatures, marks, characters from the faces
behind the main one, tabs and thin spaces, and two texts the shaper must
refuse.

### SD7 — The shared seam answers from the package, and a caller names the face it draws in

`pointlabel.TextWidth`, implot's `EstimateTextWidth`, `Elide` and `Wrap`,
and the legend's default width answer from the package, for the
proportional face. A text drawn in the monospace face is measured in the
monospace face: implot's tick labels, tags and readouts, the legend when
its style says so, the risk matrix's and the impact tolerance chart's
numbers, and a graph view set to monospace.

implot's functions keep "Estimate" in their names. Elision cuts between
clusters and measures what it returns, so the cut text fits by the same
figure the space was sized with.

Widgets that carried a ratio of their own for the width of a text they
paint are moved to the same figures (M3): the timeline's lane hints,
tooltips and brush caption, the time scrubber's labels, the waveform
player's region labels, the spectrum display's gutter, the leeway lens,
the map's attribution plate, and the first-frame widths of the gauge's
readout, the colour scale's tick labels and a note of the inscribe
overlay, which the host's answer replaces a frame later.

Three kinds of estimate stay, each for its own reason. A row height
estimated from a count of wrapped lines before the row is measured (the
chat view) is corrected by the measurement, and wrapping a long text to
find it would cost more than the estimate saves. A budget of runes that
decides where a text is cut (the card grid) needs a cut by width in its
place, which is a change to that widget's layout. And the SQL editor's
scroll width is over-reserved on purpose, since the face its text is
edited in is the host's choice.

### SD8 — A row's height is the line height on the pixel grid

The client rounds the height of a row to a whole device pixel, so the
height of a one-line text depends on the screen's scale, which the
figures of a face do not. `FontMetrics` carries the unrounded line height
and a method that rounds it for a scale.

### SD9 — A running host is asked once whether it agrees

SD6 is a scene, run where scenes are run. On every host — the desktop and
headless hosts, and the tab — the first frames ask the client to measure a
few texts, in both faces at two sizes, and compare its widths with the
shaper's (package `hostcheck`). When one differs by more than the client's
rounding, the measurer is removed and a warning names the text: a layout
is built to tolerate the estimate, and is not built to tolerate a figure
that is called exact and is not. Agreement is logged at info level. The
check costs a handful of measuring commands in the frames before the
client's first answer and nothing after.

It is a sample, not a proof: it compares the texts it asks about.

## Alternatives

The design space above holds the options and why each lost. Two smaller
ones:

- **Renaming implot's `Estimate*` functions** now that they measure. Not
  done: the rename reaches every caller for no change in behaviour.
- **The canvas's `measureText` as the tab's measurer.** It is in the tab
  and needs no bytes handed over, but it measures with the browser's
  shaper and the browser's rounding, and the tab's text is drawn by the
  client. It would be a second approximation where the shaper is the
  thing itself.
- **The Go module fetching the bundle's faces itself.** A second fetch of
  the same files, by a party that does not know which face the page's
  address replaced, and a wait before the first frame that the worker has
  already paid.
- **Measuring through the existing single-face measurer** in
  `finddivisions`. It shapes one face in one script and knows nothing of
  the chain, the scales or the client's rounding; the shaper here is a
  different thing built on the same library.

## Consequences

**Positive**

- A label's box is the label's size in the first frame it is drawn, and a
  layout no longer runs once on a guess and once on the answer.
- The estimate's error was not uniform, so layouts built on it were tuned
  with slack. Boxes, gutters and elisions now follow the text.
- A layout can ask for more than a width: where to cut without splitting a
  cluster, where a caret falls, how far the ink reaches, where each
  cluster sits. Text along a path and labels fitted by their ink are
  built from these (M5).
- Monospace texts are sized as monospace.

**Negative**

- The shaper is the client's layout rule written a second time. A change
  of the client's text layout — a new special case, a change of rounding,
  letter spacing in a style — moves the two apart. The scene says so
  where it is run; SD9 says so on a running host for the texts it
  samples, and a difference outside them is drawn wrong until someone
  sees it.
- A tab holds each face twice, once in each module's memory, and the Go
  module parses the first face of each. For a fallback face that is a
  collection covering several scripts this is the larger part of the
  bundle, a second time.
- Unit tests of the widgets see the estimate. The exact path of a widget's
  layout is exercised by scenes and by eye, not by the default test lane.
- Layouts move by the estimate's error: a label that was dropped fits and
  one that fitted is dropped, and committed captures of plots change.
- Shaping costs time on the Go side. The width cache makes a text asked
  for every frame cost a map lookup; the first frame of a crowded plot
  shapes each label once.
- The measurer is a process global. A process that served two hosts with
  different faces would measure for one of them.
- Emoji and any other text the client draws from a face built into it
  stay estimates, on every host.

## Verification plan

- **Default lane.** `textmetrics`: the estimate, the cache, a line's
  mappings and elision, against a stand-in measurer. `hostshape`:
  properties of the shaper over the faces the repository carries — a
  monospace line is its count of characters, clusters cover the text, a
  mark joins its base, a character is measured in the first face that has
  it, what is refused — and, where the usual system face is installed,
  that a pair kerns.
  `hostcheck`: what it asks about and what it does with the answers,
  with the answers written in by the test.
- **Scene.** `text-metrics` in the widget gallery: SD6.
- **Integration lane.** The tab's bundle, built with the faces the
  repository carries, is opened in a headless browser, and the test waits
  for SD9's line saying that all its texts agree: the hand-over, the
  shaper under the tab's target, and the two ports in the browser's build
  of the client.
- **Gap.** Nothing in the default lane compares a figure with the
  client's. The scene needs the font files fontconfig resolves, and
  fails, rather than skips, where they are missing.

## Milestones

- **M1 — The package, the shaper and the launcher's install** ✓
- **M2 — The shared seam, and each caller's face** ✓
- **M3 — The widgets that carry a ratio of their own** ✓ (the three kinds
  SD7 names stay as they are)
- **M4 — A measurer for the browser tab, and a check on a running host** ✓
- **M5 — Layouts that use clusters and ink**: text along a path, rotated
  tick labels, boxes fitted by ink
- **M6 — The bold face**

## Open questions

- **Q1 — Whether the callers of `MeasureText` move here** (O2 stays for
  them as built), and whether the opcode is then kept only for the texts
  SD4 refuses and for SD9.
- **Q2 — Whether a tab should be spared the second copy of a large
  fallback face**, by a table of which characters it has in place of its
  bytes, at the price of estimating the texts that reach it.

## Status

Proposed — awaiting review by the code owner.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0149](./0149-implot-core-port-painter-lane.md) — §SD6, the measurement the plot port deferred.
- [ADR-0248](./0248-imzero2-scenes-one-runner-and-assertions-in-the-trace.md) — scenes, and assertions in the trace.
- [ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md) (proposed) — §SD6, where the launcher's font files became known to the Go side.
- HTML Living Standard, *The canvas element*, `TextMetrics` — the vocabulary of SD2.
