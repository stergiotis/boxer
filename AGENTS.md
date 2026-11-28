---
type: reference
audience: contributor
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-08-27
---

# AGENTS.md

Orientation for AI coding agents — and new human contributors — working in this
repository. This file is a **router, not a rulebook**: it carries the handful of
repo-specific things that are easy to miss, and points at the authoritative
documents for everything else. When this file disagrees with a linked document,
the linked document wins.

## Start here

| You want to… | Read |
| --- | --- |
| Know what boxer is | [README.md](./README.md) |
| Know why it is shaped this way (the premises) | [doc/explanation/why-boxer.md](./doc/explanation/why-boxer.md) |
| Judge those premises against a quality model — what they buy, what they cost, dated | [doc/explanation/iso25010-assessment.md](./doc/explanation/iso25010-assessment.md) |
| The same judgement with the figures removed, written to stay true as the tree moves | [doc/explanation/iso25010-temperament.md](./doc/explanation/iso25010-temperament.md) |
| See how the pieces fit — operation modes, data architecture | [doc/ARCHITECTURE.md](./doc/ARCHITECTURE.md) |
| Understand the agentic layer — the chat harness, grants, the journal, labels, attention | [doc/explanation/agentic-layer.md](./doc/explanation/agentic-layer.md) |
| Write Go in the house style | [CODINGSTANDARDS.md](./CODINGSTANDARDS.md) |
| Understand the toolchain (CI, lint, governance, supply-chain) | [doc/ENGINEERING_PRACTICES.md](./doc/ENGINEERING_PRACTICES.md) |
| Write or edit a doc / ADR | [doc/DOCUMENTATION_STANDARD.md](./doc/DOCUMENTATION_STANDARD.md) |
| See *why* the architecture is the way it is | [doc/adr/](./doc/adr/) — [INDEX.md](./doc/adr/INDEX.md) lists every ADR with its status |
| Read the analysis behind a decision — surveys, measurements, costed options | [doc/adr-background-work/](./doc/adr-background-work/) |
| Run a trial — a reproducible measurement protocol repeated across builds | [doc/trials/](./doc/trials/) |
| **Quote a performance number from a trial** | that trial's README **§0**, never a table under `runs/` — see [doc/trials § Citing a trial](./doc/trials/README.md#citing-a-trial) |
| Configure behaviour via env vars | [doc/env-vars.md](./doc/env-vars.md) |
| Run a task end to end | [doc/howto/](./doc/howto/) |
| Persist a new kind of fact to `boxer.facts` | [doc/explanation/facts-bound-record-stores.md](./doc/explanation/facts-bound-record-stores.md) |
| Know when a ClickHouse SQL UDF can prune the primary key — inlining, constant folding, `KeyCondition` | [doc/explanation/clickhouse-udf-primary-key-pruning.md](./doc/explanation/clickhouse-udf-primary-key-pruning.md) |
| Keep the facts in a ClickHouse table of your own — a write transform, a view back, the order of adoption | [doc/howto/facts-in-your-own-table.md](./doc/howto/facts-in-your-own-table.md) |
| Give an app or a headless binary durable work to do | [doc/howto/watchbill-jobs.md](./doc/howto/watchbill-jobs.md) |
| Show an app's own errors and warnings — conditions that clear, events that count, one chip in the status row, `keelson('app_problems')` | [ADR-0413](./doc/adr/0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md) and the `problems` package doc |
| Let an app or a service tell a conversation something happened, unasked | [doc/howto/app-notifications.md](./doc/howto/app-notifications.md) |
| Let the chat hand part of the work to a fresh context that shares the artefact | [doc/howto/subruns.md](./doc/howto/subruns.md) |
| Run an ingestion processor under a streaming framework, and land its items | [doc/howto/stevedore-processors.md](./doc/howto/stevedore-processors.md) |
| Hand a table an app computed to SQL without storing it — publish, read from an applet or a play window | [doc/howto/adhoc-datasets.md](./doc/howto/adhoc-datasets.md) |
| Let a task or the person name an intermediate result once — `session('msgs')` in a ClickHouse session, made again from its definition — and join host data with server tables | [doc/howto/session-data-sets.md](./doc/howto/session-data-sets.md) |
| See how watchbill's pieces fit, and what it serializes | [doc/explanation/watchbill-architecture.md](./doc/explanation/watchbill-architecture.md) |
| Snapshot a file tree into ClickHouse and query it | [doc/howto/lading-snapshot-store.md](./doc/howto/lading-snapshot-store.md) |
| Ingest a markdown vault and query its graph, tags and properties | [doc/howto/markdown-facts-obsidian-queries.md](./doc/howto/markdown-facts-obsidian-queries.md) |
| Write a report that holds its own data — a markdown notebook of stored records, collected once and read without running a query | [doc/howto/sealed-notebooks.md](./doc/howto/sealed-notebooks.md) |
| Save the open windows and their layout as one launcher entry, or commit such a set to a book | [doc/howto/workstatelets.md](./doc/howto/workstatelets.md) |
| Show an Arrow record as a table — sortable headers, full-cell row selection, widths that persist | [doc/howto/recordtable-grids.md](./doc/howto/recordtable-grids.md) |
| Draw a graph over a slippy map | [doc/howto/graph-on-a-map.md](./doc/howto/graph-on-a-map.md) |
| Draw a gridded vector field (wind, currents) on a map | [doc/howto/vector-field-on-a-map.md](./doc/howto/vector-field-on-a-map.md) |
| Read, measure or show an image — 16-bit and float samples, a display recipe, region statistics, the viewer widget | [doc/howto/image-engine.md](./doc/howto/image-engine.md) |
| Run an app in a browser tab — build the bundle, serve it, what the tab lacks | [doc/howto/imzero2-in-the-browser.md](./doc/howto/imzero2-in-the-browser.md) |
| Design or write an app under `apps/` — data as Arrow, a readable state machine, tasks and progress, the operations catalog and help book, honest analysis, IDS look, the frame cost model | [doc/skills/keelson-app/SKILL.md](./doc/skills/keelson-app/SKILL.md) |
| Decide what a window shows and how a person operates it — who it is for, the order of work, which control instead of a button, words, space, how to check a screen | [doc/skills/keelson-ux/SKILL.md](./doc/skills/keelson-ux/SKILL.md) |
| Drive a running app, or write a headless scene that asserts and captures | [doc/skills/imzero2-drive/SKILL.md](./doc/skills/imzero2-drive/SKILL.md) |
| Diagnose janky / laggy rendering | [doc/howto/imzero2-render-troubleshooting.md](./doc/howto/imzero2-render-troubleshooting.md) |
| Report a vulnerability | [SECURITY.md](./SECURITY.md) |

