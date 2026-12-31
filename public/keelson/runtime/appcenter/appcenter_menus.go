package appcenter

import (
	"slices"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuRunning = c.Atoms().Text("Running").Keep()
	atomsMenuApp     = c.Atoms().Text("App").Keep()
	atomsMenuView    = c.Atoms().Text("View").Keep()
	atomsMenuPlay    = c.Atoms().Text("Open in play").Keep()
)

const (
	whyNotRunningTab = "The Running tab is not shown; what runs is read only while it is."
	whyNoneShown     = "The filter shows none it applies to."
)

// RenderMenus is the window's menus, in the menu bar the host draws: what
// can be done to what runs — the selected row, then every one the filter
// shows — what can be done with the app whose page is open, and what the
// window shows.
func (inst *App) RenderMenus(ctx app.FrameContextI) {
	inst.frameCtx = ctx
	snap := inst.snapshot()
	for range c.MenuButton(atomsMenuRunning).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-running")) {
			inst.renderRunningMenu(&snap)
		}
	}
	for range c.MenuButton(atomsMenuApp).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-app")) {
			inst.renderAppMenu(&snap)
		}
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			view := inst.view
			if selector.RadioValue(inst.ids.PrepareStr("running"), &view, viewRunning).Text("Running").Tooltip("Every open window, service and task").SendResp() {
				inst.setViewGesture(viewRunning)
			}
			if selector.RadioValue(inst.ids.PrepareStr("apps"), &view, viewApps).Text("Apps").Tooltip("The apps, and a page for each").SendResp() {
				inst.setViewGesture(viewApps)
			}
			if selector.RadioValue(inst.ids.PrepareStr("together"), &view, viewTogether).Text("Used together").
				Tooltip("Which apps a person or an agent used in one session").SendResp() {
				inst.setViewGesture(viewTogether)
			}
			c.Separator().Send()
			why := ""
			if inst.view == viewRunning && inst.runFilter == "" || inst.view == viewApps && inst.filter == "" {
				why = "There is no filter."
			}
			if inst.view == viewTogether {
				why = "This tab has no filter."
			}
			if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear filter").Tip("Shows everything the tab lists").Why(why).SendResp() {
				inst.clearFilter()
			}
			if cmdwidget.Item(inst.ids.PrepareStr("refresh"), "Refresh").
				Tip("Reads everything again now; what is shown is read every few seconds anyway").SendResp() {
				inst.refreshAll()
			}
		}
	}
}

