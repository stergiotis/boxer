// Package appcenter is the app center window (ADR-0260): the registered apps
// on the left, and one page per app on the right, assembled from the
// introspection tables that name it — what its windows hold, what it keeps,
// what it did this run, which jobs, datasets and model calls are its, how
// much of its code ran, and which ADRs its code cites. Its other tab, Running
// (ADR-0348), lists every open window, what it costs the render loop, and the
// tasks it owns, with the selected one beside the list and what can be done
// to it.
//
// Nothing here waits on the bus from the frame goroutine: a poller reads
// the window-wide tables once and on Refresh, the shown tab's tables — the
// open windows, or the selected app's — on a tick and on every change, and
// lands each as a snapshot.
package appcenter

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appcenter/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/providers"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/dockfront"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

const (
	// refreshEvery is the selected page's tick; a selection change reads
	// sooner. The window-wide tables (apps, ADRs, citations) are read once
	// and on Refresh: they change with a build, not with a frame.
	refreshEvery = 3 * time.Second
	// readTimeout bounds one pass over a page's lenses.
	readTimeout = 10 * time.Second
)

// global is what every page shares.
type global struct {
	apps     lens[appCols]
	adrs     lens[adrCols]
	coderefs lens[coderefCols]
	coverage lens[coverageStatusCols]
	read     time.Time
}

// page is one app's lenses.
type page struct {
	appId    string
	coverage lens[coveragePkgCols]
	caps     lens[capCols]
	tasks    lens[taskCols]
	events   lens[eventCols]
	state    lens[stateCols]
	llm      lens[llmCols]
	jobs     lens[jobCols]
	datasets lens[datasetCols]
	runs     lens[runCols]
	logs     lens[logCols]
	audit    lens[auditCols]
	frames   lens[frameCols]
	// use and commands are who used it and what for.
	use      lens[useCols]
	commands lens[commandCols]
	// launches is who opened its windows, partners what it was used with.
	launches lens[launchCols]
	partners lens[partnerCols]
	// open is its open windows.
	open lens[openCols]
	read time.Time
}

// snapshot is what one frame renders from.
type snapshot struct {
	global  global
	page    page
	running running
	pairs   pairs
	// reads says the window has a reader; false only where the host minted
	// no bus for it.
	reads bool
	// opened is how the last open request went, for the frame to say.
	opened openOutcome
}

// openOutcome is one open request's end: what was opened, or why not.
type openOutcome struct {
	said   string
	failed *problems.Problem
}

// selE says what the Running tab's selection is of.
type selE uint8

const (
	selNone selE = iota
	selWindow
	selService
)

// runSelection is the row the Running tab's detail pane shows: a window by
// key or a service by id, with the name it was selected under.
type runSelection struct {
	kind selE
	key  uint64
	id   string
	name string
}

// viewE is the window's tab.
type viewE uint8

const (
	// viewRunning lists the open windows (ADR-0348); the window opens on it.
	viewRunning viewE = iota
	// viewApps is the app list and the selected app's page.
	viewApps
	// viewTogether is the apps used in one session, as a matrix.
	viewTogether
	viewCount
)

