package appcenter

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The Apps tab: the apps by name beside the selected app's page. The page is
// its head — what the app is, and in a sentence how it has been used — over
// a dock of what it did, may do, keeps, costs and is made of. What each tab
// draws is in appcenter_sections.go.

const (
	appListWidth = 340
	// typeWidth holds the longest type; the type is left out of a list
	// narrower than typeFrom, where the names need the room.
	typeWidth   = 104
	typeFrom    = 230
	nameMin     = 120
	pageTabBase = 0x200
	// sectionHeight caps a section's table, so the next section's head
	// shows under a long one; the table scrolls.
	sectionHeight = 270
)

const (
	tipAppFilter = "Patterns separated by spaces; an app is shown when each is found in its id, name, summary or type. Upper and lower case are the same."
	tipOpenApp   = "Opens a new window of the app"
	tipOpenPlay  = "Opens the whole table this list is read from, for this app, in play"
	tipAppState  = "Opens the App state window, where what apps keep can be looked at and cleared"
	whyNoPage    = "No app's page is shown."
	whyNotHere   = "It is not an app of this process; only what it left behind is shown."
	whyNoPlay    = "This host has no app that takes queries."
	whyNoKeeper  = "This host has no App state window."
)

// appStateManagerId is the window the state lens hands deletes to
// (ADR-0260 §SD4). Named by id rather than imported: the manager lives
// under apps/, above the runtime, and the link applies only when the list
// says it is registered.
const appStateManagerId = "github.com/stergiotis/boxer/apps/appstate"

// appsMemo is what the Apps tab derives from its reads: the list, sorted
// and filtered, and the page's sections. n is the registered apps, tens to
// hundreds, and the rows one page reads, which its statements bound.
type appsMemo struct {
	namesAt time.Time
	names   map[string]string

	// listRec backs the list's grid, a row per registered app by name, and
	// rows is the app at each of its rows. list is the rows the filter
	// admits as the sort orders them.
	listRec  arrow.RecordBatch
	recAt    time.Time
	rows     []int
	listAt   time.Time
	listText string
	listCol  int
	listDesc bool
	list     []int64
	listSort recordtable.SortState
	listGrid recordtable.State

	dirAt  time.Time
	dirFor string
	dir    string

	pageAt   time.Time
	globalAt time.Time
	pageFor  string
	tabs     []pageTab
}

func (inst *appsMemo) release() {
	if inst.listRec != nil {
		inst.listRec.Release()
		inst.listRec = nil
	}
}

// pageTable is one section's table between frames.
type pageTable struct {
	rec   arrow.RecordBatch
	at    time.Time
	appId string
	rows  []int
	sort  recordtable.SortState
	state recordtable.State
	fit   columnFit
}

func (inst *pageTable) release() {
	if inst.rec != nil {
		inst.rec.Release()
		inst.rec = nil
	}
}

// appNames is the registered apps' display names by id.
func (inst *App) appNames(snap *snapshot) map[string]string {
	m := &inst.memo
	if m.names == nil || !m.namesAt.Equal(snap.global.read) {
		cols := &snap.global.apps.cols
		m.namesAt, m.names = snap.global.read, make(map[string]string, len(cols.Id))
		for i, id := range cols.Id {
			m.names[id] = displayOf(cols, i)
		}
	}
	return m.names
}

// adrDir is the app's directory in the citation index, "" for one that is
// not in it; linear in the indexed packages, once per app and read.
func (inst *App) adrDir(g *global, appId string) string {
	m := &inst.memo
	if m.dirFor != appId || !m.dirAt.Equal(g.read) {
		m.dirFor, m.dirAt, m.dir = appId, g.read, packageDir(appId, g.coderefs.cols.Pkg)
	}
	return m.dir
}

