---
type: adr
status: accepted
date: 2026-12-13
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0418: A tab's files — a tree in the worker, kept in the browser's storage, behind the file broker the desktop uses

## Context

An app running in a browser tab
([ADR-0263](./0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md),
[ADR-0278](./0278-tab-mode-for-downstream-apps.md)) has no file system. The
module's WASI file and path calls return `ENOSYS`, and no tab service answers
the file broker's subjects, so every **Open…**, **Save as…**, and **Export…**
request times out on the bus. ADR-0278's update of 2026-12-11 deferred file
dialogs in browser tabs.

Four constraints in the tree govern the design:

- **The file broker and picker**
  ([ADR-0026](./0026-app-runtime-and-capability-subjects.md) §SD7; packages
  [`public/keelson/runtime/fsbroker`](../../public/keelson/runtime/fsbroker)
  and
  [`public/keelson/runtime/fsbroker/pickerbridge`](../../public/keelson/runtime/fsbroker/pickerbridge)).
  Apps request a dialog and receive a handle without seeing paths. Both
  packages access files through standard package `os` and compile for `wasip1`.
  File watching falls back to polling where inotify is unavailable
  ([ADR-0077](./0077-keelson-browser-wasm-execution.md) §SD8).
- **Go's `wasip1` file layer** resolves every path against directories
  preopened by the host, enumerated once at startup.
- **Synchronous WASI calls.** Module calls block synchronously, and the worker
  is not cross-origin isolated. Without `SharedArrayBuffer`, a WASI call cannot
  await an asynchronous browser API.
- **Two launch modes.** A tab runs either over HTTP or as a single HTML file
  opened from disk (ADR-0278, update of 2026-12-11), where the page has an
  opaque origin and runs a classic blob worker.

Browser capabilities were probed on 2026-12-13 (headless Chromium 158 and
Firefox 149, both page and classic blob worker, under `file://` and
`http://127.0.0.1`):

| Capability | Chromium, disk | Chromium, served | Firefox, disk | Firefox, served |
| --- | --- | --- | --- | --- |
| IndexedDB, page and worker | works | works | works | works |
| origin-private file system | refused | works | works | works |
| File System Access picker | page only | page only | absent | absent |
| `SharedArrayBuffer` | absent | absent | absent | absent |

IndexedDB preserved records across browser restarts in all four cases. Opened
from disk, **every HTML file shares one database**: a second page in a
different directory read what the first had stored in both browsers.
`navigator.storage.persisted()` returned false in all four cases.

## Design space (QOC)

**Question.** Where do a tab's files live so synchronous WASI calls can reach
them?

**Options.**

- **O1**: an in-memory tree in the worker, loaded from IndexedDB before app
  setup and written back after each change.
- **O2**: origin-private file system synchronous access handles.
- **O3**: host files accessed through the browser's File System Access picker.
- **O4**: ephemeral in-memory files lasting only while the tab is open, moved
  in and out via upload and download controls.

**Criteria.**

- **C1**: works in both Chromium and Firefox, served and from disk.
- **C2**: files persist across tab reloads and browser restarts.
- **C3**: existing app code stays unchanged behind ADR-0026 §SD7 dialogs and
  handles.
- **C4**: supports files larger than memory.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | ++ | −  | −− | ++ |
| C2 | +  | +  | ++ | −− |
| C3 | ++ | +  | −  | ++ |
| C4 | −− | ++ | ++ | −− |

O1 is chosen. O2 is refused from disk in Chromium, and only byte reads/writes
are synchronous (opening, listing, and renaming remain asynchronous, still
requiring an in-memory tree). O3 exists only on Chromium pages and uses
asynchronous handles. O4 is O1 without persistence. O1's trade-off is C4: every
file lives in memory, and each modification rewrites the whole file to storage.

## Decision

A browser tab gets its own virtual file system: an in-memory tree in the worker
served to the Go module as its WASI root. The worker persists that tree in one
IndexedDB database per origin, and apps access it through the desktop file
broker and picker. A page-level script lists files and transfers them between
the tab and the user's machine.

### SD1 — A tree in the worker, served as the root ✓

The WASI shim
([`public/thestack/imzero2/browserhost/web/bridge.mjs`](../../public/thestack/imzero2/browserhost/web/bridge.mjs))
holds the directory tree and answers WASI file and path calls against `/` as
the single preopened directory. The tree has no symlinks, blocks traversal above
`/`, and enforces a 255-byte maximum name length. An unlinked file that remains
open keeps its bytes until closed.

### SD2 — The module asks, before it starts ✓

A module wanting files exports `files_wanted`. Calling
`browserhost.WantFiles` configures that export, and
[`public/thestack/imzero2/browserhost/tabhost`](../../public/thestack/imzero2/browserhost/tabhost)
invokes it when `Services.Files` is enabled.

