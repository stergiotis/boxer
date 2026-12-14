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
the pane shows, and its records), `view` (which tab is in front) and
`handover`.

- **Writes.** `write_draft` replaces the text; `edit_draft` replaces a
  fragment that occurs once (or every occurrence, when asked);
  `insert_cell`, `replace_cell` and `remove_cell` address a cell by its
  index in `list_cells` and spell the fence, the renderer and the `^id`
  line themselves. All five are document commands that write `draft` and
  `reading`: a new text lets the live reading go, and that is the
  writer's change, not the person's.
- **Reads.** `get_draft` (the text, or an earlier revision's),
  `list_cells`, `list_revisions`, `list_renderers`, `check_draft`,
  `get_reading`, `describe_records` and `sample_record`. The last two
  report what a live run computed: each record's columns, row count and
  first rows as bounded text.
- **Running.** `run_live` computes the records and settles when they
  landed or were refused; `show_stored` goes back.
- **The rest.** `revert_draft`, `rename_draft`, `show_view`,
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
the creator adds (a figure naming no record, an unknown renderer, no
record at all) and the last run say, and reports `ready` when nothing is
open and the records ran on the current text.

A run an agent asks for is refused unless the task's grant names the
server the records run on; the manifest declares that destination, so a
task that opens the window is asked for it.

### SD4 — The phase

The window has one phase, derived from the draft and the pane and shown
as a chip: empty, unreadable, written, running, computed, ready. It is
readable as `draft_state`, and its rules as `draft_machine`.

### SD5 — The hand-over

`open_in_notebook` opens the current text in a notebook window, by a
launch request carrying the text. The copy is the notebook app's from
then on: collecting, sealing and saving are done there. The creator does
not write files and does not collect.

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

### SD8 — Deferred, recorded

- **More than one draft a window, and drafts that outlive the bound.**
  A notebook past 48 KiB of text is written elsewhere.
- **Blob cells.** A draft holds text cells; images and other blobs come
  with collection, in the notebook app.
- **Saving to a file or a store** from the creator. The hand-over is the
  only way out.
- **A person's edit in the window.** The person reverts; a correction in
  words goes through the conversation.
- **The grant check on the notebook app's own `run_live`.** The creator
  checks the destination for an agent's run; the notebook app's command
  does not, and is left as it is here.
- **The new-notebook case of SD6.** A launch argument that says "start
  empty" would remove the step from the help page.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `apps/notebookcreator` | the app, its launch configuration, catalog, help book, tour and scenes | the app registry's consumers (carousel, capability check), the package property table |
| `mdnotebook` | cell insert, replace and remove over a text | — |
| `widgets/notebookview` | the not-run state (`Source.Unrun`, `Check.Unrun`) | `Sealed()` is false for an unrun reading |
| `apps/notebook` | the draft pane, record shapes, `Classified` | ADR-0380 §SD5's one constructor now has a draft sibling; a dated entry there when this is accepted |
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
  nothing is sealed until the notebook app collects.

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
    outcome names the records, and a text change drops them.
  - The pane: a draft pane follows its text, runs it, and shows a
    writing statement without running it; a not-run record is neither a
    problem nor a refusal.
  - The scenes: a seeded draft shows its tabs and revisions; a scripted
    model in the chat opens the window, writes four cells, runs them,
    names the draft and checks it, and the window ends *ready* on a live
    chart.
- **Gap.** A model that is not scripted, as a repeatable check; the
  person's side of a conflict with someone at the window; the hand-over
  followed by a collection; a draft near the bound on a host with a slow
  frame.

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
- [ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md) — the artefact whose role this takes for a notebook.
- [ADR-0148](./0148-app-workingsets.md) and [ADR-0135](./0135-app-launch-requests.md) — the kept state and the hand-over as launch configurations.
- [ADR-0413](./0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md) — the problems the window publishes.
- [ADR-0045](./0045-imzero2-fsmview-widget.md) — the phase chip.
