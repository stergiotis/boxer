package recordtable

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

const (
	// DefaultColumnWidth seeds a column that names no Width: what it shows
	// before the fit frame measures it, and what a column the fit never
	// reaches keeps.
	DefaultColumnWidth float32 = 120
	// DefaultRowHeight is the row height when Input.RowHeight is zero.
	DefaultRowHeight float32 = 18
	// MinSharedWidth is the least a column with a Share gets when it names no
	// Width.
	MinSharedWidth float32 = 120
	// RowNumColWidth is the fixed width of the leading "#" column. It is not
	// resizable, so it never acquires an override; it takes part in the
	// resolver's column list only to keep indices aligned with the EtColumn
	// sequence and the positional width read-back.
	RowNumColWidth float32 = 44
	// FitMaxRunes caps what a fit-frame cell measures ([FitRunes]), so a long
	// value never sizes its column to a paragraph.
	FitMaxRunes = 50
	// fitMaxRows bounds what the fit frame emits: the visible-range gate is
	// off for it.
	fitMaxRows = 200
	// DefaultWrapMaxLines is the tallest a wrapped row grows, in rows of
	// the grid's row height, when Input.WrapMaxLines is zero.
	DefaultWrapMaxLines = 12
	// WrapMaxRows bounds the page a grid wraps: past it every row keeps the
	// row height, since each row's height is sent on every frame.
	WrapMaxRows = 2000
	// wrapRowSlack is added to a wrapped row's measured content, so the
	// last line does not sit on the row's lower edge.
	wrapRowSlack float32 = 4
	// defaultScopeKey is the scope an empty Input.ScopeKey falls back to.
	defaultScopeKey = "recordtable"
	// keysScope is the frame around the table that captures the arrow keys,
	// one level under the scope key and above every cell.
	keysScope = "keys"
)

// Column is one grid column: which record column it shows and how.
type Column struct {
	// Arrow is the record column the cells come from. A negative index is a
	// column the host computes (Cell is then required); it is never sortable.
	Arrow int
	// Header is the caption; empty means the Arrow field name. A computed
	// column's Header is also its width identity, so two computed columns
	// with the same Header share a stored width.
	Header string
	// Sub are small, weak tags beside the caption — a type tag, a unit.
	Sub []string
	// Hover is the caption's hover text; empty means "name — type".
	Hover string
	// Width seeds the column before the fit frame and without an override;
	// zero means [DefaultColumnWidth].
	Width float32
	// NoFit leaves the column at Width when the grid fits the others to their
	// content: a column of free text under Input.WrapText, whose own width is
	// that of its longest paragraph on one line. A changed Width is applied
	// with the next fit (Input.Refit); a stored override wins over it.
	NoFit bool
	// NoResize disables user drag-resizing of the column (ADR-0440 (proposed)
	// §SD2) and omits the single-column width-reset item on its header menu.
	NoResize bool
	// Share, under Input.PaneWidth, gives the column a part of what the
	// others leave of the pane, in proportion to the other shares; Width is
	// then the least it gets, [MinSharedWidth] when zero.
	Share float32
	// From, under Input.PaneWidth, is the pane width the column is drawn
	// from: in a narrower pane it is left out, before the text of the others
	// is cut. Zero draws it always.
	From float32
	// WidthType discriminates the column's stored width (ADR-0151 §SD1): its
	// identity is the Arrow field name (or Header for a computed column) and
	// this, with Input.WidthView appended. Empty means the Arrow type's
	// String(), or "computed".
	WidthType string
	// Align sets the horizontal alignment of the column's header, group
	// aggregates, footer and leaf cells; [AlignAuto], the default,
	// right-aligns numeric columns and left-aligns string-like ones. A cell's
	// own [Cell.Align], [Cell.LeftAlign] or [Cell.RightAlign] overrides it.
	Align AlignE
	// Proportional renders the column's body, aggregate and footer cells in
	// the proportional Body face instead of Body.Mono (ADR-0440 (proposed)
	// §SD6), switching Go-side truncation and elision metrics to match.
	Proportional bool
	// Cell renders one record row's cell; nil means the un-glossed value
	// (gloss.FormatArrowElem), left-aligned when [StringLike]. Cell sets
	// Text and the look; the grid owns Selected and Untruncated.
	Cell func(row int64) Cell
	// NoSort keeps the header a label: a click does not sort by it.
	NoSort bool
	// DescFirst starts this column's sort descending on its first click —
	// a CPU or memory column, whose interesting end is the top. See
	// SortState.Apply.
	DescFirst bool
	// Agg is the built-in aggregate a grouped grid (ADR-0336) or summary
	// footer (ADR-0440 (proposed) §SD4) computes for this column: a fold over
	// the leaves, merged upward, so a parent's mean is never an average of
	// averages. AggNone, the default, computes nothing.
	Agg AggE
	// AggCell, when set, draws the column's cell on a group line and wins
	// over Agg; the host computes what the built-ins do not offer. Read by
	// the renderer (M1 of ADR-0336), not by the layout.
	AggCell func(g Group) Cell
	// FooterCell, when set, draws the column's cell in the non-scrolling
	// summary footer row and wins over Agg (ADR-0440 (proposed) §SD4).
	FooterCell func(v AggValue, count int64) Cell
	// at is the column's index among those the host passed, set where
	// Input.PaneWidth leaves columns out.
	at int
}

