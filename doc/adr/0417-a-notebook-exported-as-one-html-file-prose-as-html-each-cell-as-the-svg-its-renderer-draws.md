---
type: adr
status: proposed
date: 2026-12-10
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0417: A notebook exported as one HTML file — prose as HTML, each cell as the SVG its renderer draws, replayed off the window from a preview

## Context

A notebook ([ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md))
is read in boxer. Its prose and figures read as markdown anywhere, and its
charts nowhere else: a presentation cell is drawn by a renderer, which is
egui drawing code, and every renderer but the view's own two is a result
panel of play. The [positioning page](../explanation/positioning/notebook.md)
lists a reader without the tool as a place other notebooks are ahead.

Four things in the tree bear on an export:

- **The SVG exporter** (`svgexport`) writes what egui is about to paint as
  SVG: text as text, placed per character, with hyperlinks, and textures
  it holds a copy of as images. It names clip paths and embedded fonts by a
  counter that starts again in each export, so two exports placed in one
  HTML document refer to each other's definitions.
- **Capture replay** ([ADR-0281](./0281-window-captures-through-one-policy-enforcement-point.md)
  §SD5) replays opcode bytes into a separate egui context with no input
  and no GPU, and returns the SVG as bytes. The bytes it is given today
  are spans of a recorded live frame; a deferred-block capture writes any
  widget tree into a buffer in the same framing.
- **A markdown-to-HTML renderer** (package `obsidian`).
- **The notebook window's Export… door**
  ([ADR-0415](./0415-minted-documents-one-book-registry-one-reference-one-window-grammar.md)
  (proposed) §SD7), which writes a file through the file broker's save
  dialog.

A widget's size is often settled over frames, between the Go side and the
client: a plot is given the width the client reported for the frame
before, and a table is sent the rows the client reported visible. A probe
on 2026-12-10 measured what that means for a replay. It drew the
`renderers` sample (one cell per play panel and a table) on the GPU-less
host at a 900 pt page and compared each replay with an `ExportSvg` of the
same view after it had settled:

| The stage, before its replay | Against the settled export |
| --- | --- |
| never drawn | every renderer draws, in first-frame sizes (plots at a default width, table columns unfitted); a texture uploaded inside the replay is refused, so the world map is missing; replaying again changes nothing |
| drawn live for ten frames | the same bytes; six frames were not enough |
| drawn live outside the viewport | the same picture, except the two cells that are tables, which hold their first row only |

One replay of the whole sample took 42–56 ms. The sample does not hold the
`kv`, `marks` and `points` renderers, and the probe ran one notebook, in
the dark theme, on one host.

The fonts are large: the vendored proportional and monospace faces are
about 10 MB each as TTF. The faces fontconfig finds on a desktop are
smaller, about half a megabyte each.

## Design space (QOC)

**Question.** Where is the picture of a presentation cell drawn?

**Options.**

- **O1** — each renderer drawn a second time, in HTML and script.
- **O2** — a child process with a client of its own, which draws the
  notebook over real frames and exports it.
- **O3** — a replay of a stage that was never drawn.
- **O4** — a replay of a stage the live client has laid out.

**Criteria.**

- **C1** — a new renderer costs the exporter nothing.
- **C2** — the picture is the one the notebook window shows.
- **C3** — nothing to start or to find when the export runs.
- **C4** — works with nobody watching (a command, a batch).

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | −− | ++ | ++ | ++ |
| C2 | −  | ++ | −− | ++ |
| C3 | ++ | −− | ++ | ++ |
| C4 | ++ | ++ | ++ | −  |

O4 is chosen. O3 fails on the probe's first row. O2 gives the right
picture and needs a second binary beside the host, a process the app
starts, and files the client writes. O4's cost on C4 is that a stage needs
frames on a live client; a command gets them from a headless host (M5).

## Decision

We will export a notebook as one HTML file. The file's flow is HTML made
from the notebook's text; each presentation cell is the SVG its renderer
draws, replayed off the window from a preview the person sees; a table is
an HTML table; and the file is written through the door **Export…**
already writes through.

### SD1 — One file, and what in it is HTML

- **Prose** is rendered from the notebook's markdown. A figure (`val:`
  link) is its stored value as text. An image is embedded; a recording is
  an audio element over its embedded bytes.
- **A presentation cell** is one inline SVG (SD3). It is headed where the
  view heads it: when something is wrong with it.