func (inst *App) renderRunningMenu(snap *snapshot) {
	v := &snap.running.view
	g := &inst.running
	shown := inst.view == viewRunning
	reason := func(why string) string {
		if !shown {
			return whyNotRunningTab
		}
		return why
	}
	if shown {
		inst.prepareRunning(snap)
	}

	// The selected row.
	win, whyPause := inst.whyNoWindowVerb(v, true)
	_, whyClose := inst.whyNoWindowVerb(v, false)
	if win != nil && inst.rowPaused(win) {
		if cmdwidget.Item(inst.ids.PrepareStr("pause"), "Resume window").Tip(tipResume).Why(reason(whyPause)).SendResp() {
			inst.pauseSelected(win, false)
		}
	} else if cmdwidget.Item(inst.ids.PrepareStr("pause"), "Pause window").Tip(tipPause).Why(reason(whyPause)).SendResp() {
		inst.pauseSelected(win, true)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("close"), "Close window…").Tip(tipClose).Why(reason(whyClose)).SendResp() {
		inst.armCloseAll([]uint64{win.key})
	}
	c.Separator().Send()
	svc, why := inst.serviceVerbsFor(v)
	if cmdwidget.Item(inst.ids.PrepareStr("start"), "Start service").Tip(tipStart).Why(reason(why.start)).SendResp() {
		inst.serviceGesture(opStartService, svc.id)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("svc-pause"), "Pause service").Tip(tipPauseService).Why(reason(why.pause)).SendResp() {
		inst.serviceGesture(opPauseService, svc.id)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("svc-resume"), "Resume service").Tip(tipResumeSvc).Why(reason(why.resume)).SendResp() {
		inst.serviceGesture(opResumeService, svc.id)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("stop"), "Stop service…").Tip(tipStop).Why(reason(why.stop)).SendResp() {
		inst.armStop([]string{svc.id})
	}

	// Every row the filter shows.
	c.Separator().Send()
	var pause, resume, closing []uint64
	var start, stop, svcPause, svcResume []string
	if shown {
		pause, resume = inst.pausable(v, g.windowsShown)
		closing = inst.closable(v, g.windowsShown)
		start, stop, svcPause, svcResume = inst.serviceTargets(v, g.servicesShown)
	}
	forAll := func(n int, host bool, noHost string) string {
		switch {
		case !shown:
			return whyNotRunningTab
		case !host:
			return noHost
		case n == 0:
			return whyNoneShown
		}
		return ""
	}
	windows := func(n int) string { return forAll(n, hostOf() != nil, whyNoHost) }
	services := func(n int) string { return forAll(n, servicesOf() != nil, whyNoServiceHost) }
	if cmdwidget.Item(inst.ids.PrepareStr("pause-all"), "Pause "+shownCount(len(pause), "window", "windows")).
		Tip("Every window the filter shows but this one").Why(windows(len(pause))).SendResp() {
		inst.pauseShown(pause, true)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("resume-all"), "Resume "+shownCount(len(resume), "window", "windows")).
		Tip("Every paused window the filter shows").Why(windows(len(resume))).SendResp() {
		inst.pauseShown(resume, false)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("close-all"), "Close "+shownCount(len(closing), "window", "windows")+"…").
		Tip("Every window the filter shows, after asking; this one closes last").Why(windows(len(closing))).SendResp() {
		inst.armCloseAll(closing)
	}
	each := func(op string, ids []string) {
		for _, id := range slices.Clone(ids) {
			inst.serviceGesture(op, id)
		}
	}
	if cmdwidget.Item(inst.ids.PrepareStr("start-all"), "Start "+shownCount(len(start), "service", "services")).
		Tip("Every service the filter shows that does not run").Why(services(len(start))).SendResp() {
		each(opStartService, start)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("svc-pause-all"), "Pause "+shownCount(len(svcPause), "service", "services")).
		Tip("Every running service the filter shows that can be paused").Why(services(len(svcPause))).SendResp() {
		each(opPauseService, svcPause)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("svc-resume-all"), "Resume "+shownCount(len(svcResume), "service", "services")).
		Tip("Every paused service the filter shows").Why(services(len(svcResume))).SendResp() {
		each(opResumeService, svcResume)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("stop-all"), "Stop "+shownCount(len(stop), "service", "services")+"…").
		Tip("Every service with a run that the filter shows, after asking").Why(services(len(stop))).SendResp() {
		inst.armStop(stop)
	}

	c.Separator().Send()
	if cmdwidget.Item(inst.ids.PrepareStr("cpu"), "Measure CPU").Tip(tipMeasure).Why(reason(inst.whyNoMeasure())).SendResp() {
		inst.measureCpuGesture()
	}
	if cmdwidget.Item(inst.ids.PrepareStr("cpu-profile"), "Open CPU profile in play").Tip(tipProfile).Why(reason(inst.whyNoProfile())).SendResp() {
		inst.openProfile(v)
	}
}

// shownCount names the rows a command for all of them acts on.
func shownCount(n int, one, many string) string {
	if n == 0 {
		return "all " + many + " shown"
	}
	return countOf(n, one, many) + " shown"
}

func (inst *App) renderAppMenu(snap *snapshot) {
	apps := &snap.global.apps.cols
	i := appIndex(apps, inst.selected)
	page := inst.view == viewApps && inst.selected != ""
	reason := func(why string) string {
		if !page {
			return whyNoPage
		}
		return why
	}
	if cmdwidget.Item(inst.ids.PrepareStr("open"), "Open app").Tip(tipOpenApp).Why(reason(inst.whyNoOpen(apps, i))).SendResp() {
		inst.openApp(inst.selected)
	}
	inst.appNames(snap)
	if cmdwidget.Item(inst.ids.PrepareStr("keeper"), "Manage in App state").Tip(tipAppState).Why(reason(inst.whyNoKeeperNow())).SendResp() {
		inst.openApp(appStateManagerId)
	}
	for range c.MenuButton(atomsMenuPlay).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-play")) {
			adrDir := inst.adrDir(&snap.global, inst.selected)
			play := hasPlayground(apps)
			for _, key := range playSections {
				sql, ok := playQuery(key, inst.selected, adrDir)
				why := playReason(play)
				if why == "" && !ok {
					why = "Its source is not in the checkout this process was started in."
				}
				if cmdwidget.Item(inst.ids.PrepareStr("play-"+key), sectionTitles[key]).Tip(tipOpenPlay).Why(reason(why)).SendResp() {
					inst.openInPlay(sectionTitles[key], sql, playTab(key))
				}
			}
		}
	}
}
