package regex_explorer

import (
	"embed"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
)

//go:embed help
var helpFS embed.FS

// manifest is the static AppI descriptor every instance returns. Kept
// package-level so the factory ctor can hand a fresh instance back
// without re-running Manifest validation.
var manifest = runtimeapp.Manifest{
	Id:       "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/regex_explorer",
	Version:  "0.1.0",
	Display:  "Regex explorer",
	Title:    "Regex explorer",
	Summary:  "See what a regular expression matches, as ClickHouse reads it",
	Icon:     icons.PhMagnifyingGlass,
	Topics:   []runtimeapp.TopicT{runtimeapp.TopicCode},
	Keywords: []string{"regex", "regexp", "pattern", "match", "text", "clickhouse", "re2"},
	Surface:  runtimeapp.SurfaceWindowed,
	Maturity: runtimeapp.MaturitySupported,
	// ADR-0269: what an agent holding a grant for a window can do in it —
	// regex_explorer_ops.go.
	Operations: ops.Catalog(),
	Help:       help.MustSub(helpFS, "help"),
	SurfaceHints: runtimeapp.SurfaceHints{
		PreferredWidth:  styletokens.SurfaceWorkspace.W,
		PreferredHeight: styletokens.SurfaceWorkspace.H,
	},
	Caps: []runtimeapp.SubjectFilter{
		{
			Pattern:   ChLocalCapPattern,
			Direction: runtimeapp.CapDirectionPub,
			Reason:    "interactive regex evaluation via clickhouse-local",
		},
		// The ADR-0017 extraction hand-off. Without these two the
		// button is still drawn, and each publish is refused with a
		// reason in the status line — which is the honest degradation,
		// but only these caps make it work.
		{
			Pattern:   adhocdata.SubjectPublish,
			Direction: runtimeapp.CapDirectionPub,
			Reason:    "regex_explorer: publish the Go and ClickHouse extraction as ad-hoc datasets (ADR-0134)",
		},
		{
			Pattern:   clipboardbroker.SubjectWrite,
			Direction: runtimeapp.CapDirectionPub,
			Reason:    "regex_explorer: copy the ClickHouse expression through the clipboard broker (ADR-0026)",
		},
		{
			Pattern:   windowopen.OpenSubject,
			Direction: runtimeapp.CapDirectionPub,
			Reason:    "regex_explorer: open a play window joined over both engines' extraction (ADR-0135 §SD7)",
		},
	},
}

func init() {
	// regex_explorer registers per-instance *AppInstance values so each
	// open window has its own *App state (pattern, haystack, mode flags,
	// query results, …). Screenshot capture is handled centrally by the
	// widgets TestDriver via the Demos registered in regex_explorer_tour.go
	// (ADR-0057).
	runtimeapp.RegisterFactory(manifest, func() (a runtimeapp.AppI, err error) {
		a = newInstance()
		return
	})
}
