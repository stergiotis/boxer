---
type: explanation
audience: end-user
status: draft
title: The notebook window
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The notebook window

For someone fluent in SQL who has to find something out and tell others what
the data shows, alone or with a chat that writes along. Write a query, run
it, say in your own words what it shows, and keep text and results together
in one notebook. You know the tables; you need not know the notebook's file
format or this window.

The window was checked with scripted scenes, in both themes and at two
sizes. It has not been tried with a person who writes notebooks.

## The window at a glance

A notebook is a page of **cells**, top to bottom:

- **text**: prose, headings, lists, and figures — numbers in a sentence that
  come from a query's result;
- **queries**: one `SELECT` each, with a name other queries read it by;
- **charts and tables**: a drawing of one query's result.

The row above the page has the one button the window is for, **Run**, then
where the notebook stands, its name, how many changes of an agent's wait for
you, and what is wrong. The **Notebook** menu opens, stores and exports. The
**Edit** menu has undo, adding, moving and removing a cell. The **View** menu
opens the outline and the list of changes beside the page, and the source,
the queries in play and the exported page as tabs in its place.

## Writing

A window with nothing open asks what you want to find out. **Start with a
query** begins a notebook with a query to write; **Ask a chat…** opens a chat
with the question begun for you; the others open what exists.

- **Click a cell to select it.** Its commands appear beside it.
- **Click it again, or press Enter, to edit it** where it stands. There is no
  separate editing mode for the page. A click in a chart or a table is the
  chart's: open its statement with **Edit**, beside it, or Enter.
- **Escape closes the cell** and keeps what you typed. Up and Down then move
  the selection.
- **Add below**, beside a selected cell, puts a new one after it: text, a
  query, a table, a chart or another view. **Add a cell** at the end does the same there.
  An added cell left empty is dropped.
- **Ctrl+Z** takes back your own last change, never an agent's. Inside an
  open cell it undoes typing.

While you write a query, a list at the caret offers functions, tables and
columns, and the queries above it with the columns of their results. Tab takes
the first; Escape closes the list, and the next Escape the cell.

An open **chart** has a form above its statement: the query it reads, what runs
along x, which values are drawn, one line or bar for each value of a column,
the titles and a caption. What you pick there, or with the buttons above the
picture, is written into the statement, so the two never disagree and Ctrl+Z
takes a pick back. A chart you add starts from the columns of the query above
it. A statement the form cannot show in full keeps what it has; change that
part by hand. A graph's own controls are the exception: what you pick with them
lasts until the notebook is closed.

A chart or a table only picks columns of one query's result and names them.
A filter, an order or a sum belongs in a query. What each renderer reads is
in play's help under **Notebook renderers**; how to write a figure is on the
page **Writing a notebook**.

**Values to set**, in the same menus, adds a query that is one row of named
values, such as `SELECT 'emea' AS region, toDate('2026-11-01') AS since`. It is
shown as a field for each. Change one and leave the field, and the query runs
with the ones that read it, written as `WHERE region = (SELECT region FROM
settings)`. **Run** takes a value you are still typing. Its name unfolds the
statement, where a value is added or removed.

The **Source** view holds the whole text as markdown. What you change there
becomes the notebook's with **Apply**, and **Discard** drops it. The
**Queries in play** view is a play window over the notebook's queries, to try
them on live data; **Use these queries** writes them back. A play buffer that
drops one of the queries, or orders two the other way round, is refused.
**Edit in mdedit** hands the text to the editor, whose *File › Open in
notebook* opens it in a notebook window again.

## Running

**Run** computes the queries that have no current result, on the server the
`CLICKHOUSE_*` variables name. It only reads, and nothing is stored. **Run
this**, beside a query, computes that one. **Ctrl+Enter** does so from inside
it.

- A query is computed together with the queries it reads and those that read
  one of these, so results that belong together are of the same run.
- Each result appears when it is there. A query that fails keeps the result it
  had, and what reads it does too; the failure is said beside it, in the
  server's words. The others show their new results.
- A result that is no longer of its query stays on screen, dimmed, until the
  query runs again. The query says why: not run, edited, or reading one that
  was edited.
- A query that does not parse, reads outside the server (`url(…)`, `file(…)`,
  `remote(…)`) or changes it **cannot run**. It says why beside it, and the
  others run without it.
- One result is bounded at 1,048,576 rows and 256 MiB. A query over either
  fails; it is not cut short.

Two results of different runs may disagree over a table that is being
written to. The time beside a query says when its result was computed.

**Show stored results**, in the View menu, lets your runs go and shows what
the notebook was opened with.

## When a chat writes along

