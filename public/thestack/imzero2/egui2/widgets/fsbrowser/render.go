package fsbrowser

import (
	"errors"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/breadcrumbs"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/tree"
)

const (
	defaultRowHeight   float32 = 22
	defaultNameWidth   float32 = 320
	defaultSizeWidth   float32 = 90
	defaultTimeWidth   float32 = 140
	defaultColumnWidth float32 = 120
	filterWidth        float32 = 180
	searchBarWidth     float32 = 120

	// filterChrome is the room beside the filter field for its icon and its
	// clear button; filterMinWidth is the narrowest the field gets.
	filterChrome   float32 = 60
	filterMinWidth float32 = 80
)

var (
	selectionFill   = color.Hex(styletokens.AccentSubtle.AsHex())
	selectionStroke = color.Hex(styletokens.AccentDefault.AsHex())
	stripeFill      = color.Hex(styletokens.NeutralBgFaint.AsHex())
	clearFill       = color.Transparent
)

// builtinColumns is how many columns precede the host's: name, size, time.
const builtinColumns = 3

// seedWidthEpoch is the apply generation a table gets when the host persists
// no widths. A table the crate has not seen is auto-fitted to its content on
// first show, and these cells truncate, so their content is a few points
// wide: every column opened collapsed. Applying the defaults under a
// generation stores them as the table's state, which suppresses that fit and
// leaves the reader's later drags alone.
//
// The generation moves once, on the view's second frame. A table that opens
// inside a new egui Window is laid out first in that window's sizing pass,
// where the crate overwrites every width with the content's after the apply
// has been counted as done; the second generation writes the defaults over
// what that left. Outside a window it re-applies what is already there.
//
// deferred: the etable binding could skip the apply during a sizing pass, as
// the ctable binding skips its render; that is an IDL change, and this goes
// when it is made.
const seedWidthEpoch uint32 = 1

// minTableHeight keeps a few rows on screen when the host's MaxHeight is
// smaller than the chrome above the table.
const minTableHeight float32 = 3 * defaultRowHeight

// Render draws the browser for one frame and reports what happened.
func Render(in Input) (res Result) {
	res.Clicked, res.Activated = -1, -1
	if in.Ids == nil || in.State == nil {
		res.Err = errors.New("fsbrowser: Render needs a non-nil Ids and State")
		return
	}
	st := in.State
	st.ensure()
	if st.rekey(in.CacheKey) {
		res.SelectionChanged = true
	}
	scopeKey := in.ScopeKey
	if scopeKey == "" {
		scopeKey = "fsbrowser"
	}
	density := styletokens.ActiveDensity()
	for range c.IdScope(in.Ids.PrepareStr(scopeKey)) {
		if in.MaxHeight > 0 || in.FillWidth {
			st.topSeq = in.Ids.PrepareStr("probe-top").Derive()
			st.tableSeq = in.Ids.PrepareStr("probe-table").Derive()
			c.CaptureUiAvailableRect(st.topSeq)
		}
		if !in.HideBreadcrumb {
			if in.renderBreadcrumb(st, density) {
				res.Navigated = true
				res.SelectionChanged = true
			}
		}
		if st.matcher() == nil {
			// No filter, no search: one still running is for a filter the
			// reader has cleared.
			st.StopSearch()
		}
		if !in.HideFilter {
			in.renderFilter(st, density)
		}
		if in.FS == nil {
			c.Label("No file system").Send()
			return
		}
		// A filter flattens: both modes show the subtree's matches as a
		// list, each row named by its path under the current directory.
		switch {
		case st.matcher() != nil:
			in.renderList(st, density, &res)
		case in.Mode == ModeOutline:
			in.renderOutline(st, density, &res)
		default:
			in.renderList(st, density, &res)
		}
	}
	return
}