// Input is one frame of a grid over an Arrow record.
type Input struct {
	Ids *c.WidgetIdStack
	// ScopeKey tells two grids under one host apart; empty means a package
	// default.
	ScopeKey string
	// Record holds the rows; nil draws the headers over no rows.
	Record arrow.RecordBatch
	// Columns are drawn in order after the "#" column.
	Columns []Column
	// Widths, when set, resolves each column's width from the user's stored
	// overrides and captures their drags (ADR-0151). Acquire one per grid with
	// [State.Widths] (or [State.AcquireWidths]), or share one across grids
	// with [AcquireWidths].
	Widths *colwidth.Resolver
	// TableTag is the instance-tier scope of the stored widths; empty means
	// ScopeKey, then the package default. Keep it stable: changing it orphans
	// every width stored under the old one.
	TableTag string
	// WidthView is appended to every column's width type, the "#" column's
	// included. A host that renders one column two ways gives each grid its
	// own (play: ";view=row" and ";view=attr"), so the column tier, which
	// crosses tables, does not carry a width fitted to one into the other.
	WidthView string
	// Sort marks the sorted column's header; nil leaves every header a label.
	// The grid does not apply a click to it — see Result.SortClicked.
	Sort *SortState
	// Order is the display→record permutation, nil for record order —
	// typically Sort.Order(Record), or a filter's rows. A changed permutation
	// must be a new slice or length (as Sort.Order returns), since both
	// GroupState and State key their caches on the slice's identity. A row
	// listed twice is drawn twice under the same widget ids, which egui reports
	// as a clash; list each record row at most once.
	Order []int64
	// PageStart and PageEnd window the display positions drawn, end
	// exclusive; a zero PageEnd draws to the end.
	PageStart int64
	PageEnd   int64
	// Selected is the selected record row, read only while HasSelection is
	// set — so the zero Input selects nothing rather than row 0. Ignored when
	// Selection is non-nil.
	Selected     int64
	HasSelection bool
	// Selection, when non-nil, manages single- or multi-row selection
	// (ADR-0440 (proposed) §SD5) and takes precedence over Selected /
	// HasSelection. Apply gestures each frame with [SelectionState.Apply].
	Selection *SelectionState
	// RowKey, when non-nil, scopes per-row cell widget IDs by domain key
	// instead of row ordinal ([CellHandleForKey]) and rebinds Selection across
	// replaced RecordBatch values (ADR-0440 (proposed) §SD5). Use
	// [RowKeyColumn] to derive keys from an Arrow column.
	RowKey func(row int64) string
	// ScrollTo is a record row to bring into view this frame, read only while
	// HasScrollTo is set. It is applied on every frame that asks, over the
	// person's own scrolling, so a host asks for the few frames it needs — a
	// tail that grew, a row an agent selected — and not all the time. The
	// last row lands at the lower edge, any other in the middle. A grouped
	// grid reveals through GroupState and does not read it.
	ScrollTo    int64
	HasScrollTo bool
	// Groups, when set and active, draws the rows grouped (ADR-0336): the
	// state's layout is the line sequence in place of the permutation, a
	// group line is a full-width band with the aggregates its columns
	// declare, and a leaf keeps its record row. The grid applies no group
	// gesture itself: the host passes the Result to GroupState.Apply, or
	// routes it first.
	Groups *GroupState
	// SelectedKeyRow highlights the group line of a KeyIsRow level whose key
	// reads as this row — the source row an exploded record's host selected
	// — read only while HasSelectedKeyRow is set.
	SelectedKeyRow    int64
	HasSelectedKeyRow bool
	// StickyColumns pins the first N drawn data columns after "#" on flat
	// grids (ADR-0440 (proposed) §SD2). Grouped grids keep only the "#" gutter
	// pinned so full-width group bands are not split.
	StickyColumns int
	// NoHeader omits the header row while still resolving column alignments
	// upfront (ADR-0440 (proposed) §SD2).
	NoHeader bool
	// NoCopy disables the focused Command+C TSV clipboard shortcut (ADR-0440
	// (proposed) §SD1).
	NoCopy bool
	// ShowFooter renders a non-scrolling summary footer row pinned below the
	// body and synced horizontally with the columns (ADR-0440 (proposed)
	// §SD4). Setting any Column.FooterCell also enables the footer.
	ShowFooter bool
	// FooterLabel labels the first non-aggregating column of the summary
	// footer row when no Column.FooterCell occupies it.
	FooterLabel string
	// Refit asks egui_table to fit the columns to their content this frame,
	// on top of the fit the grid asks for itself when its column set changes.
	// Play asks on every new result, so the widths belong to the result on
	// screen; a grid over a polled table should not, or the columns move
	// under the reader on every poll.
	Refit bool
	// CellsKey, when non-nil, lets the grid replay the previous frame's cell
	// bytes instead of rebuilding them: on a frame whose CellsKey equals the
	// last one, with the same window, selection, sort and columns, and no
	// cell clicked, hovered or focused, the capture is sent again. It must
	// name everything the grid cannot see — the record, the order, whatever
	// a Column.Cell reads — and be comparable with ==. A key that misses an
	// input shows stale cells; nil, the default, rebuilds every frame.
	CellsKey any
	// PaneWidth, when positive, lays the columns out for a pane that wide in
	// points (c.CapturePaneSize): one with a Column.From above it is left
	// out, and one with a Column.Share takes its part of the rest. As soon as
	// a column has a share, the others keep their Width rather than being
	// fitted to their content, or the rest could not be told. The grid fits
	// anew when the width changes; Refit is not needed for it. A width the
	// person dragged stays.
	PaneWidth float32
	// RowHeight is zero for [DefaultRowHeight].
	RowHeight float32
	// WrapText wraps the text of free-text cells (those a [Cell] left-aligns)
	// at the column's width, line breaks kept, and gives each row the height
	// its tallest cell needs, measured on the frame it is drawn and applied
	// from the next. A row grows at most WrapMaxLines row heights; a cell cut
	// there shows its whole text on hover. A grouped grid, and a page of more
	// than [WrapMaxRows] rows, keep one line per row. It turns the CellsKey
	// replay off, as every frame measures the cells drawn.
	WrapText bool
	// WrapMaxLines is zero for [DefaultWrapMaxLines].
	WrapMaxLines int
	// NoRowNumbers leaves out the leading "#" column, for a grid whose rows
	// carry their own identity (a path, a PID).
	NoRowNumbers bool
	// MaxHeight, when positive, is a ceiling: the grid takes what its rows
	// need and stops there. Zero fills the rest of the pane, which is what a
	// grid that is the last thing in its tab wants.
	MaxHeight float32
	// State is required and kept at one address across frames.
	State *State
}

type wrapProbe struct {
	row   int64
	probe uint64
}

// State is what a grid keeps between frames. The zero value is ready.
type State struct {
	// sig is the column identity the widths were last fitted to; a change
	// asks egui_table to fit again, once.
	sig string
	// paneW is the Input.PaneWidth, in whole points, the columns were last
	// laid out for; paneSig, paneOv and paneHas hold the override snapshot
	// Share columns were sized against so a live drag does not re-seed
	// neighbour columns mid-gesture.
	paneW   int
	paneSig string
	paneOv  []float64
	paneHas []bool
	// again asks for the first fit a second time: egui_table sizes every
	// column to its content when it is first shown, whatever width it is
	// given, so a NoFit column can have its own only after the first report.
	again bool
	// fits says of each of Input.Columns whether this frame fits it to its
	// content. The others draw their text cut on that frame too: egui_table
	// widens any column to what its cells take.
	fits []bool
	// align is the resolved alignment of each of Input.Columns, derived
	// before headers and group aggregates draw so both line up from the first
	// frame.
	align []AlignE
	// fitLeaves is how many record rows the last fit measured, drawnLeaves
	// how many the last frame drew: a fit made over group lines alone, or
	// over the row or two that were in view, is made again once more show.
	fitLeaves, drawnLeaves int64
	// keyFrame is the id of the frame that captures the arrow keys (keys.go).
	keyFrame uint64
	// widthsSeen is set after the first width report: that report is the
	// crate's first-show fit, not a drag.
	widthsSeen bool
	// widthsInit and widths latch a single-grid resolver acquired via
	// State.AcquireWidths or State.Widths.
	widthsInit bool
	widths     *colwidth.Resolver
	// applyGen moves the epoch the binding applies widths under, so the fit
	// frame re-applies stored overrides egui_table's first show replaced.
	applyGen uint32
	// orderPtr, orderLen, orderRows, orderSample and orderInv cache the
	// record-row → display-position inverse for a caller-supplied Input.Order
	// slice so localOf stays O(1) across frames.
	orderPtr    *int64
	orderLen    int
	orderRows   int64
	orderSample [3]int64
	orderInv    []int64
	// footer* caches the flat-table summary footer accumulators over
	// (Record, Order, column Agg declarations).
	footerValid       bool
	footerRec         arrow.RecordBatch
	footerOrderPtr    *int64
	footerOrderLen    int
	footerOrderSample [3]int64
	footerN           int64
	footerCount       int64
	footerDecls       []footerAggDecl
	footerVals        []AggValue
	// cells is the replay cache Input.CellsKey turns on.
	cells cellsCache
	// rowH is each record row's height under Input.WrapText, as last
	// measured, rowCut the rows a cell was cut in at the ceiling, rowProbed
	// the width hash each row was last probed at, wrapProbes the cell rect
	// probes emitted last frame to drain before EtRowHeight, and wrapRec
	// the record they were measured on.
	rowH       map[int64]float32
	rowCut     map[int64]bool
	rowProbed  map[int64]uint64
	wrapProbes []wrapProbe
	wrapRec    arrow.RecordBatch
}