The worker queries `files_wanted` after module instantiation and before app
setup, loads the IndexedDB tree asynchronously, and then exposes the tree to
WASI. That gap allows asynchronous loading while keeping every subsequent WASI
call synchronous. Modules that do not ask continue receiving `ENOSYS` from file
calls.

### SD3 — Kept in IndexedDB, written after each change ✓

The worker stores one IndexedDB database per origin with one record per path: a
directory entry, or a file's bytes and modification timestamp. Changed paths
flush 250 ms after the last mutation, writing each changed file whole. Storage
size relies on the browser's own quota with no separate artificial cap; failed
writes (such as quota exhaustion) report an error and retry on the next change.
If the browser denies storage, the in-memory tree still runs for the lifetime
of the tab.

Storage scope follows the origin in each launch mode:

- **Served**: all tabs on the same origin share files across apps.
- **From disk**: every HTML file opened from disk in that browser shares the
  same database, including other bundles and unrelated local HTML pages. This
  shared scope is accepted so single-file bundles persist work across reloads,
  and the file manager displays a notice explaining it.

Open tabs notify each other of updated paths over a `BroadcastChannel` and
reload those entries from IndexedDB. Last write wins with no locking or
merging.

### SD4 — Apps reach it through the file broker ✓

When `Services.Files` is enabled, `tabhost` starts `fsbroker` and
`pickerbridge` on the tab's bus and draws the picker above the app each frame.
The picker is rooted at `/`, and app data directories live under
`/.boxer/appdata`. App calls to **Open…** and **Save as…** work identically to
the desktop, and `tabreport` no longer flags `runtime.fs.` subjects as
unanswered. Built natively, the same binary uses desktop defaults over host
files.

Boxer's `imzero2tab` sets `Services.Files`; the public GitHub Pages demo binary
[`public/thestack/cmd/imzero2tabdemo`](../../public/thestack/cmd/imzero2tabdemo)
leaves `Files` disabled so the static showcase stays lean without a file bar.

### SD5 — The page's file manager ✓

[`public/thestack/imzero2/browserhost/web/files.js`](../../public/thestack/imzero2/browserhost/web/files.js)
runs on the host HTML page outside the canvas. It displays a file count in the
status bar and an expandable list offering **Add files…**, **New folder…**, and
per-entry **Download**, **Rename…**, and **Delete** controls. Dropping files or
folders anywhere on the page imports them, prompting before overwriting an
existing file. The manager stays hidden until the worker reports that the
module requested files, and it notes where files live and that the browser may
evict storage.

The viewer page adds one hook: it calls `imzero2OnWorker` with its worker when
defined. The served page loads `files.js` as a script; the single-file bundle
inlines it in its boot script. Pages accepting file drops also prevent a
dropped file from navigating the tab.

The manager stays in the host HTML page because importing requires DOM
drag-and-drop or `<input type="file">` events, and exporting requires browser
downloads, neither of which is available inside the worker or canvas.

### SD6 — Deferred, recorded

- **Persist and app-state services over the virtual tree.** Saved window state
  and `mdedit` autosave remain without backing services in tabs.
- **Persistent storage requests** (`navigator.storage.persist`) and
  single-archive download of all tab files.
- **Files larger than memory** and partial-file writes to storage.
- **Dropped folders on `file://` pages in Chromium**, where the browser blocks
  reading dropped directory entries (the page explains this and accepts
  individual files).
- **Conflict merging** across concurrent writes from multiple tabs.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| [`public/thestack/imzero2/browserhost/tabhost`](../../public/thestack/imzero2/browserhost/tabhost) (`Services`) | added `Files` | `tabreport`; boxer's `imzero2tab` sets it |
| [`public/thestack/imzero2/browserhost`](../../public/thestack/imzero2/browserhost) | added `WantFiles` and wasm export `files_wanted` | worker startup handshake |
| [`public/thestack/imzero2/browserhost/web/bridge.mjs`](../../public/thestack/imzero2/browserhost/web/bridge.mjs) | added `makeTree`, WASI file/path syscalls, `serveFiles`; `random_get` fills more than 65536 bytes | [`public/thestack/imzero2/browserhost/web/treecheck`](../../public/thestack/imzero2/browserhost/web/treecheck) in integration lane |
| [`public/thestack/imzero2/browserhost/web/worker.mjs`](../../public/thestack/imzero2/browserhost/web/worker.mjs) | added IndexedDB store and `files` message protocol | `files.js` |
| [`public/thestack/imzero2/browserhost/web`](../../public/thestack/imzero2/browserhost/web) | added `files.js` and `SingleFilePage`; `Assets` serves a fourth file and references it; `SingleFileBoot` includes the manager | page CSP digests computed from served assets |
| Viewer page | added `imzero2OnWorker` hook | WebSocket carrier embeds the same page without defining the hook |
| ADR-0278 | dated Update resolving the deferred tab file dialog | browser how-to |

## Alternatives

