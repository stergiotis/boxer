package tally

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/fs/lading/ladingquery"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// findScopeE is where a search looks.
type findScopeE uint8

const (
	findScopeDir   findScopeE = iota // the browse pane's directory subtree
	findScopeMount                   // the browse pane's whole snapshot
	findScopeAll                     // every visible mount, newest snapshot each
)

func (s findScopeE) String() string {
	switch s {
	case findScopeMount:
		return "this snapshot"
	case findScopeAll:
		return "all mounts"
	}
	return "this folder"
}

// findWhatE is what a search matches.
type findWhatE uint8

const (
	findNames    findWhatE = iota // the path of a file
	findContents                  // the lines of the files stored as text
)

// findState is the Search tab's knobs. The text fields are stable pointers
// the TextEdits bind to.
type findState struct {
	what    findWhatE
	pattern string
	ext     string
	minSize string
	needle  string
	scope   findScopeE
	armed   string // the query key the Search button armed; "" = nothing yet
	sql     string // the statement armed with it
	note    string // where the armed search looks, for the line over its hits
	table   stringTable
	// fields are the text inputs' ids, whose Enter runs the search.
	fields [4]uint64
}

// searchPlace is where a search of the given scope looks: a directory of the
// pinned snapshot, all of it, or every visible mount's newest one.
func searchPlace(loc location, scope findScopeE, dir string, limit int) (at ladingquery.Place) {
	at = ladingquery.Place{Scope: loc.scope(), Limit: limit}
	switch scope {
	case findScopeAll:
		at.Scope = ladingsql.Scope{AllMounts: true}
	case findScopeDir:
		at.Under = dir
	}
	return
}

// findSQL is the name search: files matched by a RE2 pattern over the path,
// an extension and a minimum size, largest first.
func findSQL(loc location, scope findScopeE, dir, pattern, ext string, minSize int64) string {
	by := ladingquery.FindBy{Ext: ext, MinSize: uint64(max(minSize, 0)), LargestFirst: true}
	if pattern != "" {
		by.Patterns = []string{pattern}
	}
	return ladingquery.Find(searchPlace(loc, scope, dir, findRowCap), by)
}

// grepSQL is the content search with exact line numbers. limit caps the rows:
// the Search tab's cap, or one past it for the catalog's grep, which reports the
// cut.
func grepSQL(loc location, scope findScopeE, dir, needle string, limit int) string {
	return ladingquery.Grep(searchPlace(loc, scope, dir, limit), needle)
}

// findWide is the width that holds the choices in one row and the fields in
// another; a narrower tab has two rows of each.
const findWide float32 = 620

// findKeyMask is what the Search tab's fields capture: Enter runs the search.
var findKeyMask = keycodes.MaskOf(keycodes.Enter)

// mountNameField is the column a search over every mount gains: the name the
// Mounts pane shows for the id the store answers with.
const mountNameField = "mount_name"

func withMountNames(res tableResult, label func(identifier.TaggedId) string) (out tableResult) {
	mount := columnIndex(res.headers, "mount")
	out.headers = append(slices.Clone(res.headers), mountNameField)
	out.rows = make([][]string, len(res.rows))
	for i, row := range res.rows {
		name := cell(row, mount)
		if v, err := strconv.ParseUint(name, 10, 64); err == nil {
			name = label(identifier.TaggedId(v))
		}
		out.rows[i] = append(slices.Clone(row), name)
	}
	return
}

var findColumns = []tableColumn{
	{field: mountNameField, header: "mount", width: 110},
	{field: "path", header: "file", hover: "click a row to see the file", kind: cellPath, width: 170, share: 2},
	{field: "size", header: "size", kind: cellBytes, width: widthBytes},
	{field: "mtime", header: "modified", hover: "the file's modification time, UTC", kind: cellTime, width: widthTime, from: 520},
	{field: "lineno", header: "line", hover: "the line's number, from 1", kind: cellCount, width: 60},
	{field: "line", header: "text", width: 170, share: 3},
}

