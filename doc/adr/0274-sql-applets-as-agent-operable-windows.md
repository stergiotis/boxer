---
type: adr
status: proposed
date: 2026-10-03
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0274: SQL applets as windows an agent can operate

## Context

An SQL applet ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md)) is a
Markdown document whose SQL fence defines a curated, parameterised query,
published as its own app. Each applet gets a manifest and an attenuated window
embedding `play` without its SQL editor or authoring chrome, keeping only its
parameter strip and the result panes declared in its frontmatter. Built-in books
ship several dozen applets, and the applet store holds user-saved ones.

The chat coordinator ([ADR-0265](./0265-chat-app-over-retained-model-calls.md)
§SD6) operates windows through each app's operations catalog
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).
`play` serves a full catalog covering state, parameters, signals, runs, results,
and panes under agent execution limits
([ADR-0270](./0270-play-operations-catalog-and-agent-limits.md)). Before this
proposal, minted applet windows served no catalog at all: ADR-0270 wired the
catalog only on play's own launcher. A model could find an applet with
`describe_app` and open its window, then do nothing inside it except copy its
SQL into a full play window, losing the fixed query buffer, pruned panes, and
published security class.

Even inside `play`, parameter and signal metadata exposed to models was
incomplete. `get_state` initially returned only each parameter's ClickHouse
type, tier, and text value, plus each signal's value and writer. Metadata that
play's parameter widgets and signal declarations already tracked (dropdown enum
options, unfilled required inputs, paired controls, signal types, and pane
ownership) did not reach the model, forcing models to guess values and learn
from failed runs.

## Design space (QOC)

**Question.** How should an agent inspect an applet, fill its inputs, run it,
and read its results without breaking the applet's fixed definition?

**Options.**

- **O1:** applet windows serve play's operations catalog, restricted to
  operations appropriate for a fixed query.
- **O2:** applet windows implement a separate, applet-specific operations
  catalog.
- **O3:** applet windows serve no catalog; the coordinator copies an applet's
  SQL into a regular play window.

**Criteria.** Single semantics for parameters, signals, runs, and agent limits
everywhere play's engine runs; preservation of the applet's fixed buffer,
pruned panes, and security class; minimal duplicate code to maintain and review.

O1 satisfies all three criteria because play's handlers act directly on the
embedded play instance. O2 duplicates handlers and risks behavioral drift. O3
requires no new code, but discards the fixed definition and security class that
make an applet distinct from a scratchpad.

## Decision

We will expose play's operable operations subset on minted applet windows,
widen play's `get_state` parameter and signal reporting (for both play and
applets) to match what play's widgets and signal declarations track, and decide
whether applets also need a dedicated `get_definition` query.

### SD1 — An applet window serves play's operable catalog subset

Play's operations act on the embedded `PlayApp` instance. Play exports the
operable subset (`play.OperableOperations` and `play.OperableResources` in
[`apps/play/play_operable.go`](../../apps/play/play_operable.go)), along with
`PlayApp.ServedOperations` and `PlayApp.FrameServed`, shared between bundle
views ([ADR-0288](./0288-adhoc-bundles-datasets-published-with-the-applet-that-reads-them.md)
§SD8) and minted applets
([`apps/sqlapplet/sqlapplet_app_ops.go`](../../apps/sqlapplet/sqlapplet_app_ops.go)).
Every minted applet manifest declares this shared static catalog and serves it
over its embedded play instance.

Served in an applet (`play.OperableOperations`):

- **Core operations:** `get_state`, `describe_result`, `sample_rows`,
  `list_history`, `list_panes`, `run`, `cancel_run`, `set_param`, and
  `show_pane`.
- **Pane operations:** read, option, and selection operations across the result
  panes declared in `operablePanes` (`get_table`, `set_table_options`,
  `get_map`, `set_map_view`, and peers). Because one static catalog is shared
  across all minted applets, operations for panes pruned by an applet's `tabs:`
  frontmatter are reported unavailable and refused at call time with the reason.

Not served in an applet:

- **`set_sql`, `bind_pane`, `bind_dataset`, `publish_result`, and bundle
  management:** the SQL buffer, pane bindings, and dataset wiring belong to the
  applet's fixed definition. Writing a different query is play's role.
- **Authoring and diagnostic tools:** snippets, SQL function lookup, schema
  inspection, `validate_sql`, `trace_rewrite`, `explain_sql`, `sql_flow`,
  completion, `list_datasets`, `query_state`, `query_machine`, `get_detail`,
  and Projection compute/publish commands.
- **`set_signal`:** excluded from `OperableOperations` (see Q2).

ADR-0270's agent execution limits apply unchanged: an agent's `run`, and any
Live rerun following an agent write, must classify as a read and target only
granted destinations. An applet whose security class is not read cannot be run
by an agent. `FrameServed` manages the agent-driven window mark before and after
each frame (ADR-0270 §SD3), while embedder windows keep `gestureCtx == nil` per
ADR-0270 §SD6; person gestures inside an applet continue to apply directly
without routing through the catalog.

