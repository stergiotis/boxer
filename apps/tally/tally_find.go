package tally

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/fs/lading/ladingquery"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// findScopeE is where a search looks.
type findScopeE uint8

const (
	findScopeDir   findScopeE = iota // the target pane's directory subtree
	findScopeMount                   // the target pane's whole snapshot
	findScopeAll                     // every visible mount, newest snapshot each
)

func (s findScopeE) String() string {
	switch s {
	case findScopeMount:
		return "this snapshot"
	case findScopeAll:
		return "all mounts"
	}
	return "this directory"
}

// findState is the Find tab's knobs. The text fields are stable pointers
// the TextEdits bind to.
type findState struct {
	pattern string
	ext     string
	minSize string
	needle  string
	scope   findScopeE
	armed   string // the query key the Search button armed; "" = nothing yet
	table   stringTable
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
	return ladingquery.Find(searchPlace(loc, scope, dir, 500), by)
}

// grepSQL is the content search with exact line numbers. limit caps the rows:
// the Find tab's cap, or one past it for the catalog's grep, which reports the
// cut.
func grepSQL(loc location, scope findScopeE, dir, needle string, limit int) string {
	return ladingquery.Grep(searchPlace(loc, scope, dir, limit), needle)
}

// renderFind is the Find tab: the knobs, a Search button, and the results
// as a table whose rows travel the target pane.
func (inst *App) renderFind(sc *storeConn) {
	p := inst.focusPane()
	loc, ok := inst.locationOf(p)
	if !ok {
		c.Label("Pick a mount on the left.").Send()
		return
	}
	f := &inst.find
	for range c.HorizontalTop().KeepIter() {
		c.Label(icons.PhMagnifyingGlass).Selectable(false).Send()
		c.TextEdit(inst.ids.PrepareStr("find-pattern"), f.pattern, false).HintText("path pattern (RE2)").DesiredWidth(200).SendRespVal(&f.pattern)
		c.TextEdit(inst.ids.PrepareStr("find-ext"), f.ext, false).HintText(".ext").DesiredWidth(70).SendRespVal(&f.ext)
		c.TextEdit(inst.ids.PrepareStr("find-min"), f.minSize, false).HintText("min bytes").DesiredWidth(90).SendRespVal(&f.minSize)
		c.TextEdit(inst.ids.PrepareStr("find-needle"), f.needle, false).HintText("content (RE2, text files)").DesiredWidth(220).SendRespVal(&f.needle)
		c.AddSpace(styletokens.GapInline(inst.density))
		for range c.IdScope(inst.ids.PrepareStr("find-scope")) {
			for _, s := range []findScopeE{findScopeDir, findScopeMount, findScopeAll} {
				if c.Button(inst.ids.PrepareSeq(uint64(s)), c.Atoms().Text(s.String()).Keep()).
					Selected(f.scope == s).SendResp().HasPrimaryClicked() {
					f.scope = s
				}
			}
		}
		c.AddSpace(styletokens.GapInline(inst.density))
		if c.Button(inst.ids.PrepareStr("find-go"), c.Atoms().Text("Search").Keep()).SendResp().HasPrimaryClicked() {
			// Search is an order: a search that was cancelled, or that
			// failed, runs again even with nothing changed.
			if key := inst.findKey(loc, p.st.Dir()); key == f.armed {
				if snap := inst.findLane.Snapshot(); snap.State == bgjob.StateFailed {
					inst.findLane.Invalidate()
				}
			} else {
				f.armed = key
			}
		}
	}
	if f.armed == "" {
		c.Label("Name and content search over the store — Search runs it; results are capped.").Selectable(false).Send()
		return
	}
	sql := f.armedSQL(loc, p.st.Dir())
	res, done, ferr, busy := inst.findLane.Demand(f.armed, func(ctx context.Context) (tableResult, error) {
		return runTable(ctx, sc.exec, sc.sql, sql)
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
	c.Label(fmt.Sprintf("%d result(s) in %s", len(res.rows), f.scope.String())).Selectable(false).Send()
	if len(res.rows) == 0 {
		return
	}
	f.table.scopeKey = "find-table"
	f.table.resetFor(f.armed)
	f.table.headers = res.headers
	f.table.rows = res.rows
	f.table.tone = nil
	f.table.widths = []float32{160, 420, 100, 170, 70, 90, 300}
	if clicked := f.table.render(inst.ids); clicked >= 0 {
		inst.travelToRow(p, res, clicked)
	}
}

// findKey is what the Search button arms: the knobs and the place, so a
// repeated search with nothing changed is a cache hit and any change re-runs.
func (inst *App) findKey(loc location, dir string) string {
	f := &inst.find
	return strings.Join([]string{loc.key(), dir, strconv.Itoa(int(f.scope)), f.pattern, f.ext, f.minSize, f.needle}, "\x00")
}

func (f *findState) armedSQL(loc location, dir string) string {
	if strings.TrimSpace(f.needle) != "" {
		return grepSQL(loc, f.scope, dir, strings.TrimSpace(f.needle), grepRowCap)
	}
	minSize, _ := strconv.ParseInt(strings.TrimSpace(f.minSize), 10, 64)
	return findSQL(loc, f.scope, dir, strings.TrimSpace(f.pattern), strings.TrimSpace(f.ext), minSize)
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
