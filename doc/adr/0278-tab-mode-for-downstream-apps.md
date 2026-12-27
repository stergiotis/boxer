---
type: adr
status: accepted
date: 2026-10-04
reviewed-by: "p@stergiotis"
reviewed-date: 2026-10-04
---

# ADR-0278: Tab mode as a library feature — `tabhost`, embedded assets, a content-addressed browser host

## Context

[ADR-0263](./0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md)
runs a keelson app in a browser tab: a wasip1 Go module and the Rust browser
host share one Web Worker, and the viewer page paints the mesh. It works for
boxer's own apps, but only boxer can build it. A repository that consumes boxer
as a library and wants its apps in a tab has to copy, and then keep in step:

- the tab binary, `cmd/imzero2tab` — a `package main` whose app list is boxer's
  and whose body (transport swap, mount, reactor hand-off, `serve`) is the part
  every tab needs;
- `scripts/dev/build_tab_bundle.sh`, which addresses boxer's own tree for the Go
  package, the Rust crate, the page and the worker;
- a Rust toolchain with the `wasm32-unknown-unknown` target, to build the
  browser host from `rust/imzero2`;
- the page, worker and bridge files, which the script copies off disk.

Two of these are not merely inconvenient. The Rust host must match the Go
module's FFFI2 opcode table exactly: when a fetcher was added to the IDL the
table shifted, and a bundle whose Rust half predated the change drew the wrong
widgets without any error. And the build flags a shipped binary depends on
already live in two files so that no two scripts can disagree
([ADR-0215](./0215-retire-mimalloc-reproducible-builds.md)); a copied bundle
script would be a third.

The native host had the same problem and solved it as a library:
[ADR-0211](./0211-hostboot-runtime-bootstrap.md)'s `hostboot` boots the runtime
for any registry, and [ADR-0179](./0179-downstream-consumption-gate-and-skeleton.md)
keeps the files a consumer must copy reconciled. This ADR applies the same
treatment to the tab.

## Design space (QOC)

**Question.** How does a consumer obtain the Rust browser host that matches the
boxer version it pins?

**Options.**

- **O1** — **Commit the `.wasm` and embed it.** The artifact (about 8 MB, 2.6 MB
  compressed) lives in the tree and reaches the consumer with the module pin.
- **O2** — **Build from the module's source.** The consumer's build runs cargo
  on the `rust/imzero2` sources the module download already contains.
- **O3** — **Content-addressed artifact, digest in the tree.** The tree carries
  the SHA-256 of the reproducible build of the browser host; CI publishes the
  artifact under that digest; the bundler fetches it by digest and checks it,
  and builds from source (O2) when it cannot. (chosen)

**Criteria.**

- **C1** — No Rust toolchain needed by a consumer.
- **C2** — Repository size and history stay unaffected by IDL churn.
- **C3** — Works offline once fetched, and on a consumer that pins a commit
  rather than a tag.
- **C4** — A mismatch between the Go and Rust halves cannot pass silently.

| | C1 | C2 | C3 | C4 |
|---|---|---|---|---|
| O1 | + | − (8 MB per IDL or Rust change) | + | + |
| O2 | − | + | + | + |
| O3 | + (fallback to O2 needs it) | + | ± (first fetch needs network; cached by digest after) | + |

O3 trades one network fetch for keeping binaries out of history. It depends on
the browser host building byte-identically on CI and on a developer machine,
which ADR-0215 set out to make true; the verification plan below is what keeps
it true. Keying by digest rather than by tag is what makes C3 hold for a
commit pin: boxer is consumed by pseudo-version far more often than by release.

## Decision

### SD1 — `tabhost`: the tab binary's body as a library

A package `browserhost/tabhost` holds what `cmd/imzero2tab` does today: the
urfave/cli app with logging and version wiring, the host transport install,
`browserhost.Mount` of the selected app, the reactor hand-off under wasip1, the
native pipe loop, and the `serve` and `bundle` subcommands (SD4). A tab binary
is a `package main` of blank imports — the apps it may open — a package-level
`tabhost.New(options, cliApp)`, and a `main` that calls the result's `Main`.
boxer's `cmd/imzero2tab` is such a binary.

