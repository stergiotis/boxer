---
type: adr
status: proposed
date: 2026-11-28
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0413: App problems — a window publishes its current problems as records, the runtime lists them, and one widget draws them

## Context

Apps report their own errors and warnings in their own way. A query failed,
a file did not parse, 37 rows were skipped, the connection is gone. A survey
of the apps on 2026-11-28 found these patterns:

- Each app keeps its own `lastErr`, `lastError` or `status` string. The next
  outcome overwrites it, so there is no history and no count, and two
  concurrent faults hide each other.
- The same error is drawn toned in one app and as plain text in the next.
  Raw `err.Error()` often appears with no plain sentence before it, which
  keelson-ux N5 asks for. `errorview` exists for the verbatim chain, and no
  app under `apps/` uses it.
- Several failures are only logged, and the window shows nothing.
- An agent finds out about a problem only through each app's state query.
  Every app spells the fields its own way, and none has a severity. Play's
  `get_diagnostics` is the one structured exception. No table lists what is
  wrong across the desktop.

The runtime's existing channels do not cover this. Attention
([ADR-0323](./0323-attention-levels-one-table-two-scales-configurable-within-a-floor.md)) ranks events
across the desktop with a closed vocabulary of kinds. It is for what reaches
the person outside the window, and an app cannot add a kind to it. The decision
queue ([ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md))
holds questions, not faults. Notifications
([ADR-0411](./0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md))
tell a task something unasked. None of them is the window's own account of
what is wrong inside it.

The practice outside this repository is surveyed in
[app-problems-ux-survey](../adr-background-work/app-problems-ux-survey.md).
Design systems (Carbon, Fluent 2, WinUI, Atlassian, Spectrum, SAP Fiori,
GOV.UK) and professional tools (the VS Code and JetBrains problem lists,
Excel's error indicators, Grafana's panel notices) agree on four points:

- They choose where a message goes by its scope and by whether it lasts, not
  by its severity.
- They keep a **condition** apart from an **event**. A condition is owned by
  whatever produced it and goes when its cause goes. An event is something
  that happened once, and it stays until someone has read it.
- They give each problem a stable code and structured values apart from its
  text.
- They show counts at every enclosing scope and keep one list that holds
  everything.

## Decision

We will give every app instance a **problem board**: `problems.Board` in
`public/keelson/runtime/problems`. The app publishes its current problems
there as records, from any goroutine. A **condition** is published as the
whole set for a named source, replacing what that source said before. An
**event** is reported once, counted on repeat, and kept until dismissed. The
runtime keeps one registry of every instance's board, lists it as
`keelson('app_problems')`, and writes each new problem to the app's log. One
widget package, `widgets/problemview`, draws a board at three scopes:

- the status row's summary chip;
- a pane's count badge;
- the full list.

The per-app error strings go away.

### SD1 — A problem is a record

`problems.Problem` holds:

- **`Code`**: lower snake case, stable within the app. Readers branch and
  deduplicate on it; they never parse the text.
- **`Severity`**: error, warning or info.
  - error: what was asked did not happen.
  - warning: it happened with a loss, or a condition degrades what comes
    next.
  - info: a condition the person should know about that loses nothing.

  There is no success severity. The status row's note of the last outcome
  (keelson-app L7, W8) stays the app's own.
- **`Message`**: one plain sentence, as keelson-ux N5 asks: what failed, why
  if known, and what to do.
- **`Cause`**: the verbatim error, drawn under the message with `errorview`.
- **`Anchor`**: the name of the pane, field or resource the problem is
  about. Empty means the window.
- **`Values`**: structured facts, such as the offending value or "skipped=37
  of=1000", as ordered key/value pairs. An agent reads them without parsing
  the message.
- **`Items`**: the affected things, one line each — tables moved, rows
  skipped — bounded and drawn in a folded, scrolled list. They are kept
  apart from `Values`, which stay a few facts.
- **`Action`**: at most one remedy, named by a catalog command and its CBOR
  arguments. The widget reports the click. The app applies it as the person
  through `OperationGesture`
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
  §SD8), so an agent reading the record can call the same command.

### SD2 — Conditions are owned by a source; events are counted and dismissed

- `Board.Set(source, problems...)` replaces everything `source` published
  before. An empty call, or `Board.Clear(source)`, means that source has
  nothing wrong. A producer therefore re-states its whole view, as an LSP
  server republishes a document's diagnostics. A fixed cause clears without
  any extra code.
- `Board.Check(source, err, p)` is the usual case. A nil error clears the
  source. Otherwise it sets `p` with `err` as its cause.
