---
type: adr
status: accepted
date: 2026-12-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-22
---

# ADR-0433: One notebook window: a person and an agent change the same cells where they stand

## Context

A notebook is a markdown document of typed cells
([ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)).
Writing one takes several places: prose is edited in mdedit, queries in the
notebook window's Records face and then taken back into the text, and an agent
writes in the notebook creator (ADR-0424), where the person can
review and revert but not edit. A change to one query of a draft drops every
result, so the person loses the comparison they were making. An agent's changes
are listed in a tab beside the document they changed.

The primary reader is an analyst who knows SQL and the tables, has to answer a
question and explain the answer to someone else, and may have a chat do part of
the writing. The tasks, the screen, the words and the order of work are in the
[UX plan](../adr-background-work/notebook-window-ux-plan.md); this record holds
the decisions it rests on.

Three things constrain the answer:

- **The host turns away more than one cell's worth.** A command is held to the
  revision of each resource it writes
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
  §SD4), and refused while the app reports that the person is editing that
  resource. The notebook's text is one resource, so a person typing in one
  cell would keep an agent out of all of them.
- **A readback is a frame late.** When a cell above the one being edited grows,
  the app learns its height after the frame that showed it.
- **A sealed notebook has no time per result.** Its frontmatter lists each
  record's blob and the hash of its statement. Collection runs every record
  again, so what is stored may not be what the person read.

### What the prototype showed

A prototype, removed from the tree once the window was built, edited text and
query cells in place while a scripted agent wrote 16 times. Figures are from 2026-12-21, one run each on a
headless host. Nobody but its author has used it.

- No typing was lost and the caret did not move.
- On a text of 416 cells and 53 KB, the Go side of a frame took about 20 to
  30 ms with every cell drawn, and 2.95 ms at p95 with space standing in for
  cells far from the view.
- When an agent changed a cell in view above the open one, the open cell was
  28 points off for up to four frames with the scroll corrected from Go. With
  the client operation of SD4, tried on a separate build, it was at most 1.0
  point off, which is below the 1.5 points that operation lets be.

## Design space (QOC)

**Question.** Where does a person edit a notebook that an agent may be editing
too?

**Options.**

- **O1** — Two windows as now: the creator for the agent, the notebook window
  for the reader, each gaining what the other has.
- **O2** — One window with an editor pane beside the rendered document.
- **O3** — One window, each cell edited where it stands.

**Criteria.**

- **C1** — A person can change what they are looking at without finding it again
  elsewhere.
- **C2** — An agent's change is read and settled on the thing it changed.
- **C3** — A person and an agent can work at once without losing text.
- **C4** — What the toolkit already has; how much is new.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong
negative.

|    | O1 | O2 | O3 |
|----|----|----|----|
| C1 | −− | −  | ++ |
| C2 | −  | +  | ++ |
| C3 | +  | −  | +  |
| C4 | +  | ++ | −  |

O2 is what mdedit does, and is the cheapest. It gives half the window to a
second copy of the document, and leaves one text with one caret for both
writers. O3 was the risk, which is why it was prototyped before this was
written.

## Decision

The notebook app has one window and one document. A person edits a cell where it
stands, an agent changes cells through the app's operations, and each change
shows on its cell with its writer and a way back. The notebook creator is
merged into it.

### SD1 — One app, and what becomes of ADR-0424

`apps/notebook` stays and takes over the creator's catalog, history and
exports. `apps/notebookcreator` is removed. ADR-0424 kept them apart because one
catalog would carry two meanings, a finished notebook that is read and a draft
an agent writes. Once the person edits in place, every notebook is a text both
may change, and the difference is only whether it has stored results.

When this record is accepted, ADR-0424 becomes superseded by it:

| ADR-0424 | Here |
| --- | --- |
| Q1, an app of its own; the window has no editor | reversed |
| SD1, numbered revisions with writer, note and span | kept, per cell (SD6) |
| SD2, the operations | kept; the cell writes change their precondition (SD3) |
| SD3, not-run records, every record judged, prose writes keep results | kept; a change to a record no longer drops the results (SD5) |
| SD4, the phase | merged into the notebook window's machine |
| SD5, hand-over and exports | the hand-over goes, the exports stay |
| SD6, what a closed window keeps, and the 48 KiB bound | kept until the draft store (SD10) |
| SD9, a cited claim is checked | kept |
| SD8, a person's edit deferred | reversed |

The embedded pane and the notebooklets draw the same document and do not edit.

### SD2 — Selected and open

A cell is *selected* by a click or the arrow keys, and *open* while it is
edited. A click on the selected cell opens a text or a query; *Edit* or Enter
opens any cell. At most one cell is open. A text cell opens in `widgets/mdblocks`, a
query in `widgets/sqleditor`. A click on a control inside a cell reaches the
control and selects the cell.

Escape closes the open cell. egui takes focus away on Escape before the app
sees the key, and a loss of focus cannot tell Escape from other causes. The
text field therefore claims Escape through its event filter when its capture
mask names the key, as focusable frames do.

### SD3 — The person has the open cell, the agent has the rest

A cell write (`insert_cell`, `replace_cell`, `remove_cell`, `edit_draft`) names
the text it replaces: whole, by a query's statement alone, or by the short hash
`list_cells` reports. That text is its precondition:

- These commands are declared `AnyRevision`, since their effect no longer
  depends on the rest of the notebook.
- The handler answers with a conflict (`app.ConflictOperation`) that names the
  cell when the text differs, or when the person has that cell open.
- The app does not report the notebook's text through `Set.Editing`. The host
  would then refuse writes to every cell.

A whole-text write (`write_draft`, `revert_draft`) is held to the host's
revision check and is refused while any cell is open. When an agent was turned
away, the cell's margin says so, so the person does not have to find it in the
transcript.

ADR-0424 removed a base revision on each write because the host already had
one. This is a different thing: the text named is part of what the edit means,
as the fragment of `edit_draft` already is. Who may write, and whether the
person is asked first, stay the host's.

A query `get_selection` returns the selected cell, its kind, text and state, so
that "this" in a conversation has a referent.

### SD4 — The place is kept by the client, in the pass that moves it

A new client operation, `uiKeepPlace(slot, keep)`, marks where a scrolled
content has got to as the top of `slot`. When what stands above the kept slot
changed its height, the client moves what it has already painted in this pass,
lays the rest out where it was, and asks for the scroll offset that makes this
the real position. No frame shows the open cell displaced.

The app marks every cell it draws and keeps the open one, or the one at the top
of the view when none is open. The operation does not know about notebooks, and
the chat's transcript, which corrects its scroll from Go, can use it.

Its limits:

- What was moved takes input at its new position one pass later.
- At the top of the content there is nothing left to scroll, so a cell above
  that shrinks there still moves what is below it.
- What stands beside the document counts. The notes in a cell's margin can be
  taller than a folded query, and then set the height of its row.
- A move under 1.5 points is let be and added to the next. A table rounds its
  height to where it stands, and correcting that would never end.

**Cells far from the view stand in as space** of their measured height. A
change to a cell out of view is applied to the text at once and measured when
the open cell closes. Such a cell is not in the accessibility tree: a screen
reader, a scene or an agent reading the tree sees only the cells near the view.
`list_cells` and the outline name them all, and `show_cell` brings one in.

### SD5 — A run computes a group, and outdated results stay

A result that no longer belongs to its text stays, dimmed (a small client
operation, `uiMultiplyOpacity`), with its time and the reason beside it. A record's statement carries the records it reads as a
`WITH` list, so running one computes those again. **Run** on a query therefore
runs its *group*: what it reads, and everything that reads any of those, taken
again until nothing is added. Its label says how many that is. The other queries keep their results and times.

