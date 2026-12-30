package chat

import (
	"context"
	"errors"
	"github.com/rs/zerolog"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/headstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonquery"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/chatview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/ecdf"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// App is one chat window.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx context.Context
	ids   *c.WidgetIdStack
	cli   *llm.Client

	// describe asks the host once whether it offers a model.
	describe bgjob.Runner[llm.Description]
	model    llm.Description
	answered bool

	// turn runs one completion at a time; pending is what it was started
	// with. New conversation invalidates the run, so a late answer never
	// lands on the conversation that replaced the one that asked.
	turn    bgjob.Runner[turnResult]
	pending *pendingTurn

	// apps lets the model work in windows the person shares (ADR-0269):
	// the turn becomes a tool loop over runtime.agent. coord is the
	// conversation's side of it, renewed with the conversation.
	apps     bool
	agentCli *agent.Client
	// kq reads the window tables the coordinator queries (ADR-0276 §SD2).
	kq    *keelsonquery.Client
	coord *coordinator
	// citeConfirmed are the copies and hand-offs held once for citing a
	// claim that did not hold, by gesture and digest (chat_citations.go).
	citeConfirmed map[string]bool
	// citeHeld is the latest held gesture, drawn beside the control that
	// made it (renderCiteHold).
	citeHeld citeHeldNote
	// questions lets the model ask the person with a form (ask_user); the
	// turn is the coordinator's tool loop then too, with or without Apps.
	questions bool
	// artefact gives the conversation a markdown document the model edits
	// (ADR-0282); artView is its tab's state (chat_artefact_render.go).
	artefact bool
	artView  artefactView
	// subruns lets the model hand briefs to sub-runs (ADR-0412), set at
	// the first send like artefact; a chatlet's subruns key starts it.
	subruns bool
	// runId and window are the host's run and this window's instance, for
	// the artefact's chat properties (chat_artefact_meta.go).
	runId  string
	window uint64

	conv *conversation
	// journals is the host's run journal service (ADR-0308), the store the
	// conversation's coordinator writes through; runs is the Conversations
	// tab's list (chat_resume.go), runsShown whether the tab was in front,
	// runsJob lists and resumeJob reopens a run.
	journals  *agentrun.Client
	anchors   headstore.StoreI
	runsShown bool
	runs      []agentrun.Run
	runsJob   bgjob.Runner[[]agentrun.Run]
	resumeJob bgjob.Runner[resumed]
	// turnMachine is where the turn stands, observed and mirrored each
	// frame (chat_turnstate.go); turnChip draws it in the bar.
	turnMachine *fsmview.Machine[turnStateE]
	turnChip    *fsmview.View[turnStateE]
	// turnOffGraph counts the moves the declared graph could not reach.
	turnOffGraph int
	log          zerolog.Logger
	// keep is the Keep toggle; a conversation takes it at its first send.
	keep bool
	// perms are what the person lets the model do (chat_settings.go) and
	// opTools whether each operation is a tool of its own; authority is the
	// host's account of the task's two bounds, asked for by authJob.
	perms   permissions
	opTools bool
	// rounds is the Settings slider's limit on a turn's rounds, a float
	// for the slider's binding.
	rounds    float64
	authority agent.Authority
	authJob   bgjob.Runner[agent.Authority]
	authAsked authorityAsk
	// draft is the composer's text, bound to the text input; hlJob colours
	// it as markdown, rebuilt only when hlSrc no longer equals it.
	draft string
	hlSrc string
	hlJob typed.RetainedFffiHolderTyped[c.CodeViewJobS]
	hlOk  bool
	view  chatview.State
	// focused is whether this window is the shell's active one, which
	// gates the process-wide Ctrl+Enter chord (play's claimRunChord).
	focused bool
	// draftId is the composer's widget id: the Escape it captures while a
	// turn runs cancels the turn.
	draftId uint64
	// dockActivate is the view to bring to the front next frame, zero for
	// none; tabSeen is which views were drawn last frame (chat_dock.go).
	dockActivate chatTabE
	tabSeen      [tabEnd]bool
	// composerH is the room the composer's panel leaves for the input, the
	// last the probe reported; rowPx and rowFontPt are the input's row height
	// and the font size it was measured at.
	composerH float32
	rowPx     float64
	rowFontPt float32
	// pastNoted hides the "past conversations are in play" line once read.
	pastNoted bool

	// editing is the turn Edit took back, while it can be put back;
	// editedNext marks the next send as an edit. action runs a copy or an
	// open, and note is the status line its outcome lands on.
	editing    *rewound
	editedNext bool
	action     bgjob.Runner[string]
	// adding runs Add image and Add text: the host's file dialog, then the
	// file into the artefact's set; addingWhat is which of the two.
	// sendNames are the images chosen for the next message, by name
	// (ADR-0385).
	adding     bgjob.Runner[string]
	addingWhat addedFile
	sendNames  []string
	// afterAction runs on the render thread once the action lands well;
	// deleting is the run a delete in flight is tombstoning, which no turn
	// starts over.
	afterAction func()
	deleting    string
	note        status
	// actionKind and actionTitle name the action in flight, for the
	// record its failure leaves.
	actionKind  string
	actionTitle string
	// problems is the window's problem board (ADR-0413, chat_problems.go),
	// problemsChip the state of its chip on the status line.
	problems     *problems.Board
	problemsChip problemview.State
	// retiring are the coordinators of conversations this window moved on
	// from, by run id, until their runs are closed: a resume of such a run
	// waits for the close rather than racing it (ADR-0308 §SD9).
	retiring map[string]*coordinator
	// scope is the window's lifetime (app.MountContextI.Lifetime): every coordinator's
	// is a child of it, so the host waits for a retired run's close before
	// it closes the bus. nil without a host, where each coordinator owns
	// its own.
	scope *lifetime.Scope
	// linkHovers holds what the host said of each link the window shows,
	// for its hover (ADR-0409); built on first use.
	linkHovers *applink.HoverSet
	// confinedTier is the tier the host's declaration maps confined
	// content to (cell.OfMount), handed to every coordinator.
	confinedTier agentrun.TierE
	// tasks spawns the turn and the one-shot jobs as keelson tasks, which
	// the task monitor shows and can cancel; nil without a host. The jobs
	// that re-run on a timer (roster, agent surface, authority) are not
	// tasks: each task writes audit rows to the facts.
	tasks task.TaskApiI
	// later holds the actions clicked while the transcript draws, run
	// once it is drawn.
	later []func()

	// titleJob asks the model for the conversation's title
	// (chat_title.go); renaming is the title's inline editor, renameDraft
	// its text and renameId its widget, whose Enter and Escape it captures.
	titleJob    bgjob.Runner[titled]
	renaming    bool
	renameDraft string
	renameId    uint64

	// advanced fills the Analytics tab (AdvancedSeed); stats are the
	// window's records, across its conversations. handover publishes them
	// and opens play.
	advanced bool
	// thinking draws the reasoning under a running model step as it is
	// written. Off, the step still says it is reasoning, and the text is
	// under the step's details once it ends.
	thinking bool
	// lanePin is the person's pin of the model calls' lane, near, far or
	// empty for the rule (ADR-0410 §SD8); a chatlet's pin binds over it.
	lanePin string
	// launchLane is the lane the app that opened the window pinned it to
	// (ADR-0430 §SD3), empty for none. Every conversation started here is
	// bound to it, and no other is resumed here; what binds a call is the
	// conversation's boundLane.
	launchLane string
	// farDown is the person's setting for when far is down, autoPin the pin
	// the harness set under it, and lanes what the window heard of the
	// lanes' health (chat_fardown.go).
	farDown farDownE
	autoPin string
	lanes   laneWatch
	// migrating is the open panel of a migration to the other lane
	// (chat_migrate_render.go), nil for none.
	migrating *migrateAsk
	// side is the pane beside the transcript: the views open in it, drawn
	// only while one is (chat_dock.go, ADR-0404 §SD7).
	side sideState
	// watchBox and urgentBox take the menu's check boxes' values back; the
	// state they show is the host's (chat_watch.go).
	watchBox       bool
	urgentBox      bool
	stats          chatStats
	statsAllWindow bool
	bus            app.BusI
	pubs           statsPublishers
	handover       bgjob.Runner[string]
	handoverNote   string
	// handoverTitle names the handover in flight, for the record its
	// failure leaves on the board.
	handoverTitle string
	bandKeys      [3]ecdf.BandJobKey
	// surface is the panel's agent surface of the conversation (ADR-0283).
	surface surfaceView
	// flow is the panel's picture of who worked when (ADR-0412 §SD11).
	flow flowView
	// ctxView is the panel's plot of context length and compaction across
	// the full conversation (ADR-0316).
	ctxView contextView
	// server is the Model server view: what the model's server did for
	// the conversation's calls (ADR-0420 (proposed), chat_served_render.go).
	server serverView
	// levels is the host's table of levels as this conversation sees it
	// (ADR-0323, chat_levels.go).
	levels levelsState
	// looked is what the person has seen of the conversation
	// (chat_watch.go).
	looked lookState
	// published is the turn this window last kept for the other rosters.
	published peerTurn
	// storage is the app's storage, where each window keeps its
	// conversation's title for the roster; storedTitle what it last kept.
	// roster is what the roster read beside the runs, rosterJob reads it
	// and rosterAt is when it last began (chat_roster.go).
	storage     app.StorageI
	storedTitle map[string]string
	// titled is the coordinator last handed the title, titledAs which.
	titled   *coordinator
	titledAs string
	roster   rosterExtra
	// pace samples the open conversations for the roster's gauge
	// (chat_pace.go).
	pace          paceTracker
	rosterJob     bgjob.Runner[rosterExtra]
	rosterAt      time.Time
	noticesJob    bgjob.Runner[rosterPoll]
	noticesAt     time.Time
	confirmDelete string

	// preset is the scenario the window was made for and limit the most
	// its settings may reach (chat_preset.go); nil for the plain chat.
	preset *Preset
	limit  permissions
	// definition is the preset's document, parsed once; nil offers no
	// Definition tab.
	definition *markdown.Doc

	// externalEdit is the draft handed to the host's editor app
	// (externaledit).
	externalEdit externaledit.Editing

	// embed is the pane's side of a chat drawn in another app's window
	// (chat_embed.go); nil for a window of its own.
	embed *embedding

	// stops are the window's stops and their tab (chat_stops_app.go).
	stops stopsView

	// profiles is the host-mounted profile registry in force for this window
	// (ADR-0335); nil falls back to the compiled registry.
	profiles *harness.Registry[ProfileT]
}