// App is the per-window instance.
type App struct {
	ids     *c.WidgetIdStack
	logger  zerolog.Logger
	density styletokens.DensityE
	bus     app.BusI

	reader readerI

	appCtx    context.Context
	cancelApp context.CancelFunc
	dirty     chan struct{}
	wg        sync.WaitGroup
	// paused stops the poller's reads while the person has paused the
	// window (ADR-0354 §SD2).
	paused atomic.Bool

	// The frame's own state.
	view     viewE
	selected string
	filter   string
	// follow keeps view and the tab in front the same.
	follow dockfront.Follow
	// The two filters are regex batteries (F1), compiled when their text
	// moves; the caches paint the patterns in the fields.
	filterHl    regexedit.Cache
	runFilterHl regexedit.Cache
	filterB     battery
	runFilterB  battery
	// memo is what the apps tab derives from the reads, rebuilt when they
	// move.
	memo appsMemo
	// tables are the page's tables by section, their sort and widths.
	tables map[string]*pageTable
	// runSel is the Running tab's selected row; selectLone selects the one
	// row a launch filter leaves, once.
	runSel     runSelection
	selectLone bool
	// problems is the window's problem board (ADR-0413) and problemsChip the
	// chip's state; note is the last outcome, set at noteAt.
	problems     *problems.Board
	problemsChip problemview.State
	note         string
	noteAt       time.Time
	// The Running tab (appcenter_running.go): its filter, and its two
	// grids' state and records, rebuilt once per read.
	runFilter string
	running   runningGrids
	// together is the Used together tab's (appcenter_together.go).
	together togetherState
	// Close all (appcenter_actions.go): the windows its confirmation holds
	// and the filter they were shown under, the windows closed and still
	// listed, and this window's own key, which Close all closes last.
	closeArmed       []uint64
	closeArmedFilter string
	closing          map[uint64]bool
	selfKey          uint64
	// pauseWant is what the person asked of windows' pause from the tab,
	// until a read agrees (ADR-0354 §SD4).
	pauseWant map[uint64]bool
	// svc is the tab's services (appcenter_services.go, ADR-0414
	// §SD7): the changes under way and the Stop confirmation.
	svc servicesState
	// Measure CPU (appcenter_cpu.go, ADR-0351): the measurement in flight
	// and the last one taken, as a task of this window.
	cpu   cpuState
	tasks task.TaskApiI

	// Operations state (appcenter_ops.go, ADR-0345). frameCtx is the current
	// frame's context, through which a row click routes as a gesture;
	// filterH and runFilterH are the filter boxes, for telling the person
	// is typing in one.
	frameCtx   app.FrameContextI
	filterH    widgethandle.WidgetHandle
	runFilterH widgethandle.WidgetHandle

	mu sync.Mutex
	// want is the selection the poller reads for, and wantRunning whether
	// it reads the open windows instead; the frame writes both.
	want        string
	wantRunning bool
	// wantPairs asks for the Used together tab's table alone.
	wantPairs bool
	// wantGlobal asks the poller to re-read the window-wide tables, and
	// retryGlobal to re-read those whose last read failed: a timeout under
	// load must not leave a section empty until the person presses Refresh.
	wantGlobal  bool
	retryGlobal bool
	snap        snapshot
}

var _ app.AppI = (*App)(nil)
var _ app.PausableAppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{ids: c.NewWidgetIdStack(), density: styletokens.ActiveDensity(), dirty: make(chan struct{}, 1),
		view: viewRunning, wantRunning: true, tables: make(map[string]*pageTable, len(playSections)+2),
		problems: problems.NewBoard(AppId, 0, zerolog.Nop())}
	// By name; a click on a header sorts by it, and there is no third order.
	inst.memo.listSort = recordtable.SortState{Active: true, NoUnsorted: true}
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

// Mount takes the host's bus client, opens on the app a launch config
// names (ADR-0260 §SD1) or else on the Running tab, under the filter it
// names, and starts the poller.
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.logger = ctx.Log()
	inst.bus = ctx.Bus()
	inst.selfKey = ctx.InstanceKey()
	inst.problems = problems.Attach(ctx)
	inst.tasks = task.ForApp(ctx)
	if inst.reader == nil {
		// A test sets its own reader before Mount.
		if r := newBusReader(inst.bus); r != nil {
			inst.reader = r
		}
	}
	if raw := ctx.LaunchConfig(); len(raw) > 0 {
		cfg, dErr := buscodec.Decode[launchcfg.AppCenterLaunch](raw)
		if dErr != nil {
			err = eh.Errorf("appcenter: decode the launch config: %w", dErr)
			return
		}
		if cfg.AppId != "" {
			inst.selectApp(cfg.AppId)
		} else {
			// A slow window's notice opens the tab on it (ADR-0351 §SD6).
			inst.runFilter, inst.selectLone = cfg.Filter, cfg.Filter != ""
		}
	}
	inst.mu.Lock()
	inst.wantGlobal = true
	inst.mu.Unlock()
	// The poll ends when the window leaves, or at Unmount's cancel.
	inst.appCtx, inst.cancelApp = context.WithCancel(ctx.Lifetime().Ctx())
	inst.wg.Add(1)
	go inst.poll()
	inst.markDirty()
	return
}

