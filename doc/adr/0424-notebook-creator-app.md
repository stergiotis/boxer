---
type: adr
status: proposed
date: 2026-12-14
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0424: A notebook creator: a window whose draft an agent writes through operations and a person reviews by revision

## Context

A notebook is a markdown document of typed cells
([ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)):
prose, SQL records, presentation cells and figures in sentences. The
notebook app reads one, runs its records live
([ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md))
and collects them. Nothing writes one. A person writes the text in an
editor; a model in the chat can write the same text into the chat's
artefact
([ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md)),
where it is prose with code fences: no record is run, no chart is drawn,
and the model learns of a misspelt column when a person opens the file
elsewhere.

What the chat's artefact gives a person is the thing to keep: one document
the model writes, a list of revisions, a diff between two of them, and a
revert. What it cannot give is the notebook's reading of the text.

What constrains the answer:

- **An agent reaches an app through its operations catalog**
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).
  The host asks the person before a document command in suggest mode,
  holds a command to the revision of each resource it writes that its
  writer last saw (§SD4), and logs who changed what. An app that adds its
  own approval or its own revision argument repeats the host.
- **A record's statement is run only when it reads** (ADR-0380 §SD3), on
  a read-only connection, and a text change drops what was computed.
- **A window's kept state is its launch configuration**
  ([ADR-0148](./0148-app-workingsets.md)), and the window host bounds a
  launch configuration (64 KiB when this was written). The same bound
  holds for a configuration one window opens another with
  ([ADR-0135](./0135-app-launch-requests.md)).
- **The model reads what a query returns.** A draft has to be readable
  whole in one result, and a record's shape has to be available without
  the model reading the drawing.

## Design space (QOC)

**Q1 — Where the draft lives.** A window of an app of its own (chosen);
a mode of the notebook app; or a second kind of artefact inside the chat.
Inside the chat, the document would be reachable only by the chat's own
tools, and a second coordinator would have to repeat them. As a mode of
the notebook app, a window that reads a finished notebook and a window an
agent is writing into would share one catalog, one phase machine and one
help book, each with two meanings. An app of its own costs a package and
a manifest, and the notebook app has to lend its pane.

**Q2 — What the agent writes.** The text (chosen), with commands that
address it whole, by a unique fragment, and by cell; or a structured
document the app serialises. The text is the format a person reads, a
file holds and the notebook app opens, and the help page that teaches it
serves all three. A structured document would need a second schema kept
equal to the parser's.

**Q3 — How the model sees its work.** The notebook's own reading of the
text, as the embedded notebook pane computes it (chosen); or a reading
the creator computes itself. The second would let the creator's notion of
"runs" and the notebook app's drift apart.

**Q4 — Whether a run stores.** A run is a live reading and stores nothing
(chosen); or the creator collects. Collection writes blobs under a pin and
belongs to the document's home, which a draft does not have yet.

**Q7 — How the notebook leaves the window.** A hand-over to the notebook
window and exports to files the person chooses (chosen); the hand-over
alone; or a save to the lading store. With the hand-over alone, a person
who wants the file passes through a second window and a collection that
runs the records again. A save to the store is collection under another
name. An export is the notebook window's own, taken from the pane, and
writes nothing but the file.

**Q5 — Concurrency between the agent and the person.** The host's check
on declared resources (chosen); or a base revision argument on each
write, as the chat's artefact has. The artefact is a tool of the chat's,
outside the operations contract, and has to carry its own check. A
command of an app's is already held by the host.

**Q6 — What a closed window keeps.** The text and as many of the newest
revisions as fit the bound, compressed (chosen); only the text; or a
store of the app's own. A store would outlive the launch configuration's
bound and would be a second place a draft lives, to be listed, named and
cleaned.

## Decision

`apps/notebookcreator` is an app whose window holds one draft. An agent
writes the draft through the app's operations; the window shows a person
the notebook as it reads, the source, the revisions with the change each
made, and the problems. The window has no editor.

### SD1 — One draft a window, and its revisions

A draft is a name and a text. Every change is a revision with a number
that only grows, the writer, a note the writer gave, and the span of
lines it changed. A revert is a new revision holding an earlier text, so
the list is the history as it happened. A change that leaves the text as
it was makes no revision.

The text is bounded (48 KiB) so that it, and a hand-over that carries it,
fit the window host's bound on a launch configuration. The number of kept
revisions is bounded too; the oldest go first.

### SD2 — The operations

