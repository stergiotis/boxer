---
type: reference
audience: contributor
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-08-27
---

# AGENTS.md

Orientation for AI coding agents and human contributors working in `boxer`.
This file is a **router, not a rulebook**: it highlights repo-specific pitfalls
and points to authoritative documents for everything else. Where this file
disagrees with a linked document, the linked document wins.

## Start here

| You want to… | Read |
| --- | --- |
| Understand what boxer is | [README.md](./README.md) |
| Understand the design premises and trade-offs | [doc/explanation/why-boxer.md](./doc/explanation/why-boxer.md) |
| Evaluate premises against ISO/IEC 25010 (dated measurements) | [doc/explanation/iso25010-assessment.md](./doc/explanation/iso25010-assessment.md) |
| Read the figure-free ISO/IEC 25010 evaluation | [doc/explanation/iso25010-temperament.md](./doc/explanation/iso25010-temperament.md) |
| See operation modes and data architecture | [doc/ARCHITECTURE.md](./doc/ARCHITECTURE.md) |
| Understand the agentic layer (chat harness, grants, journal, labels, attention) | [doc/explanation/agentic-layer.md](./doc/explanation/agentic-layer.md) |
| Write Go in the house style | [CODINGSTANDARDS.md](./CODINGSTANDARDS.md) |
| Understand CI, lint, governance, and supply-chain gates | [doc/ENGINEERING_PRACTICES.md](./doc/ENGINEERING_PRACTICES.md) |
| Write or edit a doc or ADR | [doc/DOCUMENTATION_STANDARD.md](./doc/DOCUMENTATION_STANDARD.md) |
| Revise or audit existing Markdown docs | [doc/skills/doc-revision/SKILL.md](./doc/skills/doc-revision/SKILL.md) |
| Read architectural decisions | [doc/adr/](./doc/adr/) — [INDEX.md](./doc/adr/INDEX.md) lists every ADR and status |
| Read background research (surveys, benchmarks, costed options) | [doc/adr-background-work/](./doc/adr-background-work/) |
| Run a repeatable measurement trial | [doc/trials/](./doc/trials/) |
| **Quote a benchmark number from a trial** | Cite the trial README's **§0**, never raw `runs/` tables — [doc/trials § Citing a trial](./doc/trials/README.md#citing-a-trial) |
| Look up environment variables | [doc/env-vars.md](./doc/env-vars.md) |
| Follow an end-to-end task recipe | [doc/howto/](./doc/howto/) |
| Persist a new fact type to `boxer.facts` | [doc/explanation/facts-bound-record-stores.md](./doc/explanation/facts-bound-record-stores.md) |
| Check when a ClickHouse SQL UDF prunes the primary key | [doc/explanation/clickhouse-udf-primary-key-pruning.md](./doc/explanation/clickhouse-udf-primary-key-pruning.md) |
| Store facts in a custom ClickHouse table (transforms, views, rollout) | [doc/howto/facts-in-your-own-table.md](./doc/howto/facts-in-your-own-table.md) |
| Add durable background jobs (`watchbill`) | [doc/howto/watchbill-jobs.md](./doc/howto/watchbill-jobs.md) |
| Surface app errors/warnings (`keelson('app_problems')`, status chip) | [ADR-0413](./doc/adr/0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md) and the `problems` package doc |
| Push unsolicited notifications from apps/services to a conversation | [doc/howto/app-notifications.md](./doc/howto/app-notifications.md) |
| Delegate work from chat to a fresh subrun sharing artefacts | [doc/howto/subruns.md](./doc/howto/subruns.md) |
| Author a chatlet or embedded chat pane | [doc/howto/chatlet-authoring.md](./doc/howto/chatlet-authoring.md) |
| Expose an app's operations catalog and direct tools | [doc/howto/app-operations-and-direct-tools.md](./doc/howto/app-operations-and-direct-tools.md) |
| Configure near/far model lanes and lane migration | [doc/howto/dual-lane-and-migration.md](./doc/howto/dual-lane-and-migration.md) |
| Keep a conversation's state on a local model server (names, states, re-read counts) | [doc/howto/model-server-conversation-state.md](./doc/howto/model-server-conversation-state.md) |
| Run a streaming ingestion processor (`stevedore`) | [doc/howto/stevedore-processors.md](./doc/howto/stevedore-processors.md) |
| Expose an app-computed table to SQL without persisting it | [doc/howto/adhoc-datasets.md](./doc/howto/adhoc-datasets.md) |
| Name intermediate session datasets (`session('msgs')`) and join with server tables | [doc/howto/session-data-sets.md](./doc/howto/session-data-sets.md) |
| Understand `watchbill` architecture and serialisation | [doc/explanation/watchbill-architecture.md](./doc/explanation/watchbill-architecture.md) |
| Snapshot a file tree into ClickHouse (`lading`) | [doc/howto/lading-snapshot-store.md](./doc/howto/lading-snapshot-store.md) |
| Ingest an Obsidian Markdown vault and query its graph | [doc/howto/markdown-facts-obsidian-queries.md](./doc/howto/markdown-facts-obsidian-queries.md) |
| Create sealed Markdown notebooks carrying stored query results | [doc/howto/sealed-notebooks.md](./doc/howto/sealed-notebooks.md) |
| Save window layouts as launcher entries or committed books (`workstatelets`) | [doc/howto/workstatelets.md](./doc/howto/workstatelets.md) |
| Render Arrow records in a sortable, persistent table grid | [doc/howto/recordtable-grids.md](./doc/howto/recordtable-grids.md) |
| Draw a graph over a slippy map | [doc/howto/graph-on-a-map.md](./doc/howto/graph-on-a-map.md) |
| Draw a gridded vector field (wind, currents) on a map | [doc/howto/vector-field-on-a-map.md](./doc/howto/vector-field-on-a-map.md) |
| Read, measure, and display 16-bit/float images | [doc/howto/image-engine.md](./doc/howto/image-engine.md) |
| Build and serve browser-tab apps (and check tab limitations) | [doc/howto/imzero2-in-the-browser.md](./doc/howto/imzero2-in-the-browser.md) |
| Design or write an app under `apps/` | [doc/skills/keelson-app/SKILL.md](./doc/skills/keelson-app/SKILL.md) |
| Design screen layout, controls, and UX copy | [doc/skills/keelson-ux/SKILL.md](./doc/skills/keelson-ux/SKILL.md) |
| Drive a running app or write headless test scenes | [doc/skills/imzero2-drive/SKILL.md](./doc/skills/imzero2-drive/SKILL.md) |
| Diagnose janky or laggy rendering | [doc/howto/imzero2-render-troubleshooting.md](./doc/howto/imzero2-render-troubleshooting.md) |
| Report a vulnerability | [SECURITY.md](./SECURITY.md) |

