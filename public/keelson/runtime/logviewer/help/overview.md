---
type: explanation
audience: operator
status: draft
title: Reading the log
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Reading the log

For someone whose app did something unexpected and who wants the lines the
program wrote about it: the warnings and errors of this run first, then
everything around the one that explains the fault. No query language is needed;
the filters take regular expressions.

The window shows log lines as they are stored in ClickHouse, oldest first, and
reads them again every few seconds. A line can take a few seconds to arrive.

## When the log is not stored

Lines are stored only when the program was started with `BOXER_LOG_FACTS=1` and
a ClickHouse server it can reach. Without that the window says so, and the lines
are only on the terminal the program was started from.

## Finding a line

The filters are on top, and all of them have to match:

- **Level** — the least severe level shown. *Show only warnings and errors* in
  the **List** menu is the shortest way to what went wrong.
- **App** and **Message** — regular expressions separated by spaces, each of
  which has to match; upper and lower case are the same. **App** is matched
  against the full id of the app, which the table's hover shows. A pattern that
  is not valid matches as it is written, and a line under the filters says so.
- **This run** or **All runs** — the lines of this program since it was started,
  or those of the last seven days. Lines written while the program was still
  starting belong to no run and show only under **All runs**.
- **Only window** — appears when the lines of a single window are shown; a click
  shows every window's again.

**Clear filters** goes back to every line of this run. A narrower filter shows at
once. A wider one shows its lines when the read under it is done.

**Follow** keeps the newest line in view. Scrolling up turns it off, and it waits
while a line is selected.

## Reading a line

The table has one row per line, with the error behind the message where there is
one. Point at a time, an app or a cut message to read it in full. Warnings and
errors are coloured.

Select a line to open it under the table: the message, the error, the fields the
program attached, and where the line came from. **Only this app** and **Only this
window** set the filters to the ones that wrote it. A second click on the line, or
the cross on the pane's tab, closes it. The pane keeps its line when the next read
no longer holds it.

An error that was wrapped several times is stored as one text, so the pane shows
its summary and not each step.

## What the foot of the window says

How many lines are shown and how long ago they were read. When more match than
the window reads, only the newest are there, and the text says how many. Point at
it to see how many lines the program wrote and how many of them were stored.

A chip appears beside it when something is wrong: the log could not be read, in
which case the lines shown are from the last read that worked, or lines were lost
on their way to the store. A click on it opens the reason.

## Settings

`BOXER_LOGVIEWER_ROWS` is how many lines a window reads at most, and
`BOXER_LOGVIEWER_REFRESH` how often. Both are read when the program starts.
