package notebook

import (
	"context"
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout/nowplaying"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/editexternally"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// faceE is which of the two ways the document is shown.
type faceE uint8

const (
	// faceRead is the cell stack over what the notebook stores.
	faceRead faceE = iota
	// faceRecords is the embedded play over the notebook's records.
	faceRecords
)

const (
	faceNameRead    = "read"
	faceNameRecords = "records"
)

func (inst faceE) String() string {
	if inst == faceRecords {
		return faceNameRecords
	}
	return faceNameRead
}

// playMaxHistory bounds the embedded play's result history.
const playMaxHistory = 25

// document is the notebook the window holds.
type document struct {
	// name is the notebook's file name and origin where it was opened from.
	name   string
	origin string
	text   []byte
	// fsys is the notebook's directory: where the blobs it names are found.
	fsys fs.FS
	// ref names the document in the lading store, nil for one that is not
	// of a snapshot; sample names the sample it is, "" for none.
	ref    *snapshotRef
	sample string
	// book names the document in a registered book of notebooks, nil for
	// one that is not committed (ADR-0415 §SD5).
	book *appbook.Ref
	// edited says the text is no longer the one that was opened: a buffer
	// was taken back into it. handed says the text came with a launch and
	// is of no snapshot, book or file: the window holds the only copy.
	edited bool
	handed bool
	// store is the connection a snapshot's files are read through, nil for
	// a document of no snapshot.
	store *storeConn
	// keptId and keptAt name the document among the ones set aside and say
	// when it was left; zero for one that never was (notebook_kept.go).
	keptId uint64
	keptAt time.Time
	// file is the file of several notebooks the document is one of, nil
	// for any other, and inFile its path in the file's snapshot: what the
	// switcher over the faces switches between (notebook_doors.go).
	file   *fileOpened
	inFile string
	// handle is the read handle of the file the document was opened from,
	// "" for none: the file followed while the document is on screen
	// (notebook_follow.go).
	handle string
}

// opened is a snapshot's notebook with the connection it was read through.
type opened struct {
	doc   *document
	store *storeConn
}

// reading is one text read and answered, off the render goroutine.
type reading struct {
	prepared *notebookview.Prepared
	check    notebookview.Check
}

// App is one window.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx context.Context
	ids   *c.WidgetIdStack
	bus   app.BusI
	log   zerolog.Logger
	face  faceE

	// The embedded play is built at the first use of the Records face,
	// from what Mount kept: the environment's endpoint binds late.
	runId       string
	instanceKey uint64
	inner       *play.PlayApp
	// innerFailedOf is the text whose records did not make a buffer, so
	// the embedded play is not tried again for it; the board says why.
	innerFailedOf string
	// innerOf is the text whose records the embedded play's buffer was last
	// given.
	innerOf string

	doc     *document
	nb      *mdnotebook.Notebook
	textKey string
	// fol is the file the document on screen was opened from, followed.
	fol followState

	// open is the lane a snapshot is opened on; stores are the connections
	// made on it, each handed over with its document and closed when no
	// document reads through it, the rest at Unmount.
	open    bgjob.Keyed[*opened]
	opening *snapshotRef
	stores  []*storeConn

	// kept is the edited documents another one took the place of
	// (notebook_kept.go).
	kept keptState

	// pane is the Read face: the cell stack over the stored reading or a
	// live one (notebook_live.go). check is the stored reading's check and
	// checked whether one has landed for the text on screen, mirrored from
	// the pane each frame.
	pane    *Pane
	check   notebookview.Check
	checked bool

	// collect is the window's collection (notebook_collect.go); tasks is
	// where its run is a task. run and publish stand in for the server and
	// the store's write path in a test; nil takes the real ones.
	collect collectState
	tasks   task.TaskApiI
	run     mdnotebook.RunFunc
	rewrite mdnotebook.RewriteFunc
	publish func(ladingpublish.Request) (ladingpublish.Result, error)
	// destination is the grant destination a run's statements reach
	// (RunDestination), a field so a test can name one.
	destination func() string

	// browse is the store's list a notebook is opened from, shown in the
	// window by a command of the Notebook menu: shown says it is open, seq
	// names the listing it wants, and list is the lane one is read on.
	browse struct {
		shown bool
		seq   uint64
		list  bgjob.Keyed[*listing]
	}

	// doors is the committed notebooks of the menu, the file of several
	// notebooks read last and the file door (notebook_doors.go).
	doors doorsState

	// externalEdit is the notebook's text handed to the host's editor app,
	// whose saves come back as the text (ADR-0365): how prose and
	// presentation cells are edited. It ends when the window turns to
	// another document.
	externalEdit externaledit.Editing

	// handed is a text a launch carried for the snapshot being opened: put
	// in place of the snapshot's when it lands, as an edit of it.
	handed     string
	handedName string
	// scope is the window's lifetime, where a hand-over's round trip runs;
	// ownScope says the host gave none. handNote is what the last one came
	// to, handErr how it failed, both written off the frame under mu, and
	// handBusy that one is in flight.
	scope    *lifetime.Scope
	ownScope bool
	mu       sync.Mutex
	handNote string
	handErr  error
	handBusy bool

	// phaseMachine mirrors where the notebook stands (notebook_machine.go)
	// and phaseChip shows it in the status row.
	phaseMachine *fsmview.Machine[phaseE]
	phaseChip    *fsmview.View[phaseE]

	// player plays the notebook's recordings (notebook_recordings.go);
	// built at Mount, nil in a window that was not mounted.
	player *nowplaying.Player

	// touched says the person did something in the window: what makes its
	// workingset worth keeping (ADR-0148 §SD4).
	touched bool

	// problems is the window's problem board (ADR-0413), drawn by chip in
	// the status row; the live pane publishes on it too.
	problems *problems.Board
	chip     problemview.State
	// browseBadge is the state of the badge on the store's listing.
	browseBadge problemview.State

	// note is the outcome of the last gesture that succeeded and noteAt
	// when setNote set it; the status row's chip draws it alone over an
	// empty board, and after the chip while it is newer than every record.
	note   string
	noteAt time.Time
	// faceRaise asks the dock to bring face's tab forward once.
	faceRaise bool

	// page is the Page tab: the notebook as one HTML page
	// (notebook_html.go).
	page pageState
}

