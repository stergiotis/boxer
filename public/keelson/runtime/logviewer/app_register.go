package logviewer

import (
	"embed"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
)

//go:embed help
var helpFS embed.FS

// manifest is the static AppI descriptor every LogViewerApp instance
// returns. Kept package-level so the factory ctor can hand a fresh
// instance back without re-running Manifest validation.
var manifest = runtimeapp.Manifest{
	Id:       "github.com/stergiotis/boxer/public/keelson/runtime/logviewer",
	Version:  "0.1.0",
	Display:  "Log viewer",
	Title:    "Log viewer",
	Summary:  "Read what the program and its apps logged, and find the line that explains a fault",
	Icon:     icons.PhScroll,
	Topics:   []runtimeapp.TopicT{runtimeapp.TopicRuntime, runtimeapp.TopicObservability},
	Keywords: []string{"log", "logs", "zerolog", "trace", "level"},
	Surface:  runtimeapp.SurfaceWindowed,
	Maturity: runtimeapp.MaturitySupported,
	// The operations catalog (ADR-0345), in logviewer_ops.go.
	Operations: ops.Catalog(),
	// Width matches SurfaceWorkspace exactly; height rises 600→720 (a
	// role-snap beyond the ±80 guide), accepted because a log table reads
	// better with more rows. See ADR-0065 §SD6.
	SurfaceHints: runtimeapp.SurfaceHints{
		PreferredWidth:  styletokens.SurfaceWorkspace.W,
		PreferredHeight: styletokens.SurfaceWorkspace.H,
	},
	Help: help.MustSub(helpFS, "help"),
}

func init() {
	// Factory registration — each dock-host Open() yields a fresh
	// LogViewerApp with its own filter state and a unique per-instance
	// seed so two open tiles produce disjoint Go-side widget IDs.
	runtimeapp.RegisterFactory(manifest, func() (a runtimeapp.AppI, ctorErr error) {
		a = newInstance(manifest)
		return
	})
}