// renderBreadcrumb draws the up button and the path as a breadcrumbs trail;
// reports true when it navigated.
func (in Input) renderBreadcrumb(st *State, density styletokens.DensityE) (navigated bool) {
	root := in.RootLabel
	if root == "" {
		root = "/"
	}
	for range c.Horizontal().KeepIter() {
		up := c.Button(in.Ids.PrepareStr("up"), c.Atoms().Text(icons.PhArrowUp).Keep()).AccessibleName("Parent directory").HoverText("Parent directory").
			Frame(false).Small()
		if up.SendResp().HasPrimaryClicked() && st.Up() {
			navigated = true
		}
		c.AddSpace(styletokens.GapInline(density))
		// The trail: the root, then one item per path segment. The current
		// directory is the last item, the trail's default, so State.dir
		// stays the only authority on where the browser is.
		m := &st.crumbs
		m.Labels = append(m.Labels[:0], root)
		dir := st.Dir()
		if dir != "." {
			m.Labels = append(m.Labels, strings.Split(dir, "/")...)
		}
		st.crumbsState.SetCurrent(-1)
		res := breadcrumbs.Render(breadcrumbs.Input{Ids: in.Ids, ScopeKey: "crumbs", Model: m, State: &st.crumbsState, Small: true})
		if res.Clicked >= 0 {
			// Item i is the root followed by i segments.
			to := "."
			if res.Clicked > 0 {
				to = strings.Join(m.Labels[1:res.Clicked+1], "/")
			}
			st.SetDir(to)
			navigated = true
		}
	}
	return
}

// filterFieldWidth is the field's width: its own, or under FillWidth what the
// pane has left beside the icon and the clear button.
func (in Input) filterFieldWidth(st *State) float32 {
	if !in.FillWidth || st.tableW <= 0 {
		return filterWidth
	}
	return min(filterWidth, max(st.tableW-filterChrome, filterMinWidth))
}

// renderFilter draws the quick filter. The TextEdit binds to the State's own
// field — a stable pointer, because the databinding lands a frame late. The
// box is the regexedit input in single-pattern mode (ADR-0164 §SD4): the
// whole buffer is one regex over the path, so a space is a space, not AND —
// paths carry spaces. The lexer only paints; [State.matcher] decides what
// compiles, and the literal fallback is said, not hidden (ADR-0015). The
// search's standing — how many matches, whether the cap cut them — is last
// frame's, since the search runs in the list below.
func (in Input) renderFilter(st *State, density styletokens.DensityE) {
	// Wrapped, so in a narrow pane what stands after the field goes under it.
	for range c.HorizontalWrapped().KeepIter() {
		c.Label(icons.PhFunnelSimple).Selectable(false).Send()
		st.filterHl.TextEdit(in.Ids.PrepareStr("filter"), st.filter, false, regexedit.ModeSingle).
			HintText("filter paths (regex)").
			DesiredWidth(in.filterFieldWidth(st)).
			SendRespVal(&st.filter)
		if st.filter != "" {
			if c.Button(in.Ids.PrepareStr("filter-clear"), c.Atoms().Text(icons.PhX).Keep()).AccessibleName("Clear the filter").HoverText("Clear the filter").
				Frame(false).Small().SendResp().HasPrimaryClicked() {
				st.filter = ""
				c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&st.filter)
			}
		}
		if st.FilterLiteral() {
			c.LabelAtoms(c.Atoms().BeginRichText("not a regex, matching literally").Small().Weak().End().Keep()).Extend().Send()
		}
		if st.searching() {
			in.renderSearchProgress(st)
		} else if note := st.searchStatus(); note != "" {
			c.LabelAtoms(c.Atoms().BeginRichText(note).Small().Weak().End().Keep()).Extend().Send()
		}
		c.AddSpace(styletokens.GapInline(density))
		c.Label(st.filterSummary()).Selectable(false).Send()
	}
}

