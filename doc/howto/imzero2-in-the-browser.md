---
type: how-to
audience: engineer with a specific task
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to run an imzero2 app in a browser tab

Build the two wasm modules and the page around them into one directory,
serve it, and open an app in a tab. This covers the shape
[ADR-0263](../adr/0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md)
decided — both modules in one Web Worker, the mesh posted to the existing
viewer page — and what the tab does and does not have. It does not cover
serving a tab to other people: there is no auth, no session, and the dev
server here is a dev server.

## When to use this recipe

You want to see a keelson app run with no native process behind it: in a
browser, from a static directory, with ClickHouse reached through the
page's origin. The measurement side of the same shape — how much a frame
costs under wasm, and why — is the
[keelson-wasm-frame-cost](../trials/keelson-wasm-frame-cost/README.md)
trial, not this page.

## Prerequisites

- The Go toolchain go.mod names, and a Rust toolchain at least the
  `rust-version` in [rust/imzero2/Cargo.toml](../../rust/imzero2/Cargo.toml)
  with the `wasm32-unknown-unknown` target installed.
- A ClickHouse HTTP endpoint reachable from the machine that serves the
  page (default `http://127.0.0.1:8123/`), if the app queries.
- A browser with WebGL 2. Headless captures with Chromium need
  `--enable-unsafe-swiftshader` for it.

## Steps

1. **Build the bundle.** The script runs the tab binary's `bundle`
   subcommand, which builds the Go tab host as a wasip1 reactor
   (`public/thestack/cmd/imzero2tab`) and the Rust browser host as a wasm32
   cdylib (`rust/imzero2/browser`), and writes the fonts, the worker, the
   WASI shim and the viewer page beside them. Fonts are the ones the host
   finds through fontconfig (`imzero2 fonts` prints them) plus boxer's icon
   font; set `MAIN_FONT` and friends to pin faces, or pass `--fonts <dir>` to
   `bundle`. A slot with no file is left to egui's
   default face, and the widths the Go side works out for text in that face
   are then estimates
   ([ADR-0419](../adr/0419-text-measured-on-the-go-side-shaped-with-the-hosts-font-files-in-the-canvas-vocabulary.md),
   proposed). Inside boxer the Rust host is built from source, which
   needs cargo and the `wasm32-unknown-unknown` target; `bundle --host
   <file>` takes a prebuilt one instead. From a module that depends on boxer,
   `bundle` fetches the host published for its pin by the digest in
   `browserhost.sum` (`--hostFrom` chooses; `BOXER_TAB_HOST_URL` points at a
   mirror).

   After changing the browser host's sources or regenerating the bindings,
   refresh the recorded digest, or the `tab-host` workflow and a tabhost test
   fail:

   ```bash
   go run ./public/thestack/cmd/imzero2tab hostdigest --write
   ```

   ```bash
   scripts/dev/build_tab_bundle.sh /tmp/tab
   ```

   The worker refuses a Go module and a browser host generated from
   different versions of the bindings, and says so in the page's status
   line; rebuild both from one tree.

2. **Serve it.** The same binary, built natively, serves the directory and
   proxies `/ch/` to ClickHouse, so the data plane stays same-origin;
   `--chURL` points it elsewhere and `--listen` moves it. It is a
   development server: no auth, no TLS. `--listen` defaults to a loopback
   address; `--listen :8765` binds every interface, which hands the `/ch/`
   proxy to anyone who reaches the port, so that form belongs behind a
   reverse proxy that authenticates. It sends a
   Content-Security-Policy and `nosniff` on every response. The page, worker and shim are
   embedded in the binary and served from there when the directory lacks
   them; a file in the directory wins, which is how a harness brings its
   own page.

   ```bash
   go run ./public/thestack/cmd/imzero2tab serve --dir /tmp/tab --listen 127.0.0.1:8765
   ```