// resolveProfile resolves the selected harness profile from this window's
// mounted registry (or the compiled registry when none was handed).
func (inst *App) resolveProfile() (p ProfileT, err error) {
	return resolveProfileIn(inst.profiles, selectedProfileId(inst.preset))
}

// activeProfile returns the resolved profile for this window, falling back to
// profileNow() when the selector names an unknown id (which is refused at
// first send per ADR-0335 §SD2).
func (inst *App) activeProfile() (p ProfileT) {
	if rp, err := inst.resolveProfile(); err == nil {
		return rp
	}
	return profileNow()
}

// pendingTurn is a turn in flight.
type pendingTurn struct {
	req     llm.Request
	started time.Time
	// steps are the coordinator's steps as last copied, at stepsVer.
	steps    []turnStep
	stepsVer uint64
	// live is the streamed answer and reasoning as drawn so far.
	live liveView
	// woken says finished work started the turn, nobody's message.
	woken bool
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{turnMachine: newTurnMachine(), log: zerolog.Nop(), ids: c.NewWidgetIdStack(), keep: true, draft: DraftSeed.Get(), conv: newConversation(), apps: AppsSeed.Get() || registeredCoordinator(),
		questions: QuestionsSeed.Get(), artefact: ArtefactSeed.Get(), subruns: SubrunsSeed.Get(), farDown: farDownOf(FarDownSeed.Get()), advanced: AdvancedSeed.Get(), pubs: newStatsPublishers(), perms: defaultPermissions().withPixels(pixelsSeed(), PixelsLocalSeed.Get()),
		opTools: OperationToolsSeed.Get(), rounds: float64(clampRounds(0)), thinking: true, confinedTier: fallbackConfinedTier(), problems: newBoard()}
	if inst.artefact && SampleImageSeed.Get() {
		// A scene's image; one that cannot be sealed is a scene that says so.
		if _, _, err := inst.conv.art.addUpload(sampleImage(), "sample.png"); err != nil {
			inst.report(sourceArtefact, "sample_image_failed", "The sample image was not added to the artefact.", err)
		}
	}
	if inst.artefact && SampleTextSeed.Get() {
		if _, _, err := inst.conv.art.addText([]byte(sampleText), "site visit.md"); err != nil {
			inst.report(sourceArtefact, "sample_text_failed", "The sample text was not added to the artefact.", err)
		}
	}
	inst.seedStops(StopsSeed.Get())
	return
}

