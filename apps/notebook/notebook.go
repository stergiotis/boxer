package notebook

import (
	"bytes"
	"context"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout/nowplaying"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/suggestions"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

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
	// id names the document in this window: the edits of one share it.
	id uint64
	// base is the text its origin holds, and edited says that text is not it.
	// handed says the text came with a launch or was begun here and is of no
	// snapshot, book or file: the window holds the only copy.
	base   []byte
	edited bool
	handed bool
	// titled says the name follows the notebook's title: one begun here.
	titled bool
	// sheet is the text with its revisions, marks and undo as it was left,
	// nil for a document that was not set aside; history is the revisions a
	// closed window kept.
	sheet   *sheet
	history string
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

// App is one window.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx context.Context
	ids   *c.WidgetIdStack
	bus   app.BusI
	// tiles fetches what lies under a cell drawn on a map (notebook_tiles.go).
	tiles *basemap.Tiles
	log   zerolog.Logger
	// frame is the frame being drawn, what a command clicked in a cell goes
	// to the catalog through; nil outside one.
	frame app.FrameContextI

	// The embedded play is built at the first use of the queries view,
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
	// innerSame remembers whether play's buffer differs from the notebook.
	innerSame sameMemo

	// doc is the document on screen. Its text, and nb and textKey, follow the
	// cells (syncDoc). docSeq is the last document id given out.
	doc     *document
	nb      *mdnotebook.Notebook
	textKey string
	docSeq  uint64
	// cells is the notebook on hand: its cells, who changed them, the results
	// and the runs (notebook_stack.go, notebook_desk.go).
	cells *cellStack
	// said is what the board was last told of the notebook.
	said saidOfNotebook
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

	// collect is the window's collection (notebook_collect.go); tasks is
	// where its work is a task. run and publish stand in for the server and
	// the store's write path in a test; nil takes the real ones.
	collect collectState
	tasks   task.TaskApiI
	run     mdnotebook.RunFunc
	rewrite mdnotebook.RewriteFunc
	publish func(ladingpublish.Request) (ladingpublish.Result, error)
	// destination is the grant destination a run's statements reach
	// (RunDestination), a field so a test can name one.
	destination func() string
	// sealedNames are the sealed tables the queries of sealedNamesOf name.
	sealedNames   []string
	sealedNamesOf string
	// pageSeal has the results on screen written into the notebook the page
	// is of.
	pageSeal bgjob.Keyed[*sealedText]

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
	// whose saves come back as the text (ADR-0365). It ends when the window turns to
	// another document.
	externalEdit externaledit.Editing

	// drafts is the notebooks closed windows left (notebook_drafts.go).
	drafts draftsState

	// handed is a text a launch carried for the snapshot being opened: put
	// in place of the snapshot's when it lands, as an edit of it.
	handed     string
	handedName string
	// handedHistory is the revisions that came with it.
	handedHistory string
	// scope is the window's lifetime, where a hand-over's round trip runs;
	// ownScope says the host gave none. handNote is what the last one came
	// to, handErr how it failed, both written off the frame under mu, and
	// handBusy that one is in flight.
	scope    *lifetime.Scope
	ownScope bool
	mu       sync.Mutex
	handNote string
	handErr  error
	// handFailed is the sentence for handErr.
	handFailed string
	handBusy   bool

	// phaseMachine mirrors where the notebook stands (notebook_machine.go)
	// and phaseChip shows it in the status row.
	phaseMachine *fsmview.Machine[phaseE]
	phaseChip    *fsmview.View[phaseE]

	// suggestedTo is what agents suggest to the window, nil without a host
	// that holds it (notebook_suggested.go).
	suggestedTo *suggestions.Window

	// player plays the notebook's recordings (notebook_recordings.go);
	// built at Mount, nil in a window that was not mounted.
	player *nowplaying.Player

	// touched says the person did something in the window: what makes its
	// workingset worth keeping (ADR-0148 §SD4).
	touched bool

	// problems is the window's problem board (ADR-0413), drawn by chip in
	// the status row; the notebook's runs publish on it too.
	problems *problems.Board
	chip     problemview.State
	// browseBadge is the state of the badge on the store's listing.
	browseBadge problemview.State

	// note is the outcome of the last gesture that succeeded and noteAt
	// when setNote set it; the status row's chip draws it alone over an
	// empty board, and after the chip while it is newer than every record.
	note   string
	noteAt time.Time
	// views are the dock's tabs and what each holds (notebook_views.go).
	views viewsState

	// agents is what the catalog remembers of calls that settle later, and
	// the memos what its queries read (notebook_ops.go).
	agents       agentCalls
	readMemo     readMemo
	resultMemo   *resultView
	resultMemoOf resultKey
	cellMemo     []CellInfo
	cellMemoOf   cellsKey

	// page is the Page tab: the notebook as one HTML page
	// (notebook_html.go).
	page pageState
}