// Result is what one frame of the grid produced. Its readbacks — the clicks
// and the widths — describe the previous frame's response, one frame late.
type Result struct {
	// Clicked is the record row whose cell was primary-clicked, or the one the
	// arrow keys moved to from the selected row, -1 for none. The grid does
	// not select it; the host does, through Selected or Selection.Apply.
	Clicked int64
	// Activated is the record row whose cell was double-clicked, or activated
	// with Enter while selected and visible, -1 for none (ADR-0440 (proposed)
	// §SD1).
	Activated int64
	// CopyRequest is the TSV text the person asked to copy with Command+C on
	// the selected row(s) this frame, empty when no copy fired (ADR-0440
	// (proposed) §SD1). The widget holds no clipboard capability; the host
	// writes CopyRequest through clipboardbroker.Write.
	CopyRequest string
	// Copied is the number of selected rows formatted into CopyRequest this
	// frame, 0 when no copy fired (ADR-0440 (proposed) §SD1).
	Copied int
	// MenuRow and MenuColumn are the cell that was right-clicked or
	// long-touched: its record row, -1 for none, and its index into the
	// Input.Columns the host passed, -1 for the "#" column. MenuColumn is read
	// only while MenuRow is not -1. The grid neither selects the row nor opens
	// a menu; the host does what the gesture means there.
	MenuRow    int64
	MenuColumn int
	// SortClicked is the Arrow column whose header was clicked, -1 for none.
	// The host applies it — Sort.Apply(res) — or routes it first (play sends
	// it through set_table_options as the person's gesture).
	SortClicked int
	// sortDescFirst is the clicked column's DescFirst, for Apply.
	sortDescFirst bool
	// GroupToggled is the group — an index into Groups.Layout().Groups —
	// whose band, chevron or keyboard disclosure key folded or unfolded it,
	// -1 for none.
	GroupToggled int32
	// GroupClicked is the key row of a KeyIsRow group line whose band was
	// clicked, -1 for none; the host selects it, and the chevron still
	// toggles.
	GroupClicked int64
	// GroupOrderClicked is the level whose grouped column's header was
	// clicked, -1 for none: the gesture that reverses that level's order.
	GroupOrderClicked int
	// VisibleFrom and VisibleTo are the display positions [from, to) the
	// table drew last frame, both zero before its first report: what a host
	// that follows a tail reads to see that the person scrolled away from it.
	VisibleFrom int64
	VisibleTo   int64
	// Err is set when the input is unusable; the grid then draws a short
	// message in its place.
	Err error
	// WidthsErr is a failed write of captured widths; the resolver keeps
	// them and the next frame retries.
	WidthsErr error

	// Selection gesture details consumed by SelectionState.Apply.
	selToggle bool
	selExtend bool
	selAll    bool
	selRange  []int64
	selLeaves []int64
	selRec    arrow.RecordBatch
	selRowKey func(row int64) string
}

// Render draws in.Record as an egui_table grid: a "#" column of record row
// numbers, then in.Columns with their resolved widths, sortable headers and
// inset, full-cell click targets ([Chrome]). Widths come from the user's
// stored overrides, else egui_table's fit to the content on the first frame
// with rows, on any frame the column set changes, and on any frame the host
// asks (Input.Refit); a drag is captured back to the resolver. After a click
// in it the grid has the keyboard, and the arrow keys, Home, End and the page
// keys move the selection (Result.Clicked). A cell cut at its column's edge
// shows its whole text on hover.
func Render(in Input) (res Result) {
	res.Clicked, res.Activated, res.SortClicked = -1, -1, -1
	res.MenuRow, res.MenuColumn = -1, -1
	res.GroupToggled, res.GroupClicked, res.GroupOrderClicked = -1, -1, -1
	res.selRec, res.selRowKey = in.Record, in.RowKey
	scopeKey := in.ScopeKey
	if scopeKey == "" {
		scopeKey = defaultScopeKey
	}
	if in.Ids == nil {
		res.Err = errors.New("no Ids")
		for rt := range c.RichTextLabel("recordtable: " + res.Err.Error()) {
			rt.Weak()
		}
		return
	}
	for range c.IdScope(in.Ids.PrepareStr(scopeKey)) {
		res.Err = in.validate()
		if res.Err != nil {
			for rt := range c.RichTextLabel("recordtable: " + res.Err.Error()) {
				rt.Weak()
			}
			return
		}
		if in.Selection != nil {
			in.Selection.bind(in.Record, in.RowKey)
		}
		km := flatKeyMask
		if in.grouped() {
			km = groupedKeyMask
		}
		kf := c.Frame(in.Ids.PrepareStr(keysScope)).CaptureKeys(uint64(km))
		if cm := in.keyChordMask(); cm != 0 {
			kf = kf.CaptureKeyChords(uint64(cm), uint8(keycodes.ModCommand))
		}
		in.State.keyFrame = kf.Id()
		for range kf.KeepIter() {
			in.render(&res, scopeKey)
		}
		// The frame senses no click, so a click on a cell asks for the focus.
		if res.Clicked >= 0 || res.Activated >= 0 {
			c.RequestFocus(in.State.keyFrame)
		}
	}
	return
}

// RenderGrid is [Render], kept under its original name for existing callers.
func RenderGrid(in Input) (res Result) {
	return Render(in)
}

func (in *Input) validate() (err error) {
	if in.State == nil {
		return errors.New("no State")
	}
	if in.CellsKey != nil && !reflect.TypeOf(in.CellsKey).Comparable() {
		return errors.New("CellsKey of type " + reflect.TypeOf(in.CellsKey).String() + " is not comparable")
	}
	ncols := 0
	if in.Record != nil {
		ncols = int(in.Record.NumCols())
	}
	for i := range in.Columns {
		col := &in.Columns[i]
		switch {
		case col.Arrow < 0 && col.Cell == nil:
			return errors.New("column " + strconv.Itoa(i) + " is computed but has no Cell")
		case in.Record != nil && col.Arrow >= ncols:
			return errors.New("column " + strconv.Itoa(i) + " names Arrow column " + strconv.Itoa(col.Arrow) + " of " + strconv.Itoa(ncols))
		}
	}
	return
}

// sourceRows is how many rows the permutation names: the record's, or the
// order's.
func (in *Input) sourceRows() (total int64) {
	if in.Record == nil {
		return
	}
	total = in.Record.NumRows()
	if in.Order != nil {
		total = int64(len(in.Order))
	}
	return
}

// grouped reports whether the frame draws the rows grouped.
func (in *Input) grouped() bool { return in.Groups != nil && in.Groups.Active() }

// displayRows is the first display position drawn and how many follow —
// over the layout's lines when the rows are grouped, else the permutation.
func (in *Input) displayRows(lay *Layout) (start int64, n int64) {
	if in.Record == nil {
		return
	}
	total := in.sourceRows()
	if lay != nil {
		total = lay.Len()
	}
	end := total
	if in.PageEnd > 0 {
		end = min(in.PageEnd, total)
	}
	start = min(max(in.PageStart, 0), end)
	n = end - start
	return
}

// selection is the legacy single-row selection, ok false when there is none.
func (in *Input) selection() (row int64, ok bool) {
	if !in.HasSelection || in.Selected < 0 {
		return -1, false
	}
	return in.Selected, true
}

func (in *Input) primarySelection() (row int64, ok bool) {
	if in.Selection != nil {
		return in.Selection.Primary()
	}
	return in.selection()
}

func (in *Input) isRowSelected(row int64) bool {
	if row < 0 {
		return false
	}
	if in.Selection != nil {
		return in.Selection.Has(row)
	}
	sel, ok := in.selection()
	return ok && row == sel
}

func (in *Input) multiSelectionPaint() bool {
	return in.Selection != nil && in.Selection.Count() > 1
}

func (in *Input) activeViewLeaves(lay *Layout) (out []int64) {
	if in.Record == nil {
		return nil
	}
	numRows := in.Record.NumRows()
	if lay != nil {
		out = make([]int64, 0, len(lay.leafRow))
		lay.walkOrderedLeaves(0, func(r int64) {
			if r >= 0 && r < numRows {
				out = append(out, r)
			}
		})
		return out
	}
	total := in.sourceRows()
	out = make([]int64, 0, total)
	for pos := range total {
		if r := in.recordRow(pos); r >= 0 {
			out = append(out, r)
		}
	}
	return out
}

