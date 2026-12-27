---
type: reference
audience: agents writing a notebook through the catalog, and the person reading what they wrote
status: draft
title: Writing a notebook
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Writing a notebook

This page is for a model that writes a notebook in the notebook window,
alone or beside a person who writes in it too: the text format, then the
order of work. The format is the sealed notebook's (ADR-0371); the window's
operations are listed on the overview page. The window calls a record a
**query** and a presentation cell a **chart** or a **table**: use those words
when you speak to the person.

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
read with `_` for `-`, so the record above is `p99_by_hour`. An
underscore after `^` makes no name: the query stays prose, and
`check_notebook` says so. A record may read a record written before it in
the text by that name, as it would a table; a presentation cell and a
figure may name any record, wherever it stands. A record is one `SELECT` and only reads; no `SET`, no parameter slots,
no statement that writes.

**What a notebook is asked about is a record of constants**, not a value
repeated in every statement: `SELECT 'emea' AS region, toDate('2026-11-01') AS
since`, named `settings`, and in the others `WHERE region = (SELECT region FROM
settings)`. The window shows such a record as a field for each value, so the
person changes one and what reads it runs. Every column is a text, a number,
`true` or `false`, or a `toDate` or `toDateTime` of a text, with a name; one
that computes is shown as a statement.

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
record; a cell that holds one is refused and `check_notebook` lists it. The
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
(`lost`). A figure is right when its record and column are. After
a run, `check_notebook` lists every figure with the value it shows
(`figures`), and `get_reading` when each record was computed; on data that
changes, the next run's value may differ.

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

A record entry the frontmatter has already is the store's: leave it as it is.
An image or a recording a notebook names is a file beside it, which no
operation adds.

## The order of work

1. `get_document` first, or `list_cells`, which gives each cell with its
   index and the `hash` that names its text. If the person asked for a new
   notebook and the window holds another, `new_notebook` begins one; a
   notebook with unsaved work is kept, and `list_edited` has it.
   `get_selection` says which cell "this" is when the person speaks of one.
2. To find out what a table holds, or to tune a statement, use a play
   window: nothing has to be written into the notebook for it. Or write
   the one record and run it alone, `run_live` with its name.
3. Write the records first, with `insert_cell` (kind `record`, the
   statement in `text`, a `name`), or an empty notebook in one
   `write_draft`. Each write answers with the new revision, the lines the
   change occupies and the problems of the text.
4. `run_live`. Without names it computes the records with no current
   result. It settles with each record's row count and columns and the
   value of each figure, or with every record that failed, each with the
   server's answer in full. The records that answered keep their new
   results: mend the ones that failed with `replace_cell` and run again.
   The statement the server quotes carries the records before it as a
   `WITH` list, so a position in it counts from there. `sample_record`
   reads a record's first rows.
5. Write the prose, the figures and the presentation cells over the
   columns the run reported. Put what a reader wants first, the finding and
   the charts, and the records that compute it last, under a heading of
   their own. **These writes cost no run:** a result goes out of date only
   when its record, or one it reads, changes.
6. `check_notebook`. A notebook is done when it answers `ready`: nothing is
   listed and every record has a current result. `needs_run` lists the
   others with why.

Name each change in `note`, in a few words. The person reads the notes
beside the cells and in the list of changes, and keeps or reverts each.

To show the person a part of the notebook, `show_cell` selects a cell and
brings it into view, and answers once it is there. A mark on the window
points at what its tree holds on screen, so show the cell first, then read
the tree, then mark.

## Writing beside the person

**Change single cells.** `insert_cell`, `replace_cell` and `remove_cell` name
the cell by the text you read: `was` (`before_was` for an insertion) takes the
cell's text, a query's statement alone, or the `hash`. The index is where you
saw it; a cell that moved since is found by its text. So a change of the
person's elsewhere does not stand in the way, and there is no need to read
again before every write.

A write is turned away, and nothing is written, when

