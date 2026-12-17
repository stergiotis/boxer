package finddivisions

// TextMeasurerI measures the horizontal advance width in pixels of a single-line
// label rendered at fontSizePt and dpi.
type TextMeasurerI interface {
	MeasureSingleLine(s string, fontSizePt float64, dpi float64) (xAdvancePx float64)
}