var _ app.AppI = (*App)(nil)
var _ app.OperationsAppI = (*App)(nil)
var _ app.WorkingsetComposerI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{ids: c.NewWidgetIdStack(), phaseMachine: newPhaseMachine(), destination: RunDestination}
	inst.collect.tier = defaultTier()
	inst.pane = newPane(paneConfig{identity: string(AppId), scopeKey: "notebook", catalog: true, menus: true,
		run: func() mdnotebook.RunFunc { return inst.run }, rewrite: func() mdnotebook.RewriteFunc { return inst.rewrite }})
	// A window that is not mounted (a test) still has a board; Mount
	// replaces it with the instance's.
	inst.setBoard(problems.NewBoard(AppId, 0, zerolog.Nop()))
	return
}

// setBoard makes b the window's board and the live pane's.
func (inst *App) setBoard(b *problems.Board) {
	inst.problems = b
	inst.pane.setProblems(b, sourceLive, "")
}

// The board's sources and codes (ADR-0413 §SD2). The document and the
// records' buffer are conditions; the rest are events of a gesture.
const (
	sourceDocument = "document"
	sourceRecords  = "records"
	sourceOpen     = "snapshot"
	sourceCollect  = "collect"
	sourceHandOver = "handover"
	sourceTakeBack = "take_back"
	sourceSample   = "sample"
	sourceMount    = "mount"
	sourceListing  = "listing"
	sourceFileDoor = "file"

	// anchorBrowse is the panel that lists the store.
	anchorBrowse = "browse"

	codeNotANotebook       = "not_a_notebook"
	codeNoBuffer           = "records_no_buffer"
	codeSnapshotUnreadable = "snapshot_unreadable"
	codeCollectFailed      = "collect_failed"
	codeCollectCancelled   = "collect_cancelled"
	codeCollectRefused     = "collect_refused"
	codeHandOverFailed     = "handover_failed"
	codeNotTakenBack       = "not_taken_back"
	codeSampleNotOpened    = "sample_not_opened"
	codeMountFailed        = "mount_failed"
	codeStoreUnreadable    = "store_unreadable"
	codeBookUnreadable     = "book_unreadable"
	codeFileNotOpened      = "file_not_opened"
	codeNotExported        = "not_exported"
)

// setNote lands the outcome of a gesture for the status row; empty clears
// it.
func (inst *App) setNote(note string) {
	inst.note, inst.noteAt = note, time.Now()
}

// fail reports a gesture that did not do what was asked. The outcome note
// of an earlier one is let go, so it does not reappear once the event is
// dismissed.
func (inst *App) fail(source string, p problems.Problem) {
	inst.setNote("")
	inst.problems.Report(source, p)
}

