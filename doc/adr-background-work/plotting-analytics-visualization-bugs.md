---
type: reference
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Plotting, Analytics, and Visualization Bug Report

Findings from a source audit conducted on 2026-12-21 against commit `9902e89`, covering plotting widgets, statistical/signal analytics, `play` visualization panels, and the Rust SVG exporter. Each item was traced through the surrounding guards and callers by the audit itself; no person has reviewed the list.

Findings 1–24 were addressed on 2026-12-22, each with a test that failed before the change. The descriptions below are of the code as audited. Where working on a finding showed its description or its suggested direction to be off, the text is corrected in place and marked *Corrected*. Finding 25 came up during that work and was fixed the same day.

Findings are ordered by severity (`Critical` → `Low`).

---

## Critical

### 1. `ecdfbands`: `BandMethodEqualPrecision` overwrites its entire upper band with `1.0` for all `n >= 3` and under-covers in `BandsForGrid`

- **Files:** [band_ep.go](../../public/analytics/stats/ecdfbands/band_ep.go), [band_bj.go](../../public/analytics/stats/ecdfbands/band_bj.go)
- **Symbols:** `equalPrecisionFamily.boundaries`, `epEta`, `clampMonotone`, `equalPrecisionFamily.bandAtP`, `invertCriticalValue`
- **Mechanism:** `equalPrecisionFamily.boundaries` sets `eta := epEta(n)` (`math.Log(float64(n)) / float64(n)`). For every `n >= 3`, rank `i = 0` has `p = 1/n < eta`, so `upper[0]` is set to `1.0`. The function then calls `clampMonotone(lower, upper)`, whose forward loop enforces `upper[i] = max(upper[i], upper[i-1])`, propagating `1.0` across all `upper[1..n-1]`.
- **Reproducer:** Call `BandsForSample`, `QuantileBoundaries`, or `BandsForGrid` with `BandMethodEqualPrecision` and any `n >= 3` (e.g., `n = 100, alpha = 0.05`, or `n = 3, alpha = 0.05`).
- **Observed failure:**
  1. `BandsForSample` and `QuantileBoundaries` return a vacuous one-sided upper band (`UpperCDF[i] == 1.0` for all `i`).
  2. `invertCriticalValue` calibrates `c` against that one-sided upper boundary, yielding a smaller `c` than required for a two-sided band. `BandsForGrid` then evaluates `equalPrecisionFamily.bandAtP` directly without `clampMonotone`, resulting in systematic two-sided under-coverage (at `n = 100, alpha = 0.05`, empirical simultaneous coverage drops to ~92.95% instead of 95%).
  3. At `n == 3` (`eta ≈ 0.3662`), every rank satisfies `p < eta || p > 1-eta`, so all bounds collapse to `[0, 1]`, `pLo = 1.0 > target`, and inversion fails with an error.
- **Suggested direction:** Enforce monotonicity from the other end for the upper band: a backward minimum for `upper`, with the forward maximum kept for `lower`, leaves the set of accepted samples as it is. `epEta` has to leave at least one active rank.
- *Corrected:* the audit suggested the backward pass for `lower`; it belongs to `upper`. At `n = 1` no rank can be active, so the equal-precision and higher-criticism methods still return an error there.

### 2. `play`: Stale `DistDriver.view` across query changes panics or subtracts mismatched quantile grids in `DistDriver.renderShift`

- **Files:** [play_dist_panel.go](../../apps/play/play_dist_panel.go), [play_ops_dist.go](../../apps/play/play_ops_dist.go)
- **Symbols:** `DistDriver.render`, `DistDriver.renderShift`, `DistDriver.rebuild`, `distViewAvailability`
- **Mechanism:** `DistDriver.rebuild` updates `inst.sharedGrid` when a new result arrives, but does not reset `inst.view`. Neither `DistDriver.render` nor `DistDriver.renderShift` re-checks `inst.sharedGrid` before indexing `base.qs[j]` for each `j` in `s.ps`. In addition, `set_dist_options` in [play_ops_dist.go](../../apps/play/play_ops_dist.go) skips `distViewAvailability` when `len(inst.series) == 0`, allowing `view = "shift"` to be staged before any data folds.
- **Reproducer:**
  1. Select the Shift view (`inst.view = 1`) on a valid shared-grid multi-series query (or call `set_dist_options` with `view="shift"` before any query folds).
  2. Execute a query returning two series with different `ps` grids, e.g., baseline row with `ps = [0.25, 0.75]` (`len = 2`) and second row with `ps = [0.1, 0.25, 0.5, 0.75, 0.9]` (`len = 5`).
