---
type: reference
audience: contributor
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-09-23
---

# Engineering Practices

This reference covers the engineering toolchain wired into boxer: local gates,
GitHub Actions workflows, static analysis, build tags, test suites, in-tree
governance, supply-chain and license checks, reproducible builds, documentation
linting, and coding standards.

For documentation rules, see
[doc/DOCUMENTATION_STANDARD.md](./DOCUMENTATION_STANDARD.md). For Go style
rules, see [CODINGSTANDARDS.md](../CODINGSTANDARDS.md).

## 1. CI surface

Verification runs **workstation-first**. No GitHub Actions workflow fires on
ordinary pushes or pull requests, and no new recurring jobs run on hosted
runners. That matches the direct-to-`main`, single-architect workflow (§10) and
keeps runner spend low. It is the first thing to revisit if the repo ever opens
to external PRs.

### Local verification tiers

Because concurrent human or agent sessions often share one checkout, local
gates never test dirty working-tree files. Every runner checks out the target
commit into a detached worktree under `$TMPDIR`, reusing a stable path so the
Go build cache stays warm
([ADR-0390](./adr/0390-a-gate-that-tests-the-commit-and-a-ref-that-names-the-last-green-main.md),
proposed).

| Tier | Entry point | Scope | Notes |
| --- | --- | --- | --- |
| **Pre-push gate** | [scripts/ci/gate.sh](../scripts/ci/gate.sh) `[<rev>]` | `go mod tidy --diff`, `go mod verify`, build, `gofmt`, `go vet`, `go test -race -short` on changed packages + direct importers, drift check; adds IDL, Rust, and browser-host digest checks when touched | Drops `-race` above a package cap and prints a note. Enable as a pre-push hook with `git config core.hooksPath scripts/dev/hooks` (`--no-verify` skips once). |
| **Nightly full run** | [scripts/ci/nightly.sh](../scripts/ci/nightly.sh) | Module checks, full test + drift + cross-package coverage table, `binary_log` lane, full Go/IDL lint, integration lane against a private throwaway ClickHouse server, `gobench.sh smoke`, viewer & watermark crates | On a full green run, fast-forwards local `refs/heads/last-green` (pushing stays manual). Any failure or unbaselined skip fails the run. Logs land under `${XDG_STATE_HOME:-~/.local/state}/boxer/nightly/`. |
| **Weekly fuzzing** | [scripts/ci/fuzz_weekly.sh](../scripts/ci/fuzz_weekly.sh) | Every fuzz target for a bounded duration in a commit worktree | Copies failing inputs to the state directory. |
| **Release check** | [scripts/ci/release.sh](../scripts/ci/release.sh) | Full nightly matrix + `govulncheck`, Cargo/npm advisories, license gate, host digest, fuzz pass, `apidiff.sh`, clean-tree check | Treats any skipped check as failure; prints signed-tag commands without running them. |

Example systemd user timers (`nice -n 19`, `ionice -c 3`, bounded `GOMAXPROCS`)
live in [scripts/dev/systemd/](../scripts/dev/systemd/) for `boxer-nightly`,
`boxer-fuzz`, and Rust target GC.

### GitHub Actions workflows

Each workflow in [.github/workflows](../.github/workflows) handles one concern.
All of them support manual dispatch, and most also run on `v*` release tags.

