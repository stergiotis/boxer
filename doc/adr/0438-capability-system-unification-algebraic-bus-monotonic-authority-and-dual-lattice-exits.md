---
type: adr
status: proposed
date: 2026-12-24
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0438: Capability system unification — algebraic bus filters, monotonic authority lattice, and dual-lattice exits

## Context

Keelson's capability controls grew across three dozen decisions into four overlapping mechanisms:

1. **Bus subject filters** (ADR-0026): static `Manifest.Caps` and dynamic Powerbox handles on `inprocbus`, framed as architectural hygiene rather than process isolation.
2. **Agentic task grants and ceilings** (ADR-0269, ADR-0280, ADR-0298, ADR-0300, ADR-0302, ADR-0409, ADR-0412): stateful bearer handles scoping windows, launches, desktop verbs, untyped destination strings, ceilings, moderator lowerings, minted links, and depth-1 derived sub-runs.
3. **Information-flow labels and cell exits** (ADR-0145, ADR-0307, ADR-0311, ADR-0312, ADR-0317): a confidentiality-and-integrity label lattice (`agentrun.Label`) running alongside the legacy binary `SensitivityConfined` bit and a separate prompt-injection taint map in `runtime/agent`.
4. **Auxiliary authorization surfaces**: a standalone PEP/PDP with obligations in `runtime/capture`, AST SQL table gating in `keelsonquery`, and Go interface narrowing on mount contexts.

A 2026-12-24 audit of the implementation identified structural gaps caused by missing algebraic invariants across those mechanisms:

- **Moderator lowerings on root tasks are not monotonic:** derived tasks keep a separate `lowered` floor, whereas root tasks store moderator clamps in `t.ceiling`, which subsequent `SubjectAuthority` or `SubjectRequest` calls overwrite and attribute to `"person"`.
- **Integrity and taint do not gate host decisions:** `agent`'s taint state affects UI badges and audit rows only. Unattended mode (ADR-0298) auto-approves widenings on tainted tasks, `cell.Decide` ignores `Label.Level`, and ADR-0307 law L15 (endorsement of consequential acts after untrusted input) is checked inside the chat coordinator rather than in the host dispatcher.
- **Revocation is non-atomic or non-retroactive:** `inprocbus.Client.RemoveCap` leaves active subscriptions open; `agent`'s `endTaskAsked` releases `mu` before revoking children while several readers check `t.revoked` instead of `t.endedNow()`; lowering a window to `ModeObserve` leaves pending proposals acceptable.
- **Non-orthogonal types produce contradictory semantics:** `Ceiling.normal()` clears `Effect` under `ModeObserve` while leaving `Launch`, `Desktop`, and `Reach` active, and `Ceiling.Level()` reports `LevelRead`; untyped `destinations []string` overloads exact endpoints, delimiter-bounded standing consents, and notification bindings (`adhocdata` matched `expose:` prefixes without delimiter boundaries); `SubjectAllowed` evaluates single-entry containment rather than per-direction union; `ValidateCapPattern` permits `runtime.>`, `_INBOX.>` publish, and cross-app subjects; and several services fail to enforce sender ownership (`persist`, `watchbill`, `fsbroker` `SenderInstance`, `clipboardbroker`, `ladingpublish`) or leak bus clients on close.
- **Dead and decorative surface:** `SubjectFilter.Sticky` is unused after the cap broker's retirement, `fsbroker.HandleModeBundle` has no handle verbs, `cell/budget.go` meters only `runtime/llm`, and `runtime.ch.server.read.*` has no bus subscriber.

## Decision

We consolidate keelson's capability controls into **three orthogonal, algebraically closed layers** and remove dead or duplicated surfaces.

### SD1 — Symmetric bus pattern grammar, bitmask directions, capability replies, and membrane revocation

