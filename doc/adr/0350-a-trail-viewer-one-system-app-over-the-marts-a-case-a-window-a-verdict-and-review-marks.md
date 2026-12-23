---
type: adr
status: accepted
date: 2026-10-31
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0350: A trail viewer — one system app over the trail marts, reading by case and time window, with a verdict line, a previous-state diff and review marks; and the SQL surface it reads

## Context

The trail on `boxer.facts` records every kind of event the runtime
produces — bus requests, egress fetches, publishes, coverage, audit
events in any domain, and on the agentic rows model calls, messages,
actions and grants — under one `Origin` per row, with `Conversation`,
`Delegation` and `Cause` where they apply
([ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md),
[ADR-0296](./0296-audit-events-as-a-trail-component.md),
[ADR-0330](./0330-a-shared-audit-recorder-below-the-runtime-one-sealed-writer-over-a-narrow-store-binding.md)).
The journal is hash-chained and anchorable, and the verifier's vocabulary
— holds, broken at an ordinal for a reason, gap, fork, unanchored — is
served in-process as `keelson('evidence_checks')` and `keelson('anchors')`
([ADR-0327](./0327-evidence-as-a-record-store-profile-chain-vault-marks-seals-and-anchors-any-store-opts-into.md)).
The marts under `trailviews` make every kind readable as columns: one
`dm_trail_*` view per kind, the `dm_trail_timeline` over all of them, and
three agentic aggregates.

Nothing shows this to a person as a trail. Each app shows one kind: the
log viewer log rows, play query runs, chat its own conversation's grants
from in-process rings, the app center a fold of bus requests. A reviewer
who wants everything that shares a run, a window, a subject, a rule or a
task reads it in play over SQL, if at all. The background survey
[audit-trail-visualization-survey](../adr-background-work/audit-trail-visualization-survey.md)
(compiled 2026-10-30) read what regulated review requires, what the
human-factors studies say reviewers do, what the visualization and tracing
literatures scale, what shipped audit logs converged on, and what this tree
has; its §8 maps five shapes onto the tree and its §9 lists eighteen forks.
This record settles them.

Three findings of that survey carry the most weight here. The *form* of a
trail is itself a requirement in the GxP texts and NIST AU-7: sort, search
and export, never a flat file; review is by exception where a validated
rule justifies it, and the review leaves evidence. The reviewer's
bottleneck is context acquisition, not reading: analysts prefer a dense
table, and distrust a highlight that does not show its rule. And the forms
that scale are those that aggregate to the display; per-event forms — a
span tree, a provenance graph, a record diff — serve a selected key only.

Two decisions of 2026-10-31 shape the data this viewer reads. State-changing
audit events follow one convention — an entity reference, the full state
after the event, an optional `from` claim — so the regulated "old and new
value" is the previous event for the same entity, derived at read time
(ADR-0296 Updates). And the recorder writes a `config` event at start and a
`ditch` event for the one mutation the trail performs on itself.

## Design space (QOC)

The survey's §8.2 states the five shapes with their kill-reasons and §8.3
scores them against ten criteria; the table is not repeated. In one line
each: **O1** a system app over the marts; **O2** a pane in chat, which
reaches only rows that carry `Conversation`; **O3** SQL through play, which
has no verdict, no diff and no exception list; **O4** a widget set hosted by
several apps, whose long pole gates every host; **O5** a review ledger alone,
which answers neither reconstruction nor accounting. O1 and O5 compose, and
O2 is O1 opened from chat on one key.

## Decision

We build **one system app, the trail viewer**, under the operations contract
of [ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md),
reading the trail marts by **case** and **time window** into a windowed
table with a detail pane, a **previous-state diff** derived from the
convention above, a **verdict line** per writer run, a named **exception
list**, and **review marks** written back to the trail as audit events in a
`review` domain. Chat opens it on a conversation; play's marts stay the SQL
route. The widgets it needs that do not exist are built as text first and
painted later. A launch config names the case, and optionally a window, a
tab and a saved view; one the viewer cannot read is ignored with a
diagnostic in the window rather than failing the mount, as the app
center's is.

