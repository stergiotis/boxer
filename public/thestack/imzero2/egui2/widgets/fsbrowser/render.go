package fsbrowser

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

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
	cursorStroke    = color.Hex(styletokens.NeutralBorderDefault.AsHex())
	stripeFill      = color.Hex(styletokens.NeutralBgFaint.AsHex())
	clearFill       = color.Transparent
)

// scrollAlignNone scrolls no further than it takes to show the row.
const scrollAlignNone uint8 = 0

// repeatClick is how soon a second activation of the same file is the same
// gesture: a third click after a double click.
const repeatClick = 600 * time.Millisecond

// builtinColumns is how many columns precede the host's: the name, then the
// size and the time unless the pane is too narrow for them.
func (in Input) builtinColumns() (n int) {
	n = 1
	if !in.noSize {
		n++
	}
	if !in.noTime {
		n++
	}
	return
}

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
	st.setFollowLinks(in.FollowLinks)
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
			in.renderFilter(st, density, &res)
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
	// Top-aligned like the trail, or the arrow stands below its middle.
	for range c.HorizontalTop().KeepIter() {
		for range c.EnabledUi(st.Dir() != ".").KeepIter() {
			up := c.Button(in.Ids.PrepareStr("up"), c.Atoms().Text(icons.PhArrowUp).Keep()).AccessibleName("Parent directory").HoverText("Parent directory (Backspace)").
				Frame(false).Small()
			if up.SendResp().HasPrimaryClicked() && st.Up() {
				navigated = true
			}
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
			st.climb(to)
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
func (in Input) renderFilter(st *State, density styletokens.DensityE, res *Result) {
	wipe := false
	switch applyFilterKeys(st.filterID) {
	case filterKeyList:
		st.enterList, st.enterFor = true, st.filter
	case filterKeyEscape:
		if st.filter != "" {
			wipe = true
		} else if in.CaptureEscape {
			res.Escaped = true
		}
	}
	// Wrapped, so in a narrow pane what stands after the field goes under it.
	for range c.HorizontalWrapped().KeepIter() {
		c.Label(icons.PhFunnelSimple).Selectable(false).Send()
		// Escape with nothing to clear and no host waiting for it stays
		// egui's, which takes the focus away.
		mask := filterKeyMask
		if st.filter != "" || in.CaptureEscape {
			mask |= escapeKeyMask
		}
		for range c.HoverText(filterHover).KeepIter() {
			edit := st.filterHl.TextEdit(in.Ids.PrepareStr("filter"), st.filter, false, regexedit.ModeSingle).
				HintText("filter paths (regex)").
				AccessibleName("Filter paths").
				DesiredWidth(in.filterFieldWidth(st)).
				CaptureKeys(uint64(mask))
			if st.focusFilter {
				st.focusFilter = false
				end := utf8.RuneCountInString(st.filter)
				edit = edit.SetCursor(c.PackCursorRange(end, end), true)
			}
			st.filterID = edit.Id()
			edit.SendRespVal(&st.filter)
		}
		if st.filter != "" {
			if c.Button(in.Ids.PrepareStr("filter-clear"), c.Atoms().Text(icons.PhX).Keep()).AccessibleName("Clear the filter").HoverText("Clear the filter").
				Frame(false).Small().SendResp().HasPrimaryClicked() {
				wipe = true
			}
		}
		if wipe {
			st.clearFilter()
		}
		if st.FilterLiteral() {
			c.LabelAtoms(c.Atoms().BeginRichText("not a regex, matching literally").Small().Weak().End().Keep()).Extend().Send()
		}
		if st.searching() {
			in.renderSearchProgress(st)
		} else if note := st.searchStatus(); note != "" {
			c.LabelAtoms(c.Atoms().BeginRichText(note).Small().Weak().End().Keep()).Extend().Send()
		}
		if in.KeepLabel != "" {
			c.LabelAtoms(c.Atoms().BeginRichText("only " + in.KeepLabel).Small().Weak().End().Keep()).Extend().Send()
		}
		if !in.SingleSelect {
			// Under SingleSelect the count says nothing the one outlined
			// row does not.
			c.AddSpace(styletokens.GapInline(density))
			c.Label(st.filterSummary()).Selectable(false).Extend().Send()
		}
	}
}

// filterHover says what the field's hint has no room for.
const filterHover = "Lists every match in this folder and in the folders below it. " +
	"The text is a regular expression over the path; text that is not one is matched as it stands. " +
	"Enter goes on to the matches."

// clearFilter empties the filter field. The field may have bound its text
// earlier in the frame; the override keeps the frontend's copy from coming
// back over the empty one.
func (st *State) clearFilter() {
	st.filter = ""
	c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&st.filter)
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
	case n == 0:
		return "no match"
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
		if ki.escape {
			if st.filter != "" {
				st.clearFilter()
			} else {
				res.Escaped = true
			}
		}
	}

	var rows []Entry
	searching := st.matcher() != nil
	// note and noteErr stand under the header in place of the rows that are
	// not there. Under, not over: a line that comes and goes above the table
	// moves it.
	note, settled := "", true
	var noteErr error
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
		settled = s.done
		switch {
		case s.err != nil:
			note, noteErr = "The search failed.", s.err
			res.Err = s.err
		case s.done && len(rows) == 0 && !s.cancelled && !s.unread:
			note = in.emptyText(st, nil)
		}
	} else {
		l := st.read(in.FS, st.Dir())
		rows = st.view(l, in.ShowHidden, in.Keep, st.rows[:0])
		switch {
		case l.err != nil:
			note, noteErr = CannotRead("This folder", l.err), l.err
			res.Err = l.err
		case len(rows) == 0:
			note = in.emptyText(st, l)
		}
	}
	st.rows = rows
	res.Rows = rows
	if in.enterRows(st, rows, settled) {
		res.SelectionChanged = true
	}

	clickedRow, activatedRow := -1, -1
	mode := in.clickMode()
	mask := listKeyMask
	if in.CaptureEscape {
		mask |= escapeKeyMask
	}
	kf := c.Frame(in.Ids.PrepareStr("keys")).CaptureKeys(uint64(mask))
	st.keyFrameID = kf.Id()
	for range kf.KeepIter() {
		// Probed inside the key frame, where the table goes, and before the
		// plan, which fills against what the probe measured.
		ceiling := in.probeTable(st)
		in = in.leaveOutColumns(st.tableW)
		builtins := in.builtinColumns()
		plan := in.planWidths(st, widthViewList, density)
		in.pushColumns(plan, density)
		et := c.EndETable(in.Ids.PrepareStr("t"), uint64(len(rows)), rowH, 1, 0)
		if ceiling > 0 {
			et = et.MaxHeight(ceiling)
		}
		et = et.ApplyWidths(plan.epoch)
		nameW := float32(plan.widths[0])
		if fetched, ok := et.ColumnWidths(); ok {
			if len(fetched) > 0 {
				nameW = fetched[0]
			}
			if plan.on || plan.fill != nil {
				in.observeWidths(st, plan, fetched, widthViewList)
			}
		}
		room := nameW - 2*cellInset(density) - nameChrome
		dir := st.Dir()
		name := func(e Entry) {
			text := e.Name
			if searching {
				text = relTo(dir, e.Path)
			}
			nameCell(e, text, st.elide(text, room))
		}
		in.renderHeaders(et, st, density, plan)
		anchor := int64(-1)
		if row := st.reveal(rows); row >= 0 {
			et = et.ScrollToRow(uint64(row), scrollAlignNone)
			anchor = int64(row)
		}
		lo, hi := et.VisibleRows(uint64(len(rows)), c.EtScreenfulRows(ceiling, rowH), anchor)
		rowBegin, rowEnd := int(lo), int(hi)
		st.lastVisibleRows = rowEnd - rowBegin
		for i := rowBegin; i < rowEnd; i++ {
			e := rows[i]
			selected := st.IsSelected(e.Path)
			flags := in.rowChrome(et, i, e, rowH, selected, e.Path == st.cursor)
			if flags.HasPrimaryClicked() {
				clickedRow = i
			}
			// A double click made within half a second of the last one, as on
			// the way down through directories, is reported as a triple one.
			// The row it opens is the one its first click selected, which the
			// stray third click of a double click finds unselected.
			if flags.HasDoubleClicked() || (flags.HasTripleClicked() && selected) {
				activatedRow = i
			}
			et.BeginCells(uint64(i), 0)
			in.paddedCell(e, 0, density, name)
			et.EndCells()
			if !in.noSize {
				et.BeginCells(uint64(i), 1)
				in.paddedCell(e, 1, density, sizeCellRight)
				et.EndCells()
			}
			if !in.noTime {
				et.BeginCells(uint64(i), uint32(builtins-1))
				in.paddedCell(e, builtins-1, density, timeCell)
				et.EndCells()
			}
			for ci := range in.Columns {
				if in.Columns[ci].Cell == nil {
					continue
				}
				et.BeginCells(uint64(i), uint32(builtins+ci))
				in.paddedCell(e, builtins+ci, density, in.Columns[ci].Cell)
				et.EndCells()
			}
		}
		et.Send()
		if note != "" {
			renderNote(note, noteErr, density)
		}
	}
	if clickedRow >= 0 {
		applySelection(st, rows, clickedRow, mode)
		st.revealed = st.cursor // the pointer is on it
		res.Clicked = clickedRow
		res.SelectionChanged = true
		if st.keyFrameID != 0 {
			c.RequestFocus(st.keyFrameID)
			c.RequestRepaint() // as in enterRows: the next key may be the next input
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
		if st.filter != "" {
			// The directory was what the filter was to find; kept, it would
			// list every path below it, since each contains the match.
			st.clearFilter()
		}
		st.SetDir(e.Path)
		c.RequestRepaint() // this frame has drawn the directory left
		res.Navigated, res.SelectionChanged = true, true
		return true
	}
	now := time.Now()
	if e.Path == st.activated && now.Sub(st.activatedAt) < repeatClick {
		return false
	}
	st.activated, st.activatedAt = e.Path, now
	res.Activated = row
	return false
}

