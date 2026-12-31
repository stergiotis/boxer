// Package capinspector is the window on what apps may do beyond their own
// window: each capability the runtime offers, whether it runs in this session,
// which apps can ask for it and why, how it works, what it stores and how it is
// wired. The items of the desktop's System menu open it on one capability: the
// host pushes the selection onto a queue (PushSelection) before it opens or
// raises the window.
//
// capinspector_caps.go holds the capabilities, capinspector_page.go the window's panes,
// capinspector_uses.go who uses what, capinspector_schema.go the stored tables
// and capinspector_archgraph.go the diagram.
package capinspector

import (
	"embed"
	"regexp"
	"sync"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/layeredgraph"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/lazypane"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/schemaview"
)

// capDocsFS holds the per-cap explanation files. One markdown file
// per CapId (caps/<id>.md). Parsed once at init and rendered
// in-place every frame.
//
//go:embed caps/*.md
var capDocsFS embed.FS

// capDocs is the parse-once / render-many cache of the per-cap
// markdown explanations, populated at init from capDocsFS.
var capDocs = map[CapId]*markdown.Doc{}

func init() {
	for _, capId := range allCapIdsOrdered() {
		path := "caps/" + string(capId) + ".md"
		body, err := capDocsFS.ReadFile(path)
		if err != nil {
			log.Warn().Err(err).Str("path", path).Msg("capinspector: cap doc missing")
			continue
		}
		capDocs[capId] = markdown.Parse(docBody(body))
	}
}

// docTitle is a document's first heading with everything before it.
var docTitle = regexp.MustCompile(`(?s)^.*?(?:^|\n)# [^\n]*\n+`)

// docBody is a document without its status banner and its title, which the
// page's own head has already said.
func docBody(src []byte) []byte {
	if loc := docTitle.FindIndex(src); loc != nil {
		return src[loc[1]:]
	}
	return src
}

// pendingMu guards pendingSelections — the FIFO queue of cap ids the
// System menu clicks push into before opening (or raising) an
// inspector. A fresh open pops the head at newApp(); a raise pops it
// at the live instance's next Frame. Either way the click's selection
// reaches the window the click produced.
var (
	pendingMu         sync.Mutex
	pendingSelections []CapId
)

// PushSelection enqueues a capId for the inspector to consume. The
// carousel calls this immediately before host.OpenOrRaise(ManifestId),
// and the two halves of that call consume differently: a fresh open
// pops at newApp() so the window opens already pointing at the right
// cap, while a raise leaves construction to the past and the LIVE
// instance drains the queue at its next Frame
// (consumePendingSelection) — the raised inspector navigates to the
// item that was just clicked. The queue stays FIFO, so rapid clicks
// retarget the one window in click order, converging on the last.
func PushSelection(capId CapId) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	pendingSelections = append(pendingSelections, capId)
}

// popSelection returns the head of the queue, or "" when empty: the window
// was opened from the launcher and not from the System menu.
func popSelection() (capId CapId) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	if len(pendingSelections) == 0 {
		return
	}
	capId = pendingSelections[0]
	pendingSelections = pendingSelections[1:]
	return
}

