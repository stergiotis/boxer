---
type: explanation
audience: end-user
status: draft
title: Editing markdown
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Editing markdown

For someone writing a document in markdown — a note, a README, a report —
who wants to see how it reads while writing it. Knows markdown's basics, or
picks a heading, a list or a table from the Insert menu; needs to know
nothing about where the app keeps its data. The layout has not been tested
with such a writer.

mdedit edits one document at a time: the text you type, pasted in, opened
from a file, or loaded from a snapshot. Everything in the window reads
or writes that one string — the source pane, the preview, the outline, find
and replace, the block editor — so a change made in any of them is the same
change everywhere else. The dialect is Obsidian's: GFM with callouts,
wikilinks, highlights and frontmatter.

The window keeps a draft of its own. What you type is stored as you go and
comes back when the window next opens, whether or not it was ever saved to a
file; the phase chip in the status row reads *modified* while the buffer
differs from the last point it was saved, opened, copied out or restored,
and opens the document's state machine on a click. A document another app
handed over, or one a scene seeded, is kept apart from that draft and stays
unsaved until you save or copy it.

When the stored draft cannot be read, or arrives after the window already
holds text, the window leaves it as it is, says so in the status line, and
does not store what you write there: save that to a file. The next window
tries the stored draft again.

## Modes

The control beside **Save** picks the layout, as does the **View** menu. The
mode is the window's and does not persist.

- **Split** — the source beside the preview, the editing layout. The
  preview reparses as you type and scrolls to the section the caret is in.
- **Source** — the source alone. The outline still works, since it moves the
  caret.
- **Read** — the preview alone. Nothing edits here, so formatting, inserting
  and replacing are greyed; find still counts matches and takes the preview
  to them.
- **Blocks** — the document as a column of rendered blocks, one of which is
  open as text at a time. Its keys and its editors for tables, code,
  images and callouts are on the **Blocks mode and its keys** page.

## The menus and the bar

Every command is in the menus. One that does not apply is greyed, and its
hover says why.

- **File** — *Open*, *Save* and *Save as* go through the system file picker;
  the app never sees your filesystem, only the file you pick, and opening a
  file does not bind it for saving — the first save asks where once. A file
  that is not UTF-8 text is refused, since saving it again would damage it.
  Opening over unsaved changes asks first, in a row under the bar. *Copy the
  document* puts all of it on the clipboard. *Upload to boxer.facts*
  persists the document as rows another app can query; *Send to play* does
  the same and opens the SQL playground on a query that reads it back.
- **Edit** — undo and redo, formatting and heading levels, stepping through
  what find matched, replace, and heading numbers. Undo is the Blocks
  mode's; the source pane has its own, on Ctrl+Z in it.
- **Insert** — a heading, list, quote, callout, code block, table, image or
  divider. It goes below the block the caret is in, never into it, and the
  caret goes where you type next.
- **View** — the mode, and the outline or the files beside the text.

The row under the menus has what a writer uses all the time: **Save**, the
mode, formatting and find. The formatting buttons wrap the selection —
bold, italic, inline code, strikethrough, highlight, link — or insert a
placeholder when nothing is selected, in the source pane, in an open block
and in a table's cell. The same wraps are on the keyboard as Ctrl+B, Ctrl+I,
Ctrl+E and Ctrl+K. A narrow window leaves the buttons to *Edit › Format*.

The row at the bottom says how the document stands: which file it is bound
to or which snapshot it was read from, its phase — clean, modified,
following the file, opening, saving, sending, or changed on disk under
unsaved edits — as a chip that opens the machine behind it, a word count
with a reading estimate over the prose alone, and what the last gesture came
to. When something went wrong it shows the window's problems instead, the
worst one first, and a click lists them all with their causes. A failed
gesture stays on that list until it is dismissed; a fault that a later
attempt clears — the snapshot store out of reach, an autosave that did not
land — goes by itself once the attempt succeeds. The Files view carries a
count of its own problems beside its contents.

The **outline** and the **files** open from the *View* menu as tabs beside the
text, one, both or neither. Drag a tab to put it somewhere else, below the
text for one, or to have both in sight; the cross on it closes it. The lines
between the panes can be dragged too, the one between source and preview
included. A pane that is closed, or gone with a change of mode, comes back as
wide as it was; a tab that was dragged elsewhere comes back beside the text. A
new window starts from the usual layout.

*File › Open in notebook* applies to a sealed notebook, a document that
holds a record. It opens the notebook window on the text
as it stands here, with the snapshot the document was read from, so the
stored results it names are found there. That window is where a
notebook's records are worked on and where it is collected; it hands a
text here with **Edit in mdedit**.