## Build and test

**Always pass `./tags`**, even though [`./tags`](./tags) has been empty since
ADR-0212 retired the last default build tag. Reading the file keeps local
commands aligned with CI if a default tag is added later (opt-in feature tags
such as `boxer_unattended` — ADR-0298 — are compiled and tested explicitly
when exercising unattended mode):

```sh
go test  -tags="$(cat ./tags)" ./...
go build -tags="$(cat ./tags)" ./...
```

For IDEs and `gopls`, export `GOFLAGS=-tags=<contents of ./tags>`
([ENGINEERING_PRACTICES §3](./doc/ENGINEERING_PRACTICES.md#3-build-tag-discipline)).

**Source the build environment when building shipped artefacts**
([ADR-0215](./doc/adr/0215-retire-mimalloc-reproducible-builds.md)):

- [scripts/dev/go-build-env.sh](./scripts/dev/go-build-env.sh) — tags,
  `-trimpath -buildvcs=auto`, `CGO_ENABLED=0`, and pinned `GOTOOLCHAIN`.
- [scripts/dev/rust-repro-env.sh](./scripts/dev/rust-repro-env.sh) —
  `--remap-path-prefix` flags alongside `--locked` for `cargo`.

**Do not reintroduce `fast_alloc` / `mimalloc`.** Its C sources embed
`__DATE__` and `__TIME__`, breaking byte-reproducible builds.

**Check module drift with `go mod tidy --diff`**, not `go mod tidy` + `git diff`.

**Integration tests** needing a live server or heavy external binary use
`//go:build integration` and run via
[scripts/ci/gotest-integration.sh](./scripts/ci/gotest-integration.sh), never
the default `go test ./...`
([ENGINEERING_PRACTICES §4](./doc/ENGINEERING_PRACTICES.md#4-tests)).

## Version control

Development is **trunk-based**: commit directly to `main`, keep every commit
buildable, and keep commits small and single-concern
([CODINGSTANDARDS § Version Control](./CODINGSTANDARDS.md#version-control)).

**Stage and commit by explicit path.** Concurrent agent sessions may share a
working tree and git index, so `git add -A` can scoop up another session's
changes. Scope every commit: `git commit -- <paths>`.

**Use typed commit subjects:** `type(scope): summary` (with `!` before the
colon for breaking changes). Follow the specification in
[CODINGSTANDARDS § Version Control](./CODINGSTANDARDS.md#version-control), not
informal recent log entries.

**Don't commit unless asked.** Leave changes in the working tree for review.

## Design before code

For any new package or non-trivial subsystem, align on the design first (and
write an ADR when warranted) before coding
([CODINGSTANDARDS § Design Before Code](./CODINGSTANDARDS.md#design-before-code)).

When a peripheral detail is heavy or undecided, **descope it rather than
blocking the core work**: ship the minimal slice, record the deferral (in an
ADR or `// deferred:` comment), and move on.

## ADRs

Architecture Decision Records in [doc/adr/](./doc/adr/) are the record of
*why*. Editing rules depend on status:

- **Proposed:** edit in place and trim exploratory dead ends, keeping
  rejection reasons for discarded options.
- **Accepted:** append dated entries under `## Updates`; never silently
  rewrite the body.
- **Superseded:** write a new ADR referencing the superseded one.

## Writing style for committed prose

Keep repo docs **descriptive and humble**. Avoid taglines, manifestos,
self-praise, and unverified quality claims ("robust", "comprehensive",
"production-grade"). Lead with caveats, retract overstatements rather than
hedging them, and match the surrounding document's tone.

## Detail budget

Documents record decisions and rationale; the source tree holds everything
else. Apply two filters before adding detail to a doc or ADR:

- **Derivable from code?** Link to the symbol instead of transcribing it.
- **Perishable across refactors?** Line numbers, call-site inventories,
  step-by-step implementation plans, pasted test logs, "today"/"currently"/
  "not yet" phrasing, and historical detours decay quickly — anchor to durable
  identifiers (symbols, `ADR-NNNN`, registry keys), date them explicitly, or
  drop them ([DOCUMENTATION_STANDARD §4](./doc/DOCUMENTATION_STANDARD.md#what-to-leave-out)).

## Measurement claims

Trial figures are easily misquoted once separated from their conditions. Before
citing any number from [doc/trials/](./doc/trials/):

- Quote the trial README's **§0 citable claim** with its conditions (tables
  under `runs/` are raw per-arm records).
- **Always cite both compared arms.** Several trial arms deliberately measure
  broken or unoptimised paths and do not represent normal system cost.
- Superseded measurements are deleted rather than annotated, so treat only
  figures present in the current tree as valid.

Full rules: [doc/trials § Citing a trial](./doc/trials/README.md#citing-a-trial).

## Privacy — this repo is public

Never leak private working context into committed files: no private or sibling
repository names, no personal paths (`/home/...`), no internal session/volume
counts, and no personal details. Use generic placeholders and check diffs
before committing.

## Provenance

AI-assisted authorship is tracked in git `Co-Authored-By` trailers, not build
tags. `llm_generated_*` tags were retired in ADR-0083 — do not reintroduce
them.

## Screenshots

Choose the narrowest capture mechanism that reaches the needed state:

1. **Isolated widget:** use the demo registry's `TestDriver`
   ([ADR-0057](./doc/adr/0057-demo-registry-and-drivers.md)) with
   `IMZERO2_SCREENSHOT_DIR` (`IMZERO2_SCREENSHOT_SIZE`,
   `IMZERO2_SCREENSHOT_DETERMINISTIC`; see [doc/env-vars.md](./doc/env-vars.md))
   via `hmi.sh` to emit one PNG and one SVG per `Demo`.
2. **Full app scenario (preferred):** run the headless host and `imzero2 drive`
   ([ADR-0154](./doc/adr/0154-headless-carrier-tree-and-driver.md)), which
   reads the accessibility tree, drives widgets by name, and writes PNGs on
   `capture` steps. Repeatable scenarios live as Markdown scene documents run
   by `scripts/dev/scene.sh`
   ([ADR-0248](./doc/adr/0248-imzero2-scenes-one-runner-and-assertions-in-the-trace.md);
   see [apps/play/scenes](./apps/play/scenes),
   [imzero2-drive skill](./doc/skills/imzero2-drive/SKILL.md), and
   [launch-apps-non-interactively](./doc/howto/launch-apps-non-interactively.md)).
   Seed initial state via registered env vars (`BOXER_PLAY_SQL`,
   `BOXER_PLAY_FOCUS_*`, [ADR-0009](./doc/adr/0009-environment-variable-registry.md));
   do not add custom screenshot flags to new apps (`BOXER_PLAY_SCREENSHOT*` is
   legacy).
3. **Interactive desktop build:** attach [`egui-mcp`](./doc/howto/egui-mcp.md)
   with `EGUI_INSPECTION=1` only when testing the desktop host itself.
4. **OS-level screenshot:** last resort when steps 1–3 cannot reach a transient
   OS dialog; state why when used.

## Subsystem notes

- **leeway** — six-stage pipeline (`describe → IR → map → DDL → marshal →
  query`). Review leeway ADRs (e.g. ADR-0066) before modifying a stage because
  downstream passes usually move together. For SQL reads over leeway tables,
  start at [doc/explanation/leeway-sql-read-surface.md](./doc/explanation/leeway-sql-read-surface.md)
  rather than hand-writing array indexing (measured up to 3× slower and prone
  to silent truncation).
- **egui2 / imzero2** — edit the IDL under `definition/` and regenerate with
  `app egui2gen generate`; never hand-edit generated dispatch code
  (`interpreter.rs` regenerates only its marked block). Multi-child Go widgets
  must scope IDs with `c.IdScope(...)` (mismatches compile cleanly and panic at
  render). Widgets under `widgets/` follow one of three contracts — fluid,
  immediate-mode, or semi-retained
  ([ADR-0267](./doc/adr/0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md),
  `imzero2` skill §21), enforced across every package by `widgets/conformance`.
- **Browser host digest** — changes under `rust/imzero2/` (or regenerated
  bindings) change the browser-tab Rust host's SHA-256 in
  `tabhost/browserhost.sum` (checked manually by the `tab-host` workflow, not
  on push). Refresh it in the same commit with
  `go run ./public/thestack/cmd/imzero2tab hostdigest --write`
  ([ADR-0278](./doc/adr/0278-tab-mode-for-downstream-apps.md) SD5).
- **nanopass / dsl** — downstream SQL passes expect canonical function-call
  form; if an expression is not canonicalised, fix the canonicalisation pass
  rather than adding workarounds in consumers.

---

*Maintainers: keep this file short. Put general rules in `CODINGSTANDARDS.md`
or `ENGINEERING_PRACTICES.md` and link them here.*