// renderSearchProgress draws the running search as the standard job row —
// bar, share and time left, Cancel — inline, so the filter row keeps its
// height and the table below it does not move when a search starts and ends.
// The figures are the job's, a frame old like the rest of this row.
func (in Input) renderSearchProgress(st *State) {
	bgjobrow.Render(bgjobrow.Input{
		Job:      st.job,
		Ids:      in.Ids,
		ScopeKey: "filter-search",
		Cancel:   true,
		Inline:   true,
		BarWidth: searchBarWidth,
	})
}

// searchStatus is the filter's standing in words once its search has ended,
// empty with no filter and while the search waits or runs (the job row says
// that).
func (st *State) searchStatus() string {
	if st.matcher() == nil || st.found.key == "" || !st.found.done {
		return ""
	}
	s := &st.found
	n := min(len(s.rows), searchLimit)
	switch {
	case s.err != nil:
		return ""
	case s.cancelled:
		return "cancelled — " + itoa(n) + " found before"
	case s.more:
		return "first " + itoa(n) + " — narrow the pattern"
	case s.unread:
		return itoa(n) + " found in the first " + itoa(walkMaxDirs) + " directories — search from further down"
	case n == 1:
		return "1 match"
	}
	return itoa(n) + " matches"
}

func (st *State) filterSummary() string {
	if n := len(st.selected); n > 0 {
		if n == 1 {
			return "1 selected"
		}
		return itoa(n) + " selected"
	}
	return ""
}