func (in *Input) rangeLeaves(lay *Layout, target int64) (out []int64) {
	if in.Selection == nil || !in.Selection.Multi || target < 0 || in.Record == nil {
		return nil
	}
	anchor, ok := in.Selection.Anchor()
	if !ok {
		return nil
	}
	if lay != nil {
		aLine := lay.PosOf(anchor)
		tLine := lay.PosOf(target)
		if aLine < 0 || tLine < 0 {
			return nil
		}
		lo, hi := min(aLine, tLine), max(aLine, tLine)
		out = make([]int64, 0, hi-lo+1)
		for pos := lo; pos <= hi; pos++ {
			if !lay.Lines[pos].IsGroup() && lay.Lines[pos].Row >= 0 {
				out = append(out, lay.Lines[pos].Row)
			}
		}
		return out
	}
	total := in.sourceRows()
	aPos, aOk := in.localOf(anchor, 0, total)
	tPos, tOk := in.localOf(target, 0, total)
	if !aOk || !tOk {
		return nil
	}
	lo, hi := min(aPos, tPos), max(aPos, tPos)
	out = make([]int64, 0, hi-lo+1)
	for pos := lo; pos <= hi; pos++ {
		if r := in.recordRow(pos); r >= 0 {
			out = append(out, r)
		}
	}
	return out
}

// cellRows is the display rows [lo, hi) of an n-row window whose cells are
// emitted: the rows egui_table reported visible last frame (rb, re, ok).
// A table that has reported no range — the first frame on screen, or every
// frame of one that has never been, in a dock tab never raised — gets a
// screenful, around anchor when the grid scrolls to one (c.EtFallbackRows).
// A fit frame measures the cells it is given, so it gets the visible rows
// too — the fit belongs to what the reader sees — capped at fitMaxRows; only
// when last frame showed nothing (the first frame, or one with no rows) does
// it fall back to the window's first rows.
func cellRows(n int64, rb, re uint64, ok, refit bool, screenful uint64, anchor int64) (lo, hi int64) {
	if ok {
		lo, hi = min(int64(rb), n), min(int64(re), n)
	}
	if !refit {
		if !ok {
			flo, fhi := c.EtFallbackRows(uint64(n), screenful, anchor)
			return int64(flo), int64(fhi)
		}
		return
	}
	if !ok || hi <= lo {
		lo, hi = 0, n
	}
	hi = min(hi, lo+fitMaxRows)
	return
}

// fitEnoughLeaves is how many record rows make a fit worth keeping.
const fitEnoughLeaves = 8

// thinFit reports whether the columns were fitted to so few record rows that
// the ones now drawn should be measured too: grouped lines folded when the fit
// was made, or a grid that had only its first line in view. It settles, since
// each further fit measures at least twice as many.
func thinFit(fitted, drawn, total int64) (thin bool) {
	return fitted < min(fitEnoughLeaves, total) && drawn >= max(2*fitted, 1)
}

// leavesIn counts the record rows among the display positions [lo, hi).
func (in *Input) leavesIn(lay *Layout, lo, hi int64) (n int64) {
	if lay == nil {
		return max(hi-lo, 0)
	}
	for _, ln := range lay.Lines[lo:max(hi, lo)] {
		if !ln.IsGroup() {
			n++
		}
	}
	return
}

// cellRoom is the width between the insets of each column, as egui_table last
// reported the columns, else as resolved.
func (in *Input) cellRoom(et c.EndETableFluid, resolved []float64, pad float32) (avail []float32) {
	avail = make([]float32, len(resolved))
	fetched, ok := et.ColumnWidths()
	for i, w := range resolved {
		avail[i] = float32(w) - 2*pad
		if ok && i < len(fetched) {
			avail[i] = fetched[i] - 2*pad
		}
	}
	return
}

func orderSampleOf(order []int64) [3]int64 {
	n := len(order)
	if n == 0 {
		return [3]int64{-1, -1, -1}
	}
	return [3]int64{order[0], order[n/2], order[n-1]}
}

func (inst *State) rebuildOrderInv(order []int64, numRows int64) {
	const highWater, shrinkAt = 4096, 256
	if int64(cap(inst.orderInv)) >= numRows && !(cap(inst.orderInv) > highWater && numRows <= shrinkAt) {
		inst.orderInv = inst.orderInv[:numRows]
	} else {
		inst.orderInv = make([]int64, numRows)
	}
	for i := range inst.orderInv {
		inst.orderInv[i] = -1
	}
	for pos := len(order) - 1; pos >= 0; pos-- {
		if r := order[pos]; r >= 0 && r < numRows {
			inst.orderInv[r] = int64(pos)
		}
	}
	if len(order) > 0 {
		inst.orderPtr = &order[0]
	} else {
		inst.orderPtr = nil
	}
	inst.orderLen = len(order)
	inst.orderRows = numRows
	inst.orderSample = orderSampleOf(order)
}

// localOf is where in the window of n positions from start a record row is
// drawn, ok false when it is not in it.
func (in *Input) localOf(row, start, n int64) (local int64, ok bool) {
	if in.Record == nil || row < 0 || row >= in.Record.NumRows() || n <= 0 {
		return -1, false
	}
	if in.Order == nil {
		local = row - start
		return local, local >= 0 && local < n
	}
	if len(in.Order) == 0 {
		return -1, false
	}
	end := min(start+n, int64(len(in.Order)))
	if in.Sort != nil && len(in.Sort.order) == len(in.Order) && &in.Sort.order[0] == &in.Order[0] &&
		row < int64(len(in.Sort.inv)) {
		if pos := in.Sort.inv[row]; pos >= 0 && int(pos) < len(in.Order) && in.Order[pos] == row {
			return pos - start, pos >= start && pos < end
		}
	}
	if st := in.State; st != nil {
		numRows := in.Record.NumRows()
		if st.orderPtr != &in.Order[0] || st.orderLen != len(in.Order) ||
			st.orderRows != numRows || st.orderSample != orderSampleOf(in.Order) {
			st.rebuildOrderInv(in.Order, numRows)
		}
		pos := st.orderInv[row]
		if pos >= 0 && (int(pos) >= len(in.Order) || in.Order[pos] != row) {
			st.rebuildOrderInv(in.Order, numRows)
			pos = st.orderInv[row]
		}
		if pos < 0 {
			return -1, false
		}
		return pos - start, pos >= start && pos < end
	}
	for pos := max(start, 0); pos < end; pos++ {
		if in.recordRow(pos) == row {
			return pos - start, true
		}
	}
	return -1, false
}

// recordRow maps a display position to the record row drawn there, -1 when
// Order names a row the record does not have.
func (in *Input) recordRow(pos int64) (row int64) {
	row = pos
	if in.Order != nil {
		row = in.Order[pos]
	}
	if row < 0 || row >= in.Record.NumRows() {
		return -1
	}
	return
}

// WidthColumns names the grid's columns for the resolver, index-aligned with
// the EtColumn sequence: the "#" column first unless NoRowNumbers, then
// in.Columns. A host passes it to colwidth.Resolver.Clear or ClearAll.
func (in *Input) WidthColumns() (cols []colwidth.Column) {
	var schema *arrow.Schema
	if in.Record != nil {
		schema = in.Record.Schema()
	}
	return WidthColumns(schema, in.Columns, in.WidthView, !in.NoRowNumbers)
}

// WidthColumns names columns for the resolver as [RenderGrid] does, from the
// schema alone: the "#" column when rowNumbers, then each column's Arrow
// field name (a computed column's Header) and width type, view appended to
// every type. Identity is the raw field name rather than the caption, which
// a host may derive and change; the type takes part so a column that changes
// type drops its stored width.
func WidthColumns(schema *arrow.Schema, columns []Column, view string, rowNumbers bool) (cols []colwidth.Column) {
	cols = make([]colwidth.Column, 0, len(columns)+1)
	if rowNumbers {
		cols = append(cols, colwidth.Column{Name: "#", Type: "rownum" + view})
	}
	for i := range columns {
		col := &columns[i]
		name, typ := col.Header, col.WidthType
		if col.Arrow >= 0 && schema != nil && col.Arrow < schema.NumFields() {
			f := schema.Field(col.Arrow)
			name = f.Name
			if typ == "" {
				typ = f.Type.String()
			}
		}
		if typ == "" {
			typ = "computed"
		}
		cols = append(cols, colwidth.Column{Name: name, Type: typ + view})
	}
	return
}