### SD1 — A case is a correlation key, and the set is fixed here ✓

The viewer's unit of work is a case: one key kind and one value, read over
one time window. The kinds are those the timeline's context columns and the
audit event's references already carry:

| Case | Key | Rows it selects |
| --- | --- | --- |
| run | `run` | every kind of that writer run |
| window | `(run, instance)` | every kind of one window |
| app | `app` | every kind one app wrote, across runs |
| conversation | `conversation` | the agentic rows of one conversation, and audit events that reference it |
| task | `task` | an action and everything it caused, by `(task, call)` |
| subject | `AuditEvent.Subject` | audit events about one data subject |
| principal | `AuditEvent.Principal` | audit events one principal caused |
| entity | one `ref-type:ref-value` | audit events about one entity: a bus subject, a rule, an attention item, a downstream consumer's record |
| destination | `HttpFetch` destination | egress to one host |
| all | — | every row in the window, for accounting |

Every case is narrowed by the time window first; a read is never
unbounded. The set is extended by a dated entry here, not by the viewer
reading mart columns at run time, so a scene and a catalog argument name
a case the same way. A downstream domain that wants a case of its own asks
for the `entity` kind with its reference type.

### SD2 — The SQL surface: three functions, one column, two views ✓

The viewer reads the marts and nothing under them; what it needs that the
marts do not give, the marts gain, so play and a downstream reader see the
same shape.

- **Functions.** `TRAIL_ATTR(keys, values, key)` returns the attribute
  value at `key` or `''`; `TRAIL_REF(types, values, type)` the first
  reference value of `type` or `''`; `TRAIL_REFS(types, values, type)`
  all of them. They are installed as SQL UDFs by `trailviews` ahead of the
  views, together with `TRAIL_VIEWS_VERSION()`. `leeway sqlsurface status`
  reconciles only the `LW_` namespace, so `TRAIL_` functions need no
  declaration there; play registers `trailviews.Functions` as the *trail
  views* server family so endpoints carrying them do not list them as
  undeclared.
- **One column on `dm_trail_audit_events`.** `entity`: the first
  reference as `type:value`, or `''` (per ADR-0296's 2026-10-31
  convention, where the first reference is the changed entity); `from` and
  `from-by` are read with `TRAIL_ATTR` where needed.
- **`agg_trail_audit_entities`.** One row per `(domain, entity)`: first
  and last timestamp, event count, last action and outcome, last attribute
  keys/values, and `facts-ids` (following the `agg_` class of
  [ADR-0051](./0051-query-categorization-provenance.md), deferred).
- **`dm_trail_reviews`.** The `review` domain's rows (SD7) with marked row
  id, mark, reason, rule, and reviewer principal/principal-by, 1:1 with
  facts rows.

`ViewsVersion` moves, the goldens regenerate, and `keelsonddl --trail-views`
prints the functions with the views. Nothing is a materialized view and no
index is added: storage layout and table indirection belong to
[ADR-0402](./0402-facts-stored-in-a-deployments-own-table-a-write-transform-at-the-insert-seam-and-one-read-table-setting.md)
and deployment storage tuning.

### SD3 — Reads: a host-side probe, stamped, bounded, off the render thread ✓

The viewer is a runtime app in the host process and reads through a Go
probe over the facts store's client, not over the bus. The probe composes
SQL over the marts from a case, a window, filters, and a keyset cursor
`(ts, id)`, newest first, under a row cap; every statement carries a
`log_comment` stamp so the viewer's reads land as `QueryRun` rows.

A `bgjob` worker runs the read; a frame adopts a finished result and never
waits. The table refills on scope change and on a refresh interval, and
extends at the end by cursor on scroll. Selection is by facts id and
survives a refill; the cells key folds window and cursor so replaced
records replay nothing stale.