// renderList is list mode: the current directory as an etable inside a key
// capture Frame (the tree widget's shape, ADR-0176 / ADR-0177).
func (in Input) renderList(st *State, density styletokens.DensityE, res *Result) {
	rowH := in.RowHeight
	if rowH <= 0 {
		rowH = defaultRowHeight
	}

	// Last frame's keys, applied to the view the reader saw (st.rows is the
	// previous frame's listing) BEFORE this frame's directory is read — so a
	// Backspace or an Enter on a directory renders the new directory in this
	// frame rather than a blank one.
	if st.keyFrameID != 0 {
		prev := st.rows
		ki := applyKeys(st, prev, st.keyFrameID, st.lastVisibleRows)
		// A move lands first, so an Enter in the same batch activates where
		// the cursor arrived; Backspace last, because it leaves the listing.
		if ki.moved && ki.row >= 0 && ki.row < len(prev) {
			st.SelectOnly(prev[ki.row].Path)
			res.SelectionChanged = true
		}
		if ki.activate {
			if r := rowOfPath(prev, st.cursor); r >= 0 {
				in.activate(st, prev, r, res)
			}
		}
		if ki.up && !res.Navigated && st.Up() {
			res.Navigated, res.SelectionChanged = true, true
		}
	}

	var rows []Entry
	searching := st.matcher() != nil
	if searching {
		var s *searchT
		rows, s = st.search(in.FS, in.ShowHidden, in.Keep, in.Tasks, st.rows[:0])
		if !s.done {
			// The job runs on its own goroutine and cannot ask for a frame;
			// the render thread keeps them coming while it waits.
			c.RequestRepaint()
			if in.HideFilter && st.searching() {
				// The host draws its own filter chrome; the job row still
				// has to be somewhere, and Cancel with it.
				for range c.Horizontal().KeepIter() {
					in.renderSearchProgress(st)
				}
			}
		}
		if s.err != nil {
			c.Label("Cannot search " + st.Dir() + ": " + s.err.Error()).Selectable(false).Send()
			res.Err = s.err
		}
	} else {
		l := st.read(in.FS, st.Dir())
		rows = st.view(l, in.ShowHidden, in.Keep, st.rows[:0])
		if l.err != nil {
			c.Label("Cannot read " + st.Dir() + ": " + l.err.Error()).Selectable(false).Send()
			res.Err = l.err
		}
	}
	st.rows = rows
	res.Rows = rows
	name := nameCell
	if searching {
		dir := st.Dir()
		name = func(e Entry) { nameCellAs(e, relTo(dir, e.Path)) }
	}

	clickedRow, activatedRow := -1, -1
	mode := in.clickMode()
	kf := c.Frame(in.Ids.PrepareStr("keys")).CaptureKeys(uint64(listKeyMask))
	st.keyFrameID = kf.Id()
	for range kf.KeepIter() {
		// Probed inside the key frame, where the table goes, and before the
		// plan, which fills against what the probe measured.
		ceiling := in.probeTable(st)
		plan := in.planWidths(st, widthViewList, density)
		in.pushColumns(plan, density)
		et := c.EndETable(in.Ids.PrepareStr("t"), uint64(len(rows)), rowH, 1, 0)
		if ceiling > 0 {
			et = et.MaxHeight(ceiling)
		}
		et = et.ApplyWidths(plan.epoch)
		if plan.on || plan.fill != nil {
			if fetched, ok := et.ColumnWidths(); ok {
				in.observeWidths(st, plan, fetched, widthViewList)
			}
		}
		in.renderHeaders(et, st, density, plan)
		lo, hi := et.VisibleRows(uint64(len(rows)), c.EtScreenfulRows(ceiling, rowH), -1)
		rowBegin, rowEnd := int(lo), int(hi)
		st.lastVisibleRows = rowEnd - rowBegin
		for i := rowBegin; i < rowEnd; i++ {
			e := rows[i]
			flags := in.rowChrome(et, i, e, rowH, st.IsSelected(e.Path))
			if flags.HasPrimaryClicked() {
				clickedRow = i
			}
			if flags.HasDoubleClicked() {
				activatedRow = i
			}
			et.BeginCells(uint64(i), 0)
			in.paddedCell(e, 0, density, name)
			et.EndCells()
			et.BeginCells(uint64(i), 1)
			in.paddedCell(e, 1, density, sizeCell)
			et.EndCells()
			et.BeginCells(uint64(i), 2)
			in.paddedCell(e, 2, density, timeCell)
			et.EndCells()
			for ci := range in.Columns {
				if in.Columns[ci].Cell == nil {
					continue
				}
				et.BeginCells(uint64(i), uint32(builtinColumns+ci))
				in.paddedCell(e, builtinColumns+ci, density, in.Columns[ci].Cell)
				et.EndCells()
			}
		}
		et.Send()
	}
	if clickedRow >= 0 {
		applySelection(st, rows, clickedRow, mode)
		res.Clicked = clickedRow
		res.SelectionChanged = true
		if st.keyFrameID != 0 {
			c.RequestFocus(st.keyFrameID)
		}
	}
	if activatedRow >= 0 {
		in.activate(st, rows, activatedRow, res)
	}
}

// probeTable measures the room the table is about to get and returns the
// height left for it under the host's MaxHeight, zero for no ceiling.
// MaxHeight bounds the browser, and the breadcrumb, the filter row and any
// error line stand above the table inside that bound, so their height comes
// off it. It is measured rather than computed: a probe at the top of the
// widget and one here, a frame late like every probe, the difference held on
// the State. The same rect's width is what FillWidth fills. Call it where the
// table is about to go, before the widths are planned.
func (in Input) probeTable(st *State) (ceiling float32) {
	if in.MaxHeight <= 0 && !in.FillWidth {
		return 0
	}
	c.CaptureUiAvailableRect(st.tableSeq)
	sm := c.CurrentApplicationState.StateManager
	if table, ok := sm.GetUiRect(st.tableSeq); ok {
		st.tableW = table.MaxX - table.MinX
		if top, ok := sm.GetUiRect(st.topSeq); ok && table.MinY >= top.MinY {
			st.chromeH = table.MinY - top.MinY
		}
	}
	if in.MaxHeight <= 0 {
		return 0
	}
	return max(in.MaxHeight-st.chromeH, minTableHeight)
}

