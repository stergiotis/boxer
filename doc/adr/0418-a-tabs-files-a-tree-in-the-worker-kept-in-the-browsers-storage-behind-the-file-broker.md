---
type: adr
status: proposed
date: 2026-12-13
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0418: A tab's files — a tree in the worker, kept in the browser's storage, behind the file broker the desktop uses

## Context

An app in a browser tab ([ADR-0263](./0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md),
[ADR-0278](./0278-tab-mode-for-downstream-apps.md)) has no files. The
module's WASI file and path calls answer `ENOSYS`, no tab service answers
the file broker's subjects, and so every **Open…**, **Save as…** and
**Export…** times out on the bus. ADR-0278's update of 2026-12-11 leaves "a
file dialog for a tab" deferred.

Four things in the tree bear on it:

- **The file broker and its picker** ([ADR-0026](./0026-app-runtime-and-capability-subjects.md)
  §SD7; packages `fsbroker`, `fsbroker/pickerbridge`). An app asks for a
  dialog and gets a handle; it never sees a path. Both packages reach
  files through package `os` and compile for `wasip1`. The broker's file
  watch polls where there is no inotify ([ADR-0077](./0077-keelson-browser-wasm-execution.md) §SD8).
- **Go's `wasip1` file layer** resolves every path against the
  directories the host preopens, which it enumerates once at start.
- **The module's calls are synchronous**, and the worker is not
  cross-origin isolated: there is no `SharedArrayBuffer`, so a call cannot
  wait for an asynchronous browser API to answer.
- **A tab opens two ways**: served, and as one HTML file from disk
  (ADR-0278, update of 2026-12-11), where the page has no origin of its
  own and its worker is a classic worker made from a blob.

What browsers offer was probed on 2026-12-13, headless, in Chromium 158
and Firefox 149, in a page and in a classic blob worker, from `file://`
and from `http://127.0.0.1`:

| | Chromium, disk | Chromium, served | Firefox, disk | Firefox, served |
| --- | --- | --- | --- | --- |
| IndexedDB, page and worker | works | works | works | works |
| the origin-private file system | refused | works | works | works |
| a picker for the machine's own files | page only | page only | absent | absent |
| `SharedArrayBuffer` | absent | absent | absent | absent |

IndexedDB kept its records across a restart of the browser in all four.
Opened from disk, **every HTML file shares one database**: a second page
in another directory read what the first had stored, in both browsers.
`navigator.storage.persisted()` answered false everywhere.

## Design space (QOC)

**Question.** Where do a tab's files live, such that the module's
synchronous calls reach them?

**Options.**

- **O1** — a tree in the worker's memory, loaded from IndexedDB before
  the app starts and written back after each change.
- **O2** — the origin-private file system's synchronous access handles.
- **O3** — the machine's own files, through the browser's file-system
  access picker.
- **O4** — files that live in the page only while it is open: an upload
  control to bring one in, a download to take one out.

**Criteria.**

- **C1** — works in both browsers, served and from disk.
- **C2** — a file is still there when the tab is opened again.
- **C3** — the app's code does not change: the dialogs and handles of
  ADR-0026 §SD7.
- **C4** — a file larger than memory.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | ++ | −  | −− | ++ |
| C2 | +  | +  | ++ | −− |
| C3 | ++ | +  | −  | ++ |
| C4 | −− | ++ | ++ | −− |

O1 is chosen. O2 is refused from disk in Chromium, and only a file's
bytes are synchronous in it: opening, listing and renaming are not, so it
needs a tree in memory for those anyway. O3 exists on Chromium pages
alone, and its handles are asynchronous. O4 is O1 without the storage.
O1's cost is C4: every file is held in memory, and a changed file is
written to storage whole.

## Decision

We will give a tab a file system of its own: a tree in the worker's
memory, served to the Go module as its WASI root, kept in one IndexedDB
database of the page's origin, and reached by apps through the file
broker and picker the desktop runs. A script on the page lists the files
and moves them between the tab and the machine.

### SD1 — A tree in the worker, served as the root

