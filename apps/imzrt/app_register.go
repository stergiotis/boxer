package imzrt

import (
	"embed"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
)

// helpFS embeds the inline help (apps/imzrt/help/*.md), indexed by the help
// library and shown by the HelpHost on F1 (ADR-0047).
//
//go:embed help/*.md
var helpFS embed.FS

// manifest is the static AppI descriptor every imzrt instance returns. imzrt
// reads the Go runtime's own metrics and mutates no runtime tunables
// (ADR-0061 SD6); the two capabilities below are the one deliberate,
// user-initiated act the dashboard performs — capturing a pprof profile of
// this process and handing it to play (ADR-0061 update 2026-08-01).
var manifest = app.Manifest{
	Id:      "github.com/stergiotis/boxer/apps/imzrt",
	Version: "0.1.0",
	Display: "Go runtime monitor",
	Title:   "Go runtime monitor",
	Summary: "Watch this program's memory, garbage collection and goroutines, and capture profiles",
	// Phosphor pulse — the runtime-heartbeat metaphor; distinct from imztop's
	// PhGauge (the system-monitor metaphor) so the two siblings read apart.
	Icon:     icons.PhPulse,
	Topics:   []app.TopicT{app.TopicObservability},
	Keywords: []string{"imzrt", "go", "runtime", "heap", "memory", "gc", "goroutines", "scheduler", "pprof", "profile"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturitySupported,
	SurfaceHints: app.SurfaceHints{
		PreferredWidth:  styletokens.SurfaceApp.W,
		PreferredHeight: styletokens.SurfaceApp.H,
	},
	// The catalog (imzrt_ops.go): the latest sample and the view for an
	// agent to read, the interval, freeze, smoothing and tab to set, and the
	// two profile commands, which are consequential and asynchronous.
	Operations: ops.Catalog(),
	Help:       help.MustSub(helpFS, "help"),
	Caps: []app.SubjectFilter{
		adhocdata.PublishCap("imzrt: publish captured pprof profiles as ad-hoc datasets, republishing each kind onto its stable handle (ADR-0134)"),
		windowopen.OpenCap("imzrt: Explore — open a play window seeded on a captured profile, bound to the introspection endpoint (ADR-0135)"),
	},
}

func init() {
	// imzrt registers an interactive per-window *App. Screenshot capture is
	// handled centrally by the widgets TestDriver via the Demos registered
	// in imzrt_tour.go (ADR-0057).
	app.RegisterFactory(manifest, func() (a app.AppI, err error) {
		a = newApp()
		return
	})
}
