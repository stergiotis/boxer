---
type: reference
audience: agents writing a notebook through the catalog, and the person reading what they wrote
status: draft
title: Writing a notebook
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Writing a notebook

This page is for a model that writes a notebook in the notebook creator
window: the text format, then the order of work. The format is the sealed
notebook's (ADR-0371); the window's operations are listed on the overview
page.

## The text

A notebook is one markdown text. Three things in it are more than prose.

**A record** is a `sql` fence followed, after a blank line, by a line that
is `^` and the record's name. The statement runs on the ClickHouse server
and its result is the record. All the notebook's data comes from records.

````markdown
```sql
SELECT toStartOfHour(ts) AS t, region, quantile(0.99)(lag_ms) AS p99
FROM ingest.lag
WHERE ts >= now() - INTERVAL 7 DAY
GROUP BY t, region
ORDER BY t
```

^p99-by-hour
````

The name after `^` is letters, digits and `-`; in SQL the same record is
read with `_` for `-`, so the record above is `p99_by_hour`. A record may
read a record written before it in the text by that name, as it would a
table; a presentation cell and a figure may name any record, wherever it
stands. A record is one `SELECT` and only reads; no `SET`, no parameters,
no statement that writes.

**A record's statement is sent as a play window sends it.** The short
column names play accepts (`opaque:kind`) and its macros (`LW_…`,
`gloss(…)`, `descriptiveStatistics(…)`) work in a record as they do in
play, so a statement tried in a play window can be written into a record
unchanged. What a play window adds around a statement does not carry
over: a record has no `SET` and no parameters, and reads no
`keelson('…')` or `session('…')` table. When the server refuses a
statement, the failure also lists any step of the rewrite that failed on
it, which is usually the macro to mend.

**A presentation cell** is a fence whose first line is `sql` and a
renderer. It draws one record and may do nothing but pick columns of it
and name them:

````markdown
```sql chart
SELECT t AS x, region AS series, p99 FROM p99_by_hour
```
````

A filter, an order, an aggregate or any other expression belongs in a
record; a cell that holds one is refused and `check_draft` lists it. The
names a cell gives its columns are how a record is fitted to a renderer:
`chart` reads `x`, an optional `series` and every number left as a lane,
and titles its x axis `x` unless a `chart_opts` member names it
(`WITH chart_opts AS (SELECT 'day' AS x_title) SELECT …`);
`table` draws any columns under the names the cell gives them. `kv` draws
the few rows of a record as names and values, for the facts of one thing. `list_renderers` names the renderers
of this build, and the page **Notebook renderers** of play's help book
says what each one reads.

A column may carry how its values read, as a format in its alias:
`worst AS "worst@gloss/duration;unit=ms"`, or with play's macro, which
writes that alias and checks the format when the statement is sent:
`gloss(worst, 'gloss/duration', 'unit', 'ms')`. `list_formats` lists the
formats of this build with their parameters; a name that is not listed is
refused. A cell picks such a column by the name before the `@` — `SELECT
region, revenue FROM by_region` for a column `revenue@gloss/money;unit=USD`
— and the column keeps its format, under an alias too: `revenue AS y` is
still money. An alias that carries a format of its own
(`revenue AS "y@gloss/money;unit=USD;as=full"`) replaces it.
The short name is the cell's alone: in the record's own statement, which
the server runs, the column is its whole alias, so order and group by the
expression (`ORDER BY sum(amount) DESC`), not by `revenue`.
`gloss/money` is compact, three significant figures (`$1.74k`);
`as=full` writes every digit (`$1,744.08`) where amounts are read against
each other, `as=whole` rounds to the unit. A format says how a stored value reads and computes nothing:
there is none for a percentage or for rounding, so compute the number as
it is to read — `round(100 * part / total, 1) AS share` — and write the
`%` in the prose.

**A figure** is a number in the prose that comes from a record. It is a
link whose target is `val:`, the record and the column:

```markdown
The worst hour reached [519.5 ms](val:stats.worst_ms "gloss/duration;unit=ms").
```

The record a figure names has one row. **The link's text is a
placeholder.** The window, an export and collection show the record's
value in its place, through the format the link's title names, so the text
need not be the number and is not checked against it: write `…`, or the
value you expect. The value replaces the link's whole text, so a word or a
sign beside it belongs after the link — `[…](val:stats.share)%`, not
`[… %](val:stats.share)` — and a check lists a text that holds one
(`Lost`). A figure is right when its record and column are. After
a run, `check_draft` lists every figure with the value it shows
(`Figures`) and when the results are of (`RunAt`); on data that changes,
the value is the last run's, and the next run's may differ.

Write every number the prose states as a figure, and compute it in a
record made for it — a `stats` record with one row and one column per
figure is the usual shape. A number typed into the prose is not checked by
anything.

**Frontmatter** is optional. A title is stated as:

```markdown
---
notebook: 1
title: Ingest lag, week 45
---
```

Do not write a `records:` entry: it lists stored results, which collection
writes.

A draft cannot embed an image or a recording.

## The order of work

1. `get_draft` first. A write is refused as a conflict when the draft
   moved since you last read it, so read before the first write and again
   after a conflict. The host keeps track of what you read: no operation
   takes a revision to write over, and your own writes and runs, failed
   runs included, need no read after them. An empty draft is revision 0. A window that was
   opened again holds the draft it was closed with: if
   the person asked for a new notebook and the window holds another, say
   so, then `revert_draft` to revision 0 — the earlier text stays in the
   revision list — and `rename_draft`.
2. Write the records first, with `insert_cell` (kind `record`, the
   statement in `text`, a `name`) or one `write_draft` of the whole text.
   Each write answers with the new revision and with the problems of the
   text, a figure's format that does not exist among them.
3. `run_live`. It settles with each record's row count and columns and
   the value of each figure, or with every record that failed, each with
   the server's answer in full. A record that reads a failed one is listed
   as not computed and is judged once that one is mended. The statement
   the server quotes carries the records before it as a `WITH` list, so a
   position in it counts from there. Fix the statements with
   `replace_cell` or `edit_draft` and run again. `sample_record` reads a
   record's first rows.
4. Write the prose, the figures and the presentation cells over the
   columns the run reported. Put what a reader wants first — the finding,
   the charts — and the records that compute it last, under a heading of
   their own. **These writes cost no run:** a write that leaves every
   record's name and statement as they were run keeps the results, and
   the notebook is drawn over them again within a few frames.
5. `check_draft`. A notebook is done when it answers `Ready`: nothing is
   listed and the results on screen are of the current records. `Reading`
   is `stored` after a write that changed a record: `run_live` again.

`list_cells` gives the cells with their indexes. An index holds until the
next write: prose written beside prose reads as one cell with it, so list
the cells again before addressing one by index.

Name each change in `note`, in a few words. The person reads the notes in
the revision list.

To show the person a part of the notebook, `show_cell` scrolls the
Notebook tab so that the cell stands at its top, and answers once the
scroll has come to rest. A mark on the window points at what its tree
holds on screen, so scroll first, then read the tree, then mark.

## Stating the notebook's numbers in your reply

A number you tell the person comes from a record, as a figure's does, and
is cited like any other claim. `run_live`, `describe_records`,
`sample_record` and `check_draft` name the run whose results are on screen
(`ResultId`). In `cite`, rest the claim on that id and give a statement
that picks one column of one row of a record:

```sql
SELECT most FROM stats
SELECT revenue FROM by_region WHERE region = 'emea'
```

The window's `check` reads the value from the results it holds; the
server is not asked. A record of several rows is cited by the row a
column names: `WHERE` takes `column = constant` over a text or a
whole-number column, joined by `AND`. Any other filter, an aggregate or an
expression is not answered: compute the number in a record, run, and cite
that. A presentation cell takes no `WHERE` at all. After
another run the id is a new one.

## What the window does not do

It stores nothing. When the person wants to keep the notebook,
`open_in_notebook` opens the notebook window on a copy of the text; there
`collect_notebook` runs the records once and stores the results, which the
person confirms. The copy does not follow later writes here.

A run needs the ClickHouse server among the destinations of the task's
grant. A run refused for it says which destination to ask for.

## Refusals and what cures them

| Refusal | Cure |
| --- | --- |
| conflict: draft or reading moved since it was read | the person changed something in the window: `get_draft`, then redo the change on what it returns. No argument names a revision to write over |
| the server does not know a column or a function | read the end of the failure: a step of the rewrite that was passed over names the macro or the short name it could not take. A `keelson('…')` or `session('…')` table is play's own and is not there for a record |
| a figure or a column asks for a format that cannot be applied | `list_formats`; there is no format for a percentage |
| a record is not computed: it reads a record that failed | mend the record it names; this one is judged on the next run |
| a check asks for more than a value the notebook holds | pick the row with `WHERE column = value`, or compute the number in a record of one row and cite that column |
| a cell names a column its record lacks | the refusal lists the record's columns, and says which cell (`cell N`, as `list_cells` numbers them) |
| `old_text` does not occur, or occurs several times | quote the text exactly as `get_draft` returned it, with more of its surroundings. Of several `edits` the refusal says which, and none was written |
| a record's name is an identifier | letters, digits and `_`, not starting with a digit |
| the records do not classify read | a statement writes, sets a setting or takes a parameter; a record is one `SELECT` |
| no live reading is on screen | `run_live`; a write to a record since the last run let its results go |
| a presentation cell is listed as refused | move its filter, order or expression into a record and have the cell pick that record's columns |
| a figure names a column its record does not have | `describe_records` lists the columns; fix the figure or the record |