The root cli.Command is the binary's own: its name and version are the binary's, and
the entry-point standard (urfave/cli, `logging.Apply`, `vcs.BuildVersionInfo`)
is checked in the main package, so that is where they stay; `New` adds the
flags, the action and the subcommands. `New` runs at package initialisation
because a c-shared wasip1 module runs inits but never `main`; it registers the
reactor's setup there (`browserhost.SetMain`), so a consumer writes no
build-tagged file.

### SD2 — Tab services are opt-in, as in `hostboot`

The options carry a `Services` struct of booleans with the same meaning as
ADR-0211 §SD2: the zero value is the bus and the mounted app, nothing else, and
each true field adds one in-tab service. The struct starts empty of fields;
services are added to it one per later decision (persist on browser storage,
the LLM service behind a `serve`-side proxy that holds the key), so every
consumer gains each one by setting a field and none re-implements it.

### SD3 — The page, worker and bridge are embedded

`browserhost/web` embeds the viewer page, `worker.mjs` and `bridge.mjs` with
`go:embed`. `serve` and `bundle` take them from the binary, so a page can no
longer be paired with a worker from another boxer version. `serve` prefers a
file of the same name in the bundle directory, which keeps a measurement
harness that brings its own page working; a bundle written by `bundle` carries
none, so the embedded ones are what it serves.

The viewer page stays where it is: it is the Rust carrier's page too, compiled
in with `include_str!`. `go:embed` reads only files beside the embedding
package, so a one-file Go package sits next to the page and embeds it. Moving
the page into the Go tree instead would have pointed the carrier's
`include_str!` across trees and changed its path in ten documents.

### SD4 — `bundle` replaces the shell script

`tabhost`'s `bundle` subcommand builds a servable directory from any module:

- it builds a main package of the calling module — by default the binary's own,
  read from its build information — for wasip1 as a c-shared reactor;
- the build flags are the ones `scripts/dev/go-build-env.sh` sets for every
  shipped binary. The shell file stays their source for shell builds, the Go
  side holds them as values, and a test fails when the two differ; the tags
  and the toolchain pin are read from the module being built, not from boxer;
- it runs `wasm-opt` when asked to (`--wasmOpt`), not merely because it is
  installed — see the 2026-10-04 demo Update;
- it obtains the browser host per SD5;
- it writes the fonts, from a flag naming a directory or from boxer's font
  resolver, run from boxer's module directory;
- it writes the page, worker and shim only when asked, for a bundle served by
  something other than the tab binary; `serve` has them embedded (SD3).

`scripts/dev/build_tab_bundle.sh` becomes one invocation of it, asking for the
assets so that its output stays servable by any static host.

### SD5 — The browser host is content-addressed

`tabhost/browserhost.sum` records the SHA-256 of the browser host that
`build_rust_browser.sh` builds from the same tree under the pinned toolchain
and `rust-repro-env.sh`, and the IDL fingerprint (SD6) it was generated for.
`tabhost` embeds the file. A test fails when the bindings' fingerprint differs
from the recorded one, which catches the common way the file goes stale — a
regeneration — without building Rust; `hostdigest --write` refreshes it.

The `tab-host` workflow builds the host on every push to `main` that touches
its inputs, fails when the digest differs from the recorded one, and publishes
the file on GitHub Pages as `tabhost/<sha256>.wasm` with `tabhost/index.txt`
listing every published digest. Nothing published is removed, since a consumer
pinned to an older commit needs an older digest: each deployment is assembled
from everything the live site lists plus the new file, and a run that cannot
read back the whole of it fails instead of deploying a smaller site. When this was
built, one commit gave the same digest from two checkouts on one machine and
from the workflow's runner; the workflow's first run failed on a digest
recorded before a Rust change from another session landed, which is the check
working as meant, and AGENTS.md now carries the refresh rule.

