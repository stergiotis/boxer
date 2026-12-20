---
type: adr
status: accepted
date: 2026-07-01
reviewed-by: "p@stergiotis"
reviewed-date: 2026-07-04
---

# ADR-0100: recordstore — a generated store over leeway records in ClickHouse

## Context

Every piece needed to ingest, create, retrieve and persist leeway records
exists today as a proven pairwise seam — but composing them for a new fact
table means hand-wiring roughly ten of them, and two of the pieces have never
been connected at all.

What exists:

- **Physical schema.** `common.TableDesc` built via `TableManipulator`
  ([`public/semistructured/leeway/common`](../../public/semistructured/leeway/common))
  is the single source of truth; `ddl/clickhouse` derives the DDL, the `dml`
  generator derives a typed `InEntity<Table>` fluent builder over an Arrow
  `RecordBuilder` (`BeginEntity … CommitEntity`, `TransferRecords →
  []arrow.RecordBatch`), and `readaccess` derives the section readers.
- **Logical mapping.** A flat `lw:`-tagged Go DTO yields a `mappingplan.Plan`
  through either front-end (`marshallgen.ParsePlan`, go/ast, or
  `marshallreflect.PlanFor[T]`, reflect; ADR-0071/ADR-0074).
  `readback.ValidatePlanAgainstIR` checks a plan against a table's IR without
  emitting SQL.
- **Typed codecs.** `marshallgen` emits per-kind SoA `<Kind>Columns` plus
  `BuildEntities` (drives any generated DML via the `dml/runtime` interfaces)
  and `FillFromArrow` (ADR-0042); `marshallreflect` is the runtime twin with
  `RowComposer` for many-DTOs-per-entity assembly (ADR-0070).
- **ECS composition.** The anchor `ecsdemo` shows entity–component
  composition on one fact table: components are flat DTOs sharing sections;
  `FatRow.Extract[T]` splits a wide row back into components; archetype =
  the set of populated sections (ADR-0075).
- **Read-back SQL.** `marshall/clickhouse/readback` generates
  Presence/Projection/Validator/Filter artefacts per kind from Plan ⋈ IR
  (ADR-0066).
- **Persistence.** ADR-0089 fixed the pivot: the SoA is the unification
  point; ClickHouse ingest is Arrow IPC (`INSERT … FORMAT Arrow`), as
  practised by keelson's `chstore` (`commitAndShip` → `chclient.InsertArrow`).
- **Batched KV.** [`public/caching`](../../public/caching) provides
  `ReadThroughCache[K, V, W]`: a single-threaded read-through cache with an
  `ItemFetcherI` seam (`FetchItemSinglePartition(ctx, partition, keys,
  target)`), work-item suspend/replay, L1/L2 tiers and a circuit breaker. It
  has no ADR and has never been wired to leeway or ClickHouse.

What is missing is the composition: a bind-once object that validates N
component plans against one `TableDesc`, owns the DML batch and flush policy,
plugs a batched `WHERE key IN (…)` fetcher into the cache, and a generator
that emits all of it as typed code.

The design dialogue fixed four course-setting answers:

1. **Consumers.** This is a general-purpose library, but its primitives must
   suffice to build (a) a CQRS event-sourcing event store and (b) a
   [`github.com/stergiotis/boxer/public/algebraicarch/pushout`](../../public/algebraicarch/pushout)
   `repo.StorageI` backend (ADR-0079). Direct use for simple cases is
   expected but secondary.
2. **Semantics.** Consequently the storage primitive is **append-only**;
   "latest state" and "ordered replay" are query verbs over appended rows,
   not storage semantics. There are no update or delete *primitives*;
   update/delete ergonomics are provided as a generated **state view**
   over append (SD4), the way `chstore` layers
   `WriteState`/`DeleteState`/`LatestState` over immutable facts.
3. **Placement.** Outside leeway — leeway remains a data-representation
   pipeline and must not grow caching or ClickHouse-client concerns.
4. **Delivery.** Generator-first: the typed generated store is the primary
   artefact, not a reflection-bound runtime facade.

## Design space (QOC)

**Question.** How should the existing leeway, caching and ClickHouse seams be
composed into one high-level API for ingesting, creating, retrieving
(batched KV) and persisting user-supplied leeway records — such that a CQRS
event store and a pushout `StorageI` backend can be built on the same
primitives?

**Options.**

- **O1 — Status quo.** Each consumer hand-assembles the seams, as `ecsdemo`
  and `chstore` do. Kill: the wiring is ~10 seams and two of them
  (cache ⋈ read-back) have no precedent to copy; every consumer would
  re-derive fetch SQL, decode plumbing, flush policy and error handling, and
  `chstore` shows the per-kind hand-rolled cost.
- **O2 — Runtime-bound facade, reflection-first.** Bind at run time via
  `PlanFor[T]` + `marshallreflect`; add a generator later. Kill: rejected in
  the design dialogue — the typed generated store is the desired artefact;
  per-entity reflection is the wrong hot path for a store meant to back an
  event log (ADR-0042 measured the reflection tax when it rejected
  reflection per row). `marshallreflect` remains available for ad-hoc use.
- **O3 — Latest-state KV store as the primitive.** Model the store as a
  mutable map (update = overwrite, delete = tombstone), the shape
  `chstore.LatestState` implements for one kind. Kill: both target consumers
  are append-shaped (an event log; an immutable content-addressed envelope
  store plus an append log). Latest-state is expressible as a query
  (`ORDER BY <order> DESC LIMIT 1 BY <key>`) and belongs to the read side;
  baking overwrite semantics into the primitive would put the CQRS write
  model at war with its own substrate.
- **O4 — A new package outside leeway: append-only generated store**
  (chosen). A runtime support package plus a generator that composes the
  existing generators and emits the store; consumers adapt it to their
  seams.

## Decision

Adopt **O4**. Specific decisions:

- **SD1 — Package layout.** New package `public/storage/recordstore` —
  under the `storage/` grouping, beside `storage/blob`: a record store and
  a blob store are one family, and neither the representation-format
  grouping (`semistructured/`: cbor, leeway, markdown) nor the per-engine
  tooling grouping (`db/`) names what this is. Subpackages:
  - `recordstore` (root) — the small runtime the generated code and
    adapters share: the executor seam (`ExecutorI`), the lifecycle marker
    constants, the `ReplayOpts`/`ScanOpts` option types, the
    synthetic-sequence `SeqTs`/`SeqOf` helpers and shared errors. The
    per-store cache, fetcher and flush machinery is generated, not here —
    keeping the root small, mirroring `dml` vs `dml/runtime`.
  - `recordstore/gen` — the generator library. Driven the repo-idiomatic way
    (a `gen_test.go` in the target package, like `ecsdemo/stage2`); a CLI
    wrapper may follow.
  - `recordstore/chexec` — the default `ExecutorI` adapter over
    `chclient` (HTTP server) and a `clickhouse-local` adapter for tests.
    Isolated in a subpackage so the root stays dependency-light.
- **SD2 — Envelope roles and pass-through fields.** A store binds one
  `TableDesc`; its plain columns form the **envelope**. The generator
  enumerates them in canonical order — the order the DML setters take their
  arguments and the read-access readers expose their fields, both from one
  IR — and binds up to three **roles** by `PlainItemTypeE`:
  - `Key` (required; the KV access key) — the **leading** `EntityId`
    column. Its Go type is derived from the canonical type; `uint64` and
    `string` are supported, with a per-store SQL-literal renderer emitted
    (the unexported `<table>KeyLiteral`).
  - `Order` (optional; enables `Latest`, `Replay` and the state view) —
    the `EntityTimestamp` column. It must derive to the z64 timestamp lane
    (`DateTime64(9)`; `Replay` compares in nanoseconds).
  - `Lifecycle` (optional; enables the state view together with Key and
    Order) — the first `u8` `EntityLifecycle` column, carrying the
    live/tombstone marker (`recordstore.LifecycleLive` /
    `LifecycleTombstone`).

  Every **other** plain column — a second or further `EntityId`, any
  `EntityRouting`, an extra or non-`u8` `EntityLifecycle` — becomes a
  **pass-through field**. The generator emits a `<Store>Envelope` struct
  with one field per pass-through column in canonical order, embedded in
  `<Store>Entity` (so the columns read back as promoted fields) and taken
  as a third `Begin(id, ts, env)` argument; writes flow through the grouped
  DML setters (`SetId`/`SetRouting`/`SetLifecycle`, one call per
  `PlainItemType` group) and reads through the readers' typed accessors (a
  set column surfaces as `[]element`, the accessor shape, not the codec's
  bitmap carrier). A schema with **no** pass-through column emits none of
  this and is byte-identical to the pre-feature output — the feature is
  inert until a schema needs it. `Transaction`/`Opaque` plain columns are
  **rejected** at generation (they carry streaming-group / transaction
  semantics the store glue does not model); their pass-through is deferred.

  The generator also gates the role column shapes it hard-assumes: Key must
  derive to `uint64` or `string`, Order to the z64 timestamp lane, Lifecycle
  to `uint8`. Role binding is by `PlainItemTypeE` and column order alone — a
  schema needing to pick among several same-typed columns for a role cannot
  express which is the role, and explicit role configuration is deferred.
  Callers must keep Order values **strictly monotonic per key**: `Latest`,
  `GetLive` and the cached fetch pick one row among equal-Order ties
  arbitrarily (`Scan` alone is tie-deterministic — it orders by (Order,
  Key)).

  For cross-package handles and external SQL, each store exports its table
  name and role column names — `<Store>TableName` (the qualified
  `<db>.<table>` when a Database is set; SD6) and
  `<Store>ColKey`/`ColOrder`/`ColLifecycle`, the quoted leeway-encoded
  physical names — so `ScanOpts.ExtraPredicate` and hand-written SQL can
  address the columns without re-deriving their encodings.
