---
type: adr
status: accepted
date: 2026-12-02
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-02
---

# ADR-0414: Services start and stop while the host runs — claims, a linger before an idle stop, a deny predicate, and the lifecycle as operations

## Context

[ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md)
made a service a headless app the service host mounts at boot. Which
services a process runs is decided once: `KEELSON_SERVICES_WHERE` is
evaluated at boot, the selected set is mounted, and the only stop is the
host's shutdown. A reading of the service host on 2026-12-02 found what
that leaves out:

- A window whose work depends on a service can only report that the service
  is not running. Starting it means restarting the host under another
  predicate, which is the maintainer's act and not the person's.
- A service nobody uses runs until the host ends.
- A service whose `Mount` failed stays down until the process restarts;
  ADR-0352 deferred restart.
- Pausing exists for windows only
  ([ADR-0354](./0354-pausing-a-window-the-host-stops-drawing-it-and-asks-the-app-to-stop-its-work.md)).
  The service host never calls `app.PausableAppI`, whose contract names the
  render goroutine, and a process without a window has none.

What constrains a change:

- **A mount is single-use.** The instance key, the stop channel, the
  lifetime scope and the bus client belong to one `Mount`, and the closing
  edge ([ADR-0188](./0188-app-instance-effect-tracking.md),
  [ADR-0322](./0322-app-instances-drain-a-lifetime-scope-between-unmount-and-unload.md))
  ends all four.
- **Nothing measures use.** A service counts its work into its lifetime
  scope for as long as it is mounted, the in-process bus keeps no traffic
  count per subscription, and CPU by label is measured on request
  ([ADR-0351](./0351-what-a-window-costs-beyond-frame-cpu-by-window-label-and-a-slow-window-notice.md)).
  The host cannot tell an idle service from a busy one by watching it.
- **A service serves no operations.** An operations engine is driven at
  fixed points of a window's frame
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
  §SD4), and a service has no frame.
- **Acts that end work have been the person's.** Closing a window is not
  an operation
  ([ADR-0348](./0348-a-running-page-in-the-app-center-open-windows-what-they-cost-raise-and-close.md)
  §SD5), and neither is pausing one (ADR-0354 §SD3). ADR-0269 §SD5 has a
  class for a command the person confirms each time: the consequential
  effect.
- **The launch limit is a ceiling**
  ([ADR-0272](./0272-limit-launchable-apps-with-a-sql-predicate.md)),
  evaluated at boot; ADR-0352 §SD3 has the service predicate choose within
  it.

## Decision

We will let a service start and stop while the host runs. A service runs
while something **claims** it: the boot predicate, a person or task that
asked, or an open window whose manifest names it. When the last claim is
released the host waits a linger period and stops the service. A deny
predicate names services this process never starts. Starting, stopping,
pausing and resuming are operations of the app center's catalog, which the
person's buttons and an agent's calls both go through.

### SD1 — A service has runs

The service host keeps one record per headless app and, under it, one
**run** per mount. A run owns what a mount owns in ADR-0352 §SD2: an
instance key from the host-wide allocator, a bus client minted from the
declared caps, a lifetime scope, the `started` and `stopped` lifecycle rows
and the pprof labels. A stop takes one run through the closing edge —
leave, unmount, drain, unload — within the drain budget the shutdown uses.
A later start is a new run with a new key.

A service has at most one live run in a process, as under ADR-0352: claims
and commands name an app, not an instance, and several instances of one
service under different launch configs are not offered. Each run mounts a
fresh instance from the app's factory, so a headless app registers with
`RegisterFactory`; the registry refuses a headless app registered as one
shared instance, which a second run would mount again after its `Unmount`.

Starts, stops, pauses and resumes of one service are applied one at a
time; no order among callers that ask at once is promised. A start asked
while a run is stopping waits for that run to unload. The check of ADR-0352 §SD6, which names the publish
caps nothing in this process answers, runs after each start. At shutdown
the host reaps the live runs in reverse start order, as before.

