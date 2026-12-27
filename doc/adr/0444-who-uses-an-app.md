---
type: adr
status: proposed
date: 2026-12-27
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0444: Who uses an app — the person's use beside the agents', who opens it, and what it is used with

## Context

The app center ([ADR-0260](./0260-app-center-one-page-per-app.md)) says how
often an app's windows were opened. It does not say by whom, or whether anybody
did anything with them. Three things stand in the way:

- An agent's calls are on the trail one by one
  ([ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md)), but no
  introspection table folds them per app.
- Nothing is recorded about what a person does with a window.
- A window opened by a scene looks like one a person opened. On a machine where
  scenes run, they can outnumber the rest.

## Decision

### SD1 — A window leaves two totals behind when it closes

The window host writes one `windowUse` fact per window as it leaves:

- **Active time and last input.** The time between two inputs to the window at
  most 30 seconds apart, summed, and when the last one was. Input is what the
  host already detects for Away: the pointer, scrolling, and the few keys it
  sees.
- **Commands.** How often the person ran each command of the app's operations
  catalog ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).
  A command repeated within two seconds of itself counts once, since a filter
  runs its command per letter typed. A command also counts as the latest input,
  so a window worked by keyboard alone does not read as unused.

No key, position, argument or text is kept, and no time of an input but the last. A window
nobody touched leaves a row too, so that "not used" and "not recorded" differ.
`BOXER_WINDOW_USE=false` turns the record off.

### SD2 — A scene's run says so

A host that a scene launched stamps its run row with driver `scene` and the
scene's name ([ADR-0344](./0344-agent-caused-jobs-in-a-process-of-their-own-and-the-entry-frame-every-stack-carries.md)
§SD5). Its input is nobody's. Windows of `scene` and `bench` runs are counted
apart, and calls under a test grant are left out.

### SD3 — Two folded tables

Both cover the 30 days of ADR-0260 §SD5 and are folded in the store, because the
cap on `app_runs` is easily filled by test runs.

- `keelson('app_use')`: one row per app. Windows, those of them without a use
  record, those of test runs; the windows, time and commands of the person; the
  windows, calls and tasks of agents. A window both used counts for both.
- `keelson('app_commands')`: one row per app and operation, with how often the
  person ran it and agents called it. `open_window` is left out, being the
  desktop's and not the app's.

### SD4 — A window's start says who opened it

The `started` row of a window carries its opener: `person`, `agent`, `app` with
the app that asked, or `host`. The bus service knows the app and the dispatcher
the agent; any other open is the person's, unless no frame has been drawn yet,
when nobody can have pressed anything. A link counts for the app that showed it.

`keelson('app_launches')` counts the windows per app, UTC day and opener, with
`test` for scenes, benchmarks and test grants. For a row without a stamp the
opener is taken from the agent's `open_window` call or the app's launch row
where there is one, and is `unknown` otherwise. "How many launches by people and
by agents in the past N days" is a filter on the day and a sum.

A service leaves the same `started` row and has no window. The service host marks
it `service`, and the reads leave it out.

### SD5 — Apps used in one session

`keelson('app_pairs')` counts, for the person and for agents apart, the sessions
that used two apps. A session is what each has: one run of the host for the
person; one conversation for an agent, or a task that belongs to none. The person
used an app when a window of it took their input, an agent when it opened a
window of it or a call to one was carried out. Each pair has a row from either
side, with how many sessions used that app at all, so a share needs no join.

The app center shows it as a matrix in a tab of its own, *Used together*, for the
20 most used apps, and per app on its page.

### SD6 — Deferred

- **A trail view or a timeline entry for `windowUse`.** The fact is read through
  the `keelson()` tables only. Trigger: a question they cannot answer.
- **A second grant for what they say about a person.** An agent whose task may
  read introspection tables can read these like any other. Trigger: the
  grant ADR-0260 Q1 asks for on `app_logs`; the two should be one decision.
- **Typing seen as input.** It needs the client to report that a key was
  pressed. Trigger: apps used mostly by keyboard reading as unused.

## Alternatives

- **An event per input or per command.** It would answer more questions and
  would be a record of a person's working day. The totals answer the one asked.
- **The opener from the click behind it.** *Open in play* pressed by a person
  would count as a person's launch. The host sees a request on the bus and not
  what caused it, and an agent's operation can cause the same request.
- **Sessions of the person cut at a pause.** Two apps used on different days of a
  long run would then not count as together. It needs the times of use, which SD1
  does not keep.
- **Focus time instead of input.** A window left in front overnight would read
  as used all night.
- **Telling scenes apart by how short they run.** A guess, wrong for long scenes
  and quick looks alike.
- **Columns on `app_runs`.** It lists sessions under a cap, so sums over it are
  sums over whatever fits.

## Consequences

- Times are a lower bound. Reading gives no input, and typing with a resting
  pointer is not seen.
- The person's command counts are partial, and unevenly so: a control that an app
  does not route through its catalog is not counted. The two sides compare within
  one app, less so between apps.
- A desktop left running for days is one session of the person, and its apps
  count as used together.
- A process that is killed writes no totals. Its windows count as not known.
- Runs written before this carry no scene stamp. Until they leave the look-back,
  windows of old scenes count among those not known. The same goes for the opener,
  and for services, whose older rows read as windows not known.
- A use is dated by the window's end and carries its whole total. A window opened
  before the look-back and closed within it counts as used and not as opened.

## Verification

`TestStore_AppUse_TellsPersonAgentAndTestApart_LiveCH` runs both reads over rows
of all four kinds of run, and `TestStore_AppLaunches_LiveCH` and
`TestStore_AppPairs_LiveCH` hold the openers and the pairs. The host's metering is held by the tests in
`windowhost_use_test.go`, the page's wording by `TestWhoUsedTheApp`, and every
statement a section opens in play runs on the introspection engine. The
`appcenter` scene opens the tab.

A scene cannot show the recording itself, since its host keeps the trail in
memory. That was checked by hand on 2026-12-27: a headless host with a durable
trail, driven with clicks and pointer moves and ended with a signal, left its
windows' time and commands on the trail.

## Status

Proposed 2026-12-27.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.

## References

- [ADR-0260](./0260-app-center-one-page-per-app.md): the page and the look-back.
- [ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md): the
  agents' action record.
- [ADR-0344](./0344-agent-caused-jobs-in-a-process-of-their-own-and-the-entry-frame-every-stack-carries.md):
  the driver stamp.
