package configview

import (
	"fmt"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/tree"
)

const (
	// rowHeight is the height of the bar of Set and All, on whose middle line
	// the search stands.
	rowHeight = 36
	// searchWidth lets the search and the bar stand on one line of the list at
	// the narrowest window.
	searchWidth = 210
	// nameShare is the part of the list the names take, and nameMin the least:
	// most names in full.
	nameShare = 0.64
	nameMin   = 280
	valueMin  = 90
	// scrollbarGutter is what the table's scroll bar takes from the columns.
	scrollbarGutter = 18
)

const (
	tipSearch   = "Patterns separated by spaces; a variable is listed when its name, its description or its flag matches all of them. Upper and lower case are the same."
	tipSet      = "Set lists the variables that something sets: the environment, the command line, a file or the program. All adds the ones that have their default."
	noteLiteral = "A pattern that is not a valid regular expression matches literally."
)

// navRow is what one row of the outline shows: a section, or a variable of it.
type navRow struct {
	sec *section
	v   *varRow
}

func (inst *App) renderList() {
	secs := inst.sections()
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		inst.queryH = widgethandle.Make(inst.ids.PrepareStr("q").Derive())
		for range c.HoverText(tipSearch).KeepIter() {
			inst.filterHl.TextEdit(inst.ids.PrepareStr("q"), inst.filter.Query, false, regexedit.ModeTokens).DesiredWidth(searchWidth).
				HintText("Search (regex, space = AND)").AccessibleName("Search").SendRespVal(&inst.filter.Query)
		}
		for range c.HoverText(tipSet).KeepIter() {
			only := inst.filter.OnlySet
			selector.Segmented(inst.ids, "only-set", &only).
				OptionKeyed(true, "set", fmt.Sprintf("Set %d", inst.matched.set)).
				OptionKeyed(false, "all", fmt.Sprintf("All %d", inst.matched.all)).SendResp()
			if only != inst.filter.OnlySet {
				inst.setOnlySetGesture(only)
			}
		}
	}
	if found := inst.problems.Snapshot(); !found.Empty() {
		problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: found, State: &inst.problemsChip})
	}
	if inst.literal {
		c.Label(noteLiteral).Wrap().Send()
	}
	if len(secs) == 0 {
		inst.renderNoMatch()
		return
	}
	paneW, paneH, ok := c.CapturePaneSize(inst.ids.ProbeSeq("list"))
	if !ok {
		c.RequestRepaint()
		return
	}
	inst.renderOutline(secs, paneW, paneH)
}

// renderNoMatch says which filter leaves nothing, and has the way out of it.
func (inst *App) renderNoMatch() {
	c.AddSpace(styletokens.PaddingInner(inst.density))
	button := func(key, label string) bool {
		return c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).SendResp().HasPrimaryClicked()
	}
	switch q := inst.filter.Query; {
	case inst.matched.all == 0:
		c.Label("No variable matches the search.").Wrap().Send()
		if button("clear", "Clear the search") {
			inst.clearSearch()
		}
	case q == "":
		c.Label("Nothing is set: every variable has its default.").Wrap().Send()
		if button("show-all", fmt.Sprintf("Show all %d", inst.matched.all)) {
			inst.setOnlySetGesture(false)
		}
	default:
		c.Label("No variable that is set matches the search. " + counted(inst.matched.all, "other does.", "others do.")).Wrap().Send()
		if button("show-all", "Show "+themOr(inst.matched.all)) {
			inst.setOnlySetGesture(false)
		}
	}
}

