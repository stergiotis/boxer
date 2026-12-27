---
type: adr
status: accepted
date: 2026-11-20
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0389: Stability tiers per package, and what a version number promises

## Context

The module exposes several hundred importable Go packages, and few of them live
under `internal/`. Go's package visibility rules therefore say almost nothing
about which packages a downstream consumer can rely on.

Prior to this decision, nothing else filled that gap. The repository README
described the whole tree as alpha, version tags had no stated contract,
consumers pinned pseudo-versions of untagged commits, and changelog entries
covered date windows instead of tagged releases. Many importable packages are
examples, demos, test fixtures, or generated grammars, and the per-package
metadata declarations ([ADR-0080](./0080-packageprops-per-package-declarations.md))
classified few of them.

Two house rules in [`CODINGSTANDARDS.md`](../../CODINGSTANDARDS.md) make
incompatible changes especially costly for consumers. "No Aliases" and "No
compatibility shims" remove the usual forwarding path for a move or rename, so
a breaking change happens in a single commit with no transition window. In
addition, advancing the `go` directive in `go.mod` at patch level forces every
consumer to update its own `go` version.

ADR-0080 §SD4 anticipated a stability field on `packageprops.Props`. This ADR
defines the tiers, states what a version number promises, and wires the checks
that enforce each declaration.

## Decision

1. **Add a `Stability` field (`StabilityE`) to `packageprops.Props`.** Like
   `Kind`, it is curated by hand; `props generate` preserves declared tiers and
   never seeds one. Its four values are:

   - `StabilityUnspecified`: zero value; makes no promise.
   - `StabilityStable`: covered by the compatibility promise.
   - `StabilityExperimental`: public, but may change in any MINOR release
     without a deprecation window.
   - `StabilityInternal`: an implementation detail exposed by Go import paths,
     intended only for this module.

2. **Keep `Kind` as the role axis and add `KindTestSupport` and `KindTool`.**
   Role and compatibility promise are independent axes. A test-support package
   can be `Stable` when downstream modules' tests are meant to import it, while
   a CLI tool package's Go API remains unpromised even though the `boxer`
   command tree it builds is covered. Folding roles into `Stability` would
   conflate those two questions.

3. **Promise compatibility only for `Stable` packages.** `Unspecified`,
   `Experimental`, `Internal`, and any package lacking a declaration stay
   outside the guarantee. Packages under `apps/` are outside the library API
   unless their declaration explicitly opts in; app launch-config leaf packages
   (`launchcfg` and similar) are `Experimental`.

4. **Enforce tier boundaries in `props verify`.** The check fails if a `Stable`
   package has a non-test, native-build import of an `Experimental` or
   `Internal` package in this module, or of any package with a non-unspecified
   `Kind`. It also fails if a `Stable` package lacks a package doc comment, or
   if a demo, example, or tool package declares `Stable`. Importing an
   untiered package from a `Stable` package is reported as advisory, and Go
   `internal/` paths are exempt. Any failing candidate is demoted to keep the
   rule strict.

5. **Generate [`doc/SURFACE.md`](../SURFACE.md) from tracked declarations.**
   `props surface` renders the package catalog from `package_props.go` files
   and package doc comments. `props surface --check` runs in the `packageprops`
   lint step alongside `props drift`.

6. **Publish the versioning policy in [`VERSIONING.md`](../../VERSIONING.md).**
   It defines version numbers, covered APIs, deprecation windows, toolchain
   floor rules, and support scope. Its policy choices are summarized in
   *Choices for review* below.

