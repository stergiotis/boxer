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
`chart` reads `x`, an optional `series` and every number left as a lane;
`table` draws any columns under the names the cell gives them. `kv` draws
the few rows of a record as names and values, for the facts of one thing. `list_renderers` names the renderers
of this build, and the page **Notebook renderers** of play's help book
says what each one reads.

A column may carry how its values read, as a gloss in its alias:
`worst AS "worst@gloss/duration;unit=ms"`.

**A figure** is a number in the prose that comes from a record. It is a
link whose target is `val:`, the record and the column:

```markdown
The worst hour reached [519.5 ms](val:stats.worst_ms "gloss/duration;unit=ms").
```

The record a figure names has one row. The link's text is what you expect
the value to be; the notebook shows the record's value, so a figure is
never a number typed by hand. Write every number the prose states as a
figure, and compute it in a record made for it — a `stats` record with one
row and one column per figure is the usual shape.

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
   after a conflict. An empty draft is revision 0. A window that was
   opened again holds the draft it was closed with: if
   the person asked for a new notebook and the window holds another, say
   so, then `revert_draft` to revision 0 — the earlier text stays in the
   revision list — and `rename_draft`.
2. Write the records first, with `insert_cell` (kind `record`, the
   statement in `text`, a `name`) or one `write_draft` of the whole text.
   Each write answers with the new revision and with the problems of the
   text.
3. `run_live`. It settles with each record's row count and columns, or
   with the record that failed and the server's words. Fix the statement
   with `replace_cell` or `edit_draft` and run again. `sample_record`
   reads a record's first rows.
4. Write the prose, the figures and the presentation cells over the
   columns the run reported. Put what a reader wants first — the finding,
   the charts — and the records that compute it last, under a heading of
   their own.
5. `run_live` again: a write lets the earlier results go. Then
   `check_draft`. A notebook is done when it answers `Ready`: nothing is
   listed and the records of the current revision were run.

`list_cells` gives the cells with their indexes. An index holds until the
next write: prose written beside prose reads as one cell with it, so list
the cells again before addressing one by index.

Name each change in `note`, in a few words. The person reads the notes in
the revision list.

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
| conflict: draft or reading moved since it was read | the person changed something in the window: `get_draft`, then redo the change on what it returns |
| `old_text` does not occur, or occurs several times | quote the text exactly as `get_draft` returned it, with more of its surroundings |
| a record's name is an identifier | letters, digits and `_`, not starting with a digit |
| the records do not classify read | a statement writes, sets a setting or takes a parameter; a record is one `SELECT` |
| no live reading is on screen | `run_live`; a write since the last run let its results go |
| a presentation cell is listed as refused | move its filter, order or expression into a record and have the cell pick that record's columns |
| a figure names a column its record does not have | `describe_records` lists the columns; fix the figure or the record |