// activate enters a directory or reports a file; true when it navigated.
func (in Input) activate(st *State, rows []Entry, row int, res *Result) (navigated bool) {
	e := rows[row]
	if e.IsDir {
		st.SetDir(e.Path)
		res.Navigated, res.SelectionChanged = true, true
		return true
	}
	res.Activated = row
	return false
}

// pushColumns emits the columns at the plan's widths, bounded by the drag
// floor and ceiling the resolver stores against, so a dragged width and a
// stored one agree (ADR-0151).
func (in Input) pushColumns(plan widthPlan, density styletokens.DensityE) {
	floor := MinColumnWidth(density)
	for i, w := range plan.widths {
		width := float32(w)
		if width < floor {
			width = floor
		}
		resizable := true
		if hi := i - builtinColumns; hi >= 0 && hi < len(in.Columns) {
			resizable = in.Columns[hi].Resizable || in.Widths != nil
		}
		ceil := MaxColumnWidth
		if plan.fill != nil {
			// A splitter (fill.go): every edge but the pane's is dragged,
			// and the name column is as wide as the pane asks.
			resizable = i < len(plan.widths)-1
			if i == 0 {
				ceil = max(ceil, width)
			}
		}
		c.EtColumn(width).RangeMinMax(floor, ceil).Resizable(resizable).Send()
	}
}

// widthMenu is a header's reset gesture when widths persist: a context menu
// that returns this column, or every column, to its default (ADR-0151's clear
// affordance).
func (in Input) widthMenu(plan widthPlan, col uint32) {
	if !plan.on || int(col) >= len(plan.cols) {
		return
	}
	if c.Button(in.Ids.PrepareStr("reset"), c.Atoms().Text("Reset column width").Keep()).
		SendResp().HasPrimaryClicked() {
		_ = in.Widths.Clear(plan.tag, plan.cols[col])
	}
	if c.Button(in.Ids.PrepareStr("reset-all"), c.Atoms().Text("Reset all column widths").Keep()).
		SendResp().HasPrimaryClicked() {
		_ = in.Widths.ClearAll(plan.tag, plan.cols)
	}
}

// renderHeaders draws the three sortable headers and the host's. A header is
// a frameless button; its glyph says which column orders the listing, and
// which way.
func (in Input) renderHeaders(et c.EndETableFluid, st *State, density styletokens.DensityE, plan widthPlan) {
	pad := cellInset(density)
	// withWidthMenu wraps a header in the reset gesture when widths persist.
	// ContextMenu senses hover only, so the sort click underneath keeps
	// working.
	// Each header takes a "header" scope and its column ordinal, under which
	// the frame, the sort button and the width menu take literal ids
	// (ADR-0267 W5).
	withWidthMenu := func(col uint32, body func()) {
		for range c.IdScope(in.Ids.PrepareStr("header")) {
			for range c.IdScope(in.Ids.PrepareSeq(uint64(col))) {
				if !plan.on || int(col) >= len(plan.cols) {
					body()
					continue
				}
				c.ContextMenu().Render(func() { in.widthMenu(plan, col) }, body)
			}
		}
	}
	sortable := func(col uint32, text string, by SortByE) {
		for range et.Headers(0, col) {
			withWidthMenu(col, func() {
				for range c.Frame(in.Ids.PrepareStr("frame")).
					OuterMargin(0).
					InnerMarginSides(pad, pad, 0, 0).
					KeepIter() {
					label := text
					if st.sortBy == by {
						if st.sortDesc {
							label += " " + icons.PhCaretDown
						} else {
							label += " " + icons.PhCaretUp
						}
					}
					if c.Button(in.Ids.PrepareStr("sort"),
						c.Atoms().BeginRichText(label).Strong().End().Keep()).
						Frame(false).Small().SendResp().HasPrimaryClicked() {
						if st.sortBy == by {
							st.sortDesc = !st.sortDesc
						} else {
							st.sortBy, st.sortDesc = by, false
						}
					}
				}
			})
		}
	}
	sortable(0, "name", SortByName)
	sortable(1, "size", SortBySize)
	sortable(2, "modified", SortByModTime)
	for i := range in.Columns {
		col := uint32(builtinColumns + i)
		text := in.Columns[i].Header
		for range et.Headers(0, col) {
			withWidthMenu(col, func() {
				for range c.Frame(in.Ids.PrepareStr("frame")).
					OuterMargin(0).
					InnerMarginSides(pad, pad, 0, 0).
					KeepIter() {
					c.LabelAtoms(c.Atoms().BeginRichText(text).Strong().End().Keep()).Selectable(false).Send()
				}
			})
		}
	}
}

