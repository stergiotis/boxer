---
type: adr
status: accepted
date: 2026-11-28
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0413: App problems — a window publishes its current problems as records, the runtime lists them, and one widget draws them

## Context

Apps report their errors and warnings inconsistently. A query fails, a file
does not parse, 37 rows are skipped, or a connection drops. A survey of the
apps on 2026-11-28 found four recurring issues:

- Each app keeps its own `lastErr`, `lastError`, or `status` string. The next
  outcome overwrites it, leaving no history and no count, and concurrent faults
  hide each other.
- The same error appears toned in one app and as plain text in another. Raw
  `err.Error()` often appears without the plain sentence before it that
  keelson-ux N5 asks for. `errorview` renders verbatim error chains, but no app
  under `apps/` used it.
- Several failures are only logged, so the window shows nothing.
- An agent discovers a problem only through each app's state query. Each app
  names those fields differently and omits severity. Play's `get_diagnostics`
  was the lone structured exception, and no table listed faults across the
  desktop.

Existing runtime channels solve different problems. Attention
([ADR-0323](./0323-attention-levels-one-table-two-scales-configurable-within-a-floor.md))
ranks events that reach a person outside the window using a closed vocabulary
of kinds that apps cannot extend. The decision queue
([ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md))
holds pending user decisions. Notifications
([ADR-0411](./0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md))
send unsolicited data to an agent task. None of them represents a window's own
account of what is wrong inside it.

External practice is surveyed in
[app-problems-ux-survey](../adr-background-work/app-problems-ux-survey.md).
Design systems (Carbon, Fluent 2, WinUI, Atlassian, Spectrum, SAP Fiori,
GOV.UK) and tools (VS Code and JetBrains problem lists, Excel error indicators,
Grafana panel notices) agree on four rules:

- Message placement depends on scope and lifetime, independent of severity.
- A **condition** stays separate from an **event**. A condition is owned by its
  producer and clears when its cause clears. An event happened once and stays
  until dismissed.
- Each problem includes a stable code and structured values separate from its
  human text.
- Counts appear at each enclosing scope, backed by one complete list.

## Decision

Every app instance gets a **problem board** (`problems.Board` in
[`public/keelson/runtime/problems`](../../public/keelson/runtime/problems)).
The app publishes its active problems there as records from any goroutine. A
**condition** is published as the complete set for a named source, replacing
that source's earlier entries. An **event** is reported once, counted on
repeat, and kept until dismissed.

The runtime keeps one registry of every instance's board, exposes it as
`keelson('app_problems')`, and logs each new problem through the app's logger.
One widget package,
[`public/thestack/imzero2/egui2/widgets/problemview`](../../public/thestack/imzero2/egui2/widgets/problemview),
draws a board at three scopes:

- the status row's summary chip;
- a pane's count badge;
- the full list.

Per-app error strings are removed.

### SD1 — A problem is a record ✓

`problems.Problem` holds:

- **`Code`**: lower snake case, stable within the app. Readers branch and
  deduplicate on it instead of parsing human text.
- **`Severity`**: error, warning, or info.
  - error: the requested action did not happen.
  - warning: the action completed with a loss, or a condition degrades later
    steps.
  - info: a condition worth noting that loses nothing.

  `SeverityE.String()` emits `"error"`, `"warning"`, or `"info"` in
  `keelson('app_problems')`. `SeverityE.Word()` renders `"Error"`, `"Warning"`,
  or `"Note"` in the UI. There is no success severity; the status row's note of
  the last outcome (keelson-app L7, W8) stays with the app.
- **`Message`**: one plain sentence (keelson-ux N5) stating what failed, why if
  known, and what to do.
- **`Cause`**: the verbatim error, rendered under the message with `errorview`.
- **`Anchor`**: the name of the pane, field, or resource affected. Empty means
  the whole window.
- **`Values`**: structured facts (such as the offending value or `skipped=37`
  and `of=1000`) as ordered key/value pairs so agents read them without parsing
  `Message`.
- **`Items`**: affected objects, one line each (for example, moved tables or
  skipped rows), bounded and shown in a folded, scrollable list. Keeping them
  separate leaves `Values` concise.
- **`Action`**: at most one remedy, naming a catalog command and its CBOR
  arguments. The widget reports the click, and the app runs it as the person
  through `OperationGesture`
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
  §SD8). An agent reading the record can invoke the same command.

### SD2 — Conditions are owned by a source; events are counted and dismissed ✓

- `Board.Set(source, problems...)` replaces everything `source` previously
  published. An empty call, or `Board.Clear(source)`, clears that source.
  Producers republish their complete view (like an LSP server publishing
  diagnostics), so a resolved cause clears automatically.
- `Board.Check(source, err, p)` handles the common case: a nil error clears the
  source, and a non-nil error sets `p` with `err` as its cause.
- `Board.Report(source, p)` records an event. A repeat with the same `source`,
  `code`, `anchor`, and `message` increments the existing entry's count and
  updates its last-seen timestamp instead of adding a new row. Events stay until
  `Board.Dismiss`, which only the person or the app calls. A board retains at
  most `MaxEvents`, dropping the oldest first.
