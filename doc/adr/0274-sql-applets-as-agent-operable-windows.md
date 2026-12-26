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
ship several dozen applets, the applet store holds user-saved ones, and browser
tabs may fetch origin-served ones ([ADR-0299](./0299-sql-applets-a-tab-loads-from-its-origin.md)).

The chat coordinator ([ADR-0265](./0265-chat-app-over-retained-model-calls.md)
§SD6) operates windows through each app's operations catalog
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).
`play` serves a full catalog covering state, parameters, signals, runs, results,
and panes under agent execution limits
([ADR-0270](./0270-play-operations-catalog-and-agent-limits.md)). Before this
decision, minted applet windows served no catalog at all: ADR-0270 wired the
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

- **O1:** applet windows serve play's operable operations subset, extended with
  `get_definition` and a filtered `set_signal` for live inputs read by the
  applet's SQL.
- **O2:** applet windows implement a separate, applet-specific operations
  catalog.
- **O3:** applet windows serve no catalog; the coordinator copies an applet's
  SQL into a regular play window.

**Criteria.** Single semantics for parameters, signals, runs, and agent limits
everywhere play's engine runs; preservation of the applet's fixed buffer,
pruned panes, and security class; minimal duplicate code to maintain and review.

O1 satisfies all three criteria because play's handlers act directly on the
embedded play instance while applet-specific guards (`get_definition` trust
classification and `set_signal` SQL filtering) stay in a thin wrapper. O2
duplicates handlers and risks behavioral drift. O3 requires no new code, but
discards the fixed definition and security class that make an applet distinct
from a scratchpad.

## Decision

We expose play's operable operations subset on every minted SQL applet window,
add `get_definition` (trusted for committed books, untrusted for store and
origin documents) and a filtered `set_signal` for unpinned live inputs read by
the applet's SQL, widen play's `get_state` parameter and signal reporting (for
both play and applets) to match what play's widgets and signal declarations
track, and wire discovery and guidance into the chat coordinator.

### SD1 — An applet window serves play's operable catalog subset plus applet operations ✓

Play's operations act on the embedded `PlayApp` instance. Play exports the
operable subset (`play.OperableOperations` and `play.OperableResources` in
[`apps/play/play_operable.go`](../../apps/play/play_operable.go)), along with
`PlayApp.ServedOperations`, `PlayApp.FrameServed`, `PlayApp.PrimeBuffer`,
`play.SetSignalSpec`, and `play.PaneOutputRefusal`. Minted applets
([`apps/sqlapplet/sqlapplet_app_ops.go`](../../apps/sqlapplet/sqlapplet_app_ops.go))
wrap that shared subset and add two applet-specific operations (`get_definition`
and filtered `set_signal`), while bundle views
([ADR-0288](./0288-adhoc-bundles-datasets-published-with-the-applet-that-reads-them.md)
§SD8) continue to wrap `play.OperableOperations` unchanged.

Served in an applet:

- **Core operations (`play.OperableOperations`):** `get_state`,
  `describe_result`, `sample_rows`, `list_history`, `list_panes`, `run`,
  `cancel_run`, `set_param`, and `show_pane`.
- **Applet operations:** `get_definition` (SD2) and filtered `set_signal`.
  `set_signal` shares play's `SetSignalArgs` schema, version, effect, and
  `signals` resource write, restricted for non-person writers to unpinned live
  signals actually read by the applet's SQL. When the SQL reads `selection` or
  any unpinned companion (`selection_key`, `selection_id`, `selection_node`),
  `set_signal` also accepts `selection` to pick a row of a visible result and
  stamp its companions via play's strict `setSelectionFrom`. Pinned parameters
  are refused in favour of `set_param`, pane-owned outputs (`tl_from`,
  `vp_min_x`, `gv_selection`, and peers) are refused naming the pane's command,
  unread names are refused listing the settable signals, and applets whose SQL
  reads no settable live signals report `set_signal` unavailable.