| Workflow | Trigger (besides manual dispatch) | Entry point | Purpose |
| --- | --- | --- | --- |
| [lint.yaml](../.github/workflows/lint.yaml) | `v*` tag | [scripts/ci/lint.sh](../scripts/ci/lint.sh) | Full lint, governance, IDL, Rust, and WASM parity suite |
| [test.yaml](../.github/workflows/test.yaml) | `v*` tag | [scripts/ci/gotest.sh](../scripts/ci/gotest.sh) `--check-drift`, `gotest_binary_log.sh`, `viewer_test.sh` | Go race/cover/drift tests, `binary_log` CBOR tests, and `imzero2-viewer` tests |
| [vuln.yaml](../.github/workflows/vuln.yaml) | `v*` tag | [scripts/ci/govuln.sh](../scripts/ci/govuln.sh), `cargo_advisories.sh`, `npm_advisories.sh` | `govulncheck` plus OSV checks on Rust and npm lockfiles |
| [licenses.yaml](../.github/workflows/licenses.yaml) | `v*` tag | [scripts/ci/license_gate.sh](../scripts/ci/license_gate.sh) | CycloneDX SBOM → in-tree license policy gate (Go + Rust) |
| [formal-pushout.yaml](../.github/workflows/formal-pushout.yaml) | `v*` tag | `npm run check` & `findings` in [verification/formal/algebraicarch/pushout](../verification/formal/algebraicarch/pushout/README.md) | Quint typecheck/witnesses, Apalache bounded checks, TLC liveness & expected counterexamples |
| [watermark.yaml](../.github/workflows/watermark.yaml) | `v*` tag | [scripts/ci/watermark_test.sh](../scripts/ci/watermark_test.sh) | Rust watermark codec round-trip tests with `ffmpeg` |
| [tab-host.yaml](../.github/workflows/tab-host.yaml) | Manual dispatch only | [ADR-0278](./adr/0278-tab-mode-for-downstream-apps.md) SD5 | Rebuilds Rust browser-tab WASM host, checks `browserhost.sum`, and publishes host & optional demo to GitHub Pages |
| [codestat.yaml](../.github/workflows/codestat.yaml) | `v*` tag, weekly Mon 06:00 UTC | Inline | `scc` line counts, dependency count, and human vs. LLM authorship summary |
| [codeql.yaml](../.github/workflows/codeql.yaml) | `v*` tag, weekly Tue 05:37 UTC | GitHub CodeQL action | CodeQL security analysis over Go sources with repo build tags |
| [scorecard.yaml](../.github/workflows/scorecard.yaml) | `v*` tag, weekly Tue 07:20 UTC, branch-protection changes | OSSF `scorecard-action` | Supply-chain score uploaded as SARIF |

## 2. Static analysis

Go analyzers are pinned as `go tool` directives in [go.mod](../go.mod), avoiding
`tools.go` hacks and CI `go install` steps.
[scripts/ci/lint.sh](../scripts/ci/lint.sh) runs each lint step as a standalone
script in sequence and prints a pass/warn/fail summary. Pass `--list` to see
every step, or pass step names (`scripts/ci/lint.sh gofmt staticcheck`) to run
a subset.

**Exit-status contract:** each step takes no arguments and exits `0` (pass, or
skipped if an optional local tool is missing) or non-zero (fail). A step counts
as a non-blocking warning only when it exits `2` *and* carries a `warn` marker
in `lint.sh`. Requiring both keeps unexpected errors (like `tar` exiting `2` on
a write error) from masquerading as warnings.

### Steps in `scripts/ci/lint.sh`

| Category | Step | What it checks | Mode |
| --- | --- | --- | --- |
| **Go analysis & formatting** | `go-vet` | `go vet ./...` with repo tags (generated files filtered out) | error |
| | `staticcheck` | `staticcheck` (`all`, style rules off) against [staticcheck-baseline.txt](../scripts/ci/staticcheck-baseline.txt) | error on new; warn on stale/skip |
| | `errcheck` | `errcheck` (buffer writers excluded) against [errcheck-baseline.txt](../scripts/ci/errcheck-baseline.txt) | error on new; warn on stale |
| | `gofmt` | `gofmt -l`, skipping files with `// Code generated ... DO NOT EDIT.` | error |
| **Governance & contracts** | `gov-gate` | Composite `boxer gov gate` (see §5) | error / warn |
| | `packageprops` | Reconciles [doc/SURFACE.md](./SURFACE.md) and `package_props.go` against static analysis ([ADR-0080](./adr/0080-packageprops-per-package-declarations.md)) | error |
| | `contracts` | Compares DDL, memberships, SQL surface, env vars, IDL, wire versions, and CLI tree against `contracts/BASELINE` ([ADR-0388](./adr/0388-contract-snapshots-what-is-compared-against-the-last-release.md), proposed) | error |
| | `capslock` | Checks capability drift via `google/capslock` | error |
| **UI, fonts & IDL** | `designlint` | IDS Tier 1 mechanical design-system rules over `egui2` and `keelson` | error |
| | `idl-check` | Regenerates egui2 IDL into scratch space and diffs Go + Rust bindings | error |
| | `fetcher-discipline` | Ensures `Fetcher.Fetch*` is called only from `StateManager.Sync` | error |
| | `egui-persistence` | Forbids `eframe`'s `persistence` feature in `rust/imzero2/Cargo.toml` | error |
| | `ids-fonts` | Verifies SHA-256 checksums of committed IDS font binaries | error |
| | `glyph-coverage` | Rasterises every non-ASCII glyph in Go string literals against client fonts | error |
| **Rust, WASM & reproducibility** | `rust_imzero2_check` | Builds and tests `rust/imzero2` across native/headless feature profiles ([ADR-0205](./adr/0205-imzero2-cpu-rasterized-pixel-host.md)) | error |
| | `rustfmt` | `rustfmt` across all crates in [`rust/`](../rust) using each crate's pinned toolchain | error |
| | `rust-dep-sources` | Verifies Rust dependencies come only from `crates.io` or in-tree vendored copies ([ADR-0363](./adr/0363-porting-from-an-end-user-egui-application.md), proposed) | error |
| | `tab_build` | Compiles both browser-tab WASM modules (Go `wasip1` + Rust `wasm32`, [ADR-0263](./adr/0263-imzero2-browser-both-modules-in-one-worker-mesh-to-the-painter.md)) | error |
| | `h3_wasm_parity` | Rebuilds `rust/h3bridge` and byte-compares against committed `h3.wasm` | error |
| | `repro_build_parity` | Builds Go host and lean Rust head from two paths of different lengths and byte-compares (§7) | error |