- the cell has another text by now: the refusal says so. Read the cells
  again and redo the change on what stands there;
- the person is editing that cell. A note beside it tells them you wanted
  to change it. Go on with other cells, or say in your reply what you would
  change and let them do it. Do not repeat the call until it passes;
- you replace the whole text (`write_draft`, `edit_draft`, `revert_draft`)
  and the cell they are editing would change, or they are writing a new
  cell or the source.

A change the person reverted is a decision: do not write it again unless
they ask.

**When the person asked to be asked first**, a write answers `proposed` and
changes nothing yet. `insert_cell`, `replace_cell`, `remove_cell`,
`edit_draft` and `write_draft` are shown at the cell as a difference, with
your `note` above it, so say there why in a few words. Name the cell by its
text as always: a change of the person's elsewhere does not spoil the
suggestion, one to that cell does. A suggestion that was rejected is a
decision too.

## Stating the notebook's numbers in your reply

A number you tell the person comes from a record, as a figure's does, and
is cited like any other claim. `run_live`, `describe_records`,
`sample_record` and `check_notebook` name the run whose results are on screen
(`result_id`). In `cite`, rest the claim on that id and give a statement
that picks one column of one row of a record:

```sql
SELECT most FROM stats
SELECT revenue FROM by_region WHERE region = 'emea'
```

The window's `check` reads the value from the results it holds; the
server is not asked. Records can be of different runs: each cites the run
that computed it. A record of several rows is cited by the row a
column names: `WHERE` takes `column = constant` over a text or a
whole-number column, joined by `AND`. Any other filter, an aggregate or an
expression is not answered: compute the number in a record, run, and cite
that. A presentation cell takes no `WHERE` at all. After
another run of the record the id is a new one. A result the notebook was
opened with has no run, and is cited after `run_live`.

## Keeping the notebook

A run stores nothing. `collect_notebook` stores the notebook with the
results on screen, under the tier you state, and runs nothing: what is
stored is what the person saw. The person confirms the call. It is refused
while a record has no current result.

A run needs the ClickHouse server among the destinations of the task's
grant. A run refused for it says which destination to ask for.

## Refusals and what cures them

| Refusal | Cure |
| --- | --- |
| conflict: the cell does not have the text you name | it was changed since you read it: `list_cells` and `get_document`, then redo the change on what stands there |
| conflict: the person is editing the cell | nothing was written; go on elsewhere or tell them what you would change |
| conflict: a resource moved since it was read | for operations that replace the whole text: `get_document`, then redo the change |
| the server does not know a column or a function | read the end of the failure: a step of the rewrite that was passed over names the macro or the short name it could not take. A `keelson('…')` or `session('…')` table is play's own and is not there for a record |
| a figure or a column asks for a format that cannot be applied | `list_formats`; there is no format for a percentage |
| a record was not computed: it reads one that failed | mend the record it names; this one is judged on the next run |
| a check asks for more than a value the notebook holds | pick the row with `WHERE column = value`, or compute the number in a record of one row and cite that column |
| a cell names a column its record lacks | the refusal lists the record's columns, and says which cell (`cell N`, as `list_cells` numbers them) |
| `old_text` does not occur, or occurs several times | quote the text exactly as `get_document` returned it, with more of its surroundings. Of several `edits` the refusal says which, and none was written |
| a record's name is an identifier | in an operation's `name`: letters, digits and `_`, not starting with a digit. In the text, after `^`, the same name is written with `-` for `_` |
| the line `^…_…` names no record | write `-` for `_` in that line |
| a record cannot run | it does not parse, is not one `SELECT`, reads from outside the server, has the name of another, or reads a record that cannot run. The answer says which; the other records run without it |
| no record has a result on screen | `run_live` |
| queries need running first | `run_live`, then `collect_notebook` |
| a presentation cell is listed as refused | move its filter, order or expression into a record and have the cell pick that record's columns |
| a figure names a column its record does not have | `describe_records` lists the columns; fix the figure or the record |
