package hostchrome

import (
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/ph"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// AdaptToRenderer wraps an AppI as a func() error usable by the host's
// existing renderer slice. Mount runs lazily on the first call. Per ADR-0026
// Amendment 2026-05-12, for `SurfaceWindowed` apps the runtime — not the
// app — creates the window: `a.Frame` is invoked inside a `c.Window` scope
// built from `Manifest.WindowTitle()` and `SurfaceHints.PreferredWidth/Height`.
// `SurfaceHeadless` apps still call `Frame` raw. Mount and Frame run inside
// c.RunIsolated (ADR-0448) so a panic rolls back staged wire state and
// switches the surface to a fault card instead of terminating the host.
func AdaptToRenderer(a app.AppI) (r func() error) {
	m := a.Manifest()
	appLog := app.AppLogger(log.Logger, m.Id)
	mountCtx := app.NewStaticMountContext(m.Id, appLog, nil, nil, nil)
	hostIds := c.NewWidgetIdStack()
	mountCtx.SetIds(hostIds)
	frameCtx := app.NewStaticFrameContext(mountCtx)
	var mounted bool
	var mountErr error
	var fault *c.IsolateResult

	renderFault := func(ids *c.WidgetIdStack) {
		for rt := range c.RichTextLabel(icons.IconWarning + " Window crashed") {
			rt.Heading()
		}
		if fault.Summary != "" {
			c.Label(fault.Summary).Selectable(true).Send()
		}
		for rt := range c.RichTextLabel("The app panicked while drawing and was isolated so the host can continue.") {
			rt.Weak()
		}
		if fault.Stack != "" {
			for range c.CollapsingHeader(ids.PrepareStr("hostchrome-fault-stack-"+string(m.Id)),
				c.WidgetText().Text("Stack trace").Keep()).DefaultOpen(false).KeepIter() {
				for range c.ScrollArea().Vscroll(true).Hscroll(true).MaxHeight(260).KeepIter() {
					c.Label(fault.Stack).Selectable(true).Send()
				}
			}
		}
	}

	runBody := func() (err error) {
		if fault != nil {
			renderFault(hostIds)
			return
		}
		if !mounted && mountErr == nil {
			var mErr error
			iso := c.RunIsolated(func() {
				mErr = a.Mount(mountCtx)
			}, hostIds)
			if iso.Panicked {
				appLog.Error().Err(iso.Err).Msg("hostchrome: Mount panicked; rolled back as a failed mount")
				mErr = iso.Err
			}
			if mErr != nil {
				mountErr = eh.Errorf("app mount: %w", mErr)
			} else {
				mounted = true
			}
		}
		if mountErr != nil {
			if m.Surface == app.SurfaceWindowed {
				c.Label("hostchrome: " + mountErr.Error()).Send()
				return nil
			}
			return mountErr
		}
		var fErr error
		iso := c.RunIsolated(func() {
			app.RenderMenuBar(a, frameCtx)
			fErr = a.Frame(frameCtx)
		}, hostIds)
		if iso.Panicked {
			fault = &iso
			appLog.Error().Err(iso.Err).Msg("hostchrome: Frame panicked; surface isolated")
			if p, ok := a.(app.PausableAppI); ok {
				if pErr := ph.Guard(func() error { p.SetPaused(true); return nil }); pErr != nil {
					appLog.Warn().Err(pErr).Msg("hostchrome: SetPaused(true) panicked after Frame fault")
				}
			}
			renderFault(hostIds)
			return nil
		}
		return fErr
	}

	r = func() (err error) {
		hostIds.Reset()
		if m.Surface != app.SurfaceWindowed {
			return runBody()
		}
		w, h := WindowDefaultSize(m.SurfaceHints)
		windowId := "app:" + string(m.Id)
		for range c.Window(hostIds.PrepareStr(windowId),
			c.WidgetText().Text(m.WindowTitle()).Keep()).
			Resizable(true).
			TitleBar(true).
			DefaultOpen(true).
			DefaultSize(w, h).
			KeepIter() {
			err = runBody()
		}
		return
	}
	return
}

// WindowDefaultSize returns the initial Window size for a windowed app.
// Honours SurfaceHints when set, falls back to a generic large-enough
// pair that fits most laptop screens without taking the whole viewport.
func WindowDefaultSize(h app.SurfaceHints) (w, height float32) {
	w = float32(h.PreferredWidth)
	if w == 0 {
		w = 960
	}
	height = float32(h.PreferredHeight)
	if height == 0 {
		height = 720
	}
	return
}
