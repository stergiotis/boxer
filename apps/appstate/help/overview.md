---
type: explanation
audience: end-user
status: draft
title: App state
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# App state

For someone who runs these apps and wants to know what one of them stored, or
wants it to start fresh because it opens in a state that is of no use. You
know the apps; you need not know how they store things. This window lists what
each app keeps across restarts, and clears one entry or all of an app's.

## Clear something

1. Select the app at the left. The page at the right says what it keeps.
2. Choose **Clear entry…** for the one entry selected in the table, or
   **Forget everything…** for all of them.
3. The window asks first, and says what follows. **Clear entry**, or **Forget
   5 entries**, does it; **Cancel** leaves everything as it is.

Both commands are also in the **State** menu, with **Refresh**. The line at the
foot of the window says what was cleared.

An app that is open keeps what it has already read, and may store it again.
Close its windows first to be sure.

## What an app can keep

| kind | what it is | example |
| --- | --- | --- |
| value | something the app stored under a name of its own | an editor's draft |
| saved window | what a window was working on when it was closed, for the next one to start from | a file tree's folders and its query |
| column width | the width a table column was dragged to | a result table's |

The table gives an entry's name, its size and when it was stored last, and in a
wide window what else the store says of it. The hover over the name has all of
it: the key as stored, and the run and the window that wrote it. The content itself is the app's own and is not
shown.

A column width is stored under a digest of its column, so the window cannot say
which column it is. It says where the width applies: to one table, to every
table with the same columns, or to the column in every table of the app.

A click on a column's header sorts by it.

## Clearing is not erasing

A clear appends a row that says the entry no longer applies. The app starts
from its default, and the old rows stay in the store's history. Where data must
be gone, this window is not the tool.

If the store clears a part and refuses the rest, the line at the foot of the
window says so with the store's reason, and the list shows what is left. It
stays there until you dismiss it. A failure to read the store goes by itself
with the next good read; until then the list shows what was read before.

## When nothing is listed

Either no app has stored anything, or the program runs without a ClickHouse
server. Without one it keeps such things in memory until it ends, and this
window does not list them.

## Where it comes from

The window reads the table `keelson('app_state')` every few seconds and after
each request. The same rows can be read in the playground: `kind` is `persist`
for a value, `workingset` for a saved window and `column_width` for a width.
Clearing is a request to the runtime's state service, and only this window's
person can make it. An agent working in the window can list what is stored and
select an app, and has to ask for the rest; the **Operations** page has the
details.

This window has not been tried with people who do not build these apps.
