---
type: adr
status: accepted
date: 2026-11-17
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0376: A deployment restates app properties by a SQL override over keelson.apps

## Context

An app's manifest is authored in source code and compiled into every binary that links it. Downstream binaries link apps written upstream, and operators run binaries they did not compile. Both often need different metadata for an app: a maturity grade valid for a specific deployment ([ADR-0375](./0375-an-app-states-its-maturity-a-grade-on-the-manifest-and-two-columns-on-keelson-apps.md), leaves grades as unchecked affirmations), a topic matching local organization, or a display name using local terminology.

SQL predicates over `keelson.apps` control which apps a host can open (`KEELSON_LAUNCHABLE_APPS_WHERE`, [ADR-0272](./0272-limit-launchable-apps-with-a-sql-predicate.md)), which headless apps start or are denied as services (`KEELSON_SERVICES_WHERE`, [ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md); `KEELSON_SERVICES_DENY_WHERE`, [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md)), and which apps may request agent task grants (`BOXER_AGENT_COORDINATORS_WHERE`, [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)). Those predicates see only what compiled manifests declare. Promoting an ungraded app into a "supported apps only" deployment would force operators to list its app ID inside every predicate, reintroducing the manual allowlists ADR-0272 rejected.

In addition, the launcher, agent `describe`, and launch-kind resolution read manifests directly from the Go `app.Registry`. An override applied only to SQL queries would leave the Go registry disagreeing with `keelson.apps`.

## Decision

### SD1 — The override is a SELECT over keelson.apps ✓

An override is a ClickHouse `SELECT` statement returning `id` and any subset of the writable columns (SD3). Each returned row updates that app; apps omitted from the result keep their original properties, and omitted columns keep their existing values. Both explicit lists and rule-based expressions work:

```sql
-- update specific apps
SELECT id, 'supported' AS maturity FROM apps WHERE id IN ('.../a', '.../b')
-- update every matching app by expression
SELECT id, if(has(topics, 'sql'), arrayPushBack(keywords, 'query'), keywords) AS keywords FROM apps
```

The statement may read external sources reachable by `clickhouse-local`, such as a `file()` table of deployment overrides. It cannot remove apps; deciding which apps run remains the job of the selection predicates.

### SD2 — Two sources, applied in order ✓

`hostboot.Options.AppsOverrideSql` supplies the downstream binary's override in Go wiring, and `KEELSON_APPS_OVERRIDE_SQL` supplies the operator's override from the environment. The operator's statement runs over the table left by the binary's statement, allowing deployments to refine compiled defaults.

### SD3 — Only descriptive columns are writable ✓

Six descriptive columns are writable: `display`, `summary`, `icon`, `topics`, `keywords`, and `maturity`. They control how an app is named, categorized, and graded.

Two columns derive from those writable fields: `maturity_rank` (from `maturity` via `Maturity.Rank()`) and `title` (from `display` and `icon` via `WindowTitle()`). The registry recomputes both. In [`checkDerived`](../../public/keelson/runtime/appoverride/appoverride.go), a statement may return either derived column unchanged or set to the exact value implied by the updated writable fields; any other value is refused. Changing `title` without changing `display` or `icon` is refused, and changing `maturity_rank` without setting `maturity` to match is refused.

Every other column must keep its original value. Read-only columns include:

- `launchable` and `coordinator`, which the host controls and which the service and coordinator predicates enforce as ceilings;
- `caps`, because the bus enforces declared capabilities and changing the table alone would misrepresent runtime authority;
- `kind`, `surface`, `registration`, `launch_kind`, and origin columns (ADR-0158 §SD5, [ADR-0339](./0339-app-origin-observed-at-registration.md)), which record provenance and structural properties.

Any column absent from `keelson.apps` is refused so misspelled column names fail fast.

### SD4 — Evaluated once at boot, before the launch limit ✓

Overrides run once during startup on `clickhouse-local` through the same table registry used by selection predicates, ensuring every predicate evaluates the overridden values. As in ADR-0272 §SD2, apps registered after boot keep their declared values.

When neither source is set, nothing runs and `clickhouse-local` is not started. When an override is set, any failure halts host startup: an unavailable `clickhouse-local` binary, a SQL execution error, a row referencing an unregistered or duplicate app ID, a forbidden or unknown column, or an overridden manifest failing `Manifest.Validate`. Each batch applies atomically or not at all.

### SD5 — Overrides apply to the app registry ✓

`Registry.OverrideManifests` ([`public/keelson/runtime/app/registry_override.go`](../../public/keelson/runtime/app/registry_override.go)) updates the manifests served by the registry, keeping the launcher, agent operations, and `keelson.apps` consistent. `AppI.Manifest`, which an individual app instance returns directly, is unaffected.

### SD6 — The table records overridden columns ✓

