---
type: explanation
audience: contributor
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-11-11
---

# ISO 25010 quality assessment of boxer

This document grades boxer's engineering practices against the nine product-quality characteristics of ISO/IEC 25010:2023. Each cell is marked facilitating (`+`), neutral (`○`), or counteracting (`−`), using evidence verified at commit `75ebf6881`.

## Properties

| Field | Value |
| --- | --- |
| Repository | `github.com/stergiotis/boxer` @ `main` (`75ebf6881`) |
| Assessed | 2026-12-26 (full re-assessment; initial assessment 2026-08-24 at `7d0870b8`) |
| Standard | ISO/IEC 25010:2023 product quality model |
| Sources | [README.md](../../README.md), [why-boxer.md](./why-boxer.md), [ARCHITECTURE.md](../ARCHITECTURE.md), [agentic-layer.md](./agentic-layer.md), [CODINGSTANDARDS.md](../../CODINGSTANDARDS.md), [ENGINEERING_PRACTICES.md](../ENGINEERING_PRACTICES.md), [VERSIONING.md](../../VERSIONING.md), [SECURITY.md](../../SECURITY.md), [doc/SURFACE.md](../SURFACE.md), 430 ADRs, 10 documented [doc/trials/README.md](../trials/README.md) protocols, `verification/formal/`, `.github/workflows/`, `scripts/ci/`, codebase audit |
| Companion | [iso25010-temperament.md](./iso25010-temperament.md) (figure-free summary of design tendencies; this page holds the dated evidence) |

## At a glance

- **Score (`Σ +43`, unchanged from September 2026):** Strongest in Maintainability (`+8`), Flexibility (`+8`), Security (`+6`), and Performance efficiency (`+6`). Weakest in Compatibility (`+1`) and Interaction capability (`+2`), where boxer trades ecosystem familiarity for full-stack ownership.
- **Scale at `75ebf6881`:** 1.91M Go lines (34.3% of non-test Go generated), 58.7k non-vendor Rust lines, 430 ADRs (396 accepted, 5 proposed), 16,715 Go tests, 299 headless UI scenes, 10 documented trials, and 3 formal models. Untested Go packages fell from 18.3% (November 2026) to 14.8%.
- **Biggest gains since August 2026:** Live fault tolerance (panic boundaries, `fairlead` SQL gating, `loopback.Gate`, named-column schema checks), browser-tab WebAssembly apps, a governed agent layer with tamper-evident audit chains, and accepted ADR backlog cleanup (31 proposed ADRs reviewed and accepted).
- **Main open risks:** Unprotected `main` branch with zero push/PR CI, no release tag since `v0.0.23` (2026-09-13, where `lint`, `test`, and `formal-pushout` failed), 23 unsigned tags, unbuilt remote-carrier auth/TLS (ADR-0082), an unchecked single-server ClickHouse requirement for CAS (ADR-0319), and `VERSIONING.md` stability promises still untagged and in draft.

## Assessments

One row per reading. Historical rows keep their original dates and frozen figures.

| Date | Commit | Summary |
| --- | --- | --- |
| 2026-08-24 | `7d0870b8` | Initial assessment: 14-practice × 9-characteristic matrix, footnotes, and section-d marginals (199 ADRs, 8,808 tests, 131 benchmarks, 7 workflows). |
| 2026-09-14 | `7d0870b8` (re-read) | Re-checked all figures at `7d0870b8`. Corrected three claims tied to a descoped 100M trial tier (fn 1, fn 4, §b). `Performance efficiency × P3` moved from counteracting to neutral (`Σ +42 → +43`). |
| 2026-11-20 | `a04226707` (three checks) | Corrected three statements in place. **Signed tags:** all 23 tags were lightweight and unsigned, with no verification gate (ADR-0085 decided, unpractised). **Non-loopback binds:** two Go listeners (introspection HTTP, query-run transform) and the headless launcher refused them; pprof, `http serve`, tab server, and svgserver bound any given address. **Untested packages:** 144 of 786 non-test Go directories (18.3%, excluding testdata/vendor) lacked `_test.go`, and 67 had ≥100 non-generated, non-`package_props.go` lines. Grades unchanged. |
| 2026-12-26 | `75ebf6881` (full re-assessment) | Full re-read after four months of growth (430 ADRs with 396 accepted and 5 proposed, 16,715 Go tests, 299 scenes, 10 documented trials, 22 codelint rules, 20 `lint.sh` steps, browser-tab WASM, agent layer). Corrected four earlier errors: `packageprops.Review` markers (ADR-0131) are unbuilt; the leftover 100M claim in `Flexibility × P5` was replaced; musl-static (ADR-0206 M4) is unblocked and unverified (appliance images ship 7 glibc files); `staticcheck`/`errcheck` now fail on new issues via ratchet baselines. All 126 grades hold (`Σ +43`), with two new caveats (fn 12 on `Security × P7`; fn 16 on `Flexibility × P3`). Fault tolerance moved ahead of Supply-chain integrity in the top five strengths. [iso25010-temperament.md](./iso25010-temperament.md) passed its aging check unchanged. |

## a. The grading matrix

Rows are the nine characteristics of ISO/IEC 25010:2023. Columns are boxer's fourteen practices and technical commitments. Each grade reflects how a practice affects that quality characteristic at `75ebf6881`. Superscripts point to [Caveats](#caveats).

### The practices

