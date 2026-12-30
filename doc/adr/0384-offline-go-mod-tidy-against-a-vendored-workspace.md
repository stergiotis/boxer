---
type: adr
status: accepted
date: 2026-11-19
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0384: Offline `go mod tidy` against a vendored Go workspace

## Context

A downstream project that ships boxer into an airgapped site uses a vendored Go
workspace. That workspace bundles the source trees of the co-developed modules,
a generated `go.work` file listing them with `use`, and the `go work vendor`
output beside it (`airgap_go_workspace_vendor` in
[`scripts/dev/airgap-lib.sh`](../../scripts/dev/airgap-lib.sh),
[ADR-0095](./0095-airgapped-build-bundle.md)).

Further projects at that site join the workspace as members and build with
`-mod=vendor`. Their `go.mod` files still pin boxer and their third-party
dependencies, because the same projects also build on connected hosts with
`GOWORK=off`.

Three properties of Go's vendor-consistency check decide what a member's
`go.mod` may say. Each was confirmed against a staged workspace:

- **Every `require` must appear in `vendor/modules.txt` at that exact version
  and be marked `## explicit`.** The check ignores whether the module is
  imported. Both `// indirect` lines and `replace` directives are checked too,
  so a member cannot name a module the workspace did not vendor.
- **A workspace `modules.txt` lists a module once for each version any
  workspace module requires.** Packages appear only under the highest of those
  versions, which is the version compiled. A lower pin can therefore pass the
  check while Go compiles a different version.
- **The site has no module cache.** `go get`, `go mod tidy`, and `go work sync`
  all load the module graph and refuse to run offline. A member whose pins
  drifted after a workspace re-pack fails with `inconsistent vendoring` and
  cannot be repaired with Go's own tools.

The workspace holds everything tidy needs for the packages that are actually
built: each package's source (in a `use`d module or `vendor/`), the
package-to-module map in `modules.txt`, the selected versions, and each
module's `go` version. What it lacks is dependency test files (which vendoring
drops) and the `go.mod` files of dependencies.

## Design space (QOC)

**Question.** How does a member of a vendored workspace align its `go.mod` and
`go.sum` with what the workspace builds, without a network or module cache?

**Options.**

- **O1:** Drop `require` lines for workspace-provided modules; members rely on
  `use` and import them directly.
- **O2:** Align versions only, rewriting each existing `require` with
  `go mod edit` to the version `modules.txt` selects.
- **O3:** Run an offline tidy that recomputes requirements by walking the
  member's imports through workspace sources and `vendor/`, takes versions from
  `modules.txt`, and merges `go.sum` from workspace checksums.
- **O4:** Ship a module cache with the bundle and run real `go mod tidy`.

**Criteria.**

- **C1:** The member builds offline against the vendor tree.
- **C2:** The member's `go.mod` stays buildable and tidy on a connected host
  (`GOWORK=off`).
- **C3:** Fidelity to `go mod tidy`: requirements added, dropped, and marked
  direct or indirect as tidy would.
- **C4:** Cost to the bundle and the packing host.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | +  | +  | ++ | ++ |
| C2 | −− | −  | +  | ++ |
| C3 | −− | −  | +  | ++ |
| C4 | ++ | ++ | ++ | −− |

O1 builds offline only while the member needs nothing the workspace changed, and
it leaves a `go.mod` that fails under `GOWORK=off`. O2 leaves stale requirements
in place and misses new dependencies introduced by a version bump, which the
consistency check then reports one at a time. O4 is exact, but shipping a module
cache duplicates every dependency beside `vendor/` and changes the bundle layout.

## Decision

[`public/code/analysis/golang/vendortidy`](../../public/code/analysis/golang/vendortidy)
provides a library and the `boxer code analysis golang vendortidy` subcommand.
From a workspace's `go.work`, its `vendor/modules.txt`, and the sources in the
workspace, it computes the requirements `go mod tidy` would produce for a member
module and writes `go.mod` and `go.sum`. Passing `--check` reports drift and
exits non-zero without writing. Optional `--work` and `--goroot` flags override
the defaults read from `go env GOWORK` and `go env GOROOT`.

- **SD1 — The walk.** ✓ The roots are the member's packages and their tests,
  skipping `testdata`, `vendor`, `_`/`.` directories, nested modules, and the
  `go.mod` `ignore` list, plus its `tool` packages. Imports are read under
  `cmd/go`'s "any tags" rule, where every build constraint holds except the
  `ignore` tag. Imports are followed transitively (without tests) through `use`d
  module sources and `vendor/`. Any module providing a reached package is
  required: direct if a member package or test imports it, and indirect
  otherwise. Tool modules are indirect unless code imports them.

- **SD2 — Versions.** ✓ Each requirement takes the highest version
  `modules.txt` lists for the module, which is the version built. The `go` line
  rises to the highest `go` version declared by any required module. A
  `toolchain` line is kept or dropped by `cmd/go`'s rule. Require blocks follow
  the `modfile` writer layout `cmd/go` picks for the module's `go` version.

