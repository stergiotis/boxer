---
type: reference
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Not yet verified against the current documentation standard. Do not cite as authoritative.

# compression — Compression-Based Similarity Measurement

General-purpose primitives for measuring similarity between byte sequences using
data compression as a proxy for Kolmogorov complexity.

## Metrics

- **NCD** (Normalized Compression Distance): `(C(xy) - min(C(x), C(y))) / max(C(x), C(y))`,
  computed by `Ncd` (returns `NaN` on degenerate `0/0` when both inputs compress to zero bytes).
- **CCC** (Conditional Complexity of Compression): `C(xy) - C(x)`, computed by `Ccc`.
- **Relative compression**: `C(xy) / C(x)` (`RelativeCompression`).
- **Cross-entropy rate**: `(C(xy) - C(x)) / |y|` in compressed bytes per raw candidate byte (`CrossEntropyRate`),
  length-normalized so candidates of different lengths remain comparable.

## Types

- **`Measurer`**: Exact, compressor-agnostic concatenation measurement over any
  resettable `CompressorI` (`gzip`, `zstd`, `bzip2`, …). `MeasureLength(parts...)`
  writes parts sequentially into the reset compressor and counts compressed output
  bytes. Single-goroutine confined; construct one `Measurer` per worker.
- **`DictReference`**: Explicit opt-in zstd raw-dictionary approximation
  (`NewDictReference(reference, opts...)`). Preloads `reference` as an initial
  zstd dictionary to avoid re-compressing the reference on each candidate query.
  Callers must call `Close()` when done. Because raw-dictionary compression is
  not byte-identical to exact concatenation, `DictReference` is a separate type
  rather than a silent toggle inside `Measurer`.

## References

- Li, Chen, Li, Ma, Vitanyi. *The Similarity Metric*. IEEE Trans. Inf. Theory, 2004.
- Cilibrasi, Vitanyi. *Clustering by Compression*. IEEE Trans. Inf. Theory, 2005.
- Halford. [*Text classification using compression*](https://maxhalford.github.io/blog/text-classification-zstd/), 2023.