Options O2, O3, and O4 are evaluated in the QOC table. Narrower choices:

- **A host import called by the module to attach the tree.** Synchronous WASI
  imports cannot await IndexedDB loading; querying `files_wanted` before setup
  can. Rejected.
- **An egui window inside the canvas for the file manager.** Listing works in
  egui, but adding local files and triggering downloads require DOM APIs (SD5),
  and single-app tabs fill the canvas. Rejected.
- **A separate IndexedDB database per bundle or app.** Under `file://`, nothing
  prevents another local page from opening the same database name, so separate
  names add isolation illusion without security while breaking cross-app file
  sharing on a served site. Rejected.
- **`localStorage`.** Unavailable in workers, text-only, and limited to a few
  megabytes. Rejected.
- **Expose the tree only to `fsbroker` instead of the WASI root.** Both
  `fsbroker` and `pickerbridge` use standard package `os`; adding a second file
  abstraction across both packages would require a much larger change.
  Rejected.

## Consequences

### Positive

- **Open…**, **Save as…**, and **Export…** work in browser tabs identically to
  the desktop with no app changes; the notebook's **Open file…** opens a
  notebook dropped onto the page.
- File watching works: replacing a file from the page manager reloads it in the
  open app.
- Identical behaviour works from a single HTML file opened from disk with no
  server.

### Negative

- Every file stays in worker memory, and each save rewrites the full file to
  IndexedDB.
- When opened from disk, stored files are readable by any other `file://` page
  in that browser (SD3).
- The browser may evict non-persisted storage; the manager warns the user and
  does not call `navigator.storage.persist`.
- The shim maintains a JavaScript file-system implementation covering only the
  semantics pinned by its tests.
- Tab binaries enabling `Files` link `fsbroker`, `pickerbridge`, and the picker
  widget.

### Neutral

- Modules that do not enable `Files` see unchanged `ENOSYS` file behaviour.
- Concurrent writes to the same path from two tabs resolve as last-write-wins.

## Migration — Tier 1

- **Breaks.** None for existing tab binary callers. `web.Assets` returns four
  files instead of three; servers serving the map as-is automatically expose
  the fourth.
- **Path.** Tab binaries set `Services.Files` to opt in. Binaries leaving it
  unset keep prior behaviour except for suppressing tab navigation on dropped
  files (SD5).
- **Browser host digest.** Unchanged because the viewer page is outside the
  Rust host sources.

## Verification plan — Tier 1

- **Default lane.** Verifies the served page references `files.js`, the
  single-file page omits the external script tag, and worker plus shim still
  bundle cleanly.
- **Integration lane (headless Chromium).**
  [`public/thestack/imzero2/browserhost/web/treecheck`](../../public/thestack/imzero2/browserhost/web/treecheck)
  builds for `wasip1` and runs on `bridge.mjs` over a virtual tree. It checks
  `fstest.TestFS`, large directories, reads, writes, seeks, truncation,
  renames, removals, timestamps, and verifies that a shadow copy updated from
  change notifications matches the final tree. The single-file integration test
  adds a file, reloads the page, and verifies the file remains listed.
- **Manual checks (2026-12-13, Chromium 158 and Firefox 149, served and from
  disk).** Verified dropping a file, opening it via the dialog in `mdedit`,
  editing, saving under a new name, and confirming persistence across reload
  and browser restart. In Chromium, also verified dropped folders, rename,
  delete, download, two-tab sync, editor live reload on page overwrite, quota
  error reporting and recovery, storage-disabled fallback, and notebook **Open
  file…**.
- **Gap.** No automated lane runs Firefox. Storage failure paths, two-tab
  broadcast sync, manager UI controls, app data directories, notebook
  **Export…**, and real pointer drags (as opposed to synthesised drops) are
  unchecked in automated lanes.

## Status

Accepted 2026-12-26. Sub-decisions `SD1`–`SD5` are
implemented across
[`public/thestack/imzero2/browserhost`](../../public/thestack/imzero2/browserhost),
[`public/thestack/imzero2/browserhost/tabhost`](../../public/thestack/imzero2/browserhost/tabhost),
and
[`public/thestack/imzero2/browserhost/web`](../../public/thestack/imzero2/browserhost/web).
Remaining deferrals live in `SD6`.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0263](./0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md): browser tab architecture, worker, and WASI shim.
- [ADR-0278](./0278-tab-mode-for-downstream-apps.md): `tabhost.Services`, single-file mode, and the deferred file dialog.
- [ADR-0026](./0026-app-runtime-and-capability-subjects.md): §SD7, file broker dialogs and handles.
- [ADR-0077](./0077-keelson-browser-wasm-execution.md): §SD8, polling file watch under wasm.
- [ADR-0391](./0391-what-a-tab-link-may-decide.md): same-origin code loading in tabs.
- [How to build and serve browser-tab apps](../howto/imzero2-in-the-browser.md): the Files section.
