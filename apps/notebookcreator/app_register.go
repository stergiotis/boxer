// Package notebookcreator is the window a notebook is written in by the
// chat's model (ADR-0424): the role the chat's artefact has for a markdown
// document (ADR-0282), for a notebook of prose, records and presentation
// cells (ADR-0371). The model writes through the window's operations; the
// person reads the notebook as it stands, compares its revisions, reverts,
// and hands it to the notebook window, where it is collected.
//
// The window has no editor. Its draft is a text and the revisions that led
// to it (notebookcreator_draft.go); the catalog writes it whole, by an
// exact replacement or cell by cell (notebookcreator_ops.go); the pane that
// draws it and runs its records live is the notebook window's
// (notebook.NewEmbeddedDraft). Nothing is stored outside the window but the
// workingset a closed window keeps.
package notebookcreator

import (
	"embed"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/apps/notebookcreator/launchcfg"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/sessiondata"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
)

// helpFS embeds the help book: F1 opens it for the person, and the help
// service serves the same pages to a model (ADR-0047).
//
//go:embed help/*.md
var helpFS embed.FS

// AppId is the app's manifest id; another app names it through the launch
// leaf.
const AppId app.AppIdT = launchcfg.AppId

var manifest = app.Manifest{
	Id:       AppId,
	Version:  "0.1.0",
	Display:  "Notebook creator",
	Title:    "Notebook creator",
	Summary:  "Review a notebook an agent writes, revision by revision",
	Icon:     icons.PhNotePencil,
	Topics:   []app.TopicT{app.TopicData},
	Keywords: []string{"notebook", "report", "draft", "author", "revisions", "agent", "adr-0424"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturityIncubating,
	// LaunchKind takes a draft another app hands over, and what a closed
	// window kept (ADR-0148): the text, its name and its revisions.
	LaunchKind: launchcfg.Kind,
	Workingset: true,
	Operations: ops.Catalog(),
	Help:       help.MustSub(helpFS, "help"),
	// What an agent's model reads beside Summary: when to open the window.
	WhenToUse: "Use to write a notebook for the person: a report of prose, SQL records and charts over data in ClickHouse. Read its help for the text format, write with write_draft or the cell commands, then run_live and check_draft.",
	// A window opened for a task runs its records against the
	// environment's server, so the request that opens it asks for that
	// server too.
	LaunchDestinations: runDestinations,
	Caps: append(append(notebook.EmbedCaps(),
		notebook.ExportCaps("notebookcreator: the Notebook menu's exports — write the draft's text, the notebook with the results of its last run, or its page as one file the person chooses")...),
		windowopen.OpenCap("notebookcreator: Open in notebook — hand the draft's text to the notebook window, where it is collected")),
	SurfaceHints: app.SurfaceHints{
		PreferredWidth:  1180,
		PreferredHeight: 860,
	},
}

// runDestination is the grant destination a run's statements reach: the
// server the environment names, "" when it names none.
func runDestination() (dest string) {
	if u := chclient.ConfigFromEnv().URL; u != "" {
		if host := sessiondata.EndpointHost(u); host != "" {
			dest = sessiondata.DestinationServer(host)
		}
	}
	return
}

func runDestinations() (dests []string) {
	if d := runDestination(); d != "" {
		dests = []string{d}
	}
	return
}

// DraftSeed opens a new window on a draft of the caller's choosing
// (ADR-0009 seed variable): what a scene drives. A launch config wins over
// it.
var DraftSeed = env.NewString(env.Spec{
	Name:        "BOXER_NOTEBOOKCREATOR_DRAFT",
	Description: "the markdown a new notebook creator window starts its draft from, as its first revision; a launch config wins over it; for scenes and demos",
	Category:    env.CategoryE("boxer-notebookcreator"),
})

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
