---
type: explanation
audience: package maintainer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# imzero2 markdown — Explanation

The `markdown` package renders Obsidian-flavored Markdown documents through
the imzero2 / egui2 widget tree. Parsing happens once, in Go, via boxer's
goldmark-based `obsidian` extender; the parsed AST is lowered into a small
Go-side **segment tree** that holds pre-built `RetainedFffiHolderTyped`
blobs for static blocks (paragraphs, headings, code) and Go closures for
the few constructs that egui cannot retain holistically. Each frame's
render walks that tree and splices retained bytes into the current Ui
scope — no re-parse, no per-block allocation in the steady state.

## Background

The Obsidian markdown dialect adds wikilinks, embeds, callouts, YAML
frontmatter, tags, highlight (`==`) and comment (`%%`) on top of CommonMark
and GFM. Boxer ships a goldmark extender stack covering all of those at
`public/semistructured/markdown/obsidian/`. The interpreter side (Rust /
egui) has no markdown widget — only primitives: `Atoms` for inline rich
text, `LabelAtoms` / `Label` for paragraphs, `CodeView` for syntax-coloured
code blocks, `Frame` for bordered groups, `Vertical` / `HorizontalWrapped`
for flow, `LabelAtomsLinked` for a paragraph whose text carries links. A markdown view is therefore a
*composition* of those primitives, not a new widget op. This package owns
the AST→primitive lowering on the Go side.

The retention path mirrors `components.PrepareSqlView`: an expensive Go
computation produces a `RetainedFffiHolderTyped[…]` whose content is
interned by `unique.Handle[string]`, so identical results across documents
share storage and zero per-frame allocation. The same property holds here
at paragraph granularity: two notes that quote the same paragraph share
exactly one `Atoms` blob.

## How it works

### Parse → segments

`Parse(md, opts...)` constructs a goldmark instance with the configured
Obsidian features, parses the source into an AST, and walks the top-level
block children once. Each block produces a `segment` value:

- `paragraph` / `heading`  — built by walking inline children into one
  `Atoms` builder (`Strong`, `Italics`, `Code`, `Strikethrough`,
  `Highlight` styles via the RichText sub-protocol) and `.Keep()`-ing
  the result. A hyperlink (regular, autolink, wikilink, embed) is an
  atom of that blob in the link tone, and the blob records which atoms
  are links; the renderer hands the blob to `LabelAtomsLinked`, one
  galley that wraps through the link as through prose and reports a
  click as the link's index. Images, task boxes and footnote marks are
  widgets of their own, so they break the flow into a sequence of
  *runs* and the segment renders as `HorizontalWrapped` only then.
- `code block`              — the source bytes wrap a `CodeViewJob` retained
  holder. Fenced blocks whose info-string token matches `go`/`golang`,
  `sql`, or `json` are highlighted via the corresponding
  `codeview.Prepare*` builder; every other language tag (and every
  indented block, which has no fence language) falls back to a plain
  `c.CodeViewJob(text).Keep()`. Adding a new language is a one-case
  extension of `lowerCodeBlock`'s dispatch switch.
- `list` / `list item`      — recursive segments. The list segment carries
  `ordered` and `start` flags; rendering emits a two-column `Grid`, one
  row per item: the glyph (`•`) or number, right-aligned, then a nested
  `Vertical` for the item's children.
- `blockquote`              — a recursive `Frame` with a left edge bar
  around child segments.
- `thematic break`          — a `Separator()` opcode.
- `callout`                 — themed `Frame` (border + tinted fill chosen
  by callout type via `theme.go`) with a strong-styled title row above
  the body. Foldable callouts swap the Frame for a `CollapsingHeader`
  that wraps the same Frame internally so the body still gets the
  themed chrome.
- `table`                   — a GFM table flattened to a rectangular grid
  of plain-text cells. The column count comes from the delimiter row
  (`|---|:--:|`), which goldmark records as `Table.Alignments` and
  against which it has already padded short rows and truncated long
  ones; the segment stores the header texts, the body cells row-major,
  and the column count, deriving the row count as
  `len(cells)/cols`. Cell inline content is flattened by
  `flattenInlineText` — see the trade-offs below for what that costs.