var _ app.AppI = (*App)(nil)
var _ app.OperationsAppI = (*App)(nil)
var _ app.WorkingsetComposerI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{ids: c.NewWidgetIdStack(), phaseMachine: newPhaseMachine(), destination: RunDestination, views: newViews()}
	inst.open.SetDispose(func(o *opened) {
		if o != nil && o.store != nil {
			o.store.close()
		}
	})
	inst.collect.tier = defaultTier()
	inst.setCells(newCellStack(inst.ids, nil))
	// A window that is not mounted (a test) still has a board; Mount
	// replaces it with the instance's.
	inst.setBoard(problems.NewBoard(AppId, 0, zerolog.Nop()))
	return
}

// setCells makes cells the window's, with the window's ways to run, to say
// and to ask the server.
func (inst *App) setCells(cells *cellStack) {
	inst.cells = cells
	cells.ask = inst.runGesture
	cells.answer = inst.answerSuggested
	cells.say = inst.setNote
	cells.send = func() (run mdnotebook.RunFunc, rewrite mdnotebook.RewriteFunc) {
		if inst.run != nil {
			return inst.run, inst.rewrite
		}
		return serverSend(chclient.ConfigFromEnv(), string(AppId), inst.runId, inst.instanceKey, LiveMaxBytes)
	}
	cells.desk.changed = func(changed map[uint64]bool) {
		cells.cellsChanged(changed)
		inst.syncDoc()
	}
}

// setBoard makes b the window's board, and the one its runs publish on.
func (inst *App) setBoard(b *problems.Board) {
	inst.problems, inst.cells.board = b, b
}

// The board's sources and codes (ADR-0413 §SD2). The document, the notebook
// and the queries' buffer are conditions; the rest are events of a gesture.
const (
	sourceDocument = "document"
	sourceNotebook = "notebook"
	sourceTyping   = "typing"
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
	codeNotebookFaults     = "notebook_faults"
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
	codeDraftUnreadable    = "draft_unreadable"
	codeTypingLost         = "typing_lost"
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
	// The cells draw with the host's id stack.
	inst.setCells(newCellStack(inst.ids, inst.newClient()))
	inst.setBoard(problems.Attach(ctx))
	inst.suggestedTo = suggestions.Attach(ctx)
	if storage := ctx.Storage(); storage != nil {
		if _, none := storage.(*app.NoopStorage); !none {
			inst.drafts.storage = storage
		}
	}
	if inst.scope = ctx.Lifetime(); inst.scope == nil {
		// A host without a lifetime scope (a bare test context).
		inst.scope, inst.ownScope = lifetime.New(nil), true
	}
	inst.player = nowplaying.New(inst.bus, inst.scope.Go)
	inst.cells.tasks = inst.tasks
	inst.cells.view.Opts.Recordings = inst.recordings()
	inst.tiles = basemap.NewTiles(inst.bus, "notebook: maps in a cell")
	inst.cells.view.Opts.Basemap = inst.tiles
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
	inst.drafts.release()
	if inst.player != nil {
		inst.player.Stop()
	}
	inst.collect.job.Cancel()
	inst.browse.list.Close()
	inst.open.Close()
	inst.pageSeal.Close()
	inst.cells.close()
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
		return eb.Build().Str("sample", name).Errorf("no sample of that name: the samples are minimal, report, decisions, wind and renderers")
	}
	text, err := fs.ReadFile(samples.FS(), file)
	if err != nil {
		return
	}
	inst.dropOpening()
	inst.setDocument(&document{name: file, origin: "sample " + file, sample: strings.TrimSuffix(file, ".md"), text: text, fsys: samples.FS()})
	return
}