## Build & test: read this first

**Always pass the repo's build tags**, even though [`./tags`](./tags) has been
empty since ADR-0212 retired the last one. Every `go build` / `test` /
`vet` / `run` reads the file rather than hardcoding its contents, so a tag added
later reaches every invocation at once:

```sh
go test  -tags="$(cat ./tags)" ./...
go build -tags="$(cat ./tags)" ./...
```

Editors and LSP read it the same way — export `GOFLAGS=-tags=<contents of
./tags>` so gopls resolves symbols. Details:
[ENGINEERING_PRACTICES §3 — Build-tag discipline](./doc/ENGINEERING_PRACTICES.md#3-build-tag-discipline).

**Building an artifact? Source the build environment.** Two files hold every
flag a shipped binary depends on, so no two build scripts can disagree
([ADR-0215](./doc/adr/0215-retire-mimalloc-reproducible-builds.md)):

- [scripts/dev/go-build-env.sh](./scripts/dev/go-build-env.sh) — tags,
  `-trimpath -buildvcs=auto`, `CGO_ENABLED=0`, `GOTOOLCHAIN` pinned to go.mod.
- [scripts/dev/rust-repro-env.sh](./scripts/dev/rust-repro-env.sh) — the
  `--remap-path-prefix` pair, beside `--locked` on every cargo invocation.

**`fast_alloc` / mimalloc is retired — do not reintroduce it.** Its C sources
compile `__DATE__, __TIME__` into the binary, so every build carried a wall
clock and no release artifact could ever be byte-reproducible. The manifest note
where the feature used to be has the measurement.

**Check module drift with `go mod tidy --diff`**, not `tidy` followed by
`git diff` — the `--diff` form reports drift without mutating `go.mod` / `go.sum`.

**Tests needing a live server or a heavy dependency go in the integration
lane** — `//go:build integration`, run by
[scripts/ci/gotest-integration.sh](./scripts/ci/gotest-integration.sh), never by
the default `go test ./...`. Details:
[ENGINEERING_PRACTICES §4 — Tests](./doc/ENGINEERING_PRACTICES.md#4-tests).

## Version control

Development is **trunk-based**: commit directly to `main`, keep every commit
buildable, keep commits small and single-concern. Full rules in
[CODINGSTANDARDS § Version Control](./CODINGSTANDARDS.md#version-control).

**Stage and commit by explicit path.** A working tree may be shared by more than
one concurrent agent session against a single git index, so `git add -A` can race
and clobber another session's staged work. Scope every commit to the files you
changed: `git commit -- <paths>` (or `git add <paths>` first).

**Type every commit subject.** `type(scope): summary`, with `!` before the
colon on a breaking change. Follow the rule, not the last few subjects in
`git log`. The types, the scope rules and what counts as breaking:
[CODINGSTANDARDS § Version Control](./CODINGSTANDARDS.md#version-control).

**Don't commit unless asked.** Leave changes in the working tree for review.

## Design before code

For anything past a small, local change — a **new package or non-trivial
subsystem** — start with a design dialogue, and an ADR where it warrants one.
Agree on the shape before writing the implementation. See
[CODINGSTANDARDS § Design Before Code](./CODINGSTANDARDS.md#design-before-code).

When a peripheral piece is heavy or undecided, **descope it rather than gate the
whole design on it**: ship the light cut, record the deferral (an ADR, or a
`// deferred:` note), and move on. Don't block on the hardest 10%.

## ADRs

Architecture Decision Records in [doc/adr/](./doc/adr/) are the primary record of
*why*. Editing policy follows lifecycle stage:

- **Proposed / pre-acceptance** ADRs are living snapshots — edit in place and
  compact the exploration away, but keep the kill-reasons for rejected options.
- **Accepted** ADRs change only via dated entries under `## Updates`, never
  silent rewrites.
- A new decision that supersedes an old one gets its **own** ADR that references
  the superseded one.

## Writing style for committed prose

Repo docs are **descriptive and humble**. No taglines, manifestos, self-praise,
or quality claims ("robust", "comprehensive", "production-grade"). Lead with the
caveat; prefer retracting an overstatement to hedging it. Match the surrounding
document's tone.

## Detail budget

A document carries the decision and what justifies it; the tree carries
everything else. Before a sentence goes into a doc or ADR, two tests: could a
reader **regenerate it from the code** — then link, don't transcribe; would it
**go false after a refactor that doesn't revisit the decision** — then it
describes the environment, not the decision: anchor it to what survives (a
symbol, an `ADR-NNNN` marker, a registry key), date it, or drop it. Line
numbers, call-site inventories, step-by-step implementation plans, pasted test
output, "today" / "currently" / "not yet", and the route by which the decision
was reached all age in weeks. The shapes and what to do with each:
[DOCUMENTATION_STANDARD §4 — What to leave out](./doc/DOCUMENTATION_STANDARD.md#what-to-leave-out).

## Measurement claims

Trial numbers are the most mis-quoted content in this repository, because a
ratio survives being extracted from its page and its conditions do not. Before
repeating any figure from [doc/trials/](./doc/trials/):

- Quote the trial README's **§0 citable claim**, which states the condition
  the figure holds under. Tables under `runs/` are per-arm evidence.
- **No figure travels without the pair of arms it compares.** Several arms in
  these trials deliberately measure a *mistake* — a wrong read path, a missing
  declaration — and their numbers are not the system's cost.
- Superseded figures are deleted rather than annotated, so a number still in
  the tree is meant to be there; one you find in git history is not.

Full rules: [doc/trials § Citing a trial](./doc/trials/README.md#citing-a-trial).

## Privacy — this repo is public

Don't leak working context into committed files: no private or sibling repo
names (beyond this one), no personal filesystem paths (`/home/...`), no session
or data-volume counts, no individuals' personal details. Use generic
placeholders, and grep your diff for these before committing.

## Provenance / legacy markers

Authorship and AI-assistance provenance are tracked via **git trailers**, not
in-file build tags. The former `llm_generated` build-tag governance was retired
(ADR-0083) — do **not** reintroduce `//go:build llm_generated` (or similar)
markers on generated or AI-assisted files.

## Screenshots

Reach for the most specific built-in capture path before a generic one — each
step below only earns its keep once the step above can't reach the state you
need:

1. **Single widget, isolated.** The demo registry's `TestDriver`
   ([ADR-0057](./doc/adr/0057-demo-registry-and-drivers.md)) — set
   `IMZERO2_SCREENSHOT_DIR` (plus `IMZERO2_SCREENSHOT_SIZE`,
   `IMZERO2_SCREENSHOT_DETERMINISTIC`; see [doc/env-vars.md](./doc/env-vars.md))
   and run `hmi.sh`. Captures one PNG + one SVG per registered `Demo`.
2. **One app, a real scenario.** The headless host and its driver
   ([ADR-0154](./doc/adr/0154-headless-carrier-tree-and-driver.md)): launch
   the app with no compositor, then `imzero2 drive` reads the accessibility
   tree, clicks and types by widget name, and writes a PNG on a `capture`
   step. A repeatable scenario is a *scene document* — a launch spec, an
   optional query and a trace in one markdown file — run by
   `scripts/dev/scene.sh`
   ([ADR-0248](./doc/adr/0248-imzero2-scenes-one-runner-and-assertions-in-the-trace.md));
   [apps/play/scenes](./apps/play/scenes) is the maintained tour. The format
   and the step vocabulary are in the
   [imzero2-drive skill](./doc/skills/imzero2-drive/SKILL.md); driving a host
   by hand is
   [launch-apps-non-interactively](./doc/howto/launch-apps-non-interactively.md).
   An app's seed variables (play's `BOXER_PLAY_SQL`,
   `BOXER_PLAY_FOCUS_*`, declared per
   [ADR-0009](./doc/adr/0009-environment-variable-registry.md)) put it in a
   starting state; the driver does the rest. A new app needs no capture knobs
   of its own — play's `BOXER_PLAY_SCREENSHOT` family predates the driver and
   is not a pattern to copy.
3. **Interactive, on the desktop host.** [`egui-mcp`](./doc/howto/egui-mcp.md) —
   `EGUI_INSPECTION=1` attaches an agent to the live eframe window to click,
   type, and `screenshot` mid-session. Use it when the thing under test is the
   desktop build itself; the headless driver in (2) covers everything else and
   needs no display.
4. **OS-level screenshot.** Last resort, for when 1–3 genuinely can't reach
   the target state (e.g. a transient dialog outside imzero2's control).
   This is the generic method the other three exist to avoid — if you land
   here, say so and note why.

## Subsystem notes (when you touch them)

- **leeway** — the data-mapping engine, a six-stage pipeline:
  describe → IR → map → DDL → marshal → query. Get oriented from the leeway ADRs
  (e.g. ADR-0066) before changing a stage; a change in one stage usually has a
  downstream pass that must move with it. **Reading a leeway table from SQL is
  a solved problem** — start at
  [doc/explanation/leeway-sql-read-surface.md](./doc/explanation/leeway-sql-read-surface.md)
  rather than hand-writing array arithmetic, which a measured trial found
  costs up to 3× and can silently truncate.
- **egui2 / imzero2** — the UI layer. The IDL is the source of truth: edit it
  under `definition/` and regenerate with `app egui2gen generate`. Do **not**
  hand-edit generated dispatch code (`interpreter.rs` is hybrid — only the marked
  region regenerates). Multi-child Go widgets must scope their id stack
  (`c.IdScope(...)`); a mismatched id stack compiles and vets clean but panics at
  render. A Go widget under `widgets/` is one of three shapes — fluid,
  immediate-mode, semi-retained — with one contract each
  ([ADR-0267](./doc/adr/0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md),
  written out in the imzero2 skill §21); `widgets/conformance` checks the
  mechanical rules over every package, with an empty allowlist.
- **Browser host digest** — any change under `rust/imzero2/` (or a bindings
  regeneration) changes the browser tab's Rust host, whose SHA-256 is recorded
  in `tabhost/browserhost.sum` and checked by the `tab-host` workflow when it is
  dispatched (manual only — nothing checks it on push).
  In the commit that changes it, refresh the file:
  `go run ./public/thestack/cmd/imzero2tab hostdigest --write`. Compute it from
  the commit being pushed — another session's Rust change in between makes it
  stale again ([ADR-0278](./doc/adr/0278-tab-mode-for-downstream-apps.md) SD5).
- **nanopass / dsl** — the SQL pipeline. Fix downstream passes for the canonical
  (function-call) form; if a shape isn't canonicalised, fix the canonicalize
  pass, not the consumer.

---

*Maintainers: keep this file short. New rules of general applicability belong in
CODINGSTANDARDS.md or ENGINEERING_PRACTICES.md — link them here, don't inline
them.*
