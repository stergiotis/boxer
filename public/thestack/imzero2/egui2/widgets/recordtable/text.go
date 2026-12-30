package recordtable

import (
	"sort"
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

// unwrapDictType strips any dictionary encoding layers from dt.
func unwrapDictType(dt arrow.DataType) arrow.DataType {
	for dt != nil {
		d, isDict := dt.(*arrow.DictionaryType)
		if !isDict {
			break
		}
		dt = d.ValueType
	}
	return dt
}

// StringLike reports whether values of this Arrow type render as free text:
// plain, large and view UTF-8 strings, and dictionary-encoded strings
// (ClickHouse LowCardinality(String) arrives as a dictionary). A grid
// left-aligns such columns so their text lines up under the left-aligned
// header.
func StringLike(dt arrow.DataType) (ok bool) {
	dt = unwrapDictType(dt)
	if dt == nil {
		return false
	}
	switch dt.ID() {
	case arrow.STRING, arrow.LARGE_STRING, arrow.STRING_VIEW:
		return true
	}
	return false
}

// numberLike reports whether values of this Arrow type are compared digit by
// digit, so their cells stand at the column's right edge.
func numberLike(dt arrow.DataType) (ok bool) {
	dt = unwrapDictType(dt)
	if dt == nil {
		return false
	}
	return chrows.IsNumeric(dt) || chrows.IsDecimal(dt)
}

func bodyFont(proportional bool) textmetrics.Font {
	pt := styletokens.ScaledPt(styletokens.BodyPt, styletokens.ActiveDensity())
	if proportional {
		return textmetrics.Proportional(pt)
	}
	return textmetrics.Monospace(pt)
}

// isCut reports whether a monospace cell's text is wider than avail, the room
// between its insets.
func isCut(text string, avail float32) (cut bool) {
	return isCutFace(text, avail, false)
}

func isCutFace(text string, avail float32, proportional bool) (cut bool) {
	const slack = 0.5
	return text != "" && textmetrics.Width(text, bodyFont(proportional)) > avail+slack
}

// elide cuts a monospace cell's text to avail at the end how names, whole
// characters only. What even an ellipsis does not fit is left to the client.
func elide(text string, avail float32, how ElideE) string {
	return elideFace(text, avail, how, false)
}

func elideFace(text string, avail float32, how ElideE, proportional bool) string {
	if how == ElideHost || !isCutFace(text, avail, proportional) {
		return text
	}
	font := bodyFont(proportional)
	if how == ElideEnd {
		if cut := textmetrics.Elide(text, avail, font); cut != "" {
			return cut
		}
		return text
	}
	starts := make([]int, 0, len(text))
	for pos := range text {
		starts = append(starts, pos)
	}
	at := sort.Search(len(starts), func(i int) bool {
		return textmetrics.Width("…"+text[starts[i]:], font) <= avail
	})
	if at == len(starts) {
		return text
	}
	return "…" + text[starts[at]:]
}
