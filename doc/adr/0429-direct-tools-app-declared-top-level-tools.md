---
type: adr
status: accepted
date: 2026-12-17
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0429: Direct tools — app-declared top-level tools that acquire access and open a window on first call

## Context

Under [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md),
the chat coordinator exposes app operations through a generic `call_operation`
tool after the model runs `describe_app`, `request_access`, and `open_window`.
For exploratory trials, `BOXER_CHAT_OPERATION_TOOLS` also projects every
operation of already-granted windows as a dynamically named tool
`w<window>_<operation>`. That list changes whenever windows open or close,
which breaks prompt-cache prefix stability while still requiring the multi-step
setup sequence before the first call.

Common single-entry workflows, such as querying ClickHouse in `play` or
invoking a dedicated compute app, benefit from a stable, typed top-level tool
declared directly by the app. The model can then invoke the operation
immediately while preserving the same human consent and task-grant boundary.

## Decision

An app may mark selected operations in its operations catalog with
`app.OperationSpec.Direct = true`. Catalog validation enforces two rules: each
catalog declares at most `app.MaxDirectOperations` (2) direct operations, and
setting `Direct: true` requires `Agents: true`. When `BOXER_CHAT_DIRECT_TOOLS`
is enabled (default `true`), the chat coordinator exposes up to
`maxDirectTools` (8) direct operations as stable top-level tools named
`<app alias>_<operation>` whenever Apps are on, whether or not a window of that
app is open.

### SD1 — Lifecycle and grant boundary ✓

Calling `<app alias>_<operation>` never bypasses human approval or ceilings:

1. If the conversation has no active task covering the app, the coordinator
   prompts the person via `request_access` using the call's `reason` as the
   plan.
2. If no ready window of the app is held by the task, the coordinator opens
   one and records it in `ownWindows` so subsequent calls reuse that window
   (and the window is tracked for cleanup and re-request hints).
3. The operation executes through the same `agent.Client.Call` dispatcher and
   consent, confinement, and ceiling guards as `call_operation`.

### SD2 — Relationship to `call_operation` and `BOXER_CHAT_OPERATION_TOOLS` ✓

- `call_operation` remains the universal mechanism for non-direct operations
  and for sub-runs (which cannot widen grants or open arbitrary windows via
  direct tools).
- Direct tools (`<app alias>_<operation>`) stay stable across rounds.
  `directOps` builds the list lazily once on the first Apps-on request
  (retrying on later rounds if any catalog fetch failed), preserving provider
  prompt caches and avoiding per-window tool churn.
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
  call needs `describe_app`, `request_access`, and `open_window` before it.
- **One typed tool per operation of each granted window**
  (`BOXER_CHAT_OPERATION_TOOLS`). The tool list changes whenever a window
  opens or closes, which hurts the prompt-cache prefix, and the setup steps
  remain. It stays an opt-in trial knob (SD2).

## Verification plan

- **Lane.** Default `go test -tags="$(cat ./tags)" ./public/keelson/runtime/app ./apps/chat`,
  plus `go test -tags="boxer_unattended" ./apps/chat`.
- **Coverage.** [`public/keelson/runtime/app/operations_test.go`](../../public/keelson/runtime/app/operations_test.go)
  verifies the `app.MaxDirectOperations` cap and `Direct` / `Agents` validation
  rules; [`apps/chat/chat_coordinator_direct_test.go`](../../apps/chat/chat_coordinator_direct_test.go)
  verifies lazy `directOps` construction, cap enforcement, grant acquisition,
  window reuse, and unattended-mode gating (`-tags boxer_unattended`).

## Status

Accepted 2026-12-26. Implemented on 2026-12-17 across
SD1 and SD2 in [`public/keelson/runtime/app`](../../public/keelson/runtime/app)
and [`apps/chat`](../../apps/chat).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## Updates

### 2026-12-29 — Raised per-catalog direct cap and added profile-level total bound

- Raised `app.MaxDirectOperations` from `2` to `6` so multi-verb workspace and
  development catalogs can expose their core read/search/edit/run entry points
  directly without extra `call_operation` indirection.
- Added optional `ProfileT.MaxDirectTools` (default `8` when zero, preserving
  the default profile fingerprint) so host-supplied harness profiles
  ([ADR-0335](./0335-profiles-are-handed-to-the-host-a-mount-value-seam-and-a-selector-over-the-registry-in-force.md))
  can raise the per-conversation direct-tool budget above `8` when needed.

### 2026-12-30 — The apps share the direct tools' room

- Where the apps mark more operations direct than a conversation offers, the
  chat takes every app's first, then every app's second, and so on, in the
  order `describe_app` lists the apps. Taken app by app, one catalog of six
  left the apps listed after it without a direct tool. An app therefore lists
  its most used direct operation first.

## References

- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md): app operations catalog and task grants.
- [ADR-0265](./0265-chat-app-over-retained-model-calls.md): chat app and `BOXER_CHAT_OPERATION_TOOLS`.
- [`apps/chat/chat_coordinator_direct.go`](../../apps/chat/chat_coordinator_direct.go),
  [`apps/chat/chat_coordinator_ops.go`](../../apps/chat/chat_coordinator_ops.go).