// Unmount stops the poller and waits for requests in flight.
func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	if inst.cancelApp != nil {
		inst.cancelApp()
	}
	inst.cpu.job.Cancel()
	inst.wg.Wait()
	inst.running.release()
	inst.together.release()
	inst.memo.release()
	for _, t := range inst.tables {
		t.release()
	}
	return
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.density = styletokens.ActiveDensity()
	inst.frameCtx = ctx
	inst.ensureWidths(ctx)
	inst.syncCpu()
	inst.takeOutcomes()
	inst.render()
	return
}

// SetPaused stops the poller's reads while the window is paused, and reads
// at once on the resume (ADR-0354 §SD2).
func (inst *App) SetPaused(paused bool) {
	inst.paused.Store(paused)
	if !paused {
		inst.markDirty()
	}
}

// selectApp shows the Apps tab on appId's page, or on the list alone for "",
// and asks for its lenses now.
func (inst *App) selectApp(appId string) {
	inst.selected, inst.view = appId, viewApps
	inst.mu.Lock()
	inst.want, inst.wantRunning, inst.wantPairs = appId, false, false
	inst.mu.Unlock()
	inst.markDirty()
}

// setView switches the tab, keeping the selection, and asks for its tables
// now.
func (inst *App) setView(v viewE) {
	inst.view = v
	inst.mu.Lock()
	inst.wantRunning, inst.wantPairs = v == viewRunning, v == viewTogether
	inst.mu.Unlock()
	inst.markDirty()
}

// refreshAll re-reads the window-wide tables and the page.
func (inst *App) refreshAll() {
	inst.mu.Lock()
	inst.wantGlobal = true
	inst.mu.Unlock()
	inst.markDirty()
}

// --- the bus side, off the frame goroutine --------------------------------

func (inst *App) markDirty() {
	select {
	case inst.dirty <- struct{}{}:
	default:
	}
}

func (inst *App) poll() {
	defer inst.wg.Done()
	ticker := time.NewTicker(refreshEvery)
	defer ticker.Stop()
	for {
		if !inst.paused.Load() {
			inst.refresh()
		}
		select {
		case <-inst.appCtx.Done():
			return
		case <-ticker.C:
		case <-inst.dirty:
		}
	}
}

// refresh reads what is wanted and lands it. The window-wide tables come
// first so a page never renders against a list it has not seen.
func (inst *App) refresh() {
	inst.mu.Lock()
	appId, wantRunning, wantPairs := inst.want, inst.wantRunning, inst.wantPairs
	wantGlobal, retryGlobal := inst.wantGlobal, inst.retryGlobal
	inst.wantGlobal, inst.retryGlobal = false, false
	g := inst.snap.global
	p := inst.snap.page
	rn := inst.snap.running
	pr := inst.snap.pairs
	inst.mu.Unlock()

	if inst.reader == nil {
		inst.mu.Lock()
		inst.snap.reads = false
		inst.mu.Unlock()
		inst.problems.Set(srcReads, problems.Problem{Code: "no_bus", Message: noBusText})
		return
	}
	ctx, cancel := context.WithTimeout(inst.appCtx, readTimeout)
	defer cancel()
	if wantGlobal || retryGlobal {
		g = readGlobal(ctx, inst.reader, g, !wantGlobal)
	}
	switch {
	case wantRunning:
		// The open windows, read only while the tab is shown (ADR-0348 §SD6).
		rn = readRunning(ctx, inst.reader, rn)
	case wantPairs:
		pr = readPairs(ctx, inst.reader, pr)
	case appId != "":
		if p.appId != appId {
			// A new page starts unread rather than showing the last app's rows
			// under this app's name.
			p = page{appId: appId}
		}
		p = readPage(ctx, inst.reader, p)
	default:
		p = page{}
	}
	if inst.appCtx.Err() != nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.snap.reads = true
	inst.problems.Set(srcReads, readProblems(&g, &p, &rn, &pr, wantRunning, wantPairs)...)
	inst.snap.global = g
	inst.retryGlobal = inst.retryGlobal || g.failed()
	// The tab or the selection may have moved while the tables were read;
	// land only what is still wanted, and let the next pass read the rest.
	switch {
	case wantRunning:
		if inst.wantRunning {
			inst.snap.running = rn
		}
	case wantPairs:
		if inst.wantPairs {
			inst.snap.pairs = pr
		}
	case !inst.wantRunning && !inst.wantPairs && inst.want == p.appId:
		inst.snap.page = p
	}
}

