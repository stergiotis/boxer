// Demo-registry enrollment for appstate (ADR-0057, keelson-app A8): one
// Demo draws the window over a seeded read of keelson('app_state') — a few
// entries of each kind across three apps, one app selected — set on the
// instance directly. No bus or poller runs under the tour, so the picture
// is the same on every machine.

package appstate

import (
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist/persiststore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "appstate-entries",
		Category: "Runtime",
		Title:    icons.PhBroom + " App state — what apps keep",
		Stage:    [2]float32{1100, 700},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindUX,
		Description: "The app-state manager over a seeded read: the apps with their entry counts and sizes, and what the selected " +
			"one keeps, entry by entry, with one entry selected to clear.",
		Init:           tourInit,
		RenderStateful: tourRenderStateful,
		SourceFunc:     (*App).render,
	})
}

const (
	tourPlay  = "github.com/example/apps/play"
	tourTally = "github.com/example/apps/tally"
	tourEdit  = "github.com/example/apps/mdedit"
)

// tourRows is the seeded read, in the table's order: app, kind, key.
func tourRows() (rows entryCols) {
	rows.Add(entryRow{Kind: persiststore.KindPersist, AppId: tourEdit, Key: "draft", EntityId: "state/mdedit/draft", PayloadBytes: 4_812,
		WrittenAt: "2026-09-22T09:41:07Z", RunId: "run-2b9d0e", InstanceKey: 2})
	rows.Add(entryRow{Kind: persiststore.KindColumnWidth, AppId: tourPlay, Key: "column//5f1c09ab77e2", EntityId: "cw/play/column//5f1c09ab77e2",
		Detail: "260 pt @ 12", WrittenAt: "2026-09-22T10:02:31Z", RunId: "run-8f3a1c", InstanceKey: 1})
	rows.Add(entryRow{Kind: persiststore.KindColumnWidth, AppId: tourPlay, Key: "instance/results/0d44e1f2c9a8", EntityId: "cw/play/instance/results/0d44e1f2c9a8",
		Detail: "150 pt @ 12", WrittenAt: "2026-09-22T10:02:31Z", RunId: "run-8f3a1c", InstanceKey: 3})
	rows.Add(entryRow{Kind: persiststore.KindPersist, AppId: tourPlay, Key: "session", EntityId: "state/play/session", PayloadBytes: 1_206,
		Detail: "", WrittenAt: "2026-09-22T10:05:12Z", RunId: "run-8f3a1c", InstanceKey: 3})
	rows.Add(entryRow{Kind: persiststore.KindPersist, AppId: tourPlay, Key: "tabs", EntityId: "state/play/tabs", PayloadBytes: 318,
		WrittenAt: "2026-09-22T10:05:12Z", RunId: "run-8f3a1c", InstanceKey: 3})
	rows.Add(entryRow{Kind: persiststore.KindWorkingset, AppId: tourPlay, Key: "default", EntityId: "ws/play/default", PayloadBytes: 2_044,
		Detail: "playLaunch · closed by the person", WrittenAt: "2026-09-21T18:30:00Z", RunId: "run-77c0aa", InstanceKey: 1})
	rows.Add(entryRow{Kind: persiststore.KindWorkingset, AppId: tourTally, Key: "default", EntityId: "ws/tally/default", PayloadBytes: 9_731,
		Detail: "tallyLaunch · closed by the person", WrittenAt: "2026-09-21T18:31:40Z", RunId: "run-77c0aa", InstanceKey: 1})
	return
}

// tourNow is the time the tour's window reckons from.
func tourNow() time.Time { return time.Date(2026, 9, 22, 10, 20, 0, 0, time.UTC) }

// tourInit builds a window bound to the tour's id stack with the seeded
// read landed, an app and one of its entries selected.
func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := newApp()
	inst.ids = ids
	inst.clock = tourNow
	inst.opened, inst.selected, inst.picked = true, tourPlay, "state/play/tabs"
	inst.mu.Lock()
	inst.snap = snapshot{rows: tourRows(), reads: true, refreshed: tourNow().Add(-2 * time.Second), lastNote: "Cleared the value scratch of play"}
	inst.mu.Unlock()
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