This is what ADR-0424 deferred as "results kept record by record", because it
would mix results of two times in one reading. The group keeps them apart where
it matters: two results where one reads the other are always of one run. Two
groups can be of two times, and a sentence can cite both. Each result shows its
time, and a figure in a sentence shows its query and time on hover.

### SD6 — One history, and a mark until the person has settled it

The window has one list of revisions. Each names its writer and the cells it
changed.

- **An agent's change** is applied and marked on its cell until the person
  presses *Keep*, edits the cell, or presses *Keep all*. A mark blocks nothing.
  *Revert* puts the cell's earlier text back as a new revision. A change the
  person accepted before it was made (SD7) carries no mark.
- **The window never scrolls to follow an agent.** The status row counts the
  marked cells, and a click goes to the next one.
- **Undo is the person's own.** It takes back their last change and never an
  agent's, except one they accepted. When an agent has changed the cell since, undo says so and shows the
  two texts.

Revert needs the window's own history. The host's undo restores a whole
resource and declines once it has moved, so one keystroke would end it for
every earlier change of an agent's.

### SD7 — A proposal is drawn on its cell

In suggest mode an agent's cell write waits for the person. It is drawn on the
cell as a difference with *Accept* and *Reject*, through `decision.Render`.

- **The window works out the difference itself**, by the function that will
  carry the write out, against the text on hand. A write whose cell has changed
  since is shown with the reason it cannot be accepted, and only *Reject*.
- **The dispatcher stays the one that decides.** A window gets the proposals
  addressed to it through the package `runtime/suggestions`, a mount value any
  app may use. It says which it draws and passes on the answer. The dispatcher
  takes an answer only for one that waits there, is drawn there and has been
  for half a second, and records that it was given in the window. The app
  reports the press, so this consent rests on the app, where the host's card
  takes the press itself. A write outside the app is therefore never handed to
  the window: the host asks.
- **An accepted change is the person's act.** Its revision names the agent; it
  carries no mark, and undo takes it back.
- **A window that draws a proposal counts as one that shows the question's
  form**, by the entry of 2026-12-22 in
  [ADR-0431](./0431-one-card-at-a-time-by-presence.md). An item that holds
  anything the window does not draw, such as a new name, keeps the host's card.
- **A cell write is held to the text it names, in suggest mode too.** The
  dispatcher held every proposal to the resource's revision, so one keystroke
  elsewhere would have made it stale. It no longer does so for a command that
  is declared to take any revision.

### SD8 — What is stored is what is on screen

*Store results…* seals the results the window shows and runs nothing. It is
disabled while a result is outdated or missing, with the count beside it.
Because groups can be of different times, a record's frontmatter entry gains
the time its result was computed. This extends ADR-0371 §SD8's format by an
optional key: a notebook without it reads as before, and its results have the
snapshot's time.

### SD9 — The window's words

The window says *query*, *chart* or *table*, *Run* and *Store results…* where
the format says record, presentation cell, live reading and collection. The
format, the operations and the help pages for agents keep their names; the help
book says once which word is which.

### SD10 — Deferred, recorded

- **A draft store.** The kept text is bounded by the window host's launch
  configuration, at 48 KiB, as the creator's was. A store for longer drafts
  gets an ADR of its own.
- **A form for charts and tables.** Until it exists they are edited as text in
  the Source view.
- **A chat pane in the window**
  ([ADR-0368](./0368-an-embedded-chat-a-chatlet-drawn-in-another-apps-window-under-the-hosts-governance.md)).
  First a question goes to the chat by hand-over (ADR-0430, proposed). Trigger:
  people use that and find the chat window too far away.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| egui2 IDL | `uiKeepPlace` and `uiMultiplyOpacity` added; a text field's capture mask may name Escape | generated Go and Rust bindings, the API reference, the browser host digest |