The catalog declares four resources: `draft`, `reading` (which reading
is on screen and the run that computed a live one), `view` (which tab is
in front) and `handover`. `reading` names what is on screen and not how
the last run ended: a run that did not answer leaves the earlier reading
there, so it moves nothing, and the write that mends the statement is not
a conflict.

- **Writes.** `write_draft` replaces the text; `edit_draft` replaces a
  fragment that occurs once (or every occurrence, when asked), or
  several such fragments as one write, of which all are placed or none;
  `insert_cell`, `replace_cell` and `remove_cell` address a cell by its
  index in `list_cells` and spell the fence, the renderer and the `^id`
  line themselves. All five are document commands that write `draft` and
  `reading`: a text with other records lets the live reading go, and that
  is the writer's change, not the person's.
- **Reads.** `get_draft` (the text, or an earlier revision's),
  `list_cells`, `list_revisions`, `list_renderers`, `list_formats`,
  `check_draft`, `get_reading`, `describe_records` and `sample_record`.
  The last two report what a live run computed: each record's columns,
  row count and first rows as bounded text.
- **Running.** `run_live` computes the records and settles when they
  landed or were refused; `show_stored` goes back.
- **Checking a claim.** `check` is the external read a cited claim is
  checked by (SD9).
- **The rest.** `revert_draft`, `rename_draft`, `show_view`, `show_cell`,
  `open_in_notebook`.

There is no approval step and no base-revision argument in the app. The
host's suggest mode asks the person before a document command (ADR-0269
§SD5), and the host refuses a write whose writer last saw another
revision of `draft` or `reading` (§SD4), with a reason that names the
query to read again. `run_live`, `show_stored`, `revert_draft` and
`rename_draft` do not depend on what their writer read and say so in
their specification.

Every write answers with the new revision and with the problems of the
text as it now stands, so a model learns of a misspelt fence in the
answer to the write that made it.

`show_cell` scrolls the Notebook tab so that one cell stands at its top,
which is how a model shows the person the part of a long notebook it
means, and what it does before it reads the window's tree to point at
something there. The host animates a scroll, so the call settles when the
scroll has come to rest and not when it was asked for: a tree read in the
same round would otherwise hold the cell on its way. The scroll is the
notebook view's and the pane's (`View.ScrollToCell`,
`EmbeddedPane.ScrollToCell`); the notebook window does not offer it as an
operation, since it has no query that numbers its cells.

A write settles once its text is drawn, which for a text drawn over a
run's results (SD3) is some frames after it was applied. A read that
follows a write therefore sees the reading the write left, and a model
that writes and then checks, describes or cites is not told that nothing
was run. The alternatives were to answer reads from the kept results
while the new text is still being drawn, which would report figures and
cell refusals of the text before it, and to draw on the frame, which
stalls the window for a large record.

### SD3 — The reading is the notebook's own

The window embeds the notebook app's pane, in a draft mode the notebook
app gains for it:

- A draft pane starts with no notebook and takes a new text at any time.
  A text that is not a notebook leaves it empty; a text whose statement
  writes is shown and not run, where the reader of a finished notebook
  refuses the file.
- A record without a stored result is *not run*, not failed. The reader's
  view gains that state: the cell is drawn in a neutral tone, the status
  row that speaks of sealing is left out, and a not-run record is not
  counted as refused.
- A run keeps each record's shape beside the drawing, which is what
  `describe_records` and `sample_record` return.

`check_draft` gathers what the parser, the markdown linter, the checks
the creator adds (a figure naming no record, a format there is none of,
an unknown renderer, no record at all) and the last run say, and reports
`ready` when nothing is open and the results on screen are of the current
records.

**A run judges every record.** A record's statement carries the records
before it as a `WITH` list, so one bad statement fails every record after
it and the server quotes the bad one each time. A run that stopped at the
first failure named whichever record failed first, with a text that was
another record's. The pane's run therefore computes every record
(`mdnotebook.ComputeOptions.Every`): a record that failed after another
did either reads a failed record, and is reported as not computed for it,
or is sent again without the failed ones, which leaves the server nothing
to object to but the record's own text. `run_live` settles with every
failure, each at a length the statement can be mended from; the board
keeps one condition with the records as its items. This holds for the
notebook window's pane too.

**A write that leaves the records keeps their results.** A draft pane
keeps the last run that answered. A text whose records have, in order,
the names and statements of that run is drawn over its results off the
frame, without the server being asked; the pane's line keeps the run's
time. So the writes of prose, figures and presentation cells that follow
a run cost no second run, and `reading` does not move with them. A change
to a record lets the results go, since a later record may read it.
**Show stored** lets them go on request.

