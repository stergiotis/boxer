---
type: adr
status: accepted
date: 2026-11-17
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0380: Live notebooks — a notebook's records computed when it is read, and shown as a bound notebook

## Context

A sealed notebook ([ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)) displays results computed once and stored alongside the document. A reader wanting the same report over fresh data had two imperfect alternatives. Running collection publishes a new snapshot under an explicit confidentiality tier, which is intended for sharing a report. Opening the queries in `apps/play` shows live data without the prose, inline figures, or presentation cells. A SQL applet ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md)) runs live, but renders a single query dock instead of a narrative document.

ADR-0371 already provides the building blocks for a third mode:

- §SD6 defines a *bound* notebook rendered directly over in-memory relations supplied by its host, with nothing persisted.
- §SD8 separates sealing from query execution in the document format.
- `mdnotebook.Collect` ran both steps together, and existing bound notebooks received precomputed relations directly from their host (observed 2026-11-17).

ADR-0371 §SD9 keeps automatic server execution out of the notebook file format and sealed reading. This decision preserves that boundary for the format and stored readings while adding an explicit live reading beside them.

## Decision

A notebook is read **live** in two stages. First, its records are computed on the SQL server using the same statement composition as collection and kept in process memory. Second, the notebook renders over those in-memory relations as a bound notebook. The Markdown format stays unchanged, and nothing is written to storage during a live run.

### SD1 — Stage one is the computing half of collection ✓

Computing records is exposed as its own step (`mdnotebook.Compute`) in [`public/semistructured/markdown/mdnotebook`](../../public/semistructured/markdown/mdnotebook), and `Collect` becomes `Compute` followed by `Seal`. A live run sends the exact same statements that collection sends, so live and stored results differ only in when they were evaluated.

Because each record's statement inlines preceding records as `WITH` CTEs, record requests have no data dependency on one another's responses and execute concurrently.

### SD2 — Stage two is a bound notebook ✓

The computed records are handed to the cell renderer by name (ADR-0371 §SD6). All rendering rules from that section apply unchanged:

- Presentation cells execute through the trivial evaluator (ADR-0371 §SD7). Filters, ordering, and expressions stay in record queries.
- Inline figures display their computed values; link labels in the Markdown text are ignored and left untouched.
- A live reading is unsealed and holds no snapshot pin.
- Cells whose text did not change reuse their renderer instances across runs (ADR-0371 §SD4).

### SD3 — Only read-only notebooks run live ✓

The combined buffer of a notebook's record queries is classified using the SQL applet security classifier (ADR-0132 §SD5). Only a notebook classified as *read* may run live, and its statements are sent with `readonly` enabled. Any other class is refused with the offending SQL witness; such notebooks must be collected explicitly with human confirmation. This gate applies to every document, committed or not, matching [ADR-0299](./0299-sql-applets-a-tab-loads-from-its-origin.md).

Each record result has row and byte limits (`LiveMaxRows`, `LiveMaxBytes`). A record exceeding either limit fails the run instead of being silently truncated, so a live result never differs from a stored one in content.

### SD4 — Whole-run replacement in Pane, and group runs in the notebook window ✓

In `Pane` ([`apps/notebook/notebook_pane.go`](../../apps/notebook/notebook_pane.go)), a live run executes as a cancellable background task reporting progress per record. The pane replaces the displayed reading only when every record succeeds; a failed or cancelled run leaves the previous reading on screen.

When a run fails, every record is diagnosed individually. Because each record inlines earlier records, one syntax error can cause later records to fail with the same error. Records depending on a failed record are reported as skipped due to that dependency; independent records are retried without the failed CTEs so each error reflects the record's own SQL. The pane displays full failure details and publishes a single grouped problem entry to the host's problem board.

Commands guarded by a precondition check only the reading on screen and the run number that produced it (`EmbeddedPane.OnScreen`), not the outcome of a later failed run. Because a failed run leaves the previous reading untouched, it does not invalidate preconditions held by writers.

The pane header identifies which reading is visible: stored (with its seal verification state) or live (with its run timestamp). When no server endpoint responds, a notebook with stored results displays them and labels them as stored. Runs start only on user or command action, never on a timer. A user action switches back to the stored reading and releases live results so only one reading stays in memory.