func widthSignature(cols []colwidth.Column) (sig string) {
	var sb strings.Builder
	for _, col := range cols {
		sb.WriteString(col.Name)
		sb.WriteByte(0)
		sb.WriteString(col.Type)
		sb.WriteByte(1)
	}
	return sb.String()
}

func (in *Input) field(col *Column) (f arrow.Field, ok bool) {
	if col.Arrow < 0 || in.Record == nil {
		return
	}
	return in.Record.Schema().Field(col.Arrow), true
}

// lead is the number of columns before in.Columns: 1 for the "#" column, or
// 0. Column i of in.Columns sits at table position lead+i.
func (in *Input) lead() (n int) {
	if in.NoRowNumbers {
		return 0
	}
	return 1
}

// hostColumn is the index column i of in.Columns has among the columns the
// host passed: i, unless the pane's width left some out.
func (in *Input) hostColumn(i int) int {
	if in.PaneWidth > 0 {
		return in.Columns[i].at
	}
	return i
}

// readCell notes what the button or sparkline canvas of the cell at a record
// row and a host's column reported: a primary click, a double-click
// activation, or the gesture that asks for a menu.
func (inst *Result) readCell(resp c.ResponseFlagsE, row int64, column int) (clicked bool) {
	if resp.HasPrimaryClicked() {
		inst.Clicked = row
		clicked = true
	}
	if resp.HasDoubleClicked() {
		inst.Clicked = row
		inst.Activated = row
		clicked = true
	}
	if resp.HasSecondaryClicked() || resp.HasLongTouched() {
		inst.MenuRow, inst.MenuColumn = row, column
	}
	return clicked
}

// CellHandle is the handle of the button [RenderGrid] draws for a cell, for a
// test that scripts a response to it; a host reads its clicks from [Result].
// ids stands in the scope RenderGrid is called in and scopeKey is
// Input.ScopeKey. position counts the columns drawn, from 1 after the "#"
// column at 0, or from 0 under Input.NoRowNumbers.
func CellHandle(ids *c.WidgetIdStack, scopeKey string, row int64, position int) (h widgethandle.WidgetHandle) {
	if scopeKey == "" {
		scopeKey = defaultScopeKey
	}
	pos := uint64(position)
	for range c.IdScope(ids.PrepareStr(scopeKey)) {
		for range c.IdScope(ids.PrepareStr(keysScope)) {
			for range c.IdScope(ids.PrepareSeq(uint64(row))) {
				for range c.IdScope(ids.PrepareSeq(pos ^ CellFrameSalt)) {
					h = widgethandle.Make(ids.PrepareSeq(pos).Derive())
				}
			}
		}
	}
	return
}

// visibleColumns returns the columns whose From threshold w reaches, recording
// each surviving column's original host index in col.at.
func visibleColumns(columns []Column, w float32) (out []Column) {
	out = make([]Column, 0, len(columns))
	for i, col := range columns {
		if col.From > w {
			continue
		}
		col.at = i
		out = append(out, col)
	}
	return out
}

// sizeSharedColumns works out the widths of sharing columns across a pane w
// wide, subtracting any user overrides (ov/hasOv, indexed with lead offset)
// before dividing what remains.
func sizeSharedColumns(columns []Column, w float32, lead int, ov []float64, hasOv []bool) []Column {
	anyShare := false
	for i := range columns {
		if columns[i].Share > 0 {
			anyShare = true
			break
		}
	}
	if !anyShare {
		return columns
	}
	out := slices.Clone(columns)
	rest, shares := w-float32(lead)*RowNumColWidth, float32(0)
	for i := range out {
		col := &out[i]
		col.NoFit = true
		if idx := lead + i; idx < len(hasOv) && idx < len(ov) && hasOv[idx] {
			rest -= float32(ov[idx])
			continue
		}
		if col.Share > 0 {
			shares += col.Share
		} else {
			if col.Width <= 0 {
				col.Width = DefaultColumnWidth
			}
			rest -= col.Width
		}
	}
	for i := range out {
		col := &out[i]
		if idx := lead + i; col.Share <= 0 || (idx < len(hasOv) && idx < len(ov) && hasOv[idx]) {
			continue
		}
		floor := col.Width
		if floor <= 0 {
			floor = MinSharedWidth
		}
		if shares > 0 {
			col.Width = max(rest*col.Share/shares, floor)
		} else {
			col.Width = floor
		}
	}
	return out
}

// layOutColumns is the columns a pane w wide has room for, with the widths of
// the sharing ones worked out. lead is the number of columns drawn before them.
func layOutColumns(columns []Column, w float32, lead int) (out []Column) {
	return sizeSharedColumns(visibleColumns(columns, w), w, lead, nil, nil)
}

func overrideCleared(prev, cur []bool) bool {
	if len(prev) != len(cur) {
		return false
	}
	for i := range prev {
		if prev[i] && !cur[i] {
			return true
		}
	}
	return false
}

