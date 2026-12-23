---
type: adr
status: accepted
date: 2026-06-27
reviewed-by: "p@stergiotis"
reviewed-date: 2026-06-27
---

# ADR-0097: `play` as a reactive query-graph — panels as observers over a nanopass-split dataflow DAG

## Context

`play` is a graphical ClickHouse SQL playground: a `DockArea` of tabs over one
query result, pulled back as Arrow (ADR-0094 wires the in-process keelson
`/query` endpoint). The window's tabs are the thing this ADR calls **panels**.
There is no `Panel` concept in the code — only hand-written `render*Tab`
methods with mismatched signatures threaded ad-hoc from `Render()`:

```
renderEditorTab()                              // input
renderPreviewTab()  renderHistoryTab()         // input/derived
renderTableTab(rec, schema, numRows, err)      // result consumer
renderProjectionTab(rec, err)                  // result consumer
renderTimelineTab(rec, schema, executed, err)  // result consumer
renderDetailTab(rec, schema, row)              // result consumer + selection
mapDriver.Render()                             // self-driven, own query lane
```

Four structural facts describe the *de facto* panel concept today, and each is a
rigor gap this ADR closes:

1. **One shared result.** `QueryStore` (`play_store.go`) is single-flight: one
   `Snapshot()` per frame fans out to every consumer. Table/Projection/Timeline/
   Detail are pure views over it.
2. **Panel-local lanes are the unowned escape hatch.** Timeline-bands
   (`play_timeline_bands.go`) and the ADR-0096 Map each run their *own* async
   query — deliberately **not** `QueryStore`, because the shared store would feed
   them garbage and flood history. This split is a convention, not a concept.
   ADR-0096 spends most of its length working *around* the single-flight model
   (SD1, SD2, SD9) rather than against a model that admits it.
3. **Selection is a raw shared `int64`.** `inst.selectedRow` is written by Table,
   Timeline (`*selectedRow = …`), and Projection; read by Detail. No typed cursor.
4. **Capability negotiation exists in exactly one place.** Timeline's `Mode +
   Reject`-reason pattern (`play_timeline.go`) — declare the column shape you
   accept; if the result does not fit, surface *why* as an empty-state — is the
   one rigorous contract. Detail auto-detects leeway-vs-ad-hoc; Map needs reserved
   `vp_*` params. Each reinvents the negotiation.

ADR-0096 also surfaced a powerful latent idea: **reserved params** (`vp_*`) are
how an interactive panel *drives* a query — pan/zoom become typed param mutations
on a panel-local lane. That is the seed of a general interaction model, but it is
never generalized beyond the one map panel.

We want to strengthen "panel" into a rigorous concept: a precise notion of what a
panel consumes, how it declares fitness to render, and how interaction re-drives
data — and to do so in a way that *explains* facts 1–4 as instances of one model
rather than special cases. The decided direction (design dialogue, 2026-06-27) is
a **reactive query-graph**: the editor program splits into multiple independent
query nodes, each node compiled by a nanopass pipeline, with parameter mutations
propagating through the graph and re-issuing dependent nodes. Scope is **`play`-
local** (no extracted package). A survey of classical reactive-DAG prior art
preceded the decision and supplies the vocabulary below.

## Design space (QOC)

**Question.** Where does a `play` panel's data come from, and how does
interaction re-drive it?

**Options.**

- **O1 — One shared result; panels are views.** Status quo: a single
  single-flight result; interactive own-query panels stay narrow, sanctioned
  exceptions (today's Map/bands).
- **O2 — Named data sources.** Generalize the shared-result-vs-lane split into
  named sources; a panel binds a source by name; panel-local queries become
  first-class. No reactive propagation.
- **O3 — Params/selection reactive spine, single result.** Interaction mutates
  typed signals that re-drive *the* query; generalizes ADR-0096's reserved params
  but keeps one result set.
- **O4 — Reactive query-graph (chosen).** The editor program is split by a
  nanopass pass into a DAG of independent query nodes; params are signals;
  panels are demand-driven observers; re-evaluation is incremental (minimal +
  early-cutoff) and glitch-free. Subsumes O1–O3 as special cases.

**Criteria.**

- **C1 — Resolves the single-flight tension** that ADR-0096 fights.
- **C2 — Formal semantics** — glitch-freedom, minimality, early cutoff, demand
  are nameable laws, not per-panel habits.
- **C3 — Reuse of existing seams** (`QueryStore`, param-injection, nanopass,
  `contentVersion`, the Timeline contract).
- **C4 — Authoring cost / new surface** in `play` (lower is better).
- **C5 — Cost discipline** — queries that nothing observes do not run.
- **C6 — Forward path** — linked brushing, live tailing, more panels.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | −− | +  | −  | ++ |
| C2 | −  | +  | +  | ++ |
| C3 | ++ | +  | +  | +  |
| C4 | ++ | +  | +  | −  |
| C5 | +  | +  | −  | ++ |
| C6 | −− | +  | +  | ++ |

O4 is the most capable and the only option that makes the semantics a set of
laws (C2) and lets a query that nothing observes simply not run (C5). Its one
real cost is C4 — a multi-node program is more machinery than one buffer. The
**nanopass auto-split** decision (SD3) is precisely what bounds that cost:
ordinary single-statement SQL stays a single node and behaves exactly as today,
so the new surface is opt-in, paid only when a query actually splits.

## Decision

We will model `play`'s body as a **reactive query-graph**: a small demand-driven,
memoized, glitch-free dataflow runtime, with **ClickHouse as the compute engine**
and **nanopass as the per-node compiler**. Every term is borrowed from prior art
and is load-bearing:

- A **node** is a query: `node SQL → nanopass pipeline → param substitution →
  execute → Arrow result`. The pipeline is a pure function of its inputs, so a
  node is a memoizable cell (Salsa/Adapton *query*).
- A **signal** is an **unbound, typed parameter** — an `{name:Type}` slot with no
  `SET param_*` binding (`env`'s *unresolved* param). A node's signals are exactly
  its unbound params; a *bound* param is a constant. Params **unify by name**
  across nodes, so a shared name is a global variable (the Grafana model). The one
  axis of variation is who writes a signal's value: a typed **widget** (human
  input) or a **panel** via `Emit` (selection, viewport, brush). Signals are graph
  inputs (Reactive Vega *signals*; Observable `viewof`). See SD8.
- A **panel is an observer bound to exactly one node** (SD7 fixes this
  denotation). A visible panel *demands* its node; a hidden panel demands
  nothing, so its query never runs (Adapton *observer*). This is the principled
  form of today's ad-hoc panel-local lanes.
- The **propagation law** (SD4): a signal change dirties dependents transitively;
  they re-clean **on demand**, in topological/height order (**glitch-free**); a
  node re-executes only if a dependency changed (**minimality**); and if a
  re-run yields an unchanged result, dependents do **not** re-run (**early
  cutoff** — `play`'s existing `contentVersion` promoted to a graph law).
- The **graph is derived by static analysis** that nanopass already provides
  (SD3): CTE/table references give data edges, unresolved param slots give signal
  edges. No new authoring surface for the common case.
- Every panel implements a **typed accept/reject contract** (SD6): given the
  bound node's schema and the signal environment, return a claim or a
  human-facing reject reason — Timeline's `Mode/Reject` generalized to all panels.

This subsumes the single-flight constraint ADR-0096 fights: the Map is just a
node whose viewport signal is published by its own observer; the shared result
is the `main` node; panel-local lanes are ordinary sibling nodes.

### The interface (the contract to ratify)

The rigorous shape, `play`-local. Names follow house conventions (`I`-suffixed
interfaces, `E`-suffixed enums, receiver `inst`):

<!-- boxer:lint disable=DL013 reason="a design sketch; the environment package is dsl/grammarenv since 2026-11-20 (ADR-0394)" -->
```go
// A node in the query-graph: compiled SQL + the signals it reads.
type NodeID string

type Node struct {
    ID       NodeID
    BaseSQL  string         // the slice of editor text this node owns
    Pipeline nanopass.Pass  // the per-node compiler (canonicalize, qualify, FORMAT ArrowStream, …)
    DependsOn []NodeID      // data edges (CTE/named-result references)
    Reads     []SignalID    // signal edges (unresolved param slots)
}

// A signal IS an unbound param; its id is the param name (SD8). Same name across
// nodes ⇒ one shared input. Mutations bump the graph revision.
type SignalID = string // a param name; unifies signals across nodes by name
type SignalEnvI interface {
    Get(id SignalID) (env.Param, bool) // the unbound (unresolved) params + current values
    Revision() uint64                  // monotone; identifies a consistent generation (SD4)
}
type SignalEmitterI interface {
    // A panel writes a param's value (selection, viewport, brush) — the same
    // param a widget would otherwise bind. Nodes referencing it depend on it.
    Emit(id SignalID, value any)
}

