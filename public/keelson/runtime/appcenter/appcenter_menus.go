package appcenter

import (
	"slices"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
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

// menuItem draws one command of a menu, greyed with its reason in the hover
// where why says it does not apply.
func (inst *App) menuItem(key, label, tip, why string, on bool) (chosen bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Selected(on).HoverText(tip).SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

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
			if inst.menuItem("running", "Running", "Every open window, service and task", "", inst.view == viewRunning) {
				inst.setViewGesture(viewRunning)
			}
			if inst.menuItem("apps", "Apps", "The apps, and a page for each", "", inst.view == viewApps) {
				inst.setViewGesture(viewApps)
			}
			if inst.menuItem("together", "Used together", "Which apps a person or an agent used in one session", "", inst.view == viewTogether) {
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
			if inst.menuItem("clear", "Clear filter", "Shows everything the tab lists", why, false) {
				inst.clearFilter()
			}
			if inst.menuItem("refresh", "Refresh", "Reads everything again now; what is shown is read every few seconds anyway", "", false) {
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
		if inst.menuItem("pause", "Resume window", tipResume, reason(whyPause), false) {
			inst.pauseSelected(win, false)
		}
	} else if inst.menuItem("pause", "Pause window", tipPause, reason(whyPause), false) {
		inst.pauseSelected(win, true)
	}
	if inst.menuItem("close", "Close window…", tipClose, reason(whyClose), false) {
		inst.armCloseAll([]uint64{win.key})
	}
	c.Separator().Send()
	svc, why := inst.serviceVerbsFor(v)
	if inst.menuItem("start", "Start service", tipStart, reason(why.start), false) {
		inst.serviceGesture(opStartService, svc.id)
	}
	if inst.menuItem("svc-pause", "Pause service", tipPauseService, reason(why.pause), false) {
		inst.serviceGesture(opPauseService, svc.id)
	}
	if inst.menuItem("svc-resume", "Resume service", tipResumeSvc, reason(why.resume), false) {
		inst.serviceGesture(opResumeService, svc.id)
	}
	if inst.menuItem("stop", "Stop service…", tipStop, reason(why.stop), false) {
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
	if inst.menuItem("pause-all", "Pause "+shownCount(len(pause), "window", "windows"), "Every window the filter shows but this one", windows(len(pause)), false) {
		inst.pauseShown(pause, true)
	}
	if inst.menuItem("resume-all", "Resume "+shownCount(len(resume), "window", "windows"), "Every paused window the filter shows", windows(len(resume)), false) {
		inst.pauseShown(resume, false)
	}
	if inst.menuItem("close-all", "Close "+shownCount(len(closing), "window", "windows")+"…", "Every window the filter shows, after asking; this one closes last", windows(len(closing)), false) {
		inst.armCloseAll(closing)
	}
	each := func(op string, ids []string) {
		for _, id := range slices.Clone(ids) {
			inst.serviceGesture(op, id)
		}
	}
	if inst.menuItem("start-all", "Start "+shownCount(len(start), "service", "services"), "Every service the filter shows that does not run", services(len(start)), false) {
		each(opStartService, start)
	}
	if inst.menuItem("svc-pause-all", "Pause "+shownCount(len(svcPause), "service", "services"), "Every running service the filter shows that can be paused", services(len(svcPause)), false) {
		each(opPauseService, svcPause)
	}
	if inst.menuItem("svc-resume-all", "Resume "+shownCount(len(svcResume), "service", "services"), "Every paused service the filter shows", services(len(svcResume)), false) {
		each(opResumeService, svcResume)
	}
	if inst.menuItem("stop-all", "Stop "+shownCount(len(stop), "service", "services")+"…", "Every service with a run that the filter shows, after asking", services(len(stop)), false) {
		inst.armStop(stop)
	}

	c.Separator().Send()
	if inst.menuItem("cpu", "Measure CPU", tipMeasure, reason(inst.whyNoMeasure()), false) {
		inst.measureCpuGesture()
	}
	if inst.menuItem("cpu-profile", "Open CPU profile in play", tipProfile, reason(inst.whyNoProfile()), false) {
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
	if inst.menuItem("open", "Open app", tipOpenApp, reason(inst.whyNoOpen(apps, i)), false) {
		inst.openApp(inst.selected)
	}
	inst.appNames(snap)
	if inst.menuItem("keeper", "Manage in App state", tipAppState, reason(inst.whyNoKeeperNow()), false) {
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
				if inst.menuItem("play-"+key, sectionTitles[key], tipOpenPlay, reason(why), false) {
					inst.openInPlay(sectionTitles[key], sql, playTab(key))
				}
			}
		}
	}
}
