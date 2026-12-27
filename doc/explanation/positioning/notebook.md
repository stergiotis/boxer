---
type: explanation
audience: prospective consumers and integrators evaluating adoption
status: draft
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

> Where this page and an ADR disagree, the ADR is the record. The
> product-level statement is [positioning-statement](../positioning-statement.md);
> this page applies the same template to one subsystem. The set and its
> review checklist are in the [folder README](./README.md).

# notebook — positioning

Positions boxer's notebook as a document format, an authoring and reading
window, a live report runner, and a static HTML exporter, against the
notebooks and report tools a team would otherwise use. The core format, live
reading, `play` SQL rewrites, HTML export, and unified editing window are
accepted
([ADR-0371](../../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md),
[ADR-0380](../../adr/0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md),
[ADR-0417](../../adr/0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md),
[ADR-0425](../../adr/0425-notebook-records-sent-as-play-sends.md),
[ADR-0433](../../adr/0433-one-notebook-window.md)). Closed-window draft
persistence ([ADR-0441](../../adr/0441-notebook-drafts.md), proposed) and
constant-query parameter fields
([ADR-0442](../../adr/0442-notebook-values-to-set.md), proposed) are built
and noted as proposed where cited. The workbench its queries share their SQL
rewrites and panels with is positioned by [play](./play.md), the snapshot
store by [lading](./lading.md), the chart and map panels by
[widgets](./widgets.md), and the agent runtime by
[agentic-layer](../agentic-layer.md).

## Short form

For an analyst or agent writing a report over ClickHouse data, boxer's
notebook is a two-phase Markdown document and collaborative editing window:
named SQL records[^record] compute on ClickHouse, presentation cells[^cell]
pick and rename columns in process with no database engine, and inline
figures read from those results. One text runs live in the window, launcher
notebooklets[^notebooklet], and embedded panes, seals[^sealed] into a
snapshot or offline file, or exports as static HTML.

Unlike a kernel-session notebook such as Jupyter or Wolfram, where outputs
depend on hidden execution order and widgets keep state outside the text,
boxer's notebook separates computation from presentation in plain Markdown:
every human, form, and agent edit writes to the cells, and stored results
hash their queries so staleness checks offline. The cost is ClickHouse SQL
only, no reader-side filtering, whole stored results, and charts drawn by
boxer or exported as static SVGs.

## Full form

**For** an analyst fluent in ClickHouse SQL, or an agent working beside
them, who investigates data and hands on a verifiable report,

**boxer's notebook is** a two-phase Markdown document with one collaborative
window and live runner: named SQL records[^record] computed on ClickHouse,
presentation cells[^cell] picking and renaming columns in process with no
engine, inline figures linked to query values, in-place editing beside an
agent, and one engine serving the window, notebooklets[^notebooklet], and
embedded panes,

**that** runs dependency groups live with outdated results dimmed,
seals[^sealed] what is on screen into a snapshot or offline file checked by
hash, verifies cited claims offline, and exports a script-free HTML page
linking every figure, chart, and table back to its query,

**unlike** a kernel-session notebook such as Jupyter or Wolfram, where saved
outputs depend on hidden run order and widget state lives outside the text,

**boxer's notebook** keeps computation apart from presentation inside plain
Markdown cells: every human, form, and agent edit writes to the text, and
stored results name the queries that made them. The cost is ClickHouse SQL
only, no reader-side filtering or reactive controls, whole stored results,
and charts drawn by boxer or exported as static SVGs.

## What each clause rests on