- **Observed failure:**
  - When `len(s.ps) > len(base.qs)`: runtime panic (`index out of range`) at `s.qs[j] - base.qs[j]` in `DistDriver.renderShift`.
  - When `len(s.ps) <= len(base.qs)` with distinct probability vectors (e.g., `[0.1, 0.5, 0.9]` vs `[0.25, 0.5, 0.75]`): silently subtracts quantiles at mismatched probabilities and passes mismatched arrays into `distsql.Wasserstein1`.
  - Analogously, a stale histogram view (`inst.view == 3`) with `!inst.haveHist` renders an empty histogram instead of falling back to ECDF.

### 3. `implot`: `Range.sanitize` fails to widen degenerate `[c, c]` ranges for `|c| >= 8192` (including Unix timestamps), producing `+Inf` scale and `NaN` pixel coordinates

- **File:** [core.go](../../public/thestack/imzero2/egui2/widgets/implot/core.go)
- **Symbols:** `Range.sanitize`, `minRangeSize`, `newTransform`, `transform.valid`
- **Mechanism:** `Range.sanitize` checks `if r.Size() < minRangeSize` with `minRangeSize = 1e-12` and returns `Range{c - minRangeSize/2, c + minRangeSize/2}`. In IEEE-754 binary64, `ULP(c)/2 > 5e-13` for all `|c| >= 8192`, so `c ± 5e-13 == c`.
- *Corrected:* the audit put the threshold at 4096 with half of the values in `[4096, 8192)` affected; none of them collapse.
- **Reproducer:** Plot a single point or constant series at `x = 1700000000` (any Unix epoch timestamp) or `y = 10000`.
- **Observed failure:** `Range.sanitize` returns `Range{c, c}` with `Size() == 0`. `newTransform` divides by `tx1 - tx0 == 0`, producing `sx = +Inf`, `tr.pxX(c) = NaN` (nothing draws), and `st.prevOk = tr.valid()` becomes `false`, disabling pan, zoom, and hover.
- **Suggested direction:** Scale the minimum span relative to `math.Abs(c)` (e.g., `max(minRangeSize, math.Abs(c)*1e-9)` or at least several ULPs via `math.Nextafter`).

---

## High

### 4. `implot`: Heatmap texture cache (`> 4096` cells) ignores colormap settings and grid shape; negative `rows`/`cols` panics

- **Files:** [heat.go](../../public/thestack/imzero2/egui2/widgets/implot/heat.go), [play_chart_panel.go](../../apps/play/play_chart_panel.go)
- **Symbols:** `Plot.emitHeatmap`, `hashF64s`, `ChartDriver.renderGrid`
- **Mechanism:**
  1. In `Plot.emitHeatmap`, the texture-cache check hashes only `h.values[:n]` (`hash != ht.hash || len(ht.pix) != n`) and omits `h.cm` (`Scale`, `DataMin`, `DataMax`, `Palette`, `BadColor`) as well as `(h.rows, h.cols)`.
  2. The guard `n := h.rows * h.cols; if n == 0 || len(h.values) < n` does not reject negative `rows` or `cols` (e.g., `rows = -1, cols = 10` yields `n = -10`).
- **Reproducer:**
  1. In `play`'s Chart tab, render any heatmap with `> 4096` cells (e.g., `100 × 50`) and toggle the **log colour** checkbox (mutating `inst.cm.Scale` between `ScaleLinearE` and `ScaleLogE` in `ChartDriver.renderGrid`).
  2. Call `Plot.Heatmap` with `rows = -1, cols = 10`.
- **Observed failure:**
  1. Cache hit sends `emptyPixels`; the heatmap remains frozen on stale linear colors while the adjacent `colorscale` switches to logarithmic. Transposing `rows × cols` with unchanged values likewise reuses stale texture dimensions.
  2. Negative `n` passes `n <= heatmapRectCells` and panics in `make([]float32, 0, n)` (`makeslice: cap out of range`).