The shim (`bridge.mjs`) holds the tree and answers the WASI file and path
calls from it, with `/` as the one preopened directory. Nothing in it is a
link, nothing lies above the root, and a name is at most 255 bytes. An
open file that is removed keeps its bytes until it is closed.

### SD2 — The module asks, before it starts

A module that wants files exports `files_wanted`; `browserhost.WantFiles`
sets what it answers, and `tabhost` calls it when `Services.Files` is
set. The worker asks after the module's initialisation and before its
setup, loads the tree, and only then serves it. The gap is what lets the
load be asynchronous while every later call is not. A module that does
not ask gets `ENOSYS` from the file calls, as before.

### SD3 — Kept in IndexedDB, written after each change

One database per origin, one record per path: a directory, or a file's
bytes and its date. A changed path is written a quarter of a second after
the tree last changed, the whole file each time. A write that fails (a
full quota) is reported and tried again with the next change. Where the
browser gives no storage the tree still serves, and the files last as
long as the tab.

The origin is the unit, with what that means in each mode:

- **Served**: every tab of the site shares the files, whichever app it
  shows.
- **From disk**: every HTML file opened from disk in that browser shares
  them, a tab of some other bundle included, and any other page opened
  from disk can read them. The page says so where it lists the files.

Tabs that are open together tell each other which paths they stored, over
a `BroadcastChannel`, and read those from the database. The last writer
of a path wins; nothing is merged and nothing is locked.

### SD4 — Apps reach it through the file broker

With `Services.Files`, `tabhost` starts `fsbroker` and its picker bridge
over the tab's bus and draws the picker each frame above the app. The
picker is rooted at `/`; the apps' data areas are below `/.boxer/appdata`.
An app's **Open…** and **Save as…** are the calls they are on the desktop,
and `tabreport` no longer lists the `runtime.fs.` subjects as unanswered.
Built natively, the same binary serves the machine's files with the
desktop's defaults.

### SD5 — The page's file manager

`web/files.js` is a script on the page, outside the canvas: a count in the
status line, and a list with **Add files…**, **New folder…**, and
**Download**, **Rename…**, **Delete** per entry. Files and folders dropped
anywhere on the page are added, after a question when one would replace a
file that is there. It shows nothing until the worker reports that the
module asked for files, and it states where the files are kept and that
the browser may clear them.

The viewer page gains one line: it calls `imzero2OnWorker` with its
worker if a script defined that. The served page names the script; the
single file carries it in its boot script. A page that takes file drags
also stops a dropped file from replacing the tab, which it did before.

It is HTML because bringing a file in needs the page's drop and file
input events and taking one out needs a download, neither of which the
worker or the canvas has.

### SD6 — Deferred, recorded

- **The persist and app-state services over the tree.** A window's kept
  state and mdedit's autosave still have no service in a tab.
- **Asking the browser to keep the storage** (`navigator.storage.persist`),
  and a single archive of all files to download.
- **Files larger than memory**, and writing less than a whole file on a
  change.
- **A dropped folder on a page opened from disk in Chromium**, whose
  entries the browser does not let the page read; the page says so and
  takes the files themselves.
- **The clipboard broker** in a tab.
- **Merging** what two tabs change at once.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `tabhost.Services` | added: `Files` | `tabreport`; boxer's `imzero2tab` sets it |
| `browserhost` | added: `WantFiles`, the wasm export `files_wanted` | the worker's handshake |
| `web` (`bridge.mjs`) | added: `makeTree`, the WASI file and path calls, `serveFiles`; `random_get` fills more than 65536 bytes | `web/treecheck`, run by the integration lane |
| `web` (`worker.mjs`) | added: the IndexedDB store and the `files` messages | `files.js` |
| `web` | added: `files.js`, `SingleFilePage`; `Assets` hands out a fourth file and a page that names it; `SingleFileBoot` carries the manager | the page's policy digests, computed from what is served |
| viewer page | added: the `imzero2OnWorker` hook | the WebSocket carrier embeds the same page and defines no hook |
| ADR-0278 | dated Update: the file dialog it deferred | the browser how-to |

## Alternatives

O2, O3 and O4 are weighed in the QOC. Narrower choices:

- **A host import the module calls to attach the tree.** A call cannot
  wait for IndexedDB to load; the export asked before setup can.