func themOr(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (inst *App) clearSearch() {
	f := inst.filter
	f.Query = ""
	inst.setFilterGesture(f)
}

// buildOutline is the sections as the tree's rows. A key names a section by
// its category and a variable by its name; neither can be the other's, since a
// category's carries a mark no name has.
func (inst *App) buildOutline(secs []section) {
	t := tree.Tree{Labels: inst.nav.Labels[:0], Parents: inst.nav.Parents[:0], Keys: inst.nav.Keys[:0]}
	rows := inst.navRows[:0]
	for i := range secs {
		s := &secs[i]
		head := int32(len(rows))
		t.Labels, t.Parents, t.Keys = append(t.Labels, s.title), append(t.Parents, -1), append(t.Keys, sectionKey(s.category))
		rows = append(rows, navRow{sec: s})
		for j := range s.rows {
			v := &s.rows[j]
			t.Labels, t.Parents, t.Keys = append(t.Labels, v.spec.Name), append(t.Parents, head), append(t.Keys, v.spec.Name)
			rows = append(rows, navRow{sec: s, v: v})
		}
	}
	inst.nav, inst.navRows = t, rows
	inst.navState.Bind(t)
	// The few set ones and the matches of a search are what the person asked
	// for, so their sections stand open; the whole registry is a table of
	// contents first.
	inst.navState.SetDefaultExpanded(inst.filter.OnlySet || inst.filter.Query != "")
	// The row of the selected variable is marked when the selection changes or
	// the list has it again, not on every frame: the arrow keys rest on section
	// rows on their way to the next variable.
	n, ok := inst.nodeOf(inst.selected)
	switch {
	case ok && (!inst.marked || inst.markedFor != inst.selected):
		inst.navState.SelectOnly(n)
		inst.navState.SetCursor(n)
	case !ok && inst.marked:
		inst.navState.ClearSelection()
	}
	inst.marked, inst.markedFor = ok, inst.selected
}

func sectionKey(category string) string { return "§" + category }

// nodeOf is the row of a variable, where the filter keeps it.
func (inst *App) nodeOf(name string) (node int32, ok bool) {
	if name == "" {
		return
	}
	for i := range inst.navRows {
		if v := inst.navRows[i].v; v != nil && v.spec.Name == name {
			return int32(i), true
		}
	}
	return
}

func (inst *App) renderOutline(secs []section, paneW, paneH float32) {
	inst.buildOutline(secs)
	nameW := max(nameMin, min(paneW*nameShare, paneW-scrollbarGutter-valueMin))
	valueW := max(valueMin, paneW-scrollbarGutter-nameW)
	res := tree.Render(tree.Input{
		Ids: inst.ids, ScopeKey: "vars", Tree: inst.nav, State: &inst.navState,
		Outline:   tree.Column{Header: "Variable", Width: nameW, Resizable: true, Cell: inst.renderNameCell},
		Columns:   []tree.Column{{Header: "Value", Width: valueW, Cell: inst.renderValueCell}},
		MaxHeight: paneH, MinColumnWidth: valueMin, WidthEpoch: uint32(paneW) + 1,
	})
	inst.applyOutline(res)
}

// applyOutline takes what the frame did to the outline to the catalog, where a
// command does the same (ADR-0345 §SD3).
func (inst *App) applyOutline(res tree.Result) {
	if n := res.Toggled; n >= 0 && inst.navRows[n].v == nil {
		inst.expandCategoryGesture(inst.navRows[n].sec.category, inst.navState.IsExpanded(n))
		return
	}
	if n := res.Clicked; n >= 0 && inst.navRows[n].v == nil {
		// A section has nothing to show, so a click anywhere on it opens it,
		// and the mark stays with the variable the page shows.
		inst.marked = false
		inst.expandCategoryGesture(inst.navRows[n].sec.category, !inst.navState.IsExpanded(n))
		return
	}
	// A click and the arrow keys both leave the selection in the state.
	inst.navSel = inst.navState.Selection(inst.navSel[:0])
	for _, n := range inst.navSel {
		if v := inst.navRows[n].v; v != nil && v.spec.Name != inst.selected {
			inst.clicked = v.spec.Name
			inst.selectVarGesture(v.spec.Name)
			return
		}
	}
}

func ink(col uint32) color.Color { return color.Hex(col) }

// renderNameCell is the outline's column. Nothing in it is selectable, or it
// would take the click meant for the row (ADR-0176 §SD7).
func (inst *App) renderNameCell(r tree.Row) {
	row := inst.navRows[r.Node]
	if row.v == nil {
		c.LabelAtoms(c.Atoms().BeginRichText(categoryIcon(row.sec.category) + "  " + row.sec.title).Strong().Bold().End().Keep()).
			Selectable(false).Truncate().Send()
		return
	}
	atoms := c.Atoms()
	name := row.v.spec.Name
	if row.v.isSet() {
		atoms = atoms.BeginRichText(name).Monospace().End()
	} else {
		atoms = atoms.BeginRichText(name).Monospace().Weak().End()
	}
	for range c.HoverText(name + "\n" + row.v.spec.Description).KeepIter() {
		c.LabelAtoms(atoms.Keep()).Selectable(false).Truncate().Send()
	}
}

// renderValueCell is the value in use, weak where it is the default, and for a
// section how many of its variables are set.
func (inst *App) renderValueCell(r tree.Row) {
	row := inst.navRows[r.Node]
	weak := func(text string) {
		c.LabelAtoms(c.Atoms().BeginRichText(text).Weak().End().Keep()).Selectable(false).Truncate().Send()
	}
	if row.v == nil {
		weak(sectionCount(row.sec.n))
		return
	}
	v := row.v
	text, _ := shownValue(&v.spec, v.value, false)
	tip := sourceText(v)
	if text != "" {
		tip = text + "\n" + tip
	}
	for range c.HoverText(tip).KeepIter() {
		switch {
		case v.invalid != "":
			c.LabelAtoms(c.Atoms().BeginRichTextColored(ink(styletokens.WarningDefault.AsHex()), color.Transparent, icons.PhWarning+" not valid").End().
				Keep()).Selectable(false).Truncate().Send()
		case text == "":
			weak("not set")
		case !v.isSet():
			weak(text)
		default:
			c.LabelAtoms(c.Atoms().BeginRichText(text).Monospace().End().Keep()).Selectable(false).Truncate().Send()
		}
	}
}

// sectionCount is how many of a section's variables are set, of those the
// filter keeps.
func sectionCount(n counts) string {
	switch n.set {
	case n.all:
		return fmt.Sprintf("%d set", n.set)
	case 0:
		return fmt.Sprintf("none of %d set", n.all)
	}
	return fmt.Sprintf("%d of %d set", n.set, n.all)
}

// categoryIcon is a section's glyph; an app's section has the one of a window.
func categoryIcon(category string) (glyph string) {
	switch category {
	case "observability":
		return icons.PhWaveform
	case "dev":
		return icons.PhCode
	case "docgen":
		return icons.PhFileText
	case "llm":
		return icons.PhBrain
	case "database":
		return icons.PhDatabase
	case "system":
		return icons.PhDesktop
	case "test-integration":
		return icons.PhTestTube
	case "anchor":
		return icons.PhAnchor
	case "krypto":
		return icons.PhKey
	case "runinfo":
		return icons.PhTag
	}
	return icons.PhAppWindow
}
