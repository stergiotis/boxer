---
type: adr
status: proposed
date: 2027-01-01
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0448: Mid-`Frame` panic isolation by transactional staging

## Context

[ADR-0386](./0386-panic-boundaries-at-runtime-owned-entry-points-and-what-the-in-process-bus-promises-a-requester.md)
put panic boundaries at every runtime-owned entry point except the render
goroutine's `Frame` (and a `Mount` that panicked after sending UI opcodes).
Section SD2 logged and re-raised those panics, terminating the host process,
because the FFFI2 stream is incremental: stopping midway leaves open containers
on the Rust client, pushed scopes on `WidgetIdStack`, unclosed entries on
`Fffi2`'s `captureStack`, and half-registered per-frame databindings on
`StateManager`.

ADR-0386 deferred buffering each window's frame on the grounds that reusing
deferred-block `BeginCapture`/`EndCapture` sets `IsCapturing()`, which data
fetchers reject and which interacts with nested deferred blocks.

Inspection of the wire layer shows two properties that make pure-Go
transactional isolation viable without changing the wire protocol or the Rust
client:

1. Every Go-to-Rust UI opcode funnels through `Fffi2.SendIntermediate`.
2. Synchronous Go-from-Rust `Fetcher` reads run only at frame end in
   `StateManager.Sync` (plus top-level `videooutput.Refresh` outside any
   window body), enforced by `scripts/ci/fetcher-discipline.sh`. No app
   invokes a fetcher inside `Mount`, `RenderMenus`, or `Frame`.

## Decision

Supersede [ADR-0386](./0386-panic-boundaries-at-runtime-owned-entry-points-and-what-the-in-process-bus-promises-a-requester.md)
§SD2: isolate panics in `Mount`, `RenderMenus`, operations frame hooks, and
`Frame` to the offending surface by staging wire and Go-side frame mutations
and rolling them back on panic.

### SD1 — Transactional staging on `Fffi2`, distinct from `captureStack`

`runtime.Fffi2` gains `BeginStaging`, `CommitStaging`, `RollbackStaging`
(idempotent for `defer`), and `IsStaging`.

- Staging sits beneath `captureStack`: `IsCapturing()` continues to mean
  `len(captureStack) > 0`, so `DockAreaFluid.Tab`, `ETable`, `CaptureStream`,
  and `TeeStream` nest inside a staged window body without change.
- Messages sent at the staging boundary append `[u32 LE len][payload]` into a
  reused `stageBuf` slice on `Fffi2`, allocating nothing in steady state.
  Capacities above `PooledCeilingMax` stay retained across consecutive large
  scopes to avoid multi-megabyte per-frame churn, release after 32 consecutive
  scopes at or below `PooledCeilingMax`, and release immediately on rollback.
- `CommitStaging` rejects an unclosed deferred-block capture opened inside the
  scope by panicking before clearing `staging`, so a deferred `RollbackStaging`
  discards the unbalanced scope cleanly. On normal commit it appends
  `stageBuf` to an active pixel recording in one copy, writes the pre-framed
  batch in one `WriteVerbatim` call when the channel implements the optional
  `ChannelBatchSenderI` (which `InlineIoChannel` implements for little-endian
  deferred-flush channels, falling back to per-message `SendSingleUseMsg`
  otherwise), adds staged message counts to `Messages()`, and replays staged
  trace entries when `SetSendTrace` is installed.
- `RollbackStaging` discards `stageBuf`, staged message counts, and staged
  trace entries, and truncates `captureStack` back to the depth recorded at
  `BeginStaging`.
- `Fetcher.invoke` rejects both `IsCapturing()` and `IsStaging()`, turning an
  illegal inline fetch inside a window into a rolled-back fault instead of a
  pipe deadlock.

### SD2 — Atomic Go-side UI rollback via `bindings.RunIsolated`

`bindings.RunIsolated(fn, stacks...)` pairs `Fffi2` staging with rollback of
every Go-side per-frame structure touched during widget emission:

- `WidgetIdStack.Checkpoint` / `Restore` restores stack depth and prepared
  state (`WidgetIdStackStateE`, `currentName`, `currentId`). Pushing a
  per-window salt inside `fn` and popping it only on normal return avoids a
  secondary `PopIdFromStackChecked` panic overwriting the original panic when
  code panics with an unconsumed `PrepareStr`.
