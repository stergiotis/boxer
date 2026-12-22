---
type: explanation
audience: package maintainer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Compiled 2026-12-21 as background to
> [ADR-0433](../adr/0433-one-notebook-window.md), which holds the decisions: what the notebook window
> should be for a person who writes, runs and reads notebooks in it, alone or
> with an agent.
> The maintainer took the recommended answer to each question of §12 on
> 2026-12-21. The rest is a plan, not a decision: it stays open to what the
> prototype of §10 finds.
>
> **Provenance.** Statements about the present window come from its code and
> from four scenes run against a throwaway ClickHouse server on 2026-12-21
> (`01_sample_two_faces`, `03_live_reading`, `01_seeded_draft`,
> `chat-notebookcreator`), in one theme. Of the proposals only step 0 of §10
> is built, and nothing was tried with a person. Sizes and counts are starting values.

# The notebook window — a UX plan

## 0 In short

One window, one document, edited in place. The person and an agent change the
same cells; each change shows on the cell it touched, with who made it and a
way back. A query runs where it stands, and its result appears under it.

Three things carry most of the effect, in this order:

1. Click a cell and edit it there, prose, query and chart alike.
2. Run one query and see which results still belong to the text on screen.
3. Read and settle an agent's change on the cell, not in a list elsewhere.

The first is also the largest risk, so it is prototyped before the rest is
built (§10).

## 1 Reader and tasks

**The brief** (keelson-ux U1), to open the help overview:

> For an analyst who knows SQL and the tables, who has to answer a question
> with queries and explain the answer to someone else, and who may have a chat
> do part of the writing. Does not know the file format, or how results are
> stored.

The primary reader is that analyst. The person who only reads the finished
report is served by queries folded to one line (§4), by the exported page and
by the notebooklets in the launcher, not by a second mode of this window (U2).

| # | Task | Done when |
| --- | --- | --- |
| T1 | Answer a question: write a query, run it, say what it shows | a query, its result and a sentence with a figure from it stand together |
| T2 | Correct a notebook: change one query, see what follows from it | every result on screen belongs to the text, or says it does not |
| T3 | Have a chat do a part, then check what it did | each change was read, and kept or taken back |
| T4 | Give the notebook to someone | a page or a file exists, holding the results that were on screen |
| T5 | Check a number while reading | the query and the time behind the figure are in view |

What stands in the way today: T1 passes through three windows or faces, since
prose is edited in mdedit, queries in the Records face and then taken back,
and an agent writes in the notebook creator. In T2 a change to one query of a
draft lets every result go. In T3 the changes are listed in a tab beside the
document. In T4 collecting runs every query again, so what is stored can
differ from what the person had read.

## 2 Words

The window speaks the reader's words (U3); the help book says once what the
format calls them.

| Now in the window | Proposed | Why |
| --- | --- | --- |
| record | **query** | what the reader writes |
| presentation cell | **chart** or **table** | what the reader sees |
| Run live | **Run** | there is no other kind of run |
| Collect… | **Store results…** | says what happens; the ellipsis asks for how long |
| sealed, stale, not sealed | **Stored 12 Dec**, **2 queries changed**, **Not stored** | the state as a consequence |
| Take the buffer back | **Use these queries** | in the optional play view (§3) |
| `task:task-0328…` as a writer | the chat's title | an id is the builder's word |

Operation names an agent uses need not change with the labels.

## 3 The window

`SurfaceWorkspace` (1100×720), down from 1280×860, which overlapped the
desktop's top bar in the captures. It has to work at `SurfaceTool` (720×600).

```text
 Notebook  Edit  View  Window                                        (host's bar)
 [2 queries changed]  Ingest lag, week 50        Chat changed 3 cells ›    [Run 2]
 ────────────────────────────────────────────────────────────────────────────────
   # Ingest lag, week 50                              │
   The lag doubled on Tuesday: p99 was 41 s.          │
                                                      │
 ▌ lag   SELECT toStartOfHour(ts) AS hour, …      ▾   │ Edited. The result below
 ▌ ┌ hour ───────────── p99 ┐                         │ is from before the edit
 ▌ │ 2026-12-14 00:00  12.1 │  168 rows · 09:14       │ (09:14).   [Run]  [Ask…]
 ▌ └────────────────────────┘                         │
                                                      │
   chart of lag                                       │ Changed by “Ingest lag”
   ╱╲__╱╲╱╲____╱╲                                     │ 2 min ago · line → bar
                                                      │ [Keep] [Revert] [Compare]
   + Text   + Query                                   │
```

