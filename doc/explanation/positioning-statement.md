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

Boxer's purpose in two forms: a concise summary (used in
[README § Why](../../README.md#why)) and the full six-slot Geoffrey Moore
positioning statement (*for / who / is a / that / unlike / our product*), with
each clause traced back to its supporting premise or ADR. Since 2026-08-23, the
category and benefit clauses also incorporate the process boundaries, host
modes, and shared table shape documented in
[doc/ARCHITECTURE.md](../ARCHITECTURE.md).

## Short form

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

## Full form

**For** a small, ambitious data team betting on a composable stack it owns for
the long term, requiring air-gapped operability and source-level auditability,

**boxer is** a sovereign, data-centric data-engineering toolkit and app stack
over ClickHouse: one Go host process running apps, message bus, data paths, and
network policy; a Rust client strictly for rendering; piped helper workers
(`clickhouse-local`, `ffmpeg`, `rclone`); and ClickHouse as the sole durable
store,

**that** lets a small team maintain the entire stack: small problem-oriented
languages generate ClickHouse tables, Arrow codecs, ingestion paths, typed
readers, and per-kind SQL functions; a SQL query renders as a table, chart,
map, or board — or becomes a standalone app from a Markdown file; that app runs
unchanged in a desktop window, a browser over one WebSocket, or a ~110 MB
GPU-free appliance image; and every durable fact (queries, errors, grants,
launches, app state, metrics, and file trees) lands in one queryable table
shape, so new requirements cost a projection rather than a new data layer.

**Unlike** a best-of-breed stack of separate tools — each bringing its own
process, deployment, data model, and log format —

**boxer** stores its own operational data in that same model, queried and
rendered by its own tools and operated by humans and agents through shared
machine-readable surfaces, inside a memory-safe Go + Rust boundary (with
ClickHouse isolated as a self-hosted external engine) that a small team can
audit from source — trading ecosystem breadth and API stability for that
coherence.

## Clause traceability

| Slot | Clause | Supported by |
| --- | --- | --- |
| For | Small team betting on an owned composable stack | [why-boxer](./why-boxer.md) ("The bet, named", "Who this is for"); R5RS composability cited under P2 |
| For | Air-gapped operability and source auditability | P1; airgapped bundle ([ADR-0095](../adr/0095-airgapped-build-bundle.md)); licence gate ([ADR-0004](../adr/0004-license-gate-cyclonedx.md)) |
| is a | Sovereign, data-centric toolkit over ClickHouse | "The bet, named" (operational sovereignty); P3 (data-centric bet); standing commitments (ClickHouse, Go + Rust, egui over framed FFI) |
| is a | One Go host, rendering-only Rust client, piped helpers, ClickHouse as sole durable store | [ARCHITECTURE §1](../ARCHITECTURE.md); FFFI2 pipes ([ADR-0024](../adr/0024-imzero2-remote-access-browser-viewer.md)); `clickhouse-local` pool ([ADR-0028](../adr/0028-chlocal-low-latency-sql-cap.md)); facts store ([ADR-0026 §SD6](../adr/0026-app-runtime-and-capability-subjects.md), [ADR-0105](../adr/0105-keelson-adopts-generated-record-stores.md)) |
| that | Small team maintains the whole stack | P6 and the P2→P6 chain in "The bet, named" |
| that | Problem-oriented languages generate tables, codecs, ingestion, readers, and SQL functions | P2; leeway generators ([ADR-0066](../adr/0066-leeway-dql-clickhouse-readback-generator.md), [ADR-0089](../adr/0089-rowdml-serialization-clickhouse-native-ingestion.md), [ADR-0100](../adr/0100-recordstore-generated-leeway-clickhouse-store.md), [ADR-0189](../adr/0189-component-sql-authoring-surface.md)) |
| that | Queries render as tables, charts, maps, or boards; Markdown defines apps | `play` reactive query graph and panels ([ADR-0097](../adr/0097-play-reactive-query-graph.md), [ADR-0122](../adr/0122-play-kanban-panel.md), [ADR-0129](../adr/0129-play-layered-graph-panel.md)); SQL applets ([ADR-0132](../adr/0132-sqlapplet-sql-defined-applets.md)) |
| that | Same app runs on desktop, in a browser, or from a ~110 MB appliance image | Host-chosen placement ([ADR-0026 §SD8](../adr/0026-app-runtime-and-capability-subjects.md)); headless carrier and viewer ([ADR-0024](../adr/0024-imzero2-remote-access-browser-viewer.md)); CPU-rasterised host and gokrazy images ([ADR-0205](../adr/0205-imzero2-cpu-rasterized-pixel-host.md), [ADR-0206](../adr/0206-gokrazy-appliance-image.md)); [ARCHITECTURE §2](../ARCHITECTURE.md) |
| that | Every durable fact — including file trees — lands in one table shape | Facts table and generated record stores ([ADR-0026 §SD6](../adr/0026-app-runtime-and-capability-subjects.md), [ADR-0100](../adr/0100-recordstore-generated-leeway-clickhouse-store.md), [ADR-0105](../adr/0105-keelson-adopts-generated-record-stores.md)); metrics ([ADR-0184](../adr/0184-sysmetrics-persistence-tee.md)); `lading` snapshots ([ADR-0198](../adr/0198-fs-snapshot-store.md)); [ARCHITECTURE §3.2–3.3](../ARCHITECTURE.md) |
| that | New requirements cost a projection, not a data layer | P3 |
| Unlike | Best-of-breed tools with separate processes, models, and logs | `why-boxer` opening and "Who this is for — and not"; P3 failure mode; [ARCHITECTURE §1](../ARCHITECTURE.md) |
| boxer | Records its own activity in the same data model | P4; errors ([ADR-0041](../adr/0041-rowmarshall-error-shredding.md)), query runs ([ADR-0115](../adr/0115-query-observability-data-plane-strategy.md)), grants/audit ([ADR-0026](../adr/0026-app-runtime-and-capability-subjects.md)), launches ([ADR-0135](../adr/0135-app-launch-requests.md)), app state ([ADR-0148](../adr/0148-app-workingsets.md)) |
| boxer | Operable by humans and agents over shared machine-readable surfaces | P7; introspection tables ([ADR-0094](../adr/0094-keelson-introspection-tables.md)); natural-language panels remain proposed ([ADR-0120](../adr/0120-play-natural-language-ask-panel.md), [ADR-0139](../adr/0139-semantic-layer-text2dsl.md)) |
| boxer | Memory-safe Go + Rust boundary with external ClickHouse | Standing commitments in `why-boxer` |
| boxer | Trades ecosystem breadth and API stability | P1 and P6 costs; "What this costs you" |

## Further reading

- [why-boxer](./why-boxer.md) — full premises and failure modes.
- [positioning/](./positioning/README.md) — subsystem-level positioning
  statements where audience or alternatives differ.
- [README](../../README.md) — short form in context.
- [doc/ARCHITECTURE.md](../ARCHITECTURE.md) — process and data diagrams
  (§5 checks what the architecture alone substantiates).
- [iso25010-assessment](./iso25010-assessment.md) — ISO/IEC 25010 quality
  evaluation with dated measurements (and its figure-free companion
  [iso25010-temperament](./iso25010-temperament.md)).
