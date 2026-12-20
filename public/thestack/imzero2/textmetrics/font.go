package textmetrics

import "math"

// FaceE is one of the faces the painter lane draws text in.
type FaceE uint8

const (
	// FaceProportional is what PaintText draws in.
	FaceProportional FaceE = iota
	// FaceMonospace is what PaintText draws in after Monospace().
	FaceMonospace
	// FaceBold is the bold proportional face.
	FaceBold
)

// numFaces is the count of faces: a FaceE at or past it names none.
const numFaces = 3

// Font is a face at a size, the size in the points PaintText takes.
type Font struct {
	Face FaceE
	Size float32
}

// Proportional is the proportional face at size.
func Proportional(size float32) Font { return Font{Face: FaceProportional, Size: size} }

// Monospace is the monospace face at size.
func Monospace(size float32) Font { return Font{Face: FaceMonospace, Size: size} }

// Bold is the bold proportional face at size.
func Bold(size float32) Font { return Font{Face: FaceBold, Size: size} }

// FontMetrics are the measures of a face at a size that do not depend on
// the text, in points. Ascent and Descent are distances from the alphabetic
// baseline, both positive (the canvas's fontBoundingBoxAscent and
// fontBoundingBoxDescent).
type FontMetrics struct {
	Ascent, Descent float32
	// LineGap is the extra room the face asks for between two lines.
	LineGap float32
	// LineHeight is the height of the box a one-line text is laid out in:
	// Ascent + Descent + LineGap. The host rounds it to a whole pixel when
	// it draws, which depends on the screen's scale and is not applied here.
	LineHeight float32
	// XHeight and CapHeight are the heights of a lower-case x and of a
	// capital above the baseline; 0 where the face does not say.
	XHeight, CapHeight float32
	// Exact is false when the figures are the house estimate.
	Exact bool
}

// RowHeight is the height the host gives a one-line text in this face on a
// screen of pixelsPerPoint device pixels to the point: LineHeight rounded
// to a whole pixel. A scale of 0 or less is taken as 1.
func (inst FontMetrics) RowHeight(pixelsPerPoint float32) float32 {
	if pixelsPerPoint <= 0 {
		pixelsPerPoint = 1
	}
	return float32(math.Round(float64(inst.LineHeight*pixelsPerPoint))) / pixelsPerPoint
}