### SD4 — The surface: one overview for every kind, tabs where a chain exists ✓

The window is a case selector and the time range picker
([ADR-0016](./0016-imzero2-time-range-picker.md)) over a dense-table
overview with supporting panes:

- **Context band and detail strip** (SD13): a `timescrubber` over five
  times the window carrying the window as its range, above a locked
  `timeline` strip of counts per bucket by kind or status (five busiest
  plus *other*), paired with one text summary line that scenes assert on.
- **The table**: a `recordtable` over `dm_trail_timeline` with sort,
  full-row select, `parent-ref` grouping
  ([ADR-0336](./0336-recordtable-row-grouping-a-line-sequence-over-the-permutation.md)),
  and leading text-with-tone columns for verdict (SD6) and exception marks
  (SD7).
- **The detail pane** (with a **Context** sub-pane): the row's columns via
  `fieldview`, bodies only where kept and permitted, the identity
  breadcrumb (`person › window › task › model call › tool call`), the
  previous-state diff (SD5), and surrounding rows in the same writer run
  ignoring active filters.
- **The facets pane**: per-column value counts (`GROUP BY` over case and
  window) for kind, status/outcome, app, domain/action, and principal;
  click includes, modified click excludes, keeping active filters visible.
- **A tree tab** (present for chain-bearing cases: task, conversation):
  the `tree` widget over `parent-ref` sharing selection with the table. A
  painted span tree is deferred (SD10).

### SD5 — The previous-state diff ✓

For an audit event with an `entity`, the viewer reads the previous event of
the same `(domain, entity)` within a look-back (`BOXER_TRAILVIEWER_LOOKBACK`,
30 days by default) and renders a three-column table (field, before, after)
marking added, removed, and changed fields in text and tone. Its verdict on
any `from` claim is one of: *matches the previous event*; *differs from the
previous event: …*; *no previous event within the look-back* (showing
`from-by` if present); or *a gap row lies between* when an `audit-gap` row
of the same writer run reports a dropped span overlapping the interval
between the two timestamps. For an `AgentGrant`, the same pane diffs
consecutive rows of the task. Nothing is synthesised from code defaults.

- **Compare.** Two selected rows of any kind are diffed in the same table
  with the older row explicitly stated as the base on the left (never a
  toggle).
- **As of.** For the entity case, the detail pane shows each domain's last
  event for that entity at or before the window's end, naming the source
  event and timestamp.

### SD6 — The verdict line ✓

For each writer run among the rows held,
[`verdict`](../../public/keelson/runtime/trailviewer/verdict/verdict.go)
produces one state: **holds**; **broken at seal N: reason** (`Line.SealId`,
with the break reason spelled out); **gap: K rows no seal names**;
**fork: two seals follow one**; **unanchored since ordinal N**
(`Line.Ordinal`); or **unverified** with reason when the trail is not
durable or verification failed.

The current run's verdict comes from `keelson('evidence_checks')` filtered
to the trail's rows of that run (`introspect.Where`, including L32 anchor
checks); other runs verify via the recorder's seal verifier (or a temporary
`trail.Recorder` over `src.Exec` when the current host's recorder is absent
or non-durable, [`cache.go`](../../public/keelson/runtime/trailviewer/cache.go)).
Runs verify in bounded batches with per-run deadlines and scaled re-read
intervals so verification load does not grow unboundedly with run count.
An unverified or broken state marks rows in the table's first column and
never hides evidence. The verdict line above the table caps visible badges
(ordering defects first and summarising overflow by state) and places the
unbounded reason string in tooltips (SD12).

### SD7 — Exceptions and review marks ✓