**A figure's text is a placeholder.** A bound reading draws a figure's
value in place of the link's text (ADR-0380), and sealing writes it in
(ADR-0371 §SD8), so the text is not held to the value. `check_draft` and
a run's outcome list each figure with the value it shows and the time
the results are of, which is what a writer otherwise typed by hand and
got wrong on data that moves.

**A record is sent as a play window sends it.** Play's pre-execute stage
is applied to each record's statement, at a live run and at collection
([ADR-0425](./0425-notebook-records-sent-as-play-sends.md), which amends
ADR-0371 §SD10): column handles and macros work in a record as in play. A
model that explored in a play window can write its statement into a
record unchanged. What play adds around a statement — parameters,
`keelson('…')` and session tables — is not a record's, and the help page
says so. A record the server refuses lists the steps of the rewrite that
failed on it.

A run an agent asks for is refused unless the task's grant names the
server the records run on; the manifest declares that destination, so a
task that opens the window is asked for it.

### SD4 — The phase

The window has one phase, derived from the draft and the pane and shown
as a chip: empty, unreadable, written, running, computed, ready. It is
readable as `draft_state`, and its rules as `draft_machine`.

### SD5 — The ways out: a hand-over and three exports

`open_in_notebook` opens the current text in a notebook window, by a
launch request carrying the text. The copy is the notebook app's from
then on: collecting and publishing to the store are done there. The
creator does not collect.

The window's **Notebook** menu exports the draft to a file the person
chooses, in the forms the notebook window writes:

- **one file with results** (`.lading.arrow`): the notebook sealed over
  the results of the live reading on screen — the text with its
  frontmatter and its figures' values, and each result as a blob beside
  it — as a dump of one snapshot of a fresh mount. The notebook window
  opens it as a sealed notebook.
- **one HTML page**
  ([ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md)), of the same sealed
  notebook, from a Page tab.
- **the text alone** (`.md`), as it is written.

The first two need results, and a draft's only results are a live run's
of the current records: they are greyed, with the reason, until the
records ran, and again after a write to a record. A draft pane therefore keeps, beside
the drawing, the run's results sealed as collection would store them.

An export starts with the host's save dialog. It is a person's gesture
and not an operation: an agent has no way to answer a dialog, and nothing
is gained by letting it open one.

The exports are the embedded pane's (`notebook.Exports`), not the
creator's: a pane over a notebook with a directory exports what the
directory stores, as the notebook window does.

### SD6 — What a closed window keeps

The workingset is the name, the text and the newest revisions that fit
the bound, compressed. A plain open of the app brings the kept draft
back; an agent that wants a new notebook in such a window reads the draft
first and reverts to revision 0 or writes over it, and the help page says
so.

### SD7 — Shared code

- Cell edits are functions of a text in `mdnotebook`, beside the parser,
  so a cell command and a person's tool spell a cell the same way.
- The line diff the chat's artefact panel drew becomes a widget,
  `widgets/linediff`, which both panels use.
- The notebook app's pane gains the draft constructor, `SetText`,
  `Records` and the not-run state; the reader view gains `Unrun`.
- The notebook window's file round trip and its Page tab no longer belong
  to the window: the round trip is one type the window's doors and a
  pane's exports both run on, and the Page tab takes what it needs of its
  host with each call.

### SD8 — Deferred, recorded

- **More than one draft a window, and drafts that outlive the bound.**
  A notebook past 48 KiB of text is written elsewhere.
- **Blob cells.** A draft holds text cells; images and other blobs come
  with collection, in the notebook app.
- **Publishing to the lading store** from the creator. A file and the
  hand-over are the ways out.
- **An export an agent starts**, to a place a grant names instead of a
  dialog.
- **A person's edit in the window.** The person reverts; a correction in
  words goes through the conversation.
- **The grant check on the notebook app's own `run_live`.** The creator
  checks the destination for an agent's run; the notebook app's command
  does not, and is left as it is here.
- **The new-notebook case of SD6.** A launch argument that says "start
  empty" would remove the step from the help page.
- **Results kept record by record.** A change to one record lets every
  result go. Keeping the results of the records before it, or of the ones
  that do not read it, would mix results of two times in one reading.
- **A command that writes the figures' values into the text.** The
  values are drawn and exported without it.

### SD9 — A cited claim is checked against a record

The window offers `check`, the operation chat's `cite` dispatches an
assertion to
([ADR-0340](./0340-cited-replies-assertions-the-window-checks-and-verdicts-in-the-journal.md)
§SD3). Every read of the results — `run_live`'s outcome,
`describe_records`, `sample_record`, `check_draft` — names the run that
computed them, which is what a claim rests on. Text drawn over a run's
results keeps the run's number.