### SD2 — Claims decide whether a service runs

A claim is a named reason for a service to run. Three kinds exist:

| Claim | Taken | Released |
| --- | --- | --- |
| `boot` | at boot, for each service `KEELSON_SERVICES_WHERE` selects | never; it ends with the host or with a stop |
| `asked` | by the start operation (SD7) | never; it ends with the host or with a stop |
| `window:<key>` | when a window whose manifest names the service opens (SD3) | at that window's closing edge |

The first claim on a service that is not running starts a run. A claim on
a service whose last run failed starts a new one, which is the only retry:
the host still restarts nothing by itself. A stop (SD7) ends the run and
drops every claim on it; the next claim starts a new run. Stopping is
therefore "stop now", not "keep down": keeping a service down is the deny
predicate's (SD5).

### SD3 — A window declares the services it needs

`app.Manifest` gains `NeedsServices`, the ids of the headless apps a window
of this app needs running. When the window opens, before its `Mount`, the
window host takes a `window:<key>` claim on each; it releases them at the
window's closing edge.

- The window does not wait. A service's `Mount` runs on its own goroutine
  and may take long, and a window's `Mount` runs on the render goroutine.
  An app that names a service must work while the service is still
  starting, as it must where the service is absent.
- A need that cannot be met — the id is not a registered headless app, the
  launch limit excludes it, the deny predicate names it, or it is paused —
  never refuses the window. The host logs it with the reason and the app
  finds the service absent at call time.
- A headless app may not declare `NeedsServices`; `Manifest.Validate`
  refuses the pair. Services that need services bring a start order and
  cycles, which are deferred.

`keelson('apps')` shows the declaration in a `needs_services` column.

### SD4 — The last release starts a linger, then an idle stop

Idle is defined by claims, not by activity: a service is idle when nothing
claims it. When the last claim on a running service is released, the host
waits `KEELSON_SERVICES_LINGER` and then stops the run with the reason
`idle`. A claim taken during the linger cancels it. Only window claims are
released while the host runs, so the linger is the time between the last
window that needs a service closing and the service stopping; it keeps a
window closed and reopened from paying for a second `Mount`. The default is
one minute, a starting value that no measurement backs.

A service under a `boot` or `asked` claim is never idle in this sense. It
runs until it is stopped or the host ends.

### SD5 — A deny predicate

`KEELSON_SERVICES_DENY_WHERE` holds a ClickHouse boolean expression over
the columns of `keelson.apps`. A headless app it selects is never started
in this process: not by the boot predicate, not by a window's need, not by
the start operation. It is evaluated once, at boot, on clickhouse-local,
as the launch limit and the service predicate are. Unset, nothing is
denied. Set and not evaluable, the host does not boot.

A service both selected by `KEELSON_SERVICES_WHERE` and denied does not
start, and boot logs a warning naming it, since the two variables disagree.
`keelson('services')` shows the result in a `denied` column, and the boot
audit event of ADR-0352 §SD5 carries the deny predicate and the denied ids
beside the selection.

### SD6 — What bounds a start

A start by any claim is admitted when the app is headless, the launch limit
admits it, and the deny predicate does not name it. The service predicate
does not bound a start made while the host runs: it chooses what runs
unprompted at boot, and a start under an `asked` or `window` claim is
prompted. ADR-0352 §SD3's "an operator who writes only the limit starts no
service by it" holds at boot and no longer afterwards; an operator who
wants only the boot set to run writes the deny predicate as its complement.

### SD7 — The lifecycle is operations of the app center

The app center's catalog gains four commands, each taking a service's app
id: `start_service`, `stop_service`, `pause_service` and `resume_service`.

- **One path for the person and for agents.** The Running tab lists the
  services under the windows, and its Start, Stop, Pause and Resume are
  gestures of these commands. An agent calls the same commands under its
  task's grant.
