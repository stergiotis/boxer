---
type: adr
status: proposed
date: 2026-11-18
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0381: What one approval covers — a window's endpoint, host tables by class, launch counts and standing permissions

## Context

Users working with the chat coordinator face frequent approval prompts. Many prompts repeat across conversations: opening the same app in act mode, querying the same SQL server, and reading the same host tables. Under [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) §SD6, each grant belongs to one task inside one coordinator window and ends when that window closes. Within a task, approvals are narrow along four axes:

- per window instance;
- per launch count, with chat defaulting each app to one window (`openArg`);
- per destination string, approving one `keelson:<table>` at a time;
- per publish name, unless the model requests a prefix.

**Measurements, 2026-11-18.** The first observations come from the audit trail's grant views (`boxer.dm_trail_llm_agent_grants`) on one maintainer's host, counting only conversations with a real model (excluding scripted scenes):

- Three approvals recurred across most conversations that needed them: a `keelson:<table>` destination, opening `apps/play`, and the host's SQL server endpoint.
- Among mid-task grant widenings, most added destinations and most of the rest requested additional window launches; none arose from an operation outside the granted mode.
- Nearly every approved task ended when the coordinator window closed.
- An A/B run on 2026-11-18 measured the 2026-11-17 fix that names the host's SQL server to the plain chat model before its first request. Arms `157efa3d1` (without the fix) and `2c7d57472` (with the fix) ran four prompts, two runs each, against `deepseek-flash` with an auto-approving driver:
  - On the three prompts reading the server, all six runs required two approvals without the fix and one with it.
  - On the prompt reading `keelson('apps')`, three of the four runs required two approvals: the model requested the table and the server separately so `cite` could verify figures drawn from it.
  - Eight conversations per arm show direction, not general magnitude.

Naming the server upfront removes one widening, while leaving each approval narrow. This record proposes four widenings bounded by the user's capability ceiling ([ADR-0280](./0280-a-ceiling-on-what-a-chats-model-may-do-scored-on-a-ladder.md)), while preserving two existing safeguards:

- **Consequential acts under taint.** An untainted task with standing `publish:` or `expose:` consent may run consequential commands without per-call confirmation. Once a task reads untrusted content (becomes tainted), every consequential act requires per-call human confirmation under Law L15 ([ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md) §SD3, [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md) §SD4).
- **Per-turn exit approvals.** Crossing a data-clearance exit boundary always prompts the user.

The governing threat model is [ADR-0307](./0307-threat-model-for-an-interactive-single-person-cell.md). Each sub-decision below states its threat-model impact.

## Decision

### SD1 — A shared window brings the endpoint it is bound to

For newly *launched* windows, `Manifest.LaunchDestinations` ([ADR-0406](./0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md)) already bundles an app's default destinations (for `apps/play`, `clickhouse:<host>` and `clickhouse-session:<host>`) into the launch grant under the ceiling. This sub-decision addresses the remaining case: sharing an **already-open** window together with its current endpoint.

An app declares through its operations catalog the destinations an open window is bound to, such as `apps/play`'s configured endpoint (`clickhouse:<host>`). Sharing that window includes those destinations when two conditions hold:

- the granted mode can invoke them (`act` or `suggest`, at effect `run` or higher);
- the destinations stay within the ceiling's reach.

The access card describes these destinations as consequences of sharing the window (for example, "play's runs reach the ClickHouse server at localhost:8123") without listing them as separate rows. Retargeting a window to another endpoint does not add the new endpoint to the grant; the next run there requests approval for the new destination.

*Threat model.* The user already sees the configured endpoint in `apps/play`'s toolbar and explicitly chose to share that window. A model that steers `apps/play` to a different endpoint gains no implicit access.

### SD2 — This host's catalog tables by class

Each introspection provider in `introspect.Registry` declares a sensitivity class:

- **catalog:** `apps`, `tables`, `columns`, `windows`, `desktop`, `help`, and similar host metadata tables;
- **sensitive:** `env`, logs, journals, and any table a deployment marks sensitive.

Sealed datasets follow [ADR-0145](./0145-sealed-app-data.md) unchanged.

A task whose ceiling reaches *This host* may read all `catalog` tables without requesting each table individually. Any `sensitive` table must still be named in `request_access` and shown on the approval card. Tables registered without an explicit class default to `sensitive`.

*Threat model.* Catalog tables describe the running host instead of user data. Defaulting unregistered tables to `sensitive` protects tables such as `keelson('env')`.

### SD3 — A launch grant opens more than one window

The chat coordinator requests a launch count of three windows per app by default, and the approval card reads "open up to three windows of play". Host enforcement stays unchanged: launching beyond the granted count triggers a widening, and each opened window joins the task in the granted mode.

### SD4 — Standing permissions, approved once and revocable

The approval card offers **Approve and remember** beside **Approve**. Selecting it saves the approved terms as a standing rule scoped to that coordinator app (the plain chat or a specific chatlet):

- apps it may open, with their modes and launch counts;
- destinations and destination classes;
- publish prefixes;
- the desktop mode.

The host persists the rule. A subsequent request is approved automatically only when every requested term falls inside a single rule and under the window's ceiling. Automatic approvals are logged as grant events decided by `standing:<rule id>`, matching unattended grant recording ([ADR-0298](./0298-an-unattended-mode-the-host-decides-within-preset-bounds.md)). Any request containing a term outside standing rules goes to the user whole, with already-covered terms marked.