3. **Open an app.** The page's `?worker=` parameter names the worker module
   and, inside it, the app and its environment. The inner query string is
   URL-encoded once.

   ```
   http://127.0.0.1:8765/index.html?worker=worker.mjs%3Fapp%3Dgithub.com%252Fstergiotis%252Fboxer%252Fapps%252Fplay
   ```

   The worker's parameters: `app=<id>` (a registered app the tab binary
   links in: play, mdedit, taskdemo, fibscope and the committed SQL applets,
   each under `github.com/stergiotis/boxer/apps/sqlapplet/<slug>`), `env=NAME=value`
   (repeatable; `CLICKHOUSE_ENDPOINT` defaults to the page's `/ch/`),
   `stage=WxH` for the initial viewport,
   `<slot>Font=<url>` for a font, `cadence=continuous` to tick at `fps`
   instead of on demand, and `log=1` to forward the module's stderr to the
   server's output. play's own seed variables (`BOXER_PLAY_SQL`,
   `BOXER_PLAY_AUTORUN`, the `BOXER_PLAY_FOCUS_*` family,
   [doc/env-vars.md](../env-vars.md)) go through `env=`.

   A link is something anyone can write, so it decides only what the tab
   shows ([ADR-0391](../adr/0391-what-a-tab-link-may-decide.md)). The
   modules and fonts it names must be on the page's origin. The module keeps
   only the `env=` names on the list in `tabhost` (display, theme, layout,
   focus and seed variables), and logs and drops the rest — a write switch
   such as `BOXER_PLAY_ALLOW_WRITES` or a credential never takes effect from a
   link. `CLICKHOUSE_ENDPOINT` is kept when its host is under `.invalid` (the
   in-process endpoint) or it is on the page's origin. `BOXER_PLAY_AUTORUN`
   is kept only when the seeded SQL is a read. A tab binary admits further
   names of its own through `tabhost.Options.LinkEnv`.

   A remote server works the same way: `--chURL` points `/ch/` at it and
   `env=CLICKHOUSE_USER=<user>` names the user. Checked on 2026-10-03 against
   ClickHouse's public ADS-B instance (`--chURL` its HTTPS endpoint,
   `env=CLICKHOUSE_USER=website`): play ran in the tab, learned that the user
   is read-only ([ADR-0181](../adr/0181-leeway-dql-authoring-surface.md)
   Update 2026-10-01) and drew the Map's world raster. That endpoint refused a
   connection now and then; a refused run shows its error in the pane and the
   last good raster stays.

4. **Or open an applet document the server holds.** Put the document — the
   [ADR-0132](../adr/0132-sqlapplet-sql-defined-applets.md) shape, its base
   name the slug — anywhere the page's server serves, for `serve` inside the
   bundle directory, and name its path with `env=`, relative to the page or
   absolute on its origin:

   ```
   http://127.0.0.1:8765/index.html?worker=worker.mjs%3Fenv%3DBOXER_SQLAPPLET_TAB_DOC%253Dapplets%252Fmy-applet.md
   ```

   The tab fetches it at start and mounts it in place of `app=`. A path that
   leaves the page's origin, a document whose buffer is not read-class, and
   one whose slug a committed applet holds are refused, and the reason is
   drawn in the tab
   ([ADR-0299](../adr/0299-sql-applets-a-tab-loads-from-its-origin.md)). An `endpoint: introspection` applet and one that declares
   `datasets:` do not run in a tab. A document whose rows are literals —
   `boxer code analysis sccapplet` writes one — runs with no database when
   `CLICKHOUSE_ENDPOINT` names the in-process endpoint,
   `http://keelson.invalid/query`.

5. **Or write the bundle as one file that opens from disk.** A bundle
   directory opened by a `file:` URL does not start: a browser lets such a
   page neither run a worker from a file nor fetch the modules. `singlefile`
   packs the directory into one HTML document that does, with no server and
   no browser switch
   ([ADR-0278](../adr/0278-tab-mode-for-downstream-apps.md) Update
   2026-12-11):

   ```bash
   go run ./public/thestack/cmd/imzero2tab singlefile --dir /tmp/tab --out /tmp/tab.html \
     --query 'app=github.com%2Fstergiotis%2Fboxer%2Fapps%2Fplay'
   ```

   Every file of the directory is carried, and the tab reads it as a served
   tab reads a file beside its page: an applet document put under
   `applets/` opens with `env=BOXER_SQLAPPLET_TAB_DOC=applets/<name>.md` as
   in step 4. Remove from the directory what the file should not hold; the
   fonts are most of what can go.

   `--query` is the worker's query for a link that names none, which is what
   a double-click is; a link's `?worker=` parameter replaces it, in the
   served page's form. The file has no server behind it, so there is no
   `/ch/` proxy: the app's default endpoint is reached directly, which needs
   a ClickHouse that answers cross-origin requests, or
   `env=CLICKHOUSE_ENDPOINT=http://keelson.invalid/query` for none at all.
   Checked in Chromium and Firefox; not in Safari.

