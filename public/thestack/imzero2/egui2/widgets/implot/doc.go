// Package implot is a Go port of the core of ImPlot
// (https://github.com/epezent/implot, MIT, © 2020 Evan Pezent), re-targeted
// from Dear ImGui's draw list onto the imzero2 painter lane (ADR-0149).
//
// The port preserves ImPlot's frame protocol and interaction semantics —
// Begin / Setup* / plot items / End ordering, drag pan, wheel zoom anchored
// at the pointer, double-click auto-fit, box-zoom — and re-idiomizes the
// API surface: Go slices instead of getter templates, methods on a *Plot
// instead of an implicit current-plot context, float64 plot space projected
// to float32 only at paint-command emission (SD4).
//
// For straight-line plot bodies prefer the range-based scope over the
// loose pair — `for p := range implot.Scoped(...)` (and sp.Scoped inside
// Subplots cells) guarantees End on early exit, the same contract as the
// house c.IdScope; Begin/End remains for bodies where the handle must
// outlive a lexical block.
//
// Coverage (M1–M7 per the ADR, plus the SD7 migration batch):
// linear/time/log10/symlog primary and secondary (AxisX2/AxisY2) axes with
// independent scales, notations, limits, and lockstep gestures, grid,
// line (solid/dashed/dotted/dash-dot)/scatter (including per-datum
// ScatterStyled)/bars (vertical and horizontal, single or as grouped or
// stacked BarGroups)/shaded (constant or two-curve)/stairs/stems/infinite
// lines, 1D and 2D asymmetric error bars (ErrorBarsV/H/XY), covariance and
// confidence ellipses (CovarianceEllipses, ConfidenceEllipse), heatmaps (rect
// and texture routes), density scatter, histograms (1D/2D), pie, digital
// channels, images, inlay text, a letter-value box series, interactive legend,
// drag tools/annotations/tags (primary axes), a native context menu, subplots
// and linked axes, caller-supplied axis ticks, viewport constraints,
// NoInputs/NoLegend, and plot-space click/hover readback. Same-label items
// share one legend entry and palette slot (the upstream label→item registry
// semantics), so error bars merge with the series they decorate.
//
// Caller-drawn custom items (Custom / CustomUnclipped, custom.go)
// re-express upstream's custom-rendering idiom — GetPlotDrawList +
// PushPlotClipRect + PlotToPixels — as draw closures invoked during End,
// because under this port's deferred emission the frame transform does
// not exist earlier (see custom.go). Declaration order is z-order, as
// upstream's draw-list order is; labeled customs join the legend like
// any item.
//
// Per-axis gesture locks (AxisFlagsNoPan / AxisFlagsNoZoom, and
// AxisFlagsLock for both) carry upstream's ImPlotAxisFlags_Lock, split so
// that an axis can be scrolled but not scaled — what a categorical or
// depth axis wants when its span is derived from the plot-area height to
// hold a constant pixels-per-unit. The locks apply per gesture kind, not
// to the resulting range: an anchored wheel zoom shifts an axis's centre
// as well as its span, so restoring only the span would let the wheel pan
// a NoZoom axis.
//
// House extensions beyond the upstream surface, named as such in their
// doc comments: Boxes, BarsRef/BarsHRef (bars from a base value rather
// than 0, so two series around one base draw diverging bars — a tornado),
// IncludeX/IncludeY, TimeTicksLocal and TimeTicksIn (another zone),
// AxisFlagsFollow, Clicked/HoverPlotPos, NewDetached, RangeGesture (what
// the person did to the range, as distinct from a fit or a link moving it)
// with DragSelects (a drag that selects instead of panning),
// SeriesHidden/SetSeriesHidden (the legend's hidden set), SetupLegend's
// outside placements (upstream has them, with more locations),
// SetupAxisTimeZone, SetupEqualAspect, SetupLineResampling, DensityScatter,
// SetNextLineStyle, ScatterStyled, ErrorBarsXY, CovarianceEllipses and
// ConfidenceEllipse, HoverSeries/SeriesReadout (each series' value at the
// hovered x) with CrosshairLink/SetupCrosshair (one hovered x shared across
// plots; seriesreadout.go), the pixel-space
// readbacks HoverPixelPos/ClickedPixelPos/PlotAreaPrev (hit-testing
// pixel-pinned custom geometry), and the two process-wide palette
// selectors — SetChrome for the frame around the data (IDS-token default,
// the port's original palette as ChromeClassic; chrome.go) and
// SetSeriesPalette for the data itself (IDS qualitative default,
// upstream's Deep as PaletteDeep; palette.go). The two are independent.
// PointLabels with SetupPointLabels names points (callout_item.go), over
// the placer of package pointlabel, which other pictures use on its own.
// SetupSeriesLabels names lines where they end, in place of their legend
// rows (serieslabels.go).
//
// Tick labels are placed rather than simply drawn (ticklabels.go), which
// upstream does not do: a label band that does not fit first locates fewer
// ticks (for located axes, where a tick is a choice), then slides labels to
// the nearest free spot and stacks the band into extra rows, drawing a
// leader line from each moved label back to its tick. Where two rows do
// not hold every name, the caller's labels are slanted, each ending at its
// tick, or turned a quarter on ticks too close for a slant; a third row is
// kept where turning would cut a name short, and names are cut, to the
// depth the band may take, only where some would otherwise be dropped.
// Only then is every k-th label dropped. Tick marks and grid lines are never dropped. A band
// whose labels already fit is untouched — same text, same positions, no
// leader lines — so this shows up only where the alternative was an
// unreadable smear (a category axis from SetupAxisTicks, typically).
//
// Point labels are placed too (PointLabels), which upstream leaves to the
// caller: a label sits beside its point where there is room and otherwise
// moves to free space on a leader line, clear of every scatter mark, of the
// other labels and leaders, and of an inside legend; one with no room in
// reach is left out, and PointLabelStats counts those. The plot solves the
// placement in End when the view, the data or an option has changed, as a
// function of that frame alone, so a plot nobody has moved draws the same
// picture however it was reached. While the person pans or zooms, a label
// keeps its place for as long as it fits, so the labels do not reshuffle
// under the hand; pointlabel.Options.NoMemory turns that off.
//
// Lines are named where they end (SetupSeriesLabels), which upstream leaves
// to the legend: each name sits in a gutter right of the plot area at the
// height its line is last seen at, in the line's colour, and the names of
// lines that end close together are moved apart as little as that takes.
// The gutter is as wide as its widest name, measured (text.go). The series
// named this way leave the legend, and their names take over what its rows
// did: a click hides or shows the series. Series that are not lines keep
// their rows, and a plot with more lines than rows for names, or too narrow
// for a gutter, is drawn with its legend as if this had not been asked for.
// A line whose data stops inside the plot area, short of where another named
// line reaches, is named beside its end when the name fits there clear of
// the other lines; SeriesLabelOptions.Values writes each line's last seen
// value after its name, in a column.
//
// The y-axis label is drawn turned a quarter, reading upwards, in a column
// at the box's left edge (the painter's text command takes an angle).
//
// Known deviations from upstream:
//   - Box-zoom is Shift+drag (upstream: right-drag). The response-flag
//     register does not yet distinguish which button a drag uses.
//   - Setup* calls after the first item are ignored with a debug log
//     (upstream asserts).
//   - SymLog uses the asinh transform with the default locator on raw
//     values; upstream's dedicated symlog locator is not yet ported.
//   - Time axes label in UTC, or in the zone SetupAxisTimeZone names
//     (upstream has a local-time flag, not a zone). Their ticks come from the
//     calendar ladder of package timeticks, down to a millisecond
//     (ADR-0423). The labels leave out the date, or the year, and a row
//     under them names it once for each run of ticks that share it; in a
//     box too short for the row, and on a y axis, the first tick of a new
//     date or year shows that in place of its own label. Minor time ticks
//     are deferred.
//   - The hover readout and TagX/TagY print a ScaleTime value as a dated
//     instant in the axis's zone (readout.go). A time axis drawn as a linear
//     axis with its own ticks — TimeTicksLocal, TimeTicksIn — prints
//     seconds, since nothing marks it as time; such a plot moves to
//     ScaleTime with a zone.
//   - SetupAxisNotation names the unit an axis is in, or hands in a notation,
//     in place of upstream's SetupAxisFormat: it covers the readout, the tags
//     and the values beside line names with the tick labels (notation.go).
//   - Linear ticks are located by the viewport search of package
//     finddivisions (ADR-0423): the step is the number of the form 1, 2 or
//     5 times a power of ten nearest to the axis's span over the labels its
//     length has room for, coarser where the labels would not fit. A pan
//     keeps it unless the labels change width, and a zoom keeps it until
//     another is clearly nearer. Upstream sizes the step for the span
//     rounded up and labels its minor ticks too; only major ticks are
//     labelled here.
//   - Log axes are labelled at powers of ten, at every second, third or
//     sixth where those are too close, and at 2 and 5 too where there is
//     room or the view is narrower than two decades. A view narrower than
//     one decade has linear ticks (logaxis.go). Upstream labels its decades
//     only, and skips some by a rule of its own.
//   - An axis that reaches five digits is labelled in thousands, millions
//     and so on, with the SI letter after the digits ("250k", "1.5M") and
//     one unit for the whole axis; readouts, tags and the values beside
//     line names follow, except that a readout far below the unit takes
//     its own. Upstream prints an exponent by default and has
//     the letters as a formatter a caller installs.
//   - The legend goes inside, in the corner of the plot area where it
//     covers the fewest marks (legendcorner.go; top left when the corners
//     tie, and a corner once taken is kept until another is clearly
//     better), outside to the right, or below as a wrapping row;
//     SetupLegendCorner names the corner instead. Upstream places it where
//     the caller says and has more locations.
//   - The hover readout stands bottom-right as upstream's does, or in the
//     next corner an inside legend leaves free; it and the box of series
//     values are drawn over the legend, not under it (readoutplace.go).
//     SetupLegendTable draws it as a table with the caller's values per
//     series, sortable by a header click — a house extension.
//   - Upstream's query rectangle is replaced by DragSelects: a plain drag
//     selects an x range, a y range or a rectangle, reported once by
//     RangeGesture with the view left alone. The selection is gone on
//     release and cannot be moved or resized; upstream's own successor,
//     DragRect, is not ported.
//   - BarGroups takes explicit group positions rather than upstream's
//     index + shift, and values as one slice per series.
//   - Digital channels use fixed bit-height/gap constants (there is no
//     style system to override upstream's defaults).
//   - Image takes caller-owned RGBA pixels plus a content version (the
//     painter lane's ship-once texture protocol); upstream's GPU
//     texture-id parameter has no equivalent on this substrate.
//   - Error bars draw in a fixed foreground color and a fixed whisker
//     width (upstream styles both).
//   - Series cycle the IDS qualitative palette by default, not upstream's
//     Deep colormap; SetSeriesPalette(PaletteDeep) restores it.
//
// Interaction state is read one frame behind, like every imzero2 register
// (ADR-0140 wheel, R24 canvas pointer, R7 response flags) — imperceptible
// at interactive rates.
//
// Derivative-work notice: the tick locator, fit and interaction logic are
// ported from implot.cpp; see LICENSE-implot.txt in this directory for the
// upstream license text carried per ADR-0149 SD8.
package implot
