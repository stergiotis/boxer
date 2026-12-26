---
type: adr
status: accepted
date: 2026-12-24
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0438: Capability system unification — algebraic bus filters, monotonic authority lattice, and dual-lattice exits

## Context

Keelson's capability controls grew across three dozen decisions into four overlapping mechanisms:

1. **Bus subject filters** (ADR-0026): static `Manifest.Caps` and dynamic Powerbox handles on `inprocbus`, serving as architectural hygiene within one process.
2. **Agentic task grants and ceilings** (ADR-0269, ADR-0280, ADR-0298, ADR-0300, ADR-0302, ADR-0409, ADR-0412): stateful bearer handles scoping windows, launches, desktop verbs, untyped destination strings, ceilings, moderator lowerings, minted links, and depth-1 derived sub-runs.
3. **Information-flow labels and cell exits** (ADR-0145, ADR-0307, ADR-0311, ADR-0312, ADR-0317): a confidentiality-and-integrity label lattice (`agentrun.Label`) running alongside the legacy binary `SensitivityConfined` bit and a separate prompt-injection taint map in `runtime/agent`.
4. **Auxiliary authorization controls**: a standalone PEP/PDP with obligations in `runtime/capture`, AST SQL table gating in `keelsonquery`, and Go interface narrowing on mount contexts.

A 2026-12-24 audit of the implementation found five structural gaps caused by missing algebraic invariants across those mechanisms:

- **Non-monotonic moderator lowerings on root tasks:** Derived tasks kept a separate `lowered` floor, while root tasks stored moderator clamps in `t.ceiling`. Subsequent `SubjectAuthority` or `SubjectRequest` calls overwrote those clamps and attributed the result to `"person"`.
- **Integrity and taint did not gate host decisions:** `agent`'s taint state affected UI badges and audit rows only. Unattended mode (ADR-0298) auto-approved widenings on tainted tasks, `cell.Decide` ignored `Label.Level`, and ADR-0307 law L15 (endorsement of consequential acts after untrusted input) ran inside the chat coordinator only, outside the host dispatcher.
- **Non-atomic or non-retroactive revocation:** `inprocbus.Client.RemoveCap` left active subscriptions open. `agent`'s `endTaskAsked` released `mu` before revoking children while several readers checked `t.revoked` and missed expired tasks (`t.endedNow()`). Lowering a window to `ModeObserve` left pending proposals acceptable.
- **Non-orthogonal types and missing sender checks:** `Ceiling.normal()` cleared `Effect` under `ModeObserve` while leaving `Launch`, `Desktop`, and `Reach` active, and `Ceiling.Level()` still reported `LevelRead`. Untyped `destinations []string` overloaded exact endpoints, delimiter-bounded standing consents, and notification bindings (`adhocdata` matched `expose:` prefixes without delimiter boundaries). `SubjectAllowed` checked single-entry containment without combining per-direction filters, and `ValidateCapPattern` allowed `runtime.>`, `_INBOX.>` publish, and cross-app subjects. Several services (`persist`, `watchbill`, `fsbroker` `SenderInstance`, `clipboardbroker`, `ladingpublish`) missed sender-ownership checks or leaked bus clients on close.
- **Dead and decorative controls:** `SubjectFilter.Sticky` was unused after the cap broker's retirement, `fsbroker.HandleModeBundle` had no handle verbs, `cell/budget.go` metered only `runtime/llm`, and `runtime.ch.server.read.*` had no bus subscriber.

## Decision

We consolidate keelson's capability controls into **three orthogonal, algebraically closed layers** and remove dead or duplicated controls.

### SD1 — Symmetric bus pattern grammar, bitmask directions, capability replies, and membrane revocation ✓