**Boundary with [ADR-0433](./0433-one-notebook-window.md) in `apps/notebook`.** For [`apps/notebook`](../../apps/notebook) itself, accepted ADR-0433 moved beyond `Pane`'s all-or-nothing replacement. The notebook window computes query dependency groups through `run_live` (v2), retains partial results when one group fails, and keeps outdated results dimmed across text edits instead of clearing them. `Pane` keeps whole-run replacement for read-only and draft embedded hosts (with `NewEmbeddedDraft` retaining live results across prose-only edits when record statements stay unchanged).

### SD5 — One pane, two constructors, drawn by notebooklets and embedders ✓

The live reading widget is `Pane` ([`apps/notebook/notebook_pane.go`](../../apps/notebook/notebook_pane.go)), exposed to hosts through `EmbeddedPane` ([`apps/notebook/notebook_embed.go`](../../apps/notebook/notebook_embed.go)). It bundles stage-one computation, the bound notebook view, and SD4's status header, analogous to `sqlapplet.NewEmbedded` and `chat.NewEmbedded`.

Two constructors build an `EmbeddedPane`:

- `NewEmbedded` takes immutable notebook text and enforces SD3 at construction, refusing non-read notebooks immediately so no host receives an unrunnable pane.
- `NewEmbeddedDraft` supports mutable draft text updated via `SetText`; it reports parse or read-class refusals in `State` and retains live results across prose edits that leave record queries unchanged.

Two live hosts draw `EmbeddedPane`:

- **Notebooklet windows** ([`apps/notebooklet`](../../apps/notebooklet), SD6), under a minted manifest, starting a live run on mount.
- **Embedding apps** (such as [`apps/notebookdemo`](../../apps/notebookdemo)), inside a region of their own frame, deciding whether to run on mount or on user gesture.

The third original host, [`apps/notebook`](../../apps/notebook), retired the Read/Records two-face split and moved off `Pane` in [ADR-0433](./0433-one-notebook-window.md). The notebook window uses `sheet`, `desk`, and `cellStack` for in-place cell editing, group-level `run_live` (v2), dimmed stale results, and *Store results…* (`mdnotebook.SealComputed`).

`EmbeddedPane` follows the embedding rules established for embedded applets and embedded chatlets ([ADR-0134](./0134-adhoc-datasets.md) (superseded by ADR-0240) §SD7, [ADR-0368](./0368-an-embedded-chat-a-chatlet-drawn-in-another-apps-window-under-the-hosts-governance.md)):

- **Host-driven lifecycle.** The host calls `Mount`, `Frame`, and `Unmount` with its own contexts. Live runs execute as tasks of the host and drain with the host.
- **Host-declared capabilities.** The embedding app declares the capabilities exported by the notebook package (`EmbedCaps`). A document adds no capabilities, and `EmbedCaps` excludes collection, snapshot publishing, and editor hand-off.
- **Composed attribution.** Runs are attributed to `<host app id>#<key>` (or to the minted app ID alone when `OwnWindow` is set for a notebooklet).
- **Registered slug or private text.** A host embeds a registered notebook by slug or constructs a pane from document text not listed in the launcher.

A host that already holds the relations in memory skips `EmbeddedPane` and binds `notebookview` directly (ADR-0371 §SD6), requiring neither a server nor extra capabilities.

### SD6 — A notebooklet is a committed notebook minted as a launcher entry ✓

Notebooks committed in a registered book are minted as apps of kind `notebooklet` through the book registry, matching `sqlapplet` and `chatlet` ([ADR-0415](./0415-minted-documents-one-book-registry-one-reference-one-window-grammar.md)). A corpus test walks every registered book and asserts that each notebook parses, composes its SQL buffer cleanly, and classifies as *read*.

A notebooklet window draws `EmbeddedPane` below the standard minted-window header (ADR-0415 §SD6) and problem chip, without editing, collection, or snapshot publishing. Its runs attribute directly to the minted app ID. It offers a hand-off action to open the committed document in [`apps/notebook`](../../apps/notebook) with its book and path, mirroring how applets open in `apps/play` ([ADR-0135](./0135-app-launch-requests.md)).

