---
type: explanation
audience: contributors and integrators deciding how to run boxer and where its data lives
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-11-11
---

> This page is an overview; where it and an ADR disagree, the ADR wins. Exact
> measurements and dated benchmarks live in the cited ADRs and under
> [doc/trials/](./trials/README.md).

# Boxer architecture

Boxer is a data-engineering toolkit and app stack on ClickHouse, written in Go
with a Rust-rendered UI ([README](../README.md),
[why-boxer](./explanation/why-boxer.md)). This page covers the two things a
deployment has to decide first:

1. **How the UI reaches users:** deployment modes, from a local desktop window
   to a browser tab or a small appliance image (§2).
2. **Where data lives:** the two ClickHouse engines, the `boxer.*` tables,
   ephemeral datasets, filesystem snapshots, background jobs, and the agentic
   runtime (§3 to §5).

One Go process hosts the apps, message bus, and data paths. A Rust client
beside it handles rendering only. External tools (`clickhouse-local`, `ffmpeg`,
`rclone`) run over pipes, and one ClickHouse server holds all durable data. The
same Go app code runs on a desktop, in a browser (via WebAssembly or a
WebSocket stream), or inside a GPU-free appliance image, and all durable
records use one queryable table layout.

Three design rules hold across every mode:

- **One app source for every host.** A keelson app implements four methods
  (`Manifest`, `Mount`, `Frame`, `Unmount`). The host decides where and how to
  render it ([ADR-0026 §SD8](./adr/0026-app-runtime-and-capability-subjects.md)),
  so switching deployment modes in §2 requires no app changes.
- **Rust renders and holds no app state.** Go owns the apps, message bus, data
  paths, and network policy. Rust decodes a per-frame opcode stream and paints
  it.
