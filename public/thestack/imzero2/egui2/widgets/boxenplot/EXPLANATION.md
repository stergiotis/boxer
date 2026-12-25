---
type: explanation
audience: package maintainer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# boxenplot — Explanation

`boxenplot` is the imzero2 widget that renders a letter-value plot
(Hofmann, Wickham & Kafadar 2017) — boxplot's tail-aware generalisation
suited to dashboards with thousands to millions of points per group.

## Composition

The widget sits on top of three components that own their own
EXPLANATION docs:

- **`boxer/public/analytics/stats/letterval`** — the LV math + the
  `QuantileOracle` interface this widget consumes. Owns the depth
  ladder and the outlier budget.
- **`boxer/public/analytics/stats/tdigest`** — the production
  streaming oracle. Any oracle works (exact sort, ClickHouse
  pushdown), but t-digest's tail-biased accuracy is the right
  match for LV's tail-heavy quantile pattern.
- **`widgets/implot`** — the plot the marks are declared into
  (`Boxes`, `Scatter`, `Custom`).

The widget itself is a thin shaping layer: it picks per-depth widths
and fill colours, decides how to render outliers, and says in words
what the hovered box holds.

## Rendering model

For each `Paint(p, in)` call:

1. **Skip depth 1.** It is the degenerate "median = single value"
   sentinel; no box exists. The median is drawn as a line of its own
   across the innermost box (`MedianStroke`).
2. **Draw depths maxDepth..2, deepest first.** Every box covers the
   ones behind it, so the middle half of the values is a whole box and
   each deeper one shows only where it reaches past it. In the other
   order the rarest tail would lie over everything. Width tapers with
   depth via `base · shrink^(depth-2)`.
3. **Colour.** With `Style.Hue` a column has one colour, fading into
   the plot's ground with depth: columns can be told apart, and match
   the same distribution in another view, and the tails recede in light
   and dark themes alike. Without it the fill samples the IDS
   sequential palette from `PaletteTStart` (innermost) to `PaletteTEnd`.
4. **Resolve outlier mode.** If Auto, compare the deepest tail count
   (analytical or caller-supplied) against `OutlierAutoThreshold`:
   below → `Points`, at/above → `Count`.
5. **Render outliers.**
   - **Points**: each value in `extremes` that lies past the deepest box
     becomes one scatter point at `(argument, value)`. Caller is
     responsible for sampling — typically a parallel top-K + bottom-K
     tracker maintained alongside the digest, since a quantile sketch
     alone cannot return individual extreme values.
   - **Count**: `+N` labels just past the lower and upper edges
     of the deepest box (N from `Input.TailCount` if known, else the
     analytical `deepest.TailCount`). The label colour is
     `AnnotationColor` (`NeutralTextSecondary` by default).

## Why the analytical tail count is the default

`letterval.LVLevel.TailCount` is `⌊n · 2⁻ᵏ⌋` — the *expected* count
in each tail of LV depth k. It is by construction, not measurement:
the LV depth was chosen precisely so this tail has at least
`MinTailCount` observations.

For typical streaming use this is the right number to display. The
override (`Input.TailCount` with `TailCountKnown`) is there for callers who count
extreme observations independently — e.g. they keep a top-K tracker
and want to display the true observed count rather than the
expected one. The two will agree to within `√n / 2^k` for a
well-behaved distribution.

## Why widths shrink with depth (default)

Hofmann's paper offers both constant-width and decreasing-width
variants. Default `shrink = 0.85` produces a soft taper (seaborn's
convention): the IQR box is widest, deeper boxes narrower. This
reflects the certainty asymmetry — the IQR estimates are based on
~n/4 observations, the deepest LV on ~MinTailCount, so reading
"inner = more reliable" is the visual cue.

`shrink = 1.0` switches to constant width (Hofmann's other variant);
useful when the boxenplot is overlaid on raw points and varying
widths would conflict with the points' visual rhythm.

## Cursor crosshair + status line

Live cursor inspection is wired through the same three-call pattern
the `ecdf` widget uses, so callers familiar with one can lift the
scaffold across to the other without re-learning the contract.

1. `boxenplot.At(p, in) Crosshair` — reads the plot's hover position,
   one frame behind. `Valid` is true when the hover is within the
   resolved `SnapWindow` (default 0.5) of `in.Argument`. For
   multi-distribution plots the caller iterates and keeps the last
   `Valid` Crosshair the loop produces — at most one distribution
   claims any given hover because the snap window is half the
   argument-axis spacing.
2. `boxenplot.PaintCrosshair(p, style, ch)` — outlines the box the
   readout describes. Past every box it draws a vertical line at
   `ch.Argument` instead: at the distribution's centre and not at the
   cursor, so that a hover reads as "this column".
3. `boxenplot.WriteStatusLine(ch)` — one `Small()`/`Weak()` row that
   says what the box holds: the share of the values between its ends,
   how many lie past each end, and the median. Past the last box it
   says which tail the cursor is in and how small a share that is.
   `Crosshair.Sentence` is the text alone, for a host with a line of its
   own. The letter-value depth is not named: it indexes the share, and
   the share is what a reader wants. It stays on `Crosshair` for hosts
   that key on it.

`boxenplot.WriteStatusLineVerbose(ch)` always emits
`VerboseReadoutLineCount` rows, so that a hover does not move the host's
layout. Unhovered, they say how to read the marks, since few readers
have met a letter-value plot. (`ecdf` is symmetric the other way:
`WriteStatusLine` is its verbose default and `WriteStatusLineTerse` the
one-liner.)

The number of values is `Input.N` where the caller gives it. Otherwise it
is recovered from the shallowest box's tail count (`n ≈ TailCount · 2ᵈ`),
which is short by less than `2ᵈ`, and the readout says "about".

The "smallest containing depth" rule (see `findContainingDepth`)
exploits LV's nesting invariant: depth 2 (IQR) is the innermost
ring; deeper depths widen monotonically. The smallest depth whose
`[LowerValue, UpperValue]` interval contains `HoverY` is the
visual ring the reader's eye picks out as "the cursor's box", so
that is what the status line names — even though every deeper ring
trivially contains the same point.

## Trade-offs

- **The widget owns the marks only.** It does not own the plot, the
  axis ticks, or the legend. Several `Paint` calls with different
  `Argument` values give columns side by side in one plot.
- **No widget state.** Each `Paint` is a function of (config,
  levels, extremes). The `Crosshair` returned by `At` is a plain
  value the caller owns — adding it did not introduce per-renderer
  state, so the widget keeps its value-receiver pattern that
  matches `fieldview` / `errorview`.

## Further reading

- Hofmann, H., Wickham, H., & Kafadar, K. (2017). *Letter-value
  plots: Boxplots for large data*. JCGS 26(3), 469–477.
- Upstream LV math: [letterval EXPLANATION](https://pkg.go.dev/github.com/stergiotis/boxer/public/analytics/stats/letterval).
- Upstream sketch: [tdigest EXPLANATION](https://pkg.go.dev/github.com/stergiotis/boxer/public/analytics/stats/tdigest).
- IDS palette tokens: `src/go/public/keelson/designsystem/styletokens/data_encoding_api.go` (ADR-0031 §SD3).
