---
type: adr
status: withdrawn
date: 2026-11-07
withdrawn-date: 2027-01-01
---

> **Status: withdrawn (2027-01-01) — retracted before acceptance, never implemented.** Kept under the append-only ADR convention as a record of the option and why it was set aside; see [Status](#status). Do not implement.

# ADR-0360: kernels — composite data products as keelson calls with relation arguments, under a governor the deployment picks

## Context

In data-mesh terms, boxer covers two of the three product kinds. A windowed app is a consumer-facing product: it declares operations, and an agent drives them under a task grant ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)). Headless services, watchbill handlers, and daemons such as `queryrunsd` are infrastructure: long-running components governed by the host or by systemd ([ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md), [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md), [ADR-0223](./0223-watchbill-durable-work-on-facts.md), [ADR-0115](./0115-query-observability-data-plane-strategy.md)).

Boxer has no unit for the third kind, the composite data product: a declared function from relations and scalars to a relation, registered so a consumer, window, agent, or schedule can invoke it while recording what it read and wrote. [units-of-work-design-space](../adr-background-work/units-of-work-design-space.md) (draft) classifies every executable unit in the repository across sixteen dimensions and identifies this composite table-function gap (G1), even though the surrounding pieces already exist:

- A `keelson(...)` table accepts typed named arguments and returns Arrow records in every lane. Natively, the SQL engine snapshots each call into a temporary table before running the query; in a browser tab, the trivial evaluator executes it directly ([ADR-0290](./0290-keelson-named-arguments-and-a-trivial-sql-endpoint.md)). Because its arguments are scalars only, it works as a data source and cannot compose other tables.
- An ad-hoc dataset serves as a window's output port: an Arrow record published under an alias, sealed to one process, and read as `keelson(alias)` under a type gate and a per-dataset quota ([ADR-0240](./0240-adhoc-datasets-v2-sealed-store-owned-capability.md)).
- System apps join the standard operations contract ([ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md)). Each operation declares its effect, and a command exposes a read-only preview through `DryRun` ([ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md)).
- Durable jobs are stored as rows in watchbill. Each agent-caused job runs in a dedicated child process spawned from the running binary, bounded by a procpool slot ([ADR-0344](./0344-agent-caused-jobs-in-a-process-of-their-own-and-the-entry-frame-every-stack-carries.md), [ADR-0285](./0285-procpool-pre-spawned-workers-behind-a-spawner.md)).
- A long-lived listener worker was withdrawn before acceptance because a second worker model added a separate security boundary without a demonstrated need ([ADR-0333](./0333-listener-pools-a-long-lived-gated-clickhouse-local-behind-ch-local-exec.md), withdrawn).

The repository also relies on four process governors without documenting how a shared unit spans them:

- **systemd** governs daemons: subcommands of the main binary with no manifest, no row in `keelson.apps`, and no task grant, operating under the unit's authority.
- **keelson** governs headless services: apps with a manifest, an instance key, boot and deny predicates (`KEELSON_SERVICES_WHERE`, `KEELSON_SERVICES_DENY_WHERE`), runtime claims, and lifecycle operations on the app center (ADR-0352, [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md)), without automatic restart on failure.
- **The host worker pool** governs one-shot child processes spawned for agent-caused watchbill jobs (ADR-0344).
- **The SQL engine** governs scripts that ClickHouse spawns.

A kernel must be declared once and run under whichever governor a deployment chooses, so composite products do not split into four incompatible mechanisms.

Three adjacent gaps in the design space remain out of scope: WebAssembly sandboxing (G2), scheduled runs owned by keelson (G3), and session-long stateful code supplied at run time (G4). Putting arbitrary runtime code into a long-lived session would let an agent execute inside the kernel, which [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) O4 rejected.

## Design space (QOC)

**Question.** How should a composite data product be declared, invoked, and executed so one declaration serves SQL callers, agents, durable jobs, and all four governors?

**Options.**

- **O1:** A `keelson(...)` table with relation arguments. Extend ADR-0290's table provider with inputs that name other keelson tables, a declaration specifying schema, effect, and version, and a single worker protocol shared by every governor.
- **O2:** Engine-side only. Use ClickHouse executable table functions and UDFs declared in server configuration and spawned by the server.
- **O3:** A sandboxed runtime executor. Accept caller-supplied code and run it per call inside an interpreter or WebAssembly guest that calls back into the host.
- **O4:** SQL applets as the composite unit. Use a document-declared window whose result is published as an ad-hoc dataset.
- **O5:** Watchbill job kinds as the composite unit. Model every composite product as a durable job that writes its output to `boxer.facts`.