| Slot | Clause | Rests on |
| --- | --- | --- |
| For | an analyst fluent in ClickHouse SQL | [why-boxer](../why-boxer.md) P3 (one machine-readable data spine); [ADR-0371](../../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md) Context; [ADR-0433](../../adr/0433-one-notebook-window.md) Context |
| For | an agent working beside the analyst, or writing and checking a notebook unattended | [why-boxer](../why-boxer.md) P7 (tiered interfaces); ADR-0371 §SD8, §SD9 (`mdnotebook.Writer` and CLI `check`); ADR-0433 §SD1, §SD3, §SD6, §SD7; [ADR-0269](../../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) |
| is a | a Markdown document of tiled top-level cells: prose, records, presentation cells, and recordings | ADR-0371 §SD1, §SD2, §SD3 |
| is a | named SQL records computed on ClickHouse through play's pre-execute rewrite stage | ADR-0371 §SD6, §SD8; [ADR-0425](../../adr/0425-notebook-records-sent-as-play-sends.md) §SD1, §SD3, §SD6 (`of` and `sent` hashes) |
| is a | presentation cells picking and renaming columns in process with no engine, drawn bare by built-in and play renderers | ADR-0371 §SD4, §SD7, Updates (2026-12-08, 2026-12-14, 2026-12-27: `cell_opts`, short names, `notebookview.Bare`); [ADR-0290 §SD3](../../adr/0290-keelson-named-arguments-and-a-trivial-sql-endpoint.md) |
| is a | inline figures linked to stored or computed values and formatted through named glosses | ADR-0371 §SD5, §SD8, Updates (2026-12-27) |
| is a | one window editing prose, SQL with completion, chart forms, and constant-query fields in place beside an agent | ADR-0433 §SD1, §SD2, §SD3, §SD4 (`uiKeepPlace`), §SD6, §SD7, §SD9, Updates (2026-12-27: `mdnotebook.CellForm`, `play.SqlAssist`); [ADR-0430](../../adr/0430-a-question-another-app-hands-to-the-chat.md); [ADR-0431](../../adr/0431-one-card-at-a-time-by-presence.md); [ADR-0432](../../adr/0432-sql-completion-opens-at-the-caret-matches-loosely-and-ranks.md); [ADR-0441](../../adr/0441-notebook-drafts.md) (proposed, closed-window drafts); [ADR-0442](../../adr/0442-notebook-values-to-set.md) (proposed, constant-query fields) |
| is a | one shared read-only execution engine serving the window, launcher notebooklets, and embedded panes | [ADR-0380](../../adr/0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md) §SD1–SD6, Updates (2026-12-27); [ADR-0415](../../adr/0415-minted-documents-one-book-registry-one-reference-one-window-grammar.md) |
| that | runs dependency groups live, isolates queries that cannot run, and keeps outdated or failed results dimmed | ADR-0380 §SD3, §SD4, Updates (2026-12-27); ADR-0433 §SD5, Updates (2026-12-27) |
| that | seals what is on screen into a lading snapshot or single offline file with per-query hashes and timestamps, checked offline | ADR-0371 §SD2, §SD8, §SD10, Updates (2026-12-22, 2026-12-27); ADR-0433 §SD8; [ADR-0341 §SD3](../../adr/0341-lading-publish-a-write-only-capability-with-the-placement-check-at-the-door.md); [ADR-0278](../../adr/0278-tab-mode-for-downstream-apps.md) (offline browser-tab loading) |
| that | verifies cited numeric claims against on-screen results without querying the server | ADR-0433 §SD1 (`check`); [ADR-0340 §SD3](../../adr/0340-cited-replies-assertions-the-window-checks-and-verdicts-in-the-journal.md) |
| that | exports a self-contained, script-free HTML page linking every figure, chart, and table back to its folded query | [ADR-0417](../../adr/0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md) §SD1–SD7, Updates (2026-12-27) |
| unlike | a kernel session whose saved output depends on cell run order and hidden state | ADR-0371 Context (Wolfram notebook comparison), Alternatives (a kernel with session state); ADR-0380 Alternatives (session temporary tables); ADR-0433 Updates (2026-12-27: controls written back into SQL, leaving no state beside the text) |
| boxer's notebook | separates computation from presentation in plain Markdown cells that remain the single source of truth | ADR-0371 §SD6, §SD7, §SD8, §SD9; ADR-0433 §SD3, §SD8, Updates (2026-12-27); ADR-0442 (proposed) |
| trade | ClickHouse SQL as the only language | ADR-0371 Decision (SQL is the expression language) |
| trade | no reader-side filtering, cross-cell signals, or reader parameters; shared values are author-edited constant queries in the window | ADR-0371 §SD9, Consequences; ADR-0380 §SD7; ADR-0442 §SD3 (proposed) |
| trade | results stored whole; each filtered or ordered view is another record, and separate live queries can see a mutating table at different moments | ADR-0371 Consequences; ADR-0380 Consequences; ADR-0433 §SD5, Consequences |
| trade | boxer draws interactive charts; elsewhere prose and figures read as Markdown, HTML export embeds static SVGs with hover tooltips and folded queries, and browser-tab mode ships WebAssembly | ADR-0371 §SD3, §SD4; ADR-0417 §SD1, §SD2, §SD8, Consequences; ADR-0278 |

## Compared with existing notebooks

What each kind of tool does with the four things a report has to settle.
The other tools' rows were checked against their public documentation on
2026-11-18; a tool's behaviour may have moved since.