- **Two ClickHouse engines with no shared state.** Short-lived
  `clickhouse-local` workers answer fast interactive and introspection queries,
  while one ClickHouse server stores everything durable
  ([§3.1](#31-two-engines-no-shared-state)).

## 1. The stack at a glance

```text
                    a seat · a browser · an agent · an rclone client
                      ▲ window     ▲ WebSocket: video | meshes | a11y tree     ▲ SFTP over a pipe
                      │            │                                           │
 ┌────────────────────┴────────────┴────────────────────────────────┐          │
 │ Rust process — the imzero2 client (egui)                         │          │
 │   FFFI2 interpreter ─▶ egui pass ─▶ one host loop per build:     │          │
 │   desktop window | headless carrier (+ wgpu or CPU rasterizer,   │          │
 │   + ffmpeg subprocess, or mesh lane) | SVG export | browser wasm │          │
 └────────────────────────────────▲─────────────────────────────────┘          │
                                  │ FFFI2: opcode stream down, Sync readback up│
                                  │ (stdin/stdout pipes, or WASM worker memory)│
 ┌────────────────────────────────┴────────────────────────────────────────────┴──────────────────┐
 │ Go process — the keelson host                                                                  │
 │   apps/ (play · chat · notebook · sqlapplet · tally · watchbill · imztop · …) ─▶ windowhost    │
 │   bus (inprocbus or natsbus) ── capabilities = subject filters ── brokers & services:          │
 │      fs · clipboard · persist · ad-hoc datasets · tasks · watchbill · agent dispatcher         │
 │   facts store ──▶ boxer.facts    introspection: keelson('…') tables, /table and /query (HTTP)  │
 │   fairlead (single outbound SQL gateway) ──▶ chlocal pool (pipes) & ClickHouse server (HTTP)   │
 │   lading snapshot store ◀──▶ rclone (stdio SFTP pipes)                                         │
 └──────────────┬───────────────────────────────────────────────┬─────────────────────────────────┘
                ▼ HTTP :8123 — Arrow IPC in, ArrowStream out    ▼ spawn; SQL on stdin, bytes out
      ClickHouse server: the boxer.* tables           clickhouse-local workers: ephemeral
```

Four process boundaries separate the stack:

| Boundary | What crosses it | ADRs |
| --- | --- | --- |
| Go ⇄ Rust, **FFFI2** (pipes natively; worker memory in tab mode) | One batched opcode stream per frame down, `Sync()` readback up, lock-step per frame | [ADR-0024](./adr/0024-imzero2-remote-access-browser-viewer.md), [ADR-0062](./adr/0062-imzero2-render-cadence.md), [ADR-0263](./adr/0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md) |
| Go ⇄ ClickHouse server, **HTTP** (via `fairlead`) | Arrow IPC bulk inserts and `FORMAT ArrowStream` reads; one statement per request | [ADR-0089](./adr/0089-rowdml-serialization-clickhouse-native-ingestion.md), [ADR-0184 §SD2](./adr/0184-sysmetrics-persistence-tee.md), [ADR-0367](./adr/0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md) |
| Go ⇄ `clickhouse-local`, Rust ⇄ `ffmpeg`, boxer ⇄ `rclone` (**pipes**) | SQL in / bytes out; BGRA frames in / video stream out; SFTP in either direction | [ADR-0028](./adr/0028-chlocal-low-latency-sql-cap.md), [ADR-0088](./adr/0088-imzero2-runtime-codec-pipeline-and-viewer-capabilities.md), [ADR-0198](./adr/0198-fs-snapshot-store.md) |
| Rust ⇄ browser (**one WebSocket**) | `0x01` video chunk, `0x02` protobuf input, `0x03` session control and a11y, `0x04` mesh frame; viewer page on port + 1 | [ADR-0024 §SD6](./adr/0024-imzero2-remote-access-browser-viewer.md), [ADR-0128](./adr/0128-imzero2-mesh-draw-stream-codec-lane.md) |

Three Go entry points run the stack: [`public/thestack/cmd/imzero2`](../public/thestack/cmd/imzero2) is the native GUI host (`imzero2 demo --launch <app>`), [`public/thestack/cmd/imzero2tab`](../public/thestack/cmd/imzero2tab) bundles and serves the WebAssembly browser-tab host, and [`public/app`](../public/app) is the `boxer` CLI for daemons, code generators, schema tools, and lint gates. The shared runtime lives in [`public/keelson`](../public/keelson) (`runtime/`, `data/`, `security/`). Apps in [`apps/`](../apps) are hosted by `keelson` and never imported by it ([ADR-0035](./adr/0035-keelson-namespace-introduction.md)).

### 1.1 What a mode is made of

Every deployment mode in §2 pairs the same Go app code with a different Rust
host loop, chosen at compile time via Cargo features and at runtime via
environment variables. Apps cannot tell which loop they run behind.

| Build (`rust/imzero2`) | Host loop | Who rasterizes | Host requirements | Build script |
| --- | --- | --- | --- | --- |
| `desktop` (default, with `inspection`) | `eframe` + `winit` window | GPU via `wgpu` | Display server, GPU / Vulkan driver | [`build_rust.sh`](../rust/imzero2/build_rust.sh) |
| `headless_soft` | WebSocket carrier | CPU (`egui_software_backend` on rayon pool) | Minimal glibc libs; `ffmpeg` for video | [`build_rust_headless_soft.sh`](../rust/imzero2/build_rust_headless_soft.sh) |
| `headless` | WebSocket carrier, mesh lane only | Browser WebGL 2 painter | Binary + glibc only | [`build_rust_headless_mesh.sh`](../rust/imzero2/build_rust_headless_mesh.sh) |
| `browser` (`wasm32-unknown-unknown` cdylib) | JS Web Worker bridge | Browser WebGL 2 painter | Static HTTP files; browser with WebGL 2 | [`build_rust_browser.sh`](../rust/imzero2/build_rust_browser.sh) |

A dual `desktop`+`headless` build switches to headless when `IMZERO2_HEADLESS=1`
(ADR-0024 §SD1). On carrier hosts, `IMZERO2_HEADLESS_CODEC` selects `h264`,
`vp9`, `av1`, `av1-444`, or `mesh`. When unset, `CodecLane::best` probe-encodes
sample frames and falls back to `mesh` if no video encoder works
([ADR-0088 §SD5](./adr/0088-imzero2-runtime-codec-pipeline-and-viewer-capabilities.md),
[ADR-0128](./adr/0128-imzero2-mesh-draw-stream-codec-lane.md)). The dev script
[`rust/imzero2/hmi_headless.sh`](../rust/imzero2/hmi_headless.sh) picks the
matching build automatically, and all runtime variables are documented in
[doc/env-vars.md](./env-vars.md).

### 1.2 Where network I/O lives

Go owns outbound network and process policy:

- HTTP proxy settings, TLS trust, timeouts, and permission checks
  ([ADR-0026 §SD10](./adr/0026-app-runtime-and-capability-subjects.md)).
- External binary lookup through [`public/extbin`](../public/extbin)
  ([ADR-0118](./adr/0118-extbin-external-process-chokepoint.md)).
- Every outbound SQL statement through [`public/db/fairlead`](../public/db/fairlead)
  ([ADR-0367](./adr/0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md)).
- Basemap tile fetching via the Go-side
  [`public/thestack/imzero2/egui2/widgets/portolan`](../public/thestack/imzero2/egui2/widgets/portolan)
  widget ([ADR-0204](./adr/0204-leaflet-map-core-port.md)).

Only two external edges stay in Rust: the headless carrier's WebSocket server
(`tokio`), and the optional `ffmpeg` subprocess located via
`IMZERO2_FFMPEG_BIN` (outside Go's `extbin` registry).

Moving map tiles to Go ([ADR-0204](./adr/0204-leaflet-map-core-port.md)) and
removing `mimalloc` ([ADR-0215](./adr/0215-retire-mimalloc-reproducible-builds.md))
dropped `reqwest`, `rustls`, `ring`, `hyper`, and all C-compiling crates from
the headless Rust build, removing the blocker for a future musl-static
appliance image (`ADR-0206` M4).

## 2. Operation modes

Three choices place every mode: **who rasterizes** (GPU, CPU, browser WebGL 2,
or nobody), **what leaves the host** (nothing, video, triangle meshes, SVG, or
an accessibility tree), and **where the app runs** (local desktop, Linux
server, gokrazy appliance, or browser tab).

```text
                    rasterized on the host by …         rasterized in browser / nowhere
                    ───────────────────────────         ───────────────────────────────
   what leaves      GPU (wgpu)        CPU (software)    WebGL 2 / no rasterizer
   the host
   ────────────────────────────────────────────────────────────────────────────────────
   nothing          §2.1 desktop      —                 §2.7 browser tab (WASM)
   video/WebSocket  —                 §2.3 headless     —
                                      soft (server OS)
                                      §2.6 appliance
                                      pixel stream
   meshes/WebSocket —                 —                 §2.2 headless mesh (server OS)
                                                        §2.5 appliance mesh
   a11y tree        —                 —                 §2.7 headless carrier test driver
                                                        (imzero2 drive)
```

### 2.1 Desktop

```text
   local seat: display server (Wayland or X11) + GPU
   ┌───────────────────────┐   FFFI2, pipes     ┌────────────────────────────────────┐
   │ Go — keelson host     │ ─────────────────▶ │ Rust — imzero2 client              │
   │ apps · bus · brokers  │ ◀───────────────── │ eframe + winit + wgpu → window     │
   │ facts · chlocal · …   │   Sync readback    │ egui_mcp on 127.0.0.1:5719 (opt-in)│
   └───────────┬───────────┘                    └────────────────────────────────────┘
               │ HTTP (fairlead)                             ▲ input from compositor
               ▼
   ClickHouse server · clickhouse-local workers
```

The baseline mode: Go spawns the Rust client, FFFI2 runs over stdin/stdout
pipes, and Rust draws directly to a native window. Nothing leaves the machine.

- **Pros:** lowest input-to-photon latency (no encoding or network hop), full
  GPU access, opt-in widget-tree inspection via `EGUI_INSPECTION=1`
  ([egui-mcp](./howto/egui-mcp.md)), and a simple single-user local boundary.
- **Cons:** requires a compositor and GPU driver stack; continuous rendering
  can waste CPU when occluded (use `IMZERO2_RENDER_CADENCE=reactive` to avoid
  it, [ADR-0062](./adr/0062-imzero2-render-cadence.md)).
- **Launch:** [`rust/imzero2/hmi.sh`](../rust/imzero2/hmi.sh).

### 2.2 Headless mesh (remote access, `headless`)

```text
   server OS (systemd), no GPU, no ffmpeg
   ┌────────────────┐ FFFI2 ┌──────────────────────────────────────────────────────┐
   │ Go host        │ ◀───▶ │ Rust headless host (`--features headless`)           │
   │ apps · keelson │       │  egui ─▶ tessellate ─▶ serialize meshes ─▶ WsCarrier │
   └────────────────┘       └────────────────────▲─────────────────────────────────┘
                                                 │ WebSocket (meshes · input · session)
                            ┌────────────────────┴────────────────────────────┐
                            │ browser: single-file viewer page (port + 1)     │
                            │ WebGL 2 mesh painter; DOM → protobuf            │
                            │ 1 active viewer + N passive (server roster)     │
                            └─────────────────────────────────────────────────┘
```

[ADR-0024](./adr/0024-imzero2-remote-access-browser-viewer.md) and
[ADR-0128](./adr/0128-imzero2-mesh-draw-stream-codec-lane.md) run the Go and Rust
pair on a server with no window system, no GPU, and no `ffmpeg`. Rust
tessellates `egui` output into triangle meshes and streams them over WebSocket
to a single-file WebGL 2 browser viewer. A server-side roster coordinates one
active and N passive viewers
([ADR-0086](./adr/0086-imzero2-active-passive-viewers-and-roster.md)).

- **Pros:** server-hosted apps reachable from any WebGL 2 browser, very low
  host CPU and zero GPU/encoder stack, multi-user viewing on one stream.
- **Cons:** bursty network traffic on full redraws; **authentication and TLS
  are accepted ([ADR-0082](./adr/0082-imzero2-remote-session-auth-tls.md)) but
  unbuilt**. The carrier blocks non-loopback binds by default and checks
  same-origin on WebSocket upgrades, so remote access needs an authenticating
  TLS reverse proxy in front.
- **Launch:** `IMZERO2_HEADLESS_CODEC=mesh`
  [`rust/imzero2/hmi_headless.sh`](../rust/imzero2/hmi_headless.sh); deploy
  notes in
  [launch-apps-non-interactively](./howto/launch-apps-non-interactively.md) and
  [ADR-0085](./adr/0085-imzero2-demo-pull-build-atomic-deploy.md).

### 2.3 Headless CPU (`headless_soft`)

```text
   server OS (systemd), no GPU, ffmpeg on PATH or pinned
   ┌────────────────┐ FFFI2 ┌──────────────────────────────────────────────────────────┐
   │ Go host        │ ◀───▶ │ Rust headless host (`--features headless_soft`)          │
   │ apps · keelson │       │  egui ─▶ CPU raster (rayon) ─▶ BGRA                      │
   └────────────────┘       │  ─▶ mailbox (depth 1) ─▶ ffmpeg ─▶ NUT ─▶ WsCarrier      │
                            └────────────────────▲─────────────────────────────────────┘
                                                 │ WebSocket (video · input · session)
                            ┌────────────────────┴────────────────────────────┐
                            │ browser: single-file viewer page (port + 1)     │
                            │ WebCodecs VideoDecoder → canvas; DOM → protobuf │
                            │ 1 active viewer + N passive (server roster)     │
                            └─────────────────────────────────────────────────┘
```

This mode uses the same WebSocket carrier and viewer roster as §2.2, adding a
multi-threaded CPU software rasterizer (the vendored
[`rust/imzero2/vendor/egui_software_backend`](../rust/imzero2/vendor/egui_software_backend),
running on a bounded rayon thread pool;
[ADR-0205](./adr/0205-imzero2-cpu-rasterized-pixel-host.md)) feeding an
external `ffmpeg` encoder over a depth-1 mailbox to a WebCodecs browser. Codec
selection picks hardware (`h264_vaapi`) or software (`libopenh264`, VP9, AV1)
at runtime
([ADR-0088](./adr/0088-imzero2-runtime-codec-pipeline-and-viewer-capabilities.md);
see [AMD hardware video encoding](./howto/amd-hardware-video-encoding.md)). The
binary needs no GPU, Vulkan loader, driver ICD, or Mesa, only minimal glibc
libraries and `ffmpeg`.

- **Pros:** pixel output with no GPU stack, steady encoder-paced bandwidth,
  optional VAAPI hardware video encode, fast enough for interactive frames, and
  closely matching `wgpu` output (benchmarks and pixel-match figures in
  ADR-0205).
- **Cons:** uses noticeably more client RAM than the mesh lane and adds video
  encode/decode latency; needs `ffmpeg`; texture cache keys on texture ID only;
  same ADR-0082 auth/TLS caveat as §2.2.
- **Launch:** [`rust/imzero2/hmi_headless.sh`](../rust/imzero2/hmi_headless.sh).

### 2.4 What the appliance adds

[ADR-0206](./adr/0206-gokrazy-appliance-image.md) packages `headless_soft` into
small, bootable x86-64 [gokrazy](https://gokrazy.org/) images under
[showcase/gokrazy](../showcase/gokrazy/README.md). Two base images isolate
`ffmpeg` (differing by that single file, so one serves meshes and the other
serves H.264 video). A third image adds `clickhouse-local` to run `play`.

```text
   boxer-soft.img (mesh only)               boxer-soft-video.img (+ static ffmpeg)
   ┌──────────────────────────────────┐     ┌──────────────────────────────────┐
   │ gokrazy kernel + init (A/B roots)│     │ gokrazy kernel + init (A/B roots)│
   │ Go host (CGO_ENABLED=0)          │     │ Go host (CGO_ENABLED=0)          │
   │ imzero2-client (headless_soft)   │     │ imzero2-client (headless_soft)   │
   │ /lib64 glibc libs + fonts        │     │ /lib64 glibc libs + fonts        │
   │ (no ffmpeg) ─▶ auto-selects mesh │     │ static ffmpeg ─▶ H.264/openh264  │
   └──────────────────────────────────┘     └──────────────────────────────────┘

   boxer-soft-play.img = boxer-soft-video + /usr/bin/clickhouse on A/B roots
                         + CLICKHOUSE_ENDPOINT pointing at an external server
```

Go compiles statically (`CGO_ENABLED=0`). The Rust renderer still links
dynamically against glibc, so the image copies its required shared libraries
into `/lib64` (a static musl build is deferred to ADR-0206 M4). Static `ffmpeg`
is built from pinned source tarballs via
[`scripts/dev/build-static-ffmpeg.sh`](../scripts/dev/build-static-ffmpeg.sh)
([ADR-0095](./adr/0095-airgapped-build-bundle.md)). Because a static binary
cannot load hardware VAAPI drivers, it always encodes in software with
`libopenh264`. In `boxer-soft-play`, `clickhouse-local` lives on the read-only
A/B roots for local introspection and ad-hoc datasets, while `CLICKHOUSE_ENDPOINT`
targets an external ClickHouse server (QEMU boot and query results are recorded
in ADR-0206).

**Network exposure:** the appliance images bind `0.0.0.0:8089` without auth or
TLS (`IMZERO2_HEADLESS_INSECURE_EXPOSE`). That is safe only inside QEMU
user-mode networking; any real network needs ADR-0082 or an authenticating
reverse proxy.

### 2.5 Appliance mesh lane (`boxer-soft`)

```text
   appliance                                                     browser
   ┌────────────────────────────────────────┐   0x04 WebSocket  ┌──────────────────────────┐
   │ Go host ─FFFI2─▶ Rust: egui tessellate │ ────────────────▶ │ WebGL 2 painter          │
   │   ClippedPrimitive + TexturesDelta     │                   │ content-addressed buffers│
   │   hash & dedup; font atlas = texture   │ ◀──────────────── │ rasterizes at viewer DPR │
   └────────────────────────────────────────┘   0x02 input      └──────────────────────────┘
   low idle bandwidth · deduplicated mesh updates · font atlas sent once on connect
```

Instead of rendering pixels on the server,
[ADR-0128](./adr/0128-imzero2-mesh-draw-stream-codec-lane.md) (accepted)
streams `egui`'s tessellated triangle meshes (`ClippedPrimitive`) and texture
updates (`TexturesDelta`) directly to a WebGL 2 renderer in the browser. Mesh
bodies are hashed and deduplicated per connection, so the server does neither
rasterization nor video encoding (sub-millisecond host cost per frame;
benchmarks in ADR-0128).

- **Pros:** no GPU, Mesa, or `ffmpeg` on the host (a fraction of the host CPU
  of software video), sharp text rendered at the browser's native DPI, and no
  encode/decode latency.
- **Cons:** bandwidth spikes when the whole screen changes at once (best suited
  to a LAN until the M4 bandwidth guard lands; figures in ADR-0128); minor
  pixel differences vs. `wgpu`; custom raw-GPU callback widgets
  (`Primitive::Callback`) cannot run here.
- **Status:** shipped (`IMZERO2_HEADLESS_CODEC=mesh`,
  [`meshlane.rs`](../rust/imzero2/src/imzero2/meshlane.rs)).

### 2.6 Appliance pixel stream (`boxer-soft-video`)

Adds a static `ffmpeg` binary to `boxer-soft`. The CPU rasterizer from §2.3
feeds `libopenh264` over a pipe, and the carrier streams H.264 access units to
WebCodecs browsers.

- **Pros:** works in WebCodecs browsers without WebGL 2, keeps bandwidth
  rate-controlled regardless of scene churn, produces server-side pixels
  identical to saved captures, and shares one stream across passive viewers.
- **Cons:** software H.264 encoding runs on every frame (significant CPU
  overhead; figures in ADR-0128), adds encode/decode latency, and pulls in a
  C build for static `ffmpeg`.
- **Status:** shipped and QEMU-verified (ADR-0206).

### 2.7 Browser tab mode and non-interactive lanes

- **Browser tab mode (WebAssembly):**
  [ADR-0077](./adr/0077-keelson-browser-wasm-execution.md),
  [ADR-0263](./adr/0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md),
  and [ADR-0278](./adr/0278-tab-mode-for-downstream-apps.md) compile both the
  Go app host (`wasip1` reactor via `public/thestack/cmd/imzero2tab`) and the
  Rust `egui` interpreter (`wasm32-unknown-unknown` cdylib) into one Web
  Worker, posting ADR-0128 mesh frames to the page's WebGL 2 canvas. No native
  process runs behind the tab. ClickHouse is reached through an optional
  same-origin `/ch/` proxy, and static bundles can run completely offline with
  in-memory demo data. Tab mode does not have native host services
  (`clickhouse-local`, local files, `watchbill` workers, or OS subprocesses);
  see [imzero2-in-the-browser](./howto/imzero2-in-the-browser.md).
- **Headless test driver:**
  [ADR-0154](./adr/0154-headless-carrier-tree-and-driver.md) exposes the
  accessibility tree and coordinate-free actions (`click`, `type`, `drag`,
  `capture`) on channel `0x03` of any headless host. `imzero2 drive`
  ([`public/thestack/imzero2/carrierclient`](../public/thestack/imzero2/carrierclient))
  runs automated test scenes with no compositor, resolving the same widget node
  IDs as desktop `egui-mcp`.
- **Withdrawn:** in-process RDP/EGFX head
  ([ADR-0081](./adr/0081-imzero2-headless-rdp-egfx-head.md), withdrawn).

### 2.8 The modes, side by side

| | §2.1 Desktop | §2.2 Headless mesh | §2.3 Headless CPU | §2.5 Appliance mesh | §2.6 Appliance video | §2.7 Browser tab |
| --- | --- | --- | --- | --- | --- | --- |
| **App runs in** | Local Go + Rust | Server Go + Rust | Server Go + Rust | Appliance Go + Rust | Appliance Go + Rust | Browser Web Worker (WASM) |
| **Rasterized by** | Local GPU | Browser WebGL 2 | Server CPU | Browser WebGL 2 | Appliance CPU | Browser WebGL 2 |
| **Leaves the host** | Nothing | Meshes + input | Video + input | Meshes + input | Video + input | Nothing (optional `/ch/` HTTP) |
| **Viewer needs** | Native seat | WebGL 2 | WebCodecs | WebGL 2 | WebCodecs | WebGL 2 |
| **Host needs** | Compositor + GPU | Minimal glibc | Minimal glibc + `ffmpeg` | Small appliance image | Small image + `ffmpeg` | Static files (or dev proxy) |
| **Host CPU / frame** | Low (GPU) | Very low (no raster/encode) | Low CPU + encode | Very low (no raster/encode) | Low CPU + software encode | Client CPU (in tab) |
| **Network traffic** | None | Low idle; bursty on full redraws | Encoder-paced | Low idle; bursty on full redraws | Encoder-paced | One-time WASM download |
| **Multi-viewer** | No | 1 active + N passive | Same | Same | Same | Per-tab independent |
| **Auth / TLS** | N/A | ADR-0082 unbuilt; bind gate active | Same | Same (QEMU-only) | Same (QEMU-only) | Reverse proxy |
| **Primary ADRs** | ADR-0024 | ADR-0024, 0086, 0128 | ADR-0024, 0088, 0205 | ADR-0128, 0206 | ADR-0206 | ADR-0077, 0263, 0278 |

In practice: use desktop on a workstation; headless mesh on a server or
appliance for lowest host CPU on a LAN; headless CPU when steady bandwidth,
VAAPI hardware encode, or non-WebGL 2 clients matter; and browser tab mode for
zero-install client-side sharing.

## 3. Data architecture

### 3.1 Two engines, no shared state

```text
 ┌─────────────────────────────── the keelson host ────────────────────────────────┐
 │  runtime.ch.local.exec.<pool> ──▶ chlocal pool: warm clickhouse-local workers   │
 │     (opt-in blake3 result cache)   one-shot over stdin/stdout; no persistence   │
 │  introspection /query (chhttp) ──▶ temp tables for keelson('…') & ad-hoc URLs   │
 │                                                                                 │
 │  fairlead (outbound SQL gateway) ──▶ chclient (HTTP :8123) ──▶ storeexec        │
 │     ▲ facts store · record stores · play · watchbill · lading · agent queries   │
 └─────┼───────────────────────────────────────────────────────────────────────────┘
       ▼
   ClickHouse server (single instance) — all durable boxer.* tables
```

**`chlocal`** ([ADR-0028](./adr/0028-chlocal-low-latency-sql-cap.md)) keeps a
small pool of pre-spawned `clickhouse-local` workers waiting on stdin. Each
query writes `<SQL> FORMAT <fmt>;`, closes stdin, reads stdout, and lets the
worker exit, leaving behind no session state, no open socket, and no files.
Keeping warm workers removes cold-start latency on interactive queries
(benchmarks in ADR-0028 M0). Pool size, concurrency, per-worker memory, result
size, and opt-in cache TTL are all bounded by default.

**The ClickHouse server** talks HTTP through
[`public/db/clickhouse/chclient`](../public/db/clickhouse/chclient) and
[`public/keelson/data/storeexec`](../public/keelson/data/storeexec), using
Arrow IPC for bulk inserts and `FORMAT ArrowStream` for streaming reads (one
statement per HTTP request). The in-process `/query` endpoint implements the
same HTTP dialect via [`public/db/clickhouse/chhttp`](../public/db/clickhouse/chhttp)
([ADR-0133](./adr/0133-chhttp-server-dialect-and-param-binding.md)) so `play`
uses one protocol for both engines.

**Single-server assumption:** boxer expects **one** ClickHouse server, not a
replicated cluster
([ADR-0319 §SD1](./adr/0319-tagged-id-streams-leased-through-one-row-on-the-one-clickhouse-server.md)).
Single-row compare-and-set updates (`watchbill` job claims and `idlease`
allocations) depend on that guarantee for linearizability, and nothing checks
it at runtime against a replicated cluster.

| Workload | Engine |
| --- | --- |
| `play` and `sqlapplet` queries | ClickHouse server by default; in-process plane when touching only `keelson('…')` tables (§3.4) |
| `keelson('…')` introspection and ad-hoc datasets | `chlocal` via the in-process plane |
| Durable facts, app state, jobs, metrics tee, `lading` snapshots | ClickHouse server (unit tests may use `clickhouse-local`) |
| Scratch reads (`file()`, `url()`, `s3()`, `system.*`) | `chlocal` |

### 3.2 What is durable: the `boxer.*` tables

Durable data lives in one ClickHouse database, `boxer`, and most tables share
the leeway facts layout:

| Table(s) | Contents | Written by | Layout and lifecycle | ADRs |
| --- | --- | --- | --- | --- |
| `boxer.facts` | Append-only audit and telemetry trail: grants, logs, heartbeats, launches, query runs, sysmetrics tee, `lading` policies, agent journal, ingested docs | [`public/keelson/runtime/factsstore/chstore`](../public/keelson/runtime/factsstore/chstore), facts-bound generated stores, refreshable MV | Leeway facts layout; `MergeTree PARTITION BY toYYYYMM(ts) ORDER BY ts` (`BOXER_FACTS_ENGINE`); leased row IDs; no default TTL | [ADR-0026 §SD6](./adr/0026-app-runtime-and-capability-subjects.md), [ADR-0184](./adr/0184-sysmetrics-persistence-tee.md), [ADR-0397](./adr/0397-the-facts-tables-partition-key-row-id-and-engine-clause.md) |
| `boxer.persiststate` | Mutable app state (values, workingsets, column widths): newest row wins, tombstone deletes | Generated store [`public/keelson/runtime/persist/persiststore`](../public/keelson/runtime/persist/persiststore) | Own `TableDesc` with `u8` lifecycle + generated state view; `ORDER BY (id, ts)` | [ADR-0105](./adr/0105-keelson-adopts-generated-record-stores.md) |
| `boxer.watchbill`, `boxer.watchbillevent` | Durable background jobs (claimed via guarded lightweight `UPDATE`) and append-only state transitions | [`public/keelson/runtime/watchbill`](../public/keelson/runtime/watchbill) | Store-owned facts-layout tables; liveness joined with heartbeats in `boxer.facts` | [ADR-0223](./adr/0223-watchbill-durable-work-on-facts.md) |
| `boxer.fsmeta`, `boxer.fsdata`, `boxer.fssnap` | Filesystem snapshot store (§3.6) | Generated stores in [`public/fs/lading`](../public/fs/lading) | Store-owned facts-layout tables; `ORDER BY (mount, snapshot, path)`; expiry-day partitions + `TTL` | [ADR-0198](./adr/0198-fs-snapshot-store.md) |
| `boxer.mv_queryruns` | Refreshable MV periodically pulling `queryrunsd`'s `/pull` into `boxer.facts` | Reconciled at boot by [`public/keelson/runtime/queryrunsvc`](../public/keelson/runtime/queryrunsvc) | MV over `url(…, 'ArrowStream')` | [ADR-0115](./adr/0115-query-observability-data-plane-strategy.md) |
| `boxer.idlease`, `boxer.idkey` | Tagged ID-stream leases (`rowcas`) and natural-key to ID interning directory | [`public/identity/identgen/leased/rowalloc`](../public/identity/identgen/leased/rowalloc) and [`public/identity/identgen/leased/rowintern`](../public/identity/identgen/leased/rowintern) | Plain `MergeTree` tables created during facts setup | [ADR-0319](./adr/0319-tagged-id-streams-leased-through-one-row-on-the-one-clickhouse-server.md), [ADR-0405](./adr/0405-every-id-in-the-facts-table-is-minted-and-a-natural-key-resolves-to-one-id-on-the-server.md) |
| `boxer.tables_*` | Data catalog: discovered tables classified opaque vs. leeway, restoration payloads, compatibility | `boxer datacatalog` | Plain columns; rebuilt per run | [ADR-0170](./adr/0170-data-catalog-competence.md) |

Three queryable sources live outside ClickHouse tables: `keelson('…')`
providers (`env`, `apps`, `windows`, `tasks`, `watchbill`, `sql_passes`, …)
materialize Arrow streams on demand over loopback HTTP or `chlocal` temp tables
([ADR-0094](./adr/0094-keelson-introspection-tables.md)); ad-hoc datasets
(§3.5) live in ephemeral encrypted files; and sealed notebooks (`mdnotebook`,
[ADR-0371](./adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md))
embed computed query results directly in Markdown files for offline reading.

### 3.3 Why "facts-shaped", and what a generated record store is

Every leeway table has two parts:

- A fixed **backbone** of common columns (`id`, `naturalKey`, `ts`, `expiresAt`
  in `boxer.facts`).
- A **payload** of typed column groups called **sections** (strings/symbols,
  booleans, integers, floats, arrays, foreign keys).

Instead of running `ALTER TABLE` to add a new column for every attribute,
values are written into the section matching their type and tagged with
registry-minted **membership IDs** that say what each value means. In Go, you
write a plain struct with `lw:` tags mapping fields to `(section, membership)`
slots, and the code generator produces the physical column names, Arrow codecs,
and SQL read helpers.

Because of this layout, **adding a new durable record type takes a Go struct
and vocabulary entries, never a schema migration**. New types automatically
work with shared SQL read macros (`LW_*`), Arrow codecs, bus codecs, and `play`
views ([leeway-sql-read-surface](./explanation/leeway-sql-read-surface.md)).

A **generated record store**
([ADR-0100](./adr/0100-recordstore-generated-leeway-clickhouse-store.md),
[ADR-0105](./adr/0105-keelson-adopts-generated-record-stores.md)) turns those
structs into ClickHouse DDL, an Arrow writer, a `Begin/Add/Commit` API, typed
readers, and an optional state view. Stores pick one of two bindings:

- **Facts-bound:** writes rows directly into the shared `boxer.facts` table
  (whose DDL is owned by `chstore`). Used for append-only trails, metrics, and
  mount policies.
- **Store-owned:** creates its own ClickHouse table in the same facts layout.
  That keeps all leeway tooling while letting the subsystem choose its own
  primary key, partitioning, indexes, and `TTL` (used by `persiststate`,
  `watchbill`, and `lading`). On `lading`, keeping the facts layout roughly
  doubles insert time compared to a bespoke table while adding negligible extra
  disk space for unused columns (measurements in
  [fs-snapshot-store M0 trial](./trials/fs-snapshot-store-m0/README.md)).

**Where to put new data:** append-only history goes to `boxer.facts`, and
mutable newest-wins state goes to `boxer.persiststate` (ADR-0105). New
persistent app state should use a typed kind on `persiststate` rather than
opaque byte blobs on `runtime.persist.*`
([ADR-0148](./adr/0148-app-workingsets.md)).

### 3.4 The query path

```text
 buffer (play editor · sqlapplet first sql fence · notebook collect)
   │  canonicalize · lift SET param_* · alias → handle (ad-hoc)
   │  pre-execute passes (passreg: LW_* · gloss() · fs()/fsdata()/fssnap() · docsearch() · …)
   ▼  residual SQL (Preview displays these exact bytes)
 dispatch (one decision per run: Auto keelsonResolver | pinned staticResolver)
   │  confinement wall: statements naming sealed handles stay confined to in-process plane
   │  fairlead: single outbound SQL gateway (classifies, audits, or refuses before exit)
   ├──▶ ClickHouse server (chserver adapter over HTTP)
   └──▶ in-process plane 127.0.0.1:<port>/query (chhttp → chlocal worker)
   ▼
 result frames: data · progress · exactly one terminal (missing terminal = incomplete)
   ▼
 lanes (main · observe · per-node · panel-authored) ──▶ panels = observers
   ▲                                                        │
   └──────────── signals {name:Type} (query params) ◀───────┘
```

Interactive queries move through four steps:

1. **Authoring:** one SQL buffer is the source of truth
   ([ADR-0097](./adr/0097-play-reactive-query-graph.md)). A `sqlapplet` is a
   Markdown file whose frontmatter defines the app manifest and whose first
   `sql` code block holds that buffer
   ([ADR-0132](./adr/0132-sqlapplet-sql-defined-applets.md)).
2. **Rewriting:** pre-execution passes run from
   [`public/keelson/data/passreg`](../public/keelson/data/passreg)
   ([ADR-0108](./adr/0108-keelson-sql-pass-registry.md)), expanding house
   macros (`LW_*`, `fs()`, `gloss()`, `docsearch()`) into plain ClickHouse SQL.
   Active passes are queryable via `keelson('sql_passes')`.
3. **Dispatch and outbound gate:** routing is decided once per run
   ([ADR-0141](./adr/0141-play-endpoint-dispatch-seam.md)). In *Auto* mode,
   read-only queries touching only `keelson()` tables go to the in-process
   plane, everything else goes to the ClickHouse server, and mixed queries or
   auto-routed mutations are rejected. Every outbound query then passes through
   [`public/db/fairlead`](../public/db/fairlead)
   ([ADR-0367](./adr/0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md)),
   which classifies it and lets policy or audit hooks inspect or block it
   before it leaves the process.
4. **Streaming results:** engines emit typed frames ending in one terminal
   frame. If that terminal frame never arrives, the UI marks the run incomplete
   ([ADR-0142](./adr/0142-runstream-result-frame-contract.md),
   [ADR-0144](./adr/0144-query-engine-adapters.md)).

See [play-architecture](./explanation/play-architecture.md) for the reactive
query graph. Streaming bus replies
([ADR-0143](./adr/0143-bus-streaming-reply-channel.md), accepted) remain
unbuilt, so `chlocal` results buffer in memory before returning.

### 3.5 Ad-hoc datasets (ephemeral encrypted tables)

```text
 producer app ── runtime.adhoc.publish ──▶ adhocdata service ──▶ sealed.File (unnamed O_TMPFILE)
                                              │                  AEAD-chunked Arrow IPC; key in RAM only
                                              ├── catalog keelson('adhoc') · handle adhoc_<random>
                                              └── events: published / retracted (hints; resolve = truth)
 consumer query: SELECT … FROM keelson('items')
   ─▶ alias → handle ─▶ url('http://127.0.0.1:<p>/table/<handle>', 'ArrowStream', '<schema>')
   ─▶ loopback decrypt ─▶ chlocal worker (refused on external servers by confinement wall)
```

[ADR-0240](./adr/0240-adhoc-datasets-v2-sealed-store-owned-capability.md) lets
an app expose an in-memory Arrow table to SQL without writing durable rows or
leaving plaintext on disk:

- **Crash-safe cleanup:** each dataset goes into an unnamed Linux `O_TMPFILE`
  encrypted with an in-RAM AEAD key. Because the file has no directory entry
  and the key lives only in process memory, the kernel reclaims it immediately
  on last close or crash.
- **Alias binding and confinement:** SQL buffers reference a stable alias
  instead of a random handle. A confinement check rejects any attempt to send a
  sealed handle to an external ClickHouse server, so plaintext only ever
  crosses loopback to a local `chlocal` worker
  ([ADR-0145](./adr/0145-sealed-app-data.md)).
- **Two-phase retraction:** when a window closes, the service removes the
  catalog entry, sends a hint event, and waits for active readers to finish
  before unloading ([ADR-0188 §SD3](./adr/0188-app-instance-effect-tracking.md)).

Per-dataset size, total memory, and live dataset count are capped; see
[adhoc-datasets](./howto/adhoc-datasets.md) for defaults.

### 3.6 The filesystem in ClickHouse (`lading`)

```text
 any fs.FS (os.DirFS · embed.FS · zip · rclone remote) ── one fs.WalkDir per snapshot
   ▼
 boxer.fsmeta   one row per node per snapshot     ┐ ORDER BY (mount, snapshot, path)
 boxer.fsdata   one row per block (BLAKE3-hashed) ┼ PARTITION BY expiry day · TTL expiresAt
 boxer.fssnap   snapshot index (via MV)           ┘ root row ('.') written last = completion barrier
   ▼
 reads: ladingadapter (io/fs) · SQL macros fs()/fsdata()/fssnap() · SFTP head · apps/tally
```

[ADR-0198](./adr/0198-fs-snapshot-store.md) snapshots any Go `io/fs` directory
tree into three facts-layout tables keyed by `(mount, snapshot, path)`, where
`mount` is the caller's tagged ID
([ADR-0106](./adr/0106-identity-fibonacci-tags-build-tag-retirement.md)).

- **Per-mount storage policies:** each mount chooses metadata only, inline file
  blocks up to a size threshold, or size/hash references.
- **Line-safe text blocks:** text files break at the last newline before the
  block-size limit (storing starting line number `line0`), so SQL grep queries
  never cut a line across two blocks.
- **Zero-GC expiry:** partitions are keyed by whole expiry days, so ClickHouse
  drops expired parts cleanly with no garbage collection. Fine-grained indexing
  (`index_granularity = 1`) ensures a point read pulls only the single
  compressed block needed.

[`apps/tally`](../apps/tally) ([ADR-0200](./adr/0200-tally-lading-browser.md))
is the GUI browser; see [lading-snapshot-store](./howto/lading-snapshot-store.md).

### 3.7 rclone mounts over stdio pipes

```text
 egress (rclone client ◀── boxer read-only SFTP server on stdio):
   rclone mount --read-only ':sftp,ssh="boxer fs sftp-stdio --mount 0x…",shell_type=unix:/<mount>/latest' /mnt/x
   └─ sits behind rclone serve (s3 | webdav | nfs | http), union, hasher, filters

 ingress (boxer client ──▶ rclone serving any remote over stdio SFTP):
   ladingremote.Serve(ctx, "s3:bucket/prefix") ──▶ rclone serve sftp --stdio <remote>
   └─ wrapped as fs.FS ──▶ ladingingest.Snapshot ──▶ boxer.fsmeta / fsdata / fssnap
```

Neither direction opens a network port or stores credentials. Holding the stdio
pipe *is* the authorization
([rclone-architecture-lessons](./explanation/rclone-architecture-lessons.md)):

- **Egress (serving `lading` out):**
  [`public/fs/lading/ladingsftp`](../public/fs/lading/ladingsftp) runs a
  read-only SFTP server on stdio so `rclone` can mount snapshots or re-export
  them as S3, WebDAV, NFS, or HTTP. Mounts outside `--mount` appear absent
  instead of forbidden, preventing enumeration.
- **Ingress (snapshotting remotes in):**
  [`public/fs/lading/ladingremote`](../public/fs/lading/ladingremote) spawns
  `rclone serve sftp --stdio` (located via `extbin` / `BOXER_RCLONE`) and wraps
  it as an `fs.FS`. `rclone`'s filters run on the serving side, so excluded
  files never enter boxer.

Known limits (ADR-0198): POSIX file modes do not transfer, modification times
round to whole seconds, symlinks need `--links` on ingress, and `latest`
appears as a directory.

### 3.8 The data paths, side by side

| | Persisted facts & state (`boxer.facts`, `persiststate`) | Durable jobs (`watchbill`) | Ad-hoc datasets | `lading` snapshots | Sealed notebooks (`mdnotebook`) | `chlocal` scratch |
| --- | --- | --- | --- | --- | --- | --- |
| **Stored in** | ClickHouse server rows | ClickHouse server rows | Encrypted `O_TMPFILE` + RAM key | ClickHouse server rows | Markdown file (stored Arrow/data cells) | Worker RAM |
| **Lifetime** | Operator retention (no default TTL on `facts`) | Job lifecycle + event trail | Window/session (crash-safe) | Declared whole-day `TTL` | File lifetime (offline readable) | Single request |
| **Addressed by** | Kind + membership IDs | Job ID + queue name | Alias → `adhoc_<random>` | `(mount, snapshot, path)` | File path + named record | Ephemeral |
| **Visible to** | Any server client | Any worker / SQL client | In-process plane only | Any server client; rclone | In-process reader (no DB needed) | One worker |
| **Main costs** | Wide-row merge cost at scale | Modest job throughput; needs single server | Bounded size and count | No dedup; full walk per snapshot | Static until re-collected on server | Buffered result cap; cold spawn past warm pool |
| **ADRs** | ADR-0026, 0100, 0105, 0184 | ADR-0223 | ADR-0240, 0145, 0188 | ADR-0198, 0200 | ADR-0371 | ADR-0028 |

## 4. Modes × data: what each host can reach

The data layer is written in Go and travels with the host. What changes by
deployment mode is which external engines and OS primitives are available
alongside it:

| Capability | Desktop / headless on server OS | Appliance images (`showcase/gokrazy`) | Browser tab (WASM) |
| --- | --- | --- | --- |
| **ClickHouse server** | Deployment-provided `CLICKHOUSE_ENDPOINT` | None in ffmpeg pair (`facts:mem`/`persist:mem`); external `CLICKHOUSE_ENDPOINT` in `boxer-soft-play` | Optional same-origin `/ch/` proxy (absent in static demos) |
| **`clickhouse local`** | `clickhouse` on `PATH` or `BOXER_CLICKHOUSE_LOCAL` | Absent in ffmpeg pair; bundled on A/B roots in `boxer-soft-play` | Unavailable (Go evaluates limited synthetic/in-process paths) |
| **Ad-hoc datasets** | `BOXER_ADHOC_DIR` (default user cache dir) | `XDG_CACHE_HOME=/tmp/.cache` (tmpfs, no swap) | In-memory only (no `O_TMPFILE`) |
| **`lading` & `rclone`** | Server tables + `rclone` via `extbin` | Server tables only if `CLICKHOUSE_ENDPOINT` provides them; no `rclone` | Read-only SQL via `/ch/` proxy; no `rclone` |
| **Bus** | In-process (`inprocbus`) + NATS bridge (`natsbus`) for sysmetrics | In-process | In-process (inside worker) |

## 5. Runtime services: background jobs and the agentic layer

Two higher-level services build directly on the process and data boundaries
above without adding extra databases or network daemons:

- **Background jobs (`watchbill`):**
  [ADR-0223](./adr/0223-watchbill-durable-work-on-facts.md) turns ClickHouse
  rows into a persistent job queue (`boxer.watchbill` and
  `boxer.watchbillevent`). Workers inside GUI hosts or headless
  `boxer watchbill run` binaries claim jobs with a guarded lightweight `UPDATE`
  plus read-back (`rowcas`). Leases tie into existing runtime heartbeats in
  `boxer.facts`, and active jobs are visible in `apps/watchbill` and
  `keelson('watchbill')`. See
  [watchbill-architecture](./explanation/watchbill-architecture.md).
- **The agentic layer (`apps/chat`, `keelson/runtime/agent`):** language models
  operate inside the desktop through one coordinator app (`apps/chat`,
  [ADR-0265](./adr/0265-chat-app-over-retained-model-calls.md)) instead of
  per-app LLM clients. Other apps declare typed commands and queries with
  explicit effect levels
  ([ADR-0269](./adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).
  Every model request and tool call is logged to `boxer.facts` *before* it runs
  ([ADR-0308](./adr/0308-the-run-journal-is-the-only-source-of-model-input.md)),
  checked against a user-chosen permission ceiling and task grant, and bounded
  at the SQL edge by `fairlead`. See
  [agentic-layer](./explanation/agentic-layer.md) and the single-person cell
  threat model ([ADR-0307](./adr/0307-threat-model-for-an-interactive-single-person-cell.md)).

## 6. Further reading

All architectural decisions are indexed in [doc/adr/INDEX.md](./adr/INDEX.md)
(or query live ADR status and code references with `boxer adr`; see
[adr-overview](./howto/adr-overview.md)). Companion guides:

- [why-boxer](./explanation/why-boxer.md) and
  [positioning-statement](./explanation/positioning-statement.md): premises,
  trade-offs, and positioning.
- [agentic-layer](./explanation/agentic-layer.md): chat host, grants,
  pre-execution journal, and SQL bounds.
- [play-architecture](./explanation/play-architecture.md): reactive SQL query
  graph, lanes, and panels.
- [facts-bound-record-stores](./explanation/facts-bound-record-stores.md):
  adding a new durable record type to `boxer.facts`.
- [watchbill-architecture](./explanation/watchbill-architecture.md): durable
  jobs, leasing, and worker presence.
- [query-observability](./explanation/query-observability.md): post-run query
  capture into `boxer.facts`.
- [kubernetes-architecture-lessons](./explanation/kubernetes-architecture-lessons.md):
  where the facts model overlaps with and diverges from Kubernetes.
- [showcase/gokrazy/README.md](../showcase/gokrazy/README.md) and
  [imzero2-in-the-browser](./howto/imzero2-in-the-browser.md): booting an
  appliance image or bundling a browser tab.