**Dev-only analyzers (not in `lint.sh`):** [nilaway](../scripts/dev/nilaway.sh)
(wired at [scripts/ci/lint/nilaway.sh](../scripts/ci/lint/nilaway.sh), disabled
pending triage), [betteralign](../scripts/dev/betteralign.sh), and
[goimports-reviser](../scripts/dev/goimports.sh).

**Ratchet baselines:** `staticcheck` and `errcheck` compare findings (stripped
of line numbers so unrelated edits do not move entries) against committed
baselines via [scripts/ci/lint/ratchet.sh](../scripts/ci/lint/ratchet.sh). New
findings fail the step; resolved entries warn so baselines only shrink
(`--update-baseline` rewrites the file for review).

**Go 1.27 `staticcheck` skip list (2026-08-21):** an upstream bug in
`staticcheck v0.8.0` makes `SA4023` panic on Go 1.27 types that mix generic and
non-generic methods. To keep checking the rest of the repo,
[scripts/ci/lint/staticcheck.sh](../scripts/ci/lint/staticcheck.sh) skips
`egui2/widgets/componentview` and stays in `warn` status until an upstream fix
ships (details in the script header and [ADR-0199](./adr/0199-adopt-go-1-27.md)).

**`gofmt` doc-comment warning:** inspect `gofmt -d` before running `gofmt -w`.
`gofmt` converts doubled backticks or single quotes into curly Unicode quotes
and turns a line-leading `+` into a `-` bullet, which has silently broken SQL
and math comments in this repo. Reword or rewrap the comment instead.

## 3. Build-tag discipline

[./tags](../tags) holds a single-line comma-separated tag list read by every
build, test, and lint script. **It is empty**, so neither required nor optional
tags are active and downstream consumers need none. Scripts still pass
`-tags="$(cat ./tags)"` so a future gate can be turned on in one place.

One opt-in build tag stays outside `./tags`: `boxer_unattended` compiles in the
agent dispatcher's unattended execution mode
([ADR-0298](./adr/0298-an-unattended-mode-the-host-decides-within-preset-bounds.md)).
Two test-only tags (`integration`, `binary_log`) are passed by their own test
scripts (§4).

| Retired tag | Replaced by | ADR |
| --- | --- | --- |
| `goexperiment.jsonv2` | `encoding/json/v2` graduated in Go 1.27 | [ADR-0199](./adr/0199-adopt-go-1-27.md) |
| `boxer_enable_profiling` | Standalone `pprofhttp` package | [ADR-0212](./adr/0212-split-pprof-http-listener.md) |
| `identifier_tag_fixed<N>` | Self-describing Fibonacci-coded tags | [ADR-0106](./adr/0106-identity-fibonacci-tags-build-tag-retirement.md) |
| `llm_generated_*` | Git `Co-Authored-By` trailers + `boxer gov repo authorship` | [ADR-0083](./adr/0083-retire-llm-generated-build-tags.md) |

## 4. Tests

All test runners pipe output through `go tool tparse`, showing progress and the
slowest tests.

