---
type: adr
status: accepted
date: 2026-12-18
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-31
---

# ADR-0439: `public/analytics` orthogonality, concurrency boundaries, and semantic hardening

## Context

An audit across all packages under `public/analytics` identified several
structural and semantic issues that could not be fixed without coordinated API
or package-layout changes:

1. **Cross-cutting truncation coupling.** `public/analytics/explain` and
   `public/analytics/graph/knn` imported `public/analytics/graph/algo` solely
   for `algo.Truncation` and `algo.LimitE`, pulling graph algorithm dependencies
   into tabular explanation code.
2. **Mutable shared spatial index.** `rutter.Index` held per-query stamp and
   generation fields inside the index itself, creating a data race whenever
   concurrent callers snapped against a shared road network, unlike `Dijkstra`
   and `CCHQuery` which already separate immutable structure from caller-owned
   query scratch.
3. **Inconsistent streaming push contracts.** `damp.Detector.Push` accepted
   arbitrary `float64` values without returning an error, letting `NaN`/`±Inf`
   corrupt detector state, whereas `changepoint`'s streaming detectors
   (`Bocpd.Push`, `Cusum.Push`) return `(Reading, error)` and refuse non-finite
   samples atomically.
4. **Unused method on a stable interface.** `letterval.QuantileOracle`
   (`StabilityStable`) required `CDF(float64) float64` even though `letterval`
   only ever calls `Quantile` and `Count`.
5. **Unbounded exact band construction over lossy sketches.**
   `public/analytics/stats/ecdfbands/digest` had zero non-test callers,
   duplicated grid logic in `widgets/ecdfdigest`, and passed `t-digest`
   approximations into exact i.i.d. ECDF confidence bands without an explicit
   large-$n$ guard or sketch-bias boundary.
6. **Heuristic convergence detection.** `stats.ConvergenceDetector` embedded
   `*StreamStats` (exposing raw mutation that bypassed its window ring) and
   decided convergence from a fixed-window spread heuristic that falsely
   triggers on slow drift or constant prefixes while mutating state inside
   `IsConverged()`.
7. **Coupled, logging, non-idiomatic compression and stylometry APIs.**
   `similarity/compression` silently mixed an exact concatenation path with an
   inconsistent raw-dictionary zstd approximation (`useZstdDictOptimization`),
   emitted `zerolog` info logs on construction, lacked `Close()`, and leaked
   errors or unnormalized byte lengths in `stylometry`.
8. **Misplaced trial harness.** `public/analytics/timeseries/loadstudy` is a
   repeatable ClickHouse evaluation harness rather than a library package, and
   therefore belongs under `doc/trials/`.

## Decision

### SD1 — Extract `public/analytics/limit`

`Truncation` and `LimitE` move to a standalone zero-dependency package
`public/analytics/limit`. `graph/algo`, `graph/knn`, and `explain` (including
`FindSubgroup`) embed or return `limit.Truncation`, removing `explain`'s
dependency on `graph/algo`.

### SD2 — Caller-owned `rutter.SnapQuery`

`rutter.Index` becomes strictly immutable after `NewIndex` and safe for
concurrent readers. Per-query deduplication scratch moves to caller-owned
`rutter.SnapQuery` (`NewSnapQuery(idx)`), which owns `Nearest`,
`NearestWhere`, and `Candidates`, matching the pattern of `Dijkstra` and
`CCHQuery`.

### SD3 — Streaming `damp.Detector.Push` error return and shared primitives

`damp.Detector.Push(v float64)` returns `(Reading, bool, error)` and rejects
non-finite samples without mutating detector state, matching `changepoint`.
Shared z-normalized window statistics and distance helpers are factored out of
`matrixprofile` so `damp` does not duplicate them.

### SD4 — `letterval.QuantileOracleI` with deprecated compatibility shim

Because `letterval` is `StabilityStable`, we add `QuantileOracleI` carrying
only `Quantile(q float64) float64` and `Count() int64`. Legacy
`QuantileOracle` embeds `QuantileOracleI` plus `CDF(float64) float64` and is
marked `// Deprecated:` per `VERSIONING.md`. `Levels` accepts `QuantileOracleI`
and in-tree consumers migrate to it.