**The status row**, left to right: where the notebook stands, its name, what
an agent changed, then **Run**, the one primary. Beside a count it runs only
what needs running (“Run 2”); with nothing to run it reads “Run again”.
Problems are the chip of `problemview.RenderChip` in the same row. The outcome
of the last command is a sentence there too.

**The margin** is the part of the plan that is new to the toolkit's apps. Prose
is held to a reading measure (about 50 em; today it runs the full window
width), which leaves a column free on the right. Everything *about* a cell goes
there: its state, who changed it, its commands. The document itself then never
moves when a mark appears or goes. Tables and charts keep the document column.
Under about 900 points of width the margin becomes a line above the cell.

**Views.** The notebook is a dock tab alone in its leaf, so it draws no strip.
Everything else is an item of the **View** menu, opened beside it and closable:

| View | Question it answers | Comes from |
| --- | --- | --- |
| Outline | where am I in a long notebook | new |
| Changes | what changed, when, by whom | the creator's Revisions |
| Source | what is the text exactly | the creator's Source, editable |
| Page | what will the reader get | the notebook's Page |
| Queries in play | the whole statement buffer with play's tools | the Records face |

The Records face stops being a peer of the document. In-place editing covers
the common case, and play stays one step away for a plan, a schema or a
profile. If the catalog's log shows nobody opens it (E6), it goes.

**First open** (J5). Heading “What do you want to find out?”, then three ways
in: **Start with a query** (primary; opens an empty query cell with the caret
in it), **Ask a chat to draft it…**, **Open a notebook…**. The samples are one
line below. No side view is open.

## 4 A cell

A cell is quiet when nothing is the matter with it. It says something in
exactly these cases:

| State | In the margin | The result |
| --- | --- | --- |
| Current | nothing; the time stands by the row count | normal |
| Not run | “Not run yet.” | absent, with no placeholder frame |
| Edited | “Edited. The result below is from before the edit (09:14).” | dimmed |
| Reads an edited query | “`base` changed. This is from before.” | dimmed |
| Running | the standard progress row with **Cancel** | the earlier one, dimmed |
| Failed | one sentence, then the server's text folded | the earlier one, dimmed |
| Changed by an agent | who, when, what; **Keep**, **Revert**, **Compare** | as its own state says |
| Proposed by an agent | the question, drawn by `decision.Render` | unchanged until accepted |

An outdated result stays visible and says so. Taking it away, as a draft does
today, costs the reader the comparison they are making.

**Queries fold to one line**, name and first line. One the person writes stays
open; in an opened notebook they start folded; **View ▸ Show queries** opens
all. This is what makes the same window readable for someone who does not want
the SQL.

**A chart shows no plumbing.** The line `2 series · 96 points · x: …` moves to
the tooltip, the axis title is the column's name in the query, and the switches
for line, bar and log appear only on the selected chart.

**Figures in prose** show, on hover, the query, column and time behind the
number; a click selects that query (T5).

## 5 Selecting, editing, running

A cell is *selected* by a click or the arrow keys, and *open* when it is being
edited. At most one is open. Commands act on the selected cell: the frequent
ones in its margin, all of them in the **Edit** menu and the context menu.

| Kind | What opens | From |
| --- | --- | --- |
| Text | the block editor over that cell's text | `widgets/mdblocks` |
| Query | the SQL editor with completion, the name as a field above it | `widgets/sqleditor` |
| Chart, table | a form: draw as, and which column goes where | new; the statement may only pick and rename columns, so a form can say all of it |

**Keys**, chosen to agree with what play, chat and the block editor use:

| Key | Does |
| --- | --- |
| Up, Down | select the cell above, below |
| Enter | open the selected cell |
| Escape | close it, keep the selection |
| Ctrl+Enter | run this query, open or selected |
| Ctrl+Shift+Up, Ctrl+Shift+Down | move the cell (Alt+arrows belong to the desktop) |
| Delete | remove the selected cell; the status row offers **Undo** |
| Ctrl+Z, Ctrl+Y | undo and redo |

Ctrl+Shift+Enter already means *run the subquery* in play, so it is not used
for *run all*, which has the button.

**Running one query.** A statement carries the queries it reads, so running it
computes them again on the server. Showing the new result beside their old ones
would put two times into one argument. **Run** on a query therefore runs the
group it belongs to: what it reads, and everything that reads any of those. Its
hover says how many. Queries outside the group keep their results and their
time. A notebook in which everything reads one base query gains nothing from
this, and its button says so by its count.

**Undo is per author.** Ctrl+Z takes back the person's own last change, in an
open cell the last typing. It never takes back an agent's change; **Revert** on
the cell does. Where an agent has changed the cell since, undo says so and
opens Compare.

