package tally

import (
	"embed"

	"github.com/stergiotis/boxer/apps/tally/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
)

//go:embed help
var helpFS embed.FS

// ManifestId is the durable app id (ADR-0200 §SD1). Renaming it is a
// deprecation event.
const ManifestId app.AppIdT = "github.com/stergiotis/boxer/apps/tally"

var manifest = app.Manifest{
	Id:       ManifestId,
	Version:  "0.1.0",
	Display:  "tally",
	Title:    "tally — lading browser",
	Summary:  "Browse stored folder snapshots, compare them and search their files",
	Icon:     icons.PhFolderOpen,
	Topics:   []app.TopicT{app.TopicData},
	Keywords: []string{"lading", "snapshot", "browser", "files", "folders", "fs", "mount", "compare", "diff", "search", "history", "disk usage"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturitySupported,
	SurfaceHints: app.SurfaceHints{
		PreferredWidth:  1200,
		PreferredHeight: 760,
	},
	Caps: append([]app.SubjectFilter{
		{
			Pattern:   windowopen.OpenSubject,
			Reason:    "open the selection in play as a query over the store",
			Direction: app.CapDirectionPub,
		},
		applink.FollowCap("follow a boxer: link in a previewed document (ADR-0409)"),
		applink.DescribeCap("the hover of a boxer: link in a previewed document (ADR-0409)"),
		{
			Pattern:   clipboardbroker.SubjectWrite,
			Reason:    "copy a snapshot path or an rclone mount command",
			Direction: app.CapDirectionPub,
		},
		{
			Pattern:   audioout.SubjectOpen,
			Reason:    "play the recording in the preview",
			Direction: app.CapDirectionPub,
		},
		// A recording's peaks build is a background job the task monitor
		// should list and be able to cancel (ADR-0208, ADR-0038).
	}, task.ProducerCaps()...),
	LaunchKind: launchcfg.Kind,
	Workingset: true,
	Operations: ops.Catalog(),
	Help:       help.MustSub(helpFS, "help"),
}

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