`keelson.apps.overridden` lists the column names replaced on each app, so `WHERE notEmpty(overridden)` identifies modified apps and predicates can distinguish author-declared grades from deployment-assigned ones. This column records every change applied through `Registry.OverrideManifests`, including programmatic overrides from Go (for example, the splash window updating `surface_hints` after sizing itself to artwork). Queries checking only SQL deployment overrides filter by the six writable columns from SD3.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `hostboot.Options.AppsOverrideSql` | adds binary-level SQL override string | [`public/keelson/runtime/hostboot`](../../public/keelson/runtime/hostboot) startup sequence |
| `KEELSON_APPS_OVERRIDE_SQL` | adds operator SQL override environment variable | [`doc/env-vars.md`](../env-vars.md) |
| `app.Registry.OverrideManifests` | adds atomic manifest override and tracking | [`public/keelson/runtime/app/registry_override.go`](../../public/keelson/runtime/app/registry_override.go) |
| `keelson.apps.overridden` | adds string-list column naming overridden fields | [`public/keelson/runtime/introspect/providers`](../../public/keelson/runtime/introspect/providers) |
| [`public/keelson/runtime/appoverride`](../../public/keelson/runtime/appoverride) | adds SQL evaluation and diff validation package | `hostboot` boot pipeline |

## Alternatives

- **Rewrite every query reading `keelson.apps`.** Wrapping queries in `WITH apps AS (<override>)` would cover late-registered apps, but it would inject a subquery into every read and leave Go readers such as the launcher out of sync. Boot-time evaluation matches the existing selection predicates.
- **Accept overrides only as a Go struct.** Serves downstream binaries but excludes operators, and cannot express table-wide rules such as updating every app tagged with topic `sql`.
- **Make every column writable.** Overriding `launchable` would bypass the ceiling enforced by service and coordinator predicates, and overriding `caps` or provenance would decouple the table from runtime enforcement.
- **Require one output row per registered app.** Returning all rows fits expression rewrites, while returning only changed rows fits override tables. Keeping omitted rows unchanged supports both patterns while preventing app deletion.

## Consequences

- Running app metadata (names, topics, or grades) may differ from compiled manifests. The `overridden` column and boot log record these changes; source files do not.
- The introspection SQL grammar rejects `* REPLACE (...)` and `* EXCEPT (...)`, so override queries list their output columns explicitly. Because omitted columns keep their values, only brevity is affected.
- `KEELSON_APPS_OVERRIDE_SQL` is spliced into a query and holds the same trust level as other process environment variables, matching the selection predicates.
- Each active override source adds two `clickhouse-local` round trips at boot (reading the baseline table and evaluating the override query).

## Migration — Tier 1

Nothing to migrate. All additions are backwards-compatible. Hosts without `hostboot.Options.AppsOverrideSql` or `KEELSON_APPS_OVERRIDE_SQL` skip override evaluation and do not invoke `clickhouse-local`.

## Verification plan — Tier 1

- **Unit tests.** Default `go test` in [`public/keelson/runtime/appoverride/appoverride_test.go`](../../public/keelson/runtime/appoverride/appoverride_test.go) verifies diff validation, derived-column checks (`maturity_rank` and `title`), unknown/read-only column refusals, and end-to-end SQL evaluation on `clickhouse-local` when installed. [`public/keelson/runtime/app/registry_override_test.go`](../../public/keelson/runtime/app/registry_override_test.go) verifies `Registry.OverrideManifests`, validation-failure atomicity, and `overridden` tracking.
- **Regression signals.** A read-only column accepted by `Diff`; a mismatched `title` or `maturity_rank` accepted; a partial override surviving a validation error; launcher and `keelson.apps` disagreeing after boot.

## Status

Accepted 2026-12-26. Fully implemented in [`public/keelson/runtime/appoverride`](../../public/keelson/runtime/appoverride), [`public/keelson/runtime/app/registry_override.go`](../../public/keelson/runtime/app/registry_override.go), [`public/keelson/runtime/hostboot`](../../public/keelson/runtime/hostboot), and [`public/keelson/runtime/introspect/providers`](../../public/keelson/runtime/introspect/providers) (SD1–SD6).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0158](./0158-app-classification-topics-keywords-kind.md): topics, keywords, and kind.
- [ADR-0272](./0272-limit-launchable-apps-with-a-sql-predicate.md): launch limit and the boot-time evaluation model.
- [ADR-0339](./0339-app-origin-observed-at-registration.md): app origin columns.
- [ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md): headless services predicate.
- [ADR-0414](./0414-services-start-and-stop-while-the-host-runs.md): runtime service claims and the deny predicate.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md): coordinator predicate.
- [ADR-0375](./0375-an-app-states-its-maturity-a-grade-on-the-manifest-and-two-columns-on-keelson-apps.md): app maturity grades.