- **Consequential.** Each command acts outside the app center, so its
  effect is consequential (ADR-0269 §SD5): an agent's call is a proposal
  the person accepts, every time, and no link names it
  ([ADR-0409](./0409-links-carry-an-operation-call-one-boxer-scheme-the-host-follows-a-target-the-link-names-and-a-handle-that-keeps-the-authors-grant.md)
  §SD3). The person's own Stop asks first and names the windows that claim
  the service.
- **Set, never toggle.** `start_service` on a running service and
  `stop_service` on a stopped one report `applied`. `start_service` takes
  the `asked` claim and stays running, as an asynchronous command does,
  until the run's `Mount` has returned; a mount error is its failure. The
  other three stay running until the service's `Unmount` and drain, or its
  `SetPaused`, have returned, none of which runs on the render goroutine.
  A command for a service whose earlier stop, pause or resume from the
  same window has not ended is refused, to be asked again.
- **Reads are the table.** `keelson('services')` (SD9) is what the Running
  tab reads and what an agent reads under its grant; the catalog adds no
  query for it.
- **Authority by interface, not by subject.** Host boot hands the app
  center a small services interface, as it hands it `Close` for windows
  (ADR-0348 §SD4); the service host satisfies it. No bus subject is added,
  so no manifest can ask for the authority to start or stop services.

A process without a window has no app center and no dispatcher. There the
set of services is what the two predicates make it at boot.

### SD8 — Pausing a service

`pause_service` calls the service's `app.PausableAppI.SetPaused(true)`,
`resume_service` calls it with false. For a service the host makes the call
on a goroutine of its own, under the service's labels and never while its
`Mount` or `Unmount` runs; the interface's contract is widened to say so.

A service that does not implement `PausableAppI` cannot be paused, and the
command is refused with that reason. A window's pause always stops its
`Frame`; a service has nothing the host can stop for it, and a pause that
changed nothing would misreport.

A paused service keeps its run, its claims and its state. A new claim does
not resume it: the pause was confirmed by the person and only
`resume_service` ends it. `stop_service` stops a paused service. A pause
does not outlive the host.

### SD9 — On the record