func (inst *App) Manifest() (m app.Manifest) {
	if inst.preset != nil {
		m = inst.preset.Manifest
		return
	}
	m = manifest
	return
}

// Mount takes the host's id stack and bus and asks, off the frame, whether
// a model is offered.
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.log = ctx.Log()
	inst.runId, inst.window = ctx.RunId(), ctx.InstanceKey()
	inst.attachBoard(ctx)
	inst.scope = ctx.Lifetime()
	if d, ok := cell.OfMount(ctx); ok {
		inst.confinedTier = d.ConfinedTier
	}
	reg, handed := mountedProfiles(ctx)
	if handed {
		if err = validateAndPublishProfiles(reg); err != nil {
			return
		}
	}
	inst.profiles = reg
	if p, perr := inst.resolveProfile(); perr == nil {
		if inst.preset != nil {
			if err = inst.preset.validateForProfile(p); err != nil {
				return
			}
			inst.rounds = float64(clampRoundsFor(inst.preset.Rounds, p))
		} else {
			inst.rounds = float64(clampRoundsFor(int(inst.rounds), p))
		}
	}
	inst.turnChip = inst.newTurnChip()
	if err = inst.handOver(ctx.LaunchConfig()); err != nil {
		return
	}
	bus := ctx.Bus()
	if bus == nil {
		inst.model, inst.answered = llm.Description{Reason: "this host gives the app no bus"}, true
		return
	}
	cli := llm.NewClient(bus)
	inst.cli, inst.bus = cli, bus
	inst.storage = ctx.Storage()
	inst.ioCtx = app.ContextOf(ctx)
	inst.startLevels()
	inst.startLaneWatch()
	inst.tasks = task.ForApp(ctx)
	for i := range inst.bandKeys {
		inst.bandKeys[i] = ecdf.BandJobKey(inst.ids.ProbeSeq("chat-stats-band-" + strconv.Itoa(i)))
	}
	inst.agentCli = agent.NewClient(bus)
	inst.kq = keelsonquery.NewClient(bus)
	inst.journals = agentrun.NewClient(bus)
	inst.anchors = headstore.NewClient(bus)
	inst.coord = inst.newCoordinator(inst.conv.id)
	inst.askModel()
	return
}