// rowChrome is the full-width row layer: fill, selection outline, click sense.
func (in Input) rowChrome(et c.EndETableFluid, rowIdx int, e Entry, rowH float32, selected bool) c.ResponseFlagsE {
	fill := clearFill
	switch {
	case selected:
		fill = selectionFill
	case in.Striped && rowIdx%2 == 1:
		fill = stripeFill
	}
	strokeWidth, stroke := float32(0), clearFill
	if selected {
		strokeWidth, stroke = 1.0, selectionStroke
	}
	var fr c.FrameFluid
	for range et.Rows(uint64(rowIdx)) {
		for range c.IdScope(in.Ids.PrepareStr("row")) {
			fr = c.Frame(in.Ids.PrepareSeq(uint64(e.Ord))).
				Fill(fill).
				Stroke(strokeWidth, stroke).
				OuterMargin(0).
				InnerMargin(0).
				SenseClick().
				HoverCursorPointer()
			for range fr.KeepIter() {
				c.UiSetMinWidthAvailable()
				// Both strokes, not one: a Frame paints its content rect grown by
				// the stroke width on every side, so this is what makes the
				// painted rect exactly the row. See tree.rowChrome.
				c.UiSetMinHeight(rowH - 2*strokeWidth)
			}
		}
	}
	return c.CurrentApplicationState.StateManager.GetResponseByIdRaw(fr.Id())
}

func (in Input) paddedCell(e Entry, col int, density styletokens.DensityE, body func(e Entry)) {
	pad := cellInset(density)
	// One ordinal for the (entry, column) pair: the cell is one widget, keyed
	// once.
	for range c.IdScope(in.Ids.PrepareStr("cell")) {
		for range c.Frame(in.Ids.PrepareSeq(uint64(uint32(e.Ord))<<32|uint64(uint32(col)))).
			OuterMargin(0).
			InnerMarginSides(pad, pad, 0, 0).
			KeepIter() {
			body(e)
		}
	}
}

// nameCell is the glyph and the name. Labels are non-selectable so the row's
// sense behind them keeps the click.
//
// No `c.Horizontal()` around the pair: both callers already put this inside a
// left-to-right, centred cell Ui — paddedCell's Frame in list mode, the tree's
// outline cell in outline mode — and a Horizontal nested in one of those seats
// its content about three points BELOW the row's midline, which is three
// points off what the size and modified columns do. See tree.outlineCell for
// the measurement; in outline mode the two nestings stacked and the name
// column ran six points low, far enough that the cell clip took the descenders
// off the directory names.
func nameCell(e Entry) { nameCellAs(e, e.Name) }

// nameCellAs is nameCell with the text chosen by the caller: a search row
// shows its path under the directory searched rather than its base name.
func nameCellAs(e Entry, text string) {
	c.Label(glyphFor(e)).Selectable(false).Send()
	c.Label(text).Selectable(false).Truncate().Send()
}

func sizeCell(e Entry) {
	if e.IsDir {
		return
	}
	c.Label(humanBytes(e.Size)).Selectable(false).Truncate().Send()
}

func timeCell(e Entry) {
	c.Label(formatTime(e.ModTime)).Selectable(false).Truncate().Send()
}

