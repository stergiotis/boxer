package windowhost

import (
	"context"
	"runtime/pprof"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/ph"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// Mid-Frame panic isolation (ADR-0448, superseding ADR-0386 §SD2). Each
// window's Mount, operations stage, app menu bar, and Frame run inside
// c.RunIsolated so a panic rolls back every staged wire message, leaked
// deferred-block capture, StateManager databinding, seenIds entry, and
// WidgetIdStack push. The panicking window transitions into a faulted state,
// draws a host-owned fault card in the same frame, refuses operations
// commands, skips workingset persistence on close, and keeps its AppI mounted
// until the user reloads or closes it — leaving sibling windows and the host
// chrome intact.

// faultedReason is what a command to a faulted window is refused with.
const faultedReason = "this window panicked while drawing; reload or close it before sending commands"

// windowFault records the panic that isolated an AppI instance's window(s).
type windowFault struct {
	at      time.Time
	summary string
	stack   string
	err     error
}

// isFaulted reports whether w's underlying AppI instance has faulted.
// Safe to call on the render goroutine or while holding inst.mu.
func (w *window) isFaulted() bool {
	return w.mount != nil && w.mount.fault != nil
}

// FaultedSince reports when key's window faulted, or zero while it has not.
func (inst *Inst) FaultedSince(key WindowKeyT) (since time.Time) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, w := range inst.windows {
		if w.key == key {
			if w.mount != nil && w.mount.fault != nil {
				return w.mount.fault.at
			}
			return
		}
	}
	return
}

// recordFault transitions w's AppI instance into the faulted state after a
// recovered mid-Frame panic, refuses operations commands across every window
// sharing that instance, pauses background work when the app implements
// app.PausableAppI, and logs the full stack trace. Render goroutine only.
func (inst *Inst) recordFault(w *window, res c.IsolateResult, now time.Time) {
	f := &windowFault{
		at:      now,
		summary: res.Summary,
		stack:   res.Stack,
		err:     res.Err,
	}
	var siblings []*window
	inst.mu.Lock()
	if w.mount != nil {
		w.mount.fault = f
	}
	for _, cand := range inst.windows {
		if cand.mount == w.mount && !cand.closeReq {
			cand.faultH = cand.geom.Rect.H()
			cand.faultMinH = max(0, cand.faultH-pausedChromeGuess)
			siblings = append(siblings, cand)
		}
	}
	tell, _ := inst.instancePausedLocked(w)
	inst.mu.Unlock()

	for _, sw := range siblings {
		if eng := sw.ops.Load(); eng != nil {
			eng.SetPaused(faultedReason)
		}
		inst.frameTimes.resetSlow(sw.key)
	}
	if p, ok := w.appInst.(app.PausableAppI); ok && tell {
		w.setLabels()
		pErr := ph.Guard(func() error {
			p.SetPaused(true)
			return nil
		})
		pprof.SetGoroutineLabels(context.Background())
		if pErr != nil {
			inst.logger.Warn().Err(pErr).
				Str("id", string(w.manifest.Id)).
				Uint64("windowKey", uint64(w.key)).
				Msg("windowhost: SetPaused(true) panicked after Frame fault")
		}
	}
	logPanickedWindow(w, inst.logger, res.Err, "windowhost: Frame panicked; window isolated")
}