- A condition cannot be dismissed. It disappears when its source stops
  publishing it, preventing the window from hiding a live fault (keelson-ux N5).

The board assigns each record an id and tracks its first-seen time, last-seen
time, and count.

### SD3 — The board reaches the app through its mount context ✓

`problems.Attach(mc)` returns the instance's board. The host passes the
process-wide registry to every app as a mount value. `Attach` registers the
board under the instance key and app id, and removes it when the instance's
lifetime scope drains
([ADR-0322](./0322-app-instances-drain-a-lifetime-scope-between-unmount-and-unload.md)).

When no registry is present (such as in a unit test's static context or a CLI
bootstrap), `Attach` returns a standalone board read only by the app. App code
stays identical in both modes. A headless service attaches its board the same
way so its problems appear in `keelson('app_problems')` without a window.

### SD4 — The runtime lists every board and logs what is new ✓

`keelson('app_problems')` exposes one row per live record across all registered
boards:

- identity: `app_id`, `instance_key`, `id`;
- classification: `source`, `code`, `severity`, `life` (`condition` or `event`);
- text and details: `message`, `cause` (one-line summary), `anchor`, `values`
  (`key=value` strings), `items`;
- remedy: `action_op`, `action_label`;
- lifecycle: `first_ms`, `last_ms`, `count`.

The table is computed live on each query, like `keelson('windows')`, and joins
on `instance_key` with the window and frame-time tables. An agent can ask what
is wrong across the desktop in one query, and scenes can assert against it.

When a record first appears, the board writes one log line at its severity
through the app's logger with fields `problem_code`, `problem_source`,
`problem_life`, optional `problem_anchor`, and `Err` (when a cause is set).
This covers each event and each condition's onset; repeats do not log again.
Logs already flow into `boxer.facts`
([ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md)),
so problem history uses the existing log store.

### SD5 — One widget, three scopes ✓

[`public/thestack/imzero2/egui2/widgets/problemview`](../../public/thestack/imzero2/egui2/widgets/problemview)
is an immediate-mode widget
([ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md)).
It reads a board's snapshot each frame. Its host-owned `State` holds the popup
`Open` flag and a cache of walked `errorview.Captured` causes; egui owns
individual collapsing-header state.

**`RenderChip`** draws the status row's summary control. When records exist, it
renders the most severe record's icon and word (`SeverityE.Word()`), followed
by a ghost button (`"And N more"` when other entries exist, or `"Details"` for
a single entry). It then draws `worst.Message` truncated to one line. Placing
the button first ensures truncation consumes only the remaining width and never
pushes the control past the pane edge.

Clicking either the badge or the button toggles the full list in a
widget-owned floating window. The named button gives scenes, agents, and
keyboard users an actionable control because the badge alone is a label.

The app also passes its outcome note and the timestamp when that note was set.
An empty board draws the note alone (or draws nothing and reports `Drawn:
false` when there is no note). When records exist, the note follows
`worst.Message` while the note is newer than every record, so an undismissed
event never hides recent outcomes. Reading both chip and list from one snapshot
makes them agree by construction (keelson-ux N5).

**`RenderBadge`** filters to one anchor and shows a count chip in the worst
record's tone, with messages on hover. A pane header places it beside its
title, and clicking it opens the same floating list.

**`Render`** draws the full list used by the popup or embedded in a pane,
ordered most severe first. Each row displays:

- the severity icon and word (`SeverityE.Word()`), followed by `Message`;
- a muted metadata line with `anchor` (when set), `source`, structured
  `Values`, and wall-clock timestamps (`N times, last HH:MM:SS` for repeats, or
  `since HH:MM:SS` for a single occurrence);
- `CauseText` inline in small monospace when non-empty and distinct from
  `Message`;
- `Items` inside a folded, scrollable section when present;
- the `errorview` chain folded beneath when it contains stack frames or
  structured facts beyond the single message line;
- `Action` as a button when set, and a `Dismiss` button on events.