// setText puts text in place of the document's, as w's. A result whose query
// it changed stays on screen and says so. A text that is not a notebook is
// refused where one is open.
func (inst *App) setText(w writer, text []byte, note string) (changed bool, err error) {
	if inst.doc == nil {
		return false, app.RefuseOperation("no notebook is open")
	}
	if inst.nb == nil {
		// What is open could not be read: the new text is read in its place.
		if bytes.Equal(text, inst.doc.text) {
			return false, nil
		}
		doc := *inst.doc
		doc.text, doc.edited, doc.sheet = text, true, nil
		inst.show(&doc)
		inst.touched = true
		return true, nil
	}
	return inst.cells.changeText(w, string(text), note)
}

// syncDoc has the document follow the cells' text. A document is not changed
// in place: a job may be reading the one before.
func (inst *App) syncDoc() {
	inst.nb = inst.cells.nb
	if inst.doc == nil || string(inst.doc.text) == inst.cells.sheet.text() {
		return
	}
	doc := *inst.doc
	doc.text = []byte(inst.cells.sheet.text())
	doc.edited = !bytes.Equal(doc.text, doc.base)
	if name := nameOfTitle(inst.nb.Title); doc.titled && name != "" {
		doc.name = name
	}
	inst.doc = &doc
	inst.textKey = doc.origin + "\x00" + mdnotebook.BlobHash(doc.text)
	inst.touched = true
}

// nameOfTitle is a file name made of a notebook's title, "" for one of no
// letters.
func nameOfTitle(title string) (name string) {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		if len(name)+len(w) > 60 {
			break
		}
		if name != "" {
			name += "-"
		}
		name += w
	}
	if name != "" {
		name += ".md"
	}
	return
}

// rename calls the document by another file name, and no longer by its title.
func (inst *App) rename(name string) {
	if inst.doc.name == name {
		return
	}
	doc := *inst.doc
	doc.name, doc.titled = name, false
	inst.doc, inst.touched = &doc, true
}

// newNotebook begins a notebook of no origin.
func (inst *App) newNotebook() {
	inst.dropOpening()
	inst.browse.shown = false
	inst.setDocument(&document{name: "notebook.md", origin: "begun in this window", fsys: emptyFS{}, handed: true, titled: true})
}

// setDocument puts another document in the window: what was typed goes into
// the one before it, and what that one holds that nothing else holds is kept
// (notebook_kept.go).
func (inst *App) setDocument(doc *document) {
	if err := inst.settleTyping(); err != nil {
		inst.fail(sourceTyping, problems.Problem{Code: codeTypingLost, Cause: err,
			Message: "Another notebook was opened while a cell was being edited, and what was typed last could not be written into it."})
	}
	if doc.id == 0 {
		inst.docSeq++
		doc.id = inst.docSeq
	}
	inst.keepUnsaved(doc)
	inst.show(doc)
}

// settleTyping writes what the person typed, in a cell or in the source, into
// the notebook.
func (inst *App) settleTyping() (err error) {
	if inst.doc == nil {
		return nil
	}
	if inst.views.source.dirty() {
		text := inst.views.source.buf
		inst.views.source.drop()
		_, err = inst.setText(thePerson, []byte(text), "")
	}
	if inst.nb != nil && inst.cells.openKey() != 0 {
		if cErr := inst.cells.commit(); err == nil {
			err = cErr
		}
	}
	if inst.nb != nil {
		if cErr := inst.cells.settleConstant(); err == nil {
			err = cErr
		}
	}
	return
}