// listRows builds the list's record, once per read. Its rows are the apps by
// name, so the apps of one type stay by name when the type sorts them.
func (inst *appsMemo) listRows(snap *snapshot) {
	if inst.listRec != nil && inst.recAt.Equal(snap.global.read) {
		return
	}
	inst.release()
	cols := &snap.global.apps.cols
	inst.rows = inst.rows[:0]
	for i := range cols.Id {
		inst.rows = append(inst.rows, i)
	}
	slices.SortStableFunc(inst.rows, func(x, y int) int { return cmp.Compare(nameKey(cols, x), nameKey(cols, y)) })
	inst.listRec, inst.recAt = gridRecord(appListColumns(cols), inst.rows, &cellCtx{}), snap.global.read
}

// listedApps is the rows of the list's record the filter admits, in the order
// they are drawn.
func (inst *App) listedApps(snap *snapshot) []int64 {
	m := &inst.memo
	b := inst.filterB.of(inst.filter)
	if m.list != nil && m.listAt.Equal(snap.global.read) && m.listText == inst.filterB.text &&
		m.listCol == m.listSort.Col && m.listDesc == m.listSort.Desc {
		return m.list
	}
	m.listRows(snap)
	found := make([]bool, len(m.rows))
	for _, i := range matchingApps(&snap.global.apps.cols, b) {
		found[i] = true
	}
	m.list = shownOrder(m.listSort.Order(m.listRec), len(m.rows), func(row int64) bool { return found[m.rows[row]] }, m.list)
	m.listAt, m.listText, m.listCol, m.listDesc = snap.global.read, inst.filterB.text, m.listSort.Col, m.listSort.Desc
	return m.list
}

// nameKey is what the list sorts an app's name by.
func nameKey(cols *appCols, i int) string { return strings.ToLower(displayOf(cols, i)) }

// appName is the app as an outcome names it. It is called on an event, on
// any goroutine; a frame reads appNames.
func (inst *App) appName(id string) string {
	snap := inst.snapshot()
	if i := appIndex(&snap.global.apps.cols, id); i >= 0 {
		return displayOf(&snap.global.apps.cols, i)
	}
	return shortApp(id)
}

// displayOf is the app's display name, or its id's leaf when it has none.
func displayOf(cols *appCols, i int) string {
	if d := cols.Display[i]; d != "" {
		return d
	}
	return shortApp(cols.Id[i])
}

// iconOf is the app's icon, or a window's for an app without one, so the
// names line up.
func iconOf(cols *appCols, i int) string {
	if s := cols.Icon[i]; s != "" {
		return s
	}
	return icons.PhAppWindow
}

func (inst *App) renderAppsTab(snap *snapshot) {
	for range c.PanelLeftInside(inst.ids.PrepareStr("apps")).Resizable(true).DefaultSize(appListWidth).KeepIter() {
		c.UiSetMinWidthAvailable()
		inst.renderList(snap)
	}
	for range c.PanelCentralInside().KeepIter() {
		inst.renderPage(snap)
	}
}

func (inst *App) renderList(snap *snapshot) {
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		inst.filterH = widgethandle.Make(inst.ids.PrepareStr("filter").Derive())
		// As wide as the pane, like the list under it.
		inst.filterField("filter", "Filter the apps", tipAppFilter, &inst.filterHl, &inst.filter, float32(math.Inf(1)))
	}
	apps := &snap.global.apps
	order := inst.listedApps(snap)
	if inst.filterB.literal() {
		line(noteLiteral)
	}
	if line(notReady(apps.state, apps.note, len(apps.cols.Id), "No app is registered.")) || line(noMatch(len(order), "app")) {
		return
	}
	pane, _, ok := c.CapturePaneSize(inst.ids.ProbeSeq("app-list-pane"))
	if !ok {
		c.RequestRepaint()
		return
	}
	m := &inst.memo
	drawn := gridColumns(appListColumns(&apps.cols), m.rows, &cellCtx{})
	name, typ := &drawn[0], &drawn[1]
	name.Share, name.Width, name.Proportional, name.NoResize = 1, nameMin, true, true
	typ.From, typ.Proportional, typ.NoResize = typeFrom, true, true
	sel := slices.Index(m.rows, appIndex(&apps.cols, inst.selected))
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: "app-list", TableTag: "app-list",
		// The pane's edge is what is dragged: the columns follow it, so no
		// width of their own is kept.
		Record: m.listRec, Columns: drawn, PaneWidth: pane, Sort: &m.listSort, Order: order,
		Selected: int64(sel), HasSelection: sel >= 0,
		NoRowNumbers: true, State: &m.listGrid,
	})
	inst.gridResult("apps", res)
	m.listSort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(len(m.rows)) {
		// The person's selection, through the catalog (ADR-0345 §SD3).
		inst.selectGesture(apps.cols.Id[m.rows[res.Clicked]])
	}
}