| Lane | Script | Flags / tags | Purpose |
| --- | --- | --- | --- |
| **Default** | [scripts/ci/gotest.sh](../scripts/ci/gotest.sh) | `-race -short -cover` (`--check-drift`, `--coverprofile`) | Unit tests, fuzz seed replay, generated-code drift checks |
| **Binary log** | [scripts/ci/gotest_binary_log.sh](../scripts/ci/gotest_binary_log.sh) | `-tags "$tags,binary_log"` | Exercises CBOR zerolog encoding and keelson logbridge decoding |
| **Integration** | [scripts/ci/gotest-integration.sh](../scripts/ci/gotest-integration.sh) | `-race -count=1 -p 1 -tags "$tags,integration"` | Live ClickHouse server tests and Redpanda container tests (`--strict-skips` in nightly/release) |
| **Fuzzing** | [scripts/ci/gofuzz.sh](../scripts/ci/gofuzz.sh) | `go test -fuzz` per target (`BOXER_FUZZ_TIME`) | Generates new fuzz inputs; failing inputs stay in `testdata/fuzz/` as regression seeds |
| **Benchmarks** | [scripts/ci/gobench.sh](../scripts/ci/gobench.sh) | `smoke` (`-benchtime 1x -short`) or `compare` (`benchstat`) | Compiles/smokes all benchmarks; A/B compares against a base ref with `GOWORK=off` |
| **Examples** | `example_test.go` | Default lane | Executable Diátaxis How-To recipes with `// Output:` assertions |

### Generated-code drift and corpus ceilings

- Generator tests (`TestGeneratorMatchesCheckedInOutput` on `keelsoncodec` DTOs,
  facts-schema tests, and icon tables) re-run their generators and compare
  against checked-in `.out.go` files. Passing `--check-drift`
  ([scripts/ci/check_drift.sh](../scripts/ci/check_drift.sh)) fails if any
  tracked file changed. Run [scripts/dev/generate.sh](../scripts/dev/generate.sh)
  to regenerate everything at once.
- Corpus tests that skip rejected entries enforce a shrinking skip ceiling so a
  bug rejecting every input cannot pass quietly.
- Generate local HTML coverage with
  [scripts/dev/coveragehtml.sh](../scripts/dev/coveragehtml.sh). Nightly runs
  also write a per-package table via
  [scripts/ci/cover_table.sh](../scripts/ci/cover_table.sh).

### Integration lane and throwaway ClickHouse server

Tests go behind `//go:build integration` for one of two reasons:

1. **Heavy dependencies:** for example, the Kafka test
   ([integration_test.go](../public/streaming/persisted/kafka/integration_test.go))
   boots Redpanda via `testcontainers-go`. Gating it keeps the
   testcontainers/Moby/containerd dependency tree out of default `go build` and
   `go test`.
2. **Shared live server:** ClickHouse tests share one server and one
   `system.query_log`, so `-p 1` runs packages sequentially to prevent
   contention. Live-server tests must resolve their server via
   `chclient.ConfigFromEnv` (`CLICKHOUSE_ENDPOINT` → `CLICKHOUSE_URL` →
   `http://localhost:8123/`) and bound any host-history scan (for example,
   `BackfillFrom: now`).

`nightly.sh` and `release.sh` launch a private, SHA-256-pinned ClickHouse
binary matching the repo floor on free localhost ports via
[scripts/ci/clickhouse_server.sh](../scripts/ci/clickhouse_server.sh). That
throwaway server creates an empty marker database (`boxer_throwaway_server`),
so destructive schema tests refuse to touch a developer's own ClickHouse
instance unless `--use-running-clickhouse` is passed. Both runners also pass
`--strict-skips` against
[integration-skips-baseline.txt](../scripts/ci/integration-skips-baseline.txt)
so an unreachable server fails the run instead of skipping green.

### Fuzzing and benchmarks

Fuzz oracles must hold over every reachable input, not just friendly test
fixtures. `gobench.sh compare` interleaves base and working-tree benchmark runs
and summarizes results with `benchstat` for local evidence. Any benchmark
number meant to be cited publicly belongs in a repeatable trial under
[doc/trials/](./trials/README.md).

## 5. Custom in-tree governance (`boxer gov`)

Project-specific checks live in the `boxer` binary under
[`public/gov`](../public/gov) and run together as `boxer gov gate`. The step
list is defined once in Go (`DefaultSteps` in
[`public/gov/gate`](../public/gov/gate)) so boxer and downstream repos run the
same check list
([ADR-0179](./adr/0179-downstream-consumption-gate-and-skeleton.md)):

