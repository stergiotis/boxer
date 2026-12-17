---
type: explanation
audience: prospective consumers and integrators evaluating adoption
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-09-23
---

> Where this page disagrees with [why-boxer](./why-boxer.md) or an ADR, those
> are authoritative.

# Positioning statement

Boxer's purpose in two forms: a short summary (shared with
[README § Why](../../README.md#why)) and Geoffrey Moore's six-slot positioning
statement (*for / who / is a / that / unlike / our product*), with every claim
linked to its supporting premise or ADR.

## Short form

Boxer is a self-contained data-engineering toolkit and application stack built
on ClickHouse. It is aimed at small data teams that want to own their entire
stack, build offline, and audit every dependency from source. The runtime splits
cleanly into three pieces: a Go host process for apps, messaging, data paths,
and network policy; a Rust renderer that draws frames and keeps no app state;
and ClickHouse as the single durable database.

Boxer generates ClickHouse tables, Arrow codecs, ingestion code, and typed Go
readers from small domain-specific descriptions, so schemas stay consistent
across storage and UI. A SQL query can drive a table, chart, map, graph, or
Kanban board directly, or live inside a Markdown file as a standalone applet or
offline-readable sealed notebook. The same app code runs in a native desktop
window, in a browser (via WebAssembly or a WebSocket stream), or inside a small
GPU-free appliance image. Queries, errors, permissions, app state, background
jobs, metrics, and file snapshots are all stored in one queryable table layout
usable by both people and agents. In return, you give up ecosystem breadth and
API stability for a codebase a small team can actually read end to end.

## Full form

**For** a small data team that wants a composable stack it owns for the long
term, with offline builds and full source auditability,

**boxer is** a self-contained data-engineering toolkit and application stack on
ClickHouse. It consists of one Go host process (apps, message bus, data paths,
and network policy), a rendering-only Rust client, helper processes connected
over pipes (`clickhouse-local`, `ffmpeg`, `rclone`), and ClickHouse as the
single durable database,

**that** lets a small team maintain the whole stack:

- small domain-specific descriptions generate ClickHouse tables, Arrow codecs,
  ingestion code, typed Go readers, and per-kind SQL functions;
- a SQL query can render directly as a table, chart, map, graph, or Kanban
  board, or ship inside a Markdown file as a standalone applet or sealed
  notebook;
- the same app code runs in a desktop window, in a browser (via WebAssembly or
  a WebSocket stream), or from a small GPU-free appliance image;
- all durable records (queries, errors, grants, launches, app state, background
  jobs, metrics, and file snapshots) share one queryable table layout, so
  adding a new feature only needs a new projection instead of another database
  layer.

**Unlike** a best-of-breed stack of separate tools where each brings its own
process, deployment pipeline, data model, and log format,

**boxer** stores its own operational data in that same ClickHouse model,
queried and drawn by its own apps. People and agents operate it through shared
machine-readable APIs inside a memory-safe Go and Rust boundary (with
ClickHouse isolated as an external process), trading ecosystem breadth and API
stability for coherence a small team can audit from source.

## Clause traceability

| Slot | Clause | Supported by |
| --- | --- | --- |
| For | Small team owning a composable stack | [why-boxer](./why-boxer.md) ("The core bet", "Who this is for"); R5RS composability under P2 |
| For | Offline builds and source auditability | P1; airgapped bundle ([ADR-0095](../adr/0095-airgapped-build-bundle.md)); licence gate ([ADR-0004](../adr/0004-license-gate-cyclonedx.md)) |
| is a | Self-contained data-centric toolkit on ClickHouse | Operational sovereignty ("The core bet"); P3; standing commitments (ClickHouse, Go + Rust, egui over framed FFI) |
| is a | One Go host, rendering-only Rust client, piped helpers, ClickHouse as sole durable store | [ARCHITECTURE §1](../ARCHITECTURE.md#1-the-stack-at-a-glance); FFFI2 pipes ([ADR-0024](../adr/0024-imzero2-remote-access-browser-viewer.md)); `clickhouse-local` pool ([ADR-0028](../adr/0028-chlocal-low-latency-sql-cap.md)); facts store ([ADR-0026 §SD6](../adr/0026-app-runtime-and-capability-subjects.md), [ADR-0105](../adr/0105-keelson-adopts-generated-record-stores.md)) |
| that | Small team maintains the whole stack | P6 and the P2 → P6 chain in "The core bet" |
| that | Domain-specific descriptions generate tables, codecs, ingestion, readers, and SQL functions | P2; leeway generators ([ADR-0066](../adr/0066-leeway-dql-clickhouse-readback-generator.md), [ADR-0089](../adr/0089-rowdml-serialization-clickhouse-native-ingestion.md), [ADR-0100](../adr/0100-recordstore-generated-leeway-clickhouse-store.md), [ADR-0189](../adr/0189-component-sql-authoring-surface.md)) |
| that | Queries render as tables, charts, maps, graphs, or boards; Markdown defines applets and sealed notebooks | `play` reactive query graph and panels ([ADR-0097](../adr/0097-play-reactive-query-graph.md), [ADR-0122](../adr/0122-play-kanban-panel.md), [ADR-0129](../adr/0129-play-layered-graph-panel.md)); SQL applets ([ADR-0132](../adr/0132-sqlapplet-sql-defined-applets.md)); sealed notebooks ([ADR-0371](../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)) |
| that | Same app runs on desktop, in a browser (WASM or WebSocket), or from a small appliance image | Host-chosen placement ([ADR-0026 §SD8](../adr/0026-app-runtime-and-capability-subjects.md)); headless carrier ([ADR-0024](../adr/0024-imzero2-remote-access-browser-viewer.md)); CPU-rasterised host and gokrazy images ([ADR-0205](../adr/0205-imzero2-cpu-rasterized-pixel-host.md), [ADR-0206](../adr/0206-gokrazy-appliance-image.md)); browser tab mode ([ADR-0077](../adr/0077-keelson-browser-wasm-execution.md), [ADR-0263](../adr/0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md), [ADR-0278](../adr/0278-tab-mode-for-downstream-apps.md)); [ARCHITECTURE §2](../ARCHITECTURE.md#2-operation-modes) |
| that | Durable records (including jobs and file snapshots) share one queryable table layout | Facts table and generated record stores ([ADR-0026 §SD6](../adr/0026-app-runtime-and-capability-subjects.md), [ADR-0100](../adr/0100-recordstore-generated-leeway-clickhouse-store.md), [ADR-0105](../adr/0105-keelson-adopts-generated-record-stores.md)); metrics ([ADR-0184](../adr/0184-sysmetrics-persistence-tee.md)); `lading` snapshots ([ADR-0198](../adr/0198-fs-snapshot-store.md)); `watchbill` jobs ([ADR-0223](../adr/0223-watchbill-durable-work-on-facts.md)); [ARCHITECTURE §3.2–3.3](../ARCHITECTURE.md) |
| that | New features add a projection instead of another database layer | P3 |
| Unlike | Best-of-breed tools with separate processes, models, and logs | [why-boxer](./why-boxer.md) opening and "Who this is for"; P3 failure mode; [ARCHITECTURE §1](../ARCHITECTURE.md#1-the-stack-at-a-glance) |
| boxer | Stores its own operational activity in the same data model | P4; errors ([ADR-0041](../adr/0041-rowmarshall-error-shredding.md)), query runs ([ADR-0115](../adr/0115-query-observability-data-plane-strategy.md)), grants and audit ([ADR-0026](../adr/0026-app-runtime-and-capability-subjects.md)), launches ([ADR-0135](../adr/0135-app-launch-requests.md)), app state ([ADR-0148](../adr/0148-app-workingsets.md)) |
| boxer | Operable by people and agents over shared machine-readable APIs | P7; introspection tables ([ADR-0094](../adr/0094-keelson-introspection-tables.md)); agentic layer: chat host, declared app operations, grants, and pre-execution journal ([ADR-0265](../adr/0265-chat-app-over-retained-model-calls.md), [ADR-0269](../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md), [ADR-0308](../adr/0308-the-run-journal-is-the-only-source-of-model-input.md), [agentic-layer](./agentic-layer.md)) |
| boxer | Memory-safe Go and Rust boundary with external ClickHouse | Standing commitments in [why-boxer](./why-boxer.md) |
| boxer | Trades ecosystem breadth and API stability | P1 and P6 costs; "What this costs you" in [why-boxer](./why-boxer.md) |

## Further reading

- [why-boxer](./why-boxer.md): full premises, standing commitments, and failure modes.
- [positioning/](./positioning/README.md): subsystem-level positioning statements where audience or alternatives differ.
- [README](../../README.md): short form in context.
- [doc/ARCHITECTURE.md](../ARCHITECTURE.md): process boundaries, deployment modes, and data storage.
- [iso25010-assessment](./iso25010-assessment.md): ISO/IEC 25010 quality evaluation with dated measurements (and its figure-free companion [iso25010-temperament](./iso25010-temperament.md)).
