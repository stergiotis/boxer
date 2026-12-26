---
type: adr
status: accepted
date: 2026-11-20
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0394: Library packages do not import the app platform; where generated code finds its runtime

## Context

A package's import closure determines what every binary using that package must
link. Two dependency edges inflated that closure far beyond the packages
consumers wanted:

- [`public/observability/eh`](../../public/observability/eh) reads `GOPATH`,
  `GOROOT`, and `HOME` through the environment registry
  ([ADR-0009](./0009-environment-variable-registry.md)), and that registry
  bundled its CLI-flag derivation and test helper in the same package. Every
  package returning an error therefore linked `testing`, `flag`, and the CLI
  library.
- Library packages imported the app platform (`public/keelson`,
  `public/thestack`) for small utilities such as generated-code runtimes, the
  ClickHouse client, and window-open requests. That prevented libraries from
  being imported or promoted to a stability tier without pulling in the app
  platform.

## Decision

1. **Keep test harnesses and CLI libraries out of foundation packages.**
   [`public/config/env`](../../public/config/env) keeps variable declaration,
   resolution, and the registry. CLI flag derivation moves to
   [`public/config/env/envcli`](../../public/config/env/envcli), and test
   helpers move to
   [`public/config/env/envtest`](../../public/config/env/envtest). The same
   separation applies across other foundation packages: test helpers live in
   dedicated `…test` packages (such as
   [`public/db/clickhouse/dsl/nanopass/nanopasstest`](../../public/db/clickhouse/dsl/nanopass/nanopasstest))
   and demo commands live under
   [`public/app/commands`](../../public/app/commands). A linkage test in
   [`public/config/env/linkage_test.go`](../../public/config/env/linkage_test.go)
   runs `go list -deps` over `config/env`, `eh`, `containers`, and
   `functional/option` and fails if any of them links `testing`, `flag`,
   `os/exec`, or `github.com/urfave/cli/v3`.

2. **Make duplicate environment declarations non-fatal.** Re-declaring an
   identical `Spec` returns the existing handle. A conflicting declaration
   keeps the first handle, records the error for `env.RegistrationErrors()`,
   and is logged once by `logging.Apply`. Conflicts no longer panic during
   `init`, where callers cannot inspect or handle them.

3. **Forbid library packages from importing the app platform.** Any package
   outside `public/keelson`, `public/thestack`, `public/app`, `public/gov`,
   `apps`, and `showcase` must not have non-test imports of `public/keelson` or
   `public/thestack`. `props verify` enforces this rule via
   [`public/code/analysis/golang/wasmsurvey/props_layering.go`](../../public/code/analysis/golang/wasmsurvey/props_layering.go)
   and fails on any new violation; remaining deferred adapters are listed in
   `layeringAllowed` alongside their planned fixes.

   Shared components that libraries depended on move below the platform while
   keeping their Go package names so generated code changes only import paths:

   - the facts schema runtime (`factsschema` and its `ra`, `cborarrow`,
     `arrowrowcbor`, `dml`, `dml_cbor`, `ddl`, and `codegen` subpackages) to
     [`public/semistructured/leeway/factsschema`](../../public/semistructured/leeway/factsschema),
   - `buscodec` (the CBOR envelope convention for payloads and configs) to
     [`public/semistructured/cbor/buscodec`](../../public/semistructured/cbor/buscodec),
   - the ClickHouse client to
     [`public/db/clickhouse/chclient`](../../public/db/clickhouse/chclient),
   - `runinfo` to [`public/observability/runinfo`](../../public/observability/runinfo),
   - `utfsafe` to [`public/semistructured/utfsafe`](../../public/semistructured/utfsafe).

   Platform-specific pieces that read the platform's own vocabulary
   (`factsread`, `storegen`) stay under `public/keelson`.

4. **Split client packages away from their hosts.** The open-window client
   (subjects, `RequestOpen`, `RequestOpenKind`, `RequestRaise`) lives in the
   leaf package
   [`public/keelson/runtime/windowopen`](../../public/keelson/runtime/windowopen),
   and the window host imports it for the subjects.

5. **Remove examples and generator fixtures from the importable API.** Worked
   examples and generator fixtures move under an `internal` directory just high
   enough for their callers while keeping their package names. Packages used
   across trees stay public and declare `KindDemo` or `KindExample` in
   `package_props.go`:
   [`public/semistructured/leeway/tutorial/firsttable`](../../public/semistructured/leeway/tutorial/firsttable),
   [`public/semistructured/leeway/factsschema/meshdemo`](../../public/semistructured/leeway/factsschema/meshdemo),
   [`public/semistructured/markdown/mdnotebook/samples`](../../public/semistructured/markdown/mdnotebook/samples),
   and [`public/algebraicarch/pushout/pijul`](../../public/algebraicarch/pushout/pijul).
   (The former `gfsdemo` example moved to
   [`public/thestack/imzero2/egui2/demo/gfsdemo`](../../public/thestack/imzero2/egui2/demo/gfsdemo)
   under [ADR-0292](./0292-a-clean-room-grib-reader-and-real-wind-for-the-vector-field.md).)