- **SD3 — What the vendor tree cannot decide is kept, not invented.** ✓
  `go mod tidy` also keeps a requirement when dropping it would change the
  selected version of a package imported only by a dependency's tests. Because
  `vendor/` omits dependency tests, an existing requirement on a module that
  `modules.txt` marks explicit but that provides no vendored package is kept at
  the selected version and reported. No such requirement is added.

- **SD4 — `go.sum` is a superset.** ✓ Lines for an added or updated module come
  from the union of the workspace modules' `go.sum` files and `go.work.sum`.
  Lines for a module no longer required are dropped. Every other existing line
  is kept, because offline execution cannot judge whether a dependency's tests
  need it. Lines are ordered as `cmd/go` orders them. A subsequent connected
  `go mod tidy` removes extra lines without adding missing ones, provided the
  workspace modules contain complete checksums.

- **SD5 — Refusals.** ✓ An import provided by neither a `use`d module nor
  `vendor/` fails the run and names the importing package; that dependency must
  be vendored on a connected host. A required module that is `use`d by the
  workspace without a version in `modules.txt` is reported and left out of
  `require`. The same applies to a vendored module that `modules.txt` omits as
  explicit at the built version. That happens when no workspace `go.mod`
  requires it (for instance, an untidy member or a dependency predating module
  graph pruning), and Go's vendor check rejects any `go.mod` that names it. Any
  existing requirement on it is dropped so the member builds in the workspace;
  building with `GOWORK=off` requires rebuilding the vendor tree with a
  workspace module requiring it.

## Alternatives

- **O1, members never require workspace modules.** Rejected: the member's
  `go.mod` stops describing a buildable module outside the workspace.
- **O2, version alignment with `go mod edit`.** Rejected: it leaves stale
  requirements and misses new ones, so the next build fails on each omission.
- **O4, a shipped module cache.** Rejected as the default: it doubles the
  dependency payload and changes the bundle layout. It remains the fallback for
  a member that needs dependencies outside the workspace vendor tree.
- **`go list -deps -test` in vendor mode instead of a source walk.** Rejected:
  it runs offline, but evaluates build constraints for one `GOOS`/`GOARCH` and
  tag set, missing requirements `go mod tidy` keeps for other platforms.

## Consequences

### Positive

- A member drifted by a re-packed workspace is repaired offline in one step.
  Its `go.mod` matches what `go mod tidy` writes on a connected host, except
  for any requirement retained under §SD3.
- `--check` gives a member's CI or git hooks an offline drift check.
- On a workspace module that is already tidy, `vendortidy` leaves `go.mod` and
  `go.sum` unchanged, making boxer's own module a standing oracle.

### Negative

- The package re-implements a slice of `cmd/go`: any-tags evaluation,
  file-header scanning, and `go.mod` layout rules. Changes in `cmd/go` can
  cause drift until this package follows; the fixpoint integration test catches
  divergences.
- `go.sum` can retain lines that a connected tidy removes, and a requirement
  kept under §SD3 can be stale. A connected `go mod tidy --diff` is therefore
  not guaranteed empty.
- Go checks vendor consistency across the whole workspace, so while any member
  is drifted the command itself cannot build inside that workspace. It must be
  built first from a temporary work file that omits the drifted member (see
  [`doc/howto/offline-go-mod-tidy.md`](../howto/offline-go-mod-tidy.md)).

### Neutral

- `golang.org/x/mod` becomes a direct dependency of boxer; it was already in
  the module graph.

## Verification plan

- **Lane.** Default `go test` runs fixture workspaces covering §SD1–§SD5. The
  integration lane stages boxer's committed tree in a workspace, runs
  `go work vendor`, and asserts byte-identical `go.mod` and `go.sum`.
- **What would fail.** A walk or layout rule that diverges from `cmd/go`
  surfaces as a diff against boxer's own tidy `go.mod`.
- **Gap.** Agreement with `go mod tidy` on a member whose versions change is
  verified manually with a connected `go mod tidy --diff`, because CI runs
  without network dependency resolution.

## Status

Accepted 2026-12-26. Implemented in
[`public/code/analysis/golang/vendortidy`](../../public/code/analysis/golang/vendortidy)
(library, `boxer code analysis golang vendortidy` CLI, unit tests, and fixpoint
integration test), paired with `airgap_go_workspace_vendor` in
[`scripts/dev/airgap-lib.sh`](../../scripts/dev/airgap-lib.sh) and the draft
how-to ([`doc/howto/offline-go-mod-tidy.md`](../howto/offline-go-mod-tidy.md)).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [How to tidy a module inside a vendored workspace, offline](../howto/offline-go-mod-tidy.md) (draft)
- [ADR-0095: Airgapped build bundle](./0095-airgapped-build-bundle.md): the
  airgap core ([`scripts/dev/airgap-lib.sh`](../../scripts/dev/airgap-lib.sh))
  whose workspace variant builds the vendored workspace
- [ADR-0294: urfave/cli v3 for every CLI surface](./0294-urfave-cli-v3-for-every-cli-surface.md)
- Go command documentation: `go help modules`, `go help work`, and vendor
  consistency in `cmd/go/internal/modload`