func (in *Input) render(res *Result, scopeKey string) {
	ids, st := in.Ids, in.State
	hostCols := in.Columns
	density := styletokens.ActiveDensity()
	pad := CellPadX(density)
	floor := DragMinWidth(density)
	var lay *Layout
	if in.grouped() {
		lay, res.Err = in.Groups.LayoutFor(in.Record, in.Order, in.sourceRows(), hostCols)
		if res.Err != nil {
			for rt := range c.RichTextLabel("recordtable: " + res.Err.Error()) {
				rt.Weak()
			}
			return
		}
	}
	start, n := in.displayRows(lay)
	lead := in.lead()
	tag := in.TableTag
	if tag == "" {
		tag = scopeKey
	}

	if in.PaneWidth > 0 {
		in.Columns = visibleColumns(hostCols, in.PaneWidth)
	}
	cols := in.WidthColumns()
	colSig := widthSignature(cols)
	if in.PaneWidth > 0 {
		w := int(in.PaneWidth)
		paneChanged := w != st.paneW
		if paneChanged {
			st.paneW, in.Refit = w, true
		}
		if in.Widths != nil {
			curOv, curHas := in.Widths.Lookup(tag, cols, 0)
			if paneChanged || colSig != st.paneSig || in.Refit || overrideCleared(st.paneHas, curHas) {
				st.paneSig, st.paneOv, st.paneHas = colSig, curOv, curHas
			}
		} else {
			st.paneSig, st.paneOv, st.paneHas = colSig, nil, nil
		}
		in.Columns = sizeSharedColumns(in.Columns, in.PaneWidth, lead, st.paneOv, st.paneHas)
	}

	// A width the user set outranks the seed (ADR-0151); the seed is the
	// default for columns they have not touched.
	seeds := make([]float64, 0, len(cols))
	if lead > 0 {
		seeds = append(seeds, float64(RowNumColWidth))
	}
	for i := range in.Columns {
		w := in.Columns[i].Width
		if w <= 0 {
			w = DefaultColumnWidth
		}
		seeds = append(seeds, float64(w))
	}
	resolved := seeds
	if in.Widths != nil {
		// Font size 0: the grid has no single text size to attribute a width
		// to; zero disables rescaling, the documented meaning.
		resolved = in.Widths.Resolve(tag, cols, 0, append([]float64(nil), seeds...))
	}

	// egui_table keeps its own width per column *position* and fits to
	// content only on a table's first show — so without a fit of our own a
	// changed column set inherits the old widths by position. The fit waits
	// for rows unless the host asks: fitted on an empty grid, a column would
	// be as wide as its header and no more. It is one frame: fitting
	// continuously would move the columns while the user reads.
	refit := in.Refit || st.again
	st.again = false
	if !refit && thinFit(st.fitLeaves, st.drawnLeaves, in.sourceRows()) {
		refit = true
	}
	if colSig != st.sig && n > 0 {
		st.sig, refit = colSig, true
	}
	if refit {
		if in.Widths != nil {
			// The read-back lags, so the fit's result lands a report after
			// this frame; without the settle window it reads as a drag and
			// every fitted column acquires an override nobody asked for.
			in.Widths.MarkReseed(tag)
		}
		// The binding applies Go's widths only when the epoch moves, and the
		// stored widths were applied on an earlier frame whose first-show
		// fit replaced them; a generation of the grid's own re-applies them.
		st.applyGen++
	}

	if lead > 0 {
		c.EtColumn(float32(resolved[0])).Resizable(false).Send()
	}
	st.fits = st.fits[:0]
	for i := range in.Columns {
		resizable := !in.Columns[i].NoResize
		col := c.EtColumn(float32(resolved[lead+i])).
			Resizable(resizable)
		if resizable {
			col = col.RangeMinMax(floor, MaxColumnWidth)
		}
		// A column carrying an override or NoResize sits the fit out, or every
		// stored drag would be measured away.
		fit := refit && resizable && !in.Columns[i].NoFit && resolved[lead+i] == seeds[lead+i]
		st.fits = append(st.fits, fit)
		if fit {
			col = col.AutoSizeThisFrame(true)
		}
		col.Send()
	}

	rowHeight := in.RowHeight
	if rowHeight <= 0 {
		rowHeight = RowHeight(density)
	}
	striped := density == styletokens.DensityStandard
	wrap := in.WrapText && lay == nil && n <= WrapMaxRows
	if wrap {
		in.sendRowHeights(start, n, rowHeight)
		if refit && n > 0 {
			// Wrapping waits out the fit frame; schedule the post-fit frame
			// so probes are emitted and applied even when idle.
			c.RequestRepaint()
		}
	} else {
		st.rowH, st.rowCut, st.rowProbed, st.wrapProbes, st.wrapRec = nil, nil, nil, nil, nil
	}
	sticky := lead
	if lay == nil && in.StickyColumns > 0 {
		sticky = lead + min(in.StickyColumns, len(in.Columns))
	}
	numHeaders := uint32(1)
	if in.NoHeader {
		numHeaders = 0
	}
	// Zebra striping runs in Standard density only (IDS tables pattern); a
	// grouped grid paints its own stripes in its row blocks so egui_table's
	// per-cell stripe does not cover a group line's band and label.
	et := c.EndETable(ids.PrepareStr("table"), uint64(n), rowHeight, numHeaders, uint32(sticky)).
		Striped(lay == nil && striped)
	if in.MaxHeight > 0 {
		et = et.MaxHeight(in.MaxHeight)
	} else {
		et = et.FillPane(true)
	}
	// The epoch gates the width read-back as well as the apply: a grid
	// without a resolver applies its seeds once, under a constant epoch,
	// so egui_table reports the widths it fitted — which the band's label
	// span reads (bandLabelSpan).
	epoch := st.applyGen << 16
	if in.Widths != nil {
		epoch += in.Widths.Epoch(tag)
	}
	et = et.ApplyWidths(epoch)
	if !in.multiSelectionPaint() {
		if sel, ok := in.primarySelection(); ok {
			if lay != nil {
				if pos := lay.PosOf(sel); pos >= start && pos < start+n {
					et = et.SelectedRow(uint64(pos - start))
				}
			} else {
				if local, ok := in.localOf(sel, start, n); ok {
					et = et.SelectedRow(uint64(local))
				}
			}
		}
	}
	// A reveal is served once: the layout that opened the row's ancestors
	// names its line, and the grid scrolls there. A line outside the page
	// window is the host's to turn to.
	scrollTo := int64(-1)
	if lay != nil && lay.Revealed >= start && lay.Revealed < start+n {
		et = et.ScrollToRow(uint64(lay.Revealed-start), scrollAlignCenter)
		scrollTo = lay.Revealed - start
	}
	if lay == nil && in.HasScrollTo {
		if local, ok := in.localOf(in.ScrollTo, start, n); ok {
			et = et.ScrollToRow(uint64(local), scrollAlignCenter)
			scrollTo = local
		}
	}

	in.resolveColumnAlign(lay, start, n)
	if !in.NoHeader {
		in.renderHeaders(res, et, cols, tag, pad)
	}

	// Only the rows egui_table will draw (cellRows).
	rb, re, _, _, _, ok := et.VisibleRange()
	if to, moved := in.handleKeys(res, lay, start, n, int64(re)-int64(rb)); moved {
		et = et.ScrollToRow(uint64(to), scrollAlignNone)
	}
	if ok {
		res.VisibleFrom, res.VisibleTo = start+min(int64(rb), n), start+min(int64(re), n)
	}
	rowLo, rowHi := cellRows(n, rb, re, ok, refit, c.EtScreenfulRows(in.MaxHeight, rowHeight), scrollTo)
	// What egui_table drew, not what is emitted: it measures no other row.
	st.drawnLeaves = 0
	if ok {
		st.drawnLeaves = in.leavesIn(lay, start+min(int64(rb), n), start+min(int64(re), n))
	}
	if refit {
		st.fitLeaves = st.drawnLeaves
	} else if thinFit(st.fitLeaves, st.drawnLeaves, in.sourceRows()) {
		c.RequestRepaint()
	}
	avail := in.cellRoom(et, resolved, pad)

	// Nothing on a page changes between most frames, so with a CellsKey the
	// cells are captured once and replayed until one of their inputs moves
	// or a cell has a response the live path would read. The host sees the
	// same bytes either way. The row blocks and footers are not in the capture
	// — the replay carries this frame's — so they are emitted on both paths,
	// and their responses read, before the paths part.
	chrome := Chrome{Ids: ids}
	var raw []byte
	if in.CellsKey != nil && !wrap {
		key := in.cellsKey(cols, hostCols, et, lay, start, n, rowLo, rowHi, sticky, refit, pad)
		key.widths = foldWidths(avail)
		raw = st.cells.retained(key, c.CurrentApplicationState.StateManager)
		if raw == nil {
			st.cells.beginCapture(key, lead+len(in.Columns))
			chrome.Note = st.cells.note
		}
	} else {
		st.cells.drop()
	}
	if lay != nil {
		leadW, labelW := in.bandLabelSpan(et, resolved)
		in.renderRowBlocks(res, et, &chrome, lay, start, rowLo, rowHi, pad, rowHeight, leadW, labelW, density, striped)
	}
	in.renderFooters(et, hostCols, lay, pad, avail)
	if raw != nil {
		et.SendWithRawCells(raw)
		in.captureWidths(res, et, cols, tag)
		return
	}
	if in.renderCells(res, et, &chrome, lay, pad, rowHeight, avail, start, rowLo, rowHi, refit, wrap) &&
		in.Selection != nil && in.Selection.Multi {
		mods := c.CurrentApplicationState.StateManager.GetModifiers()
		switch {
		case mods.Command || mods.Ctrl:
			res.selToggle, res.selExtend, res.selRange = true, false, nil
		case mods.Shift:
			res.selToggle, res.selExtend, res.selRange = false, true, in.rangeLeaves(lay, res.Clicked)
		default:
			res.selToggle, res.selExtend, res.selRange = false, false, nil
		}
	}
	if in.CellsKey != nil && !wrap {
		st.cells.endCapture(et.CellsBytes())
	}
	et.Send()
	in.captureWidths(res, et, cols, tag)
}

func (in *Input) columnHeaderDefault(col *Column) AlignE {
	if col.Align != AlignAuto {
		return col.Align
	}
	if f, ok := in.field(col); ok && numberLike(f.Type) {
		return AlignRight
	}
	return AlignLeft
}

func (in *Input) columnCellDefault(col *Column) AlignE {
	if col.Align != AlignAuto {
		return col.Align
	}
	if f, ok := in.field(col); ok {
		if numberLike(f.Type) {
			return AlignRight
		}
		if col.Cell == nil && StringLike(f.Type) {
			return AlignLeft
		}
	}
	return AlignCenter
}

func sampleColAlign(cell Cell, def AlignE) AlignE {
	switch {
	case cell.Align != AlignAuto:
		return cell.Align
	case cell.LeftAlign:
		return AlignLeft
	case cell.RightAlign:
		return AlignRight
	default:
		return def
	}
}

