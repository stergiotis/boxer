---
type: adr
status: accepted
date: 2026-12-22
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0434: App-declared attention kinds on the attention scale and untrusted notices

## Context

[ADR-0323](./0323-attention-levels-one-table-two-scales-configurable-within-a-floor.md)
established two scales for events shown to the person (`attention`: `data`,
`message`, `highlight`; and `waiting`: `your turn`, `critical`) over a closed
vocabulary of host, watchbill job, window, queue, and run-journal kinds.
`Notices.Notify` discards any notice whose `Kind` is not recognised by
`ScaleOf(kind)`.

Consumer applications in downstream hosts (such as mail clients reporting
watched-thread arrivals or outbound send failures) need to deliver domain
highlights to host chrome and the "While you were away" log through
`attention.Notify`. At the same time, the person needs to grade or mute each
domain event in the host settings attention grid alongside built-in kinds.
Before this change, `ScaleOf` recognised only built-in kinds, so every domain
kind emitted by an app was silently dropped with `LevelUnspecified`.

ADR-0323 rejected letting apps declare arbitrary levels for their own
*requests* so no app could promote its own dialogs onto the waiting scale. That
invariant stays untouched if app-declared kinds are restricted exclusively to
the `attention` scale. Additionally, domain notices such as a watched mail's
subject contain externally authored text that host chrome and away logs must
treat as untrusted data.

## Design space (QOC)

**Question.** How should applications declare domain event kinds to the host
attention service without weakening ADR-0323's floor invariant?

- **O1**: Add a validated process-level registration (`RegisterAppKind`) for
  app-declared kinds restricted strictly to `ScaleAttention`, with an explicit
  `Untrusted bool` field on `Notice` and host-grid exposure.
- **O2**: Reuse generic built-in kinds (`note` or `turn`) for all app events.
- **O3**: Accept unregistered kinds dynamically in `Notices.Notify`.

O1 lets the person configure each domain event in the host attention grid,
guarantees no app kind can ever enter `ScaleWaiting`, rejects collisions with
built-in kinds at registration time, and labels untrusted notice text
explicitly. O2 conflates unrelated events across apps in the person's grid; O3
prevents host settings from listing and muting app kinds ahead of time.

## Decision

We extend [`public/keelson/runtime/attention`](../../public/keelson/runtime/attention)
with validated registration for app-declared attention-scale kinds and an
explicit `Untrusted` marker on `Notice`.

### SD1 — Strictly `ScaleAttention`, validated at registration ✓

`attention.RegisterAppKind(spec AppKindSpec) error` registers a domain event
kind (such as `"mail.watched"` or `"mail.send-failed"`) with:

- `Kind string`: non-empty, dot-namespaced lowercase ASCII identifier (e.g.
  `<domain>.<event>`), refusing collisions with built-in host, job, window,
  queue, or run-journal kinds and refusing conflicting re-registrations.
- `Label string`: plain-language row label for the host attention grid.
- `Default LevelE`: must lie on `ScaleAttention` (`LevelData`, `LevelMessage`,
  or `LevelHighlight`). Any `ScaleWaiting` level (`LevelYourTurn`,
  `LevelCritical`) or `LevelUnspecified` is refused.
- `Untrusted bool`: when true, notices of this kind are forced to set
  `Notice.Untrusted = true` regardless of what the caller passed.

`ScaleOf(kind)` returns `(ScaleAttention, true)` for every registered app kind,
and `DefaultLevel` returns its registered `Default`. The person's overrides in
host settings (`Levels.Set` with `AuthorPerson`) always take precedence and can
lower any app kind to `LevelData` or raise it to `LevelHighlight`, never across
to `ScaleWaiting`.

### SD2 — `Notice.Untrusted`

`attention.Notice` gains `Untrusted bool` (`json:"untrusted,omitempty"`). When
an app emits a notice containing externally authored text (for example a mail
sender or subject), either the caller sets `Untrusted: true` or the registered
`AppKindSpec.Untrusted` enforces it inside `Notices.Notify`.

