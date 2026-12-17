---
type: explanation
audience: prospective consumers and integrators evaluating adoption
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-09-23
---

> Where this page and an ADR disagree, the ADR is the record. Regulatory
> references are engineering context, not legal advice.

# Why boxer is shaped this way

Boxer reimplements or vendors a lot of code that most teams pull from external
packages or hosted services. Without knowing why, that looks like
not-invented-here syndrome. This page lays out the seven premises behind those
choices, what each one costs, and how each one can fail. For what the packages
actually do, see [README.md](../../README.md); for individual decisions, see
[doc/adr/](../adr/).

Four trends make owning more of the stack more practical than it used to be:

- AI coding tools cut the cost of writing and maintaining in-house code.
- New EU rules attach product liability and cyber-resilience duties to shipped
  software.
- Supply-chain attacks on open-source packages have moved from theory to
  routine incidents.
- Memory-safe languages are shifting from good advice to regulatory
  expectation.

## The core bet

Boxer bets that a small team can own its data-engineering stack completely.
Operational sovereignty here means every essential component is either vetted
and pinned, vendored, ported into this tree, or written in-house, so everything
builds offline, runs without hosted services, and can be audited from source
([airgapped build](../howto/airgapped-build.md),
[ADR-0095](../adr/0095-airgapped-build-bundle.md)).

Owning everything gets expensive fast if you write it all by hand. The seven
premises below address those costs step by step:

| Premise | Core idea | Why it is needed |
| --- | --- | --- |
| **P1** | Dependencies are owned | Keep the set of trusted third-party code small and auditable. |
| **P2** | Problem-oriented languages, boring host | Keep hand-written code small enough for a small team to maintain. |
| **P3** | One machine-readable data spine | Reuse one schema model across memory, wire protocols, and ClickHouse. |
| **P4** | The toolkit is its own first workload | Catch data-model bugs early by running boxer on its own metrics and logs. |
| **P5** | Mechanical sympathy | Keep resource use low enough to self-host on ordinary hardware. |
| **P6** | One architect, machine-checked | Use automated checks and written ADRs to hold quality without a big review team. |
| **P7** | Interfaces split by task complexity | Match UI investment to the task, from classic widgets up to AI agents. |

## Premises

### P1 — Dependencies are owned

Every critical dependency is treated as code the project must be able to keep
running on its own. Boxer imports an external library while trusting it stays
cheap, and vendors, ports, or rewrites it when that stops being true. Anything
that can neither be trusted nor owned is avoided.

There are legal, technical, and human reasons for this. The EU Product
Liability Directive (Directive (EU) 2024/2853) and the Cyber Resilience Act
(Regulation (EU) 2024/2847) expect vulnerability handling, SBOMs, and security
accountability that are hard to deliver for code you cannot read or patch.
Supply-chain compromises are a known attack class, and every external package
also imports its maintainers' incentives. The 2024 `xz-utils` backdoor showed
all three problems at once.

The goal is low coupling, not zero dependencies. Boxer still imports vetted
packages like Apache Arrow, embedded KV stores, a Markdown parser, and CLI
helpers. A library stays an external import when it is stable, permissively
licensed, pure Go (no cgo), free of cloud service ties, and free of wire or
callback contracts that leak into boxer's internals. Components get ported or
rewritten when they fail those checks, when they must work on both the UI and
data sides of the stack, or when they need to emit structured observability
records into `boxer.facts` (P4).

- **Gains:** source-level auditability, reproducible offline builds, and
  insulation from upstream breakage, relicensing, or service shutdowns.
- **Costs:** maintenance work that mainstream stacks split across a wider
  community, and fewer outside users hitting edge cases.
- **Examples:** CycloneDX license gate
  ([ADR-0004](../adr/0004-license-gate-cyclonedx.md)), embedded Kafka port
  ([ADR-0005](../adr/0005-streaming-persisted-kafka-from-connect.md)), vendored
  ports under `internal/`, and the [airgapped build](../howto/airgapped-build.md)
  ([ADR-0095](../adr/0095-airgapped-build-bundle.md)).

### P2 — Problem-oriented languages, boring host