- `StateManager.BeginStaging` / `CommitStaging` / `RollbackStaging` buffers
  R9/R10 databindings and overrides during the scope so a rollback discards
  the panicking surface's registrations without touching earlier windows or
  the host's `openBindingId`.
- `seenIds` journals IDs newly inserted during the scope and removes only
  those on rollback, so re-drawing the host's `Window` menu and fault card in
  the same frame triggers no duplicate-ID warnings or `OnIdViolation` failures.

### SD3 — Faulted window lifecycle in `windowhost`

- `mountGuarded` runs inside `RunIsolated`, so even a `Mount` that emitted
  widgets or opened a capture before panicking rolls back cleanly into a
  failed mount.
- Each window's `beginOps`, `menuBar.render` (including `MenuBarAppI`),
  `Frame`, and `endOps` run inside `RunIsolated` within `wf.KeepIter()`.
- On panic, `windowhost` rolls back the staged body, records a `windowFault`
  on the shared `instMount` (propagating to all windows over a singleton
  instance), logs the `ph.ConvertPanicToError` error and stack at Error level,
  refuses operations commands via `opengine.Engine.SetPaused`, calls
  `PausableAppI.SetPaused(true)` under `ph.Guard` when applicable, and draws
  the host-only `Window` menu plus a fault card inside the same `c.Window`
  frame. Sibling windows keep rendering on the same and subsequent frames.
- The crashed `AppI` stays mounted until the user clicks **Reload** or
  **Close** (matching `Pause` lifecycle symmetry, except permanent: `Pause`
  and `Resume` are refused on faulted windows).
- **Reload** (`Inst.ReloadFaulted`) is offered only for factory-registered
  apps (`Registry.Singleton` reports `ok && !singleton`): it opens a fresh
  window with a new monotonic `WindowKeyT`, preserves floating placement when
  known, skips workingset restore if the crashed window came from
  `LaunchReasonRestore`, and closes the faulted window with stop reason
  `"frame-panic-reload"`. Singleton apps offer **Close** only because their
  constructor returns the same mutated instance.
- Faulted windows skip `saveWorkingset` on close/shutdown and skip
  `ComposeWorkingset` during workstatelet capture, avoiding persistence of
  half-mutated state and preventing restart crash loops. Unspecified stop
  reasons default to `"frame-panic"`.
- `WindowInfo` exposes `FaultedSince` and `FaultReason`, surfaced in
  `keelson('windows')` as `faulted_since` and `fault_reason`.

### SD4 — Browser tab and adapted-renderer parity

- `browserhost.Mounted` wraps `MountOn` and `Frame` in `RunIsolated` (and
  `Unmount` in `ph.Guard`), transitioning a panicking tab to an in-tab fault
  card so the WASM reactor stays alive instead of trapping.
- `hostchrome.AdaptToRenderer` wraps lazy `Mount` and `Frame` in `RunIsolated`,
  rendering a fault card inside the adapted window (or headless surface) on
  panic.

## Surfaces

| Surface | Change | Moves with it |
| --- | --- | --- |
| `public/thestack/fffi2/runtime` | `BeginStaging`, `CommitStaging`, `RollbackStaging`, `IsStaging`, `CaptureDepth` on `Fffi2`; `ChannelBatchSenderI` bulk commit on `InlineIoChannel` | `Fetcher.invoke` guard |
| `public/thestack/imzero2/egui2/bindings` | `RunIsolated`, `IsolateResult`, `WidgetIdStack.Checkpoint`/`Restore`, `StateManager` staging, `seenIds` rollback | `windowhost`, `browserhost`, `hostchrome` |
| `public/keelson/runtime/windowhost` | `frameIsolated`, `windowhost_fault.go`, `FaultedSince`, `ReloadFaulted`, `WindowInfo.FaultedSince`/`FaultReason`, skip `saveWorkingset` | `windowhost_panic_test.go`, `windowhost_menubar_test.go` |
| `public/keelson/runtime/introspect/providersgui` | `faulted_since`, `fault_reason` columns on `keelson('windows')` | none (additive) |
| `public/thestack/imzero2/browserhost` | `Mounted.Faulted`, isolated `MountOn`/`Frame`, guarded `Unmount` | `mount_test.go` |
| `public/keelson/runtime/hostchrome` | isolated `AdaptToRenderer` | `hostchrome_test.go` |