// show makes doc the window's document and reads its text.
func (inst *App) show(doc *document) {
	if inst.doc != nil && inst.doc.id != doc.id {
		// A text handed to the editor was the other document's, and so was
		// a recording that plays, and any mount the earlier document stored to.
		inst.externalEdit.End()
		inst.collect.mount = 0
		inst.views.changes = changesView{}
		if inst.player != nil {
			inst.player.Stop()
		}
	}
	if doc.base == nil && !doc.edited {
		doc.base = doc.text
	}
	inst.doc = doc
	inst.textKey = doc.origin + "\x00" + mdnotebook.BlobHash(doc.text)
	inst.problems.Clear(sourceRecords)
	inst.views.source.drop()
	inst.cells.storedAt = time.Time{}
	if doc.ref != nil {
		inst.cells.storedAt = doc.ref.snap
	}
	err := inst.cells.show(doc.name, string(doc.text), doc.history, doc.fsys)
	inst.problems.Check(sourceDocument, err, problems.Problem{Code: codeNotANotebook,
		Message: "The text could not be read as a notebook. Change it in the Source view, or open another one."})
	if err == nil && doc.sheet != nil {
		inst.cells.sheet = *doc.sheet
		doc.sheet = nil
	}
	inst.cells.reset()
	inst.nb = inst.cells.nb
	if inst.nb == nil {
		inst.views.show(viewSource)
	}
}

// setRecords writes a play buffer into the document's record cells
// (mdnotebook.SetRecords) and reports whether a statement changed.
func (inst *App) setRecords(w writer, sql string, sink string) (changed bool, err error) {
	if inst.doc == nil || inst.nb == nil {
		return false, app.RefuseOperation("no notebook is open")
	}
	text, err := mdnotebook.SetRecords(inst.nb, sql, sink)
	if err != nil {
		return false, app.RefuseOperation(err.Error())
	}
	return inst.setText(w, text, "")
}

// newClient is a client of the window's server, its statements marked as the
// window's.
func (inst *App) newClient() (client *play.Client) {
	c := chclient.ConfigFromEnv()
	client = play.NewClient(play.ClientConfig{URL: c.URL, User: c.User, Password: c.Password}, nil)
	client.SetStampIdentity(inst.runId, string(AppId), inst.instanceKey)
	return
}

