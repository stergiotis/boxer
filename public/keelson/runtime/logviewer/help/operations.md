---
type: reference
audience: agent operating the window, and the person reading what it did
status: draft
title: Operations
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Operations

The catalog an agent drives under a task grant. Every answer comes from the lines
the window holds, says when they were read, and never waits for ClickHouse. The
person's controls go through the same handlers. Lines are text the program and
its apps wrote and reach a model marked untrusted.

## Resources

- `filter` — the filter row: the level floor, the app and message patterns, this
  run or all, one window or all. It reports editing while the App or the Message
  box has the focus, so a `set_filter` during typing is a conflict rather than a
  lost keystroke.
- `selection` — the selected line's key, which opens its pane; empty for none.
- `follow` — whether the table keeps the newest line in view. It changes by itself
  when the person scrolls up.

## Queries

### `list_rows`

The newest lines among those the window holds that match the arguments, at most
200, oldest first. The person's filter row is not read.

- `MinLevel` — the least severe level; empty keeps every line.
- `App`, `Message` — regular expressions separated by spaces, each of which has to
  match, upper and lower case being the same. One that is not valid matches as it
  is written.
- `Limit` — 0 returns 50.

The window holds only what its own filter let through (`Scope`). When the
arguments ask for more than that, `Diagnostic` says so; `set_filter` widens the
read. Where the log is not stored the list is empty and `Diagnostic` says why.

### `get_row`

One line in full, by the key `list_rows` gave: message, error, fields, stack, and
the app, window and run it came from. A key is valid while the window holds the
line. Refused where the log is not stored.

### `get_view`

What the person sees: the filter row, follow, the selected line's key, how many
lines are shown and when they were read.

### `get_counters`

How many lines the program wrote since it started, how many were stored, and how
many were lost on the way: dropped because the store was too slow, not decoded, or
refused by the store.

## Commands

All of them change what the window shows and nothing else.

### `set_filter`

Sets the filter row whole; what is left out is cleared. The arguments are those of
`list_rows`, with `AllRuns` for the runs of the last seven days and `Instance` for
one window's lines.

### `set_follow`

Sets whether the table keeps the newest line in view.

### `select_row`

Selects a line by key, which opens its pane and brings it into view; an empty key
closes the pane. Refused where the log is not stored.