// renderOutline is outline mode: the tree under the current directory.
func (in Input) renderOutline(st *State, density styletokens.DensityE, res *Result) {
	t, nodes := st.buildOutline(in.FS, in.ShowHidden, in.Keep)
	res.Rows = nodes
	if t.Len() == 0 {
		return
	}
	// The outline's columns are the list's; the resolver keys them under the
	// outline view, and a host column keeps its place even with no Cell.
	ceiling := in.probeTable(st)
	plan := in.planWidths(st, widthViewOutline, density)
	widthAt := func(i int, deflt float32) float32 {
		if i < len(plan.widths) && plan.widths[i] > 0 {
			return float32(plan.widths[i])
		}
		return deflt
	}
	cols := make([]tree.Column, 0, 2+len(in.Columns))
	cols = append(cols,
		tree.Column{Header: "size", Width: widthAt(1, defaultSizeWidth), Resizable: true,
			Cell: func(r tree.Row) { sizeCell(nodes[r.Node]) }},
		tree.Column{Header: "modified", Width: widthAt(2, defaultTimeWidth), Resizable: true,
			Cell: func(r tree.Row) { timeCell(nodes[r.Node]) }},
	)
	for i := range in.Columns {
		col := in.Columns[i]
		cell := col.Cell
		if cell == nil {
			cell = func(Entry) {}
		}
		cols = append(cols, tree.Column{Header: col.Header, Width: widthAt(builtinColumns+i, col.Width),
			Resizable: col.Resizable || plan.on,
			Cell: func(r tree.Row) {
				if e := nodes[r.Node]; e.Ord >= 0 {
					cell(e)
				}
			}})
	}
	treeIn := tree.Input{
		Ids:      in.Ids,
		ScopeKey: "outline",
		Tree:     t,
		State:    &st.tree,
		Outline: tree.Column{Header: "name", Width: widthAt(0, defaultNameWidth), Resizable: true,
			Cell: func(r tree.Row) {
				e := nodes[r.Node]
				if e.Ord < 0 {
					c.Label(e.Name).Selectable(false).Truncate().Send()
					return
				}
				nameCell(e)
			}},
		Columns:   cols,
		RowHeight: in.RowHeight,
		MaxHeight: ceiling,
		Striped:   in.Striped,
		// The epoch is the resolver's, or the seed when there is none.
		WidthEpoch: plan.epoch,
	}
	if plan.on {
		treeIn.HeaderMenu = func(col uint32) { in.widthMenu(plan, col) }
	}
	// The tree takes a column's Width as its drag floor. That is right for
	// the defaults, and wrong for a width that is the column's own last
	// reading: fed back as the floor it lets the column grow and never
	// narrow. So whenever observed widths reach the columns — under a
	// resolver, or under the FillWidth layout on its own — the floor is the
	// density's minimum and the ceiling the widget's.
	if plan.on || plan.fill != nil {
		treeIn.MinColumnWidth = MinColumnWidth(density)
		treeIn.MaxColumnWidth = MaxColumnWidth
	}
	tr := tree.Render(treeIn)
	if tr.Err != nil {
		res.Err = tr.Err
		return
	}
	if (plan.on || plan.fill != nil) && tr.Widths != nil {
		in.observeWidths(st, plan, tr.Widths, widthViewOutline)
	}
	// The tree widget selects by its own rules, ctrl and shift included, so
	// SingleSelect is held here: a selection that grew past one is cut back
	// to the cursor, and the next frame paints it so.
	if in.SingleSelect && st.tree.SelectionLen() > 1 {
		if cur := st.tree.Cursor(); cur >= 0 {
			st.tree.SelectOnly(cur)
		} else {
			st.tree.ClearSelection()
		}
	}
	// Mirror the tree's selection and cursor onto the path-keyed State, so
	// State.Selection reads the same in both modes.
	sel := st.tree.Selection(nil)
	clear(st.selected)
	for _, n := range sel {
		if e := nodes[n]; e.Ord >= 0 {
			st.selected[e.Path] = struct{}{}
		}
	}
	if cur := st.tree.Cursor(); cur >= 0 && int(cur) < len(nodes) {
		st.cursor = nodes[cur].Path
	}
	if tr.Clicked >= 0 {
		res.Clicked = int(tr.Clicked)
		res.SelectionChanged = true
	}
	if tr.Toggled >= 0 {
		res.SelectionChanged = true
	}
	if tr.Activated >= 0 {
		if e := nodes[tr.Activated]; !e.IsDir && e.Ord >= 0 {
			res.Activated = int(tr.Activated)
		}
	}
}