- **A record cell** draws nothing, as in a report.
- **The head of the page** says what the reading is, in the words of the
  view's status row: sealed under its pin, stale, or not sealed. A cell
  that is stale or refused says so where it stands, and what stands
  between the notebook and being sealed is listed at the foot. The page is
  the stored reading; a live one is deferred (SD8).
- The file loads nothing and runs nothing. It carries a content security
  policy that allows inline style and embedded data and no script. Raw
  HTML in the prose is escaped and a comment is dropped. A link is kept as
  a link only under an allow-list of schemes (`http`, `https`, `mailto`);
  another one in the prose is its text, and in a picture it points
  nowhere.

### SD2 — A table is an HTML table

A `table` cell, and any cell the view falls back to drawing as a grid, is
an HTML `<table>` built from the cell's result: the same columns, the same
gloss for each value, the same tint (`heat`). It is the one cell drawn
twice. The reasons: the grid sends only the rows the client reported
visible, so a table out of view replays as its first row (the probe's
third row); and a table as HTML holds every row, copies into a
spreadsheet, and breaks across printed pages.

A table of more than a bound of rows is cut at the bound, and says how
many rows it holds and how many it shows.

### SD3 — The preview is the stage

**Export as HTML…** opens a tab that shows the notebook as it will be
written: plain, statements hidden, at the page's width, in a pane that
scrolls. The owner chose a preview the person sees over a layout nobody
sees (2026-12-10): it needs no new opcode, and the person reads what will
be written before it is.

**Save…** takes the pictures, over frames, in the tab:

1. The notebook is drawn whole until the bytes it is drawn with repeat for
   a number of frames. That is where a renderer that lays out over frames
   comes to rest (the probe's second row).
2. Each presentation cell that is not a table is then drawn alone, at the
   top of the tab and at the page's width, under the ids the preview draws
   it with. The bytes of each frame are both drawn and kept
   (`TeeStream`), and the cell's stream is taken once it repeats. A cell
   alone and in view is what a widget that sends only the rows it shows
   needs: a renderer may hold such a widget (the `files` listing), and
   out of view it would replay as its first row, as a table does.
3. The streams go to the host (SD5), which replays each. The picture's
   width is the page's, and it ends where the cell's content does.

A stream that never repeats — a renderer that draws the time — is taken
as it stands after a bound of frames. The tab stays in front while the
pictures are taken: a hidden tab's bytes are not drawn, and the picture
is of what was drawn.

### SD4 — What a replay is asked for

The replay takes, beside the bytes: the size of the context it draws in,
so a cell taller than the host's window is whole; whether the picture ends
where the content does, in place of the context's height; the background,
or none; whether fonts are embedded or named (SD6); and a prefix for every
id the SVG defines, so the pictures of one page do not share an id. The
result is bytes, as a capture's is; nothing is written to a file by the
client. The size is an SVG's and a tree's; a PNG keeps the live window's,
which is what its rasterizer is set up for.

A picture that ends where its content does is also as wide as its
content, where that is wider than the context: a row that cannot be made
narrower, or a board whose lanes the window reaches by scrolling. A page
has no scrolling inside a picture, so a scroll area scrolls neither way in
such a replay: it grows to what it holds and cuts nothing, past the height
the window bounds a cell's result to. That holds for an area whose content
was sent whole. A list that sends only the rows in view is a table's, with
a scroller of its own, and a table is not a picture in the page (SD1). The
page scales a picture a little wider than itself to its width, and lets a
much wider one scroll sideways at its own size; in print every picture is
scaled to the paper.

What a renderer draws on a canvas it pans or zooms — a plot, a map, a
graph — is the view the window opens on, and a page cannot move it.

### SD5 — The host renders the stage, through the capture service

An app does not call the replay. It hands its buffers to the host through
its frame context (`RenderStage`, `StageResult`), and the host renders
them through a `runtime/capture` service, in the queue its captures wait
in, so an app's export and a capture in flight do not take each other's
answer. ADR-0281 §SD1 makes that service
the only product path to the renderer, and its §SD7 defers a capture an
app asks for; this is the first.

- **The subject** is the window that asked, and what is rendered is only
  what that window emitted into the buffer. No other window can be in it.
- **The policy** permits a window to render its own stage. An obligation
  with no handler for a stage denies it, as for a capture (§SD3).
- **The label** of the result is the window's.
- **One export is one record**: a line in the host's log with the window,
  the app, the number of pictures, the decision and the digest of what was
  drawn. A row in the capture trail is deferred (SD8).
- A host that cannot replay answers that it cannot, and the window's
  problem board says why.
- Rendering a stage is an optional capability of a capture source
  (`StageSourceI`), and the part that talks to the client is shared
  (`StageReplay`): the window host and the command (M5) are the two
  sources.

### SD6 — Fonts are whole and embedded once

The page declares each face once, whole, and the cells' SVG names the
families (`embedFonts` off). Prose is set in the same faces. Glyph subsets
per cell are what collide (Context), and they repeat the font in every
cell.

The faces are the ones the host started its client with, read from the
same files (package `hostfonts`), and each family's name is read from the
file by the exporter's own rule. A `.woff2` file beside a `.ttf` is
embedded in its place; without one the TTF is. The fallback face, which a
host takes for scripts the text face lacks, is named in the pictures and
not embedded: it is tens of megabytes, and a reader's browser falls back
to a face of its own.

### SD7 — The exit is the file dialog

The file is written through the file broker's save dialog, by the
capability the notebook window declares for **Export…**. The results a
notebook stores leave by that door already, as a dump; the HTML file is
the same content in another form, and adds no channel. The two forms are
two items of the Notebook menu.
[ADR-0317](./0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md)
§SD6 defers file export as a broker subject of its own to its first
consumer; this decision does not take that up.

### SD8 — Deferred, recorded

- **A report mode for panels.** A panel draws its controls (the chart's
  Line, Bar and Stacked; a graph's layout row), and they are in the
  picture, where they do nothing. Hiding them is each panel's change.
- **The theme.** A process has one theme, chosen at launch; the export is
  in it. A light page from a dark window needs a theme a stage can be
  drawn in.
- **One subset of each font for the whole page**, in place of whole faces.
- **Anything a reader moves**: hover, a sorted table, a zoomed plot.
- **Print layout** beyond keeping a cell on one page, and PDF.
- **The browser tab host**, until it replays.
- **A recording's waveform.** The page has the player.
- **A live reading.** The page is what the notebook stores; the reading a
  live run computed is shown in the window only.
- **A stage in the capture trail.** The record of SD5 is a log line.
- **WOFF2 files beside the vendored TTFs** (M6): the page takes one where
  it finds it, and none is committed. On 2026-12-10 it was decided not to
  publish re-encoded fonts. Two of the vendored faces are under the OFL
  with reserved font names, and whether a WOFF2 re-encoding may carry
  those names was not checked.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| egui2 IDL, `captureReplay` | added arguments: size, background, fonts embedded or named, fit to content, id prefix | `app egui2gen generate`; both sides of the FFFI boundary rebuilt; `tabhost/browserhost.sum`; the window host's call |
| `svgexport` | added: an id prefix on clip paths and embedded fonts; a view box | its tests |
| egui2 bindings | added: `CaptureStream`, `TeeStream` | `egui2test` |
| `runtime/capture` | added: the `stage` format, `StageSourceI`, `StageReplay`, the result's pictures | the window host, as a source |
| `app.FrameContextI` | added: `RenderStage`, `StageResult` | the window host; `StaticFrameContext` |
| `widgets/notebookview` | added: `Export` (the streams, and what each cell shows in the page) | the conformance lane |
| `mdnotebook/nbhtml` (new) | notebook, pictures, tables, assets and fonts in; one document out | the notebook window; the command |
| `imzero2/hostfonts` (new) | the font files the client was started with, and their families | `application.Launch` |
| notebook window | **Export as HTML…**, the Page tab, a help section | its scenes |
| host binary | `imzero2 notebookhtml` | `hostmain` |
| ADR-0281, ADR-0371 | dated Updates: an app-asked stage and the replay's arguments; a reader without the tool | the positioning page; the sealed-notebooks how-to |

## Alternatives

O1, O2 and O3 are weighed in the QOC. Narrower choices:

- **The whole notebook as one SVG.** No second path for prose, and a page
  that does not reflow, does not break across pages, and is one picture to
  a screen reader.
- **Each cell as an image element over an SVG data URL.** Ids cannot
  collide, and the text cannot be selected and the links are dead.
- **Glyph subsets in each cell.** Smaller for a short notebook; the font
  repeats per cell and the names collide.
- **A layout nobody sees**, by a new opcode that lays a subtree out
  without painting it. One click instead of two. Not chosen (SD3).
- **A table as SVG.** One drawing instead of two, of the first rows only.
- **The file-writing export opcodes** (`ExportSvgWindow`). ADR-0281 §SD5
  moved a product SVG off them: the client writes plaintext to a path.

## Consequences

### Positive

- A renderer added to the registry is in the export with no work on the
  exporter.
- A cell's picture is the one the window draws, text selectable and links
  live.
- The export starts no process and writes no temporary file.

### Negative

- Every file carries the whole fonts, however short the notebook. Measured
  once, on 2026-12-10, on one machine, over the `renderers` sample: 2.8 MB
  with the faces fontconfig found there (two weights of a text face, a
  monospace face and the icon face, as TTF), of which the pictures were
  about 0.3 MB; 27 MB with the vendored text and monospace faces as TTF.
  With a WOFF2 encoded beside each vendored TTF for the measurement, and
  not kept, the two pages were 2.4 MB and 5.2 MB.
- Saving shows each drawn cell alone for a few frames, so the tab flips
  through the notebook's pictures before the dialog opens.
- A table is drawn by two pieces of code, which share the values' glosses
  and the tint and nothing of the layout.
- The export is a step longer than the dump: a preview, then the dialog.
- A stage's record is a log line, where a capture's is a trail row.
- The page is in the window's theme, and a dark page prints badly.
- Interactive panel controls are hidden while `notebookview.Export` captures
  pictures (`notebookview.Exporting()`); `kv` cells export as HTML `<dl class="nb-kv">`
  cards rather than SVGs, and `PaintHitCircle`/`Rect`/`Polygon` tooltips emit
  native SVG `<title>` overlays so point hover works without JavaScript.

### Neutral

- The file is as large as its recordings and images, which it embeds.
- The preview is a second view of the notebook beside the Read face, with
  renderer state of its own: a chart switched to bars on the Read face is
  not switched in the export.

## Migration — Tier 1

- **Breaks.** `captureReplay`'s argument list. A client built before the
  change is refused by the IDL fingerprint, as for any IDL change.
- **Path.** Regenerate, rebuild both sides, refresh the browser host
  digest in the same commit.
- **Old shape.** Removed outright; the window host is its only caller.
- The notebook format does not change: nothing to migrate.

## Verification plan — Tier 1

- **Default lane.** The assembly over a fixture with stand-in pictures: a
  golden document; raw HTML and a script-scheme link in the prose come out
  inert; an id defined in two pictures is refused; a table over the bound
  says what it cut. The view's export over the fixture: one stream per
  drawn cell, tables and refused cells left to the page. The capture
  service: a window's own stage is permitted, another window's is denied.
  The notebook window: the page reaches the file dialog, and a host that
  draws nothing off the window is named on the board. The replay's sizes,
  background and id prefix, on the Rust side.
- **Scene.** The Page tab of the notebook window; **Save…** as far as the
  save dialog, which opens only once every picture came back.
- **By hand, 2026-12-10.** The command over the three samples on the
  GPU-less host, and a page saved from the window on the headless host,
  each rasterized in a headless browser and read by eye.
- **Gap.** No lane compares a replayed picture with a settled `ExportSvg`
  of the same cell (the probe's second row is not kept as a test), and no
  browser renders the file in any lane.

## Milestones

- **M1 — The HTML assembly, as a function of its inputs**
- **M2 — The replay's arguments and the id prefix**
- **M3 — A stage rendered by the host, through the capture service**
- **M4 — The preview and the format under Export…**
- **M5 — A command on the host binary, over a headless client**
- **M6 — The fonts as WOFF2** (the page takes a `.woff2` beside a `.ttf`;
  no file is committed, SD8)

## Open questions

- **Q1 — Does an app's own stage go through the capture service** (SD5),
  or is a window drawing its own content outside what ADR-0281 governs?
  SD5 follows the letter of its §SD1.
- **Q2 — The bound on a table's rows** (SD2). 1000 as built, and a flag
  of the command.
- **Q3 — Whether M5's command is wanted before the report mode** of SD8.
- **Q4 — Whether a stage's record belongs in the capture trail** (SD5),
  and under which kind.
- **Q5 — Which faces a page should carry**: the host's, as built, or one
  pair chosen for pages, whatever the window draws in.

## Status

Proposed — awaiting review by the code owner.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md) — the notebook, its cells and its renderers.
- [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md) (proposed) — the live reading the page's head names.
- [ADR-0281](./0281-window-captures-through-one-policy-enforcement-point.md) — the capture service and the replay; §SD1, §SD3, §SD5, §SD7.
- [ADR-0415](./0415-minted-documents-one-book-registry-one-reference-one-window-grammar.md) (proposed) — §SD7, the doors of the notebook window.
- [ADR-0317](./0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md) — §SD4 and §SD6, plaintext leaving by a file.
