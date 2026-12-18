---
type: adr
status: proposed
date: 2026-12-17
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0429: Direct tools — app-declared top-level tools that acquire access and open a window on first call

## Context

Under [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md),
the chat coordinator exposes app operations through a generic `call_operation`
tool after the model runs `describe_app`, `request_access`, and `open_window`.
For exploratory trials, `BOXER_CHAT_OPERATION_TOOLS` additionally projects
every operation of already-granted windows as a dynamically named tool
`w<window>_<operation>`, which changes the tool list whenever windows open or
close (hurting prompt-cache prefix stability) and still requires the multi-step
setup dance before the first call.

Common single-entry workflows — such as querying ClickHouse in `play` or
invoking a dedicated compute app — benefit from a stable, typed top-level tool
declared directly by the app so the model can call it immediately while
preserving the exact same human consent and task-grant boundary.

## Decision

An app may mark selected operations in its operations catalog with
`app.OperationSpec.Direct = true`. When `BOXER_CHAT_DIRECT_TOOLS` is enabled
(default `true`), the chat coordinator exposes up to `maxDirectTools` (8)
direct operations as stable top-level tools named `<app alias>_<operation>`
whenever Apps are on, regardless of whether a window of that app is currently
open.

### SD1 — Lifecycle and grant boundary

Calling `<app alias>_<operation>` never bypasses human approval or ceilings:

1. If the conversation has no active task covering the app, the coordinator
   prompts the person via `request_access` using the call's `reason` as the
   plan.
2. If no ready window of the app is held by the task, the coordinator opens
   one and records it in `ownWindows` so subsequent calls reuse that window
   (and the window is tracked for cleanup / re-request hints).
3. The operation executes through the same `agent.Client.Call` dispatcher and
   consent, confinement, and ceiling guards as `call_operation`.

### SD2 — Relationship to `call_operation` and `BOXER_CHAT_OPERATION_TOOLS`

- `call_operation` remains the universal mechanism for non-direct operations
  and for sub-runs (which cannot widen grants or open arbitrary windows via
  direct tools).
- Direct tools (`<app alias>_<operation>`) are stable across rounds (built
  once from `describe_app` at conversation start), preserving provider prompt
  caches and avoiding per-window tool churn.
- `BOXER_CHAT_OPERATION_TOOLS` (`w<window>_<operation>`, off by default)
  remains strictly an opt-in trial knob and is superseded for everyday UX by
  direct tools; it may be retired once no trial depends on per-window typed
  tools.

## Consequences

- **Positive:** Models reach high-frequency app operations in one tool call
  with typed JSON schemas and stable prompt-cache prefixes, without weakening
  task grants or ceilings.
- **Negative / caveats:** Direct tool schemas occupy fixed context tokens in
  every Apps-on turn, bounded by `maxDirectTools` (8). Apps should mark only
  high-value entry operations as `Direct`.

## Alternatives

- **`call_operation` alone.** It stays the universal mechanism, but a first
  call needs `describe_app`, `request_access` and `open_window` before it.
- **One typed tool per operation of each granted window**
  (`BOXER_CHAT_OPERATION_TOOLS`). The tool list changes whenever a window
  opens or closes, which hurts the prompt-cache prefix, and the setup steps
  remain. It stays an opt-in trial knob (SD2).

## Status

Proposed 2026-12-17.

## References

- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) — app operations catalog and task grants.
- [ADR-0265](./0265-chat-app-over-retained-model-calls.md) — chat app and `BOXER_CHAT_OPERATION_TOOLS`.
- `apps/chat/chat_coordinator_direct.go`, `apps/chat/chat_coordinator_ops.go`.