The wire protocol, IDL, and Rust client are unchanged.

## Alternatives

- **Immediate teardown of the crashed `AppI` on fault.** Stops background
  goroutines immediately while the fault card stays open, but introduces a
  half-reaped window state where `Unmount` and drain run before the window
  closes. Rejected in favour of keeping the crashed instance mounted until
  Close or Reload (notifying `PausableAppI.SetPaused(true)` when supported),
  keeping the closing edge identical across healthy, paused, and faulted
  windows.
- **Rust-side checkpoint/rollback opcodes.** Would avoid buffering bytes in Go
  on the hot path, at the cost of IDL churn, Rust interpreter complexity, and
  rebuilding the browser host digest. Rejected because Go-side staging reuses
  one byte slice per `Fffi2` with zero steady-state allocations and leaves the
  wire and Rust client untouched.
- **Clipboard button via `CopyTextToClipboard` on the fault card.** Rejected
  to keep `windowhost` compliant with CS014 (clipboard writes go through the
  clipboard broker). Selectable read-only labels let the user copy the error
  and stack trace directly.

## Consequences

### Positive

- A panic inside one window's `Mount`, `RenderMenus`, `ops` hooks, or `Frame`
  no longer terminates the host process or corrupts the FFFI2 stream.
- Sibling windows, shell chrome, and pixel recordings continue without
  interruption; the faulted window shows its error and stack trace in the same
  frame.
- Corrupted state from a faulted window is never persisted as a workingset,
  and reloading a window that crashed after restoring a workingset opens
  plainly to break crash loops.

### Negative

- Every framed window copies its emitted opcodes through `stageBuf` before
  flushing them to `ChannelI` at window end (zero allocations after warmup,
  one extra in-memory copy per window).
- A crashed app that does not implement `PausableAppI` keeps its background
  goroutines running until the user clicks Close or Reload.
- Panics in host chrome outside `windowhost.Frame` (for example in top-level
  shell menus) remain unisolated and still terminate the host.

## Verification

- Unit tests in `public/thestack/fffi2/runtime` (`fffi2_rt_stage_test.go`):
  staging commit/rollback across channel, recording, trace, `Messages()`,
  nested captures, leaked-capture panic on commit, outer capture boundary
  guard, and zero steady-state allocations (`testing.AllocsPerRun == 0`).
- Unit tests in `public/thestack/imzero2/egui2/bindings`
  (`egui2_isolation_test.go`): atomic rollback of wire bytes, leaked captures,
  `WidgetIdStack` depth and prepared state, `seenIds` (zero `OnIdViolation`
  warnings when re-emitting IDs), `StateManager` databindings, inline `Fetcher`
  rejection, and `TeeStream` interaction.
- Unit tests in `windowhost`, `browserhost`, and `hostchrome`: mid-container
  panic, `Mount`-after-draw panic, `MenuBarAppI` panic, sibling window
  survival, `PausableAppI` notification, workingset skip, `"frame-panic"` stop
  reason, and factory vs singleton `ReloadFaulted`.
- Headless integration test against the real Rust `imzero2` client verifying
  that a mid-`Frame` panic with unclosed containers leaves the interpreter
  balanced and sibling windows rendering.

## Status

Proposed 2027-01-01; implemented and verified in unit and headless client
tests.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0386](./0386-panic-boundaries-at-runtime-owned-entry-points-and-what-the-in-process-bus-promises-a-requester.md): panic boundaries at runtime-owned entry points (SD2 superseded by this ADR)
- [ADR-0354](./0354-pausing-a-window-the-host-stops-drawing-it-and-asks-the-app-to-stop-its-work.md): pausing a window (lifecycle and host-owned body precedent)
- [ADR-0148](./0148-app-workingsets.md): workingset save/restore
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md): operations engine command refusal
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md): host-owned window menu bars