- **SD3 — Append-only primitive.** Rows are immutable once committed.
  `Latest` and `Replay` are query verbs; duplicates are legal (idempotent
  re-puts of identical bytes are harmless by construction). Overwrite and
  tombstone *semantics* exist only as views over appended rows — the
  generated state view (SD4) is one such view — and retention belongs to
  layers above.
- **SD4 — Verb set.** The store carries append/flush, the query verbs and
  the state view; the batched-KV cache is a separately constructed
  **attached view** (SD5). Sketch (generated names per store; `Drone` as
  the running example):

  ```go
  st := NewDroneStore(exec, alloc, cfg)      // cfg: DDLTail (raw suffix); no cache fields
  st.EnsureTable(ctx)                        // composed CREATE TABLE (+ CREATE DATABASE if qualified) + DDLTail
  st.VerifySchema(ctx)                       // DESCRIBE vs the generated Arrow schema; drift is an error

  b := st.Begin(id, ts)                      // (id, ts, env) when the schema has pass-through fields (SD2)
  b.AddIdentity(Identity{...})               // component appenders, one entity frame
  b.AddBattery(Battery{...})
  b.Raw()                                    // *lowlevel.InEntityDroneTable: attribute escape hatch; frame control walled off (SD6)
  b.Commit()                                 // CommitEntity; buffered (rolls back the frame on error)
  b.Rollback()                               // abandon the open frame instead

  st.IngestIdentity(ts, rows []Identity)     // whole-entity batches per kind; dup key in one call → ErrDuplicateIngestKey
  st.Buffered()                              // rows staged since the last flush
  st.Flush(ctx)                              // TransferRecords → Arrow IPC → InsertArrow;
                                             // durable when it returns (synchronous insert);
                                             // retryable — a failed insert retains the records
  st.DiscardPending()                        // …or drop everything unflushed ("never happened")
  st.Close()                                 // DiscardPending + release the builders (tracking allocators)

  ent, found, err := st.Latest(ctx, k)       // newest row for key (tombstone-blind); uncached
  for ent, err := range st.Replay(ctx, k, from, recordstore.ReplayOpts{To, Limit}) { … }
                                             // ordered rows, from ≤ Order < To; single-use iterator
  for ent, err := range st.ScanIdentity(ctx, recordstore.ScanOpts{ExtraPredicate, Limit}) { … }
                                             // per-kind: baked ADR-0066 Filter artefact + optional extra predicate

  // State view — emitted only when Key, Order AND a u8 Lifecycle role are bound (SD2):
  st.Delete(id, ts)                          // append a tombstone row (Lifecycle column)
  ent, found, err := st.GetLive(ctx, k)      // Latest + tombstone interpretation (tombstone ⇒ absent); uncached
  ```

  The multi-row verbs (`Replay`, `Scan<Kind>`) return
  `iter.Seq2[*Entity, error]` — the repo's fallible-iteration idiom: the
  sequence is single-use, `ctx` must stay valid until iteration completes,
  the query may run at call time or lazily during iteration, and an error
  ends the sequence as a final `(nil, err)` pair. `Latest` and `GetLive`
  stay value-shaped (`(ent, found, err)`). v1 buffers each result set
  internally, so streaming `Replay` becomes an executor-seam change (SD7)
  with no signature impact.

  There is **no `Put`**: appending a new version through `Begin` *is* the
  update. The **state view** (`Delete`/`GetLive`) supplies the
  update/delete ergonomics of a data-management hub without breaking the
  append-only substrate — `Delete` appends a tombstone, `GetLive` reads
  newest-row-wins with tombstones read as absent (`chstore`'s
  `WriteState`/`DeleteState`/`LatestState` generalized and generated).
  `Live` names the interpreted read; the unmarked `Latest` is the raw
  newest-row read. The verb ladder is: append-only primitives → state view
  → consumer layers (CQRS, pushout), all on one substrate.

  `Flush` is retryable — a failed insert retains the transferred records
  for the next attempt — and `DiscardPending` drops every buffered row
  instead, for callers whose per-operation contract is "a failed operation
  never happened" (the pushout adapter and the CQRS command path both use
  it). Reads see only **flushed** rows.
