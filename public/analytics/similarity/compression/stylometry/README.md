---
type: reference
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Not yet verified against the current documentation standard. Do not cite as authoritative.

# stylometry — Compression-Based Authorship and Text Analysis

Streaming text-similarity analysis built on [`compression`](../) and
[`github.com/stergiotis/boxer/public/analytics/stats`](../../../stats/). Compares a fixed reference text against candidate
text streams in two modes.

## Measurement modes

- **Instance mode** (`MeasureNcdInstance`, `MeasureCccInstance`): computes
  per-text NCD, CCC, relative compression, and length-normalized cross-entropy
  rate against the reference, accumulating `StreamStats` and stopping early once
  `ConvergenceDetector` signals variance convergence or `ctx` is cancelled.
  Returns a structured `InstanceResult` (or `ErrEmptyInput` when no non-empty
  candidates are yielded).
- **Profile mode** (`MeasureNcdProfile`, `MeasureCccProfile`): concatenates
  candidate texts (separated by `Options.Separator`, default `"\n"`) up to the
  reference byte length with UTF-8-safe rune-boundary truncation, then computes
  a single `ProfileResult`.

## Usage

```go
measurer, err := compression.NewMeasurer(compressor)
if err != nil {
    return err
}
analyzer, err := stylometry.NewAnalyzer(referenceText, stylometry.Options{
    Measurer:            measurer,
    ConvergenceDetector: detector, // optional; nil scans the full stream
})
if err != nil {
    return err
}
res, err := analyzer.MeasureNcdInstance(ctx, candidateTexts)
```

`Analyzer` is single-goroutine confined; construct one per worker when
analysing multiple texts concurrently.
