package appcenter

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The Running tab: the filter over a dock of the open windows, the services
// and the tasks without a window beneath them, and the selected row beside
// both, with what can be done to it. What can be done to every row the
// filter shows is in the menu (appcenter_menus.go).

const (
	paneWindows uint64 = iota + 1
	paneServices
	paneTasks
	paneDetail
)

const (
	runFilterWidth = 260
	// detailFrom is where the selected row's pane begins, and windowsShare
	// how much of the height beside it the windows take.
	detailFrom   = 0.66
	windowsShare = 0.6
)

const (
	tipRunFilter    = "Patterns separated by spaces; a row is shown when each is found in its app, its title or its tasks. \"paused\" finds the paused windows. Upper and lower case are the same."
	tipPause        = "The host stops drawing it and it takes no commands; it keeps what it holds, and Resume undoes it"
	tipResume       = "The host draws it again, as it was"
	tipClose        = "Closes it as its own close button would, after asking"
	tipAppPage      = "What this app did, may do and keeps, on the Apps tab"
	tipStart        = "Starts it now; it then runs until it is stopped"
	tipStop         = "Ends its work, after asking"
	tipPauseService = "Asks it to stop its work and keep what it holds"
	tipResumeSvc    = "Asks it to take its work up again"
	tipProfile      = "The last measurement as a flame picture in play, of the selected window alone when it was measured"
	whyNotMeasured  = "Nothing has been measured; Measure CPU does."
	whyUnpublished  = "The last measurement could not be published."
	whyMeasuring    = "A measurement is under way."
)

var tipMeasure = fmt.Sprintf("Watches the whole process for %d seconds and splits the CPU it used by window", cpuDefaultSeconds)

// prepareRunning brings the tab's records and shown rows up to the last
// read, and returns what its cells read besides. The menus and the tab both
// call it; the second call of a frame finds everything done but the filter.
// n is the open windows, services and tasks, tens to hundreds.
func (inst *App) prepareRunning(snap *snapshot) (cx *cellCtx) {
	rn := &snap.running
	v := &rn.view
	g := &inst.running
	cx = &cellCtx{loopP50Us: v.loopP50Us, now: time.Now(), closing: inst.closing, cpu: inst.cpu.last, self: inst.selfKey,
		names: inst.appNames(snap)}
	if rn.read.IsZero() {
		return
	}
	inst.prunePauses(v)
	cx.pauseWant = inst.pauseWant
	g.records(rn, cx)
	inst.pruneClosing(v)
	b := inst.runFilterB.of(inst.runFilter)
	g.windowsShown = shownOrder(g.windowsSort.OrderFor(g.windows, g.windows.NumRows()), len(v.rows),
		func(i int64) bool { return windowMatches(&v.rows[i], b) }, g.windowsShown)
	g.unownedShown = shownOrder(g.unownedSort.OrderFor(g.unowned, g.unowned.NumRows()), len(v.unowned),
		func(i int64) bool { return unownedMatches(&v.unowned[i], b) }, g.unownedShown)
	g.servicesShown = shownOrder(g.servicesSort.OrderFor(g.services, g.services.NumRows()), len(v.services),
		func(i int64) bool { return serviceMatches(&v.services[i], v, cx.nameOf(v.services[i].id), b) }, g.servicesShown)
	inst.pruneStopArmed(v)
	if inst.selectLone {
		inst.selectLone = false
		if len(g.windowsShown) == 1 {
			inst.selectWindow(&v.rows[g.windowsShown[0]])
		}
	}
	return
}

func (inst *App) selectWindow(r *runningRow) {
	inst.runSel = runSelection{kind: selWindow, key: r.key, name: r.title}
}

