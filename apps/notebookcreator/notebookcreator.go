package notebookcreator

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/notebook"
	nblaunch "github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/apps/notebookcreator/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The board's sources and codes (ADR-0413). A text that cannot be read is
// a condition of the draft; a hand-over that failed is an event of its
// gesture. The pane's runs publish under notebook's "live" source.
const (
	sourceDraft    = "draft"
	sourceHandOver = "handover"

	codeNotANotebook   = "not_a_notebook"
	codeHandOverFailed = "handover_failed"
	codeRevertFailed   = "revert_failed"
)

// viewE is which tab the window shows.
type viewE uint8

const (
	viewNotebook viewE = iota
	viewSource
	viewRevisions
	viewProblems
)

var viewNames = [...]string{viewNotebook: "notebook", viewSource: "source", viewRevisions: "revisions", viewProblems: "problems"}

func (inst viewE) String() string { return viewNames[inst] }

func viewOf(name string) (v viewE, ok bool) {
	i := slices.Index(viewNames[:], name)
	return viewE(max(i, 0)), i >= 0
}

// App is one draft's window. Its state is the render goroutine's, but for
// the hand-over's outcome, which lands under mu.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): what the window's own I/O runs
	// under.
	ioCtx context.Context
	ids   *c.WidgetIdStack
	bus   app.BusI
	log   zerolog.Logger
	scope *lifetime.Scope
	// ownScope says the scope is the window's own, as for a host that
	// hands none.
	ownScope bool

	d draft
	// r is the head's text read as a notebook; reading() gives it.
	r *reading
	// touched says the draft changed since the window was opened: what a
	// closed window keeps (ADR-0148 §SD4).
	touched bool

	// pane draws the draft and runs its records live. run stands in for
	// the server in a test; nil is the environment's.
	pane *notebook.EmbeddedPane
	run  mdnotebook.RunFunc
	// destination is the grant destination a run reaches; a test's own.
	destination func() string
	// pendingRun is a run asked for before the records were classified:
	// it starts once they are. runRefused is why the last such run did not
	// start.
	pendingRun bool
	runRefused string
	// polls counts the frames polled; seenEnded is the pane's count of
	// ended runs as of the last one, and landedAt the poll that saw it
	// move. A run settles a frame after it landed (settledRun).
	polls     uint64
	seenEnded uint64
	landedAt  uint64
	// held are the answers of the writes that have not settled, by caller:
	// a write settles once its text is drawn, over the last run's results
	// where it left the records (settleWrite). drawnAt is the last poll
	// in which such a drawing was under way.
	held    map[string]heldWrite
	heldAt  uint64
	drawnAt uint64
	// scrolls are the cells show_cell was asked for, by the call that
	// asked, until each settles (settleScroll).
	scrolls map[string]int32

	view viewE
	// raise asks the dock to show view on the next frame.
	raise bool
	// selected is the revision whose diff the Revisions tab shows, 0 for
	// none; diffOf memoises it.
	selected int
	diffKey  int
	diff     []linediff.Line
	// srcRev is the revision srcJob was built for, -1 before the first.
	srcRev int
	srcJob typed.RetainedFffiHolderTyped[c.CodeViewJobS]
	srcOk  bool

	phaseMachine *fsmview.Machine[phaseE]
	phaseChip    *fsmview.View[phaseE]

	// problems is the window's board; chip its part of the status row.
	problems *problems.Board
	chip     problemview.State

	// mu guards the hand-over's outcome, which lands off the frame.
	mu     sync.Mutex
	note   string
	noteAt time.Time
	busy   bool

	frameCtx app.FrameContextI
}

var _ app.AppI = (*App)(nil)
var _ app.WorkingsetComposerI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{ids: c.NewWidgetIdStack(), log: zerolog.Nop(), srcRev: -1, phaseMachine: newPhaseMachine(), destination: runDestination}
	inst.d.name = defaultName
	inst.problems = problems.NewBoard(AppId, 0, zerolog.Nop())
	return
}

func (inst *App) Manifest() (m app.Manifest) { return manifest }