`bundle` obtains the host per `--hostFrom`: `auto`, the default, builds from
source when the module being bundled is boxer itself — a developer changing the
host wants that build, not the published one — and otherwise fetches it by the
recorded digest, from a cache keyed by digest or from `BOXER_TAB_HOST_URL`
(the Pages site unless set; a mirror for an offline build), building from
source when the fetch fails; `fetch` and `source` force one way. A fetched host
that does not match the digest is refused. A host built from source that
differs from it is used and reported: the tree may be ahead of its recorded
digest, and SD6 still refuses a host for another IDL. `--host` names a file to
use as given.

### SD6 — The two halves prove they match

The FFFI2 code generator digests the IR it generates from — the top-level nodes
in opcode order, each factory's methods in method-id order, and the names and
types of everything that crosses the wire — into a 64-bit fingerprint
(`ir.Fingerprint`), and writes it into both halves' generated enums. The Go
module exports it from the reactor and the Rust host from its C ABI. The
worker compares the two before `setup` and refuses to start on a mismatch,
naming both values; a pair in which only one module has the export is a mixed
pair and refused too, while two modules that both predate it are let through.
This holds for a bundle assembled by hand.

A fingerprint rather than a hash of the generated files: the two halves'
generated code differs by language, and a reordering or a changed reply shape
must change the value while a change to a code template, which alters what a
call does but not what crosses, need not.

### SD7 — A consumer can see what its apps get in a tab

Two checks, both run by the gate's `tab` step for each package named with
`--tab-pkg` (a repository without a tab binary gets a skip):

- **compile gate** — the tab binary builds for wasip1 as `bundle` builds it,
  which compiles exactly the apps it links, those it reaches transitively
  included; a failure names the packages the compiler reported, most often a
  dependency of one app rather than the app;
- **tab report** — for each linked app, the bus subjects its manifest declares
  that the tab's configured services do not serve, with the manifest's reason.
  Apps register at initialisation, so only the binary knows what it links: it
  carries a `tabreport` subcommand and the step runs it. A subject the tab
  makes unnecessary rather than serves — the basemap fetching its own tiles —
  is listed as answered in the tab. The report is information, not a failure:
  an app may degrade by design.

Adding the step changes the gate's published step list (ADR-0179); it skips
unless configured, so a consumer without a tab sees one more `skip` line.

### SD8 — Adoption is documented, not generated

`doc/howto/adopting-boxer-downstream.md` gains a tab section: the
`package main`, the `bundle` and `serve` commands, and the services. `gov
skeleton` emits nothing new: the entry point is code the consumer owns, and the
commands come with the module pin.

### Milestones

- **M1 — `tabhost` and embedded assets.** ✓ SD1, SD3; `cmd/imzero2tab` on them;
  no behaviour change.
- **M2 — `bundle` and the opcode handshake.** ✓ SD4 with a source build of the
  host, SD6; the shell script reduced to a call.
- **M3 — The content-addressed host.** ✓ SD5: digest file, CI workflow, fetch
  and cache.
- **M4 — Gates.** ✓ SD7.
- **M5 — Adoption text.** ✓ SD8, verified against a consumer repository.

## Surfaces — Tier 1

- `public/thestack/imzero2/browserhost` — gains `tabhost` and the embedded
  `web` assets; `Serve` reads assets from the embed.
- `public/thestack/cmd/imzero2tab` — becomes a blank-import binary over
  `tabhost`.
- `rust/imzero2/src/imzero2/viewer` — gains a one-file Go package embedding the
  viewer page (SD3).
- The FFFI2 IR and both code generators — `ir.Fingerprint`, emitted as
  `IdlFingerprint` and `IDL_FINGERPRINT` into the generated enums (SD6).
- `rust/imzero2/browser` and the wasip1 reactor — export the fingerprint; the
  worker's shim compares them.
- `public/extbin` — declares `wasm-opt`; `bundle` runs go, bash and wasm-opt
  through it.