// askModel asks the host what model it offers and how its lanes do; what it
// said before stands until it answers.
func (inst *App) askModel() {
	cli := inst.cli
	if cli == nil || inst.describe.Snapshot().State == bgjob.StateRunning {
		return
	}
	inst.describe.Start(inst.tasks, bgjob.Spec{Kind: "chat-llm-describe", Title: "model"},
		func(ctx context.Context) (d *llm.Description, err error) {
			got, err := cli.Describe(ctx)
			if err != nil {
				return
			}
			d = &got
			return
		})
}

// Unmount cancels a turn in flight; the client tells the host to stop the
// call (runtime.llm.cancel, ADR-0254).
func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	inst.externalEdit.End()
	inst.turn.Cancel()
	if inst.coord != nil {
		// The run closes with its last head (ADR-0314 §SD3), once the
		// cancelled turn has written its tail; the host drains the
		// window's scope before it closes the bus the close is written
		// over.
		inst.coord.retire()
	}
	inst.describe.Cancel()
	inst.stopLevels()
	inst.stopLaneWatch()
	inst.unpublishTurn()
	inst.rosterJob.Cancel()
	inst.noticesJob.Cancel()
	inst.handover.Cancel()
	inst.runsJob.Cancel()
	inst.resumeJob.Cancel()
	inst.action.Cancel()
	inst.adding.Cancel()
	inst.titleJob.Cancel()
	inst.authJob.Cancel()
	inst.flow.job.Cancel()
	inst.ctxView.job.Cancel()
	inst.surface.job.Cancel()
	inst.server.job.Cancel()
	inst.conv.art.close()
	for _, k := range inst.bandKeys {
		ecdf.CancelBandJob(k)
	}
	return
}