**Criteria.**

- **C1:** Reach. Callable from SQL natively, in a browser tab without ClickHouse, and from an external reader.
- **C2:** Agent safety. Drivable under a task grant with an effect declared before the call.
- **C3:** Governor neutrality. One declaration runs under keelson, the host worker pool, the SQL engine, and systemd.
- **C4:** Self-serve authoring. Declarable in a committed document without rebuilding the binary.
- **C5:** Queryable lineage. Every run records what it read and wrote as a fact.
- **C6:** Minimal new infrastructure. Reuses existing registries, protocols, and gates.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 | O5 |
|----|----|----|----|----|----|
| C1 | ++ | −  | −  | −  | −− |
| C2 | ++ | −− | −  | +  | +  |
| C3 | ++ | −− | −  | −− | −  |
| C4 | +  | +  | ++ | ++ | −− |
| C5 | ++ | −  | −  | −  | +  |
| C6 | +  | ++ | −− | +  | +  |

O2 is retained as one of O1's governors. O3 recreates rejected gap G4: no reviewer can inspect the side effects of caller-supplied code before it runs. O4 remains a consumer-facing window product. O5 forces durable storage onto pure calls that complete in milliseconds.

## Decision

We introduce **kernels**: declared, stateless table functions taking scalar and relation arguments and returning an Arrow table. Each kernel is registered as a `keelson(...)` table and listed in `keelson('kernels')`. Callers invoke it from SQL as `keelson('<name>', <scalar> = ..., <relation> = '<table>')` in every lane ADR-0290 serves, drive it from agents through operations, and enqueue it durably as a watchbill kind. Whichever governor the deployment selects executes it through one pipe-based worker protocol, and every execution writes one lineage fact.

### SD1 — The declaration

A kernel declares a name, a version, scalar arguments (ADR-0290 §SD1), relation arguments with required Arrow schemas matched by column name and type, and an Arrow output schema. It also declares an effect class from ADR-0269 §SD2 (`none` for a pure kernel, `run` for one that writes facts). Its implementation is either a compiled Go function or a SQL statement with `{slot:Type}` parameters that reads its relation arguments as keelson tables. A WebAssembly kind is deferred (Q1).

Kernels register in the introspection registry, exposing `keelson('kernels')` as an introspection provider alongside `keelson('services')`. A deployment selects which kernels a process offers through SQL predicates composed with the launch limit, following the boot-selection and deny-predicate model used for services (ADR-0352 §SD3, [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md) §SD5).

### SD2 — A relation argument names a keelson table

A relation argument names a registered provider, an ad-hoc dataset alias, or another kernel call. Natively, the SQL engine snapshots the referenced tables first and the kernel afterwards in dependency order, refusing cycles. Subqueries are disallowed as direct arguments; callers publish a subquery result as an ad-hoc dataset and pass its alias.

ADR-0240's type gate and per-dataset quota bound every relation input, keeping kernel inputs within dataset memory limits. In a browser tab, ADR-0290 §SD3's trivial evaluator accepts any relation source it can evaluate, including a `WITH` CTE over `keelson(...)` calls. Native `WITH` queries as relation arguments are deferred (Q2), because ClickHouse cannot materialize a CTE's rows before the enclosing statement runs.

### SD3 — The governor is a deployment property

A kernel's declaration omits where it runs. Four deployment governors are defined, and authority, process isolation, attribution, and failure handling follow the chosen governor:

| Governor | Execution | Authority | Isolation | Attribution | Failure handling |
| --- | --- | --- | --- | --- | --- |
| caller | Go implementation on the caller's goroutine | caller's | entry frame | call context | returned to caller |
| host pool | one-shot child of the running binary in a procpool slot | task grant, attested per ADR-0344 §SD2 | child process | job id and run id | at-least-once via watchbill row; returned directly otherwise |
| engine | script spawned by ClickHouse in an executable pool | SQL server user | child process | none | managed by SQL server |
| systemd | daemon answering `url()` pulls on loopback, like `queryrunsd` | systemd unit | unit hardening | component mark | `Restart=` |