- `IMZERO2_BROWSER_TARGET_DIR` — a registered variable, read by `bundle` and by
  `build_rust_browser.sh`.
- `scripts/dev/build_tab_bundle.sh`, `scripts/dev/go-build-env.sh` — reduced
  per SD4.
- `.github/workflows` — a workflow that builds and publishes the browser host
  (SD5).
- `gov gate` — a `tab` step and its `--tab-pkg` option (SD7); boxer's own lint
  runs it on `imzero2tab`.

## Alternatives

- **O1, O2** — see the QOC above.
- **A `boxer tab` subcommand instead of commands carried by the consumer's
  binary.** Rejected: the consumer would need boxer's CLI built from the same
  pin to bundle its own module, and its native `serve` would come from a
  different binary than its tab. Carrying the commands in `tabhost` gives every
  tab binary its own bundler and server.
- **A bundle per app group shipped by boxer** (play, the demos, the editors).
  Rejected as the mechanism: it serves boxer's apps, not a consumer's. It
  stays possible on top of SD1 for boxer's own deployment.
- **Generate the consumer's `main` with `gov skeleton`.** Rejected: three lines
  that name the consumer's apps are not a reconciliation problem.

## Consequences

### Positive

- A consumer's tab is a `package main` and two commands; the flags, assets and
  browser host follow its boxer pin.
- A stale or mixed bundle fails at start (SD6) instead of drawing wrong widgets.
- Services added to the tab later reach every consumer through one struct.

### Negative

- SD5 adds a CI workflow and a published artifact store, and its premise —
  byte-identical builds of the browser host across machines — becomes a
  maintained property rather than a property observed once.
- The first bundle on a machine without cargo needs network access.
- Consumers who link many apps get large modules (play alone is about a third
  of the current 104 MB); this ADR does not address module size.

### Neutral

- Tab mode remains ADR-0263's demo and per-user tier; nothing here changes its
  isolation posture.

## Migration — Tier 1

Nothing outside boxer depends on `cmd/imzero2tab` or the bundle script, so
nothing breaks. boxer's own bundle directories are rebuilt once with `bundle`;
their layout is unchanged.

## Verification plan — Tier 1

- **Handshake** — a bindings test reads the Rust client's generated
  `IDL_FINGERPRINT` and fails when it differs from the Go side's, which is the
  shape of regenerating only one side; an `ir` test pins that the fingerprint
  follows opcode order, method order and reply shapes. The worker's refusal of
  a mixed pair was observed in a browser when M2 was built.
- **Reproducibility** — the `tab-host` workflow rebuilds the host and fails
  when the digest it computes differs from the committed one; a tabhost test
  fails when the recorded IDL fingerprint is not the bindings'.
- **Consumer path** — an integration test builds a minimal tab binary from a
  temporary module that imports `tabhost` and one app, bundles it with a source
  build of the host, and serves it.

## Deferred

- The in-tab services themselves (persist, the LLM service and its `/llm/`
  proxy, adhocdata): each is its own decision added to SD2's struct.
- More than one app per tab, and the window host in the tab.
- Module size: splitting or trimming what a tab links.

## Status

Accepted 2026-10-04. M1–M5 were built the same day.
Two consumer shapes were exercised when M5 was: a repository consuming boxer
through a Go workspace, whose tab binary the gate refused for two apps (an
embedded key-value store that maps memory, an in-memory audio file) and passed
without them, and a fresh module pinning a pushed boxer commit, which bundled
from the module cache with the host fetched from GitHub Pages; an app of each
ran in a browser tab.

## Updates

### 2026-10-04 — a demo on the same Pages site

The site that publishes the browser host also carries a demo under `demo/`:
the `imzero2tabdemo` tab binary, bundled with the host of the commit it is
built from, and a landing page linking to its apps. Three choices, each the
owner's:

- **Apps that need no data and no host service** — splashscreen and fibscope.
  A published page reaches only the site it is served from; play over a public
  ClickHouse instance was considered and not taken, since a demo on boxer's
  domain would send that instance traffic it did not ask for, and its map
  would draw tiles from every visitor's browser.
