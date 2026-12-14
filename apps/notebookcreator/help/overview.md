---
type: explanation
audience: end-user
status: draft
title: The notebook creator
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The notebook creator

A sealed notebook (ADR-0371) is a markdown report that holds its own data:
prose, **records** — SQL statements whose results are computed and kept
beside the text — and **presentation cells** that draw a record as a table
or a chart. This window is where an agent writes one for you. It has no
editor: the text is written through the window's operations, by a chat you
shared the window with, and you read what it came to, compare its
revisions, take one back, and hand the result to the notebook window.

The layout was checked with scripted scenes on 2026-12-14, in one theme and
at one window size. It has not been tried with a person, and how well a
model writes a notebook through it was tried on a small number of requests
only.

## Getting a notebook written

Ask a chat for one: "write me a notebook on last week's ingest lag". The
chat asks for access to this window and to the ClickHouse server the
records read, opens the window, and writes. Under **Ask first** each write
waits for your Accept in the chat; under **Act** it is applied and listed
here as a revision.

Nothing an agent does here is stored outside the window. A run reads the
server and keeps the results only as long as they are on screen. The
draft, its name and its revisions are kept when the window is closed and
come back when the app is opened again from the launcher or by a chat:
there is one kept draft, the last one closed. To start another notebook in
a window that came back with one, revert to the empty draft; the earlier
text stays in the revision list.

## Where things are

The status row says where the draft stands — `empty`, `unreadable`,
`written`, `running`, `computed` or `ready` — then its name, its current
revision and its size, and offers **Open in notebook**. A click on the
phase opens the machine behind it. A problem of the window itself, such as
a run the server did not answer, is a chip in the row under it, beside the
outcome of the last export. The **Notebook** menu in the window's menu bar
holds the ways the notebook leaves the window.

Under the status row are four tabs:

- **Notebook** draws the draft as a notebook. **Run live** computes its
  records on the server, read-only, and draws the tables and charts over
  the results; until then a cell that needs a record says it was not run.
  A change to a record lets the results go, since they were computed from
  other statements; a change to anything else keeps them, and the text is
  drawn over them again. A run that fails lists every record that failed
  under the status row's problems, and leaves the earlier results on
  screen.
- **Source** shows the markdown as it is written.
- **Revisions** lists every state of the text, newest first, with who wrote
  it and the writer's note. A click on one shows what it changed against
  the one before it. **Revert to this revision** makes it the current one
  again as a new revision, so nothing between is lost.
- **Problems** lists what stands between the draft and a notebook that
  reads: problems of the text, presentation cells the records do not
  answer, figures that name nothing, and lint findings about the markdown.
  The agent reads the same list.

## Keeping the notebook

The **Notebook** menu writes the draft to a file you choose, named after
the draft, in three forms:

- **Export…** writes one file, `<name>.lading.arrow`, that holds the
  notebook and the results of the last run: the text with a frontmatter
  that lists each record's result, the figures in its sentences filled in
  with their values, and the results beside it. The notebook window's
  **Open file…** opens it as a sealed notebook, with no server.
- **Export as HTML…** opens a **Page** tab that shows the notebook as one
  page a browser reads with nothing beside it; **Save…** in the tab writes
  `<name>.html`. The window draws each chart alone for a moment while it
  takes its picture.
- **Export text…** writes the markdown as it is written, `<name>.md`, with
  no results.

The first two hold results, and a draft's only results are those of a live
run of the current records. Until the records ran, both are greyed and
say so; a change to a record greys them again. A draft without records has
nothing to run and exports at once. An export stores nothing anywhere
else, and no agent can start one: each begins with your file dialog.

**Open in notebook**, in the status row and the menu, opens the notebook
window on the draft's text instead. That window collects it — runs every
record once and stores the results beside the text as a snapshot in the
lading store. Collection writes to the store, so it asks you each time.
The notebook window holds a copy: a later change here does not reach it,
and opening it again makes another.

## Limits

- One draft per window. A second notebook is a second window.
- A draft holds at most 48 KiB of text, which is what the window host
  carries from one window to another, and its 200 newest revisions. A
  closed window keeps the text and the newest revisions that fit beside
  it in 60 KiB, compressed. A test with a text of about 5 KiB written in
  60 steps keeps all of them; a long text rewritten whole each time keeps
  few.
- The draft cannot embed images or recordings: those are files beside a
  collected notebook, and a draft has no directory.
- Only records that read may run. A statement that writes is refused, here
  and at collection.
- A record's result is bounded as in the notebook window's live reading;
  a record over the bound fails the run and says so.