Its operations catalog supports reading the document, inspecting pane state, starting a live run, switching back to stored results, and opening the document in `apps/notebook`. It exposes no write operations. Unfiltered agent `describe` omits notebooklets, matching all other minted kinds.

### SD7 — Deferred capabilities ✓

Each item stays deferred for `Pane` and notebooklets, with its trigger noted (and its status in `apps/notebook` where ADR-0433 diverged):

- **Parameters.** `{name:Type}` placeholders in record queries have no document spelling (ADR-0371 Q3). Trigger: a notebooklet that requires user-supplied parameters.
- **Per-record caching in `Pane`.** `Pane` recomputes all records on each run (while `apps/notebook` recomputes only affected dependency groups under [ADR-0433](./0433-one-notebook-window.md) §SD5). Trigger for `Pane`: a measured embedded notebook whose full rerun is too slow.
- **Reactive cross-cell filtering.** Clicking inside a presentation cell triggers no query rerun, matching sealed notebooks. Trigger: an interactive requirement that `apps/play` cannot cover, at which point play's reactive graph can be reconsidered (see Alternatives).
- **Single-snapshot isolation across records.** See Consequences.
- **Storing a live reading.** In `apps/notebook`, [ADR-0433](./0433-one-notebook-window.md) §SD8 implemented *Store results…* via `mdnotebook.SealComputed`. `Pane` and notebooklets stay read-only and never store snapshots.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| [`public/semistructured/markdown/mdnotebook`](../../public/semistructured/markdown/mdnotebook) | adds `Compute` (and `SealComputed` under ADR-0433); `Collect` keeps its signature and output | collection unit tests and golden fixtures |
| `app.KindE` | adds `notebooklet` | `keelson('apps')` `kind` values; launcher badge and filter; `kind` switches; agent `describe` |
| `EmbeddedPane` (`NewEmbedded`, `NewEmbeddedDraft`) | adds live pane widget, config, and `EmbedCaps` | embedding app manifests; [`apps/notebooklet`](../../apps/notebooklet); [`apps/notebookdemo`](../../apps/notebookdemo) |
| [`apps/notebook`](../../apps/notebook) | originally drew `Pane` on its Read face; evolved under [ADR-0433](./0433-one-notebook-window.md) to `sheet`/`desk`/`cellStack` with group-level `run_live` (v2) and `mdnotebook.SealComputed` | notebook help book; vocabulary assignment table |
| Notebook books | adds notebooklet family to the book registry | SD6 corpus test |
| ADR-0371 §SD9, §SD10 | dated update documenting live readings | how-to guide and positioning boundary |
| Notebook Markdown format; trivial evaluator; `apps/play` | unchanged | none |

## Alternatives

- **Use `apps/play`'s reactive query graph as the execution engine.** An embedded play instance provides memoization, supersession, and reactive signals. Not chosen for this design: `PlayApp` exposed only the sink result to embedders (observed 2026-11-17), so retrieving every record would require a new internal interface into play. Play's execution path also applies its own statement bounds, parameters, and tables (ADR-0371 §SD10), causing live results to diverge from collected ones. Statement rewriting is no longer a difference, because live runs and collection both apply play's rewrite stage ([ADR-0425](./0425-notebook-records-sent-as-play-sends.md)). Reconsider play's graph only if cells must react at interactive rates.
- **One SQL applet per cell.** Rejected for ADR-0371 O1's reasons.
- **Use the full `apps/notebook` window for notebooklets.** Rejected. A minted launcher entry should expose an attenuated read-only window without editing or snapshot-publishing capabilities, matching how `sqlapplet` stays distinct from `apps/play`.
- **Let each embedding host run record queries directly and pass them to `notebookview`.** Rejected. Every host would duplicate statement composition, the read-only classifier gate, `readonly` flags, and row/byte bounds.
- **Collect into a temporary snapshot and display it sealed.** Rejected. Every read would hash, encode, and write throwaway snapshots into storage.
- **Truncate results at a row limit.** Rejected (see SD3).
- **Allow non-read SQL classes live behind a confirmation dialog.** Rejected. Confirmed write/egress execution is what collection provides.
- **Evaluate each record once inside a ClickHouse session or temporary table.** Rejected. ADR-0371 ruled out session-stateful kernels because outputs would depend on prior session state.

