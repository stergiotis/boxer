---
type: how-to
audience: developer using boxer from another repository
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to start using boxer

This guide is for developers building on boxer from an external repository.
Contributors and coding agents working inside the boxer tree should start at
[AGENTS.md](../AGENTS.md) instead. Boxer is alpha: APIs change frequently, and
documents below are drafts unless their header says `status: stable`.

## 1. Pin a commit

Boxer's `main` branch moves quickly and tags are infrequent — pin a specific
commit on `main` and upgrade deliberately. See
[README § Installation](../README.md#installation) for the command and
[VERSIONING.md](../VERSIONING.md) for compatibility rules and change notices.

## 2. Build something small

Two end-to-end tutorials start from an empty Go module and produce working
programs:

- [Your first app](tutorials/first-app.md) — build a single-window app with
  persisted state, a help page, and a host binary (requires the Rust renderer
  and a desktop session).
- [Your first leeway table](tutorials/leeway-first-table.md) — define a table,
  generate its code, write and read rows, and query them with
  `clickhouse local` (requires Go only).

## 3. Understand the architecture

- [Why boxer](explanation/why-boxer.md) — core premises, trade-offs, and
  failure modes.
- [Architecture](ARCHITECTURE.md) — deployment modes (desktop, headless,
  browser tab, appliance) and data architecture.
- [The keelson-app skill](skills/keelson-app/SKILL.md) — idiomatic app
  structure: Arrow data, explicit state machines, background tasks, agent
  operations, and help books.
- [Leeway explanation](../public/semistructured/leeway/EXPLANATION.md) — the
  six-stage data-mapping pipeline behind generated tables.

## 4. Adopt the standards and governance gate

[Adopting boxer downstream](howto/adopting-boxer-downstream.md) shows how to
wire boxer's lint gate, coding standards, and documentation checks into a
consumer repository via its `go.mod` pin, and how to assemble desktop,
headless, and browser-tab host binaries.

## 5. Task recipes

The [how-to guides](howto/) cover individual tasks. Common starting points:

- [Launch apps non-interactively](howto/launch-apps-non-interactively.md) —
  drive and capture apps headlessly.
- [Run an app in a browser tab](howto/imzero2-in-the-browser.md).
- [Give an app durable work](howto/watchbill-jobs.md).
- [Persist a new kind of fact](explanation/facts-bound-record-stores.md).
- [Read a leeway table from SQL](explanation/leeway-sql-read-surface.md).
- [Build on an air-gapped host](howto/airgapped-build.md).

Go API reference lives on [pkg.go.dev](https://pkg.go.dev/github.com/stergiotis/boxer);
architectural rationale lives in the [ADRs](adr/).
