package mdblocks

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The table grid's row model (ADR-0334 §SD3): the block's rows of cells,
// the delimiter row's alignment tokens, and the structural operations the
// productivity tools converge on — insert, delete and move a row or a
// column, align a column, sort the body by a column, expand a pasted
// tab-separated block into cells, and read rows out as TSV. Each is a pure
// function over the fields; the grid composes the block from them after
// the operation and splices the difference (applySubWriteBack).
//
// Row 0 is the header and stays row 0. A GFM table has exactly one header
// row and it is the first line, so a row never moves across it and
// nothing is inserted above it; deleting it promotes the row below. The
// operations that keep that invariant say so by refusing, and the menu
// does not offer what would be refused.

type tableState struct {
	// rows are the cells, row 0 the header; the delimiter row is not a
	// row here. align holds the delimiter row's tokens, one per column.
	rows  [][]string
	align []string
	// lines are the block's lines as loaded, and src says per row which
	// line it was loaded from, or -1 for a row composed fresh — a row
	// whose cells still split from its line is re-emitted verbatim,
	// padding and all.
	lines []string
	src   []int

	// The current cell, the one drawn as a field, and whether to put the
	// caret in it on the next emit: at focusChar, or at the end when that is
	// negative.
	focusR, focusC, focusChar int
	focus                     bool
	// field is the current cell's widget as it was last drawn.
	field cellField
	// place is where a click opened the table: the cell under it becomes the
	// current one as soon as the cells have a place on screen (placeClick).
	place clickPlace
	// insert is a snippet for one cell's caret on the next emit; op is a
	// menu's operation, recorded for the next frame.
	insert cellInsert
	op     func() bool
}

// alignE is a column's alignment as the delimiter row spells it.
type alignE uint8

const (
	alignNone alignE = iota
	alignLeft
	alignCenter
	alignRight
)

var alignTokens = [...]string{alignNone: "---", alignLeft: ":--", alignCenter: ":-:", alignRight: "--:"}

// alignOf reads a delimiter token's alignment.
func alignOf(token string) alignE {
	t := strings.TrimSpace(token)
	l, r := strings.HasPrefix(t, ":"), strings.HasSuffix(t, ":")
	switch {
	case l && r:
		return alignCenter
	case l:
		return alignLeft
	case r:
		return alignRight
	}
	return alignNone
}

// load splits the block's text into rows. The delimiter row sets the
// width, as it does for goldmark: a shorter row is padded to it, and a
// longer row keeps its extra cells — unseen in the grid as they are in the
// rendered table, kept in the source when the row is re-emitted, and
// shown once a column is added.
func (t *tableState) load(text string) {
	*t = tableState{lines: strings.Split(text, "\n")}
	t.align = splitRow(t.lines[1])
	for i, l := range t.lines {
		if i == 1 {
			continue
		}
		t.rows = append(t.rows, splitRow(l))
		t.src = append(t.src, i)
	}
	for i := range t.rows {
		for len(t.rows[i]) < len(t.align) {
			t.rows[i] = append(t.rows[i], "")
		}
	}
}

// compose is the block's text as the rows now say it.
func (t *tableState) compose() string {
	lines := make([]string, 0, len(t.rows)+1)
	for i, r := range t.rows {
		if i == 1 {
			lines = append(lines, composeRow(t.align, 1, t.lines))
		}
		lines = append(lines, composeRow(r, t.src[i], t.lines))
	}
	if len(t.rows) == 1 {
		lines = append(lines, composeRow(t.align, 1, t.lines))
	}
	return strings.Join(lines, "\n")
}

// composeRow re-emits a row from its cells, unless the original line still
// splits to the same cells — then it is kept verbatim, padding and all.
func composeRow(cells []string, lineIdx int, lines []string) string {
	if lineIdx >= 0 && lineIdx < len(lines) && equalCells(splitRow(lines[lineIdx]), cells) {
		return lines[lineIdx]
	}
	esc := make([]string, len(cells))
	for i, cell := range cells {
		esc[i] = strings.ReplaceAll(cell, "|", `\|`)
	}
	return "| " + strings.Join(esc, " | ") + " |"
}