## Consequences

### Positive

- Readers can evaluate a notebook over fresh data with its prose, inline figures, and charts intact, without publishing a snapshot.
- The Markdown parser, document format, and trivial presentation evaluator remain identical to sealed notebooks.
- Notebooks carrying stored results remain readable offline and label clearly whether stored or live results are shown.

### Negative

- Each live run repeats collection's server work: a record executes once for itself and once inside every downstream record that references it.
- Separate HTTP requests run over a live database without cross-query snapshot isolation, so a figure and chart over a rapidly changing table can disagree.
- Presentation cells are non-reactive; changing a filter requires changing a record query and rerunning (all records in `Pane`, or the affected dependency group in `apps/notebook` under ADR-0433).
- One document can display two readings with different numbers; the header distinguishes them on screen, though cropped screenshots may not.
- Computed Arrow records stay in process memory up to SD3's limits.
- Live readings require a reachable SQL endpoint, so output varies by host environment.
- Embedding hosts must import [`apps/notebook`](../../apps/notebook), mirroring how applet embedders import `apps/sqlapplet`.
- The SQL server dialed by a live run is declared in the host manifest and reviewed manually, matching collection.

### Neutral

- SQL applets remain a distinct kind: an applet provides an interactive query dock, while a notebooklet renders a narrative document.
- Hosts choose among three notebook integrations depending on what they supply: precomputed relations (`notebookview` bound directly), a document evaluated on a server (`EmbeddedPane` via `NewEmbedded` or `NewEmbeddedDraft`), or a registered slug (`notebooklet.Embed`).

## Migration — Tier 1

Nothing to migrate. All changes are additive: stored notebooks read identically, and `mdnotebook.Collect` preserves its existing behavior.

## Verification plan — Tier 1

- **Default lane (`go test`).** Tests cover `mdnotebook.Compute` against a mock function server while keeping collection fixtures unchanged. They verify SQL security classification across read and non-read buffers, confirm live notebooks remain unsealed without a snapshot pin, and check composed identity attribution in a test host. They also run the SD6 corpus test across registered books and assert minted notebooklet manifests declare only `EmbedCaps`.
- **Integration lane.** Runs each sample notebook live against `clickhouse-local` and compares results row for row against stored records.
- **Headless scenes.** Exercises live runs, stored fallbacks, and error retention in `apps/notebook`, notebooklets opened from the launcher, and an embedded pane inside [`apps/notebookdemo`](../../apps/notebookdemo).
- **Regression signals.** Live rows differing from collected rows over identical data; a non-read notebook executing live; a failed `Pane` run overwriting the previous reading; a truncated result shown as complete; a notebooklet window exposing collection.
- **Gap.** Enforcement of `readonly` and result bounds depends on the server configured in the test lane. Cross-request divergence over a mutating table is documented, not tested.

## Milestones

- **M1 — The computing step.** ✓ Split `mdnotebook.Compute` from `Collect` and enforce SD3's row and byte bounds.
- **M2 — The live pane.** ✓ Implement `Pane`, `EmbeddedPane`, the read-class gate, task execution, and reading switch (SD2–SD5).
- **M3 — Notebooklets.** ✓ Add `KindNotebooklet`, book registration, minter, and corpus validation test (SD6).
- **M4 — First embedder.** ✓ Ship [`apps/notebookdemo`](../../apps/notebookdemo) drawing `EmbeddedPane` beside host content (SD5).

## Open questions

- **Q1: Naming.** "Notebooklet" matches `applet`, `chatlet`, `dashboardlet`, and `workstatelet`, while ADR-0371 Q1 left "notebook" as a working name.
- **Q2: Parameter syntax.** Whether future record parameters belong in frontmatter, in a `SET` prelude admitted by record cells, or in minted manifests.
- **Q3: Restoring live readings across restarts.** Workingsets preserve open notebooks (ADR-0371 §SD10); whether a reopened window automatically triggers a live run remains open.

## Status