- **Pattern grammar (`app.ValidateCapPattern` / `inprocbus.ValidatePattern`):** Manifest capability patterns accept only three roots: `runtime.<service>.<...>`, `app.<own-alias>.<...>`, and `ext.<module>.<...>`. Each pattern requires at least three tokens and a concrete second token (never `*` or `>`), and `_INBOX` is rejected in manifests. `Manifest.Validate` also enforces `CapReachesOperationSubjects`, rejects cross-app `runtime.audit.*` caps, rejects empty derived `SubjectAlias`, and validates `PersistedKeys` against wildcards and malformed tokens. `inprocbus.NewClient` and `Client.AddCap` validate bus patterns with `inprocbus.ValidatePattern`, permitting internal service and test subjects while rejecting empty, malformed, or bare-wildcard patterns.
- **Bitmask directions (`app.CapDirectionE`):** Directions form a 2-bit bitmask (`Pub = 1`, `Sub = 2`, `Both = 3`; `Unspecified = 0` is always refused). `SubjectAllowed` checks exact per-direction union, so separate `Pub` and `Sub` filters together satisfy `Both`. Concrete `Publish` rejects wildcard subjects, and `Subscribe` rejects any pattern covering `_INBOX`.
- **Capability-bound replies (`Client.Reply`):** `inprocbus` mints 128-bit cryptographic inbox nonces and tracks active request reply inboxes as responder-bound, one-shot entries. `Client.Reply(msg, payload)` replies to a live inbox received by a matched responder on a subscribed request without requiring `_INBOX.>` publish capabilities in manifests or services. `SubscribeInbox` handles are never reachable via `Client.Reply`. `(*inprocbus.Inst).NewServiceClient` constructs sub-only service clients with managed `Close()`, and `keelson('subscriptions')` redacts `_INBOX.*` patterns.
- **Membrane revocation (`Client.RemoveCap` / `Client.RemoveCapDir`):** `RemoveCapDir(pattern, dir)` removes matching direction bits (added beside the unchanged 1-arg `RemoveCap(pattern)`) and atomically unsubscribes every active subscription no longer covered by the remaining capability set. `inprocbus` audits all `Request` calls and capability denials on `Publish`, `Subscribe`, `Reply`, and `Request`.
- **Retired decorative manifest caps:** `SubjectFilter.Sticky` is removed. Manifests move off unsubscribed `runtime.ch.server.read.*` bus caps and record direct server reads in `Manifest.ExternalReads` until a broker mediates them.

### SD2 — Service isolation contracts match subject capabilities ✓

- **`persist`:** Refuses requests when `msg.Sender`'s alias disagrees with the subject alias (ending warn-only handling). Resolves `PersistedKeys` through `SetRegistry` (wired in `hostboot`) without bypassing registered-app checks, validates persisted keys against wildcards, and auto-injects per-key caps `runtime.persist.<alias>.<key>.*` from `Manifest.PersistedKeys` in place of wildcard `runtime.persist.<alias>.>`.
- **`fsbroker`:** Verifies `msg.SenderInstance == h.instanceKey` on handle operations, rejecting mismatched zero or non-zero keys. Confirms `ClientByInstance` and live client status under lock before inserting a handle in `Resolve`, closes the bus client on startup failure, scopes `HandleModeWatch` caps by direction (`Pub` for control, `Sub` for events), enforces `maxWriteBytes` on `handleWrite`, and removes uncallable `HandleModeBundle`.
- **`watchbill`:** Scopes client bus capabilities by job-kind prefix (`watchbill.ClientCapsFor`) alongside queue-wide `watchbill.AdminCaps()`. Enforces kind-prefix ownership on enqueue, get, list, cancel, and retry without leaking unauthorized job kinds in refusals or falling back to `DefaultRegistry` for closed clients. Collaborating apps can share a declared kind namespace without accessing unrelated apps' jobs.
- **`clipboardbroker`:** Authenticates `Resolve` senders, gates writes through `cell.GateExit` outside locks while returning refusal reasons, propagates labels, and expires handles on window close.
- **`ladingpublish` and `trail`:** `ladingpublish` (wired with `Cell` and delegation in `hostboot`) requires attested `OnBehalfOf` tier and integrity level, caps managed-host ceilings by `Clearances.Export`, and enforces `MaxBytes` before scanning snapshot names, file paths, file bodies, and cross-file boundaries for canaries. `trail.AuditClientCaps` scopes audit subscriptions to validated `AuditSubjectOf(appId)`.

### SD3 — Monotonic agentic authority lattice and typed destinations ✓

- **Typed destinations (`agent.DestinationCap`):** Replaces untyped `destinations []string` with a closed tagged union covering exact endpoints (`http`, `clickhouse`, `keelson`), delimiter-bounded standing consents (`publish`, `git`, `expose`, matched exactly or at `/`, `:`, `_`, `-`, or `.` boundaries), and notification bindings (`notify`). Empty, whitespace, and `"llm:..."` values are rejected. Validation, matching, and `Reach()` are total methods on the type.
- **Monotonic `lowered` floor:** Every task (root and derived) holds the person's ceiling and a monotonically non-increasing moderator floor in `lowered`. Effective authority always satisfies:
  `Effective(t) = Effective(parent(t)) ⊓ Granted(t) ⊓ PersonCeiling(t) ⊓ Lowered(t)`.
  Neither `SubjectAuthority` nor `SubjectRequest` can raise `lowered` or mutate the person's ceiling prior to approval; `lowered` is permanently monotonic for the task's lifetime (any host-chrome reset is deferred).