| `apps/notebook` catalog | gains the creator's operations and `get_selection`; cell writes are `AnyRevision` and name what they replace | help book, chat scenes |
| `apps/notebook` launch configuration | takes a draft's text and history | its codec and golden test |
| `apps/notebookcreator` | removed, with its launch kind, help, scenes and `BOXER_NOTEBOOKCREATOR_DRAFT` | capability baseline, package property table, `doc/env-vars.md` |
| `mdnotebook` | computing a group beside kept results; a time per stored record | `Seal`, `Collect`, the page export |
| Notebook text form | an optional time in a record's frontmatter entry | a dated entry in ADR-0371 |
| Agent dispatcher | tells a window of proposals waiting on it | a dated entry in ADR-0431 |

## Alternatives

- **Two windows** (O1). Each would need most of what the other has, and the
  person would still edit in one and review the agent in the other.
- **An editor pane beside the document** (O2). It stays available as the Source
  view.
- **One block editor over the whole notebook.** Its blocks are not cells: the
  `^name` line that names a query belongs to none of them, and adjacent
  paragraphs are one cell and several blocks.
- **Accept the jump.** Four frames is short, but it is where the person is
  typing, and it happens with every change an agent makes above them.
- **Draw the new version unseen first, then swap it in with its scroll.** Every
  change would be drawn twice, and the scroll would still have to land in the
  same frame as the swap.
- **Hold every agent change until the person closes the cell.** Nothing would
  move, and the person would not see the agent work on what they are looking at.
- **Run all queries always.** Results are then of one time, and correcting one
  query costs a run of every other.
- **Run only the one query.** Its new result would stand beside results it was
  not computed from.
- **Merge both writers' text within a cell.** A merged SQL statement can parse
  and mean what neither wrote.

## Consequences

### Positive

- One place to write, run, read and review, for a person and for an agent.
- A person's typing no longer keeps an agent out of the rest of the notebook.
- What is stored is what the person read.
- `uiKeepPlace` serves any scrolled content that grows above the reader.

### Negative

- One catalog is larger, and every notebook window now offers an agent writes.
  The grant is what limits them.
- Cell writes leave the host's revision check. The app's own comparison takes
  its place and has to be tested as such.
- An agent that changes a cell the person has open is turned away and has to
  try again.
- One notebook can show results of several times. The window says so, but a
  reader can miss it.
- Cells far from the view are missing from the accessibility tree.
- The client gains a second way to correct a scroll, until the chat's
  transcript moves over.

### Neutral

- A notebook in which everything reads one base query has one group, and gains
  nothing from SD5.
- mdedit remains a way to edit the text as a whole.

## Migration — Tier 1

- **Breaks.** The creator's app id and its launch kind `notebookDraft`. A
  closed creator window's kept draft is stored under that id.
- **Path.** None. The creator is removed in the same change that gives the
  notebook window its operations. An earlier version of this record kept it
  until a draft store existed. The maintainer dropped that on 2026-12-22, since
  both windows keep the same 48 KiB and the creator offered nothing the window
  lacks. A draft kept by a closed creator window no longer opens. Its row stays
  in the store until it expires or is cleared, and its text can be read there:
  the three `notebookDraft` memberships stay registered.
- **Regeneration.** The egui2 bindings; the Go host and the client must be
  rebuilt together. The browser host digest is refreshed in the same commit.
- **Old shape.** Removed outright. Sealed notebooks and their stored results
  are not affected.

## Verification plan — Tier 1

- **Place.** Rust tests of `uiKeepPlace` compare what is painted before and in
  the pass that moves it, for a cell that grows, shrinks or is put in above,
  and at the end of the content.
- **Both at once.** Go tests: a cell write with another text, or to the open
  cell, is a conflict that names the cell; a write to another cell applies
  while one is open; a whole-text write does not.
- **Groups.** Go tests on `mdnotebook`: no result in a group is of another run
  than the ones it reads.
