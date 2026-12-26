package notebookview

import (
	"math"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

const (
	// CellOptHeat is the setting that tints a table's cells by value: the
	// names of the columns to tint, as one string separated by commas, so a
	// column to tint has a name without a comma. The tint runs over one
	// scale shared by every named column, from the lowest value among them
	// to the highest.
	CellOptHeat = "heat"
	// CellOptHeatMin and CellOptHeatMax fix the scale's ends in place of
	// the values' own range: `SELECT 'wind,blind' AS heat, 0 AS heat_min,
	// 100 AS heat_max` tints shares on 0 to 100 whatever they reach.
	CellOptHeatMin = "heat_min"
	CellOptHeatMax = "heat_max"
)

// heatAlphaLow and heatAlphaHigh are the fill's opacity at the bottom and
// the top of the scale: one hue whose strength is the value, so the shades
// read as more and less, and the text stays readable over the strongest.
const (
	heatAlphaLow  = 0x0c
	heatAlphaHigh = 0x80
)

// heatSpec is a cell's heat setting: which columns, and the scale's ends
// where the setting fixes them.
type heatSpec struct {
	cols         []string
	lo, hi       float64
	loSet, hiSet bool
	// problems are the setting's own faults, worded for the notebook's
	// problem list.
	problems []string
}

// heatOf reads a cell's heat setting from its settings member; ok is false
// when it names no column and has no fault to report.
func heatOf(res *mdnotebook.Result) (spec heatSpec, ok bool) {
	for _, m := range res.Members {
		if m.Name != CellOptsMember || m.Record.NumRows() == 0 {
			continue
		}
		for i, f := range m.Record.Schema().Fields() {
			arr := m.Record.Column(i)
			switch f.Name {
			case CellOptHeat:
				var isText bool
				spec.cols, isText = heatColumnNames(arr)
				if !isText {
					spec.problems = append(spec.problems, "heat is not a string of column names separated by commas")
				}
			case CellOptHeatMin:
				spec.lo, spec.loSet = heatBound(arr)
				if !spec.loSet {
					spec.problems = append(spec.problems, "heat_min is not a number")
				}
			case CellOptHeatMax:
				spec.hi, spec.hiSet = heatBound(arr)
				if !spec.hiSet {
					spec.problems = append(spec.problems, "heat_max is not a number")
				}
			}
		}
	}
	if spec.loSet && spec.hiSet && !(spec.hi > spec.lo) {
		spec.problems = append(spec.problems, "heat_max is not above heat_min, so every tinted cell is tinted alike")
	}
	return spec, len(spec.cols) > 0 || len(spec.problems) > 0
}

// heatBound reads heat_min or heat_max: a finite number, else ok is false.
func heatBound(arr arrow.Array) (v float64, ok bool) {
	if arr.Len() == 0 || arr.IsNull(0) {
		return 0, false
	}
	switch arr.DataType().ID() {
	case arrow.STRING, arrow.LARGE_STRING, arrow.STRING_VIEW:
		// A quoted number is a mistake worth naming, not a bound.
		return 0, false
	}
	v, ok = (gloss.ArrowCell{Arr: arr, Row: 0}).Float64()
	return v, ok && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// heatColumnNames reads the first row of a heat setting: a string split at
// its commas. isText is false when the setting is not a string.
func heatColumnNames(arr arrow.Array) (names []string, isText bool) {
	if arr.Len() == 0 || arr.IsNull(0) {
		return nil, true
	}
	raw, ok := chrows.String(arr, 0)
	if !ok {
		return nil, false
	}
	seen := make(map[string]bool)
	for _, s := range strings.Split(raw, ",") {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			names = append(names, s)
		}
	}
	return names, true
}

// applyHeat tints the cells of the columns spec names, and returns the
// names no shown column carries. A column is named by its result name, the
// one after any AS, or by the header a gloss gives it. A cell whose value is
// not a number keeps its look; an infinite value takes the scale's nearer
// end and leaves the scale's range alone.
func applyHeat(cols []recordtable.Column, rec arrow.RecordBatch, spec heatSpec) (missing []string) {
	fields := rec.Schema().Fields()
	var picked []int
	pickedSet := make(map[int]bool)
	for _, name := range spec.cols {
		found := false
		for i := range cols {
			ai := cols[i].Arrow
			if ai >= 0 && ai < len(fields) && (fields[ai].Name == name || cols[i].Header == name) {
				if !pickedSet[i] {
					pickedSet[i] = true
					picked = append(picked, i)
				}
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, name)
		}
	}
	if len(picked) == 0 {
		return
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, i := range picked {
		arr := rec.Column(cols[i].Arrow)
		for row := 0; row < arr.Len(); row++ {
			if v, ok := (gloss.ArrowCell{Arr: arr, Row: row}).Float64(); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
				lo, hi = math.Min(lo, v), math.Max(hi, v)
			}
		}
	}
	if spec.loSet {
		lo = spec.lo
	}
	if spec.hiSet {
		hi = spec.hi
	}
	for _, i := range picked {
		col := &cols[i]
		arr := rec.Column(col.Arrow)
		base := col.Cell
		col.Cell = func(row int64) (cell recordtable.Cell) {
			if base != nil {
				cell = base(row)
			} else {
				cell = recordtable.Cell{Text: gloss.FormatArrowElem(arr, row), LeftAlign: recordtable.StringLike(arr.DataType())}
			}
			if v, ok := (gloss.ArrowCell{Arr: arr, Row: int(row)}).Float64(); ok && !math.IsNaN(v) {
				cell.Fill, cell.Filled = heatTint(heatShare(v, lo, hi)), true
			}
			return
		}
	}
	return
}

// heatShare is where v lies between lo and hi, clamped to 0..1; a scale
// with no width puts values at or above lo at its top and values below lo at
// its bottom.
func heatShare(v float64, lo float64, hi float64) (t float32) {
	if math.IsInf(v, -1) {
		return 0
	}
	if math.IsInf(v, 1) {
		return 1
	}
	if !(hi > lo) {
		if !math.IsInf(lo, 0) && v < lo {
			return 0
		}
		return 1
	}
	return float32(math.Max(0, math.Min(1, (v-lo)/(hi-lo))))
}

// heatTint is the fill for share t of the scale: the theme's strong accent,
// more opaque the higher the share.
func heatTint(t float32) color.Color {
	alpha := uint32(heatAlphaLow + t*(heatAlphaHigh-heatAlphaLow))
	return color.Hex((styletokens.AccentStrong.AsHex() & 0xffffff00) | alpha)
}