1. **`buildtags`**: checks build-tag hygiene across the tree.
2. **`doclint`**: validates Markdown front-matter, draft banners, ADR
   sections/sub-items, link resolution, banned filenames, Go doc-comment form,
   stale review stamps, and package-qualified identifiers in Go code fences
   (`DL001`–`DL018`; see
   [DOCUMENTATION_STANDARD §8](./DOCUMENTATION_STANDARD.md#enforcement)).
3. **`entry-points`**: guards `main` package sprawl against
   [entry-points-baseline.txt](../scripts/ci/entry-points-baseline.txt).
4. **`file-naming`**: checks file-naming rules against
   [naming-baseline.txt](../scripts/ci/naming-baseline.txt).
5. **`codelint`**: enforces `CS`-numbered rules from `CODINGSTANDARDS.md`
   ([ADR-0011](./adr/0011-codelint.md)), with reason-bearing per-line disables.
6. **`tab`**: checks browser-tab package invariants.

Other `boxer gov` subcommands cover the CycloneDX license policy
(`license-gate`), release-note generation (`releasenotes`), git trailer
authorship summaries (`repo authorship`), and the dormant `llmtag` tool (kept
as the reversal path after `llm_generated_*` tags were retired in
[ADR-0083](./adr/0083-retire-llm-generated-build-tags.md)).

## 6. Supply-chain and license gates

- **Vulnerability scanning:** `govulncheck` over Go
  ([vuln.yaml](../.github/workflows/vuln.yaml)), OSV scanning over all Rust
  lockfiles ([scripts/ci/cargo_advisories.sh](../scripts/ci/cargo_advisories.sh)),
  and OSV scanning over tracked npm lockfiles under `verification/formal/`
  ([scripts/ci/npm_advisories.sh](../scripts/ci/npm_advisories.sh), with
  accepted exceptions in
  [npm_advisories.accepted](../scripts/ci/npm_advisories.accepted)).
- **Local gated dependency updates:**
  [scripts/dev/updatedeps.sh](../scripts/dev/updatedeps.sh) bumps one target
  (`go` or one `rust/<crate>`) per commit with a publish-age cooldown and full
  test/advisory checks
  ([ADR-0362](./adr/0362-dependency-updates-land-as-gated-local-commits.md)).
  Dependabot raises alerts for Go/Cargo and opens PRs only for GitHub Actions.
- **License gate:**
  [scripts/ci/license_gate.sh](../scripts/ci/license_gate.sh) builds a
  CycloneDX 1.6 SBOM with `cyclonedx-gomod` and evaluates Go and Rust
  dependencies via [`boxer gov license-gate`](../public/gov/licensegate) to
  block incompatible copyleft licenses
  ([ADR-0004](./adr/0004-license-gate-cyclonedx.md)).
- **No Go vendoring:** [go.mod](../go.mod) is authoritative. `test.yaml`,
  `gate.sh`, `nightly.sh`, and `release.sh` run `go mod tidy --diff` and
  `go mod verify`.
- **Release checks and signing:** `release.sh` runs the full pre-tag gate in a
  clean worktree. Annotated SSH-signed tags (`git verify-tag`) are required for
  automated on-box deploys
  ([ADR-0085](./adr/0085-imzero2-demo-pull-build-atomic-deploy.md) SD8; early
  lightweight tags predate this rule; recipe in
  [release-signing](./howto/release-signing.md)).

## 7. Reproducible builds

Two builds of the same commit under the pinned toolchains are expected to be
byte-identical regardless of machine, checkout path, user, or clock
([ADR-0215](./adr/0215-retire-mimalloc-reproducible-builds.md)). Two shared
environment files keep every build script consistent:

- [scripts/dev/go-build-env.sh](../scripts/dev/go-build-env.sh): tags,
  `-trimpath -buildvcs=auto`, `CGO_ENABLED=0`, and `GOTOOLCHAIN` pinned to
  `go.mod`.
- [scripts/dev/rust-repro-env.sh](../scripts/dev/rust-repro-env.sh):
  `--remap-path-prefix` for Cargo registry and crate root, paired with
  `--locked` and patch-pinned `rust-toolchain.toml` files.

**Mechanically checked in CI:**

- **Committed `h3.wasm`:**
  [scripts/ci/h3_wasm_parity.sh](../scripts/ci/h3_wasm_parity.sh) rebuilds
  [`rust/h3bridge`](../rust/h3bridge) (`CONST_RANDOM_SEED`, `wasm-strip`,
  `wasm-opt`) and byte-compares it against
  [h3.wasm](../public/science/geo/h3/internal/h3o_wasm/h3.wasm). Post-processor
  versions are pinned in `h3.wasm.tools`. The check skips locally if those
  tools are missing, while CI and `release.sh` enforce it.
- **Go host and lean Rust render head:**
  [scripts/ci/repro_build_parity.sh](../scripts/ci/repro_build_parity.sh) builds
  each binary twice from two checkout paths of different lengths (with cold
  caches) and checks byte identity.
- **Rust browser host:**
  [tab-host.yaml](../.github/workflows/tab-host.yaml) checks the rebuilt
  `imzero2_browser.wasm` against `browserhost.sum`.

**Scope limits:** C-compiler presence affects output (for example, `blake3`
compiles C/assembly when a C compiler is installed and falls back to pure Rust
otherwise). Air-gapped bundles reproduce byte-for-byte against other air-gapped
bundles, not connected builds; see
[airgapped-build § Notes and limits](./howto/airgapped-build.md#notes-and-limits).

## 8. Documentation architecture

- **Diátaxis** ([ADR-0001](./adr/0001-adopt-diataxis.md)): Reference lives in
  Go doc comments and `doc.go`; How-To in `example_test.go` (and `doc/howto/`
  for multi-package or environment-bound recipes); Explanation in
  `EXPLANATION.md` and `doc/explanation/`; and Tutorials in `doc/tutorials/`.
- **ADRs** in [doc/adr/](./adr): monotonically numbered, append-only, with an
  explicit status lifecycle (`proposed → accepted / deferred / deprecated /
  superseded / withdrawn`) and QOC matrices when weighing ≥3 options against ≥3
  criteria. Queryable in SQL via [`boxer adr`](./howto/adr-overview.md).
- **Mandatory front-matter:** YAML stanza (`type`, `status`, `reviewed-by`,
  `reviewed-date`) enforced by `doclint` `DL001` on every Markdown file except
  the module-root [README.md](../README.md) (package-level READMEs stay in
  scope).
- **Migration guides:** breaking changes are collected under
  [doc/migration/](./migration) alongside contract snapshots.

## 9. Coding standard

[CODINGSTANDARDS.md](../CODINGSTANDARDS.md) documents house Go conventions,
including:

- structured errors via `eh.Errorf` / `eb` instead of `fmt.Errorf`,
- `I` suffix for interfaces and `E` suffix for enums,
- structure-of-arrays layouts over array-of-structs,
- `iter.Seq` / `iter.Seq2` iterators over slice returns,
- zero-value usability or an exported `New` constructor with unexported fields,
- network listeners bound through `loopback.Gate` instead of bare `net.Listen`
  (`CS018`).

Rules with a `CS` ID are checked mechanically by `boxer gov codelint`
([ADR-0011](./adr/0011-codelint.md)); the rest rely on review.

## 10. Notably absent

Practices common in comparable Go projects that are absent or not wired here:

- **Stricter formatters (`gofumpt`, `gci`):** plain `gofmt` is gated (§2);
  import grouping stays dev-only via
  [scripts/dev/goimports.sh](../scripts/dev/goimports.sh).
- **`nilaway`:** wired at
  [scripts/ci/lint/nilaway.sh](../scripts/ci/lint/nilaway.sh) but left out of
  `lint.sh` until existing findings are triaged.
- **Hosted push/PR CI:** verification runs on workstations (`gate.sh`,
  `nightly.sh`, `fuzz_weekly.sh`). Because `gate.sh` is opt-in and `nightly.sh`
  depends on a workstation timer, a broken commit can sit on `main` until the
  next nightly run; `last-green` (pushed manually) is the verified ref.
- **Branch protection and PR workflow:** no `CODEOWNERS`, PR templates, or
  merge gates (matching direct-to-`main` development).
- **Automated release/container publishing:** `release.sh` checks a candidate,
  and a person signs and pushes the tag.
- **Broad fuzz coverage and hosted coverage dashboards:** fuzzing runs on a
  short weekly budget with incomplete parser/codec coverage, and coverage
  reports stay local.

## 11. Summary

Boxer's verification setup pairs `go tool`-pinned analyzers, one shell driver
(`lint.sh`), one published Go governance gate (`boxer gov gate`), and local
commit-worktree runners alongside release-tag CI. Compared to a hosted
meta-runner, it trades automatic per-push checks and broader off-the-shelf
linter coverage for exact tool pins, low runner cost, and custom in-tree checks
for documentation, design-system rules, contract snapshots, and reproducible
builds.

For a dated ISO/IEC 25010 evaluation of what these practices buy and cost, see
[iso25010-assessment.md](./explanation/iso25010-assessment.md) and its
figure-free companion
[iso25010-temperament.md](./explanation/iso25010-temperament.md).