// App is the per-window inspector instance.
type App struct {
	// ids is the per-instance WidgetIdStack. The host pre-pushes a
	// window-unique salt onto it before every Frame() call (ADR-0026
	// §SD9, windowhost.renderWindowBody), so every widget id the app
	// derives is unique across all concurrently open instances. Captured
	// from ctx.Ids() in Mount; the app must NOT Reset() it.
	ids *c.WidgetIdStack

	selectedCap CapId
	// density resolves IDS spacing tokens at the active preset
	// (ADR-0032 §SD2); cached once at newApp.
	density styletokens.DensityE

	// schemaModel is the schemaview inspector's state for the storage
	// schema of the selected cap (CapSpec.Schema, rendered by
	// capinspector_schema.go). Per-window because the widget mutates selection,
	// filter and outline expansion in it; the TableDesc behind it is
	// process-wide and read-only. schemaCap records which cap the model
	// is bound to so the list rebinds exactly once per switch; a failed
	// build is the board's "schema" condition, so the section can say so
	// instead of rendering an empty pane. schemaScope is the per-window
	// half of the widget's scope key, derived lazily — see
	// schemaScopePrefix.
	schemaTable *common.TableDesc
	schemaState schemaview.State
	schemaCap   CapId
	schemaScope string

	// problems is the instance's problem board (ADR-0413): the schema
	// section's and the wiring graph's failures, each a condition anchored
	// to its section and drawn there.
	problems *problems.Board

	// archDrawn and archEdges are the per-frame copy of the diagram's
	// cached layout with the selected cap's edge reordered last
	// (archSelectedLast); held here so the copy allocates once per window.
	archDrawn layeredgraph.Layout
	archEdges []layeredgraph.EdgeLayout

	// frameCtx is the current frame's context, through which the list
	// routes as the person's gesture (capinspector_ops.go, ADR-0345).
	frameCtx app.FrameContextI

	// uses is who uses what, and table the grid over the selected
	// capability's part of it.
	uses  registryUses
	table usesTable
	// widths persists the columns the person dragged (ADR-0151); nil on a
	// host that keeps none.
	widths     *colwidth.Resolver
	widthsInit bool
	// storagePane and wiringPane keep the schema and the graph layout out of
	// frames where their tab is not in front.
	storagePane *lazypane.Pane
	wiringPane  *lazypane.Pane

	// bus and life carry the request that opens the app center: off the
	// frame, within the window's lifetime. Both are nil in the tour.
	bus  app.BusI
	life *lifetime.Scope
	// ownLife says that life is this window's to retire, on a host that
	// gives none.
	ownLife bool
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{
		ids:         c.NewWidgetIdStack(),
		selectedCap: allCapIdsOrdered()[0],
		density:     styletokens.ActiveDensity(),
	}
	// The first capability of the list, unless the System menu asked for one.
	inst.consumePendingSelection()
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.problems = problems.Attach(ctx)
	inst.bus = ctx.Bus()
	if inst.life = ctx.Lifetime(); inst.life == nil {
		inst.life, inst.ownLife = lifetime.New(nil), true
	}
	return
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	if inst.ownLife {
		inst.life.Retire()
	}
	inst.table.release()
	return
}

// Frame renders the inspector body. The host has already pre-pushed a
// window-unique salt onto inst.ids via c.IdScope (windowhost.
// renderWindowBody, ADR-0026 §SD9), so widget ids derived from inst.ids
// are unique across all concurrently open instances — the app must not
// Reset() the stack or wrap the body in its own instance salt (doing so
// discards the host salt and collides with sibling apps that share a
// label string).
func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	// Re-resolve: the density preset is runtime-switchable (Layout ▸ Density).
	inst.density = styletokens.ActiveDensity()
	inst.frameCtx = ctx
	inst.initWidths(ctx)
	inst.consumePendingSelection()
	inst.renderBody()
	return
}

// consumePendingSelection adopts a System menu selection pushed while this
// instance was already showing — the OpenOrRaise half of the click flow,
// where no constructor runs. Without it the push would leak in the queue
// (a later fresh open would pop a stale cap) and the raised inspector
// would ignore the item the user just clicked. newApp() calls it too,
// for the fresh open. With several inspectors open (the Apps menu opens freely) the
// first instance to Frame wins the pop; the System menu's OpenOrRaise
// keeps the steady state at one.
//
// An id the Registry does not know leaves the selection alone: the System
// menu names its items independently of this package, and an item
// without an entry here would otherwise blank the page it was clicked over.
func (inst *App) consumePendingSelection() {
	if capId := popSelection(); capId != "" {
		if _, ok := Registry[capId]; ok {
			inst.selectedCap = capId
		}
	}
}

// renderSectionProblems draws the board's records about one section in
// place of the section's body; nothing when there are none. It reports
// whether it drew.
func (inst *App) renderSectionProblems(anchor string) (drawn bool) {
	ps := inst.problems.Snapshot().Anchored(anchor)
	if ps.Empty() {
		return
	}
	problemview.Render(problemview.Input{Ids: inst.ids, ScopeKey: "problems-" + anchor, Problems: ps, HideEmpty: true})
	drawn = true
	return
}
