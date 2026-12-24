// Demo-registry enrollment (ADR-0057, keelson-app A8): the Running tab in a
// seeded state, without window chrome, so the screenshot driver and the
// design-system review tier see it. The seed is a read the poller would have
// landed; no bus, no host and no poller run under the tour, so the verbs are
// greyed with that reason.

package appcenter

import (
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "appcenter-running",
		Category: "Runtime",
		Title:    icons.PhSquaresFour + " App center — running",
		Stage:    [2]float32{1200, 800},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindUX,
		Description: "The app center's Running tab over a seeded read: the open windows, slowest first, with a slow one selected and what can " +
			"be done to it beside the list, and the services with why each runs beneath it.",
		Init:           tourInit,
		RenderStateful: tourRenderStateful,
		SourceFunc:     (*App).render,
	})
}

// tourInit builds a window bound to the tour's id stack over the seed.
// Times are set back from now, so their distance reads the same on every
// run.
func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := newApp()
	inst.ids = ids
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	v := runningView{
		loopP50Us: 16_670,
		rows: []runningRow{
			{key: 4, appId: "x/apps/graph", display: "Graph explorer", title: "Dependencies", sampled: true, p50Us: 6_100, p95Us: 11_400, messages: 2_140,
				tasks: 2, oldestTitle: "lay out 4,100 nodes", oldestCreateAt: ago(75 * time.Second),
				taskTitles: []string{"lay out 4,100 nodes", "load the edges"}, taskSince: []string{ago(75 * time.Second), ago(12 * time.Second)}},
			{key: 1, appId: "x/apps/play", display: "SQL playground", title: "SQL Playground", sampled: true, p50Us: 910, p95Us: 1_800, messages: 412},
			{key: 2, appId: "x/apps/notes", display: "Notes", title: "Meeting notes", sampled: true, p50Us: 320, p95Us: 540, messages: 120, pausedSince: ago(9 * time.Minute)},
		},
		services: []serviceRow{
			{id: "x/apps/tick", state: svcRunning, pausable: true, claims: []string{"window:4"}, startedBy: "window:4", startedAt: ago(3 * time.Hour), runs: 1},
			{id: "x/apps/mail", state: svcFailed, lastError: "connect: connection refused", stoppedAt: ago(20 * time.Minute), runs: 2, startedBy: claimBoot},
		},
	}
	at := time.Now()
	inst.snap.reads = true
	inst.snap.running = running{view: v, read: at}
	inst.snap.running.windows.state, inst.snap.running.services.state, inst.snap.running.tasks.state = lensStateOk, lensStateOk, lensStateOk
	inst.snap.global.read = at
	inst.snap.global.apps.state = lensStateOk
	inst.snap.global.apps.cols = appCols{
		Id: []string{"x/apps/tick", "x/apps/mail"}, Display: []string{"Tick service", "Mail fetcher"}, Summary: []string{"", ""}, Icon: []string{"", ""},
		Kind: []string{"app", "app"}, Surface: []string{surfaceHeadless, surfaceHeadless}, Caps: [][]string{nil, nil}, LaunchKind: []string{"", ""}}
	inst.selectWindow(&inst.snap.running.view.rows[0])
	state = inst
	return
}

func tourRenderStateful(ids *c.WidgetIdStack, state any) {
	inst, ok := state.(*App)
	if !ok || inst == nil {
		return
	}
	inst.ids = ids
	inst.render()
}