**Nothing is lost by opening something else.** Today opening another notebook
drops an unsaved edit without a word, except between notebooks of one file, and
an agent's open command does the same. The mechanism that keeps edits within a
file is extended to every document: an edited notebook is kept and listed in
the Notebook menu as *(edited)*. No question is asked.

## 6 Working with an agent

The host's part stays the host's: the grant, the mode, and the Window menu's
controls. The window adds what only it can show.

**Act.** An agent's change is applied and marked on the cell until the person
presses **Keep**, edits the cell, or presses **Keep all** in Changes. A mark
blocks nothing. The window never scrolls to follow an agent. The status row
counts instead (“Chat changed 3 cells ›”), and a click goes to the next one, so
a person coming back from another window has one place to start.

**Ask first.** The proposal stands on the cell as a diff with **Accept** and
**Reject**. This cannot be built in the app alone: suggestions live in the
dispatcher, and a window is not told of them. It also meets ADR-0431
§SD2, which says a suggestion has no form in a window. The addition it needs is
small: *a window that draws a suggestion counts as one that shows the
question's form*. ADR-0431 is accepted, so this is a dated entry there. (Built
2026-12-22, with that entry; ADR-0433 §SD7 has what was decided.)

**Both at once.** The person wins on the cell they have open; the agent goes on
everywhere else. This needs no change to the runtime, provided the app does
not report the notebook as being edited: the host would then refuse every cell.

- Cell edits name the text they replace, and that text is their precondition.
  They are declared `AnyRevision`; the handler refuses with a sentence naming
  the cell when the text differs or the person has it open.
- Whole-text writes keep the host's revision check, and are refused while any
  cell is open.
- When an agent was turned away, the margin says “Chat wanted to change this
  cell”, so the refusal is not only in the transcript.

**“This”.** A query `get_selection` returns the selected cell, its kind, text
and state. A person can then say “why is this so high” in a chat that shares
the window.

**Ask…** on a cell hands over a question, with the query and a bounded number
of its rows as a text, through
[ADR-0430](../adr/0430-a-question-another-app-hands-to-the-chat.md). It opens a
new chat and sends nothing by itself. A conversation already working in the
window cannot be reached that way, which is the gap to look at before
embedding a chat pane
([ADR-0368](../adr/0368-an-embedded-chat-a-chatlet-drawn-in-another-apps-window-under-the-hosts-governance.md)).

**Reverting** needs the window's own history. The host's undo restores a whole
resource and declines once it has moved, so one keystroke of the person's would
end it for every earlier agent change.

## 7 Storing and handing over

- **Store results…** stores what is on screen, with the times shown. The export
  already seals the live reading this way; collection would do the same rather
  than run everything again. The stored format has no time per result, so it
  gains one (ADR-0433 §SD8). If a result is outdated the command is disabled,
  and says “2 queries need running first” beside itself.
- **Export page…** and **Export file…** stay in the Notebook menu. The page can
  be looked at first in the Page view.
- The outcome names the place: “Stored for 30 days · open from the store…”.
- The draft is always kept and never needs saving. How it is kept past the
  48 KiB the window allows is an open decision (§12).

## 8 What becomes of the parts

| Part | Becomes |
| --- | --- |
| Notebook creator, the app | merged; its catalog, history and check of cited claims move in |
| Read face | the document |
| Records face | the optional *Queries in play* view |
| Creator's Notebook, Source, Revisions, Problems tabs | the document, Source, Changes, the problem chip |
| Edit in mdedit | stays in the menu, for a long text |
| Notebooklets and the embedded pane | unchanged: the same drawing, without editing |

[ADR-0424](../adr/0424-notebook-creator-app.md) (superseded by ADR-0433) chose a separate app
because one catalog would carry two meanings: a finished notebook that is read,
and a draft an agent writes. Once the person edits in place that difference is
gone, since every notebook is a text both may change. Its deferral of a
person's edit is reversed by the same step.

## 9 What the toolkit lacks

| Need | Where |
| --- | --- |
| Replace a span of the text and keep caret and history; `SetSource` resets both | `mdblocks`, or a cell editor above it |
| A cell drawn with a margin, selected, and swapped for its editor without a jump | `notebookview` |
| Compute a group of queries and keep the other results | `mdnotebook` |
| The window told of suggestions waiting on it | the agent dispatcher, with ADR-0431 |
| A draft store past the launch bound | a runtime store, by its own ADR |

The block editor cannot simply be laid over the whole notebook: its blocks are
not cells. The `^name` line that names a query belongs to none of its blocks,
and a paragraph is a block while adjacent paragraphs are one cell. It edits one
text cell at a time instead.

## 10 Order of work

Each step is usable alone and ends in a check that can stop the plan.