// ensurePlay builds the embedded play at its first use and gives it the
// notebook's records as its buffer whenever the text changed.
func (inst *App) ensurePlay() {
	if inst.nb == nil {
		return
	}
	if inst.inner == nil && inst.innerFailedOf != inst.textKey {
		client := inst.newClient()
		sql, err := mdnotebook.Buffer(inst.nb)
		inst.problems.Check(sourceRecords, err, problems.Problem{Code: codeNoBuffer,
			Message: "Queries in play has nothing to show: it needs every query of the notebook to be readable. Mend the query the cause names."})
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
		sql, err := mdnotebook.Buffer(inst.nb)
		inst.problems.Check(sourceRecords, err, problems.Problem{Code: codeNoBuffer,
			Message: "Queries in play shows the queries as they were: it needs every query of the notebook to be readable. Mend the query the cause names."})
		if err == nil && sql != inst.inner.BufferSql() {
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
			inst.open.Invalidate()
			if inst.handed != "" {
				// The text that was handed over is still the document: it
				// is shown with no stored result.
				inst.setDocument(&document{name: inst.handedName, origin: "handed over as " + inst.handedName, text: []byte(inst.handed), fsys: emptyFS{}, handed: true, history: inst.handedHistory})
				inst.handed, inst.handedHistory = "", ""
			}
			// What was open stays open.
			if err != nil {
				inst.fail(sourceOpen, problems.Problem{Code: codeSnapshotUnreadable, Cause: err, Anchor: target.String(),
					Message: "The snapshot could not be opened; what was on screen stays. Check that the lading store is reachable and open it again."})
			}
		default:
			inst.opening = nil
			doc, sc := o.doc, o.store
			o.store = nil
			inst.open.Invalidate()
			if sc != nil {
				inst.stores = append(inst.stores, sc)
			}
			inst.setDocument(doc)
			inst.releaseStores()
			if inst.handed != "" {
				text, hist := inst.handed, inst.handedHistory
				inst.handed, inst.handedHistory = "", ""
				if hist != "" && inst.nb != nil {
					// The changes are of the text that was handed over: the
					// document is read as that one, over the snapshot's files.
					doc := *inst.doc
					doc.text, doc.edited, doc.history = []byte(text), text != string(doc.base), hist
					inst.show(&doc)
				} else if changed, tErr := inst.setText(thePerson, []byte(text), "handed over"); tErr != nil {
					inst.setDocument(&document{name: inst.handedName, origin: "handed over as " + inst.handedName, text: []byte(text), fsys: emptyFS{}, handed: true, history: hist})
				} else if changed {
					inst.setNote("The text that was handed over is shown over the snapshot's stored results.")
				}
			}
		}
	}
	inst.agents.polls++
	working := func() bool { return inst.nb != nil && (inst.cells.runBusy() || inst.cells.next != nil) }
	was := working()
	busy = inst.cells.poll()
	busy = inst.pollDrafts() || busy
	if was || working() {
		inst.agents.busyAt = inst.agents.polls
	}
	inst.tellBoard()
	return busy
}

// applyExternalSave commits a save returned from an external editor into the
// notebook text.
func (inst *App) applyExternalSave(text string) {
	changed, err := inst.setText(thePerson, []byte(text), "saved in the editor")
	switch {
	case err != nil:
		inst.setNote("The editor's save was not taken: " + errorBrief(err) + ".")
	case changed:
		inst.setNote("The editor's save is the notebook's text now.")
	}
}

// pollExternalEdit drains saves arriving from an active external editor session
// every frame, even when the Edit menu is closed.
func (inst *App) pollExternalEdit() {
	if inst.doc == nil || !inst.externalEdit.Active() {
		return
	}
	if text, replace := inst.externalEdit.Poll(string(inst.doc.text)); replace {
		inst.applyExternalSave(text)
	}
	if inst.externalEdit.Busy() {
		c.RequestRepaintAfter(0.5)
	}
}

// saidOfNotebook is what the board was told of the notebook, to tell it
// again only when that changed.
type saidOfNotebook struct {
	docId uint64
	text  string
	drawn *notebookview.Prepared
	load  int
}

// tellBoard publishes what is wrong with the notebook: what the text and its
// files disagree on, and what the results on screen do not answer. Each names
// its cell.
func (inst *App) tellBoard() {
	if inst.doc == nil || inst.nb == nil {
		if inst.said != (saidOfNotebook{}) {
			inst.said = saidOfNotebook{}
			inst.problems.Clear(sourceNotebook)
		}
		return
	}
	now := saidOfNotebook{docId: inst.doc.id, text: inst.textKey, drawn: inst.cells.view.Prepared(), load: len(inst.cells.stored.problems)}
	if now == inst.said {
		return
	}
	inst.said = now
	faults := inst.faults()
	if len(faults) == 0 {
		inst.problems.Clear(sourceNotebook)
		return
	}
	p := problems.Problem{Code: codeNotebookFaults, Severity: problems.SeverityWarning, Message: "The notebook has a problem: " + faults[0] + "."}
	if len(faults) > 1 {
		p.Message = "The notebook has " + strconv.Itoa(len(faults)) + " problems."
		p.Items = faults
	}
	inst.problems.Set(sourceNotebook, p)
}

// maxFaults bounds the problems of a notebook that are listed.
const maxFaults = 60