// reading is the head's text read as a notebook, computed when the head
// moved.
func (inst *App) reading() *reading {
	n, text := inst.d.head()
	if inst.r == nil || inst.r.rev != n || inst.r.text != text {
		inst.r = read(n, text)
	}
	return inst.r
}

// headMoved takes a new head into the window: the pane is given its text,
// and the board says when it cannot be read. It reads the text once, in
// time linear in it, which a draft bounds at draftMaxBytes; the records'
// statements are parsed off the frame, by the pane.
func (inst *App) headMoved() {
	inst.touched = true
	inst.syncPane()
}

func (inst *App) syncPane() {
	r := inst.reading()
	if inst.pane == nil {
		return
	}
	err := inst.pane.SetText([]byte(r.text), nil)
	inst.problems.Check(sourceDraft, err, problems.Problem{Code: codeNotANotebook,
		Message: "The draft's text cannot be read as a notebook, so nothing of it is drawn. The Source tab shows it; an earlier revision can be reverted to."})
	// A run asked for the earlier text is not started for this one.
	if inst.pendingRun {
		inst.pendingRun, inst.runRefused = false, "the draft changed before its records were run"
	}
}

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ioCtx = app.ContextOf(ctx)
	inst.ids = ctx.Ids()
	inst.bus = ctx.Bus()
	inst.log = ctx.Log()
	if b := problems.Attach(ctx); b != nil {
		inst.problems = b
	}
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	inst.pane, err = notebook.NewEmbeddedDraft(notebook.EmbedConfig{Host: AppId, Key: "draft", OwnWindow: true, Catalog: true, Run: inst.run})
	if err != nil {
		return eh.Errorf("notebookcreator: build the pane: %w", err)
	}
	inst.pane.SetProblems(inst.problems, "")
	if err = inst.pane.Mount(ctx); err != nil {
		return eh.Errorf("notebookcreator: mount the pane: %w", err)
	}
	switch raw := ctx.LaunchConfig(); {
	case len(raw) > 0:
		// The host validated the claimed kind at the boundary, so a config
		// that does not decode is a defect: a failed mount, never an empty
		// draft in its place (ADR-0135 §SD4).
		cfg, dErr := buscodec.Decode[launchcfg.NotebookDraft](raw)
		if dErr != nil {
			return eh.Errorf("notebookcreator: decode launch config: %w", dErr)
		}
		if err = inst.open(cfg); err != nil {
			return eh.Errorf("notebookcreator: open the launch config's draft: %w", err)
		}
	case DraftSeed.Get() != "":
		if err = inst.open(launchcfg.NotebookDraft{Text: DraftSeed.Get()}); err != nil {
			return eh.Errorf("notebookcreator: open the seeded draft: %w", err)
		}
	}
	inst.syncPane()
	return nil
}

// open makes cfg's draft the window's.
func (inst *App) open(cfg launchcfg.NotebookDraft) (err error) {
	name := cfg.Name
	switch {
	case name == "":
		name = defaultName
	case !validName(name):
		return eh.Errorf("the draft's name %q is not lower-case letters, digits, - and _", name)
	}
	if len(cfg.Text) > draftMaxBytes {
		return eh.Errorf("the draft's text is %d bytes, over the %d a draft holds", len(cfg.Text), draftMaxBytes)
	}
	return inst.d.restore(name, cfg.Text, cfg.History)
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	if inst.pane != nil {
		err = inst.pane.Unmount(ctx)
	}
	if inst.ownScope && inst.scope != nil {
		inst.scope.Retire()
	}
	return
}

// ComposeWorkingset is the host's closing-edge hook (ADR-0148 §SD4): the
// launch config that opens this draft again, with the newest revisions that
// fit the host's bound on one,
// written only when the draft changed in this window.
func (inst *App) ComposeWorkingset() (cfg []byte, dirty bool, err error) {
	_, text := inst.d.head()
	if !inst.touched || (text == "" && len(inst.d.revs) == 0) {
		return nil, false, nil
	}
	// The envelope around the three fields is a few hundred bytes.
	history, err := inst.d.history(keptMaxBytes - len(text) - len(inst.d.name) - 512)
	if err != nil {
		return nil, false, err
	}
	cfg, err = buscodec.Encode(launchcfg.NotebookDraft{Text: text, Name: inst.d.name, History: history})
	if err != nil {
		return nil, false, eh.Errorf("notebookcreator: encode workingset: %w", err)
	}
	return cfg, true, nil
}

