---
type: how-to
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Configuring dual model lanes and lane migration

The model service (`runtime.llm`) supports up to two chat-completion lanes —
**near** and **far** — each with its own endpoint, model, context window,
stream concurrency cap, and confinement clearance
([ADR-0410](../adr/0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)).
Conversations can be moved explicitly between lanes or migrated off an
unreachable `far` lane
([ADR-0428](../adr/0428-migrating-a-conversation-between-lanes.md)).

## 1. Configure `near` and `far` lanes

- **Near lane:** set the unprefixed `BOXER_LLM_*` variables
  (`BOXER_LLM_ENDPOINT`, `BOXER_LLM_MODEL`, `BOXER_LLM_APIKEY`,
  `BOXER_LLM_CONTEXT_TOKENS`, `BOXER_LLM_STREAMS`, etc.).
- **Far lane:** set the matching `BOXER_LLM_FAR_*` variables
  (`BOXER_LLM_FAR_ENDPOINT`, `BOXER_LLM_FAR_MODEL`, `BOXER_LLM_FAR_APIKEY`,
  etc.).
- **Trusted remote hosts:** confined (sealed) conversations only reach
  loopback endpoints unless a remote host is explicitly listed in
  `BOXER_LLM_TRUSTED_HOSTS` and permitted by the cell declaration.

Consult [`doc/env-vars.md`](../env-vars.md) (category `boxer-llm`) for every
lane variable, and inspect live configuration, health, and tier admissions in
`keelson('llm_lanes')`.

## 2. Select a lane rule

Set `BOXER_CHAT_LANE_RULE` (plain chat) and `BOXER_CHATLET_LANE_RULE`
(chatlets without an explicit `lane:` pin) to one of the built-in rules or a
custom rule registered via `harness.RegisterLaneRule` before startup:

- `near` — send all calls to `near` (default).
- `far-turns` — send conversation turns to `far` and titles/side work as
  configured.
- `far-plans` — plan turns on `far`, execute working sub-runs on `near`.
- `near-asks-far` — work on `near`, send `consult` and `verify` sub-runs to
  `far`.

A conversation never silently falls back to another lane if the chosen lane
is unconfigured or barred by confinement: the call is refused by name.

## 3. Configure far-lane-down behaviour and explicit migration

Set `BOXER_CHAT_FAR_DOWN` (or change **When far is down** in **Settings**):

- `ask` (default) — surface a migration decision card offering to move the
  conversation to `near`.
- `migrate` — migrate automatically from `far` to `near` when `far` stops
  answering, only if `near` admits the conversation's current label and no
  tool calls ran in the failed turn.
- `stay` — leave the conversation on `far` until it recovers or the user
  picks **Conversation › Migrate**.

Automatic migration moves **only** from `far` to `near` (never `near` to
`far`). When moving to a lane with a smaller context window, the coordinator
automatically runs multi-part compaction (`prompts/summariser-parts.md`) so
the migrated history fits before sending the next turn.

## References

- [ADR-0410](../adr/0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)
- [ADR-0428](../adr/0428-migrating-a-conversation-between-lanes.md)
- [Model-server conversation state](./model-server-conversation-state.md)
- `public/keelson/runtime/llm`, `apps/chat/chat_lanes.go`, `apps/chat/chat_migrate.go`, `apps/chat/chat_fardown.go`
