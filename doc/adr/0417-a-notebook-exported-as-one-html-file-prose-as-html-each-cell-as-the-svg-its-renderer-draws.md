---
type: adr
status: accepted
date: 2026-12-10
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0417: A notebook exported as one HTML file — prose as HTML, each cell as the SVG its renderer draws, replayed off the window from a preview

## Context

A notebook
([ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md))
is read inside boxer. Its prose and inline figures read as markdown anywhere,
but its charts do not: presentation cells are drawn by egui renderer code, and
most renderers are `play` result panels. The
[positioning page](../explanation/positioning/notebook.md) notes sharing with a
reader who lacks the tool as an area where other notebooks are ahead.

Four existing components bear on HTML export:

- **The SVG exporter**
  ([`rust/imzero2/src/imzero2/svgexport.rs`](../../rust/imzero2/src/imzero2/svgexport.rs))
  serialises egui paint commands as SVG with per-character text placement,
  hyperlinks, and embedded texture images. Because its counter for clip-path
  and font ids restarts per export, two exports embedded in one HTML document
  collide on shared ids.
- **Capture replay**
  ([ADR-0281](./0281-window-captures-through-one-policy-enforcement-point.md)
  §SD5) replays opcode bytes into an off-screen egui context without input or
  GPU and returns SVG bytes. Existing callers pass spans of a recorded live
  frame; deferred-block capture records any widget subtree in the same framing.
- **A markdown-to-HTML renderer** in package `obsidian`.
- **The notebook window's Export… door**
  ([ADR-0415](./0415-minted-documents-one-book-registry-one-reference-one-window-grammar.md) §SD7), which writes a file through the file broker's save dialog.

Many widgets settle their size over several frames between Go and the client:
plots read the width reported on the prior frame, and tables emit only the rows
reported visible. A probe on 2026-12-10 measured this effect by drawing the
`renderers` sample (one cell per `play` panel plus a table) on the GPU-less
host at a 900 pt page width, comparing each replay against a settled
`ExportSvg`:

| Stage state before replay | Against the settled export |
| --- | --- |
| never drawn | every renderer draws at first-frame sizes (default plot widths, unfitted table columns); textures uploaded during replay are refused, omitting the world map; repeating the replay changes nothing |
| drawn live for ten frames | identical bytes; six frames were insufficient |
| drawn live outside the viewport | identical picture, except the two table cells hold only their first row |

One full replay of that sample took 42–56 ms. The sample omitted the `kv`,
`marks`, and `points` renderers, and the probe ran one notebook in the dark
theme on one host.

Font size is also a constraint: the vendored proportional and monospace TTF
files are about 10 MB each, whereas system desktop faces found via fontconfig
are about half a megabyte each.

## Design space (QOC)

**Question.** Where is the picture of a presentation cell drawn?

**Options.**

- **O1**: re-implement each renderer in HTML and script.
- **O2**: spawn a child process with its own client to draw frames and export.
- **O3**: replay a stage that was never drawn live.
- **O4**: replay a stage that the live client has already laid out.

**Criteria.**

- **C1**: adding a new renderer requires zero exporter changes.
- **C2**: the exported picture matches what the notebook window shows.
- **C3**: exporting starts no extra binary or process.
- **C4**: works unattended in a CLI command or batch run.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | −− | ++ | ++ | ++ |
| C2 | −  | ++ | −− | ++ |
| C3 | ++ | −− | ++ | ++ |
| C4 | ++ | ++ | ++ | −  |

O4 is chosen. O3 fails on the probe's first row. O2 produces accurate pictures
but requires a second binary beside the host, child process management, and
client-written files. O4's cost on C4 is needing live frames; the CLI command
supplies them through a headless client (M5).

## Decision

A notebook exports as one self-contained HTML file. Prose renders as HTML from
markdown, `table` and `kv` cells render as HTML, every other presentation cell
renders as inline SVG replayed from a settled preview, and the file leaves
through the existing file-broker save dialog.

### SD1 — One file, and what in it is HTML ✓

- **Prose** renders from the notebook's markdown. Inline figures (`val:` links)
  render as their stored text values. Images embed inline, and recordings
  render as `<audio>` elements over their embedded bytes.
- **Presentation cells** other than `table` and `kv` render as inline SVGs
  (SD3). A cell receives a heading when something is wrong with it, matching
  the window view.