// enterRows carries out the filter field's Enter and arrow down: the first
// row is selected and the listing takes the keyboard. A search that has found
// nothing yet is waited for; one still under way is not, because a walk over a
// large tree goes on long after the match wanted is on the screen. The rows
// are always of the text in the field, and the wait is dropped when it
// changes. Reports whether the selection moved.
func (in Input) enterRows(st *State, rows []Entry, settled bool) (moved bool) {
	if !st.enterList {
		return false
	}
	if st.enterFor != st.filter {
		st.enterList = false
		return false
	}
	if len(rows) == 0 && !settled {
		return false
	}
	st.enterList = false
	if len(rows) == 0 || st.keyFrameID == 0 {
		return false
	}
	c.RequestFocus(st.keyFrameID)
	// A frame takes keys once it has held the focus for one, and a host that
	// draws only on input would lose the next key to that frame.
	c.RequestRepaint()
	if r := rowOfPath(rows, st.cursor); r >= 0 && st.IsSelected(st.cursor) {
		return false
	}
	st.SelectOnly(rows[0].Path)
	return true
}

// reveal is the row the table is to scroll to, -1 for none: the cursor's, once
// after each move of it. A host's own move counts, and a scroll by the reader
// stands until the cursor moves again.
func (st *State) reveal(rows []Entry) (row int) {
	if st.cursor == st.revealed {
		return -1
	}
	if row = rowOfPath(rows, st.cursor); row >= 0 || st.cursor == "" {
		st.revealed = st.cursor
	}
	return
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
		if hi := i - in.builtinColumns(); hi >= 0 && hi < len(in.Columns) {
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

// renderHeaders draws the sortable headers and the host's. A header is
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
	sortable := func(col uint32, text string, by SortByE, right bool) {
		for range et.Headers(0, col) {
			withWidthMenu(col, func() {
				for range c.Frame(in.Ids.PrepareStr("frame")).
					OuterMargin(0).
					InnerMarginSides(pad, pad, 0, 0).
					KeepIter() {
					// The marker's room is kept, so a header stays where it is
					// when the sort moves to it.
					label := text + "\u00a0\u00a0"
					if right {
						label = "\u00a0\u00a0" + text
					}
					if st.sortBy == by {
						if st.sortDesc {
							label = text + " " + icons.PhCaretDown
						} else {
							label = text + " " + icons.PhCaretUp
						}
					}
					button := func() {
						if c.Button(in.Ids.PrepareStr("sort"),
							c.Atoms().BeginRichText(label).Strong().End().Keep()).
							Frame(false).Small().HoverText(st.sortHint(by)).
							SendResp().HasPrimaryClicked() {
							st.sortBy, st.sortDesc = st.nextSort(by)
						}
					}
					if !right {
						button()
						continue
					}
					for range c.UiWithLayout().MainDirRightToLeft().CrossAlignCenter().KeepIter() {
						button()
					}
				}
			})
		}
	}
	sortable(0, "name", SortByName, false)
	builtins := in.builtinColumns()
	if !in.noSize {
		sortable(1, "size", SortBySize, true)
	}
	if !in.noTime {
		sortable(uint32(builtins-1), "modified", SortByModTime, false)
	}
	for i := range in.Columns {
		col := uint32(builtins + i)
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

// nextSort is the order a click on a column's header asks for: the column's
// own first direction, then the other one. Names begin at A; times begin with
// the newest and sizes with the largest, which is what they are sorted for.
func (st *State) nextSort(by SortByE) (SortByE, bool) {
	if st.sortBy == by {
		return by, !st.sortDesc
	}
	return by, by != SortByName
}

// sortHint says what a click on a column's header does.
func (st *State) sortHint(by SortByE) string {
	_, desc := st.nextSort(by)
	switch by {
	case SortBySize:
		if desc {
			return "Sort by size, largest first"
		}
		return "Sort by size, smallest first"
	case SortByModTime:
		if desc {
			return "Sort by time, newest first"
		}
		return "Sort by time, oldest first"
	}
	if desc {
		return "Sort by name, Z to A"
	}
	return "Sort by name, A to Z"
}

// rowChrome is the full-width row layer: fill, selection outline, click sense.
// The cursor's row has an outline too, a grey one, while it is not selected:
// the directory a reader has come back up from.
func (in Input) rowChrome(et c.EndETableFluid, rowIdx int, e Entry, rowH float32, selected bool, cursor bool) c.ResponseFlagsE {
	fill := clearFill
	switch {
	case selected:
		fill = selectionFill
	case in.Striped && rowIdx%2 == 1:
		fill = stripeFill
	}
	strokeWidth, stroke := float32(0), clearFill
	switch {
	case selected:
		strokeWidth, stroke = 1.0, selectionStroke
	case cursor:
		strokeWidth, stroke = 1.0, cursorStroke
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

// nameCell is the glyph and the name, shown as cut: the caller's text with
// its middle left out where the column is too narrow for it (ElidePath). The
// whole text is then in the hover. Truncate stays, for a column narrower than
// the last frame's. Labels are non-selectable so the row's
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
func nameCell(e Entry, text, cut string) {
	c.Label(glyphFor(e)).Selectable(false).Send()
	if cut == text {
		c.Label(text).Selectable(false).Truncate().Send()
		return
	}
	for range c.HoverText(text).KeepIter() {
		c.Label(cut).Selectable(false).Truncate().Send()
	}
}

func sizeCell(e Entry) {
	if e.IsDir || e.InfoErr != nil {
		return
	}
	c.Label(SizeText(e.Size)).Selectable(false).Truncate().Send()
}

// sizeCellRight is sizeCell at the column's right edge, where sizes of one
// unit line up digit by digit.
func sizeCellRight(e Entry) {
	for range c.UiWithLayout().MainDirRightToLeft().CrossAlignCenter().KeepIter() {
		sizeCell(e)
	}
}

func timeCell(e Entry) {
	c.Label(TimeText(e.ModTime)).Selectable(false).Truncate().Send()
}

// renderOutline is outline mode: the tree under the current directory.
func (in Input) renderOutline(st *State, density styletokens.DensityE, res *Result) {
	t, nodes := st.buildOutline(in.FS, in.ShowHidden, in.Keep)
	res.Rows = nodes
	if t.Len() == 0 {
		renderNote(in.emptyText(st, st.read(in.FS, st.Dir())), nil, density)
		return
	}
	// The outline's columns are the list's; the resolver keys them under the
	// outline view, and a host column keeps its place even with no Cell.
	ceiling := in.probeTable(st)
	in = in.leaveOutColumns(st.tableW)
	builtins := in.builtinColumns()
	plan := in.planWidths(st, widthViewOutline, density)
	widthAt := func(i int, deflt float32) float32 {
		if i < len(plan.widths) && plan.widths[i] > 0 {
			return float32(plan.widths[i])
		}
		return deflt
	}
	cols := make([]tree.Column, 0, 2+len(in.Columns))
	if !in.noSize {
		cols = append(cols, tree.Column{Header: "size", Width: widthAt(1, defaultSizeWidth), Resizable: true,
			Cell: func(r tree.Row) { sizeCell(nodes[r.Node]) }})
	}
	if !in.noTime {
		cols = append(cols, tree.Column{Header: "modified", Width: widthAt(builtins-1, defaultTimeWidth), Resizable: true,
			Cell: func(r tree.Row) { timeCell(nodes[r.Node]) }})
	}
	for i := range in.Columns {
		col := in.Columns[i]
		cell := col.Cell
		if cell == nil {
			cell = func(Entry) {}
		}
		cols = append(cols, tree.Column{Header: col.Header, Width: widthAt(builtins+i, col.Width),
			Resizable: col.Resizable || plan.on,
			Cell: func(r tree.Row) {
				if e := nodes[r.Node]; e.Ord >= 0 {
					cell(e)
				}
			}})
	}
	nameW := st.outlineNameW
	if nameW <= 0 {
		nameW = widthAt(0, defaultNameWidth)
	}
	nameW -= 2*cellInset(density) + outlineChrome + nameChrome
	treeIn := tree.Input{
		Ids:      in.Ids,
		ScopeKey: "outline",
		Tree:     t,
		State:    &st.tree,
		Outline: tree.Column{Header: "name", Width: widthAt(0, defaultNameWidth), Resizable: true,
			Cell: func(r tree.Row) {
				e := nodes[r.Node]
				if e.Ord < 0 {
					if e.InfoErr != nil {
						for range c.HoverText(e.InfoErr.Error()).KeepIter() {
							c.Label(e.Name).Selectable(false).Truncate().Send()
						}
						return
					}
					c.Label(e.Name).Selectable(false).Truncate().Send()
					return
				}
				nameCell(e, e.Name, st.elide(e.Name, nameW-float32(r.Depth)*outlineIndent))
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
		renderNote("The outline cannot be drawn.", tr.Err, density)
		res.Err = tr.Err
		return
	}
	if len(tr.Widths) > 0 {
		st.outlineNameW = tr.Widths[0]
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
	case e.IsSymlink && e.InfoErr != nil:
		return icons.PhLinkSimpleBreak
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
