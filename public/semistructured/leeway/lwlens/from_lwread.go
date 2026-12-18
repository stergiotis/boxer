package lwlens

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/semistructured/leeway/lwread"
)

// ModelFromRead derives a lens [Model] directly from an already-read
// [lwread.Model], avoiding a second pass through streamreadaccess when a
// caller already holds an lwread.Model.
func ModelFromRead(rm *lwread.Model) (m *Model) {
	m = &Model{}
	if rm == nil {
		return
	}
	slotIdx := make(map[string]int32, 32)
	ensureSlot := func(section, member string, plain, numeric bool) int32 {
		key := section + "\x00" + member
		if plain {
			key = "\x01" + key
		}
		s, ok := slotIdx[key]
		if !ok {
			s = int32(len(m.Slots))
			slotIdx[key] = s
			m.Slots = append(m.Slots, Slot{
				Section:     section,
				Member:      member,
				Plain:       plain,
				NumericType: numeric,
			})
			if !slices.Contains(m.Sections, section) {
				if plain {
					m.Sections = slices.Insert(m.Sections, 0, section)
				} else {
					m.Sections = append(m.Sections, section)
				}
			}
		}
		return s
	}

	m.Rows = make([]Row, 0, len(rm.Records))
	for rowIdx, rec := range rm.Records {
		label := rec.Label
		if label == "" {
			label = "#" + strconv.Itoa(rowIdx)
		}
		row := Row{Label: label}
		rowCells := make(map[int32]int, len(rec.Attributes))

		for _, attr := range rec.Attributes {
			if attr.Plain {
				if len(attr.Values) == 0 {
					continue
				}
				v := attr.Values[0]
				text := cleanText(formatReadValue(v))
				if text == "" {
					continue
				}
				numeric := v.Shape == lwread.ShapeScalar && numericScalar.MatchString(v.Type)
				s := ensureSlot(PlainSection, v.Column, true, numeric)
				addReadCell(&row, rowCells, s, text, v.Shape == lwread.ShapeScalar, nil)
				continue
			}

			member := ""
			if attr.Named != nil {
				member = attr.Named.Text
			}
			var numericCol0 bool
			var series []float64
			var textParts []string
			isArray := false
			for ci, v := range attr.Values {
				if ci == 0 {
					numericCol0 = v.Shape == lwread.ShapeScalar && numericScalar.MatchString(v.Type)
					if v.Shape != lwread.ShapeScalar {
						isArray = true
						if numericScalar.MatchString(v.Type) {
							for _, item := range v.Items {
								if len(series) >= MaxSeries {
									break
								}
								if f, err := strconv.ParseFloat(strings.TrimSpace(item.Raw), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
									series = append(series, f)
								}
							}
						}
					}
				}
				if t := cleanText(formatReadValue(v)); t != "" {
					textParts = append(textParts, t)
				}
			}
			text := cleanText(strings.Join(textParts, ", "))
			s := ensureSlot(attr.Section, member, false, numericCol0)
			addReadCell(&row, rowCells, s, text, len(attr.Values) > 0 && !isArray, series)
		}

		slices.SortFunc(row.Cells, func(a, b Cell) int { return cmp.Compare(a.Slot, b.Slot) })
		m.Rows = append(m.Rows, row)
	}
	return
}

func formatReadValue(v lwread.Value) string {
	if len(v.Items) == 0 {
		return ""
	}
	if len(v.Items) == 1 {
		return v.Items[0].Text
	}
	parts := make([]string, len(v.Items))
	for i, it := range v.Items {
		parts[i] = it.Text
	}
	return strings.Join(parts, ", ")
}

func addReadCell(row *Row, rowCells map[int32]int, s int32, text string, parse bool, series []float64) {
	if i, ok := rowCells[s]; ok {
		row.Cells[i].Arity++
		if row.Cells[i].Series == nil && len(series) > 0 {
			row.Cells[i].Series = series
		}
		return
	}
	c := Cell{Slot: s, Text: text, Arity: 1, Series: series}
	if parse {
		if v, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			c.Num, c.HasNum = v, true
		}
	}
	rowCells[s] = len(row.Cells)
	row.Cells = append(row.Cells, c)
}
