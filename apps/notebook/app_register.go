// Package notebook is the window a notebook is written, run and read in
// (ADR-0433): one document, which a person edits cell by cell where it stands
// and an agent changes through the window's operations, each change marked on
// its cell until the person has settled it.
//
// Three layers hold it. The sheet is the text as two writers change it
// (notebook_sheet.go); the desk puts the queries' results and the runs beside
// it (notebook_desk.go, notebook_results.go); the cellStack draws the two and
// takes the person's gestures (notebook_stack.go). App is the window around
// them: which document is open, its other views (notebook_views.go), its menus
// and the row above it, and the catalog (notebook_ops.go). None of the three
// layers knows about windows.
//
// What leaves the window, a stored snapshot (ADR-0371), a file or a page,
// holds the results that are on screen (notebook_seal.go). Nothing is run for
// it.
//
// Pane is the read-only notebook another app embeds by NewEmbedded
// (notebook_embed.go, notebook_pane.go): the document over its stored results
// or over one run of all its records (ADR-0380). It does not edit.
//
// The text can also be edited elsewhere and come back: in the editor app the
// host registers, whose saves replace the text (ADR-0365), or in mdedit
// (notebook_handover.go).
//
// deferred: serving the embedded play's catalog from this window, as an
// applet window does. An agent works a notebook's statements here, or in a
// play window of its own whose buffer set_records takes.
package notebook

import (
	"embed"

	"github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"

	// Register notebook-specific cell renderers (kv, marks, points) whenever
	// the notebook app is linked.
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookcells"
)

// helpFS embeds the help book (apps/notebook/help/*.md): F1 opens it for
// the person, and the help service serves the same pages to a model
// (ADR-0047).
//
//go:embed help/*.md
var helpFS embed.FS

// AppId is the app's manifest id; another app names it through the launch
// leaf.
const AppId app.AppIdT = launchcfg.AppId

var manifest = app.Manifest{
	Id:       AppId,
	Version:  "0.1.0",
	Display:  "Notebook",
	Title:    "Notebook",
	Summary:  "Write queries, run them and say what they show, in one notebook",
	Icon:     icons.PhNotebook,
	Topics:   []app.TopicT{app.TopicData},
	Keywords: []string{"notebook", "report", "sealed", "live", "queries", "records", "sql", "write", "markdown", "adr-0371", "adr-0380", "adr-0433"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturityIncubating,
	// LaunchKind takes a notebook another app hands over (launchcfg).
	LaunchKind: launchcfg.Kind,
	// The open notebook is kept across a close (ADR-0148): by its snapshot,
	// with its text when that was edited here.
	Workingset: true,
	// The notebooks with work in them that a closed window had (ADR-0441).
	PersistedKeys: []string{draftIndexKey, draftKeyPrefix},
	Operations:    ops.Catalog(),
	// An agent opens the window to write a notebook and run its records on
	// the environment's server, so the request that opens it asks for that
	// server too.
	LaunchDestinations: RunDestinations,
	Help:               help.MustSub(helpFS, "help"),
	Caps: append(append(task.ProducerCaps(), externaledit.ClientCaps("notebook: hand the notebook's text to the host's editor app and take each save back")...),
		app.SubjectFilter{Pattern: ladingpublish.Subject(mountTag), Direction: app.CapDirectionPub,
			Reason: "notebook: Store results… — publish the notebook with the results on screen to the lading store, under the notebook mount tag (ADR-0371 §SD10)"},
		windowopen.OpenCap("notebook: Ask a chat… — open a chat window with a question about the notebook begun, and hand the text to an mdedit window"),
		audioout.OpenCap("notebook: play a recording the notebook holds"),
		fsbroker.DialogReadCap("notebook: Open file… — open a notebook from a file the person chooses"),
		fsbroker.DialogWriteCap("notebook: Export… — write the notebook and the files it names as one file the person chooses"),
		basemap.ClientCaps("notebook: basemap tiles under a cell drawn on a map")[0],
	),
	ExternalReads: []app.ExternalRead{
		{
			Target: "clickhouse:lading",
			Reason: "notebook: open a notebook and the stored results beside it from a lading snapshot",
		},
		{
			Target: "clickhouse:records",
			Reason: "notebook: Run sends the notebook's queries, read-only, to the server the environment names (ADR-0380 §SD3)",
		},
	},
	SurfaceHints: app.SurfaceHints{
		PreferredWidth:  styletokens.SurfaceWorkspace.W,
		PreferredHeight: styletokens.SurfaceWorkspace.H,
	},
}

// SampleSeed opens a sample notebook in a new window (ADR-0009 seed
// variable): what a scene drives, with no store behind it.
var SampleSeed = env.NewString(env.Spec{
	Name:        "BOXER_NOTEBOOK_SAMPLE",
	Description: "the sample notebook a new notebook window opens: minimal, report, decisions, wind or renderers; for scenes and demos",
	Category:    env.CategoryE("boxer-notebook"),
})

// SnapshotSeed opens a notebook of a lading snapshot in a new window. The
// sample seed wins when both are set.
var SnapshotSeed = env.NewString(env.Spec{
	Name:        "BOXER_NOTEBOOK_SNAPSHOT",
	Description: "the notebook a new notebook window opens from the lading store, as <mount id, hex>@<snapshot, unix nanoseconds>:<path in the snapshot>",
	Category:    env.CategoryE("boxer-notebook"),
})

// TabFile names the file a browser tab reads from its bundle and hands to
// [SeedFile]. The sample seed wins when both are set.
var TabFile = env.NewString(env.Spec{
	Name:        "BOXER_NOTEBOOK_TAB_FILE",
	Description: "a browser tab reads this file from its bundle and mounts the notebook window on it: a file Export… wrote (.lading.arrow), which holds the notebook with its stored results, or a notebook's text alone; a path relative to the page, such as notebooks/x.lading.arrow, or absolute on its origin",
	Category:    env.CategoryE("boxer-notebook"),
})

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
