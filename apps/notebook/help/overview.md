---
type: explanation
audience: end-user
status: draft
title: The notebook window
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The notebook window

A sealed notebook (ADR-0371) is a markdown report that holds its own data:
prose, **records** — SQL statements whose results were computed once and
stored beside the text — and **presentation cells** that pick columns of a
record and name them for a renderer. This window shows one notebook two
ways, lets its statements be worked on, and collects it: computes the
records and stores the results.

## Where things are

The layout below was checked on 2026-12-07 with scripted scenes, in both
themes and at two window sizes; the ways to open a notebook were moved
into the menu on 2026-12-13 and checked with one scene, in one theme and at
one size. Neither has been tried with a person who reads or writes
notebooks.

The **Notebook** menu holds the document's commands: the ways to open a
notebook, the way to edit the text, **Export…** and **Collect…**. The
**View** menu holds how the Read face draws the notebook. Under the menus,
the status row says where the notebook stands and offers **Run live**;
under it are the two faces, **Read** and **Records**, as tabs.

## Opening a notebook

A notebook is opened with its stored results beside its text. Every way in
is an item of the Notebook menu, the same items whatever is open; one that
does not apply is greyed and says why in its hover.

- **Open file…** asks for one file: a file **Export…** wrote, which
  carries the notebook and every file it names; a file `boxer fs dump`
  wrote from a notebook's folder, which carries the folder; or a notebook's
  text alone, which is then shown without its stored results. While the
  file is read, a row under the menu bar says what it is doing — reading
  its snapshot, looking for notebooks — with **Cancel**, which leaves what
  was open on screen.
- A file that holds several notebooks opens its first. A **Notebook**
  choice above the tabs names the one open, and *2 of 3 in* the file
  beside it; choosing another switches to it without reading the file
  again. **Open from the file**, a submenu of the same notebooks, offers
  them while another document is open. A notebook edited and switched away
  from is marked *(edited)* and found again as it was left. Neither
  switches while a collection runs.
- While a notebook of a file Open file… read is on screen, the window
  follows the file: when it changes on disk, it is read again and the
  same notebook shown from it, and the note says so. A window that holds
  an edit of the file is not reloaded; the note says the file changed, and
  Open file… takes the version on disk. A file a browser tab was given is
  not followed.
- **Open from the store…** lists the markdown files of the lading store in
  the window — the newest snapshot of each mount, at its root and one
  folder down — where a file that holds a record is a notebook. A click
  opens one; **Refresh** reads the store again and **Close** puts the list
  away.
- **Open committed** is a submenu of the notebooks this build ships, each
  named by its title, with its book and its path in it in the hover; these
  are the documents the launcher's notebooklets are made from. A build that
  commits none besides the samples greys the item.
- **Open edited** is a submenu of the notebooks with work in them that
  another one took the place of, whoever opened it: each as it was left,
  with the time. A notebook counts as edited once its text changed here; a
  text another window handed over is kept as well, since this window holds
  the only copy. They are kept while the window is open and are gone when
  it closes: collect or export the ones to keep. The window remembers only
  the notebook on screen. A notebook that was collected is in the store and
  is not listed.
- **Open sample** is a submenu of the three samples: `minimal`, a notebook
  in two records; `report`, a report that leads with its figures; and
  `renderers`, one cell per renderer.

A window with nothing open offers three of these as buttons: **Open
file…**, **Open from the store…** and **Open the sample report**.

A window in a browser tab has no file dialog: there the tab opens the file
its link names, one of the files it was built with. Preparing the stored
results of a large notebook draws the same row in place of the cells,
counting the cells answered.

A new window is
given one with the variable `BOXER_NOTEBOOK_SNAPSHOT`, as
`<mount, hex>@<snapshot, unix nanoseconds>:<path>`.
Another app opens a notebook here by the launch kind `notebookLaunch`,
as mdedit's **Open in notebook** does.

## The two faces

- **Read** draws the notebook from what it stores, until it is run live
  (below). No server is asked for the stored reading. A
  record is a line that unfolds to its statement, a presentation cell is
  its picture, and a figure in a sentence is the stored value. **Show
  statements**, in the View menu, draws each cell's statement (the
  notebook) or none (the report). Every cell has a header, and a
  click on it folds the whole cell — statement and result — to that line,
  which still says what the cell is and whether it is stale or refused.
  **Fold all** and **Unfold all**, in the View menu, do it for every cell; a fold is kept when
  the text changes.
  A recording has its waveform, and under it play or pause and the
  position over its length. A click on the waveform moves the playhead, or
  starts the recording there. One recording plays at a time, through the
  output the host gives; where nothing is heard the row says why, and the
  playhead moves all the same.
- **Records** is a play window whose buffer is the notebook's records:
  each record a `WITH` query in document order, the last the buffer's own
  `SELECT`. Run it, bind panes to its nodes and change the statements
  against live data, as in any play window. Its bar has no Open…, Save
  as applet… or Copy as notebook: the buffer is the notebook's, and the
  Notebook menu opens and keeps it.