- **Pane operations (`play.OperableOperations`):** read, option, and selection
  operations across the result panes declared in `operablePanes` (`get_table`,
  `set_table_options`, `get_map`, `set_map_view`, and peers). Because the
  catalog is shared across minted applets, operations for panes pruned by an
  applet's `tabs:` frontmatter are reported unavailable and refused at call time
  with the reason.

Not served in an applet:

- **`set_sql`, `bind_pane`, `bind_dataset`, `publish_result`, `delete_signal`,
  and bundle management:** the SQL buffer, pane bindings, and dataset wiring
  belong to the applet's fixed definition. Writing a different query is play's
  role.
- **Authoring and diagnostic tools:** snippets, SQL function lookup, schema
  inspection, `validate_sql`, `trace_rewrite`, `explain_sql`, `sql_flow`,
  completion, `list_datasets`, `query_state`, `query_machine`, `get_detail`,
  and Projection compute/publish commands.

Because an applet's SQL is fixed at mount with no editor typing to debounce,
`NewEmbedded` calls `PlayApp.PrimeBuffer` immediately after construction so
`get_state`, `set_param`, and `set_signal` see the document's parameter slots
and signal types from the first frame. The applet catalog also forwards
`LabelFor` from `PlayApp.ServedOperations` so sealed or confined applet results
propagate confinement to the agent dispatcher.

ADR-0270's agent execution limits apply unchanged: an agent's `run`, and any
Live rerun following an agent `set_param` or `set_signal`, must classify as a
read and target only granted destinations. An applet whose security class is not
read cannot be run by an agent. `FrameServed` manages the agent-driven window
mark before and after each frame (ADR-0270 §SD3), while embedder windows keep
`gestureCtx == nil` per ADR-0270 §SD6; person gestures inside an applet continue
to apply directly without routing through the catalog.

### SD2 — `get_definition`: the applet as fields ✓

`get_definition` (`AppletDefinition` in
[`apps/sqlapplet/sqlapplet_app_ops.go`](../../apps/sqlapplet/sqlapplet_app_ops.go))
returns an applet's static definition without running it or quoting live window
values:

- **Identity and provenance:** `Slug`, `Book`, `Origin` (`"book"`, `"store"`, or
  `"origin"`), `Title`, `Summary`, `SecurityClass` (`"read"`, `"read-egress"`,
  or `"mutating"`), and `Endpoint` (`"default"` or `"introspection"`).
- **Layout and datasets:** `TabsMode` (`"auto"` or `"explicit"`), declared
  `Tabs` (`Pane`, `Node`, `Zone`), actual visible `Panes`, declared `Datasets`,
  and `DatasetsHint`.
- **SQL, parameters, and live signals:** fixed `Sql`, `Params` (`play.ParamDef`
  from `play.DescribeSqlDefinition`: `Name`, `Type`, `Tier`, `Widget`, `With`,
  `Default`, static enum `Options`, and `OptionsCte` naming dynamic `from <cte>`
  sources without querying them), `ParamNote`, and `Signals` (`play.SignalDef`
  for unpinned live signals read by the SQL: `Name`, `Types`, `Conflict`,
  `Seeded`, `Pane`, and any `Refused` reason).

