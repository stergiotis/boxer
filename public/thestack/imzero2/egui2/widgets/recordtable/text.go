package recordtable

import (
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// hoverMaxRunes bounds what a cut cell shows on hover: a value of a megabyte
// is for a detail pane.
const hoverMaxRunes = 1200

// FitRunes cuts s to at most n runes plus an ellipsis: the text a fit-frame
// cell ([Cell.Untruncated]) hands egui_table to measure, so a paragraph cannot
// size its column past the grid's ceiling.
func FitRunes(s string, n int) (out string) {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos] + "…"
		}
		i++
	}
	return s
}

// StringLike reports whether values of this Arrow type render as free text:
// plain and large UTF-8 strings, and dictionary-encoded strings (ClickHouse
// LowCardinality(String) arrives as a dictionary). A grid left-aligns such
// columns so their text lines up under the left-aligned header.
func StringLike(dt arrow.DataType) (ok bool) {
	switch dt.ID() {
	case arrow.STRING, arrow.LARGE_STRING:
		return true
	case arrow.DICTIONARY:
		if d, isDict := dt.(*arrow.DictionaryType); isDict {
			return StringLike(d.ValueType)
		}
	}
	return false
}

// numberLike reports whether values of this Arrow type are compared digit by
// digit, so their cells stand at the column's right edge.
func numberLike(dt arrow.DataType) (ok bool) {
	return chrows.IsNumeric(dt) || chrows.IsDecimal(dt)
}

// isCut reports whether a cell's text is wider than avail, the room between
// its insets. Cells are drawn in the body size's monospace face.
func isCut(text string, avail float32) (cut bool) {
	const slack = 0.5
	return text != "" && textmetrics.Width(text, textmetrics.Monospace(styletokens.BodyPt)) > avail+slack
}
