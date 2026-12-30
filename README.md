# boxer

[![Go Reference](https://pkg.go.dev/badge/github.com/stergiotis/boxer.svg)](https://pkg.go.dev/github.com/stergiotis/boxer)

Using boxer from another repository? Start with [`doc/README.md`](doc/README.md) for tutorials and downstream setup guides. Working inside this repo (human or agent)? Start with [`AGENTS.md`](AGENTS.md) for local rules and pointers to the main reference docs.

<a href="https://stergiotis.github.io/boxer/demo/index.html?worker=worker.mjs%3Fapp%3Dgithub.com%2Fstergiotis%2Fboxer%2Fapps%2Fplay%26env%3DCLICKHOUSE_ENDPOINT%3Dhttp%253A%252F%252Fkeelson.invalid%252Fquery%26env%3DBOXER_PLAY_SQL%3DWITH%250A%2520%2520%2520%2520vector_field%2520AS%2520%2528SELECT%2520%252A%2520FROM%2520keelson%2528%2527gfs_wind%2527%2529%2529%252C%250A%2520%2520%2520%2520vector_field_opts%2520AS%2520%2528SELECT%2520%252A%2520FROM%2520keelson%2528%2527gfs_wind_opts%2527%2529%2529%250ASELECT%2520%252A%250AFROM%2520vector_field%250ALIMIT%25201000%26env%3DBOXER_PLAY_AUTORUN%3D1%26env%3DBOXER_PLAY_FOCUS_VECTORFIELD%3D1%26env%3DBOXER_PLAY_DOCK_SPLITS%3Deditor%253D0.22%252Cviews%253D0.18%252Ctools%253D0.6%26env%3DBOXER_PLAY_TAB_ZONES%3Ddetail%253Dtools"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/stergiotis/boxer/HEAD/doc/images/demo-wind-in-play-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/stergiotis/boxer/HEAD/doc/images/demo-wind-in-play-fresh.png">
  <img alt="boxer's play with a GFS wind forecast drawn as particles over the North Atlantic, its SQL in the editor above a storm off Newfoundland" src="doc/images/demo-wind-in-play-fresh.png">
</picture></a>

*A NOAA GFS 10 m wind forecast queried with `SELECT * FROM keelson('gfs_wind')` and drawn by `play`'s vector-field pane inside a browser tab. Go evaluates the query in WebAssembly with no database server running. Click the image to try it, or open the [demo page](https://stergiotis.github.io/boxer/) for other browser-tab apps (first load downloads a WebAssembly bundle of a few dozen MB).*

## Maturity

Alpha. Test coverage is incomplete, interfaces are unstable, and breaking changes happen often. [`VERSIONING.md`](VERSIONING.md) drafts a future compatibility contract (proposed in [ADR-0389](doc/adr/0389-stability-tiers-per-package-and-what-a-version-number-promises.md)), and [`doc/SURFACE.md`](doc/SURFACE.md) lists each package's stability tier. Most packages have no stability guarantee.

## Why

Boxer is a self-contained data-engineering toolkit and application stack built on ClickHouse. It is aimed at small data teams that want to own their entire stack, build offline, and audit every dependency from source. The runtime splits cleanly into three pieces: a Go host process for apps, messaging, data paths, and network policy; a Rust renderer that draws frames and keeps no app state; and ClickHouse as the single durable database.

Boxer generates ClickHouse tables, Arrow codecs, ingestion code, and typed Go readers from small domain-specific descriptions, so schemas stay consistent across storage and UI. A SQL query can drive a table, chart, map, graph, or Kanban board directly, or live inside a Markdown file as a standalone applet or offline-readable sealed notebook. The same app code runs in a native desktop window, in a browser (via WebAssembly or a WebSocket stream), or inside a small GPU-free appliance image. Queries, errors, permissions, app state, background jobs, metrics, and file snapshots are all stored in one queryable table layout usable by both people and agents. In return, you give up ecosystem breadth and API stability for a codebase a small team can actually read end to end.

More on the design and trade-offs:

- [**Why boxer**](doc/explanation/why-boxer.md): the seven core premises (owned dependencies, small description languages on Go, one shared data model, running boxer on itself, hardware-friendly layouts, automated governance, and tiered UIs), along with their costs and failure modes.
- [**Positioning statement**](doc/explanation/positioning-statement.md): Geoffrey Moore positioning statement with ADR traceability for every claim.
- [**Architecture**](doc/ARCHITECTURE.md): process boundaries, deployment modes, and data storage.

## What's inside

The repository has four layers: the app runtime and UI stack, the data and SQL layer, apps under [`apps/`](apps), and standalone Go libraries under [`public/`](public) that work without the rest of the stack.

### Application runtime and UI stack

| Package | What it does |
| --- | --- |
| [`public/keelson`](public/keelson) | App runtime: four-method app contract (`Manifest`, `Mount`, `Frame`, `Unmount`), in-process or NATS message bus, subject-based permissions, facts storage, `keelson('…')` SQL introspection tables, task supervision, and help ([ADR-0026](doc/adr/0026-app-runtime-and-capability-subjects.md), [ADR-0035](doc/adr/0035-keelson-namespace-introduction.md)). |
| [`public/keelson/runtime/watchbill`](public/keelson/runtime/watchbill) | Durable background jobs stored as ClickHouse rows, claimed via conditional `UPDATE`, kept alive by host heartbeats, and nudged over the bus ([ADR-0223](doc/adr/0223-watchbill-durable-work-on-facts.md)). |
| [`public/keelson/runtime/agent`](public/keelson/runtime/agent) | Agent runtime: typed app commands and queries, scoped task grants, pre-execution journaling, and tool dispatch ([agentic-layer](doc/explanation/agentic-layer.md)). |
| [`public/thestack/imzero2`](public/thestack/imzero2) · [`rust/imzero2`](rust/imzero2) | ImZero v2: egui immediate-mode UI stack (Go bindings, widgets, design system, and desktop, headless, SVG, and browser render hosts). ImZero v1 (Dear ImGui) lives in [`imzero_imgui`](https://github.com/stergiotis/imzero_imgui). |
| [`public/thestack/fffi2`](public/thestack/fffi2) | Framed FFI: batches one frame's UI calls into a single typed opcode stream between Go and Rust ([ADR-0049](doc/adr/0049-fffi2-deferred-block-scope-buffer-memoization.md)). |

### Data, SQL, and storage

| Package | What it does |
| --- | --- |
| [`public/semistructured/leeway`](public/semistructured/leeway) | Columnar data-mapping engine: define a schema once in Go and generate ClickHouse DDL, ingestion code, typed readers, and SQL helpers. |
| [`public/storage/recordstore`](public/storage/recordstore) | Runtime backing generated leeway stores: batched inserts, table setup, cached reads, and ClickHouse execution ([ADR-0100](doc/adr/0100-recordstore-generated-leeway-clickhouse-store.md)). |
| [`public/db/clickhouse/dsl`](public/db/clickhouse/dsl) | ClickHouse SQL parser and rewrite framework: edits spans of the original SQL text via small passes while keeping comments and layout intact ([ADR-0002](doc/adr/0002-nanopass-discipline.md), [ADR-0006](doc/adr/0006-nanopass-environment-and-first-class-pass.md)). |
| [`public/db/fairlead`](public/db/fairlead) | Single outbound SQL gateway: every query leaving the process passes here for classification, logging, or policy checks ([ADR-0367](doc/adr/0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md)). |
| [`public/db/clickhouse/jackstay`](public/db/clickhouse/jackstay) | Plan-driven table sync between ClickHouse servers ([ADR-0259](doc/adr/0259-jackstay-guided-clickhouse-to-clickhouse-sync.md)). |
| [`public/fs/lading`](public/fs/lading) | Filesystem snapshot store: writes any Go `io/fs` tree into ClickHouse tables keyed by `(mount, snapshot, path)` with day-based expiry, SQL and `io/fs` readers, and an SFTP/rclone pipe interface ([ADR-0198](doc/adr/0198-fs-snapshot-store.md)). |
| [`public/streaming/stevedore`](public/streaming/stevedore) · [`public/streaming/persisted/kafka`](public/streaming/persisted/kafka) | Shared framing, retry classification, and ClickHouse writes for streaming ingestion handlers ([ADR-0252](doc/adr/0252-stevedore-routing-failure-and-state-handling-for-framework-driven-ingestion.md)); embedded Kafka client ported from Redpanda Connect's `franz-go` integration ([ADR-0005](doc/adr/0005-streaming-persisted-kafka-from-connect.md)). |
| [`public/semistructured/markdown/mdnotebook`](public/semistructured/markdown/mdnotebook) · [`public/semistructured/markdown/obsidian`](public/semistructured/markdown/obsidian) | Sealed Markdown notebooks that store typed query results beside prose for offline reading ([ADR-0371](doc/adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)); goldmark parser for Obsidian-flavoured Markdown. |

### Applications

Apps under [`apps/`](apps) run unchanged on desktop, headless, appliance, and (where supported) browser-tab hosts:

| App | What it does |
| --- | --- |
| [`apps/play`](apps/play) | Interactive SQL workbench: CTEs act as reactive query nodes watched by tables, plots, maps, graphs, and Kanban boards. |
| [`apps/chat`](apps/chat) | Agentic chat host: runs LLM tool loops over shared app windows under scoped grants and a pre-execution journal. |
| [`apps/notebook`](apps/notebook) · [`apps/sqlapplet`](apps/sqlapplet) | Notebooks written, run and read in one window, by a person or an agent: Markdown with SQL cells whose results are stored beside the text, so a notebook opens without a server and exports as one HTML file; Markdown-defined SQL applets. |
| [`apps/tally`](apps/tally) · [`apps/watchbill`](apps/watchbill) · [`apps/jackstay`](apps/jackstay) | Operational UIs for browsing `lading` snapshots, monitoring `watchbill` jobs, and managing `jackstay` table sync. |
| [`apps/imztop`](apps/imztop) · [`apps/imzrt`](apps/imzrt) | Linux system-resource and Go-runtime monitors fed by boxer's own collectors. |
| [`apps/mdedit`](apps/mdedit) · [`apps/imagescope`](apps/imagescope) · [`apps/terrainscope`](apps/terrainscope) | Markdown editor, 16-bit/float scientific image viewer, and terrain/map explorer; smaller demos and inspectors (`capinspector`, `agentconsole`, `workstatelets`, …) live alongside them. |

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="doc/images/notebook-decisions-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="doc/images/notebook-decisions-fresh.png">
  <img alt="a notebook window reading &quot;What boxer decided, and when&quot;: sentences with figures from queries, and a stacked bar chart of decision records by month" src="doc/images/notebook-decisions-fresh.png">
</picture>

*A notebook over boxer's own decision records, which `boxer markdown ingest` reads into the facts table. The window opens it with `BOXER_NOTEBOOK_SAMPLE=decisions`; [`decisions.md`](public/semistructured/markdown/mdnotebook/samples/decisions.md) is its text.*

### Standalone Go libraries

These packages under [`public/`](public) do not depend on the app stack:

- Version control and routing: [`public/algebraicarch/pushout`](public/algebraicarch/pushout) (patch-based merge engine following Joe Neeman's [ojo](https://github.com/jneem/ojo) with a `pijul` backend interface; see [`pushoutgraph/NOTICE`](public/algebraicarch/pushout/pushoutgraph/NOTICE)) and [`public/analytics/graph/rutter`](public/analytics/graph/rutter) (road-network routing with customizable contraction hierarchies, [ADR-0256](doc/adr/0256-rutter-road-routing-engine-customizable-contraction-hierarchies.md)).
- Analytics, math, and error correction: [`public/analytics/similarity/compression`](public/analytics/similarity/compression) (compression-based similarity metrics NCD and CCC), [`public/math/numerical/finddivisions`](public/math/numerical/finddivisions) and [`public/math/numerical/timeticks`](public/math/numerical/timeticks) (numeric, log, and calendar axis ticks), and [`public/fec`](public/fec) (forward error correction, including `golay24`).
- Science, geospatial, and media: [`public/science/geo/h3`](public/science/geo/h3) (H3 indexing via Rust, WASM, and `wazero`, [ADR-0003](doc/adr/0003-h3-wasm-bridge.md)), [`public/science/geo/swisstopo`](public/science/geo/swisstopo) (Swiss LV95/LV03 to WGS84 transforms, GeoTIFF elevation, and line-of-sight, [ADR-0244](doc/adr/0244-swisstopo-coordinate-udfs.md)), [`public/science/imaging`](public/science/imaging) (16-bit/float image arrays and region statistics, [ADR-0373](doc/adr/0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md)), and [`public/science/audio`](public/science/audio) (audio decoding and PCM/peak extraction, [ADR-0372](doc/adr/0372-audio-output-for-the-browser-hosts-a-host-provided-sink-and-a-side-lane.md)).
- Caching, errors, and utilities: [`public/caching`](public/caching) (read-through batch cache with optional disk L2), [`public/observability/eh`](public/observability/eh) (structured error building and handling), [`public/observability/sysmetrics`](public/observability/sysmetrics) (Linux system-metrics collectors, [ADR-0019](doc/adr/0019-observability-sysmetrics-linux-collector.md)), plus general utilities (`containers`, `ea`, `hashing`, `identity`, `logical`, `parsing`, `slices`, `statespace`, `unsafeperf`).

## Run an app

To try apps with nothing installed, open the [demo page](https://stergiotis.github.io/boxer/).

To run an app locally in a native desktop window, [`rust/imzero2/hmi.sh`](rust/imzero2/hmi.sh) compiles both the Go host and the Rust renderer and launches by alias:

```sh
CLICKHOUSE_ENDPOINT=http://localhost:8123/ rust/imzero2/hmi.sh --launch play
```

- Without a reachable `CLICKHOUSE_ENDPOINT`, apps fall back to in-memory state. Apps that query `clickhouse local` expect `clickhouse` on `PATH`.
- Run `rust/imzero2/hmi.sh --list` to print all available app aliases.
- Building the native Rust renderer needs `rustup`, a C compiler, `pkg-config`, and Wayland/X11 development headers (see [airgapped-build](doc/howto/airgapped-build.md)). Running it needs a Vulkan loader (`libvulkan.so.1`), a GPU driver, and `fontconfig`.
- Profiling, flight recording, and coverage stay off unless you set `HMI_PPROF_ADDR`, `HMI_FLIGHT_RECORDER`, or `HMI_GOCOVERDIR`.

To write your first app from an empty Go module, follow the [first-app tutorial](doc/tutorials/first-app.md).

## Requirements

Minimum supported versions. Older releases are untested and expected to fail.

| Component | Minimum | Enforced by |
| --- | --- | --- |
| Go | **1.27.5** | `go` directive in [`go.mod`](go.mod) ([ADR-0199](doc/adr/0199-adopt-go-1-27.md)). |
| Rust | **1.96** | Highest `rust-version` across [`rust/`](rust) (`rust/imzero2-viewer` needs 1.96; `rust/imzero2` needs 1.95). Shipped builds use each crate's pinned `rust-toolchain` (`1.96.1`) for byte-reproducible outputs ([ADR-0215](doc/adr/0215-retire-mimalloc-reproducible-builds.md)). |
| ClickHouse | **26.8** | `chversion.Floor` in [`public/db/clickhouse/chversion`](public/db/clickhouse/chversion), checked at startup for servers and `clickhouse local`. Needed for `X-ClickHouse-Format` precedence ([ADR-0144](doc/adr/0144-query-engine-adapters.md)) and default-on lightweight `UPDATE` ([ADR-0223](doc/adr/0223-watchbill-durable-work-on-facts.md)). |

**Dynamic glibc on native Rust hosts.** The Go binary compiles statically (`CGO_ENABLED=0` via [`scripts/dev/go-build-env.sh`](scripts/dev/go-build-env.sh)), while native Rust hosts under [`rust/imzero2`](rust/imzero2) link dynamically against the build machine's glibc. Target hosts need the same CPU architecture and a glibc version at least as new as the build host ([ARCHITECTURE §2.4](doc/ARCHITECTURE.md#24-what-the-appliance-adds)). The appliance images avoid this coupling by bundling their matching glibc libraries ([ADR-0206](doc/adr/0206-gokrazy-appliance-image.md)).

### Browser: optional, depending on mode

Boxer needs no browser or web stack to build, test, or run. The desktop host draws in a native window (`winit` and `wgpu` via `eframe`), and CLI commands, tests, and the headless driver (`imzero2 drive`) need no display at all. Neither Go nor native Rust embeds a web view or JavaScript engine. A browser is only needed for remote viewing or browser-tab WebAssembly apps ([ARCHITECTURE §2.8](doc/ARCHITECTURE.md#28-the-modes-side-by-side)).

| Mode | Where the app runs | Viewer requirement |
| --- | --- | --- |
| Desktop | Local machine, native window | None (display server and GPU driver) |
| Headless pixel stream (GPU/CPU rasterised, appliance video) | Server or appliance | Browser with **WebCodecs**, or native Windows viewer in [`rust/imzero2-viewer`](rust/imzero2-viewer) (draft) |
| Headless mesh lane (appliance mesh) | Server or appliance | Browser with **WebGL 2** |
| Tab mode | Browser tab (WebAssembly) | Browser with **WebGL 2** |
| SVG over HTTP, headless driver | Server | None (any HTTP client, or none) |

Browser rows list required capabilities, not tested browser versions.

## Installation

`main` moves fast and tags are cut infrequently, so an unversioned `go get` may pull an old tag missing newer packages. Only `main` gets fixes ([`SECURITY.md`](SECURITY.md)). Pin a commit on `main`:

```sh
go get github.com/stergiotis/boxer@<commit>
```

See [`VERSIONING.md`](VERSIONING.md) for compatibility rules and change notices.

## Building

Boxer builds with no required build tags ([`./tags`](tags) has been empty since [ADR-0212](doc/adr/0212-split-pprof-http-listener.md)), though local commands still pass `-tags="$(cat ./tags)"` so they stay aligned with CI if a tag is ever added ([ENGINEERING_PRACTICES §3](doc/ENGINEERING_PRACTICES.md#3-build-tag-discipline)):

```sh
go build -tags="$(cat ./tags)" ./...
go test  -tags="$(cat ./tags)" ./...
go vet   -tags="$(cat ./tags)" ./...
```

For shipped or byte-comparable binaries, source the shared build environment ([ADR-0215](doc/adr/0215-retire-mimalloc-reproducible-builds.md), [ENGINEERING_PRACTICES §7](doc/ENGINEERING_PRACTICES.md#7-reproducible-builds)):

- `source scripts/dev/go-build-env.sh` before `go build`
- `scripts/dev/rust-repro-env.sh` before `cargo build`

[`./boxer.sh`](boxer.sh) wraps the repo CLI: it sources `go-build-env.sh`, compiles [`public/app`](public/app), and runs it. Execute `./boxer.sh --help` for the full command list (codegen, governance, schema, data catalog, `lading`, `watchbill`, `jackstay`, `fairlead`, `adr`, and more).

## Documentation

Boxer follows [Diátaxis](https://diataxis.fr/) ([ADR-0001](doc/adr/0001-adopt-diataxis.md)) and keeps package docs next to the code (`doc.go`, `example_test.go`, `EXPLANATION.md`, `HOWTO.md`).

| Topic | Start here |
| --- | --- |
| External adoption and tutorials | [`doc/README.md`](doc/README.md), [first app](doc/tutorials/first-app.md), [first leeway table](doc/tutorials/leeway-first-table.md), [`doc/howto/`](doc/howto/) |
| Premises and architecture | [`doc/explanation/why-boxer.md`](doc/explanation/why-boxer.md), [`doc/explanation/positioning-statement.md`](doc/explanation/positioning-statement.md), [`doc/ARCHITECTURE.md`](doc/ARCHITECTURE.md), [`doc/explanation/agentic-layer.md`](doc/explanation/agentic-layer.md) |
| Standards and engineering | [`CODINGSTANDARDS.md`](CODINGSTANDARDS.md), [`doc/DOCUMENTATION_STANDARD.md`](doc/DOCUMENTATION_STANDARD.md), [`doc/ENGINEERING_PRACTICES.md`](doc/ENGINEERING_PRACTICES.md) |
| Quality and benchmarks | [`doc/explanation/iso25010-assessment.md`](doc/explanation/iso25010-assessment.md) (dated measurements), [`doc/explanation/iso25010-temperament.md`](doc/explanation/iso25010-temperament.md) (figure-free), [`doc/trials/`](doc/trials/) |
| Decisions and history | [`doc/adr/INDEX.md`](doc/adr/INDEX.md) (all ADRs with status and date), [`doc/changelog/INDEX.md`](doc/changelog/INDEX.md) |

## Style Conventions

### File Extensions

Boxer uses chained extensions (for example `file.docx.pdf.txt`):

| Suffix | Meaning |
| --- | --- |
| `.out.<ext>` | Generated source code committed to git (for example `myfile.out.go`). |
| `.gen.<ext>` | Source code generated during a build and not committed (for example `myfile.gen.go`). |
| `.idl.go` | FFFI2 Interface Definition Language file written in a subset of Go. |

### Folders

Directory paths grow more specific with depth: `public/analytics/timeseries/matrixprofile` (domain, data shape, algorithm), `public/semistructured/markdown/obsidian`, `public/science/geo/h3`, `public/math/numerical/timeticks`. Leaf package names stay distinctive for IDE autocompletion.

### House names

Major subsystems use nautical names ([ADR-0035](doc/adr/0035-keelson-namespace-introduction.md), [ADR-0204 §SD1](doc/adr/0204-leaflet-map-core-port.md)) so names stay unambiguous in autocompletion and never collide with Go standard-library packages (`lading` instead of `fs`). Packages with established technical names (`fec`, `dsl`) keep them. Register any new house name here:

| Name | Nautical meaning | Role in boxer |
| --- | --- | --- |
| `keelson` | Internal timber along the keel tying floor frames together | Application runtime: [`public/keelson`](public/keelson) ([ADR-0035](doc/adr/0035-keelson-namespace-introduction.md)) |
| `leeway` | Margin of sea-room kept to leeward | Columnar data-mapping engine: [`public/semistructured/leeway`](public/semistructured/leeway) |
| `anchor` | Fixed point a ship rides to | Leeway showcase schema and test fixture: [`public/semistructured/leeway/anchor`](public/semistructured/leeway/anchor) |
| `lading` | Immutable bill of cargo issued per voyage | Filesystem snapshot store: [`public/fs/lading`](public/fs/lading) ([ADR-0198](doc/adr/0198-fs-snapshot-store.md)) |
| `tally` | Cargo count checked against the bill of lading | Browser for the lading store: [`apps/tally`](apps/tally) ([ADR-0200](doc/adr/0200-tally-lading-browser.md)) |
| `portolan` | Navigational chart ruled with rhumb lines | Web-Mercator map widget: [`public/thestack/imzero2/egui2/widgets/portolan`](public/thestack/imzero2/egui2/widgets/portolan) ([ADR-0204](doc/adr/0204-leaflet-map-core-port.md)) |
| `rutter` | Pilot's book of sailing directions and routes | Road-network routing engine: [`public/analytics/graph/rutter`](public/analytics/graph/rutter) ([ADR-0256](doc/adr/0256-rutter-road-routing-engine-customizable-contraction-hierarchies.md)) |
| `watchbill` | Roster assigning crew duties per watch | Durable jobs claimed by conditional write: [`public/keelson/runtime/watchbill`](public/keelson/runtime/watchbill) ([ADR-0223](doc/adr/0223-watchbill-durable-work-on-facts.md)) |
| `stevedore` | Dockworker loading and verifying cargo against a manifest | Routing, failure handling, and writes for streaming ingestion: [`public/streaming/stevedore`](public/streaming/stevedore) ([ADR-0252](doc/adr/0252-stevedore-routing-failure-and-state-handling-for-framework-driven-ingestion.md)) |
| `jackstay` | Cable rigged between two ships to haul loads across | Guided table sync between ClickHouse servers: [`public/db/clickhouse/jackstay`](public/db/clickhouse/jackstay) ([ADR-0259](doc/adr/0259-jackstay-guided-clickhouse-to-clickhouse-sync.md)) |
| `fairlead` | Fitting guiding a line through one controlled point | Single outbound SQL gateway: [`public/db/fairlead`](public/db/fairlead) ([ADR-0367](doc/adr/0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md)) |

### Glossary

| Term | Meaning |
| --- | --- |
| `e2e` | End-to-end. |
| `ea` | Input/output; kept distinct from Go's `io` package. |
| `fec` | Forward error correction. |
| `inst` | Method receiver name (equivalent to `self` or `this`). |
| `vcs` | Version control system (`git`, `svn`, `hg`, …). |

## Compliance

A CI gate generates a CycloneDX SBOM with `cyclonedx-gomod` and checks third-party licences against project policy ([ADR-0004](doc/adr/0004-license-gate-cyclonedx.md)). Inline ports, the bundled `h3.wasm` licence chain, and policy rules are listed in [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md); [`NOTICE`](NOTICE) holds project attribution.

## Contributing

Third-party contributions are not accepted.

## AI Codegen Declaration

Code and documentation up to commit [`aa78183`](https://github.com/stergiotis/boxer/commit/aa78183adc2de0b0266d34f476b543d122af04a7) are 100% human-authored; later commits include substantial LLM assistance. Git `Co-Authored-By` trailers are the provenance record, summarised by `boxer gov repo authorship`. Earlier revisions marked AI-assisted files with `llm_generated_*` build tags, which were retired once they stopped representing a useful build ([ADR-0083](doc/adr/0083-retire-llm-generated-build-tags.md)).

## License

The MIT License (MIT) 2023-2026, [Panos Stergiotis](https://github.com/stergiotis/). See [`LICENSE`](LICENSE) for full terms.
