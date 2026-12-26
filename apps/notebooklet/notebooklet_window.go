package notebooklet

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog"

	nblaunch "github.com/stergiotis/boxer/apps/notebook/launchcfg"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docheader"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The board's sources and codes (ADR-0413 §SD2): the pane that could not
// be built is a condition of the document; a refused first run and a
// hand-over that failed are events. The pane's runs publish under
// notebook's "live" source.
const (
	sourcePane     = "pane"
	sourceRun      = "run"
	sourceHandOver = "handover"

	codeNotLive        = "not_live"
	codeRunRefused     = "run_refused"
	codeHandOverFailed = "handover_failed"
)

// window is one notebooklet window: the pane over its notebook, and the
// hand-over to the notebook window. It serves reading the document,
// reading the pane's state and starting a run; nothing that changes the
// text (ADR-0380 §SD6).
type window struct {
	def  *Def
	ids  *c.WidgetIdStack
	bus  app.BusI
	pane *notebook.EmbeddedPane
	// paneErr is why the pane could not be built: a document whose records
	// do not classify read, which the corpus test keeps off main. It is
	// what the operations refuse with; the person reads it on the board.
	paneErr string
	// run stands in for the server in a test; nil is the environment's.
	run mdnotebook.RunFunc

	scope    *lifetime.Scope
	ownScope bool
	// note is what the last hand-over came to when it did not fail and
	// noteAt when noteLocked set it, written off the frame under mu; busy
	// says one is in flight.
	mu     sync.Mutex
	note   string
	noteAt time.Time
	busy   bool

	// problems is the window's board, drawn as the chip of its second row,
	// the note after it while the note is the newer.
	problems *problems.Board
	chip     problemview.State

	// defOpen says the definition drawer is open; defDoc is the document
	// parsed for it, at its first opening.
	defOpen bool
	defDoc  *markdown.Doc

	// runTarget and runSynced bind each async run_live call to the run seq it
	// started and hold settle by one frame so the ops snapshot refreshes.
	runTarget map[string]uint64
	runSynced map[string]bool
}

func (inst *window) trackRun(call app.OperationCall, seq uint64) {
	key := callKey(call)
	if inst.runTarget == nil {
		inst.runTarget = map[string]uint64{}
		inst.runSynced = map[string]bool{}
	}
	inst.runTarget[key] = seq
	delete(inst.runSynced, key)
}

func (inst *window) runTargetFor(call app.OperationCall, fallback uint64) uint64 {
	if seq, ok := inst.runTarget[callKey(call)]; ok {
		return seq
	}
	return fallback
}

func (inst *window) runSyncReady(call app.OperationCall) bool {
	key := callKey(call)
	if inst.runSynced == nil {
		inst.runSynced = map[string]bool{}
	}
	if !inst.runSynced[key] {
		inst.runSynced[key] = true
		return false
	}
	return true
}

func (inst *window) clearRunTrack(call app.OperationCall) {
	key := callKey(call)
	delete(inst.runTarget, key)
	delete(inst.runSynced, key)
}

var _ app.AppI = (*window)(nil)
var _ app.OperationsAppI = (*window)(nil)

func newWindow(def *Def) *window { return &window{def: def, ids: c.NewWidgetIdStack()} }

func (inst *window) Manifest() (m app.Manifest) { return inst.def.Manifest }

// Operations serves the catalog for this window.
func (inst *window) Operations() (h app.OperationsHandlerI) { return ops.Bind(inst) }

// board is the window's board: the instance's from Mount, or one of its
// own for a window that was not mounted.
func (inst *window) board() (b *problems.Board) {
	if inst.problems == nil {
		inst.problems = problems.NewBoard(inst.def.Manifest.Id, 0, zerolog.Nop())
	}
	return inst.problems
}

// build makes the pane, once.
func (inst *window) build() {
	if inst.pane != nil || inst.paneErr != "" {
		return
	}
	pane, err := notebook.NewEmbedded(inst.def.Text, notebook.EmbedConfig{Host: inst.def.Manifest.Id, Key: inst.def.Slug, Files: inst.def.Files,
		RunOnMount: true, OwnWindow: true, Catalog: true, Run: inst.run})
	inst.board().Check(sourcePane, err, problems.Problem{Code: codeNotLive,
		Message: "This notebook cannot be read live, so the window shows nothing of it. Open it in the notebook window instead."})
	if err != nil {
		inst.paneErr = err.Error()
		return
	}
	pane.SetProblems(inst.board(), "")
	inst.pane = pane
}

// fail reports a gesture that did not do what was asked; the note of an
// earlier one is let go.
func (inst *window) fail(source string, p problems.Problem) {
	inst.setNote("")
	inst.board().Report(source, p)
}

// Mount builds the pane and starts its first run: a notebooklet is opened
// to be read live.
func (inst *window) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.bus = ctx.Bus()
	inst.problems = problems.Attach(ctx)
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	inst.build()
	if inst.pane == nil {
		return nil
	}
	if mErr := inst.pane.Mount(ctx); mErr != nil {
		// A run that was refused is shown, not a window that fails to open.
		inst.fail(sourceRun, problems.Problem{Code: codeRunRefused, Message: "Not run live: " + mErr.Error() + "."})
	}
	return nil
}

func (inst *window) Unmount(ctx app.MountContextI) (err error) {
	if inst.pane != nil {
		err = inst.pane.Unmount(ctx)
	}
	if inst.ownScope && inst.scope != nil {
		inst.scope.Retire()
	}
	return
}

