---
type: reference
audience: agent operating the window, and the person reading what it did
status: draft
title: Operations
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Operations

The catalog an agent drives under a task grant. The person's clicks go
through the same handlers. What a page shows is not in it, since every list
is a `keelson()` table an agent can read whole.

## Resources

- `view` — the tab shown, `running` or `apps`.
- `selection` — the id of the app whose page is open; empty for none.
- `filter` — the filter of the app list. It reports editing while the person
  types in it, so a `set_filter` then is a conflict.
- `running_filter` — the filter over the running lists; editing likewise.
- `cpu_measurement` — when the last CPU measurement ended.

## Queries

### `get_view`

The tab shown, the open page, both filters, and how many apps the list shows
of how many registered.

### `list_running`

Every open window with its frame time, tasks, CPU share and pause, and the
tasks no open window owns, whatever the filter shows. The rows are as the
Running tab last read them, and it reads only while it is shown: call
`set_view` with `running` first, and look at `ReadAt`. At most 200 of each
are returned; `Truncated` says when more were left out. The output is marked
untrusted, since titles are what apps and people wrote.

The services are not in it; `keelson('services')` lists them.

## Commands that change the view

- `set_view` — shows `running`, `apps` or `together`, which apps were used in one session. Its rows are
  `keelson('app_pairs')`.
- `show_app` — opens an app's page. An id that is not registered is refused;
  `keelson('apps')` lists them.
- `set_filter` and `set_running_filter` — set a filter: regular expressions
  separated by spaces, all of which must be found, case ignored.
- `measure_cpu` — samples the whole process for up to 30 seconds and splits
  the result by window. It is refused while one runs; `list_running` carries
  the result.

## Commands on services

`start_service`, `stop_service`, `pause_service` and `resume_service` each
take the service's app id. They change what runs, so the host confirms each
with the person, and they settle once the service has got there. An unknown
service, one this host is set not to run, and one with a change under way are
refused with that reason.

## What is not offered

Pausing and closing windows are the person's alone. An agent that finds a
slow window says which it is; the person selects its row on the Running tab
and uses **Pause window** or **Close window…**.
