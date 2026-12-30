---
type: adr
status: accepted
date: 2026-12-23
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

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

### SD1 — A table is edited in place ✓

An open table is drawn by the code that draws the rendered one: same widths,
wrapping, alignment, and fills. Only the cell with the caret is a field. A
click opens the table with the clicked cell current and the caret where the
click was. `markdown.TableCells` is the shared geometry, so the two cannot
drift.

A right-aligned or centred cell needs a field that follows its text, since
the native field has no alignment of its own; it is as wide as the text and
the cell places it.

### SD2 — Handles belong to the current cell ✓

One handle stands before the current row and one above the current column; a
`+` at the right and the bottom edge adds a column and a row. A click on a
handle opens its menu, and a drag moves the row or column with a line marking
the target position. A right-click on a cell opens both menus as one. The
handles are drawn outside the table and take no room from it: what is around
the table stays where it is when it opens.

The header row stays first through every operation, as before.

### SD3 — Every command is in a menu ✓

The window has File, Edit, Insert, and View in the menu bar the host draws
([ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md)).
An item is listed in every state; one that does not apply is greyed and says
why in its hover.

*Insert* and *Edit › Format* act where the caret is, in the source pane as in
an open block or a table's cell. A block is inserted below the one the caret
is in and never into it. `mdline.BlockTypes` is the one list behind the
Insert menu and the `/` menu.

In the source pane the edit goes through the field, in two frames (the caret
to its place, then the splice), so the field's own undo describes it. A
heading level and the heading numbers still rewrite the buffer from outside,
which that undo does not describe.

### SD4 — One row, and a status row ✓

One row stays over the text: Save, the view, formatting, find. A narrow
window drops the formatting buttons, which the Edit menu holds. The replace
row and the question an *Open* over unsaved changes raises appear under it
while they are wanted.

The document's state moves to a row at the bottom: file, phase, word count,
and the note of the last gesture or the window's problems. The phase explains
itself in its hover, and in the row only while it waits on something.

### SD5 — An agent's suggestion is a question under the text ✓

What an agent offers through `propose_edit` is drawn by `decision.Render`, as
in the chat and the notebook
([ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md) §SD3): what is suggested, the reason
in quotes, the lines accepting would replace, and whether undo takes it back.

The answers are Accept, Reject, and Copy, replacing Apply and Discard. Accept
is greyed, with the reason, once the document has moved. With the source pane
on screen it goes through the field, as SD3's edits do, so the field's undo
describes it; in Read and Blocks, and for a removal, it does not. The
operation reports `applied` and `discarded` as before.

### SD6 — A document opens at its top, and the caret stays with the text ✓

A field nobody has been in reports its caret at the end of its text, which
took the preview and the outline of a freshly opened document to its last
section. Every way of opening a document places the caret at the start. The
source field has one id in Split and Source, so its caret and its undo history
survive the change of view.

### SD7 — The panes are a dock ✓

The text, the preview, the outline, and the files are tabs of one dock, as in
the chat and play. Before, their widths were fixed shares of the window with
nothing to drag, and the outline and the files shared a panel that a narrow
window took away.

- The text's tab is always there and shows what the mode edits or reads. In
  Split the preview stands beside it. Neither has a tab strip while it is
  alone in its place, so a plain window looks as it did.
- The outline and the files open and close each on their own, from the *View*
  menu or from the tab, and can be dragged elsewhere.
- The dock forgets a divider with the tab beside it and makes it again as
  declared. The window therefore declares the share it last saw, so a pane
  comes back as wide as it was left. This lasts as long as the window; a
  layout is not a draft and is not saved ([ADR-0148](./0148-app-workingsets.md) §SD1).
- An agent's suggestion (SD5) stays a panel under the dock, where no tab can
  cover it.

ADR-0178 had set a dock aside because tabs would hide the source or the
preview. That holds for tabs of one leaf; these are two.

A dock's divider is one point wide and previously had a three-point grab area;
its grab area is nine points wide across every dock in the toolkit.

### SD8 — Split stays the first view ✓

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
- **A side panel with a handle.** egui's resizable panel keeps the width a
  small window squeezed it to. It would also still be one place for two views.
- **A dock for the text inside the window's dock**, so that source and preview
  keep their divider by themselves. It drew a frame within a frame.
- **All commands in the bar, grouped.** The count stays, and with it the
  search for the one that is wanted.

## Consequences

- Column widths can no longer be dragged. They were never written to the
  document.
- In a narrow column, a cell with long markup wraps while it is open, as the
  column is as wide as what renders. The header's cell is not bold while it
  is a field.
- Source, preview, and files side by side are narrow in a small window, which no
  longer closes one of them by itself.
- Uploading, *Send to play*, *Open in notebook*, and the two copy commands are
  a click further away.
- Rendered blocks and the `+` after the last one still treat gaining the
  focus as a click, so walking the window with Tab opens blocks. Not changed
  here.

## Verification

Headless scenes under [`apps/mdedit/scenes`](../../apps/mdedit/scenes) cover
end-to-end behaviour:

- `tables`: handle menus, drag reordering, `+` insertion, and saved bytes.
- `keyboard-into-blocks` and `subeditors`: keyboard-only editing.
- `menus`: insertion in both panes, caret placement, and undo.
- `proposal`: agent suggestion acceptance and undo.
- `side-panel`: opening at the top, view switches, outline, files, and replace.
- `panes`: dragging dividers and tabs, and closing and reopening panes.

Unit tests in
[`public/thestack/imzero2/egui2/widgets/mdblocks`](../../public/thestack/imzero2/egui2/widgets/mdblocks),
[`public/semistructured/markdown/mdline`](../../public/semistructured/markdown/mdline),
and [`apps/mdedit`](../../apps/mdedit) cover the edits without a host.

## Status

Accepted 2026-12-26. Implemented on 2026-12-23 across
SD1–SD8 in
[`public/thestack/imzero2/egui2/widgets/mdblocks`](../../public/thestack/imzero2/egui2/widgets/mdblocks),
[`public/semistructured/markdown/mdline`](../../public/semistructured/markdown/mdline),
[`apps/mdedit`](../../apps/mdedit), and all seven scenes under
[`apps/mdedit/scenes`](../../apps/mdedit/scenes). Editing the table in place,
the intended reader, and the toolbar layout were agreed with the code owner
before implementation.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0178](./0178-mdedit-markdown-editor.md): mdedit.
- [ADR-0334](./0334-mdedit-blocks-over-the-source.md): the block editor; §SD3 is what SD1 and SD2 replace.
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md): an app's menus in the host's bar.
- [keelson-ux](../skills/keelson-ux/SKILL.md): the rules the bar was measured against.