// appListColumns is the list's columns: the app by name, and what sort of app
// it is. An ordinary app's type is weak, so the others stand out.
func appListColumns(cols *appCols) []gridColumn[int] {
	return []gridColumn[int]{
		{header: "app", hover: "The registered apps by name",
			str: func(i *int, _ *cellCtx) string { return nameKey(cols, *i) },
			cell: func(i *int, _ *cellCtx) recordtable.Cell {
				cl := textCell(iconOf(cols, *i) + " " + displayOf(cols, *i))
				cl.Hover = displayOf(cols, *i) + "\n" + cols.Id[*i]
				return cl
			}},
		{header: "type", width: typeWidth, hover: "What sort of app it is: an ordinary app, a service without a window, a demo, or one made from a committed document",
			str: func(i *int, _ *cellCtx) string { return typeOf(cols, *i) },
			cell: func(i *int, _ *cellCtx) recordtable.Cell {
				typ := typeOf(cols, *i)
				cl := textCell(typ)
				cl.Weak = typ == app.KindApp.String()
				if tip := typeTip(typ); tip != "" {
					cl.Hover = typ + ": " + tip
				}
				return cl
			}},
	}
}

func (inst *App) renderPage(snap *snapshot) {
	if inst.selected == "" {
		line("Select an app in the list to see what it did, what it may do and what it keeps.")
		return
	}
	apps := &snap.global.apps.cols
	i := appIndex(apps, inst.selected)
	p := &snap.page
	ready := p.appId == inst.selected && !p.read.IsZero()
	inst.renderHead(apps, i, p, ready)
	if !ready {
		if snap.reads || inst.reader != nil {
			line("Reading what is recorded of it…")
		}
		return
	}
	tabs := inst.pageTabs(snap)
	play := hasPlayground(apps)
	now := time.Now()
	for dock := range c.DockArea(inst.ids.PrepareStr("page-dock")) {
		ids := make([]uint64, len(tabs))
		for k := range tabs {
			ids[k] = pageTabBase + uint64(k)
		}
		dock.InitRoot(ids...)
		for k := range tabs {
			for range dock.Tab(ids[k], tabs[k].title) {
				inst.renderTab(&tabs[k], p, play, now)
			}
		}
	}
}

func (inst *App) renderHead(apps *appCols, i int, p *page, ready bool) {
	id := inst.selected
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		name := shortApp(id)
		if i >= 0 {
			name = iconOf(apps, i) + " " + displayOf(apps, i)
		}
		for range c.HoverText(id).KeepIter() {
			c.LabelAtoms(c.Atoms().BeginRichText(name).Heading().End().Keep()).Send()
		}
		if i >= 0 {
			badge.New(inst.ids.PrepareStr("kind"), apps.Kind[i]).Tone(badge.ToneNeutral).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
			badge.New(inst.ids.PrepareStr("surface"), apps.Surface[i]).Tone(badge.ToneNeutral).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
			if cmdwidget.Button(inst.ids.PrepareStr("open"), "Open app").Kind(c.ButtonKindPrimary).Tip(tipOpenApp).Why(inst.whyNoOpen(apps, i)).SendResp() {
				inst.openApp(id)
			}
		}
	}
	if i < 0 {
		line(whyNotHere)
	} else {
		line(apps.Summary[i])
	}
	if ready {
		line(appStanding(p, time.Now()))
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
}

