---
type: adr
status: accepted
date: 2026-11-20
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0386: Panic boundaries at runtime-owned entry points, and what the in-process bus promises a requester

## Context

The keelson runtime calls app and plugin code from entry points it owns. Those
include lifetime-scope goroutines, drain hooks, background job computations,
task callbacks, message-bus handlers, and lifecycle hooks (`Mount`, `Unmount`,
`SetPaused`, and `Frame`) on services and windows.

Without a panic boundary at those entry points, one app's panic (such as an
index out of range on unexpected data or an id-stack mismatch) ends the entire
process. Every other window's `Unmount` and state save is lost with it. Two
paths behaved even worse before this change: a background job's deferred
`Done(nil)` ran during the unwind and recorded success right before process
exit, and `task.Run` published the panic and then re-raised it.

Separately, the in-process message bus ran every matching request handler
inline on the requester's goroutine, and only waited on the request timeout
afterwards. A handler doing store I/O blocked its requester (potentially the
render goroutine) for the full I/O duration regardless of the timeout, while a
subject with no subscriber made the requester wait out the entire timeout. The
agent service also relied on inline dispatch to detect which goroutine issued a
request
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).

## Decision

### SD1 — Panic boundaries at runtime-owned entry points ✓

The runtime-owned entry points listed below act as panic boundaries when
calling app or plugin code. Each recovers the panic, converts it into an error
containing the panic site's stack trace and wrapping `ph.ErrPanic` (via
`ph.Guard` or `ph.ConvertPanicToError`), and scopes the failure to the single
unit that panicked so the process continues.

Boundaries report the recovered error in one of three ways:

- **Error log:** `lifetime` (`Scope.Go` and drain hooks) and `inprocbus`
  handlers write the error to the runtime's structured logger at `Error` level
  (as do `windowhost` `Mount` and `Frame` under SD2).
- **Warn log:** `servicehost` (`Mount`, `Unmount`, `SetPaused`) and `windowhost`
  (`Unmount`, `SetPaused`, and workingset compose) log at `Warn` level,
  matching the severity those failures already use.
- **Handle and return value:** `bgjob` (`Runner`, `Keyed`) and `task` (`Run`,
  `RunToCompletion`) surface the error through the run or task handle and the
  returned error without logging directly.

| Entry point | A panic becomes |
| --- | --- |
| `lifetime.Scope.Go`, a drain hook | an `Error` log entry; the work counts as returned and the drain completes |
| `bgjob.Runner`, `bgjob.Keyed` compute | the run's failure (`StateFailed`) and task error |
| `task.Run`, `task.RunToCompletion` work | the task's error (when tracked) and the returned error; not re-raised |
| an `inprocbus` handler | an `Error` log entry; subsequent handlers still run |
| a service's `Mount`, `Unmount`, `SetPaused` | a `Warn` log entry and that service's failed `Mount`, `Unmount`, or pause update |
| a window's `Unmount`, `SetPaused`, workingset compose | a `Warn` log entry and that window's error; reaping and pause updates continue for other windows |

Two call sites stay outside this table and have no boundary of their own: an
app's constructor, and a window's operation commands (which execute inside the
window's frame and fall under SD2).

### SD2 — A window's `Frame` logs and re-raises ✓

A window's `Frame` is the exception: its panic is logged at `Error` level and
then re-raised. Stopping mid-frame leaves the immediate-mode UI stream
unbalanced, with containers opened on the client never closed and the id and
capture stacks mid-push.

`frameReraising` guards both the app's menu-bar rendering (`app.MenuBarAppI`,
[ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md)) and `Frame`. On a panic, it logs the window's app id, window key,
and stack at `Error` level, then re-raises. The host's `Run` unwinds and reaps
every window (`Unmount`, workingset save, and lifetime drain) under the
shutdown grace period, just as on a signal, before the process exits with the
panic.

`mountGuarded` checks whether `Mount` wrote any messages to the client before
panicking. If nothing was sent, the stream remains balanced, so the panic is
logged at `Error` level and shown as a failed mount in that window. If `Mount`
panicked after drawing, it logs at `Error` level and re-raises like `Frame`.

### SD3 — `task.Run` does not re-raise ✓