On-demand execution is the default: each call acquires a slot and runs. Pre-spawning configures a per-kernel pool size alongside SD1's selection predicate. Kernels that must remain always available run behind a systemd unit, because only systemd provides automatic restarts. The engine governor is deferred until a benchmark compares ClickHouse executable scripts against the host worker pool (M7).

### SD4 — One worker protocol, no listener

An isolated worker is the running executable invoked as `kernel run --name <name>`, handling one call per process, matching the child-process model used for agent-caused watchbill jobs (ADR-0344). Scalar arguments, the output schema, and a lineage header travel as one JSON line; each relation argument arrives on stdin as an Arrow IPC stream in declared order; the output leaves on stdout as one Arrow IPC stream.

The rejection reasons from [ADR-0333](./0333-listener-pools-a-long-lived-gated-clickhouse-local-behind-ch-local-exec.md) (withdrawn) apply here: a long-lived listener worker introduces a second worker model and boundary to maintain, while warm one-shot child processes stay within the latency target. Because the protocol uses standard pipes, the same executable serves the host worker pool, a ClickHouse executable pool, and a loopback pull daemon.

### SD5 — Caller interfaces

Four existing caller paths invoke kernels without inventing a new call mechanism:

| Caller | Interface | Governing ADR |
| --- | --- | --- |
| SQL (native or tab) | `keelson('<name>', ...)` | ADR-0290; the `keelson.query` gate (ADR-0253) keeps refusing calls with arguments per ADR-0290 §SD2 |
| Agent | Operations exposing a `query` (effect `none`) per pure kernel, an `Async` `run` command (ADR-0358, effect `run`) for writing kernels, and lifecycle commands (`drain`, `resize`, `stop`, effect `run`) | ADR-0345 rules; ADR-0315 `DryRun` provides the read-only preview of `run` |
| Durable work | Watchbill kind `kernel` with arguments naming the kernel, inputs, and output (ad-hoc alias or facts table) | ADR-0223; agent-caused rows execute via ADR-0344 |
| External reader | `url()` against a daemon's `/pull` endpoint using the refreshable-view pattern | ADR-0115 §S1 |

No agent command writes rows directly with `INSERT`, because bypassing the enqueue service would bypass ADR-0344 §SD2's grant attestation. Whether kernel lifecycle operations (`drain`, `resize`, `stop`) belong in a dedicated `kernels` system app or on the app center alongside service lifecycle operations ([ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md)) is recorded as open question Q7.

### SD6 — One lineage fact per run

A facts-bound record store ([facts-bound-record-stores](../explanation/facts-bound-record-stores.md), draft) adds one kind, `kernelRun`. Each row records the kernel name and version, governor, attribution key (SD3), digests for each relation input and the scalar arguments, output alias or target table, start and end timestamps, and outcome. With `kernelRun` in `boxer.facts`, both sealing checks from [data-product-composition](../explanation/data-product-composition.md) (draft, §2.1), finding outputs with no consumers (structural sealing) and finding sinks with non-positive utility (economic sealing), become standard SQL queries.

### SD7 — Labels and rights

A kernel never runs with rights wider than its caller's. Under the caller and host-pool governors, the dispatcher computes the output's label as the join of its inputs' labels (ADR-0311). The engine and systemd governors do not propagate labels, so any kernel placed there declares a single fixed output label, and operators must not assign kernels there whose inputs can exceed that label.

### SD8 — A document declares a SQL kernel

A SQL kernel is declared as a single Markdown document in a committed book, reusing ADR-0132 §SD1's convention: frontmatter specifies name, version, arguments, and output schema, and the first `sql` code fence holds the query. Books are committed in source control; runtime-authored kernels inherit ADR-0132 O4's deferral and trigger. SQL document kernels belong in the initial implementation (M5) because they allow authoring without rebuilding the binary.

### Deferred and open

