---
type: reference
audience: operator
status: draft
title: Operations
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Operations

The inspector's catalog (ADR-0345) carries only what no introspection table
does: the window's selection, how each capability stands, the selected one's
specification with its effective backend, and the in-process request
counters. The declared subjects per app are the table
`keelson('client_caps')`, and the audit records themselves are
`keelson('app_audit')`; a question about either is SQL over that table in
play. All three operations are offered to agents.

## The capability ids

Every operation names a capability by its id, one of `persist`, `adhoc`,
`facts`, `keelsonquery`, `appstate`, `fs`, `task`, `watchbill`, `llm`, `http`, `stream`,
`bus`, `agent`, `run`, in the order of the list. `get_view` lists them with
their names. An id outside that list is refused with the list: *cap is one of
persist, adhoc, …*.

## Resource

- `selection` — the capability the page shows; empty for the list alone.
  Restored across a rebuild when the id is still known.

## Queries

- `get_view` — every capability with its name, group, purpose, state in this
  session and the number of apps that can ask for it (-1 when every app has it
  without asking), and the selected one's page: the id and name, the subject
  family it answers on, the packages that implement it, the shipped backends
  with the one the runtime selected at boot marked effective, `Degraded` when
  no backend was recorded as effective (the capability's service is unbound),
  and the `database.table` the backend persists into when it owns one. With
  nothing selected only the list is filled.
- `get_activity` — the requests per capability: the count since the process
  started (for the bus, every record), the records per bucket over the last
  minute oldest first with the seconds one bucket covers, the effective
  backend id, and `Degraded`. `Cap` narrows it to one capability; empty
  returns every one. An unknown id is refused as above.

## Command

- `select_cap` — select the capability the page shows; an empty id shows the
  list alone. Effect `view`, writes `selection`, never toggles, so selecting
  what is already selected is applied without change. An unknown id is refused
  as above. The person's gesture is a click in the list or on a card of the
  *Wiring* tab, routed through the same handler.