- **`keelson('services')`** keeps one row per headless app. `instance_key`,
  `started_at`, `stopped_at`, `stop_reason` and `last_error` describe the
  latest run. New columns: `denied`, `claims` (the claims as text), `runs`
  (how many runs this process started), `linger_until`, `paused_since` and
  `pausable` (whether the latest run's app implements `PausableAppI`).
  `state` gains `stopping` and `paused`; `not_selected` keeps its meaning,
  a service the boot predicate did not select and nothing has started.
- **App-lifecycle rows.** Each run writes its own `started` and `stopped`
  rows under its key. Stop reasons gain `idle` and `requested`. The
  `paused` and `resumed` phases of ADR-0354 §SD5 are written for services.
- **The trail** gets one audit event per start, stop, pause and resume,
  domain `services`, naming the service and the claim or the cause: the
  person, a task, a window, or the linger.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `app.Manifest` | `NeedsServices`; refused on a headless app | `keelson('apps')` gains `needs_services` |
| `app.Registry` | a headless app registered with `Register` is refused | none in this tree: the one headless app registers a factory |
| `app.PausableAppI` | the calling goroutine is the host's choice per surface | the interface's doc; the tick service implements it |
| `servicehost` | runs under a per-app record; claims; start, stop, pause and resume while the host runs; the linger | `hostboot` wiring; the dispatcher's view of running services, which already reads live |
| Window host | takes and releases window claims at open and at the closing edge | nothing for apps that declare no need |
| Environment registry (ADR-0009) | `KEELSON_SERVICES_DENY_WHERE`, `KEELSON_SERVICES_LINGER` | `doc/env-vars.md` regenerated |
| App center | four consequential commands; service rows and their gestures on the Running tab; a services interface from host boot | its help book and scenes |
| `keelson('services')` | six columns, two states | readers that enumerate states |
| App-lifecycle rows | stop reasons `idle`, `requested`; `paused`, `resumed` for services | readers that enumerate reasons |
| Audit events | domain `services`: `start`, `stop`, `pause`, `resume`; the deny predicate on the boot event | nothing |

No wire encoding or bus subject changes.

## Alternatives

- **The service predicate bounds every start.** A service could start
  while the host runs only if `KEELSON_SERVICES_WHERE` selects it. Killed:
  the predicate already starts what it selects at boot, so nothing would be
  left to start on demand.
- **Deny through the launch limit.** `KEELSON_LAUNCHABLE_APPS_WHERE` can
  already exclude a headless app, and the service host honours
  `launchable`. Not chosen, on a narrow margin: the limit is one expression
  covering windows too, so a denial there is an edit to a string another
  layer of a deployment may own, and the excluded service reads as "may not
  be opened" where the operator meant "does not run here". The cost is a
  third predicate to read.
- **Idle by activity.** Bus traffic, CPU, or a report from the service
  itself. Deferred: the first two are not measured per service, and a
  self-report is a new obligation on every service for a rule that claims
  already give windows' services.
- **Pause on idle.** Keeps the instance and skips the next `Mount`.
  Killed as the default: a service restores its state at `Mount` in any
  case, since it must survive a process restart, and a stop frees what a
  pause keeps. The linger covers the reopen that follows shortly.
- **A start subject on the bus**, mirroring `runtime.windowhost.open`.
  Killed for the first cut: a manifest could then hold the authority to
  start services, and a declared need covers the case the host can check
  before a window opens. Open again when a need is known only at run time.
- **The dispatcher's `launch` and `close` verbs on a headless app.** They
  would need no window. Not chosen: the person's buttons would be a second
  path beside the agent's, and the window verbs carry the view effect,
  which starting background work is not.
- **Operations served by the service itself.** Deferred: starting cannot
  be an operation of an instance that is not running, and the engine is
  driven by frames.
- **Stop keeps the service down until it is started again.** Killed: a
  window opened a moment later would find its need unmet for a reason no
  variable shows. Keeping a service down is the deny predicate's.
- **Restart on failure.** Still deferred, with the policy it needs. A new
  claim or `start_service` retries.

## Consequences

### Positive

- A window that needs a service gets it by declaring so, and the person no
  longer needs the maintainer to restart the host.
- A service only windows need stops a linger after the last of them closes.
- A failed service can be started again without restarting the process.
- Agents can propose every lifecycle act, and the person confirms each one
  through the confirmation ADR-0269 already draws.

### Negative

- Three predicates decide what runs: the launch limit, the service
  predicate and the deny predicate.
- The lifecycle commands live in the app center, so an agent opens that
  window to call them, and a process without a window has no way to start
  or stop a service after boot.
- A window opens before the services it needs are up; each such app
  carries the "still starting" case.
- `NeedsServices` is static. A need that depends on what the person does
  in the window is over-declared or not declared.
- A stop drops the claims of open windows, which then run without their
  service until something claims it again.

### Neutral

- `KEELSON_SERVICES_WHERE` keeps its meaning: what runs unprompted at
  boot.
- Closing and pausing windows stay the person's (ADR-0348 §SD5, ADR-0354
  §SD3); this decision covers services only.

## Migration — Tier 1

- **Breaks.** Nothing at the default: with both new variables unset, no
  manifest naming a service and no command called, a process runs the
  services it ran before. A reader that enumerates the states of
  `keelson('services')` or the stop reasons meets new values. A headless
  app registered with `Register` no longer registers; it moves to
  `RegisterFactory`.
- **Path.** An app whose window depends on a service adds the service's id
  to `NeedsServices` and keeps its handling of the absent service. A
  service that should pause implements `PausableAppI`.
- **Regeneration.** `doc/env-vars.md` for the two variables.
- **Old shape.** ADR-0352 stays in force for boot; it receives a dated
  `Updates` entry pointing here when this decision is accepted.

## Verification plan — Tier 1