A chat with this window among its windows changes single cells, and you see
each change where it was made: a mark in the margin with who changed it.
**Keep** and **Revert**, beside the cell, settle it; editing the cell yourself
keeps it too. **Keep all**, in the row above, settles every one. The count
beside it leads from one change to the next; the page never scrolls to a
change by itself.

The cell you are editing is yours. A write to it is turned away, and a note
beside it says so; cells elsewhere may change meanwhile, and what you are
reading stays where it is.

A chat can also be held to suggesting: choose **suggest** in the **Window**
menu, or **Ask first** in the chat's settings. Nothing is written then until
you say so. Each change it wants to make is shown at its cell with what would
go and what would come. **Accept** writes it, and Ctrl+Z takes it back like a
change of your own; it needs no **Keep**. **Reject** leaves the notebook as it
is and tells the chat. A suggestion for a cell you have changed since cannot
be accepted, and says so. The row above counts the ones that wait and leads to
the next. What is not a change of a cell, such as another name or a run, is
asked about in a card of the desktop's.

The **Changes** view lists every revision, yours and an agent's, with its
note. Any of them can be looked at and brought back.

## Storing the results

**Store results…**, in the Notebook menu, puts the notebook with the results
on screen into the lading store, as a new snapshot. **Nothing is run again:**
what is stored is what you looked at, each result with the time it was
computed. A notebook with a query that has no current result says how many
need running first.

It asks how confidential the results are — CLEAR, GREEN, AMBER, AMBER+STRICT
or RED. The window cannot know what the queries read, so the tier is your
statement. Everyone who reads the store can read the snapshot until it
expires. The store refuses a tier above its ceiling, and data that is sealed
in this desktop is refused before anything is written. An earlier snapshot is
never changed, nor is a file the notebook was opened from.

## Giving it to someone

- **Export…** writes one file with the text and everything it names: the
  results on screen, recordings and images. **Open file…** opens it in any
  notebook window. A file the notebook names that cannot be read is left out,
  and the notebook then reports it missing wherever it is opened.
- **Export as HTML…** shows the **Page** view, the notebook as a browser will
  show it to someone who has no notebook window. A number leads to the query
  it was read from, which stands folded with the time it was computed;
  switch **With the queries** off for a page that does not say which tables
  were read. **Save…** takes a picture of each chart, for which the
  window shows them one at a time, and asks where to write. Controls in a
  picture do nothing, a table is cut at 1000 rows and says so, and the page
  cannot be opened as a notebook again.

## Opening a notebook

Every way in is an item of the Notebook menu; one that does not apply is
greyed and says why.

- **Open file…** takes a file **Export…** wrote, a dump of a notebook's folder
  (`boxer fs dump`), or a notebook's text alone, which has no results yet.
  The window follows the file: when it changes on disk it is read again,
  unless you edited the notebook here.
- **Open from the file** and the choice above the page switch among the
  notebooks of a file that holds several.
- **Open from the store…** lists the notebooks of the lading store, the
  newest snapshot of each mount, at its root and one folder down.
- **Open committed** lists the notebooks this build ships.
- **Open edited** lists edited notebooks that another one took the place of,
  and the ones closed windows left, as they were, without the results of their
  runs. The last thirty of closed windows are kept; store or export the ones
  that matter.
- **Open sample** has `minimal`, `report`, `renderers`, `decisions` (a
  report over boxer's own decision records) and `wind` (forty-eight hours of
  global 10 m wind from a NOAA GFS forecast).

A window that is closed remembers its notebook and your edits, and the next
one opens on it. It does not remember the results of your runs: store or
export them. A new window can be given a notebook with the variable
`BOXER_NOTEBOOK_SNAPSHOT`, as `<mount, hex>@<snapshot, unix nanoseconds>:<path>`,
and another app opens one here with the launch kind `notebookLaunch`. A
window in a browser tab opens the file its link names.

## Where the notebook stands

| Phase | Meaning |
| --- | --- |
| nothing open | the window has no notebook |
| opening | a notebook is being read from a file or the store |
| not a notebook | the text cannot be read as one; change it in the Source view |
| reading results | the stored results are being read |
| needs running | a query has no current result |
| running | a run is under way |
| not stored | every query has a current result, or there is none, and the store does not have the notebook as it stands |
| storing | the results are being written to the store |
| stored | text and results are what the store, or the file, holds |

A click on the phase opens all of them with the gesture that leads from one
to the next. What is wrong stands at the end of the row, the worst first; a
click lists it.

## Words

The window uses words of its own for three things the notebook's format
(ADR-0371), its file and the operations below name differently.

| In the window | In the format, the file and the operations |
| --- | --- |
| query | record |
| chart, table | presentation cell |
| Store results | collect, seal |

## Operating the window as an agent