// A panel is an observer bound to exactly one node.
type PanelI interface {
    ID() PanelID
    BoundNode() NodeID

    // Capability negotiation (SD6): can this panel render the node's output?
    // A non-empty claim means yes; otherwise reason is the empty-state text
    // (the Timeline Reject idiom). Pure — no side effects, no rendering.
    Accept(schema *arrow.Schema, sig SignalEnvI) (claim PanelClaim, reason string)

    // Render the node's result. Called only when Accept returned a claim, and
    // only while the panel is visible (demand). May publish signal mutations
    // back into the graph via emit — the viewof producer/consumer duality.
    Render(rec arrow.RecordBatch, claim PanelClaim, emit SignalEmitterI)
}
```

`PanelClaim` is the panel's interpretation of the columns — Timeline's `Mode` +
slot bindings, Detail's leeway-vs-ad-hoc choice, Map's framebuffer mapping —
computed once in `Accept` and consumed in `Render`, mirroring today's Timeline
`classify → render` split.

### Subsidiary design decisions

- **SD1 — node-level incrementality, not operator IVM.** The runtime decides
  *which queries to (re)issue*, memoizes whole result sets, and applies early
  cutoff; ClickHouse does all compute. Operator-level incremental view
  maintenance (DBSP/Materialize: a param delta yields a result delta) is
  explicitly **out** — we do not own ClickHouse's execution and talk to it over
  HTTP. IVM is the forward-path reference (a future engine boundary), not this
  cut. This boundary is what keeps `play` a playground, not a stream processor.

- **SD2 — demand-driven (pull), not eager (push).** A node runs only when a
  visible panel observes it (or a transitive dependency of one does). Switching
  to a hidden tab triggers its node's first run; this is the correct, principled
  version of the lazy panel-local lanes that exist today. Rationale: ClickHouse
  queries cost real time and engine resources — never spend one on a result
  nothing is showing. The Adapton inner/observer separation is the model. Hex took
  the opposite default — eager push downstream plus an aggressive query cache
  (same query within ~60 min returns cached) — trading "always pre-warmed" for
  computing cones the user may never look at; its background-refresh-on-app-open is
  the hybrid. We keep demand-driven (first look at a tab pays its latency once,
  nothing unseen runs) and get the cache for free as early-cutoff memoization (SD4).

- **SD3 — the graph is recovered from SQL by nanopass static analysis.**
  The user writes ordinary SQL. Splitting is two levels, both leaning on existing
  machinery:
  1. **Statement split** — a quote/comment-aware split on top-level `;` (the one
     new primitive; it mirrors the existing quote-aware discard-marker scan).
     Each statement is a candidate node.
  2. **CTE lift** — `BuildScopes` exposes each statement's `CTEDef`s (with `Name`
     and body `Scopes`); a CTE *reference* surfaces as `TableSource.IsCTE`. A
     top-level CTE may be promoted to its own node; the reference becomes a data
     edge. `env.Extract` already harvests `{name:Type}` slots and the `SET
     param_*` prelude into `env.Params`, so a node's **signal edges are its
     unresolved params** for free. `analysis.ExtractTables` corroborates
     cross-node references.

  Consequence: a single ordinary statement with no promotable CTEs is exactly one
  node — today's behaviour, unchanged. Splitting is opt-in and emergent, never
  imposed. The splitter is an *analysis* over the CST (it emits the node/edge
  structure), distinct from the per-node *compile* pipeline.

- **SD4 — glitch-freedom via revisions; minimality + early cutoff.** Each signal
  mutation bumps a monotone **revision** (Salsa's "revision"; Vega's consistent
  propagation). A node's cached result records the revision it was computed at and
  a content hash of its compiled SQL + bound signal values. On demand, the runtime
  re-cleans the dependency cone in topological/height order; a node re-executes
  only if a dependency's content hash changed (**minimality**), and a re-run whose
  result hash is unchanged does **not** dirty its dependents (**early cutoff**). A
  panel renders only a result whose whole dependency cone is consistent at one
  revision — no diamond glitch (Build Systems à la Carte: a *suspending* scheduler
  + a *verifying-trace* rebuilder).

- **SD5 — async via a suspending scheduler with supersession.** Nodes are async
  (HTTP to ClickHouse), so the scheduler suspends a node until its dependencies'
  results land (Observable's promise-aware runtime). A new inbound signal value
  while a node is in flight **supersedes** the running query: panel-owned context
  cancel + a stable `query_id` with `replace_running_query=1`, retaining the
  last-good result until the new one arrives. This is ADR-0096 SD9 generalized
  from the one map panel to every node.

- **SD6 — typed accept/reject for every panel.** `Accept(schema, sig) → (claim,
  reason)` generalizes Timeline's `Mode/Reject`: a non-empty claim renders; a
  reason becomes the uniform, self-documenting empty-state. Detail's leeway-vs-
  ad-hoc detection and Map's framebuffer-shape check become two `Accept`
  implementations rather than two bespoke idioms. `Accept` is pure and cheap so
  it can run every frame before render.

- **SD7 — "panel" denotes an observer bound to a node.** Editor, Preview,
  History, and Snippets are **not** panels — they are *graph chrome* (authoring
  and inspection surfaces) with their own role, outside `PanelI`. This narrows
  the concept to exactly "a typed view over one node," which is the rigor the
  request asks for: the dock's tab inventory splits cleanly into observers
  (panels) and chrome.

- **SD8 — signals are unbound params; one namespace, shared by name.** A signal is
  an `{name:Type}` slot with no `SET` binding (`env`'s unresolved param); a bound
  param is a constant, not an input. There is **no separate "ambient context"** and
  **no human-vs-panel namespace split** — Kibana's unified-search context and
  Grafana's dashboard variables both reduce to this one rule. The only variation is
  who writes the value: a typed **widget** or a **panel** via `Emit`.
  `inst.selectedRow` becomes a `selection` param; ADR-0096's reserved `vp_*` are
  just *panel-written* params; a dashboard time range is an unbound
  `{t_min:DateTime}` / `{t_max:DateTime}` referenced wherever the author means it
  (no column-guessing auto-injection into arbitrary SQL — the `%context%` magic
  Kibana users keep filing issues about). **Sharing is by name** (global-by-name):
  two nodes referencing the same name share one input; distinct names are distinct
  inputs. Author-chosen names make collisions controllable (the Grafana default);
  node-local scoping of a name is descoped (SD12).

- **SD9 — acyclicity is enforced; cycles are a reject.** The recovered graph must
  be a DAG. A reference cycle across nodes is rejected at split time and surfaced
  the same way a panel reject is (an empty-state on the affected panels), never a
  silent hang. ClickHouse recursive CTEs stay *inside* a single node and are not
  a graph cycle.

- **SD10 — node identity is stable across edits.** A node's identity is its name
  (CTE name / statement index-or-label) plus the content hash of its compiled SQL
  and bound signal values. Editing node B leaves node A's hash unchanged, so A's
  cached Arrow result is reused (minimality across edits — the verifying-trace
  property). This is what makes the multi-node editor cheap to iterate in.

- **SD11 — per-node state replaces the single query FSM.** Each node carries
  Idle/Loading/Ready/Failed (`play_querystate.go` generalized per node); the
  status bar aggregates. History becomes per-node (or main-node only), resolving
  the "panel-local lanes flood history" problem (ADR-0096 SD2) by construction.

- **SD12 — descope (deferred with triggers).** Operator-level IVM (SD1); explicit
  multi-cell authoring (a user-named-node surface — the auto-split path is the
  decided one, explicit authoring lands only if implicit graphs prove
  surprising); live tailing via generator nodes (Observable's generator idiom maps
  to streaming results); cross-panel brushing beyond a shared selection signal;
  node-local param scoping (the relief valve for SD8's global-by-name default).
  Each lands additively when a real need appears; none is foreclosed.

- **SD13 — fusion vs materialization: the node↔CTE isomorphism (the Hex lesson).**
  Splitting one buffer into nodes (SD3) and folding nodes back into one CTE query
  are inverse transforms over the same equivalence — Hex's "chained SQL" runs it in
  the *execution* direction, combining same-connection SQL cells into CTEs pushed
  down to the warehouse. So a node graph is **not** one round-trip per node. A
  demanded node is compiled by **fusing** its unobserved, same-engine ancestors into
  a single pushed-down CTE query; a node is **materialized** (executed standalone,
  its Arrow result memoized per SD1/SD10) only at a boundary: it is observed by a
  panel, it is a shared dependency of ≥2 downstream nodes (materialize once, reuse),
  it crosses an engine/source boundary (a different connection, a `url()` /
  introspection source, a dataframe), or it is explicitly pinned. Fusion is itself a
  nanopass transform (the splitter's inverse), so the graph has two compile
  directions — *split* for authoring/observation, *fuse* for execution. Early cutoff
  and minimality (SD4) apply at materialization points; a fused intermediate has no
  separate result to cut on, so the **materialization policy is the choice of where
  observation/caching granularity is worth a round-trip**. Same-engine is the gate
  (Hex's "same data connection" caveat); cross-source nodes always materialize.

## Alternatives

- **O1 — one shared result, views only.** Rejected: it *is* the status quo whose
  rigor gaps (single-flight tension, unowned lanes, raw selection, one-off
  contracts) prompted this ADR. Kept as the behaviour of the degenerate
  single-node graph.
- **O2 — named sources, no reactivity.** Rejected as the spine: it names the
  sources but leaves interaction and re-issue informal — it answers "where" but
  not "how does pan/zoom re-drive it." Its naming survives inside O4 (a node *is*
  a named source).
- **O3 — reactive single result.** Rejected: re-driving one shared result on
  every interaction reintroduces exactly the garbage-to-other-panels and
  history-flood problems the panel-local lanes were invented to avoid (C5/C1).
  O4 keeps the reactive spine but gives each consumer its own node.
- **Operator-level IVM (DBSP / differential dataflow).** Rejected for this cut
  (SD1): we do not own the engine; full incrementalization of arbitrary
  ClickHouse SQL over HTTP is out of scope. The forward-path reference, not a
  foreclosed option.
- **Eager/push propagation.** Rejected (SD2): simpler to reason about, but it runs
  hidden panels' queries — the wrong default when each query costs real engine
  time. Demand-driven is the cost-correct choice.
- **Explicit multi-cell authoring (dbt-style `ref`, Observable cells).** Not the
  first cut (SD3, SD12): the auto-split path keeps ordinary SQL working as one
  node and adds no surface. Explicit naming is the escape hatch if implicit graphs
  prove hard to read.
- **Kibana's model — per-panel `expressions` pipelines + one global unified-search
  context, RxJS push.** Studied as the mature, at-scale comparison; rejected as the
  *linkage* model. Panels share no node and link only through a single global bus
  (filters + query + time), so a scoped "panel X drives only panel Y" needs a
  drilldown hack, and its eager push needs a manual "Apply changes" gate to be
  affordable — the tell that demand-driven + early cutoff (SD2/SD4) is the
  cost-correct default. *Borrowed, not rejected:* the pure-serializable-pipeline-
  per-node unit (independent validation of the node model + memoization), **one
  data currency** (Arrow only — their `datatable`/`kibana_datatable`/`lens_multitable`
  fork is the warning), and **uniform emission** (their brush sometimes not
  emitting a select-range event is the cautionary tale SD6/SD8 avoid by
  construction). Their decoupled UI-Actions trigger/action registry is exactly the
  deferred drilldown story (SD12); its context-menu disambiguation tax is why it is
  deferred, not adopted.
- **Apache Superset cross-filtering — scoped linking via injected filters + a
  scoping subsystem.** The closest prior art to scoped panel-to-panel linking, and
  it *confirms scope is essential* (Superset added cross-filter scoping precisely
  because filtering all compatible charts is too blunt). But its linkage is
  **injected by column/dataset matching**, not referenced: a click filters every
  *compatible* chart (same dimension + dataset), so it needs a whole scoping
  subsystem to rein that in — a tree-UI to pick charts, global+per-chart overrides,
  tab scoping, dataset-compatibility guards — plus per-chart-type emit support
  (Calendar Heatmap silently doesn't emit; the Kibana brush problem again). In our
  model **scope *is* the reference graph** (a node reacts to a param iff it
  references it), so none of that subsystem exists; a cross-filter is sugar for
  adding a param reference (SD6 opt-in binding over the existing injection seam),
  not a broadcast that must then be scoped down.

## Consequences

### Positive

- **Facts 1–4 become one model.** Shared result = the `main` node; panel-local
  lanes = sibling nodes; selection = a signal; the Timeline contract = the panel
  contract. ADR-0096's machinery (reserved params, panel-local lane,
  supersession, `contentVersion`) is re-read as the general case, not a special
  one.
- **The semantics are laws, not habits** — glitch-freedom, minimality, early
  cutoff, demand, acyclicity each have a name and a place to test.
- **Cost discipline by construction** (SD2): a query nothing observes never runs.
- **Kibana bolts on as features what fall out here as instances of one primitive** —
  chained controls (a node edge), scoped panel-to-panel linking (a signal edge),
  and per-field reactive state (per-node state) are not three subsystems, and the
  "global context" is just unbound params shared by name (SD8), not a fourth.
- **Validated by Hex shipping the same model** — reactive DAG, dependencies inferred
  from references, input parameters that trigger only their downstream cone, and
  parallel independent branches. The node↔CTE isomorphism (SD13) is the same one
  Hex's "chained SQL" exploits in reverse, so the split/fuse correspondence is
  production-proven, not speculative.
- **No new authoring surface for the common case** (SD3): one ordinary statement
  is one node; splitting is opt-in and emergent.
- **Leans on existing seams**: nanopass (`BuildScopes`, `CTEDef`,
  `TableSource.IsCTE`, `env.Params`, `analysis.ExtractTables`), the param-
  injection lane, the `contentVersion` texture cache, the Timeline classify/render
  split.

### Negative

- **A reactive runtime is real machinery** — a scheduler, a dirty/clean pass, a
  revision counter, per-node memo + supersession. More than one `QueryStore`.
- **Implicit graphs can surprise** — a user may not expect their CTE to become an
  independently-cached node. The split must be inspectable, and explicit authoring
  (SD12) is the relief valve. Hex ships exactly this mitigation as a first-class
  **Graph view** and a per-cell **View compiled** — both validated and well-liked;
  treat them as required chrome (a node Graph view + a per-node "view the fused,
  param-substituted SQL", generalizing today's Preview tab), not optional polish.
- **The split adds an analysis hop** before execution; for a single trivial query
  it is pure overhead (bounded — one parse, no rewrite).
- **Acyclicity and identity are new invariants to get right** (SD9/SD10); a wrong
  identity hash silently serves stale results.

### Neutral

- The per-node compile pipeline is an ordinary nanopass `Sequence`
  (canonicalize, qualify, `SetFormat(ArrowStream)`, param injection) — no new
  pass framework, one new quote-aware statement splitter.
- The interface is `play`-local (decided scope); nothing is exported. If a second
  app later wants panels, extraction is a future ADR, not this one.

### Derived practices

- **A panel is an observer bound to one node** implementing `Accept/Render` — the
  shape every new panel follows; the Map and Timeline become two instances.
- **Unbound params are the one input channel** — human widgets and panel `Emit`
  write the *same* named params; interaction is a typed param write on the graph,
  never a bespoke per-panel lane nor a separate "global context" layer.
- **Fix the split at the splitter, fix canonicalization at the canonicalize
  pass** — the nanopass discipline (ADR-0002) extends to the new analysis.
- **Ship the graph as inspectable chrome** — a node Graph view plus a per-node
  "view compiled" (the fused, param-substituted SQL) are required, not optional;
  Hex's Graph view and View-compiled are the proof and the template.
- **Scope is the reference graph — don't build a scoping subsystem.** Superset's
  cross-filter scoping UI and dataset-compatibility guards are the symptom of
  filters injected by column-matching; because our nodes *reference* params, the
  scope is the graph itself, and a "cross-filter" is just an opt-in param reference,
  never a broadcast-then-scope mechanism.

## Status

Accepted — 2026-06-27 (reviewed-by: p@stergiotis). The two ratification gates are
ratified as the spec: (a) the `PanelI`/`Node`/`SignalEnvI` interface shape above and
(b) the split contract (statement split + CTE-lift, the data/signal edge
derivation). Implementation proceeds in slices, each buildable on its own:

- **Slice 1 (in progress) — the single-node runtime + contract.** Model today's
  behaviour as one `main` node with the `Accept/Render` contract and a
  demand-driven, memoized, revision-based runtime, proving the laws (minimality,
  early cutoff, demand) on a mock executor — *without* splitting or touching the
  live render path. Landed as `apps/play/play_graph.go` (+ `play_graph_test.go`).
- **Slice 2 — panel conversion + async.** Convert the `main`-result panels
  (Table/Projection/Timeline/Detail) to `PanelI` observers; wire the suspending
  async lane + supersession (SD5) and the per-frame demand set into `Render()`.
- **Slice 3 — splitting + fusion.** Enable CTE-lift + the statement splitter so a
  second node appears, fusion/materialization (SD13), and re-express the ADR-0096
  Map as a node whose viewport signal it emits — retiring the bespoke panel-local
  lane.

Descoped items (SD12) carry explicit triggers.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-08-14 — slice 6a gains a fifth zone, below the body

The tab registry's zones (D3/D4) were the four the editing layout needs: the
body leaf, the editor above it, the tools leaf beside the editor, and a side
leaf right of the body. They describe play, and until now play was the only
consumer — an embedder could remove tabs but not place them.

**`TabZoneBottom` is a leaf split below the body**, and `TabRegistry.SetZone`
moves a registered tab into it without restating the tab's own spec. Nothing
registers there by default, so play's layout is unchanged; the zone exists for a
document that says where its panes go
([ADR-0132](./0132-sqlapplet-sql-defined-applets.md) Update 2026-08-14), and the
shape it buys — a picture, its detail beside it, the rows underneath — is one
the four zones could not express at all.

Two details are load-bearing. The split is taken **before** the side split, so
it spans the body's full width and the side split narrows only what remains
above it; the reverse order files the bottom pane beside the side pane instead
of under both. And the progress strip's gate moves from "the body zone" to "a
full-width zone": the reason the side zone is withheld from it is that Detail is
~250 pt wide and the strip's numbers clip, which is a fact about width rather
than about which leaf a pane sits in.

### 2026-08-05 — the status bar says what a run read; play's numbers get one vocabulary

The Map's landed-run readout (next entry) made an omission in the main status
bar legible. It reported `500 rows · 7ms · 39.9 KB read · 4s ago` — what came
back, how long, how many bytes — but never how many *rows* the server read.
Bytes alone say how much came off disk, not how much work that was, and the
rate the two imply is what separates a query that was slow because it read a
lot from one that was starved. Both now ride the `queryStateRows` case, in the
spelling `formatRowRate` gives the panels, so a run reads the same wherever it
is shown: `500 rows · 7ms · read 1,000 rows / 40 KiB · 150.6 k rows/s · 4s ago`
— and that this `LIMIT 500` read a thousand rows is exactly the kind of fact
the old line hid. The clause is dropped rather than printed as zeros on an
endpoint that reports no summary. The line is FSM-keyed and shared with the
Diagnostics "Last run" section, which gains the same.

`humanBytes` is retired for `humanize.IBytes`. It divided by 1024 and labelled
the result `KB`, so every byte figure play printed named a unit it was not —
the "39.9 KB" above is 39.9 KiB. So every byte figure in play shifts label
(progress line, pane strip, status bar, runs history, diagnostics), and values
at ten units or more lose a decimal to humanize's rounding. A visible change to
numbers people may recognise, taken over continuing to misname them.

**And the counts follow.** `humanCount` — play's hand-rolled
"1.5K / 2.5M / 3.5B / 1.5T" — is retired for go-humanize as well, which leaves
**one vocabulary with two registers**, and a rule that picks between them by how
the number is read:

- read **while it moves** → an SI magnitude (`countAtAGlance`), because at a tick
  every 250 ms the digits past the first are noise: the live progress line, the
  top-bar brief, the pane strip;
- read **after the fact** → exact, comma-grouped digits (`humanize.Comma`),
  because there the digits are the point: the status bar's landed line, the panel
  stats readout, the run and pin details, and the panels' dropped-row notes,
  which were raw `%d` and are not bounded.

Rates are always the glance register — nobody reads the units digit of a rate —
and `formatRate` is the single spelling, shared by the live formatters and the
landed readouts. SI rather than the "3.5B rows" a data person might say: the same
lines carry SI rates and IEC bytes, so B-for-billion was the odd spelling out,
and G is 10⁹ in every locale, which B is not. In flight a run now reads
`693.6 M / 5 G rows · 192 M rows/s · ETA 22s`.

`Summary.String()` keeps raw digits: it is a Stringer for logs, where a count is
grepped and parsed rather than read.

**Completed across play, 2026-08-05.** The first pass reached the status bar and
the panels' dropped-row notes; a survey of the remaining 112 `%d` sites found the
same unbounded counts in panel status lines, refusals and list labels. The
sweeping question — *which* of 112 — is settled by one mechanical test: **group a
count only when it can exceed four digits**, because below 10,000 a comma adds
nothing. That resolves against the caps the code already declares (kanban 2000,
sankey 300/1500, flow 160, network 400/1000, dist 32 → plain; hier 20000,
projection 10000 → grouped), and it leaves alone, by construction:

- numbers that are not display at all — hash/cache-key builders, `LIMIT %d` in
  generated SQL, `Summary.String()`;
- config and code constants — depths, stages, palette length, pass counts,
  DockIDs, HTTP status codes, type widths;
- indices into a fixed structure — parse `line %d:%d`, a column index in an
  internal error;
- the result grid's per-row gutter label, which is a coordinate rather than a
  magnitude, in a per-row render path.

Bytes found in the sweep took `IBytes` with them: the rich-detail inline limit
read `1048576 bytes is over the 1048576-byte inline limit` and now reads
`1.0 MiB is over the 1.0 MiB inline limit`.

### 2026-08-05 — a lane-owning panel can show and cancel its own run: `nodeLane.abort`

The Map (ADR-0096, on the param seam since slice 5c) runs its raster query on
its own `nodeLane`, and had no in-flight surface at all: the query ran, and
could only be waited out. Neither existing display site reaches it. The
pane-progress strip is gated on `spec.Panel != nil && Zone == TabZoneBody` and
the Map registers a nil `PanelI`; the top-bar bar and Cancel are wired to the
`main`/observed-intermediate lane. The ticks were already there — `clientExecutor`
is progress-aware and the lane's generation-guarded sink has fed
`nodeLane.progressView` since ADR-0115 plane A — with nothing reading them.

Two pieces, both small.

**The estimator is per observed lane, not per app.** `progressTracker` folds
ticks into a damped ETA and is re-anchored per run; a panel watching a different
lane needs its own, folded once per frame before its controls render. The Map
keeps one. `renderLaneProgress` is the shared drawing — spinner, Cancel, bar,
numbers — and is written against any lane-owning panel, but only the Map adopts
it here; the sankey, network, kanban, docs and bands lanes are unchanged.

**It rides an existing control row, and that is not cosmetic.** Drawn as a row
of its own it worked, briefly, and then re-entered through the layout: the map
fills what the controls leave, so a row that appears with the run shrinks the
map, which changes `vp_h`, which re-keys the demand. The first fetch superseded
itself a debounce after starting, and hiding the row on Cancel started a fresh
run — a Cancel undone by its own disappearance. Beside a control that is always
there the row height is pinned and nothing moves. The general form: a panel that
sizes its query off its own viewport cannot afford chrome that comes and goes
with the query.

**A cancel is not a force.** `nodeLane.forget` supersedes the in-flight run
*and* clears `wantKey`, which is precisely the re-arm — the next demand
re-executes. That is wrong for a Cancel: the Map re-demands the same (SQL,
params) pair every frame while the camera is still, so a Cancel spelled as a
forget would restart the query on the following frame and read as a no-op.
`abort` therefore supersedes the run but leaves `wantKey` naming the pair the
lane was converging on, so the demands that follow find it already converged and
start nothing. The memo is untouched, so the last-good raster keeps drawing: a
cancel stops the fetch, not the map. A pan changes the key and runs; Refresh
still forces through `forget`.

The panel's status line lost its `loading` case to the row (drawn under the same
gate, it would only repeat what the bar says) and gained a "fetch cancelled"
notice that survives until a run starts — silence after a click reads as the
button having missed.

**Between fetches the same slot carries what the last one cost**: rows read,
rows returned, the throughput those imply, and the wall clock
(`337,130 rows read · 349,184 returned · 158.6 k rows/s · 2.124s`). One slot,
one story — the counters that climb during a run settle into its accounting
rather than vanishing with it, and the panel stops being the only place in play
where a query's cost is invisible after the fact. `returned` is the record's own
row count rather than the summary's `ResultRows`: it is what the panel received,
so it holds on an endpoint that reports no summary and cannot disagree with what
is drawn. The clock is the lane's rather than the server's `ElapsedNs` — what
the person waited, and what play's status bar already reports — so the
throughput is end-to-end. Counts are exact (a statistics readout is where the
digits are the point); only the rate is abbreviated. Formatting is
`dustin/go-humanize`, already a direct dependency.

### 2026-08-01 — SQL tools leave the result strip (design): the zone becomes a kind, and the focus knobs stop being body-only

Eighteen built-in tabs, thirteen of them in the body leaf, and five of the
thirteen never touch a row. Passes, Diagnostics, Flow, Graph and Snippets read
the buffer, the caret, the split or the pass registry, and are read *while
editing* rather than while looking at a result. They are in the result strip for
no reason beyond D4's default: a tab that does not name a zone lands in the
body.

**Decision — zone by input, not by subject.** The registry already draws the
line 6a made structural (SD7): a result panel carries a `PanelI` and is fed the
query result over a channel; chrome registers `Panel: nil` and reads something
else. This Update names the dominant case in that second half and gives it a
home. A **tool pane** is chrome whose input is the buffer, or what is derived
from it — the caret, the split, the pre-execute pipeline. Its place is beside
the editor, in the leaf Docs and Preview already share, not in the strip a
person scans to choose how to look at rows.

Applying that criterion to the current set:

- **Flow and Passes move.** Flow resolves its feed from the last Run's split or
  from the statement under the caret; in caret mode it follows the cursor, the
  same input as Docs, and ADR-0153 already describes it as a tool pane like
  Docs. Passes keys its trace on the buffer Run would ship and on the passreg
  catalog. Neither reads a row in any mode.
- **Diagnostics moves, with one section arguing the other way.** Six of its
  seven sections are buffer-fed — statement, pre-execute rewrites, column
  resolution, security context, split, signal emits — and only the last-run
  section takes the frame's result stats. It is also the pane Preview and Graph
  point *at* when they decline to own an error's prose, and a cross-reference
  between two leaves is worse than one within a leaf. Moving it whole is
  preferred over splitting the last-run section out: a run error is read while
  fixing the SQL that caused it.
- **Snippets moves**, on the weakest of the four arguments: it is an editor
  tool, its input is the help corpus and its output is the buffer. Its own
  standing justification for the body zone — that the editor must stay visible
  for a caret splice to land — does not pin it, because the tools leaf is a
  *sibling* of the editor leaf rather than the same one, and the delivery ops
  raise the editor leaf, so Snippets cannot hide itself with its own click.
- **Graph stays**, against its classification. Its input is the split and the
  signal store, so by the criterion above it is a tool pane; two things
  outweigh that. Its subject is the session's reactive wiring rather than the
  statement being typed, and it is a canvas plus the Signals section in a leaf
  that is roughly 45% of the window in each axis. Revisit if the tools leaf
  ever gets its own vertical split.
- **Schema and Map stay.** Schema reads like an SQL tool and is not one: its
  input is the *result's* Arrow schema, which is why it carries a `PanelI`. The
  Map writes `vp_*` into the query without being fed by the SQL text at all —
  it drives, it is not derived.

**The zone is renamed with the kind.** `TabZonePreview` was named for its only
occupant; holding five it becomes `TabZoneTools`, documented as the reference
surfaces read while editing — which is what the Docs/Preview registration
comment already says in prose. The constant's *value* is persisted nowhere,
only `DockID` is (D3), so this is a compile-time break on the embedder surface
and nothing more.

**Mechanics (subsidiary).** Exactly three sites read `Zone`, and only the third
costs anything:

- The dock layout block, which is the move itself.
- The pane-progress strip, gated on `spec.Panel != nil && spec.Zone ==
  TabZoneBody`. Unaffected: every mover carries a nil `PanelI`.
- The `BOXER_PLAY_FOCUS_*` derivation, which skips every non-body zone, and the
  focus reorder, which permutes only the body zone. Moving a tab therefore
  **deletes** its env spec — five of them here, registered under ADR-0009,
  listed in `doc/env-vars.md`, and cited by ADR-0119, ADR-0153, ADR-0154 and
  five scenes of the screenshot tour. So the derivation generalises to every
  built-in tab in any zone, and the reorder generalises from a body-only
  `bodyTabOrder` to a per-zone one: a fresh leaf activates its first tab, so
  the same trick works per leaf, and two knobs set in different zones now
  focus one tab in each instead of contending.

**One knob was already missing.** The tour asks for the canonical-SQL scene
with `BOXER_PLAY_PREVIEW_TAB`, which is registered nowhere and does nothing;
that capture lands on Docs, listed first and so taking the fresh leaf. It has
been wrong since the Docs pane was added, earlier the same day as the tour, and
was not caught because the scene still produces a plausible screenshot of the
right leaf. The generalised derivation gives the scene a real
`BOXER_PLAY_FOCUS_PREVIEW`; the phantom knob goes.

**What it costs.** One more pane body renders per frame: today exactly one body
tab is visible and every other tab is gated by its lazy pane, and afterwards
one body tab plus one tool tab are. That is the point of the move — read the
canonical form while looking at the rows — but it is not free, and the sharpest
case is Flow, whose remote lenses demand a lane. Those lenses can currently be
demanded only when Flow is the visible body pane, which is to say when no
result pane is; afterwards they can be demanded alongside one. The lane memo
collapses repeats of a settled buffer, and the caret-mode gate already refuses
to ask about a half-typed statement, so the standing cost is one extra
demand per settled buffer rather than per frame.

The destination is also the narrower leaf — roughly 45% of the window's width
against the body's full width — so the move redistributes strip pressure rather
than removing it: six titles there, nine below. If it reads badly in the app,
the editor's share of the top row is the first thing to give.

An earlier draft of this Update claimed the tour's captures showed body titles
truncating at thirteen tabs. They did not: the `-` on `Timeline`, `Kanban` and
`Network` is the shape-reject mark of the 2026-07-27 Update, and at the tour's
1920×1200 the strip fits. The crowding argument is a real one at the narrower
sizes play opens at by default, but it is not the argument that carries this
change; the classification is.

**What it does not cost: nothing to migrate.** D3 describes the dock ids as
keying "the Rust-side persisted dock layout", which makes a re-zoning look like
it would strand existing layouts. It would not. The interpreter's dock states
are an in-process map with no serde behind them, and the host's `eframe::App
save` is a no-op, so the persistence is across *frames within one run*, not
across runs; every launch re-parses the declared initial layout. The new zoning
lands on the next start, and no layout-reset affordance is needed — the Layout
menu's "Arrange Windows" resets egui areas, not the dock.

**Descoped — a third group in the Panes menu.** The menu of the 2026-07-27
Update lists a pane under "shows this result" when it carries a `PanelI` and
under "drives this query" when it writes a name the split reads. Every tool
pane is in neither group, so the menu has no entry for Docs, Preview, Flow,
Passes, Graph, Diagnostics or Snippets, and a person who never drags the tools
leaf has no in-app index of them. A third group ("about this query") is the
obvious place for the kind this Update names, and is deliberately not part of
it: the move is worth doing on the layout argument alone, and the menu grouping
wants its own look at what belongs in it — the editor and history are tool
panes by the same criterion, and listing them in a *panes* menu may be noise.
Trigger: the first report that a tool pane is hard to find.

**Delivery — one slice.** The zone assignments, the rename, the generalised
knob derivation and per-zone reorder, the tour's phantom knob. Tests: the
built-in enumeration already asserts zones, so it moves with the set; the focus
derivation gains the non-body knobs; the per-zone reorder gets the coverage
`bodyTabOrder` has. Verified by capturing one scene per moved tab through its
restored knob, which is also what proves the derivation.

**Shipped the same day, as designed.** `TabZoneTools` replaces
`TabZonePreview`; Flow, Passes, Diagnostics and Snippets join Docs and Preview
in it; Graph and Schema stay in the body. `bodyTabOrder` became `zoneTabOrder`,
applied to all four zones, and `registerFocusVars` dropped its body filter — 19
knobs where there were 14, the new ones being `DOCS`, `PREVIEW`, `EDITOR`,
`HISTORY` and `DETAIL` (the last two inert, each tab already being first in its
leaf). One refinement while building: `zoneTabOrder` raises the earliest
*spec* named by the knob set rather than the first *knob* that resolves, so its
result turns on the set of focused ids and not on the order they arrive in — a
weaker precondition on the caller, and the property a test asserted before the
code had it.

The tour found a second instance of the bug that motivated the knob work:
scene 17 set `BOXER_PLAY_PREVIEW_AS_SENT` without focusing Preview, so it
configured a pane it then failed to raise. Both preview scenes now capture the
Preview tab for the first time.

Live-verified headlessly across eight scenes. Two things the captures settle
that the design could only guess at: the Passes schematic and the Flow graph
both fit the narrower leaf without scrolling, and the case for the move is
better than the argument made for it — the Diagnostics scene puts the
`symbal:value` / `geoPoint:lattitude` complaints directly beside the editor
lines that contain the typos, which the old layout could not do at all. The one
measured regression is that Diagnostics no longer shows all seven sections
without scrolling.

### 2026-08-01 — a node's signal edges are those of its fused subgraph

Two defects in how a lane's params are resolved, both found by live-driving an
applet whose graph lanes read a signal defined two CTEs upstream: the main
result rendered and the Network tab stayed empty, with the broker logging
`Code: 456 … Substitution 'selection_key' is not set`.

- **`Reads` was per-body, execution is per-subgraph.** `splitGraph` set each
  CTE node's `Reads` from the slots in *that CTE's own text*, but a node is
  executed as `fuseNode(split, id)`, which inlines its whole dependency
  closure — so a slot named only upstream was in the query text and absent
  from the params. `closeReads` now widens every node's `Reads` to the
  transitive closure over `DependsOn` (and the sink, which carries the whole
  statement verbatim including CTEs nothing references, to the union of all).
  It runs after `checkAcyclic`, so the walk terminates, and sorts the result
  because `Reads` feeds a lane's memo key.
- **Only the Run applied the reserved-String empty default.** The Run path
  resolved through `resolveSignalNamesWithDefaults` while every lane —
  Network, bound tabs, the observed intermediate, kanban lanes, Flow, Map,
  timeline bands — used the plain `resolveSignalNames`, so an unwritten
  `selection_country`/`selection_key` was omitted rather than sent as `''`.
  A param the executor does not send is a hard ClickHouse error, not a
  default, so the lane failed while the Run succeeded. All execution-compiling
  call sites now use the defaults variant; the Run, the staleness witness and
  every lane resolve identically.

Neither is specific to the applet that surfaced them: any lane reading a
defaultable signal, or any signal referenced from an upstream CTE, hit them.

### 2026-06-28 — Slices 1–2 shipped; slice-3 first cut landed

Implemented on `main`, behaviour-verified live against ClickHouse:

- **Slice 1** — the `Node`/`Signal`/`PanelI` contract and a demand-driven,
  memoised, revision-based runtime (`apps/play/play_graph.go`), with the law
  tests (minimality, demand, early cutoff).
- **Slice 2** — all four result panels (Timeline, Detail, Table, Projection) are
  `PanelI` observers with the typed `Accept`/reject contract (SD6); selection is a
  panel-written signal (SD8, producer Timeline/Table/Projection → consumer
  Detail). The graph owns the `main` node's execution: the standalone
  `QueryStore` is retired into a graph-internal lane reached through a facade
  (`RunMain`/`MainSnapshot`/…), so the top bar, status bar, History tab and FSM
  read `main` through the graph. Smoke-tested end to end.
- **Slice-3 first cut** (3a+3b+3c, *fuse-to-sink*, *split-all-CTEs*) — the split
  contract `splitGraph` (statement-split + CTE-lift, data/signal edges,
  acyclicity); the suspending async node lane `nodeLane` (SD5: non-blocking
  demand, generation-tagged supersession, last-good retention — built and
  `-race`-tested, not yet on the live path); and the live Run path routed through
  `fuseToSink` (for a single statement the fused SQL is the original, so it is
  behaviour-identical — verified with a CTE query rendering 50 rows). The `main`
  node's lane stays `QueryStore` (Run-triggered, with history).
- **Slice 3 — Graph view (3e)** — a Graph dock tab (chrome, not a panel, SD7)
  renders the split graph from the last-run buffer: each node as a default-open
  header with its data edges, signal edges, and compiled SQL. The implicit graph
  is now visible (the Hex-validated implicit-graph-surprise mitigation). Smoke-
  tested on the CTE-chain snippet.
- **Slice 3 — observe-a-node (3d)** — generalized `fuseNode` (any node → its
  fused executable: the sink's whole statement, or a CTE's `WITH <transitive
  deps> <body>`); clicking "observe in panels" on a Graph-view node makes the
  result panels render THAT node's result — the canonical "a panel observes a
  node" model. An observed intermediate materialises its fused SQL on its own
  lane: a second `QueryStore` (like main's; the lean `nodeLane` stays reserved
  for the future many-node / streaming case). Smoke-tested: observing an
  intermediate CTE renders its 50 full leeway rows in Table/Detail, not the
  sink's aggregation.
- **Slice 3 — Map as a node (3f)** — the ADR-0096 geo-raster Map is now a graph
  node executed on a `nodeLane`; its bespoke panel-local fetch (`runFetch` /
  `maybeFetch` / `inFlight` + staleness guard) — a reimplementation of the lane's
  non-blocking demand / supersession / last-good — is retired, the first bespoke
  lane folded into the graph runtime. The Map keeps its specialised parts
  (viewport→bbox SQL, RGBA packing, the `mapRaster` overlay); only the async
  machinery moved. This makes `nodeLane` (3b) live. `nodeLane` gained a
  per-execution timeout (remote sources need ~60s). Smoke-tested against a
  synthetic mercator table — a 960×560 raster overlay rendered end to end. **With
  3f, slice 3 (the splitter, lanes, fusion, Graph view, observe-a-node, Map-as-
  node) is complete.**

Still deferred (with triggers, per SD12): operator-level IVM (SD1);
cross-query materialization of *shared* intermediates over HTTP (SD13's hard
part — the first cut recomputes per observer); explicit multi-cell authoring
(SD12).

### 2026-06-28 — Slice 4 (design): panels gain typed input channels (amends SD6, SD7, the interface)

A design amendment ratified for implementation; the slices land as their own
shipped-milestone Updates. Exploring how the Timeline really works surfaced a
refinement of the panel contract. The Timeline already has two data inputs —
foreground **events** (`_tl_*`) and background **bands** (`_tl_band_*`, a disjoint
contract authored as a separate SQL on a bespoke panel-local lane). SD6/SD7
modelled a panel as an observer of *one* node, which cannot express this; the
bands stayed a hand-rolled lane — the twin of the Map lane retired in 3f.

**Decision: a panel declares one or more typed input _channels_; each is filled
by an eligible node.** This amends two SDs and the interface:

- **SD6 (accept/reject) → per-channel.** `Accept(schema, sig)` becomes
  `AcceptForChannel(channel, schema, sig)`: eligibility is asked per (node ×
  channel); a node may be eligible for zero, one, or several channels. The claim
  (Timeline `Mode`, Detail's leeway-vs-ad-hoc, …) is per-channel; the Points/
  Intervals/Annotations modes stay claims *within* the events channel — channels
  are the higher axis.
- **SD7 (one node per panel) → a binding per channel.** A panel binds a node per
  channel, not one total. Single-channel panels (Table, Detail, Projection: one
  `{main, required}` channel) are behaviour-identical to the shipped versions. The
  Timeline declares `{events, required}` + `{bands, optional}`; *renderable* = all
  required channels filled (bands missing → events still draw).

Revised interface (supersedes the single-`BoundNode` shape above):

```go
type PanelI interface {
    ID() PanelID
    Channels() []ChannelSpec
    AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (ChannelClaim, reason string)
    Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI)
}
type ChannelSpec   struct{ ID ChannelID; Required bool; Label string }
type ChannelResult struct{ Node NodeID; Rec arrow.RecordBatch; Claim ChannelClaim }
```

**Assignment is hybrid (auto-suggest + override).** Eligibility auto-fills each
channel — the disjoint `_tl_band_*` contract makes a bands node an unambiguous
auto-match — and the binding is overridable from the Graph view. The binding
generalizes 3d's single global `observedNode` into a `(panel, channel) → node`
map; the first cut keeps `observedNode` driving every main/events channel (no
regression) and *adds* the bands channel, with per-channel reassignment of the
main/events channels as a later generalization.

**The Timeline's events→bands coupling becomes a signal.** Today the bands SQL
carries `_time_data_min` / `_time_data_max` placeholders textually replaced with
the events result's time extent. In the channel model the Timeline `emit`s
`tl_extent` when it renders the events channel (it already computes that extent
for the axis); the bands node reads it as bound params and re-runs reactively. The
placeholder hack retires into the SD8 signal path — no new mechanism.

So three bespoke mechanisms fold into the model already built: the bands become a
**node** (retiring the last panel-local lane, after 3f's Map), the panel contract
generalizes to **multi-channel**, and the events→bands coupling becomes a
**signal→param** edge.

**Terminology — "channel", not "role".** `play` is downstream of leeway, where
*role* already means membership-role (ADR-0073); a panel-input "role" would
collide nominally across the two domains. "Layer" fit the Timeline's z-order but
was weak for non-stacking panels. "Channel" carries no such collision and reads as
a typed data feed.

Delivery: **4a** the channel contract (redefine `PanelI`; migrate all four panels,
three trivially single-channel; behaviour-identical); **4b** bands as a node + the
`tl_extent` signal (retire the bands lane); **4c** Graph-view channel UI (per-node
eligibility badges + assignment, generalizing "observe in panels").

### 2026-06-28 — Slice 4 shipped (channels; the Timeline is multi-channel; the model is visible)

- **4a — the channel contract.** `PanelI` is now `Channels()` +
  `AcceptForChannel(ch, schema, sig)` + `Render(filled map[ChannelID]ChannelResult,
  emit)` (`PanelClaim` → `ChannelClaim`); a `dispatchPanel` helper runs the
  per-channel accept and renders when every required channel is filled. All four
  panels are single-channel (Table/Projection/Detail `main`, Timeline `events`),
  so behaviour-identical. Smoke-tested (Table + Detail render through the dispatch).
- **4b — the Timeline is the first multi-channel panel.** *4b-1*: the bands'
  bespoke async (fetch goroutine, LRU cache, staleness guard, `bandsView` + mutex)
  retired into a `nodeLane` — the second and last panel-local lane folded into the
  graph runtime, after 3f's Map (net −138 lines). *4b-2*: the Timeline declares
  `{events, required}` + `{bands, optional}`; `renderTimelineTab` demands the bands
  node and offers its `_tl_band_*` result as the `chBands` input, `Render(filled)`
  maps it before the events render. Bands lag the events extent by one frame
  (absorbed by the fetch latency). The `tl_extent` coupling is handled by
  substituting the driver's live extent into the bands node's compiled SQL; a
  *global* `tl_extent` signal other nodes could read awaits the SD8 signal store
  (the current `playSignals` is a `selection` strangler). Unit-tested (the
  demand/map path + memo-hit, the 2-channel contract; `-race` clean); smoke-tested
  (events + bands render through the 2-channel dispatch). The bands SQL keeps its
  editor (option (a) — a panel-authored node, not folded into the main buffer).

- **4c — the Graph-view channel UI.** The Graph view shows a panel × channel
  inventory (read off `Channels()`) and a per-node eligibility badge (`also fills:
  Timeline·events`), inferred statically from the node's SQL (a `_tl_time`
  projection ⇒ events, `_tl_band_from` ⇒ bands; the universal main channel
  omitted — a text heuristic, not an executed-schema check). The 3d "observe"
  gesture stays the assignment.

With 4c, **slice 4 is complete** — panels declare typed input channels, the
Timeline composes events + bands, and the channel model is visible. ADR-0097
(slices 1–4) is shipped end to end. The remaining items are the long-horizon
deferrals: SD1 operator-level IVM; SD13 materialization of *shared* intermediates
over HTTP; the SD8 global signal store (which a global `tl_extent` other nodes
could read awaits); explicit multi-cell authoring (SD12); and per-channel
independent reassignment (a lane per bound node — beyond the 4c UI slice).

### 2026-07-05 — Adversarial-review remediation (split contract, forces, SD5 server half, teardown)

A deep adversarial review of `apps/play` (2026-07-04) confirmed six defects by
repro test plus several promise-vs-implementation gaps; all were remediated in
six commits. The corrections that amend this ADR's record:

- **Split contract hardened (3a).** The synthetic sink id steps aside when a
  user CTE claims the default name (`main (sink)`, …): a CTE literally named
  `main` previously aliased the sink — unreferenced, `fuseToSink` executed the
  CTE body instead of the statement (wrong results); referenced, the duplicate
  id read as a bogus "dependency cycle". Duplicate node ids are an explicit
  reject now. Buffers with more than one non-SET statement are rejected at
  split — previously only the last statement ran, silently; the Run path falls
  back to the raw buffer (the server reports its native multi-statement error)
  and the Graph tab surfaces the split failure instead of silently degrading.
  Statements-as-sibling-nodes stays the SD3 future slice.
- **The lane forces actually force.** `nodeLane.forget` now supersedes an
  in-flight run (generation bump + cancel): a completion landing after the
  force used to restore the memo, and the forced re-fetch never ran. The Map's
  Refresh reset only its request-dedup key, not the lane memo — a no-op since
  3f; it now forgets the lane too.
- **Early cutoff is live at the observers (SD4).** The Map repack and bands
  re-map guards key on the served result's content fingerprint instead of its
  SQL text: identical bytes re-derive nothing, and a same-SQL re-fetch with
  new data — the case the SQL-text guard missed — always re-derives.
- **Empty results keep their schema.** Zero-batch streams lost the stream
  schema in both `QueryStore` and `clientExecutor`; "ran, empty" is now
  distinguishable from "no result", and an empty bands fetch reads "0 bands"
  instead of "pending". Status lines stopped latching stale errors: lane
  errors are mirrored on every demand (nil clears), mapping/packing errors
  live in their own field.
- **SD5's server half shipped.** Supersession was client-side only (context
  cancel); ClickHouse does not kill read-only HTTP queries on connection close
  by default, so superseded raster/bands queries piled up server-side. Every
  lane/store now sends a stable labelled `query_id`
  (main/intermediate/map/bands) with `replace_running_query=1` — the promised
  ADR-0096 SD9 semantics, generalized. (The 2026-06-28 entry's
  "generation-tagged supersession — built and -race-tested" described the
  client half only.)
- **Teardown exists.** Unmount closes the graph (including the main lane), the
  intermediate/map/bands lanes, and detaches the projector; `QueryStore`
  gained `Close` (a late finish on a closed store is dropped); lane/store
  contexts are cancelled on completion (armed-timer leak).
- **One fewer bespoke mechanism.** The observed-intermediate drive
  (`driveIntermediate` + a dedicated `QueryStore` — a third hand-rolled
  supersession machine) folded onto a `nodeLane`; node results carry
  `Summary`/`executedAt`/`elapsed` so the status bar keeps parity. Two
  mechanisms remain by design: `QueryStore` for the Run-triggered `main` node
  (history), `nodeLane` for every demand-driven node.
- **Deliberate non-fixes.** Memoized failures do not auto-retry: demand runs
  per frame, so auto-retry would hammer the engine; the recovery affordances
  are the (now working) explicit forces plus a changed input. The
  `playSignals` strangler and the SD8 global signal store remain this ADR's
  standing deferral. The statement splitter stays unaware of dollar-quoted
  strings — grammar1 does not parse them, and the nanopass discipline says fix
  the grammar first, not the consumer.

### 2026-07-11 — Second adversarial review: split-contract edge fidelity, SET classification, loading provenance, lane corners (+ SD9 correction)

A second adversarial review confirmed seven defects, all in the seams this ADR
introduced; each is fixed with a regression test. The corrections that amend
this ADR's record:

- **Fusing a CTE whose body opens its own `WITH` no longer emits invalid
  SQL (3d).** `fuseNode` prepended a second `WITH` clause when the observed
  node's body had one (a nested CTE or scalar alias) — `WITH a AS (…) WITH x
  AS (…) SELECT …` — which the observe-in-panels gesture then executed. The
  transitive dep definitions now *continue* the body's own WITH list
  (comma-merged, deps first — the body's items may reference them, never the
  reverse). Whether a body opens a WITH is read off the token stream at split
  time, not the text.
- **Data edges are derived by resolution, not name matching (3a/3e).** Two
  fidelity gaps in the recovered graph the Graph view exists to make
  trustworthy: the sink's edges came from the root scope only, so a CTE
  referenced solely inside a derived table or a later UNION member drew no
  edge; and a CTE body's edges name-matched every CTE-flagged reference, so a
  body's *nested* CTE surfaced as a phantom edge to a nonexistent node — and a
  nested name shadowing a lifted one would have fused the wrong definition.
  Each reference is now resolved in the scope where it occurs (`ResolveCTE`)
  and contributes an edge only when it binds to a lifted top-level definition;
  the derivation descends FROM/expression subqueries and the node's own nested
  CTE bodies, but not sibling lifted bodies (those references are the sibling
  nodes' own edges).
- **SET classification is grammar-based.** The splitter classified prelude
  SETs with a textual prefix check while the client's `ExtractParams`
  classifies by grammar — the two disagreed on comment-prefixed or
  newline-broken SETs, and the splitter falsely rejected such buffers as
  multi-statement (execution stayed correct via the raw-buffer fallback, but
  the Graph tab mis-diagnosed the reason and the graph was lost). The splitter
  now parses the fragment and looks for a SET statement. One grammar fact
  shapes the probe: grammar1 accepts a SET only as the prelude of a following
  statement (a lone `SET …;` does not parse), so the fragment is completed
  with `;\nSELECT 1` — only a genuine single SET parses in that shape.
- **The result tabs' loading gate reads the ACTIVE snapshot (3d).** The
  spinner was gated on the `main` lane, but an observed intermediate loads on
  the intermediate lane — its first fetch rendered the "0 rows" empty-state
  instead of the spinner. The tabs now receive the loading flag from the same
  `activeSnapshot` the frame renders.
- **The picker load is a render-thread handoff.** `loadFromPicker` assigned
  the editor buffer from its goroutine while the render loop reads and writes
  it unlocked — a data race. The goroutine now stashes the loaded buffer under
  the pick mutex and `Render` consumes it once per frame; the editor buffer is
  render-thread-only.
- **SD9 correction — recursive CTEs.** SD9 states ClickHouse recursive CTEs
  "stay inside a single node and are not a graph cycle". In practice grammar1
  does not parse `WITH RECURSIVE`, so such a buffer fails the split entirely
  and takes the raw-buffer fallback (the server executes it verbatim; there is
  no graph) — it never reaches the cycle check. The acyclicity guard stays for
  contract honesty; the fix belongs in grammar1 (the nanopass discipline,
  ADR-0002), recorded as a trigger alongside the dollar-quoted-string gap.
  *Resolved same day — see the SD9-realized entry below.*
- **The lane honours minimality on flip-back (SD4/SD5).** A demand returning
  to the SQL the memo already serves — while a superseding run is in flight
  (A→B→A: pan away and back on the Map, or a bands-extent flip) — re-executed
  A although its memo was current. The lane now cancels the in-flight run and
  serves the memo; a forced re-fetch still re-executes (forget clears the
  served SQL, so a force never takes this path).
- **`nodeLane` gained the closed guard `QueryStore` already had.** A demand
  landing after `close` (a straggler frame during Unmount) started a query
  nothing would consume; closed lanes now drop demands and forgets.
- **Law-coverage note.** The slice-1 memoized, revision-based runtime
  (`queryGraph.demand`/`setSignal`/`beginFrame`) remains dormant on the live
  path: the law tests prove minimality/demand/early-cutoff there, while the
  live path's coverage is the lane tests plus the per-observer fingerprint
  guards. The two lane fixes above are those laws enforced at the lane, where
  the live path actually runs.

### 2026-07-11 — SD9 realized: `WITH RECURSIVE` lands in the grammar and the split contract

The trigger recorded above is executed. grammar1 and grammar2 now parse
`WITH RECURSIVE` (the modifier survives canonicalisation and the AST — it is
semantics, not sugar), `BuildScopes` makes a recursive definition visible
inside its own body (`CTEDef.Recursive`), and the split contract implements
SD9 as specified:

- A recursive CTE lifts as an ordinary node. Its self-reference resolves to
  its own lifted definition and is **skipped as a data edge** — the recursion
  stays inside the node, exactly as SD9 promised, so the split succeeds and
  the acyclicity guard is not involved.
- Observing a recursive node cannot execute the bare body (it references the
  node's own name); `fuseNode` materialises it as
  `WITH RECURSIVE <deps…,> <id> AS (<body>) SELECT * FROM <id>`. A node
  inlining a recursive dep gets the clause-wide `RECURSIVE` keyword; a
  non-recursive node whose body opens its own `WITH RECURSIVE` also takes the
  wrap form (the comma-merge cannot continue such a list). All three fused
  shapes verified executing on the server.
- The Graph view labels recursive nodes (`CTE (recursive)`).

The dollar-quoted-string gap remains the one open splitter trigger.

### 2026-07-11 — Slice 5 (design): the signal store — SD8's standing deferral ratified for implementation

A design amendment ratified in dialogue (2026-07-11); the slices land as their
own shipped-milestone Updates. SD8 defined the contract (a signal IS an unbound
param; one namespace shared by name; widgets and panels write the same names;
revisions for consistency) and the slice-1 runtime already implements the
mechanics (`setSignal`, copy-on-write env, monotone revision) — dormant. What
this amendment fixes is the store's relationship to the two systems that
already own parameter state: the editor buffer's `SET` prelude and the lanes'
memo keys.

**Four decisions taken:**

- **D1 — two-tier truth model.** A name **with** a `SET` in the buffer is a
  *constant*: buffer-owned, human-authored, run-gated, reproducible — today's
  semantics, untouched. A name **without** a `SET` is a *signal*: store-owned,
  live, revisioned, panel-writable. Adding a `SET` *pins* a signal into a
  constant (the constant shadows the store value, with a UI hint); deleting it
  frees the name back to live. This is SD8 read literally, and it preserves
  the buffer as a self-contained, reproducible artifact for everything the
  human bound. Rejected: *store-is-truth* (all values leave the buffer —
  breaks buffer-as-artifact; history, persistence, and copy-paste
  reproducibility would all need a parallel snapshot to mean anything);
  *buffer-is-truth with panel write-through* (a panning viewport rewrites the
  editor at interaction rate — the debounce, undo, and staleness churn that
  drove ADR-0096 panel-local in the first place).
- **D2 — liveness is a per-node policy bit.** Demand-driven nodes (Map raster,
  bands, observed intermediates, panel-authored nodes) re-drive automatically:
  they compile per frame, changed inputs supersede in flight (SD5). The `main`
  node stays Run-gated; a referenced signal write flips the query FSM to the
  `*Stale` twin (the staleness witness grows from "buffer changed" to "buffer
  or referenced-signal revision changed"). Preserves SD2's cost discipline;
  the Map's "live" checkbox is the template for a later opt-in toggle on
  `main`.
- **D3 — widgets stay prelude-authoring in v1.** Humans produce constants
  (unchanged `SyncParamPrelude` path); panels produce signals (`selection`,
  `vp_*`, `tl_extent`). A referenced name that is neither SET-bound nor
  signal-written is an *unfilled input* — the bound panel shows a "set
  parameter {x}" empty-state (the SD6 idiom) instead of the server error.
  Signal-writing widgets arrive later together with the live toggle, as one
  coherent step.
- **D4 — reproducibility from day one.** `HistoryEntry` gains an additive
  signal-env snapshot (name→raw); restoring a history entry seeds the store
  alongside the buffer. Signals do not persist across sessions (live state);
  constants persist via the buffer as today.

**Mechanics (subsidiary, ratified with the above):**

- **Wire channel** — signal values ride the same `param_*` URL channel as
  bound params (one input currency; ClickHouse does the typed substitution; no
  literal-encoding surface). A node compiles to `(sql, params)`; the lane memo
  key becomes that pair (today: SQL text only); `ExecuteArrowStream` gains a
  direct params argument beside `BuildStatement`'s harvested ones. The
  "as sent" preview names signal values in its caption.
- **Frame-snapshot consistency** — emits apply to the store immediately, but
  each frame compiles against one env snapshot taken at frame top: every panel
  in a frame sees a single revision; an emit lands next frame (the one-frame
  lag the bands already accept). This is SD4's glitch-freedom operationalized
  without a scheduler.
- **Ownership** — the store lives on the graph (the dormant slice-1 signal API
  promoted to live); render-thread writes, immutable snapshots for async
  readers.
- **Conflicts are visible, never silent** — the same name declared with
  different types across nodes: each node encodes with its own declared type
  plus a Graph-view warning; a bound param shadowing a live signal gets the
  same hint.
- **Chrome** — a read-only Signals section in the Graph view (name, type,
  value, last writer, revision): the implicit-input surface made visible, same
  rationale as the node Graph view.

**Delivery slices** (each additive, buildable): **5a** the store + frame
snapshot + compile-with-params on the lanes + FSM staleness + history
snapshot; **5b** `selection` becomes a real signal — `playSignals`,
`selectedRowEmitter`, and `emptySignals` retire, behaviour-identical; **5c**
the Map returns to the param seam — the raster becomes a panel-authored node
with `{vp_*}` slots, the viewport emits signals, `buildRasterSQL` retires
(closing the ADR-0096 SD6 divergence recorded in that ADR's 2026-07-10
Update); **5d** the bands' `_time_data_min/max` textual substitution becomes
`{tl_min}/{tl_max}` slots fed by a Timeline-emitted extent signal; **5e**
(deferred) signal-writing widgets + per-node live toggles. End state retires
four bespoke mechanisms into one primitive: the two strangler `SignalEnvI`
stubs, the selection bridge, the Map literal rebuild, and the bands
placeholder hack.

### 2026-07-11 — Slice 5a shipped (the signal-store substrate)

The substrate is live; with an empty store it is behaviour-identical (the
first writers arrive in 5b):

- **The store is the slice-1 signal env, promoted**: `setSignalRaw` writes a
  bare name → raw value (revision bumps only on change), and `Render` takes
  one immutable snapshot per frame — every compile and consumer in a frame
  sees a single revision, an emit lands next frame.
- **Nodes compile to `(sql, params)`** — the new `compiledNode`, whose
  order-insensitive `key()` is the memo identity on the runtime memo AND the
  lanes: the same SQL under a moved signal value re-executes; an unchanged
  pair memo-hits. `ExecuteArrowStream` gained the signals argument; values
  ride the `param_*` URL channel and the harvested SET constants are applied
  second, so a bound name shadows a same-named signal (D1) at the wire too.
- **Run resolution**: a fresh parse of the Run buffer yields the slot list
  and the SET-bound set; unbound names with a store value ship as URL params
  and are recorded (with the bound set) for the staleness witness and the
  observed intermediates, which resolve their split `Reads` against the frame
  snapshot on the intermediate lane. The raw-fallback Run resolves nothing —
  the server reports, as for the SQL itself.
- **Staleness (D2)**: `observeQueryState` flips to the `*Stale` twin when the
  buffer's current resolution diverges from what the run shipped, and clears
  when it moves back — symmetric with edit/revert. O(#slots) per frame off
  the debounced caches, no parse.
- **History (D4)**: `HistoryEntry.SigParams` snapshots the run's signal
  inputs; restoring an entry seeds the store alongside the buffer.
- **Chrome**: the "as sent" preview captions the would-be signal resolution
  (`signals on URL: …`), refreshing on store-revision moves as well as
  buffer edits.

Regression tests cover the key identity, lane re-execution on a moved
signal, the wire channel with D1 shadowing, the history snapshot + seed
round-trip, unbound-only resolution (parse-failure resolves nothing), the
staleness flip/clear, and the observed-intermediate resolution end to end
against a capture server.

### 2026-07-11 — Slice 5b shipped (selection is a real signal; the stranglers retire)

The `selection` signal now lives in the store and the three strangler types
are gone:

- **One emit path.** `graphEmitter` (any-name, typed-value encoding via
  `encodeSignalValue`; an unencodable value is dropped with a warning) writes
  the store; every panel dispatch publishes through it and reads the frame
  snapshot (`frameSig`) as its env — Table, Projection, Timeline, Detail,
  Schema, and the ADR-0114 World panel, which had adopted the strangler
  pattern and migrated with the rest.
- **`PlayApp.selectedRow` is gone.** The per-frame clamp became
  `syncSelectionClamp`: an absent or out-of-range selection resets to row 0
  in the store (a fresh result still auto-selects its first row); an
  in-range one writes nothing, so the steady state does not churn the
  revision. The reset is visible from the next frame — this frame's panels
  guard out-of-range rows themselves, so the one-frame window is benign.
- **Propagation is uniformly next-frame** (frame-snapshot consistency, 5a).
  Previously a click propagated same-frame only to tabs rendered after the
  emitting tab — order-dependent; now every panel in a frame sees one
  revision. At interactive frame rates the one-frame lag is imperceptible.
- **The Timeline driver lost its PlayApp back-reference** (the `selectedRow`
  pointer fallback): selection publishes only through the per-frame emitter.
- **Retired:** `playSignals`, `selectedRowEmitter`, `emptySignals`, and the
  `selectionParam` helper. Panel tests now exercise the live store env
  (`sigWith`/`sigNone` build real snapshots) instead of stubs.

A consequence worth naming: `selection` is now an ordinary named signal, so a
buffer referencing `{selection:Int64}` participates in the D2 staleness
witness and ships the clicked row on the next Run — the first cross-filter
falls out of the model with no new mechanism, exactly as SD8 intended.

### 2026-07-11 — Slice 5c shipped (the Map on the param seam; ADR-0096 SD6 realized)

The third strangler-adjacent mechanism retires: the Map's literal-rebuilt
query. The raster is now a panel-authored node compiled against the signal
store:

- `rasterTemplateSQL` replaces `buildRasterSQL`: the node's SQL carries the
  six reserved `{vp_*:UInt32}` slots (ADR-0096 §SD6) and is **stable across
  pans** — the settled viewport is EMITTED as `vp_*` signals (uint32 mercator
  bbox + clamped output dims), the per-frame compile resolves the template's
  parsed Reads against the frame snapshot, and the lane's `(SQL, params)` key
  supersedes in flight on any change. Server-verified on the FILL bound
  (`WITH FILL … TO toUInt64({vp_w:UInt32}) * {vp_h:UInt32}` substitutes fine —
  the wiring check ADR-0096 left open).
- The overlay pin is **self-describing**: `laneView` exposes the served
  compiled params, and repack recovers dims + lat/lon bounds from the served
  `vp_*` values by inverse Web-Mercator — the demanded-SQL→bounds side table
  (`sqlMeta`/`rasterMeta`/`mapFetchKey`) retired with it. A served result
  lacking the vp set is a pack error, never a mis-pin.
- The request-dedup key is gone: the store dedups unchanged emits (a still,
  settled camera is write-free), and Refresh keeps its lane-forget force.
- `table`, `sampling`, and the colour render stay panel controls spliced into
  the template (the 2026-07-10 ADR-0096 shape); a control change is a
  template change. Custom colour blocks outside Grammar1 fall back to the
  reserved six for Reads derivation, so the viewport always resolves.
- The `vp_*` names are ordinary signals (SD8): any node referencing
  `{vp_min_x:UInt32}` now reacts to the map viewport — cross-filtering
  against the visible extent costs nothing new.

Regression tests: template well-formedness + Grammar1 parse + full vp Reads
per render mode; viewport emission values against the forward projection;
inverse-mercator round-trip; repack-from-served-params (including the
missing-param error path); Refresh re-execution; and the seam end to end
against a capture server — pan changes only `param_vp_*` on the wire, never
the SQL. The live-ClickHouse map test now exercises the template + params
path. Remaining slice-5 work: **5d** (bands extent onto `{tl_min}/{tl_max}`
slots) and deferred **5e**.

### 2026-07-11 — Slice 5d shipped (the bands extent rides `{tl_min}`/`{tl_max}` signals)

The last textual-substitution mechanism retires: `substituteBandsRange`
(string-replacing `_time_data_min`/`_time_data_max` with `toDateTime64`
literals) is deleted. The Timeline now **publishes** its events extent after
each rebuild — `tl_min`/`tl_max` signals carrying UTC-formatted
`DateTime64(3)` raw values — and the bands node reads them as ordinary
`{tl_min:DateTime64(3, 'UTC')}` / `{tl_max:…}` param slots, compiled against
the frame snapshot like any other node (server-verified: `DateTime64(3,
'UTC')` param slots substitute fine inside `WITH … AS lo`).

Semantics this sharpens beyond parity:

- **Extent gating is per-reference, not blanket**: the per-edit parse caches
  the SQL's slot names and SET-bound set; only a bands query that references
  an *unbound* `tl_min`/`tl_max` waits for the first events render. An
  extent-free bands query runs immediately — under the substitution regime it
  was needlessly extent-gated. A SET-bound `tl_*` pins as usual (D1).
- **A moved extent supersedes in flight** via the lane's `(SQL, params)` key;
  an unchanged (SQL, extent) pair stays a lane memo hit. The special-cased
  "bands input + extent" hash retired with the substitution.
- **Legacy SQL gets a migration hint**: a bands query still using the retired
  `_time_data_*` tokens would now reach the server unsubstituted and fail
  opaquely; the parse detects the tokens and the status line says what to
  write instead (highest-precedence hint, before lane/map errors).
- `tl_min`/`tl_max` are ordinary signals (SD8): any node — not just bands —
  can react to the events extent, e.g. a main-editor query windowed to
  `{tl_min:DateTime64(3, 'UTC')}`.

Regression tests: extent formatting; publish-gated-on-validity; the
pending→publish→demand→memo-hit→moved-extent-supersedes flow; the extent-free
immediate run; the legacy-token hint; and the seam on the wire against a
capture server (`param_tl_min`/`param_tl_max` on the URL, no legacy channel).
The help snippet migrated to the param form. Remaining slice-5 work: deferred
**5e** only.

### 2026-07-11 — Slice 5e shipped (signal-writing widgets + the `main` live toggle); slice 5 complete

The two halves the design deferred as "one coherent step" (D3) land
together, closing slice 5:

- **The Signals chrome is writable** — the read-only section the mechanics
  ratified arrives directly as the signal-writing widget, in the Graph tab.
  One row per held-or-referenced name: declared type(s), an editable raw
  value (a human write is `signals-editor` provenance, distinct from D1's
  prelude constants — it does NOT pin), a discard (frees the name; the
  staleness witness flips exactly as for a changed value), and a footer
  that adds an arbitrary name — e.g. one only a panel-authored node
  references. Value drafts are reseed-guarded: an idle draft follows
  external writes (live values stay live), typing wins while the store
  holds still.
- **Write provenance** — the store records each signal's last *changer*
  (writer id + revision; deduplicated re-sets update neither).
  `dispatchPanel` stamps the panel's ID onto the shared emitter, so panel
  writes carry provenance with no per-call-site plumbing; non-panel writers
  (`selection-clamp`, `history`, `map`, `signals-editor`) stamp explicitly.
- **Type conflicts are visible, never silent** (the ratified mechanics
  bullet): the chrome collects every slot occurrence's declared type across
  the buffer (no dedup — the per-buffer slot cache keeps first-wins) plus
  the reserved panel-signal types (`vp_*` UInt32, `tl_*` DateTime64,
  `selection` Int64), and warns on divergence — one shared value read
  through different casts.
- **The `main` live toggle** (D2's policy bit — `main` is its only
  Run-gated holder, so the surface is a single topbar checkbox, offered
  when the buffer has an unbound slot): with Live on, a referenced-signal
  move re-runs the unchanged buffer through the ordinary Run path.
  Buffer edits stay human-gated; an observed intermediate already re-drives
  on its lane; an in-flight run defers to its completion frame, so signal
  churn coalesces latest-wins at completion rate, not interaction rate.
  Auto-runs skip the SQL persist (the persistence point stays anchored to
  user intent).
- **Unfilled inputs block at the Run gate** (D3's empty-state, applied
  where it is cheapest): a referenced name that is neither SET-bound nor
  signal-written can only fail server-side, so Run — manual or live — is
  refused with an actionable reason (status bar, beside the FSM chip)
  and a standing topbar hint names the unfilled slots while typing. The
  raw-fallback path (unparseable buffer) still defers to the server.

Regression tests: provenance (writer/revision/dedup), deletion semantics,
the dispatcher stamp, the occurrence-level type collector, the chrome row
model (pinned/held/unfilled/conflict), the unfilled caches, the auto-run
decision gate by gate, and the blocked→filled→run and
run→diverge→auto-run→settle loops against a capture server.

**Slice 5 is complete**; the four bespoke mechanisms named in the design
Update are retired and both deferred halves are now built. Still deferred
(SD12 triggers): SD1 operator-IVM, SD13 shared-intermediate
materialization, explicit multi-cell authoring.

### 2026-07-12 — Slice 6 (design): first-class tabs — the panel registry

A design amendment settled in dialogue; the slices land as their own shipped
Updates. The PanelI contract (slice 4) made panels well-described — channels,
accept/reject, emit — but everything around it is hard-wired: the dock tabs
are a `uint64` const enum, each tab body a hand-written case in Render's dock
block, the scripted-focus knobs six hand-permuted copies of the tab order,
the channel inputs assembled inline per call site, and the Graph view's panel
inventory a hand-maintained list. One extension seam exists and is used in
production by an out-of-tree embedder that reuses PlayApp whole:
`SetDetailContent`, a body-level override on the Detail pane (the pluggable-
detail how-to). The registry generalizes the surround the same way slice 5
generalized the stranglers — and the repo already holds the idiom four times
(env ADR-0009, help books, pass registry ADR-0108, widget demos ADR-0057);
tabs are the odd subsystem still enum-wired.

**Five decisions taken:**

- **D1 — one registry for all dock tabs.** A tab registers
  `TabSpec{ID, DockID, Title, NoScroll, Panel, Render}`: `ID` a stable human
  slug (`"table"`, `"map"`), `Panel` a PanelI for result panels and nil for
  chrome — SD7's chrome/panel split survives structurally, as a field, not a
  parallel mechanism. The dock block becomes one loop; the panel inventory,
  the focus knobs, and the future binding UI fold over the same enumeration.
  Rejected: a result-panels-only registry — it leaves the tab enum, the
  hand-written dock cases, and the six focus permutations alive, which is
  most of the smell.
- **D2 — behaviour first, state ownership later.** Slice 6a registers the
  built-ins as closures over today's PlayApp state; `Render` takes a
  per-frame view (`TabFrame`: rec/schema/numRows/loading/err/executed +
  frameSig + emit) so the loop decouples even while state stays put.
  Per-panel state ownership (factory + panel context) migrates
  opportunistically, per tab, when something real needs it — an embedder
  tab, or 6c's per-panel lanes. Rejected: a big-bang ownership migration —
  wide churn through every panel with no behaviour change to show for it.
- **D3 — two-level identity, dock ids frozen.** The slug keys the
  human-facing surfaces (focus knobs, persistence namespaces, binding);
  the `uint64` DockID keys the Rust-side persisted dock layout and is
  frozen: built-ins keep their current 1..13, embedder tabs allocate ≥64,
  the registry rejects duplicates. Existing saved layouts survive
  unchanged. Rejected: derived/hashed dock ids — they orphan every
  persisted layout and are opaque in the dock-state debugging story.
- **D4 — instance-scoped, frozen at first render.** The tab set belongs to
  the PlayApp instance — `Tabs().Add/Replace/Remove` between construction
  and the first Render, frozen after — because the shell hosts multiple
  PlayApp embedders in one process, so a package-global mutable registry
  is wrong by construction. Initial layout comes from a `Zone` hint
  (editor / body / side / preview); new tabs append to the body zone;
  the focus knobs collapse to one reorder over the enumeration.
  Rejected: package-global registration (two embedders fight); runtime
  add/remove (no consumer, and it churns the persisted dock state).
- **D5 — granularities stay distinct, as a deferral with a trigger.** The
  registry is tab-level. Body-level seams — `SetDetailContent` and the
  how-to's patterns — remain panel-owned extension points, unchanged. The
  unified alternative (subsume the hook into `Replace("detail", …)` over
  wrappable panel values) is conceptually cleaner — one composition door,
  no per-panel hook proliferation — and its apparent cost is a factoring
  artifact, not essential: with the default Detail exported as a composable
  panel value, a wrapper inherits the pane's gating for free. What it
  actually requires is a public surface that does not yet exist — exported
  default-panel values, a decorator idiom, wrapper identity semantics (a
  wrapping panel's ID feeds the dispatcher's provenance stamp) — an API
  commitment currently justified by exactly one narrow consumer, whose
  working integration it would churn for no user-visible gain. The hook's
  narrowness also insulates it from the 6c selection-key change (it
  receives an already-resolved row). Revisit when a second body-level hook
  is requested, or when 6c's binding work makes panels first-class values
  anyway — wrapping then falls out nearly free and the hook can become
  sugar over it. The non-tab core stays fixed: the editor buffer and Run
  lifecycle, the topbar, the status bar, the signal store.

**Mechanics (subsidiary):** the per-tab ScrollArea wrappers move inside the
tab bodies so the dock loop is uniform (`NoScroll` covers the Map's
wheel-gesture opt-out); the `BOXER_PLAY_FOCUS_<ID>` env specs derive from
the built-in tab definitions at package init — embedder tabs declare their
own at their init, so ADR-0009's registration story is unchanged;
`resultPanels()` and the Graph view's channel inventory read the registry.
The TabSpec is deliberately where later work attaches: per-channel node
bindings (6c) and, eventually, contracts-as-data for accurate eligibility.

**Delivery slices:** **6a** the registry + the single dock loop + focus
collapse, behaviour-identical (tests: enumeration, focus reorder, dock-id
stability, unchanged channel inventory); **6b** the out-of-tree embedder
adds a domain tab through the API — the cross-repo proof — while its
`SetDetailContent` use stays untouched; **6c** per-panel/per-channel node
binding over the enumeration, with its own design refinement when reached
(binding lifetime across Runs, sink semantics when nothing observes it,
per-panel staleness presentation).

### 2026-07-12 — Slice 6a shipped (the tab registry; the dock block is one loop)

As designed: `TabSpec`/`TabFrame`/`TabRegistry` in `play_tabs.go`, the
built-ins registered as closures over PlayApp state (D2), dock ids frozen
at their pre-registry values (D3), the set instance-scoped and frozen at
the first Render with `Tabs().Add/Replace/Remove` as the embedder window
(D4). Chrome tabs carry a nil PanelI (SD7 structural); the per-tab
ScrollArea wrappers moved into the tab bodies so the loop is uniform, with
`NoScroll` covering the Map's wheel-gesture opt-out and the World pane's
available-size sizing.

What the collapse surfaced, beyond parity:

- The six hand-permuted `BOXER_PLAY_FOCUS_*` orderings hid a copy-paste
  bug — the `FOCUS_MAP` permutation had silently dropped the Graph tab.
  The reorder-over-the-enumeration cannot drop a tab (regression-tested).
- The focus knobs now derive from the tab definitions, adding
  `TABLE`/`PROJECTION`/`SNIPPETS` knobs the hand-written set lacked; with
  two set, definition order picks (the old blocks let the last write win —
  a degenerate scripting case either way).
- The Graph view's channel inventory reads the registry and gains the
  Schema and World panels, which the hand-maintained `resultPanels()` list
  had omitted since their conversion.

Verified live: the default layout renders unchanged, and the new
`FOCUS_PROJECTION` knob activates Projection through the registry path.
Tests: the built-in enumeration (ids, frozen dock ids, zones, scroll
opt-outs, chrome/panel split), the mutation window (validation, replace
positioning, freeze refusal), the focus reorder, the derived knob set, and
the registry-backed inventory. Next: **6b** (embedder tab, cross-repo),
then **6c**.

### 2026-07-12 — Slice 6b shipped (the embedder tab; the seam proven cross-repo)

The out-of-tree embedder that reuses PlayApp whole added its first domain
tab through the registry: the selected row's outgoing foreign-key edges as
a full pane, registered via `Tabs().Add` in the pre-Render window at an
embedder dock id (64, the ≥64 range D3 reserves), body zone by default,
chrome-style (no PanelI) with its own empty states — the stock Map tab's
precedent. It reads the shared `selection` signal off the frame view, so
Table clicks retarget it exactly as they retarget Detail; its extraction
helper is shared with the embedder's existing `SetDetailContent` override,
which stays untouched — the two seams of D5 side by side in one app.

Boxer's half of the slice is one addition: `TabRegistry.Specs()`, the
exported copying enumeration the embedder's registration test asserts
through (and 6c's binding UI will read). Everything else the embedder
needed had shipped in 6a — the point of the exercise.

Verified live in the embedder's shell: the tab lands after the built-ins,
follows selection across rows (populated and empty), and renders real
edges; the embedder's registration test also pins the duplicate-rejection
path. Local builds resolve boxer through the parent workspace, so no
version-pin dance was needed; the pin bump rides the next boxer push as
usual. Remaining: **6c** — per-panel/per-channel node binding over the
enumeration, with its own design refinement when picked up.

### 2026-07-12 — Slice 6c shipped (per-panel node binding; selection grows a node and a key)

The design refinement the 6c deferral called for, settled and shipped
together. A panel tab binds to any split node: its frame view carries that
node's result from a per-node lane — the observed-intermediate machinery
generalized from one lane to N, sharing one lane per distinct node — its
dock title names the node ("Table · recent"), and per-node loading/error
ride the frame swap, so the existing per-tab empty/loading/error states
present per binding with no new FSM. The Graph view grows per-node
fill-tab toggles beside the observe gesture (which stays, as the
all-panels override; an explicit binding wins over it), plus a bindings
summary line with a reset.

The four recorded open questions, as decided:

- **Binding lifetime across Runs** — bindings key on the CTE name and
  survive Runs; a split that lacks the name leaves the binding *inert*
  (the tab falls back to the active result, its title says "absent") and
  it revives when the name returns. Run forgets the bound lanes so they
  re-execute against changed data, exactly as the observe lane does.
  Rejected: dropping dangling bindings on Run — a rename-and-back would
  silently lose the setup.
- **Sink semantics** — Run always executes the fused sink; bindings are
  presentation-side only. The status bar keeps tracking `main`. Rejected:
  demand-skipping an unobserved sink (SD2 purism; Run is explicit user
  intent and the history/staleness machinery hangs off it).
- **Per-panel staleness** — bound lanes are live by construction: they
  recompile against every frame's signal snapshot and supersede in flight
  on change (D2's demand-driven half), so "staleness" reduces to the
  per-node loading/error the frame swap already carries. No per-tab FSM.
- **Selection coherence** — the row cursor gains a node, and the selected
  row gains a key. The dispatcher stamps every panel selection write with
  the node its primary channel renders (`selection_node`) and, when the
  clicked result carries a leeway `id:id:…` column, the row's id value
  (`selection_id`) — a *value*, not an ordinal, so `{selection_id:UInt64}`
  cross-filters correctly regardless of node or ordering (the stable-key
  beachhead; a full key-column picker for ad-hoc results stays deferred,
  and `selection_id` tracks the last leeway click). Reads are gated
  per-panel: the dispatcher hands each channel a node-scoped signal view
  in which `selection` exists only if the cursor indexes that channel's
  node (unset `selection_node` matches, preserving pre-6c behaviour).
  Detail *follows* `selection_node` by default — clicking any panel
  retargets it to the right node's row — and an explicit Detail binding
  wins. The clamp is node-aware: out-of-range resets against the cursor's
  own result; a cursor whose node left the screen retargets home to the
  active node. Panels needed no changes — both the stamp and the gate
  live in the dispatcher, like the 5e writer stamp.

Mechanically, the pager/projector/schema syncs moved from Render's top
into their tabs, which since 6c render from their own (possibly bound)
frame view — the first per-tab state moves D2 anticipated.

Regression tests: the leeway id extraction, the dispatcher stamp
(node + id + provenance), the node-scoped read gate, the binding
lifecycle with lane GC and the frame swap, the dangling-binding
fallback, Detail's follow and its explicit-binding override, and the
node-aware clamp (bound-node clamp, vanished-node retarget, in-range
no-op). Live verification was initially deferred — the shared working
tree's Go↔Rust FFI pair was mid-flight in a concurrent session (a clean
pre-6c build failed to attach identically) — and completed 2026-07-13
once the pair settled: binding Table to a split CTE via the Graph
toggles renders the CTE's 50 rows under the "Table · recent" title
while the status bar keeps tracking the sink's 8; clicking a bound-Table
row retargets Detail to that node's row; the signals chrome shows the
`selection`/`selection_node`/`selection_id` triple written by the click
(typed, provenance `via table`, consecutive revisions), `selection_id`
carrying the row's leeway id value; an unbound Schema keeps showing the
active result throughout; and the bindings reset returns the sink and
sends the cursor home. Slice 6 is complete; the standing deferrals
(SD1, SD12, SD13, the D5 unification trigger, contracts-as-data, an
ad-hoc key-column picker for `selection_id`) keep their recorded
triggers.

### 2026-07-13 — The system graph: the Graph tab opens with the drawing

Observability chrome (SD7), not a semantics change: the Graph tab now
leads with a live layered drawing of the whole reactive surface — prelude
constants and signals (ellipses; unfilled ones tinted per D3) feeding the
split's query nodes and the panel-authored bands/raster nodes, nodes
feeding the panel tabs per their 6c resolution, and the store's
provenance drawing the panel→signal write-backs as accent edges, so the
reactive loop is visible end to end (and truthfully: a value the clamp
last wrote shows no panel edge). Rendered through the layeredgraph widget
(ADR-0069, Graphviz-in-WASM); the model is a pure per-frame projection of
existing state, and the layout caches on a topology fingerprint that
deliberately ignores value churn — a selection click never relayouts, a
Run, a bind, or a first write to a new signal does. Node labels carry no
live values (those stay in the Signals section) for the same reason.
Clicking a query node observes it; pan/zoom via the widget's view state.
Verified live: the split spine, the six labeled tab feeds, the write-back
edges appearing exactly when a panel becomes a signal's last changer, and
the relayout-on-bind. En passant the first mixed labeled/unlabeled edge
consumer surfaced a widget defect (unlabeled edges reading back
Graphviz's unexpanded `\E` default), fixed at the engine's parse seam.

### 2026-07-13 — Table pane leeway display modes (the options bar)

Presentation-side extension of the Table panel (slice 2), not a semantics
change: a collapsible **Leeway display** bar above the grid whose three
controls *combine* (they are orthogonal, not mutually-exclusive modes) to
reshape the same result through leeway's own structure —

- **row granularity** — *one grid row per DB row* (the columnar grid) vs
  *one grid row per tagged-value attribute* (the un-pivoted walk);
- **reveal support columns** — the machine-readable `card`/`len` structure,
  hidden by default;
- **reveal membership columns** — the set-membership encoding, hidden by
  default.

The bar appears only for a leeway-shaped result (a non-leeway aggregation or
join has no structure to reshape), so it doubles as the "this result is
leeway" affordance.

The three controls share one classification. A new
`streamreadaccess.ClassifyArrowColumns` walks the IR the schema-driven
Driver already builds and returns, per physical Arrow column, its section
(a tagged `SectionName` or a backbone `PlainItemType`), its display bucket
(value / support / membership — collapsing the dozen `ColumnRoleE` variants
and the IR sub-type), its backbone flag, and its collection shape. It reuses
the Driver's own name resolver (factored out of `prepareFromSchema`, so the
two cannot drift) but keeps *every* resolved column, including the
cardinality/length support columns the Driver consumes internally as cursors
and never surfaces. `CardDriver.ColumnClasses` caches it per schema — the
same single leeway-schema reconstruction point the Detail and Schema panes
read, so the whole app agrees on what each column is.

- **per-DB-row** is a pure column-visibility filter over the existing
  egui_table grid: value + backbone columns always show, support/membership
  show only when toggled, unrecognised columns (implicit `_`-columns,
  projected-in expressions) are treated as data and shown. One grid row still
  equals one DB row and the row-click → `selection` contract (SD8) is
  untouched. The zero-value default (both reveals off) drops the
  machine-readable encoding detail, so a leeway `SELECT *` reads as its
  values and backbone rather than the raw physical dump.
- **per-attribute** keeps the *same columns* as the per-DB-row grid but
  explodes each section down its own rows so every cell holds one scalar. A
  section with N attributes for a DB row occupies N stacked rows; a non-scalar
  (array/set) value column further explodes each item to its own row; sections
  un-nest independently, so cells align only *within* a section, never across
  them. No value repeats — the `#` gutter and the backbone columns show once on
  the DB row's top row (blank below), a per-attribute membership/support value
  shows once on its attribute's first row, array items fill straight down, and
  everything else is empty. The exploded value + backbone cells come from the
  Driver's walk (it owns the nested-array cardinality); the revealed
  membership/support columns are read raw per attribute from the batch — the
  same physical value the per-DB-row grid shows — so the sink does not
  implement MembershipSinkI (the Driver skips membership rendering). A row click
  selects the **source DB row** (`pageStart + entityIdx`, exact because the
  Driver walks one entity per Arrow row), so per-attribute rows cross-filter the
  app exactly as DB rows do.