- **Orthogonal `Ceiling` enforcement:** `Ceiling.normal()` clamps out-of-range enums fail-closed, and `Ceiling.Level()` accounts for `Launch`, `Desktop`, and `Reach` so a `LevelRead` ceiling never permits window launches, desktop mutations, or egress. Every task operation enforces effective ceiling before grants, and ceiling drops expire pending requests above the new ceiling across all descendants.
- **General monotone `Derive` and atomic revocation:** `Derive(parent, mask)` computes `child = parent ⊓ mask` at arbitrary depth, lifting the depth-1 limit. Derivation snapshots root launches when `Windows` is set with empty `Launches`, clamps `DurationMs`, and intersects derived destinations with parent and ceiling bounds. Ending a task revokes the entire descendant subtree atomically under one lock acquisition, and live-task checks use `endedNow()`. Dropping a window's mode discards invalidated pending proposals, and proposal acceptance and dispatch re-verify full effective authority (parent chain, ceiling, window mode, law L15 taint, and call accounting) under lock.
- **Minted links and scoped coordinator events:** `linkRecord` derives `AuthorLevel` monotonically from the task's verified label and taint state (raising tainted model links to `LevelOtherModel` without lowering to `LevelExternal`) alongside `AuthorTier`. `FollowLink` detaches a newly opened window if the link call is refused before any authorless reuse. `agent.ClientCaps(coordinatorAppId, reason)` scopes coordinator events by sanitized full `AppIdT` (`EventsPatternFor`), and `SubscribeEvents` fails closed when the bus does not expose the caller's app ID.

### SD4 — Dual-lattice DIFC and a single exit gate

- **Label propagation (`agentrun.Label` and `agent.taints`):** `agentrun.Label` holds the 5-level integrity lattice (`LevelPerson < LevelSystem < LevelExternal < LevelOwnModel < LevelOtherModel`, tainted when `Level >= LevelExternal`) alongside TLP confidentiality tiers. `agent.taints` tracks explicit taint sources and host-recorded human endorsements alongside `Label.Level`, joins resolved reference labels before `onBehalfOf`, and forwards `CallContext.Level` and `Tier` to exit services (`llm`, `httpegress`, `ladingpublish`). `SensitivityConfined` bridges into `cell.GateExit` via `StrictConfined` and `ConfinedTier`. `Derive` joins child labels back into the parent on return.
- **Host-enforced integrity and endorsement (ADR-0307 law L15):** `agent.Service` enforces law L15 before dispatching `OperationEffectConsequential` calls on tainted tasks, including reference-tainted calls and re-verification under lock during routing. Unattended mode (`unattended.autoDecides`) refuses auto-approval of widenings and consequential acts on tainted tasks or conversations without a host-verified endorsement. `cell.Decide` evaluates confidentiality monotonically across `(sink.Clearance, label.Tier]` and evaluates integrity (`Label.Level`) whenever a sink opts in via `Sink.CheckLevel`.
- **Unified exit gate (`cell.GateExit`):** All five cell exits (`llm`, `httpegress`, `clipboardbroker`, `adhocdata`, `ladingpublish`) route through `cell.GateExit`. The gate evaluates confidentiality approval (`ConfidentialityApproved`) and integrity endorsement (`IntegrityEndorsed`) independently, and checks planted canaries and protected-body shingles via `Declaration.Leaks` (covering percent-decoded and delimiter-split URL paths and HTTP redirects in `httpegress`, plus metadata and cross-file boundaries in `ladingpublish`). `adhocdata` re-verifies managed-host export clearance on every exposed dataset read, and `llm/gate` joins `cc.Tier` and `cc.Level` with `proof.Label`. Optional exit byte budgets (`ExitBudgetI`) are wired in `httpegress`; `llm` continues to meter `bytes.sent` through `ration.Ledger`.
- **Loopback `/query` SQL gate and sealed auth:** `introspecthttp` `/query` enforces a fail-closed SQL gate (AST, scope, table functions, registered tables, `AllowedTables`, and `ForeignInOperand`, matching `keelsonquery.Gate`). `/tables` filters by `AllowedTables`, and `/query` requires the server's per-process bearer token whenever a query references a sealed dataset.

### Deferred / staged follow-ups