Each severity pairs an icon, a word (`Error`, `Warning`, or `Note`), and a tone
together (the
[status pattern's](../design-system/patterns/status-and-legends.md) mandatory
triple, after [ADR-0031](./0031-imzero2-design-system-color.md)). Captures and
the accessibility tree therefore read `"Error:"`, `"Warning:"`, or `"Note:"` as
well as colour. User actions return as data (`Result.Dismiss`,
`Result.Invoked`), and the app handles them.

Inline field validation remains on each control (`regexedit.ErrorLabel` and
disabled reasons, keelson-ux C4). A board record anchored to that field counts
in the badge and chip without redrawing the inline label.

### SD6 — What does not change ✓

- Refusals stay refusals. A refused operation returns its reason directly to
  the caller (ADR-0269 §SD5–SD6) and omits posting a duplicate board record.
- Attention, the decision queue, and notifications keep their existing scopes.
  Problems stay inside their window; escalating a problem outside the window is
  deferred.
- Job failures stay on the job row and in watchbill. An app that wants a
  failure visible after the job row clears also reports it as an event.

## Surfaces — Tier 1

| Surface | Kind |
|---|---|
| [`public/keelson/runtime/problems`](../../public/keelson/runtime/problems): `Problem`, `Board`, `Registry`, `Attach`, `Snapshot` | new package |
| `keelson('app_problems')` | new introspect table |
| [`public/thestack/imzero2/egui2/widgets/problemview`](../../public/thestack/imzero2/egui2/widgets/problemview): `Render`, `RenderChip`, `RenderBadge` | new widget |
| Window host mount values | gains the problem registry |
| Per-app `lastErr` / `lastError` / status strings | removed, replaced by board records |

## Alternatives

- **A host-drawn problems strip on every window.** Uniform by force, but the
  host cannot know each app's layout. Apps already own their status row (L7),
  and a second strip would duplicate it. Rejected in favour of one shared chip
  widget placed in each app's status row.
- **Extend attention with an app-error kind.** Attention ranks what reaches the
  person outside the window, and its closed vocabulary is central to ADR-0323.
  Routing every in-window fault through attention causes alert fatigue.
  Rejected.
- **Events only, as an append-only app log.** This creates a junk drawer where
  "connection down" repeats ten times and never clears, repeating the flaw of
  per-app error strings with history added. Rejected; source-owned conditions
  clear when their cause clears.
- **Toasts.** Transient messages are hard to reach by keyboard and screen
  reader, invisible in captures or agent queries afterwards, and conflict with
  WCAG 2.2 timing. Carbon, Atlassian, and GitLab rule them out for errors.
  Rejected.
- **A standard `get_problems` operation in every catalog.** App catalogs have
  no host-injected operations, and apps without a catalog could not answer it.
  The introspect table reaches every instance, services included. Deferred (see
  Deferred below).

## Consequences

### Positive

- Every window with problems to report follows one visual and interaction
  pattern.
- Agents and scenes query problems by stable code and structured values from
  one table.
- Conditions clear automatically, and repeated events deduplicate with a count.
- Verbatim causes are available inline and through `errorview`.

### Negative

- Nearly every stateful app had to migrate its error fields to a board.
- Each app defines and maintains a small vocabulary of source and code names.
- A worker goroutine mutating the board does not immediately trigger a repaint;
  the update appears on the next frame within the host's idle heartbeat.

### Neutral

- Each app keeps its own outcome note beside the chip.

## Migration — Tier 1

Every app under `apps/` that holds error or warning state migrates to a board
in one sweep. Stateless apps (such as the hello and splash windows) need no
board:

- a string error slot becomes `Check` or `Set` under a source;
- a one-shot failure becomes `Report`;
- the status row draws `RenderChip`.

Existing catalog state queries keep their field names, populated from the
board, so catalog versions stay unchanged. Raw error strings are rewritten to
plain sentences per keelson-ux N5.

## Verification plan — Tier 1

- Unit tests for `problems`: `Set` replaces, `Clear` empties, `Report`
  deduplicates and counts, `Dismiss` drops only events, event cap eviction,
  snapshot stability under concurrent writers (`-race`), registry removal at
  drain, and onset-only logging.
- Widget tests for `problemview`: empty board draws nothing, chip shows the
  most severe record, badge filters by anchor, and widget conformance passes
  with no allowlist entry.
- `keelson('app_problems')` schema and rows verified against a fake registry.
- Default test lane, app scenes, and the `problemview` demo scene pass.
- **Gap.** No scene asserts both `keelson('app_problems')` and the chip inside
  the same window; table and chip are tested separately.

## Deferred

- **Escalation.** Raising an attention highlight for a problem that requires
  action while another window is focused needs a kind in ADR-0323's table and a
  trigger rule.
- **A `get_problems` operation and agent dismissal.** The introspect table
  covers reads; agent dismissal would be a granted command.
- **A desktop-wide problems window.** `keelson('app_problems')` already allows
  building one as an applet or play query.
- **Severity in the accessibility tree** as a dedicated role or state in
  addition to the label text.
- **Immediate repaint on change** from a worker goroutine.
- **A process-wide board scope.** A fault shared across every window of an app
  (such as a single process sampler) is published on each window's board and
  listed once per window.
- **Shared board across nested hosts.** An app embedding another and passing it
  its board draws one chip. The embedded app hides its own chip
  (`PlayApp.SetProblemsChipHidden`), and each embedding app uses its own hook
  with no general protocol.

## Status

Accepted 2026-12-26. Sub-decisions `SD1`–`SD6` are
implemented across
[`public/keelson/runtime/problems`](../../public/keelson/runtime/problems),
[`public/thestack/imzero2/egui2/widgets/problemview`](../../public/thestack/imzero2/egui2/widgets/problemview),
`keelson('app_problems')`, all stateful apps, and the runtime windows.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [app-problems-ux-survey](../adr-background-work/app-problems-ux-survey.md)
- keelson-ux N5, C4; keelson-app L7, W8, A2
- ADR-0031, ADR-0267, ADR-0269, ADR-0322, ADR-0323, ADR-0324, ADR-0345, ADR-0411
