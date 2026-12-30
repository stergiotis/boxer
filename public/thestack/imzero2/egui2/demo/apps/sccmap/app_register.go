package sccmap

import (
	"embed"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
)

//go:embed help
var helpFS embed.FS

const manifestId runtimeapp.AppIdT = "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/sccmap"

// manifest is the static AppI descriptor every instance returns. Each Open
// yields a fresh *App with its own scan and its own place in the map.
var manifest = runtimeapp.Manifest{
	Id:       manifestId,
	Version:  "0.1.0",
	Display:  "Repo code exploration",
	Title:    "Repo code exploration",
	Summary:  "See where a repository's code is, and where it is complex",
	Icon:     icons.PhGridNine,
	Topics:   []runtimeapp.TopicT{runtimeapp.TopicCode},
	Keywords: []string{"scc", "treemap", "code", "lines", "loc", "complexity", "languages", "files", "repository"},
	Surface:  runtimeapp.SurfaceWindowed,
	SurfaceHints: runtimeapp.SurfaceHints{
		PreferredWidth:  styletokens.SurfaceWorkspace.W,
		PreferredHeight: styletokens.SurfaceWorkspace.H,
	},
	Help: help.MustSub(helpFS, "help"),
}

func init() {
	runtimeapp.RegisterFactory(manifest, func() (a runtimeapp.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