- Retiring the legacy `SensitivityConfined` enum across all query engines (bridged through `cell.GateExit` ahead of removal).
- Consolidating `agent.taints` fully into `agentrun.Label`.
- Folding `runtime/capture` obligations into `cell.GateExit`.
- Wiring a default host-wide `ration.Ledger` exit budget across all five exits.
- Adding a host-chrome action to reset a task's `lowered` moderator floor.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `app.SubjectFilter`, `app.CapDirectionE`, `app.ValidateCapPattern` | `Sticky` removed; `CapDirectionE` bitmask; stricter 3-root grammar without `_INBOX` | `app.Registry`, `inprocbus`, service `ClientCaps` helpers, [`apps/capinspector`](../../apps/capinspector), [`apps/imztop`](../../apps/imztop), [`apps/notebook`](../../apps/notebook) |
| `inprocbus.Client`, `(*inprocbus.Inst).NewServiceClient` | Responder-bound one-shot `Reply(msg, payload)` added; `RemoveCapDir(pattern, dir)` membrane revocation added beside unchanged 1-arg `RemoveCap(pattern)`; `NewServiceClient` | Runtime bus services (`persist`, `fsbroker`, `watchbill`, `clipboardbroker`, `ladingpublish`, `chlocalbroker`, `appletstore`, `appstate`, `browserhost`) |
| `watchbill` bus subjects | Kind-prefix scoped `watchbill.ClientCapsFor` and queue-wide `watchbill.AdminCaps()` | Watchbill clients and workers |
| `agent.Ceiling`, `agent.DestinationCap`, `agent.DeriveRequest`, `agent.ClientCaps` | Orthogonal scope and supervision, monotonic `lowered` moderator floor, tagged destination union, arbitrary-depth `Derive`, coordinator-scoped `agent.ClientCaps(coordinatorAppId, reason)` | [`apps/chat`](../../apps/chat), `adhocdata`, `httpegress`, `sessiondata`, `llm`, `linkhost` |
| `cell.Decide`, `cell.GateExit`, `agentrun.Label`, `introspecthttp` | Monotonic confidentiality and opt-in integrity gating with independent approvals; unified exit gate; `/query` scope and `IN` gate with sealed bearer auth | `llm`, `httpegress`, `clipboardbroker`, `adhocdata`, `ladingpublish`, `chserver`, `introspecthost`, [`apps/play`](../../apps/play), [`apps/chat`](../../apps/chat) |

## Alternatives

- **Cryptographic capability tokens (Biscuit / UCAN / Macaroons) in-process.** Rejected for in-process dispatch because host-held handles already provide synchronous, zero-latency revocation without revocation lists; we adopt their monotone attenuation algebra without cryptographic overhead.
- **Dual-LLM control/data-flow separation (CaMeL) in place of run-level DIFC.** Deferred (consistent with ADR-0307) because an interactive desktop host needs conversational tool use. Enforcing integrity and endorsement in the host TCB closes the practical prompt-injection gap without a custom planner interpreter.
- **Expanding `capture`'s XACML-style PEP/PDP to all exits.** Rejected because `cell.ApprovalPolicy` plus structured obligations achieves the same expressiveness with a single policy engine.
- **Keeping exit checks split across five bespoke implementations.** Rejected because separate ad-hoc bridges between `SensitivityConfined`, `cell.Declaration`, and `agentrun.Label` produced divergent enforcement across `llm`, `httpegress`, `clipboardbroker`, `adhocdata`, and `ladingpublish`.

## Consequences

### Positive

- Moderator clamps, derived sub-runs, and bus revocations satisfy testable monotonicity and membrane invariants.
- Prompt-injection taint and integrity levels gate automated approvals and consequential acts inside the host TCB, independent of any single coordinator app.
- Removing `Sticky`, `HandleModeBundle`, and `_INBOX` manifest boilerplate while unifying exit checks behind `cell.GateExit` reduces duplicate policy logic and reports refusals with consistent reasons.

### Negative

- Tightening `ValidateCapPattern`, `persist`, and `watchbill` breaks callers that relied on wildcard `runtime.>` / cross-app `persist` / unscoped `watchbill` subjects.
- Enforcing integrity gating in `unattended` mode causes tainted unattended runs to pause for human endorsement on widenings and consequential acts.
- Requiring bearer authentication on loopback `/query` requests touching sealed datasets requires co-resident clients (such as [`apps/play`](../../apps/play)) to attach `introspect.LocalQueryToken()`.

### Neutral

- Formal Quint and Alloy models under [`verification/formal/keelson/capabilities`](../../verification/formal/keelson/capabilities) join the formal specification suite beside [`verification/formal/caching`](../../verification/formal/caching).

## Migration — Tier 1