Deliberately not built: section-grouped column *bands* / reordering in the
per-DB-row grid (a visibility filter in physical order — where a section's
columns are already contiguous — meets the ask without it).

Verified live against a leeway facts table (backbone + tagged sections +
verbatim memberships + cardinality/length support): the bar gates on
leeway-shape; the default grid shows backbone + values only; the reveal
toggles add the support/membership columns; the per-attribute view explodes
each section down its own rows (one scalar per cell, membership/support as raw
per-attribute columns aligned within the section, `#`/backbone once per DB
row); and a per-attribute row click — including a continuation row — drives the
Detail card to the right DB row. En passant a layout defect surfaced and was fixed — a
`c.Separator()` in the bar's horizontal control row is a *vertical* rule that
egui sizes to the available height, and inside the dock's unbounded-height
body `ScrollArea` it ballooned and pushed the grid off the bottom of the
pane; replaced with a fixed horizontal gap.

### 2026-07-17 — Editor delivery (design): exported delivery ops (amends slice-6 D5)

**The gap, by counterexample.** The tab registry fails its own dogfood
test for one class of pane: the built-in Snippets tab cannot be written
against the public contract it sits beside. Snippets is chrome that
*delivers into the editor* — Insert splices at the caret
(`TextEditFluid.InsertAtCursor`, ADR-0063), Replace swaps the whole
buffer, and both focus the Editor tab first. The activation is a
correctness step, not presentation: a hidden tab's body buffer is
discarded uninterpreted, so an unactivated insert is silently lost. All
three moves ride private instance state (the pending-snippet pair, the
pending dock activation, the unexported dock ids). The widget mechanism
is public egui2 API; the access path into *this* editor — its widget id,
its buffer — is not. A registered embedder tab gets the frame view (the
result snapshot, signal read/write) and none of this, so a snippet-like
pane — a saved-query library, a schema-driven query generator, an
affordance offering a rewrite — cannot be built outside the package.
Slice 6b's cross-repo proof was a read-only consumer, which is why the
gap stayed invisible; D5's boundary ("the non-tab core stays fixed: the
editor buffer and Run lifecycle, …") froze exactly the capability this
class needs.

