package browserhost

import (
	"errors"
	"sync"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/ph"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// ErrNoSuchApp is Mount's answer for an id no linked package registered.
var ErrNoSuchApp = errors.New("browserhost: no app registered under that id (is its package linked in?)")

// instanceSalt scopes the app's widget ids as the window host's per-window
// salt does; one instance, one salt.
const instanceSalt = "browserhost"

// Mounted is one registered app running in the tab: mounted once, framed
// per tick, unmounted on close.
type Mounted struct {
	appId       app.AppIdT
	logger      zerolog.Logger
	inst        app.AppI
	mount       *app.StaticMountContext
	frame       *app.StaticFrameContext
	busClient   *inprocbus.Client
	stop        chan struct{}
	fault       *c.IsolateResult
	unmountOnce sync.Once
	unmountErr  error
}

// Mount looks id up in the default registry, mints an in-process bus client
// with the app's declared caps, and mounts the app over a static mount
// context on ids. Nothing else of the host runtime is booted: an app that
// needs a bus peer beyond itself (persist, fsbroker, adhocdata, ...) gets the
// bus's timeout on those requests.
func Mount(id app.AppIdT, ids *c.WidgetIdStack, logger zerolog.Logger) (m *Mounted, err error) {
	return MountOn(inprocbus.NewInst(zerolog.Nop()), id, ids, logger)
}

// MountOn is Mount on a bus the caller made, which is how a host puts a
// service of its own beside the app before the app mounts.
func MountOn(bus *inprocbus.Inst, id app.AppIdT, ids *c.WidgetIdStack, logger zerolog.Logger) (m *Mounted, err error) {
	manifest, ok := app.DefaultRegistry.LookupManifest(id)
	if !ok {
		return nil, ErrNoSuchApp
	}
	inst, err := app.DefaultRegistry.Open(id)
	if err != nil {
		return nil, eb.Build().Str("app", string(id)).Errorf("browserhost: open: %w", err)
	}
	stop := make(chan struct{})
	busClient := bus.NewClient(manifest.Id, manifest.Caps)
	appLog := logger.With().Str("app", string(manifest.Id)).Logger()
	mc := app.NewStaticMountContext(manifest.Id, appLog, nil, busClient, stop)
	mc.SetIds(ids)
	m = &Mounted{appId: manifest.Id, logger: appLog, inst: inst, mount: mc, frame: app.NewStaticFrameContext(mc), busClient: busClient, stop: stop}
	iso := c.RunIsolated(func() {
		err = inst.Mount(mc)
	}, ids)
	if iso.Panicked {
		err = iso.Err
	}
	if err != nil {
		close(stop)
		_ = busClient.Close()
		return nil, eb.Build().Str("app", string(id)).Errorf("browserhost: mount: %w", err)
	}
	return
}

// Faulted reports whether the app panicked during Frame and was isolated to
// its fault card (ADR-0448).
func (inst *Mounted) Faulted() (faulted bool) {
	return inst.fault != nil
}

// Frame renders one frame of the app under its instance salt on ids: its
// menus, when it has any, in a menu bar of their own, then its Frame. An
// error the app returns is drawn in place, as the window host does. A panic in
// RenderMenus or Frame rolls back all staged UI state (c.RunIsolated) and
// transitions the tab to a host-owned fault card so the reactor keeps running
// without trapping (ADR-0448).
func (inst *Mounted) Frame(ids *c.WidgetIdStack) {
	if inst.fault != nil {
		inst.renderFault(ids)
		return
	}
	var frameErr error
	iso := c.RunIsolated(func() {
		salt := ids.PrepareStr(instanceSalt).DeriveStacked()
		app.RenderMenuBar(inst.inst, inst.frame)
		frameErr = inst.inst.Frame(inst.frame)
		ids.PopIdFromStackChecked(salt)
	}, ids)
	if iso.Panicked {
		inst.fault = &iso
		inst.logger.Error().Err(iso.Err).Str("id", string(inst.appId)).Msg("browserhost: Frame panicked; tab isolated")
		if p, ok := inst.inst.(app.PausableAppI); ok {
			if pErr := ph.Guard(func() error { p.SetPaused(true); return nil }); pErr != nil {
				inst.logger.Warn().Err(pErr).Str("id", string(inst.appId)).Msg("browserhost: SetPaused(true) panicked after Frame fault")
			}
		}
		inst.renderFault(ids)
		return
	}
	if frameErr != nil {
		c.Label("browserhost: frame error: " + frameErr.Error()).Send()
	}
}

func (inst *Mounted) renderFault(ids *c.WidgetIdStack) {
	f := inst.fault
	if f == nil {
		return
	}
	for rt := range c.RichTextLabel(icons.IconWarning + " App crashed") {
		rt.Heading()
	}
	if f.Summary != "" {
		c.Label(f.Summary).Selectable(true).Send()
	}
	for rt := range c.RichTextLabel("The app panicked while drawing and was isolated so the tab stays responsive. Reload the tab to start a fresh instance.") {
		rt.Weak()
	}
	if f.Stack != "" {
		for range c.CollapsingHeader(ids.PrepareStr("browserhost-fault-stack"),
			c.WidgetText().Text("Stack trace").Keep()).DefaultOpen(false).KeepIter() {
			for range c.ScrollArea().Vscroll(true).Hscroll(true).MaxHeight(320).KeepIter() {
				c.Label(f.Stack).Selectable(true).Send()
			}
		}
	}
}

// Unmount closes the mount context's stop channel, unmounts the app, and
// closes its bus client. Safe to call more than once.
func (inst *Mounted) Unmount() (err error) {
	inst.unmountOnce.Do(func() {
		close(inst.stop)
		inst.unmountErr = ph.Guard(func() error { return inst.inst.Unmount(inst.mount) })
		if inst.busClient != nil {
			_ = inst.busClient.Close()
		}
	})
	return inst.unmountErr
}