// problemText is what source says as one line: its worst record's
// verbatim cause, else its sentence; "" when it says nothing.
func (inst *App) problemText(source string) (s string) {
	if e, ok := inst.problems.Snapshot().Source(source).Worst(); ok {
		s = e.CauseText
		if s == "" {
			s = e.Message
		}
	}
	return
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

// Operations serves the catalog for this window.
func (inst *App) Operations() (h app.OperationsHandlerI) { return ops.Bind(inst) }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ioCtx = app.ContextOf(ctx)
	inst.ids = ctx.Ids()
	inst.bus = ctx.Bus()
	inst.log = ctx.Log()
	inst.runId = ctx.RunId()
	inst.instanceKey = ctx.InstanceKey()
	inst.tasks = task.ForApp(ctx)
	inst.setBoard(problems.Attach(ctx))
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		// A host without a lifetime scope (a bare test context).
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	inst.player = nowplaying.New(inst.bus, inst.scope.Go)
	inst.pane.mount(ctx)
	inst.pane.recordings = inst.recordings()
	// A caller's launch config wins over the seeds, and a seed over a
	// restored workingset (ADR-0135 §SD7, ADR-0148 §SD5).
	file := seededFile.Load()
	seeded := SampleSeed.Get() != "" || SnapshotSeed.Get() != "" || file != nil
	if !(seeded && ctx.LaunchReason() == app.LaunchReasonRestore) {
		handed, hErr := inst.handOver(ctx.LaunchConfig())
		if handed || hErr != nil {
			return hErr
		}
	}
	switch {
	case SampleSeed.Get() != "":
		err = inst.openSample(SampleSeed.Get())
	case file != nil:
		// Landed on the first frame, as a file the door read is.
		inst.doors.trip.give(doorOpening, file)
	case SnapshotSeed.Get() != "":
		var ref snapshotRef
		if ref, err = parseSnapshotRef(SnapshotSeed.Get()); err == nil {
			inst.opening = &ref
		}
	}
	return
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	inst.stopFollow()
	inst.externalEdit.End()
	if inst.player != nil {
		inst.player.Stop()
	}
	inst.collect.job.Cancel()
	inst.browse.list.Close()
	inst.open.Close()
	inst.pane.close()
	inst.page.close()
	if inst.inner != nil {
		inst.inner.Close()
		inst.inner = nil
	}
	for _, sc := range inst.stores {
		sc.close()
	}
	inst.stores = nil
	if inst.ownScope && inst.scope != nil {
		inst.scope.Retire()
	}
	return
}

// sampleFile is the sample's file for a name given with or without `.md`.
func sampleFile(name string) (file string, found bool) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".md")
	for _, f := range samples.Names() {
		if strings.TrimSuffix(f, ".md") == name {
			return f, true
		}
	}
	return "", false
}

// openSample makes a sample the window's document.
func (inst *App) openSample(name string) (err error) {
	file, found := sampleFile(name)
	if !found {
		return eb.Build().Str("sample", name).Errorf("no sample of that name: the samples are minimal, report and renderers")
	}
	text, err := fs.ReadFile(samples.FS(), file)
	if err != nil {
		return
	}
	inst.dropOpening()
	inst.setDocument(&document{name: file, origin: "sample " + file, sample: strings.TrimSuffix(file, ".md"), text: text, fsys: samples.FS()})
	return
}

// setText puts text in place of the document's, as an edit of it: the
// records it changed are stale until the notebook is collected.
func (inst *App) setText(text []byte) (changed bool) {
	if inst.doc == nil || string(text) == string(inst.doc.text) {
		return false
	}
	doc := *inst.doc
	doc.text, doc.edited = text, true
	inst.show(&doc)
	inst.touched = true
	return true
}

// setDocument puts another document in the window: what the one before it
// holds that nothing else holds is kept (notebook_kept.go).
func (inst *App) setDocument(doc *document) {
	inst.keepUnsaved(doc)
	inst.show(doc)
}

// show makes doc the window's document and reads its text.
func (inst *App) show(doc *document) {
	if inst.doc != nil && inst.doc.origin != doc.origin {
		// A text handed to the editor was the other document's, and so was
		// a recording that plays.
		inst.externalEdit.End()
		if inst.player != nil {
			inst.player.Stop()
		}
	}
	inst.doc = doc
	inst.nb = nil
	inst.checked, inst.check = false, notebookview.Check{}
	inst.textKey = doc.origin + "\x00" + mdnotebook.BlobHash(doc.text)
	inst.problems.Clear(sourceRecords)
	nb, err := mdnotebook.Read(doc.text)
	inst.problems.Check(sourceDocument, err, problems.Problem{Code: codeNotANotebook,
		Message: "The text could not be read as a notebook, so nothing of it is shown. Fix the text and open it again."})
	if err != nil {
		inst.pane.setDocument(nil, nil, inst.textKey)
		return
	}
	inst.nb = nb
	inst.pane.setDocument(nb, doc.fsys, inst.textKey)
}

// setRecords writes a play buffer into the document's record cells
// (mdnotebook.SetRecords) and reports how many statements changed.
func (inst *App) setRecords(sql string, sink string) (changed bool, err error) {
	if inst.doc == nil || inst.nb == nil {
		return false, app.RefuseOperation("no notebook is open")
	}
	text, err := mdnotebook.SetRecords(inst.nb, sql, sink)
	if err != nil {
		return false, app.RefuseOperation(err.Error())
	}
	return inst.setText(text), nil
}

// records are the notebook's record names, in document order.
func (inst *App) records() (names []string) {
	if inst.nb == nil {
		return
	}
	for i := range inst.nb.Cells {
		if cell := &inst.nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord {
			names = append(names, cell.Name)
		}
	}
	return
}