- **Pattern grammar (`app.ValidateCapPattern` / `inprocbus.ValidatePattern`):** Manifest capability patterns accept only three roots — `runtime.<service>.<...>`, `app.<own-alias>.<...>`, and `ext.<module>.<...>` — each with a concrete second token (never `*` or `>`) and at least three tokens; `_INBOX` is rejected in manifests and `Manifest.Validate` additionally enforces `CapReachesOperationSubjects`, rejects cross-app `runtime.audit.*` caps, rejects empty derived `SubjectAlias`, and validates `PersistedKeys` against wildcards and malformed tokens. `inprocbus.NewClient` and `Client.AddCap` validate bus patterns via `inprocbus.ValidatePattern` (allowing bus-internal service/test subjects while rejecting empty/malformed/bare-wildcard patterns).
- **Bitmask directions (`app.CapDirectionE`):** Directions form a 2-bit bitmask (`Pub = 1`, `Sub = 2`, `Both = 3`; `Unspecified = 0` is always refused). `SubjectAllowed` checks exact per-direction union: `Both` is satisfied when `Pub` and `Sub` are each covered, even by distinct filters. Concrete `Publish` rejects wildcard subjects; `Subscribe` rejects any pattern covering `_INBOX`.
- **Capability-bound replies (`Client.Reply`):** `inprocbus` mints 128-bit cryptographic inbox nonces and tracks active request reply inboxes as responder-bound, one-shot entries; `Client.Reply(msg, payload)` replies to a live inbox received by a matched responder on a subscribed request without requiring `_INBOX.>` publish capabilities in manifests or services, and `SubscribeInbox` handles are never reachable via `Client.Reply`. `bus.NewServiceClient` constructs sub-only service clients with managed `Close()`. `keelson('subscriptions')` redacts `_INBOX.*` patterns.
- **Membrane revocation (`Client.RemoveCap`):** Removing `(pattern, dir)` removes matching filters and atomically unsubscribes every active subscription no longer covered by the remaining capability set. `inprocbus` audits `Publish`, `Subscribe`, `Request`, and capability denials.
- **Zero decorative manifest caps:** Retire `SubjectFilter.Sticky` and remove unsubscribed `runtime.ch.server.read.*` entries from `Manifest.Caps` (recording direct server reads outside bus caps until a broker mediates them).

### SD2 — Service isolation contracts match subject capabilities

- **`persist`:** Refuse (never merely warn) when `msg.Sender`'s alias disagrees with the subject alias, resolve `PersistedKeys` through `SetRegistry` (wired in `hostboot`) without bypassing registered-app checks, validate persisted keys against wildcards, and auto-inject per-key caps `runtime.persist.<alias>.<key>.*` from `Manifest.PersistedKeys` rather than `runtime.persist.<alias>.>`.
- **`fsbroker`:** Verify `msg.SenderInstance == h.instanceKey` (rejecting mismatched zero/non-zero keys) on handle operations, confirm `ClientByInstance` and live client status under lock before inserting a handle in `Resolve`, close the bus client on startup failure, scope `HandleModeWatch` caps by direction (`Pub` for control, `Sub` for events), enforce `maxWriteBytes` on `handleWrite`, and remove uncallable `HandleModeBundle`.
- **`watchbill`:** Scope bus capabilities by job-kind prefix (`watchbill.ClientCapsFor`) and enforce kind-prefix ownership on enqueue, get, list, cancel, and retry (without leaking unauthorized job kinds in refusals or falling back to `DefaultRegistry` for closed clients), so collaborating apps share a declared kind namespace without accessing unrelated apps' jobs.
- **`clipboardbroker`, `ladingpublish`, `trail`:** Authenticate `clipboardbroker` resolve senders, gate writes through `cell.GateExit` outside locks while surfacing refusal reasons, propagate labels, and expire handles on window close; require attested `OnBehalfOf` tier and integrity level in `ladingpublish` (wired with `Cell` and delegation in `hostboot`), cap managed-host ceiling by `Clearances.Export`, enforce `MaxBytes` before scanning snapshot names, file paths, file bodies, and cross-file boundaries for canaries; scope `trail.AuditClientCaps` to validated `AuditSubjectOf(appId)`.

### SD3 — Monotonic agentic authority lattice and typed destinations