- **Lane.** Default `go test`; the predicate tests skip where no
  `clickhouse` binary is installed, as ADR-0352's do.
- **What would fail.** Service-host tests with a fake headless app: a
  second run has a new instance key and its own lifecycle rows; a claim
  starts a run, the last release stops it after the linger, and a claim
  during the linger cancels the stop; a stop drops the claims; a claim on
  a failed service starts a new run; a denied service starts under no
  claim; a service selected and denied does not start at boot; pausing a
  service without `PausableAppI` is refused, and a claim does not resume a
  paused one. Window-host tests: a window whose manifest names a service
  claims it at open and releases it at the closing edge, and an unmet need
  does not refuse the window. App-center tests: the four commands are
  consequential and exposed to agents, and a repeat reports `applied`. A
  scene of the app center starts the tick service from the Running tab,
  pauses and resumes it, and stops it through the confirmation.
- **Gap.** A process without a window is covered for the deny predicate
  only; it has no lifecycle commands to test. No registered window names a
  service in `NeedsServices`, so the declared need and the idle stop are
  covered by the window host's and the service host's tests and by no
  scene.

## Milestones

- **M1 — Runs and claims.** SD1, SD2, SD4, SD6 and the table and lifecycle
  parts of SD9: the service host starts and stops runs under `boot` claims
  and claims a test takes.
- **M2 — The deny predicate.** SD5.
- **M3 — Declared needs.** SD3: the manifest field and the window host's
  claims. A demo window that names the tick service, and a scene over it,
  are deferred.
- **M4 — Operations.** SD7 for start and stop, the Running tab's service
  rows, and the audit events of SD9.
- **M5 — Pause.** SD8.

## Status

Accepted 2026-12-02.

## Updates

### 2026-12-02 — §SD9, §SD7: who started a service is on the record

A review of the first implementation found that the record could not tell a
person's start from a task's, which §SD9 asks of the audit events, and that
two commands misreported how they ended.

- **§SD9.** Each audit event of domain `services` carries who caused it as
  the attribute `by`: `boot` for the service predicate, `person`,
  `task:<id>` for an agent's task (the writer of its operation call),
  `window:<key>`, `linger` for the idle stop, and `host` for the shutdown
  reap and for a run that ended on its own mount error.
  `keelson('services')` gains `started_by`, who caused the latest run, in
  the same words; the Running tab shows it as a column. An `asked` claim
  keeps the name it was first taken under. A run that follows a stopping
  one is started in the name of the claim that asked for it.
- **§SD7.** The app center's services interface passes the call's writer to
  the service host with each of the four commands. `stop_service` fails
  with what the closing edge failed with: an `Unmount` that returned an
  error or panicked, work that did not end within the drain budget, or a
  `Mount` that had not returned; the run is ended either way.
  `start_service` asked while the last run stops stays running until the
  next run's `Mount` has returned, as §SD1 says, and no longer settles as
  a failure on the way.
- **§SD1.** At shutdown and at a stop, a run whose `Mount` has returned is
  unmounted even when an earlier run's `Unmount` used up the drain budget
  the runs share.

### 2026-12-23 — §SD7: the commands are for the selected service

Start, Stop, Pause and Resume act on the service selected in the Running tab
and stand in the pane beside the lists; the same commands for every service
the filter shows are in the app center's *Running* menu. The list shows the
service, its state, why it runs (the claims in words) and for how long. Who
started the last run, the number of runs and the last error are in the pane.
Both still go through the four commands of the catalog.

## References

- ADR-0352 — services, the boot predicate, `keelson('services')`.
- ADR-0272 — the launch limit.
- ADR-0354 — pausing a window, `PausableAppI`.
- ADR-0269 — operations, effects, the consequential confirmation.
- ADR-0348, ADR-0345 — the app center's Running tab and catalog.
- ADR-0188, ADR-0322 — the closing edge and the lifetime scope.
- ADR-0409 — links, and why none names a consequential command.
- ADR-0351 — CPU by label.
