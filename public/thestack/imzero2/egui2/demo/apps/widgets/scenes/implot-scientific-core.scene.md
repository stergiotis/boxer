---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1020x740
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot scientific core — correctness, M4 resampling, and anti-overplotting

Exercises the core scientific plotting primitives in `implot`, `colormap`,
`colorscale`, `resample`, and `density2d`:

- Symmetric-log (`SetupAxisSymLog`) multi-decade signed axis with `NaN` and `+Inf` gaps.
- Automatic peak-preserving M4 resampling (`implot.Line`) over 250,000 samples with three single-sample spikes and two gaps.
- Equal physical aspect ratio (`SetupEqualAspect`) keeping circles round on a 2:1 plot canvas.
- Inverted Y axis (`AxisFlagsInvert`) for an oceanographic depth profile (`0 m` top to `500 m` bottom).
- Viewport-adaptive 2D `DensityScatter` (`TransferEqHist`, Crameri `Batlow256`) over 300,000 points plus zoomed-in `DynSpread`.
- Unbiased linear-RGB categorical `DensityScatter` over 150,000 overlapping 3-class points.
- Seamless `CyclicPhase256` phase field and `ScaleSymLogE` diverging `Vik256` colorbar.

```jsonl trace
{"do":"note","text":"open the implot scientific core demo"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"implot scientific core"}
{"do":"wait","contains":"implot scientific core","role":"button","settleMs":400}
{"do":"click","contains":"implot scientific core","role":"button","settleMs":1200}
{"do":"capture","text":"scientific-core-axes-m4"}
{"do":"note","text":"inspect Equal Aspect 1:1 and Inverted Y ocean depth profile"}
{"do":"click","name":"Aspect & Invert","role":"button","settleMs":600}
{"do":"capture","text":"scientific-core-aspect-invert"}
{"do":"note","text":"inspect 300k EqHist DensityScatter and 150k Categorical DensityScatter"}
{"do":"click","name":"DensityScatter","role":"button","settleMs":800}
{"do":"capture","text":"scientific-core-density"}
{"do":"note","text":"zoom deep into the 300k DensityScatter spiral outskirts to verify DynSpread"}
{"do":"hover","x":360,"y":430}
{"do":"scroll","x":0,"y":600,"settleMs":300}
{"do":"scroll","x":0,"y":600,"settleMs":300}
{"do":"scroll","x":0,"y":600,"settleMs":300}
{"do":"scroll","x":0,"y":600,"settleMs":300}
{"do":"scroll","x":0,"y":600,"settleMs":600}
{"do":"capture","text":"scientific-core-density-zoom"}
{"do":"note","text":"inspect CyclicPhase256 seamless phase wrap and Vik256 SymLog colorbar"}
{"do":"click","name":"Colormaps & Scale","role":"button","settleMs":600}
{"do":"capture","text":"scientific-core-colormaps"}
```