- **SD5 — Cache wiring: an attached view.** The batched-KV cache is a
  generated `<Store>Cache[W comparable]` view, constructed separately over a
  store — `New<Store>Cache[W](st, <Store>CacheConfig{Capacity,
  FetchCriteria})` — so the store itself is non-generic (the `[W]` work-item
  parameter lives only where the cache's suspend/replay machinery needs it;
  consumers that don't use work items instantiate `struct{}`). A store may
  carry several attached views; each registers a local-write invalidation
  hook at construction.

  The view owns a `caching.ReadThroughCache` and an unexported
  `<table>Fetcher` shim implementing `caching.ItemFetcherI[K, *DroneEntity]`
  (a compile-time `var _ caching.ItemFetcherI = …` assertion pins it, and
  keeps `DeterminePartition`/`FetchItemSinglePartition` off the store's
  public surface). The fetcher runs one
  `SELECT * FROM t WHERE <key> IN (…) FORMAT Arrow` per partition — shared as
  `fetchLatestSQL` with `GetFetch` — decoded client-side through the
  generated read-access classes into the **entity bag**:

  ```go
  type DroneEntity struct {
      ID       uint64                    // envelope (SD2); pass-through fields via an embedded DroneEnvelope
      Ts       time.Time
      Identity option.Option[Identity]   // one option per bound component
      Battery  option.Option[Battery]
      …
  }
  func (e *DroneEntity) Archetype() []string
  func (e *DroneEntity) IsTombstone() bool   // state-view stores only
  ```

  `SELECT *`, not a projection: the RA readers bake schema-order column
  indices, so the fetch must return every column in schema order (a
  needed-columns projection with index rebinding is deferred). Cached values
  are **Arrow-free** plain Go — decode happens eagerly at fetch time,
  because `RecordBatch.Release` lifecycles cannot be tied to cache eviction
  (the cache has no eviction callbacks); cached entities are shared, so
  callers must treat them as immutable. `DeterminePartition` is a config
  hook; v1 default is a single partition (one table, one server), with
  key-hash chunking available for oversized batches. Point-lookup read-back
  deliberately does **not** use the ADR-0066 SQL artefacts: raw-column fetch
  + client-side decode is the proven `ecsdemo` path and avoids SQL-side
  tuple/NULL gymnastics; the artefacts serve `Scan`.

  View verbs: `Get(k) (ent, found)` (cached only — a miss does not fetch);
  `GetFetch(ctx, k) (ent, found, err)` (cached, or one immediate batch fetch
  with the fetch error surfaced — `found=false, err=nil` is the
  authoritative absent); `WorkItem`/`IterateReadyWorkItems`/
  `IterateRestWorkItems`/`AdvanceEpoch` (the caching suspend/replay
  contract). On a state-view store the view also carries the **cached
  state-view reads** `GetLive(k) (ent, found)` and
  `GetLiveAcceptStale(k) (ent, found, stale)` — the cached twins of the
  store's uncached authoritative `GetLive`, with the tombstone read as
  absent.

  `Get` is intended for **immutable-by-key** access — content-addressed or
  unique-keyed records where cache entries can never go stale. Local writes
  are coherent regardless: `Commit`/`Delete` invalidate the written key and
  the store's dirty map keeps it uncacheable (fetched but not retained)
  until the write flushes, so a fetch inside the dirty window cannot
  resurrect the pre-write row. Only **external** writers can leave a cached
  read stale, and the caller supplies the signal: `MarkStale(k)` (next
  strict read misses and refetches), `MarkStaleIfOlder(k, order)` (the
  version-carrying signal — redundant for a version already held, the sink
  for a `(key, Order)` invalidation stream), `Invalidate(k)`, and
  `InvalidateAll()` (drops every entry via the cache's `Clear` — the bulk
  signal after e.g. an external import; call between frames, with no
  suspended work). A freshness TTL for auto-staleness remains deferred (it
  belongs in `public/caching` with a clock seam).

  Three facts S1 established bind this decode path: physical **plain** column
  names are leeway-encoded like every other column (e.g.
  `"id:id:u64:47::0:"`, exported per store as `<Store>ColKey` etc.) — every
  SQL fragment quotes names derived from the IR at generation time, never
  bare role names; fetched Arrow must be pinned to the shape the read-access
  classes expect (`SETTINGS output_format_arrow_string_as_string=1,
  output_format_arrow_low_cardinality_as_dictionary=0`); and the
  kind-homogeneous decode helpers (`<Kind>FillFromArrow`,
  `marshallreflect.Unmarshal`) **cannot decode fat rows** — they enforce
  exactly-one-occurrence for scalar/unit fields, which rows lacking that
  component legitimately violate. The store therefore decodes with
  presence-gated, membership-matched per-row reads over the RA accessors.
- **SD6 — Generator orchestrates, then glues.** One generator invocation
  takes `{TableDesc, TableRowConfigE, []component DTO sources, roles,
  store name}` and emits a complete package: the DML class, DDL SQL and RA
  classes (by driving the existing `dml`, `ddl/clickhouse` and `readaccess`
  generators), per-component SoA codecs (by driving `marshallgen`), and the
  new glue — the store type, entity bag, fetcher, decoders, and baked SQL
  constants. The one new per-component emission,
  `<Kind>AddSections(dml, row)` — the body of `BuildEntities` minus
  `BeginEntity`/`Set*`/`CommitEntity`, so typed components compose under
  one entity frame the way `RowComposer` does reflectively (ADR-0070) —
  was upstreamed into `marshallgen` itself during S1 (a value-source
  refactor lets the same section drivers render SoA-at-row-i and
  single-row access), so every marshallgen kind now carries it. S2
  upstreamed the presence-gated read twin the same way:
  `<Kind>ReadRow(i, attrs, membs, …) (row, present, err)` — the
  FillFromArrow decode middles (accumulators, membership-match loops)
  shared, with presence-tolerant tails (a row carrying none of the kind's
  memberships is `present=false`, never an error; a surplus attribute on a
  claimed slot errors on every shape — ADR-0146 D4 made arity uniform on
  read, retiring the earlier scalar-errors/container-concatenates split). Two
  write/read asymmetries are inherited from marshallgen and worth knowing:
  an **empty container** field writes no membership (len-gated) and reads
  back as if absent — "present with empty list" is unrepresentable — and
  a row carrying only some of a kind's fields still decodes as `present`
  with the missing fields zero-valued (only the `Scan` filter enforces
  full conformance). The store generator's decode is one `ReadRow` call
  per component; kinds whose shapes ReadRow does not cover are skipped at
  emission and rejected by the store generator through the same exported
  gate (`marshallgen.ReadRowSupported`), so the two cannot disagree.
  Components must bind **disjoint sections** within one generated store —
  a precondition of this generator, not a rule of the component model.
  The store drives marshallgen's schema-agnostic `NoOpWrapper` target,
  which numbers membership ids per plan (each kind counting 1..N), so two
  kinds' distinct memberships can carry the same wire id (the example's
  `DeviceMembershipIds`: four memberships, all id 1); the membership
  match is scoped to a section's reader, so under colliding ids a shared
  section would silently cross-read — disjoint sections keep the
  collision unobservable, and the generator enforces the precondition at
  generation time. Leeway components as such may bind any mixture of
  sections and may deliberately share `(section, membership)` slots
  (ADR-0146 D5/D6 — overlap is expected; `anchor/ecsdemo` overlaps every
  slot across kinds via one shared membership lookup). Package-local ids
  also carry a cross-writer hazard the partition cannot see: on a fat
  table with several writers (`boxer.facts` today — the runtime writes
  vdd-resolved ids, a generated store writes 1..N), a store pointed at
  rows written under a different assignment matches nothing and decodes
  every component as absent, without an error. Lifting the restriction —
  and retiring that failure class — needs a store-global membership→id
  assignment: registry-resolved ids (the facts-target `WrapperEmitterI`
  regime, `codec/factswrapper`) or the ADR-0105 D2 caller-supplied
  override — landed 2026-08-10 as `gen.Input.Wrapper` +
  `marshallgen.FixedIdsWrapper`, with this gate relaxed to id-level
  disjointness (`recordstore/sharedsection` is the worked example).

  *Emitted layout and control visibility.* The DML and RA scaffolding (~280
  identifiers: the `InEntity` builder, section classes,
  `ReadAccess`/`MembershipPack` readers) go into `internal/lowlevel` beneath
  `OutDir` as their own package; the store file imports it through the
  required `gen.Input.ImportPath` and qualifies every scaffolding reference.

  The builder's **control set** — the entity-frame lifecycle
  (`BeginEntity`/`CommitEntity`/`RollbackEntity`), the drain
  (`TransferRecords`), the envelope setters, `SetActiveSections`, and the raw
  `array.RecordBuilder` accessor (dropped from the public surface — a
  `ReleaseBuilder` driver covers `Close`'s only use) — is emitted
  **unexported**; the store drives it through exported **free-function
  drivers** in `lowlevel` (`lowlevel.CommitEntity(b)`, …). The
  section/attribute surface (`GetSection*` and the methods `addSections`
  uses) stays exported. So `Raw()` lets an external holder manipulate
  attributes of the frame the store opened, but **cannot** open, commit,
  drain or re-key a frame — it can no longer desync the store's
  buffered-count, dirty-key and cache-invalidation bookkeeping. The default
  layout is **construction-safe** against that bypass: an external package
  can neither import `lowlevel` to call the drivers nor recover the
  unexported methods by casting the `Raw()` value. The control surface moves
  *off the type* rather than behind a narrowed `Raw()` interface for a
  reason — a type assertion to a locally-declared interface recovers any
  control method with a public signature (e.g. `Builder`, `CommitEntity`), so
  interface-narrowing is safe-by-convention only, whereas the import barrier
  and the unexported-method rule are safe-by-construction.

  The per-kind codecs stay in the parent package: they name the hand-written
  DTO types and the parent already imports lowlevel, so moving them would
  cycle — and they reference no concrete DML/RA type, driving them through
  ADR-0042/0070 structural generics. `gen.Input.Flat` opts into the
  single-package layout for a consumer that must name DML/RA types in its own
  signatures; there — as under `FullCodecs` — the control set stays
  **exported** (the wide, unguarded surface: `Raw()` and the nameable builder
  can drive frames), documented as the escape hatch it is. A Flat layout that
  keeps the control set walled (nameable types via in-package unexported
  methods) is deferred; no in-repo package needs it.

  *Trimmed codec emission.* By default the per-component codec is the trimmed
  `marshallgen.EmitModeStoreSupport` product — `addSections` and `readRow`
  with unexported kind prefixes plus their constraint interfaces, and *not*
  `<Kind>Columns`/`BuildEntities`/`FillFromArrow`. Dropping `BuildEntities`
  removes a live coherence bypass: `<Kind>BuildEntities` on `Raw()` would
  drive entity frames past the store's buffered-count, dirty-key and
  cache-invalidation bookkeeping. `gen.Input.FullCodecs` opts a store package
  back into the full exported codec (the SoA batch / bus-wire path, ADR-0089
  territory); the marshallgen goldens verify the mode split byte-identically.
  Because `<Kind>BuildEntities` drives entity frames from the parent package,
  `FullCodecs` **requires the exported control set** (above): it selects the
  wide builder and is mutually exclusive with the construction-safe default —
  by construction, not by a gate. The trimming takes the example package from
  ~320 exported identifiers to ~54.

  *DDL and schema.* The complete `CREATE TABLE` is composed at generation
  time through the ADR-0102 table-clause seam
  (`ddl/clickhouse.ComposeCreateTable`): clause defaults derived from the
  envelope roles (IF NOT EXISTS, `MergeTree()`, `ORDER BY` the Key then Order
  **by column name** — so a composite id leaves the clause unambiguous — and
  the low-cardinality settings) merged with the `gen.Input.DDL` overrides
  (engine, order, indexes, raw PARTITION BY/TTL). `EnsureTable` runs the
  embedded `.out.sql` verbatim; the runtime `DDLTail` survives only as a raw
  suffix appended after the composed statement. When `gen.Input.Database` is
  set, one value qualifies the whole surface — the `<Store>TableName` const
  becomes `"<db>.<table>"` so every runtime statement is database-scoped, and
  the DDL prepends `CREATE DATABASE IF NOT EXISTS <db>;` so `EnsureTable`
  self-provisions. `VerifySchema` compares the live table's `DESCRIBE` column
  names and order against the generated Arrow schema — `EnsureTable` is `IF
  NOT EXISTS` and the decode is positional, so drift would otherwise fail
  late or, for same-typed column swaps, silently.

  The generation step order matters: the store glue — with its role gates
  (duplicate roles, unsupported shapes) — is emitted **before** the DDL
  composition, so a domain-level role error wins over a downstream
  column-reference failure.
- **SD7 — Executor seam.** `ExecutorI { Exec(ctx, sql) error;
  QueryArrow(ctx, sql) iter.Seq2[arrow.RecordBatch, error]; InsertArrow(ctx,
  table, recs) error }`. `QueryArrow` **streams**: the sequence is
  single-use, an error ends it as a final `(nil, err)` pair (the convention
  the store's iterator verbs share), and ownership of each yielded batch
  transfers to the consumer — which must `Release` every batch it receives,
  including one it breaks on; batches never yielded stay the
  implementation's. `InsertArrow` does not retain the records (the caller
  releases them after return) and, over a durable engine with asynchronous
  inserts disabled, returns only once the rows are durable — the property
  the state view and the pushout adapter rely on. The streaming shape was
  fixed before external adapters exist because it cannot be retrofitted
  afterward: a buffered implementation satisfies it trivially (`chexec`
  materializes a slice and iterates it), the reverse is impossible; and the
  generated decode already releases each batch as it is consumed, so
  record-level memory is bounded the moment a streaming executor exists.
  `chexec` adapts `chclient` (HTTP server) and `clickhouse-local`; the
  bus-hosted `chlocalbroker` can be adapted later if a consumer needs it.
- **SD8 — Ownership.** A store instance is single-goroutine, like every
  part it composes (the cache, the DML builders, ADR-0010's codec rule).
  Concurrent-read requirements of adapters (e.g. pushout's "safe for
  concurrent READS") are the adapter's problem, solved with its own lock or
  per-goroutine instances.
- **SD9 — Consumer adapters are validation slices, not v1 scope.** The
  pushout adapter must pass the existing `repo/storagetest` conformance
  suite; that suite is the acceptance gate proving the primitive set
  suffices. The CQRS layer gets a minimal worked example, not a framework.

## Consumer mappings

### pushout `repo.StorageI` (ADR-0079)

Implemented as `recordstore/pushoutstore` (slice S3), passing
`repo/storagetest` against clickhouse-local. One store, one fact table;
the envelope `Key` is a string column carrying namespaces —
`"env/<hex hash>"`, `"log"`, `"snapshot"`, `"retention"` — and the Order
column carries a synthetic per-key sequence (Unix nanos 1, 2, 3, …), so
append order is total without wall clocks. As-implemented mapping (the
pre-S3 sketch differed in two places, corrected below):

| `StorageI` method | store verbs | notes |
| --- | --- | --- |
| `PutEnvelope(h, framed)` | existence check via `Latest`, then `Begin("env/"+hex).AddEnvelope(…).Commit()` + `Flush` | first-write-wins must hold even for **different** bytes under the same hash (the suite tests it), so read-before-insert — race-free because StorageI writes are engine-locked; "duplicate rows are harmless" was not enough |
| `GetEnvelope(h)` / `HasEnvelope(h)` | one cache-view `GetFetch` (cached hit, or an immediate batch fetch with the error surfaced) | `GetFetch` collapsed the earlier Get/force/Get/`Latest` ritual; `found=false, err=nil` is the authoritative absent; immutable-by-key — the ideal cache case |
| `AppendApplied(h)` | `Begin("log", seqTs).AddLogEntry(hex).Commit()` + `Flush` | torn tail = row never inserted = "never acknowledged" |
| `LoadApplied()` | `Replay("log", 0)`, keeping entries after the **last tombstone** | no generation marker needed — the state-view tombstone is the log reset |
| `ReplaceApplied(hs)` | `Delete("log", seqTs)` (tombstone) + new entries, **one** `Flush` | a single Arrow insert: readers observe the old or the new log, never a mixture |
| `SaveSnapshot` / `LoadSnapshot` | append one row + `Latest` | prefix-gating stays in the engine |
| `SaveRetention` / `LoadRetention` | the whole ledger as one row of three aligned arrays (hash, index, nanos) + `Latest` | whole-set replace needs no generation pattern either. *Superseded 2026-09-05 (boxer ADR-0221): `UpdateRetention` appends one delta row — four aligned arrays, the fourth an op — and `LoadRetention` folds the key's rows after its last state-view tombstone; every 32 deltas the adapter writes that tombstone plus one full row in one insert. `PutEnvelopes` is one keyed scan plus one insert per batch; `LoadEnvelopes` one keyed scan per chunk of 512.* |

Durability: honest only over a durable engine (MergeTree with synchronous
inserts), not `ENGINE = Memory`; every mutating method flushes before
returning. The adapter serializes all methods behind one mutex — the
store and cache are single-goroutine, and the contract's concurrent
reads become trivially safe.

### CQRS event sourcing

Implemented as `recordstore/cqrsexample` (slice S4), documentation-grade:
an event-sourced account ledger whose lifecycle test is the executable
walkthrough. The ledger schema deliberately binds no Lifecycle role —
closing an account is a domain event, not a storage tombstone — which
also exercises the generator's no-state-view emission path.

| ES concept | store concept |
| --- | --- |
| aggregate id | envelope `Key` (string, e.g. `"acct/7"`) |
| event sequence | envelope `Order`, caller-assigned synthetic nanos (single-writer per aggregate in v1) |
| event type | archetype (the one populated component names the event) |
| event payload | components |
| append events | `Begin(id, seqTs).Add*(…).Commit()` + `Flush` per command |
| rehydrate | newest snapshot via `Latest` on the sibling key `"acct/7/snap"`, then `Replay(id, afterSnapshot)` + fold — the short-circuit is observable (the example counts folded events) |
| snapshot | a state component under the derived sibling key + `Latest` (outside the event stream, so `Replay` never sees it) |
| optimistic concurrency | **not provided** — needs CAS the substrate lacks; deferred (see below) |
| projections / read models | out of scope as a framework; the example feeds a cross-aggregate projection straight from `Scan<Kind>` |

## Consequences

### Positive

- One bind point replaces ~10 hand-wired seams per fact table; the two
  never-connected pieces (cache ⋈ leeway read-back ⋈ typed decode) get a
  designed home instead of ad-hoc first contact.
- The hot paths are generated and typed end to end (SoA → DML → Arrow;
  Arrow → RA → entity bag), consistent with ADR-0042's rejection of
  per-row reflection.
- The pushout `repo/storagetest` conformance suite acts as an external
  acceptance test for the primitive set — the verbs are validated against a
  consumer this ADR did not invent.
- Append-only primitives keep the substrate honest for both target
  consumers; nothing in the store fights an event log or an immutable
  envelope store.

### Negative

- Generator-first freezes surface area earlier than a runtime-first cut
  would; mitigated by slice ordering (S1–S3 feed back into this ADR while
  it is still pre-acceptance, edited in place).
- A new generator that *orchestrates four existing generators* concentrates
  drift risk: a change in `dml`, `ddl`, `readaccess` or `marshallgen`
  output now has a downstream consumer that must move with it.
- Point-lookup performance depends on the `ORDER BY` (Key leading); the
  generator derives that default and `gen.Input.DDL` overrides it, with
  `DDLTail` surviving only as a raw suffix (the table-clause seam landed as
  ADR-0102).
- Single-goroutine ownership pushes concurrency handling to adapters
  (pushout's concurrent-read contract needs an adapter-level lock).

### Neutral

- leeway's data-representation pipeline is untouched (ADR-0074 discipline) —
  no data semantics change; but the store now drives one leeway *generator*
  capability, the dml generator's optional control-method visibility (SD6)
  that makes `Raw()` construction-safe, as it drove the ADR-0102 table-clause
  seam.
- ADR-0010 remains deferred; its RPC-wire niche is neither served nor
  blocked by this package.
- Direct users get verbs shaped by two demanding consumers; for simple
  cases the surface may feel larger than needed.

## Alternatives

The QOC options above carry the rankings; notes below record nuance.

- **O2 — runtime-first.** Not a dead end — `marshallreflect` exists and the
  gen ≡ reflect wire-compat rule would have made it a safe staging step —
  but the generated store is the artefact this effort exists to produce,
  and staging through a reflection facade would design the API around
  reflection's limits (per-entity decode cost, `any`-typed DML) rather than
  around the generated surfaces.
- **O3 — latest-state primitive.** Also rejected for asymmetry of cost:
  latest-on-append is one query idiom (`LIMIT 1 BY`), whereas append-on-
  mutable requires versioning machinery the substrate (ClickHouse parts,
  immutable Arrow batches) does not offer. The cheap direction wins.
- **Building on `chstore` instead of beside it.** keelson's `chstore` is
  the closest production relative (Arrow ship path, `LatestState` SQL,
  blake3 natural keys) but is hand-rolled per fact kind against the facts
  schema specifically; generalizing it in place would entangle keelson's
  runtime with a general-purpose library. Its idioms are templates here,
  not a base.
- **Placement inside leeway** (`leeway/store`, or `marshall/clickhouse/`
  beside `readback`): rejected to keep leeway free of caching and
  CH-client concerns; the store is a consumer of marshall targets, not a
  marshall target.

## Relationship to prior ADRs

- **ADR-0089** governs the persist path: the SoA is the pivot, ingest is
  Arrow IPC. This ADR adds no wire.
- **ADR-0074** governs placement of the pieces this store consumes; the
  store itself lives outside leeway as a consumer and buries nothing.
- **ADR-0070 / ADR-0075** define entity assembly and typed components; SD6's
  `<Kind>AddSections` is their generated-composition completion. The
  flat-DTO limit (no nested component structs) is inherited.
- **ADR-0066** artefacts back the `Scan` verb; point lookups bypass them by
  design (SD5).
- **ADR-0102** supplies the table-clause seam SD6 composes the full
  `CREATE TABLE` through; the runtime `DDLTail` is demoted to a raw suffix.
- **ADR-0042** set the SoA-primary, batch-shaped codec model this store
  builds on.
- **ADR-0010** (deferred generic CBOR codec) anticipated a generic
  DTO→target-table binding; its territory has since been substantially built
  as `marshallreflect`, and this store serves the "generic high-level
  ingest" need through composition instead. ADR-0010 stays deferred for its
  actual niche — a single-entity RPC wire codec — and is untouched by this
  decision.

## Deferred

- **Pass-through of `Transaction`/`Opaque` plain columns** (SD2). Every
  other plain-item type passes through today; these two carry
  streaming-group / transaction semantics the store glue does not model and
  are rejected at generation.
- **Negative caching.** Absent keys are never recorded, so every `GetFetch`
  of a missing key re-queries — the pushout adapter's `HasEnvelope(absent)`
  pays a forced fetch on every probe. Needs a `public/caching` feature
  (absent-entries with a TTL), not a store-side hack.
- **Freshness TTL for cached reads** (SD5). Auto-staleness after a bound, so
  a multi-writer deployment need not arrange explicit `MarkStale` signals;
  it belongs in `public/caching` and wants a clock seam there for
  testability.
- **Projection fetch.** Point lookups are `SELECT *` (SD5); a
  needed-columns projection requires rebinding the RA readers' column
  indices at generation time.
- **`IngestArrow`** (schema-checked Arrow passthrough, sketched in early
  SD4 drafts). Needs a key-column decode for cache invalidation and a
  buffered-count story; no consumer asked yet.
- **Optimistic concurrency / CAS** for the event-store expected-sequence
  check. ClickHouse inserts cannot express it; a serializing layer (e.g. a
  single-writer bus owner per aggregate) is the likely answer, above this
  package.
- **Exactly-once / dedup.** ClickHouse block-level insert deduplication may
  give cheap idempotence for retried flushes; not relied on in v1.
- **A streaming executor.** The executor seam and the store verbs already
  stream (SD7 — the decode releases each batch as consumed), but `chexec`
  buffers whole result sets, so streaming `Replay` end-to-end is an
  executor-implementation change with no signature impact.
- **Index-selection defaults and structured PARTITION BY / TTL** beyond the
  raw overrides `gen.Input.DDL` takes today — which columns deserve a skip
  index without being asked, and typed partition/TTL clauses (both with
  ADR-0102).
- **Generator shape coverage.** With `<Kind>ReadRow` upstreamed (S2), the
  store decode covers scalar, scalar-single (`unit`), slice-container,
  Option-scalar, roaring and multi-sub-column shapes on the non-carrier
  channels. Carrier (mixed / parametrized) channels and exploded fields
  remain uncovered — `marshallgen.ReadRowSupported` is the single gate —
  pending a consumer (the keelson facts kinds would be the trigger).
- **Flat-safe layout** (SD6). `Flat` today exports the whole builder,
  control set included — the wide, unguarded surface. A Flat variant that
  keeps the types nameable but the control set walled (in-package unexported
  methods, no import barrier to lean on) is deferred: the default
  internal/lowlevel layout already delivers construction-safety, and no
  consumer needs nameable-and-safe yet.
- **Projections / read models**, multi-table stores, nested component
  structs (blocked on the deferred marshallreflect nested-struct feature),
  and a CLI wrapper for the generator.

## Slices

- **S1** — `recordstore` runtime + `recordstore/gen` emitting a store for an
  `ecsdemo`-shaped schema; unit-level round-trip (build → flush →
  clickhouse-local → cache Get, Latest/Replay, plus the state view
  Delete/GetLive) green. **Done** (see `public/storage/recordstore`): the
  example package's store is fully generated by one `gen.Input.Generate`
  call, and the round-trip test that pinned the hand-written reference
  passes unchanged against the generated store. v1 shape limits recorded
  under Deferred.
- **S2** — cache integration exercised end-to-end (miss → batch fetch →
  replay work items), plus `Scan` via readback artefacts. **Done**: the
  example's cache tests cover Min-threshold batching across work items
  (one `IN (…)` query serves several frames), the fetch-error circuit
  breaker, and local-write invalidation; per-kind `Scan<Kind>` verbs embed
  the generation-time Filter artefacts (a single SELECT — the Filter uses
  ClickHouse built-ins only, so the initially-prepended helper UDFs were
  dropped post-review and the executor contract stays "one statement");
  `<Kind>ReadRow` upstreamed lifted the shape limits to
  everything non-carrier/non-explode, proven by a multi-sub-column
  `Located` component and an Option scalar in the example.
- **S3** — pushout `StorageI` adapter passing `repo/storagetest` against
  clickhouse-local. **Done** (`recordstore/pushoutstore`): all five
  conformance checks pass, including reopen durability across executor
  processes. The slice fed back as anticipated: SD2 gained string keys
  (with the generator-emitted SQL-literal renderer), and the consumer
  mapping was corrected — first-write-wins needs read-before-insert, and
  the state-view tombstone replaces the sketched generation-marker
  pattern for both the applied log and the retention ledger.
- **S4** — minimal CQRS worked example (commands → events → replay-fold →
  state), documentation-grade. **Done** (`recordstore/cqrsexample`): the
  account-ledger lifecycle test covers guarded commands (overdraw and
  closed-account rejections), snapshot-accelerated rehydration with the
  replay short-circuit asserted, close-as-domain-event, the ordered
  archetype history, and a cross-aggregate `Scan` projection. The slice
  fed back once more: kind consts are now keyed on the membership name
  (schema-global) instead of the Go field name, so several kinds sharing
  field names (`Amount`, `Owner`) generate into one package without
  collisions — with the corollary, validated in the shared PlanBuilder,
  that ref-channel membership names must be Go identifiers.

## Status

Accepted — 2026-07-04 (reviewed by @spx); reconciled in place 2026-07-10;
SD6 corrected in place 2026-08-10 (see Updates). The decision in force:
`public/storage/recordstore` is the
generated, append-only store composing leeway, the read-through cache and
ClickHouse — SD1–SD9 as written, with all four slices delivered and the two
consumer adapters (pushout `StorageI` passing `repo/storagetest`, the CQRS
ledger example) as the acceptance evidence. Open items (CAS,
carrier/explode ReadRow coverage, a streaming executor, negative caching)
remain recorded under Deferred.

Status lifecycle: `Proposed → Accepted → (Deprecated | Superseded by ADR-XXXX)`.
From acceptance on, this document normally changes only via dated `## Update`
sections; the 2026-07-10 reconciliation is a maintainer-authorized
consolidation exception (the SD text now states current truth and the dated
updates are compacted to the changelog below), and the 2026-08-10 SD6
correction is a second authorized in-place fix, recorded in its dated entry.
See `doc/DOCUMENTATION_STANDARD.md` for the edit-policy tiers.

## Updates

### 2026-07-10 — reconciled in place

The Decision (SD1–SD9), Consumer mappings, Consequences, Deferred and
References above were rewritten to state the store's **current** shape
directly, folding in the dated updates that had accreted between acceptance
(2026-07-04) and now. This is a one-time consolidation authorized by the
maintainer — the accepted-ADR edit policy otherwise appends dated updates
rather than rewriting SD text (see `doc/DOCUMENTATION_STANDARD.md`). The
changelog below preserves what changed when; the prose those entries carried
now lives in the SDs.

Changelog (all landed; see git history for the commits):

- **2026-07-04** — post-acceptance API-surface corrections: `Get`
  value-first, `Scan<Kind>(ScanOpts)`, the fetcher shim moved off the
  store's method set, `recordstore.SeqTs`/`SeqOf` canonicalized. (SD2/SD4/SD5)
- **2026-07-04** — `Replay`/`Scan<Kind>` became `iter.Seq2` iterators; the
  store de-generified and the cache became a separately constructed
  `<Store>Cache[W]` attached view. (SD4/SD5)
- **2026-07-04** — table-clause seam (ADR-0102): the full `CREATE TABLE` is
  composed at generation time; `DDLTail` demoted to a raw suffix. (SD6)
- **2026-07-04** — DML/RA scaffolding moved to `internal/lowlevel`;
  `gen.Input.ImportPath` required, `Flat` opts out. (SD6)
- **2026-07-04** — cached state-view reads (`GetLive`/`GetLiveAcceptStale`)
  and explicit external-writer staleness controls landed on the view. (SD5)
- **2026-07-04** — external-review batch 1 (additive): zero-time `Replay`
  fix, exported `<Store>TableName`/`Col*` and `LifecycleLive`/`Tombstone`
  handles, `GetFetch`, the `Ingest<Kind>` duplicate gate, `Close`,
  `VerifySchema`. (SD2/SD4/SD5/SD6)
- **2026-07-04** — external-review batch 2 (breaking): the state-view read
  is `GetLive` (was `GetLatest`), `Put` removed (Begin is the update),
  `Replay` takes `ReplayOpts{To, Limit}`, `ExecutorI.QueryArrow` streams.
  (SD4/SD7)
- **2026-07-04** — external-review batch 3: trimmed per-kind codec emission
  (`EmitModeStoreSupport` default, `gen.Input.FullCodecs` opt-out), removing
  the `BuildEntities`-on-`Raw()` coherence bypass. (SD6)
- **2026-07-09** — pass-through envelope fields: non-role plain columns
  become a `<Store>Envelope` taken by `Begin(id, ts, env)`, superseding the
  interim rejection of non-role columns. (SD2)
- **2026-07-09** — optional `gen.Input.Database` qualification of the whole
  generated surface, with `CREATE DATABASE IF NOT EXISTS` self-provisioning.
  (SD2/SD6)
- **2026-07-10** — dml control-method visibility (this refinement, in place):
  the default layout emits the builder's control set (frame lifecycle, drain,
  envelope setters, `Builder`) unexported with import-walled free-function
  drivers, making `Raw()` construction-safe; `Flat`/`FullCodecs` select the
  exported (wide) control set. Interface-narrowing was rejected as
  cast-defeatable. A dml-generator capability drove this. (SD4/SD6)

### 2026-08-10 — SD6 corrected in place: disjoint sections is a generator precondition, not a component-model law

SD6 stated: "Components must own **disjoint sections** — membership ids are
assigned per kind, so two kinds writing one section would alias each other's
memberships and silently cross-decode; the generator enforces the invariant
at generation time." Presented as a rule of components, that is wrong — this
ADR's own Context says the opposite ("components are flat DTOs sharing
sections"), and ADR-0146 D5/D6 (accepted 2026-07-27, after this ADR's
reconciliation) settle the model against it: overlap is expected — components
may bind any mixture of sections and may deliberately share
`(section, membership)` slots; the write path composes several DTOs'
contributions into one buffered section frame; `anchor/ecsdemo` overlaps
every slot across kinds and round-trips. The aliasing hazard the sentence
describes is real but mis-attributed: it is an id-collision consequence of
the schema-agnostic `NoOpWrapper` target this generator drives (membership
ids numbered 1..N per plan — the example's `DeviceMembershipIds` carries
four memberships, all id 1), not a property of section sharing. ADR-0105
already scopes the gate correctly ("correct under positional ids, but
`boxer.facts` kinds share sections by construction") and records the lift
as its D2 membership-id override.

The maintainer authorized correcting the body in place rather than leaving
the mis-scoped sentence standing (the 2026-07-10 exception pattern); this
entry records what changed:

- SD6's disjointness paragraph rescoped: the gate is a generator
  precondition caused by per-plan membership ids; the component model
  permits overlap (ADR-0146 D5/D6); a store-global membership→id
  assignment (registry-resolved ids, or the ADR-0105 D2 override) is the
  recorded lift path.
- SD6 also records the cross-writer id-drift hazard package-local ids
  carry on multi-writer fat tables — a store reading rows written under a
  different assignment decodes every component as absent, without an
  error — the stronger reason registry-resolved ids, not partitioning,
  retire the class.
- SD6's arity tail corrected: a surplus attribute on a claimed slot errors
  on every shape (ADR-0146 D4); the scalar-errors/container-concatenates
  split it described was retired with D4.
- Deferred gained the membership-id override / id-level disjointness entry.
- References gained ADR-0146.

Unaffected: the gate itself, its error message, every generated artefact,
and the other SDs — a records correction, not a behavior change.

### 2026-08-10 — the membership-id override landed: `gen.Input.Wrapper` (ADR-0105 D2)

Same-day follow-up to the correction above: the lift it recorded as
deferred is now built, so the Deferred bullet added this morning is
removed again and SD6's closing sentence states the seam.

- `gen.Input.Wrapper` selects the marshallgen membership-id storage (a
  `marshallgen.WrapperEmitterI`, required to implement the new
  `marshallgen.MembershipIdSourceI`); nil keeps `NoOpWrapper`, and every
  existing store regenerates byte-identically (verified: zero drift over
  example, cqrsexample, pushoutstore, dimension/provenance). The
  per-component codec emission, the baked Scan filter literals and the
  emitted `<Store>MembershipIds` map all resolve from this one source, so
  the failure a partial seam would produce — filters searching for ids the
  codec never wrote — cannot be generated.
- `marshallgen.FixedIdsWrapper` is the caller-supplied form: `kindXxx`
  consts carrying a registry-stable name → id snapshot.
  `keelson/codec/factswrapper` gained vocabulary-package parameterization
  (default output byte-identical), so a third-party vocabulary can drive
  the facts-style codec emission and, at generation time, feed the
  snapshot.
- The SD6 gate now fires only under an id source that is not globally
  unique; a unique source relaxes it to id-level disjointness —
  injectivity over the memberships the store uses, verified rather than
  trusted. A cross-kind duplicate membership *name* is a generation error
  under either regime (previously a bare Go redeclaration break).
- `recordstore/sharedsection` is the worked example, with the round-trip
  this change exists for: one entity carrying two components' memberships
  in one shared section, each component decoding only its own attributes,
  and the Scan filters matching on the assigned ids. The write-path
  boundary is unchanged — the typed Add verbs still compose one section
  frame per entity (ADR-0146 D6), so the shared-frame row composes via
  `Raw()`'s section surface; `RowComposer` remains the reflect-path
  answer.

### 2026-08-14 — DDL emission is optional: `gen.Input.ExternallyProvisioned`

SD6's *DDL and schema* paragraph describes a store that provisions its own
table. That is now the default rather than the only shape: a table may be
created by a migration tool, a DBA, or be a view the store may read and
append to but not create, and for those an `EnsureTable` on the store is a
verb nobody should be able to call.

- `gen.Input.ExternallyProvisioned` omits the whole DDL-execution surface
  from the emitted store: the `EnsureTable` method, the `//go:embed`
  `<table>DDLCreate` string (and the `embed` import), and the
  `<Store>StoreConfig.DDLTail` field. `DDLTail` goes with them rather than
  staying inert — it is documented as EnsureTable's raw suffix and has no
  other reader, so keeping it would be configuration that silently does
  nothing.
- `<table>_ddl_clickhouse.out.sql` is still composed and written. It states
  the physical schema the positional decode expects, which is exactly what
  whoever does provision the table needs; the ADR-0102 clause seam still
  shapes it. Under `Database` it still leads with `CREATE DATABASE IF NOT
  EXISTS`.
- `VerifySchema` is still emitted, and carries more weight here: nothing in
  the store constrains the live table's shape, so the `DESCRIBE` comparison
  at startup is the only drift check left. Its doc comment states which
  regime it is guarding.
- Default (unset) is the existing behaviour, verified: example,
  cqrsexample, pushoutstore, dimension/provenance and sharedsection all
  regenerate byte-identically. A generator test pins both regimes and
  asserts the switch's blast radius is the four DDL regions and nothing
  else.

### 2026-08-15 — the table is a runtime binding too: `<Store>StoreConfig.Table`

Where a store's rows land was fixed at generation time (`gen.Input.TableName`
/ `Database`, baked into `<Store>TableName` and every statement). That made
the generated *code* the unit of table identity, so a second table with the
same schema — a scratch table for a test, a per-environment or per-tenant
table — meant a second generated package. ADR-0105 hit this first: its
durability integration test could not aim the generated persist store at a
scratch database and stayed on the superseded facts-bound backend for that
reason alone.

- `<Store>StoreConfig.Table` overrides the baked name for every statement the
  store issues (DDL, `DESCRIBE`, `INSERT`, every `SELECT`). Optionally
  database-qualified, unquoted-identifier shape only; the constructor panics
  otherwise (`recordstore.CheckTableRef`), the same posture as the stamper
  lane-hygiene guards. Empty is the existing behaviour.
- `EnsureTable` under an override re-points the embedded script through
  `recordstore.RetargetDDL`: the `CREATE DATABASE` prelude is dropped or
  replaced to match the override's qualification, and the `CREATE TABLE`
  header is re-named. Only the header is touched — the column block, the
  ADR-0102 clauses and the `.out.sql` file are unchanged, so an override
  table has the schema the store decodes positionally. The helper refuses a
  script whose header it does not recognise rather than provisioning under
  the wrong name; a runtime helper rather than emitted per store, so it is
  written and tested once.
- The schema is not a runtime binding and does not become one: the override
  moves *where* rows land, never what they look like. `<Store>TableName`
  stays exported for callers composing their own SQL against the baked name.
- Verified over `clickhouse-local` (bare and qualified overrides; the baked
  table is neither provisioned nor written; a malformed override panics).
  All in-tree stores regenerated.

### 2026-08-28 — the disjoint-sections gate is channel-aware; verbatim slots gain the name gate

Trigger: a downstream repository's events store binds
every membership through `lowCardVerbatim`. Its four kinds share the
type-named sections of the `boxer.facts` idiom, and under the default
per-plan ids the SD6 gate refused the layout — although an all-verbatim
component carries no id that could alias: a literal-name membership is
matched by its bytes on its own lane, never by the uint64 the gate guards.
The consumer passed the gate with an empty `marshallgen.FixedIdsWrapper`,
which is a true statement of its id regime (no ref ids exist) but reads as
an exemption. Two changes make the gate say what it checks:

- **Sections count only when ref-bound.** The gate iterates the sections a
  component reaches through at least one ref channel; a section bound only
  through literal-name channels takes no part. All-verbatim components may
  therefore share sections under any id source, and the empty fixed-ids
  wrapper is no longer needed for them. Ref-bound sharing is refused exactly
  as before.
- **Verbatim slots get the cross-kind name gate.** The presence hazard the
  `kind<Name>` symbol gate guarded for ref names — `<Kind>ReadRow` marks a
  component present on any matched slot — is identical for literal names, so
  two kinds naming one `(section, name)` is now a generation error under any
  id source. The key is the pair: the match is scoped to a section's reader,
  so one name in two sections is two slots.

Every existing store regenerates byte-identically (example, sharedsection,
cqrsexample, pushoutstore, dimension/provenance, sysmfacts, persiststore,
ladingmeta, ladingdata); the fixtures are in `recordstore/example`
(`TestGenerateAllVerbatimSharedSectionAllowed`,
`TestGenerateRejectsSharedVerbatimSlot`,
`TestGenerateVerbatimSameNameAcrossSectionsAllowed`).

### 2026-08-30 — SD2's explicit role configuration lands: `gen.Input.Roles`

The deferral SD2 recorded — role binding by `PlainItemTypeE` and column
order alone, with no way to elect among several same-typed columns — is
lifted. `gen.Input` gains an optional `Roles{Key, Order, Lifecycle}` field
naming the role columns by their leeway names as authored in the
`TableDesc`. Each field overrides only its own role; an empty field keeps
that role's positional default, so the zero value is exactly the positional
binding and every existing store regenerates byte-identically (verified over
example, widget, sharedsection, cqrsexample, pushoutstore,
dimension/provenance, sysmfacts, persiststore, meshdemo, ladingmeta,
ladingdata, ladingpolicy).

- Validation is at generation time: a declared name must resolve to a plain
  column, fit the role's gates (Key: an EntityId column deriving to
  uint64/string; Order: the EntityTimestamp lane; Lifecycle: a u8
  EntityLifecycle column), and no two roles may bind one column. A role
  column the declaration demotes becomes an ordinary pass-through envelope
  field — including the reserved-name collision gate, so a demoted column
  named `ts` is refused rather than colliding with the entity's fixed `Ts`.
- The derived DDL defaults follow the declaration: `ORDER BY` binds to the
  declared Key and Order names (`Input.tableOptions`), not to the positional
  candidates.
- Unchanged and worth knowing: a component DTO's plain bindings
  (`lw:",id"`, `lw:",ts"`) resolve by column *name*, and the store decode
  backfills `ent.ID`/`ent.Ts` only into fields bound to columns literally
  named `id`/`ts` — the role declaration does not re-point that coupling.

Fixtures: `recordstore/example/gen_roles_test.go`
(`TestGenerateDeclaredRolesElectColumns`,
`TestGeneratePartialRolesKeepPositionalDefaults`, and the refusal cases).
The Deferred bullet this lifts is removed above.

### 2026-08-30 — the Order role accepts a plain uint64 column, via the explicit declaration

SD2 fixed Order to the z64 timestamp lane because `Replay`'s range SQL and
the decode assumed it. Both assumptions are now per-regime: an Order bound
through `Roles.Order` to a plain column deriving to `uint64` — any envelope
item type, e.g. a consumer's sequential `EntityId` — generates the **u64
regime**: verb signatures carry `uint64` (`Begin`, `Delete`,
`Ingest<Kind>`, `Replay` with `recordstore.ReplayOptsU64`, the cache view's
`MarkStaleIfOlder`), the entity field is `Ord uint64`, the `Replay` range
SQL compares plain integers, and the decode reads the column directly. The
regime is reachable **only** through the declaration: positional binding
stays on the timestamp lane, and a schema whose EntityTimestamp column
derives to uint64 is refused with a pointer at `Roles.Order`. `Latest`'s
`ORDER BY … DESC LIMIT 1 BY` and `Scan`'s `(Order, Key)` ordering are
type-agnostic and unchanged; `SeqTs`/`SeqOf` and `ReplayOpts` remain the
timestamp-lane vocabulary; timestamp stores regenerate byte-identically.

- **The contract is unchanged**: Order values must stay strictly monotonic
  per key — the caller's obligation, exactly as on the timestamp lane. For
  tagged id streams (ADR-0106 fibonacci ids) that means a **single writer
  stream per key per table**: cross-tag numeric order follows code bit
  patterns and carries no time or causal meaning (ADR-0106 Consequences,
  Negative), so a key written under two tags can order a later row before
  an earlier one — `Latest` would then shadow the newer writer permanently.
- The cache view's version gate reinterprets the Order as `int64`; within
  one writer stream per key (the same condition as above) the per-key
  order survives the reinterpretation.
- `Replay`'s zero `fromOrder` / zero `To` mean unbounded, so an Order
  vocabulary must start above 0.
- The component decode's `,ts`-bound plain backfill: under the u64 regime a
  column named `ts` is either the Order itself (backfilled from `Ord`) or
  an ordinary pass-through whose promoted envelope field carries the value
  (`Ts` is not a reserved entity field there).
- `pushoutstore` stays on synthetic nanos (`SeqTs`/`SeqOf`, `nextTs`):
  moving its Order to a u64 column changes the physical schema of a durable
  table — `VerifySchema` on every existing deployment would refuse, and the
  adapter's contract has no migration step — so the cut is not clean and is
  deliberately not taken.

Fixtures: `recordstore/example` `seq` store (`GetSeqSchemaInManipulator` —
Key `id`, Order the second EntityId `eid`, declared via `Roles`;
`TestSeqStoreU64OrderRoundTrip` runs Latest / Replay bounds / Scan / state
view over clickhouse-local) and `gen_roles_test.go`
(`TestGenerateRolesU64OrderSignatures`,
`TestGeneratePositionalU64OrderRefused`).

### 2026-08-30 — the tombstone becomes first-class: a configurable pair, with the u8 marker as its default binding

SD4's state view read the tombstone off one hard-wired `u8` Lifecycle
column. The marker is now a **pair** bound at store construction —
`<Store>StoreConfig.TombstoneDetect func(*<Store>Entity) bool` (the read
half: `GetLive`, on the store and the cache views, reads a detected row as
absent) and `TombstoneWrite func(*<Store>EntityBuilder)` (the write half:
`Delete` opens an entity frame at the given key and Order and hands the
builder over to compose the marker row). The pair may consult or write any
entity content — envelope fields or component attributes — not one `u8`
column. The existing `u8` behaviour is the pair's **default binding**, so
every current store keeps its semantics; `Entity.IsTombstone` stays emitted
on role-bearing stores as that default, documented as such. The pair comes
whole: the constructor panics on a lone half, because a `Delete` writing
what the detect does not recognise would resurrect on read.

- **Where the pair binds — construction, not generation.** A
  generation-time pair would be Go source injected as strings into the
  emitted store, unable to name the generated entity type it runs over;
  a construction-time pair is typed against `<Store>Entity` /
  `<Store>EntityBuilder` and testable. `Delete` stays a verb (not demoted
  to "the caller appends what its predicate recognises") so the deletion
  keeps its one-call write-through and cache-invalidation path; its body
  is the demotion, internalized.
- **Schemas without the u8 role get the view by declaration:**
  `gen.Input.TombstoneView` emits Delete/GetLive (and the cache twins) for
  a role-less schema; the constructor then requires the pair. Refused on a
  schema that binds the role (the view exists already). Stores that bind
  neither stay exactly as before — no view, byte-identical output
  (cqrsexample's close-as-domain-event stance is untouched).
- **Interpretation runs Go-side and cannot push down.** `GetLive` needs
  only the newest row per key, so a Go predicate is exactly sufficient
  there; it is not expressible to SQL, so `Scan` verbs and hand-written
  SQL keep their own discipline. Corollary: a marker row is an ordinary
  row — a Scan whose Filter it satisfies returns it, so marker content
  should be chosen outside what the store's scans select.
- **A configured pair retires the u8 column as the marker**: `Delete`'s
  builder frame writes `LifecycleLive` like any Begin, and only the pair
  decides. The column stays ordinary envelope data.
- **Canonform / signing warning (CS-2-adjacent).** An attribute-shaped
  marker is canonform *content* — it moves the record digest — where the
  old `u8` envelope column was erased with the plains (ADR-0201 SD1/SD6).
  A kind that will carry signed, persisted history must fix its tombstone
  binding **before** history persists; switching later changes what its
  digests cover.
- **ReplacingMergeTree is the per-table compaction lever, not the state
  view.** `TableOptions.Engine` (ADR-0102, per store via `gen.Input.DDL`)
  may select `ReplacingMergeTree(ver[, is_deleted])`: a u64 Order column
  composes as `ver`; `is_deleted` must be a **physical column**, so an
  RMT-mode table materializes its marker as a real (u8-role-like) column —
  a predicate over array content cannot serve it. RMT collapses to the
  newest version at merge time, background and eventual, so reads keep the
  `LIMIT 1 BY` / detect discipline regardless of engine. Never put RMT
  under an append-only history table (collapsing destroys what `Replay`
  exists to read), and RMT purge is compaction of superseded versions, not
  erasure — erasure remains the vault-side `ALTER … DELETE` path.

Fixtures: the `seq` store (role-less `TombstoneView` + pair, over the u64
Order — `TestSeqStoreU64OrderRoundTrip`,
`TestSeqStoreRequiresTombstonePair`) and
`TestDeviceStoreCustomTombstonePair` (a role-bearing store overriding the
pair: the u8 column stays Live, the pair marks). Default-binding behaviour
is pinned by the pre-existing device / widget / pushoutstore suites, which
pass unchanged over the regenerated stores.

### 2026-09-18 — the startup sequence and the due check are emitted: `Open<Store>`, `FlushIfDue`

Two things every caller of a generated store wrote beside it. The startup
sequence — construct, `EnsureTable`, `VerifySchema` — was hand-written in
`pushoutstore.Open` and again in `persist`'s store backend. The due check —
flush once enough rows are buffered — was hand-written in `sysmtee` and in
`ladingingest`. `Flush`'s contract already says when a flush is *legal* (no
open frame, retryable on failure); when one is *due* is the same
responsibility, and the store is what holds the count.

- `Open<Store>(ctx, exec, alloc, cfg)` is `New<Store>` plus `EnsureTable`
  then `VerifySchema`, closing the store and returning nil on failure. Under
  `ExternallyProvisioned` it verifies only — the store has no `EnsureTable`
  to call. `New<Store>` stays for a caller that cannot afford the `DESCRIBE`
  at startup.
- It takes an **executor, not a client**. A client-taking `Open` was asked for
  and refused: the generated package would import keelson's `chclient`, and
  ADR-0105 D1 keeps that direction one-way. Building the executor is one line
  on the caller's side, and the executor-taking form also serves
  `chexec.LocalExecutor` and `ipcexec` without a second constructor.
- `<Store>StoreConfig.FlushEvery` and `FlushIfDue(ctx)`: a `Flush` once
  `FlushEvery` rows are buffered, a no-op before that, and always a no-op at
  the zero value — so an undeclared store behaves as before.
- **`Commit` does not flush**, which was the other shape asked for. The
  builder's `Commit()` takes no context and `Flush(ctx)` needs one; flushing
  there would change every store's `Commit` signature or insert under a
  context the caller never saw. With `FlushIfDue` the insert error and its
  retry stay at a call site that has a context, and a caller coordinating two
  stores (`ladingingest`) still decides when both go.
- The count is rows (`Buffered()`), not bytes: the DML builder does not report
  its size. A byte bound is deferred until it does.
- Verified over `clickhouse-local`: five commits under `FlushEvery: 3` leave
  three rows durable and two buffered; `Open` over a table of another shape
  fails with the schema-drift error and hands back no store. All in-tree
  stores regenerated; no in-tree caller was moved onto the helpers in this
  pass.

### 2026-09-22 — the state view gains a scan: `ScanLive<Kind>`, and `ScanOpts.KeyPrefix`

Asked for by ADR-0105's Update of 2026-08-15 (its P3), which gave the state
view a third consumer. `GetLive` answers one key; the live set of many keys
was a Go fold over the ascending `Scan`, written once per consumer.

- **`ScanLive<Kind>(ctx, opts)`**, emitted per component on every store with
  a state view: the newest row of every key, kept when that row carries a
  conforming component and is not a tombstone, ordered by key. It is one
  statement: an inner `ORDER BY <order> DESC LIMIT 1 BY <key>` over the whole
  key range, and the component's Filter in the outer `WHERE`. **The collapse
  runs before the component test** — a tombstone carries no component, so
  testing first would skip it and return the row it superseded. The same
  holds for a newer row carrying only another component.
- `opts.ExtraPredicate` applies to the collapsed rows, for the same reason.
  `opts.Limit` caps the query's rows before the Go-side tombstone test, so
  under a configured tombstone pair whose marker satisfies the Filter, a
  limited scan can yield fewer than `Limit`.
- **`ScanOpts.KeyPrefix`**, honoured by every `Scan<Kind>` and
  `ScanLive<Kind>`: `startsWith(<key>, …)`, a primary-key range read because
  generated tables sort by `(key, order)`. Inside `ScanLive` it narrows the
  inner query, which is safe: it selects whole keys, all of whose rows the
  collapse still sees. A store keyed by `uint64` refuses a non-empty prefix
  with `recordstore.ErrKeyPrefixNumericKey` rather than ignoring it and
  returning every key.
- Verified over `clickhouse-local` and through the HTTP executor against a
  live server. The ordering test was checked for teeth: with the Filter moved
  inside the collapse, deleted and superseded keys came back and it failed.
  All in-tree stores regenerated.

### 2026-09-25 — a downstream project no longer named

Mentions of a downstream repository were replaced with a generic
description. That repository is private, and this one is public. The
decision is unchanged.


### 2026-09-28 — `Ingest<Kind>` fills the envelope from the row

On a store with pass-through envelope columns, the emitted `Ingest<Kind>`
opened every entity with an empty `<Store>Envelope{}`, so a value the DTO
binds to one of those columns — typically `lw:",naturalKey"` — was dropped
and the row carried an empty natural key. The verb now copies each
pass-through column the DTO binds, with a matching Go type, from the row into
the envelope; a column the DTO does not bind (usually `expiresAt`) is still
written zero, and the verb's doc comment says so. `Begin` with a filled
envelope remains the way to set those. ADR-0198's 2026-08-20 note that the
verb drops a DTO's `naturalKey` describes the behaviour before this entry;
its other reason for the walker not using the verb — one key per call —
stands.

### 2026-10-11 — a secondary order: `gen.Roles.Revision`

`Roles` binds one Key and one Order, so a row that must supersede another
*at the same position* had nowhere to go. The run journal wrote a tombstone
at `Order + 1<<40` and had its reads prefer the twin. `Roles.Revision` names
a u32 plain envelope column that no other role binds. It stays a
pass-through field, so a writer sets it through `Begin`'s envelope. When it
is bound, the derived `ORDER BY` is (Key, Order, Revision), and every read
keeps the highest revision of each (Key, Order) in SQL, with `LIMIT 1 BY`:
`Scan<Kind>`, `ScanLive<Kind>`, `Latest`, `Replay` and the cache fetch.
`Scan<Kind>` collapses before the component Filter, as `ScanLive<Kind>`
does, so a superseding row without the component hides the one it
supersedes. `KeyPrefix` and `ExtraPredicate` apply before the collapse and
must select whole positions. Commits invalidate attached cache views instead
of writing through, because the views' version gate is the Order alone and
would see a revision at the same Order as equal. A store that binds no
revision is generated byte-identically. `recordstore/example`'s `rev` store
is the reference.


### 2026-10-11 — ordered, bounded scans: `ScanOpts.OrderBy` and `ScanOpts.Descending`

Every scan sorted by (Order, Key) ascending, so a newest-first list read
the whole table and truncated in Go. `ScanOpts.Descending` reverses the
sort, and `ScanOpts.OrderBy` names the envelope plain column to sort by, as
the TableDesc authors it (empty means the Order role). In both cases the
Key breaks ties in the same direction, and `Limit` applies in the
statement. Each store emits the map of names it accepts. A name outside it
is refused at run time with `recordstore.ErrUnknownOrderColumn` and is never
rendered as SQL. `ScanLive<Kind>` keeps key order unless the options ask for
another. The run journal's `ListRuns` is one bounded `ScanLiveRun`.


### 2026-10-11 — the Key minted from a tagged id stream: `gen.Input.KeyStream`

ADR-0319 gives each referenced runtime table a tagged id stream leased
through one row. A store generated with `gen.Input.KeyStream` takes its
stream as `<Store>StoreConfig.Keys`, an `identifier.IdGeneratorI`, typically
`rowalloc.NewSequence`, and gains `MintKey(ctx)`. The minted key is passed to
`Begin` like any id. The Key must derive to uint64, and a string Key is
refused at generation. `recordstore/example`'s `minted` store is the
reference.

### 2026-10-11 — tuple components: decoded by ReadRow, no Scan verb

`marshallgen.ReadRowSupported` no longer refuses tuple kinds
([ADR-0326](./0326-tuple-elements-carry-parameters-and-tuple-kinds-read-in-readrow.md)
§SD4), so a component with a tuple field — including one whose elements
carry mixed-channel parameters — is decoded in the store's entity read.
The read-back generator still maps one attribute per membership, so such
a component gets no read-back artefacts: no `Scan<Kind>` verb, no entry
in `<Store>ComponentSQL`, and a `Cas` store refuses it. Generation also
refuses a store in which a dynamic tuple claims a section and channel
another component uses. Flat fields on carrier channels stay outside
`ReadRow`, as the Deferred list says.

### 2026-10-13 — tuple components get Scan verbs

The read-back generator renders tuple slots by `ReadRow`'s claim rule
(ADR-0326 §SD5), so a tuple component has a Filter and with it
`Scan<Kind>` and `ScanLive<Kind>`. It has no Projection, so it stays out
of `<Store>ComponentSQL`, and a `Cas` store still refuses it.

### 2026-12-11 — the decode is exported: `Decode<Store>Record`

Every read verb of a generated store ends in one function that turns an
Arrow record into entity bags. It was unexported, so a record that did not
come from an executor's answer — a batch written through `ipcexec`, a
file of a store's rows — could be decoded only by code inside the store's
package.

The generator emits it as `Decode<Store>Record`. It finds columns by name
and asks no executor. It is the decode alone: every row of the record
becomes an entity, and nothing of a Scan verb's Filter, an ORDER BY or
newest-per-key is applied, so a caller that wants the rows of one kind
tests the entity's option. Strings and byte slices of the entities may
share the record's buffers.

The first caller outside a store is the test of
`ladingdump.WriteTree` ([ADR-0198](./0198-fs-snapshot-store.md), update of
the same day), which reads a dump with no store.

### 2026-12-11 — a store's record schema is exported: `<Store>RecordSchema`

A generated store builds its records in one Arrow schema, and its decode
was built against the same one. The schema was reachable only inside the
store's package. The generator emits `<Store>RecordSchema()` returning it.

A server does not answer a store's rows in that schema: a byte-string
column comes back as text and a timestamp with its zone. The decode reads
both. Code that keeps or forwards such records, and wants them as the
store would have built them, uses `recordstore.ConformRecord(rec, want)`:
the columns `want` names, in its order, with a type changed only where
the two name the same bytes. It copies and converts nothing, and does not
check that bytes taken as text are text. It was `chstore`'s, for
`schema load`; `ladingdump` is its second caller
([ADR-0198](./0198-fs-snapshot-store.md), "a dump has one schema").

### 2026-12-20 — a partial component row fails the read

S2 above says a row carrying only some of a kind's fields decodes as
`present` with the missing fields zero-valued, and that only the `Scan`
filter enforces conformance. Neither holds now. `<Kind>ReadRow` returns an
error naming the absent slots when a row carries some of the kind's slots
but lacks a required one, and `(zero, false, nil)` only for a row carrying
none ([ADR-0146](0146-leeway-marshall-component-read-contract.md), update of
the same day). The store's entity decode calls every component's `ReadRow`,
so any read verb meeting such a row ends with that error.

`Scan<Kind>` and `ScanLive<Kind>` select `Filter OR Partial`, the second a
read-back artefact baked as `<table>Scan<Kind>Partial` for components that
can be partial, so the WHERE no longer drops a partial row out of sight.
`<table>Scan<Kind>Filter` and the `<Store>ComponentSQL` artefacts are
unchanged.

## References

- [ADR-0042: Keelson leeway codec SoA generator](0042-keelson-leeway-codec-soa-generator.md)
  — the SoA-primary codec model and the reflection kill-reasons.
- [ADR-0066: leeway DQL ClickHouse read-back generator](0066-leeway-dql-clickhouse-readback-generator.md)
  — the Presence/Projection/Validator/Filter artefacts behind `Scan`.
- [ADR-0070: leeway entity assembly](0070-leeway-entity-assembly.md) —
  many-DTOs-per-entity composition; SD6 generates its reflective
  `RowComposer` pattern.
- [ADR-0074: leeway marshall package layout](0074-leeway-marshall-package-layout.md)
  — the tiering this store consumes without disturbing.
- [ADR-0075: leeway typed component views](0075-leeway-typed-component-views.md)
  — components, archetypes and the flat-DTO limit.
- [ADR-0146: leeway marshall — the component read contract](0146-leeway-marshall-component-read-contract.md)
  — the component-model overlap rules (D5/D6) SD6's store-local
  disjointness precondition is scoped against, and the uniform read arity
  (D4) the `ReadRow` tails follow.
- [ADR-0079: pushout production storage, codec, exchange](0079-pushout-production-storage-codec-exchange.md)
  — `repo.StorageI` and the conformance suite gating slice S3.
- [ADR-0089: row-DML serialization vs ClickHouse-native ingestion](0089-rowdml-serialization-clickhouse-native-ingestion.md)
  — the SoA pivot and Arrow-IPC ingest this store persists through.
- [ADR-0102: leeway ClickHouse table-clause seam](0102-leeway-clickhouse-table-clause-seam.md)
  — the composed `CREATE TABLE` SD6 emits; `DDLTail` demoted to a raw suffix.
- [ADR-0010: leeway CBOR RPC codec](0010-leeway-cbor-rpc-codec.md) —
  deferred; adjacent territory, untouched.
- [`public/caching`](../../public/caching) — the read-through cache;
  [`public/algebraicarch/pushout/repo/storage.go`](../../public/algebraicarch/pushout/repo/storage.go)
  — the storage seam;
  [`public/semistructured/leeway/anchor/ecsdemo`](../../public/semistructured/leeway/anchor/ecsdemo)
  — the composition pattern this store generalizes.