// ensurePlay builds the embedded play at its first use and gives it the
// notebook's records as its buffer whenever the text changed.
func (inst *App) ensurePlay() {
	if inst.nb == nil {
		return
	}
	if inst.inner == nil && inst.innerFailedOf != inst.textKey {
		client := play.NewClient(play.ClientConfig{
			URL:      clickhouseenv.URL.Get(),
			User:     clickhouseenv.User.Get(),
			Password: clickhouseenv.Password.Get(),
		}, nil)
		client.SetStampIdentity(inst.runId, string(AppId), inst.instanceKey)
		sql, err := mdnotebook.Buffer(inst.nb)
		inst.problems.Check(sourceRecords, err, problems.Problem{Code: codeNoBuffer,
			Message: "The notebook's records do not make a play buffer, so the Records face has nothing to show. Fix the record the cause names."})
		if err != nil {
			inst.innerFailedOf = inst.textKey
			return
		}
		inst.inner = play.NewLivePlayApp(client, sql, playMaxHistory, nil)
		// The embedded play's records are the window's too.
		inst.inner.SetProblems(inst.problems)
		// The notebook's status row draws the chip over that board.
		inst.inner.SetProblemsChipHidden(true)
		// The buffer is the notebook's: opening and keeping it are the
		// window's own commands.
		inst.inner.SetBufferHosted(true)
		// nil storage: the buffer is the notebook's, not a draft play keeps.
		inst.inner.SetCapabilities(inst.scope.TailContext(), inst.bus, nil, inst.log)
		inst.innerOf = inst.textKey
		return
	}
	if inst.inner != nil && inst.innerOf != inst.textKey {
		inst.innerOf = inst.textKey
		if sql, err := mdnotebook.Buffer(inst.nb); err == nil && sql != inst.inner.BufferSql() {
			inst.inner.ReplaceSql(sql)
		}
	}
}

// poll lands what the lanes finished and starts what the frame needs; busy
// says a lane is still at work.
func (inst *App) poll() (busy bool) {
	if ref := inst.opening; ref != nil {
		target := *ref
		o, done, err, opening := inst.open.Demand(target.String(), func(ctx context.Context) (*opened, error) {
			sc, cErr := connectLading(ctx)
			if cErr != nil {
				return nil, cErr
			}
			doc, oErr := sc.open(target)
			if oErr != nil {
				sc.close()
				return nil, oErr
			}
			return &opened{doc: doc, store: sc}, nil
		})
		switch {
		case opening || !done:
			return true
		case err != nil || o == nil:
			inst.opening = nil
			if inst.handed != "" {
				// The text that was handed over is still the document: it
				// is shown with no stored result.
				inst.setDocument(&document{name: inst.handedName, origin: "handed over as " + inst.handedName, text: []byte(inst.handed), fsys: emptyFS{}, handed: true})
				inst.handed = ""
			}
			// What was open stays open.
			if err != nil {
				inst.fail(sourceOpen, problems.Problem{Code: codeSnapshotUnreadable, Cause: err, Anchor: target.String(),
					Message: "The snapshot could not be opened; what was on screen stays. Check that the lading store is reachable and open it again."})
			}
		default:
			inst.opening = nil
			inst.stores = append(inst.stores, o.store)
			inst.setDocument(o.doc)
			inst.releaseStores()
			if inst.handed != "" {
				if inst.setText([]byte(inst.handed)) {
					inst.setNote("the text that was handed over is shown over the snapshot's stored results; what it changed is not stored until the notebook is collected")
				}
				inst.handed = ""
			}
		}
	}
	busy = inst.pane.poll()
	inst.check, inst.checked = inst.pane.storedCheck, inst.pane.storedChecked
	return busy
}

const (
	labelRead      = "Read"
	labelRecords   = "Records"
	labelTakeBack  = "Take the buffer back"
	labelCollect   = "Collect…"
	labelCollectGo = "Collect and publish"
	tipCollect     = "Run every record once on the server and publish the notebook with its stored results as a new snapshot. Asks for the confidentiality tier first."
	tipTier        = "The tier is your statement of how confidential the stored results are: the window cannot know what the records read. The store refuses a tier above its ceiling."
	tipTakeBack    = "Write the buffer's statements into the notebook's record cells. Prose and presentation cells are kept. A record whose statement changed is stale until the notebook is collected."
)

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.landCollect()
	inst.landHandOver()
	// Asked before the outcome is taken, so that a door that ends between the
	// two gets the frame that takes it.
	door := inst.doorBusy() != ""
	inst.landDoors()
	following := inst.drainFollow()
	inst.landPage(ctx)
	inst.mirrorPhase()
	if inst.poll() || inst.collect.job.Running() || door || inst.doorBusy() != "" || inst.page.busy() {
		c.RequestRepaint()
	} else if following {
		// A change on disk arrives with no input to wake the window.
		c.RequestRepaintAfter(followTickSecs)
	}
	inst.renderStatus(ctx)
	if empty := inst.doc == nil && inst.opening == nil; empty {
		// An empty window reads in the order of the work: the ways in, then
		// the list one of them shows.
		inst.renderEmpty(ctx)
		inst.renderBrowse(ctx)
		inst.renderDoorRow()
		return
	}
	inst.renderBrowse(ctx)
	inst.renderDoorRow()
	inst.renderCollect(ctx)
	inst.renderSwitcher(ctx)
	switch {
	case inst.doc == nil:
		c.Label("Opening the notebook from the snapshot…").Send()
	case inst.nb == nil:
		// The board holds why, in the status row.
		c.Label("The text could not be read as a notebook.").Wrap().Send()
	default:
		err = inst.renderFaces(ctx)
	}
	return
}