Alan Kay's STEPS project
([STEPS Toward the Reinvention of Programming](https://tinlizzie.org/VPRIPapers/tr2012001_steps.pdf))
showed how much bulk disappears when software is written in small languages
matched to the problem domain. Boxer applies a conservative version of that
idea. Domain logic is written in compact descriptions (leeway schemas, the
FFFI2 interface definition language, and nanopass SQL rewrite passes), while
the host environment stays conventional: Go, standard toolchains, ordinary CI,
and no custom virtual machine. Roughly a third of boxer's Go code is generated
from those descriptions, so contributors edit the descriptions and regenerate.

A related guideline comes from the Scheme reports: keep a language compact "not
by piling feature on top of feature, but by removing the weaknesses and
restrictions that make additional features appear necessary"
([R5RS, Introduction](https://schemers.org/Documents/Standards/R5RS/HTML/r5rs-Z-H-3.html)).
Boxer's description languages stick to a small set of composable primitives so
new needs are solved by combining existing parts.

- **Gains:** less hand-maintained code, schema changes propagate via
  regeneration, and checked-in `.out.go` files keep generated diffs easy to
  review.
- **Costs:** contributors have to learn repo-specific description languages,
  and a bug in a generator affects every generated target at once.
- **Examples:** leeway codegen
  ([ADR-0066](../adr/0066-leeway-dql-clickhouse-readback-generator.md),
  [ADR-0101](../adr/0101-leeway-marshall-mixed-shape-sections.md)), nanopass
  SQL rewrites ([ADR-0002](../adr/0002-nanopass-discipline.md),
  [ADR-0006](../adr/0006-nanopass-environment-and-first-class-pass.md)), and the
  FFFI2 IDL
  ([ADR-0049](../adr/0049-fffi2-deferred-block-scope-buffer-memoization.md)).

### P3 — One machine-readable data spine

Data and schemas outlive the apps that produce them, so the durable asset is
the data model. Boxer standardizes on one model, leeway, and generates Go
structs, bus messages, ClickHouse DDL, and SQL read helpers from it. New
subsystems plug into this shared model instead of inventing separate tables and
wire formats.

Because schema metadata (column types, table descriptors, and encoding flags)
stays machine-readable at runtime, tooling stays generic. One schema inspector,
one SQL workbench, one data catalog, and one AI agent work across any
conforming table with no per-app glue code.

- **Gains:** one schema drives memory, wire, and storage; new features add a
  projection instead of a new storage layer; generic tools work on every table
  automatically.
- **Costs:** you have to learn leeway's vocabulary (backbone, payload,
  sections, memberships) upfront before the benefits show up.
- **Examples:** data contracts
  ([ADR-0060](../adr/0060-leeway-data-contracts-odcs.md)), columnar wire and
  ingestion format
  ([ADR-0089](../adr/0089-rowdml-serialization-clickhouse-native-ingestion.md)),
  runtime introspection tables
  ([ADR-0094](../adr/0094-keelson-introspection-tables.md)), and generated
  record stores
  ([ADR-0100](../adr/0100-recordstore-generated-leeway-clickhouse-store.md)).

### P4 — The toolkit is its own first workload

Boxer collects, stores, and displays its own telemetry using the same stack it
offers to users. System metrics, Go runtime stats, structured errors, query
runs, grants, and app launches all flow as leeway records into ClickHouse and
appear in boxer's own dashboards.

The same habit applies to the codebase itself. Profiles, test coverage, lint
output, ADR status, and commit authorship are stored as structured data that
can be queried with SQL, and opt-in profiling is enabled with a single flag.

- **Gains:** the entire data pipeline is exercised continuously on real
  workloads, so bugs in storage or rendering show up immediately on boxer's own
  screens.
- **Costs:** broader scope. A plain library would leave collectors, storage
  plumbing, and UI to external tools, whereas boxer builds all three.
- **Examples:** system and Go runtime monitors
  ([ADR-0020](../adr/0020-imzero2-imztop-resource-monitor.md),
  [ADR-0061](../adr/0061-imzero2-imzrt-go-runtime-dashboard.md)), metrics data
  plane ([ADR-0090](../adr/0090-sysmetrics-pubsub-data-plane.md)), and query
  observability ([ADR-0115](../adr/0115-query-observability-data-plane-strategy.md)).

### P5 — Mechanical sympathy

Good performance comes from laying out data the way hardware actually reads it.
Boxer uses columnar, structure-of-arrays layouts throughout (leeway columns,
Arrow batches, and ClickHouse storage), pays attention to struct alignment and
cache locality, and tracks UI frame budgets. The aim is solid default
efficiency across the stack without needing late-stage rewrites.

That efficiency makes self-hosting (P1) realistic: the apps, UI renderer, local
query workers, and ClickHouse all run comfortably on modest hardware a small
team owns outright.

- **Gains:** predictable resource footprints on self-hosted machines, and
  performance regressions stand out clearly when they happen.
- **Costs:** columnar structures are less ergonomic than ordinary Go structs
  and slices, and a small amount of `unsafe` code lives in
  [`public/unsafeperf`](../../public/unsafeperf) where each use must be
  justified.
- **Examples:** columnar wire format
  ([ADR-0089](../adr/0089-rowdml-serialization-clickhouse-native-ingestion.md)),
  ClickHouse as the query engine, opt-in profiling
  ([ADR-0212](../adr/0212-split-pprof-http-listener.md)), and
  [`public/unsafeperf`](../../public/unsafeperf).

### P6 — One architect, machine-checked

Boxer is written by one architect with heavy AI assistance under automated
governance. Third-party pull requests are not accepted, commit authorship is
tracked in git `Co-Authored-By` trailers, and quality is checked by automated
tools (linters, golden tests, contract snapshots, conformance suites, and
live-server tests) instead of manual PR review.

When AI makes generating code cheap, verification and recorded intent become
the scarce resources. Boxer puts its effort into written ADRs and automated
gates so decisions stay traceable and regressions fail loudly.

- **Gains:** consistent design across the whole tree, written rationale in
  place of tribal knowledge, and auditable authorship history.
- **Costs:** a bus factor of one (softened, not eliminated, by the ADRs),
  output bounded by one person and their tooling, and no support channel or
  community roadmap.
- **Examples:** [AI codegen declaration](../../README.md#ai-codegen-declaration),
  trailer-based authorship
  ([ADR-0083](../adr/0083-retire-llm-generated-build-tags.md)), and governance
  tools in [`public/gov`](../../public/gov).

### P7 — Interfaces split by task complexity

Different tasks need different kinds of UIs, so boxer splits interface work
into three tiers:

1. **Routine tasks (classic UIs):** predictable, discoverable apps built on a
   shared design system with automated lint checks.
2. **Analytical tasks (disposable views):** SQL workbenches, Markdown-defined
   applets, and sealed notebooks assembled from reusable widgets. The widget
   kit is the lasting product; individual views stay cheap to create and
   discard.
3. **Open-ended tasks (agentic workflows):** language models drive the same
   apps through declared commands, scoped permissions, a pre-execution journal,
   and SQL introspection tables (P3) instead of fragile GUI clicking.

- **Gains:** UI work goes where it pays off: consistency for everyday tools,
  fast composition for analysis, and auditable APIs where fixed screens fall
  short.
- **Costs:** middle-tier applets stay lightweight prototypes instead of
  polished standalone apps, and agent workflows inherit LLM failure modes that
  rely on grants, journaling, and verification (P3, P6).
- **Examples:** IDS design system
  ([ADR-0029](../adr/0029-imzero2-design-system-and-policy-as-code.md)), `play`
  ([ADR-0097](../adr/0097-play-reactive-query-graph.md)), SQL applets
  ([ADR-0132](../adr/0132-sqlapplet-sql-defined-applets.md)), sealed notebooks
  ([ADR-0371](../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)),
  introspection tables ([ADR-0094](../adr/0094-keelson-introspection-tables.md)),
  and the [agentic layer](./agentic-layer.md)
  ([ADR-0265](../adr/0265-chat-app-over-retained-model-calls.md),
  [ADR-0269](../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md),
  [ADR-0308](../adr/0308-the-run-journal-is-the-only-source-of-model-input.md)).

## Standing commitments

Four technology choices underpin the integrated stack (each argued in its own
ADRs):

- **Go and Rust:** Go hosts the apps and data pipelines while Rust renders the
  UI and selected bridges. First-party code avoids linked C/C++ (for instance,
  H3 geospatial indexing runs in sandboxed WebAssembly via `wazero`,
  [ADR-0003](../adr/0003-h3-wasm-bridge.md)).
- **ClickHouse:** the C++ database and query engine runs out-of-process behind
  HTTP and pipes, outside the Go/Rust memory-safety boundary.
- **Immediate-mode UI (`egui`) over a framed FFI:** builds and runs with no
  browser engine or web stack.
- **Code generation over reflection:** generated `.out.go` files are committed
  and diffed like hand-written code.

## What this costs you

Every adopter pays these costs regardless of which premise drew them in:

- **Alpha stability:** APIs break, sometimes in large batches. Stability tiers
  are drafted in [VERSIONING.md](../../VERSIONING.md)
  ([ADR-0389](../adr/0389-stability-tiers-per-package-and-what-a-version-number-promises.md),
  proposed) and bind nothing until accepted.
- **House idioms and terms:** structured errors (`eb` and `eh`) in place of
  `fmt.Errorf` chains, columnar layouts instead of object graphs, and
  repo-specific terms (backbone, payload, sections, memberships, passes) that
  do not carry over from other Go repos.
- **Multi-toolchain stack:** the integrated stack needs Go, Rust, and
  ClickHouse. (Standalone Go leaf libraries need Go only.)
- **Build-tag flag:** build commands pass `-tags="$(cat ./tags)"` to stay
  aligned with CI. `./tags` has been empty since ADR-0212, so no tags are
  required, and keeping the flag avoids surprises if one is added later
  ([ENGINEERING_PRACTICES §3](../ENGINEERING_PRACTICES.md#3-build-tag-discipline)).
- **Single maintainer:** no third-party PRs and no support channel.

## Who this is for

Boxer fits a small team that shares P1 (needing offline builds, source
auditability, or vendor independence) and wants the integrated leverage of
P2–P5. It is also useful if you want to read a working example of these ideas;
the decision log in `doc/adr/` is as informative as the code.

Several leaf packages are ordinary Go libraries that need none of these
commitments, including Obsidian Markdown parsing, axis-tick placement, Golay
error correction, compression similarity, road routing, and Swiss geodesy. The
closer a package is to the core stack (`leeway`, `keelson`, `imzero2`), the
more of these premises you inherit.

Boxer is a poor fit for teams looking for a stable API, commercial support, a
large community ecosystem, or drop-in third-party components.

## How this bet fails

Each premise can fail in a specific, observable way:

- **P2 fails** if code generators become harder to maintain than the code they
  emit.
- **P3 fails** once new subsystems bypass the shared data model with one-off
  tables or separate telemetry stores; at that point the not-invented-here
  critique becomes right.
- **P5 fails quietly** if nobody checks profiles and frame budgets anymore,
  which is why P4 ties efficiency claims to real measurements.
- **P6 fails** at its bus factor; ADRs and automated gates soften the risk but
  cannot remove it.
- **P7 fails** if disposable applets harden into unowned products, or if
  agent-facing APIs drift out of sync with the actual apps.

Warning signs are easy to spot from the outside: recent ADRs that ignore the
shared data model, new subsystems adding bespoke storage tables, or vendored
code growing without ADRs explaining why it was added.

## Further reading

- [positioning-statement](./positioning-statement.md): six-slot positioning
  statement with ADR traceability.
- [doc/ARCHITECTURE.md](../ARCHITECTURE.md): process boundaries, deployment
  modes, and data storage.
- [doc/adr/INDEX.md](../adr/INDEX.md): index of all architecture decisions.
- [ENGINEERING_PRACTICES](../ENGINEERING_PRACTICES.md): local gates, CI
  workflows, and static analysis.
- [CODINGSTANDARDS](../../CODINGSTANDARDS.md): Go style rules and
  design-before-code process.
- [iso25010-assessment](./iso25010-assessment.md): dated ISO/IEC 25010
  evaluation (and its figure-free companion
  [iso25010-temperament](./iso25010-temperament.md)).
