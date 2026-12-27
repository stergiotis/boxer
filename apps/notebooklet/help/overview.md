---
type: explanation
audience: end-user
status: draft
title: A notebooklet
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# A notebooklet

A notebooklet is one committed notebook opened from the launcher as a report
that is **up to date**. When the window opens, every query of the notebook is
computed on the server the `CLICKHOUSE_*` variables name, read-only, and the
notebook is shown over the results: its text, the figures in it, its charts
and tables. Nothing is stored and nothing is published.

The window shows the notebook and does not change it. **Open in notebook**
opens the notebook window on the same document, where it is edited and its
results are stored; that window reads the results committed beside the text.
**Definition** shows the notebook's text beside the page, read-only, and the
label after the two says where the notebook is committed: its book and its
file. Every window made from a document has the same three in its first row.

## The results on screen

The row above the page has the run command and says what the results are:
**Computed**, with the time and how long it took, or **Stored results**, the
ones committed with the notebook, with a word where one is missing or a query
was edited since. A notebook with stored results shows them while the first
run is under way and when no server answers.

Each result is replaced when its query answers. A query that fails keeps the
result it had, dimmed, and the row under the bar names it and its error until
a run answers; a click on it shows the error whole. So does a query a
cancelled run did not get to. **Run again** repeats a run; nothing runs on a timer. **Show
stored results** goes back to the committed ones.

**Show queries** draws each query, and each chart's statement, where it
stands. It is off at first: the page is for reading.

Only a notebook whose queries read is committed as a notebooklet: one whose
queries reach outside the server or change it is kept out by a test. One
result is bounded at 1,048,576 rows and 256 MiB; a query over either fails
and is not cut short. The queries are separate requests, each over the
tables as it finds them, so two charts over a table that is being written to
can disagree.

## Operating the window as an agent

The operations use the format's words (ADR-0371): a *record* is a query, the
*reading* the results on screen, *live* the ones a run computed.

| Operation | Kind | What it does | Refused when |
| --- | --- | --- | --- |
| `get_document` | query | the notebook's text, the book it is committed in, its path and its slug | never |
| `get_reading` | query | which reading is shown, when a live one was computed, how the last run ended | the notebook cannot be read live |
| `run_live` | command, run, async | computes every record again, read-only, and shows the results; settles with the reading | a run is under way; the task's grant does not list the ClickHouse server; a record fails or is over its bound (it keeps the result it had) |
| `show_stored` | command, view | shows what the notebook stores and lets the live reading go | the notebook cannot be read live |
| `open_in_notebook` | command, view | opens the notebook window on this notebook's text | the host gives the window no bus; one is being opened |