- **Record cells** draw nothing, matching report mode.
- **Page header and readings.** The head of the page states the reading status
  in the words of the view's status row: sealed under its pin, stale, or not
  sealed. Stale or refused cells state their status in place, and missing seal
  prerequisites appear at the foot. Export uses the results on screen: unstored
  or live readings are sealed in memory (`pageOf` in
  [`apps/notebook`](../../apps/notebook) and `Exports` for embedded panes)
  without running queries.
- **Static safety.** The exported file loads no external resources and runs no
  script. It includes a Content Security Policy permitting only inline styles
  and embedded data. Raw HTML in prose is escaped and HTML comments are
  dropped. Links keep only allow-listed schemes (`http`, `https`, `mailto`);
  other schemes render as plain text in prose and point nowhere in SVGs.

### SD2 — Tables and key-value cells are HTML ✓

Two cell types render directly as HTML instead of SVG:

- **Tables.** A `table` cell (and any cell falling back to a grid) renders as
  an HTML `<table>` with the same columns, value glosses, and `heat` tint.
  Because the egui grid emits only rows visible in the viewport, an off-screen
  table replays with only its first row (the probe's third row). HTML tables
  preserve every row, copy cleanly into spreadsheets, and paginate across
  printed pages. Tables cap at 1000 rows by default (configurable via
  `--tableRows` on the CLI command), truncating at that limit and stating both
  total and displayed row counts.
- **Key-value cards.** A `kv` cell renders as an HTML `<dl class="nb-kv">`
  definition-list card instead of an SVG.

### SD3 — The preview is the stage ✓

**Export as HTML…** opens a preview tab showing the notebook in its export
layout: plain formatting, SQL statements hidden, laid out at the page width in
a scrolling pane. On 2026-12-10 the owner chose a visible preview over a hidden
layout: it requires no new opcode, and the reader inspects the page before
saving.

Clicking **Save…** captures pictures over frames in that tab:

1. The full notebook draws until its emitted opcode bytes repeat for several
   frames, letting multi-frame layouts settle (the probe's second row).
2. Each presentation cell other than `table` and `kv` then draws alone at the
   top of the tab at page width, reusing the preview's widget ids. Frame bytes
   are both drawn and recorded via `TeeStream`, and each cell's stream is taken
   once it repeats. Isolating each cell in view handles widgets that emit only
   visible rows (such as the `files` listing).
3. While `notebookview.Export` captures cells, `notebookview.Exporting()`
   returns true so panels supporting static capture (`chart` and `kanban`) hide
   their interactive controls.
4. `PaintHitCircle`, `PaintHitRect`, and `PaintHitPolygon` tooltips emit native
   SVG `<title>` overlays so point hover works in browsers without JavaScript.
5. The captured streams go to the host (SD5) for replay. Each SVG uses the page
   width and ends where its content ends.

A stream that never repeats (for example, a renderer showing the current time)
is captured after a fixed frame bound. The preview tab stays in front during
capture because hidden tabs do not draw.

### SD4 — What a replay is asked for ✓

Each replay request passes five parameters alongside the opcode bytes:

- the off-screen context size, so cells taller than the host window draw whole;
- whether the SVG height fits the content instead of the context height;
- the background colour, or none;
- whether fonts are embedded or referenced by name (SD6);
- an id prefix applied to every SVG definition so multiple SVGs in one HTML
  page never share clip-path or font ids.

The replay returns bytes in memory just like a capture; the client writes no
files. Context sizing applies to SVG and tree exports; PNG captures keep the
live window dimensions expected by the rasterizer.

Content-fitted pictures also expand horizontally when content cannot narrow
further (such as a fixed row or multi-lane board). Because static pages have no
nested scrollbars, scroll areas disable scrolling in content-fit replays and
expand to show all emitted content beyond the window's per-cell height cap.
This covers widgets that emit their full content; virtualised lists belong to
tables, which export as HTML (SD2). On screen, HTML scales slightly wider SVGs
to page width and allows horizontal scrolling for much wider ones; print CSS
scales every SVG to the paper width.

Pannable or zoomable canvases (such as plots, maps, and graphs) export the
exact viewport state open in the preview.

### SD5 — The host renders the stage, through the capture service ✓

Apps never invoke replay directly. An app submits its buffers through
`FrameContextI` (`RenderStage`, `StageResult`), and the host executes them via
[`public/keelson/runtime/capture`](../../public/keelson/runtime/capture) in the
same serialized queue and policy enforcement point as window captures so
concurrent requests never cross. ADR-0281 §SD1 makes that service the single
path to the renderer, and its §SD7 deferred app-requested captures; stage
rendering is the first consumer and stays inside `runtime/capture`.

- **Subject.** The requesting window is the subject; only bytes emitted by that
  window enter the buffer.
- **Policy.** Policy permits a window to render its own stage. An unhandled
  obligation denies the request, matching window captures (ADR-0281 §SD3).
- **Label.** The result inherits the window's label.
- **Audit record.** Each export writes one host log line containing the window,
  app, picture count, policy decision, and digest. Stage renders do not write a
  capture trail row because the rendered bytes stay in-window until the user
  approves the file-broker save dialog (SD7), which audits the file exit.
- **Fallback.** A host unable to replay reports that refusal, and the window's
  problem board explains why.
- **Shared replay.** Stage rendering is an optional capture-source capability
  (`StageSourceI`) backed by shared client logic (`StageReplay`) used by both
  the window host and the CLI command (M5).

### SD6 — Fonts are whole and embedded once ✓

The HTML page declares each font face once as a whole file, and cell SVGs
reference those families by name (`embedFonts` off). Prose uses the same
declared families. Per-cell glyph subsets are avoided because they repeat font
data in every SVG and collide on names.

Export embeds the host's active font files resolved via
[`public/thestack/imzero2/hostfonts`](../../public/thestack/imzero2/hostfonts)
(using the exporter's family-name rule) instead of a separate export-only font
pair, so SVG glyph metrics match the preview pixel-for-pixel. Bold faces are
supported alongside regular faces (`nbhtml.Font.Bold`, configurable via
`--boldFontTTF` on the CLI command). If a `.woff2` file exists beside a `.ttf`,
the exporter embeds the WOFF2; otherwise it embeds the TTF. The large
multi-script fallback face is referenced by name and omitted from embedding so
browsers fall back to local fonts instead of adding tens of megabytes.

### SD7 — The exit is the file dialog ✓

The HTML file leaves through the file broker's save dialog under the same
capability declared by the notebook window for **Export…**. Stored notebook
results already leave through that door as a lading dump; HTML exports the same
content in another format without adding a new channel. Both items live in the
Notebook menu.
[ADR-0317](./0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md)
§SD6 deferred a dedicated export broker subject to its first consumer, and this
decision leaves that deferral unchanged.

### SD8 — Deferred, recorded

- **Report mode for remaining panels.** `notebookview.Exporting()` hides
  interactive controls in `chart` and `kanban`; extending static report mode to
  other panels (such as graph layout toolbars) remains each panel's change.
- **Theme override.** Processes launch with one theme, and export uses it.
  Exporting a light page from a dark window requires per-stage theme switching.
- **Whole-page font subsetting** instead of embedding complete font files.
- **Interactive controls beyond hover.** Point tooltips emit native SVG
  `<title>` overlays without JavaScript; sortable tables, zoomable plots, and
  client-side filtering remain deferred.
- **Print pagination** beyond keeping individual cells unbroken, and PDF
  output.
- **Browser tab host replay**, pending off-screen replay support in the tab
  host.
- **Recording waveforms.** The exported page embeds the `<audio>` player only.
- **Committed WOFF2 files beside vendored TTFs** (M6). The loader uses a
  `.woff2` when present, but none is committed. On 2026-12-10 it was decided
  not to publish re-encoded fonts because two vendored faces use OFL with
  reserved font names and re-encoding rights under those names were unchecked.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| egui2 IDL, `captureReplay` | added size, background, font mode, content-fit, and id-prefix arguments | `app egui2gen generate`; both FFI sides rebuilt; [`public/thestack/imzero2/browserhost/tabhost/browserhost.sum`](../../public/thestack/imzero2/browserhost/tabhost/browserhost.sum); window host call |
| [`rust/imzero2/src/imzero2/svgexport.rs`](../../rust/imzero2/src/imzero2/svgexport.rs) | added id prefix on clip paths and embedded fonts; added `viewBox` | Rust SVG export tests |
| egui2 bindings | added `CaptureStream`, `TeeStream` | `egui2test` |
| [`public/keelson/runtime/capture`](../../public/keelson/runtime/capture) | added `stage` format, `StageSourceI`, `StageReplay`, stage picture results | window host capture source |
| `app.FrameContextI` | added `RenderStage`, `StageResult` | window host; `StaticFrameContext` |
| [`public/thestack/imzero2/egui2/widgets/notebookview`](../../public/thestack/imzero2/egui2/widgets/notebookview) | added `Export` and `Exporting()` | conformance lane; `chart` and `kanban` renderers |
| [`public/semistructured/markdown/mdnotebook/nbhtml`](../../public/semistructured/markdown/mdnotebook/nbhtml) (new) | HTML/SVG/table/`kv` assembly, `Font.Bold`, asset and font embedding | notebook window; CLI command |
| [`public/thestack/imzero2/hostfonts`](../../public/thestack/imzero2/hostfonts) (new) | resolves client font files and family names | `application.Launch` |
| [`apps/notebook`](../../apps/notebook) | **Export as HTML…**, Page tab, `pageOf` / `Exports` in-memory sealing, help section | notebook scenes |
| host binary | `imzero2 notebookhtml` (including `--boldFontTTF`) | `hostmain` |
| ADR-0281, ADR-0371 | dated Updates for app-requested stages and standalone readers | positioning page; sealed-notebooks how-to |

## Alternatives

Options O1, O2, and O3 are weighed in the QOC table above. Narrower choices:

- **Export the entire notebook as one SVG.** Avoids HTML prose rendering, but
  blocks text reflow, breaks print pagination, and collapses the document into
  one image for screen readers. Rejected.
- **Embed each cell as an `<img>` SVG data URL.** Prevents id collisions, but
  disables text selection and breaks hyperlinks. Rejected.
- **Embed per-cell glyph subsets.** Smaller on tiny notebooks, but duplicates
  font data across cells and collides on font names. Rejected.
- **Hidden off-screen layout via a new opcode.** Cuts one click from the UI,
  but adds protocol complexity and hides the output until saved (SD3).
  Rejected.
- **Render tables as SVG.** Avoids a second table renderer, but captures only
  the visible rows (the probe's third row). Rejected.
- **File-writing export opcodes (`ExportSvgWindow`).** ADR-0281 §SD5 moved
  product SVG capture off them because the client writes plaintext straight to
  disk. Rejected.

## Consequences

### Positive

- New renderers added to the registry export automatically with zero exporter
  changes.
- Cell pictures match the window's output with selectable text, live links, and
  native SVG `<title>` tooltips.
- Exporting launches no child process and writes no temporary files.

### Negative

- Every exported HTML file embeds whole font files regardless of document
  length. Measured once on 2026-12-10 on one machine over the `renderers`
  sample: 2.8 MB with system fontconfig TTFs (two text weights, monospace, and
  icons; pictures were about 0.3 MB), and 27 MB with vendored text and
  monospace TTFs. With temporary WOFF2 encodings (not kept), the two pages were
  2.4 MB and 5.2 MB.
- Saving steps through each drawn cell alone for a few frames, visibly cycling
  the preview tab before the save dialog opens.
- Tables are drawn by two implementations sharing value glosses and `heat`
  tints but separate layouts.
- HTML export adds a preview step compared with exporting a lading dump.
- Stage exports log a host line instead of writing a capture trail row.
- The page uses the window's active theme, so dark-theme exports print poorly.

### Neutral

- Output size grows with any embedded images and audio recordings.
- The preview is a second view beside the notebook view
  ([ADR-0433](./0433-one-notebook-window.md)) with its own renderer state:
  switching a chart to bars in the notebook view does not alter the preview.

## Migration — Tier 1

- **Breaks.** `captureReplay`'s argument list. Older clients fail the IDL
  fingerprint check, matching all IDL changes.
- **Path.** Regenerate bindings, rebuild Go and Rust sides, and update
  `browserhost.sum` in the same commit.
- **Old API.** Removed outright; the window host is the sole caller.
- **Notebook format.** Unchanged; no data migration required.

## Verification plan — Tier 1

- **Default lane.** Assembly tests over fixtures verify golden HTML output,
  inert escaping of raw HTML and script links, rejection of duplicate SVG ids,
  row-cap truncation notices, and `<dl class="nb-kv">` output.
  `notebookview.Export` tests verify one stream per SVG cell while leaving
  `table`, `kv`, and refused cells to HTML. Capture-service tests verify
  same-window permission and cross-window denial. Notebook-window tests verify
  reaching the save dialog and reporting replay refusals on the problem board.
  Rust tests verify replay dimensions, background, and id prefixes.
- **Scene.** The notebook window's Page tab exercises **Save…** up to the save
  dialog, verifying it opens only after all pictures return.
- **Manual check (2026-12-10).** The CLI command over three sample notebooks on
  the GPU-less host and a window export on the headless host were rasterized in
  a headless browser and inspected visually.
- **Gap.** No automated lane compares replayed SVGs against settled `ExportSvg`
  output, and no automated lane renders exported HTML in a browser.

## Milestones

- **M1 — The HTML assembly, as a function of its inputs.** ✓
- **M2 — The replay's arguments and the id prefix.** ✓
- **M3 — A stage rendered by the host, through the capture service.** ✓
- **M4 — The preview and the format under Export…** ✓
- **M5 — A command on the host binary, over a headless client.** ✓
- **M6 — The fonts as WOFF2.** The page loads a `.woff2` beside a `.ttf` when
  present, while `.woff2` files remain uncommitted (SD8).

## Status

Accepted 2026-12-26. Sub-decisions `SD1`–`SD7` and
milestones `M1`–`M5` are implemented (including in-memory sealing of live
readings, HTML `kv` cards, SVG `<title>` hover tooltips, bold font support, and
static export mode for `chart` and `kanban`). Remaining deferrals live in
`SD8` and uncommitted WOFF2 assets in `M6`.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-12-27 — A page leads from a number to its query (SD9; SD1, SD8)

The page left the queries out, and with them what a notebook has over a document
with numbers typed into it: the statement and the time behind each one. SD1's
*record cells draw nothing* and its page header are replaced by the following.

- **A query stands folded where its record cell does**: name, row count, the
  time its result was computed, what it reads, and its SQL as written.
- **What was read from it links there**: a figure in a sentence, whose hover
  names the column, the query and the time, and the line *From …* under each
  picture and table.
- **No script.** The fold is a `details` element and the link's target is
  that element, so every browser scrolls to it; a browser that styles
  details content opens it as well. The usual way, a target inside the fold,
  is opened by some browsers, and in the others leads nowhere.
- **The queries can be left out**: *With the queries* in the Page tab, on by
  default, and `--noQueries` of the command. SQL names tables and columns,
  which a page given away may not want to say. A figure's hover still names
  its query.
- **The head** says whether what the page shows is what its queries gave, and
  when the results were computed where the notebook says so. The words are for a
  reader who has no notebook window: *results match their queries*, *outdated*,
  *incomplete*.
- **The foot** names the notebook and the pin, and says that boxer's short
  names and macros were expanded where the statement that was sent is not
  the written one ([ADR-0425](./0425-notebook-records-sent-as-play-sends.md)).
- **The time** is the entry's `at` (ADR-0371 §SD8). Collection from the
  command line writes it as well, for which `mdnotebook.CollectWith` takes a
  clock; a notebook collected before that has none, and its page says none.
- **A cell's `caption`** stands under its picture. A screen reader is given the
  caption as the picture's name, else the renderer and the queries it reads.

SD8 deferred the report mode of the remaining panels. Every panel a notebook
draws now leaves its toolbar and status line out on a page, and in the notebook
window wherever nobody is editing the cell (`notebookview.Bare`).

## References

- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md): sealed notebooks, cells, and renderers.
- [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md): live readings named in the page header.
- [ADR-0281](./0281-window-captures-through-one-policy-enforcement-point.md): capture service and replay (§SD1, §SD3, §SD5, §SD7).
- [ADR-0415](./0415-minted-documents-one-book-registry-one-reference-one-window-grammar.md): §SD7, notebook window doors.
- [ADR-0317](./0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md): §SD4 and §SD6, plaintext leaving by file.
- [ADR-0433](./0433-one-notebook-window.md): unified notebook view.