// Frame renders one frame.
func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.focused = ctx.WindowFocused()
	if inst.embed != nil {
		// The host's window may hold another composer.
		inst.focused = inst.focused && inst.embed.draftFocused
	}
	inst.drain()
	inst.render()
	inst.syncStopClose(ctx)
	return
}

// drain lands the background jobs' results on the render thread.
func (inst *App) drain() {
	inst.drainHandover()
	inst.drainAction()
	inst.drainAdding()
	inst.drainTitle()
	inst.drainResume()
	inst.syncAuthority()
	// Mirrored at the end, whatever path drain leaves by: the state is what
	// this frame's landing made of the turn.
	defer inst.mirrorTurn()
	if d, _, ok := inst.describe.TakeResult(); ok {
		inst.model, inst.answered = withLaneRule(*d), true
		if inst.coord != nil {
			inst.coord.setRoute(d.EndpointHost, d.Local, d.ContextTokens)
			inst.coord.setLanes(*d)
		}
		inst.lanes.described = true
	} else if snap := inst.describe.Snapshot(); snap.State == bgjob.StateFailed {
		inst.describe.Invalidate()
		inst.lanes.described = true
		reason := "the host did not answer runtime.llm.describe"
		if snap.Err != nil {
			reason += ": " + snap.Err.Error()
		}
		if !inst.answered || !inst.model.Configured {
			inst.model, inst.answered = llm.Description{Reason: reason}, true
		} else {
			// Asked again and not answered: what it said stands.
			inst.log.Debug().Str("reason", reason).Msg("chat: the lanes were not read again")
		}
	}
	inst.takeLaneEvents()
	inst.conv.settleCalls(inst.coord)
	if inst.coord != nil {
		if r := inst.coord.takeEndRequest(); r != nil {
			inst.landStops(r)
		}
	}
	inst.syncFarDown()
	inst.syncWake()
	p := inst.pending
	if p == nil {
		return
	}
	now := time.Now().UnixMilli()
	inst.landMigration(now)
	// A landed turn is read from its answer's first line — a long answer is
	// not entered at its end, and the turn's tool lines, which can be many,
	// do not stand between the reader and it. Unless the person read it as
	// it was written, following it: then the view stays where they were
	// reading. A turn that got no answer is read from the question, where
	// its failure is drawn.
	asked := ordinalOf(inst.conv.lastUser(), inst.looked.mark)
	if res, _, ok := inst.turn.TakeResult(); ok {
		inst.stats.addTurn(inst.conv.id, p.req.Turn, p.started, now, res, nil)
		inst.conv.landTurn(p.req, res, nil, now)
		inst.pending = nil
		if laneMayBeDown(res.stoppedErr) {
			inst.lanes.failed, inst.lanes.failedWoken, inst.lanes.described = true, p.woken, false
			inst.askModel()
		}
		inst.turnEnded("the turn ended")
		inst.landStops(res)
		if !p.live.seen || !inst.view.Follow() {
			inst.view.ScrollToStart(inst.answerStart(asked))
		}
		inst.maybeTitle()
		return
	}
	defer func() {
		if inst.pending == nil {
			inst.view.ScrollToStart(asked)
		}
	}()
	switch snap := inst.turn.Snapshot(); snap.State {
	case bgjob.StateFailed:
		inst.turn.Invalidate()
		err := snap.Err
		if err == nil {
			err = errors.New("the turn failed")
		}
		inst.stats.addTurn(inst.conv.id, p.req.Turn, p.started, now, inst.answeredSoFar(), err)
		inst.conv.land(p.req, nil, err, now)
		inst.pending = nil
		inst.turnEnded("the turn failed")
		// The failure may be the lane's: its health is asked for.
		inst.lanes.failed, inst.lanes.failedWoken, inst.lanes.described = laneMayBeDown(err), p.woken, false
		inst.askModel()
		var stayed *notMigratedError
		if errors.As(err, &stayed) {
			inst.lanePin, inst.autoPin = stayed.Pin, ""
		}
		// A message whose images were not sent left nothing behind: the
		// draft comes back with its images chosen (ADR-0385 §SD4).
		var notSent errNotSent
		if errors.As(err, &notSent) {
			sent := inst.conv.lastSent()
			if text, ok := inst.conv.dropFailed(); ok {
				inst.setDraft(text)
				inst.chooseSent(sent)
				inst.report(sourceTurn, "images_not_sent", notSent.reason, nil)
			}
		}
	case bgjob.StateIdle:
		// A cancelled run resets to idle without a result or an error
		// (bgjob's contract), so idle with a turn pending is the cancel.
		inst.stats.addTurn(inst.conv.id, p.req.Turn, p.started, now, inst.answeredSoFar(), context.Canceled)
		inst.conv.land(p.req, nil, context.Canceled, now)
		inst.pending = nil
		inst.turnEnded("the turn was stopped")
	}
}