func (inst *App) renderRunningTab(snap *snapshot) {
	cx := inst.prepareRunning(snap)
	v := &snap.running.view
	g := &inst.running
	inst.renderRunningControls(v)
	services, tasks := "Services", "Tasks without a window"
	if n := len(v.services); n > 0 {
		services += fmt.Sprintf(" (%d)", n)
	}
	if n := len(v.unowned); n > 0 {
		tasks += fmt.Sprintf(" (%d)", n)
	}
	for dock := range c.DockArea(inst.ids.PrepareStr("running-dock")) {
		root := dock.InitRoot(paneWindows)
		dock.Split(root, c.DockRight, detailFrom, paneDetail)
		dock.Split(root, c.DockBelow, windowsShare, paneServices, paneTasks)
		dock.HideTabBarWhenAlone(paneWindows)
		dock.HideTabBarWhenAlone(paneDetail)
		for range dock.TabNoScroll(paneWindows, "Windows") {
			inst.renderWindows(&snap.running, cx)
		}
		for range dock.TabNoScroll(paneServices, services) {
			inst.renderServices(&snap.running, cx)
		}
		for range dock.TabNoScroll(paneTasks, tasks) {
			inst.renderUnowned(&snap.running, cx)
		}
		for range dock.Tab(paneDetail, "Selected") {
			inst.renderRunningDetail(&snap.running, cx, g)
		}
	}
}

// renderRunningControls is the filter and Measure CPU, with the measurement
// under it while it runs and once it has ended.
func (inst *App) renderRunningControls(v *runningView) {
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		// The handle lets the running_filter resource say the person is
		// typing.
		inst.runFilterH = widgethandle.Make(inst.ids.PrepareStr("run-filter").Derive())
		inst.filterField("run-filter", "Filter what is running", tipRunFilter, &inst.runFilterHl, &inst.runFilter, runFilterWidth)
		if cmdwidget.Button(inst.ids.PrepareStr("cpu-measure"), "Measure CPU").Kind(c.ButtonKindGhost).Tip(tipMeasure).Why(inst.whyNoMeasure()).SendResp() {
			inst.measureCpuGesture()
		}
		if inst.cpu.last != nil {
			if cmdwidget.Button(inst.ids.PrepareStr("cpu-profile"), "Open CPU profile in play").Kind(c.ButtonKindGhost).
				Tip(tipProfile).Why(inst.whyNoProfile()).SendResp() {
				inst.openProfile(v)
			}
		}
	}
	if inst.runFilterB.literal() {
		c.Label(noteLiteral).Wrap().Send()
	}
	if bgjobrow.Render(bgjobrow.Input{Job: &inst.cpu.job, Ids: inst.ids, ScopeKey: "cpu-job", Cancel: true, Inline: true, Note: "Measuring CPU…"}).Running {
		return
	}
	if line := cpuLine(inst.cpu.last, v); line != "" {
		c.Label(line).Wrap().Send()
	}
}

func (inst *App) whyNoMeasure() string {
	if inst.cpu.job.Snapshot().State == bgjob.StateRunning {
		return whyMeasuring
	}
	return ""
}

func (inst *App) whyNoProfile() string {
	switch m := inst.cpu.last; {
	case m == nil:
		return whyNotMeasured
	case !m.published:
		return whyUnpublished
	}
	return ""
}

// openProfile opens the last measurement in play, narrowed to the selected
// window when it was measured.
func (inst *App) openProfile(v *runningView) {
	key := uint64(0)
	if inst.runSel.kind == selWindow {
		if _, ok := inst.cpu.last.windowShare(inst.runSel.key); ok {
			key = inst.runSel.key
		}
	}
	inst.exploreCpu(key)
}

// cpuLine says what the CPU column was measured over, and what no open
// window accounts for.
func cpuLine(m *cpuMeasurement, v *runningView) string {
	if m == nil {
		return ""
	}
	line := fmt.Sprintf("CPU over %.0f s, ended %s: %s of one core in all, %s of it outside any window", m.length.Seconds(), m.at.Format("15:04:05"),
		fmtPct(m.share(m.total)), fmtPct(m.share(m.host)))
	if cl := m.closed(v); cl > 0 {
		line += ", " + fmtPct(m.share(cl)) + " in windows closed since"
	}
	return line
}

// line draws a pane's one sentence and says whether there was one.
func line(text string) bool {
	if text == "" {
		return false
	}
	c.Label(text).Wrap().Send()
	return true
}

// noMatch is a list's sentence where the filter leaves nothing of it.
func noMatch(shown int, what string) string {
	if shown > 0 {
		return ""
	}
	return "No " + what + " matches the filter."
}

