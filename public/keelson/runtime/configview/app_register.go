package configview

import (
	"embed"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
)

//go:embed help
var helpFS embed.FS

// ManifestId is exported so callers can host.Open(configview.ManifestId)
// without hard-coding the string.
const ManifestId app.AppIdT = "github.com/stergiotis/boxer/public/keelson/runtime/configview"

var manifest = app.Manifest{
	Id:       ManifestId,
	Version:  "0.1.0",
	Display:  "Config inspector",
	Title:    "Config inspector",
	Summary:  "Read what the program is configured with, and where each value comes from",
	Icon:     icons.PhGear,
	Topics:   []app.TopicT{app.TopicRuntime},
	Keywords: []string{"config", "env", "environment", "variables", "settings", "flags"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturitySupported,
	// The operations catalog (ADR-0345 M2), in configview_ops.go.
	Operations: ops.Catalog(),
	SurfaceHints: app.SurfaceHints{
		PreferredWidth:  styletokens.SurfaceApp.W,
		PreferredHeight: styletokens.SurfaceApp.H,
	},
	Help: help.MustSub(helpFS, "help"),
}

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, err error) {
		a = newInstance(manifest)
		return
	})
}