// answeredSoFar is what a turn that failed or was stopped had answered
// before it ended: its model calls, which the host's trail holds too and
// the statistics must not drop. Nil when the turn ran without the
// coordinator, whose one call did not answer.
func (inst *App) answeredSoFar() (res *turnResult) {
	if inst.coord == nil || !inst.conv.usesCoordinator() {
		return nil
	}
	return &turnResult{calls: inst.coord.answeredCalls()}
}

// send starts a turn for the draft, with the images chosen for it, and
// clears the composer.
func (inst *App) send() {
	if inst.startTurnWith(inst.draft, inst.sendChoice()) {
		// A sent draft is done with: its edit elsewhere ends.
		inst.externalEdit.End()
		inst.draft, inst.sendNames = "", nil
		c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&inst.draft)
	}
}

// startTurn sends text as the next turn, with no image.
func (inst *App) startTurn(text string) (started bool) { return inst.startTurnWith(text, nil) }

// resend sends text again with the images that went with it then, those
// the artefact still holds.
func (inst *App) resend(text string, sent []sentRef) (started bool) {
	inst.chooseSent(sent)
	started = inst.startTurnWith(text, inst.sendChoice())
	if started {
		inst.sendNames = nil
	}
	return
}

// startTurnWith sends text as the next turn, unless one is in flight, with
// images of the artefact's set (ADR-0385 §SD3). The request is built here,
// on the render thread; the job touches only its copy. The first send fixes
// the conversation's Keep.
func (inst *App) startTurnWith(text string, images []artImage) (started bool) {
	if inst.cli == nil || inst.pending != nil || strings.TrimSpace(text) == "" {
		return false
	}
	if len(images) > 0 {
		// The turn checks again, where the records are written; refusing
		// here keeps the draft from leaving the composer for nothing.
		if why := inst.sendOffer(); why != "" {
			inst.report(sourceTurn, "images_not_sent", "Not sent: "+why+" Take the images out to send the text alone.", nil)
			return false
		}
	}
	// A read-only, deleted or ended conversation is a condition on the
	// board (syncProblems), which says so already: the send does nothing.
	if inst.conv.stranded || (inst.deleting != "" && inst.deleting == inst.conv.id) || inst.conv.ended != "" {
		return false
	}
	conv := inst.conv
	if !conv.started {
		p, perr := inst.resolveProfile()
		if perr != nil {
			inst.report(sourceTurn, "unknown_profile", perr.Error(), nil)
			return false
		}
		if inst.preset != nil {
			if verr := inst.preset.validateForProfile(p); verr != nil {
				inst.report(sourceTurn, "invalid_preset_profile", verr.Error(), nil)
				return false
			}
		}
		conv.keep, conv.apps, conv.questions, conv.artefact = inst.keep, inst.apps, inst.questions, inst.artefact
		conv.subruns = inst.subruns
	}
	coord := inst.coord
	if coord == nil {
		return false
	}
	req := conv.request(text)
	names := make([]string, 0, len(images))
	for _, e := range images {
		names = append(names, e.name)
	}
	coord.setOutgoing(req.Turn, names)
	if !inst.launchTurn(req, coord) {
		coord.takeOutgoing(req.Turn)
		return false
	}
	if !conv.started && inst.preset != nil && inst.preset.Watch {
		inst.setWatch(true)
	}
	coord.personSpoke()
	conv.begin(text, time.Now().UnixMilli(), inst.editedNext)
	if i := conv.lastUser(); i >= 0 {
		conv.entries[i].sent = sentRefs(images, names)
	}
	inst.pending = &pendingTurn{req: req, started: time.Now()}
	inst.editing, inst.editedNext = nil, false
	// The waiting bubble is at the end: follow it.
	inst.view.SetFollow(true)
	return true
}

