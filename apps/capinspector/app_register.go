package capinspector

import (
	"embed"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
)

//go:embed help
var helpFS embed.FS

// ManifestId is exported so the carousel can call host.Open with a
// stable identifier when an item of the desktop's System menu is clicked.
const ManifestId app.AppIdT = "github.com/stergiotis/boxer/apps/capinspector"

var manifest = app.Manifest{
	Id:      ManifestId,
	Version: "0.1.0",
	Display: "Capability inspector",
	Title:   "Capability inspector",
	Summary: "See what each app may do, and whether the service behind it runs",
	// Phosphor plug — the capability-inspector metaphor (plugged-in
	// runtime introspection); rendered from the Phosphor icon font
	// registered at carousel startup (ADR-0044).
	Icon:     icons.PhPlug,
	Topics:   []app.TopicT{app.TopicRuntime},
	Keywords: []string{"capability", "permission", "subject", "audit"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturitySupported,
	// The operations catalog (ADR-0345), in capinspector_ops.go.
	Operations: ops.Catalog(),
	SurfaceHints: app.SurfaceHints{
		PreferredWidth:  980,
		PreferredHeight: 680,
	},
	// The registry it reads is in-process and needs no capability.
	Caps: []app.SubjectFilter{
		windowopen.OpenCap("capinspector: open the app center on the app selected in the table"),
	},
	Help: help.MustSub(helpFS, "help"),
}

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
