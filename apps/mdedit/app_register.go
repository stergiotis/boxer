package mdedit

import (
	"embed"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"

	"github.com/stergiotis/boxer/apps/mdedit/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"
)

// helpFS embeds the inline help (apps/mdedit/help/*.md), indexed by the
// help library and shown by the HelpHost on F1 (ADR-0047).
//
//go:embed help/*.md
var helpFS embed.FS

// manifest is the per-process AppI descriptor. Static; every newApp() returns
// the same Manifest value.
//
// What each capability is for is its Reason; the interesting one is the
// capability that is NOT here.
//
// runtime.clipboard.write is the document's way out to the clipboard; the way IN is
// egui's own paste, which happens inside the TextEdit and needs no capability
// at all — the asymmetry is the broker's, which serves no read subject
// (ADR-0178 §Context).
//
// runtime.fs.dialog.read and runtime.fs.dialog.write are the two file gestures, and they
// authorise ASKING, not reaching: each one opens a picker the user must
// approve, and neither names a path. `runtime.fs.handle.>` is deliberately absent even
// though a granted handle is addressed under it — the broker adds the narrow
// `runtime.fs.handle.{uuid}.>` to this app's live cap set at the moment the user
// approves, and revokes it on close (fsbroker.Service.Resolve). Declaring the
// wildcard statically would trade that for standing authority over every
// handle the broker ever mints, in exchange for nothing: the dynamic grant is
// what the flows actually run on.
//
// PersistedKeys makes the host inject runtime.persist.{ownAlias}.> rather than
// the app repeating the cap boilerplate. It survives the window where a file
// handle does not — handles die with the bus client — so the store stays the
// crash net beside the file rather than being replaced by it.
var manifest = app.Manifest{
	Id:       "github.com/stergiotis/boxer/apps/mdedit",
	Version:  "0.1.0",
	Display:  "mdedit",
	Title:    "mdedit — markdown editor",
	Summary:  "Edit and preview markdown documents from the filesystem",
	Icon:     icons.PhMarkdownLogo,
	Topics:   []app.TopicT{app.TopicCode},
	Keywords: []string{"markdown", "editor", "notes", "preview", "obsidian", "writing"},
	Surface:  app.SurfaceWindowed,
	Maturity: app.MaturitySupported,
	// LaunchKind takes a document another app hands over (launchcfg).
	LaunchKind: launchcfg.Kind,
	// Operations are how the agentic harness reads the document and
	// proposes changes to it; mdedit holds no model grant (ADR-0318).
	Operations: ops.Catalog(),
	Help:       help.MustSub(helpFS, "help"),
	SurfaceHints: app.SurfaceHints{
		// Wide enough that the source and the preview both read comfortably
		// at the default split, tall enough for a screenful of either.
		PreferredWidth:  1180,
		PreferredHeight: 820,
	},
	Caps: []app.SubjectFilter{
		clipboardbroker.WriteCap("mdedit: copy the document to the clipboard"),
		fsbroker.DialogReadCap("mdedit: Open — raise the file picker to load a document the user chooses"),
		fsbroker.DialogWriteCap("mdedit: Save — raise the save picker; later saves reuse the granted handle"),
		windowopen.OpenCap("mdedit: Send to play — open the playground on the document persisted as a boxer.facts row (ADR-0347)"),
		applink.FollowCap("mdedit: follow a boxer: link, mdedit:// among them, clicked in the preview, the notebook or Blocks (ADR-0409)"),
		applink.DescribeCap("mdedit: the hover of a boxer: link in the preview, the notebook or Blocks (ADR-0409)"),
		// The tiles under a map in a notebook, fetched by the host
		// (ADR-0262, ADR-0371 update of 2026-12-30).
		basemap.ClientCaps("mdedit: basemap tiles under a map in a notebook")[0],
		// Restore, open, save and send run as keelson tasks owned by the
		// window.
		task.ProducerCaps()[0],
	},
	PersistedKeys: []string{docKey},
}

// DocSeed puts a document in a new window (ADR-0009 seed variable, the
// BOXER_CHAT_DRAFT shape): a scene needs a document of its own to drive, and
// the one mdedit keeps belongs to the person. A seeded window is treated as a
// handed-over one (ADR-0178, 2026-10-03) — it neither restores nor autosaves,
// so the person's draft is never touched, and the text stays unsaved until it
// is saved to a file or copied out. A caller's launch config wins over it.
var DocSeed = env.NewString(env.Spec{
	Name:        "BOXER_MDEDIT_DOC",
	Description: "markdown for a new mdedit window to open as an unsaved document of its own, neither restored nor autosaved; for scenes and demos",
	Category:    env.CategoryE("boxer-mdedit"),
})

// init registers the app into app.DefaultRegistry. Factory ctor so two open
// windows get independent App state — including independent buffers, which
// share one persist key and therefore one restored document.
func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