- `Board.Report(source, p)` records an event. A repeat with the same code,
  anchor and message raises the existing entry's count and last-seen time
  instead of adding a row. An event stays until `Board.Dismiss`, which only
  the person or the app calls. A board keeps at most `MaxEvents`, and the
  oldest goes first.
- A condition cannot be dismissed. It goes when its source stops publishing
  it. Hiding a live fault would make the window lie, and N5 forbids that.

Each record gets an id from the board and keeps its first-seen time, its
last-seen time and its count.

### SD3 — The board reaches the app through its mount context

`problems.Attach(mc)` returns the instance's board. The host hands every app
the process's one registry as a mount value. `Attach` registers the board
under the instance key and the app id, and removes it when the instance's
lifetime scope has drained
([ADR-0322](./0322-app-instances-drain-a-lifetime-scope-between-unmount-and-unload.md)).

Where there is no registry, such as a test's static context or a CLI
bootstrap, `Attach` returns a board that only the app reads. The app's code
is the same either way. A headless service attaches its board the same way,
so its problems are listed although it has no window.

### SD4 — The runtime lists every board and logs what is new

`keelson('app_problems')` has one row per live record of every registered
board, with these columns:

- identity: `app_id`, `instance_key`, `id`;
- what it is: `source`, `code`, `severity`, `life` (condition or event);
- what it says: `message`, `cause` (the cause's one line), `anchor`,
  `values` (the facts as `key=value` strings), `items`;
- the remedy: `action_op`, `action_label`;
- lifecycle: `first_ms`, `last_ms`, `count`.

The table is live, read on each query, like `keelson('windows')`. It joins
on `instance_key` with the window and frame-time tables. An agent asks "what
is wrong" across the desktop in one query, and a scene asserts on it.

When a record first appears, the board writes one log line at its severity
through the app's logger, with code, source and anchor as fields. That
covers each event and each condition's onset, and repeats do not log again.
The log already reaches `boxer.facts`
([ADR-0345](./0345-system-apps-join-the-operations-contract-the-log-viewer-first.md)),
so the history of problems is the log and needs no second store.

### SD5 — One widget, three scopes

`widgets/problemview` is an immediate-mode widget
([ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md)).
It reads a board's snapshot each frame and keeps only which rows are open in
a host-owned `State`.

- **`RenderChip`** is the status row's entry. It shows the most severe
  record: a severity icon and word, then the message, clipped to one line,
  and a count of the rest as a named button ("and 3 more", or "Details"
  when there is no rest). A click on either opens the full list in a
  floating window that the widget owns. The badge alone would be a label to
  a scene and an agent; the button gives them a control to name. The app hands the chip its outcome note and the
  time the note was set. An empty board draws the note alone. Otherwise
  the note follows the chip while it is newer than every record, so an
  event nobody dismissed does not hide what the person did since. Without
  a note, an empty board draws nothing and reports that. This makes N5's "the status
  pill agrees" hold by construction, since the pill and the list read the
  same snapshot.
- **`RenderBadge`** filters to one anchor and shows a count chip in the
  severity's tone, with the messages on hover. A pane header carries it. A
  click opens the same floating list.
- **`Render`** is the full list, which the popup uses and a pane may embed.
  Rows are grouped most severe first. Each row shows:
  - the severity icon and word, then the message;
  - the anchor, source, count and age, muted;
  - the action as a button;
  - a dismiss control on an event;
  - the cause folded beneath, through `errorview`.

Each severity carries an icon, a word and a tone together
(the [status pattern's](../design-system/patterns/status-and-legends.md) mandatory triple, after [ADR-0031](./0031-imzero2-design-system-color.md)), so a capture's text and the
accessibility tree read "Error:" as well as red. Clicks come back as data
(`Result.Dismiss`, `Result.Invoked`), and the app acts on them.

A field's own validation stays where it is (`regexedit.ErrorLabel`, a
control's disabled reason, keelson-ux C4). A board record that names the
field as its anchor counts it in the badge and the chip without drawing it
twice.

### SD6 — What does not change

- Refusals stay refusals. An operation that refuses returns its reason to
  the caller (ADR-0269 §SD5–SD6) and does not also post a problem. The
  caller already holds the answer.
- Attention, the decision queue and notifications keep their scopes. A
  problem stays inside its window. Escalating one to the person outside it
  is deferred.
- Job failures stay on the job row and in watchbill. An app that wants the
  failure visible after the row clears also reports it as an event.

## Surfaces — Tier 1

| Surface | Kind |
|---|---|
| `public/keelson/runtime/problems` — `Problem`, `Board`, `Registry`, `Attach`, `Snapshot` | new package |
| `keelson('app_problems')` | new introspect table |
| `widgets/problemview` — `Render`, `RenderChip`, `RenderBadge` | new widget |
| the window host's mount values | gains the registry |
| per-app `lastErr` / `lastError` / status strings | removed, replaced by board records |

## Alternatives

- **A host-drawn problems strip on every window.** It is uniform by force,
  but the host does not know the app's layout. Apps already place their
  status row (L7), and a second strip would duplicate it. Rejected. The chip
  in the app's own row gets the uniformity through one widget.
- **Extend attention with an app-error kind.** Attention ranks what reaches
  the person outside the window, and its closed vocabulary is the point of
  ADR-0323. Putting every in-window fault into it is the alert fatigue that
  every surveyed system warns against. Rejected.
- **Only events, as a log the app appends to.** This is the junk-drawer
  pattern: "connection down" logged ten times and never cleared. It is what
  the per-app strings do today, with a history added. Rejected. Conditions
  owned by a source are what make a problem go when its cause goes.
- **Toasts.** They are transient, hard to reach by keyboard and screen
  reader, and unreadable in a capture or by an agent after the fact. They
  conflict with WCAG 2.2 timing. Carbon, Atlassian and GitLab all rule them
  out for errors. Rejected.
- **A standard `get_problems` operation in every catalog.** No catalog has a
  host-injected operation today, and apps without a catalog would not answer
  it. The introspect table reaches every instance, services included.
  Deferred, not rejected (see below).

## Consequences

### Positive

- One pattern per window, and an app with something to report draws it the
  same way as the others.
- Agents and scenes read problems by code and values from one table.
- Conditions clear themselves, and events dedupe with a count.
- The verbatim cause is one fold away, through `errorview`.

### Negative

- Nearly every app is touched by the migration.
- An app now names its sources and codes, which is a small vocabulary to
  keep stable.
- A worker goroutine that changes the board does not repaint the window.
  The change shows on the next frame, within the host's idle heartbeat.

### Neutral

- An app's outcome note stays its own, beside the chip.

## Migration — Tier 1

Every app under `apps/` that holds error or warning state moves it to a board
in one sweep; an app with none, such as the hello window and the splash
window, has no board:

- a string slot becomes `Check` or `Set` with a source;
- a one-shot failure becomes `Report`;
- the status row draws `RenderChip`.

The state query of an app's catalog keeps the field names it already returns
to agents, now filled from the board, so no catalog version moves. Messages
are rewritten to N5's plain sentence where the old text was a raw error.

## Verification plan — Tier 1

- Unit tests for `problems`: set replaces, clear empties, report dedupes and
  counts, dismiss drops only events, the event bound, the snapshot is
  stable under concurrent writers (`-race`), registry removal at drain, and a
  log line on onset only.
- Widget tests for `problemview`: an empty board draws nothing, the chip
  shows the most severe record, the badge filters by anchor, and the
  conformance test passes with no allowlist entry.
- `keelson('app_problems')` schema and rows from a fake registry.
- After the migration: the default test lane and the app scenes pass. The
  widget's demo scene shows the chip and its list.
- **Gap.** No scene asserts a problem in `keelson('app_problems')` and its
  chip in the same window; the table and the chip are tested apart.

## Deferred

- **Escalation.** A problem the person must act on while looking at another
  window could raise an attention highlight. That needs a kind in ADR-0323's
  table and a rule for when it applies.
- **A `get_problems` operation, and dismissal by an agent.** The table
  answers reads. A dismiss by an agent would be a command under the grant.
- **A desktop-wide problems window** listing every board. The table already
  allows one, as an applet or a play query.
- **Severity in the accessibility tree** as a role or state, rather than as
  the word in the text.
- **Repaint on change** from a worker goroutine.
- **A process-wide scope.** A fault that every window of an app shares,
  such as a sampler the process runs once, is published on each window's
  board and listed once per window. A board per process would list it
  once.
- **One board drawn by two hosts.** An app that embeds another and hands it
  its board draws one chip. The embedded app hides its own
  (`PlayApp.SetProblemsChipHidden`), and each embedding app has its own
  seam for this; there is no general one.

## Status

Proposed 2026-11-28.

## References

- [app-problems-ux-survey](../adr-background-work/app-problems-ux-survey.md)
- keelson-ux N5, C4; keelson-app L7, W8, A2
- ADR-0031, ADR-0267, ADR-0269, ADR-0322, ADR-0323, ADR-0324, ADR-0345, ADR-0411
