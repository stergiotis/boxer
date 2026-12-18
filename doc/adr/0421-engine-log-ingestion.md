---
type: adr
status: accepted
date: 2026-12-13
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0421: An inference server's logs become facts on the server's own machine — one reader, three kinds on the trail, and nothing that crosses machines

## Context

A local inference server that the `llm` capability
([ADR-0254](./0254-model-inference-as-a-keelson-capability.md)) calls can
describe its own work in two append-only JSON-lines files. This record
names no server: it specifies the two formats as boxer reads them, and a
server that writes them is read. The formats were taken from one server's
output, and no second server wrote them when observed on 2026-12-13.

- **The request log:** a `start` line describing the run, one `request`
  line per HTTP request when it ends, and a `stop` line after a clean
  shutdown. A request line carries the response id the client received,
  the conversation label (`session`, `turn`, `step`), the token counts,
  how the server's state served the prompt (tokens reused and their
  source, the slot and why the request got it, tokens evicted), the stage
  timings and how the request ended. Members for stages a request never
  reached are left out rather than written as zero.
- **The expert log**, of a server whose model routes among experts: one
  line per request's work with the routing histogram: the label, the
  shape (`sites`, `experts`, `k`), rows routed per phase, and per phase a
  sparse list of `[site, expert, selections, gate-weight sum]`, plus `ran`
  where the engine ran other experts than the router chose.

Neither file holds message text.

The harness keeps its own durable record of every call: the `llmCall` kind
of the trail on `boxer.facts`
([ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md)),
which holds the response id the provider answered with. The two sides were
joined by ad-hoc scripts. Questions such as *what did this conversation
read again and why*, *whose state was given up when every slot was held*,
or *which experts does this conversation use at each layer* are joins and
aggregations, and belong in SQL over the table the call rows are in.

System metrics already take this road: a scraper reads the machine, and a
tee writes its samples to `boxer.facts` through a generated record store
([ADR-0090](./0090-sysmetrics-pubsub-data-plane.md),
[ADR-0184](./0184-sysmetrics-persistence-tee.md)).

What deployments of the runtime look like constrains the answer. Observed
on 2026-12-13, without naming one:

- **The engine may be on another machine.** One arrangement runs the
  engine beside one host on a person's machine. Another runs it on a
  dedicated machine that serves hosts elsewhere. Each machine with a host
  has a facts store of its own, reachable on loopback. No store is shared
  between the engine's machine and those hosts.
- **Several hosts on one machine may share one engine**, each under its
  own account.
- **The engine is installed and started outside the host's service
  registry**, possibly under another account than the host's daemons.
- **Running daemons create no tables.** Tables are set up before a service
  starts, by a step that has the rights for it.
- **Engine builds differ between machines.** A machine without network
  access runs an older build than a development checkout, so the lines of
  two machines do not carry the same members.

Three further facts:

- **The expert log is a sparse matrix per request.** A line holds up to
  sites × experts entries per phase.
- **The server is another program.** Boxer reads what it writes; a field
  the logs lack is a request to the server, not something to infer.
- **ClickHouse reads both files as they are** (`JSONEachRow`, with unknown
  members skipped and bad lines counted). Tried on 2026-12-13 against one
  recorded events file and a hand-written expert log.

## Design space (QOC)

**Question.** Where do the server's request and expert records live, and
how do they get there, so that a statement can join them with the call
rows?

**Options.**

- **O1** — The server exports OpenTelemetry; boxer gains a receiver.
- **O2** — A host follows the files in process and serves them as
  introspection tables over a bounded in-memory collector.
- **O3** — A reader publishes the lines on the bus; a live view and a tee
  to the facts table subscribe (the shape of ADR-0090 and ADR-0184).
- **O4** — A reader beside the engine writes the lines to `boxer.facts`
  as kinds of the trail, beside the call rows; everything reads facts.
- **O5** — ClickHouse follows the files itself into a table of their own.

**Criteria.**

- **C1** — The expert matrix keeps its shape.
- **C2** — A statement joins the rows with the durable call rows.
- **C3** — Machinery to own: processes, codecs, tables, schemas.
- **C4** — History beyond one process's lifetime.
- **C5** — Fits a deployment whose daemons create no tables and whose
  schemas are the runtime's.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 | O5 |
|----|----|----|----|----|----|
| C1 | −− | ++ | ++ | ++ | ++ |
| C2 | −− | −  | +  | ++ | +  |
| C3 | −− | +  | −− | +  | +  |
| C4 | +  | −− | +  | ++ | ++ |
| C5 | −  | +  | +  | ++ | −− |

