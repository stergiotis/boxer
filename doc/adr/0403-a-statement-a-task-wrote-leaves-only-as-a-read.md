---
type: adr
status: accepted
date: 2026-11-22
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0403: A statement a task wrote leaves only as a read — the task rides to the fairlead

## Context

An agent's work reaches SQL through apps. Play classifies a statement a
task drove before it sends it and sends it with `readonly=2`
([ADR-0270](./0270-play-operations-catalog-and-agent-limits.md) §SD2); tally
and the keelson query gate likewise enforce read-only classification. Each
of these is a check in the app that sends.

[ADR-0367](./0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md)
gave every statement one opening on its way out of the process, where a
host-installed pass sees it. Its update of 2026-11-20 deferred a pass that
refuses an agent's non-read there: a statement arrived without the task that
caused it. The fairlead's statement had no identity field, the engine request
carried none, and a local run crosses the bus to a broker whose worker leads
its statement under the background context.

Two observations shape the key.

- **"Caused by an agent" is the wrong key.** Agent-caused work makes
  legitimate writes whose text the app composed itself: play's app writes,
  bounded by the grant's destinations, and play's own lookups run on a
  task's behalf with the value bound as a parameter (ADR-0270, update of
  2026-10-04). A pass refusing every non-read under an agent's call would
  refuse those.
- **"Written by the task" is the right one.** The barrier is for text a
  task supplied. Who supplied a statement's text is known to the sender
  and to nobody after it, in the same way that what a run touches is known
  to whoever bound it ([ADR-0145](./0145-sealed-app-data.md) §SD4, the
  `Sensitivity` label on the engine request).

## Decision

We will carry, from the sender to the fairlead, the task whose call
supplied a statement's text, and a host will install a pass that lets such a
statement leave only as a read.

### Subsidiary design decisions

- **SD1 — The fairlead carries the task.** ✓ A context mark,
  `fairlead.WithTask` / `fairlead.TaskOf`, and `fairlead.Statement.Task`,
  which `Lead` fills from the context. It is empty for the person's
  statement and for one the process composed itself. An empty task clears a
  mark the context carries, for an exit that sends its own text under a
  caller's context (such as server-side session DDL in `sessiondata`). The
  fairlead still parses nothing.
- **SD2 — The engine request carries it.** ✓ `queryengine.Request.Task`,
  documented as `Sensitivity` is: declared by whoever knows where the text
  came from, riding to the exit so the engine's exit point can hand it to
  the fairlead independently of the checks the caller made. A non-empty
  `Request.Task` wins over the context's mark; empty leaves whatever mark
  the context carries. The server engine marks the context it hands to
  `Lead`; its `KILL QUERY` is the adapter's own text and is led with the
  mark cleared.
- **SD3 — A local run carries it across the bus.** ✓ The bus hands the
  broker no context, so the task crosses on the request
  (`chlocalbroker.ExecRequest.Task`, an optional field of the wire request
  under the same wire version), taken from the request or else from the
  mark on the caller's context. The broker hands the worker its prelude —
  the `SET param_*` and temporary-table statements it composes — apart from
  the request's statement, and `chlocalpool.Worker.WriteStatement` leads
  the two separately under the broker's request context: the prelude with
  the mark cleared, the statement with the request's task. The worker
  receives the same text as before. Without the split a pass would see a
  script, which the classifier reads closed, and every marked local run with
  an input table or a bound parameter would be refused.
- **SD4 — The pass.** ✓
  [`fairlead/taskread.Pass`](../../public/db/fairlead/taskread/taskread.go)
  refuses a statement with a task unless it is proven a safe read; an
  unmarked statement passes untouched. Whenever `nanopass.Parse` parses the
  statement, the pass runs `analysis.ClassifyQuerySecurity` and requires
  `analysis.QuerySecurityRead` — refusing both mutations and external-source
  table functions (`url()`, `s3()`, `remote()`, `file()`) and attaching
  `task`, `class`, and optional `witness` fields to the refusal. Statements
  outside the `SELECT` grammar (`SHOW`, `DESCRIBE`, `EXISTS`, `EXPLAIN`)
  fall back to `analysis.ClassifyStatementKind`, whose fallback classifier
  (`classifyFallback`) fails closed unconditionally on unlexable tokens
  (including `#` comments and typographic quotes), lone `\r`, `$` heredoc
  delimiters, a second statement after `;`, or `INTO OUTFILE`. Play, SQL
  applets, `tally`, and `keelsonquery.Gate` also enforce
  `ClassifyQuerySecurity` on parsed SQL. Play checks the statement before
  its wrapper and format clause are added and the pass judges the text that
  is sent; the wrappers play adds are reads or `EXPLAIN`. The pass never
  rewrites and holds no state. It lives in its own package so that the
  fairlead, which low-level clients import, keeps not linking the parser
  (ADR-0367 §SD3).