6. **Carry a notebook with its stored results.** A tab has no file dialog,
   so a notebook is opened from a file of the bundle: one **Export…**
   wrote, or `boxer fs dump` wrote from a notebook's folder. Put it in the
   bundle directory and name it in the link:

   ```bash
   mkdir -p /tmp/tab/notebooks && cp report.lading.arrow /tmp/tab/notebooks/
   go run ./public/thestack/cmd/imzero2tab singlefile --dir /tmp/tab --out /tmp/report.html \
     --query 'app=github.com%2Fstergiotis%2Fboxer%2Fapps%2Fnotebook&env=BOXER_NOTEBOOK_TAB_FILE%3Dnotebooks%2Freport.lading.arrow'
   ```

   `/tmp/report.html` then opens the notebook from disk with what it
   stores, and reaches no server; **Run** needs a ClickHouse, as in
   step 5. The same link opens it from a served bundle. The binary has to
   link the notebook app, call `notebook.LoadTabFile` in its prepare step,
   and admit the variable from a link (`tabhost.Options.LinkEnv`), as
   boxer's `imzero2tab` and `imzero2tabdemo` do.

## Verification

The page's status line reads `connected — WxH @ppp P — N frames painted
(mesh lane)` and `cadence: reactive`; the frame count grows while
something animates and stops when nothing does. With play open, a query
returns rows into the Table pane; with `log=1` in the worker's query the
module's own log lines appear in the server's output. `P` is the page's devicePixelRatio, which reaches egui's pixels per point.
A headless capture follows the same URL; `CDP_SCALE=2` emulates a 2× display
and `CDP_AFTER_CLICK_MS` lengthens the wait after the optional click:

```bash
node doc/trials/keelson-wasm-frame-cost/harness/cdp_shot.mjs \
  chromium --enable-unsafe-swiftshader -- "<url>" out.png 10000 1140x780
