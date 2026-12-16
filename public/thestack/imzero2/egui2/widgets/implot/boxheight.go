package implot

// Box height — what a plot needs before it starts clipping itself.
//
// A plot's gutters are taken OUT of the box height it was given: the title
// sits above the plot area, the x tick labels and the x axis label below it.
// (The y label is turned and stands beside the area; it takes width.) layoutFrame subtracts both and floors what remains at
// minPlotAreaH, so a box shorter than gutters+floor does not produce a shorter
// plot — it produces a layout taller than the canvas, and the canvas clips.
// What lands at the clipped edge is the bottom gutter, which is exactly where
// the x tick labels are.
//
// A caller sizing a plot to its pane therefore has two distinct ways to lose
// those labels, and only one of them is about the pane:
//
//   - a box TALLER than its pane — the pane clips the box (ADR-0172);
//   - a box SHORTER than MinBoxHeight — the box clips itself.
//
// MinBoxHeight is the second bound, exported because the sizing decision is
// the caller's. Its arithmetic and layoutFrame's are the same helpers, so the
// two cannot drift.

const (
	// minPlotAreaH is the plot area layoutFrame refuses to shrink past. Below
	// it the gutters have already taken the whole box.
	minPlotAreaH = 16
	// The gutter depths, in points. Each is the room one piece of chrome needs
	// on the side of the plot area it sits on.
	gutterBare      = 6  // nothing to reserve — a sparkline
	gutterTitle     = 24 // the plot title, above everything
	gutterTickLabel = 14 // one lane of x tick label text
	gutterAxisLabel = 16 // the x axis label, under the tick labels
)

// yLabelColW is the width of the column the turned y label stands in, at the
// left edge of the box: one line of the label's text.
const yLabelColW = float32(16)

// topGutterFor is the room above the plot area: the title's, or none.
func topGutterFor(hasTitle bool) (h float32) {
	if hasTitle {
		return gutterTitle
	}
	return gutterBare
}

// bottomGutterFor is the room below the plot area: the tick marks and their
// labels, deepened by every extra lane a crowded axis stacks into, plus the
// axis label under them.
func bottomGutterFor(hasXLabel bool, hasTickLabels bool, lanes int) (h float32) {
	h = gutterBare
	if hasTickLabels {
		h = gutterBare + tickLen + gutterTickLabel + float32(lanes-1)*tickLabelLaneH
	}
	if hasXLabel {
		h += gutterAxisLabel
	}
	return h
}

// MinBoxHeight reports the shortest box a plot with these label choices can
// draw inside without clipping its own x tick labels. lanes is the x label
// depth (1 unless the axis stacks; see maxBandLanes, which bounds stacking by
// a quarter of the canvas so a stacked axis cannot outgrow its box).
//
// hasYLabel does not change the result: the y label is turned and stands
// beside the plot area, where it takes width, and is cut to the area's
// height. The parameter stays so that callers need not change.
//
// The row of dates under a time axis is not counted: a box this short is drawn
// without it.
//
// Size a pane-following plot with this as the floor. A floor chosen for
// READABILITY instead is a different and softer thing — it may sit well above
// this, but it must never sit below it, or the box clips the labels from the
// inside while the pane looks roomy enough.
func MinBoxHeight(hasTitle bool, hasXLabel bool, hasYLabel bool, lanes int) (h float32) {
	_ = hasYLabel
	return topGutterFor(hasTitle) + minPlotAreaH +
		bottomGutterFor(hasXLabel, true, max(lanes, 1))
}