// The dock's tabs: the two faces of the document (keelson-ux C1, a switch
// between views is the dock's), and the page it is exported as, a tab that
// opens and closes.
const (
	dockTabRead uint64 = iota + 1
	dockTabRecords
	dockTabPage
)

// renderFaces draws the two faces as the dock's tabs. The face the window
// holds follows the tab on screen; show_face, an agent's call, brings its
// tab forward once.
func (inst *App) renderFaces(ctx app.FrameContextI) (err error) {
	for dock := range c.DockArea(inst.ids.PrepareStr("faces")) {
		dock.InitRoot(dockTabRead, dockTabRecords, dockTabPage)
		raise := inst.faceRaise
		pg := &inst.page
		if pg.shown && dock.CloseRequested(dockTabPage) {
			pg.close()
		}
		switch {
		case pg.wantsFront():
			dock.ActivateTab(dockTabPage)
		case raise:
			tab := dockTabRead
			if inst.face == faceRecords {
				tab = dockTabRecords
			}
			dock.ActivateTab(tab)
		}
		inst.faceRaise = false
		for range dock.Tab(dockTabRead, labelRead) {
			if !raise {
				inst.face = faceRead
			}
			inst.pane.renderBody()
		}
		for range dock.Tab(dockTabRecords, labelRecords) {
			if !raise {
				inst.face = faceRecords
			}
			err = inst.renderRecords(ctx)
		}
		if pg.shown {
			dock.Closable(dockTabPage)
			// The tab scrolls its page itself, and not at all while it
			// shows one cell alone.
			for range dock.TabNoScroll(dockTabPage, labelPage) {
				for range c.IdScope(inst.ids.PrepareStr("page-tab")) {
					inst.renderPage(ctx)
				}
			}
		}
	}
	return
}

// showFace makes face the window's face and brings its tab forward.
func (inst *App) showFace(face faceE) {
	inst.face, inst.faceRaise = face, true
}

// gesture runs a command of the catalog as the person, or directly where no
// host serves the catalog (a tour, a test): one path for a click and an
// agent (ADR-0269 §SD8).
func gesture[In any](ctx app.FrameContextI, op string, in In, direct func()) {
	if _, gErr := appops.Gesture[In, appops.None](ctx, op, in); gErr != nil {
		direct()
	}
}

// RenderMenus are the window's menus, in the menu bar the host draws: the
// document's commands under Notebook, how the Read face draws it under View
// (keelson-ux C1, rare commands are the menu bar's). Every item is listed in
// every state; one that does not apply is greyed with the reason in its
// hover (C4).
func (inst *App) RenderMenus(ctx app.FrameContextI) {
	for range c.MenuButton(atomsMenuNotebook).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-notebook")) {
			inst.renderNotebookMenu(ctx)
		}
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("menu-view")) {
			inst.pane.renderViewMenu(inst.nb != nil)
		}
	}
}

var (
	atomsMenuNotebook = c.Atoms().Text("Notebook").Keep()
	atomsMenuView     = c.Atoms().Text("View").Keep()
)

// menuItem draws one command of a menu, greyed with why in its hover when
// why is not ""; it says whether the command was chosen.
func (inst *App) menuItem(key string, label string, tip string, why string) (chosen bool) {
	return menuItem(inst.ids, key, label, tip, why)
}