func equalCells(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// splitRow is a GFM table line's cells: the outer pipes dropped, split on
// unescaped pipes, trimmed, escapes unescaped.
func splitRow(line string) (cells []string) {
	l := strings.TrimSpace(line)
	l = strings.TrimPrefix(l, "|")
	l = strings.TrimSuffix(l, "|")
	var cur strings.Builder
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l) && l[i+1] == '|':
			cur.WriteByte('|')
			i++
		case l[i] == '|':
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(l[i])
		}
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return
}

func (t *tableState) cols() int { return len(t.align) }

// --- rows ---

// insertRow puts an empty row at index at, which is clamped below the
// header and at most one past the end.
func (t *tableState) insertRow(at int) {
	at = clampInt(at, 1, len(t.rows))
	t.rows = append(t.rows, nil)
	copy(t.rows[at+1:], t.rows[at:])
	t.rows[at] = make([]string, t.cols())
	t.src = append(t.src, 0)
	copy(t.src[at+1:], t.src[at:])
	t.src[at] = -1
}

// deleteRow removes row i. The last row is kept: a table is at least its
// header. Deleting the header promotes the row below it.
func (t *tableState) deleteRow(i int) bool {
	if len(t.rows) <= 1 || i < 0 || i >= len(t.rows) {
		return false
	}
	t.rows = append(t.rows[:i], t.rows[i+1:]...)
	t.src = append(t.src[:i], t.src[i+1:]...)
	return true
}

// moveRowTo moves body row i into the gap before row gap, and says where it
// is then. The header neither moves nor gives up its place.
func (t *tableState) moveRowTo(i, gap int) (to int, moved bool) {
	if i < 1 || i >= len(t.rows) {
		return i, false
	}
	to = landing(i, clampInt(gap, 1, len(t.rows)))
	moveItem(t.rows, i, to)
	moveItem(t.src, i, to)
	return to, to != i
}

// landing is the index an item at i has once it moved into the gap before
// index gap: leaving its place closes it.
func landing(i, gap int) int {
	if gap > i {
		return gap - 1
	}
	return gap
}

func moveItem[T any](s []T, from, to int) {
	v := s[from]
	if from < to {
		copy(s[from:], s[from+1:to+1])
	} else {
		copy(s[to+1:from+1], s[to:from])
	}
	s[to] = v
}

// --- columns ---

// insertColumn puts an empty column at index at, clamped to the width.
func (t *tableState) insertColumn(at int) {
	at = clampInt(at, 0, t.cols())
	t.align = insertAt(t.align, at, alignTokens[alignNone])
	for i := range t.rows {
		t.rows[i] = insertAt(t.rows[i], at, "")
	}
}

// deleteColumn removes column i; the last column is kept.
func (t *tableState) deleteColumn(i int) bool {
	if t.cols() <= 1 || i < 0 || i >= t.cols() {
		return false
	}
	t.align = append(t.align[:i], t.align[i+1:]...)
	for r := range t.rows {
		t.rows[r] = append(t.rows[r][:i], t.rows[r][i+1:]...)
	}
	return true
}

// moveColumnTo moves column i into the gap before column gap, and says where
// it is then.
func (t *tableState) moveColumnTo(i, gap int) (to int, moved bool) {
	if i < 0 || i >= t.cols() {
		return i, false
	}
	to = landing(i, clampInt(gap, 0, t.cols()))
	moveItem(t.align, i, to)
	for r := range t.rows {
		moveItem(t.rows[r], i, to)
	}
	return to, to != i
}

// setAlign writes column col's alignment into the delimiter row.
func (t *tableState) setAlign(col int, a alignE) {
	if col >= 0 && col < t.cols() {
		t.align[col] = alignTokens[a]
	}
}

func insertAt(s []string, at int, v string) []string {
	s = append(s, "")
	copy(s[at+1:], s[at:])
	s[at] = v
	return s
}

// --- sort ---