**Take the buffer back**, at the top of the Records face, writes the buffer's
statements into the record cells of their names. Prose, presentation cells
and a record whose statement did not change keep their text. A query the
buffer adds becomes a record cell after the one before it. A buffer that
drops one of the notebook's records, or orders two of them the other way
round, is refused and the status row's problem says which record: both
are edits of the text around the statements.

## Reading it live

**Run live**, in the status row, computes every record on the server the
`CLICKHOUSE_*` variables name — the statements collection sends, read-only
— and shows the notebook over the results. Nothing is stored and nothing
is published. The status row's chip says which reading is on screen:
**sealed** (or **stale**, **not sealed**) for the stored one, **live** for
a run's, with when it was computed beside it. A live reading is not sealed and has no pin; a figure in a
sentence shows the value the run computed.

What is on screen is replaced only when every record answered. A run that
fails or is cancelled leaves the earlier reading in place, and the status
row's problem names the record and its error until a run answers. **Run again** repeats a run; nothing runs
on a timer. **Show stored** returns to what the notebook stores, and lets
the live reading go. A text that changes — a buffer taken back, an
editor's save, another notebook opened — drops the live reading too: its
records were computed from statements the text no longer holds.

Only a notebook whose records read runs live. One whose records reach
outside the server (`url(…)`, `file(…)`, `remote(…)`) or change it is
refused, and **Run live** says what forced it; such a notebook is collected.
The check reads the records in the background once a notebook is open; for
a notebook of many records it takes a moment, and until it ends **Run live**
is disabled and says the records are still being checked.
One record's result is bounded at 1,048,576 rows and 256 MiB; a record
over either fails the run rather than being cut short.

The records are separate requests, each over the tables as it finds them,
so two cells over a table that is being written to can disagree.

## Editing the text

The window has no editor for prose and presentation cells; the text is
edited elsewhere and comes back.

- **Edit in mdedit**, in the Notebook menu, opens mdedit on the notebook's text, with the snapshot
  the notebook is of. There, **Open in notebook** opens a notebook window
  on the text as it then stands. Each hand-over opens a window, and neither
  window follows the other afterwards.
- Where the host registers an editor app of its own, the Notebook menu offers
  **Edit in** that editor instead. Each save there replaces the text here, unless
  the text was changed here meanwhile; then the save waits until it is
  taken or the text here is kept.

A text that comes back is shown over the stored results of the snapshot it
left with, and the status row says **edited**: a record whose statement
changed is stale, and nothing is stored until the notebook is collected. A
text that left without a snapshot, as a sample's does, comes back alone and
finds no stored result beside it.

## Collecting

**Collect…**, in the Notebook menu, asks first, in the window: it says how many records will run,
and asks for the **confidentiality tier** of what they read — CLEAR, GREEN,
AMBER, AMBER+STRICT or RED. The window cannot know what the records read,
so the tier is your statement; it starts on the highest tier the store may
hold. **Collect and publish** then runs every record once on the server
the `CLICKHOUSE_*` variables name, each statement as it is written, and
publishes the notebook with its stored results to the lading store as a
new snapshot. Everyone who reads the store reads them. The window opens
the snapshot that was written, and the status row names it.

A collection is refused before anything runs when a record reads sealed
data, which the store does not hold. The store refuses a tier above its
ceiling, and the status row's problem says so. A running collection has a row with
**Cancel**.

A notebook that was opened from a snapshot is not changed by a collection:
a snapshot never changes, and a file on disk the snapshot was taken from
is not written. A notebook that is a file is collected on the command
line, `boxer markdown notebook collect`.

A window that is closed remembers its notebook: one of a snapshot by the
snapshot and a committed one by its book and path, with its text when that
was edited here, and a text that is of neither whole. The next window opens
on it. A notebook that was opened from a file is remembered as its text:
open the file again for its stored results.

## Exporting

**Export…** writes the open notebook as one file: its text and every file
it names — stored results, recordings, images — read from where the
notebook was opened. Nothing is run and no store is written; the file is
what the window shows, the edited text included. It is a lading dump of one
snapshot, so **Open file…** opens it in any notebook window, and a store can
load it. A file the notebook names that cannot be read is left out, and
the notebook then reports it missing wherever the file is opened.

**Export as HTML…** writes the notebook for a reader who has no notebook
window: one HTML file a browser opens with nothing beside it. It opens the
**Page** tab, which shows the notebook as the page lays it out — the prose,
each cell a renderer draws as a picture, a table as a table, without the
statements. **Save…** takes the pictures: the tab shows each drawn cell
alone for a moment, then the save dialog opens. The page is what the
notebook stores, not a live reading, and nothing is run. It holds its
images, recordings and the fonts the window draws in, so its size starts
at the fonts'. A picture is the cell as the window draws it, in the
window's theme and with the cell's controls, which do nothing in a page. A
cell that scrolls in the window, such as a board with many lanes or a long
list of facts, is drawn whole: a wide one scrolls sideways in the page. A
plot, a map or a graph is the view the window opens on. A table is cut at 1000 rows and says so. Nothing in the page can be opened
as a notebook again: **Export…** is the file for that.