- **Built on manual dispatch only.** A push publishes hosts as before and
  carries the published demo over unchanged.
- **Fonts are egui's built-in faces and the vendored icon font**, with its
  licence, rather than whatever the runner's font set resolves to.

The demo needs nothing the tab mode did not already provide: no cross-origin
isolation (without `SharedArrayBuffer` the shim spins instead of waiting),
and Pages compresses the modules on the wire. The gate checks the demo binary
alongside `imzero2tab`.

The first demo run was killed: `bundle` ran `wasm-opt -Oz` because binaryen was
installed, and on the 50 MB module (binaryen 108) the job was killed two and
a half minutes in; locally the same command ran out of memory past 3 GB within
about two minutes, against a five-second Go build. Optimising is now asked for
(`--wasmOpt`) rather than implied, and the demo is published unoptimised; the
module crosses the wire gzip-compressed at about 10 MB.

### 2026-10-06 — `tab-host` runs on manual dispatch only

The push trigger is removed; the workflow builds, checks and publishes only
when dispatched. SD5's check that the committed digest is the one the tree
builds therefore no longer runs per push: a commit that changes
`rust/imzero2` without refreshing `browserhost.sum` passes, and surfaces at the
next dispatch. A host is published only by a dispatch, so a consumer pinned to
a commit whose digest was never dispatched finds nothing under
`tabhost/<sha256>.wasm`; `bundle --hostFrom auto` then builds the host,
which needs cargo and the wasm32 target.
Refreshing the file in the commit that changes the host stays the rule.

### 2026-10-07 — the demo grows a widget gallery

The demo binary adds the widget gallery, the IDS token catalogue and the
leeway fixture showcase. Each was opened in a locally served bundle in
headless Chromium, the gallery demo by demo. The gallery leaves out, through
`widgets.HideDemos`, what a tab on this site cannot or must not run; the list
and the reason per entry are `tabHidden` in `imzero2tabdemo`:

- **A third-party endpoint.** In a tab the basemap fetches tiles from the
  visitor's browser, so the demos flagged as needing the network go, and so
  does one whose checkbox turns tiles on.
- **The wall clock.** egui_extras' date picker reads it through jiff, whose
  calls go to JavaScript imports the browser host leaves unwired: the
  time-range picker kills the tab on its first frame, the date pickers when
  the calendar opens. The full tab binary has the same gap wherever play shows
  a time-range picker; closing it is a change to the host, not to the demo.
- **What does not work in a tab** — graphviz layout, the streamed texture, a
  file dialog with no filesystem behind it — and two trial harnesses.

The Go module grows from about 50 MB to about 83 MB; the page now downloads
about 20 MB compressed.

### 2026-10-08 — the demo carries play over keelson SQL, and makes no requests

The demo binary adds play, the static keelson tables and a real GFS wind
forecast as a field family, served in the tab by the trivial SQL endpoint
(ADR-0290, ADR-0291, ADR-0292), and the landing page opens play on it. Its
maps start without a basemap (`basemap.SetOffline`), and a new
`tabhost.Services.NoEgress` refuses every HTTP request the module makes except
the in-process keelson endpoint, so the page's claim that it loads nothing from
elsewhere holds whatever a visitor switches on. The module grows to about
113 MB, 24 MB compressed.

### 2026-10-09 — `NoEgress` lets the page's own origin through; the demo carries a complexity map

`Services.NoEgress` now refuses every site but the page's own: the worker
passes the URL of the page's directory, and a request to its origin goes
through the host transport as any request without `NoEgress` does. The page's
claim is that it loads nothing from *elsewhere*, which a file served beside it
keeps. `tabhost.Options` gains `Prepare`, a step the tab runs before the app
is looked up. Both serve
[ADR-0299](./0299-sql-applets-a-tab-loads-from-its-origin.md):
the demo build writes the repository's code volume and complexity as an
applet document beside the page, and the demo binary opens it in place of an
app. The demo still loads nothing from another site.