func menuItem(ids *c.WidgetIdStack, key string, label string, tip string, why string) (chosen bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		chosen = c.Button(ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

const whyNoNotebook = "No notebook is open."

func (inst *App) renderNotebookMenu(ctx app.FrameContextI) {
	inst.renderOpenMenu(ctx)
	c.Separator().Send()
	inst.renderEditMenuItem()
	// The other way to keep a notebook: one file, with what it names.
	why := ""
	label := labelExport
	switch {
	case inst.nb == nil:
		why = whyNoNotebook
	case inst.bus == nil:
		why = "Export needs a host."
	case inst.doorBusy() == doorExporting:
		label, why = labelExporting, whyDoorExports
	case inst.doorBusy() != "":
		why = whyDoorOpens
	}
	if inst.menuItem("export", label, tipExport, why) {
		inst.exportFile()
	}
	why = ""
	if inst.nb == nil {
		why = whyNoNotebook
	}
	if inst.menuItem("export-html", labelExportHTML, tipExportHTML, why) {
		inst.showPage()
	}
	c.Separator().Send()
	why = ""
	switch {
	case inst.nb == nil:
		why = whyNoNotebook
	case inst.collect.job.Running():
		why = "The notebook is being collected."
	case inst.collect.armed:
		why = "The collection waits for its tier, above the notebook."
	}
	if inst.menuItem("collect", labelCollect, tipCollect, why) {
		inst.collect.armed = true
	}
}

// renderEditMenuItem is the way to edit the text: the host's editor app
// where it registers one (ADR-0365), else the hand-over to mdedit.
func (inst *App) renderEditMenuItem() {
	if _, ok := externaledit.Editor(); ok && inst.doc != nil && inst.bus != nil {
		if r := editexternally.Render(editexternally.Input{
			Ids: inst.ids, ScopeKey: "editExternally", Editing: &inst.externalEdit, Bus: inst.bus, BusCtx: inst.scope.TailContext(),
			Name: inst.doc.name, Text: string(inst.doc.text), Disabled: inst.collect.job.Running(),
		}); r.Replace {
			if inst.setText([]byte(r.Text)) {
				inst.setNote("the editor's save is the notebook's text; what it changed is not stored until the notebook is collected")
			}
		}
		return
	}
	if inst.doc == nil || inst.bus == nil {
		why := whyNoNotebook
		if inst.doc != nil {
			why = "Editing the text needs a host."
		}
		_ = inst.menuItem("editInMdedit", labelEditInMdedit, tipEditInMdedit, why)
		return
	}
	inst.renderEditInMdedit()
}

// renderTakeBack is the Records face's own command, above the play it
// takes the buffer from.
func (inst *App) renderTakeBack(ctx app.FrameContextI) {
	for range c.HorizontalTop().KeepIter() {
		if c.Button(inst.ids.PrepareStr("takeBack"), c.Atoms().Text(labelTakeBack).Keep()).HoverText(tipTakeBack).
			SendResp().HasPrimaryClicked() {
			sql := inst.inner.BufferSql()
			gesture(ctx, opSetRecords, SetRecordsArgs{Sql: sql}, func() { inst.takeBack(sql) })
		}
		weakLabel("Edit the records here; taking the buffer back writes them into the notebook's text.")
	}
}

// openSampleGesture opens the sample name as the person.
func (inst *App) openSampleGesture(ctx app.FrameContextI, name string) {
	gesture(ctx, opOpenSample, OpenSampleArgs{Name: name}, func() {
		if oErr := inst.openSample(name); oErr != nil {
			inst.fail(sourceSample, problems.Problem{Code: codeSampleNotOpened, Cause: oErr, Message: "The sample was not opened."})
		}
	})
}

func weakLabel(s string) {
	for rt := range c.RichTextLabel(s) {
		rt.Weak()
	}
}

// renderCollect draws the confirmation of a collection, where the person
// states the tier, and the row of a running one.
func (inst *App) renderCollect(ctx app.FrameContextI) {
	cs := &inst.collect
	if cs.job.Running() {
		bgjobrow.Render(bgjobrow.Input{Job: &cs.job, Ids: inst.ids, ScopeKey: "collectJob", Cancel: true, Title: "Collecting", RateUnit: "records"})
		return
	}
	if !cs.armed || inst.nb == nil {
		return
	}
	reason := inst.collectable()
	follows := []string{"Collecting runs the " + itoa(uint64(len(inst.records()))) + " records on the server and publishes the notebook with its stored results to the lading store, " +
		"where everyone who reads the store reads them."}
	var notes []decision.Note
	if inst.bufferDiffers() {
		notes = append(notes, decision.Note{Tone: styletokens.ToneWarning,
			Text: "The Records face holds statements the text does not: collection runs the text. Take the buffer back first to collect what is in the buffer."})
	}
	r := decision.Render(decision.Input{Ids: inst.ids, ScopeKey: "collect", Origin: decision.OriginConfirm,
		Title: "How confidential is what the records read?", Subject: inst.doc.name, Follows: follows, Notes: notes,
		Form: func() {
			bar := selector.Segmented(inst.ids, "tier", &cs.tier)
			for _, tier := range collectTiers {
				bar = bar.OptionIcon(tier, "", tier.String(), tipTier)
			}
			bar.Send()
		},
		Options: []decision.Option{
			{Key: "collect", Label: labelCollectGo, Role: decision.RoleAffirm, Tooltip: tipCollect, Disabled: reason != "", Why: notCollected(reason)},
			{Key: "cancel", Label: "Cancel", Role: decision.RoleDecline},
		}})
	switch r.Chosen {
	case "collect":
		tier := cs.tier
		gesture(ctx, opCollectNotebook, CollectArgs{Tier: tier.String()}, func() {
			if sErr := inst.startCollect(tier); sErr != nil {
				inst.fail(sourceCollect, problems.Problem{Code: codeCollectRefused, Message: "Not collected: " + sErr.Error() + "."})
			}
		})
	case "cancel":
		cs.armed = false
	}
}

// notCollected is why a collection cannot start, as a sentence; "" for
// none.
func notCollected(reason string) string {
	if reason == "" {
		return ""
	}
	return "Not collected: " + reason + "."
}

// openSnapshot makes the window open the notebook ref names; the read runs
// on a lane and lands in a later frame.
func (inst *App) openSnapshot(ref snapshotRef) {
	if cur := inst.opening; cur == nil || cur.String() != ref.String() {
		inst.dropOpening()
	}
	inst.opening = &ref
	inst.touched = true
	inst.browse.shown = false
	inst.setNote("opening " + ref.String())
}

// renderBrowse draws the list a command of the Notebook menu shows: the
// notebooks the lading store holds.
func (inst *App) renderBrowse(ctx app.FrameContextI) {
	b := &inst.browse
	if !b.shown {
		return
	}
	// The list's head: what it lists, and the commands that belong to it.
	for range c.Horizontal().KeepIter() {
		r := docdoors.RenderListHead(docdoors.ListHeadInput{Ids: inst.ids, ScopeKey: "doors", Title: titleStoredList, Refresh: true})
		if r.Refresh {
			b.seq++
		}
		if r.Close {
			b.shown = false
			// The listing is no longer on screen, nor what it came to.
			inst.problems.Clear(sourceListing)
		}
		if r := problemview.RenderBadge(problemview.Input{Ids: inst.ids, ScopeKey: "browseProblems", Problems: inst.problems.Snapshot(),
			State: &inst.browseBadge, Anchor: anchorBrowse, Title: "Open from the lading store"}); r.Dismiss != 0 {
			inst.problems.Dismiss(r.Dismiss)
		}
	}
	inst.renderStored(ctx)
	c.Separator().Send()
}

// renderStored lists the lading store's markdown files, the newest
// snapshot of each mount. The store is asked only while this list is the
// one shown.
func (inst *App) renderStored(ctx app.FrameContextI) {
	b := &inst.browse
	l, done, err, busy := b.list.Demand(itoa(b.seq), func(ctx context.Context) (*listing, error) {
		sc, cErr := connectLading(ctx)
		if cErr != nil {
			return nil, cErr
		}
		defer sc.close()
		return sc.list(ctx)
	})
	if done && !busy {
		inst.problems.Check(sourceListing, err, problems.Problem{Code: codeStoreUnreadable, Anchor: anchorBrowse,
			Message: "The lading store could not be listed. Check that it is reachable and press Refresh."})
	}
	switch {
	case busy || !done:
		c.RequestRepaint()
		c.Label("Reading the lading store…").Send()
	case err != nil:
		c.Label("The lading store could not be read; the badge above says why. Refresh tries again.").Wrap().Send()
	case l == nil || len(l.files) == 0:
		c.Label("The lading store holds no markdown file. Collecting a notebook puts it there, and so does taking a folder of notebooks into the store.").Wrap().Send()
	default:
		line := itoa(uint64(len(l.files))) + " markdown files, the newest snapshot of each mount; one that holds a record is a notebook, and a click opens it"
		if l.truncated {
			line = "the first " + line + " (the store holds more)"
		}
		rows := make([]docdoors.Row, 0, len(l.files))
		for i := range l.files {
			f := l.files[i]
			rows = append(rows, docdoors.Row{Title: f.mount + " · " + f.ref.path, Detail: "snapshot of " + f.ref.snap.UTC().Format("2006-01-02 15:04") + " UTC"})
		}
		if r := docdoors.RenderList(docdoors.ListInput{Ids: inst.ids, ScopeKey: "stored", Count: line, Rows: rows}); r.Picked {
			ref := l.files[r.Row].ref
			gesture(ctx, opOpenSnapshot, OpenSnapshotArgs{Snapshot: ref.String()}, func() { inst.openSnapshot(ref) })
		}
	}
}

// bufferDiffers says the embedded play's buffer would change the text if
// it were taken back. Asked while the confirmation of a collection is
// open, where the answer matters: collection runs the text.
func (inst *App) bufferDiffers() bool {
	if inst.inner == nil || inst.nb == nil || inst.doc == nil {
		return false
	}
	text, err := mdnotebook.SetRecords(inst.nb, inst.inner.BufferSql(), "")
	// A buffer the text cannot take is one the person is still working on.
	return err != nil || string(text) != string(inst.doc.text)
}

// collectTiers are the tiers the confirmation offers, lowest first.
var collectTiers = []agentrun.TierE{agentrun.TierClear, agentrun.TierGreen, agentrun.TierAmber, agentrun.TierAmberStrict, agentrun.TierRed}

// takeBack is the person's take-back where no host serves the catalog.
func (inst *App) takeBack(sql string) {
	changed, err := inst.setRecords(sql, "")
	inst.noteTakeBack(changed, err)
}

func (inst *App) noteTakeBack(changed bool, err error) {
	switch {
	case err != nil:
		inst.fail(sourceTakeBack, problems.Problem{Code: codeNotTakenBack, Cause: err,
			Message: "The buffer was not taken back into the text; the cause names the record. Change the buffer and take it back again."})
	case changed:
		inst.setNote("the buffer's statements are in the text; the records they changed are stale until the notebook is collected")
	default:
		inst.setNote("the buffer holds the notebook's statements as they are; nothing changed")
	}
}

func (inst *App) renderStatus(ctx app.FrameContextI) {
	for range c.HorizontalTop().KeepIter() {
		inst.renderPhase()
		if inst.doc != nil {
			if inst.doc.edited {
				badge.New(inst.ids.PrepareStr("edited"), "edited").Tone(badge.ToneWarning).
					Tooltip("The text is no longer the one that was opened: a buffer was taken back into it.").Send()
			}
			c.Label(inst.doc.origin).Send()
			if inst.checked {
				c.Label(checkLine(inst.records(), inst.check)).Send()
			}
			if inst.nb != nil {
				inst.pane.renderReading(ctx)
			}
		}
	}
	inst.pane.renderRunRow()
	// The board's chip and the outcome of the last gesture (ADR-0413
	// §SD5): the note alone over an empty board, after the chip while it is
	// the newer.
	if snap := inst.problems.Snapshot(); !snap.Empty() || inst.note != "" {
		for range c.HorizontalTop().KeepIter() {
			if r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "notebook-problems", Problems: snap, State: &inst.chip,
				Note: inst.note, NoteAt: inst.noteAt}); r.Dismiss != 0 {
				inst.problems.Dismiss(r.Dismiss)
			}
		}
	}
}