- *Added:* `hashF64s` itself gave a grid with an even number of cells and the same grid negated one hash, so a sign flip was not redrawn either.

### 5. `imzero2` SVG exporter: Embedded TTF `cmap` format 12 subtable omits all BMP codepoints and leaves supplementary groups unsorted

- **File:** [svgexport.rs](../../rust/imzero2/src/imzero2/svgexport.rs)
- **Symbols:** `build_cmap_blob`, `build_format12`
- **Mechanism:** `build_cmap_blob` splits `mappings` into `bmp` (`<= 0xFFFF`, sorted) and `supp` (`> 0xFFFF`, unsorted, collected from a `HashSet`). When `supp` is non-empty, it writes a `(platformID=3, encodingID=10)` format 12 subtable built from `supp` alone.
- **Reproducer:** Export an SVG with `embed_fonts = true` where one font face uses both BMP characters (e.g., ASCII text) and at least one supplementary-plane glyph (`> U+FFFF`, such as an icon or emoji).
- **Observed failure:**
  1. OpenType requires format 12 `SequentialMapGroup` records to be sorted by ascending `startCharCode`; unsorted records fail OpenType Sanitizer in browsers and break binary search in shapers/parsers.
  2. Shapers that see a `(3, 10)` format 12 subtable select it exclusively over `(3, 1)` format 4 and expect it to cover all BMP + supplementary mappings; omitting BMP entries causes every BMP character in that font face to render unmapped.

### 6. `imzero2` SVG exporter: `PathStroke` with `ColorMode::UV` emits an unclosed XML comment

- **File:** [svgexport.rs](../../rust/imzero2/src/imzero2/svgexport.rs)
- **Symbols:** `path_stroke_attr`, `emit_path`, `emit_quad_bezier`, `emit_cubic_bezier`
- **Mechanism:** The `ColorMode::UV(_)` arm formats `" stroke=\"none\"/><!-- PathStroke ColorMode::UV unsupported, width={} "` without a closing `-->`. Call sites wrap the returned string inside `<path d="{d}"{fill}{stroke}/>`.
- **Reproducer:** Export any `Shape::Path`, `Shape::QuadraticBezier`, or `Shape::CubicBezier` whose `PathStroke.color` is `ColorMode::UV(_)`.
- **Observed failure:** Emits `<path ... stroke="none"/><!-- PathStroke ColorMode::UV unsupported, width=2 />`, leaving an unclosed XML comment that swallows the rest of the document and produces invalid XML.

### 7. `ecdfbands`: `dkwFamily.criticalValueBracket` fails on valid small sample sizes (`n = 1..4` at `alpha = 0.05`, `n = 1..5` at `alpha = 0.01`)

- **Files:** [band_dkw.go](../../public/analytics/stats/ecdfbands/band_dkw.go), [invert.go](../../public/analytics/stats/ecdfbands/invert.go)
- **Symbols:** `dkwFamily.criticalValueBracket`, `dkwEpsilon`, `invertCriticalValue`
- **Mechanism:** `dkwFamily.criticalValueBracket` sets `lo = math.Max(0, eps-0.05)` and `hi = math.Min(1, eps+0.05)`. For small `n`, `eps` exceeds `1.05` (inverting `lo > hi`), or the exact finite-sample two-sided KS critical value lies more than `0.05` below the asymptotic `dkwEpsilon`.
- **Reproducer:** Call `BandsForSample` or `QuantileBoundaries` with `BandMethodDKW` for `n = 1..4, alpha = 0.05` or `n = 1..5, alpha = 0.01`.
- **Observed failure:** Returns `"empty bracket"` (`n = 1` at `alpha = 0.05`; `n = 1, 2` at `alpha = 0.01`) or `"lower bracket already exceeds target P; widen the family's bracket"` (`n = 2..4` at `alpha = 0.05`, `n = 3..5` at `alpha = 0.01`).

### 8. `play` Series tab: NULL values are silently imputed as `0.0` before `adscore.BaselineScores`

