# boxer

[![Go Reference](https://pkg.go.dev/badge/github.com/stergiotis/boxer.svg)](https://pkg.go.dev/github.com/stergiotis/boxer)

Building on boxer from another repository? Start at [`doc/README.md`](doc/README.md) for the tutorials and downstream adoption guides. Working inside this tree (human or agent)? Start at [`AGENTS.md`](AGENTS.md), which covers repo-specific rules and links to authoritative documents.

<a href="https://stergiotis.github.io/boxer/demo/index.html?worker=worker.mjs%3Fapp%3Dgithub.com%2Fstergiotis%2Fboxer%2Fapps%2Fplay%26env%3DCLICKHOUSE_URL%3Dhttp%253A%252F%252Fkeelson.invalid%252Fquery%26env%3DBOXER_PLAY_SQL%3DWITH%250A%2520%2520%2520%2520vector_field%2520AS%2520%2528SELECT%2520%252A%2520FROM%2520keelson%2528%2527gfs_wind%2527%2529%2529%252C%250A%2520%2520%2520%2520vector_field_opts%2520AS%2520%2528SELECT%2520%252A%2520FROM%2520keelson%2528%2527gfs_wind_opts%2527%2529%2529%250ASELECT%2520%252A%250AFROM%2520vector_field%250ALIMIT%25201000%26env%3DBOXER_PLAY_AUTORUN%3D1%26env%3DBOXER_PLAY_FOCUS_VECTORFIELD%3D1%26env%3DBOXER_PLAY_DOCK_SPLITS%3Deditor%253D0.16%26env%3DBOXER_PLAY_TAB_ZONES%3D%252A%253Dbody%252Ceditor%253Deditor%252Chistory%253Deditor"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="doc/images/demo-wind-in-play-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="doc/images/demo-wind-in-play-fresh.png">
  <img alt="boxer's play with a GFS wind forecast drawn as particles over the North Atlantic, its SQL in the editor above a storm off Newfoundland" src="doc/images/demo-wind-in-play-fresh.png">
</picture></a>

A NOAA GFS 10 m wind forecast queried with `SELECT * FROM keelson('gfs_wind')` and rendered by `play`'s Vector field pane inside a browser tab — Go evaluates the query in WebAssembly with no database server running. Click the image to open it, or visit the [demo page](https://stergiotis.github.io/boxer/) for other browser-tab apps (first load downloads ~27 MB).

## Maturity

Alpha: incomplete test coverage, unstable, and APIs may change substantially.
[VERSIONING.md](./VERSIONING.md) drafts the future versioning contract, and
[doc/SURFACE.md](./doc/SURFACE.md) lists each package's stability tier (most
packages are currently outside that guarantee).

## Why

Boxer is a sovereign, data-centric data-engineering toolkit and application
stack built on ClickHouse. It targets small, ambitious data teams that want a
composable stack they own end to end, with air-gapped operability and full
source auditability. Its architecture is minimal: one Go host process carrying
the apps, message bus, and data paths; a lightweight Rust client that only
renders; and ClickHouse as the single durable store.

Rather than gluing together best-of-breed tools with fragmented models and
logs, boxer generates ClickHouse tables, codecs, ingestion paths, and typed
readers from small problem-oriented languages. A SQL query turns directly into
a table, chart, map, or board — or, inside a Markdown file, a standalone app
that runs unchanged on a desktop, in a browser, or from a ~110 MB appliance
image. Queries, errors, grants, app state, and even file trees all land in one
queryable table shape operable by both people and agents. The trade-off is
deliberate: less ecosystem breadth and no stable API yet, in exchange for a
stack a small team can read from source end to end.

Boxer reimplements and vendors much of what mainstream stacks import or rent.
The seven premises behind that choice — owned dependencies, small description
languages on a boring host, one machine-readable data spine, self-observation,
mechanical sympathy, machine-checked single-architect governance, and
complexity-tiered interfaces — are detailed with their costs and failure modes
in [doc/explanation/why-boxer.md](doc/explanation/why-boxer.md). The full
positioning statement and supporting evidence live in
[doc/explanation/positioning-statement.md](doc/explanation/positioning-statement.md),
and the process/data architecture in [doc/ARCHITECTURE.md](doc/ARCHITECTURE.md).

## Requirements

Minimum supported versions. Older releases are untested and expected to fail.

| Component | Floor | Enforced by |
| --- | --- | --- |
| Go | **1.27.4** | `go` directive in [`go.mod`](go.mod) ([ADR-0199](doc/adr/0199-adopt-go-1-27.md)). |
| Rust | **1.96** | Highest `rust-version` across [`rust/`](rust) (`rust/imzero2-viewer` requires 1.96; `rust/imzero2` requires 1.95). Builds use each crate's pinned `rust-toolchain` (1.96.1) so compiled blobs match committed artefacts byte for byte ([ADR-0215](doc/adr/0215-retire-mimalloc-reproducible-builds.md)). |
| ClickHouse | **26.8** | `chversion.Floor` (`public/db/clickhouse/chversion`), checked for both servers and `clickhouse local` during facts-store setup, `storeexec.Connect`, and `clickhouse-local` pool startup. Required for `X-ClickHouse-Format` precedence (`chserver`, [ADR-0144](doc/adr/0144-query-engine-adapters.md)) and default-on lightweight `UPDATE` (`watchbill`, [ADR-0223](doc/adr/0223-watchbill-durable-work-on-facts.md)). |

**Native Rust hosts link dynamically against the build machine's glibc.** The
Go host has no libc dependency (`CGO_ENABLED=0` via
[`scripts/dev/go-build-env.sh`](scripts/dev/go-build-env.sh)), whereas native
Rust hosts under `rust/imzero2` require a target machine with the same CPU
architecture and a glibc at least as new as the build host
([ARCHITECTURE §2.4](doc/ARCHITECTURE.md#24-what-the-appliance-adds)). The
appliance image avoids host-glibc coupling by bundling its matching glibc
libraries ([ADR-0206](doc/adr/0206-gokrazy-appliance-image.md)).

### Browser: optional, depending on mode

**Boxer requires no browser or web stack to build, test, or run.** The desktop
host renders in a native window (`winit` and `wgpu` via `eframe`), while CLI
commands, integration tests, and the headless driver (`imzero2 drive`) need no
display at all. Neither the Go host nor the native Rust hosts embed a web view
or JavaScript engine. A browser is only needed for remote viewing or when an
app is compiled to WebAssembly to run inside a tab
([ARCHITECTURE §2.8](doc/ARCHITECTURE.md#28-the-modes-side-by-side)).

| Mode | Where the app runs | Viewer requirement |
| --- | --- | --- |
| Desktop | Local machine, native window | No browser — display server and GPU driver |
| Headless pixel stream (GPU/CPU rasterised, appliance video) | Server or appliance | Browser with **WebCodecs**, or native Windows viewer in [`rust/imzero2-viewer`](rust/imzero2-viewer) (draft) |
| Headless mesh lane (appliance mesh) | Server or appliance | Browser with **WebGL 2** |
| Tab mode | Browser tab (WebAssembly) | Browser with **WebGL 2** |
| SVG over HTTP, headless driver | Server | No browser — any HTTP client, or none |

Browser rows specify required capabilities rather than tested browser versions.

## Installation

`main` moves quickly and tags are cut infrequently, so an unversioned
`go get github.com/stergiotis/boxer` can resolve to a months-old tag missing
packages listed below. Only `main` receives fixes ([`SECURITY.md`](SECURITY.md)).
Pin a specific commit on `main`:

```sh
go get github.com/stergiotis/boxer@<commit>
```

See [`VERSIONING.md`](VERSIONING.md) for compatibility rules and change notices.

## Run an app

The desktop host pairs a Go process with a Rust window renderer.
[`rust/imzero2/hmi.sh`](rust/imzero2/hmi.sh) builds both and launches an app
by alias:

```sh
CLICKHOUSE_URL=http://localhost:8123/ rust/imzero2/hmi.sh --launch play
```

- Without a reachable `CLICKHOUSE_URL`, apps fall back to in-memory state.
  Apps querying `clickhouse local` expect `clickhouse` on `PATH`.
- Run `rust/imzero2/hmi.sh --list` to see available aliases.
- Building the Rust renderer requires `rustup`, a C compiler, `pkg-config`,
  and Wayland/X11 development headers (see
  [airgapped-build](doc/howto/airgapped-build.md)); running it requires a
  Vulkan loader (`libvulkan.so.1`), a GPU driver, and `fontconfig`.
- Profiling, flight recording, and coverage stay disabled unless
  `HMI_PPROF_ADDR`, `HMI_FLIGHT_RECORDER`, or `HMI_GOCOVERDIR` is set.

To try apps with nothing installed, open the
[demo page](https://stergiotis.github.io/boxer/). To build your first app,
follow the [first-app tutorial](doc/tutorials/first-app.md).

## What's inside

Boxer's library packages live under `public/`. Key subsystems:

* `algebraicarch/pushout` — patch-based line-graph merge engine: an `ojo`-style
  tombstoned line graph over a content-addressed patch DAG (`pushoutgraph/store`,
  `pushoutgraph/patch`, `envelope`), where merging is the union of applied
  patches and conflicts are detected post-hoc (adopting Mimram & Di Giusto's
  vocabulary without materialising a pushout object; line-graph and pseudo-edge
  structures follow Joe Neeman's [ojo](https://github.com/jneem/ojo), see
  [`pushout/pushoutgraph/NOTICE`](public/algebraicarch/pushout/pushoutgraph/NOTICE)).
  Includes a `BackendI`/`RepoI` seam under `algebraicarch/pushout/pijul` with
  native and `pijul`-CLI backends.
* `semistructured/leeway` — code-driven columnar EAV data model with staged
  code generation (DDL, DML, read-access, streaming read-access, marshalling).
* `storage/recordstore` — runtime for generated leeway record stores: ingest,
  create, batched retrieval, caching, and ClickHouse execution (ADR-0100).
* `semistructured/markdown/obsidian` — goldmark-based parser for
  Obsidian-flavoured Markdown (callouts, wikilinks, embeds, tags, highlights,
  frontmatter).
* `db/clickhouse/dsl` — typed ClickHouse SQL DSL with AST, marshalling, and
  nanopass rewrite passes (ADR-0002, ADR-0006).
* `streaming/persisted/kafka` — embedded Kafka producer/consumer derived from
  Redpanda Connect's `franz-go` integration (ADR-0005).
* `caching` — read-through batch cache for ETL, build, and graph-traversal
  pipelines with dependency accumulation, partition-aware bulk fetches, and
  optional disk-backed L2.
* `analytics/similarity/compression` — compression-based similarity metrics
  (NCD, CCC) over any resettable compressor.
* `math/numerical/finddivisions` and `math/numerical/timeticks` — numeric/log
  axis-tick placement (Heckbert, Wilkinson, Talbot) and uPlot-derived calendar
  time-axis ticks.
* `science/geo/h3` — H3 geospatial indexing via a Rust→WASM→`wazero` bridge
  (ADR-0003; Rust crate in `rust/h3bridge`).
* `thestack/imzero2` — ImZero v2: egui-based immediate-mode UI stack (FFI
  bindings, widgets, IDS design system, demo apps) rendered by `rust/imzero2`.
* `thestack/fffi2` — Framed Foreign Function Interface: typed FFI/IR layer
  underneath `imzero2` (ADR-0049).
* `keelson` — application runtime for `imzero2` apps: `AppI` registry, dock and
  CLI hosts, in-process bus, codecs, facts store, task supervision, and help.
* `keelson/runtime/watchbill` — durable jobs stored as rows in the facts table,
  claimed by conditional `UPDATE`, leased by runtime heartbeats, and nudged
  over the bus (ADR-0223).
* `keelson/runtime/agent` and `apps/chat` — agentic runtime: declared app
  operations, scoped grants, pre-execution journaling, and the chat tool loop
  ([agentic-layer](doc/explanation/agentic-layer.md)).
* `streaming/stevedore` — routing, failure, and state handling for
  framework-driven external ingestion processors (ADR-0252).
* `db/fairlead` — single outbound SQL gateway and stratum classifier for
  statements leaving the process (ADR-0367).
* `db/clickhouse/jackstay` — plan-driven table synchronisation between
  ClickHouse servers (ADR-0259).
* `analytics/graph/rutter` — road-network routing via customizable contraction
  hierarchies, many-to-many queries, and polyline snapping (ADR-0256).
* `semistructured/markdown/mdnotebook` — sealed Markdown notebooks carrying
  typed data cells readable without re-running queries (ADR-0371).
* `science/imaging` — measured image arrays decoupled from rendering: 16-bit
  and float planes, display recipes, and region statistics (ADR-0373).
* `science/audio` and `keelson/runtime/audioout` — audio decoding, PCM/peak
  extraction, and host-mediated audio output (ADR-0372).
* `fs/lading` — filesystem snapshot store mapping an `io/fs` tree into three
  facts-shaped ClickHouse tables addressed by `(mount, snapshot, path)` with
  content policies, retention, `io/fs`/SQL read paths, and an SFTP head
  (ADR-0198); browsed by `apps/tally`.
* `observability/sysmetrics` — Linux system-metrics collectors (CPU, memory,
  disk, net, proc, sensors, battery, containers, opt-in GPU backends;
  ADR-0019).
* `science/geo/swisstopo` — Swiss LV95/LV03 ⇄ WGS84 transforms (Go and
  ClickHouse UDFs, ADR-0244), GeoTIFF elevation sampling, and line-of-sight
  queries.
* `fec` — forward error correction (e.g. `fec/code/golay24`).
* `observability/eh`, `observability/eh/eb` — structured error building and
  handling.
* `containers`, `ea`, `hashing`, `identity`, `logical`, `parsing`, `slices`,
  `statespace`, `unsafeperf`, … — foundational utilities.

ImZero **v1** (Dear ImGui-based) lives in
[`imzero_imgui`](https://github.com/stergiotis/imzero_imgui). ImZero **v2**
(egui-based) lives here under `public/thestack/{imzero2,fffi2}`, `rust/imzero2`,
and `apps/` (`play`, `imztop`, `tally`, `capdemo`, `capinspector`, `taskdemo`,
…).

## Building

See [Requirements](#requirements) for toolchain floors. Boxer compiles with no
required build tags (`./tags` is empty since ADR-0212), but pass it to `go
build`, `go test`, and `go vet` so local invocations stay aligned with CI if a
tag is added later:

```sh
go build -tags="$(cat ./tags)" ./...
go test  -tags="$(cat ./tags)" ./...
go vet   -tags="$(cat ./tags)" ./...
```

Both formerly active tags were retired: `boxer_enable_profiling` gave way to a
separate `pprofhttp` package so binaries only pull in `net/http` when imported
([ADR-0212](doc/adr/0212-split-pprof-http-listener.md)), and
`goexperiment.jsonv2` retired when `encoding/json/v2` graduated in Go 1.27.

For shipped or byte-comparable binaries, source the shared build environment
instead of passing ad-hoc flags
([ADR-0215](doc/adr/0215-retire-mimalloc-reproducible-builds.md)):
`source scripts/dev/go-build-env.sh` before `go build`, and
`scripts/dev/rust-repro-env.sh` before `cargo build`. CI builds the Go host and
lean Rust renderer twice from different paths to verify byte identity and checks
`h3.wasm` parity against a fresh rebuild
([ENGINEERING_PRACTICES §7](doc/ENGINEERING_PRACTICES.md#7-reproducible-builds)).

[`./boxer.sh`](boxer.sh) is the repo CLI wrapper: it sources `go-build-env.sh`,
builds `./public/app`, and executes it. Run `./boxer.sh --help` to see command
groups (`egui2gen`, `keelsoncodec`, `protogen`, `gov`, `code`, `markdown`,
`fs`, `datacatalog`, `env`, `watchbill`).

## Documentation

Boxer follows [Diátaxis](https://diataxis.fr/) (ADR-0001) and keeps docs next
to the code they describe:

* **Architecture overview** — [`doc/ARCHITECTURE.md`](doc/ARCHITECTURE.md):
  deployment modes (desktop, headless, browser tab, appliance) and data
  architecture (ClickHouse engines, `boxer.*` tables, ad-hoc datasets, `lading`
  snapshots, `rclone` seam).
* **Architecture decisions** — [`doc/adr/`](doc/adr/) records cross-cutting
  decisions; [`INDEX.md`](doc/adr/INDEX.md) lists every ADR with status and
  date.
* **Changelog** — [`doc/changelog/`](doc/changelog/) groups changes into
  two-to-four-week windows opening with hash-free briefs;
  [`INDEX.md`](doc/changelog/INDEX.md) indexes all entries.
* **Tutorials** — [`doc/tutorials/`](doc/tutorials/) walk from an empty
  directory to a running app and a first leeway table.
* **Per-package docs** — major subsystems co-locate `HOWTO.md` and
  `EXPLANATION.md` beside source (e.g.
  [`public/db/clickhouse/dsl/EXPLANATION.md`](public/db/clickhouse/dsl/EXPLANATION.md)).
* **How-to guides** — [`doc/howto/`](doc/howto/) provides task recipes
  (Markdown vaults, file snapshots, headless runs, render troubleshooting,
  downstream adoption).
* **Trials** — [`doc/trials/`](doc/trials/) contains repeatable benchmark
  protocols. Each trial's README §0 states the citable claim and conditions;
  tables under `runs/` are raw per-arm data.
* **Standards** — [`CODINGSTANDARDS.md`](CODINGSTANDARDS.md) and
  [`doc/DOCUMENTATION_STANDARD.md`](doc/DOCUMENTATION_STANDARD.md).
* **Engineering practices** —
  [`doc/ENGINEERING_PRACTICES.md`](doc/ENGINEERING_PRACTICES.md): CI workflows,
  static analysis, build tags, supply-chain checks, and governance tooling.
* **Quality assessment** —
  [`doc/explanation/iso25010-assessment.md`](doc/explanation/iso25010-assessment.md)
  evaluates boxer against ISO/IEC 25010:2023 with dated trial measurements;
  [`iso25010-temperament.md`](doc/explanation/iso25010-temperament.md) is the
  figure-free companion.

## Style Conventions

### File Extensions

Boxer uses chained file extensions (e.g. `file.docx.pdf.txt`):
<dl>
<dt><code>.out.&lt;ext&gt;</code></dt>
<dd>Generated source code checked into git, e.g. <code>myfile.out.go</code>.</dd>
<dt><code>.gen.&lt;ext&gt;</code></dt>
<dd>Source code generated during a build (not committed), e.g. <code>myfile.gen.go</code>.</dd>
<dt><code>.idl.go</code></dt>
<dd>FFFI2 Interface Definition Language file written in a subset of Go.</dd>
</dl>

### Folders

Path specificity increases with depth — for example
`public/analytics/timeseries/matrixprofile` (domain → data shape → algorithm),
`public/semistructured/markdown/obsidian`, `public/science/geo/h3`,
`public/math/numerical/timeticks`. Leaf package names should be distinctive
enough for IDE autocompletion.

### House names

Major subsystems take nautical names ([ADR-0035](doc/adr/0035-keelson-namespace-introduction.md),
[ADR-0204 §SD1](doc/adr/0204-leaflet-map-core-port.md)) so identifiers stay
distinctive in autocompletion and avoid colliding with Go standard-library
names (`lading` rather than `fs`). Packages with established technical names
(`fec`, `dsl`) keep them. Register any new house name below:

| Name | Nautical meaning | Role in boxer |
| --- | --- | --- |
| `keelson` | Internal timber running along the keel, tying floor frames together | Application runtime — `public/keelson` ([ADR-0035](doc/adr/0035-keelson-namespace-introduction.md)) |
| `leeway` | Margin of sea-room kept to leeward | Columnar data-mapping engine — `public/semistructured/leeway` |
| `anchor` | Fixed point a ship rides to | Leeway showcase schema and shared test fixture — `public/semistructured/leeway/anchor` |
| `lading` | Immutable bill of cargo issued per voyage, superseded rather than edited | Filesystem snapshot store — `public/fs/lading` ([ADR-0198](doc/adr/0198-fs-snapshot-store.md)) |
| `tally` | Cargo count checked against the bill of lading | Browser for the lading store — `apps/tally` ([ADR-0200](doc/adr/0200-tally-lading-browser.md)) |
| `portolan` | Navigational chart ruled with rhumb lines | Web-Mercator map widget — `public/thestack/imzero2/egui2/widgets/portolan` ([ADR-0204](doc/adr/0204-leaflet-map-core-port.md)) |
| `rutter` | Pilot's book of sailing directions and routes | Road-network routing engine — `public/analytics/graph/rutter` ([ADR-0256](doc/adr/0256-rutter-road-routing-engine-customizable-contraction-hierarchies.md)) |
| `watchbill` | Roster assigning crew duties per watch | Durable job rows claimed by conditional write — `public/keelson/runtime/watchbill` ([ADR-0223](doc/adr/0223-watchbill-durable-work-on-facts.md)) |
| `stevedore` | Dockworker loading and verifying cargo against a manifest without owning its contents | Routing, failure, and state handling for framework-driven ingestion — `public/streaming/stevedore` ([ADR-0252](doc/adr/0252-stevedore-routing-failure-and-state-handling-for-framework-driven-ingestion.md)) |
| `jackstay` | Cable rigged between two ships to haul loads across | Guided table sync between ClickHouse servers — `public/db/clickhouse/jackstay` ([ADR-0259](doc/adr/0259-jackstay-guided-clickhouse-to-clickhouse-sync.md)) |
| `fairlead` | Fitting guiding a line through one controlled point | Single outbound SQL gateway for every statement leaving the process — `public/db/fairlead` ([ADR-0367](doc/adr/0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md)) |

### Glossary

<dl>
<dt>e2e</dt><dd>End-to-end.</dd>
<dt>ea</dt><dd>Input/output; kept distinct from Go's <code>io</code> package.</dd>
<dt>fec</dt><dd>Forward error correction.</dd>
<dt>inst</dt><dd>Method receiver name (equivalent to <code>self</code> / <code>this</code>).</dd>
<dt>vcs</dt><dd>Version control system (git, svn, hg, …).</dd>
</dl>

## Compliance

A CI gate generates a CycloneDX SBOM with `cyclonedx-gomod` and checks
third-party licences against project policy (ADR-0004). Inline ports, the
bundled `h3.wasm` licence chain, and policy rules are documented in
[`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md); [`NOTICE`](NOTICE) holds
project attribution.

## Contributing

Third-party contributions are not accepted at this time.

## AI Codegen Declaration

Code and documentation up to commit
[`aa78183`](https://github.com/stergiotis/boxer/commit/aa78183adc2de0b0266d34f476b543d122af04a7)
are 100% human-authored; later commits include substantial LLM assistance.
Git `Co-Authored-By` trailers are the provenance source of record, summarised
by `boxer gov repo authorship`. Earlier revisions also marked AI-assisted files
with `llm_generated_*` build tags; those tags were retired once they stopped
representing a useful build ([ADR-0083](doc/adr/0083-retire-llm-generated-build-tags.md)).

## License

The MIT License (MIT) 2023-2026 — [Panos Stergiotis](https://github.com/stergiotis/). See [LICENSE](LICENSE) for full terms.