- **Suggestions.** Go tests on the dispatcher: a window answers only what waits
  and is drawn there, one at a time, and never a write outside the app. A scene
  with a chat in suggest mode accepts a change at its cell, undoes it, rejects
  another, and answers a new name in the host's card.
- **Tasks.** One scene for each of the plan's five tasks, with the layout
  checks. Writing, correcting and reading run at 1100×720 and 720×600 in both
  themes; the scene with a chat and the one with the save dialog need a wider
  screen and run in one.
- **Gap.** No check says whether an analyst finds this easier. The plan asks
  for three to five of them on the first three tasks; until then the help
  overview says the window is untested with its reader.

## Status

Accepted 2026-12-22. The maintainer settled the questions of one window or two,
the primary reader, the words, storing what is on screen and a draft store of
its own on 2026-12-21, and then asked for the implementation.

Built as of 2026-12-22: SD1 to SD9, with the creator removed.

## Updates

### 2026-12-27 — A chart is changed in a form, and SQL is written with completion

The form SD10 deferred is built. An open chart shows, above its statement, the
query it reads, the column along x, the values and the column that gives one
line or bar for each, then the axis titles and the caption. What is picked is
written into the statement, and so is what is picked with the renderer's own
controls above the picture (`notebookview.Options.Picked`): the statement stays
the only record of what is drawn, for the person, for an agent and for undo.
`mdnotebook.CellForm` changes one thing in the text and leaves the rest as it
was written. Controls that kept their own state beside the text were the
alternative; a pick would then have been lost with the window, as it was.

A statement that does more than the form shows, such as one reading a second
record, is offered its caption and its titles only. The other renderers have
the query and the caption. Of their own controls none writes to the text yet; a
graph's layout or size picked above it lasts until the notebook is closed, and
`graph_opts` says it for good.

A chart that is added reads the query above it at once: over its first time, or
its first text, with a line or bar for each number. It is in the notebook from
that moment, so that its picture is there to change; Undo takes it back.

The open query and the open chart are written with the completion play has
(ADR-0432), through `play.SqlAssist`. A query is offered the ones above it with
the columns of their results, beside what the server has; a chart is offered
queries only, since it reads nothing else.

### 2026-12-27 — Values to set, drafts, and the pane's words

- **SD10, a draft store.** Built as
  [ADR-0441](./0441-notebook-drafts.md) (proposed). What a closed window keeps
  is no longer bounded at 48 KiB, and the notebooks set aside for *Open edited*
  outlive the window.
- **A query of constants is a line of fields** when it is folded
  ([ADR-0442](./0442-notebook-values-to-set.md), proposed). This adds to SD2: a
  field of a cell that is only selected can have the keyboard, and selecting the
  cell leaves it there.
- **SD9, the words.** The embedded pane and the notebooklets use them too:
  **Run**, **Run again**, **Show stored results**, and queries for records. The
  pane reads as a report, in one row above the page, and **Show queries** shows
  the statements.

### 2026-12-27 — A failure stays with its query (SD5)

A group landed whole or not at all, so a typing error in one query marked the
query it read as failed as well, and threw away what had answered. Now each
query of a group that answers is shown. The rule SD5 is there for holds
otherwise: a result computed from a query's earlier result than the one on
screen is no longer current and says so, and storing asks for current results
only (SD8).

A query that cannot run at all (it does not parse, does more than read, or has
the name of another) says so on its cell as soon as it is written. It is left
out of the run, with what reads it, and the rest runs
([ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md),
update of this day).

## References

- [The notebook window, a UX plan](../adr-background-work/notebook-window-ux-plan.md):
  reader, tasks, screen, order of work, and the prototype's findings.
- [ADR-0424](./0424-notebook-creator-app.md), the notebook creator, which this
  supersedes; ADR-0380 (proposed), live reading; ADR-0425 (proposed), records
  sent as play sends them.
- [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md),
  the stated reader and the decision widget.