// resolveColumnAlign derives st.align[i] for each drawn column before headers
// and group aggregates read it: Column.Align wins when set, numeric Arrow
// columns default to the right edge, and a Column.Cell callback is sampled on
// up to a handful of rows so computed or custom-aligned columns align from the
// first frame and while every group is collapsed.
func (in *Input) resolveColumnAlign(lay *Layout, start, n int64) {
	ncols := len(in.Columns)
	if cap(in.State.align) >= ncols {
		in.State.align = in.State.align[:ncols]
	} else {
		in.State.align = make([]AlignE, ncols)
	}
	totalRows := int64(0)
	if in.Record != nil {
		totalRows = in.Record.NumRows()
	}
	const maxProbe = 16
	for i := range in.Columns {
		col := &in.Columns[i]
		def := in.columnHeaderDefault(col)
		if col.Align != AlignAuto || col.Cell == nil || totalRows <= 0 {
			in.State.align[i] = def
			continue
		}
		align, decided := def, false
		for pos := start; pos < start+n && pos-start < maxProbe; pos++ {
			r := in.leafAt(lay, pos)
			if r < 0 {
				continue
			}
			cell := col.Cell(r)
			a := sampleColAlign(cell, def)
			if !decided || cell.Text != "" {
				align, decided = a, true
				if cell.Text != "" {
					break
				}
			}
		}
		if !decided {
			limit := min(totalRows, maxProbe)
			for r := range limit {
				row := r
				if in.Order != nil && int(r) < len(in.Order) {
					if or := in.Order[r]; or >= 0 && or < totalRows {
						row = or
					}
				}
				cell := col.Cell(row)
				align = sampleColAlign(cell, def)
				if cell.Text != "" {
					break
				}
			}
		}
		in.State.align[i] = align
	}
}

func (in *Input) cellsKey(cols []colwidth.Column, hostCols []Column, et c.EndETableFluid, lay *Layout, start, n, rowLo, rowHi int64, sticky int, refit bool, pad float32) (key cellsKey) {
	lead := in.lead()
	key = cellsKey{
		content: in.CellsKey, pageStart: start, pageN: n, rowLo: rowLo, rowHi: rowHi,
		hasRowKey: in.RowKey != nil, sticky: sticky, refit: refit, pad: pad, keyRow: -1,
		columns: foldColumns(cols, func(pos int) (int, AlignE, bool) {
			if pos < lead {
				return -1, AlignRight, false
			}
			col := &in.Columns[pos-lead]
			return col.Arrow, col.Align, col.Proportional
		}, func(pos uint32) bool {
			vis, _ := et.ColVisible(pos)
			return vis
		}),
	}
	if in.Selection != nil {
		key.selected, _ = in.Selection.Primary()
		key.selGen = in.Selection.Gen()
		key.multiPaint = in.multiSelectionPaint()
	} else {
		key.selected, _ = in.selection()
	}
	if in.Sort != nil {
		key.sortActive, key.sortCol, key.sortDesc, key.sortNullsLast = in.Sort.Active, in.Sort.Col, in.Sort.Desc, in.Sort.NullsLast
	}
	if lay != nil {
		key.groupGen, key.lines = in.Groups.Gen(), lay.Len()
		if in.HasSelectedKeyRow {
			key.keyRow = in.SelectedKeyRow
		}
		for i := range hostCols {
			col := &hostCols[i]
			key.aggs = key.aggs*31 + uint64(col.Agg)*2
			if col.AggCell != nil {
				key.aggs++
			}
		}
	}
	return
}

// renderCells emits the cells of display rows [rowLo, rowHi) of the window.
// Each cell is scoped by its record row (or Input.RowKey when set) and keyed by
// its column position, so a cell keeps its id across a sort and a page turn.
func (in *Input) renderCells(res *Result, et c.EndETableFluid, chrome *Chrome, lay *Layout, pad, rowHeight float32, avail []float32, start, rowLo, rowHi int64, refit, wrap bool) (cellClicked bool) {
	ids := in.Ids
	lead := in.lead()
	multiPaint := in.multiSelectionPaint()
	wrap = wrap && !refit
	var wHash uint64
	needWrapRead := false
	if wrap {
		wHash = foldWidths(avail) | 1
		in.State.wrapProbes = in.State.wrapProbes[:0]
	}
	withRowScope := func(row int64, fn func()) {
		if in.RowKey != nil {
			for range c.IdScope(ids.PrepareStr(in.RowKey(row))) {
				fn()
			}
			return
		}
		for range c.IdScope(ids.PrepareSeq(uint64(row))) {
			fn()
		}
	}
	for local := rowLo; local < rowHi; local++ {
		var row int64
		if lay != nil {
			ln := lay.Lines[start+local]
			if ln.IsGroup() {
				in.renderGroupCells(et, chrome, lay, ln.Group, local, pad, avail)
				continue
			}
			row = ln.Row
		} else {
			row = in.recordRow(start + local)
		}
		if row < 0 {
			continue
		}
		selected := in.isRowSelected(row)
		rowWrapped := false
		if lead > 0 {
			if vis, _ := et.ColVisible(0); vis {
				for range et.Cells(uint64(local), 0) {
					withRowScope(row, func() {
						resp := chrome.SelectableCellResp(0, pad, Cell{
							Text:         strconv.FormatInt(row+1, 10),
							Align:        AlignRight,
							Selected:     selected,
							SelectedFill: multiPaint && selected,
							Untruncated:  refit,
							colWidth:     avail[0] + 2*pad,
							rowHeight:    rowHeight,
						})
						if res.readCell(resp, row, -1) {
							cellClicked = true
						}
					})
				}
			}
		}
		for i := range in.Columns {
			pos := uint32(lead + i)
			if vis, _ := et.ColVisible(pos); !vis {
				continue
			}
			col := &in.Columns[i]
			cell := in.cell(col, row)
			if col.Proportional {
				cell.Proportional = true
			}
			if cell.Text != "" && col.Align == AlignAuto && col.Cell != nil {
				in.State.align[i] = sampleColAlign(cell, in.columnHeaderDefault(col))
			}
			cell.Align = cell.resolvedAlign(in.columnCellDefault(col))
			cell.Selected, cell.Untruncated = selected, in.State.fits[i]
			if multiPaint && selected {
				cell.SelectedFill = true
			}
			cell.colWidth = avail[lead+i] + 2*pad
			cell.rowHeight = rowHeight
			if cell.Untruncated {
				cell.Text = FitRunes(cell.Text, FitMaxRunes)
			}
			wrapped := wrap && cell.Align == AlignLeft && cell.Link == "" && len(cell.Sparkline) == 0
			cell.Wrap = wrapped
			if wrapped && cell.Hover == "" && in.State.rowCut[row] {
				cell.Hover = cell.Text
			}
			if !wrapped && !cell.Untruncated && cell.Hover == "" && isCutFace(cell.Text, avail[lead+i], cell.Proportional) {
				cell.Hover = FitRunes(cell.Text, hoverMaxRunes)
			}
			if !wrapped && !cell.Untruncated {
				cell.Text = elideFace(cell.Text, avail[lead+i], cell.Elide, cell.Proportional)
			}
			for range et.Cells(uint64(local), pos) {
				withRowScope(row, func() {
					if wrapped {
						cell.Probe = ids.ProbeSeq("wrap-" + strconv.FormatUint(uint64(pos), 10))
						in.State.wrapProbes = append(in.State.wrapProbes, wrapProbe{row: row, probe: cell.Probe})
						rowWrapped = true
					}
					if res.readCell(chrome.SelectableCellResp(uint64(pos), pad, cell), row, in.hostColumn(i)) {
						cellClicked = true
					}
				})
			}
		}
		if rowWrapped && in.State.rowProbed[row] != wHash {
			in.State.rowProbed[row] = wHash
			needWrapRead = true
		}
	}
	if needWrapRead {
		c.RequestRepaint()
	}
	return cellClicked
}

