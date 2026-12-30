// Demo-registry enrollment for remoteview (ADR-0057): the window after a
// session, without window chrome and without a host.

package remoteview

import (
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "remoteview-last-picture",
		Category: "Runtime",
		Title:    icons.PhMonitorPlay + " Remote viewer — the last picture",
		Stage:    [2]float32{640, 420},
		Kind:     registry.DemoKindDX,
		Description: "The window that watches a headless host, after Disconnect: the last picture stays, dimmed, with the " +
			"time it is from. The picture is drawn here; no host is running.",
		Init:           tourInit,
		RenderStateful: tourRender,
		SourceFunc:     (*App).Frame,
	})
}

func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := newApp()
	mc := app.NewStaticMountContext(AppId, zerolog.Nop(), nil, nil, nil)
	mc.SetIds(ids)
	_ = inst.Mount(mc)
	inst.disconnect()                                 // whatever the seed variable asked for
	inst.hosts = inst.hosts[:min(1, len(inst.hosts))] // nor what the environment names
	inst.target = target{endpoint: streamegress.EndpointLocal, port: defaultPort}
	inst.picture, inst.version = tourPicture(), 1
	return inst
}

// tourPicture is a screen with one window on it, in the theme's colours.
func tourPicture() (pic *videodecode.Picture) {
	pic = &videodecode.Picture{W: 600, H: 320, Seq: 1, At: time.Date(2026, time.January, 2, 15, 4, 5, 0, time.Local)}
	pic.Pixels = make([]uint32, pic.W*pic.H)
	fill := func(x0, y0, x1, y1 int, col styletokens.RGBA8) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				pic.Pixels[y*pic.W+x] = col.AsHex()
			}
		}
	}
	fill(0, 0, pic.W, pic.H, styletokens.NeutralTextSecondary)
	fill(60, 40, 420, 260, styletokens.NeutralSubtle)
	fill(60, 40, 420, 64, styletokens.AccentDefault)
	fill(84, 90, 300, 102, styletokens.SuccessDefault)
	fill(84, 118, 380, 130, styletokens.WarningDefault)
	fill(84, 146, 240, 158, styletokens.ErrorDefault)
	return pic
}

func tourRender(ids *c.WidgetIdStack, state any) {
	inst, ok := state.(*App)
	if !ok || inst == nil {
		return
	}
	inst.ids = ids
	_ = inst.Frame(tourFrameCtx)
}

// tourFrameCtx is a host that offers nothing.
var tourFrameCtx = app.NewStaticFrameContext(app.NewStaticMountContext(AppId, zerolog.Nop(), nil, nil, nil))