// startRun starts a run of the draft's records for call. An agent's run
// reaches the server the environment names, so its grant must list it
// (ADR-0269 §SD6); the check reads the grant the call carries and decides
// nothing of its own.
func (inst *App) startRun(call app.OperationCall) (err error) {
	if obo := call.OnBehalfOf; obo != nil {
		if dest := inst.destination(); dest != "" && !slices.Contains(obo.Destinations, dest) {
			return app.RefuseForDestinations("running the draft's records reads "+dest+", which the task's grant does not list", dest)
		}
	}
	r := inst.reading()
	switch {
	case r.text == "":
		return app.RefuseOperation(refuseEmpty)
	case r.nb == nil:
		return app.RefuseOperation(refuseNotRead)
	case inst.pendingRun:
		return app.RefuseOperation("a run is under way; wait for it to end")
	}
	inst.runRefused = ""
	if !inst.pane.Classified() {
		// The records are checked off the frame for whether they only
		// read; the run starts when that has landed (poll).
		inst.pendingRun = true
		return nil
	}
	return inst.pane.Run()
}

// runLandedAFrameAgo says the last run to end did so in an earlier frame
// than this one. Queries read a view the host takes before a frame's body,
// and a run lands in the body: a call that settled in the frame of the
// landing would have its caller's next query answered from the view
// before it, with no live reading in it.
func (inst *App) runLandedAFrameAgo() bool { return inst.polls > inst.landedAt }

// poll lands what ran off the frame; busy says something is under way.
func (inst *App) poll() (busy bool) {
	inst.polls++
	drawing := inst.pane.DrawingOver()
	busy = inst.pane.Poll()
	if drawing || inst.pane.DrawingOver() {
		// A frame follows the landing, in which the write settles.
		inst.drawnAt = inst.polls
		busy = true
	}
	// A write settles in the frame after the one it is drawn in.
	busy = busy || (len(inst.held) > 0 && inst.polls <= inst.heldAt+2)
	// A scroll is drawn over some frames, and show_cell settles after them.
	busy = busy || inst.pane.Scrolling()
	if _, ended := inst.pane.Runs(); ended != inst.seenEnded {
		// A frame follows, in which the run settles.
		inst.seenEnded, inst.landedAt = ended, inst.polls
		busy = true
	}
	if inst.pendingRun && inst.pane.Classified() {
		inst.pendingRun = false
		if err := inst.pane.Run(); err != nil {
			inst.runRefused = err.Error()
		}
		busy = true
	}
	inst.mu.Lock()
	busy = busy || inst.busy
	inst.mu.Unlock()
	return busy || inst.pendingRun
}

func (inst *App) showView(v viewE) {
	if inst.view != v {
		inst.view, inst.raise = v, true
	}
}

func (inst *App) handoverNote() string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.note
}

// noteLocked sets the outcome note and when it was set; mu is held.
func (inst *App) noteLocked(note string) { inst.note, inst.noteAt = note, time.Now() }

// openInNotebook asks the window host for a notebook window on the draft's
// text. The request runs off the render goroutine; the note says what it
// came to. The notebook window holds a copy from then on.
func (inst *App) openInNotebook() (err error) {
	head, text := inst.d.head()
	if text == "" {
		return app.RefuseOperation(refuseEmpty)
	}
	if inst.bus == nil {
		return app.RefuseOperation("this host gives the window no bus to open another window through")
	}
	cfg, err := buscodec.Encode(nblaunch.NotebookLaunch{Text: text, Name: inst.d.name + ".md"})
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
	bus, board := inst.bus, inst.problems
	started := inst.scope.Go(func(ctx context.Context) {
		_, oErr := windowopen.RequestOpen(ctx, bus, nblaunch.AppId, nblaunch.Kind, cfg)
		note := "opened revision " + strconv.Itoa(head) + " in the notebook window; collect it there to store its results"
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