type selectModeE uint8

const (
	selectModeReplace selectModeE = iota
	selectModeToggle
	selectModeExtend
)

// clickMode reads what the modifiers make of a click; under SingleSelect a
// click only ever replaces.
func (in Input) clickMode() selectModeE {
	if in.SingleSelect {
		return selectModeReplace
	}
	mods := c.CurrentApplicationState.StateManager.GetModifiers()
	switch {
	case mods.Command || mods.Ctrl:
		return selectModeToggle
	case mods.Shift:
		return selectModeExtend
	}
	return selectModeReplace
}

func applySelection(st *State, rows []Entry, rowIdx int, mode selectModeE) {
	p := rows[rowIdx].Path
	switch mode {
	case selectModeToggle:
		st.Select(p, !st.IsSelected(p))
		st.cursor = p
	case selectModeExtend:
		anchor := rowOfPath(rows, st.cursor)
		if anchor < 0 {
			st.SelectOnly(p)
			return
		}
		lo, hi := anchor, rowIdx
		if lo > hi {
			lo, hi = hi, lo
		}
		clear(st.selected)
		for i := lo; i <= hi; i++ {
			st.selected[rows[i].Path] = struct{}{}
		}
	default:
		st.SelectOnly(p)
	}
}

// glyphFor picks the Phosphor glyph for an entry: a folder, a link, or a file
// glyph by extension. Phosphor is a font the client loads explicitly, so the
// glyph's size and baseline do not depend on the fallback chain.
func glyphFor(e Entry) string {
	switch {
	case e.IsSymlink:
		return icons.PhLinkSimple
	case e.IsDir:
		return icons.PhFolder
	}
	i := strings.LastIndexByte(e.Name, '.')
	if i < 0 || i == len(e.Name)-1 {
		return icons.PhFile
	}
	switch strings.ToLower(e.Name[i+1:]) {
	case "txt", "log", "cfg", "conf", "ini", "toml", "yaml", "yml", "json", "xml":
		return icons.PhFileText
	case "md", "markdown":
		return icons.PhFileMd
	case "go", "rs", "c", "h", "cc", "cpp", "java", "kt", "swift", "py", "rb", "sh", "bash", "zsh", "js", "jsx", "ts", "tsx", "lua", "pl", "php":
		return icons.PhFileCode
	case "sql":
		return icons.PhFileSql
	case "csv", "tsv", "parquet", "arrow":
		return icons.PhFileCsv
	case "png", "jpg", "jpeg", "gif", "webp", "bmp", "tiff", "ico":
		return icons.PhFileImage
	case "svg":
		return icons.PhFileSvg
	case "pdf":
		return icons.PhFilePdf
	case "zip", "gz", "tgz", "bz2", "xz", "zst", "tar", "7z", "rar":
		return icons.PhFileZip
	case "mp3", "flac", "wav", "ogg", "m4a":
		return icons.PhFileAudio
	case "mp4", "mkv", "webm", "mov", "avi":
		return icons.PhFileVideo
	case "html", "htm":
		return icons.PhFileHtml
	case "css":
		return icons.PhFileCss
	}
	return icons.PhFile
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
