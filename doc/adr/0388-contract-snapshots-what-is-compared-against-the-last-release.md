---
type: adr
status: accepted
date: 2026-11-20
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0388: Contract snapshots — what is compared against the last release

## Context

The repository's golden files (DDL schemas, codecs, vocabularies) are rewritten
by their own tests, and CI checks only that the working tree is clean
afterwards. A golden file modified in a commit is therefore accepted as soon as
it is regenerated: the check proves that generated output matches its generator,
not that it stays compatible with an existing deployment or another build.

Nothing previously compared stored schemas, wire formats, or command-line
definitions against the last release. As a result, a column rename, a shifted
membership id, a removed CLI flag, or a bumped wire version could reach `main`
looking like an ordinary regeneration.

## Decision

The repository keeps a **contract snapshot** in `contracts/<commit>/`, named for
the commit's 9-character short hash and pointed to by
[`contracts/BASELINE`](../../contracts/BASELINE). Running
`boxer gov contracts diff` via
[`scripts/ci/contracts.sh`](../../scripts/ci/contracts.sh) compares the working
tree against that snapshot. The maintainer moves the baseline when cutting a
release; between releases it stays fixed so every accumulated change remains in
view.

**Snapshot contents** ([`public/gov/contracts`](../../public/gov/contracts)) and
the rule deciding when a difference is **additive**:

| Kind | What | Additive when |
| --- | --- | --- |
| `ddl` | the DDL golden of every production table (`*_ddl_clickhouse.out.sql`, excluding examples, demos, fixtures, the leeway documentation anchor, and the shared-section demonstration store) | every line of the baseline remains present (compared as trimmed lines with any trailing comma dropped), or a new table is added |
| `membership` | the membership-assignment golden of every vocabulary | every line of the baseline remains present, or a new vocabulary is added |
| `lwsurface` | the leeway SQL surface's generation, digest, and function roster (ADR-0171) | functions are only added; a digest change is paired with a higher generation, because an older build leaves a newer surface in place (ADR-0171, update of 2026-11-20) |
| `env` | the registered environment variable names (ADR-0009) | names are only added, or removed with a tombstone (`env.RetiredVars`) |
| `idl` | the imzero2 IDL fingerprint | never: the fingerprint alone cannot describe what changed |
| `version` | wire and format version constants (`wireVersion`, `WireVersion`, `capture.TreeVersion`, `jackstay.PlanFormatVersion`, `canonwire/runtime` `Version`, and the notebook, workstatelet, and scene `FormatVersion` constants) | only added: a version changes only when an older reader cannot parse the newer format |
| `cli` | every command path and flag under the `boxer` CLI | commands and flags are only added |

A removed item is never additive, except for a tombstoned environment variable.

**Acknowledging a non-additive change.** A migration note under
[`doc/migration/`](../migration/) names the change with
`contract: <kind>/<item>` (the key `diff` prints), either on a plain line or
inside backticks in a Markdown bullet. Because that note is where an operator
upgrading a deployment learns what to do, writing it makes the check pass:
`diff` reports the change as acknowledged and cites the note. The baseline is
never regenerated just to silence a diff.

## Alternatives

- **Regenerate the baseline with each change.** Rejected: every commit would
  replace its own baseline, comparing against the previous commit instead of
  the last release, and hiding the breaking change inside the baseline diff.
- **Compare directly against a git tag.** Deferred as a future snapshot source,
  rejected as the comparison method: it requires an existing tag and a clean
  build of the tagged tree in CI, whereas a committed snapshot lets `diff` run
  offline from disk.
- **Byte-compare golden files.** Rejected: every appended column would require
  an acknowledgment. The line rule admits additions and stops at the first
  baseline line that changed or disappeared.
- **Parse and structurally diff the IDL.** Deferred: the fingerprint is already
  what the client and host check during handshake, so structural IDL diffing
  belongs to the IDL handshake layer.

## Consequences

### Positive

- Breaking changes to contracts that deployments or other builds depend on
  appear in the commit that introduces them and pass only with a migration note.
- Snapshots are plain text, so moving the baseline at release time reads as a
  standard diff in review.

### Negative

- Coverage is limited to the seven snapshot kinds. Codec goldens and
  canonical-wire field layouts are tracked through their version constants, not
  snapshotted directly.
- The line rule is a heuristic: a DDL edit that keeps every existing line while
  changing semantics (for example, appending a `TTL` clause) passes as additive.
- The `cli` kind covers the `boxer` CLI command tree as linked into it, not
  flags on separate binaries.
- Between releases, non-additive changes stay flagged against the last release
  baseline and require migration-note acknowledgments until the maintainer
  re-baselines after cutting a release.

### Neutral

- The `boxer` CLI takes the snapshot because it links every package. The SQL
  roster, environment registry, command tree, and IDL fingerprint are read
  in-process, while goldens and version constants are scanned from disk.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `contracts/<commit>/`, [`contracts/BASELINE`](../../contracts/BASELINE) | added | retaken when cutting a release |
| `boxer gov contracts snapshot` / `diff` | added | [`scripts/ci/contracts.sh`](../../scripts/ci/contracts.sh) |
| `doc/migration/*.md` | gains `contract: <kind>/<item>` entries | none |

## Migration — Tier 1

Nothing to migrate: the change is additive.

## Verification plan — Tier 1

- **Lane.** [`scripts/ci/contracts.sh`](../../scripts/ci/contracts.sh) compares
  the tree against the committed baseline; diff rules and acknowledgment parsing
  are unit-tested in [`public/gov/contracts`](../../public/gov/contracts).
- **What would fail.** Any unacknowledged non-additive difference exits
  non-zero and prints `NOT ADDITIVE <kind>/<item>`.
- **Where it runs.** As a blocking step of
  [`scripts/ci/lint.sh`](../../scripts/ci/lint.sh), which both
  [`scripts/ci/nightly.sh`](../../scripts/ci/nightly.sh) and
  [`scripts/ci/release.sh`](../../scripts/ci/release.sh) invoke.
- **Gap.** The line-based DDL heuristic misses semantic changes that leave all
  baseline lines intact (such as a new `TTL` clause), and re-baselining after a
  release remains an explicit maintainer step.

## Choices for review

- Snapshot directories are named by the commit's 9-character short hash with a
  `BASELINE` pointer file, independent of git tag names.
- Non-additive changes are acknowledged inside migration notes instead of by
  regenerating the snapshot or maintaining a separate allowlist file.
- Production/non-production DDL filtering treats the shared-section store as a
  demonstration store.
- Version-constant increments count as non-additive.
- The `cli` kind omits `urfave/cli`'s built-in `help` command and `--help` flag.

## Status

Accepted 2026-12-26. Implemented in
[`public/gov/contracts`](../../public/gov/contracts),
[`contracts/BASELINE`](../../contracts/BASELINE), and
[`scripts/ci/contracts.sh`](../../scripts/ci/contracts.sh), and active as a
blocking step in [`scripts/ci/lint.sh`](../../scripts/ci/lint.sh),
[`scripts/ci/nightly.sh`](../../scripts/ci/nightly.sh), and
[`scripts/ci/release.sh`](../../scripts/ci/release.sh).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0009](./0009-environment-variable-registry.md): the environment
  variable registry and its tombstones.
- [ADR-0106](./0106-identity-fibonacci-tags-build-tag-retirement.md): a
  golden that locks two implementations to one another, which a snapshot
  does not replace.
- [ADR-0171](./0171-leeway-sql-read-surface.md): the SQL read surface and
  its generation stamp.
- [`doc/migration/`](../migration/): the migration notes that acknowledge
  non-additive changes.