- **The manager as an app window in egui.** Listing could be; adding and
  downloading cannot (SD5), and it would be absent from a tab whose one
  app fills the canvas.
- **A database per bundle or per app.** From disk nothing distinguishes
  two bundles but a name either can claim, so it would separate without
  protecting. Sharing across a site's tabs is also what makes a file
  saved in one app open in another.
- **`localStorage`.** Absent in workers, text only, and a few megabytes.
- **Serving the tree only to the broker**, not as the module's root. The
  broker and picker use package `os`; a second file interface for them
  would be the larger change.

## Consequences

### Positive

- **Open…**, **Save as…** and **Export…** work in a tab as on the desktop,
  with no change to an app; the notebook's **File…** opens a notebook
  dropped on the page.
- A file opened in an app is watched: replaced from the page, it reloads.
- The same from one HTML file on disk, with no server and no switch.

### Negative

- Every file is in memory, and a changed one is copied to storage whole.
- From disk the files are readable by any page opened from disk in that
  browser (SD3).
- The browser may clear the storage; the page says so, and nothing asks
  it not to.
- The tree is a second file system implementation, in JavaScript, with
  the semantics its tests pin and no more.
- A tab binary that sets `Files` links the broker, the picker bridge and
  the picker widget.

### Neutral

- A module that does not ask sees no change in the file calls.
- Two tabs that write one path: the later write stands.

## Migration — Tier 1

- **Breaks.** Nothing an existing tab binary calls. `web.Assets` returns
  four files where it returned three; a server that hands out the map as
  it is serves the fourth.
- **Path.** A tab binary sets `Services.Files` to serve files; without it
  the binary behaves as before, apart from the dropped-file change of SD5.
- The viewer page changes, and the browser host's digest does not: the
  page is not among the host's sources.

## Verification plan — Tier 1

- **Default lane.** The served page names the manager and the single-file
  page does not; the worker and shim still join into one script.
- **Integration lane, in headless Chromium.** `web/treecheck` is a Go
  test package built for `wasip1` and run on the shim over a tree: the
  standard library's `fstest.TestFS`, long directories, reads, writes,
  seeks, truncation, renames, removals, dates, and a copy kept from the
  tree's change announcements that has to equal the tree at the end. The
  single-file test gives the page a file, opens the page again and finds
  the file listed.
- **By hand, 2026-12-13**, Chromium 158 and Firefox 149, served and from
  disk: a dropped file listed, opened through the dialog in mdedit,
  edited, saved under a new name, present after a reload and after a
  restart of the browser. In Chromium also: a dropped folder, rename,
  delete and download from the manager, two tabs that see each other's
  files, a file replaced from the page reloading in the editor, a full
  quota reported and recovered from, a worker with no storage, and the
  notebook's **File…**.
- **Gap.** No lane runs Firefox. The store's failure paths, the two-tab
  channel and the manager's actions are checked by hand only. The app
  data areas and the notebook's **Export…** were not exercised in a tab,
  and neither was a real pointer drag, only a synthesised drop.

## Open questions

- **Q1 — Whether sharing from disk is acceptable as stated** (SD3), or a
  tab opened from disk should keep nothing until asked.
- **Q2 — Whether the list belongs in the page or in a host window**, once
  a tab has a launcher of its own.
- **Q3 — A bound on what a tab keeps**, which today is the browser's
  quota.
- **Q4 — Whether `Files` should be on in the demo binary**, whose pages
  are public.

## Status

Proposed — awaiting review by the code owner.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0263](./0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md) — the tab, its worker and the shim.
- [ADR-0278](./0278-tab-mode-for-downstream-apps.md) — `tabhost.Services`, the single file, and the deferral this takes up.
- [ADR-0026](./0026-app-runtime-and-capability-subjects.md) — §SD7, the file broker's dialogs and handles.
- [ADR-0077](./0077-keelson-browser-wasm-execution.md) — §SD8, a file watch that polls under wasm.
- [ADR-0391](./0391-what-a-tab-link-may-decide.md) — a tab loads code from its own origin only.
- [How to build and serve browser-tab apps](../howto/imzero2-in-the-browser.md) — the Files section.