// syncWake starts a turn when finished work waits for the model and nothing
// else is going on (ADR-0358 §SD5).
func (inst *App) syncWake() {
	if !inst.wakeReady() {
		return
	}
	coord := inst.coord
	req := inst.conv.requestWake()
	if !inst.launchTurn(req, coord) {
		return
	}
	inst.conv.beginWake(coord.noteWake(), time.Now().UnixMilli())
	inst.pending = &pendingTurn{req: req, started: time.Now(), woken: true}
}

// wakeReady is whether syncWake would start a turn now. Not while the person
// edits a message they took back: the turn they are about to send takes the
// completion with it.
func (inst *App) wakeReady() bool {
	coord := inst.coord
	return inst.cli != nil && coord != nil && inst.pending == nil && inst.editing == nil && !inst.conv.stranded && inst.conv.ended == "" && inst.deleting != inst.conv.id && coord.wakeDue()
}

// answerStart is the ordinal a landed turn is read from: its answer, the
// last entry when the model wrote it, else asked.
func (inst *App) answerStart(asked int32) int32 {
	es := inst.conv.entries
	if n := len(es); n > 0 && es[n-1].speaker == speakerModel && !es[n-1].failed {
		return ordinalOf(n-1, inst.looked.mark)
	}
	return asked
}

// launchTurn starts req's turn on the coordinator.
func (inst *App) launchTurn(req llm.Request, coord *coordinator) (started bool) {
	conv := inst.conv
	cli := inst.cli
	conv.coord = coord
	// The last turn's steps are not this one's.
	coord.steps.reset()
	coord.forgetRefusals()
	coord.offer(conv.apps, conv.questions)
	if conv.artefact {
		coord.offerArtefact(conv.art)
	}
	limit := clampRoundsFor(int(inst.rounds), inst.activeProfile())
	// The limit the turn runs under, for its progress line.
	coord.setRounds(limit)
	inst.pinForFarDown()
	inst.lanes.failed = false
	coord.setLanePinBy(inst.lanePin, inst.autoPin != "" && inst.autoPin == inst.lanePin)
	coord.setFarDown(inst.farDown)
	coord.setSubruns(conv.subruns, inst.subrunLimitsNow())
	coord.setStops(inst.stopsInForce())
	logProfile()
	// A conversation that offers the model no tools answers in one call: a
	// round count says nothing there.
	oneCall := !conv.usesCoordinator()
	ok := inst.turn.StartReporting(inst.tasks, bgjob.Spec{Kind: "chat-turn", Title: "answer"},
		func(ctx context.Context, report bgjob.Reporter) (res *turnResult, err error) {
			return runTurn(ctx, cli, coord, req, func(round int, doing string) {
				if oneCall {
					report(uint64(round+1), uint64(limit), doing)
					return
				}
				report(uint64(round+1), uint64(limit), turnNote(round, doing))
			})
		})
	return ok
}