6. **Make generated-code headers build-independent and guard runtime ABIs.** A
   leeway generator header names the generator and, for DML and read-access,
   the target ABI generation (`Leeway DML (runtime ABI 1)`). Section comments
   name the generating function and file without line numbers. The DML and
   read-access generators emit `const _ = runtime.GeneratedABI1` after imports.
   When the runtime contract changes, renaming the constant causes stale
   generated files to fail compilation directly on the line instructing
   regeneration.

7. **Forbid `eh`/`eb` package-level sentinel errors (`CS019`).** Codelint rule
   `CS019`
   ([`public/gov/codelint/gov_codelint_rule_cs019.go`](../../public/gov/codelint/gov_codelint_rule_cs019.go),
   error severity) rejects package-level sentinel errors constructed with `eh`
   or `eb`. Sentinels must use `errors.New` so they avoid capturing init-time
   stack traces and do not pull `eh` into foundation packages; callers wrap
   them with `eh`/`eb` at the return site.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| [`public/config/env`](../../public/config/env) | CLI flags moved to `envcli`, test setters to `envtest`; duplicate `Spec` non-fatal | all callers of `AsCliFlag` / `SetForTest`, `envcli`, `envtest` |
| moved library packages | `factsschema`, `buscodec`, `chclient`, `runinfo`, `utfsafe`, `windowopen`, `sliceconv`, `grammarenv` | import paths across this repo and consuming modules; regenerated leeway code |
| `props verify` layering rule | enforces library-to-platform import boundary (`props_layering.go`) | [`scripts/ci/lint/packageprops.sh`](../../scripts/ci/lint/packageprops.sh) |
| leeway DML & read-access generators | build-independent headers, `const _ = runtime.GeneratedABI1` | generated files in this repo and downstream modules |
| codelint `CS019` | rejects package-level `eh`/`eb` sentinel errors | package-level `Err…` declarations (`errors.New`) |

## Alternatives

- **Have `eh` read its three variables with `os.Getenv`.** Rejected: it would
  require an exemption from codelint `CS011` and drop those variables from the
  environment registry and generated reference. Splitting `envcli` and
  `envtest` out removes the unwanted linkage without either cost.
- **Gate CLI and test helpers behind build tags.** Rejected: optional build
  tags for smaller binaries are rarely set in practice and split a package's
  API by build configuration.
- **Keep forwarding packages at old import paths.** Rejected: house rules
  forbid compatibility shims, and forwarding packages would preserve the
  platform dependency edges this decision eliminates.
- **Rename moved packages (`buscodec`, `ra`) to match their new directories.**
  Rejected: generated code in consuming modules qualifies calls by package
  name. Preserving package names confines consumer updates to import paths.
- **Use an arithmetic version-check constant instead of a renamed identifier.**
  Rejected: a renamed identifier fails cleanly with "undefined" on the guard
  line whose comment explains regeneration, at zero runtime cost.
- **Stamp the module version (`vcs.BoxerModuleVersion`) into generated
  headers.** Rejected: the same generator at one commit reports a release tag
  as a dependency and `(devel)` in the main module or a workspace. Drift checks
  would flip depending on how boxer is linked, whereas the ABI constant catches
  staleness identically in every build mode.
- **Keep panicking on duplicate environment declarations.** Rejected: linking
  two identical declarations is harmless, and panicking inside `init` prevents
  the host from reporting all registration conflicts cleanly.

## Consequences

### Positive

- Binaries using only foundation packages no longer link `testing`, `flag`,
  `os/exec`, or the CLI library.
- Libraries and code generated against them can be used and assigned stability
  tiers independently of the app platform.
- Generated files produce identical bytes whether boxer is built as the main
  module, through a workspace, or as a pinned dependency.

### Negative

- Every flag and test call site changes spelling (`X.AsCliFlag()` →
  `envcli.Flag(X)`, `X.SetForTest(t, v)` → `envtest.Set(t, X, v)`) across this
  repository and consuming modules.
- Moved packages change import paths in consuming modules, and generated files
  must be regenerated (the ABI guard turns missed regeneration into a compile
  error).
- Every typed handle in `public/config/env` exports two helper methods
  (`RecordFlag`, `ClearCache`) intended for `envcli` and `envtest`, and the
  four parsed types (`BoolVar`, `IntVar`, `FloatVar`, `DurationVar`) also
  export `DefaultValue`.

## Migration — Tier 1

Follow [`doc/migration/2026-11-library-layering.md`](../migration/2026-11-library-layering.md)
(draft) for the full import-path rewrite table (`boxer code importmove`), call
spellings, moved examples, and generator regeneration steps.

## Verification plan — Tier 1

- **Lane.** Default `go test` runs
  [`public/config/env/linkage_test.go`](../../public/config/env/linkage_test.go)
  (asserting foundation import closures), duplicate-registration tests, and
  `CS019` analyzer tests.
  [`scripts/ci/lint/packageprops.sh`](../../scripts/ci/lint/packageprops.sh)
  runs `props verify`, including the `CheckLayering` rule in
  [`public/code/analysis/golang/wasmsurvey/props_layering.go`](../../public/code/analysis/golang/wasmsurvey/props_layering.go).
  `boxer gov codelint` enforces `CS019`.