## The source pane

The source is syntax-coloured, with headings, code and emphasis set in their
own faces. Three keys do more than type:

- **Enter** continues a list, quote or callout line's marker on the next
  line and renumbers an ordered item; Enter on an item that is only its
  marker removes the marker and leaves the list. Shift+Enter is always a
  bare newline.
- **Tab** and **Shift+Tab** indent and outdent a list item by one tab, the
  unit Obsidian writes. On any other line Tab inserts a tab.
- **Ctrl+B / I / E / K** apply the formatting buttons' wraps.
- **Ctrl+1 to Ctrl+6** make the caret's line a heading of that level, and
  **Ctrl+0** a paragraph.

A task box in the preview is a button: a click flips it in the source.

## Outline, find and replace

The **outline** lists the headings, nested by level; a section folds away.
Clicking one scrolls the preview to it and takes the caret with it.
*Renumber* writes numeric prefixes into every heading from the outline's own
nesting, and *Clear numbers* takes them out again, both also in the Edit
menu; they rewrite the text
from outside the editor, so the editor's own undo does not describe them.
The column needs a window wide enough to spare it and hides below that.

**Find** takes a regex battery, the query every filter box on the desktop
takes: space-separated, case-insensitive RE2 tokens, coloured in the field
one token at a time. A line matches when every token occurs in it, and each
token's occurrences on such lines are the matches, so one token finds every
occurrence and two narrow to the lines that carry both. A token that is not
a valid regexp matches literally, and a note beside the count says so.
Matches are painted in the source pane; Enter in the query goes to the next
one, Shift+Enter to the previous. The source pane cannot scroll itself to
the caret, so a match far off-screen is selected where you cannot see it,
while the preview does scroll to its section. **Replace** sits behind a
toggle because its buttons rewrite the buffer; the replacement is written
literally, with no group references. It works in Split and Source, where the
text it would rewrite is on screen.

## Files, proposals and the disk

The **files** view browses the lading snapshot store, the place that keeps
copies of folders, read-only. *Refresh* reads the list again, for a snapshot
taken since. The store is set up outside the editor: the environment variable
`CLICKHOUSE_ENDPOINT` names the server when the desktop starts, and
`boxer fs snapshot --mount new --name <name> <dir>` takes a snapshot of a folder;
nothing else in the editor needs it. A
document loaded from a snapshot is bound to no file, and *Save as* gives it
one. For such a document, and one handed over with its snapshot, *File ›
Copy the rclone mount command* copies the command that mounts that snapshot
read-only. The command needs rclone 1.64 or later and a `boxer`
executable on `PATH`; the lading snapshot-store how-to (§6) sets both up and
reads its failure messages.

A snapshot document that is a sealed notebook — markdown that holds stored
records as `sql` fences, and cells over them — is drawn as one in **Read**
mode:
its stored results as tables and panels, read from the blobs beside it in
the snapshot. The other modes show its text. A notebook that is not from a
snapshot has nowhere to read its blobs from, and reads as markdown.

*File › Copy a link to this place* is for a snapshot document too: an
`mdedit://` link to the document at the section the caret is in, in the current mode. Any app
that renders markdown opens such a link in a new mdedit window — the chat,
play, the help center, this one — and so does an agent through the host's
launch. The link's fragment names the place: a heading's slug, `^id` for a
block that ends with an Obsidian block id (`text ^id`), or `L<n>` for a
line; `?mode=read` and the other mode names pick the layout. A block id in
the document is hidden in the preview, as Obsidian hides it, and the Source
pane shows the bytes.

A **proposal** is a change another program suggests for a range of the
document; it appears in a pane along the bottom with the proposed text
rendered. *Accept* replaces the range, and is greyed if the document changed
since the proposal was made; *Reject* drops it; *Copy* takes the text to
the clipboard and leaves the question open.

When the document is opened from a file, the file is watched. A change on
disk while the buffer holds unsaved edits is not loaded, and the phase chip
reads *changed on disk*: save to overwrite the disk's version, or copy
your work out and open to take the disk's. A file deleted or renamed on
disk leaves the buffer untouched, and *Save as* gives it a new home.

The watch belongs to the file the document was opened from. Saving over that
file keeps it. Saving to another file ends it, and the status line says so;
the new file is not watched until it is opened. Saving an unchanged document
over its own file ends it too, because the editor sees file names without
folders and cannot tell that save from a copy. Opening a file or loading a
snapshot forgets where the previous document was saved, so the next *Save*
asks.
