// Demo-registry enrollment for the log viewer (ADR-0057, keelson-app A8): one
// Demo draws the window over a seeded read, a failed request among ordinary
// lines, with the line that explains it selected. No store is read under the
// tour, so the picture is the same on every machine.

package logviewer

import (
	"context"
	"slices"
	"time"

	"github.com/rs/zerolog"

	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "logviewer-lines",
		Category: "Runtime",
		Title:    icons.PhScroll + " Log viewer — a failed request",
		Stage:    [2]float32{1100, 700},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindUX,
		Description: "The log viewer over a seeded read: the lines of one run, oldest first, with warnings and errors coloured, " +
			"and the line that explains a failed request open under them with its error and its fields.",
		Init:           tourInit,
		RenderStateful: tourRenderStateful,
		SourceFunc:     (*LogViewerApp).render,
	})
}

// tourLines is the seeded read, oldest first. The day is a past one, so the
// table shows dates whenever the picture is taken.
func tourLines() (lines []Entry) {
	const (
		center = "github.com/example/runtime/appcenter"
		play   = "github.com/example/apps/play"
		tally  = "github.com/example/apps/tally"
	)
	at := time.Date(2026, 9, 22, 10, 2, 31, 0, time.Local)
	add := func(after time.Duration, level, app, caller, message, err string, instance uint64, fields ...factsstore.LogField) {
		at = at.Add(after)
		lines = append(lines, Entry{RunId: "run-8f3a1c", Id: uint64(len(lines) + 1), Row: factsstore.LogRow{
			Ts: at, Level: level, AppId: runtimeapp.AppIdT(app), Caller: "/src/" + caller, Message: message, Error: err, InstanceKey: instance, Fields: fields}})
	}
	text := func(name, v string) factsstore.LogField {
		return factsstore.LogField{Name: name, Kind: factsstore.LogFieldKindString, Str: v}
	}
	count := func(name string, v uint64) factsstore.LogField {
		return factsstore.LogField{Name: name, Kind: factsstore.LogFieldKindUint, Uint: v}
	}
	add(0, "info", center, "appcenter/open.go:88", "window opened", "", 1, text("app", play))
	add(412*time.Millisecond, "info", play, "play/query.go:214", "query finished", "", 3, count("rows", 1204), count("elapsed_ms", 38))
	add(2*time.Second, "debug", play, "play/panes.go:61", "table pane laid out", "", 3)
	add(1300*time.Millisecond, "info", tally, "tally/scan.go:140", "snapshot started", "", 5, text("root", "/srv/data"))
	add(5*time.Second, "warn", tally, "tally/scan.go:171", "slow directory", "", 5, text("path", "/srv/data/raw"), count("elapsed_ms", 4210))
	add(700*time.Millisecond, "info", play, "play/query.go:198", "query started", "", 3)
	add(3*time.Second, "error", play, "play/query.go:231", "query failed", "read rows: connection reset by peer", 3,
		text("server", "db-1:8123"), count("rows", 65536), count("attempt", 1))
	add(90*time.Millisecond, "warn", play, "play/query.go:240", "query is tried again", "", 3, count("attempt", 2))
	add(1100*time.Millisecond, "info", play, "play/query.go:214", "query finished", "", 3, count("rows", 91877), count("elapsed_ms", 1080))
	add(4*time.Second, "info", tally, "tally/scan.go:205", "snapshot written", "", 5, count("files", 48120))
	return
}

// tourInit builds a window with the seeded read landed and the failure open.
func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := newInstance(manifest)
	inst.ids = ids
	inst.fixed = &Source{Read: func(context.Context, Query) (rows []Entry, err error) { return }, Run: func() string { return "run-8f3a1c" }}
	lines := tourLines()
	slices.Reverse(lines)
	inst.cache.rows, inst.cache.filled, inst.cache.scope, inst.cache.gen = lines, true, noFilter, 1
	failed := slices.IndexFunc(lines, func(e Entry) bool { return e.Row.Level == zerolog.LevelErrorValue })
	inst.applySelection(lines[failed], true)
	state = inst
	return
}

// tourRenderStateful draws the seeded window. The read time is set to now on
// every frame, so the status row reads the same whenever the frame is captured.
func tourRenderStateful(ids *c.WidgetIdStack, state any) {
	inst, ok := state.(*LogViewerApp)
	if !ok || inst == nil {
		return
	}
	inst.ids = ids
	inst.cache.refreshedAt = time.Now()
	inst.render()
}