| Code | Practice | State at `75ebf6881` |
| --- | --- | --- |
| **P1** | Dependency sovereignty | Vendor, port, or rewrite core dependencies; airgapped builds, CycloneDX license gate, `extbin` (21 programs), `rust-dep-sources` (ADR-0363), cooldown-gated updates, reproducible builds. Signed tags (ADR-0085) stay unpractised. |
| **P2** | Description languages and codegen | Small domain languages (leeway, FFFI2 IDL, nanopass SQL, `recordstore`) generate 477,032 Go lines (34.3% of non-test Go), committed, drift-checked, and diffed against release contracts (ADR-0388). |
| **P3** | Shared data model | Durable records use ClickHouse in the leeway facts layout (`boxer.facts`, `persiststate`, `watchbill`, `lading`, agent journal). New record types need no migration; ADR-0387 adds named reads/writes; ADR-0402 allows custom carrier tables. |
| **P4** | Dogfooding and self-measurement | Boxer collects and displays its own telemetry, query runs, audit trails, window costs, coverage, provenance, and ADR status in its own apps (`imztop`, `imzrt`, `trailviewer`, `appcenter`, `chat` Analytics). |
| **P5** | Mechanical sympathy | Columnar structure-of-arrays layouts end to end, pre-allocated scratch buffers, batched draw opcodes, and measured frame budgets. |
| **P6** | Single architect, machine-checked | One maintainer with heavy AI assistance; no third-party PRs and no support channel. Automated checks and ADRs substitute for peer review. |
| **P7** | Tiered interfaces | Classic UI apps (`apps/`, 31 directories), disposable SQL views (`play`, 74 `sqlapplet` files, `mdnotebook`), and a governed agent layer (`apps/chat`, `appops`, grants, ceilings, write-before-act journal). |
| **SC1/2** | Memory-safe pair, external engine | Go 1.27.5 (`CGO_ENABLED=0`) and Rust 1.96 (`1.96.1` pinned); H3 sandboxed in WASM (`wazero`); ClickHouse (`>= 26.8`) out-of-process over HTTP (`fairlead`) and `chlocal` pipes; `ffmpeg` and `rclone` over stdio pipes. |
| **SC3** | Immediate-mode UI over framed FFI | `egui` over FFFI2 with no web DOM stack. One Rust renderer targets desktop, headless mesh, headless CPU rasterizer, gokrazy appliance, SVG export, and WebAssembly browser tabs (ADR-0263, ADR-0278). |
| **ADR** | Decision records and upfront design | 430 ADRs (396 accepted, 5 proposed, 16 superseded, 8 withdrawn, 5 deferred), Diátaxis docs, QOC tables, 10 `doc/migration/` guides, and `boxer adr` traceability. |
| **ENF** | Automated gates and default-deny | 20 `scripts/ci/lint.sh` steps, 22 `codelint` rules (`CS001`–`CS022`: 13 Error, 9 Warn), 16 `doclint` rules, `staticcheck`/`errcheck` ratchets, `contracts.sh`, `loopback.Gate` (`CS018`), `fairlead`, and fail-closed runtime defaults. |
| **TRI** | Trials and measured claims | 10 documented trials (1 `stable`, 9 `draft`; plus `timeseries-loadstudy`), 201 Go benchmarks, 48 fuzzers, 299 headless UI scenes, and 3 formal models (Quint, TLA+, Alloy 6). |
| **TBD** | Trunk-based, workstation-first gates | Direct commits to unprotected `main`. Opt-in/timer local commit-worktree gates (`gate.sh`, `nightly.sh`, `fuzz_weekly.sh`, `release.sh`, ADR-0390). Ten GitHub workflows trigger on `v*` tags, schedules, or dispatch only; no tag since `v0.0.23` (2026-09-13). |
| **RET** | Clean removals, alpha stability | Direct removals without shims outside the `Stable` tier (ADR-0194, ADR-0195, ADR-0202, ADR-0215, ADR-0268, ADR-0293). Stability tiers are accepted in ADR-0389, while [VERSIONING.md](../../VERSIONING.md) stays `draft` and no post-adoption release tag exists. |

### The matrix