- **Breaks.** `SubjectFilter.Sticky` is removed. `inprocbus.Client.RemoveCapDir(pattern, dir)` is added beside the unchanged 1-arg `RemoveCap(pattern)`. Manifests declaring `_INBOX`, `runtime.>`, cross-app `runtime.audit.*`, or wildcard `PersistedKeys` fail `Validate` (manifests moved off `runtime.ch.server.read.*` to `Manifest.ExternalReads`, while `ValidateCapPattern` still accepts the pattern). `watchbill.ClientCaps` becomes kind-scoped `watchbill.ClientCapsFor`, with `watchbill.AdminCaps()` for queue-wide tools. `agent.ClientCaps` adds a leading `coordinatorAppId` argument (`agent.ClientCaps(coordinatorAppId, reason)`). `POST /query` against sealed datasets requires `Authorization: Bearer <SealedToken>`.
- **Path.** Stages 1–5 shipped together (commit `f55c6fd`): localized `agent`/`linkhost`/`adhocdata`/`llm`/`cell` fixes (Stage 1), bus grammar, `Reply`, membrane revocation, and dead-code removal (Stage 2), and service isolation contracts (Stage 3). Stages 4–5 delivered typed destinations, `Ceiling`, general `Derive`, unified `cell.GateExit`, and the `/query` SQL gate with sealed bearer auth. The items under *Deferred / staged follow-ups* remain separate work.
- **Regeneration.** No IDL or leeway codec changes are required unless `factsstore` drops the retired `MembGrantSticky` column in a later schema cut (kept readable for historical rows).
- **Removed APIs.** `Sticky` and `HandleModeBundle` are removed outright; `SensitivityConfined` stays bridged through `cell.GateExit` ahead of removal.

## Verification plan — Tier 1

- **Lane.** Default `go test -tags="$(cat ./tags)" -race ./...` (plus `go test -tags="boxer_unattended" -race ./public/keelson/runtime/agent/...`), [`scripts/ci/lint.sh`](../../scripts/ci/lint.sh) (`go-vet`, `gofmt`, `packageprops`, `contracts`), `./boxer.sh gov codelint` / `doclint`, and formal checks under [`verification/formal/keelson/capabilities`](../../verification/formal/keelson/capabilities) (`quint typecheck`, `quint test`, randomised safety trace sweeps, counterfactual `*_unsafe_*.qnt` checks, and Alloy 6 assertions; see [`verification/formal/keelson/capabilities/README.md`](../../verification/formal/keelson/capabilities/README.md) for commands and sample counts).
- **What would fail.** Algebraic lattice tests fail on any non-monotonic `lowered` or `Derive` step. Membrane tests fail if a revoked subscription delivers a message or an unauthorized responder replies to a request inbox. DIFC negative tests fail if a tainted task auto-widens or executes an unendorsed consequential op. SQL-gate tests fail if `/query` admits bare paths, foreign `IN` operands, unsafe table functions, or unauthenticated sealed dataset reads. Counterfactual Quint models confirm each invariant catches the regression it models.
- **Gap.** In-process Go apps remain in one address space (ADR-0026 hygiene boundary); OS compartment enforcement stays scoped to ADR-0207 (proposed) and external sandboxes.

## Updates to accepted records

When this ADR is accepted, append dated `## Updates` entries pointing here in ADR-0026, ADR-0269, ADR-0280, ADR-0298, ADR-0307, ADR-0311, ADR-0312, ADR-0409, and ADR-0412.

## Status

Accepted 2026-12-26. Stages 1–5 (commit `f55c6fd`) implemented SD1–SD3 and the core SD4 unified exit gate and `/query` SQL gate, alongside the formal Quint and Alloy 6 models (commit `fa42ff7`) under [`verification/formal/keelson/capabilities`](../../verification/formal/keelson/capabilities). The items under *Deferred / staged follow-ups* (retiring `SensitivityConfined`, consolidating `agent.taints` into `agentrun.Label`, folding `runtime/capture` obligations, wiring a default host-wide `ration.Ledger` exit budget, and any host-chrome reset for `lowered`) remain open.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- ADR-0026: app runtime and capability subjects.
- ADR-0145: sealed app data.
- ADR-0207 (proposed): trust boundaries and compartments.
- ADR-0269: app operations and task grants.
- ADR-0280: capability ceiling and ladder.
- ADR-0298: unattended mode.
- ADR-0300, ADR-0302: rations and moderator escalations.
- ADR-0307, ADR-0311, ADR-0312, ADR-0317: cell threat model, labels, exits, and clipboard/export exit gate.
- ADR-0381 (proposed): standing permissions.
- ADR-0396: host app contract.
- ADR-0409: minted operation links.
- ADR-0412: derived sub-run tasks.