// sortBody orders the rows below the header by column col, stably, numbers
// before text and each among themselves — a column of prices sorts as
// prices and a column of names as names, case ignored. An empty cell goes
// last either way: the gap in a column is not its largest value.
//
// The current cell stays the same one, wherever its row went.
func (t *tableState) sortBody(col int, desc bool) {
	if col < 0 || col >= t.cols() || len(t.rows) <= 2 {
		return
	}
	current := t.focusR
	idx := make([]int, len(t.rows)-1)
	for i := range idx {
		idx[i] = i + 1
	}
	sort.SliceStable(idx, func(a, b int) bool {
		ca, cb := t.rows[idx[a]][col], t.rows[idx[b]][col]
		if ca == "" || cb == "" {
			return ca != "" && cb == ""
		}
		if desc {
			ca, cb = cb, ca
		}
		return cellLess(ca, cb)
	})
	rows := make([][]string, len(t.rows))
	src := make([]int, len(t.src))
	rows[0], src[0] = t.rows[0], t.src[0]
	for i, from := range idx {
		rows[i+1], src[i+1] = t.rows[from], t.src[from]
		if from == current {
			t.focusR = i + 1
		}
	}
	t.rows, t.src = rows, src
}

// cellLess orders two cells: both numeric by value, else text by folded
// case, with a number before text. A number is a plain decimal — not the
// `NaN`, `Inf` and hex spellings ParseFloat also takes, which are words in
// a table and NaN would not even order.
func cellLess(a, b string) bool {
	fa, oka := cellNumber(a)
	fb, okb := cellNumber(b)
	switch {
	case oka && okb:
		return fa < fb
	case oka:
		return true
	case okb:
		return false
	}
	return strings.ToLower(a) < strings.ToLower(b)
}

var decimalRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

func cellNumber(s string) (f float64, ok bool) {
	s = strings.TrimSpace(s)
	if !decimalRe.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// --- paste and copy ---

// expandPasted turns a cell holding tabs or newlines — which only a paste
// puts there, the cells being fields with Tab and Enter captured — into a
// block of cells from that position on, growing the table as it goes. A
// spreadsheet's copy ends its lines with a tab for each blank trailing
// cell and the block with a newline; those add nothing. Text the cell held
// around the caret stays with the first and the last pasted cell, as it
// would in any field. Reports whether any cell was expanded.
func (t *tableState) expandPasted() (expanded bool) {
	for r := 0; r < len(t.rows); r++ {
		for col := 0; col < len(t.rows[r]); col++ {
			cell := t.rows[r][col]
			if !strings.ContainsAny(cell, "\t\n") {
				continue
			}
			expanded = true
			cell = strings.ReplaceAll(cell, "\r\n", "\n")
			lines := trimTrailingEmpty(strings.Split(cell, "\n"))
			for li, line := range lines {
				for ci, v := range trimTrailingEmpty(strings.Split(line, "\t")) {
					rr, cc := r+li, col+ci
					for rr >= len(t.rows) {
						t.insertRow(len(t.rows))
					}
					for cc >= t.cols() {
						t.insertColumn(t.cols())
					}
					t.rows[rr][cc] = strings.TrimSpace(v)
				}
			}
		}
	}
	return
}

// trimTrailingEmpty drops the empty fields at the end, keeping one.
func trimTrailingEmpty(fields []string) []string {
	for len(fields) > 1 && strings.TrimSpace(fields[len(fields)-1]) == "" {
		fields = fields[:len(fields)-1]
	}
	return fields
}

// tsv is rows as tab-separated lines, the shape a spreadsheet pastes.
func tsv(rows [][]string) string {
	lines := make([]string, len(rows))
	for i, r := range rows {
		lines[i] = strings.Join(r, "\t")
	}
	return strings.Join(lines, "\n")
}

// widestCells is the widest cell per column in runes, for the columns'
// initial widths.
func (t *tableState) widestCells() (runes []uint32) {
	runes = make([]uint32, t.cols())
	for _, r := range t.rows {
		for col, cell := range r {
			if col >= len(runes) {
				break
			}
			if n := uint32(len([]rune(cell))); n > runes[col] {
				runes[col] = n
			}
		}
	}
	return
}