### 2026-11-01 — the native host binary gets SD1's shape: `hostmain`

The desktop and headless host binary had the problem SD1 solved for the tab:
its `package main` held both the CLI every host needs — the logging,
profiling and tracing flags, the `imzero2` group with `demo`, `drive` and
`scene`, the exit hook that flushes them — and the choice of apps, which it
took from the carousel's blank-import list. A binary that adds an app had to
edit that list, which every app shares and a downstream repository cannot
edit, or copy the main and let the copy drift.

[`hostmain`](../../public/thestack/imzero2/hostmain/hostmain.go) holds the body, with SD1's split: a binary
hands its root cli.Command to `hostmain.New(options, cliApp)` and calls the
result's `Main`; the name, version and `logging.Apply` stay in the main
package, where the entry-point audit looks for them. boxer's
`cmd/imzero2` is such a binary. `hostmain.Options` has no fields; a choice a
host binary gains is added there, as SD2 does for the tab's services. SD8's
how-to gains a section for the host binary beside the tab's.

The `demo` command lives in the carousel package, which also carries the
import list, so every `hostmain` binary links boxer's carousel apps beside
its own. Linking fewer means separating the list from the command; that is
not part of this entry.

A binary built this way, linking one app the carousel does not, ran that
app's scene document through its own `imzero2 scene` (2026-11-01).

### 2026-11-20 — the native pairing checks the fingerprint too

SD6's check ran only in the tab's worker. A Go side and a native host — the
desktop host or a headless one — built from different trees still decoded
each other's frames as the wrong calls, without an error that names the
cause. The same fingerprint now guards that pairing. `application.Launch`, through which every
Go process starts its native host, passes `-idlFingerprint` with the bindings'
`IdlFingerprint` in hex, and the host compares it with its
`enums_out::IDL_FINGERPRINT` before the first frame. A mismatch is a startup
error naming both values and saying the two must be built from one tree.

Unlike the worker, the native host refuses an absent value instead of letting
it through: every Go launcher passes one, so its absence is a Go side older
than the host or a launch by hand, and in the other direction a host older
than the flag refuses it as an argument it does not know. A host started by
hand passes the flag itself; the error names the value it expects.

Choices for review:

- A command-line flag rather than an environment variable, because an older
  host rejects an unknown flag, so the mismatch is caught in both directions;
  an inherited variable would also reach processes the host starts.
- No escape hatch for running a host against a Go side of another IDL.

### 2026-12-11 — a bundle as one file that opens from disk

A bundle directory needs a server. Opened from a `file:` URL, the page may
neither start a worker from a file nor fetch the modules beside it; Chromium
158 and Firefox 149 both refused on 2026-12-11, and each has a switch that
lifts the rule for every local file, which is not something to ask of a
reader.

`singlefile --dir <bundle> --out <file.html>` writes the bundle as one HTML
document that opens with no server and no switch
(`browserhost.WriteSingleFile`). It is the same tab with its bundle
directory packed into the page, not a second host. Where the two differ is
where the bundle's files come from, and nothing else:

- **One worker script.** `web.Worker` joins the worker with its shim into
  one script with no import and no export, which runs as a module worker
  and as a classic one. `web.Assets` serves it as `worker.mjs`, so a served
  tab and a single-file one run the same script. A page on disk may start
  only a classic worker from a blob: Chromium refuses a module worker
  there, Firefox does not. The join is textual and fails when the two files
  stop having the shape it relies on; `bridge.mjs` stays a module file,
  which the frame-cost trial's harness imports.
- **One boot record.** The worker's first lines make a query, a base and,
  for a carried bundle, its files: from its own URL, or from the one
  message a single-file page posts. Nothing after that asks which it was.