// readGlobal reads the window-wide tables, or with failedOnly those whose
// last read failed.
func readGlobal(ctx context.Context, r readerI, g global, failedOnly bool) global {
	if !failedOnly || g.apps.state == lensStateFailed {
		readInto(ctx, r, tableApps, appsSql, "", &g.apps)
	}
	if !failedOnly || g.adrs.state == lensStateFailed {
		readInto(ctx, r, tableAdr, adrSql, "", &g.adrs)
	}
	if !failedOnly || g.coderefs.state == lensStateFailed {
		readInto(ctx, r, tableCoderef, coderefSql, "", &g.coderefs)
	}
	if !failedOnly || g.coverage.state == lensStateFailed {
		readInto(ctx, r, tableCoverageStatus, coverageStatusSql, "", &g.coverage)
	}
	g.read = time.Now()
	return g
}

// failed says whether a window-wide table's last read failed, which the
// next tick retries; a refusal is an answer and is not retried.
func (inst *global) failed() bool {
	return inst.apps.state == lensStateFailed || inst.adrs.state == lensStateFailed ||
		inst.coderefs.state == lensStateFailed || inst.coverage.state == lensStateFailed
}

// readPage reads one app's lenses, each bound to its id.
func readPage(ctx context.Context, r readerI, p page) page {
	id := p.appId
	readInto(ctx, r, tableCoveragePkgs, coveragePkgsSql, id, &p.coverage)
	readInto(ctx, r, tableClientCaps, capsSql, id, &p.caps)
	readInto(ctx, r, tableTasks, tasksSql, id, &p.tasks)
	readInto(ctx, r, tableRunEvents, eventsSql, id, &p.events)
	readInto(ctx, r, tableAppState, stateSql, id, &p.state)
	readInto(ctx, r, llm.TableCalls, llmSql, id, &p.llm)
	readInto(ctx, r, watchbill.TableJobs, jobsSql, id, &p.jobs)
	readInto(ctx, r, adhocdata.CatalogTableName, datasetsSql, id, &p.datasets)
	readInto(ctx, r, providers.TableAppUse, useSql, id, &p.use)
	readInto(ctx, r, providers.TableAppCommands, commandsSql, id, &p.commands)
	readInto(ctx, r, providers.TableAppLaunches, launchesSql, id, &p.launches)
	readInto(ctx, r, providers.TableAppPairs, partnersSql, id, &p.partners)
	readInto(ctx, r, providers.TableAppRuns, runsSql, id, &p.runs)
	readInto(ctx, r, providers.TableAppLogs, logsSql, id, &p.logs)
	readInto(ctx, r, providers.TableAppAudit, auditSql, id, &p.audit)
	readInto(ctx, r, tableFrameTimes, framesSql, id, &p.frames)
	readInto(ctx, r, tableWindows, openSql, id, &p.open)
	p.read = time.Now()
	return p
}

// openApp asks the window host to open target, plainly.
func (inst *App) openApp(target string) {
	inst.request(target, "", nil)
}

func (inst *App) snapshot() (s snapshot) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.snap
}