O2 joins only the call ring of one running host and loses its rows with
the process. O3 adds a codec, subjects and capability declarations to carry
events whose every consumer reads a table, and a subscriber that starts
late has missed the requests before it, which a late subscriber to samples
has not. O5 needs the least code but puts the schema outside the generated
stores, adds a table a pre-start step must create and grant, and has the
database server read the engine's files. O4 is chosen.

## Decision

A reader beside the engine follows the two files and writes each line as a
fact on that machine's `boxer.facts`, as three more kinds of the trail. It
is the only path: there is no in-memory table, no bus subject and no
OpenTelemetry endpoint. A line does not leave the engine's machine.

### SD1 — The engine's own machine, and nothing across machines ✓

The reader runs once per engine, on the engine's machine, and writes the
facts store of that machine. What that gives depends on what else is
there:

- **A host on the same machine:** its call rows are in the same table, and
  a request fact joins its call (SD6).
- **A dedicated machine with a facts store:** the operator's record of the
  engine, with no call rows beside it.
- **No facts store on the engine's machine:** the files stay the record
  and nothing is ingested.

A host on another machine gets nothing from this record, and is meant
to get nothing: between a host and a server only the calls and their
answers pass ([ADR-0420](./0420-lane-states-and-session-names.md) §SD6;
decided on 2026-12-13). What such a host learns of its own calls comes
back in the call's answer (ADR-0420 §SD5), which it writes to its own
call row. Expert statistics stay on the engine's machine.

### SD2 — One command that follows the files ✓

The reader is a subcommand of the `boxer` CLI
([`boxer enginelogd`](../../public/app/commands/enginelogd/enginelogd.go))
over the runtime library
[`enginetrail`](../../public/keelson/runtime/enginetrail/enginetrail.go).
It takes the two paths as settings and reads nothing else of the engine. A
deployment runs one reader per pair of files; a second reader of the same
files stores every line twice.

The decoder and the follower live in the library
[`enginelog`](../../public/llm/enginelog/doc.go), which knows nothing of keelson and whose
package documentation is the formats' specification:

- A line that is not JSON, lacks its time, or carries a member of the
  wrong type is counted and skipped; nothing in a line stops the reader.
- An unknown member is ignored by the typed fields and kept in the
  verbatim line (SD3).
- A member the server left out stays absent; a zero the server wrote is
  zero.
- A partial last line is left for the next read. A file that is shorter
  than the position, or begins with other bytes, was truncated or
  replaced and is read from its start.

### SD3 — Three kinds, one fact per line ✓

- **Run** (`engineRun`) — one fact per `start` or `stop` line: which of
  the two, the process id, the model and what the run was started with as
  a few typed fields, and the line verbatim.
- **Request** (`engineRequest`) — one fact per `request` line. Typed
  fields for what a statement joins, filters or sums: the response id, the
  label (session, turn, step), how it ended, the token counts, tokens
  reused and their source, the slot and why the request got it, tokens
  evicted, and the stage timings. The line verbatim beside them, so that a
  member a newer engine writes is readable at once with a JSON function
  and becomes a typed field only when it is used regularly.
- **Expert line** (`engineExperts`) — one fact per line of the expert log:
  the label and the shape as typed fields, per-phase row counts
  (`RowsPhase`, `Rows`), and the matrix as parallel arrays (kind, phase,
  site, expert, selections, gate-weight sum), one element per entry. A
  fact per line with an array per column is how the facts table already
  holds a process table per sample
  ([`sysmfacts.SysProc`](../../public/keelson/runtime/sysmfacts/sysproc_dto.go)).
  The verbatim line is not kept: the arrays are its whole content.

Every fact carries where its line was read from: an identity of the file
and the line's byte offset. The identity is a hash of the file's first
line, or of that line's first 4096 bytes when it is longer, so a file
that grows keeps it and a file that replaces another at the same path
has its own; a file without a complete first line has no identity and is
not read. A fact's timestamp is the line's own.

### SD4 — Kinds of the trail, not a store of their own ✓

The three kinds join the trail
([`trail`](../../public/keelson/runtime/trail/doc.go), ADR-0277): their
DTOs are added to the components the trail's store is generated from,
their memberships to the runtime vocabulary, and the recorder gains a
verb for each. No store, vocabulary or table is introduced, for the
expert matrix either. The trail's store is bound to `boxer.facts` as
externally provisioned (ADR-0184 §SD2): it creates and alters nothing, so
the reader needs the right to insert and to read, and no pre-start step is
added.