Here the assertion is a presentation statement: it picks one column of
one row of a record. A record of several rows is cited by the row a
column names — `WHERE column = constant` over a text, whole-number or
boolean column, several joined by `AND` — which picks rows and computes
nothing; a cell takes no such clause (ADR-0371 §SD6). Without it a claim
about a table's row could only rest on a record made for that one row, or
on another window's data. It is answered from the results the window
holds, by the evaluator the cells use, and the server is not asked. That is
narrower than play's check, which runs a statement on the server, and it
is so on purpose: a claim about a notebook is a claim about what the
notebook shows, and a number that is not a record's column belongs in a
record before it is stated. The scope rule of ADR-0340 §SD3 holds by
construction, since the evaluator reads nothing but the records; a check
names its run, and a claim about another run is a conflict that says
which is held.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `apps/notebookcreator` | the app, its launch configuration, catalog, help book, tour and scenes | the app registry's consumers (carousel, capability check), the package property table |
| `mdnotebook` | cell insert, replace and remove over a text; `ComputeOptions.Every`, `RecordErrors`, `Failures`; `StatementsKey`, `Collected.Decode`; a record's parse error carries the parser's positions | `Collect` and `Buffer` show the positions too |
| `widgets/notebookview` | the not-run state (`Source.Unrun`, `Check.Unrun`) | `Sealed()` is false for an unrun reading |
| `apps/notebook` | the draft pane, record shapes, figure values, `Classified`, `OnScreen`, `LiveRun`, `LiveResults`; `LiveState.Failed`; the window's own `reading` resource names what is on screen; `Exports` and `ExportCaps` | ADR-0380 §SD5's one constructor now has a draft sibling; a dated entry there when this is accepted |
| the creator's manifest | the save-dialog capability | — |
| `widgets/linediff` | the diff the chat's artefact panel had | `apps/chat` uses the widget |
| environment | `BOXER_NOTEBOOKCREATOR_DRAFT`, a scene's seed ([ADR-0009](./0009-environment-variable-registry.md)) | `doc/env-vars.md` |

## Alternatives

- **A notebook artefact inside the chat** (Q1). No new window to open,
  and the chat would own a second document type with tools only its own
  coordinator can reach.
- **A mode of the notebook app** (Q1). One app fewer; a catalog in which
  half the commands are refused in each mode.
- **An approval gate in the app**, as the artefact's accept step. The
  host's modes already decide when the person is asked, for every app.
- **A base revision on each write** (Q5). Built first and removed: the
  host refused the same writes for the same reason, and with a second
  message.
- **Storing the results of a run in the draft** (Q4). The draft would
  stop being the text.
- **Structured cell arguments only**, without `write_draft` and
  `edit_draft`. A model that has the whole text in mind would pay a call
  a cell, and a change inside a long prose cell would resend the cell.
- **An uncompressed history, or the text alone** (Q6). The first keeps
  few revisions of a long draft; the second loses the list a person
  reviews by on the first close.

## Consequences

### Positive

- A model can write a notebook and see whether it reads, runs and draws
  before a person looks at it, through the catalog any coordinator has.
- The person's view is the notebook as the notebook app would show it,
  with the revisions beside it.
- Concurrency, approval and attribution are the host's, with nothing of
  the app's to keep in step.
- A notebook an agent wrote can be handed on as one file or one page
  without a second window, a store or a second run.

### Negative

- A draft is bounded at 48 KiB, by a bound of the window host's that this
  decision does not own.
- The revisions kept across a close are the newest that fit; a long
  draft keeps few, and none are kept anywhere else.
- A plain open shows the last draft, which an agent asked for a new
  notebook has to notice and clear.
- An agent's write after the person's revert or run ends as a conflict
  and costs a read and a second write.
- A run settles one frame after its records landed, so that the query a
  caller sends next reads a view that holds them.
- The notebook pane has two constructors and the reader view one more
  state; a notebook with a missing stored result reads differently in a
  draft pane and in a reader.
- The creator checks the grant's destination for a run and the notebook
  app does not; the two answer the same question differently until that
  is settled.
- The figures of a model's sentences are whatever the last run computed;
  nothing is sealed until the notebook app collects or the person
  exports.
- A draft pane holds each run's results twice, once drawn and once as
  blobs, within the live reading's bounds.