Accepted 2026-12-26. Fully implemented across [`public/semistructured/markdown/mdnotebook`](../../public/semistructured/markdown/mdnotebook), [`apps/notebook`](../../apps/notebook), [`apps/notebooklet`](../../apps/notebooklet), and [`apps/notebookdemo`](../../apps/notebookdemo) (SD1–SD7, M1–M4). For [`apps/notebook`](../../apps/notebook) itself, accepted [ADR-0433](./0433-one-notebook-window.md) later replaced `Pane` and the Read/Records two-face split with in-place editing (`sheet`, `desk`, and `cellStack`), group-level `run_live` (v2), dimmed stale results, and *Store results…* (`mdnotebook.SealComputed`); `Pane` and `EmbeddedPane` continue to serve [`apps/notebooklet`](../../apps/notebooklet) and embedding apps.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## Updates

### 2026-12-27 — The pane reads as a report (SD4, SD7, Q2)

SD4 has the header name the reading as sealed or live. It now does so in the
words of the notebook window ([ADR-0433](./0433-one-notebook-window.md) §SD9):
*Stored results*, and whether a query was edited or has none, or *Computed* with
the time of the run. It is one row above the page, beside **Run** and **Show
stored results**. The page is drawn as a report: prose at reading width, pictures
without their controls, and the queries behind **Show queries**. When a reading
replaces another is unchanged.

[ADR-0442](./0442-notebook-values-to-set.md) (proposed) answers Q2 for the
notebook window with a query of constants, and needs nothing of this ADR. The
pane shows the committed values and does not edit them, so SD7's deferral stands
for `Pane` and notebooklets. How a pane would take a reader's value is open.

### 2026-12-27 — The pane runs on the notebook window's engine, and a query is judged by itself (SD3, SD4, SD5)

`Pane` had its own load, classification, run and failure handling beside the
notebook window's `desk`. Two engines meant two sets of rules for one gesture.
The pane is now a `desk` without an editor, under the same `EmbeddedPane`.

- **SD4, what a run replaces.** The pane follows the window
  ([ADR-0433](./0433-one-notebook-window.md) §SD5 with its update of this day):
  results are shown as they answer, and a query that fails keeps the result it
  had, dimmed, with the reason under what reads it. Whole-run replacement goes.
  It kept every result on screen of one run, and it also threw away what had
  answered. The results of one screen can now be of two runs; what is of an
  earlier one says so.
- **SD3, which queries run.** The class is taken per query, and no longer of
  the buffer they make. A query that does not read, does not parse or has
  another's name is not sent, neither for itself nor inside another query's
  statement, and what reads it is not computed. Its cell says why; the others
  run. Before, one such query kept a whole notebook from running. An embedded
  notebook is still refused as a whole, since a host shows a report or none.
- **SD5.** `NewEmbedded` is the one constructor. `NewEmbeddedDraft`, which the
  body names, went with the notebook creator (ADR-0433).

## References

- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md): notebook text format, §SD6 bound rendering, collection, and §SD9 exclusions.
- [ADR-0433](./0433-one-notebook-window.md): single editable notebook window replacing `Pane` inside `apps/notebook` with `sheet`/`desk`/`cellStack`, group-level `run_live` (v2), and `mdnotebook.SealComputed`.
- [ADR-0132](./0132-sqlapplet-sql-defined-applets.md): minted manifests, SQL security classification, and `readonly` execution.
- [ADR-0134](./0134-adhoc-datasets.md) (superseded by ADR-0240): §SD7 embedded applet lifecycle and composed attribution pattern.
- [ADR-0290](./0290-keelson-named-arguments-and-a-trivial-sql-endpoint.md): trivial evaluator backing presentation cells.
- [ADR-0097](./0097-play-reactive-query-graph.md): `apps/play`'s reactive query graph.
- [ADR-0299](./0299-sql-applets-a-tab-loads-from-its-origin.md): read-only gate for unreviewed documents.
- [ADR-0368](./0368-an-embedded-chat-a-chatlet-drawn-in-another-apps-window-under-the-hosts-governance.md): embedded pane governance rules.
- [ADR-0378](./0378-dashboardlets-a-kind-for-a-dashboard-minted-from-a-committed-document.md): dashboardlet minted kind.
- [ADR-0415](./0415-minted-documents-one-book-registry-one-reference-one-window-grammar.md): shared book registry and minted-window header grammar.
- [ADR-0425](./0425-notebook-records-sent-as-play-sends.md): shared play rewrite stage for live runs and collection.