The flag is enforced by `Notices.Notify`, serialized on the wire, and rendered
as `[external]` in the host notice list so external text displays as plain data
and is never interpreted as host instructions or markup. Propagating
`Untrusted` into the away log (`AwayEntry` via `Presence.recordNotice`) and
adding `attentionchrome` unit tests remain follow-up work.

### SD3 — Host attention grid exposure ✓

`RegisteredAppKinds() []AppKindSpec` returns registered app kinds in
deterministic order, and `GridRows()` appends them so the host attention
settings grid
([`public/keelson/runtime/attention/attentionchrome`](../../public/keelson/runtime/attention/attentionchrome))
renders one configurable `data` / `message` / `highlight` row per registered
app kind alongside built-in attention rows.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| [`public/keelson/runtime/attention`](../../public/keelson/runtime/attention) (`app_kinds.go`, `levels.go`, `levels_person.go`, `notices.go`) | add `AppKindSpec`, `RegisterAppKind`, `RegisteredAppKinds`, `ScaleOf`/`DefaultLevel` lookup, `GridRows` inclusion, and `Notice.Untrusted` | unit tests in `app_kinds_test.go`; follow-up away-log propagation in `status.go` |
| [`public/keelson/runtime/attention/attentionchrome`](../../public/keelson/runtime/attention/attentionchrome) (`chrome.go`, `levels.go`) | display registered app kinds in the attention-scale section of the settings grid and label untrusted notices as `[external]` | follow-up `attentionchrome` unit tests |

## Alternatives

- **Store app kinds on `app.Manifest` only without a registry helper.**
  Requires plumbing every manifest into `attention.ScaleOf`; keeping a narrow
  registration function in `attention` lets hosts register kinds from manifests
  or host wiring while keeping `attention` independent of manifest loading.
- **Cap app default levels at `LevelMessage`.** Rejected: watched-thread
  arrivals and outbound send failures are explicitly requested highlights
  analogous to `window.slow` (ADR-0323 Update 2026-11-01) and remain one click
  away from lowering to `data` in the host grid.

## Consequences

### Positive

- Downstream apps can report domain highlights through `attention.Notify` and
  have them appear in host chrome and the away log without silent drops.
- The person can mute or grade every app-declared kind in one grid.
- ADR-0323's waiting-scale floor remains enforced in code.

### Negative

- Adds a small process-level registry protected by a `sync.RWMutex` alongside
  built-in kind slices.

### Neutral

- Built-in kinds and existing notices with `Untrusted == false` keep identical
  wire encoding (`omitempty`) and behaviour.

## Migration — Tier 1

Additive; no breaking changes to existing callers or persisted override tables.

## Verification plan — Tier 1

- **Lane.** `go test -tags="$(cat ./tags)" ./public/keelson/runtime/attention/...`.
- **What would fail.** `app_kinds_test.go` fails if `RegisterAppKind` accepts a
  `ScaleWaiting` default or collides with a built-in kind, or if `Levels.Set`
  crosses scales. It also fails if `Notices.Notify` drops a registered app kind
  or fails to enforce `Untrusted: true`, or if `RegisteredAppKinds` or
  `GridRows` omits a registered kind.
- **Gaps.** Away-log retention of `Untrusted` on `AwayEntry` (via
  `Presence.recordNotice`) and `attentionchrome` unit tests for `[external]`
  rendering and app-kind grid rows remain follow-up work.

## Status

Accepted 2026-12-26. SD1, SD3, and the notice-list half
of SD2 (`Notice.Untrusted` enforcement in `Notices.Notify`, wire serialization,
and `[external]` rendering in `attentionchrome`) are implemented in
[`public/keelson/runtime/attention`](../../public/keelson/runtime/attention)
and [`public/keelson/runtime/attention/attentionchrome`](../../public/keelson/runtime/attention/attentionchrome);
away-log retention on `AwayEntry` (via `Presence.recordNotice`) and
`attentionchrome` unit tests remain follow-up work.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0323](./0323-attention-levels-one-table-two-scales-configurable-within-a-floor.md):
  attention levels, scales, floor, and notices.
- [ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md):
  host decision queue and highlight list.
- [ADR-0351](./0351-what-a-window-costs-beyond-frame-cpu-by-window-label-and-a-slow-window-notice.md):
  `window.slow` precedent for a default-highlight attention kind.