Inline nodes that cannot become atoms (links, wikilinks, embeds) are
extracted as separate runs at paragraph build time. Strong, Em, Code,
Strikethrough and Highlight nest as flag bits in a `styleE` bitmask,
applied to the RichText scope at text-emit time. Weight is a font
family, not a style flag on the host: egui carries no weight, so
`applyWeight` sets a heading in the strong colour and the host's bold
face (`Bold()` on the scope), an inline strong run in the bold face
alone, and leaves a code span in its mono face. A host launched without
`--boldFontTTF` shows all of it at regular weight. Two inks are the
run's own rather than a pen's: struck text takes the disabled ink and
prose inside a blockquote the secondary ink (`inkFor`, through the
lowering context's `quoteDepth`), as the design system's stylesheet
sets `del` and `blockquote`. A table cell is a frame with the
stylesheet's padding, the header's on the surface tint; a bullet steps
disc, circle, square with the nesting depth the lowering counts
(`bulletGlyph`), the last two in the mono face. A run smaller than its
row — a code span, a footnote mark — sits on the row's baseline because
the host aligns the job's sections before layout
(`imzero2_egui::style::baseline`); epaint on its own aligns their tops. Highlight uses a
distinct code path: it routes through `StyledTextColored(fg, bg)`
with the "highlighter pen" palette (`theme.go`, the warning tint the
design system's stylesheet gives `mark`) since plain `RichText` has no
background-color knob. A code span is set at `codeSpanScale` of the
run it sits in, as the stylesheets set `code` at 0.9 em.

Wikilinks and embeds resolve their URLs through a
`resolver.ResolverI` (defaults to `resolver.NoopResolver`, which
generates `/page#heading` URLs). Image references — both CommonMark
inline images and Obsidian image embeds `![[file.png]]` —
additionally call the resolver's `LoadImage(ref)` method at parse
time; the returned RGBA8 buffer is stashed on a `runKindImage`
paragraph run and the renderer splices a `c.Image` widget into the
surrounding `HorizontalWrapped` flow. `NoopResolver.LoadImage`
returns `ok=false` so the default behaviour remains the
pre-image-widget fallback: a glyph-prefixed hyperlink (`📄 Note`
for note embeds, `🖼 file` for image embeds or CommonMark images
the resolver does not recognise). Note transclusions (`![[Note]]`)
skip `LoadImage` altogether — they go straight to the `📄`
hyperlink, since `isImage` from `ResolveEmbed` is false.

### Render → splice

`(*Doc).Render(ids)` iterates segments. For paragraph and heading
segments it splices the retained `Atoms` blob into the current scope via
`LabelAtoms(holder).Wrap().Send()` — one opcode, content-addressed
de-duplicated. Code blocks emit `CodeView(ids.PrepareSeq(seq), holder)`.
List and blockquote segments open block iterators (`Grid`, `Vertical`,
`Frame`) and recurse; a list's grid and a blockquote's frame each take
one id from the sequence below.

Because list and blockquote IDs are derived from a monotonic
per-`Render`-invocation sequence (`PrepareSeq(0)`, `PrepareSeq(1)`, …),
the caller MUST wrap `Render` in a `c.IdScope` whenever multiple
instances of any markdown doc may coexist under the same parent scope.
The package does not push its own outer scope: that decision is the
caller's, exactly like `components.CodeView`.

### The reading column

With `Input.Measure` set, `Render` wraps the body in a centred layout whose
max width is the measure and a left-aligned `Vertical` inside it, so the
column is centred and its blocks are not. `ReadingMeasure` is the design
system's 50 em (ADR-0076's stylesheet), at the active density. Zero keeps the
pre-option behaviour; the first consumer is mdedit's reading mode, because
it owns the whole window — a centred column wider than its pane overflows
both edges, which is why the option's doc puts the clamp on the host.

Prose runs carry `styletokens.BodyLeading` as their line height
(`bodyLineHeight`, rounded to an even point); headings keep their font's
own. The mixed-run row's vertical item spacing is zero for the same reason,
so a paragraph with a link in it steps like one without.

### Frontmatter

When `FeatureFrontmatter` is enabled (default), the parser is invoked
with a fresh `parser.Context` and `obsidian.GetFrontmatter(pc)` extracts the YAML
data. The frontmatter parser returns a `map[string]interface{}` whose iteration
order is randomised by Go on every range, which would re-shuffle any
frontmatter UI every frame. We therefore lower the map into a
`containers.BinarySearchGrowingKV[string, interface{}]` once at parse
time. Callers iterate via `IteratePairs()` and get stable, sorted-by-key
order across frames; lookup via `Get(key)` is O(log n).

The KV is stashed on the `Doc` and exposed via `Frontmatter()` for
callers that drive sub-views from note metadata (e.g. `kind: sql` →
`components.PrepareSqlView`). `(*Doc).Render(ids)` renders body
content only; `(*Doc).RenderFrontmatter()` is a separate, opt-in
helper that emits a Separator + "Frontmatter (parsed):" header + one
strong-key + value-text label per top-level entry. Decoupling the two
lets prose-only callers skip the metadata chrome and metadata-only
inspectors skip the body. Real UIs needing custom metadata layout
should iterate `Frontmatter().IteratePairs()` directly.

## Invariants

- **Retained-holder lifetime.** Every `Atoms`/`CodeViewJob` holder built
  during `Parse` is stored on the segment that references it. The
  `*Doc` therefore transitively keeps every interned content blob
  reachable; do not detach segments from the document for as long as
  any frame may still render it.
- **ID derivation order.** A code block's widgets are scoped under a key
  derived at parse time from its language and text plus its occurrence
  among identical blocks, so inserting a block above another leaves the
  lower block's id alone (ADR-0267). Every other segment that needs an id
  consumes the seq counter in render order. Two `Render` invocations of the
  same doc emit the same seq sequence, so retained ids are stable across
  frames. Adding a new id-needing segment kind shifts the seq ids — bump
  the ScopeKey when changing the lowering rules in a way that affects
  layout state stored against ids. Tables are such a kind: adding them
  moved every id after the first table in a doc, so `helphost`'s scope
  key went from `doc-render` to `doc-render-2`.
- **Table register/drain adjacency.** The table op is a register-drain
  protocol, not a block iterator: `tableColumn`, `tableHeaderText` and
  `tableCellText` push into interpreter-side registers that paint
  nothing, and the closing `table` node drains *all* of them and
  renders. The four steps must therefore stay adjacent in the op
  stream, in that order, with no second table's pushes interleaved.
  `renderTable` emits nothing else between them, and GFM has no nested
  tables, so this holds by construction today — a future caller that
  wanted to interleave would silently merge two tables into one.
- **Inline run boundaries.** A paragraph of text and links is one
  atoms run, rendered as a single label (`LabelAtoms`, or
  `LabelAtomsLinked` when it carries a link); one with an image, a task
  box or a footnote mark is a run sequence rendered as a
  `HorizontalWrapped`. Rendering must keep these two paths distinct:
  wrapping an unbroken paragraph in `HorizontalWrapped` defeats text
  wrapping at glyph granularity, and a widget in the flow breaks a row
  where the text would not have.
- **A link's click arrives a frame late.** The linked label's readout
  (`paragraphRun.clicked`) is written when the frame that registered it
  completes, so the renderer reads it on the next frame and clears it.
  The field is the run's, not a frame's: a local would be gone when the
  readout lands.
- **Caller-provided IdScope.** `Render` does not open an `IdScope`.
  Two coexisting instances of the same doc under one scope WILL collide
  on code-block / blockquote ids unless the caller wraps each in its
  own `c.IdScope(ids.PrepareStr("…"))`.
- **Frontmatter iteration order.** `(*Doc).Frontmatter()` returns a
  `BinarySearchGrowingKV[string, any]`, never a Go map. UI that
  iterates it with `IteratePairs()` stays put across frames; a future
  contributor must NOT swap this back to a map without also providing
  a stable iteration order, or the per-frame UI will jitter.

## Trade-offs

- **No single retained-blob doc.** Block iterators (`Vertical`,
  `Frame`, `HorizontalWrapped`) emit deferred-block opcodes that bracket
  child opcodes; the bracketing IDs are assigned at emit time and cannot
  be baked into a content-addressed retained blob. So `Doc` is a Go-side
  tree of segments, not one big `RetainedFffiHolderTyped`. The sub-blobs
  (atoms, code-view jobs) are still retained.
- **Text wrapping is glyph-level, and the coalescing that made it so
  is still load-bearing.** `egui::Atoms` — the compose layer behind
  `LabelAtoms` — treats each pushed fragment as one atom and wraps
  *between* atoms, so one `Text()` opcode per `ast.Text` node would
  wrap every soft-line-break fragment independently: one fragment
  spilling to several narrow lines while a short trailing fragment
  sits alone on a fresh one. The visitor coalesces consecutive
  same-style fragments in the paragraph builder so each contiguous
  run is a single atom.

  What the coalescing buys has since narrowed, and the earlier version
  of this note overstated the remaining problem. `labelAtoms`' Rust
  construction flattens the atoms into one `egui::text::LayoutJob`
  (one section per styled span) and renders via `egui::Label::new`, so
  the shaper word-wraps ACROSS style transitions as one continuous
  run — a paragraph mixing bold and plain wraps mid-word-run like
  ordinary prose, not at the style boundary. Coalescing still earns
  its keep by keeping the section count (and the opcode count) down,
  but it is no longer what stands between the reader and a jittery
  ladder.

  What does still wrap at run boundaries is the `HorizontalWrapped`
  path — links and inline images are separate widgets, not atoms, so a
  paragraph containing them breaks between runs.
- **Lists are hand-rolled.** egui has no list primitive. A list is a
  two-column `Grid` — the marker, right-aligned in a column the grid
  sizes to the widest marker, then `Vertical{children}` — one row per
  item, so numbers line up on their periods in the body face and a
  wrapped item wraps under its own first line. The items step at the
  inline gap, not the item gap, which is what the reference stylesheets
  do. This reproduces Obsidian's visual layout closely enough for a
  viewer; an editor with cursor placement would need a richer model.
- **Code blocks are dispatched per language.** Fenced blocks tagged
  `go`/`golang`, `sql`, or `json` route through
  `codeview.Prepare{Go,Sql,Json}`; every other tag and every indented
  block (which has no fence language) falls back to a plain
  `CodeViewJob`. The dispatch is a small `switch` inside
  `lowerCodeBlock` — adding a new language is a one-case extension, and
  the retained-holder shape downstream of the segment is identical
  across paths.
- **Image bytes flow through the resolver, not a separate loader.**
  Extending `ResolverI` with `LoadImage(ref) -> (pixels, w, h, ok)`
  keeps a single seam between markdown rendering and the consumer's
  asset store: vault-aware UIs that already implement `ResolverI`
  for wikilinks supply the image decode in the same struct, while
  HTML-style renderers (which only need URLs) keep returning
  `ok=false` and stay on `ResolveEmbed` alone. The trade-off is that
  decode happens at parse time on the calling goroutine; large image
  sets in long docs make `Parse` slower but render-path allocation
  stays zero. `ParseOptions.ImageMaxW` / `ImageMaxH` cap the FitAspectMaxE
  bounding box at render time (default `(800, 600)`); the cap is
  per-Doc, not per-image, since Doc has no per-image style hook
  today.
- **Pixels are sent once per widget id.** Markdown image pixels are
  decoded once at parse time. Each `Doc` owns a
  `c.ImageVersionTracker` keyed by the image's **widget id** — the
  key the bindings doc-comment requires, and the one the Rust
  `ImageCache` uses — so the first frame of each image widget ships
  its pixels and every later frame ships the empty "draw cached"
  slice. Re-sending every frame used to be the rule; it cost wire
  bandwidth, not GPU uploads (the cache key `(id, contentVersion, w,
  h)` alone decides an upload), but for a document of full-page
  figures that was tens of MiB per frame. Keying by widget id rather
  than segment seq keeps the retain-once / render-many idiom working
  under multi-scope rendering: a second scope has distinct widget ids
  and gets its own first send. `PixelsToSendFor` consults the host's
  starved-texture report, so a texture evicted by the idle LRU or an
  upload lost in a host-skipped region (an inactive dock tab, a
  collapsed block) is re-sent the frame after, at the cost of one
  blank frame. `contentVersion` is unique per `Doc`, drawn from a
  package counter at parse time: with it pinned at 1, a second `Doc`
  rendered under the ids a first one used — same scope key, images of
  the same size — would draw the first one's textures.
- **Images never upscale.** `FitAspectMaxE` computes
  `s = min(fw/nw, fh/nh)` with no `s ≤ 1` clamp, so passing the
  configured cap as the fit box blew every smaller image up to fill
  it. `renderImageRun` passes `min(cap, native)` per axis instead,
  which pins `s` at 1 for anything already inside the box, and reads
  a zero cap axis as "uncapped ⇒ native" rather than as egui's
  fill-available (which measures ~0 inside a vertical `ScrollArea` —
  where every markdown document lives — and collapsed the image to
  invisible).
- **Image dimensions are capped at `imageMaxPixelCount`
  (64 Mpx ≈ 256 MiB RGBA) in `emitImage`.** Defense in depth even
  though the resolver owns the allocation; rejects pathological
  buffers before they reach the segment tree. Cap covers up to 8K
  source textures while staying inside what egui can plausibly
  upload.
- **A table that flows is a grid of wrapping cells; a long one keeps the
  table op and its fixed rows.** The table op takes a single `rowHeight`
  for the header row and every body row, draws each cell as a `ui.label`
  inside `row.col`, clips what is taller, and draws header cells with
  `ui.heading()`; a different op would be needed for a wrapping cell
  there. Up to `tableFlowMaxRows` rows (ADR-0180's threshold, updated
  2026-11-05) `renderTableGrid` draws an egui `Grid` instead: one
  wrapping label per cell inside a scope bounded to the column's width
  estimate, so a long cell takes more lines and the row grows, and the
  header is strong at body size. The grid lays every row out each frame,
  which is what the threshold bounds; above it the op's bounded scroll
  and fixed rows (`tableRowHeight`, the heading step when a header is
  present) remain. The row factor there is a heuristic, not a
  measurement: egui's real text metrics are only reachable through
  Fetcher opcodes, which may only run from `StateManager.Sync()` at
  frame end, never from a widget's render path.
- **Column widths are estimated from rune counts, not measured or
  auto-sized.** On the op path long cells are handled on the width axis:
  each column but the last starts at roughly its widest cell's width and
  is resizable, the last is `remainder()`, and all of them clip (which
  egui draws as an ellipsis where it can); on the grid path the same
  estimate is the bound a cell wraps at. The estimate is
  `runes × BodyPt × tableGlyphAdvance`, capped, with the per-column
  rune maximum cached on the segment at lowering time. Two rejected
  alternatives explain the shape. `Column::auto()` looks like the right
  answer and is not: auto sizing takes its width from what the previous
  frame's cells *used*, which for a clipping column is the truncated
  width, so the column never learns it should be wider and stays pinned
  near egui_extras' 100pt fallback — and dropping the clip to break that
  loop trades the ellipsis for a cell that wraps into the row's fixed
  height and gets cut mid-line. A single per-column cap is also not
  enough: only the last column is a remainder, so on a five-column table
  individually-reasonable caps summed to more than the pane and starved
  it to nothing. `tableColumnBudget` is therefore shared across the
  fixed columns — more columns, tighter cap. Both the budget and the
  glyph-advance factor are guesses (the render path can measure
  neither), so they only set *starting* widths; the reader drags from
  there.
- **Table cells are plain text, so inline content is flattened.** The
  cell ops take a string (`tableCellText`) or a `WidgetText`
  (`tableCellRichText`); neither takes the Atoms blob that paragraph
  runs are built from, and neither renders a hyperlink. `v1` takes the
  string path and flattens each cell with `flattenInlineText`: bold,
  italic, code spans and strikethrough lose their styling, and a link,
  wikilink or embed inside a cell shows as its label text with no way to
  follow it. That last one is a real gap, not a simplification — a table
  of links reads as a table of words. The `tableCellRichText` path would
  restore the styling (at the cost of one retained holder per cell, kept
  on the segment for the `Doc`'s lifetime per the retained-holder
  invariant) but still not the links, so it buys the smaller half of the
  loss; it is the obvious next step if styled cells start to matter.
  `flattenInlineText` gained cases for autolinks, wikilinks and embeds
  along the way — those carry their visible text in node fields rather
  than in child `Text` nodes, so a cell holding only one of them used to
  flatten to the empty string.
- **GFM column alignment rides the column.** `:---`, `:--:` and `---:`
  reach the lowering as `Table.Alignments`; the segment keeps them per
  column and the renderer hands each to `tableColumn`, whose
  `alignCenter` and `alignRight` the interpreter applies as a cell
  layout around the header and every cell. A column without one is
  left-aligned, the cell's own layout.
- **Callouts collapse a 20+ type vocabulary into 5 families.** Obsidian
  recognises `note`, `info`, `tip`, `hint`, `important`, `success`,
  `check`, `done`, `question`, `help`, `faq`, `warning`, `caution`,
  `attention`, `failure`, `fail`, `missing`, `danger`, `error`, `bug`,
  `quote`, `cite`, `example`, `summary`, `abstract`, `tldr`, `todo`.
  Mapping each to a unique colour would dilute the visual signal; we
  cluster into note (blue), tip (green), warning (amber), danger
  (red), quote (gray) plus a default fallback. Per-type emoji glyphs
  preserve enough type identity for the title row.

## Further reading

- Obsidian goldmark extender: [boxer/public/semistructured/markdown/obsidian](https://pkg.go.dev/github.com/stergiotis/boxer/public/semistructured/markdown/obsidian)
- imzero2 retention pattern: [`bindings.CodeViewJob`](../../bindings/factories.out.go)
- imzero2 widget id rules: [`keelson/runtime/widgethandle/EXPLANATION.md`](../../../../../keelson/runtime/widgethandle/EXPLANATION.md)
- imzero2 architecture: `../../EXPLANATION.md`
