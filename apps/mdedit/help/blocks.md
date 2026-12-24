---
type: reference
audience: end-user
status: draft
title: Blocks mode and its keys
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Blocks mode and its keys

In Blocks mode the document is a column of rendered blocks — paragraphs,
headings, lists, quotes, tables, code, images, callouts — and one of them is
open as text at a time. Click a block to open it; the others stay rendered.
There is no second model behind the blocks: the open block is a window on
the same source string the other modes edit, and what it writes lands in the
source byte for byte. Markdown you type into a block is markdown — a line
starting with `# `, `- `, `1. `, `> ` or a fence becomes what it says the
moment the block closes, since the document is reparsed after every change.

Undo and redo are the document's, not the open block's: Ctrl+Z and Ctrl+Y
walk every change made in this mode, across blocks, including a table's
reshapes. Typing coalesces into one entry while it is continuous; a key
gesture or a menu operation is an entry of its own.

## In an open block

| Key | What it does |
| --- | --- |
| Enter at the end of a paragraph or heading | splits off a new paragraph below and moves into it |
| Enter inside a paragraph | splits the block at the caret |
| Enter in a list, quote or callout line | continues the line's marker; Enter on an item that is only its marker removes the marker and leaves the list |
| Shift+Enter | a soft line break inside the block |
| Tab, Shift+Tab on a list item | indents or outdents the item by one tab; elsewhere Tab inserts a tab |
| Backspace at the start of a block | a heading or list item becomes a paragraph first; a paragraph joins the text block above it; a block that cannot be joined (an image, a rule, a table) is selected instead |
| Up on the first row, Down on the last row | moves into the block above or below, caret at its end or start; on the rows between, the arrows move by row as in any field |
| Ctrl+B / I / E / K | wraps the selection in bold, italic, inline code or a link, as the formatting buttons do |
| Ctrl+1 to Ctrl+6, Ctrl+0 | makes the caret's line a heading of that level, or a paragraph |
| Ctrl+Up, Ctrl+Down | moves the block past the one above or below it |
| Ctrl+D | duplicates the block below itself |
| Ctrl+Z, Ctrl+Y | undo and redo, over the whole document |
| Escape | closes the block and selects it |

Pasting a web address over a selected word or phrase makes it a link, the
selection as the label. Find's matches are painted in the open block, the
current one in the warmer tone.

## Task boxes

A task box in a rendered list item is a button: a click flips it between
open and done in the source, without opening the block. The preview in
the other modes does the same.

## Popups at the caret

Three things appear beside the caret while a text block is open, and go
away when what called them up is gone:

- **A bubble toolbar** above a selection: bold, italic, inline code,
  strikethrough, highlight and link, the buttons the bar has. A click
  wraps the selection and puts the caret after it.
- **A link popover** under the caret when it sits inside a link, in either
  spelling. The target is a field that writes through to the source as
  you type; *Copy* puts it on the clipboard; *Unlink* leaves the label in
  place of the link.
- **A slash menu** under the caret after a `/` typed at the start of a
  line, listing the block types to insert: headings, bulleted, numbered
  and task lists, quote, callout, code block, table, image and divider.
  Typing after the slash narrows the list; Up and Down move the highlight,
  Enter or a click inserts, Escape dismisses the menu for that slash. On a
  line after the block's first the choice starts a block of its own.

## A selected block

Escape, or Backspace against a block that cannot be joined, leaves text
editing with the block selected.

| Key | What it does |
| --- | --- |
| Up, Down | selects the block above or below |
| Shift+Up, Shift+Down | extends the selection over neighbouring blocks |
| Enter | opens the selected block, caret at its end |
| Delete, Backspace | removes the selected blocks |
| Ctrl+C | copies the selected blocks' source to the clipboard |
| Ctrl+Up, Ctrl+Down | moves the selected blocks past their neighbour |
| Ctrl+D | duplicates the selected blocks below themselves |
| Ctrl+Z, Ctrl+Y | undo and redo |
| Escape | clears the selection |

## Tables

A table is edited where it stands and keeps its look: its widths, wrapping
and alignment stay as they render. The cell with the caret is a field; a
click on another cell moves there.

The current cell has two handles, one before its row and one above its
column. A click on a handle opens a menu: insert a row or column beside this
one, move it, delete it, align the column, sort the rows by it, copy the row
or the table as tab-separated text. A right-click on a cell opens both menus
in one. Dragging a handle moves the row or column, and a line shows where it
will land. The **+** at the right edge adds a column, the one below adds a
row.

Sorting is stable and numeric-aware — numbers before text, text without
regard to case, empty cells last either way. The header row stays first
through every operation: nothing is inserted above it and it does not move.

| Key | What it does |
| --- | --- |
| Tab, Shift+Tab | the next or previous cell, wrapping at a row's ends; Tab past the last cell adds a row |
| Enter | the cell below; Enter in the last row adds a row |
| Up, Down | the cell above or below; Up from the header and Down from the last row leave the table for the neighbouring block |
| Left, Right at the text's edges | the previous or next cell, wrapping at a row's ends; past the first or the last cell, the neighbouring block |
| Ctrl+Up, Ctrl+Down | moves the caret's row up or down, below the header |
| Ctrl+Left, Ctrl+Right | moves the caret's column left or right |
| Ctrl+B / I / E / K, Ctrl+Z, Ctrl+Y | as in any block |
| Escape | closes the table and selects it |

Pasting a block of cells copied from a spreadsheet into a cell fills the
cells to the right and below from that position, adding rows and columns as
needed. A pipe typed into a cell is escaped in the source.

What a GFM table cannot carry, the editor does not offer: merged cells, more
than one line in a cell, several header rows, captions, cell colours, column
widths. The alignment a column is given is written into the delimiter row,
where other renderers read it.

## Code, images and callouts

A **fenced code block** opens as a language field over a monospace body; the
fence lines themselves are kept out of reach. Tab in the body inserts a tab.

An **image** opens as its picture over fields for the alt text, the target
and the size, in whichever spelling — the markdown image or the wikilink
embed — the source used.

A **callout** opens as a type menu, a fold switch and a title over its body,
with the `> ` prefixes stripped from the body and put back when it closes.

In each, Escape closes the block and selects it, and Ctrl+Z and Ctrl+Y walk
the document's undo.

## What stays the same

The outline follows the caret from block to block, and clicking a heading
in it opens the block holding it. Find paints its matches in the open
block and opens the block holding the current one. The
formatting buttons and the Insert menu act on the open block, or on the
table's current cell; the replace row goes with the source pane.