### SD5 — Retire `stats/ecdfbands/digest`, upgrade `widgets/ecdfdigest`, bound exact $n$

`public/analytics/stats/ecdfbands/digest` is removed.
`public/thestack/imzero2/egui2/widgets/ecdfdigest` gains a quantile-spaced grid
builder (`BuildDigestQuantileGrid`) with explicit sketch-bias caveats.
`ecdfbands.BandsForGrid` enforces an explicit exact-$n$ ceiling and directs
large-sample or streaming callers to `DkwBandForGrid`.

### SD6 — $M_4$-based variance CI in `stats.ConvergenceDetector`

`stats.ConvergenceDetector` unembeds `*StreamStats` (exposing read-only
`Stats()`), replaces its sliding-window spread heuristic with a relative
standard error check on the sample variance derived from `StreamStats`'s fourth
central moment $M_4$
($\widehat{\text{Var}}(s^2) = \frac{1}{n}(\hat{\mu}_4 - \frac{n-3}{n-1}s^4)$),
requires a positive tolerance and minimum sample size, and makes
`IsConverged()` strictly read-only.

### SD7 — Split `similarity/compression` and redesign `stylometry`

`public/analytics/similarity/compression` splits into:

- `Measurer`: stateless-per-call (or single-goroutine reusable) exact compressor
  with explicit `Close()`, zero `zerolog` output, and clean NCD edge-case
  handling (`0/0 → NaN`).
- `DictReference`: explicit opt-in zstd raw-dictionary reference for fixed-text
  streaming approximations, using matching encoder options and explicit
  `Close()`.

`public/analytics/similarity/compression/stylometry` adopts `context.Context`,
an `Options` struct, explicit result structs (`InstanceResult`,
`ProfileResult`), error propagation (`ErrEmptyInput`), UTF-8-safe truncation
with a separator between concatenated samples, and length-normalized
cross-entropy rate / relative compression metrics alongside NCD.

### SD8 — Relocate `timeseries/loadstudy` to `doc/trials/`

`public/analytics/timeseries/loadstudy` moves to
`doc/trials/timeseries-loadstudy/harness`, matching the repository's
`doc/trials/*/harness/` convention, with its evaluation-window, timestamp, and
SQL filtering bugs fixed.

## Alternatives

- **Keep `ecdfbands/digest` as a thin wrapper.** Rejected: it had no non-test
  callers and hid the fact that exact i.i.d. bands over a lossy `t-digest`
  carry unquantified sketch bias.
- **Add a `sync.Mutex` inside `rutter.Index`.** Rejected: serializes concurrent
  snapping across cores and breaks symmetry with `Dijkstra` and `CCHQuery`.
- **Keep `similarity/compression`'s silent `useZstdDictOptimization` toggle.**
  Rejected: conflated two mathematically distinct estimators behind an internal
  flag and caused asymmetric cross-matrices (see ADR-0175 §SD5).

## Consequences

- **Positive:** Eliminates hidden data races, cross-subsystem import coupling,
  silent `NaN` propagation, heuristic false convergence, and unrequested logger
  output from pure analytics packages.
- **Negative / caveats:** Callers of `rutter.Index`, `damp.Detector.Push`,
  `stats.ConvergenceDetector`, `similarity/compression`, and `stylometry` must
  update to the new signatures (all are `StabilityExperimental`). `letterval`
  retains backward compatibility via its deprecated `QuantileOracle` interface.

## Status

Accepted 2026-12-31.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0175](./0175-writingstylescope-section-compression-distance.md) — `writingstylescope` and compression distance modes.
- [ADR-0229](./0229-graph-analytics-engine.md) — graph analytics package boundaries and `Truncation`.
- [ADR-0256](./0256-rutter-road-routing-engine-customizable-contraction-hierarchies.md) — `rutter` routing, CCH, spatial index, and matcher.
- `VERSIONING.md` — package stability levels and deprecation policy.