func (inst *App) renderWindows(rn *running, cx *cellCtx) {
	v := &rn.view
	g := &inst.running
	if line(notReady(rn.windows.state, rn.windows.note, len(v.rows), "No window is open.")) || line(noMatch(len(g.windowsShown), "window")) {
		return
	}
	sel := slices.IndexFunc(v.rows, func(r runningRow) bool { return inst.runSel.kind == selWindow && r.key == inst.runSel.key })
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: runningWindowsTag, TableTag: runningWindowsTag,
		Record: g.windows, Columns: gridColumns(windowColumns, v.rows, cx),
		Widths: g.widths, Sort: &g.windowsSort, Order: g.windowsShown,
		Refit:    refit(&g.windowsFit, windowColumns, v.rows, g.windowsShown, cx),
		Selected: int64(sel), HasSelection: sel >= 0,
		NoRowNumbers: true, State: &g.windowsGrid,
	})
	inst.gridResult("windows", res)
	g.windowsSort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(len(v.rows)) {
		inst.selectWindow(&v.rows[res.Clicked])
	}
}

func (inst *App) renderServices(rn *running, cx *cellCtx) {
	v := &rn.view
	g := &inst.running
	if line(notReady(rn.services.state, rn.services.note, len(v.services), "This host has no service, an app that runs without a window.")) ||
		line(noMatch(len(g.servicesShown), "service")) {
		return
	}
	sel := slices.IndexFunc(v.services, func(r serviceRow) bool { return inst.runSel.kind == selService && r.id == inst.runSel.id })
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: runningSvcTag, TableTag: runningSvcTag,
		Record: g.services, Columns: gridColumns(serviceColumns(v), v.services, cx),
		Widths: g.widths, Sort: &g.servicesSort, Order: g.servicesShown,
		Refit:    refit(&g.servicesFit, serviceColumns(v), v.services, g.servicesShown, cx),
		Selected: int64(sel), HasSelection: sel >= 0,
		NoRowNumbers: true, State: &g.servicesGrid,
	})
	inst.gridResult("services", res)
	g.servicesSort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(len(v.services)) {
		id := v.services[res.Clicked].id
		inst.runSel = runSelection{kind: selService, id: id, name: cx.nameOf(id)}
	}
}

func (inst *App) renderUnowned(rn *running, cx *cellCtx) {
	v := &rn.view
	g := &inst.running
	if line(notReady(rn.tasks.state, rn.tasks.note, len(v.unowned), "Every task under way belongs to an open window. The runtime's own tasks, and what a closed window is still finishing, are listed here.")) ||
		line(noMatch(len(g.unownedShown), "task")) {
		return
	}
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: runningUnownedTag, TableTag: runningUnownedTag,
		Record: g.unowned, Columns: gridColumns(unownedColumns, v.unowned, cx),
		Widths: g.widths, Sort: &g.unownedSort, Order: g.unownedShown,
		Refit:        refit(&g.unownedFit, unownedColumns, v.unowned, g.unownedShown, cx),
		NoRowNumbers: true, State: &g.unownedGrid,
	})
	inst.gridResult("tasks", res)
	g.unownedSort.Apply(res)
}

// renderRunningDetail is the question to settle while there is one, and
// otherwise the selected row.
func (inst *App) renderRunningDetail(rn *running, cx *cellCtx, g *runningGrids) {
	v := &rn.view
	switch {
	case inst.closeArmed != nil:
		inst.renderCloseQuestion(v)
	case inst.svc.stopArmed != nil:
		inst.renderStopQuestion(v, cx)
	case inst.runSel.kind == selNone:
		line("Select a window or a service in the lists to see what it is doing, and to pause, stop or close it.")
	case inst.runSel.kind == selWindow:
		inst.renderWindowDetail(v, cx)
	default:
		inst.renderServiceDetail(v, cx)
	}
}

func title(text string) {
	c.LabelAtoms(c.Atoms().BeginRichText(text).Heading().End().Keep()).Wrap().Send()
}