// renderFind is the Search tab: what to look for and where, and the hits as
// a table whose rows show the file.
func (inst *App) renderFind(sc *storeConn) {
	w, _ := inst.paneSize("find")
	p := inst.activePane()
	loc, ok := inst.locationOf(p)
	if !ok {
		c.Label(whyNoPlace).Wrap().Send()
		return
	}
	f := &inst.find
	if inst.renderFindKnobs(f, p, w) {
		inst.armSearch(loc, p.st.Dir())
	}
	if f.armed == "" {
		return
	}
	sql, wide := f.sql, strings.HasPrefix(f.note, "all mounts")
	res, done, ferr, busy := inst.findLane.Demand(f.armed, func(ctx context.Context) (tableResult, error) {
		rows, err := runTable(ctx, sc.exec, sc.sql, sql)
		if wide {
			rows = withMountNames(rows, inst.mountNames())
		}
		return rows, err
	})
	if busy {
		inst.waiting(&inst.findLane, "findLane", "Searching…")
		return
	}
	if !done {
		return
	}
	if ferr != nil {
		inst.laneFailed(&inst.findLane, "findLane", "Searching", ferr)
		return
	}
	c.Label(findNote(res, f.note)).Selectable(false).Wrap().Send()
	if len(res.rows) == 0 {
		return
	}
	t := &f.table
	t.show(f.armed, res)
	t.columns, t.paneW = findColumns, w
	if clicked := t.render(inst.ids); clicked >= 0 {
		inst.travelToRow(p, res, clicked)
		inst.focus = inst.target
	}
}

// findNote counts the hits, and says when the cap cut them.
func findNote(res tableResult, where string) string {
	n, one, many, limit := len(res.rows), "file", "files", findRowCap
	if columnIndex(res.headers, "lineno") >= 0 {
		one, many, limit = "line", "lines", grepRowCap
	}
	if n == 0 {
		return "Nothing found in " + where + "."
	}
	text := counted(n, one, many) + " in " + where
	switch {
	case n < limit:
	case one == "file":
		text += ": the largest; narrow the search to see others"
	default:
		text += ": the first; narrow the search to see others"
	}
	return text
}

// mountNames is mountLabel over a copy of the list, for a lane.
func (inst *App) mountNames() func(identifier.TaggedId) string {
	names := make(map[identifier.TaggedId]string, len(inst.mountRows))
	for _, m := range inst.mountRows {
		names[m.id] = m.label()
	}
	return func(id identifier.TaggedId) string {
		if n, ok := names[id]; ok {
			return n
		}
		return hexID(id)
	}
}

// renderFindKnobs draws the search's inputs and reports whether it was
// started, by the button or by Enter in a field.
func (inst *App) renderFindKnobs(f *findState, p *pane, w float32) (start bool) {
	for _, id := range f.fields {
		if id == 0 {
			continue
		}
		for _, k := range c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(id)) {
			start = start || k.Code == keycodes.Enter
		}
	}
	f.fields = [4]uint64{}
	field := func(i int, key, caption, hint, tip string, width float32, val *string) {
		for range c.HoverText(tip).KeepIter() {
			c.Label(caption).Selectable(false).Send()
			te := c.TextEdit(inst.ids.PrepareStr(key), *val, false).HintText(hint).DesiredWidth(width).
				AccessibleName(caption).CaptureKeys(uint64(findKeyMask))
			f.fields[i] = te.Id()
			te.SendRespVal(val)
		}
	}
	what := func() {
		c.Label("Search").Selectable(false).Send()
		selector.Segmented(inst.ids, "find-what", &f.what).
			OptionIcon(findNames, "", "File names", "Files whose path matches").
			OptionIcon(findContents, "", "File contents", "Lines of the files stored as text").
			SendResp()
	}
	where := func() {
		c.Label("Look in").Selectable(false).Send()
		folder := "The folder the files stand in"
		if dir := p.st.Dir(); dir != "." {
			folder += ": " + dir + "/"
		}
		selector.Segmented(inst.ids, "find-scope", &f.scope).
			OptionIcon(findScopeDir, "", "This folder", folder).
			OptionIcon(findScopeMount, "", "This snapshot", "Every folder of the snapshot").
			OptionIcon(findScopeAll, "", "All mounts", "The newest snapshot of every mount").
			SendResp()
	}
	if w >= findWide {
		for range c.Horizontal().KeepIter() {
			what()
			where()
		}
	} else {
		for range c.Horizontal().KeepIter() {
			what()
		}
		for range c.Horizontal().KeepIter() {
			where()
		}
	}
	why := ""
	first := func() {
		if f.what == findContents {
			field(0, "find-needle", "Line matches", "a regular expression", "A regular expression (RE2), matched against each line; (?i) in front ignores case", 220, &f.needle)
			if strings.TrimSpace(f.needle) == "" {
				why = "Say what the line has to match"
			}
			return
		}
		field(1, "find-pattern", "Path matches", "a regular expression", "A regular expression (RE2), matched against the whole path; (?i) in front ignores case. Empty finds every file", 190, &f.pattern)
	}
	rest := func() {
		if f.what == findNames {
			field(2, "find-ext", "Type", ".md", "The extension, with its dot", 56, &f.ext)
			field(3, "find-min", "At least", "10 KiB", "The smallest size, in bytes or with KiB, MiB or GiB", 72, &f.minSize)
			if _, ok := parseSize(f.minSize); !ok {
				why = "The size is a number, with KiB, MiB or GiB if you like"
			}
		}
		for range c.EnabledUi(why == "").KeepIter() {
			if c.Button(inst.ids.PrepareStr("find-go"), c.Atoms().Text(icons.PhMagnifyingGlass+" Search").Keep()).Kind(c.ButtonKindPrimary).Extend().
				AccessibleName("Search").SendResp().HasPrimaryClicked() {
				start = true
			}
		}
	}
	if w >= findWide {
		for range c.Horizontal().KeepIter() {
			first()
			rest()
		}
	} else {
		for range c.Horizontal().KeepIter() {
			first()
		}
		for range c.Horizontal().KeepIter() {
			rest()
		}
	}
	start = start && why == ""
	if why != "" {
		c.LabelAtoms(c.Atoms().BeginRichText(why + ".").Weak().End().Keep()).Selectable(false).Wrap().Send()
	}
	return
}