`task.Run` and `task.RunToCompletion` never re-raise a panic recovered from
their work function. No caller recovers above them, so the recovered panic is
returned as an error whether the work is tracked by a task handle or untracked.

### SD4 — What a requester on the in-process bus may rely on ✓

A caller making a request on `inprocbus` has four guarantees:

- A subject with no matching subscription fails immediately with
  `ErrNoResponders`.
- The wait is bounded by the request's context: its deadline when it has one,
  or the transport's default timeout when it has none
  ([ADR-0395](./0395-io-takes-a-context.md)). Handlers run in subscription
  order on a dedicated goroutine for the request. When the timeout expires, the
  requester receives `ErrTimeout` (wrapping `context.DeadlineExceeded` if the
  context deadline bound the wait) and any later reply is dropped. If the
  request's context is cancelled first, the requester receives
  `context.Cause(ctx)`.
- When every handler returns before the timeout, `Request` returns only after
  all handlers finish, matching `Publish`. Side effects a handler performs
  before returning are visible to the requester. A reply sent later from a
  handler-owned goroutine is waited for until the timeout.
- `Publish` keeps its inline semantics: its handlers run in order on the
  caller's goroutine before `Publish` returns.

Handlers must not block inline on I/O whose duration can exceed the requester's
timeout. A slow handler must reply from its own goroutine, or the requester
receives `ErrTimeout` while the handler keeps running. Both the persistence
backend (`persist.CallTimeout`) and the ClickHouse facts store
(`chstore.WriteTimeout`) bound calls that lack a caller deadline so they finish
within the shutdown drain.

### SD5 — The requester's goroutine travels on the message ✓

`app.Msg.RequesterGoroutine` records the goroutine id of the caller that issued
the request. It is zero for `Publish` calls and on external transports. A
handler that must reject calls from a specific goroutine reads this field, as
the agent service does when refusing requests from the render goroutine
(ADR-0269).

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `inprocbus.Client.Request` | no responder returns `ErrNoResponders` immediately; handlers run off the requester's goroutine | callers that treated `ErrTimeout` as "no service" (`ladingpublish`) |
| `inprocbus` | added `ErrNoResponders` | none |
| `app.Msg` | added `RequesterGoroutine` | the agent service's render-goroutine refusal |
| `task.Run`, `task.RunToCompletion` | panics in work are returned, never re-raised | none in the tree |
| `ph` | added `Guard` and `ErrPanic`; converted errors include a stack trace | none |

## Alternatives

- **Recover in `Frame` and continue drawing.** Rejected: the UI stream sends
  messages incrementally with no rollback point. The client interpreter still
  holds open containers, and the Go side holds pushed id and capture stacks, so
  subsequent frames would render onto corrupted state.
- **Isolate each window's frame in a capture buffer and drop it on panic.**
  Deferred: widgets inside a capture buffer see `IsCapturing`, which data
  fetchers reject, and synchronous calls waiting for a client answer cannot be
  captured. Implementing this requires a frame-isolation mode distinct from
  deferred-block capture.
- **Run request handlers on a goroutine without waiting for them to return.**
  Rejected: the requester would no longer observe handler side effects or
  observers' writes upon return, breaking ordering that callers and tests rely
  on.
- **Make `ErrNoResponders` match `ErrTimeout`.** Rejected as a compatibility
  shim; the change is marked breaking instead.
- **Reject every request from the render goroutine inside the bus.** Rejected:
  apps legitimately issue requests from `Frame`. Only the target handler knows
  whether it blocks on the next frame.
- **Add a codelint rule flagging bare `go` statements in the runtime.**
  Rejected: the runtime contains dozens of internal goroutines that never invoke
  app or plugin code, so the rule would produce mostly noise.

## Consequences

### Positive

- A panic in any SD1 entry point fails only that app's unit of work and
  preserves its stack trace in the log or returned error.
- Shutdown after a `Frame` panic saves every window's state within the shutdown
  grace period.
- A slow responder costs a requester at most its timeout, and an absent
  responder fails immediately.

### Negative

- Request handlers no longer run on the requester's goroutine. Any handler
  relying on goroutine identity for locks or guards must adapt, as the agent
  service did via SD5.