Standing rules never cover:

- confirmation of a consequential command outside the app;
- an exit approval;
- widening a running task's mode, budget, or deadline;
- an existing window opened by the user, outside a launch grant.

A host panel lists active rules with last-used timestamps and a **Revoke** control. Rules unused for 30 days lapse automatically.

*Threat model and Law L15 collision.* A prompt-injected model can automatically acquire whatever scope the user previously saved for that coordinator, bounded by the rule and the window's ceiling. However, [`public/keelson/runtime/agent/hardening_test.go`](../../public/keelson/runtime/agent/hardening_test.go) enforces Law L15 ([ADR-0307](./0307-threat-model-for-an-interactive-single-person-cell.md), [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md) §SD3, [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md) §SD4), blocking both standing consequential consent and unattended auto-approvals once a task is tainted.

Two evaluation points must therefore be separated:

- **At new-task creation (untainted).** Evaluating a standing rule when creating a fresh task before it has read untrusted content does not widen a tainted task, provided the task stays untainted and Law L15 still gates consequential acts once tainted.
- **On an already-tainted task (mid-conversation widening).** Auto-approving requests after taint directly collides with Law L15. Because reading the window list taints most conversations, running SD4 across tainted tasks cannot ship without reconciling with [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md), either by limiting standing auto-approval to untainted task creation or by changing how window-list reads taint a task.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| App operations catalog | adds query returning destinations bound to an open window | `apps/play` reports its endpoint; access card renders consequences |
| `introspect.Registry` | adds provider sensitivity class, defaulting to `sensitive` | `keelson('tables')` exposes the class; play agent limits |
| `runtime/agent` grant terms | adds persistent standing rules (match, record `standing:<id>`, revoke, 30-day lapse) | host chrome panel; audit trail grant views |
| Chat `request_access` | sets default launch count to three | coordinator prompt; preservation goldens |

## Alternatives

- **Persist the task across window closes and resume it with the conversation.** Insufficient alone. Resuming saves decisions only for reopened conversations, while the 2026-11-18 measurements show *new* conversations repeating the same approvals.
- **Grant access per app instead of per window.** Rejected. Every user-opened window of that app would join the task without explicit sharing; SD3 already handles windows launched by the task.
- **Pre-approve everything under the capability ceiling.** Rejected. The ceiling sets the maximum requestable authority, while the approval card gives the user a review step before execution (ADR-0280).
- **Remove taint from reading the window list instead of adding SD4.** Separate concern. Lowering taint alone would not reduce repeated approvals across conversations.

## Consequences

- Fewer approval prompts for recurring setup, paired with wider automatic authority available to an injected model when standing rules apply (SD4 accounts for most of both effects).
- Standing rules create hidden persistent state users must remember; the management panel and 30-day lapse mitigate, but do not eliminate, stale grants.
- Every introspection provider must declare its sensitivity class; new tables default to `sensitive`, trading one extra approval for safe defaults.

## Migration — Tier 1

Additive once built. Existing grants, ceilings, and catalog providers keep working without changes; introspection providers registered without an explicit class default to `sensitive` (SD2).

## Verification plan — Tier 1

- **Default lane (`go test`).** Verify that:
  - a request fully inside a standing rule auto-approves and logs `standing:<id>`;
  - a request with any term outside the rule goes to the user;
  - consequential confirmations and exit approvals are never covered by standing rules;
  - Law L15 enforcement on tainted tasks matches the reconciliation with ADR-0438;
  - `catalog` tables need no per-table destination while `sensitive` tables do;
  - a shared `apps/play` window bundles its endpoint only at mode `run` or higher.
- **Trial.** Rerun the 2026-11-18 A/B drive with each sub-decision enabled and report approvals per conversation per prompt.

## Status

Proposed (awaiting review). Nothing in this record is implemented beyond `Manifest.LaunchDestinations` from [ADR-0406](./0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md). Before implementing SD4, re-measure approval counts after [ADR-0406](./0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md) and [ADR-0429](./0429-direct-tools-app-declared-top-level-tools.md), and reconcile SD4's taint handling with Law L15 in [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) §SD5–§SD7: task grants, user decisions, and taint.
- [ADR-0280](./0280-a-ceiling-on-what-a-chats-model-may-do-scored-on-a-ladder.md): capability ceiling ladder.
- [ADR-0298](./0298-an-unattended-mode-the-host-decides-within-preset-bounds.md): automated decisions and grant event attribution.
- [ADR-0307](./0307-threat-model-for-an-interactive-single-person-cell.md): single-person cell threat model.
- [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md): integrity labels, endorsement, and Law L15.
- [ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md): host decision queue for approval cards.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md): naming the host server upfront for chatlets.
- [ADR-0379](./0379-the-chat-window-one-place-for-a-decision-ids-unique-per-conversation-and-what-the-person-reads.md): chat window decision review preceding this proposal.
- [ADR-0406](./0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md): `Manifest.LaunchDestinations` for newly launched windows.
- [ADR-0429](./0429-direct-tools-app-declared-top-level-tools.md): direct top-level tools acquiring access on first call.
- [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md): Law L15 enforcement on tainted tasks and standing consent.