// parseSize reads a size as a person writes it: bytes, or a number with a
// unit, whose i and B may be left out. Empty is none.
func parseSize(s string) (n int64, ok bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return 0, true
	}
	s = strings.TrimSuffix(strings.TrimSuffix(s, "B"), "I")
	unit := 1.0
	for i, u := range []string{"K", "M", "G", "T"} {
		if rest, cut := strings.CutSuffix(s, u); cut {
			s, unit = rest, math.Pow(1024, float64(i+1))
			break
		}
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 || v*unit > math.MaxInt64/2 {
		return 0, false
	}
	return int64(v * unit), true
}

// armSearch orders the search as the knobs stand. Search is an order: one
// that was cancelled, or that failed, runs again even with nothing changed.
func (inst *App) armSearch(loc location, dir string) {
	f := &inst.find
	key := inst.findKey(loc, dir)
	if key == f.armed {
		if inst.findLane.Snapshot().State == bgjob.StateFailed {
			inst.findLane.Invalidate()
		}
		return
	}
	f.armed, f.sql, f.note = key, f.armedSQL(loc, dir), f.scope.String()
	if f.scope == findScopeDir && dir != "." {
		f.note = dir + "/"
	}
}

// findKey is what the Search button arms: the knobs and the place, so a
// repeated search with nothing changed is a cache hit and any change re-runs.
func (inst *App) findKey(loc location, dir string) string {
	f := &inst.find
	if f.scope != findScopeDir {
		dir = "" // where the files stand does not matter to it
	}
	return strings.Join([]string{loc.key(), dir, strconv.Itoa(int(f.scope)), strconv.Itoa(int(f.what)), f.pattern, f.ext, f.minSize, f.needle}, "\x00")
}

func (f *findState) armedSQL(loc location, dir string) string {
	if f.what == findContents {
		return grepSQL(loc, f.scope, dir, strings.TrimSpace(f.needle), grepRowCap)
	}
	minSize, _ := parseSize(f.minSize)
	return findSQL(loc, f.scope, dir, strings.TrimSpace(f.pattern), strings.ToLower(strings.TrimSpace(f.ext)), minSize)
}

// travelToRow puts the pane on the row's path, switching mount first when
// the row names another one (a wildcard search does).
func (inst *App) travelToRow(p *pane, res tableResult, row int) {
	pc := columnIndex(res.headers, "path")
	if pc < 0 || row < 0 || row >= len(res.rows) || pc >= len(res.rows[row]) {
		return
	}
	if mc := columnIndex(res.headers, "mount"); mc >= 0 && mc < len(res.rows[row]) {
		if v, err := strconv.ParseUint(res.rows[row][mc], 10, 64); err == nil {
			if id := identifier.TaggedId(v); id != p.mount && id.IsValid() {
				inst.selectMount(p, id)
			}
		}
	}
	inst.travelTo(p, res.rows[row][pc])
}