| Step | Delivers | Stops or changes the plan if |
| --- | --- | --- |
| 0 | Edits kept when another notebook opens; the grant's destination checked on the notebook's own run, as the creator does | — (defects, independent of the rest) |
| 1 | Prototype: select, open, edit and close text and query cells, with an agent writing to another cell meanwhile | the page jumps, the caret moves, or typing exceeds the 8 ms frame budget on the largest sample |
| 2 | The window of §3 and the cell states of §4; run a group; one history | a cold reader cannot say what to do first |
| 3 | The creator merged: cell writes, marks, Keep and Revert, `get_selection`, Ask… | a scripted agent and a typing person lose either's text |
| 4 | Proposals on the cell | ADR-0431 decides against it |
| 5 | Chart form, store what is on screen, outline, first-open page | — |
| 6 | An embedded chat pane, if Ask… proves too far away | nobody uses Ask… |

ADR-0433 holds the decisions step 2 rests on. As of 2026-12-22 steps 0 to 4 are
built and the creator is removed. Of step 5, storing what is on screen, the
outline and the first-open page are built. The draft store that step 3 was to
end with is not: the window keeps 48 KiB, as the creator did. Step 6 and the
chart form are open.

## 11 How it is checked

- **A scene per task**, T1 to T5, written before the screen. T3 is scripted
  with a model that writes to one cell while the trace types in another, then
  asserts both texts.
- **The matrix**: 1100×720 and 720×600, dark and light, with the layout checks
  of `scene/layoutcheck`.
- **A cold read** of the first-open capture by a reader without this page: who
  is it for, what does it do, what would you do first.
- **Counts on the first-open capture**: at most seven push buttons; the
  document at least two thirds of the window.
- **People.** Three to five analysts on T1 to T3. Until that has happened, the
  help overview says so.

## 12 Settled by the maintainer

Each question was answered as recommended on 2026-12-21. The last column is
what the other answer would have meant.

| # | Question | Taken | Otherwise |
| --- | --- | --- | --- |
| 1 | One window, the creator merged into it? | yes | the person still edits in one window and reviews the agent in another; steps 3 and 4 move to the creator |
| 2 | Is the SQL-fluent analyst the primary reader? | yes | for a report reader, queries leave the page and charts come first |
| 3 | “Query”, “chart” and “Store results” in place of “record”, “presentation” and “Collect”? | yes, in the window only | keep the format's words and explain them on hover |
| 4 | Store what is on screen, or run again? | what is on screen | stored results are all of one time, but nobody has read them |
| 5 | Where do long drafts live? | an ADR of its own, before step 3 ends | keep 48 KiB and refuse beyond it |

## 13 What the prototype showed

Step 1 was built on 2026-12-21 as a gallery entry of its own with a scene, and
removed once the window of step 2 had what it tried. A scripted agent wrote 16 times, 150 ms apart, to a text above the open
cell and one near it, and put tables in, while the trace typed. The figures are
single runs on a headless host and count the Go side of a frame only.

| Asked | Seen |
| --- | --- |
| Does the caret move, is typing lost? | No. What was typed and what the agent wrote were both in the text at the end. |
| Is typing within 8 ms a frame? | Yes, once cells far from the view stand in as space: p95 2.95 ms on a text of 416 cells and 53 KB made by repeating the largest sample. With every cell drawn, a text of that size took about 20 to 30 ms. |
| Does the page jump? | Not when the write is out of view: such a cell keeps its old height until the open one closes. When the write is to a cell in view above the open one, the open cell is off by the height of the change (28 points for a line) for up to four frames, and then back. |
| Do links and charts keep their clicks? | A chart's own control does, and the same click selects the cell. Links were not driven. |

**The third row is the open point.** A height is known only after the cell was
drawn, and the scroll that makes up for it comes later still. Two ways remain:
a small operation in the client that shifts the content in the pass that
measures it, or drawing the new version unseen first and swapping it in with
its scroll. The first is the smaller change and serves any page that grows
above the reader. It was tried the same day on a separate build: the open cell
was at most 1.0 point off where it had been 28, and did not move on the long
text. ADR-0433 §SD4 takes it.

Also found:

- **Escape does not reach a text field's key capture.** The client drops the
  field's focus before the capture looks for it. The prototype takes the loss of
  the keyboard without a click as the key. The block editor's own handling of
  Escape was not reached either. The remedy is in the client: the field has to
  claim the key, as a focusable frame already does, and now does so.
- **A cell that stands in as space is not in the accessibility tree.** A
  driver, a scene and a screen reader reach it by scrolling. The outline of §3
  matters more for this.
- **A chart, a table and a recording do not open.** That waits for the form of
  step 5, and the prototype says so.
