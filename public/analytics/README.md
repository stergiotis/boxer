---
type: reference
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Not yet verified against the current documentation standard. Do not cite as authoritative.

# analytics — Pure-Go Statistical, Graph, Similarity, Explanation, and Time-Series Primitives

`public/analytics` groups pure-Go numerical and structural analysis packages
with no UI or storage runtime dependencies. Every package compiles cleanly for
WebAssembly (`WASMCompiles`).

## Package inventory

| Package | Stability | Purpose |
| --- | --- | --- |
| [`github.com/stergiotis/boxer/public/analytics/limit`](./limit/) | Experimental | Shared truncation record (`Truncation`) and budget vocabulary (`LimitE`) across bounded algorithms. |
| [`github.com/stergiotis/boxer/public/analytics/explain`](./explain/) | Experimental | Post-clustering threshold trees, per-feature Mann–Whitney AUC contrasts, and binary itemset rule discovery (`ItemContrasts`, `FindSubgroup`). |
| [`graph/csr`](./graph/csr/) | Experimental | Immutable compressed sparse row (CSR) graph container with deterministic ascending-ID slot ordering and binary framing. |
| [`graph/engine`](./graph/engine/) | Experimental | Deterministic Ligra-style vertex/edge iteration engine (`Subset`, `EdgeMap`, chunked `ParallelFor` / `ReduceFloat64`). |
| [`graph/knn`](./graph/knn/) | Experimental | Exact $k$-nearest-neighbour graph builder with UMAP smooth-kNN bandwidths and fuzzy-union symmetrisation. |
| [`graph/algo`](./graph/algo/) | Experimental | Whole-graph metrics (degrees, BFS, components, SCC, PageRank, k-core, triangles, clustering, betweenness, maximal cliques) and HDBSCAN. |
| [`graph/rutter`](./graph/rutter/) | Experimental | Road-network routing: Dijkstra oracle, Inertial Flow nested-dissection ordering, Customizable Contraction Hierarchy (CCH), many-to-many buckets, grid snapping (`SnapQuery`), and HMM map matching. |
| [`similarity/compression`](./similarity/compression/) | Experimental | Compressor-agnostic exact concatenation `Measurer` (NCD, CCC, relative compression, cross-entropy rate) and explicit opt-in zstd raw-dictionary `DictReference`. |
| [`similarity/compression/stylometry`](./similarity/compression/stylometry/) | Experimental | Streaming Instance-mode and equal-length Profile-mode authorship/text comparison over `compression` with `context.Context` cancellation and convergence detection. |
| [`github.com/stergiotis/boxer/public/analytics/stats`](./stats/) | Experimental | Compensated Welford streaming moments (`StreamStats` with Pébay parallel merge) and $M_4$-based variance CI `ConvergenceDetector`. |
| [`stats/distsql`](./stats/distsql/) | Experimental | ClickHouse `descriptiveStatistics` SQL macro expansion, fixed probability grid, claim validation, and `GridOracle` adapter. |
| [`stats/ecdfbands`](./stats/ecdfbands/) | Experimental | Finite-sample exact simultaneous ECDF confidence bands (Berk–Jones, DKW, Equal Precision, Higher Criticism) via Moscovich–Nadler DP (`n <= ExactMaxN`) plus $O(|\text{grid}|)$ `DkwBandForGrid`. |
| [`stats/letterval`](./stats/letterval/) | **Stable** | Letter-value (boxenplot) summaries and outlier budgets decoupled through `QuantileOracleI`. |
| [`stats/tdigest`](./stats/tdigest/) | **Stable** | Tail-biased streaming quantile sketch (Dunning 2019) with $O(\log C)$ binary-search `Quantile`/`CDF`, merging, and validated JSON persistence. |
| [`timeseries/adscore`](./timeseries/adscore/) | Experimental | Event-based anomaly detector scoring (`Score`, `Sweep`, `BestF1`) and synthetic labelled benchmark generators. |
| [`timeseries/changepoint`](./timeseries/changepoint/) | Experimental | Online Bayesian change-point detection (`BOCPD`, log-space Student-t hazard) and offline PELT (`Segment`). |
| [`timeseries/damp`](./timeseries/damp/) | Experimental | Streaming left-discord anomaly detection (DAMP 2.0) with lazy pruning and `Push` error reporting. |
| [`timeseries/matrixprofile`](./timeseries/matrixprofile/) | Experimental | Exact z-normalized matrix profile (`Compute`, `ComputeMulti`) and motif/discord extraction. |
| [`timeseries/mssmooth`](./timeseries/mssmooth/) | Experimental | Modified-sinc (MS) low-pass smoothing and numerical derivatives with weighted linear boundary extrapolation. |

For design rationale and cross-package contracts, see
[ADR-0439](../../doc/adr/0439-public-analytics-orthogonality-and-semantic-hardening.md).

## Shared contracts

- **Bounded execution & cancellation**: Algorithms that enforce iteration,
  size, or context budgets embed [`limit.Truncation`](./limit/limit.go)
  (`Truncated bool`, `By limit.LimitE`) or return `ctx.Err()` on cancellation.
  Long-running exact routines (`ecdfbands.*Context`, `rutter.InertialFlowOrderContext`,
  `rutter.CCH.CustomizeContext`, `algo.*`, `knn.Build`, `explain.*`, `stylometry.*`)
  check `ctx` inside inner loops.
- **Validation & error sentinels**: Invalid configuration, malformed persisted
  state, or non-finite inputs return typed errors wrapping package-local `Err*`
  sentinels (for example `ErrInvalidConfig`, `ErrInvalidInput`, `ErrInvalidState`,
  `ErrSampleTooLarge`). Streaming sketches (`tdigest.Push`, `StreamStats.Push`,
  `knn.Build`) document explicitly when non-finite values are skipped rather
  than rejected.
- **Concurrency confinement**: Mutable streaming/scratch state (`StreamStats`,
  `TDigest`, `ConvergenceDetector`, `compression.Measurer`, `stylometry.Analyzer`,
  `engine.Engine`, `rutter.Dijkstra`, `rutter.CCHQuery`, `rutter.SnapQuery`,
  `damp.Detector`, `changepoint.BOCPD`) is single-goroutine confined unless its
  doc states otherwise. Immutable built structures (`csr.Graph`, `rutter.Graph`,
  `rutter.CCH`, `rutter.Custom`, `rutter.Index`, `mssmooth.Kernel`,
  `compression.DictReference`) are safe for concurrent reads when paired with
  per-goroutine query/scratch handles.
- **Determinism**: Parallel graph and k-NN computations (`graph/engine`,
  `graph/algo`, `graph/knn`) fold fixed-size chunks in deterministic slot order
  so output bits do not depend on worker count.
- **Stability tiers**: Only `stats/letterval` and `stats/tdigest` carry
  `StabilityStable` (compatibility promise per [VERSIONING.md](../../VERSIONING.md));
  all other packages under `public/analytics` are `StabilityExperimental`.

## Benchmarks and trial harnesses

Repeatable measurement harnesses over live ClickHouse datasets (such as the
`loadstudy` anomaly-detection benchmark) live under [`doc/trials/`](../../doc/trials/)
rather than `public/analytics/`.
