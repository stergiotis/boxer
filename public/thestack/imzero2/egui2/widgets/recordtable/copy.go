package recordtable

import "strings"

// FormatTSV formats the specified record rows of in.Record as tab-separated
// values across the drawn data columns (omitting the leading "#" gutter and
// any column hidden by Input.PaneWidth). Embedded tabs and line breaks inside
// cell text are normalised to single spaces so every row occupies one line and
// every column one field.
func FormatTSV(in Input, rows []int64) (tsv string) {
	if in.Record == nil || len(rows) == 0 || len(in.Columns) == 0 {
		return ""
	}
	cols := in.Columns
	if in.PaneWidth > 0 {
		filtered := make([]Column, 0, len(cols))
		for i := range cols {
			if cols[i].From <= in.PaneWidth {
				filtered = append(filtered, cols[i])
			}
		}
		cols = filtered
	}
	if len(cols) == 0 {
		return ""
	}
	numRows := in.Record.NumRows()
	var sb strings.Builder
	wroteRow := false
	for _, row := range rows {
		if row < 0 || row >= numRows {
			continue
		}
		if wroteRow {
			sb.WriteByte('\n')
		}
		wroteRow = true
		for ci := range cols {
			if ci > 0 {
				sb.WriteByte('\t')
			}
			writeSanitizedTSV(&sb, in.cell(&cols[ci], row).Text)
		}
	}
	return sb.String()
}

func writeSanitizedTSV(sb *strings.Builder, s string) {
	if !strings.ContainsAny(s, "\t\r\n") {
		sb.WriteString(s)
		return
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\t', '\n':
			sb.WriteByte(' ')
		case '\r':
			sb.WriteByte(' ')
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
		default:
			sb.WriteByte(s[i])
		}
	}
}

// selectedRowsInDisplayOrder returns the currently selected record row(s) in
// the active view's display order.
func (in *Input) selectedRowsInDisplayOrder(lay *Layout) (rows []int64) {
	if in.Record == nil {
		return nil
	}
	numRows := in.Record.NumRows()
	if in.Selection == nil {
		if sel, ok := in.selection(); ok && sel < numRows {
			return []int64{sel}
		}
		return nil
	}
	cnt := in.Selection.Count()
	if cnt == 0 {
		return nil
	}
	if cnt == 1 {
		r := in.Selection.rows[0]
		if r >= 0 && r < numRows {
			return []int64{r}
		}
		return nil
	}
	rows = make([]int64, 0, cnt)
	if lay != nil {
		lay.walkOrderedLeaves(0, func(r int64) {
			if r >= 0 && r < numRows && in.Selection.Has(r) {
				rows = append(rows, r)
			}
		})
		return rows
	}
	total := in.sourceRows()
	for pos := range total {
		r := in.recordRow(pos)
		if r >= 0 && in.Selection.Has(r) {
			rows = append(rows, r)
		}
	}
	return rows
}