**Exceptions** are named rules shipped as data (name, description, and
predicate shown in the window) evaluated over the held rows
([`rules.go`](../../public/keelson/runtime/trailviewer/rules.go)): denied,
failed, timeout, or error outcomes; host-refused model calls; grant
widenings; `trail`-domain `audit-gap`, `audit-invalid`, `config`, `ditch`,
or `held` rows; unsealed rows or any row of a run whose verdict is
`broken`, `fork`, `gap`, or `unanchored`; novel `(domain, action)` pairs
unseen in the look-back; and `from` claims that differ from the previous
event (bounded per refill). They produce a reading list, not a verdict or
action; runs not yet read raise no unsealed exception until their verdict
lands.

**Review marks** are audit events in the `review` domain (`reviewed`,
`flagged`, `dismissed`; reference `trail-row:<id>`; `reason` and
comma-separated `rule` attributes) written through the host's recorder
under the person's pseudonymous principal (`os` user+host hash). A mark
clears every exception on its row; `dismissed` requires a reason. Because
marking writes adjudication to the trail, `mark_row` has effect
**consequential** and is **person-only** (not offered to agents). The
viewer's other consequential command, `send_to_play` (SD8), is offered to
agents under per-call confirmation (recorded in ADR-0345).

### SD8 — The catalog ✓

Everything visible is a query; every control routes through a command
([ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md)
§SD3;
[`trailviewer_ops.go`](../../public/keelson/runtime/trailviewer/trailviewer_ops.go),
[`trailviewer_ops_controls.go`](../../public/keelson/runtime/trailviewer/trailviewer_ops_controls.go)).
Two invariants hold throughout:

- **Queries select by their own arguments** (defaulting omitted scope
  fields to the window's,
  [ADR-0355](./0355-what-a-long-agentic-task-costs-the-person-and-the-model.md)
  §SD3), answer from the frame's cached snapshot (never directly from the
  store), are bounded, flag scope mismatches, and carry `Untrusted`
  whenever row-derived text is returned.
- **Commands set and never toggle.** Effect split: `view` for scope,
  selection, tab, layout, analytic axes, `refresh`, `stop_read`, and
  `open_view`; `document` for persisted saved views (`save_view`,
  `delete_view`); `consequential` for `send_to_play` (agent-offered with
  confirmation) and `mark_row` (person-only). Detail sub-tabs (`fields`,
  `previous`, `context`, `compare`) and analytic tabs (`tree`, `matrix`,
  `dotted`, `dayhour`, `series`) share one `tab` resource; the read
  lifecycle mounts `read_state` and `read_machine` (SD12).

### SD9 — Labels, time, bodies, export, old rows ✓

- **Labels.** `confined` and `tainted` are drawn per row as the unenforced
  flags the views pass through. The highest tier of the rows drawn is
  deferred (SD10) until `dm_trail_timeline` carries a tier column.
- **Time.** The picker's zone applies to `ts`, and the detail pane notes
  that each row carries event time (and will show insertion time labelled
  beside it if storage adds one).
- **Bodies.** The detail pane and `get_row` distinguish *had none*, *not
  kept*, *ditched* (naming the covering `ditch` event within the
  look-back), and *gone* without a covering event. Because erasable
  `LlmMessageBody` fields are excluded from the L34 sealed item (while
  `LlmMessage.Digest` and `LlmMessage.Bytes` stay sealed; ADR-0314 and
  ADR-0320 updates of 2026-12-17), ditching bodies leaves the run's L34
  seal verdict intact.
- **Export.** *Send to play* publishes the table's record as an ad-hoc
  dataset
  ([ADR-0240](./0240-adhoc-datasets-v2-sealed-store-owned-capability.md), superseding
  [ADR-0134](./0134-adhoc-datasets.md)) and opens play on it — itself
  recorded on the trail. No file export.
- **Old rows.** Rows of the retired `audit` kind written before 2026-10-30
  are not read.

### SD10 — Deferred, with triggers