**Decision: semantic delivery ops, exported on the instance.** Three
methods, op-shaped rather than state-shaped:

- `InsertSqlAtCaret(text)` — splice at the editor caret;
- `ReplaceSql(text)` — swap the whole editor buffer;
- `ActivateTab(id) error` — focus a dock tab by registry slug (an
  unknown slug errors, matching the registry's validation style).

The SQL ops bundle the Editor-tab activation: the visibility invariant
is the API's to keep, not each caller's to remember. Consumption is the
editor's existing pending contract, unchanged: applied at the next
editor render (one-frame latency), per-op last-write-wins within a
frame, Replace supersedes a same-frame Insert. Like the registry, the
ops are render-thread state — not safe for concurrent use. The pending
fields remain as the implementation; the Snippets tab rewires onto the
public ops, becoming the in-tree dogfood proof that 6b's read-only tab
could not be. Naming follows the `PersistSql` casing precedent.

**D5 narrows by one item; the rest holds.** The editor *buffer* leaves
the fixed core — writable through the delivery ops alone; the raw
buffer stays private, so callers cannot bypass the caret mechanics. Two
adjacent capabilities are deferred, each with a trigger: a `RequestRun`
twin (insert-and-run) waits for the first external pane that needs to
*execute*, not just deliver; a buffer *read* accessor waits for the
first transforming pane (read-modify-write) — the write ops don't need
one. Topbar, status bar, signal store: fixed as before.

**Rejected:**

- *A host-capability handle on the frame view* (a `TabFrame.Host`
  carrying the same ops): the scoping benefit is notional — every
  existing extension point already reaches the PlayApp by capture
  (`SetDetailContent` renderers, embedder `TabSpec` closures), and a
  closure could stash the handle anyway. It adds surface without
  preventing anything; instance methods match the established embedder
  idiom.
- *The buffer as a signal* (an `sql` pseudo-param over the store):
  insert-at-caret is an edit operation, not a value write; a param that
  unifies by name but must never ride the URL channel corrupts SD8's
  semantics; and the dedup/provenance chrome would present the buffer as
  something it is not.

**Delivery:** one slice — the three ops, the Snippets rewire, tests
(each op sets its pending plus the activation; the unknown-slug error;
Replace-supersedes-Insert preserved), and an embedder example in the
how-tos when the first external consumer lands.

### 2026-07-17 — Prior-art survey addendum: Malloy (the semantic-model inversion)

**Why this entry.** The external survey (§References) draws entirely on the
reactive-DAG lineage — incremental computation, reactive notebooks,
dashboards. It has no representative of the other post-SQL line, the
semantic-model languages; Malloy (malloydata.dev, from the Looker/LookML
lineage) is the entry examined here. It did not inform the original
decision; it is recorded after the fact because the contrast sharpens
premises this ADR otherwise states only positively (SD3, SD8, SD12, SD13).
No design change follows.

**What it is.** An open-source language for modeling and querying data: a
semantic model (`source:` carrying dimensions, measures, joins, views) plus
a query language over it, compiled to dialect SQL and pushed down to the
engine. Its documented targets (BigQuery, Postgres, DuckDB over
Parquet/CSV) do not include ClickHouse.

**The inversion.** Malloy and this ADR answer the same discomfort —
composable, inspectable analytics over a SQL engine — with opposite
artifact directions. Malloy makes the *model* the source of truth and SQL
the compiler output; `play` keeps the *SQL buffer* the artifact, with the
graph recovered by analysis and never authored beside the text (SD3). One
premise recurs independently on both sides, which is worth recording:
neither builds an executor. Malloy ships generated SQL to the engine; a
demanded node here fuses its unobserved ancestors into one pushed-down CTE
query (SD13).

**The rhymes.** Three load-bearing shapes of this ADR recur in Malloy from
the other direction — convergence, not influence: named intermediate
queries as first-class, individually queryable units (Malloy sources/views
≈ the node↔CTE isomorphism, SD13); an exploration UI derived from the
query structure rather than authored beside it (Malloy Composer ≈ the
panels); and named inputs threaded through queries (Malloy source
parameters ≈ SD8's signals — though Malloy's bind when a query is
compiled, while signals are written at interaction rate by panels, the
half Malloy-the-language does not attempt).

**What the language bet buys that this stance cannot.** Malloy's symmetric
aggregates make fan-out-safe aggregation over joins a guarantee of the
language, and a measure is defined once and reused across queries. Keeping
the buffer plain SQL forfeits both: a guarantee here reaches only as far
as static analysis of the SQL text sees. That is the honest cost of SD3,
now stated with a concrete witness.

**Why not adopted.** A language between the author and the engine is
precisely the dependency the buffer-is-the-artifact premise declines: the
pasted text would stop being the executable truth (SD3), and even *within*
SQL this ADR defers explicit authoring surfaces behind a failure trigger
(SD12). Where model-level semantics are wanted, the direction is tooling
beside the buffer, not a language above it — the pre-execute pass seam
(ADR-0108), column handles (ADR-0116), and leeway's plan-derived read-back
SQL (ADR-0066) are the distributed analogs. Should define-once-reuse
measures become a real need, the recorded direction is that pass/macro
seam, not a source language. Separately, ClickHouse is not a Malloy
target, so adoption was never live as an engineering option.

### 2026-07-22 — Param-pane signal writing (design): typed widgets become tier-aware writers (amends slice-5 D3; mechanics in ADR-0124)

A design amendment settled in dialogue (2026-07-22); the slice lands as its
own shipped Update. Slice-5 D3 decided "widgets stay prelude-authoring in
v1" and 5e delivered its "one coherent step" as the *raw* Signals editor
plus the Live toggle. The typed widget layer — the PARAMETERS pane of
ADR-0124, including the stem-folded range pickers — stayed welded to the
constants tier, which leaves the store without a typed human writer and
makes the pane's fill gesture a pin. The frictions that follow (pinning
silently shadows panel co-writers; a fully pinned buffer loses the Live
toggle — the dead end the `selection_country` fix worked around; the D3
unfilled-input hint points away from the typed control that could fill it)
are recorded with the mechanics in ADR-0124's same-day Update.

