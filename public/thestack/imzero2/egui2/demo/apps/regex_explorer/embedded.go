package regex_explorer

// Embedded entry point — hosts the regex explorer inside another widget's
// UI scope (typically an inspector window) without going through the
// runtimeapp registry. Mirrors [AppInstance.Frame]'s setup, plus an
// instance-unique [c.WidgetIdStack] salt pushed via [c.IdScope] so
// several embedded explorers can share a screen, and the same idempotent
// [App.RunTripwire] kick. ADR-0026 amendment 2026-05-12 already designed
// [App.RenderWindow]'s body so it works inside any caller-owned
// [c.Window] using only `*Inside` panel variants, so no panel-layout
// refactor is needed.
//
// One [EmbeddedApp] per host widget instance; reuse across frames so
// pattern / haystack / replacement state persists. The embedded app
// does not register itself with [runtimeapp.DefaultRegistry] — it
// lives entirely inside the host widget's lifetime.

import (
	"context"

	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// EmbeddedApp wraps a per-host *App and an instance-unique salt for
// rendering the regex explorer inside another widget's UI scope. The
// salt feeds [c.IdScope] before each [App.RenderWindow] call so the
// explorer's derived widget ids cannot collide with the host's other
// widgets or with another embedded regex_explorer in the same frame.
//
// Lifecycle:
//
//  1. host constructs once: e := [NewEmbedded](seed)
//  2. host optionally calls [EmbeddedApp.SetBus] with the BusI from its
//     MountContext to enable clickhouse-local queries (omit for
//     Go-side preview only — the matches are still marked, and what needs
//     ClickHouse says that this host has no runtime to reach it through)
//  3. host calls [EmbeddedApp.SetPattern] when the embedded pattern
//     should mirror a host source (e.g. on each false→true open of an
//     inspector toggle); subsequent edits inside the inspector stay
//     local to the EmbeddedApp until bidirectional inspector bridging
//     lands
//  4. host calls [EmbeddedApp.Render] each frame inside its parent UI
//     scope (e.g. inside a `c.Window` body)
type EmbeddedApp struct {
	state *App
	seed  uint64
}

// NewEmbedded constructs an EmbeddedApp with a fresh *App state and a
// caller-supplied salt. The state starts with a [runtimeapp.NoopBus];
// ClickHouse is not asked, and the commands that need a bus are greyed,
// until [EmbeddedApp.SetBus] is called. The Go-side highlight preview,
// compile-error labels and the syntax reference all work without a bus.
//
// seed must be stable across frames for a given host-widget instance —
// typically the host derives it from its own scoped widget id (e.g.
// `uint64(c.MakeAbsoluteIdStr(scope))`) so two embedded explorers on
// the same screen draw under independent id namespaces.
func NewEmbedded(seed uint64) (inst *EmbeddedApp) {
	inst = &EmbeddedApp{
		state: newApp(),
		seed:  seed,
	}
	inst.state.menusInBody = true
	// An embedded explorer has no mount of its own, so no lifetime: its
	// bus calls run under a root ctx and are bounded by the transport.
	inst.state.setBus(context.Background(), &runtimeapp.NoopBus{}) //boxer:lint disable=CS020 reason="documented root: an embedded explorer has no mount, so no lifetime to take a ctx from"
	return
}

// SetBus attaches the clickhouse-local-capable BusI to the embedded
// explorer. Typically the host's MountContext.Bus() — a per-app
// inprocbus client wired to the chlocalbroker service. Passing nil
// reverts to [runtimeapp.NoopBus] (CH-backed queries fail with a clear
// error; Go-side preview still works).
//
// Safe to call from the render thread at any time, including while
// queries are in flight: the swap goes through [App.setBus] under the
// state lock, and a query that has already started keeps the transport
// [App.busSnapshot] handed it. Hosts that re-push a bus every frame
// (regexsummary does) therefore cost one uncontended lock per frame and
// nothing else.
func (inst *EmbeddedApp) SetBus(bus runtimeapp.BusI) {
	if bus == nil {
		inst.state.swapBus(&runtimeapp.NoopBus{})
		return
	}
	inst.state.swapBus(bus)
}

// SetPattern seeds the embedded explorer's pattern field. The caller
// typically calls this once on each open of the inspector window
// (false→true toggle transition) so the inspector starts mirrored to
// the host's source pattern; subsequent edits inside the inspector are
// local to the EmbeddedApp and do not flow back. Bidirectional
// propagation is deferred until inspector bridging lands.
//
// Render-thread only: the pattern is render-thread state, like every
// other input on the [App].
func (inst *EmbeddedApp) SetPattern(p string) {
	inst.state.pattern = p
}

// Pattern is the pattern in the explorer now, with the person's edits.
// Render-thread only.
func (inst *EmbeddedApp) Pattern() string { return inst.state.pattern }

// Render renders the regex explorer body into the current UI scope.
// The caller must wrap this in a parent scope that owns layout (e.g.
// a `c.Window` body or a `c.Vertical` block) — per ADR-0026 the body
// uses only `*Inside` panel variants and does not own its own window
// chrome.
//
// Pushes the per-instance salt onto the state's [c.WidgetIdStack] via
// [c.IdScope] before calling [App.RenderWindow], so nested hosts (one
// EmbeddedApp inside another's inspector window) each draw under their
// own id namespace.
//
// Kicks off the SD1 engine-fidelity tripwire on the first call
// (once per process — see [App.RunTripwire]), so a mismatch is said in the
// status row here as in the standalone window.
func (inst *EmbeddedApp) Render() {
	inst.state.RunTripwire(inst.state.ioCtx)
	inst.state.ids.Reset()
	for range c.IdScope(inst.state.ids.PrepareSeq(inst.seed)) {
		inst.state.RenderWindow()
	}
}

// Close abandons in-flight queries. Hosts that know when their embedded
// explorer dies should call it.
//
// It does not retract what the explorer published: an embedded explorer
// has no bus client of its own — it publishes over its host's — so its
// datasets belong to the host's window and the runtime retracts them when
// that window closes (ADR-0240 §SD5). The publish carries the host app's
// capabilities: play grants it, and a host that does not has the refusal said
// beside the button.
//
// Safe to call more than once.
func (inst *EmbeddedApp) Close() {
	if inst.state == nil {
		return
	}
	inst.state.cancelQueries()
}