// ReloadFaulted opens a fresh window for the faulted window key (when the app
// is factory-registered), preserves its floating placement when available, and
// queues the faulted window for close with stop reason "frame-panic-reload".
// Returns an error if key is not an open faulted window, if the app is a
// singleton (whose constructor would return the same mutated struct), or if
// opening the replacement fails.
func (inst *Inst) ReloadFaulted(key WindowKeyT) (newKey WindowKeyT, err error) {
	inst.mu.Lock()
	w := inst.openWindowLocked(key)
	if w == nil {
		inst.mu.Unlock()
		err = eb.Build().Uint64("key", uint64(key)).Errorf("windowhost: no open window with this key")
		return
	}
	if !w.isFaulted() {
		inst.mu.Unlock()
		err = eb.Build().Uint64("key", uint64(key)).Errorf("windowhost: window is not faulted")
		return
	}
	appId := w.manifest.Id
	rect := w.geom.Rect
	hadGeom := w.geom.Shown && rect.W() > 0 && rect.H() > 0
	tiled := inst.layout.Tiled()
	skipRestore := w.mountCtx.LaunchReason() == app.LaunchReasonRestore
	inst.mu.Unlock()

	if singleton, ok := inst.registry.Singleton(appId); !ok {
		err = eb.Build().Str("id", string(appId)).Errorf("windowhost: app is not registered; cannot reload")
		return
	} else if singleton {
		err = eb.Build().Str("id", string(appId)).Errorf("windowhost: cannot reload singleton-registered app; close the window instead")
		return
	}

	newKey, err = inst.openByOptions(inst.defaultOpener(), appId, "", nil, skipRestore)
	if err != nil {
		return
	}
	if hadGeom && !tiled {
		inst.mu.Lock()
		if inst.pendingPlaces == nil {
			inst.pendingPlaces = make(map[WindowKeyT]Rect, 1)
		}
		inst.pendingPlaces[newKey] = rect
		inst.mu.Unlock()
	}
	inst.Close(key, "frame-panic-reload")
	return
}

// renderFaulted draws the host-owned body of a window isolated after a
// mid-Frame panic: the panic summary, Reload (for factory-registered apps) and
// Close actions, and a collapsible selectable stack trace.
func (inst *Inst) renderFaulted(w *window, ids *c.WidgetIdStack) {
	f := w.mount.fault
	if f == nil {
		return
	}
	if h := w.geom.Rect.H(); w.geom.Shown && h > 0 && h < w.faultH {
		w.faultMinH += w.faultH - h
	}
	c.UiSetMinHeight(w.faultMinH)
	c.AddSpace(styletokens.PaddingOuter(inst.density))
	for rt := range c.RichTextLabel(icons.IconWarning + " Window crashed") {
		rt.Heading()
	}
	c.AddSpace(styletokens.GapInline(inst.density))
	if f.summary != "" {
		c.Label(f.summary).Selectable(true).Send()
		c.AddSpace(styletokens.GapInline(inst.density))
	}
	for rt := range c.RichTextLabel("The app panicked while drawing and was isolated so other windows can continue. Its state stays mounted until you reload or close it; its workingset will not be saved on close.") {
		rt.Weak()
	}
	c.AddSpace(styletokens.GapInline(inst.density))
	keyStr := strconv.FormatUint(uint64(w.key), 10)
	for range c.Horizontal().KeepIter() {
		if singleton, ok := inst.registry.Singleton(w.manifest.Id); ok && !singleton {
			if c.Button(ids.PrepareStr("windowhost-fault-reload-"+keyStr),
				c.Atoms().Text(icons.PhArrowClockwise+" Reload").Keep()).SendResp().HasPrimaryClicked() {
				if _, rErr := inst.ReloadFaulted(w.key); rErr != nil {
					w.faultReloadErr = rErr.Error()
					inst.logger.Warn().Err(rErr).
						Str("id", string(w.manifest.Id)).
						Uint64("windowKey", uint64(w.key)).
						Msg("windowhost: reload after fault failed")
				}
			}
		}
		if c.Button(ids.PrepareStr("windowhost-fault-close-"+keyStr),
			c.Atoms().Text(icons.IconClose+" Close").Keep()).SendResp().HasPrimaryClicked() {
			inst.Close(w.key, "frame-panic")
		}
	}
	if w.faultReloadErr != "" {
		c.AddSpace(styletokens.GapInline(inst.density))
		c.Label("Reload failed: " + w.faultReloadErr).Send()
	}
	if f.stack != "" {
		c.AddSpace(styletokens.GapInline(inst.density))
		for range c.CollapsingHeader(ids.PrepareStr("windowhost-fault-stack-"+keyStr),
			c.WidgetText().Text("Stack trace").Keep()).DefaultOpen(false).KeepIter() {
			for range c.ScrollArea().Vscroll(true).Hscroll(true).MaxHeight(260).KeepIter() {
				c.Label(f.stack).Selectable(true).Send()
			}
		}
	}
}
