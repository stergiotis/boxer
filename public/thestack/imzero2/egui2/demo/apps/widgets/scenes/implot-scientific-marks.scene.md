---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1020x740
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot axes & marks — dual axes, line styles, encoded scatter, 2D errors, ellipses, and banded colorscale

Exercises the scientific axes, visual encodings, and statistical marks in
`implot`, `colormap`, and `colorscale`:

- Secondary axes (`AxisX2`, `AxisY2`) with independent scales (`ScaleLog10` + `UnitsSI("Hz")` on `X1`, linear dB on `Y1`, degrees on `Y2`, dual top `X2` + right `Y2`).
- Arc-length-continuous line styles (`LineStyleSolid`, `LineStyleDashed`, `LineStyleDotted`, `LineStyleDashDot`) on `Line`, `Stairs`, `InfLinesH`, and confidence ellipses.
- Per-datum visual encoding on `ScatterStyled` (continuous `Batlow256` and discrete `Bins: 6` `Viridis256` color mapping + area-proportional `SizeValues` + marker outlines).
- 2D correlated Gaussian `ConfidenceEllipse` overlays (68% translucent solid + 95% dashed) and asymmetric 2D `ErrorBarsXY` with analytic 1σ / 2σ `CovarianceEllipses`.
- Discrete / banded `ColorScale` (`Bins`, `ScaleSymLogE` diverging centered neutral band, custom non-uniform `Boundaries` proportional vs `UniformBands: true`) paired with a discrete-banded `Heatmap`.

```jsonl trace
{"do":"note","text":"open the implot axes & marks demo"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"implot axes & marks"}
{"do":"wait","contains":"implot axes & marks","role":"button","settleMs":400}
{"do":"click","contains":"implot axes & marks","role":"button","settleMs":1000}
{"do":"capture","text":"scientific-marks-dual-axes"}
{"do":"note","text":"inspect continuous and discrete banded ScatterStyled"}
{"do":"click","name":"Encoded Scatter","role":"button","settleMs":600}
{"do":"capture","text":"scientific-marks-scatter"}
{"do":"note","text":"inspect 2D asymmetric ErrorBarsXY and confidence/covariance ellipses"}
{"do":"click","name":"2D Errors & Ellipses","role":"button","settleMs":600}
{"do":"capture","text":"scientific-marks-errors-ellipses"}
{"do":"note","text":"inspect banded ColorScale modes and discrete-band Heatmap"}
{"do":"click","name":"Banded ColorScale","role":"button","settleMs":600}
{"do":"capture","text":"scientific-marks-banded-colorscale"}
```
