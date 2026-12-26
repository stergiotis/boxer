---
type: explanation
audience: operator
status: draft
title: Browsing lading snapshots
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Browsing lading snapshots

For someone who keeps snapshots of folders in the lading store and needs to
find a file as it was, or see what changed between two snapshots, without
restoring anything. Knows files and folders, and regular expressions for a
search; does not need to know how the store lays them out. The window has not
been tried with such a person yet.

tally reads and never writes. There is no rename, delete or upload in it: a
snapshot is written once and never changes, and what a store knows beside that
is taking another one and letting an old one expire. Every snapshot time in
the window is UTC; the file listing's *modified* column is in local time.

## The window

**Mounts** (left) lists what the store holds snapshots of, by name. Click a
mount to see its files. Below it are that mount's snapshots: click one to stay
on it, or *Always the newest* to move on when another is taken.

**Files** (middle) shows one folder as a list, or the tree below it as an
outline. Double-click or Enter opens a folder, Backspace goes up, the arrows
move, ctrl-click adds to the selection. The filter above the list searches
this folder and everything below it.

A file that is selected shows on the right:

- **Preview** draws it: text with highlighting, Markdown, JSON, images, a
  waveform player for a recording, a hex dump for the rest.
- **Details** has its size, time and permissions, whether its content was
  stored, its BLAKE3 hash with a button that copies it, and the day the
  snapshot expires. *Records about this file* counts what else the store
  knows of it.
- **History** lists every snapshot of the mount that has the file, newest
  first, and whether its content changed since the one before. Click a row to
  see the file as it was then.

Beside Files are the tabs about a whole snapshot:

- **Compare** lists what differs from the snapshot before, or from one you
  choose, of this mount or another. *Only …/* keeps it to the folder you are
  in. Files that differ in nothing but their time are left out until *Also
  time only* is on.
- **Search** finds files by path, type and size, or the lines of text files
  that match a regular expression, in the folder, the snapshot or the newest
  snapshot of every mount. Enter runs it. Sizes can be written `10 KiB` or
  `1.5 GB`; K, M and G count in 1024s.
- **Disk usage** adds up the folder and draws its files by size. Click a row
  or a cell to go further in.
- **Integrity** says which files could not be read when the snapshot was
  taken, and checks the stored data on demand. That check reads the whole
  snapshot.

*View* raises any of these, closes Mounts, and opens a **second pane** under
the files for two places side by side; *Browse both panes together* then moves
the two in step. While it is open, *Open in pane* above the mounts says where
a click goes, and Compare holds the two panes against each other. The
*Location* menu copies the path under which `boxer fs sftp` serves the folder,
or a command that mounts it with rclone.

## Recordings

A recording — `.wav`, `.flac`, `.mp3`, `.opus` and others — previews as a
waveform with a transport: Space or *Play* starts it, clicking the waveform
seeks, dragging pans, scrolling moves along and ctrl+scroll zooms. Playing
needs the whole recording, so it is read out of the store once, up to a limit
the app names when a file is over it; the copy it works from is encrypted or
held in memory that has no name, and it is released when you select something
else. Without an audio device there is no sound; the playhead still moves, and
the reason is under the waveform.

## With the other apps

*Open in play* hands the folder over as a query you can edit, the mount and
snapshot in it as literals. play offers *Open in tally* for the way back when
its query reads a snapshot.

**Results** is there when another app opened this window on a query. It is a
browser like Files, over the files the query returned: the folders come from
the paths in the rows. Where the rows are from more than one snapshot, each
has its own folder. The query runs once, when the window opens, and only if it
is a read.

A window opened by another app may read a store other than the default one,
and says so above the mounts. *Open in play* works from it too.

Snapshots are taken outside the app: `boxer fs snapshot --mount <id> <dir>`,
or `ladingingest.Snapshot` from Go. An app can publish a tree it computed as a
short-lived mount and open this browser on it (`ladingadhoc.Publish`). The
`lading` book in play carries the same questions as SQL for anything this
window does not show.