The request fact is the engine's half of a model call, whose other half,
`llmCall`, is a kind of the trail already. Kinds that are measurements
and not audit entries have a precedent there in the coverage kinds
([ADR-0343](./0343-coverage-on-the-trail-what-an-agents-call-executed.md)),
and a command outside the host writes the trail under an origin it states
itself, as the job worker does.

What comes with the trail: every row carries an origin, here the
reader's own; flushes are sealed
([ADR-0327](./0327-evidence-as-a-record-store-profile-chain-vault-marks-seals-and-anchors-any-store-opts-into.md)
§SD5); and the recorder is the one place the rows are built
([ADR-0330](./0330-a-shared-audit-recorder-below-the-runtime-one-sealed-writer-over-a-narrow-store-binding.md)).
The seal says that the reader's rows were not changed after it wrote
them. It says nothing about the engine's files.

### SD5 — The position is in the facts ✓

The reader keeps no state of its own. When it starts it asks the store
for the highest offset stored for each file identity and continues after
it; a file with an identity the store has not seen is read from its
start. Lines are written in batches, one insert each. The store is asked
for the newest rows of the file by time and the highest offset among
them, which is the highest stored unless more lines than it reads share
the newest time; an answer that is too low has lines stored again and is
never too high.

While an insert has not landed the reader reads nothing further and
sends it again, and when the recorder gave rows up for a store that
stayed away, the reader asks the store for its place anew.

An insert whose outcome the reader did not learn is sent again, so a line
can be stored twice: two rows under one id. The file identity and the
offset name a line, and a statement that must count each line once
groups by them.

### SD6 — How rows join ✓

- **Request to call, exact.** The request fact's response id equals the
  call row's provider id. Both are on the facts table where the engine
  and the host share a machine.
- **Request to its expert line, by label and time.** The expert line has
  no response id, only session, turn and step. A label can repeat (a
  retried request gets the same one), and one request can write more than
  one expert line or none. The join is narrowed to expert lines written
  between the request's arrival and its end, with a second's slack because
  the expert line's time has second resolution. It is approximate.
- **Request to conversation.** The session is the name the harness sent
  (ADR-0420 §SD2): the conversation, or a child of it.

### SD7 — Who can read it ✓

The facts hold the name and the timings of every request the engine
served, whoever sent it. On a machine where several people's hosts share
an engine and a facts table, each can read the others' conversation names,
token counts and timings. Whether to run the reader there is the
deployment's decision; this record adds no scoping of its own.

### SD8 — What the engine and the deployment owe

Stated as external contracts, since neither is boxer's to change:

- The engine is started so that it writes both files, at paths the
  reader's account can read. An engine started under another account than the reader
  writes them where both can reach.
- Someone owns the files' growth. The reader tolerates a file that is
  truncated or replaced (SD2) and does not rotate one.
- The response id on the expert line would make SD6's second join exact.

## Alternatives

- **Introspection tables over an in-memory collector (O2).** Rejected: a
  second read path with another lifetime, joined to the call ring of one
  host only.
- **The bus first, facts as a subscriber (O3).** The metrics plane has it
  because a confined window may not read `/proc` and wants only the latest
  sample. Here the file is already an ordered log that can be read again,
  and no consumer wants a line that is not also a row. A live view, if one
  is built, reads facts.
- **ClickHouse follows the files (O5).** Kept as the way to look at a
  file without ingesting it. Not the record: see the assessment.
- **A generated store and a vocabulary of their own**, as the metrics
  kinds have (ADR-0184 §SD4). It would keep one engine's kinds out of the
  runtime's vocabulary, at the price of a second package, a claimed tag
  value and a generation test, for three kinds that are read together
  with a trail kind.
- **A table of its own for the expert matrix, in long form.** One row per
  entry reads simply, but it is a table to declare, create and grant, and
  the parallel arrays hold the same content on the table that exists.
- **Shipping lines to the hosts' machines.** Each host would receive
  every other host's lines, or the reader would have to know whose a line
  is. The answer to a call already goes to exactly the host that made it
  (ADR-0420 §SD5).
- **OpenTelemetry from the server (O1).** The expert matrix fits neither a
  metric nor span attributes, and boxer would gain a receiver for one
  producer.
- **Naming the server.** Rejected: nothing in the formats is particular to
  one server, and a record about a format outlives the name of what writes
  it.
- **Every member a typed field.** A member the engine adds or renames
  would then need a membership, a field and a regeneration before it could
  be read, on every machine whose engine build differs.

## Consequences

### Positive

- The questions in Context are SQL over one table, beside the call rows,
  and outlive the processes.