// sendRowHeights drains any wrapped-cell height probes emitted on the previous
// frame and sends the height of each row of the page before EndETable: the one
// last measured for its record row, else the row height. Heights measured on
// another record are dropped.
func (in *Input) sendRowHeights(start, n int64, rowHeight float32) {
	st := in.State
	if st.rowH == nil || st.wrapRec != in.Record {
		st.rowH = make(map[int64]float32)
		st.rowCut = make(map[int64]bool)
		st.rowProbed = make(map[int64]uint64)
		st.wrapProbes = st.wrapProbes[:0]
		st.wrapRec = in.Record
	}
	if len(st.wrapProbes) > 0 {
		sm := c.CurrentApplicationState.StateManager
		curRow := int64(-1)
		measured, measuredAny := float32(0), false
		flush := func() {
			if measuredAny {
				in.noteRowHeight(curRow, measured, rowHeight)
			}
		}
		for _, wp := range st.wrapProbes {
			if wp.row != curRow {
				flush()
				curRow, measured, measuredAny = wp.row, 0, false
			}
			if r, ok := sm.GetUiRect(wp.probe); ok {
				measured, measuredAny = max(measured, r.MaxY-r.MinY), true
			}
		}
		flush()
		st.wrapProbes = st.wrapProbes[:0]
	}
	for local := range n {
		h := rowHeight
		if v, ok := st.rowH[in.recordRow(start+local)]; ok {
			h = v
		}
		c.EtRowHeight(h).Send()
	}
}

// noteRowHeight keeps the height a record row's wrapped cells need: their
// tallest content and some slack, no less than the row height and no more
// than the ceiling, where the row is marked as cut.
func (in *Input) noteRowHeight(row int64, measured, rowHeight float32) {
	st := in.State
	if st.rowH == nil {
		return
	}
	lines := in.WrapMaxLines
	if lines <= 0 {
		lines = DefaultWrapMaxLines
	}
	ceiling := rowHeight * float32(lines)
	h := max(measured+wrapRowSlack, rowHeight)
	st.rowCut[row] = h > ceiling
	st.rowH[row] = min(h, ceiling)
}

func (in *Input) cell(col *Column, row int64) (cell Cell) {
	if col.Cell != nil {
		return col.Cell(row)
	}
	arr := in.Record.Column(col.Arrow)
	return Cell{Text: gloss.FormatArrowElem(arr, row)}
}

// renderHeaders draws the "#" gutter and one header per column: a frameless
// button that reports a sort click, or a label for a column that does not
// sort. The physical name and the type stay on hover, so a caption never
// hides the name it stands for. With a resolver, a column's header carries
// the reset gesture (ADR-0151): a context menu that returns this column, or
// every column, to its default width.
func (in *Input) renderHeaders(res *Result, et c.EndETableFluid, cols []colwidth.Column, tag string, pad float32) {
	ids := in.Ids
	lead := in.lead()
	chrome := Chrome{Ids: ids}
	for range c.IdScope(ids.PrepareStr("header")) {
		if lead > 0 {
			if vis, _ := et.ColVisible(0); vis {
				for range et.Headers(0, 0) {
					chrome.HeaderCell(0, pad, func() {
						for range c.UiWithLayout().MainDirRightToLeft().CrossAlignCenter().KeepIter() {
							for rt := range c.RichTextLabel("#") {
								rt.Weak().Monospace()
							}
						}
					})
				}
			}
		}
		for i := range in.Columns {
			col := &in.Columns[i]
			pos := uint32(lead + i)
			if vis, _ := et.ColVisible(pos); !vis {
				continue
			}
			f, hasField := in.field(col)
			name, hover := col.Header, col.Hover
			if hasField {
				if name == "" {
					name = f.Name
				}
				if hover == "" {
					hover = f.Name + " — " + f.Type.String()
				}
			}
			// A column the rows are grouped by has one value per group, so
			// its header reverses the groups rather than sorting the leaves.
			level := -1
			if hasField {
				level = in.groupLevelOf(col.Arrow)
			}
			sortable := hasField && !col.NoSort && (in.Sort != nil || level >= 0)
			colAlign := in.State.align[i]
			hasSub := len(col.Sub) > 0
			header := func() {
				chrome.headerCellAlign(uint64(pos), pad, colAlign, hasSub, func() {
					if sortable {
						glyph, hint := "", " — click to sort"
						if level >= 0 {
							glyph, hint = in.Groups.Glyph(level), " — click to reverse the groups"
						} else {
							glyph = in.Sort.Glyph(col.Arrow)
						}
						// An unsorted column keeps the glyph's room, so its
						// header does not change width when a sort starts,
						// and a one-letter name is not a target the width of
						// one letter (ADR-0363 (proposed) M1).
						// Over numbers the room is before the name, which
						// then ends where they do.
						text := name + glyph
						if glyph == "" {
							switch {
							case colAlign == AlignRight:
								text = "\u00a0\u00a0" + name
							case colAlign == AlignCenter && !hasSub:
								text = "\u00a0" + name + "\u00a0"
							default:
								text = name + "\u00a0\u00a0"
							}
						}
						for range c.HoverText(hover + hint).KeepIter() {
							btn := c.Button(ids.PrepareSeq(uint64(pos)),
								c.Atoms().BeginRichText(text).Strong().Monospace().End().Keep()).
								Frame(false)
							if !in.State.fits[i] {
								btn = btn.Truncate()
							}
							if btn.SendResp().HasPrimaryClicked() {
								if level >= 0 {
									res.GroupOrderClicked = level
								} else {
									res.SortClicked, res.sortDescFirst = col.Arrow, col.DescFirst
								}
							}
						}
					} else if hover != "" {
						for range c.HoverText(hover).KeepIter() {
							for rt := range c.RichTextLabel(name) {
								rt.Strong().Monospace()
							}
						}
					} else {
						for rt := range c.RichTextLabel(name) {
							rt.Strong().Monospace()
						}
					}
					for _, sub := range col.Sub {
						for rt := range c.RichTextLabel(sub) {
							rt.Small().Weak().Monospace()
						}
					}
				})
			}
			for range et.Headers(0, pos) {
				if in.Widths == nil {
					header()
					continue
				}
				// ContextMenu senses hover only, so the sort click still
				// reaches the header button it wraps.
				c.ContextMenu().Render(func() {
					for range c.IdScope(ids.PrepareStr("reset")) {
						for range c.IdScope(ids.PrepareSeq(uint64(pos))) {
							if !col.NoResize {
								if c.Button(ids.PrepareStr("column"), c.Atoms().Text("Reset column width").Keep()).
									SendResp().HasPrimaryClicked() {
									_ = in.Widths.Clear(tag, cols[pos])
								}
							}
							if c.Button(ids.PrepareStr("all"), c.Atoms().Text("Reset all column widths").Keep()).
								SendResp().HasPrimaryClicked() {
								_ = in.Widths.ClearAll(tag, cols)
							}
						}
					}
				}, header)
			}
		}
	}
}

// captureWidths feeds the widths egui_table settled on back into the resolver
// and lets its debounce write them. The first report is the crate's
// first-show fit, not the user's choice; passing firstShow on it stops the
// seed being frozen as an override.
func (in *Input) captureWidths(res *Result, et c.EndETableFluid, cols []colwidth.Column, tag string) {
	fetched, reported := et.ColumnWidths()
	firstShow := reported && !in.State.widthsSeen
	if firstShow {
		in.State.widthsSeen = true
		if slices.ContainsFunc(in.Columns, func(col Column) bool { return col.NoFit }) {
			in.State.again = true
			c.RequestRepaint()
		}
	}
	if in.Widths == nil {
		return
	}
	now := time.Now()
	if reported {
		widths := make([]float64, len(fetched))
		for i, w := range fetched {
			widths[i] = float64(w)
		}
		in.Widths.Observe(tag, cols, widths, 0, firstShow, now)
	}
	_, res.WidthsErr = in.Widths.Flush(now)
}