// faults are the notebook's problems in words, each with its cell.
func (inst *App) faults() (faults []string) {
	add := func(text string) {
		text = strings.TrimSuffix(text, ".")
		if len(faults) < maxFaults && !slices.Contains(faults, text) {
			faults = append(faults, text)
		}
	}
	for _, p := range inst.cells.view.Faults() {
		if p.Cell >= 0 && p.Cell < len(inst.nb.Cells) {
			add(cellTitle(inst.nb, p.Cell) + ": " + p.Text)
		} else {
			add(p.Text)
		}
	}
	for _, p := range inst.cells.stored.problems {
		add(p)
	}
	return
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.frame = ctx
	defer func() { inst.frame = nil }()
	inst.landCollect()
	inst.landHandOver()
	inst.pollExternalEdit()
	// Asked before the outcome is taken, so that a door that ends between the
	// two gets the frame that takes it.
	door := inst.doorBusy() != ""
	inst.landDoors()
	following := inst.drainFollow()
	inst.landPage(ctx)
	pollBusy := inst.poll()
	inst.mirrorPhase()
	if pollBusy || inst.cells.assist.Busy() || inst.collect.job.Running() || door || inst.doorBusy() != "" || inst.page.busy() || inst.isHandBusy() {
		c.RequestRepaint()
	} else if following {
		// A change on disk arrives with no input to wake the window.
		c.RequestRepaintAfter(followTickSecs)
	}
	inst.readSuggested()
	inst.renderStatus()
	if empty := inst.doc == nil && inst.opening == nil; empty {
		// An empty window reads in the order of the work: the ways in, then
		// the list one of them shows.
		// A dock with one pane, so that the window keeps its size when the
		// notebook takes the pane's place.
		for dock := range c.DockArea(inst.ids.PrepareStr("first")) {
			_ = dock.InitRoot(firstTab)
			dock.HideTabBarWhenAlone(firstTab)
			for range dock.Tab(firstTab, viewNotebook.label()) {
				inst.renderFirst(ctx)
				inst.renderBrowse(ctx)
				inst.renderDoorRow()
			}
		}
		return
	}
	inst.renderBrowse(ctx)
	inst.renderDoorRow()
	inst.renderCollect(ctx)
	inst.renderSwitcher(ctx)
	if inst.doc == nil {
		c.Label("Opening the notebook from the snapshot…").Send()
		return
	}
	return inst.renderViews(ctx)
}

// gesture runs a command of the catalog as the person, or directly where no
// host serves the catalog (a tour, a test): one path for a click and an
// agent (ADR-0269 §SD8).
func gesture[In any](ctx app.FrameContextI, op string, in In, direct func()) {
	if ctx == nil {
		direct()
		return
	}
	if _, gErr := appops.Gesture[In, appops.None](ctx, op, in); gErr != nil {
		direct()
	}
}

// runGesture has the named queries run as the person; none is every one that
// has no current result.
func (inst *App) runGesture(names ...string) {
	gesture(inst.frame, opRunLive, RunArgs{Queries: names}, func() {
		if err := inst.cells.desk.ask(names...); err != nil {
			inst.setNote("Nothing was run: " + errorBrief(err) + ".")
		}
	})
}

func weakLabel(s string) {
	for rt := range c.RichTextLabel(s) {
		rt.Weak()
	}
}

func countOf(n int, one string, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// openSampleGesture opens the sample name as the person.
func (inst *App) openSampleGesture(ctx app.FrameContextI, name string) {
	gesture(ctx, opOpenSample, OpenSampleArgs{Name: name}, func() {
		if oErr := inst.openSample(name); oErr != nil {
			inst.fail(sourceSample, problems.Problem{Code: codeSampleNotOpened, Cause: oErr, Message: "The sample was not opened."})
		}
	})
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
		c.Label("The lading store holds no markdown file. Storing the results of a notebook puts it there, and so does taking a folder of notebooks into the store.").Wrap().Send()
	default:
		line := itoa(uint64(len(l.files))) + " markdown files, the newest snapshot of each mount; one that holds a query is a notebook, and a click opens it"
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
