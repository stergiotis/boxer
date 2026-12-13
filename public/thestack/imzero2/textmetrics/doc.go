// Package textmetrics answers, on the Go side and within the frame, how
// large a text will be when the host draws it: what a layout needs to know
// before it places a label, cuts one short, or sizes a gutter (ADR-0419).
//
// The host lays text out with a shaper, so a string's width is not the sum
// of its characters' widths: pairs kern and sequences form ligatures. A
// [MeasurerI] that shapes with the host's own font files gives the width the
// host will draw, to the host's own rounding; whoever gives the host its
// faces installs one over the same faces (package hostshape) — the launcher
// over the font files, a browser tab over the bytes its worker hands it.
// Where none is installed, or where one cannot answer for a text — a
// character none of its faces has — the answer is the house estimate
// ([Estimate]) and says so: every result carries Exact.
//
// The vocabulary follows the browser canvas, so that a layout written
// against this package reads the same against a canvas:
//
//	here                         canvas
//	[Width]                      measureText(text).width
//	[Line].Ink                   TextMetrics.actualBoundingBox{Left,Right,Ascent,Descent}
//	[FontMetrics].Ascent/Descent TextMetrics.fontBoundingBox{Ascent,Descent}
//	[Shape] → [Line]             shapeText(text) → ShapedText (a proposal, not yet a standard)
//	[Line].Clusters              ShapedText.glyphClusters()
//	[Line.PositionToAdvance]     ShapedText.positionToAdvance()
//	[Line.AdvanceToPosition]     ShapedText.advanceToPosition()
//
// Two differences are deliberate. Positions are byte offsets into the Go
// string, where the canvas counts UTF-16 code units. And the alignment
// point is always the text's start on its alphabetic baseline: an anchor is
// the caller's arithmetic over the width, as it is for PaintText.
//
// What it does not do: lay out more than one line (a "\n" is measured as
// the widest of its lines), break lines, or reorder bidirectional text —
// the host does not either.
package textmetrics