- **SD5 — The host installs it.** ✓ `hostboot.Boot` installs the pass once
  per process, before the facts store sends its first statement, and does
  not remove it when a Runtime closes. There is no switch: the pass judges
  only statements a sender marked, and a sender that must send a task's
  non-read has the person adopt the text first (a consequential operation,
  or the person's own Run) rather than mark it.
- **SD6 — Senders declare; the per-app checks stay.** ✓ An app marks a
  statement when its text came from a task: play's run path whenever the
  agent limits apply to it — the window's mark, a lane's explicit agent —
  the diagnostics probe of such a run, and `check`; tally's Results query
  set by an agent's `set_query` (cleared when a launch config sets the
  query). Play's own statements under a mark, its app writes and its
  catalog reads stay unmarked. Each app's classification, `readonly=2` and
  the grant checks remain where they are: this is a second barrier, not a
  replacement.

### What the barrier does not cover

- **The mark is the sender's declaration.** An app that runs a task's SQL
  and neither checks nor declares it is not stopped by the pass. The bound
  that does not depend on the client is the server-side user the
  [agentic layer](../explanation/agentic-layer.md) describes.
- **Unparsed fallback statements and server-side privileges.** Parsed
  statements are held to `QuerySecurityRead` (blocking external-source
  table functions `url()`, `s3()`, `remote()`, `file()` as well as
  mutations). Unparsed statements (`SHOW`, `DESCRIBE`, `EXISTS`, `EXPLAIN`)
  rely on `ClassifyStatementKind` (which still blocks `INTO OUTFILE` and
  multi-statement/lexer ambiguity), and the server user's missing source
  privileges remain the out-of-process bound.
- **Hops that leave the process.** A run play sends to the host's
  introspection endpoint is judged at play's exit; the endpoint receives it
  over HTTP without the task and runs it as its own. A header naming the
  task would be the client's word and is not sent.
- **A broker cache hit sends nothing**, so nothing is led. Only a statement
  that ran before and passed the broker's cacheability gate can hit.
- **A process that does not boot through `hostboot`** installs no pass and
  may install it itself (`taskread.Install`).

### Deferred

- **The journal records no task.** A journal line is one per distinct text
  per exit point (ADR-0367 §SD4) and the report folds on the line; adding
  the task to the line or to its key is a change to that promise.
- **Stored text an agent authored.** An applet buffer an agent wrote
  through the applet creator, and a notebook's record cells set by
  `set_records`, are saved and run later; the store does not record which
  task wrote them, so their runs are not marked. A notebook runs live only
  what classifies a read, and its collection is a consequential operation
  the person confirms.
- **The keelson query service's bus request carries no task.** No app
  forwards a task's text to it; its gate enforces `ClassifyQuerySecurity`.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported Go API: `public/db/fairlead` | `WithTask`, `TaskOf`, `Statement.Task` added | a pass that builds a `Statement` literal without field names |
| Exported Go API: `public/db/fairlead/taskread` | added: `Pass`, `Install` | the host's boot |
| Exported Go API: `public/keelson/runtime/queryengine` | `Request.Task` added | the server and local engines |
| Exported Go API: `public/keelson/data/chlocalbroker`, `public/keelson/data/chlocalpool` | `ExecRequest.Task`, `Worker.WriteStatement`, `Worker.WriteSQL(ctx, ...)` | the broker's handler |
| Bus wire: the local-exec request | optional `task` field under the same wire version | the broker; broker and clients ship in one binary |
| Host boot | installs the pass | — |
| Fairlead exit sites | `chlocalpool.prelude` added beside `chlocalpool.worker` | journal readers: a local run with a prelude is two lines |

## Alternatives