- Each request spawns one goroutine while its handlers run.
- Tests that used a short timeout to fail fast when a responder was absent can
  race a real handler; those tests need a timeout longer than the handler's
  work.
- A `Frame` panic still terminates the process (SD2).

### Neutral

- The audit record for a request with no responder records an error instead of
  a timeout.

## Migration — Tier 1

- **Breaks.** A request to a subject with no subscribers returns
  `inprocbus.ErrNoResponders` instead of `inprocbus.ErrTimeout`.
- **Path.** Callers treating `ErrTimeout` as "service unavailable" must also
  check `errors.Is(err, inprocbus.ErrNoResponders)`. Handlers checking the
  caller's goroutine identity must inspect `msg.RequesterGoroutine`.
- **Regeneration.** None.
- **Old behaviour.** Removed.

## Verification plan — Tier 1

- **Lane.** Default `go test`: one test per SD1 boundary triggers a panic inside
  the callback and asserts unit-level failure while other work continues. The
  `inprocbus` suite covers missing responders, slow handlers hitting the
  timeout, late replies after timeout, cancellation causes, and publish-like
  completion ordering.
- **What would fail.** Removing a panic boundary panics the test binary.
  Restoring inline request dispatch causes the slow-handler test to exceed its
  timeout bound.
- **Gap.** `frameReraising` is unit-tested directly; end-to-end recovery
  through a live host-and-client session is not exercised in CI.

## Choices for review

- SD2 takes the minimal approach (log and re-raise) instead of isolating each
  window's frame in a rollback buffer.
- Saving the workingset during shutdown after a `Frame` panic reopens the
  panicking window on the next start. Crash-loop protection across restarts is
  left unaddressed here.
- `task.Run` returns panics as errors for untracked work as well as tracked
  work.
- The persistence backend's lock (`persist.StoreBackend`) still spans the store
  round trip, though callers acquire the lock under `ctx` so cancellation
  unblocks waiters. Both `persist.CallTimeout` (3 s) and `chstore.WriteTimeout`
  (3 s) apply only when `ctx` has no deadline
  ([ADR-0395](./0395-io-takes-a-context.md)). Moving the round trip outside
  the lock requires a per-call store handle and remains deferred.
- Requests with no responder are audited as errors.

## Status

Accepted 2026-12-26. Implemented
across [`public/observability/ph`](../../public/observability/ph),
[`public/keelson/runtime/lifetime`](../../public/keelson/runtime/lifetime),
[`public/keelson/runtime/bgjob`](../../public/keelson/runtime/bgjob),
[`public/keelson/runtime/task`](../../public/keelson/runtime/task),
[`public/keelson/runtime/inprocbus`](../../public/keelson/runtime/inprocbus),
[`public/keelson/runtime/servicehost`](../../public/keelson/runtime/servicehost),
[`public/keelson/runtime/windowhost`](../../public/keelson/runtime/windowhost),
[`public/keelson/runtime/persist`](../../public/keelson/runtime/persist), and
[`public/keelson/runtime/factsstore/chstore`](../../public/keelson/runtime/factsstore/chstore),
with unit tests covering SD1–SD5.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0038](./0038-keelson-background-task-primitive.md): the task primitive
- [ADR-0261](./0261-one-render-goroutine-for-every-app.md): one render goroutine
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md): refusal of requests from the render goroutine
- [ADR-0322](./0322-app-instances-drain-a-lifetime-scope-between-unmount-and-unload.md): lifetime scopes and the drain
- [ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md): headless services
- [ADR-0395](./0395-io-takes-a-context.md): caller-supplied deadlines and cancellation on I/O and bus requests
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md): host-owned window menu bars rendered inside `frameReraising`
- [watchbill-architecture](../explanation/watchbill-architecture.md): the per-handler recover pattern this follows

## Updates

- **2027-01-01:** [ADR-0448](./0448-mid-frame-panic-isolation-by-transactional-staging.md) (proposed) supersedes §SD2 by introducing transactional staging on `Fffi2` and atomic UI rollback in `bindings.RunIsolated`. `windowhost` (`frameIsolated` and `mountGuarded`), `browserhost`, and `hostchrome` now roll back panicking frames, isolate the offending window to a host-owned fault card, and skip workingset persistence for faulted windows instead of terminating the host process.