Because `play.DescribeSqlDefinition` derives `Params` and `Signals` strictly
from the document's SQL and play's static signal table (never from live
parameter drafts, live signal values, or runtime CTE option rows), no untrusted
runtime data can enter a committed book's `get_definition` reply. Minted
manifests select between two static catalogs (`appletOpsFor`): built-in book
applets (`appletOps`) serve `get_definition` with `Untrusted: false` (trusted
build text, like play's snippets in ADR-0270), while user-saved store applets
and tab-fetched origin applets (`untrustedAppletOps`) serve `get_definition`
with `Untrusted: true` so the agent dispatcher delimits the response as
untrusted content (ADR-0269 §SD7).

### SD3 — Parameters and signals as play's widgets know them ✓

`get_state` ([`apps/play/play_ops.go`](../../apps/play/play_ops.go),
[`apps/play/play_ops_state.go`](../../apps/play/play_ops_state.go)) reports
expanded metadata in both `play` and applets:

- **Per parameter (`ParamState`):** besides `Name`, `Type`, `Tier`, and
  `Value`, it reports `Widget` (`"text"`, `"enum"`, `"range"`,
  `"datetime pair"`, or `"expr"`), `With` (the paired parameter name for a
  range or datetime pair), and `Options` (`Value` and optional `Label` from
  `-- play: enum` hints, merged with runtime CTE rows for sourced enums). It
  also reports `Unfilled` (whether a run still requires a value), `Default` (the
  prelude default restored by Reset), and `Moved` (whether the current value
  differs from `Default`). `PlayState.ParamNote` reports parameter-block
  near-miss notes (half-pinned ranges, orphan enum or expr hints, and type
  mismatches). `ParamState` does not report numeric range bounds.
- **Per signal (`SignalState`):** besides `Name`, `Value`, and `Writer`, it
  reports `Held`, `Read` (whether the buffer reads it), and `Types` (all types
  the buffer and panes read it as). It also reports `Conflict`, `Pinned`,
  `Unfilled`, `Lags`, `Revision`, `Pane` (the publishing pane, if any), and
  `Refused` (why `set_signal` refuses it, if it does).

In `set_param`, validation (`refuseParamValue`) checks `"enum"` slots against
their declared options and returns a refusal listing the allowed values.
Non-enum ClickHouse types (which include relative datetime expressions and SQL
expressions) remain validated by ClickHouse at `run` time rather than
re-implemented in Go, and `OperationRefusal` carries plain refusal reasons
without per-parameter structured `next` objects. `run` refuses while any
required input is unfilled and names the missing inputs.

### SD4 — Finding an applet ✓

`describe_app` with a `search` argument locates SQL applets by title, summary,
or keyword while omitting them from the unfiltered app listing (ADR-0269,
2026-10-03 update). The coordinator system prompt
([`apps/chat/prompts/coordinator.md`](../../apps/chat/prompts/coordinator.md))
instructs the model to discover applets this way. A `keelson('applets')`
introspection table is deferred (SD6).

### SD5 — The coordinator ✓

No new fixed coordinator tools are added: `describe_app`, `open_window`, and
`call_operation` operate applets identically to `play`. The coordinator prompt
([`apps/chat/prompts/coordinator.md`](../../apps/chat/prompts/coordinator.md))
instructs the model to discover SQL applets via `describe_app` search, call
`get_definition` once opened to inspect their SQL, security class, parameters,
and signals, and drive inputs with `set_param` or `set_signal` without
rewriting the query. The shared applet help page
([`apps/sqlapplet/help/agent-operations.md`](../../apps/sqlapplet/help/agent-operations.md))
documents the full catalog, trust boundary, and signal filtering rules.

### SD6 — Deferred, recorded

- **`keelson('applets')`:** an introspection table listing all applets for SQL
  queries as well as agents.
- **Opening an applet with pre-filled inputs:** a launch configuration carrying
  initial parameter values ([ADR-0135](./0135-app-launch-requests.md)).
- **Handing back full applet results as data:** returning a published dataset or
  data handle beyond `sample_rows`'s 50-row / 8 KiB cap.
- **Typed tools per input (former Q1):** synthesizing a per-slot tool
  (`w<window>_param_<name>`) would mutate the tool list across turns, which the
  agent-operations trial measured as harmful for prompt caching and reliability;
  `get_definition`, `get_state`, and `set_param` enum checks cover the need
  without changing the tool schema.

## Resolved questions

- **Q1 (Typed tools per input):** deferred to SD6; static catalog operations
  plus `get_definition` and `get_state` avoid mutating the tool list per turn.
- **Q2 (Signal writes in an applet):** resolved in SD1 by exposing a filtered
  `set_signal` on minted applets while leaving `play.OperableOperations` (and
  bundle views) unchanged. Agents can drive unpinned live signals read by the
  applet's SQL (including `selection_key` and `selection` row cursors), while
  pinned parameters, pane outputs, and unread signal names are refused.

## Alternatives

- **O2 (A separate applet catalog):** rejected because duplicating play's
  handlers invites drift in parameters, signals, and execution limits.
- **O3 (Copy SQL into play):** rejected as the primary path (kept as a manual
  fallback) because it drops the applet's fixed buffer, pruned panes, and
  published security class.
- **Expose `set_sql` in an applet:** rejected because rewriting the buffer turns
  an applet into an arbitrary play session under the applet's manifest and
  invalidates its declared security class.
- **Expose unfiltered `set_signal` or omit `set_signal` entirely:** unfiltered
  `set_signal` lets an agent spray unused signals into an applet window;
  omitting `set_signal` prevents driving applets with unbound live signals
  (such as `selection_key` or custom thresholds) directly through the signal
  store or picking a result row via `selection`. Filtering against the applet's
  SQL gives agents full signal operability without widening the surface.

## Consequences

### Positive

- Agents operate curated applets as first-class windows (discovering them via
  `describe_app`, inspecting their definition via `get_definition`, driving
  pinned parameters with `set_param` and live signals with `set_signal`,
  running, and reading results) without rewriting SQL.
- Built-in book definitions reach the model as trusted build text while
  user-saved store and origin-fetched definitions stay delimited as untrusted
  content.
- Parameter semantics, pane operations, confinement labels, and agent execution
  limits stay unified across `play`, bundle views, and minted applets.
- `PlayApp.PrimeBuffer` eliminates the post-mount typing-debounce gap for fixed
  applet buffers, and SD3 improves `play` itself with widget metadata, enum
  options, and unfilled-input flags.

### Negative

- `play.OperableOperations` remains a shared contract across play, bundle views,
  and applets; adding a pane operation in play requires classifying it as
  offered or excluded (`TestOperableSubsetCoversEveryPaneOperation`).
- Two static applet catalogs (`appletOps` and `untrustedAppletOps`) must stay
  identical except for `get_definition.Untrusted` (enforced by tests).
- Non-read applets remain discoverable via `describe_app` and inspectable via
  `get_definition`, but refuse agent `run` calls with their security class.

### Neutral

- Applet Markdown documents and frontmatter require no changes.

## Verification plan — Tier 1

- **Default `go test`:**
  - [`apps/sqlapplet/sqlapplet_app_ops_test.go`](../../apps/sqlapplet/sqlapplet_app_ops_test.go)
    verifies both static catalogs (`appletOps` and `untrustedAppletOps`),
    pre-mount unavailability, mounted `get_definition` metadata and isolation
    from live edits, `PrimeBuffer` post-mount readiness, filtered `set_signal`
    (live signals, `selection` companion stamping, pinned/pane-output/unread
    refusals, and unavailability when no live signal is read), and an
    end-to-end `agent.Service` test covering `describe_app` search,
    `open_window`, trusted book vs. untrusted store `get_definition`
    delimiting, `set_param` enum validation, and `set_signal`.
  - [`apps/sqlapplet/sqlapplet_help_test.go`](../../apps/sqlapplet/sqlapplet_help_test.go),
    [`apps/sqlapplet/sqlapplet_store_test.go`](../../apps/sqlapplet/sqlapplet_store_test.go),
    and [`apps/sqlapplet/sqlapplet_origin_test.go`](../../apps/sqlapplet/sqlapplet_origin_test.go)
    verify shared help coverage across both catalogs and `Untrusted: true` on
    store and origin manifests.
  - [`apps/play/play_ops_state_test.go`](../../apps/play/play_ops_state_test.go)
    verifies `ParamState`, `SignalState`, `DescribeSqlDefinition`,
    `PrimeBuffer`, and `set_param` enum refusals.
  - [`apps/chat/chat_coordinator_applet_scene_test.go`](../../apps/chat/chat_coordinator_applet_scene_test.go)
    verifies the M4 scene document and scripted model trace parse cleanly, and
    [`apps/chat/chat_preserve_test.go`](../../apps/chat/chat_preserve_test.go)
    pins the updated coordinator prompt.
- **Scene lane:**
  [`apps/chat/scenes/chat-coordinator-applet.scene.md`](../../apps/chat/scenes/chat-coordinator-applet.scene.md)
  and
  [`apps/chat/scenes/chat-coordinator-applet.script.jsonl`](../../apps/chat/scenes/chat-coordinator-applet.script.jsonl)
  exercise the headless coordinator discovering *Go packages* via
  `describe_app`, opening it under a test grant, calling `get_definition`,
  `set_param`, `set_signal`, `run`, and `sample_rows` (requires `clickhouse`).
- **Failure conditions:** an applet serving no catalog fails the registration
  test; leaking `set_sql`, `publish_result`, or `delete_signal` fails the
  subset test; omitting `Untrusted: true` on store/origin `get_definition`
  fails the trust-boundary tests; an unclassified pane operation fails
  `TestOperableSubsetCoversEveryPaneOperation`.

## Milestones

- **M1 — Play operable subset and filtered `set_signal` wired into applets (SD1) ✓.**
  `play.OperableOperations`, `ServedOperations`, `FrameServed`, `PrimeBuffer`,
  `SetSignalSpec`, `PaneOutputRefusal`, `LabelFor` forwarding, and filtered
  `set_signal` in
  [`apps/sqlapplet/sqlapplet_app_ops.go`](../../apps/sqlapplet/sqlapplet_app_ops.go).
- **M2 — `get_definition` query with book vs. store/origin trust split (SD2) ✓.**
  `play.DescribeSqlDefinition` in
  [`apps/play/play_ops_state.go`](../../apps/play/play_ops_state.go) and
  `get_definition` across `appletOps` / `untrustedAppletOps` in
  [`apps/sqlapplet/sqlapplet_app_ops.go`](../../apps/sqlapplet/sqlapplet_app_ops.go).
- **M3 — Parameter and signal state plus `set_param` enum validation (SD3) ✓.**
  `ParamState`, `PlayState.ParamNote`, `SignalState`, and enum refusal in
  [`apps/play/play_ops_state.go`](../../apps/play/play_ops_state.go).
- **M4 — Coordinator prompt, help topic, and scripted applet scene (SD4, SD5) ✓.**
  `describe_app` search, updated
  [`apps/chat/prompts/coordinator.md`](../../apps/chat/prompts/coordinator.md),
  updated
  [`apps/sqlapplet/help/agent-operations.md`](../../apps/sqlapplet/help/agent-operations.md),
  in-process `agent.Service` end-to-end test, and headless scene
  [`apps/chat/scenes/chat-coordinator-applet.scene.md`](../../apps/chat/scenes/chat-coordinator-applet.scene.md)
  (live headless capture runs where `clickhouse` is installed).

## Status

Proposed (implementation complete across M1 through M4; awaiting owner review
to flip to accepted). All open questions are resolved: Q1 is deferred to SD6,
and Q2 is implemented as filtered `set_signal`.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0132](./0132-sqlapplet-sql-defined-applets.md): SQL applets, their Markdown format, and attenuated windows.
- [ADR-0299](./0299-sql-applets-a-tab-loads-from-its-origin.md): tab-fetched origin applets and their unreviewed admission gate.
- [ADR-0288](./0288-adhoc-bundles-datasets-published-with-the-applet-that-reads-them.md): ad-hoc bundles and `play.OperableOperations` (§SD8), which minted applets share.
- [ADR-0270](./0270-play-operations-catalog-and-agent-limits.md): play's operations catalog, agent execution limits, and §SD6 gesture routing (unchanged for embedders).
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md): app operations contract, untrusted content delimiting, and `describe_app` search.
- [ADR-0265](./0265-chat-app-over-retained-model-calls.md): chat coordinator operating windows.
- [ADR-0124](./0124-play-param-editing-widgets.md) and [ADR-0187](./0187-play-sql-expression-parameters.md): parameter editing widgets and SQL-expression parameters.
- [ADR-0097](./0097-play-reactive-query-graph.md): reactive query graph and signals.
- [ADR-0135](./0135-app-launch-requests.md): launch requests for SD6's pre-filled opening.