### SD2 — `get_definition`: the applet as fields

*Unimplemented; open for decision on whether to build or drop.*

As proposed, a `get_definition` query returns an applet's metadata without
running it: slug, book, title, summary, security class, endpoint, declared
tabs, datasets read, SQL text, parameter slots (with widget kind and options
from SD3), and signals read by the SQL. Built-in book applets are trusted
build text (like play's snippets in ADR-0270, 2026-10-02 update), while
user-saved store applets are delimited as untrusted content (ADR-0269 §SD7).

Because `describe_app`, per-applet help pages, and `get_state` already expose
the SQL, parameters, signals, destination, and panes, review should decide
whether a dedicated `get_definition` query still justifies its extra contract.

### SD3 — Parameters and signals as play's widgets know them

`get_state` ([`apps/play/play_ops.go`](../../apps/play/play_ops.go),
[`apps/play/play_ops_state.go`](../../apps/play/play_ops_state.go)) reports
expanded metadata in both `play` and applets:

- **Per parameter (`ParamState`):** besides `Name`, `Type`, `Tier`, and
  `Value`, it reports `Widget` (`"text"`, `"enum"`, `"range"`,
  `"datetime pair"`, or `"expr"`), `With` (the paired parameter name for a
  range or datetime pair), and `Options` (`Value` and optional `Label` from
  `-- play: enum` hints). It also reports `Unfilled` (whether a run still
  requires a value), `Default` (the prelude default restored by Reset), and
  `Moved` (whether the current value differs from `Default`).
  `PlayState.ParamNote` reports parameter-block near-miss notes (half-pinned
  ranges, orphan enum or expr hints, and type mismatches). `ParamState` does
  not report numeric range bounds.
- **Per signal (`SignalState`):** besides `Name`, `Value`, and `Writer`, it
  reports `Held`, `Read` (whether the buffer reads it), and `Types` (all types
  the buffer and panes read it as). It also reports `Conflict`, `Pinned`,
  `Unfilled`, `Lags`, `Revision`, `Pane` (the publishing pane, if any), and
  `Refused` (why `set_signal` refuses it, if it does).

In `set_param`, validation (`refuseParamValue`) checks `"enum"` slots against
their declared options and returns a plain refusal error listing the allowed
values. General type validation and structured `next` refusal objects (as in
ADR-0265's 2026-10-02 update) remain unimplemented. `run` refuses while any
required input is unfilled and names the missing inputs.

### SD4 — Finding an applet ✓

`describe_app` with a `search` argument locates SQL applets by title, summary,
or keyword while omitting them from the unfiltered app listing (ADR-0269,
2026-10-03 update). The coordinator system prompt
([`apps/chat/prompts/coordinator.md`](../../apps/chat/prompts/coordinator.md))
instructs the model to discover applets this way. A `keelson('applets')`
introspection table is deferred (SD6).

### SD5 — The coordinator

No new fixed coordinator tools are added: `describe_app`, `open_window`, and
`call_operation` operate applets identically to `play`. The coordinator prompt
already explains that SQL applets are saved, parameterised queries discovered
via `describe_app` search; referencing `get_definition` remains pending SD2's
outcome.

### SD6 — Deferred, recorded

- **`keelson('applets')`:** an introspection table listing all applets for SQL
  queries as well as agents.
- **Opening an applet with pre-filled inputs:** a launch configuration carrying
  initial parameter values ([ADR-0135](./0135-app-launch-requests.md)).
- **Handing back full applet results as data:** returning a published dataset or
  data handle beyond `sample_rows`'s 50-row / 8 KiB cap.

## Open questions

- **Q1 (Typed tools per input):** the coordinator could synthesize a typed tool
  per applet input (`w<window>_param_<name>`) with JSON schema constraints from
  each slot's type and enum options, similar to `BOXER_CHAT_OPERATION_TOOLS`.
  *Recommendation: defer.* SD3 exposes widget kinds and enum options in
  `get_state`, and `set_param` enforces enum membership; per-input tools would
  mutate the tool list across turns, which the agent-operations trial measured
  as harmful for prompt caching and reliability.
- **Q2 (Signal writes in an applet):** `play` already refuses agent writes to
  pane-owned output signals (`paneOutputRefusal` in
  [`apps/play/play_signal_decl.go`](../../apps/play/play_signal_decl.go)), and
  `play.OperableOperations` excludes `set_signal` altogether (agents drive
  applet inputs through `set_param` and pane selection operations such as
  `select_network_node` or `select_treemap_node`). *Open decision:* confirm
  keeping `set_signal` omitted from applets, or add a filtered `set_signal` for
  non-pane live inputs read by the applet's SQL.

## Alternatives

- **O2 (A separate applet catalog):** rejected because duplicating play's
  handlers invites drift in parameters, signals, and execution limits.
- **O3 (Copy SQL into play):** rejected as the primary path (kept as a manual
  fallback) because it drops the applet's fixed buffer, pruned panes, and
  published security class.
- **Expose `set_sql` in an applet:** rejected because rewriting the buffer turns
  an applet into an arbitrary play session under the applet's manifest and
  invalidates its declared security class.

## Consequences

### Positive

- Agents operate curated applets as intended (filling parameters, running, and
  reading results) without rewriting SQL.
- Parameter semantics, pane operations, and agent execution limits stay unified
  across `play`, bundle views, and minted applets via `play.OperableOperations`.
- SD3 improves `play` itself by giving models enum options, paired-widget
  metadata, and unfilled-input flags before calling `set_param` or `run`.

### Negative

- `play.OperableOperations` becomes a shared contract across play, bundle views,
  and applets; adding a pane operation in play requires classifying it as
  offered or excluded (`TestOperableSubsetCoversEveryPaneOperation`).
- Non-read applets remain discoverable via `describe_app` but refuse agent
  `run` calls with their security class.

### Neutral

- Applet Markdown documents and frontmatter require no changes.

## Verification plan — Tier 1

- **Default `go test`:** [`apps/sqlapplet/sqlapplet_app_ops_test.go`](../../apps/sqlapplet/sqlapplet_app_ops_test.go)
  verifies that every minted applet registers `play.OperableOperations` without
  `set_sql` or `publish_result` and reports operations unavailable before mount.
  [`apps/play/play_ops_state_test.go`](../../apps/play/play_ops_state_test.go)
  verifies `ParamState` / `SignalState` fields and `set_param` enum refusals.
  Additional tests are needed if `SD2` (`get_definition`), structured `next`
  refusals, or `Q2` signal writes are built.
- **Scene lane (pending):** a scripted-model coordinator scene discovering a
  book applet with an enumerated parameter via `describe_app`, opening it with
  `request_access`, calling `set_param`, `run`, and `sample_rows`.
- **Failure conditions:** an applet serving no catalog fails the registration
  test; leaking `set_sql` or `publish_result` fails the subset test; an
  unclassified pane operation fails `TestOperableSubsetCoversEveryPaneOperation`.

## Milestones

- **M1 — Play operable subset wired into applets (SD1).** Shipped via
  ADR-0288 §SD8 (`play.OperableOperations`, `ServedOperations`, `FrameServed`,
  and [`apps/sqlapplet/sqlapplet_app_ops.go`](../../apps/sqlapplet/sqlapplet_app_ops.go)),
  excluding `list_datasets`, `query_state`, `query_machine`, `set_signal`, and
  person-gesture routing.
- **M2 — `get_definition` query (SD2).** Unimplemented; open for review on
  whether to build or drop.
- **M3 — Parameter and signal state plus `set_param` validation (SD3).**
  `ParamState`, `PlayState.ParamNote`, `SignalState`, and enum refusal are
  implemented in [`apps/play/play_ops_state.go`](../../apps/play/play_ops_state.go);
  non-enum type checks and structured `next` refusals remain unbuilt.
- **M4 — Coordinator prompt and scripted scene (SD4, SD5).** `describe_app`
  search and coordinator prompt entry (SD4) are implemented; the scripted-model
  applet scene remains unbuilt.

## Status

Proposed (awaiting review by the code owner, with Q1, Q2, and SD2 open).
Partially implemented and reconciled with shipped code: `SD4` is complete, and
`SD1`'s catalog wiring shipped via accepted ADR-0288 §SD8 using
`play.OperableOperations` (without `list_datasets`, `query_state`,
`query_machine`, `set_signal`, or person-gesture routing). `SD3`'s `ParamState`,
`PlayState.ParamNote`, `SignalState`, and enum refusal in `set_param` are
implemented without range bounds, non-enum validation, or structured `next`
objects. `SD2` (`get_definition`) and the scripted-model applet scene (`M4`)
remain unimplemented.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0132](./0132-sqlapplet-sql-defined-applets.md): SQL applets, their Markdown format, and attenuated windows.
- [ADR-0288](./0288-adhoc-bundles-datasets-published-with-the-applet-that-reads-them.md): ad-hoc bundles and `play.OperableOperations` (§SD8), which minted applets share.
- [ADR-0270](./0270-play-operations-catalog-and-agent-limits.md): play's operations catalog, agent execution limits, and §SD6 gesture routing (unchanged for embedders).
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md): app operations contract, untrusted content delimiting, and `describe_app` search.
- [ADR-0265](./0265-chat-app-over-retained-model-calls.md): chat coordinator operating windows.
- [ADR-0124](./0124-play-param-editing-widgets.md) and [ADR-0187](./0187-play-sql-expression-parameters.md): parameter editing widgets and SQL-expression parameters.
- [ADR-0097](./0097-play-reactive-query-graph.md): reactive query graph and signals.
- [ADR-0135](./0135-app-launch-requests.md): launch requests for SD6's pre-filled opening.