func (inst *App) renderWindowDetail(v *runningView, cx *cellCtx) {
	row, why := inst.whyNoWindowVerb(v, false)
	if row == nil {
		title(inst.runSel.name)
		line("This window has closed.")
		return
	}
	title(row.title)
	line(windowStanding(row, cx))
	for range c.HorizontalWrapped().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		inst.pauseButton(v, "detail-pause", c.ButtonKindSecondary)
		if cmdwidget.Button(inst.ids.PrepareStr("detail-close"), "Close window…").Kind(c.ButtonKindDangerGhost).Tip(tipClose).Why(why).SendResp() {
			inst.armCloseAll([]uint64{row.key})
		}
		if cmdwidget.Button(inst.ids.PrepareStr("detail-page"), "Show app page").Kind(c.ButtonKindGhost).Tip(tipAppPage).SendResp() {
			inst.selectGesture(row.appId)
		}
	}
	if row.key == inst.selfKey && inst.selfKey != 0 {
		line(whySelf)
	}
	if len(row.taskTitles) > 0 {
		sectionhead.New("Under way").Tip("The tasks this window has started and not finished").Send()
		for i, t := range row.taskTitles {
			c.Label(t + ", for " + ageOf(row.taskSince[i], cx.now)).Wrap().Send()
		}
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
	cpu := ""
	if pct, ok := cx.cpu.windowShare(row.key); ok {
		cpu = fmtPct(pct) + " of one core, last measured"
	}
	messages := ""
	if row.sampled {
		messages = fmt.Sprintf("%.0f", row.messages)
	}
	inst.fields("window-fields", [][2]string{
		{"App", rowName(row)},
		{"Share of a frame", loopShare(row, v.loopP50Us)},
		{"CPU", cpu},
		{"Messages per frame", messages},
		{"Agents' tasks holding it", strings.Join(row.agentTasks, ", ")},
		{"App id", row.appId},
		{"Window key", fmt.Sprint(row.key)},
	})
}

// pauseButton is Pause or Resume of the selected window, whichever applies.
func (inst *App) pauseButton(v *runningView, key string, kind c.ButtonKindE) {
	row, why := inst.whyNoWindowVerb(v, true)
	if row != nil && inst.rowPaused(row) {
		if cmdwidget.Button(inst.ids.PrepareStr(key), "Resume window").Kind(c.ButtonKindPrimary).Tip(tipResume).Why(why).SendResp() {
			inst.pauseSelected(row, false)
		}
		return
	}
	if cmdwidget.Button(inst.ids.PrepareStr(key), "Pause window").Kind(kind).Tip(tipPause).Why(why).SendResp() {
		inst.pauseSelected(row, true)
	}
}

func (inst *App) pauseSelected(row *runningRow, paused bool) {
	inst.setPaused(hostOf(), []uint64{row.key}, paused)
	if paused {
		inst.say("Paused " + row.title)
	} else {
		inst.say("Resumed " + row.title)
	}
}

func (inst *App) renderServiceDetail(v *runningView, cx *cellCtx) {
	row, why := inst.serviceVerbsFor(v)
	title(inst.runSel.name)
	if row == nil {
		line("This service is not in the list any more.")
		return
	}
	line(serviceStanding(row, v, cx.now))
	for range c.HorizontalWrapped().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		switch {
		case !row.live():
			if cmdwidget.Button(inst.ids.PrepareStr("detail-start"), "Start service").Kind(c.ButtonKindPrimary).Tip(tipStart).Why(why.start).SendResp() {
				inst.serviceGesture(opStartService, row.id)
			}
		case row.state == svcPaused:
			if cmdwidget.Button(inst.ids.PrepareStr("detail-resume"), "Resume service").Kind(c.ButtonKindPrimary).Tip(tipResumeSvc).Why(why.resume).SendResp() {
				inst.serviceGesture(opResumeService, row.id)
			}
		default:
			if cmdwidget.Button(inst.ids.PrepareStr("detail-svc-pause"), "Pause service").Tip(tipPauseService).Why(why.pause).SendResp() {
				inst.serviceGesture(opPauseService, row.id)
			}
		}
		if row.live() && cmdwidget.Button(inst.ids.PrepareStr("detail-stop"), "Stop service…").Kind(c.ButtonKindDangerGhost).
			Tip(tipStop).Why(why.stop).SendResp() {
			inst.armStop([]string{row.id})
		}
		if cmdwidget.Button(inst.ids.PrepareStr("detail-svc-page"), "Show app page").Kind(c.ButtonKindGhost).Tip(tipAppPage).SendResp() {
			inst.selectGesture(row.id)
		}
	}
	if row.lastError != "" {
		sectionhead.New("Last error").Send()
		c.LabelAtoms(c.Atoms().BeginRichText(row.lastError).Monospace().End().Keep()).Wrap().Selectable(true).Send()
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
	runs := ""
	if row.runs > 0 {
		runs = fmt.Sprintf("%d in this process", row.runs)
	}
	inst.fields("service-fields", [][2]string{
		{"Last started by", starterWords(row.startedBy, v)},
		{"Runs", runs},
		{"App id", row.id},
	})
}