Read the page **Writing a notebook** before writing one: it has the format
and the order of work. The operations of a play buffer are play's, in a play
window.

| Operation | Kind | What it does | Refused when |
| --- | --- | --- | --- |
| `get_document` | query | the text, its revision, where it was opened from and its records; or the text of an earlier `revision` | no notebook is open; no such revision is kept |
| `list_cells` | query | the cells in order: kind, name or renderer, lines, the `hash` that names its text, where its result stands | no notebook is open; the text is not a notebook |
| `get_selection` | query | the cell the person selected or is editing, which is what "this" means when they speak of one | never |
| `check_notebook` | query | what stands between the notebook and one that reads: problems, records without a current result, cells with no answer, figures that name nothing; `ready` when nothing does | no notebook is open |
| `list_revisions` | query | the revisions, newest first: who, the note, lines added and removed | no notebook is open |
| `list_renderers` | query | the renderers a presentation cell may name | never |
| `list_formats` | query | the formats a figure or a column may ask for | never |
| `get_reading` | query | where each record stands, by which run and when it was computed; how the last run ended; why the records may not run | no notebook is open |
| `describe_records` | query | the columns and row count of each result on screen | no record has a result on screen |
| `sample_record` | query | up to 20 first rows of one result | the record has no result on screen |
| `check` | query | one value of a result on screen, for a cited claim; the server is not asked | the statement asks for more than one column of one row; no result on screen |
| `new_notebook` | command, document | begins an empty notebook; an edited one is kept under `list_edited` | the person is editing the source or a cell |
| `write_draft` | command, document | replaces the whole text | the person is editing the source or a new cell; the cell they are editing would change |
| `edit_draft` | command, document | replaces quoted passages | a passage does not occur, or occurs several times; as `write_draft` |
| `insert_cell` | command, document | puts a cell before the one named by `before` and `before_was`, or at the end | the cell named is no longer there; the record's name is taken or not an identifier |
| `replace_cell` | command, document | writes one cell, named by `cell` and the text or hash it had, `was` | the cell has another text by now; the person is editing it |
| `remove_cell` | command, document | removes one, named the same way | as `replace_cell` |
| `revert_draft` | command, document | makes an earlier revision's text the current one, as a new revision | no such revision is kept |
| `rename_draft` | command, document | gives the notebook its file name | the name is not lower-case letters, digits, `-` and `_` |
| `set_records` | command, document | writes a play buffer into the record cells by name; the buffer's own `SELECT` is the last record, or the one `sink` names | the buffer holds a parameter, a `SET` or a `WITH` expression; it drops or reorders a record |
| `show_view` | command, view | brings a view to the front: `notebook`, `outline`, `changes`, `source`, `queries`, `page` | there is no such view |
| `show_cell` | command, view | selects a cell and brings it into view; settles when it is there | there is no such cell; the person is editing one |
| `run_live` | command, run, async | computes the named records, or those without a current result; read-only, nothing is stored; settles with each record's rows and columns | a run is under way; a record does not only read; the grant lacks the server; a record fails, and then the others keep what they answered |
| `show_stored` | command, view | lets the results of the runs go | no notebook is open |
| `collect_notebook` | command, consequential, async | stores the notebook with the results on screen as a new snapshot under the `tier` the caller states; runs nothing; the person confirms an agent's call | a record has no current result; the tier is not one of the five; a record reads sealed data; the grant lacks the server; the store refuses it |
| `open_sample` | command, document | opens a sample | no sample of that name |
| `open_snapshot` | command, document | opens a notebook of a lading snapshot, named as `<mount, hex>@<snapshot, unix nanoseconds>:<path>`; it lands in a later frame | the name is not of that form |
| `list_committed` | query | the notebooks committed with this build, by book and path | never |
| `open_committed` | command, document | opens one with the results its book stores | no registered book holds it |
| `list_in_file` | query | the notebooks of the file read last, the one open, the edited ones | no file of several notebooks was opened |
| `open_in_file` | command, document | opens another notebook of that file | the file holds none at the path; the notebook is being stored |
| `list_edited` | query | the edited notebooks another one took the place of | never |
| `open_edited` | command, document | brings one back as it was left | no such id is kept |
| `notebook_state` | query | the phase, the edges out of it and the last transitions | never |
| `notebook_machine` | query | every phase and every edge | never |

Three resources have a revision: `document`, the text; `reading`, the results
on screen; and `view`, the open views and the selected cell. An operation
that replaces the whole text is a conflict when `document` moved since you
read it. The three cell operations are held to the cell's text instead.

Run and storing need the ClickHouse server among the destinations of the
task's grant. The request that opens the window asks for it; a call refused
for it says which destination to ask for. State the tier of the most
confidential table the records read; when that is not known, ask the person.