`+` facilitating · `○` neutral / balanced · `−` counteracting. Superscripts refer to [Caveats](#caveats).

| ISO 25010 ↓ · practice → | P1 | P2 | P3 | P4 | P5 | P6 | P7 | SC1/2 | SC3 | ADR | ENF | TRI | TBD | RET | Σ |
| --- | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | --- |
| **Functional suitability** | ○ | + | +¹ | + | ○ | ○ | + | ○ | ○ | + | + | + | −² | −³ | 7+ 5○ 2− **+5** |
| **Performance efficiency** | ○ | + | ○⁴ | + | + | ○ | ○ | + | + | ○ | ○ | + | ○ | ○ | 6+ 8○ 0− **+6** |
| **Compatibility** | −⁵ | ○ | +⁶ | ○ | ○ | ○ | + | + | −⁷ | ○ | ○ | + | ○ | − | 4+ 7○ 3− **+1** |
| **Interaction capability** | ○ | −⁸ | −⁸ | + | ○ | − | + | ○ | +⁹ | + | + | + | ○ | − | 6+ 4○ 4− **+2** |
| **Reliability** | + | ○¹⁰ | + | + | ○ | −¹¹ | ○ | + | ○ | ○ | + | + | − | ○ | 6+ 6○ 2− **+4** |
| **Security** | + | ○ | + | + | ○ | ○ | ○¹² | + | + | + | + | ○ | −¹³ | ○ | 7+ 6○ 1− **+6** |
| **Maintainability** | +¹⁴ | + | + | + | −¹⁵ | + | ○ | ○ | ○ | + | + | + | ○ | + | 9+ 4○ 1− **+8** |
| **Flexibility** | + | + | +¹⁶ | ○ | + | ○ | ○ | + | + | ○ | + | + | ○ | ○ | 8+ 6○ 0− **+8** |
| **Safety** | ○ | ○ | ○ | ○ | ○ | ○ | ○ | ○ | ○ | + | + | + | ○ | ○ | 3+ 11○ 0− **+3** |
| **Σ practice (net)** | +3 | +3 | +5 | +6 | +1 | −1 | +3 | +5 | +3 | +5 | +7 | +8 | −3 | −2 | **Σ +43** |

*Safety note:* Boxer is not safety-critical software, so Safety applies by analogy. Cells are graded only where a practice adds concrete fail-safe defaults, hazard warnings, or risk analysis.

### The rationales

Unlisted neutral cells have no direct effect on that characteristic.

#### Functional suitability

| Practice | | Rationale |
| --- | :-: | --- |
| P2 | + | One schema generates every target; goldens, drift gates, `CS022`, and `contracts.sh` (ADR-0388) catch mismatches centrally. |
| P3 | +¹ | Memory, wire, and storage share one schema; trial runs caught silent read bugs and led to one SQL read layer (ADR-0171). |
| P4 | + | Boxer runs on its own metrics and trails first, exposing pipeline defects early. |
| P6 | ○ | Automated verification protects correctness while single-author bandwidth limits feature scope. |
| P7 | + | UI effort matches task complexity across classic apps, SQL applets, sealed notebooks (ADR-0371), and agent operations (ADR-0269). |
| ADR | + | Upfront design and QOC tables evaluate options in writing before code exists. |
| ENF | + | Bit-identical Go/SQL goldens, `widgets/conformance`, `apptest`, stateful-widget checks (ADR-0013), and strict framing (ADR-0142). |
| TRI | + | Cross-engine query oracles and trials verify real output; [image-upload-cost](../trials/image-upload-cost/README.md) caught a CPU-rasterizer redraw bug. |
| TBD | −² | Zero hosted push/PR checks, opt-in local gate, and failing `lint`, `test`, and `formal-pushout` runs on the last tag `v0.0.23` (2026-09-13). |
| RET | −³ | Features are deleted outright (`parquet`, `puffin_egui`, `egui-snarl`, retired CLI commands), trading breadth for a cleaner API. |

#### Performance efficiency

| Practice | | Rationale |
| --- | :-: | --- |
| P2 | + | Codegen removes runtime reflection overhead and adds per-call-site buffer reuse (ADR-0049). |
| P3 | ○⁴ | Measured balance: 10M read parity against schema-matched native JSON and deployment views, offset by an unpinned ~2× `lading` write cost (fn 4). |
| P4 | + | Opt-in continuous profiling, slow-frame alerts, and per-window cost notices (ADR-0351). |
| P5 | + | Columnar layouts, buffer reuse, batched draw opcodes, and frame budgets keep resource use low by default. |
| SC1/2 | + | ClickHouse runs heavy queries; Go/Rust run natively; warm `chlocal` workers cut start time (7.8 ms p50 vs 41.3 ms cold, ADR-0028). |
| SC3 | + | Measured budgets across GPU, CPU rasterizer, and WebGL 2 mesh streaming; reactive cadence cut idle CPU from 96.8% to 0.1%; tab WASM pays 3.6–4.4× native with < 1 ms deferred bridge cost. |
| TRI | + | Performance relies on 10 trials, 201 Go benchmarks (`benchstat`), and a memory-bounded ANTLR DFA cache (ADR-0084). |

#### Compatibility

| Practice | | Rationale |
| --- | :-: | --- |
| P1 | −⁵ | Trades ecosystem compatibility and idiomatic Go for ownership; Arrow IPC, SQL, CBOR, and CycloneDX stay for interchange. |
| P2 | ○ | Custom description languages emit standard SQL DDL, Arrow, and CBOR; ADR-0387 by-name reads/writes tolerate additive schema changes. |
| P3 | +⁶ | All 14 JSONBench queries reproduced on DuckDB (1.9×) and DataFusion (2.7×) on the canonical JSON mapping, with four documented gaps. |
| P7 | + | Typed `appops` catalogs, `agentschema` views, offline `mdnotebook` files, and token-scoped `expose_dataset` (ADR-0407) expose structured interfaces. |
| SC1/2 | + | ClickHouse runs out-of-process over HTTP, SQL, and Arrow IPC; `rclone` uses stdio SFTP pipes with no open port. |
| SC3 | −⁷ | Outside the web DOM by design: browsers receive video/meshes or run WASM on a WebGL 2 canvas, so DOM embedding is out of scope. |
| TRI | + | Cross-engine and cross-browser behaviour is tested in [leeway-second-substrate](../trials/leeway-second-substrate/README.md), [keelson-wasm-frame-cost](../trials/keelson-wasm-frame-cost/README.md), and [audio-lane-playout](../trials/audio-lane-playout/README.md). |
| RET | − | Alpha API with frequent breaks (10 guides in `doc/migration/`); ADR-0389 tiers are accepted, while [VERSIONING.md](../../VERSIONING.md) stays `draft` and no post-adoption tag exists. |

#### Interaction capability

| Practice | | Rationale |
| --- | :-: | --- |
| P2 | −⁸ | Every description language is custom to boxer; prior experience elsewhere does not transfer. |
| P3 | −⁸ | Newcomers must learn leeway concepts (backbone, payload, sections, memberships) before seeing value. |
| P4 | + | Runtime state is visible inside the app via `keelson('…')` tables, `appcenter` Running view, `chat` Analytics, `trailviewer`, and `configview`. |
| P6 | − | No support channel, no external PRs, and no community roadmap input. |
| P7 | + | Tiered UI policy, non-modal host attention queue (ADR-0323, ADR-0324, ADR-0431), shared decision cards (ADR-0404), and hover-inspected `boxer:` links (ADR-0409). |
| SC3 | +⁹ | Enforced design system: OKLCh tokens, Okabe-Ito colour-blind-safe palettes, `glyph-coverage`, font checksums, and AccessKit trees. |
| ADR | + | Diátaxis layout, `doclint`, generated `doc/env-vars.md` and [doc/SURFACE.md](../SURFACE.md), and migration guides keep docs organized. |
| ENF | + | `designlint`, `glyph-coverage`, `widgets/conformance`, and startup manifest checks (ADR-0396) enforce UI consistency mechanically. |
| TRI | + | Operability and self-descriptiveness are tracked in trials; 299 headless `.scene.md` traces verify accessibility trees. |
| RET | − | Frequent alpha API breaks; [VERSIONING.md](../../VERSIONING.md) guarantees begin only at the first release tag cut after adopting ADR-0389. |

#### Reliability

| Practice | | Rationale |
| --- | :-: | --- |
| P1 | + | Zero hosted-service dependencies; cooldown-gated local updates (ADR-0362) and atomic `egui` upgrades reduce upstream breakage. |
| P2 | ○¹⁰ | One generator bug hits every generated target at once, balanced by central fixes, drift gates, `CS022`, and ADR-0387 checks. |
| P3 | + | Append-only facts, explicit completion barriers (`lading` root row, write-before-act journal ADR-0308), boot-time trail retry (ADR-0408), and ADR-0387 named reads/writes. |
| P4 | + | Core defects show up on boxer's own screens first; `trail_status`, `schema_tables`, and `app_problems` (ADR-0413) report degraded state live. |
| P6 | −¹¹ | Bus factor of one limits maintenance continuity; ADRs and checks lower the risk without removing it. |
| SC1/2 | + | Memory-safe Go and Rust prevent memory-corruption crashes; ClickHouse runs out-of-process and `chversion.Floor` refuses versions `< 26.8`. |
| SC3 | ○ | One renderer prevents host divergence, while a mid-`Frame` panic (e.g. ID-stack mismatch, ADR-0321) still terminates the host process (ADR-0386 §SD2). |
| ENF | + | Fail-closed defaults: missing terminal frames (ADR-0142), `ph` panic boundaries (ADR-0386), `registration.Fail` (ADR-0396), `CS018`, and `staticcheck`/`errcheck` ratchets. |
| TRI | + | Throwaway pinned ClickHouse integration lane (`--strict-skips`), weekly local fuzzing across 48 targets, and Quint/TLA+ crash-recovery and cache-liveness models. |
| TBD | − | Zero hosted push/PR checks, opt-in local gate, no `last-green` branch on origin, red `test.yaml` on `v0.0.21`–`v0.0.23`, `staticcheck` skips `componentview`, `nilaway` disabled. |

#### Security

| Practice | | Rationale |
| --- | :-: | --- |
| P1 | + | Small auditable dependency boundary: CycloneDX license gate, `extbin` (`CS012`), `rust-dep-sources` (ADR-0363), OSV advisory scans, airgapped builds. Tag signing stays unpractised. |
| P3 | + | Append-only audit trail with hash chains, anchored heads, per-entry vaulted bodies for cryptographic erasure (ADR-0314, ADR-0320, ADR-0327), and `trailviewer` checks (ADR-0350). |
| P4 | + | Audit verification runs inside boxer (`trailviewer`, `keelson('listeners')`, `keelson('trail_status')`), and git `Co-Authored-By` trailers track provenance. |
| P5 | ○ | Small, localized `unsafe` code at FFI/WASM/OS boundaries: 11 hand-written non-test Go files and 109 `unsafe` constructs across 6 non-vendor Rust files (82 in `rust/h3bridge/src/lib.rs`). |
| P6 | ○ | Provenance trailers and ad-hoc adversarial reviews are offset by having no second reviewer; `packageprops.Review` markers (ADR-0131) are unbuilt. |
| P7 | ○¹² | Untrusted LLM operator increases exposure, balanced by threat model (ADR-0307), TLP/integrity labels, exit gates, `fairlead` SQL checks, `JournalProof`, and ADR-0438 capability hardening. |
| SC1/2 | + | Memory-safe Go/Rust core, WASM-sandboxed H3, out-of-process ClickHouse, and credential-free stdio `rclone` pipes. |
| SC3 | + | No DOM/JS injection path from app content; browsers receive pixels or meshes, and tab mode runs client-side with an optional same-origin `/ch/` proxy. |
| ADR | + | Security limits are stated candidly: ADR-0307 threat model, ADR-0087 non-isolation, unbuilt ADR-0082 auth/TLS, and self-audited capability fixes in ADR-0438. |
| ENF | + | `capslock`, `extbin` (`CS012`), `loopback.Gate` (`CS018`), Rust `wscarrier.rs` bind/origin checks, `fairlead` + `taskread.Pass`, `JournalProof`, `CS014` clipboard broker, AEAD `O_TMPFILE` datasets, and `boxer_unattended` tag gating. |
| TRI | ○ | Quint and Alloy 6 capability models (`verification/formal/keelson/capabilities`, ADR-0438) and 48 fuzzers exist, though capability models are outside hosted CI and fuzz coverage is incomplete. |
| TBD | −¹³ | Unprotected `main`, no second reviewer, 23 unsigned tags, and no hosted `vuln.yaml`/`licenses.yaml` run since `v0.0.23` (2026-09-13); only weekly CodeQL and Scorecard run continuously. |

#### Maintainability

| Practice | | Rationale |
| --- | :-: | --- |
| P1 | +¹⁴ | Critical code is in-tree and auditable from source, at the cost of maintaining 1.91M Go lines and 58.7k Rust lines alone. |
| P2 | + | Developers edit compact descriptions and regenerate 477,032 Go lines; `contracts.sh` flags unintended schema or wire changes. |
| P3 | + | Adding a durable record kind takes a struct and vocabulary entries without a migration; ADR-0402 supports custom carrier tables via `CS021`. |
| P4 | + | Code volume, coverage, provenance, ADR status, and `packageprops` tables are queryable data (`packageprops.Review` excluded as unbuilt). |
| P5 | −¹⁵ | Columnar layouts, pre-allocation, and scratch buffers make routine Go edits heavier than idiomatic structs. |
| P6 | + | 430 ADRs and automated linters preserve intent in place of tribal knowledge (without built ADR-0131 review markers). |
| SC3 | ○ | Custom Rust/Go UI stack adds maintenance burden, balanced by IDL codegen, `widgets/conformance`, `imzero2 drive`, 299 `.scene.md` tests, and frame-hash captures. |
| ADR | + | 430 append-only ADRs (396 accepted, only 5 proposed), clear supersession/withdrawal states, `boxer adr` traceability, and 10 `doc/migration/` guides. |
| ENF | + | 22 `codelint` rules, 16 `doclint` rules, `staticcheck`/`errcheck` ratchets, `contracts.sh`, `packageprops` stability checks, and drift gates prevent convention decay. |
| TRI | + | Quantitative claims must be dated or live, frozen numbers are never overwritten, and trial §0 sections bind every figure to its test conditions. |
| TBD | ○ | Small, typed, single-concern commits help diagnosis, offset by the lack of a merge gate on `main`. |
| RET | + | Full removals clear dead compatibility code and record the reason in an ADR and `doc/migration/`. |

#### Flexibility

| Practice | | Rationale |
| --- | :-: | --- |
| P1 | + | Offline builds (`GOPROXY=off`, `GOTOOLCHAIN=local`), static Go binaries, reproducible build checks, and small gokrazy images (109–119 MB base; 380 MB with `clickhouse-local`). |
| P2 | + | One IDL emits Go, Rust (desktop, headless, browser WASM), and docs; `recordstore` generates both facts-bound and store-owned tables. |
| P3 | +¹⁶ | Flexible schema model with ADR-0402 carrier tables, ADR-0387 checks, and leeway read portability, bounded by an unchecked single-server ClickHouse requirement for CAS (ADR-0319). |
| P5 | + | Columnar layouts scale cleanly in ClickHouse (1M→10M JSONBench storage ratio improved from 1.44× to 0.886×) and across 5k–20k particle and 4–64 MiB texture trials. |
| SC1/2 | + | Static Go, dual Go `wasip1` + Rust `wasm32` browser targets, and verified leeway read portability; tempered by dynamic glibc on native Rust hosts (musl-static ADR-0206 M4 unverified) and single-server CAS. |
| SC3 | + | One Go app source runs unchanged across six deployment modes: desktop, headless mesh, headless CPU, appliance mesh, appliance video, and browser-tab WASM. |
| ENF | + | `packageprops` WASM and `Stability` checks, `tab_build` compilation gate, `repro_build_parity`, and `chversion.Floor` enforce portability mechanically. |
| TRI | + | Portability and cross-host costs are measured in [leeway-second-substrate](../trials/leeway-second-substrate/README.md), [facts-read-through-a-view](../trials/facts-read-through-a-view/README.md), and [keelson-wasm-frame-cost](../trials/keelson-wasm-frame-cost/README.md). |

#### Safety

| Practice | | Rationale |
| --- | :-: | --- |
| ADR | + | Every premise documents its failure modes, ADR-0307 lists agent adversaries, withdrawn ADRs record dead ends, and unbuilt security is labelled clearly. |
| ENF | + | Fail-closed defaults (binds, `taskread.Pass`, `BOXER_TRAIL_REQUIRED`, `boxer_unattended` build tag) and hazard notes on 768 registered env vars. |
| TRI | + | ISO-25010 severity-classified findings and three formal suites that test deliberately unsafe models to confirm violations are caught. |

### Caveats

1. **Functional suitability × P3.** [jsonbench-on-facts](../trials/jsonbench-on-facts/README.md) (10M tier; 100M descoped) exposed two silent read bugs in leeway's old read path. The grade is `+` because the trial caught them and led to one SQL read layer (ADR-0171), while showing the bug class is real.
2. **Functional suitability × TBD.** All 10 GitHub Actions workflows run on `v*` tags, weekly schedules, or manual dispatch only. Local commit-worktree gates (`gate.sh`, `nightly.sh`, `release.sh`, ADR-0390) improve workstation checks, though `gate.sh` is opt-in, `nightly.sh` depends on a local timer, and `last-green` is absent from GitHub. No tag has been cut since `v0.0.23` (2026-09-13), where `lint.yaml`, `test.yaml`, and `formal-pushout.yaml` failed (`test.yaml` also failed on `v0.0.21` and `v0.0.22`; `watermark.yaml` has zero runs).
3. **Functional suitability × RET.** ADR-0195 deletes `showPuffinProfiler` and `puffin_egui`; ADR-0202 removes Arrow Parquet writing; ADR-0194 removes `egui-snarl`; `doc/migration/2026-12-removed-commands.md` deletes retired CLI commands.
4. **Performance efficiency × P3.** Balanced across three trials (each cited with both compared arms):
   - [jsonbench-on-facts](../trials/jsonbench-on-facts/README.md) (§0, `stable`, 10M tier, five backbone paths `MATERIALIZED`, one host, one run per arm): vs native `JSON` declaring the same five typed paths with no index (arm A0), facts runs at **0.72–1.09×** latency, 0.99–1.15× peak memory, and 0.958× storage; vs that reference plus a clustered index on those five columns (arm A), 1.03–1.38× slower. The trial rejects quoting its old open-coded read path (arm B, 5–16× slower) as the data model's cost.
   - [facts-read-through-a-view](../trials/facts-read-through-a-view/README.md) (§0, `draft`, 2.0M facts, ClickHouse 26.9, one host, five runs): a one-hour log read through a deployment view over a table partitioned by month and ordered by `(tenant, ts)` reads 12,012 rows vs 16,370 on `boxer.facts` directly; computing `ts` from an `Int64` reads 172,990 rows (one month), and omitting `ts` from the key reads 2,006,481 rows (the whole tenant). Reads by row ID alone scan all 2.0M rows because `ORDER BY ts` leads (ADR-0397).
   - [fs-snapshot-store-m0](../trials/fs-snapshot-store-m0/README.md) (`draft`, one host): inserts of 1 MiB blocks run ~2× slower than a custom table (unpinned: 1.3×–5.4× across six repeats), while 184 unused side columns compress to 39 KiB beside 7.7 MiB of block data.
5. **Compatibility × P1.** [why-boxer.md](./why-boxer.md) explicitly trades ecosystem compatibility and idiomatic Go (`eb`/`eh` errors, house bus, columnar structs) for a codebase a small team can audit end to end. Arrow IPC, SQL, CBOR, and CycloneDX remain for interchange.
6. **Compatibility × P3.** [leeway-second-substrate](../trials/leeway-second-substrate/README.md) (§0, `draft`, 10M JSONBench rows, hot runs, arity 1, one host): all 14 queries matched the ClickHouse oracle within a 2–3× band (1.24 s on ClickHouse native vs 3.31 s as Parquet on DataFusion, 2.7× on five path-named queries; 1.50 s on ClickHouse vs 2.92 s as Parquet on DuckDB, 1.9× on six data-path queries), with four measured gaps (`BLOB`-typed bytes lanes break two queries on leeway's writer output; encoding aspects do not cross Parquet). The trial covers leeway's canonical JSON read path only, excluding `boxer.facts`, writes, and runtime coordination.
7. **Compatibility × SC3.** Both the WebSocket carrier (ADR-0024, ADR-0128) and browser-tab WASM mode (ADR-0263, ADR-0278) draw to a WebGL 2 canvas or video element, never the DOM. Embedding boxer widgets in DOM web apps is out of scope.
8. **Interaction capability × P2/P3.** [why-boxer.md](./why-boxer.md) states both onboarding costs directly: repo-specific description languages and leeway's vocabulary must be learned before their benefits pay off.
9. **Interaction capability × SC3.** Colour-blind-safe palettes, glyph checks, and AccessKit trees aid inclusivity, while forgoing native web assistive-technology tooling that AccessKit only partially replaces.
10. **Reliability × P2.** One code-generator bug hits every generated file at once. Central fixes, `gotest.sh --check-drift`, `idl-check`, `CS022`, and ADR-0387 checks offset that risk.
11. **Reliability × P6.** Bus factor of one is a stated failure mode in [why-boxer.md](./why-boxer.md). ADRs and tests ease hand-off without removing single-author continuity risk. This grades maintenance continuity, separate from runtime uptime.
12. **Security × P7.** The agent layer places an untrusted LLM inside the user's cell, guarded by a threat model (ADR-0307), TLP/integrity labels (ADR-0311), exit gates (ADR-0312, ADR-0317), tamper-evident journal and `JournalProof` (ADR-0314, ADR-0357), `fairlead` + `taskread.Pass` (ADR-0367, ADR-0403), and the `boxer_unattended` build tag (ADR-0298). Four limits keep this cell neutral at `75ebf6881`:
    - The 2026-12-24 capability audit (ADR-0438, now accepted) found and fixed composition bugs in earlier checks (non-monotonic root moderator clamps, taint ignored by unattended approvals and `cell.Decide`, non-atomic revocation, weak pattern validation, missing sender checks), though its Quint/Alloy formal suite (`verification/formal/keelson/capabilities`) stays outside hosted CI.
    - Single-harness enforcement (ADR-0318) is a review rule with no automated check.
    - `taskread.Pass` relies on apps attaching task identity, so strict SQL isolation still needs a separate ClickHouse user ([agentic-layer.md](./agentic-layer.md)).
    - Compiling in `boxer_unattended` automates approvals within preset bounds.
13. **Security × TBD.** Direct pushes to unprotected `main` (`protected=false`) with no second reviewer concentrate write access in one workstation and credential. Mitigations are mostly detective (`Co-Authored-By` trailers, weekly CodeQL and Scorecard). All 23 tags are unsigned, and hosted `vuln.yaml`/`licenses.yaml` have not run since `v0.0.23` (2026-09-13).
14. **Maintainability × P1.** In-tree ownership aids auditing and modification while placing maintenance of 1.91M Go lines and 58.7k Rust lines on one team.
15. **Maintainability × P5.** [CODINGSTANDARDS.md](../../CODINGSTANDARDS.md) notes that columnar layouts and scratch buffers make routine edits heavier than idiomatic Go. Uniform rules and `codelint` offset part of that friction.
16. **Flexibility × P3.** The schema model adapts well (no migrations for new fact kinds, ADR-0402 carrier tables, ADR-0387 checks, DuckDB/DataFusion read trials). However, `watchbill` job claims (ADR-0223) and `idlease` allocations (ADR-0319) require a **single, non-replicated ClickHouse server** for compare-and-set linearizability, with no runtime check against a replicated cluster ([ARCHITECTURE.md §3.1](../ARCHITECTURE.md#31-two-engines-no-shared-state)). That limits horizontal scaling and engine replacement for the runtime layer.

## b. Conclusions

Between August and December 2026, boxer doubled its ADR count (199 → 430) and Go tests (8,808 → 16,715) while adding browser-tab WASM execution, the agent control plane, `fairlead`, `watchbill`, `mdnotebook`, contract snapshots, and stability tiers. Every grade in the matrix holds (`Σ +43`), with clearer evidence on both strengths and open risks.

- **Maintainability (`+8`, 9 facilitations):** Still boxer's strongest area, driven by 430 ADRs (396 accepted, only 5 proposed after a 31-record review sweep), `boxer adr` traceability, 16 `doclint` rules, 22 `codelint` rules, and a drop in untested Go packages from 18.3% (November 2026) to 14.8% (126/850; 63 with ≥100 hand-written lines). One earlier claim was retracted: `packageprops.Review` markers (ADR-0131) remain unbuilt.
- **Flexibility (`+8`, 0 counteractions):** Ties Maintainability at the top. Browser-tab WASM (Go `wasip1` + Rust `wasm32` in one Web Worker painting WebGL 2) brings single-source apps to six deployment modes. Three limits bound it: native Rust hosts still link glibc dynamically (`ADR-0206` M4 musl-static unverified; 7 glibc files in appliance images), browser tabs download a multi-dozen-MB WASM bundle, and `watchbill`/`idlease` assume one non-replicated ClickHouse server with no runtime guard (fn 16).
- **Security (`+6`, 1 counteraction):** Runtime controls tightened through [`public/net/loopback`](../../public/net/loopback) (`CS018`), Rust `wscarrier.rs` bind/origin checks, [`public/db/fairlead`](../../public/db/fairlead) + `taskread.Pass`, hash-chained tamper-evident journals with vaulted erasure, and accepted ADR-0438 capability hardening (though its Quint/Alloy formal suite stays outside hosted CI, fn 12). Unbuilt carrier auth/TLS (ADR-0082), 23 unsigned tags, and unprotected `main` remain open.
- **Performance efficiency (`+6`, 0 counteractions):** Ten documented trials (up from three) now measure both storage and UI costs. On storage, `jsonbench-on-facts` (`stable`) shows 10M read parity and `facts-read-through-a-view` confirms key-pruning parity on `(tenant, ts)` views, beside an unpinned ~2× `lading` write cost (fn 4). Five UI trials verified concrete speedups: batched `paintSegments` cut Go flow-particle time from 42–47 ms to 3.6–5.0 ms at 5,000 particles (`flow-particles-frame-cost`), pre-projected map geometry cut Go `fill` from 9.1 to 2.2 ms (`portolan-land-frame-cost`), block pixel reads cut client upload sampling from 48–61% to 4–7% (`image-upload-cost`), `map-tile-addressing` benchmarked 1024-px tiles vs bbox queries, and `keelson-wasm-frame-cost` measured tab Go WASM at 3.6–4.4× native with < 1 ms deferred bridge cost. Nine of ten trials remain unreviewed `draft` runs on one or two hosts.
- **Reliability and correctness (`+4`, `+5`):** Fail-fast runtime checks improved (`ph` panic boundaries, `registration.Fail`, `chversion.Floor`, ADR-0387 named-column checks, ADR-0408 trail retries, and `staticcheck`/`errcheck` ratchets). Process enforcement (`TBD`) stays the primary weak spot: local commit-worktree scripts are opt-in or timer-bound, GitHub runs zero push/PR checks, `last-green` is absent from origin, `lint`, `test`, and `formal-pushout` failed on the last tag `v0.0.23` (2026-09-13), `staticcheck` skips `componentview` (Go 1.27 bug), and `nilaway` stays disabled.
- **Compatibility (`+1`) and Interaction capability (`+2`):** Intentional trade-offs remain at the bottom. Ownership replaces standard Go idioms and web DOM tooling, and newcomers face custom languages and leeway vocabulary upfront. ADR-0389 is now accepted and [doc/SURFACE.md](../SURFACE.md) classifies 794 declared packages (78 `Stable`, 319 `Experimental`, ~90% outside `Stable`), while the host attention queue improves operability; [VERSIONING.md](../../VERSIONING.md) stays `draft` and API guarantees begin only at the first post-adoption release tag.
- **Safety (`+3`, 11 neutrals):** Applies by analogy through explicit failure modes, ADR-0307 threat models, hazard notes on 768 env vars, opt-in `boxer_unattended`, and three formal suites testing deliberately unsafe models.

### Overall takeaways

1. **Automated checks over prose rules:** 22 `codelint` rules, 20 `lint.sh` steps, ratchet baselines, `contracts.sh`, `fairlead`, and `loopback.Gate` enforce conventions mechanically.
2. **Measured claims over assertions:** 10 trials, 201 benchmarks, 299 headless scenes, and 3 formal suites test claims directly, even where nine trials remain unreviewed drafts.
3. **Candid disclosure alongside a trunk-enforcement gap:** Almost every weakness here was first documented by the repo itself. Unprotected `main`, zero push CI, unsigned tags, untagged stability guarantees, and three months without a green release-tag CI run remain the top findings an external auditor would raise.

## c. ISO 25010:2023 criteria

Working summary of the nine ISO/IEC 25010:2023 characteristics (paraphrased, distinct from the normative standard).

| Characteristic | Sub-characteristics | Working meaning |
| --- | --- | --- |
| **Functional suitability** | Completeness, correctness, appropriateness | Covers user tasks, gives accurate results, and avoids unnecessary detours. |
| **Performance efficiency** | Time behaviour, resource utilization, capacity | Speed, resource use, and limits meet requirements and degrade predictably. |
| **Compatibility** | Co-existence, interoperability | Shares environments cleanly and exchanges usable data with other systems. |
| **Interaction capability** *(2011: Usability)* | Appropriateness recognizability, learnability, operability, user error protection, engagement, inclusivity, user assistance, self-descriptiveness | Users can judge fit, learn the tool, operate it safely, get help, see system state, and use it across diverse needs. |
| **Reliability** | Faultlessness *(2011: Maturity)*, availability, fault tolerance, recoverability | Runs with few faults, stays available, contains failures visibly, and recovers state cleanly. |
| **Security** | Confidentiality, integrity, non-repudiation, accountability, authenticity, resistance *(new in 2023)* | Protects data, resists tampering, traces actions, proves identity, and withstands attack or exhaustion. |
| **Maintainability** | Modularity, reusability, analysability, modifiability, testability | Maintainers can isolate impact, reuse parts, diagnose defects, change code safely, and verify results. |
| **Flexibility** *(2011: Portability)* | Adaptability, scalability, installability, replaceability | Adapts to new environments, scales with workload, installs cleanly, and replaces or swaps components. |
| **Safety** *(new in 2023)* | Operational constraint, risk identification, fail safe, hazard warning, safe integration | Identifies risk, stays within safe bounds, warns operators, and reverts to a safe state on failure (applied by analogy). |

> **Method and scope:** ISO 25010 evaluates *product* quality; most boxer premises are *architecture and process* choices, so grades judge directional influence on product quality at `75ebf6881` (2026-12-26). Trial figures are quoted with their §0 conditions and compared arms. Historical rows in [Assessments](#assessments) keep their frozen figures.

## d. Marginals and top five strengths

### Characteristic marginals (row sums)

Counting `+` as `+1`, `○` as `0`, and `−` as `−1`. Net totals weight all practices equally and ignore magnitude, so read them as a coarse profile.

| Rank | Characteristic | Facilitating | Neutral | Counteracting | Net |
| --- | --- | --- | --- | --- | --- |
| 1 | Maintainability | 9 | 4 | 1 | +8 |
| 1 | Flexibility | 8 | 6 | 0 | +8 |
| 3 | Security | 7 | 6 | 1 | +6 |
| 3 | Performance efficiency | 6 | 8 | 0 | +6 |
| 5 | Functional suitability | 7 | 5 | 2 | +5 |
| 6 | Reliability | 6 | 6 | 2 | +4 |
| 7 | Safety | 3 | 11 | 0 | +3 |
| 8 | Interaction capability | 6 | 4 | 4 | +2 |
| 9 | Compatibility | 4 | 7 | 3 | +1 |

Maintainability and Flexibility tie at `+8` (Maintainability leads with 9 facilitations), followed by Security and Performance efficiency at `+6`. Three rows have zero counteractions, while the two intentional trade-offs rank lowest: Interaction capability (`+2`, 4 counteractions) and Compatibility (`+1`).

### Practice marginals (column sums)

| Rank | Practice | Facilitating | Neutral | Counteracting | Net |
| --- | --- | --- | --- | --- | --- |
| 1 | **TRI** · trials and measured claims | 8 | 1 | 0 | +8 |
| 2 | **ENF** · automated gates and default-deny | 7 | 2 | 0 | +7 |
| 3 | **P4** · dogfooding and self-measurement | 6 | 3 | 0 | +6 |
| 4 | **SC1/2** · memory-safe pair, external engine | 5 | 4 | 0 | +5 |
| 4 | **ADR** · decision records and upfront design | 5 | 4 | 0 | +5 |
| 4 | **P3** · shared data model | 6 | 2 | 1 | +5 |
| 7 | **P1** · dependency sovereignty | 4 | 4 | 1 | +3 |
| 7 | **P2** · description languages and codegen | 4 | 4 | 1 | +3 |
| 7 | **SC3** · immediate-mode UI over framed FFI | 4 | 4 | 1 | +3 |
| 7 | **P7** · tiered interfaces | 3 | 6 | 0 | +3 |
| 11 | **P5** · mechanical sympathy | 2 | 6 | 1 | +1 |
| 12 | **P6** · single architect, machine-checked | 1 | 6 | 2 | −1 |
| 13 | **RET** · clean removals, alpha stability | 1 | 5 | 3 | −2 |
| 14 | **TBD** · trunk-based, workstation-first gates | 0 | 6 | 3 | −3 |

Every architectural commitment nets positive, led by measurement (`TRI`), automated enforcement (`ENF`), and dogfooding (`P4`). The three net-negative columns are pure process and lifecycle choices: workstation-first / release-tag CI (`TBD`, `−3`), alpha removals (`RET`, `−2`), and single-author organization (`P6`, `−1`).

### Top five quality strengths

Ranked by converging practices, live automated enforcement, and verified evidence in the codebase.

1. **Analysability (Maintainability)** *(6 converging practices, enforced, measured)*: 430 ADRs (396 accepted, only 5 proposed), `boxer adr` traceability, `doclint`, introspection tables, `trailviewer`, provenance trailers, dated trial rules, and in-tree dependencies make impact analysis clear. Caveat: `packageprops.Review` markers (ADR-0131) remain unbuilt.
2. **Testability (Maintainability)** *(6 converging practices, enforced, measured)*: 16,715 Go tests, 201 benchmarks, 48 fuzzers, 454 Rust tests, and 299 headless `.scene.md` traces pair with bit-identical Go/SQL goldens, reproducible parity checks, `widgets/conformance`, `apptest`, `contracts.sh`, and a throwaway ClickHouse integration lane (`--strict-skips`). Untested Go packages fell from 18.3% (November 2026) to 14.8% (126/850).
3. **Fault tolerance (Reliability)** *(4 converging practices, enforced in live code)*: Moved ahead of supply-chain integrity at `75ebf6881` because every control runs in production: strict query framing (ADR-0142), `fairlead` + `taskread.Pass`, `loopback.Gate` (`CS018`), `wscarrier.rs` bind/origin gates, `JournalProof`, `BOXER_TRAIL_REQUIRED` retry, `ph` non-`Frame` panic guards (ADR-0386), `registration.Fail` (ADR-0396), `chversion.Floor`, and ADR-0387 named-column checks.
4. **Supply-chain integrity and authenticity (Security)** *(4 converging practices, mostly enforced)*: CycloneDX license gate, `extbin` (`CS012`, 21 programs), `rust-dep-sources` (ADR-0363), SHA-256 font checks, reproducible `h3.wasm` and host builds, OSV advisory scans, cooldown-gated updates, and airgapped bundles. Ranked fourth because SSH-signed tags (ADR-0085 SD8) stay unpractised across all 23 tags and hosted `vuln.yaml`/`licenses.yaml` have not run since `v0.0.23` (2026-09-13).
5. **Installability (Flexibility)** *(4 converging practices, measured)*: Airgapped builds, static Go binaries, reproducible build checks, empty `./tags`, small gokrazy images (109–119 MB base; 380 MB with `clickhouse-local`), and zero-install browser-tab WASM bundles. Caveats: native Rust hosts link glibc dynamically (7 glibc files in appliance images; musl-static M4 unverified), and browser tabs download a multi-dozen-MB WASM bundle.

**Near misses and weak spots:** Accountability and tamper-evidence, Adaptability, Self-descriptiveness, and Resource utilization rank just behind the top five. Learnability and ecosystem compatibility rank lowest, matching boxer's stated trade-offs.

## Further reading

- [why-boxer.md](./why-boxer.md): the seven premises, costs, and failure modes.
- [positioning-statement.md](./positioning-statement.md): summary for prospective adopters.
- [agentic-layer.md](./agentic-layer.md): chat coordinator, grants, journal, labels, exits, and SQL bounds.
- [iso25010-temperament.md](./iso25010-temperament.md): figure-free companion written to outlive dated measurements.
- [ENGINEERING_PRACTICES.md](../ENGINEERING_PRACTICES.md): local gates, GitHub workflows, static analysis, and known absences.
- [doc/trials/README.md](../trials/README.md): measurement protocol and §0 citation rules.