const (
	baseTool        = "notebook"
	tipOpenNotebook = "Open the notebook window on this document: its records in play, its stored results and collection."
	tipDefinition   = "The notebook this window was made from: its prose, its records and cells, and what its frontmatter stores."
)

// provenance is where the document came from, as the catalog words it.
func (inst *window) provenance() (s string) {
	if s = appbook.Provenance(inst.def.Manifest.Id); s == "" {
		s = appbook.Ref{Kind: app.KindNotebooklet, Book: inst.def.Book, Path: inst.def.Path}.Provenance()
	}
	return
}

func (inst *window) Frame(ctx app.FrameContextI) (err error) {
	inst.mu.Lock()
	note, noteAt, busy := inst.note, inst.noteAt, inst.busy
	inst.mu.Unlock()
	if busy {
		c.RequestRepaint()
	}
	// The header every minted window carries (ADR-0415 §SD6). Without a bus
	// there is no window host to ask, so no hand-over is offered.
	head := docheader.Input{Ids: inst.ids, ScopeKey: "minted", Provenance: inst.provenance(),
		OpenTip: tipOpenNotebook, Opening: busy,
		Definition: true, DefinitionOpen: inst.defOpen, DefinitionTip: tipDefinition}
	if inst.bus != nil {
		head.BaseTool = baseTool
	}
	// A centred row: the provenance is set smaller than the buttons beside
	// it.
	for range c.Horizontal().KeepIter() {
		hr := docheader.Render(head)
		if hr.ToggleDefinition {
			inst.defOpen = !inst.defOpen
		}
		if hr.Open {
			var gErr error
			if ctx != nil {
				_, gErr = appops.Gesture[appops.None, appops.None](ctx, opOpenInNotebook, appops.None{})
			}
			if ctx == nil || gErr != nil {
				if oErr := inst.openInNotebook(); oErr != nil {
					inst.fail(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: oErr, Message: "The notebook window was not opened."})
				}
			}
		}
	}
	if snap := inst.board().Snapshot(); !snap.Empty() || note != "" {
		for range c.HorizontalTop().KeepIter() {
			if r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: snap, State: &inst.chip,
				Note: note, NoteAt: noteAt}); r.Dismiss != 0 {
				inst.board().Dismiss(r.Dismiss)
			}
		}
	}
	c.Separator().Send()
	// The drawer before the pane: a side panel claims its room from what is
	// left when it is added.
	inst.renderDefinition()
	if inst.pane == nil {
		// The board holds why, in the row above.
		c.Label("The notebook cannot be read live.").Wrap().Send()
		return nil
	}
	return inst.pane.Frame(ctx)
}

// renderDefinition draws the document beside the pane while the person has
// it open: the text the window runs, read-only.
func (inst *window) renderDefinition() {
	if !inst.defOpen {
		return
	}
	if inst.defDoc == nil {
		inst.defDoc = markdown.Parse(inst.def.Text)
	}
	if docheader.RenderDrawer(docheader.DrawerInput{Ids: inst.ids, ScopeKey: "definition", Body: func() {
		docheader.RenderDefinition(docheader.DefinitionInput{Provenance: inst.provenance(),
			Doc: markdown.Input{Ids: inst.ids, ScopeKey: "definition-doc", Doc: inst.defDoc}})
	}}).Close {
		inst.defOpen = false
	}
}

func (inst *window) setNote(note string) {
	inst.mu.Lock()
	inst.noteLocked(note)
	inst.mu.Unlock()
}

// noteLocked sets the note and when it was set; mu is held.
func (inst *window) noteLocked(note string) {
	inst.note, inst.noteAt = note, time.Now()
}

// openInNotebook asks the window host for a notebook window on the
// document. The request runs off the render goroutine; the note says what
// it came to.
func (inst *window) openInNotebook() (err error) {
	if inst.bus == nil {
		return app.RefuseOperation("this host gives the window no bus to open another window through")
	}
	// The document is named in its book, so the notebook window reads the
	// stored results beside it (ADR-0415 §SD5); the text goes along for a
	// host whose notebook window does not hold the book.
	cfg, err := buscodec.Encode(nblaunch.NotebookLaunch{Text: string(inst.def.Text), Name: inst.def.Slug + ".md", Book: inst.def.Book, Path: inst.def.Path})
	if err != nil {
		return err
	}
	inst.mu.Lock()
	if inst.busy {
		inst.mu.Unlock()
		return app.RefuseOperation("the notebook window is being opened")
	}
	inst.busy = true
	inst.noteLocked("opening the notebook window…")
	inst.mu.Unlock()
	bus, board := inst.bus, inst.board()
	started := inst.scope.Go(func(ctx context.Context) {
		_, oErr := windowopen.RequestOpen(ctx, bus, nblaunch.AppId, nblaunch.Kind, cfg)
		note := "opened in the notebook window, with the results the book stores"
		if oErr != nil {
			// The board is safe from this goroutine.
			note = ""
			board.Report(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: oErr,
				Message: "The notebook window was not opened: the window host did not answer the request."})
		}
		inst.mu.Lock()
		inst.busy = false
		inst.noteLocked(note)
		inst.mu.Unlock()
	})
	if !started {
		inst.mu.Lock()
		inst.busy = false
		inst.noteLocked("")
		inst.mu.Unlock()
		return app.RefuseOperation("the window is closing")
	}
	return nil
}