## Operating the window as an agent

Read **Writing a notebook** before the first write: it has the text format
and the order of work. The catalog has three resources a write or a run
moves: `draft` (the text, named by its revision, and the name), `reading`
(what the Notebook tab shows of it and the run that computed it) and
`view` (the tab). `handover` is the outcome of the last **Open in
notebook**.

| Operation | Kind | What it does | Refused when |
| --- | --- | --- | --- |
| `get_draft` | query | the draft's text, its revision, its name, its records and whether they were run; or an earlier revision's text | the revision asked for is not kept |
| `list_cells` | query | the cells in order: kind, a record's name, a renderer, the lines each occupies, how it starts | the text cannot be read as a notebook |
| `check_draft` | query | problems of the text, lint findings, and of a live reading the cells with no answer, what the text names that the records do not hold, and every figure with the value it shows; `Ready` when nothing is listed and the records were run | never |
| `list_revisions` | query | the revisions, newest first, with who made each, its note, and lines added and removed | never |
| `list_renderers` | query | the renderers a presentation cell may name in this build | never |
| `list_formats` | query | the formats a figure or a column may ask for, with their parameters, and how to write one | never |
| `check` | external read | one value of a record the last run computed, read from the results on screen, for a claim chat's `cite` checks | no live reading is on screen; the claim names another run; the statement is more than a pick of one column of one row, the row picked by `WHERE column = constant` where the record has several |
| `get_reading` | query | whether the Notebook tab shows a live reading, how the last run ended, and why the records may not run | never |
| `describe_records` | query | each computed record's row count and its columns with their types | no live reading is on screen |
| `sample_record` | query | up to 20 of a computed record's first rows as text, NULL kept apart from empty | no live reading is on screen; no record of that name |
| `write_draft` | command, document | replaces the whole text | the text is over 48 KiB or not UTF-8 |
| `edit_draft` | command, document | replaces a text that occurs exactly once, or every occurrence with `replace_all`; with `edits`, several such replacements as one write | the text occurs nowhere, or more than once; of several edits none is written |
| `insert_cell` | command, document | writes a new cell before the cell named, or after the last, with its fence and id line | the kind is not prose, record or presentation; a record has no name or one that is not an identifier; a presentation cell has no renderer; the cell is out of range |
| `replace_cell` | command, document | writes one cell anew | as `insert_cell` |
| `remove_cell` | command, document | removes one cell | the cell is out of range |
| `revert_draft` | command, document | makes an earlier revision current again, as a new revision | the revision is not kept |
| `rename_draft` | command, document | names the draft: the file name it is handed over under | the name is not lower-case letters, digits, `-` and `_` |
| `run_live` | command, run, async | computes every record on the server, read-only, and draws the notebook over the results; settles with each record's rows and columns and each figure's value | the draft is empty, not a notebook or has no record; a run is under way; a statement does not only read; the task's grant does not list the server; records fail or are over their bound, each listed with its own reason |
| `show_stored` | command, view | lets the live reading go | never |
| `show_view` | command, view | shows the `notebook`, `source`, `revisions` or `problems` tab | the view is none of the four |
| `show_cell` | command, view, async | brings the Notebook tab to the front and scrolls it so that one cell, by its index in `list_cells`, stands at the top; settles when the scroll has come to rest, with the cell | the draft is empty or cannot be read as a notebook; the index is none of its cells |
| `open_in_notebook` | command, view | opens the notebook window on a copy of the text, where it is collected and exported | the draft is empty; the window has no bus |
| `draft_state` | query | the draft's phase, the edges out of it and the last 16 transitions | never |
| `draft_machine` | query | every phase and every edge | never |

The host refuses a command when what it writes moved since its writer
last read it, as it does in every window. Here that is the `draft` and,
for a write to the text, the `reading` it lets go: after you revert, or
run the records yourself, the agent's next write ends as a conflict, and
it reads the draft again before it redoes the change. The host keeps what
each writer read; no operation takes a revision as an argument. A run that
did not answer leaves the earlier reading on screen and so moves nothing:
the write that mends the statement is not held up by it. `run_live`,
`show_stored`, `revert_draft` and `rename_draft` do not depend on what was
read and are not refused for it.

A write that leaves every record's name and statement as the last run
computed them keeps that run's results: the new text is drawn over them
without the server being asked, and the Notebook tab's line still says
when they were computed. A write to a record lets them go, as does **Show
stored**. A write answers once its text is drawn, so a read that
follows it sees the reading it left.
