---
type: explanation
audience: contributors
status: draft
---

> **Status: draft — pre-human-review.** Rendered by the capability
> inspector for the runtime.persist.* cap. Refine when the
> facts-backed backend lands and the *System* menu's *App state* item
> can say so.

# runtime.persist.* — per-app key-value state

Apps that declare `PersistedKeys` in their Manifest get host-injected
per-key publish caps `runtime.persist.{ownAlias}.{key}.*` (or a bounded
two-token filter `runtime.persist.{ownAlias}.*.*` for declared prefix keys
ending in `-` or `_`, enforced against `PersistedKeys` by `persist.Service`)
and a per-app `persist.Client` threaded through `MountCtx.Storage()`.

Each `Storage.Set` / `.Get` / `.Delete` translates to a
`bus.Request("runtime.persist.{ownAlias}.{key}.{op}", payload)`. The
service is the bus subscriber on `runtime.persist.>`; it parses
`(alias, key, op)` and dispatches to a pluggable `StorageBackendI`.

**Backend today:** `persist.StoreBackend` when ClickHouse is reachable
— a generated record store over `boxer.persiststate` (ADR-0105 D3a),
so state survives restart; the desktop's *System* menu says *App state:
stored*.
When ClickHouse is not reachable the runtime falls back to
`persist.NewMemoryBackend()`, process-scoped, and the menu says *App
state: in memory only*.

**Key constraint:** a single NATS token — no dots, no wildcards.
The service rejects dotted keys with "malformed subject"; use
camelCase or snake_case names like `editorFont` or `selected_tab`.

**Where to look in the code:**

- `runtime/persist/service.go` — bus subscriber + dispatcher
- `runtime/persist/client.go` — `StorageI` adapter the host hands apps
- `runtime/persist/memory.go` — in-memory backend
- `runtime/windowhost/windowhost.go` — host-side cap auto-injection
- `capdemo/` — first consumer; the scratchpad section exercises
  Set / Get / Delete

**ADR reference:** §SD3 (subject grammar) + §SD6 (storage layer).
