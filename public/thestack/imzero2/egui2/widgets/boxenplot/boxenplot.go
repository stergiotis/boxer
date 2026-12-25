// Package boxenplot is a painter helper (ADR-0267) for letter-value
// (Hofmann, Wickham & Kafadar 2017) plots. It composes:
//
//   - boxer/public/analytics/stats/letterval — LV math + oracle
//   - boxer/public/analytics/stats/tdigest   — streaming quantile source
//   - the implot port's Boxes / Scatter / Custom items — rendering
//     (ADR-0149 SD7)
//
// The helper takes no widget ids and holds no state: [Paint] declares one
// nested letter-value box series plus optional outlier scatter / text
// annotations into the host's open *implot.Plot (between Begin and End),
// from an [Input] whose [Style] fields are zero for the defaults
// [DefaultStyle] resolves. A host that draws several distributions into one
// plot calls Paint once per distribution with the same Style.
package boxenplot

import (
	"fmt"
	"math"

	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/analytics/stats/letterval"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// OutlierModeE controls how observations beyond the deepest rendered
// LV level are visualised.
type OutlierModeE uint8

const (
	// OutlierModeAuto picks Points or Count based on the analytical
	// budget (per-tail expected count) against OutlierAutoThreshold.
	// Below threshold → Points; at/above → Count.
	OutlierModeAuto OutlierModeE = iota
	// OutlierModeNone draws nothing beyond the deepest box.
	OutlierModeNone
	// OutlierModePoints draws each value in the extremes slice that lies
	// beyond the deepest box as a point at (argument, value). Caller must
	// supply the extremes (e.g. K-smallest and K-largest tracked alongside
	// the digest).
	OutlierModePoints
	// OutlierModeCount draws a "+N" annotation below and above the deepest
	// box, where N is the per-tail expected count.
	OutlierModeCount
)

// Style is the appearance of a letter-value plot. A zero field takes the
// value [DefaultStyle] resolves for it; [Style.Resolved] returns the style
// with every default filled in.
type Style struct {
	// OutlierMode selects the outlier-rendering strategy; see OutlierModeE.
	// The zero value is OutlierModeAuto.
	OutlierMode OutlierModeE
	// OutlierAutoThreshold is the per-tail observation count at which Auto
	// mode switches from Points (small counts) to Count (large). 0 → 20.
	OutlierAutoThreshold int64
	// Palette is the IDS sequential data-encoding palette for the per-depth
	// fills. The zero value takes [styletokens.SequentialDefault], which
	// honours the IDS_PALETTE_SEQUENTIAL environment.
	Palette styletokens.SequentialE
	// PaletteTStart / PaletteTEnd clamp the t ∈ [0, 1] range sampled from the
	// palette. Both zero → (0.20, 0.85), or (0.10, 0.95) under
	// AccessibilityHighContrast, avoiding the extreme dark/light ends.
	//
	// When the resolved palette ramps in the opposite direction to batlow
	// (white→black; only SequentialGrayC) fillForDepth swaps the range so
	// "deep=light, shallow=dark" reads consistently across presets.
	PaletteTStart float32
	PaletteTEnd   float32
	// Hue, when set, takes the place of the palette: every box is this one
	// colour, faded towards the plot's ground with depth. The column then has
	// one colour, which can be the one its distribution has elsewhere (a
	// legend, a chip, another view), and the rare tails recede in every theme.
	Hue color.Color
	// FillAlpha is the alpha applied to every per-depth fill. 0 → 0xFF: a box
	// covers the deeper ones behind it, and a translucent one mixes their
	// colours into its own.
	FillAlpha uint8
	// Stroke and StrokeWidth are the box outline. Zero → the Hue where there
	// is one, NeutralBorderDefault otherwise, at 1.0 px.
	Stroke      color.Color
	StrokeWidth float32
	// MedianStroke and MedianStrokeWidth draw the median across the innermost
	// box. Zero → NeutralTextExtreme at 2 px.
	MedianStroke      color.Color
	MedianStrokeWidth float32
	// AnnotationColor colours the "+N" outlier-count labels and the outlier
	// scatter points. Zero → NeutralTextSecondary.
	AnnotationColor color.Color
	// BoxWidth is the depth-2 (innermost LV) box width in argument-axis units
	// and WidthShrink the per-depth multiplier: each successive box is
	// BoxWidth × WidthShrink^(depth-2) wide. Zero → 0.6 and 0.85; a shrink
	// above 1 is clamped to 1 (Hofmann's constant-width convention).
	BoxWidth    float64
	WidthShrink float64
	// SeriesName is the legend label for the box series; "" → "boxen".
	// NoLegend suppresses every legend entry the helper emits.
	SeriesName string
	NoLegend   bool
	// SnapWindow is the half-width (argument-axis units) within which [At]
	// claims a hover for a distribution. 0 → 0.5, which matches unit-spaced
	// arguments and selects the nearest distribution by construction. A
	// negative value is clamped to a small positive epsilon so At never
	// matches everywhere.
	SnapWindow float64
}

// Input is one distribution to paint: the Style and where and what.
type Input struct {
	Style
	// Argument is the x position (the column) of this distribution.
	Argument float64
	// Levels are from letterval.RecommendedLevels(oracle) or
	// letterval.Levels(oracle, maxDepth). Empty paints nothing; a single
	// depth-1 entry paints the median marker alone.
	Levels []letterval.LVLevel
	// Extremes are raw extreme values for OutlierModePoints — both tails in
	// one slice, treated as opaque points. Ignored by the other modes.
	Extremes []float64
	// TailCount is an explicit per-tail outlier count for the Count / Auto
	// modes, used when TailCountKnown is set; otherwise the deepest level's
	// analytical estimate is drawn. Set it when the caller tracks the true
	// count (a top-K plus a counter).
	TailCount      int64
	TailCountKnown bool
	// Name is the distribution's display name in [Crosshair.Name]; "" takes
	// the resolved SeriesName.
	Name string
	// N is the number of values the distribution summarises, for the readout.
	// 0 recovers it from the levels, which is exact only up to rounding, and
	// the readout then says "about".
	N int64
	// Format renders a value of the value axis in the readout; nil prints
	// about four significant digits with thousands separated.
	Format func(float64) string
}

// DefaultStyle is the style a zero [Style] resolves to, with the palette
// range read from the styletokens accessibility preset
// (IDS_ACCESSIBILITY) so a typical caller never touches palette plumbing.
func DefaultStyle() (st Style) {
	access := styletokens.AccessibilityFromEnv()
	tStart, tEnd := float32(0.20), float32(0.85)
	if access == styletokens.AccessibilityHighContrast {
		tStart, tEnd = 0.10, 0.95
	}
	st = Style{
		OutlierMode:          OutlierModeAuto,
		OutlierAutoThreshold: 20,
		Palette:              styletokens.SequentialDefault(),
		PaletteTStart:        tStart,
		PaletteTEnd:          tEnd,
		FillAlpha:            0xFF,
		Stroke:               color.Hex(styletokens.NeutralBorderDefault.AsHex()),
		StrokeWidth:          1.0,
		MedianStroke:         color.Hex(styletokens.NeutralTextExtreme.AsHex()),
		MedianStrokeWidth:    2,
		AnnotationColor:      color.Hex(styletokens.NeutralTextSecondary.AsHex()),
		BoxWidth:             0.6,
		WidthShrink:          0.85,
		SeriesName:           "boxen",
		SnapWindow:           0.5,
	}
	return
}

// Resolved returns st with every zero field replaced by its default and
// the clamps applied.
func (st Style) Resolved() (out Style) {
	def := DefaultStyle()
	out = st
	if out.OutlierAutoThreshold == 0 {
		out.OutlierAutoThreshold = def.OutlierAutoThreshold
	}
	if out.Palette == 0 {
		out.Palette = def.Palette
	}
	if out.PaletteTStart == 0 && out.PaletteTEnd == 0 {
		out.PaletteTStart, out.PaletteTEnd = def.PaletteTStart, def.PaletteTEnd
	}
	if out.FillAlpha == 0 {
		out.FillAlpha = def.FillAlpha
	}
	if out.Stroke == (color.Color{}) && out.Hue != (color.Color{}) {
		out.Stroke = out.Hue // in a small plot the outlines are most of what shows
	}
	if out.Stroke == (color.Color{}) {
		out.Stroke = def.Stroke
	}
	if out.StrokeWidth == 0 {
		out.StrokeWidth = def.StrokeWidth
	}
	if out.MedianStroke == (color.Color{}) {
		out.MedianStroke = def.MedianStroke
	}
	if out.MedianStrokeWidth == 0 {
		out.MedianStrokeWidth = def.MedianStrokeWidth
	}
	if out.AnnotationColor == (color.Color{}) {
		out.AnnotationColor = def.AnnotationColor
	}
	if out.BoxWidth == 0 {
		out.BoxWidth = def.BoxWidth
	}
	switch {
	case out.WidthShrink == 0:
		out.WidthShrink = def.WidthShrink
	case out.WidthShrink < 0:
		out.WidthShrink = 0.01
	case out.WidthShrink > 1:
		out.WidthShrink = 1
	}
	if out.SeriesName == "" {
		out.SeriesName = def.SeriesName
	}
	switch {
	case out.SnapWindow == 0:
		out.SnapWindow = def.SnapWindow
	case out.SnapWindow < 0:
		out.SnapWindow = 1e-9
	}
	return
}

// seriesName is the legend label, or "" under NoLegend.
func (st Style) seriesName() string {
	if st.NoLegend {
		return ""
	}
	return st.SeriesName
}

// Paint declares the boxenplot items for one distribution into the host's
// open plot: the letter-value boxes as one Boxes series, the median, then the
// outliers as the resolved mode asks. The deepest box is painted first and
// the innermost last, so the middle half of the values is a whole box and
// each deeper one shows where it reaches past it. Everything has the one
// legend entry. Empty Levels paint nothing; a single depth-1 level paints the
// median marker alone. [PaintCrosshair] outlines the box [At] matched.
func Paint(p *implot.Plot, in Input) {
	inst := in.Style.Resolved()
	levels, argument, extremes := in.Levels, in.Argument, in.Extremes
	if len(levels) == 0 {
		return
	}

	medianValue := medianFromLevels(levels)

	// Only depth 1 (median) available → draw a single marker, skip boxes.
	if len(levels) == 1 {
		inst.emitMedianMarker(p, argument, medianValue)
		return
	}

	deepest := levels[len(levels)-1]
	// Skip any leading depth-1 entries (the median sentinel) from the
	// box list; the standard letterval.Levels output has exactly one,
	// but hand-crafted inputs may have none or multiple.
	boxes := levels
	for len(boxes) > 0 && boxes[0].Depth < 2 {
		boxes = boxes[1:]
	}
	n := len(boxes)
	if n == 0 {
		inst.emitMedianMarker(p, argument, medianValue)
		return
	}

	maxDepth := deepest.Depth

	arguments := make([]float64, n)
	q1s := make([]float64, n)
	medians := make([]float64, n)
	q3s := make([]float64, n)
	wmins := make([]float64, n)
	wmaxs := make([]float64, n)
	widths := make([]float64, n)
	fills := make([]uint32, n)

	for i := range boxes {
		lv := boxes[n-1-i]
		arguments[i] = argument
		q1s[i] = lv.LowerValue
		medians[i] = math.NaN() // the median has a stroke of its own below
		q3s[i] = lv.UpperValue
		wmins[i] = lv.LowerValue
		wmaxs[i] = lv.UpperValue
		widths[i] = computeBoxWidth(inst.BoxWidth, inst.WidthShrink, lv.Depth)
		fills[i] = inst.fillForDepth(lv.Depth, maxDepth)
	}

	// Whiskers coincide with the box edges here, so only the rects draw.
	p.Boxes(inst.seriesName(), arguments, q1s, medians, q3s, wmins, wmaxs,
		widths, fills, inst.Stroke.Literal(), inst.StrokeWidth)
	inst.emitMedianLine(p, argument, medianValue, computeBoxWidth(inst.BoxWidth, inst.WidthShrink, boxes[0].Depth))

	tailCount := deepest.TailCount
	if in.TailCountKnown {
		tailCount = in.TailCount
	}
	lo, hi := deepest.LowerValue, deepest.UpperValue
	mode := resolveOutlierMode(inst.OutlierMode, tailCount, inst.OutlierAutoThreshold)
	switch mode {
	case OutlierModePoints:
		beyond := valuesBeyond(extremes, lo, hi)
		for _, v := range beyond {
			lo, hi = min(lo, v), max(hi, v)
		}
		inst.emitOutlierPoints(p, argument, beyond)
	case OutlierModeCount:
		inst.emitOutlierCount(p, argument, deepest, tailCount)
	}
	// Auto-fit ends at the outermost mark's centre, which cuts it in half.
	margin := fitMargin * (hi - lo)
	p.IncludeY(lo - margin)
	p.IncludeY(hi + margin)
}

// fitMargin is the room the auto-fit leaves past a column's outermost mark,
// as a share of the column's extent.
const fitMargin = 0.05

// emitMedianLine draws the median across the innermost box.
func (inst Style) emitMedianLine(p *implot.Plot, argument, median, width float64) {
	p.Custom(inst.seriesName(), func(d implot.DrawCtx) {
		y := d.T.PxY(median)
		c.PaintLine(d.T.PxX(argument-width/2), y, d.T.PxX(argument+width/2), y,
			inst.MedianStroke, inst.MedianStrokeWidth).Send()
	})
}

// emitMedianMarker draws a single scatter point when only depth-1 LV
// (the median) is available — small-n case where no boxes are
// statistically meaningful.
func (inst Style) emitMedianMarker(p *implot.Plot, argument, median float64) {
	p.SetNextColor(inst.AnnotationColor.Literal())
	p.Scatter(inst.seriesName(), []float64{argument}, []float64{median}, implot.MarkerCircle, 3)
}

func (inst Style) emitOutlierPoints(p *implot.Plot, argument float64, extremes []float64) {
	if len(extremes) == 0 {
		return
	}
	xs := make([]float64, len(extremes))
	for i := range xs {
		xs[i] = argument
	}
	ys := make([]float64, len(extremes))
	copy(ys, extremes)
	p.SetNextColor(inst.AnnotationColor.Literal())
	p.Scatter(inst.seriesName(), xs, ys, implot.MarkerCircle, 2.5)
}

func (inst Style) emitOutlierCount(p *implot.Plot, argument float64, deepest letterval.LVLevel, perTailCount int64) {
	if perTailCount <= 0 {
		return
	}
	label := "+" + humanize.Comma(perTailCount)
	p.Custom(inst.seriesName(), func(d implot.DrawCtx) {
		x := d.T.PxX(argument)
		c.PaintText(x, d.T.PxY(deepest.UpperValue)-countGapPx, 1, 2, label, countFontSize, inst.AnnotationColor).Send()
		c.PaintText(x, d.T.PxY(deepest.LowerValue)+countGapPx, 1, 0, label, countFontSize, inst.AnnotationColor).Send()
	})
}

const (
	countGapPx    = 2
	countFontSize = 11
)

// fillForDepth maps an LV depth to its RGBA-packed fill colour. The
// innermost rendered depth (2) is sampled at paletteTStart (darker
// batlow), the outermost (maxDepth) at paletteTEnd (lighter) — a
// "shallow=dark, deep=light" gradient that mirrors Hofmann's
// shading convention.
//
// Crameri's grayC ramps white→black (opposite of batlow's dark→light),
// so when the resolved palette is grayC we swap the t-range to keep
// the Hofmann reading consistent across all palettes — toggling the
// IDS_ACCESSIBILITY preset must not silently flip "deep=light" to
// "deep=dark".
//
// With a Hue the boxes are that colour, mixed with the plot's ground from
// hueInner for the innermost box to hueOuter for the outermost.
func (inst Style) fillForDepth(depth, maxDepth uint8) uint32 {
	if inst.Hue != (color.Color{}) {
		k := paletteT(depth, maxDepth, hueInner, hueOuter)
		return (mixRGB(styletokens.NeutralBgSurface.AsHex(), inst.Hue.Literal(), k) &^ 0xFF) | uint32(inst.FillAlpha)
	}
	tStart, tEnd := inst.PaletteTStart, inst.PaletteTEnd
	if paletteIsWhiteToBlack(inst.Palette) {
		tStart, tEnd = tEnd, tStart
	}
	t := paletteT(depth, maxDepth, tStart, tEnd)
	rgba := styletokens.Sequential(inst.Palette, t)
	// Straight 0xRRGGBBAA — the Rust unpacker
	// (interpreter.rs::color32_from_rgba_u32) calls
	// Color32::from_rgba_unmultiplied, so egui handles the
	// pre-multiplication. No Go-side scaling needed.
	packed := (uint32(rgba.R) << 24) | (uint32(rgba.G) << 16) | (uint32(rgba.B) << 8) | uint32(inst.FillAlpha)
	return packed
}

// paletteIsWhiteToBlack identifies sequential palettes whose upstream
// LUT direction is reversed relative to batlow's "low=dark, high=light"
// convention. Currently only Crameri's grayC.
func paletteIsWhiteToBlack(p styletokens.SequentialE) bool {
	return p == styletokens.SequentialGrayC
}

// Crosshair captures the cursor position over a boxenplot's Plot block
// and every derived statistic needed to interpret a hovered letter-
// value box: the matched distribution's series name and argument, the
// recovered sample size and median, the innermost LV depth whose box
// contains the hover Y (plus that depth's quantile range, value
// bounds, and analytical per-tail count), and the deepest LV's bounds
// and tail count so a cursor outside every drawn box is still placed
// relative to the outermost ring.
//
// Valid is false when no hover information is currently available —
// the cursor is outside the plot, the cached hover refers to a
// different plot id, or no distribution claimed the hover via At() this
// frame.
//
// Crosshair is intentionally analogous to ecdf.Crosshair so callers
// already familiar with the ECDF pattern (At → Render → PaintCrosshair
// → End → WriteStatusLine) can lift the same scaffold
// across the two widgets without re-learning the contract.
type Crosshair struct {
	Valid bool

	// Raw hover position in plot-data coordinates.
	PlotX float64
	PlotY float64

	// Distribution context. TotalN is recovered from the levels slice
	// via the shallowest non-median LV (TailCount = floor(n · 2⁻ᵈ));
	// the recovery is exact for samples whose n is divisible by 2ᵈ and
	// otherwise off by < 2ᵈ — fine for a human-readable readout.
	Argument float64
	Name     string
	Median   float64
	TotalN   int64
	// TotalNKnown says TotalN is the caller's count (Input.N) and not the
	// recovered one.
	TotalNKnown bool
	// Format is Input.Format, for the readout.
	Format func(float64) string

	// Innermost LV box containing PlotY. Depth==0 signals "outside every
	// drawn box" — PlotY is in the tail beyond the deepest ring; the
	// remaining Depth* fields are zero/NaN in that case.
	Depth          uint8
	DepthLowerQ    float64
	DepthUpperQ    float64
	DepthLow       float64
	DepthHigh      float64
	DepthTailCount int64

	// Deepest LV in the distribution. Always populated when Valid so
	// the status line can describe where PlotY sits relative to the
	// outermost ring even when no box contains it.
	MaxDepth          uint8
	MaxDepthLow       float64
	MaxDepthHigh      float64
	MaxDepthTailCount int64
}

// At returns the Crosshair for the distribution in describes, using the
// plot's own hover state (one frame behind, like every register read).
//
// Crosshair.Valid is true when the plot area is hovered and
// |hoverX - in.Argument| ≤ the resolved SnapWindow. The typical caller
// loops over its distributions and keeps the last Valid Crosshair the loop
// produced — the snap window is half the argument-axis spacing, so at most
// one distribution claims any given hover. Empty Levels give an invalid
// Crosshair that still carries Argument and Name.
func At(p *implot.Plot, in Input) (out Crosshair) {
	inst := in.Style.Resolved()
	argument, levels := in.Argument, in.Levels
	out.Argument = argument
	out.Name = in.Name
	if out.Name == "" {
		out.Name = inst.SeriesName
	}
	out.Format = in.Format
	hx, hy, ok := p.HoverPlotPos()
	if !ok {
		return
	}
	if math.Abs(hx-argument) > inst.SnapWindow {
		return
	}
	if len(levels) == 0 {
		return
	}
	out.Valid = true
	out.PlotX = hx
	out.PlotY = hy
	out.Median = medianFromLevels(levels)
	if in.N > 0 {
		out.TotalN, out.TotalNKnown = in.N, true
	} else {
		out.TotalN = recoverN(levels)
	}
	deepest := deepestLevel(levels)
	if deepest != nil {
		out.MaxDepth = deepest.Depth
		out.MaxDepthLow = deepest.LowerValue
		out.MaxDepthHigh = deepest.UpperValue
		out.MaxDepthTailCount = deepest.TailCount
	}
	if matched := findContainingLevel(levels, hy); matched != nil {
		out.Depth = matched.Depth
		out.DepthLowerQ = matched.LowerQ
		out.DepthUpperQ = matched.UpperQ
		out.DepthLow = matched.LowerValue
		out.DepthHigh = matched.UpperValue
		out.DepthTailCount = matched.TailCount
	} else {
		out.DepthLow = math.NaN()
		out.DepthHigh = math.NaN()
		out.DepthLowerQ = math.NaN()
		out.DepthUpperQ = math.NaN()
	}
	return
}

// PaintCrosshair outlines the box the readout describes, so that what the
// text says and what is meant are the same mark. Where the cursor is past
// every box it draws a vertical line through the matched column instead, at
// ch.Argument: the argument axis is categorical, and a line at the raw
// cursor would slide between the columns. No-op when ch.Valid is false. It
// adds nothing to the legend. Declare it after Paint inside the same plot, so
// that it draws on top of every box.
func PaintCrosshair(p *implot.Plot, st Style, ch Crosshair) {
	if !ch.Valid {
		return
	}
	inst := st.Resolved()
	p.Custom("", func(d implot.DrawCtx) {
		if ch.Depth < 2 {
			x := d.T.PxX(ch.Argument)
			c.PaintLine(x, d.AreaY, x, d.AreaY+d.AreaH, color.Hex(withAlpha(inst.AnnotationColor.Literal(), 0x80)), styletokens.StrokeHair).Send()
			return
		}
		hw := computeBoxWidth(inst.BoxWidth, inst.WidthShrink, ch.Depth) / 2
		x0, x1 := d.T.PxX(ch.Argument-hw), d.T.PxX(ch.Argument+hw)
		y0, y1 := d.T.PxY(ch.DepthHigh), d.T.PxY(ch.DepthLow)
		c.PaintRectStroke(x0, y0, x1, y1, 0, inst.MedianStroke, styletokens.StrokeStrong).Send()
	})
}

// WriteStatusLine emits a single weak-styled row that says what the hovered
// letter-value box holds, for an inline placement below the plot: the
// distribution, the share of its values between the box's ends, how many lie
// beyond, and the median. The quantiles at the ends are half of what is left
// on each side, so they are not repeated. Past every box it says which tail
// the cursor is in and how small a share that is.
//
// No-op when ch.Valid is false; callers that want a placeholder emit it
// themselves. For the multi-line counterpart, which also explains the marks,
// use [WriteStatusLineVerbose].
func WriteStatusLine(ch Crosshair) {
	s := ch.Sentence()
	if s == "" {
		return
	}
	c.LabelAtoms(c.Atoms().BeginRichText(s).Small().Weak().End().Keep()).Send()
}

// Sentence is the text of [WriteStatusLine], for a host that puts it into a
// line of its own; "" when ch is not Valid.
func (ch Crosshair) Sentence() string {
	if !ch.Valid {
		return ""
	}
	if ch.Depth < 2 {
		return ch.boxSentence() + " Median " + ch.value(ch.Median) + "."
	}
	return ch.boxSentence() + " " + ch.beyondSentence()
}

// VerboseReadoutLineCount is the fixed number of rows
// [WriteStatusLineVerbose] emits, so a host panel's status area keeps a
// constant height whether or not the cursor is over a distribution
// (mirrors ecdf.ReadoutLineCount). Hosts budget vertical space from this.
const VerboseReadoutLineCount = 3

// WriteStatusLineVerbose emits the explaining, multi-line counterpart to
// [WriteStatusLine]. While ch.Valid it says what the hovered box holds;
// otherwise it says how to read the marks, since few readers have met a
// letter-value plot. It always emits [VerboseReadoutLineCount] rows, padded
// with blank ones, so hovering on / off never reflows the host. Text via the
// pure [formatVerbose].
func WriteStatusLineVerbose(ch Crosshair) {
	lines := formatVerbose(ch)
	for _, ln := range lines {
		c.LabelAtoms(c.Atoms().BeginRichText(ln).Small().Weak().End().Keep()).Send()
	}
	for i := len(lines); i < VerboseReadoutLineCount; i++ {
		c.LabelAtoms(c.Atoms().BeginRichText("\u00a0").Small().Weak().End().Keep()).Send()
	}
}

// formatVerbose renders ch into the explaining readout's rows (at most
// [VerboseReadoutLineCount]) — pure, so the wording is unit-testable.
func formatVerbose(ch Crosshair) (lines []string) {
	if !ch.Valid {
		return []string{
			"The widest box holds the middle half of the values, and the line in it is the median.",
			"Each narrower box adds half of what is left: the middle 75%, 87.5% and so on.",
			"Dots, or a count with a plus, are values past the last box. Hover a box to read it.",
		}
	}
	return []string{ch.boxSentence(), ch.beyondSentence()}
}

// boxSentence says what is between the ends of the hovered box, or which tail
// the cursor is in.
func (ch Crosshair) boxSentence() string {
	if ch.Depth >= 2 {
		return fmt.Sprintf("%s: the middle %s of %s values lie between %s and %s.", ch.Name,
			humanfmt.Share(ch.DepthUpperQ-ch.DepthLowerQ), ch.count(), ch.value(ch.DepthLow), ch.value(ch.DepthHigh))
	}
	side, which := "above", "largest"
	if ch.PlotY < ch.MaxDepthLow {
		side, which = "below", "smallest"
	}
	return fmt.Sprintf("%s at %s: %s the last box, so among the %s %s of %s values.", ch.Name,
		ch.value(ch.PlotY), side, which, humanfmt.Share(math.Ldexp(1, -int(ch.MaxDepth))), ch.count())
}

// beyondSentence says how many values lie past the ends of the hovered box
// (of the last one in a tail), and the median. The count is the levels'
// analytical estimate, the number OutlierModeCount draws.
func (ch Crosshair) beyondSentence() string {
	tail := ch.DepthTailCount
	ends := ""
	if ch.Depth < 2 {
		tail = ch.MaxDepthTailCount
		ends = fmt.Sprintf(" of the last box (%s to %s)", ch.value(ch.MaxDepthLow), ch.value(ch.MaxDepthHigh))
	}
	return fmt.Sprintf("About %s lie beyond each end%s. Median %s.", humanize.Comma(tail), ends, ch.value(ch.Median))
}

// count is the number of values, with "about" where it was recovered.
func (ch Crosshair) count() string {
	if ch.TotalNKnown {
		return "the " + humanize.Comma(ch.TotalN)
	}
	return "about " + humanize.Comma(ch.TotalN)
}

func (ch Crosshair) value(v float64) string {
	if ch.Format != nil {
		return ch.Format(v)
	}
	return humanfmt.Number(v)
}

// withAlpha replaces the alpha byte (low 8 bits) of an RGBA-packed
// uint32, mirroring the helper of the same name in widgets/ecdf.
// Used by PaintCrosshair to dim the annotation colour for the vline
// so it reads as a secondary affordance rather than competing with
// the box outlines.
func withAlpha(packed uint32, alpha uint8) uint32 {
	return (packed &^ 0xFF) | uint32(alpha)
}
