package boxenplot

import (
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/analytics/stats/letterval"
	"github.com/stergiotis/boxer/public/analytics/stats/tdigest"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComputeBoxWidth(t *testing.T) {
	const base = 0.6
	const shrink = 0.85
	require.InDelta(t, base, computeBoxWidth(base, shrink, 2), 1e-12)
	require.InDelta(t, base*shrink, computeBoxWidth(base, shrink, 3), 1e-12)
	require.InDelta(t, base*shrink*shrink, computeBoxWidth(base, shrink, 4), 1e-12)
	// shrink=1 → all boxes same width (Hofmann's constant-width variant).
	require.InDelta(t, base, computeBoxWidth(base, 1.0, 5), 1e-12)
	// Depth 1 (median) is not a box; computeBoxWidth returns base as a
	// sane fallback rather than panicking on uint8 underflow.
	require.InDelta(t, base, computeBoxWidth(base, shrink, 1), 1e-12)
}

func TestPaletteT(t *testing.T) {
	// Single rendered depth (maxDepth==2) collapses to tStart.
	require.InDelta(t, float32(0.2), paletteT(2, 2, 0.2, 0.85), 1e-6)
	// Innermost rendered = tStart, outermost = tEnd, midpoint splits.
	require.InDelta(t, float32(0.2), paletteT(2, 6, 0.2, 0.85), 1e-6)
	require.InDelta(t, float32(0.85), paletteT(6, 6, 0.2, 0.85), 1e-6)
	require.InDelta(t, float32(0.525), paletteT(4, 6, 0.2, 0.85), 1e-6)
}

func TestResolveOutlierMode(t *testing.T) {
	// Pass-through for non-Auto.
	require.Equal(t, OutlierModeNone, resolveOutlierMode(OutlierModeNone, 0, 20))
	require.Equal(t, OutlierModePoints, resolveOutlierMode(OutlierModePoints, 999, 20))
	require.Equal(t, OutlierModeCount, resolveOutlierMode(OutlierModeCount, 0, 20))
	// Auto picks Points when budget is small, Count when large.
	require.Equal(t, OutlierModePoints, resolveOutlierMode(OutlierModeAuto, 5, 20))
	require.Equal(t, OutlierModePoints, resolveOutlierMode(OutlierModeAuto, 19, 20))
	require.Equal(t, OutlierModeCount, resolveOutlierMode(OutlierModeAuto, 20, 20))
	require.Equal(t, OutlierModeCount, resolveOutlierMode(OutlierModeAuto, 1000, 20))
}

func TestFillForDepthIsAlphaApplied(t *testing.T) {
	r := Style{FillAlpha: 0x80}.Resolved()
	packed := r.fillForDepth(2, 6)
	// AAlpha is the low byte of 0xRRGGBBAA.
	assert.Equal(t, uint32(0x80), packed&0xFF)
}

func TestFillForDepthRampOrdering(t *testing.T) {
	// With batlow, t=0 → dark (low luminance), t=1 → light. The
	// luminance of the fill should monotonically *increase* with
	// depth under the default (shallow=dark, deep=light) mapping.
	r := Style{PaletteTStart: 0.0, PaletteTEnd: 1.0}.Resolved()
	const maxDepth = uint8(8)
	var prevL float64
	for d := uint8(2); d <= maxDepth; d++ {
		packed := r.fillForDepth(d, maxDepth)
		rByte := float64((packed >> 24) & 0xFF)
		gByte := float64((packed >> 16) & 0xFF)
		bByte := float64((packed >> 8) & 0xFF)
		L := 0.2126*rByte + 0.7152*gByte + 0.0722*bByte
		if d > 2 {
			assert.GreaterOrEqual(t, L, prevL-1.0,
				"luminance non-monotone at depth %d (L=%v, prevL=%v)", d, L, prevL)
		}
		prevL = L
	}
}

// Paint declares into a detached plot here; the visual check is the
// gallery demo. These cover the pure logic and the early-return paths.

func TestPaintEmptyLevelsIsNoOp(t *testing.T) {
	require.NotPanics(t, func() {
		Paint(implot.NewDetached(), Input{})
	})
	require.NotPanics(t, func() {
		Paint(implot.NewDetached(), Input{Levels: []letterval.LVLevel{}})
	})
}

// TestPaintDeclaresNestedBoxes paints a real letter-value ladder into a
// detached plot (ADR-0267 W19: one frame without a host) and reads the
// crosshair back invalid, since nothing is hovered.
func TestPaintDeclaresNestedBoxes(t *testing.T) {
	d := tdigest.NewTDigest()
	rnd := rand.New(rand.NewSource(5))
	for range 5_000 {
		d.Push(rnd.NormFloat64())
	}
	in := Input{Argument: 1, Levels: letterval.RecommendedLevels(d), Name: "norm"}
	p := implot.NewDetached()
	require.NotPanics(t, func() { Paint(p, in) })
	ch := At(p, in)
	assert.False(t, ch.Valid)
	assert.Equal(t, "norm", ch.Name)
	assert.Equal(t, 1.0, ch.Argument)
	require.NotPanics(t, func() { PaintCrosshair(p, in.Style, ch) })
}

func TestMedianOnlyLevelsCount(t *testing.T) {
	// n < 16 → letterval.RecommendedDepth returns 1 → median only.
	d := tdigest.NewTDigest()
	for i := range 5 {
		d.Push(float64(i))
	}
	levels := letterval.RecommendedLevels(d)
	require.Len(t, levels, 1)
}

func TestBoxWidthClampsShrink(t *testing.T) {
	r := Style{BoxWidth: 1.0, WidthShrink: -0.5}.Resolved()
	require.Greater(t, r.WidthShrink, 0.0)
	r2 := Style{BoxWidth: 1.0, WidthShrink: 2.5}.Resolved()
	require.InDelta(t, 1.0, r2.WidthShrink, 1e-12)
}

// TestResolvedFillsZeroFields pins the zero-value-is-default contract: a
// zero Style resolves to DefaultStyle, and a set field survives.
func TestResolvedFillsZeroFields(t *testing.T) {
	def := DefaultStyle()
	assert.Equal(t, def, Style{}.Resolved())
	other := Style{SeriesName: "renamed", OutlierMode: OutlierModeCount, FillAlpha: 0x40, SnapWindow: 0.25}.Resolved()
	assert.Equal(t, "renamed", other.SeriesName)
	assert.Equal(t, OutlierModeCount, other.OutlierMode)
	assert.Equal(t, uint8(0x40), other.FillAlpha)
	assert.Equal(t, 0.25, other.SnapWindow)
	assert.Equal(t, def.Palette, other.Palette, "an unset field still takes the default")
}

// TestSnapWindowClampsNonPositive: a zero or negative snap window
// would silently match every hover X (At()'s |HoverX - argument|
// check would always succeed); Resolved clamps a negative window to a tiny
// positive epsilon and a zero one to the default.
func TestSnapWindowClampsNonPositive(t *testing.T) {
	r0 := Style{}.Resolved()
	rNeg := Style{SnapWindow: -1.5}.Resolved()
	assert.Equal(t, 0.5, r0.SnapWindow, "zero takes the default")
	assert.Greater(t, rNeg.SnapWindow, 0.0)
	assert.Less(t, rNeg.SnapWindow, 1e-6)
}

// TestFindContainingLevelInnermost verifies the innermost-wins rule:
// LV depths are nested with monotonically widening spreads (depth 2 =
// IQR, depth 3 = wider, …), so a y inside the IQR is also inside
// every deeper level; findContainingLevel must return the SMALLEST
// containing depth — the visual ring the reader's eye picks out as
// "the cursor's box".
func TestFindContainingLevelInnermost(t *testing.T) {
	// Three nested rings: depth 2 ⊂ depth 3 ⊂ depth 4.
	levels := []letterval.LVLevel{
		{Depth: 1, LowerValue: 0, UpperValue: 0},
		{Depth: 2, LowerQ: 0.25, UpperQ: 0.75, LowerValue: -1, UpperValue: +1, TailCount: 25},
		{Depth: 3, LowerQ: 0.125, UpperQ: 0.875, LowerValue: -2, UpperValue: +2, TailCount: 12},
		{Depth: 4, LowerQ: 0.0625, UpperQ: 0.9375, LowerValue: -3, UpperValue: +3, TailCount: 6},
	}
	// Centre — innermost wins (depth 2), not the deeper rings that
	// also contain 0.
	lv := findContainingLevel(levels, 0)
	require.NotNil(t, lv)
	assert.Equal(t, uint8(2), lv.Depth)
	assert.Equal(t, -1.0, lv.LowerValue)
	assert.Equal(t, +1.0, lv.UpperValue)
	// Ring between depth 2 and depth 3.
	lv = findContainingLevel(levels, 1.5)
	require.NotNil(t, lv)
	assert.Equal(t, uint8(3), lv.Depth)
	assert.Equal(t, -2.0, lv.LowerValue)
	assert.Equal(t, +2.0, lv.UpperValue)
	// Outermost ring.
	lv = findContainingLevel(levels, -2.5)
	require.NotNil(t, lv)
	assert.Equal(t, uint8(4), lv.Depth)
	// Outside every box → nil.
	assert.Nil(t, findContainingLevel(levels, 5))
	// NaN y → nil (defensive; cached hover may carry NaN on first frames).
	assert.Nil(t, findContainingLevel(levels, math.NaN()))
}

// TestFindContainingLevelIgnoresMedianSentinel: depth-1 entries are
// the median sentinel (LowerValue == UpperValue, a single point);
// even when y exactly matches the median, findContainingLevel must
// fall through to depth 2, since a "depth 1" box would be a degenerate
// zero-width region — not the affordance the reader is hovering over.
func TestFindContainingLevelIgnoresMedianSentinel(t *testing.T) {
	levels := []letterval.LVLevel{
		{Depth: 1, LowerValue: 0.5, UpperValue: 0.5},
		{Depth: 2, LowerQ: 0.25, UpperQ: 0.75, LowerValue: 0.25, UpperValue: 0.75, TailCount: 50},
	}
	lv := findContainingLevel(levels, 0.5)
	require.NotNil(t, lv)
	assert.Equal(t, uint8(2), lv.Depth)
	assert.Equal(t, 0.25, lv.LowerValue)
	assert.Equal(t, 0.75, lv.UpperValue)
}

// TestDeepestLevel: end-of-slice extraction for the deepest entry the
// "outside-boxes" status-line branch reports against.
func TestDeepestLevel(t *testing.T) {
	assert.Nil(t, deepestLevel(nil))
	assert.Nil(t, deepestLevel([]letterval.LVLevel{
		{Depth: 1, TailCount: 100},
	}))
	levels := []letterval.LVLevel{
		{Depth: 1, TailCount: 100},
		{Depth: 2, TailCount: 50, LowerValue: -1, UpperValue: 1},
		{Depth: 3, TailCount: 25, LowerValue: -2, UpperValue: 2},
		{Depth: 4, TailCount: 12, LowerValue: -3, UpperValue: 3},
	}
	deepest := deepestLevel(levels)
	require.NotNil(t, deepest)
	assert.Equal(t, uint8(4), deepest.Depth)
	assert.Equal(t, int64(12), deepest.TailCount)
	assert.Equal(t, -3.0, deepest.LowerValue)
}

// TestRecoverN verifies sample-size recovery from the shallowest
// non-median LV's TailCount. The depth-2 inversion is exact when n is
// divisible by 4 and otherwise off by < 4; the fallback path is the
// depth-1 sentinel (TailCount ≈ n/2).
func TestRecoverN(t *testing.T) {
	// n=10_000, exact divisibility by 4 → recovered to the unit.
	levels := []letterval.LVLevel{
		{Depth: 1, TailCount: 5000},
		{Depth: 2, TailCount: 2500},
		{Depth: 3, TailCount: 1250},
	}
	assert.Equal(t, int64(10_000), recoverN(levels))
	// n=10_001 → depth 2 floor truncates to 2500 → recovered to 10_000
	// (off by 1, within < 2^2 = 4 of the true value).
	levels = []letterval.LVLevel{
		{Depth: 1, TailCount: 5000},
		{Depth: 2, TailCount: 2500},
	}
	assert.Equal(t, int64(10_000), recoverN(levels))
	// Median-only fallback (small-n boxenplot case): doubles depth-1's
	// TailCount as the best available approximation.
	levels = []letterval.LVLevel{
		{Depth: 1, TailCount: 3},
	}
	assert.Equal(t, int64(6), recoverN(levels))
	// Empty.
	assert.Equal(t, int64(0), recoverN(nil))
}

// TestWithAlphaReplacesLowByte mirrors the matching ecdf test;
// PaintCrosshair relies on alpha-substitution to dim the annotation
// colour without otherwise touching the RGB channels.
func TestWithAlphaReplacesLowByte(t *testing.T) {
	assert.Equal(t, uint32(0x11223380), withAlpha(0x112233FF, 0x80))
	assert.Equal(t, uint32(0xAABBCC00), withAlpha(0xAABBCC55, 0x00))
}

func TestMonotonicNestingInRenderedSpread(t *testing.T) {
	// The widget reads LV levels; the nesting invariant comes from the
	// letterval package (tested there). This is a lightweight sanity
	// check that letterval + tdigest still produces nested ranges in
	// the pipeline boxenplot consumes.
	rnd := rand.New(rand.NewSource(31))
	d := tdigest.NewTDigest()
	for range 50_000 {
		d.Push(rnd.NormFloat64())
	}
	levels := letterval.Levels(d, 6)
	require.Len(t, levels, 6)
	for i := 1; i < len(levels); i++ {
		assert.LessOrEqual(t, levels[i].LowerValue, levels[i-1].LowerValue)
		assert.GreaterOrEqual(t, levels[i].UpperValue, levels[i-1].UpperValue)
	}
	// Median is consistent across depths if levels are well-formed —
	// depth 1 lower = upper = median.
	assert.False(t, math.IsNaN(levels[0].LowerValue))
	assert.InDelta(t, levels[0].LowerValue, levels[0].UpperValue, 1e-12)
}

// TestFormatStatusLineTerse pins the compact single line: "" when
// invalid, and the box's reading when valid.
func TestFormatStatusLineTerse(t *testing.T) {
	assert.Equal(t, "", Crosshair{Valid: false}.Sentence())
	assert.Equal(t, "lat: the middle 50% of about 100 values lie between 10 and 20. About 25 lie beyond each end. Median 15.",
		Crosshair{
			Valid: true, Name: "lat", Argument: 1, PlotY: 15, TotalN: 100, Median: 15,
			Depth: 2, DepthLowerQ: 0.25, DepthUpperQ: 0.75,
			DepthLow: 10, DepthHigh: 20, DepthTailCount: 25,
		}.Sentence())
}

// The explaining readout reads the hovered box, with the caller's count
// and value format where they are given.
func TestFormatVerboseInsideBox(t *testing.T) {
	ch := Crosshair{
		Valid: true, Name: "lat", PlotY: 15, TotalN: 12345, TotalNKnown: true, Median: 15,
		Depth: 5, DepthLowerQ: 0.03125, DepthUpperQ: 0.96875,
		DepthLow: 10, DepthHigh: 20000, DepthTailCount: 385,
	}
	assert.Equal(t, []string{
		"lat: the middle 93.75% of the 12,345 values lie between 10 and 20,000.",
		"About 385 lie beyond each end. Median 15.",
	}, formatVerbose(ch))
	ch.Format = func(v float64) string { return strconv.FormatFloat(v, 'f', 0, 64) + " ms" }
	assert.Contains(t, formatVerbose(ch)[0], "between 10 ms and 20000 ms")
}

// Past the last box the readout names the tail and its share, on the side
// the cursor is on.
func TestFormatVerboseOutsideBox(t *testing.T) {
	ch := Crosshair{
		Valid: true, Name: "lat", PlotY: 40, TotalN: 100, Median: 15,
		Depth: 0, MaxDepth: 3, MaxDepthLow: 5, MaxDepthHigh: 30, MaxDepthTailCount: 12,
	}
	assert.Equal(t, []string{
		"lat at 40: above the last box, so among the largest 12.5% of about 100 values.",
		"About 12 lie beyond each end of the last box (5 to 30). Median 15.",
	}, formatVerbose(ch))
	ch.PlotY = 1
	assert.Contains(t, formatVerbose(ch)[0], "below the last box, so among the smallest 12.5%")
}

// Before anything is hovered the readout explains the marks, in as many rows
// as it takes when something is.
func TestFormatVerboseExplainsTheMarks(t *testing.T) {
	joined := strings.Join(formatVerbose(Crosshair{Valid: false}), "\n")
	assert.Contains(t, joined, "middle half")
	assert.Contains(t, joined, "median")
	assert.Contains(t, joined, "Hover a box")
	assert.Len(t, formatVerbose(Crosshair{Valid: false}), VerboseReadoutLineCount)
}

// Each depth's share is told apart from the next one's and from everything.
func TestFormatPercentTellsDepthsApart(t *testing.T) {
	seen := map[string]bool{"100%": true}
	for d := 2; d <= int(letterval.MaxDepth); d++ {
		s := formatPercent(1 - 2*math.Ldexp(1, -d))
		assert.False(t, seen[s], "depth %d prints %s again", d, s)
		seen[s] = true
	}
	assert.Equal(t, "50%", formatPercent(0.5))
	assert.Equal(t, "87.5%", formatPercent(0.875))
}

// A hue fades towards the ground with depth, so the middle half stands out
// and the tails recede.
func TestHueFadesWithDepth(t *testing.T) {
	hue := styletokens.QualitativeCycle(1).AsHex()
	st := Style{Hue: color.Hex(hue)}.Resolved()
	bg := styletokens.NeutralBgSurface.AsHex()
	dist := func(a, b uint32) (d float64) {
		for shift := 8; shift <= 24; shift += 8 {
			d += math.Abs(float64((a>>shift)&0xFF) - float64((b>>shift)&0xFF))
		}
		return
	}
	prev := dist(hue, bg)
	for d := uint8(2); d <= 9; d++ {
		cur := dist(st.fillForDepth(d, 9), bg)
		assert.Less(t, cur, prev, "depth %d", d)
		assert.Equal(t, uint32(0xFF), st.fillForDepth(d, 9)&0xFF, "a box covers the ones behind it")
		prev = cur
	}
	assert.Positive(t, prev, "the outermost box is still told from the ground")
}

// A value inside the last box is not an outlier, and is not drawn as one.
func TestValuesBeyond(t *testing.T) {
	assert.Equal(t, []float64{1, 9}, valuesBeyond([]float64{1, 2, 5, 8, 9}, 2, 8))
}