- One read path, and no table, store, subject or codec added.
- A newer engine's members are readable without a change here.

### Negative

- A host whose engine is on another machine gets no expert statistics and
  nothing of a call that was never answered. This is the decision of SD1
  and not a gap to close.
- The reader's facts are readable by everyone who reads the facts table
  (SD7).
- A line can be stored twice (SD5), and the expert join can pair the
  wrong lines (SD6).
- The verbatim line is text inside a typed table: a statement over it
  parses JSON at read time.
- The runtime's trail and vocabulary name one engine's records.

### Neutral

- A machine without a facts store is served by the files and a statement
  over them, as before.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| the runtime vocabulary | memberships for the three kinds | the vocabulary's golden |
| [`trail`](../../public/keelson/runtime/trail/doc.go) | three DTOs (`EngineRun`, `EngineRequest`, `EngineExperts`), a recorder verb for each; the store regenerated | the store's generated files |
| `boxer.facts` | three more kinds of rows | none: no DDL |
| ADR-0009 registry | the two paths and the reader's wait (`BOXER_ENGINE_LOG_REQUESTS`, `BOXER_ENGINE_LOG_EXPERTS`, `BOXER_ENGINE_LOG_POLL`) | [doc/env-vars.md](../env-vars.md) regenerated |
| `boxer` CLI commands | [`boxer enginelogd`](../../public/app/commands/enginelogd/enginelogd.go) over [`enginetrail`](../../public/keelson/runtime/enginetrail/enginetrail.go) | a deployment's service declarations |
| [`enginelog`](../../public/llm/enginelog/doc.go) | decoder and follower (exported), with the formats specified in the package documentation | — |

## Migration — Tier 1

None. Facts are append-only and new kinds, so no DDL changes and no
existing row changes.

## Verification plan — Tier 1

- **Default lane:** decoder round trips over hand-written fixtures; the
  follower's edge cases (missing file, partial line, truncation,
  replacement, overlong line, cancellation); the DTOs' round trip through
  the trail store's encoding; and `enginetrail` end-to-end tests over
  `clickhouse-local` (skipped where `clickhouse-local` is absent): both
  fixtures written as rows of the three kinds, a second reader resuming
  from the highest stored offset, and duplicate-line handling.
- **What would fail:** an absent member read back as zero, a reader that
  resumes from the wrong offset after a replaced file, or a response id
  that stops matching `llmCall.ProviderId`.
- **Gaps:** no live ClickHouse server integration test and no SQL test of
  the request-to-call join statement (only that `llmCall` carries the
  response id); no test reads a real server's expert log (fixtures follow
  the documented format and the server's writer as read on 2026-12-13).

## Deferred

- Scoping a shared machine's facts per person (SD7).
- A live view. It would read facts.
- Retention of the three kinds. None is set, as for the metrics kinds
  (ADR-0184 §SD7).
- The reader as a service the host declares together with the engine, so
  that the paths are wired and not set twice.

## Status

Accepted 2026-12-17. SD1–SD7 are built and tested
(2026-12-13); SD8 records external deployment contracts. The command has
not yet been run against a live server's logs or as a managed deployment
service.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-12-18 — `enginelog` moved to `public/llm/enginelog`

The decoder and follower library moved from the observability subtree to [`public/llm/enginelog`](../../public/llm/enginelog/doc.go), beside [`public/llm/openaichat`](../../public/llm/openaichat), reflecting its inference-engine domain. The format specification, trail kinds, and `enginetrail` behaviour are unchanged; links above were updated in place and `status` / `reviewed-date` are not re-stamped.

## References

- [ADR-0254](./0254-model-inference-as-a-keelson-capability.md) — the `llm` capability and its call records.
- [ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md) — the call row and its durable trail.
- [ADR-0343](./0343-coverage-on-the-trail-what-an-agents-call-executed.md) — measurement kinds on the trail.
- [ADR-0327](./0327-evidence-as-a-record-store-profile-chain-vault-marks-seals-and-anchors-any-store-opts-into.md), [ADR-0330](./0330-a-shared-audit-recorder-below-the-runtime-one-sealed-writer-over-a-narrow-store-binding.md) — seals and the shared recorder.
- [ADR-0184](./0184-sysmetrics-persistence-tee.md) — metric samples as facts: the store that owns no table.
- [ADR-0090](./0090-sysmetrics-pubsub-data-plane.md) — the metrics plane, the shape not taken here.
- [ADR-0009](./0009-environment-variable-registry.md) — the variable registry.
- [ADR-0420](./0420-lane-states-and-session-names.md) — session names, and the answer that carries the server's account of a call.