```

## Size

The Go module is the size of the graph it links, and Go's wasm code is
bulky. Measured on 2026-09-27 with symbols stripped (which is worth about
five percent):

| apps linked | module | brotli |
| --- | --- | --- |
| fibscope | 46 MB | 6.7 MB |
| + taskdemo | 47 MB | 6.8 MB |
| + mdedit | 63 MB | 8.4 MB |
| + play | 98 MB | 14 MB |

The Rust host is 8.5 MB (2.3 MB brotli). V8 compiles the 98 MB module in
about 0.35 s on a handheld (its baseline tier; optimisation follows in the
background) and caches the result; ADR-0077 accepts bundle size for the
LAN-served tier it targets. The lever for a smaller
tab is which apps a build links; a tab for one app should link that app.

## Sound

A tab binary that sets `tabhost.Services.AudioOut` serves `runtime.audio.out.open`
([ADR-0372](../adr/0372-audio-output-for-the-browser-hosts-a-host-provided-sink-and-a-side-lane.md)):
an app that asks for an output plays through the page around the worker.
boxer's `imzero2tab` and the demo binary set it. The browser keeps a
page silent until the person clicks or presses a key in it; until then the
app says so and its playhead moves anyway. A recording is read inside the
worker's export, so it has to be in memory, and nothing in a tab decodes
through ffmpeg. The app's side is
[app-audio-output](app-audio-output.md).

## Files

A tab binary that sets `tabhost.Services.Files` serves the file broker's
subjects ([ADR-0418](../adr/0418-a-tabs-files-a-tree-in-the-worker-kept-in-the-browsers-storage-behind-the-file-broker.md)
(proposed)): an app's **Open…** and **Save as…** raise the dialog they
raise on the desktop, over files the tab holds itself. boxer's
`imzero2tab` sets it; the page's status line then ends in `Files (N)`.

- **Bringing a file in.** Drop it anywhere on the page, or use **Add
  files…** in the list the `Files (N)` link opens. A dropped folder comes
  with what it holds, except on a page opened from disk in Chromium, which
  may not read a dropped folder: drop the files themselves.
- **Taking one out.** **Download** in the same list. A file an app saved
  appears there.
- **Where they are.** In the worker's memory, and in the browser's
  IndexedDB for the page's origin. Served, every tab of the site shares
  them. Opened from disk, every HTML file opened from disk in that browser
  shares them and any such page can read them, so a single-file tab is not
  the place for a file that should stay private from other local pages.
- **How long they last.** Until the browser clears the site's storage,
  which it may do under pressure and does when a person clears site data.
  The list says when a file could not be saved or the browser gave no
  storage.
- **Size.** Every file is in memory and is written to storage whole after
  a change; this suits documents, not large data.

The tree is the module's file system root, so Go code in the tab that
calls package `os` reads and writes the same files. A module that does not
set `Files` has no file system, as before.

## Clipboard

Selecting text in the canvas and pressing Ctrl+C, and pasting with Ctrl+V,
work in any tab. An app's own copy, a **Copy** button, is a request to the
clipboard broker, which a tab binary serves by setting
`tabhost.Services.Clipboard`
([ADR-0278](../adr/0278-tab-mode-for-downstream-apps.md), update of
2026-12-13); boxer's `imzero2tab` and the demo binary set it. Without it
the request gets the bus's timeout.

The browser decides whether a page may write to the clipboard:

- Right after a click or a key press in the page it may, which covers a
  Copy button. A copy an app makes later, such as at the end of a long
  run, waits; the page shows *Copy waiting: click or press a key in this
  page to finish it*, and the next click or key press writes it.
- A page served over plain http from another machine is not a secure
  context and has no clipboard API. The page then uses the document's copy
  command, which works under the same condition.

Only text is copied, and an app cannot read the clipboard: a paste is the
person's.

## What the tab does not have

- **Most runtime services.** Beside the app's own bus client only what
  `tabhost.Services` names exists; a request to persist, appstate or
  adhocdata gets the bus's timeout, and so does one to fsbroker or the
  clipboard broker unless the binary serves them (see [Files](#files) and
  [Clipboard](#clipboard)). An app that needs one of them at mount does
  not mount.
- **The HTTP egress service** (ADR-0262). Map basemap tiles are fetched by
  the tab itself instead, straight from the tile server (OpenStreetMap
  unless `BOXER_MAP_TILE_URL` names another), and the map panes start with
  the basemap on — so a tab with a map reaches that server from every
  viewer's browser (ADR-0262 Update 2026-10-03).
- **Live query progress.** The transport that reads ClickHouse's progress
  headers as they stream speaks HTTP over a raw socket; under wasm the
  stock client is used and a run reports when it completes.
- **A non-blocking request on the render goroutine.** Requests from query
  lanes, tile loaders and other goroutines go out asynchronously and the tab
  keeps painting; one made on the goroutine running `setup` or a frame is
  performed synchronously and stops the tab until it returns (ADR-0263
  Update 2026-10-03).
- **Sealed files and layered graph layouts**, which need `O_TMPFILE` and an
  embedded Graphviz runtime respectively; both fall back as their callers
  expect.
- **Any isolation credit.** A tab is a demo and per-user tier
  ([ADR-0087](../adr/0087-imzero2-client-compositor-compartmentalization.md)
  SD1), not an answer to the hostile-guest design.

## Related

- [ADR-0263](../adr/0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md) — the decision and its surfaces.
- [ADR-0077](../adr/0077-keelson-browser-wasm-execution.md) — the two-module plan this is a phase of.
- [keelson-wasm-frame-cost](../trials/keelson-wasm-frame-cost/README.md) — the measurements; quote figures from its §0.