- **Files:** [play_series_panel.go](../../apps/play/play_series_panel.go), [play_series_overlays.go](../../apps/play/play_series_overlays.go), [play_series_labels.go](../../apps/play/play_series_labels.go)
- **Symbols:** `SeriesDriver.rebuild`, `SeriesDriver.buildSeriesBaseline`, `buildSeriesReadout`
- **Mechanism:** `SeriesDriver.rebuild` appends the zero value returned by `numericCellValue` (`(0, false)`) into `lanes[i].vals` while recording validity separately in `lanes[i].valid`. `SeriesDriver.buildSeriesBaseline` passes `inst.lanes[lane].vals` directly to `adscore.BaselineScores` without consulting `valid`.
- **Reproducer:** Plot a Series query with a `scores` CTE over a flat series containing a NULL gap (including queries using the panel's own `WITH FILL` scaffold), e.g., `[100, 100, 100, NULL, 100, 100, 100]` with `scoreWindow = 4`.
- **Observed failure:** The NULL row is treated as `0.0`, producing a fabricated baseline spike (`|0 - 80| = 80`) at the gap and `20` on neighboring points, distorting both the plotted baseline curve and the VUS-PR / VUS-ROC readout.

### 9. `play` Series tab: `envelopeDecimate` runs before `trendsmooth`, smoothing non-uniform min/max envelope samples in pixel-column index space

- **Files:** [play_series_panel.go](../../apps/play/play_series_panel.go), [trendsmooth.go](../../public/thestack/imzero2/egui2/widgets/trendsmooth/trendsmooth.go)
- **Symbols:** `SeriesDriver.render`, `envelopeDecimate`, `trendsmooth.State.Line`, `trendsmooth.State.LineWithEdge`
- **Mechanism:** `SeriesDriver.render` applies `envelopeDecimate` before calling `inst.smooth.Line` / `LineWithEdge`. Modified-Sinc smoothing operates on uniform index spacing (`±halfWidth`), whereas `envelopeDecimate` emits 1–4 non-uniformly spaced `[first, min, max, last]` points per pixel column.
- **Reproducer:** Plot a regular series with `N > 2*areaW` (e.g., 20,000 samples in an 800 px pane) with decimation enabled and turn smoothing on.
- **Observed failure:**
  1. Effective smoothing bandwidth becomes zoom- and viewport-width-dependent (typically 10–20× wider than the displayed `±m` label).
  2. Bucket extrema skew the smoothed curve away from the local mean.
  3. When zoomed into an interior window strictly before the series end, off-screen samples `>= xMax` collapse into a terminal bucket while `s.hi == len(inst.t)` still selects `LineWithEdge`, pulling the faded extrapolation edge across the collapsed off-screen jump into visible interior data.

### 10. `timeline`: `brushCursorX` compares global window pointer coordinates against canvas-local axis coordinates

- **File:** [brush.go](../../public/thestack/imzero2/egui2/widgets/timeline/brush.go)
- **Symbols:** `Timeline.brushCursorX`
- **Mechanism:** When `GetCanvasCursor` returns `PosX == NaN` (pointer left the brush strip during a drag), `brushCursorX` compares global `gp.X` from `stateMgr.GetPointer()` directly against canvas-local `vl.axisStartPx` and `vl.axisEndPx` without subtracting the canvas origin.
- **Reproducer:** Place a `Timeline` in any non-leftmost panel (`OriginX > 0`, e.g., `OriginX = 300`, `axisStartPx = 0`, `axisEndPx = 500`), begin a brush drag near `localX = 250` (`gp.X = 550`), and move slightly vertically off the strip.
- **Observed failure:** `gp.X > vl.axisEndPx` (`550 > 500`) triggers immediately, snapping the active brush edge to `axisEndPx` even when the pointer is over the middle or left of the strip.

### 11. `timeline`: Offset axis (`OffsetUnit != time.Millisecond`) breaks `hitTestBackgroundBand` and `hitTestRugBucket`

- **File:** [timeline.go](../../public/thestack/imzero2/egui2/widgets/timeline/timeline.go)
- **Symbols:** `Timeline.hitTestBackgroundBand`, `Timeline.hitTestRugBucket`
- **Mechanism:** Both functions obtain `hoverMS := tm.MapXToMS(float64(cursorX))` in offset-axis units (`tm.ViewMinU..tm.ViewMaxU`), but pass `tm.ViewMin.UnixMilli()` and `tm.ViewMax.UnixMilli()` to `inst.backgroundBands(...)` and `inst.lodIndex.BucketAt(...)`.
- **Reproducer:** Configure an offset-axis timeline with `OffsetUnit: time.Microsecond` (or `time.Second` / `time.Nanosecond`), view `[0, 1_000_000]` µs, with rug points or background bands.
- **Observed failure:** `ViewMin.UnixMilli()..ViewMax.UnixMilli()` evaluates to `[0, 1000]` (or `[0, 0]` for sub-ms views) instead of `[0, 1_000_000]`. `BucketAt` selects a `1000×`-too-fine LOD scale and misses the rendered buckets; `backgroundBands` queries the wrong interval, breaking hover tooltips and rug clicks.

### 12. `timeline`: `TickMap.MapTimeToX` saturates at `time.Duration` max (~292.47 yr) while calendar timelines allow 1000-year spans

- **Files:** [tickmap.go](../../public/thestack/imzero2/egui2/widgets/timeline/layout/tickmap.go), [timeline.go](../../public/thestack/imzero2/egui2/widgets/timeline/timeline.go)
- **Symbols:** `TickMap.MapTimeToX`, `TickMap.MapMSToX`, `TickMap.MapXToMS`, `maxViewSpanSeconds`
- **Mechanism:** `maxViewSpanSeconds` permits 1000-year calendar spans, and `TickMap.MapXToMS` maps using `UnixMilli()`, whereas `TickMap.MapTimeToX` computes `inst.ViewMax.Sub(inst.ViewMin)` as a `time.Duration` (`int64` nanoseconds), saturating at `math.MaxInt64` (~292.47 years).
- **Reproducer:** Set a calendar timeline span to `1700-01-01` through `2200-01-01` (500 years).
- **Observed failure:** Painted events from `1700` to `1992` stretch across the entire axis and events from `1992` to `2200` stack onto `AxisEndPx`, while `MapXToMS` (hover, click, brush) uses the true 500-year range, causing rendering and hit-testing to disagree by centuries.

---

## Medium

### 13. `implot`: Single `dataOk` flag clobbers unfitted axes to `[0, 1]`; unguarded `NaN` in `ErrorBars`/`ErrorBarsH` poisons auto-fit; hidden `Bars`/`Shaded`/`Stems` still fit

- **Files:** [items.go](../../public/thestack/imzero2/egui2/widgets/implot/items.go), [render.go](../../public/thestack/imzero2/egui2/widgets/implot/render.go), [boxes.go](../../public/thestack/imzero2/egui2/widgets/implot/boxes.go)
- **Symbols:** `Plot.fitX`, `Plot.fitY`, `Plot.addBars`, `Plot.Shaded`, `Plot.Stems`, `Plot.ErrorBars`, `Plot.ErrorBarsH`, `Plot.Boxes`
- **Mechanism & Observed failures:**
  1. `fitX` and `fitY` set the same `p.dataOk = true`, and `render.go` refits *both* axes whenever `p.dataOk` is true. A plot with only X-fitting items (`InfLinesV`, `Digital`, or whiskerless `Boxes` where `wmins`/`wmaxs` are `NaN`) leaves `dataYMin/Max` at `+Inf/-Inf`, causing `Range.sanitize` to overwrite `SetupAxisLimits` on Y with `[0, 1]` (symmetric for `InfLinesH` on X).
  2. `ErrorBars` and `ErrorBarsH` guard `math.IsNaN(xs[i]) || math.IsNaN(ys[i])` but do not check `neg[i]` or `pos[i]`. One `NaN` in `neg` or `pos` passes `NaN` into `fitY`/`fitX`, poisoning the entire axis bounds via `math.Min`/`math.Max` to `NaN` and resetting the axis to `[0, 1]`.
  3. `addBars`, `Shaded`, and `Stems` call `fitPos`/`fitRef`/`fitY` unconditionally without checking `if !p.st.hidden[label]`, so hidden series still stretch auto-fit bounds.

### 14. `imzero2` SVG exporter: UV crop rounding at `1.0` reads from the wrong scanline or drops the textured mesh

- **File:** [svgexport.rs](../../rust/imzero2/src/imzero2/svgexport.rs)
- **Symbols:** `emit_textured_mesh` (UV crop block)
- **Mechanism:** `crop_x0 = (min_u.clamp(0.0, 1.0) * tex_w).round() as u32` can equal `cached.width` when `min_u` is near `1.0`, while `crop_w` is clamped to `.max(1)`.
- **Reproducer:** Export a textured quad with `min_u = 0.999, max_u = 1.0` on a `100 × 100` texture (`crop_x0 = 100, crop_w = 1`).
- **Observed failure:**
  - For `max_v < 1.0` (e.g., `0.5`), `row_end <= cached.rgba.len()` succeeds, but `src_y * 100 + 100` reads pixel `(0, src_y + 1)` — the opposite (left) edge of the next scanline.
  - For `max_v == 1.0`, the final row exceeds `cached.rgba.len()` and is skipped, causing `rgba_to_png` to reject the short buffer and silently drop the textured mesh.

### 15. `treemap/layout`: Floating-point area overshoot in `stackBoxes` yields negative `freeSpace` and negative-width tiles

- **File:** [layout.go](../../public/thestack/imzero2/egui2/widgets/treemap/layout/layout.go)
- **Symbols:** `sqState.stackBoxes`, `squarify`
- **Mechanism:** `stackBoxes` guards only `if totalArea == 0` (not `<= 0`) and subtracts `used` without clamping `freeSpace.W` / `freeSpace.H` to `>= 0`.
- **Reproducer:** `squarify([]float64{1.0, 1.0, 1.0, 1e-16}, Rect{0, 0, 700, 450})`.
- **Observed failure:** Scaled areas overshoot `700 * 450` by `~5.68e-11`, driving `freeSpace.H` negative (`~-5.68e-14`). On the 4th tile, `totalArea < 0` passes `totalArea == 0` and emits a large negative-width rectangle (`W ≈ -184.72`) overlapping earlier tiles.

### 16. `treemap/layout`: `CollapsePaths` silently discards interior nodes' own `Size`

- **File:** [collapse.go](../../public/thestack/imzero2/egui2/widgets/treemap/layout/collapse.go)
- **Symbols:** `CollapsePaths`, `walkChain`
- **Mechanism:** `CollapsePaths` sets `out := &Node{Name: name, Size: deepest.Size}` instead of summing `cur.Size` along the collapsed single-child chain, even though `Node.TotalSize` in [layout.go](../../public/thestack/imzero2/egui2/widgets/treemap/layout/layout.go) includes interior nodes' own `Size`.
- **Reproducer:** Collapse `A(Size=10) -> B(Size=20) -> C(Size=30)`.
- **Observed failure:** `A.TotalSize()` is `60`, whereas `CollapsePaths(A, "/").TotalSize()` is `30`.

### 17. `icicle/view`: Off-by-one in `visibleRows` hides the entire deepest row when the viewport begins inside `(Rows-1, Rows)`

- **File:** [view.go](../../public/thestack/imzero2/egui2/widgets/icicle/view/view.go)
- **Symbols:** `state.visibleRows`
- **Mechanism:** Row `k` occupies `RowDist ∈ [k, k+1)`, so the deepest row `len(Rows)-1` spans `[len(Rows)-1, len(Rows))`. `visibleRows` rejects `a > float64(len(s.lay.Rows) - 1)` instead of `a >= float64(len(s.lay.Rows))`.
- **Reproducer:** Pan/zoom a 5-row layout so the visible `RowDist` interval is `[4.2, 5.0]` (or a 1-row layout at `[0.2, 0.8]`).
- **Observed failure:** `visibleRows` returns `ok = false` and draws nothing, even though most of row 4 is on screen and `Layout.DepthAt` still hits row 4.

### 18. `implot`: `pointLabelSig` omits `st.legendCorner`, leaving cached point labels overlapping a relocated inside legend

- **File:** [callout_item.go](../../public/thestack/imzero2/egui2/widgets/implot/callout_item.go)
- **Symbols:** `Plot.pointLabelSig`
- **Mechanism:** When `p.legendInArea()` is true, `pointLabelSig` mixes `p.legendW` and `p.legendH` into the cache key, but omits the legend's corner (`p.st.legendCorner`).
- **Reproducer:** Render `PointLabels` with `SetupLegendCorner(implot.LegendCornerTopRight)`, then switch to `SetupLegendCorner(implot.LegendCornerBottomLeft)` while keeping data, view, and legend size constant.
- **Observed failure:** Cache key matches, layout is skipped, and labels near the bottom-left remain painted over/under the moved legend box.

### 19. `timeline/layout`: `LODIndex.BucketsForRange` panics on `int64` span overflow and spins for billions of iterations on `pxWidth <= 0` or wide offset-axis views

- **File:** [lodindex.go](../../public/thestack/imzero2/egui2/widgets/timeline/layout/lodindex.go)
- **Symbols:** `LODIndex.BucketsForRange`
- **Mechanism:** `endBin - startBin` can overflow signed `int64` to negative, making `approxN < 0` in `make([]Bucket, 0, approxN)`. Even without overflow, the loop walks every `scaleMS` step across `[startBin, endBin)` rather than iterating the sparse `bins` map when `(endBin-startBin)/scaleMS >> len(bins)`.
- **Reproducer:**
  1. `BucketsForRange(-5_000_000_000_000_000_000, 5_000_000_000_000_000_000, 1000)` → panics (`makeslice: cap out of range`).
  2. `BucketsForRange(0, 1<<60, 1000)` (permitted by `maxViewSpanUnitsCap = 1<<60` in [timeline.go](../../public/thestack/imzero2/egui2/widgets/timeline/timeline.go)) or `pxWidth <= 0` over a 24 h range → iterates `~10⁸–10⁹` empty bins even with 1 bucket in the index.

### 20. `timeline`: `computeViewRange` does not skip inverted intervals (`ToMS < FromMS`), producing an inverted viewport that blanks the axis

- **File:** [timeline.go](../../public/thestack/imzero2/egui2/widgets/timeline/timeline.go)
- **Symbols:** `Timeline.computeViewRange`
- **Mechanism:** `PackLanes` skips intervals with `ToMS < FromMS`, but `computeViewRange` folds `minMS = min(minMS, ev.FromMS)` and `maxMS = max(maxMS, ev.ToMS)` without filtering inverted intervals.
- **Reproducer:** Pass a single inverted interval `IntervalEvent{FromMS: 20_000, ToMS: 10_000}`.
- **Observed failure:** `computeViewRange` returns `(19_950, 10_050)` (`v0 > v1`), which `ComputeTickMap` treats as degenerate, blanking axis, ticks, and navigation.

---

## Low

### 21. `timeline`: `hitTestInterval` ignores `BarMinPx`, making zero-width instant intervals unhoverable/unclickable

- **File:** [timeline.go](../../public/thestack/imzero2/egui2/widgets/timeline/timeline.go)
- **Symbols:** `Timeline.hitTestInterval`, `Timeline.paintLanes`
- **Mechanism:** `paintLanes` enforces a minimum drawn bar width `BarMinPx` (default `2 px`), whereas `hitTestInterval` tests `cursorX >= x0 && cursorX <= x1` against raw `MapMSToX(FromMS)` / `MapMSToX(ToMS)`.
- **Reproducer:** Render an instant interval (`FromMS == ToMS`) and try to hover or click its visible 2 px bar.
- **Observed failure:** `x0 == x1`, so hit-testing almost never matches the rendered bar.

### 22. `riskmatrix`: `paintContinuous` draws out-of-range iso-loss labels outside the plot area after `PaintClipPop`

- **File:** [render.go](../../public/thestack/imzero2/egui2/widgets/riskmatrix/render.go)
- **Symbols:** `paintContinuous`
- **Mechanism:** After popping the plot clip rectangle, `paintContinuous` labels every `e` in `isos`: if `e / f.xMax` is outside `[f.yMin, f.yMax]`, the `else` branch unconditionally draws at `f.px(e / f.yMax) + 4` without checking whether `e / f.yMax` lies in `[f.xMin, f.xMax]`.
- **Reproducer:** Render a risk model whose risks occupy a narrow box (e.g., `Impact ∈ [1e5, 1e6], P ∈ [1e-4, 1e-3]`) while `isoLosses()` emits thresholds outside `[xMin*yMax, xMax*yMax]`.
- **Observed failure:** Iso-loss text paints unclipped over Y-axis labels or outside the plot frame.
- *Added:* a line may cross only the left and the bottom edge. It is in the plot and needs a label, so a label whose top-edge position is out of range cannot simply be dropped.

### 23. `mssmooth`: `HalfWidthForBandwidth` and `HalfWidthForPeak` overflow `int32` on extreme valid inputs

- **File:** [mssmooth.go](../../public/analytics/timeseries/mssmooth/mssmooth.go)
- **Symbols:** `HalfWidthForBandwidth`, `HalfWidthForPeak`
- **Mechanism:** Both convert an unbounded `math.Round(...)` `float64` directly to `int32` before checking `< MinHalfWidth(degree)`.
- **Reproducer:** `HalfWidthForBandwidth(4, 1e-10)` or `HalfWidthForPeak(4, 1e10, Fidelity95)`.
- **Observed failure:** The float (`~1.74e10` / `~2.4e10`) overflows `int32`; on x86-64 it wraps to `math.MinInt32` and returns the misleading error `"bandwidth too high for the degree"` / `"peak too narrow for the degree at this fidelity"`, while on arm64 it silently saturates to `math.MaxInt32`.

### 24. `play` Chart tab: Constant small positive heatmap (`0 < z <= 0.5`) with `log colour` sets negative `DataMin`, and series-cap guard in `foldLanes` is dead code

- **File:** [play_chart_panel.go](../../apps/play/play_chart_panel.go)
- **Symbols:** `ChartDriver.renderGrid`, `ChartDriver.foldGrid`, `ChartDriver.foldLanes`
- **Mechanism & Observed failures:**
  1. `foldGrid` sets `inst.logOK = g.vmin > 0`. For a constant grid with `z = 0.25`, `renderGrid` widens `DataMin = g.vmin - 0.5 = -0.25 <= 0` while setting `inst.cm.Scale = colormap.ScaleLogE`, causing `colormap.Config.Normalize` to return `0` everywhere and `colorscale` hover readout (`math.Log10(min)`) to evaluate to `NaN`.
  2. In `foldLanes`, `slotsOfGroup` is allocated with `len(groups)` (not the capped group count), so `if group >= len(slotsOfGroup) { continue }` is never true when series exceed `chartMaxSeries (24)`. Rows belonging to dropped series still run `foldX` and extend `inst.xMin`/`inst.xMax`/`inst.catLabels` with undrawn data.

---

## Found while addressing the above

### 25. `ecdfbands`: bands under-cover between sample points

- **Files:** [ecdfbands.go](../../public/analytics/stats/ecdfbands/ecdfbands.go), [band_method.go](../../public/analytics/stats/ecdfbands/band_method.go)
- **Symbols:** `BandsForGrid`, `BandsForSample`, `bandAtP`, `rankBoundaries`
- **Mechanism:** From the `i`-th sample point on `F_n` is `i/n`; just before it `F_n` is still `(i-1)/n`, while the CDF has already risen to its value there. The upper edge for that order statistic therefore belongs at `(i-1)/n`.
  1. Berk–Jones, equal-precision and higher-criticism calibrated both edges at `i/n`, so their critical values were too small for a band over the line. DKW was calibrated correctly.
  2. `BandsForSample` returned the upper edge calibrated for a sample point as the bound from that point to the next, for every method including DKW.
- **Observed failure:** Simultaneous coverage of a nominal 95 % band, simulated with 40,000 uniform samples per cell and with finding 1 fixed (standard error about 0.1 percentage points):

| Method | n | `BandsForGrid` before | `BandsForGrid` after |
| --- | --- | --- | --- |
| DKW | 30 / 100 / 500 | 95.0 % / 95.0 % / 95.0 % | 95.0 % / 95.0 % / 95.0 % |
| Berk–Jones | 30 / 100 / 500 | 91.3 % / 92.4 % / 93.1 % | 94.8 % / 95.2 % / 95.2 % |
| Equal precision | 30 / 100 / 500 | 92.5 % / 93.4 % / 93.7 % | 95.0 % / 95.2 % / 95.1 % |
| Higher criticism | 30 / 100 / 500 | 91.7 % / 91.8 % / 92.1 % | 94.9 % / 95.1 % / 95.0 % |

  `BandsForSample` was lower for DKW at small `n`: 86.4 % at `n = 10`.
- **Fix:** The calibrated edges are derived from `bandAtP`, the function that also gives the band drawn, with the upper edge one rank earlier. `BandsForSample` returns the edge of the next order statistic. The critical values of the three methods rise (Berk–Jones at `n = 100`, `α = 0.05`: 4.89 to 5.38) and their bands widen accordingly.
