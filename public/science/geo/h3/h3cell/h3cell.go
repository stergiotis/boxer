// Package h3cell answers what the bits of an H3 index say, without the
// runtime: whether a uint64 is a cell index, its resolution, and its
// canonical text. Nothing here needs a [h3.Runtime], a [h3.Handle] or a
// context, so it may run on a render thread, where acquiring a handle is
// the call that must not be made. Geometry — lat/lng to a cell, grid disks,
// polygon fill — stays with the runtime in the parent package.
//
// The layout of a cell index, from the high bit:
//
//	63      reserved, 0
//	62..59  mode, 1 for a cell
//	58..56  mode-dependent, 0 for a cell
//	55..52  resolution, 0..15
//	51..45  base cell, 0..121
//	44..0   fifteen 3-bit digits; those beyond the resolution are 7
//
// [IsCell] applies the whole of H3's validity rule, including the one the
// layout alone does not show: below a pentagon base cell, the first digit
// that is not 0 may not be 1 (that subsequence is deleted). A test holds it
// to the runtime's AreValidCells over random cells and random words.
package h3cell

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

const (
	modeCell      = 1
	numBaseCells  = 122
	maxResolution = 15
	unusedDigit   = 7
	kAxesDigit    = 1
)

// pentagonBaseCells are the twelve base cells that are pentagons.
var pentagonBaseCells = [numBaseCells]bool{
	4: true, 14: true, 24: true, 38: true, 49: true, 58: true,
	63: true, 72: true, 83: true, 97: true, 107: true, 117: true,
}

// digit is the index's digit at resolution r (1..15).
func digit(h uint64, r int) uint64 {
	return (h >> ((maxResolution - r) * 3)) & 7
}

// CellResolution is the resolution of a cell index, and whether h is a
// cell index at all.
func CellResolution(h uint64) (res int, ok bool) {
	if h>>63 != 0 || (h>>59)&0xf != modeCell || (h>>56)&0x7 != 0 {
		return 0, false
	}
	base := (h >> 45) & 0x7f
	if base >= numBaseCells {
		return 0, false
	}
	res = int((h >> 52) & 0xf)
	leading := true
	for r := 1; r <= maxResolution; r++ {
		d := digit(h, r)
		if r > res {
			if d != unusedDigit {
				return 0, false
			}
			continue
		}
		if d == unusedDigit {
			return 0, false
		}
		if leading && d != 0 {
			if d == kAxesDigit && pentagonBaseCells[base] {
				return 0, false
			}
			leading = false
		}
	}
	return res, true
}

// IsCell says whether h is an H3 cell index.
func IsCell(h uint64) bool {
	_, ok := CellResolution(h)
	return ok
}

// BaseCell is a cell index's base cell, 0..121, and whether h is a cell.
func BaseCell(h uint64) (base int, ok bool) {
	if !IsCell(h) {
		return 0, false
	}
	return int((h >> 45) & 0x7f), true
}

// CellString is a cell index's canonical text, lower-case hex without
// leading zeros as H3's own tools print it, and whether h is a cell.
func CellString(h uint64) (s string, ok bool) {
	if !IsCell(h) {
		return "", false
	}
	return strconv.FormatUint(h, 16), true
}

// ParseCellString reads a cell index's hex text, upper or lower case and
// optionally 0x-prefixed, and refuses a text that is not a cell.
func ParseCellString(s string) (h uint64, err error) {
	t := s
	if strings.HasPrefix(t, "0x") || strings.HasPrefix(t, "0X") {
		t = t[2:]
	}
	if t == "" || len(t) > 16 {
		return 0, eb.Build().Str("text", s).Errorf("h3cell: not an H3 index: want up to 16 hex digits")
	}
	h, err = strconv.ParseUint(t, 16, 64)
	if err != nil {
		return 0, eb.Build().Str("text", s).Errorf("h3cell: not an H3 index: %w", err)
	}
	if !IsCell(h) {
		return 0, eb.Build().Str("text", s).Errorf("h3cell: not an H3 cell index")
	}
	return h, nil
}