- **The highest tier of the rows drawn**, in the detail pane. As of
  `trailviews` v19, `dm_trail_llm_calls`, `dm_trail_http_fetches`, and
  `dm_trail_lading_publishes` expose `tier`, while `dm_trail_timeline`
  still has no `tier` column (and still labels ditched text as *text not
  kept*). Trigger: a timeline revision adding `tier` and ditched-text
  status.
- **Wheel zoom and drag pan on the detail strip** (committing via
  `set_range` after settle). Trigger: the locked strip of SD13 proving
  stiff in use.
- **Marks on the context band** for chain breaks, bounded in count.
  Trigger: a reviewer asking where in time a run's record stops holding.
- A **painted span tree** with caller-fixed lanes and parent→child
  connectors. Trigger: the text tree of SD4 proving too slow to read on
  tasks of hundreds of rows.
- An **accessibility projection** for painted canvases; until then the
  text summary line is the assertion target.
- A **description registry** for downstream domains' action names.
- **Agents marking rows.** Reopened only with a reason the person cannot
  supply themselves.
- The **shared windowed-fetch package**, when a second host wants it.
- A **driver stamp** separating a scene's run from a person's
  ([ADR-0344](./0344-agent-caused-jobs-in-a-process-of-their-own-and-the-entry-frame-every-stack-carries.md)).
- **Alignment on a milestone**, **Sankey**, **directly-follows graph**,
  **flame graph**, **trace diff**, and **session replay** — deferred until
  requested.

### SD11 — Analytic views, each an aggregate into a widget that exists ✓

Beyond the strip, scalable aggregates live as window tabs backed by
existing widgets, each with an assertable text summary line stating bucket
size and saturation:

| View | Question | Aggregate | Widget |
| --- | --- | --- | --- |
| actor × object matrix | who touched what: principal, app or window against subject, entity or operation, with counts and last outcome | one `GROUP BY` pair over case and window (audit mart when an axis is audit-only) | `recordtable`, sortable both ways |
| dotted chart | when each case was active: row per run, window, conversation or entity | `GROUP BY (case, bucket)` aligned to strip bucket size | `implot` scatter, sized by √count |
| day × hour | off-hours activity (in picker's zone) | `GROUP BY (weekday, hour)` | 7 × 24 `recordtable` with sequential tint + count text |
| numeric series | tokens, latency, elapsed, bytes over time | `GROUP BY bucket` with `quantileTDigest` and sums | `implot` lines (never LTTB-decimated, so narrow extremes are preserved) |
| saved views | return to a case, window, filter and tab by name | persist store | window list; launch config names one |

### SD12 — The read lifecycle ✓

The table read has one mirrored state machine (`idle`, `reading`, settled
`rows`/`empty`/`failed`, `refreshing`, `stopped`), mounted on the catalog
as `read_state` and `read_machine` and drawn as a chip with popup graph
and history. Refresh intervals count from a read's end so slow stores do
not spin continuously. Progress reports deterministically by SQL statement
(rows, exceptions, reviews, claims, as-of, strip, context, and facets).
`stop_read` is a hold, not a failure: it cancels in-flight reads and pauses
refills/extensions without error until `refresh` or a scope change lifts
it.

Layout invariant: **nothing a read puts on screen moves the layout outside
its own row, and a wrapped row holds only widgets of bounded width** —
verdict badges stay bounded with full text in tooltips, side buttons hold
fixed names, and progress sits at the end of the controls row.

### SD13 — Time navigation ✓

The time window is **one value with several faces** — picker, context band
(`timescrubber`), detail strip (`timeline`), navigation buttons (Back,
Earlier, Later, Zoom out, Zoom in, Fit, Live), and agent `set_range` — and
every face commits through `set_range` so every change is logged uniformly
([`navigation.go`](../../public/keelson/runtime/trailviewer/navigation.go)).
Gestures in progress never trigger reads; a settled window reads once after
the cache settle delay.

- **Two widgets by role:** `timescrubber` provides range selection,
  edge/body drag, settle semantics, and per-step loading bars over a 5×
  context extent clamped to `now` (with hysteresis to avoid re-anchoring on
  small pans); `timeline` provides locked multi-lane intensity strips with
  out-of-hours background bands and brush-to-narrow.
- **Row-based replay** (*Prev row*, *Play*, *Next row*, plus Space/Left/Right)
  steps through held rows via `select_row` (syncing the scrubber playhead)
  because a trail is read row by row, whereas the scrubber's own transport
  steps buckets and is hidden.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `trailviews` views and `ViewsVersion` | added: `TRAIL_ATTR`, `TRAIL_REF`, `TRAIL_REFS`, `TRAIL_VIEWS_VERSION`, the `entity` column, `agg_trail_audit_entities`, `dm_trail_reviews` | the views golden; deployed servers re-run the views half of `keelsonddl` or a surface install |
| `audit` package constants | added: `ReviewDomain`, its three actions, the `trail-row` reference type, the `reason` and `rule` attribute keys | nothing; values, not memberships |
| Exported Go API under `public/`: `keelson/runtime/trailviewer` | added: the app, its launch config codec, its catalog argument and result types, the verdict vocabulary package | `keelson('app_operations')` gains its rows |
| ADR-0345 | dated entries: two system-app commands with effect `consequential`, `mark_row` person-only and `send_to_play` offered to agents under confirmation | — |
| chat | an *Open in trail viewer* on a conversation in the Analytics tab, launching the viewer with a case (the header's *Open trail*, which opens play on the timeline, predates it and stays) | — |
| keelson vocabulary (`vdd`) | added: the `tvLaunch` cohort, the launch config's seven memberships | the assignments golden |
| env-var registry (ADR-0009) | added: `BOXER_TRAILVIEWER_REFRESH`, `BOXER_TRAILVIEWER_ROWS`, `BOXER_TRAILVIEWER_LOOKBACK` | [doc/env-vars.md](../env-vars.md) regenerates |
| persist store | added: the viewer's saved views, one JSON document under its app id; two windows saving at once keep the later write | nothing; app-owned entries |

## Alternatives

- **A pane in chat (O2).** Rejected as the shape: it reaches only rows with
  `Conversation`, so never a bus request, a log, a downstream domain, a
  period's account; and chat's render code already writes coordinator
  state, which the harness wants kept narrow. Kept as the entry point.
- **SQL through play alone (O3).** Rejected as the shape: no verdict, no
  previous-state diff, no exception list, and pivoting by composing SQL is
  what every surveyed product avoids. Kept as the route a reviewer with
  the full query language takes, and fed by SD2.
- **A widget set first (O4).** Rejected: the long pole gates every host,
  against the repository's "descope rather than gate".
- **A review ledger alone (O5).** Rejected as the shape, adopted as a pane:
  it answers neither reconstruction nor accounting.
- **Old and new value columns on `AuditEvent`.** Rejected: the store is
  append-only and the previous event is a retained record; a second copy
  of it would be a claim beside a fact. The `from` attribute is the claim
  the convention allows, and SD5 checks it.
- **Window-function views for the previous state.** Rejected: a
  `lagInFrame` over the whole table in a `VIEW` either scans everything or
  changes meaning under predicate pushdown; the point read of SD5 on the
  selected row is the per-event form the survey classifies it as.
- **Reads over the bus with `clickhouse:<host>`.** Rejected for a runtime
  app in the host process: the log viewer's probe is the precedent, and the
  stamp lands the queries in the trail either way.
- **Blocking the detail pane on an unverified run.** Rejected: it hides the
  evidence a reviewer needs to see what broke.
- **Rules as laws or moderator rules.** Rejected: a law judges the record,
  a moderator rule acts on a window; an exception rule produces a reading
  list and must be visible beside it.

## Consequences

### Positive

- One surface answers "what happened under this key, in this window, and
  does the record hold" for every kind the trail carries, without SQL.
- The regulated tuple is presented in full: who with how the identity was
  established, what, when, outcome, the before and after, the reason where
  recorded, and the evidence of review.
- The marts gain what play and downstream readers need too; the viewer
  adds no private read path.
- Scenes can assert on the table, the detail pane, the verdict line, the
  exception list and the tree, because each is text.

### Negative

- Reads by conversation, task, entity, subject or principal scan within
  the time window unless deployment storage indexing is added; stamped
  queries make that cost visible without removing it.
- The previous-state read is bounded by a look-back and says so; an
  entity whose last change predates it shows no before-state.
- The novelty rule scans the audit mart over the look-back on every
  refill; its cost is unmeasured and is the first thing to bound if a
  window on a busy host turns slow.
- `consequential` commands in a system app are a precedent, held narrow by
  `mark_row` being person-only and `send_to_play` confirmed on every call.
- A window over many writer runs takes several reads to judge them all; until
  then the exceptions are short of the unread runs' rows, and say by how
  many runs.
- The band and the detail strip are painted and a scene reads only their
  text line.

### Neutral

- The viewer's own reads and publishes appear in the trail it shows.
- Chat Analytics is unchanged; opening the viewer on a conversation is
  additive.

## Migration — Tier 1

Nothing to migrate. The views and functions are additive and installed by
`keelsonddl --trail-views` and the surface installer; the `entity` column
is appended. Existing readers of `dm_trail_audit_events` by name see one
more column; positional readers of the marts do not exist by design.

## Verification plan — Tier 1

- **Lane.** Default `go test` across `trailviews` (UDFs, goldens,
  `ViewsVersion`, `clickhouse-local` mart fixtures) and `trailviewer`
  (catalog validation with `mark_row` person-only, argument-selecting
  bounded queries, cursor pagination, SD5 previous-state verdicts including
  gap rows, SD6 verdicts including `SealId`/`Ordinal`/`StateUnanchored`,
  SD7 exception rules and review marks, SD12 read-lifecycle FSM and
  bounded badges, SD13 context extent/hysteresis/navigation/commit rules).
- **Scene.** [`trailviewer.scene.md`](../../public/keelson/runtime/trailviewer/scenes/trailviewer.scene.md)
  launches the viewer on a fixture run and asserts the table, detail pane,
  verdict line, exception clearing by review mark, and strip summary line.
- **What would fail.** A query answering for the window's scope when its
  arguments name another; a broken/unanchored run omitted from exceptions;
  a ditched text read as never kept; an agent able to call `mark_row`; a
  `from` mismatch unreported; a read state shifting layout outside its row;
  or a window change bypassing `set_range`.
- **Gap.** Painted band/strip visuals are asserted only via their text
  summary line; correlation-read cost is not bounded by a test.

## Milestones

- **M1 — The SQL surface.** ✓ SD2 in `trailviews`, goldens, `keelsonddl`.
- **M2 — The app.** ✓ Case, window, count strip with text line, windowed
  table, facets, context, detail pane, previous-state diff, verdict line;
  `view`-effect catalog.
- **M3 — Review.** ✓ Exception rules, review marks, `dm_trail_reviews`,
  compare and as-of, ADR-0345 entry.
- **M4 — Entry points and analytic views.** ✓ Open from chat on a
  conversation; tree tab; export to play; matrix, dotted chart, and saved
  views.
- **M5 — The remaining analytic views.** ✓ Day × hour and numeric series.
- **M6 — The catalog completed.** ✓ Query for every pane and view, command
  for every control, saved views, and export (SD8).
- **M7 — The read lifecycle.** ✓ Mirrored FSM and chip, progress by
  statement, `stop_read` hold, catalog mount, and layout rule (SD12).
- **M8 — Time navigation.** ✓ Context band, detail strip, navigation row,
  history, and row-based replay through `set_range` (SD13).

## Status

Accepted 2026-12-17. SD1–SD9, SD11–SD13, and M1–M8 are built and verified
with `mark_row` consequential/person-only (SD7) and a 30-day default
look-back (SD5); SD10 lists deferred items with triggers.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-12-23 — One dock under the time controls, and a view apart from the row's tab

The window drew its controls in up to nine rows, and the analytic views took
the place of the table. At the window's default size the rows had less than a
third of it. §SD4, §SD12 and §SD13 are laid out anew; what each part reads and
decides is unchanged.

- **Layout (§SD4).** The lists (facets, exceptions, rules, saved views), the
  views of the rows (the table, the tree and the four analytic views) and the
  selected row share one dock. The selected row is at the right, open while a
  row is selected, beside whichever view is in front. Closing it clears the
  selection.
- **Two values where there was one tab.** The view and the selected row's tab
  are set apart. `set_tab` keeps its values and sets the one its argument
  belongs to. `get_view` reports both. A view saved with
  one tab opens as before.
- **The tree is always listed (§SD4).** For a case without a tree its tab says
  which cases have one. `set_tab` still refuses it for an agent.
- **The read lifecycle and the evidence are in the foot (§SD12).** The layout
  invariant holds by construction: the foot is one line that does not wrap.
  It draws at most three verdict badges, defects first, and counts the other
  runs by state.
- **The time controls are one row under the band (§SD13).** Replay, the
  window's moves and the time field stand together. *Zoom in* and *Fit* are in
  the **Time** menu only, so the row stays one line at 900 points.
- **Menus.** Time, Rows and View list every command, each greyed with its
  reason when it does nothing.
- **No row, no playhead (§SD13).** While no row is selected the band draws no
  playhead and the time field is empty. Going to a time where the table holds
  no row leaves the selection as it was, and the label under the band says so
  for a moment.
- **The verdict column (§SD12).** It is drawn only while the held rows are of
  more than one writer run. For a single run it repeated the foot's evidence
  on every row and took the width the headline needs beside the row's pane.
- **The mark buttons (§SD7).** They stand between the row's description, which
  scrolls, and its tabs, with the reason before them.

## References

- [audit-trail-visualization-survey](../adr-background-work/audit-trail-visualization-survey.md) — the design space, criteria and forks this record settles.
- [ADR-0402](./0402-facts-stored-in-a-deployments-own-table-a-write-transform-at-the-insert-seam-and-one-read-table-setting.md), [facts-storage-table-switch-options](../adr-background-work/facts-storage-table-switch-options.md) — custom facts storage indirection and correlation-index background.
- [ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md), [ADR-0296](./0296-audit-events-as-a-trail-component.md), [ADR-0330](./0330-a-shared-audit-recorder-below-the-runtime-one-sealed-writer-over-a-narrow-store-binding.md) — the trail, the audit event and the recorder.
- [ADR-0327](./0327-evidence-as-a-record-store-profile-chain-vault-marks-seals-and-anchors-any-store-opts-into.md), [ADR-0314](./0314-tamper-evident-records-chain-digests-and-anchored-heads.md) — the verdict vocabulary's source and L34 seals.
- [ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md), [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) — the operations contract and the effects.
- [ADR-0336](./0336-recordtable-row-grouping-a-line-sequence-over-the-permutation.md), [ADR-0016](./0016-imzero2-time-range-picker.md), [ADR-0240](./0240-adhoc-datasets-v2-sealed-store-owned-capability.md) (superseding [ADR-0134](./0134-adhoc-datasets.md)) — the grid, the picker, the export.
- [ADR-0135](./0135-app-launch-requests.md), [ADR-0347](./0347-mdedit-links-a-url-scheme-a-location-grammar-and-launch-options.md) — launch configs and launch options.
- [ADR-0171](./0171-leeway-sql-read-surface.md), [leeway-sql-read-surface](../explanation/leeway-sql-read-surface.md) — the surface the functions join.
- [ADR-0051](./0051-query-categorization-provenance.md) (deferred) — the `dm_` / `agg_` classes.