**Decision, at this ADR's level:** D3's prelude-authoring restriction is
superseded. The pane writes *both* tiers, and the tier is derived from the
buffer alone — a name with a `SET` is pinned (drift edits the prelude,
today's path), a name without one is live (drift is an ordinary
provenance'd store write, writer `param-widget`), with an explicit
per-claim pin/unpin gesture migrating a value between tiers. The two-tier
truth model (D1), the wire channel, Run resolution, the staleness witness,
and the history snapshot (D4) are all untouched: a live widget is just
another writer, so liveness, auto-run, and reproducibility compose with no
new store semantics. Two consequences worth naming here: a folded pair in
live mode emits both halves inside one frame, so the frame-snapshot rule
(5a) makes range moves atomic for every consumer; and the D3 empty-state
gains its fill affordance — the unfilled name's own typed widget, in the
pane, rather than a detour to the raw editor. The Signals editor remains
the fallback surface for names the buffer does not reference (panel-only
signals, seeding) and for conflict rows.

Deferred with triggers, recorded in ADR-0124: live relative-time
re-evaluation (a sliding `now()` is a wall-clock writer feeding the
auto-run loop — the emit-feedback class SD9's acyclicity guard does not
cover, so it waits on quantization plus a Live circuit-breaker witness) and
query-backed value-domain widgets.

### 2026-07-24 — Param-pane signal writing shipped; review remediations (memo key, emit drops, the Live breaker)

The same-day design Update is built; the pane's mechanics and its own test
inventory are recorded in ADR-0124's 2026-07-24 Update. At this ADR's level
what changed is that the store gained a second human writer — `param-widget`,
distinct from `signals-editor` — and nothing else: D1's tiers, the wire
channel, Run resolution, the staleness witness and D4's snapshot are all
untouched, and a live widget write is an ordinary provenance'd write that
flips the witness and auto-runs like any other. Live-verified end to end.

Three findings from the 2026-07-22 review land with it:

- **The memo key was delimiter-aliasable.** `compiledNode.key()` joined its
  components with `0x00`/`0x01` bytes. Signal values are arbitrary text —
  result-cell text reaches the store through `formatCell` — so a value
  spelling out those bytes forged an entry boundary, two distinct param sets
  could share one key, and a lane would serve the wrong cached result for one
  of them. Every component is now length-prefixed (`<len>:<bytes>`), which
  makes the encoding injective whatever the bytes are. Keys are in-memory
  only, so nothing had to be migrated. The no-params shortcut (`key() == SQL`)
  went with it: a bare SQL string could otherwise spell out a param-bearing
  key, which is the same aliasing one level up. Two tests that compared a
  lane's `servedKey` against bare SQL text now compare against `key()`.
- **A dropped emit was log-only.** `encodeSignalValue` declining a value's Go
  type left nothing on screen: the panel behaves as though it published and a
  reader keeps showing the previous value. The graph now carries one standing
  notice per name (name, Go type, writer, store revision), rendered in the
  Diagnostics tab and self-retiring when that name emits something encodable.
  A store write from another surface deliberately does not retire it — the
  emitting panel is still broken.
- **Live had no loop witness.** SD9's acyclicity guard constrains data edges
  (node reads node) and says nothing about emit feedback: a panel publishing
  a signal derived from a query that reads it. Write-dedup and frame
  quantization damp the settling case, but a query whose result moves its own
  input a little every run ratchets instead — each run legitimate on its own,
  which is why no per-frame gate can catch it. `shouldAutoRun` is unchanged;
  the frame that fires an auto-run now records it, and a streak of
  consecutive auto-runs on an unchanged buffer whose diverging names were all
  last written by a machine trips a breaker at 8: Live unchecks itself and the
  status bar names the cycling signals. Human writers (`param-widget`,
  `signals-editor`, `history`) never count, so a person driving a value fast
  is never mistaken for a loop; a human Run or re-checking Live resumes. The
  breaker is also the prerequisite ADR-0124 named for live relative time,
  which stays deferred.

A standing limitation, now written down rather than implied: emit feedback is
outside SD9's reach by construction, and the breaker bounds its cost rather
than preventing it. A query that feeds its own input still runs up to the
limit before Live gives up.

The itemised witness the breaker needs (`divergedSignalNames`) shares
`resolveSignalsNow` with `runSignalsDiverged`, so the breaker judges exactly
the values the staleness witness compares — the lockstep the reserved-String
default already required of the Run path.

Also shipped, from the same review: the Signals chrome marks `selection_id`
when its revision trails `selection`'s. It tracks the last *leeway* selection
by design (a click on an id-less result leaves it behind), which is invisible
without saying so — a cue in §SD7's register, not a warning.

Tests: the forged-separator and spelled-key cases on the memo key; the
emit-drop notice model (set, dedup per name, retire on the next encodable
emit of that name, and NOT on another surface's write); the breaker's witness
gate by gate (each machine writer, each human writer, one human among several
diverging names, an unheld name, nothing diverging), the streak tripping at
the limit, and resets on a human write, a buffer edit and a human Run; a
ratcheting self-feeding query against the capture server tripping it after
exactly the limit; and the `selection_id` cue appearing and clearing.

### 2026-07-27 — The tab strip carries the graph (design): pane titles gain eligibility and signal wiring; the accepting-panes filter is descoped

Three facts about a pane are computed today, purely and cheaply, and are
reachable only by opening that pane or the Graph tab: whether it can render
the result it would be handed (`AcceptForChannel`, SD6), whether it writes a
signal the current split reads (the write-back edges the system graph draws),
and which node feeds it (6c, already in the title). The dock strip is where a
person chooses a pane, and it carries none of this — sixteen tabs, one static
word each. This Update decides what the strip says, adds the menu that
carries the prose a title cannot, and records the filter the dock will not
grow.

**Decision — the title is the system graph projected onto one line.** 6c's
`boundTabTitle` grows from a binding decoration into a small closed mark
vocabulary: at most one mark per tab, in one slot, after the existing
`· node` suffix. In precedence order:

- **`-` — shape reject.** A shape-gated pane whose required channels reject
  the result it would be handed. It outranks the signal marks: a pane that
  cannot draw this result is not a control over it either.
- **`!` — blocked on you.** The pane writes a name the buffer reads that
  nothing has filled, and it can render. Interacting here is what unblocks
  the Run the gate currently refuses.
- **`*` — drives this query.** The pane writes a name the buffer reads, so
  interacting re-filters rather than merely re-selects.
- **a notice.** Reserved for chrome with something to report — Diagnostics: a
  failed run, a truncation, a standing emit drop. Chrome is not shape-gated,
  so it does not contend with the marks above, and it shares the `!` glyph
  with blocked: both mean "attention here", the strip has room for one
  attention class, and no tab can hold both (a notice is chrome's, and chrome
  declares no writes).

  A skipped pre-execute pass is deliberately *not* among them. Its trace is
  demand-driven by design — `rewriteTraceFor` memoises a full client-side
  rewrite so that a session with neither the Passes nor the Diagnostics tab
  open never pays for it — and reading it from the title path would put that
  cost on every session. It is the same hazard as demanding a lane, in a
  different resource, and it joins the notice if the trace ever becomes a
  per-frame product.

The glyph set is ASCII, settled by the running app rather than on paper. It
was first specified as glyphs this app paints elsewhere (`●`, `⚠`, `×` in the
Graph view), and two rounds of looking moved it:

- `×` lands one space from the dock's per-tab close glyph, where a second
  ✕-shape reads as a second close button.
- The app's SVG export does not carry non-ASCII glyphs through reliably. `●`
  and `✓` paint correctly in the live framebuffer and come out as tofu in an
  exported capture — so a non-ASCII mark would be absent from precisely the
  artifacts that get shared, including the scripted screenshots. `→` remains
  the one glyph the endpoint switcher records as genuinely missing from the
  font.

Recorded because the first version of this entry got it wrong: an SVG capture
was read as evidence that `●` renders as tofu *live*, and an inspection-port
screenshot of the real framebuffer showed it painting correctly. The
conclusion (ASCII) survived; its reason did not. A capture path is not the
app.

**Mark only where the bit varies.** Table, Projection, Detail and Schema
accept any schema; a mark that is always on informs nobody and widens every
tab. `TabSpec` gains **`ShapeContract bool`** — "my rejection is about the
result's column shape, so it is worth advertising" — true for Timeline,
World, Kanban and Network, false for the universal panes, whose rejections
are about interaction state ("select a row") rather than shape. Rejected:
typing the rejection on `PanelI` (a reject-kind return beside the reason).
It is the more honest model, but it widens the interface every embedder
implements to serve one consumer; the trigger to revisit is a second
consumer needing the distinction.

**`TabSpec` also gains `Writes []SignalID`** — the names a pane may publish.
The declaration lives there rather than on `PanelI` because the Map writes
`vp_*` and is not a `PanelI` at all (it renders its driver directly, 5c).
Declared rather than observed: provenance (`signalWriterFor`, already the
source of the system graph's write-back edges) knows a writer only after the
first interaction, so the World tab would be marked a control only once the
user had found the loop unaided. The two must agree, and the declaration
also lets the drawing show a write-back before it happens — a follow-on, not
part of this decision.

**Two obligations follow, both new load on existing contracts.**

- `AcceptForChannel` is documented pure; the strip makes it hot. It moves
  from once per visible pane per frame to once per registered tab per frame,
  hidden tabs included. Every implementation today is a schema scan and
  stays well inside that, but "cheap enough to run per tab per frame" now
  belongs in SD6's contract text rather than in the implementations' good
  behaviour.
- **The title path must not demand** (SD2). Network's required channel is
  the `edges` node; Kanban's lanes and the Timeline's bands are theirs.
  Asking a lane whether it could fill a channel would execute a query every
  frame for a hidden tab. Channels fed by a named node therefore get a
  *structural* verdict from the split — is the node present — and never a
  schema verdict. The strip says less about those panes than about
  frame-fed ones, which is the honest amount: their shape is unknown until
  something runs.

**The menu carries what a title cannot.** The dock ships titles as a plain
`[]string` with no tooltip and no styling, so a mark is a scent and nothing
more. A topbar `MenuButton` — fixed label, since a dynamic one shifts its
derived id and drops menu state — lists the panes for the current result in
two groups:

- *Shows this result*: one row per result pane, carrying the node that feeds
  it (when a binding or the Detail follow points it off the active node) and
  its verdict. An accepting row activates the pane on click; a rejecting row
  shows the same reason string the pane body would, and still activates, so
  the contract help stays one click away instead of being hidden behind a
  pane the menu just advised against.
- *Drives this query*: the panes whose declared writes meet the names the
  buffer reads, naming the signals, with the unfilled ones marked.

The drive relation reads the BUFFER's `{name:Type}` slots, not the last
split's `Reads`. That was specified the other way round and building it
showed why it cannot be: a Run refused for an unfilled input never produces
a split, so the pane that writes the missing name — the Map, for a `{vp_*}`
buffer — would have gone unmarked in precisely the state where pointing at
it is the whole point. The buffer's slots are also what the Run gate judges
(`unfilledInputs`), so the mark and the refusal cannot disagree. The split
keeps the structural verdict for channels filled by a named node, which is a
question about CTEs rather than about signals.

Activation goes through the existing `pendingDockActivate` seam. The menu
hides nothing, moves nothing, and reuses the verdicts the titles computed
this frame.

**Descoped — a filter that shows only accepting panes.** The obvious
affordance, a checkbox that drops non-accepting tabs, is destructive in this
substrate and destructive silently. Go is authoritative about which tabs
exist and the dock reconciles by `retain_tabs` + `push_to_first_leaf`
(the EGUI_DOCK apply code): a tab withheld for one frame loses its position
in the persisted `DockState`, and unhiding pushes it into the *first* leaf.
Detail lives in the side leaf and Preview in the preview leaf by design, so
one toggle-and-back collapses the arrangement into the editor leaf — and a
filter is a control people flip casually. Two further edges: `ActivateTab`
resolves its slug against the registry, so a delivery op aimed at a
filtered-out tab succeeds in Go and finds nothing in Rust (the snippet
Insert would land nowhere); and a `BOXER_PLAY_FOCUS_*` knob naming a
filtered-out tab would capture a different pane with no error.

The semantics are wrong twice over as well, independently of the substrate.
Interaction-gated panes must never be filtered — hiding Detail until a row
is selected removes it exactly when the click is about to need it — and
before the first Run every pane rejects, so the filter's honest first state
is an empty dock.

Non-destructive hiding means teaching the interpreter to remember a hidden
tab's surface/node/index and restore it there, since `egui_dock` has no
hidden-tab concept; the trigger to spend that is the menu shipping and
people still asking for fewer tabs rather than for faster navigation. Two
cuts stay available meanwhile, neither needing the substrate: the pane set
as an applet-time property (`TabRegistry.Remove` before the freeze, which is
what the ADR-0132 chrome already does for the editor tab), where a saved
query's pane selection honestly belongs; and, if a live gesture is ever
wanted, a one-shot "rebuild the layout for this result" button that admits
it re-lays-out rather than presenting itself as a view filter.

Deferred with triggers: dock tab tooltips, which would let the strip carry
the reject prose directly — an IDL argument plus interpreter work, waiting
on evidence that the menu is not where that prose belongs. And the
predictive write-back edges in the system graph, which the `Writes`
declaration enables and which wait on the declaration existing.

What lands first: the verdict as one pure function over (spec, frame
schema, split, signals, bindings), unit-tested the way `boundTabTitle` is,
then the marks, then the menu over the same verdicts. The verdict and the
marks are built and verified against the live framebuffer over a two-node
split reading `{selection_country:String}`: `Timeline -`, `Kanban -` and
`Network -` (no `_tl_time`, no `lane`+`title`, no `edges` CTE) beside
`World *` (a text column it can draw, and it writes the name the query
reads), with Table, Projection, Schema, Map and the chrome tabs unmarked —
the facts this entry set out to surface, and nothing more.

The menu is built too, over the same verdicts, and two of its rows read
better for having been looked at: a pane in both groups printed its signal
line twice until each group was made to print only its own payload, and the
drive relation moved from the split to the buffer for the reason above.

One live question is still open, deliberately: strip churn. The
referenced-name set refreshes post-debounce, so typing a `{name:Type}` slot
flips a mark mid-edit — correct as feedback, possibly jittery as layout.
Whether the mark needs a fixed-width slot is a question for use, not for
this entry.

### 2026-09-19 — Contributed snippet libraries: the Snippets tab becomes instantiable

**The gap.** The 2026-07-17 delivery ops let an *embedder* — an app that
constructs a `PlayApp` and drives its tab registry — build a snippet-class
pane of its own, and one consuming repository did. A repository that mounts
play as it is has no `PlayApp` in hand: the launcher constructs it at mount.
Its only route to "our tables, one click from the editor" was a whole
embedding app, or putting its table names into this repository's corpus —
the thing the delivery ops were exported to avoid.

**The seam.** `play.RegisterSnippetLibrary(SnippetLibrary)` — tab id, frozen
dock id of 64 or above, title, and a doc of a help book — is called at init,
the way a book or a pass is registered, and every window opened afterwards
gains one tools-zone tab per library beside the built-in Snippets tab.
Registration validates and refuses a second claim on a tab id or a dock id. A
library whose tab cannot be added to a particular window — an embedder's own
tab already holds the dock id — is skipped there rather than failing the
window.

**It is the same pane, not a second one.** The built-in tab's state moved
off `PlayApp` into a `snippetPane` — a parsed, shared, immutable
`snippetSource` plus the per-window filter state — and the built-in library
is that type's first instance. A contributed library therefore has the
filter, the selectivity meter, the SQL-only Insert/Replace gate and the
delivery path the built-in has, by construction rather than by copy; the
embedder-side copy that predates this has the buttons and not the filter.
Widget ids derive from the pane's key, and the built-in's key reproduces the
strings it used before, so its egui state survives the change.

Held by `play_snippet_libraries_test.go`: registration's refusals, a
registered library appearing in windows opened after it and not before, in
the built-in's zone, and a contributed source parsing, listing sections and
answering a search.

**The tab says it was contributed.** `TabSpec.Contributed` is set on every
library's tab, because an embedder that attenuates play's surface names the
built-in slugs it means to drop and a contributed slug belongs to another
repository. Without the mark there is no name to remove the pane by, which is
how sqlapplet's applet windows first showed a host's library beside a query
they cannot edit (ADR-0132 Update 2026-09-19).

### 2026-12-22 — The marks and the *Panes* menu give way to a list in play's own window

ADR-0436 (proposed) §SD6 puts a list of the views beside the result. In a
window that has the list, the shape mark and the signal marks of the
2026-07-27 update are words in it, the *Panes* menu is gone, and the strip
holds only the views that are open. The verdicts are the same ones: the list
reads the rows the menu read (`paneRows`). The filter to accepting panes,
descoped there because a tab that reappeared lost its place, stays descoped for
another reason: a view that does not fit is what teaches its format. A play
embedded without the list keeps the strip and the marks of that update.

## References

Internal:

- [The play architecture](../explanation/play-architecture.md) — the
  explanation-page snapshot of the shape this ADR's Updates arrived at
  (orientation only; this ADR stays the record).
- [ADR-0096](0096-play-geo-raster-map-panel.md) — the geo-raster Map panel whose
  reserved-param channel, panel-local lane, supersession, and `contentVersion`
  this generalizes (its SD1/SD2/SD9 become the general case).
- [ADR-0094](0094-keelson-introspection-tables.md) — the in-process `/query`
  endpoint `play` reads.
- [ADR-0043](0043-imzero2-timeline-widget.md) — the Timeline whose `Mode/Reject`
  contract becomes the panel `Accept` contract.
- [ADR-0002](0002-nanopass-discipline.md), [ADR-0006](0006-nanopass-environment-and-first-class-pass.md),
  [ADR-0084](0084-nanopass-antlr-dfa-cache-bounding.md) — the nanopass substrate
  the splitter and per-node compiler use.
- [ADR-0057](0057-demo-registry-and-drivers.md) — the screenshot-tour path any
  new panels must remain capturable through.
- `apps/play/play_store.go`, `play_querystate.go`, `play_timeline.go`,
  `play_timeline_bands.go`, `play_param_inject.go`, `play_map.go` — the seams
  re-read by this model.

External prior art (the survey that informed the decision):

- Mokhov, Mitchell, Peyton Jones, *Build Systems à la Carte* (ICFP 2018) —
  scheduler × rebuilder decomposition; **minimality** and **early cutoff** as
  named properties; suspending scheduler + verifying trace (SD4).
- Satyanarayan et al., *Reactive Vega: A Streaming Dataflow Architecture for
  Declarative Interactive Visualization* (InfoVis 2015) — interaction events as
  first-class streaming sources; **signals**; linked-view brushing (the signal
  model, SD8).
- Observable reactive runtime — a dependency graph evaluated in dataflow order;
  promise/generator-aware; `viewof` producer/consumer duality (SD5, the panel
  duality).
- Hammer et al., *Adapton: Composable, Demand-Driven Incremental Computation*
  (PLDI 2014) — inner computations vs outer **observers**; demanded computation
  graph; dirty-then-reclean-on-demand (SD2).
- `salsa` (Rust; powers rust-analyzer) — memoized queries over inputs;
  **revisions** and red/green validation (SD4, SD10).
- Budiu et al., *DBSP: Automatic Incremental View Maintenance for Rich Query
  Languages* (VLDB 2023) — operator-level IVM; the forward-path reference
  deliberately **not** adopted (SD1).
- Elastic **Kibana** — the mature at-scale comparison (§Alternatives): the
  `expressions` pipeline (pure serializable per-panel dataflow), the embeddable
  framework + unified search (RxJS push, one global context), UI-Actions triggers
  (`VALUE_CLICK` / `SELECT_RANGE` / `APPLY_FILTER`) + drilldowns, and Controls
  (chained controls = a dependency edge). The global-bus ceiling and eager-push
  gate are what this ADR's fine-grained, demand-driven DAG avoids.
- **Grafana** dashboard variables — the model SD8 reduces to: a typed,
  dashboard-scoped input referenced by name across panels. Our unbound params
  *are* this, with no separate declaration step (the reference is the
  declaration).
- **Hex** — our model shipped as a product: a reactive cell-DAG over SQL with
  dependency inference from references, input-parameter cells (= unbound params), a
  Graph view, per-cell "View compiled", query caching + staleness, and **chained
  SQL** (same-connection cells fused into pushed-down CTEs) — the node↔CTE
  isomorphism of SD13, run in the execution direction. The strongest validation and
  the source of SD13.
- **marimo** — open-source reactive Python notebook that builds its dataflow graph
  by static analysis of variable references; corroborates dependency-inference +
  downstream-only re-execution as the reactive-notebook consensus.
- **Apache Superset** cross-filtering + native-filter scoping — the closest prior
  art to scoped panel-to-panel linking; confirms scope is essential but pays for a
  scoping subsystem because filters are injected by column/dataset matching, not
  referenced (§Alternatives). The thing it builds, our reference graph gives free.
