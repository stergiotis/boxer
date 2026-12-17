---
type: how-to
audience: developer using boxer from another repository
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to start using boxer

This guide is for developers building on boxer from another repository.
Contributors and agents working inside the boxer tree should start at
[AGENTS.md](../AGENTS.md). Boxer is alpha: APIs change often, and pages below
are drafts unless their front-matter says `status: stable`.

## 1. Pin a commit

Boxer's `main` branch moves quickly and tags are rare. Pin a specific commit on
`main` and upgrade when you are ready. See
[README § Installation](../README.md#installation) for the `go get` command and
[VERSIONING.md](../VERSIONING.md) for compatibility rules and change notices.

## 2. Build something small

Two end-to-end tutorials start from an empty Go module and produce working
programs:

- [Your first app](tutorials/first-app.md): build a single-window app with
  persisted state, a help page, and a host binary (needs the Rust renderer and
  a desktop session).
- [Your first leeway table](tutorials/leeway-first-table.md): define a table,
  generate its code, write and read rows, and query them with
  `clickhouse local` (needs Go only).

## 3. Understand the architecture

- [Why boxer](explanation/why-boxer.md) and
  [positioning statement](explanation/positioning-statement.md): premises,
  trade-offs, value proposition, and failure modes.
- [Architecture](ARCHITECTURE.md): deployment modes (desktop, headless,
  appliance, browser tab) and data storage.
- [The agentic layer](explanation/agentic-layer.md): chat host, declared app
  operations, scoped grants, and pre-execution journaling.
- [The keelson-app skill](skills/keelson-app/SKILL.md): idiomatic app layout
  covering Arrow data, explicit state machines, background tasks, agent
  operations, and help books.
- [Leeway explanation](../public/semistructured/leeway/EXPLANATION.md): the
  six-stage data-mapping pipeline behind generated tables.

## 4. Adopt the standards and governance gate

- [Adopting boxer downstream](howto/adopting-boxer-downstream.md): wire boxer's
  lint gate, coding standards, and doc checks into a consumer repo via its
  `go.mod` pin, and assemble desktop, headless, and browser-tab hosts.
- [Engineering practices](ENGINEERING_PRACTICES.md): local gates, CI workflows,
  static analysis, test lanes, and reproducible builds.

## 5. Task recipes

The [how-to guides](howto/) cover specific tasks. Common starting points:

- [Launch apps non-interactively](howto/launch-apps-non-interactively.md)
- [Run an app in a browser tab](howto/imzero2-in-the-browser.md)
- [Create sealed Markdown notebooks](howto/sealed-notebooks.md)
- [Give an app durable work](howto/watchbill-jobs.md)
- [Persist a new kind of fact](explanation/facts-bound-record-stores.md)
- [Read a leeway table from SQL](explanation/leeway-sql-read-surface.md)
- [Build on an air-gapped host](howto/airgapped-build.md)

Go API docs live on [pkg.go.dev](https://pkg.go.dev/github.com/stergiotis/boxer).
Architectural decisions are indexed in [doc/adr/INDEX.md](adr/INDEX.md).