// checkLine is the check in one line: what a scene reads.
// It counts the records and names only what stands between the notebook
// and being sealed.
func checkLine(records []string, ck notebookview.Check) (s string) {
	s = countOf(len(records), "record", "records")
	for _, part := range []struct {
		n         int
		one, many string
	}{
		{len(ck.Problems), "problem", "problems"},
		{len(ck.Stale) + len(ck.Derived), "stale", "stale"},
		{len(ck.Refused), "cell refused", "cells refused"},
	} {
		if part.n > 0 {
			s += " · " + countOf(part.n, part.one, part.many)
		}
	}
	return
}

func countOf(n int, one string, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// renderEmpty is the window with nothing open: what a notebook is, and the
// ways in the person most likely wants, each also an item of the Notebook
// menu, which lists them all.
func (inst *App) renderEmpty(ctx app.FrameContextI) {
	c.Label("No notebook is open.").Send()
	weakLabel("A notebook is a report that keeps its query results beside its text. Open one from a file or from the lading store, or start with a sample; the Notebook menu lists every way in.")
	why := inst.fileWhy()
	busy := inst.doorBusy() == doorOpening
	for range c.Horizontal().KeepIter() {
		label := docdoors.LabelOpenFile
		if busy {
			label = docdoors.LabelOpenFileBusy
		}
		for range c.EnabledUi(why == "" && !busy).KeepIter() {
			if c.Button(inst.ids.PrepareStr("emptyOpenFile"), c.Atoms().Text(label).Keep()).Kind(c.ButtonKindPrimary).HoverText(tipFile).
				SendResp().HasPrimaryClicked() && why == "" && !busy {
				inst.openFile()
			}
		}
		if c.Button(inst.ids.PrepareStr("emptyOpenStored"), c.Atoms().Text(docdoors.LabelOpenStored).Keep()).HoverText(tipStored).
			SendResp().HasPrimaryClicked() {
			inst.showStored()
		}
		if c.Button(inst.ids.PrepareStr("emptyOpenSample"), c.Atoms().Text(labelSampleOne).Keep()).Kind(c.ButtonKindTertiary).HoverText(tipSampleReport).
			SendResp().HasPrimaryClicked() {
			inst.openSampleGesture(ctx, emptySample)
		}
	}
	if why != "" {
		// Why the first button is greyed, beside it.
		weakLabel(why + " A file cannot be opened here.")
	}
}

// statementModes are whether the Read face shows a cell's statement: the
// notebook, or the report.
var statementModes = []struct {
	label string
	value notebookview.StatementsE
}{
	{"shown", notebookview.StatementsShown},
	{"hidden", notebookview.StatementsHidden},
}

func (inst *App) renderRecords(ctx app.FrameContextI) (err error) {
	inst.ensurePlay()
	if inst.inner == nil {
		// The board holds why, in the status row.
		c.Label("The notebook's records do not make a buffer.").Wrap().Send()
		return
	}
	inst.renderTakeBack(ctx)
	return inst.inner.Frame(ctx)
}