- **One way to read the bundle.** The worker asks for a URL under the
  bundle's base and gets bytes, fetched or looked up. A carried bundle has
  the base `http://bundle.invalid/`, which resolves nowhere, and the shim
  answers what the Go module requests under it from the carried files. The
  module is told that base as `BOXER_TAB_BASE` and is not changed: an
  applet document named by `BOXER_SQLAPPLET_TAB_DOC` loads from a single
  file as it does from a server, and `module=`, `host=` and the font
  parameters name files of the bundle in both.
- **A writer that knows nothing of a bundle's contents.** Every file of the
  directory is carried under its path, as gzip in base64. What should not
  be in the file is removed from the directory.
- **One policy**, with what a page without an origin changes
  ([ADR-0391](./0391-what-a-tab-link-may-decide.md) Update 2026-12-11).

One difference is kept because it is real: a carried bundle has no server,
so no `/ch/` proxy. The worker sets no `CLICKHOUSE_URL` for it, the app's own
default endpoint stands, and the browser reaches that directly, which works
only against a server that answers cross-origin requests. The in-process
endpoint needs no server. `log=1` has nowhere to post to.

Not taken:

- A worker from a `data:` URL: it runs in both browsers, but the policy would
  have to allow `data:` workers, which ADR-0391 rules out.
- The payload as script files beside the page: classic scripts do load from
  disk, but the result is a directory again.
- The single file as the only bundle format: a served visit would download
  and unpack the whole file each time, and the modules could not be cached
  apart.

`--query` gives the worker's query for a link that names none, which is what a
double-click is. The link is otherwise the served page's.

`TestSingleFileTabOpensFromDisk`, in the integration lane, builds boxer's
tab bundle, packs it and opens the file in headless Chromium until the page
reports painted frames. No server is involved, and since the worker, shim
and page are the served tab's, it is that tab's only browser check as well.
It does not look at what is drawn.

Measured on 2026-12-11 for boxer's `imzero2tab`: 57 MB, from a 125 MB Go
module, a 9.3 MB host and four faces, of which the fallback face
fontconfig found there is 19 MB; 36 MB without fonts. The modules are
unpacked and compiled at every open: the app was mounted 1.6 to 1.8 s after
navigation, on one desktop, in headless Chromium. Checked in Chromium 158 and
Firefox 149 on Linux, served and from disk; Safari was not checked.

Choices for review:

- A subcommand over a bundle directory rather than a flag of `bundle`, so
  that packing does not rebuild the modules.
- The page, worker and shim are always the binary's own; a page in the bundle
  directory is not carried.
- Fonts are carried when they are in the directory, as every file is.
- A served tab no longer loads `bridge.mjs`; a page that brings its own
  worker still can.

Deferred: a notebook read from the bundle, which needs the notebook app to
look there; and a file dialog for a tab.

### 2026-12-11 — a notebook file in the bundle

The update above deferred a notebook read from the bundle. It waited on a
reader for the file **Export…** writes that needs no store, which
`ladingdump.Open` became the same day.

A tab has no file dialog, so the notebook's **File…** cannot be the way in.
The file is one the bundle holds instead:

- `tabhost.ReadPageFile` reads a file of the bundle for a prepare step, by
  a path on the page's origin and never a URL. It is the rule ADR-0299
  states for an applet document, without the `.md` it adds.
- `notebook.SeedFile` takes a file's name and bytes and has the window
  open it at mount, as **File…** opens one. The notebook app learns
  nothing of tabs or of HTTP: a host that has no dialog reads the file and
  hands it over.
- `imzero2tab` links the notebook app and, in its prepare step, joins the
  two under `BOXER_NOTEBOOK_TAB_FILE`, which a link may set
  (`Options.LinkEnv`, [ADR-0391](./0391-what-a-tab-link-may-decide.md)):
  the file is the bundle's, and a notebook runs nothing until a person
  asks it to.

With `singlefile` this gives a notebook and its stored results as one HTML
file that opens from disk and reaches no server. Checked on 2026-12-11 with
a 0.5 MB export of 47 records, in Chromium 158 and Firefox 149, from disk
and served. Linking the notebook app added 2 MB to the 125 MB module.