- **What would fail.** A foundation package linking `testing`, `flag`,
  `os/exec`, or `urfave/cli/v3`; a library outside `layeringAllowed` importing
  `public/keelson` or `public/thestack`; a stale generated file compiled
  against a newer runtime ABI; or a package-level sentinel built with `eh` or
  `eb`.
- **Gap.** Deferred adapters listed in `layeringAllowed` stay exempt until
  those adapters are refactored. Generators outside DML and read-access do not
  emit an ABI guard constant.

## Choices for review

- Kept the `eh` → `config/env` dependency so the environment registry stays
  complete instead of having `eh` call `os.Getenv`.

- Named the split helpers `envcli.Flag`, `envcli.WithFlagName`,
  `envcli.NewCommand`, and `envtest.Set`; the `With*Action` options keep their
  names under `envcli`.

- An identical redeclaration ignores `Origin`; a conflicting declaration logs
  at error level and continues with the first declaration.

- [`public/containers`](../../public/containers) returns a single
  `ErrEmptyStack` sentinel instead of three distinct messages.

- New package locations:
  [`public/semistructured/leeway/factsschema`](../../public/semistructured/leeway/factsschema),
  [`public/semistructured/cbor/buscodec`](../../public/semistructured/cbor/buscodec),
  [`public/db/clickhouse/chclient`](../../public/db/clickhouse/chclient),
  [`public/observability/runinfo`](../../public/observability/runinfo),
  [`public/semistructured/utfsafe`](../../public/semistructured/utfsafe), and
  [`public/keelson/runtime/windowopen`](../../public/keelson/runtime/windowopen).
  The former slices package was renamed to
  [`public/sliceconv`](../../public/sliceconv), and the former ClickHouse DSL
  grammar environment package was renamed to
  [`public/db/clickhouse/dsl/grammarenv`](../../public/db/clickhouse/dsl/grammarenv).

- Kept public under `public/`:
  [`public/semistructured/leeway/canonicaltypes/sample`](../../public/semistructured/leeway/canonicaltypes/sample)
  still declares `KindExample` in `package_props.go`, and remains outside
  `internal/` because production packages and CLI commands import it as a type
  sampler. [`public/semistructured/leeway/anchor`](../../public/semistructured/leeway/anchor)
  and its demos also stay public because `apps/play` tests and widget demos
  import them; hiding them would require a module-root `internal/` and is
  deferred.

- Deferred adapters: `layeringAllowed` in
  [`public/code/analysis/golang/wasmsurvey/props_layering.go`](../../public/code/analysis/golang/wasmsurvey/props_layering.go)
  holds the live allowlist (as of 2026-12-26, three remain: `sccapplet`,
  `mdnotebook`, and `obsidian`; the earlier `keelsonfield`, `keelsonfieldtest`,
  and `pprofhttp` edges are resolved).

- The ABI guard covers the DML and read-access generators; `canonwire`, the
  record-store generator, `keelsoncodec`, and `egui2gen` omit it, and
  `egui2gen` keeps its existing header because it targets the Rust host.

- Path references in older ADRs were updated for moved packages without
  changing their decisions.

- Existing package-level `eh`/`eb` sentinel errors were converted to
  `errors.New` during the 2026-11-20 sweep, and codelint `CS019` prevents new
  ones.

## Status

Accepted 2026-12-26. Implemented across the split environment packages
([`public/config/env`](../../public/config/env),
[`public/config/env/envcli`](../../public/config/env/envcli),
[`public/config/env/envtest`](../../public/config/env/envtest)), moved library
packages, the `props verify` layering check
([`public/code/analysis/golang/wasmsurvey/props_layering.go`](../../public/code/analysis/golang/wasmsurvey/props_layering.go)),
leeway ABI guards, and codelint `CS019`
([`public/gov/codelint/gov_codelint_rule_cs019.go`](../../public/gov/codelint/gov_codelint_rule_cs019.go)),
with migration steps in
[`doc/migration/2026-11-library-layering.md`](../migration/2026-11-library-layering.md)
(draft).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0009](./0009-environment-variable-registry.md): the environment registry split by this decision.
- [ADR-0036](./0036-runtime-buscodec.md): the bus codec moved below the app platform.
- [ADR-0135](./0135-app-launch-requests.md): the open-window service whose client moves to `windowopen`.
- [ADR-0292](./0292-a-clean-room-grib-reader-and-real-wind-for-the-vector-field.md): relocation of `gfsdemo` under `public/thestack/imzero2/egui2/demo/gfsdemo`.
- [ADR-0389](./0389-stability-tiers-per-package-and-what-a-version-number-promises.md): stability tiers that library-to-platform import edges can block.
- [`doc/migration/2026-11-library-layering.md`](../migration/2026-11-library-layering.md) (draft): consumer migration guide for these moves and renames.
