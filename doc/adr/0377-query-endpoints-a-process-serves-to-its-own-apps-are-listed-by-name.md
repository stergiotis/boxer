---
type: adr
status: accepted
date: 2026-11-17
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0377: Query endpoints a process serves to its own apps are listed by name

## Context

By default, a window that executes SQL targets the ClickHouse server configured in the environment. The keelson introspection plane added a second target served by the same OS process: a loopback `/query` HTTP endpoint that rewrites `keelson('<name>')` calls and evaluates statements through `clickhouse-local` ([ADR-0094](./0094-keelson-introspection-tables.md) §SD6). Co-resident apps discover that endpoint through one process-wide hook, `introspect.LocalQueryEndpoint`. `apps/play` exposes it as a preset, and launch configurations and SQL applets select it with `endpoint: introspection` ([ADR-0135](./0135-app-launch-requests.md), [ADR-0361](./0361-the-playground-is-a-launch-kind-the-runtime-owns-and-the-host-resolves.md)).

That hook stores only one URL. Another binary may serve an additional loopback SQL endpoint with the same HTTP interface, such as a gateway that runs custom Go table functions and forwards statements to ClickHouse. Without a shared discovery list, co-resident apps can reach such an endpoint only by overriding the process-wide ClickHouse URL, and dashboards cannot refer to it by name. Adding a separate global hook per endpoint would repeat the same wiring for every new server.

## Decision

### SD1 — A process-wide registry lists local query endpoints ✓

[`public/keelson/runtime/queryendpoint`](../../public/keelson/runtime/queryendpoint) maintains an in-memory, process-wide registry of loopback HTTP SQL endpoints served by the current process. Each `queryendpoint.Endpoint` records a name, a loopback HTTP URL using ClickHouse's dialect, a display label, and a short summary. Each server publishes its entry once listening and calls its returned `retract` function when stopping.

### SD2 — Endpoint names match document identifiers ✓

Endpoint names consist of lowercase ASCII letters, digits, and hyphens. `default` is reserved for the environment-configured ClickHouse target and cannot be published. The introspection plane publishes itself under `introspection`, matching the name launch configurations and applets already use. Publishing a name that is already live fails with `ErrTaken`.

### SD3 — Registry entries store no credentials ✓

`queryendpoint.Endpoint` stores no authentication secret. For generic listed endpoints, a client sends the same ClickHouse credential configured for the environment target, and a forwarding gateway passes it through.

Endpoints that distinguish co-resident callers from other local processes keep their credentials outside this registry. In particular, the introspection plane's `/query` endpoint requires `Authorization: Bearer <SealedToken>` whenever a query reads a sealed dataset, or on every request when `RequireAuthAll` is enabled ([`public/keelson/runtime/introspect/introspecthttp/server.go`](../../public/keelson/runtime/introspect/introspecthttp/server.go)). The introspection host publishes that per-process token through the separate hook `introspect.LocalQueryToken()` ([`public/keelson/runtime/introspect/endpoint.go`](../../public/keelson/runtime/introspect/endpoint.go)).

### SD4 — The existing introspection hooks remain in place ✓

`introspect.LocalQueryEndpoint()`, `introspect.LocalQueryToken()`, and the predicates published beside them keep their existing callers. `apps/play` reads `introspect.LocalQueryEndpoint()` to route introspection queries and enforce the locality wall ([ADR-0145](./0145-sealed-app-data.md) §SD5), and reads `introspect.LocalQueryToken()` to attach the per-process bearer token when targeting that endpoint. The `queryendpoint` registry adds discovery by name without transferring dispatch, locality, or authentication decisions.

### SD5 — Listing grants no locality exemption ✓

Appearing in `queryendpoint` grants an endpoint no special trust; it is treated like any typed URL. An endpoint forwarding queries to an external database remains subject to the locality wall: any statement referencing sealed data is refused unless that target has proven it reaches this process's introspection plane.

### SD6 — play lists every registered endpoint ✓

`apps/play`'s Endpoint menu lists every registered endpoint after the introspection preset and pins its URL like a typed target. `apps/play` sends its configured ClickHouse credential to pinned targets, and attaches `introspect.LocalQueryToken()` as a bearer token when the target matches `introspect.LocalQueryEndpoint()` ([`apps/play/play_client.go`](../../apps/play/play_client.go)).

## Alternatives

- **Add another process-wide hook per endpoint.** Rejected. Callers would need a separate exported function per server and would have no unified list for menus.
- **Store a per-endpoint secret inside `queryendpoint.Endpoint`.** Rejected. Keeping credentials out of a general discovery list prevents every endpoint menu or lookup from handling bearer tokens. Endpoints needing per-process caller authentication (such as the introspection plane's `SealedToken`) publish their credential through a dedicated hook (`introspect.LocalQueryToken`) scoped to callers targeting that endpoint.
- **Expose endpoints only as an introspection SQL table.** Deferred (see Deferred below). In-process menus and dispatchers need a direct Go function call instead of a SQL round trip.
- **Serve the endpoint list over an in-process bus subject.** Rejected. Request/reply messaging adds serialization overhead for a read of local process memory among co-resident callers.
- **Pass each endpoint's port via environment variables.** Rejected. Loopback servers bind ephemeral ports at runtime, so their URLs are unknown before startup.

## Consequences

- Windows can list every local SQL endpoint served by the running binary without hardcoding binary-specific hooks, and viewers can resolve datasources by name. Launch configurations and applets resolve only `default` and `introspection`; arbitrary listed names are deferred.
- Forwarding endpoints receive only the database credentials the client already holds, widening no privileges.
- Name collisions fail loudly when the second endpoint tries to publish.

## Deferred

- **Arbitrary listed endpoint names in launch configs and applets.** Documents admit only `default` and `introspection`. Trigger: the first committed applet that queries another listed endpoint.
- **`keelson('query_endpoints')` introspection table.** Trigger: the first diagnostic or user query that needs to inspect active process endpoints in SQL.

## Status

Accepted 2026-12-26. Fully implemented in [`public/keelson/runtime/queryendpoint`](../../public/keelson/runtime/queryendpoint), published by [`public/keelson/runtime/introspect/introspecthost`](../../public/keelson/runtime/introspect/introspecthost), and wired into [`apps/play`](../../apps/play) (SD1–SD6).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0094](./0094-keelson-introspection-tables.md): the introspection plane and its `/query` endpoint.
- [ADR-0135](./0135-app-launch-requests.md): launch requests and endpoint selection.
- [ADR-0145](./0145-sealed-app-data.md): sealed app data and the locality wall.
- [ADR-0361](./0361-the-playground-is-a-launch-kind-the-runtime-owns-and-the-host-resolves.md): playground launch configuration and its endpoint field.