- An exported file is sealed over results nobody published: its mount is
  fresh, and it is in no store until someone loads it.

### Neutral

- A notebook file, the notebook app's reading of it and a notebooklet
  are unchanged. The chat's artefact panel draws its diff with the same
  code, moved.

## Migration — Tier 1

Nothing to migrate.

## Verification plan — Tier 1

- **Lane.** The default `go test` of `apps/notebookcreator`,
  `apps/notebook`, `mdnotebook`, `widgets/notebookview` and
  `widgets/linediff`; two scenes on the headless host, one of which needs
  a ClickHouse server.
- **What would fail.**
  - The draft: a revision per change and none for an unchanged text; a
    revert as a new revision; the bounds on text, notes and count; the
    kept history read back, in order, within its budget, and refused when
    it is not what the app wrote.
  - The cell commands: each spells a cell the parser reads back as the
    same cell; an index out of range, a presentation cell without a
    renderer and a body that holds a fence are handled or refused.
  - The engine: a write by a writer that did not read is refused; a
    write after another's write is a conflict; a write after the
    writer's own run applies and the reading's change is attributed to
    it; a query sent on a run's settlement finds the records.
  - The run: refused for an empty or unreadable draft, without a record,
    while one runs, and for an agent whose grant lacks the server; its
    outcome names the records and each figure's value. Every failed
    record is listed with its own reason, in document order: the one the
    server refused, the one that reads it, and one that is wrong on its
    own; a failure's text is not cut at the board's bound; a cancelled
    run is not a list of failures.
  - The reading: a run that failed does not make its caller's next write
    a conflict; a write that leaves the records is drawn over the run's
    results without the server being asked, keeps the run's time and
    moves nothing a writer read; a write to a record lets the results go,
    and the statements written back have them again.
  - The text's checks: a figure's format there is none of is a problem
    of the write that made it and names the formats there are.
  - The check: a claim is read from the record on screen and names its
    run; an aggregate, several rows or columns, a record or column that
    does not exist and a statement reading no record are refused; another
    run's number is a conflict.
  - The pane: a draft pane follows its text, runs it, and shows a
    writing statement without running it; a not-run record is neither a
    problem nor a refusal.
  - The exports: the text is written at any time and equals the draft;
    the file with results is refused until the records ran, and what it
    writes is opened by the notebook window as a sealed notebook; the
    page holds a value of the run; a write to a record greys both again;
    a dialog the
    person closes is no failure. The notebook window's own export and
    page pass their tests unchanged.
  - The scenes: a seeded draft shows its tabs and revisions, and a menu
    whose exports with results are greyed; a scripted model in the chat
    opens the window, writes two records, runs them once, writes the
    prose and a chart, names the draft and checks it; the window ends
    *ready* on a live chart over that one run, the figure of the model's
    reply is cited and held, and Export as HTML… takes the page to the
    save dialog.
- **Gap.** A model that is not scripted, as a repeatable check; the
  person's side of a conflict with someone at the window; the hand-over
  followed by a collection; a draft near the bound on a host with a slow
  frame; an exported page opened in a browser, and an export in a browser
  tab's host.

## Status

Proposed 2026-12-14, built with the proposal. The verification plan holds
in the tests of the packages it names and in the scenes
[01_seeded_draft](../../apps/notebookcreator/scenes/01_seeded_draft.scene.md)
and
[chat-notebookcreator](../../apps/notebookcreator/scenes/chat-notebookcreator.scene.md).
Not verified: the items of the gap. One unscripted drive on 2026-12-14,
with a hosted model and the help book as its only instruction, wrote a
notebook of three records, a chart and a table that ended *ready*; it
left the draft unnamed. One run is an observation, not a result.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md) §SD1, §SD3, §SD5, §SD10 — the cells, their spelling, figures, and the notebook app.
- [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md) §SD3, §SD4, §SD5 — what is run live, a whole run, and the one pane.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) §SD4, §SD5, §SD6, §SD8 — the frame and its revision check, effects and modes, the grant, the person's gesture on the same path.
- [ADR-0340](./0340-cited-replies-assertions-the-window-checks-and-verdicts-in-the-journal.md) §SD3 — the check a cited claim is dispatched to.
- [ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md) — the artefact whose role this takes for a notebook.
- [ADR-0148](./0148-app-workingsets.md) and [ADR-0135](./0135-app-launch-requests.md) — the kept state and the hand-over as launch configurations.
- [ADR-0413](./0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md) — the problems the window publishes.
- [ADR-0045](./0045-imzero2-fsmview-widget.md) — the phase chip.