// surfaceHeadless is how keelson('apps') spells a service's surface.
const surfaceHeadless = "headless"

// whyNoOpen is why the app at row i of the list opens no window, "" when
// it does.
func (inst *App) whyNoOpen(apps *appCols, i int) string {
	switch {
	case i < 0:
		return whyNotHere
	case apps.Surface[i] == surfaceHeadless:
		return "It is a service and has no window; the Running tab starts it."
	}
	return ""
}

// renderTab draws the sections that have rows, and under them a line for
// each that has none, with its own reason.
func (inst *App) renderTab(t *pageTab, p *page, play bool, now time.Time) {
	var bare []*section
	for k := range t.sections {
		s := &t.sections[k]
		if s.why != "" {
			bare = append(bare, s)
			continue
		}
		inst.renderSection(s, p, play, now)
	}
	if len(bare) == 0 {
		return
	}
	if len(bare) < len(t.sections) {
		sectionhead.New("Nothing to show").Send()
	}
	rows := make([][2]string, 0, len(bare))
	for _, s := range bare {
		rows = append(rows, [2]string{s.title, s.why})
	}
	inst.fields("bare-"+t.title, rows)
}

func (inst *App) renderSection(s *section, p *page, play bool, now time.Time) {
	for range c.IdScope(inst.ids.PrepareStr("section-" + s.key)) {
		sectionhead.New(s.title).Tip(s.tip).Send()
		for range c.HorizontalWrapped().KeepIter() {
			c.UiSetMinHeight(rowHeight)
			if s.summary != "" {
				c.Label(s.summary).Send()
			}
			if s.sql != "" && cmdwidget.Button(inst.ids.PrepareStr("play"), "Open in play").Kind(c.ButtonKindGhost).
				Tip(tipOpenPlay).Why(playReason(play)).SendResp() {
				inst.openInPlay(s.title, s.sql, playTab(s.key))
			}
			if s.key == secState && cmdwidget.Button(inst.ids.PrepareStr("keeper"), "Manage in App state").Kind(c.ButtonKindGhost).
				Tip(tipAppState).Why(inst.whyNoKeeperNow()).SendResp() {
				inst.openApp(appStateManagerId)
			}
		}
		inst.renderTable(s, p, now)
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
}

func playReason(play bool) string {
	if play {
		return ""
	}
	return whyNoPlay
}

func (inst *App) whyNoKeeperNow() string {
	if _, ok := inst.memo.names[appStateManagerId]; !ok {
		return whyNoKeeper
	}
	return ""
}

// renderTable draws a section's rows; the record behind it holds the sort
// keys and is rebuilt once per read.
func (inst *App) renderTable(s *section, p *page, now time.Time) {
	t := inst.tables[s.key]
	if t == nil {
		t = &pageTable{}
		inst.tables[s.key] = t
	}
	cx := &cellCtx{now: now}
	fresh := t.rec == nil || !t.at.Equal(p.read) || t.appId != p.appId
	if fresh {
		t.release()
		t.rows = t.rows[:0]
		for j := range s.n {
			t.rows = append(t.rows, j)
		}
		t.rec, t.at, t.appId = gridRecord(s.cols, t.rows, cx), p.read, p.appId
	}
	order := t.sort.OrderFor(t.rec, t.rec.NumRows())
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: "table", TableTag: "page-" + s.key,
		Record: t.rec, Columns: gridColumns(s.cols, t.rows, cx),
		Widths: inst.running.widths, Sort: &t.sort, Order: order,
		Refit:        fresh && refit(&t.fit, s.cols, t.rows, nil, cx),
		NoRowNumbers: true, MaxHeight: sectionHeight, State: &t.state,
	})
	inst.gridResult(s.key, res)
	t.sort.Apply(res)
}

// windowOf is an instance key as a column value; zero is unattributed
// (ADR-0191), not window zero.
func windowOf(key uint64) string {
	if key == 0 {
		return ""
	}
	return strconv.FormatUint(key, 10)
}