Left as it was: `sqlapplet.LoadTabApplet` resolves and fetches its
document itself, so the origin rule is written twice. Moving it onto
`ReadPageFile` changes a function other tab binaries call.

Still deferred: a file dialog for a tab, without which **File…** and
**Export…** report that the file was not read.

### 2026-12-13 — a tab's files, and the dialog deferred above

`Services` gains `Files`
([ADR-0418](./0418-a-tabs-files-a-tree-in-the-worker-kept-in-the-browsers-storage-behind-the-file-broker.md)
(proposed)): the tab runs the file broker and its picker over a file tree
of its own, which the worker keeps in the browser's storage, and the page
lists that tree and takes files dropped on it. This is the dialog the
update above deferred. Checked on 2026-12-13 in Chromium 158 and Firefox
149, served and from one file on disk: a file dropped on the page opens
through an app's **Open…**, and what **Save as…** writes is there when the
tab is opened again. The notebook's **File…** opens a notebook dropped on
the page; its **Export…** was not tried.

boxer's `imzero2tab` sets it. The demo binary does not, pending ADR-0418's
fourth open question.

`web.Assets` hands out a fourth file, the page's file manager, and a
served page that names it; `web.SingleFilePage` is the page without that
name, for the single file, whose boot script carries the manager.

Unchanged: persist and app state have no service in a tab, so a window's
kept state and an editor's autosave still do not survive a reload.

### 2026-12-13 — the clipboard broker in a tab

A text selected in the canvas already reached the browser's clipboard, and
a paste already reached the app: the Rust host forwards egui's copy to the
page and takes the page's paste as input. What had no answer was an app's
own copy, the Copy buttons, which is a request to the clipboard broker
([ADR-0317](./0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md)).

`Services` gains `Clipboard`: the tab runs the broker under the policy
that records every copy and prevents none, since a tab has no cell
declaration to take another from, and its frame loop emits what the broker
queued as the desktop host's does. boxer's `imzero2tab` and the demo
binary set it. Where the tab also has a `KeelsonSQL` registry, the
broker's record of copies is `keelson('clipboard_copies')` in it.

Whether the text then reaches the clipboard is the browser's decision, and
the page changed for two cases ([ADR-0082](./0082-imzero2-remote-session-auth-tls.md),
update of this date): a page that is not a secure context, and a copy that
arrives with no recent click or key press.

Checked on 2026-12-13 in Chromium 158 and Firefox 149: mdedit's **Copy to
clipboard** served on loopback, from one file on disk, and from a plain
http origin that is not loopback; a selection copied with Ctrl+C and a
text pasted with Ctrl+V, served, and in Chromium also from disk. No lane
clicks a Copy button: the integration test hands the page a text as the
worker would and reads the browser's clipboard.

### 2026-12-26 — ADR-0418 accepted; `imzero2tabdemo` keeps `Files` off

[ADR-0418](./0418-a-tabs-files-a-tree-in-the-worker-kept-in-the-browsers-storage-behind-the-file-broker.md)
was accepted with its open questions settled as built. For Q4,
[`public/thestack/cmd/imzero2tabdemo`](../../public/thestack/cmd/imzero2tabdemo)
keeps `Services.Files` disabled so the public GitHub Pages demo stays lean
without a file bar, while `imzero2tab` keeps `Services.Files` enabled.

## References

- [ADR-0263](./0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md) — the tab this makes reusable.
- [ADR-0211](./0211-hostboot-runtime-bootstrap.md) — the native host as a library; SD2 mirrors its services struct.
- [ADR-0179](./0179-downstream-consumption-gate-and-skeleton.md) — the consumer adoption path.
- [ADR-0215](./0215-retire-mimalloc-reproducible-builds.md) — reproducible builds, the premise of SD5.
- [ADR-0262](./0262-http-egress-as-a-keelson-capability.md) — the egress rules the tab's direct fetches are an exception to.
- [imzero2-in-the-browser](../howto/imzero2-in-the-browser.md) — the how-to that SD4 and SD8 rewrite.