- **Every statement under an agent call's context is the task's unless
  the app declares it its own.** Fails closed on a forgotten declaration,
  which the chosen direction does not. Not taken: the call's context would
  have to reach every exit, which it does not — lanes run under the
  window's lifetime, a local run crosses the bus, results run off the
  frame — and every legitimate write an app makes on a task's behalf would
  need an inventory and a declaration before the pass could be installed
  without breaking them. Reconsider once operations hand their handlers a
  context that every app's I/O runs under.
- **Key on "caused by an agent".** Refuses the app writes and own
  statements a grant allows (see Context).
- **Classify inside the fairlead.** Every client would link the parser;
  ADR-0367 rejected it for the same reason.
- **Carry the task in the context only, without a request field.** The
  bus to the broker carries no context, so the local engine would need a
  field anyway, and the server engine's caller would have to remember to
  mark a context instead of filling the request it already builds.
- **Judge the script at the local worker by its last statement**, as the
  journal report does. A task's own script ending in a read would pass with
  a write ahead of it, and clickhouse-local runs scripts.

## Consequences

### Positive

- A task's statement that is not a safe read is refused at the exit
  whatever app check was missed on the way, for every sender that
  declares.
- The task is visible to any pass, not only this one.
- A local run's statement is led apart from the broker's prelude, so a
  journal line for it no longer carries a temporary directory's path.

### Negative

- A sender that does not declare is not covered, and nothing finds one
  that should: the conformance check of ADR-0367 is about exits, not about
  where text came from.
- A host-installed pass is process-wide state; a test that marks a
  statement in a process where a host booted sees it refused.
- Each marked statement costs one more parse at the exit.

### Neutral

- With no marked statement, every exit behaves as before.
- Play's agent limits refuse first, the pass after them, and the server's
  `readonly=2` last; a statement reaches the pass only when the app's own
  check let it through.

## Migration — Tier 1

Additive: nothing to migrate. A pass that matches statements by site sees
`chlocalpool.prelude` as a new site.

## Verification plan — Tier 1

- **Lane.** Default `go test`: the mark and `Statement.Task` in the
  fairlead; a table of statements through the pass (reads, mutations,
  external-source table functions, fallback keywords, and lexer-ambiguity
  rejections); the server engine against an HTTP stub, where a marked write
  is refused before a request is made and an unmarked one is sent; the wire
  field's round trip and, where clickhouse-local is installed, a marked
  read with a bound parameter and an input table running and a marked write
  refused at the worker; a booted host refusing a marked write; play's run
  path naming the window's task, a lane's explicit agent and none for its
  Docs lookup; tally's `set_query` remembering the task.
- **What would fail.** A marked non-read or external-source read that
  reaches a server or a worker; a prelude judged as the task's; play's own
  statement marked.
- **Gap.** No live ClickHouse server; the local broker tests skip where
  clickhouse-local is absent. The senders' declarations are covered for
  play's run path and tally only.

## Status

Accepted 2026-12-17. SD1–SD6 are built and tested
(2026-11-22; tightened to `ClassifyQuerySecurity` on 2026-12-17).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-12-19 — an introspection is held to what it wraps

SD4 let `EXPLAIN`, `DESCRIBE`, `EXISTS` and `SHOW` through on their leading
keyword. The server opens the source of a table function to answer
`DESCRIBE TABLE url(…)` or `EXPLAIN SELECT * FROM url(…)`, so those reached
past it. The pass now lets an `EXPLAIN` or a `DESCRIBE` through only where
`analysis.Classify` shows the wrapped statement to be a plain read, or the
question to be about a named object. A `SHOW` passes where it holds no
parenthesis, since its `WHERE` takes any expression; a `SHOW` with a harmless
call in it is refused with the rest. An `EXPLAIN` of a statement the grammar
does not read is refused, as that statement itself is.

## References

- [ADR-0367](./0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md) — the fairlead, and the deferral this closes.
- [ADR-0145](./0145-sealed-app-data.md) §SD4 — a label derived by the party that knows, riding on the engine request.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) §SD6 — onward requests that carry the task.
- [ADR-0270](./0270-play-operations-catalog-and-agent-limits.md) §SD2 — play's agent limits and the window's mark.
- [ADR-0028](./0028-chlocal-low-latency-sql-cap.md) — the local broker and its wire.
- [ADR-0144](./0144-query-engine-adapters.md) — the engine seam the request belongs to.
- [Agentic layer](../explanation/agentic-layer.md) — what bounds a model's SQL at the server.