- **Q1: WebAssembly kernel kind.** Corresponds to gap G2 in [units-of-work-design-space](../adr-background-work/units-of-work-design-space.md) (draft). Inherits the triggers from ADR-0162 option (c) and [agent-harness](../adr-background-work/agent-harness.md) (draft, §6 #13): a small shared guest package with bounded instruction budgets, never required inside a primary-key-prunable predicate. When added, it plugs into SD4's pipe protocol.
- **Q2: Native `WITH` query as a relation argument.** Requires ClickHouse to execute the CTE as a preceding statement, following ADR-0291's statement sets. Deferred until a caller cannot publish an ad-hoc alias instead.
- **Q3: Reused stateful workers.** A kernel retaining explicit state across calls corresponds to declared cross-call state (dimension D6 `declared` in the design space) and requires ADR-0315 §SD2's five-part stateful-tool contract. Out of scope here.
- **Q4: Scheduled kernels under keelson.** Corresponds to gap G3 in the design space; ADR-0308 §SD11 excludes window-less autonomous runs. Periodic runs use ClickHouse refreshable views or systemd timers until an initiation record exists.
- **Q5: Relation arguments over `url()`.** External ClickHouse callers inherit ADR-0290 Q4 unchanged.
- **Q6: Engine governor configuration.** Script location, wire format details, and ClickHouse pool settings wait for M7's benchmark.
- **Q7: Placement of kernel lifecycle operations.** [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md) placed service start, stop, pause, and resume operations on the app center instead of a separate services system app. Whether kernel lifecycle operations (`drain`, `resize`, `stop`) should join the app center or live in a dedicated `kernels` system app remains undecided.

### Milestones

- **M1 — Declaration and SQL invocation.** Registry, `keelson('kernels')`, in-process Go kernels, and relation arguments in both native SQL and browser tabs.
- **M2 — Agent operations and catalog.** Operations catalog for pure queries, `run`, and lifecycle controls (resolving Q7).
- **M3 — Lineage fact and sealing queries.** `kernelRun` record store and a `sqlapplet` book for lineage and sealing checks.
- **M4 — Host-pool worker and watchbill kind.** One-shot `kernel run` worker and watchbill `kernel` handler.
- **M5 — Document-declared SQL kernels.** Markdown book loader and validation.
- **M6 — Daemon pull endpoint.** `kernel serve` subcommand answering loopback `/pull` requests.
- **M7 — Engine governor.** Benchmark comparing ClickHouse executable scripts against M4 under `doc/trials/`, followed by implementation if justified.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `introspect.ArgSpec` (ADR-0290) | extended with a relation argument kind beside scalar kinds | `keelsonsql.ExpandWithArgs` dependency-ordered snapshots; trivial evaluator source rule |
| Introspection registry | adds `keelson('kernels')` and `keelson('kernel_workers')` | launch-limit and selection predicates; app center tables |
| Facts schema and keelson vocabulary | adds `kernelRun` kind and tag identifiers | generated record store; `boxer.facts` DDL |
| Operations contract (ADR-0269) | adds kernel query, `run`, and lifecycle operations | ADR-0345 system-app table or app center catalog (Q7) |
| Watchbill kinds | adds `kernel` kind | worker linked handlers; agent job lane |
| Main binary CLI | adds `kernel run` and `kernel serve` | agent job coordinator child invocation |
| Environment variables (ADR-0009) | adds `KEELSON_KERNELS_WHERE` and pool settings under `KEELSON_KERNELS_*` | [`doc/env-vars.md`](../env-vars.md) |

## Alternatives

The QOC matrix holds the main evaluation; the rejection reasons are:

- **Engine-side only (O2).** Cannot serve browser tabs, task grants, or data labels; retained only as one deployment governor.
- **Sandboxed runtime executor (O3).** Caller-supplied code hides its side effects until execution, repeating ADR-0269 O4's rejection and design-space gap G4.
- **SQL applets as the composite unit (O4).** An applet is a window whose grant ends when closed, and it cannot be passed as an input relation to another product.
- **Watchbill jobs as the composite unit (O5).** Every call becomes a durable row, which is unnecessary overhead for pure calls answering in milliseconds.
- **Long-lived listener worker.** Rejected for the reasons in [ADR-0333](./0333-listener-pools-a-long-lived-gated-clickhouse-local-behind-ch-local-exec.md) (withdrawn).
- **Subquery as a relation argument.** ClickHouse has no materialized rows for an inline subquery before the statement runs; publishing an ad-hoc alias avoids special planner hooks.
- **Separate kernel registry beside introspection.** A kernel is a table function; a second catalog would duplicate selection predicates, app-center views, and query gates.

## Consequences

### Positive

- Composite data products become a first-class unit alongside consumer windows and infrastructure services.
- One declaration executes under four governors; moving a kernel between them requires only a deployment configuration change.
- Lineage, sealing checks, and unused low-utility outputs (the "dead stratum" in [data-product-composition](../explanation/data-product-composition.md), draft) are queryable directly in SQL.
- Authors write SQL kernels in Markdown documents and Go kernels as providers without modifying host wiring.

### Negative

- Relation arguments materialize in memory under the ad-hoc dataset quota. Kernels over larger datasets must run as watchbill jobs or read source tables directly, which the declaration does not capture.
- The engine and systemd governors do not propagate labels or task grants; SD7's placement restriction relies on manual review.
- Adds another watchbill kind, facts kind, two CLI subcommands, and new operations.

### Neutral

- ADR-0315 also uses the term "kernel" for a stateful interpreter inside a downstream app. Here "kernel" means a stateless composite table function; the naming overlap is noted and left unresolved.
- Whether code moves to data or data moves to code (dimension D16 in the design space) becomes a deployment choice: the engine governor moves code, the host pool moves data, and the caller governor moves neither.

## Migration — Tier 1

- **Breaks.** Nothing. All additions are backwards-compatible, and providers with scalar arguments stay unchanged.
- **Path.** No caller migration required. ADR-0290 receives a dated update for relation arguments; ADR-0345 or the app center catalog updates when Q7 settles.
- **Regeneration.** Regenerate the facts record store for `kernelRun` and the keelson vocabulary for its tag IDs.
- **Existing contracts.** Preserved without change.

## Verification plan — Tier 1

- **Unit tests.** Default `go test` covers kernel declaration validation, dependency-ordered relation snapshotting, and cycle rejection.
- **Integration tests.** Run one kernel over an ad-hoc alias through both native ClickHouse and the browser-tab evaluator and verify identical rows (following ADR-0291's parity test).
- **Headless scene.** Verify the kernel operations catalog in a headless scene.
- **Benchmark trial.** Run a trial under `doc/trials/` comparing M4 (host pool) and M7 (ClickHouse executable pool) before building M7.
- **Regression signals.** Row divergence between native and tab paths; a run missing its `kernelRun` row; an agent job child running under a `Human` entry frame; a parameterized relation call bypassing the `keelson.query` gate.
- **Gap.** SD7's placement rule for engine and systemd governors is a manual review check; no automated test compares deployment predicates against input labels.

## Status

**Withdrawn 2027-01-01** — retracted before acceptance; nothing in this record was implemented. Kept under the append-only ADR convention as a record of the option and why it was set aside.

### Why this proposal was withdrawn

1. **ClickHouse tables sit outside SD2's relation-argument model.** Restricting relation arguments to `keelson()` providers and ad-hoc datasets bounded by ADR-0240's memory quota excludes ClickHouse server tables (which do not share an endpoint with `keelson()`; see [ADR-0406](./0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md)). Reading server tables inside a kernel body bypasses SD1 schema contracts, SD6 lineage, SD7 label joins, and SD3 governor neutrality simultaneously.
2. **Browser-tab reach (`C1`) and Markdown SQL authoring (`C4`) conflict.** ADR-0290 §SD3's trivial evaluator refuses `WHERE`, `JOIN`, `GROUP BY`, operators, and functions, so document-declared SQL kernels (SD8) cannot execute in a browser tab.
3. **Eager full-table materialization.** Parameterized `keelson()` calls snapshot whole without column pruning or predicate pushdown (ADR-0290 §SD2), so chained kernels serialize full intermediate tables before outer filters or `LIMIT` clauses apply.
4. **Governor neutrality (SD3/SD7) leaks security, lineage, and failure semantics.** `caller` and `host pool` enforce task grants and ADR-0311 / [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md) labels, whereas `engine` and `systemd` drop both and fall back to manual review; `engine` lacks attribution and bus access to write `kernelRun` rows; watchbill `at-least-once` delivery lacks an idempotency contract; external `url()` readers cannot pass relation arguments (Q5).
5. **Side effects in `SELECT` and lineage write amplification.** Allowing effect `run` on a `keelson()` call conflicts with [ADR-0403](./0403-a-statement-a-task-wrote-leaves-only-as-a-read.md) (a task's SQL leaves only as a read). Writing one `kernelRun` row per invocation fails in browser tabs and turns cheap interactive reads into write amplification.
6. **Framing, nesting, and naming hazards.** Passing nested parameterized calls as `'<table>'` string literals breaks flat argument resolution; concatenating multiple Arrow IPC streams on one `stdin` pipe forces multi-input joins to buffer the first input and relies on fragile EOS framing; naming the unit `kernel` collides with stateful sandboxed interpreters in ADR-0315 and ADR-0406.
7. **Ungrounded sealing utility.** `kernelRun` records invocation metadata, not an economic utility function `U`, and misses reads outside the kernel mechanism.

### Direction for a future successor

Any successor ADR should build on the accepted records that landed after this draft — [ADR-0367](./0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md) (SQL fairlead and query strata), [ADR-0403](./0403-a-statement-a-task-wrote-leaves-only-as-a-read.md) (read-only task SQL), [ADR-0406](./0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md) (`sessiondata` defining-read caches and HTTP multipart `ArrowStream` external data), and [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md) (dual-lattice DIFC, `cell.GateExit`, and kind-scoped `watchbill`) — under five constraints:

- **Separate pure derivations from durable materializations.** Derivations always have effect `none`. Durable writes use a separate Write-Audit-Publish (WAP) materialization step (partitioned staging, SQL quality assertions, host-recorded endorsement for integrity level 3/4, atomic partition or view swap) that is idempotent under watchbill.
- **Split algebraic SQL from procedural Arrow transforms.** Expand SQL products hygienically in `nanopass` as relational macros with row-polymorphic column checks, fail-closed compile-time ADR-0311 / ADR-0438 label propagation at the ADR-0367 fairlead, ADR-0367 stratum placement, canonical AST fingerprints, and optional ADR-0406 session cache barriers. Run procedural transforms (Go or future WebAssembly) as hermetic `Arrow[] -> Arrow` steps over per-input read-only `O_TMPFILE`/`memfd` descriptors (ADR-0240 `sealed`), bridged into ClickHouse via ADR-0406 multipart `ArrowStream`.
- **Two honest execution lanes plus read-only publication.** Keep external serving (`url()`, loopback `/pull`, or future Arrow Flight) as a read-only publication adapter over materialized products, not an interchangeable compute governor for arbitrary relation graphs.
- **Cross-cutting lineage without write amplification.** Derive structural lineage statically from compiled definitions and collect read telemetry via aggregated fairlead counters rather than one fact row per interactive read.
- **Do not overload `kernel`.** Name pure units derivations or products and durable writes materializations, keeping `kernel` for stateful interpreters (ADR-0315).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX) | Withdrawn`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [units-of-work-design-space](../adr-background-work/units-of-work-design-space.md) (draft): sixteen-dimension classification of executable units and gaps G1 through G6.
- [data-product-composition](../explanation/data-product-composition.md) (draft): data-mesh product kinds and sealing boundaries.
- [facts-bound-record-stores](../explanation/facts-bound-record-stores.md) (draft): pattern for persisting records in `boxer.facts`.
- [ADR-0290](./0290-keelson-named-arguments-and-a-trivial-sql-endpoint.md): named arguments and the provider interface SD1 proposed to extend.
- [ADR-0291](./0291-a-precomputed-vector-field-family-of-keelson-tables.md): family of parameterized tables and the native/tab parity test pattern.
- [ADR-0240](./0240-adhoc-datasets-v2-sealed-store-owned-capability.md): ad-hoc datasets, `sealed` unnamed descriptors, and quotas.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md), [ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md), [ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md), [ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md): agent operations contract.
- [ADR-0223](./0223-watchbill-durable-work-on-facts.md), [ADR-0344](./0344-agent-caused-jobs-in-a-process-of-their-own-and-the-entry-frame-every-stack-carries.md), [ADR-0285](./0285-procpool-pre-spawned-workers-behind-a-spawner.md), [ADR-0333](./0333-listener-pools-a-long-lived-gated-clickhouse-local-behind-ch-local-exec.md) (withdrawn): durable jobs and worker pools.
- [ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md), [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md), [ADR-0115](./0115-query-observability-data-plane-strategy.md), [ADR-0126](./0126-appliance-topology-as-data.md): host and daemon governors.
- [ADR-0132](./0132-sqlapplet-sql-defined-applets.md): Markdown book convention SD8 reused and runtime authoring deferral.
- [ADR-0162](./0162-leeway-co-ragged-function-pack.md), [agent-harness](../adr-background-work/agent-harness.md) (draft, §6): WebAssembly deferral inherited by Q1.
- [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md), [ADR-0253](./0253-introspection-table-reads-as-a-bus-capability.md), [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md): data labels, introspection query gate, and window-less run exclusions.
- [ADR-0367](./0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md), [ADR-0403](./0403-a-statement-a-task-wrote-leaves-only-as-a-read.md), [ADR-0406](./0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md), [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md): accepted post-drafting primitives informing any successor design.
