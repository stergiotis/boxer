---
type: reference
audience: consumers pinning a version of this module
status: draft
---

> **Status: draft — pre-human-review.** Proposed in
> [ADR-0389](./doc/adr/0389-stability-tiers-per-package-and-what-a-version-number-promises.md);
> non-binding until that ADR is accepted.

# Versioning

This document defines the compatibility contract for version tags of
`github.com/stergiotis/boxer`. The guarantee is intentionally narrow: most
packages in the repository remain outside it.

## When compatibility guarantees begin

Guarantees begin at the first release tag cut after stability tiers are
adopted. Earlier tags and untagged commits carry no compatibility guarantee —
a pseudo-version pins a commit, not an API contract. `scripts/ci/apidiff.sh`
can still diff against any ref, exiting cleanly when the base ref declares no
`Stable` packages.

## Version format

Pre-1.0 versions follow `v0.MINOR.PATCH`:

- **MINOR** increments for any incompatible change to a covered surface.
- **PATCH** increments for bug fixes and backwards-compatible additions.
- Tags are cut only from commits passing `scripts/ci/release.sh`.
- Broken tags are retracted via a `retract` directive in `go.mod` and replaced
  by a new tag; published tags are never moved or deleted.

## Covered surfaces

- **Go APIs of `Stable` packages.** Tiers are declared via `Stability` in
  `package_props.go` and summarised in [doc/SURFACE.md](./doc/SURFACE.md).
  (`public/packageprops` is `Stable` by ADR-0389 because it cannot annotate
  itself.)
- **Stored tables and wire formats** pinned by a contract snapshot under
  `contracts/` (verified by `scripts/ci/contracts.sh`).
- **Registered environment-variable names** in `public/config/env`
  ([doc/env-vars.md](./doc/env-vars.md)). Removing or renaming a variable is
  breaking; adding one is compatible.
- **The `boxer` CLI tree:** subcommand names and flag names. Output formats
  are covered only where pinned by a contract snapshot.
- **Go↔Rust pairing:** Go bindings and the Rust host must be built from the
  same commit; mixing halves across versions is unsupported.

## Excluded surfaces

- `Experimental`, `Internal`, and unclassified packages (including any package
  without a tier declaration).
- Go APIs of CLI tool packages (only the CLI tree above is covered), demos,
  examples, non-`Stable` test helpers, and generated grammars.
- Packages under `apps/`, unless explicitly tiered `Stable`.
- Unpinned details: log formatting, timing, and window layout.

## Deprecation

Before making a breaking change to a `Stable` package, one tagged release keeps
the old API working with a `// Deprecated:` comment naming its replacement.
The breaking removal lands in a subsequent MINOR release.

This creates a narrow exception to two house rules
([CODINGSTANDARDS](./CODINGSTANDARDS.md) "No Aliases" and "No compatibility
shims"): a forwarding type alias or wrapper marked `// Deprecated:` may remain
in a `Stable` package for one MINOR cycle and is removed in the next.
`Experimental` and `Internal` packages may break without a deprecation window.

## Toolchain floor

The `go` directive in `go.mod` sets the minimum Go version for consumers. It
advances only for:

- a standard-library vulnerability reachable by this module, or
- a language or standard-library feature adopted by ADR.

Every floor bump is listed in the release notes under build requirements.

## Release notes

`boxer gov releasenotes --from <previous tag> --to <new tag>` generates
release notes from breaking commits (and their `Breaks:` paragraphs), removed
or renamed packages, `go` floor and requirement bumps, contract snapshot
changes, and migration notes. `scripts/ci/apidiff.sh <previous tag>` diffs
`Stable` package APIs and fails if any breaking change lacks a corresponding
breaking commit. [doc/releases/unreleased.md](./doc/releases/unreleased.md)
tracks changes since the latest tag and is regenerated on release.

## Support

Only `main` and the latest tag are supported. Fixes land on `main` and ship in
the next tag (a PATCH release if no breaking changes landed since the last
tag). Older tags receive no fixes and there are no backport branches
([SECURITY.md](./SECURITY.md)).