// renderCloseQuestion asks before the armed windows are closed (ADR-0348
// §SD4).
func (inst *App) renderCloseQuestion(v *runningView) {
	n := len(inst.closeArmed)
	in := decision.Input{Ids: inst.ids, ScopeKey: "close", Origin: decision.OriginConfirm,
		Title: closeCount(n) + "?", Subject: armedNames(v, inst.closeArmed),
		Follows: []string{"What a window keeps from one use to the next is saved. Work it has under way is ended."},
		Options: []decision.Option{
			{Key: "close", Label: closeCount(n), Role: decision.RoleAffirm, Destroys: true},
			{Key: "keep", Label: "Keep open", Role: decision.RoleDecline},
		}}
	if slices.Contains(inst.closeArmed, inst.selfKey) && inst.selfKey != 0 {
		in.Follows = append(in.Follows, "This window is among them and closes last.")
	}
	switch decision.Render(in).Chosen {
	case "close":
		if h := hostOf(); h != nil {
			inst.closeAll(h)
			inst.say("Closing " + countOf(n, "window", "windows"))
		}
	case "keep":
		inst.disarmCloseAll()
	}
}

// renderStopQuestion asks before the armed services are stopped, and names
// the windows that lose one.
func (inst *App) renderStopQuestion(v *runningView, cx *cellCtx) {
	sv := &inst.svc
	what := "Stop " + countOf(len(sv.stopArmed), "service", "services")
	follows := []string{"Its work is ended. A start, or a window that needs it, runs it again."}
	for i := range v.services {
		if s := &v.services[i]; slices.Contains(sv.stopArmed, s.id) {
			for _, w := range claimingWindows(v, s.claims) {
				follows = append(follows, w+" needs "+cx.nameOf(s.id)+" and goes on without it.")
			}
		}
	}
	switch decision.Render(decision.Input{Ids: inst.ids, ScopeKey: "stop", Origin: decision.OriginConfirm,
		Title: what + "?", Subject: armedServiceNames(sv.stopArmed, cx), Follows: follows,
		Options: []decision.Option{
			{Key: "stop", Label: what, Role: decision.RoleAffirm},
			{Key: "keep", Label: "Keep running", Role: decision.RoleDecline},
		}}).Chosen {
	case "stop":
		ids := sv.stopArmed
		inst.disarmStop()
		for _, id := range ids {
			inst.serviceGesture(opStopService, id)
		}
	case "keep":
		inst.disarmStop()
	}
}

// armStop asks for the confirmation of stopping ids; armCloseAll says what
// it holds and why.
func (inst *App) armStop(ids []string) {
	inst.disarmCloseAll()
	inst.svc.stopArmed, inst.svc.stopArmedFilter = slices.Clone(ids), inst.runFilter
}

// closeCount is the confirm button's label.
func closeCount(n int) string { return "Close " + countOf(n, "window", "windows") }

// armedNamesShown bounds the names a question lists.
const armedNamesShown = 3

// firstFew names the first few of names, and how many more there are.
func firstFew(names []string) string {
	if more := len(names) - armedNamesShown; more > 0 {
		return strings.Join(names[:armedNamesShown], ", ") + fmt.Sprintf(" and %d more", more)
	}
	return strings.Join(names, ", ")
}

// armedNames names the armed windows by title.
func armedNames(v *runningView, keys []uint64) string {
	titles := make([]string, 0, len(keys))
	for _, key := range keys {
		if i := slices.IndexFunc(v.rows, func(r runningRow) bool { return r.key == key }); i >= 0 {
			titles = append(titles, v.rows[i].title)
		}
	}
	return firstFew(titles)
}

func armedServiceNames(ids []string, cx *cellCtx) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, cx.nameOf(id))
	}
	return firstFew(names)
}

// pauseShown pauses or resumes every window the filter shows that it can.
func (inst *App) pauseShown(keys []uint64, paused bool) {
	inst.setPaused(hostOf(), keys, paused)
	verb := "Resumed "
	if paused {
		verb = "Paused "
	}
	inst.say(verb + countOf(len(keys), "window", "windows"))
}

var _ HostI = (*windowhost.Inst)(nil)