| | Where a cell computes, and when | What the document keeps of its results | A number in the prose | What says a result is out of date |
| --- | --- | --- | --- | --- |
| **Jupyter** | a kernel session, when a person runs a cell, in any order | the last output of each cell, inside the `.ipynb` | typed in a markdown cell; extensions such as MyST-NB's `glue` insert one | nothing; execution counts show the order cells ran in |
| **Wolfram notebook** | a kernel session, when a person evaluates a cell | outputs beside their inputs, in the `.nb` | typed in a text cell | nothing; `In`/`Out` numbers show the order of evaluation |
| **Observable notebook, marimo** | a reactive runtime, again whenever a cell it depends on changes, and on every open | the code only | an expression in the text, computed when read | nothing is out of date: every read recomputes, and needs the data and the runtime |
| **Quarto with `freeze`** | when the project is rendered | the rendered output, and frozen results in `_freeze/` beside the source | inline code, evaluated at render | a changed source re-runs the document; changed data is not tracked |
| **Evidence, Observable Framework** | at build time, into a static site | query results cached as files the site serves (Parquet for Evidence) | a component or expression over a query result | a changed loader re-runs (Framework); changed data waits for the next build |
| **Boxer notebook** | records on ClickHouse (live by dependency group in the window, read-only in notebooklets and embedded panes, or collected via CLI); presentation in process, select and rename only | each record's Arrow blob beside the text, named by content hash and listed with query hash (`of`, `sent`) and timestamp (`at`); live runs store nothing until sealed | a `val:` link to a record column formatted by gloss; drawn live in the window, written into the Markdown on sealing, and linked to its query in HTML export | per record without querying: any statement whose hash differs, and every record reading it; outdated live results stay visible, dimmed, beside their timestamp; changed table data is not tracked |

Where the others are ahead:

- **Language.** Jupyter, Wolfram, Quarto, and marimo run general-purpose
  languages and their ecosystems. Boxer's notebook computes in ClickHouse SQL
  alone.
- **Reader interaction.** Observable, marimo, Wolfram's dynamic output, and
  Evidence's in-browser queries let a report reader filter, sort, or
  cross-filter charts. Boxer's notebook has no reader-side filter controls or
  cross-cell signals; interactive exploration belongs to [play](./play.md).
- **Batch and reader parameters.** Papermill and Quarto inject parameters at
  render time, and reactive notebooks expose controls to readers. In boxer's
  notebook window, shared values live in a query of constants drawn as
  editable fields ([ADR-0442](../../adr/0442-notebook-values-to-set.md),
  proposed); sealed reports, exported HTML pages, and notebooklets take no
  reader parameters.
- **Lightweight web publishing.** Quarto, Evidence, and Observable Framework
  emit lightweight HTML sites with interactive client widgets, and code
  forges render `.ipynb` outputs directly. A boxer notebook's prose and
  figures read as plain Markdown anywhere; its single-file HTML export
  ([ADR-0417](../../adr/0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md))
  renders HTML tables, `kv` cards, inline SVGs with hover tooltips, and
  folded linked queries without JavaScript, while embedding whole fonts and
  static pictures. Opening a sealed `.lading.arrow` file in a browser tab
  requires loading the WebAssembly bundle.

The difference is in the last row: computation and presentation stay
separated in plain Markdown cells, every edit writes back to that text, and
every stored result is paired to its statement by hash so verification
requires no execution.

## Boundary

- **Bound notebooks for programmatic hosts.** A Go host that already holds
  Arrow relations in memory can generate Markdown through `mdnotebook.Writer`
  and bind relations directly into `notebookview` without storing blobs or
  touching ClickHouse
  ([ADR-0371](../../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)
  §SD6), using report renderers (`kv`, `marks`, `points`) and sealing on
  demand (`mdnotebook.Seal`).
- **Live readings and notebooklets are unsealed.** Live runs in the notebook
  window, launcher notebooklets, and embedded panes
  ([ADR-0380](../../adr/0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md))
  run read-only on one shared engine, enforce per-record row and byte bounds
  without truncation, and store nothing. Because records execute as separate
  ClickHouse requests, two queries or dependency groups over a table
  receiving writes can observe different moments; each result shows its
  timestamp.
- **Where a server is still needed.** Opening a notebook stored in `lading`
  reads from ClickHouse even though no notebook query runs, and live runs
  require a reachable ClickHouse endpoint. An exported `.lading.arrow` file
  opens in the notebook window (desktop or browser tab via
  `BOXER_NOTEBOOK_TAB_FILE`) with no server; `boxer markdown notebook check`
  and `buffer` inspect local files offline; and committed notebooklets are
  compiled into the binary.
