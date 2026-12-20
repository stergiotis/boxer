---
type: how-to
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Exposing app operations and direct tools

Apps never call language models directly
([ADR-0318](../adr/0318-model-inference-is-the-harnesss-apps-expose-operations.md)).
Instead, an app declares a typed operations catalog on its manifest
([ADR-0269](../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md))
and lets the host dispatcher check task grants, ceilings, and confinement
labels before invoking handlers.

## 1. Declare resources, queries, and commands with `appops`

Define an `appops.Set` over a read snapshot of your app state, register
named resources, and attach typed queries and commands:

```go
var ops = appops.NewSet(func(inst *App) snap { return inst.snapshot() })

func init() {
	ops.Resource("doc", "current document text", func(inst *App) any { return inst.doc })
	appops.Query(ops, app.OperationSpec{
		Name: "get_doc", Version: 1, Summary: "read the document",
		Effect: app.OperationEffectNone, Reads: []string{"doc"},
		Agents: true, Untrusted: true,
	}, getDoc)
	appops.Command(ops, app.OperationSpec{
		Name: "set_doc", Version: 1, Summary: "replace the document",
		Effect: app.OperationEffectDocument, Writes: []string{"doc"},
		Agents: true,
	}, setDoc)
}
```

Attach `Operations: ops.Catalog()` and a concise `WhenToUse` hint to
`app.Manifest`. Set `Untrusted: true` on any query returning user/external
text so the coordinator frames its output and taints the conversation.

## 2. Mark high-value entry points as direct tools (optional)

Set `Direct: true` on an `app.OperationSpec` when the operation is the
primary entry point models should call without first running `describe_app`,
`request_access`, and `open_window`
([ADR-0429](../adr/0429-direct-tools-app-declared-top-level-tools.md)):

- When `BOXER_CHAT_DIRECT_TOOLS` is enabled (default `true`), `apps/chat`
  exposes up to 8 direct operations as stable top-level tools named
  `<app alias>_<operation>`.
- First invocation still goes through the full human grant dialog and opens
  a window tracked in `ownWindows`; later calls reuse that window and pass
  through the same dispatcher and ceiling checks as `call_operation`.
- Keep `Direct: true` limited to entry operations so fixed tool-schema token
  overhead stays small.

## 3. Declare destinations, confinement, and async completion

- If an operation reads external tables, endpoints, or bundles, return a
  refusal with `agent.Remedy{Destinations: ...}` when the task grant lacks
  the required destination (`clickhouse:<host>`, `keelson:<table>`,
  `publish:<prefix>`, `notify:<app id>`, etc.).
- If a query reads sealed data, set the result's sensitivity/TLP label so
  the coordinator confines subsequent model calls and exports.
- Mark long-running commands with `Async: true` so the coordinator tracks
  them as pending calls instead of blocking a turn
  ([ADR-0358](../adr/0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md)).

## 4. Verify with catalog tests and `agentconsole`

- Add a unit test checking `ops.Catalog().Validate()` succeeds and your help
  reference matches every exported operation.
- Exercise operations interactively without a model using `apps/agentconsole`,
  or inspect registered schemas in `keelson('app_operations')`.

## References

- [ADR-0269](../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
- [ADR-0318](../adr/0318-model-inference-is-the-harnesss-apps-expose-operations.md)
- [ADR-0429](../adr/0429-direct-tools-app-declared-top-level-tools.md)
- `public/keelson/runtime/appops`, `apps/chat/chat_coordinator_direct.go`