- **Typed destinations (`agent.DestinationCap`):** Replace untyped `destinations []string` with a closed tagged union covering exact endpoints (`http`, `clickhouse`, `keelson`), delimiter-bounded standing consents (`publish`, `git`, `expose` — exact match or `/`, `:`, `_`, `-`, `.` boundary), and notification bindings (`notify`), rejecting empty/whitespace and `"llm:..."` values. Validation, matching, and `Reach()` are total methods on the type.
- **Orthogonal `Ceiling` and monotonic `ModeratorFloor`:** Every task (root and derived) holds `personCeiling` and a monotonically non-increasing `moderatorFloor`. Effective authority is always:
  `Effective(t) = Effective(parent(t)) ⊓ Granted(t) ⊓ PersonCeiling(t) ⊓ ModeratorFloor(t)`.
  Neither `SubjectAuthority` nor `SubjectRequest` can raise `ModeratorFloor` or mutate `PersonCeiling` prior to approval; only a direct human action in host chrome resets `ModeratorFloor`. `Ceiling.normal()` clamps out-of-range enums fail-closed, and `Ceiling.Level()` accounts for `Launch`, `Desktop`, and `Reach` so a `LevelRead` ceiling never permits window launches, desktop mutations, or egress; `windowCheck`, `markCheck`, `read`, `list`, `turn`, `openFor`, and `decideWindowVerb` enforce effective ceiling before grants, and ceiling drops expire pending requests above the new ceiling across descendants.
- **General monotone `Derive` and atomic revocation:** `Derive(parent, mask)` computes `child = parent ⊓ mask` at arbitrary depth (replacing the depth-1 cap and snapshotting root launches when `Windows` is set with empty `Launches`, clamping `DurationMs`, and intersecting derived destinations with parent/ceiling). `endTaskAsked` marks the entire descendant subtree revoked atomically under one lock acquisition (`endSubtreeLocked`); live-task checks use `endedNow()`. `setMode` discards invalidated proposals on mode drop, and `acceptAs` / `route` re-validate full effective authority (including `followParent`, ceiling, window mode, Law L15 taint, `encodeArgs`, and call accounting) under lock before dispatching.
- **Minted links and scoped events:** `linkRecord` derives `AuthorLevel` monotonically from the task's verified label/taint state (raising tainted model links to `LevelOtherModel`, never lowering to `LevelExternal`) and `AuthorTier`; `FollowLink` detaches a newly opened window if the link call is refused before any authorless reuse; `agent.ClientCaps` scopes coordinator events by sanitized full `AppIdT` (`EventsPatternFor`), and `SubscribeEvents` fails closed when the bus does not expose the caller's app ID.

### SD4 — Dual-lattice DIFC and a single exit gate