- **Storage, workbenches, and governance belong to siblings.** Snapshot
  retention, placement, and access control belong to [lading](./lading.md);
  reactive cross-filtered SQL exploration belongs to [play](./play.md); task
  grants, consent modes, and journaling for agents driving the window belong
  to the agent harness ([agentic-layer](../agentic-layer.md)).
- **Layout and authoring scope.** Cells stack vertically in one column with
  no multi-column page layout and no freehand annotations placed on pictures.
  Chart controls write back into `chart_opts` in SQL (`mdnotebook.CellForm`),
  while interactive viewport or layout adjustments on other panels (such as a
  graph layout) last only until the window closes unless written into their
  `*_opts` SQL member.
- **Built under proposed ADRs.** Persisting unsaved and set-aside drafts
  across window closes in the app's persist store
  ([ADR-0441](../../adr/0441-notebook-drafts.md), proposed: written on window
  close with a bounded draft list, so crashes still lose unclosed edits) and
  rendering a constant query as editable fields in the window
  ([ADR-0442](../../adr/0442-notebook-values-to-set.md), proposed: not
  editable in notebooklets or embedded panes).
- **Unbuilt and absent from the clauses.** Notebooks projected as rows in
  `boxer.facts`
  ([ADR-0371](../../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)
  M6); a confidentiality tier derived automatically from queried tables
  (ADR-0371 Q10); configurable cell widths (ADR-0371 Q7); an embedded chat
  pane inside the notebook window
  ([ADR-0433](../../adr/0433-one-notebook-window.md) §SD10); browser-tab HTML
  stage replay, theme override, whole-page font subsetting, and committed
  WOFF2 fonts
  ([ADR-0417](../../adr/0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md)
  §SD8, M6).
- **Narrower than the clauses suggest.** Audio recordings play in the
  notebook window and as `<audio>` elements in exported HTML, without
  waveforms in HTML; HTML tables truncate past a configurable row cap and
  state both counts; and cells scrolled far off screen in the notebook window
  stand in as measured space outside the accessibility tree until scrolled
  into view ([ADR-0433](../../adr/0433-one-notebook-window.md) §SD4).

## Further reading

- [why-boxer](../why-boxer.md): the premises the clauses compress.
- [positioning-statement](../positioning-statement.md): the product-level statement.
- [How to write, collect and read a sealed notebook](../../howto/sealed-notebooks.md),
  [The notebook window](../../../apps/notebook/help/overview.md),
  [Writing a notebook](../../../apps/notebook/help/writing-a-notebook.md),
  and the samples in
  [`public/semistructured/markdown/mdnotebook/samples`](../../../public/semistructured/markdown/mdnotebook/samples).
- Decisions: [ADR-0371](../../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md),
  [ADR-0380](../../adr/0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md),
  [ADR-0417](../../adr/0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md),
  [ADR-0425](../../adr/0425-notebook-records-sent-as-play-sends.md),
  [ADR-0433](../../adr/0433-one-notebook-window.md),
  [ADR-0441](../../adr/0441-notebook-drafts.md) (proposed),
  [ADR-0442](../../adr/0442-notebook-values-to-set.md) (proposed),
  [ADR-0290](../../adr/0290-keelson-named-arguments-and-a-trivial-sql-endpoint.md),
  [ADR-0341](../../adr/0341-lading-publish-a-write-only-capability-with-the-placement-check-at-the-door.md).
- The tools compared: [Quarto, managing execution](https://quarto.org/docs/projects/code-execution),
  [Observable Framework, data loaders](https://observablehq.com/framework/data-loaders),
  [Evidence](https://docs.evidence.dev),
  [marimo](https://docs.marimo.io/guides/overview.html).
- Reference: https://pkg.go.dev/github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook
  and https://pkg.go.dev/github.com/stergiotis/boxer/apps/notebook

[^sealed]: A notebook is sealed when every result it shows is stored with it and matches the statement written beside it, so it reads the same wherever it is opened.
[^record]: A named SQL statement (called a query in the window) computed on ClickHouse; later records, presentation cells, and figures read its result by name.
[^cell]: A presentation cell names a record, the columns to take from it, and the renderer to draw; it cannot filter, order, or calculate.
[^notebooklet]: A committed notebook minted as a read-only launcher app that runs its queries live on open and never edits or publishes.
