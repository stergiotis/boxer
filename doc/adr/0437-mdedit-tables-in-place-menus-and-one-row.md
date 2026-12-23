---
type: adr
status: proposed
date: 2026-12-23
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0437: mdedit edits a table in place, and its commands are menus and one row

## Context

mdedit ([ADR-0178](./0178-mdedit-markdown-editor.md)) and its block editor
([ADR-0334](./0334-mdedit-blocks-over-the-source.md)) grew a feature
at a time. A look at the window as a whole on 2026-12-23 found two places
where that shows.

**The table.** Opening a rendered table replaced it by a grid: every cell a
framed field, other widths, no wrapping, no alignment, a column of handle
buttons at the left and a row of them above. What the person had clicked
moved from under the pointer, and the first cell opened, not the clicked one.
The grid was a second table beside the rendered one, with a feature the
document cannot hold (column widths).

**The bar.** Three rows stood over the text, with twenty-one controls of one
weight, and a fourth with replace. Several came and went with the
document, so the ones after them moved. Formatting went away in the Blocks
mode, and nothing in the window but the `/` menu there inserted a block.

The window's reader was not stated. It is taken here to be someone who writes
markdown documents. No such person has tried the result.

## Decision

### SD1 — A table is edited in place

An open table is drawn by the code that draws the rendered one: same widths,
wrapping, alignment and fills. Only the cell with the caret is a field. A
click opens the table with the clicked cell current and the caret where the
click was. `markdown.TableCells` is the shared geometry, so the two cannot
drift.

A right-aligned or centred cell needs a field that follows its text, since
the native field has no alignment of its own; it is as wide as the text and
the cell places it.

### SD2 — Handles belong to the current cell

One handle stands before the current row and one above the current column; a
`+` at the right and the bottom edge adds a column and a row. A click on a
handle opens its menu, a drag moves the row or column, with a line where it
would land. A right-click on a cell opens both menus as one. The handles are
drawn outside the table and take no room from it: what is around the table
stays where it is when it opens.

The header row stays first through every operation, as before.

### SD3 — Every command is in a menu

The window has File, Edit, Insert and View in the menu bar the host draws
([ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md)). An item is listed in every
state; one that does not apply is greyed and says why in its hover.

*Insert* and *Edit › Format* act where the caret is, in the source pane as in
an open block or a table's cell. A block is inserted below the one the caret
is in and never into it. `mdline.BlockTypes` is the one list behind the
Insert menu and the `/` menu.

In the source pane the edit goes through the field, in two frames (the caret
to its place, then the splice), so the field's own undo describes it. A
heading level and the heading numbers still rewrite the buffer from outside,
which that undo does not describe.

### SD4 — One row, and a status row

One row stays over the text: Save, the view, formatting, find. A narrow
window drops the formatting buttons, which the Edit menu holds. The replace
row and the question an *Open* over unsaved changes raises appear under it
while they are wanted.

The document's state moves to a row at the bottom: file, phase, word count,
and the note of the last gesture or the window's problems. The phase explains
itself in its hover, and in the row only while it waits on something.

### SD5 — Split stays the first view

The editor opens in Split. Blocks is where the table editor is, and is one
click away. Whether it should be first is left until people have used it.

## Alternatives

- **A table editor in a window of its own**, with room for a toolbar. It
  takes the table out of the text around it, and adds a step to changing one
  word.
- **The grid, tidied.** Fewer handles and matching fonts, but still a second
  table that is not the one the document shows.
- **Handles on the hovered row and column.** They would follow a mouse and
  leave the keyboard without any; the current cell serves both.
- **Blocks as the first view.** It suits a reader who does not know markdown,
  who is not the one chosen here.
- **All commands in the bar, grouped.** The count stays, and with it the
  search for the one that is wanted.

## Consequences

- Column widths can no longer be dragged. They were never written to the
  document.
- In a narrow column, a cell with long markup wraps while it is open, as the
  column is as wide as what renders. The header's cell is not bold while it
  is a field.
- Uploading, *Send to play*, *Open in notebook* and the two copy commands are
  a click further away.
- Rendered blocks and the `+` after the last one still treat gaining the
  focus as a click, so walking the window with Tab opens blocks. Not changed
  here.

## Verification

Scenes in `apps/mdedit/scenes`: `tables` (menus, drag, `+`, the bytes),
`keyboard-into-blocks` and `subeditors` (keys alone), `menus` (inserting in
both panes, the caret, undo). Unit tests in `mdblocks`, `mdline` and mdedit
cover the edits without a host.

## Status

Proposed 2026-12-23. Editing the table in place, the reader and the shape of
the bar were agreed with the code owner before the work; the record itself
awaits review.

## References

- [ADR-0178](./0178-mdedit-markdown-editor.md) — mdedit.
- [ADR-0334](./0334-mdedit-blocks-over-the-source.md) — the block editor; §SD3 is what SD1 and SD2 replace.
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md) — an app's menus in the host's bar.
- [keelson-ux](../skills/keelson-ux/SKILL.md) — the rules the bar was measured against.