- **Unified label propagation (`agentrun.Label` + `agent.taints`):** `agentrun.Label` carries the 5-level integrity lattice (`LevelPerson < LevelSystem < LevelExternal < LevelOwnModel < LevelOtherModel`, tainted iff `Level >= LevelExternal`) alongside TLP confidentiality tiers. `agent.taints` tracks explicit taint sources and host-recorded human endorsements alongside `Label.Level`, joins resolved ref labels before `onBehalfOf`, and forwards `CallContext.Level` and `Tier` to exit services (`llm`, `httpegress`, `ladingpublish`). `SensitivityConfined` is bridged through `cell.GateExit` (`StrictConfined` / `ConfinedTier`); retiring the `SensitivityConfined` enum across all query engines and consolidating `agent.taints` fully into `agentrun.Label` remain staged follow-ups.
- **Host-enforced integrity and endorsement (ADR-0307 law L15):** `agent.Service` enforces L15 before dispatching `OperationEffectConsequential` calls on tainted tasks (including ref-tainted calls and re-check under lock in `route`); `unattended.autoDecides` refuses auto-approval of widenings and consequential acts once tainted (including fresh requests on tainted conversations) without a host-verified endorsement; `cell.Decide` evaluates confidentiality monotonically across `(sink.Clearance, label.Tier]` and evaluates integrity (`Label.Level`) whenever a sink opts in via `Sink.CheckLevel`.
- **Unified exit gate (`cell.GateExit`) and `/query` gate:** All five cell exits (`llm`, `httpegress`, `clipboardbroker`, `adhocdata`, `ladingpublish`) route through `cell.GateExit`, which evaluates confidentiality approval (`ConfidentialityApproved`) and integrity endorsement (`IntegrityEndorsed`) independently, checks planted canaries and protected-body shingles (`Declaration.Leaks` — including URL percent-decoded/delimiter-split surfaces and HTTP redirects in `httpegress`, and metadata/cross-file boundaries in `ladingpublish`), re-verifies managed-host export clearance on every exposed dataset read in `adhocdata`, and supports optional exit byte budgets (`ExitBudgetI`, wired in `httpegress` and `llm`; folding `capture`'s obligations into `cell` and wiring a default host-wide `ration.Ledger` budget on all exits are deferred follow-ups). `llm/gate` joins `cc.Tier`/`cc.Level` with `proof.Label`; `Derive` joins child labels back into the parent on return. Loopback `introspecthttp` `/query` enforces a fail-closed AST/scope/table-function/registered-table/`AllowedTables`/`ForeignInOperand` SQL gate (matching `keelsonquery.Gate`), filters `/tables` by `AllowedTables`, and requires the server's per-process bearer token whenever `/query` references a sealed dataset.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `app.SubjectFilter`, `app.CapDirectionE`, `app.ValidateCapPattern` | `Sticky` removed; `CapDirectionE` bitmask; stricter 3-root grammar without `_INBOX` | `app.Registry`, `inprocbus`, service `ClientCaps` helpers, `apps/capinspector`, `apps/imztop`, `apps/notebook` |
| `inprocbus.Client` | Responder-bound one-shot `Reply(msg, payload)` added; `RemoveCap(pattern, dir)` membrane revocation; `NewServiceClient` | Runtime bus services (`persist`, `fsbroker`, `watchbill`, `clipboardbroker`, `ladingpublish`, `chlocalbroker`, `appletstore`, `appstate`, `browserhost`) |
| `watchbill` bus subjects | Kind-prefix scoped client capabilities | Watchbill clients and workers |
| `agent.Ceiling`, `agent.DestinationCap`, `agent.DeriveRequest` | Orthogonal scope/supervision, monotonic `moderatorFloor`, tagged destination union, arbitrary-depth `Derive` | `apps/chat`, `adhocdata`, `httpegress`, `sessiondata`, `llm`, `linkhost` |
| `cell.Decide`, `cell.GateExit`, `agentrun.Label`, `introspecthttp` | Monotonic confidentiality and opt-in integrity gating with independent approvals; unified exit gate; `/query` scope/IN gate and sealed bearer auth | `llm`, `httpegress`, `clipboardbroker`, `adhocdata`, `ladingpublish`, `chserver`, `introspecthost`, `apps/play`, `apps/chat` |

## Alternatives

- **Cryptographic capability tokens (Biscuit / UCAN / Macaroons) in-process.** Rejected for in-process dispatch because host-held handles already provide synchronous, zero-latency revocation without revocation lists; we adopt their monotone attenuation algebra without cryptographic overhead.
- **Dual-LLM control/data-flow separation (CaMeL) in place of run-level DIFC.** Deferred (consistent with ADR-0307) because an interactive desktop host needs conversational tool use; enforcing integrity and endorsement in the host TCB closes the practical prompt-injection gap without a custom planner interpreter.
- **Expanding `capture`'s XACML-style PEP/PDP to all exits.** Rejected because `cell.ApprovalPolicy` plus structured obligations achieves the same expressiveness with one policy engine instead of two.
- **Keeping exit checks split across five bespoke implementations.** Rejected because separate ad-hoc bridges between `SensitivityConfined`, `cell.Declaration`, and `agentrun.Label` produced divergent enforcement between `llm`, `httpegress`, `clipboardbroker`, `adhocdata`, and `ladingpublish`.

## Consequences

### Positive

- Moderator clamps, derived sub-runs, and bus revocations satisfy testable monotonicity and membrane invariants.
- Prompt-injection taint and integrity levels gate automated approvals and consequential acts inside the host TCB rather than inside one coordinator app.
- Removing `Sticky`, `HandleModeBundle`, and `_INBOX` manifest boilerplate while unifying exit checks behind `cell.GateExit` reduces duplicate policy logic and surfaces refusals with consistent reasons.

### Negative

- Tightening `ValidateCapPattern`, `persist`, and `watchbill` breaks callers that relied on wildcard `runtime.>` / cross-app `persist` / unscoped `watchbill` subjects.
- Enforcing integrity gating in `unattended` mode causes tainted unattended runs to pause for human endorsement rather than widening silently.
- Requiring bearer authentication on loopback `/query` requests touching sealed datasets requires co-resident clients (such as `apps/play`) to attach `introspect.LocalQueryToken()`.

### Neutral

- Formal Quint and Alloy models under `verification/formal/keelson/capabilities/` become part of the specification surface beside `verification/formal/caching/`.

## Migration — Tier 1

- **Breaks.** `SubjectFilter.Sticky` is removed; `inprocbus.Client.RemoveCap` gains a `CapDirectionE` argument; manifests declaring `_INBOX`, `runtime.>`, cross-app `runtime.audit.*`, wildcard `PersistedKeys`, or `runtime.ch.server.read.*` fail `Validate`; `watchbill.ClientCaps` becomes kind-scoped `watchbill.ClientCapsFor`; `POST /query` against sealed datasets requires `Authorization: Bearer <SealedToken>`.
- **Path.** Migrate in five self-contained stages: (1) localized `agent`/`linkhost`/`adhocdata`/`llm`/`cell` correctness fixes, (2) bus grammar + `Reply` + membrane revocation + dead-surface removal, (3) service isolation contracts, (4) typed destinations + `Ceiling` + general `Derive`, (5) unified `cell.GateExit` + `/query` SQL gate and sealed bearer auth. Staged follow-ups: retiring `SensitivityConfined` across query engines, consolidating `agent.taints` into `agentrun.Label`, and folding `capture` obligations and default exit budgets into `cell.GateExit`.
- **Regeneration.** No IDL or leeway codec changes are required unless `factsstore` drops the retired `MembGrantSticky` column in a later schema cut (kept readable for historical rows).
- **Old shape.** `Sticky` and `HandleModeBundle` are removed outright; `SensitivityConfined` is bridged through `cell.GateExit` ahead of future removal.

## Verification plan — Tier 1

- **Lane.** Default `go test -tags="$(cat ./tags)" -race ./...` (plus `go test -tags="boxer_unattended" -race ./public/keelson/runtime/agent/...`), `scripts/ci/lint.sh` (`go-vet`, `gofmt`, `packageprops`, `contracts`), `./boxer.sh gov codelint` / `doclint`, and formal verification under `verification/formal/keelson/capabilities/` (`quint typecheck`, `quint test`, `quint run` at 2 000 traces per spec by default, counterfactual `*_unsafe_*.qnt` checks, and Alloy 6 assertions).
- **What would fail.** Algebraic lattice tests fail on any non-monotonic `ModeratorFloor` or `Derive` step; membrane tests fail if a revoked subscription delivers a message or an unauthorized responder replies to a request inbox; DIFC negative tests fail if a tainted task auto-widens or executes an unendorsed consequential op; SQL-gate tests fail if `/query` admits bare paths, foreign `IN` operands, unsafe table functions, or unauthenticated sealed dataset reads; counterfactual Quint models confirm each invariant catches the regression it models.
- **Gap.** In-process Go apps remain in one address space (ADR-0026 hygiene boundary); OS compartment enforcement stays scoped to ADR-0207 (proposed) and external sandboxes.

## Updates to accepted records

When this ADR is accepted, append dated `## Updates` entries pointing here in ADR-0026, ADR-0269, ADR-0280, ADR-0298, ADR-0307, ADR-0311, ADR-0312, ADR-0409, and ADR-0412.

## Status

Proposed — awaiting human review.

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
- ADR-0307, ADR-0311, ADR-0312, ADR-0317: cell threat model, labels, exits, and clipboard/export choke point.
- ADR-0381 (proposed): standing permissions.
- ADR-0396 (proposed): host app contract.
- ADR-0409: minted operation links.
- ADR-0412: derived sub-run tasks.