// newCoordinator is a coordinator for a conversation, writing its journal
// through the host's service and knowing its route.
func (inst *App) newCoordinator(conversation string) (coord *coordinator) {
	coord = newCoordinatorIn(inst.scope, inst.agentCli, inst.kq, conversation)
	if inst.bus != nil {
		coord.ask.host = busQueue{ctx: inst.ioCtx, bus: inst.bus}
	}
	coord.setStopRunner(stopRunnerFor(inst.bus))
	if inst.bus != nil {
		bus := inst.bus
		coord.describeLink = func(ctx context.Context, link string) (applink.DescribeReply, error) {
			return applink.Describe(ctx, bus, link, applink.Author{Level: applink.LevelOwnModel})
		}
	}
	switch {
	case inst.journals != nil:
		coord.store = inst.journals
	case inst.coord != nil:
		// Without the host's service the store is the window's own, kept
		// across its conversations.
		coord.store = inst.coord.store
	}
	coord.window = strconv.FormatUint(inst.window, 10)
	coord.confinedTier = inst.confinedTier
	coord.profiles = inst.profiles
	coord.owner, coord.preset, coord.pane = inst.owner(), inst.preset, inst.paneKey()
	coord.boundLane = inst.conv.boundLane
	if inst.anchors != nil {
		coord.anchors = inst.anchors
	} else if inst.coord != nil {
		coord.anchors = inst.coord.anchors
	}
	if inst.answered {
		coord.setRoute(inst.model.EndpointHost, inst.model.Local, inst.model.ContextTokens)
		coord.setLanes(inst.model)
	}
	coord.setLanePin(inst.lanePin)
	if inst.preset != nil && len(inst.preset.Tools) > 0 {
		// A chatlet's tools narrow the conversation's (ADR-0412 §SD12).
		coord.toolAllow = map[string]bool{}
		for _, name := range inst.preset.Tools {
			coord.toolAllow[name] = true
		}
	}
	return
}

// pruneRetiring drops retired coordinators whose scope drain has finished so
// inst.retiring does not grow unbounded across conversations.
func (inst *App) pruneRetiring() {
	for id, coord := range inst.retiring {
		select {
		case <-coord.scope.Done():
			delete(inst.retiring, id)
		default:
		}
	}
}

// newConversation stops a turn in flight — Invalidate cancels it and drops
// its answer — and starts over. The status line spoke of the conversation
// left behind, so it goes too: a failure there stays until dismissed, and
// the read-only one names this very gesture as its way out.
func (inst *App) newConversation() {
	inst.turn.Invalidate()
	inst.titleJob.Invalidate()
	inst.pending = nil
	inst.renaming = false
	inst.note = status{}
	inst.citeConfirmed = nil
	// The board's events spoke of the conversation left behind, as the
	// status line did; its conditions are re-stated next frame.
	inst.problems.DismissEvents("")
	if inst.coord != nil {
		if h := inst.coord.handle(); h != "" && inst.agentCli != nil {
			// A task belongs to one conversation (ADR-0269 §SD6).
			cli := inst.agentCli
			inst.offFrame(func(ctx context.Context) {
				sctx, cancel := context.WithTimeout(ctx, agent.DefaultTimeout)
				defer cancel()
				_ = cli.StopWith(sctx, h, agent.StopRequest{ByPerson: true, Reason: "a new conversation"})
			})
		}
	}
	inst.conv.art.close()
	inst.pruneRetiring()
	if inst.coord != nil {
		// The run is closed once the turn it may still be writing has
		// ended; the person's record of it stays, and a resume of it waits
		// for the close.
		if inst.retiring == nil {
			inst.retiring = make(map[string]*coordinator)
		}
		compactOff.Delete(inst.coord.conversation)
		inst.retiring[inst.coord.conversation] = inst.coord
		inst.coord.retire()
	}
	inst.conv = newConversation()
	inst.conv.boundLane = inst.launchLane
	if inst.autoPin != "" && inst.autoPin == inst.lanePin {
		// The harness chose near for the conversation that ends here; the
		// next one starts as the person left the setting.
		inst.lanePin = inst.lanes.pinBefore
	}
	inst.autoPin = ""
	inst.lanes.forget()
	inst.editing, inst.editedNext = nil, false
	if inst.coord != nil || inst.agentCli != nil {
		inst.coord = inst.newCoordinator(inst.conv.id)
	}
	inst.view = chatview.State{}
	inst.artView = artefactView{}
}