7. **Check `Stable` API diffs with
   [`scripts/ci/apidiff.sh`](../../scripts/ci/apidiff.sh).** Given an optional
   `<base-ref>`, the script compares the exported Go API of every package
   marked `Stable` at `HEAD` or at the base using `golang.org/x/exp/cmd/apidiff`
   (pinned in `go.mod`'s `tool` block). It fails on any incompatible change
   unless a breaking (`!`) commit in the range touches a file directly in that
   package's directory. [`scripts/ci/release.sh`](../../scripts/ci/release.sh)
   invokes this script directly.

8. **Compile release notes with `boxer gov releasenotes`.** Running
   `boxer gov releasenotes --from <ref> --to <ref>` generates notes for a
   commit range from git history alone, with an optional `--apidiff <file>`
   flag to embed `scripts/ci/apidiff.sh` output verbatim.
   [`doc/releases/unreleased.md`](../releases/unreleased.md) stores the output
   for the latest tag through `HEAD` and is regenerated at release time.

9. **Treat [`public/packageprops`](../../public/packageprops) as `Stable` by
   statement.** Because every declaration imports `public/packageprops`, it
   cannot declare itself without a cycle. It has no internal dependencies and
   evolves only by adding struct fields, keeping changes backwards-compatible.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `packageprops.Props`, `Kind` | added `Stability`, `KindTestSupport`, `KindTool` | `props` harvest/generate/drift, `proptable.out.go`, `go_package_props` introspection table (`stability` column) |
| `props verify` | added stability rules | [`scripts/ci/lint/packageprops.sh`](../../scripts/ci/lint/packageprops.sh) |
| [`doc/SURFACE.md`](../SURFACE.md) | new generated reference | `props surface --check` in the same lint step |
| `boxer gov releasenotes` | new command (`--from`, `--to`, optional `--apidiff`) | [`doc/releases/unreleased.md`](../releases/unreleased.md) |
| `go.mod` `tool` block | added `golang.org/x/exp/cmd/apidiff` | [`scripts/ci/apidiff.sh`](../../scripts/ci/apidiff.sh) |

## Alternatives

- **Encode tiers in directory paths** (move unpromised packages under
  `internal/` or a `stable/` tree). Rejected: relocating hundreds of packages
  would break every existing importer, and every future tier change would force
  another breaking move.
- **Store tiers in doc comments or a separate manifest file.** Rejected for the
  same reasons as ADR-0080: untyped prose is hard to navigate and creates a
  second artifact that drifts from code.
- **Represent test-support and tool packages as stability values.** Rejected:
  see Decision 2.
- **Use `gorelease` instead of `apidiff`.** Evaluated against the latest tag
  and rejected as the gate: `gorelease` reports every package in the module,
  resolves the base through the Go module proxy (blocking comparisons against
  unpushed refs), and has no awareness of stability tiers. It remains useful
  for occasional manual cross-checks.
- **Run `apidiff -m` (whole-module mode).** Rejected: whole-module mode reports
  every package and mixes in generated code. Reading per-package export data
  from the build cache is fast enough to diff only `Stable` packages.
- **Seed `Stability` heuristically in `props generate`.** Rejected: a
  compatibility promise is an explicit engineering decision, never an automated
  inference.

## Consequences

### Positive

- Consumers can see per package what a release tag promises, and each release
  includes a mechanical summary of breaking changes.
- Automated gates prevent false promises: a `Stable` package cannot depend on a
  weaker tier without failing `props verify`.

### Negative

- Import-boundary rules demote several strong candidates until their
  dependencies are cleaned up (see Choices 3), keeping the initial `Stable` set
  smaller than the code that is otherwise mature.
- The one-MINOR deprecation window introduces a narrow exception to two house
  rules, and every forwarding alias or wrapper creates scheduled cleanup debt.
  Because `codelint`'s alias rule (`CS008`) still flags forwarding aliases,
  each deprecated alias needs a `//boxer:lint disable=CS008` annotation naming
  the deprecation window.

### Neutral

- `packageprops.Props` gains a `Stability` field. Unset fields are omitted from
  generated declarations, so existing files stay byte-identical.

## Migration — Tier 1

Nothing to migrate: every change is additive. Consumers switching on
`packageprops.Kind` observe two additional enum values (`KindTestSupport` and
`KindTool`).

## Verification plan — Tier 1

- **Lane.** [`scripts/ci/lint/packageprops.sh`](../../scripts/ci/lint/packageprops.sh)
  runs `props drift`, `props surface --check`, and `props verify --mode static`.
  [`scripts/ci/apidiff.sh`](../../scripts/ci/apidiff.sh) runs at release time.
  Default `go test` covers stability rules, surface rendering, and
  release-notes parsing.
- **What would fail.** A `Stable` package importing an `Experimental`,
  `Internal`, or non-library package or dropping its doc comment; editing a
  declaration without regenerating `proptable.out.go` or `doc/SURFACE.md`; or
  introducing an incompatible API change in a `Stable` package without a
  matching breaking commit.
- **Gap.** `props verify` inspects package imports without checking whether a
  weaker package's types leak into a `Stable` package's exported signatures.
  Stored schemas and wire formats are verified separately by contract snapshots
  ([ADR-0388](./0388-contract-snapshots-what-is-compared-against-the-last-release.md)). Breaking commits that omit `!` are caught by `apidiff` only for
  `Stable` packages.

## Choices for review

Every item below is a policy choice awaiting owner sign-off.

1. Four stability tiers, with `KindTestSupport` and `KindTool` modeled as
   `Kind` values instead of tiers.

2. Only `Stable` packages are covered by the compatibility promise;
   `Unspecified` stays outside the promise.

3. `Stable` → `Internal` imports fail `props verify` just like `Stable` →
   `Experimental` imports, and imports of non-library kinds (such as examples
   and tools) fail too. During the 2026-11-20 initial triage this demoted
   several library candidates whose dependencies crossed those boundaries;
   [`doc/SURFACE.md`](../SURFACE.md) holds the live per-package classification.
   Allowing an `Internal` import whose types never appear in the `Stable`
   package's exported API remains a possible future refinement that would need
   a type-checked rule.

4. A `Stable` candidate lacking a package doc comment stays `Unspecified`
   instead of `Experimental`, so adding documentation lets it move directly to
   `Stable`. During the 2026-11-20 initial triage this held back undocumented
   core packages; several have since been documented and promoted, and
   [`doc/SURFACE.md`](../SURFACE.md) is the live source of truth.

5. `compiletimeflags` stays `Unspecified` instead of `Internal`: every widget
   reaches it through bindings, and it holds only a single build-tag switch
   constant.

6. Widgets covered by the ADR-0267 conformance suite are `Stable` candidates;
   packages exempted by that suite (value types, layout engines, tokenizers)
   remain unclassified even when widely imported.

7. The host composition roots
   ([`public/keelson/runtime/windowhost`](../../public/keelson/runtime/windowhost),
   [`public/keelson/runtime/hostboot`](../../public/keelson/runtime/hostboot),
   [`public/keelson/runtime/servicehost`](../../public/keelson/runtime/servicehost),
   and
   [`public/thestack/imzero2/hostmain`](../../public/thestack/imzero2/hostmain))
   are `Experimental`. App `main` packages import them directly, and because
   tiers apply per package, their `Options` structs cannot be promised
   separately from the rest of each host package.

8. The three pushout conformance suites keep their curated `KindIntegrationTest`.

9. [`public/packageprops`](../../public/packageprops) is `Stable` by Decision 9.

10. The full policy in [`VERSIONING.md`](../../VERSIONING.md): MINOR and PATCH
    semantics, covered APIs, the one-MINOR deprecation window and its exception
    to "No Aliases" and "No compatibility shims", the toolchain-floor rule, and
    support limited to the latest tag and `main`.

11. [`scripts/ci/apidiff.sh`](../../scripts/ci/apidiff.sh) attributes a
    breaking commit to a package only when the commit touches a file directly
    in that package's directory.

## Status

Accepted 2026-12-26. Implemented across
[`public/packageprops`](../../public/packageprops),
[`public/code/analysis/golang/wasmsurvey`](../../public/code/analysis/golang/wasmsurvey),
[`public/gov/releasenotes`](../../public/gov/releasenotes),
[`scripts/ci/apidiff.sh`](../../scripts/ci/apidiff.sh),
[`VERSIONING.md`](../../VERSIONING.md) (draft), and
[`doc/SURFACE.md`](../SURFACE.md) (draft). Accepting this ADR gates flipping
[`VERSIONING.md`](../../VERSIONING.md) and [`doc/SURFACE.md`](../SURFACE.md)
from `draft` to `stable`.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0078](./0078-tinygo-wasm-amenability-survey.md): the survey `props verify` reconciles against.
- [ADR-0080](./0080-packageprops-per-package-declarations.md): the per-package metadata record this extends.
- [ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md): the widget contract followed by `Stable` widgets.
- [ADR-0375](./0375-an-app-states-its-maturity-a-grade-on-the-manifest-and-two-columns-on-keelson-apps.md): the separate maturity axis declared on app manifests.
- [ADR-0388](./0388-contract-snapshots-what-is-compared-against-the-last-release.md): contract snapshots covering stored schemas, wire formats, and CLI definitions.
- [`VERSIONING.md`](../../VERSIONING.md) (draft) and [`doc/SURFACE.md`](../SURFACE.md) (draft).