## The status row

The chip says where the notebook stands: **nothing open**, **opening** a
snapshot, **reading** the stored results, **sealed** when the notebook
shows what it stores, **stale** when a record was edited since collection
and nothing else is wrong, **not sealed** for a problem or a cell with no
answer, **not a notebook** for a text that cannot be read as one, and
**collecting**, **running live** while a run computes the records, and
**live** while the Read face shows what a run computed. A click on it opens
the phases and the gesture behind each move. The line beside it counts the records and names only what stands
between the notebook and being sealed: problems, stale records and
presentation cells with no answer. **edited** says a buffer was taken back
since the notebook was opened.

Under it, the line says what the last gesture came to. When something is
wrong it shows the window's problems instead, the worst first, and a click
lists them with their causes. A gesture that failed — a collection, a
hand-over, a take-back — stays on the list until it is dismissed. A text
that is not a notebook, records that make no buffer and a live run that did
not answer go by themselves once the cause is gone.

A record whose statement was edited is **stale**, and so is every record
that reads it: what is stored is still shown, and marked, until the
notebook is collected.

## Operating the window as an agent

The window's catalog has the operations over the document. The operations
over a buffer are play's, in a play window.

| Operation | Kind | What it does | Refused when |
| --- | --- | --- | --- |
| `get_document` | query | the notebook's text, where it was opened from, its records in order, and a revision that names the text | no notebook is open |
| `check_notebook` | query | whether the notebook is sealed, and what is not: problems, stale records, records that read a stale one, presentation cells with no answer | no notebook is open; the text is not a notebook; the stored results are still being read |
| `set_records` | command, document | writes a play buffer into the record cells by name; the buffer's own `SELECT` is the last record, or the one `Sink` names | no notebook is open; the buffer is not a notebook's (a parameter, a `SET`, a `WITH` expression); it drops or reorders a record |
| `collect_notebook` | command, consequential, async | runs every record once on the server and publishes the notebook with its stored results as a new snapshot under the `Tier` the caller states; settles with the snapshot, and the person confirms an agent's call | no notebook is open; a collection is running; the tier is not one of the five; a record reads sealed data; the window has no bus; the task's grant does not list the server; the store refuses the tree |
| `run_live` | command, run, async | computes every record on the server, read-only, and shows the notebook over the results on the Read face; nothing is stored. Settles with the reading | no notebook is open; a run is under way; the task's grant does not list the server; the records do not classify read; a record fails or is over its bound (the earlier reading stays) |
| `show_stored` | command, view | shows what the notebook stores again and lets the live reading go | no notebook is open |
| `get_reading` | query | which reading the Read face shows, when a live one was computed, how the last run ended, the records' class (`checking` until it is known) and why a notebook may not run live | no notebook is open |
| `show_face` | command, view | shows the read face or the records face | the face is neither |
| `open_snapshot` | command, document | opens a notebook of a lading snapshot, named as `<mount, hex>@<snapshot, unix nanoseconds>:<path>`; the read lands in a later frame | the name is not of that form |
| `list_committed` | query | the notebooks committed with this build, each by its book and its path in it | never |
| `open_committed` | command, document | opens a committed notebook in place of the document, with the results its book stores | the book or the path is missing; no registered book holds the notebook |
| `list_in_file` | query | the notebooks of the file of several notebooks read last, by path, the one open, and the ones edited and switched away from | no such file was opened |
| `open_in_file` | command, document | opens another notebook of that file in place of the document, with its stored results; an edited one is found as it was left | no such file was opened; the file holds no notebook at the path; a collection is running |
| `list_edited` | query | the edited notebooks another one took the place of, each by an id, its name and where it was opened from; not the one on screen | never |
| `open_edited` | command, document | brings one of them back as it was left, in place of the document | no such id is kept |
| `notebook_state` | query | the notebook's current phase, the edges out of it and the last 16 transitions | never |
| `notebook_machine` | query | every phase and every edge | never |
| `open_sample` | command, document | opens a sample in place of the document | no sample of that name |

To work on a notebook's statements: read the text with `get_document`,
hand it to a play window with play's `set_notebook`, change and run the
buffer there, read it with play's `get_state`, and write it back here with
`set_records`. Then `check_notebook` says which records are stale, and
`collect_notebook` cures them. To see the report over the data as it
stands without storing anything, `run_live`, then `get_reading`. State the tier of the most confidential
table the records read; when that is not known, ask the person.

A run and a collection need the ClickHouse server among the destinations
of the task's grant. The request that opens the window asks for it; a call
refused for it says which destination to ask for. Opening another notebook
loses no edit: `list_edited` lists the ones set aside.

What a presentation cell may hold, and what each renderer reads, is in
play's help under **Notebook renderers**.
