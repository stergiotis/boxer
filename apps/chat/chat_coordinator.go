package chat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/headstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonquery"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// The coordinator (ADR-0269 M5): with Apps on, a turn is a tool loop over
// the host's runtime.agent services; with Questions on, the loop offers
// ask_user as well, or alone (chat_ask.go). The model works only in windows the
// person shares in the host's dialog, every call is checked by the host's
// dispatcher, and what comes back from an app reaches the model delimited
// and attributed, as data. Nothing here touches the UI.

// The rounds of a turn bound its model calls: a guard against a model that
// never stops calling tools. The host's call budget per task is what bounds
// the calls themselves. The last round offers no tools, so a turn that
// reaches it still ends with an answer. The person picks the limit per chat
// in Settings, within RoundsMinEnv and RoundsMaxEnv; RoundsEnv, by default
// defaultRounds, is where it starts.
const (
	defaultRounds   = 24
	defaultRoundsLo = 4
	defaultRoundsHi = 96
)

var RoundsEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_ROUNDS",
	Default:     strconv.Itoa(defaultRounds),
	Description: "the rounds of model calls a chat turn with tools starts with in a new chat window, within BOXER_CHAT_ROUNDS_MIN and BOXER_CHAT_ROUNDS_MAX; the person can move it in the chat's Settings",
	Category:    env.CategoryE("boxer-chat"),
})

var RoundsMinEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_ROUNDS_MIN",
	Default:     strconv.Itoa(defaultRoundsLo),
	Description: "the fewest rounds of model calls a chat turn with tools may be given in the chat's Settings; the last round of a turn offers no tools, so it ends with an answer",
	Category:    env.CategoryE("boxer-chat"),
})

var RoundsMaxEnv = env.NewInt(env.Spec{
	Name:        "BOXER_CHAT_ROUNDS_MAX",
	Default:     strconv.Itoa(defaultRoundsHi),
	Description: "the most rounds of model calls a chat turn with tools may be given in the chat's Settings",
	Category:    env.CategoryE("boxer-chat"),
})

// roundRange is the range the Settings slider offers: the profile's.
func roundRange() (lo int, hi int) {
	p := profileNow()
	return p.RoundsMin, p.RoundsMax
}

// clampRoundsFor clamps n to p's round range; zero is RoundsEnv.
func clampRoundsFor(n int, p ProfileT) int {
	if n == 0 {
		n = int(RoundsEnv.Get())
	}
	return min(max(n, p.RoundsMin), p.RoundsMax)
}

// clampRounds is n within roundRange; zero is RoundsEnv.
func clampRounds(n int) int {
	return clampRoundsFor(n, profileNow())
}

// grantRounds adds rounds the person approved to the running turn's limit,
// within the host's most, and says what the model now has.
func (inst *coordinator) grantRounds(n int) (line string) {
	inst.mu.Lock()
	inst.moreRounds += n
	inst.mu.Unlock()
	return "the running turn may take " + strconv.Itoa(n) + " more rounds, as far as the host's limit allows"
}

// extendRounds is the turn's limit with the rounds the person granted since
// it was last read, within the host's most.
func (inst *coordinator) extendRounds(limit int) (extended int) {
	inst.mu.Lock()
	more := inst.moreRounds
	inst.moreRounds = 0
	inst.mu.Unlock()
	hi := inst.activeProfile().RoundsMax
	return min(limit+more, max(limit, hi))
}

const (
	untrustedOpen  = "<<untrusted source=\""
	untrustedClose = "<<end untrusted>>"
)

// coordinator is one conversation's side of the contract.
type coordinator struct {
	// describeLink reads a link as the host does, for read_link
	// (ADR-0409); nil without a bus.
	describeLink linkDescriber
	cli          *agent.Client
	// captureHook stands in for the host's capture service in tests.
	captureHook func(ctx context.Context, windows []uint64, crop *[4]float32) (data []byte, reason string)
	// discloseHook stands in for the host's disclosure record in tests.
	discloseHook func(d agent.Disclosure) error
	// kq reads keelson('windows') and keelson('desktop') (ADR-0276 §SD2);
	// nil leaves query_windows unanswered.
	kq           *keelsonquery.Client
	conversation string
	// owner is the app the conversation's run belongs to, empty for the
	// plain chat; preset is the scenario whose section it carries.
	owner  string
	preset *Preset
	// boundLane is the conversation's (ADR-0430 §SD3), empty for none; like
	// a chatlet's pin, it binds. Set before the coordinator is used.
	boundLane string
	// pane is the embedded chat's key, kept on the run row (chat_embed.go).
	pane string

	// opTools offers each operation of the task's windows as a typed tool;
	// ceiling is the most the person's settings let the model do (ADR-0280),
	// sent with every request for access, and told is the one the model was
	// last told of. All three are the settings', guarded by mu.
	opTools  bool
	ceiling  agent.Ceiling
	told     agent.Ceiling
	toldOnce bool
	// ask carries ask_user's questions to the form and the answers back.
	ask *asker
	// art is the conversation's artefact when it has one (ADR-0282), nil
	// otherwise; artTold is the revision the model was last told of.
	art      *artefact
	artTold  int
	artToldN bool
	// appsTold and deskTold are the apps and desktop notes as last told,
	// empty when not told (chat_desktop_note.go).
	appsTold string
	deskTold string
	// artJournaled is the head last written to the journal, by revision
	// and text (chat_artefact_journal.go); zero is revision 0, empty.
	artJournaled     int
	artJournaledText string
	// curTier is the run's current TLP tier, the label of the request
	// whose reply is being acted on; declared on every call the loop
	// makes so the work it causes carries it (ADR-0312 §SD4).
	curTier agentrun.TierE
	// stage is what the running tool loop is doing, and waiting how many of
	// its calls wait on the person; the window reads both for the turn's
	// state (chat_turnstate.go).
	stage   stageE
	waiting int
	// steps are the running turn's steps (chat_steps.go), for the window —
	// the waiting bubble's account, not the host's audit trail.
	steps *turnSteps
	// served is what the model's server did for the conversation's calls,
	// its sub-runs' among them (chat_served.go), for the Model server view.
	served *servedLog
	// rounds is the person's limit on a turn's rounds, read when a turn
	// starts; zero is RoundsEnv. Guarded by mu.
	rounds int
	// moreRounds are rounds the person granted the running turn and the
	// loop has not added to its limit yet. Guarded by mu.
	moreRounds int
	// answered are the running turn's answered model calls, kept as they
	// answer so a turn that fails or is stopped later still counts them.
	// Guarded by mu.
	answered []callStat
	// pix is the Pixels setting and what it holds: consents, a view waiting
	// on the person, the turn's shown screenshots (ADR-0287). Guarded by mu.
	pix pixelState
	// title is the conversation's title, which the host's queue shows
	// beside a question. Guarded by mu.
	title string

	mu sync.Mutex
	// apps and questions are what the conversation offers the model, fixed
	// at its first send: the window tools, and ask_user.
	apps      bool
	questions bool
	grant     agent.Grant
	// tasks are the tasks the conversation held, in order: a stopped task
	// stays, so the Analytics panel counts its calls (ADR-0283 §SD2).
	tasks    []string
	tainted  bool
	confined bool
	// labelSeen is what raised the label, as last read from the journal
	// for the inspector (chat_label.go).
	labelSeen labelCauses
	// lastExportMount is the mount the artefact was last exported to
	// (chat_artefact_export.go); the journal holds it too.
	lastExportMount uint64
	// sealedWarned are the windows the model was told hold sealed data, so a
	// repeated read goes through (chat_confine.go). readBatchActive and
	// sealedHeldBatch ensure concurrent reads in the same parallel batch all
	// observe the first-read hold rather than racing past it.
	sealedWarned    map[uint64]bool
	sealedHeldBatch map[uint64]uint64
	readBatchSeq    uint64
	readBatchActive uint64
	// confinedTier is the tier confined content is labelled with: the
	// host's declaration's, fixed at construction.
	confinedTier agentrun.TierE
	// refused holds the calls refused in this turn since the last call that
	// was not, by tool and arguments.
	refused map[string]string
	// typed names the operation tools of the latest model call; opCache
	// holds each app's operations with their schemas, and windowApps which
	// app each window listed so far runs, for the effect class of a call
	// into it.
	typed      map[string]typedOp
	opCache    map[string][]agent.Operation
	windowApps map[uint64]string
	// direct offers the apps' direct operations as tools of their own;
	// directs are those tools, read once (directsBuilt); directWindows is
	// the window each direct call ran in, by call key, and directLast the
	// window the last direct call into each app used (chat_coordinator_direct.go).
	direct        bool
	directs       []directOp
	directsBuilt  bool
	directWindows map[string]uint64
	directLast    map[string]uint64
	// resultIds are the result ids the windows' queries named, by call
	// key, for the citations that rest on them (chat_cite.go).
	resultIds map[string]uint64
	// opEffects and opClasses hold each app's operations' declared effect and
	// class, from every describe_app answer and from opCache, for effectOf
	// and parallel-read detection.
	opEffects map[string]map[string]string
	opClasses map[string]map[string]string
	// profiles is the host-mounted profile registry in force for this
	// coordinator (ADR-0335); nil falls back to the compiled registry.
	profiles *harness.Registry[ProfileT]
	// trees are the window trees read in this conversation, by the
	// reference read_window_tree gave the model (ADR-0301), oldest first;
	// at most maxTrees.
	trees   []namedTree
	treeSeq int
	// store is where the run's journal is kept and journal the run's
	// single writer, opened at the first act (chat_journal.go); route is
	// the model route for the marks and window the coordinator's instance
	// for the run row.
	store   agentrun.StoreI
	journal *agentrun.Writer
	route   journalRoute
	window  string
	// lanes are what describe reports of each lane, lane the running or
	// last turn's lane, lanePin the person's pin and choices the latest
	// lane choice per purpose, for its request entry (chat_lanes.go,
	// ADR-0410); guarded by mu.
	lanes   map[string]laneInfo
	lane    string
	lanePin string
	// pinBySetting says the harness set lanePin under the person's setting
	// for when far is down, and farDown is that setting.
	pinBySetting bool
	farDown      farDownE
	// stoodPin is the pin the lane was chosen under, which a migration that
	// fails goes back to; migrated is the one the running turn made, until
	// the window takes it (chat_migrate.go).
	stoodPin string
	migrated *migration
	choices  map[string]laneChoice
	// listening are the task event subscriptions, by task, for the
	// notifications (chat_notify.go, ADR-0411); guarded by mu.
	listening       map[string]func()
	listeningClosed bool
	// Sub-runs (chat_subrun.go, ADR-0412): subrunsOn and subrunLimits are
	// the conversation's setting, subruns the ones running by call key,
	// completer what turns call the model through. For a sub-run's own
	// coordinator: depth 1, its title, its lane fixed at its start, the
	// parent run and call its row names, and the tools it may use (nil is
	// every tool). Guarded by mu.
	subrunsOn    bool
	subrunLimits subrunLimits
	subruns      map[string]*subRun
	completer    completerI
	depth        int
	subrunTitle  string
	subrunKind   string
	// subrunWindows says a sub-run may open windows of its own and work in
	// them (ADR-0412 §SD4); made and opened are what it did there, for the
	// record the harness writes.
	subrunWindows bool
	made          []subrunRead
	taken         []subrunRead
	opened        []subrunWindow
	// ownWindows are the windows the conversation's tasks opened, by key
	// with the name each was opened under: what a later request_access may
	// ask to work in again. Kept for the coordinator's lifetime; a
	// conversation taken up again starts without them.
	ownWindows map[uint64]string
	fixedLane  *laneChoice
	parentRun  uint64
	parentKey  string
	toolAllow  map[string]bool
	// reads are, for a sub-run's coordinator, the window operations its
	// calls completed, in order of first use, for the line the harness
	// writes of what it did (ADR-0412 §SD13).
	reads []subrunRead
	// subrunHistory is every sub-run the conversation started, for the
	// repeat guard.
	subrunHistory []subrunRecord
	// endRequest is a sub-run's end or close stop, for the window to land
	// on the conversation.
	endRequest *turnResult
	// profile is the run's, pinned at its opening (ADR-0310 §SD9), and
	// fingerprint the profile's; anchors is where the chain's heads go,
	// nil when the host has none.
	profile     ProfileT
	fingerprint string
	anchors     headstore.StoreI
	// elapsed is what the model was told of the running turn's duration
	// (chat_elapsed.go); guarded by mu.
	elapsed elapsedTold
	// began is when the conversation's first entry was written, read from
	// the journal once (chat_clock.go); guarded by mu.
	began time.Time
	// cuts counts the compactions made in this process (chat_compact.go),
	// for untell; guarded by mu.
	cuts int
	// compacted says the run's history was compacted (chat_compact.go);
	// projected is the request's size as re-projected after the latest
	// cut, shown by the meter until the next answer reports its own.
	// fixed is the request's fixed part as the latest request sized it,
	// what the trigger is counted over (projection.Trigger), and
	// fixedSized says it was sized: by a request, or once from the journal
	// for the meter of a run no request was made in yet.
	compacted  bool
	projected  int64
	fixed      int64
	fixedSized bool
	// pendingCalls are the calls a watcher follows, by key; inbox the
	// settled ones the model has not been told of; wakes the turns they
	// started since the person last spoke, and wakesHeld that their Stop
	// withholds more (ADR-0358 §SD4, §SD5).
	pendingCalls map[string]pendingCall
	inbox        []completion
	wakes        int
	wakesHeld    bool
	// settled is the transcript's line for each call a watcher saw settle,
	// by key, for the line that said it was running (settledLine).
	settled map[string]string
	// scope is the conversation's lifetime (ADR-0322, proposed): a turn
	// counts itself in, retire retires it, and the run closes once the last
	// turn has written its tail (chat_journal.go retire). A child of the
	// window's scope, so the host's drain waits for the close.
	scope *lifetime.Scope
	// journalFailed says the writer refused a write and the next turn
	// reopens the run before its first act.
	journalFailed bool
	// stops are the conversation's stops and their firings
	// (chat_stops_turn.go); it guards itself.
	stops stopsRuntime
}

// newCoordinator is a coordinator over an in-process journal store; the
// app replaces the store with the host's service before the first act.
func newCoordinator(cli *agent.Client, kq *keelsonquery.Client, conversation string) (inst *coordinator) {
	return newCoordinatorIn(nil, cli, kq, conversation)
}

// newCoordinatorIn is newCoordinator with its lifetime a child of parent; a
// nil parent makes it a root the coordinator owns.
func newCoordinatorIn(parent *lifetime.Scope, cli *agent.Client, kq *keelsonquery.Client, conversation string) (inst *coordinator) {
	inst = &coordinator{cli: cli, kq: kq, conversation: conversation, opTools: OperationToolsSeed.Get(), ask: &asker{}, steps: &turnSteps{}, served: &servedLog{},
		ceiling: defaultPermissions().ceiling(true), store: agentrun.NewMemStore(),
		pendingCalls: make(map[string]pendingCall), refused: make(map[string]string), typed: make(map[string]typedOp), opCache: make(map[string][]agent.Operation), windowApps: make(map[uint64]string),
		opEffects: make(map[string]map[string]string), opClasses: make(map[string]map[string]string), resultIds: make(map[string]uint64), scope: lifetime.New(parent), confinedTier: fallbackConfinedTier(),
		direct: DirectToolsEnv.Get(), directWindows: make(map[string]uint64), directLast: make(map[string]uint64)}
	inst.scope.OnDrained(inst.closeJournal)
	inst.ask.clock = &inst.stops.clock
	return
}

// resolveProfile resolves the selected profile from this coordinator's mounted
// registry (or the compiled registry when none was mounted).
func (inst *coordinator) resolveProfile() (p ProfileT, err error) {
	inst.mu.Lock()
	reg, preset := inst.profiles, inst.preset
	inst.mu.Unlock()
	return resolveProfileIn(reg, selectedProfileId(preset))
}

// activeProfile returns the run's pinned profile when opened, else the
// resolved profile, else profileNow().
func (inst *coordinator) activeProfile() (p ProfileT) {
	inst.mu.Lock()
	p = inst.profile
	inst.mu.Unlock()
	if p.Id != "" {
		return p
	}
	if rp, err := inst.resolveProfile(); err == nil {
		return rp
	}
	return profileNow()
}

// hasWindowOfApp reports whether this coordinator already tracks an open window
// belonging to appId, so parallel direct-read calls will not race on initial
// access acquisition or window opening.
func (inst *coordinator) hasWindowOfApp(appId string) bool {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.grant.Handle == "" {
		return false
	}
	for _, a := range inst.windowApps {
		if a == appId {
			return true
		}
	}
	return false
}

// isParallelSafeCall reports whether tc is a side-effect-free read call safe
// to execute concurrently beside other parallel-safe reads in the same round.
func (inst *coordinator) isParallelSafeCall(ctx context.Context, tc openaichat.ToolCall) bool {
	if spec := lookupTool(tc.Name); spec != nil {
		if spec.parallelSafe {
			return true
		}
		if tc.Name == "call_operation" {
			var args struct {
				Window    float64 `json:"window"`
				Operation string  `json:"operation"`
			}
			if json.Unmarshal([]byte(tc.Arguments), &args) == nil && args.Operation != "" && args.Window >= 1 {
				w := uint64(args.Window)
				return inst.operationClass(ctx, w, args.Operation) == wireClassQuery && inst.operationEffect(ctx, w, args.Operation) == agentrun.EffectNone
			}
		}
		return false
	}
	if d, direct := inst.directOf(tc.Name); direct {
		return d.class == wireClassQuery && directEffect(d) == agentrun.EffectNone && inst.hasWindowOfApp(d.app)
	}
	inst.mu.Lock()
	t, typed := inst.typed[tc.Name]
	inst.mu.Unlock()
	if typed {
		return inst.operationClass(ctx, t.window, t.op) == wireClassQuery && inst.operationEffect(ctx, t.window, t.op) == agentrun.EffectNone
	}
	return false
}

// setOptions takes the window's settings: the ceiling and whether each
// operation is offered as a tool of its own.
func (inst *coordinator) setOptions(ceiling agent.Ceiling, opTools bool) {
	inst.mu.Lock()
	inst.ceiling, inst.opTools = ceiling, opTools
	inst.mu.Unlock()
}

// setTitle takes the conversation's title, for the questions it posts.
func (inst *coordinator) setTitle(t string) {
	inst.mu.Lock()
	inst.title = t
	inst.mu.Unlock()
}

// hostAsk is how the conversation's questions of kind show in the host's
// queue.
func (inst *coordinator) hostAsk(kind string) (via hostAsk) {
	_, tainted, _ := inst.state()
	inst.mu.Lock()
	title := inst.title
	inst.mu.Unlock()
	return hostAsk{kind: kind, conversation: inst.conversation, title: title, tainted: tainted}
}

// setRounds takes the person's limit on a turn's rounds; the next turn
// runs under it.
func (inst *coordinator) setRounds(n int) {
	inst.mu.Lock()
	inst.rounds = n
	inst.mu.Unlock()
}

// noteAnswered keeps an answered model call of the running turn.
func (inst *coordinator) noteAnswered(cs callStat) {
	inst.mu.Lock()
	inst.answered = append(inst.answered, cs)
	// The answer reports the request's size; a re-projection after a cut
	// stood in for it until now.
	inst.projected = 0
	inst.mu.Unlock()
}

// answeredCalls are the running, or last, turn's answered model calls.
func (inst *coordinator) answeredCalls() (calls []callStat) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return slices.Clone(inst.answered)
}

// roundLimit is the rounds a turn starting now may take.
func (inst *coordinator) roundLimit() (n int) {
	inst.mu.Lock()
	n, depth := inst.rounds, inst.depth
	inst.mu.Unlock()
	if depth > 0 {
		// A sub-run's rounds are its own limit (ADR-0412 §SD5), not within
		// the range the person's slider offers a conversation.
		return max(n, subrunRoundsLeast)
	}
	return clampRoundsFor(n, inst.activeProfile())
}

func (inst *coordinator) ceilingNow() (c agent.Ceiling) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.ceiling
}

// ceilingNote tells the model what the person's settings let it do, on the
// first turn and whenever they moved since it was last told: a model that
// knows the limit does not spend calls finding it. The host enforces the
// limit either way (ADR-0280).
func (inst *coordinator) ceilingNote() (note string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	// Without Apps the model has no window tools to limit: a conversation
	// that only asks questions is told nothing about them.
	if !inst.apps || inst.toldOnce && inst.told == inst.ceiling {
		return ""
	}
	inst.told, inst.toldOnce = inst.ceiling, true
	if inst.depth > 0 {
		// A sub-run's ceiling is its conversation's task's, which the host
		// applies; it has no request_access to ask for anything with.
		return "A sub-run takes at most " + strconv.Itoa(max(inst.rounds, subrunRoundsLeast)) + " rounds of tool calls, the answer included. The host refuses what is above what the conversation's task may do."
	}
	s := inst.ceiling.Score(false)
	note = "The person's settings let you at most: " + s.Level.String() + "."
	if len(s.Factors) > 0 {
		note += " Within that: " + strings.Join(s.Factors, "; ") + "."
	}
	note += " The host refuses anything above it; do not ask for more than this in request_access."
	rounds := inst.rounds
	if rounds == 0 {
		rounds = int(RoundsEnv.Get())
	}
	note += " A turn takes at most " + strconv.Itoa(rounds) + " rounds of tool calls; request_access with rounds asks the person for more."
	if d := serverDestination(); d != "" && inst.ceiling.Reach >= agent.ReachData {
		// Without it the model learns the name from a window it opened, and
		// the person answers a second dialog (ADR-0364): in the plain chat
		// as in a chatlet, the most repeated widening on the record.
		note += " This host's ClickHouse server is the destination " + d + ": if your plan reads the server, name it in your first request_access"
		if sd := sessionDestination(); sd != "" {
			note += ", with " + sd + " if it keeps session data sets"
		}
		note += "."
	}
	if !inst.ceiling.Unpaced && s.Level >= agent.LevelView {
		note += " The host spaces your changes so the person can follow them: a call that changes a window may take a moment to return."
	}
	return
}

// stateOrNone is state for a window that may have no coordinator.
func (inst *coordinator) stateOrNone() (task string, tainted bool, confined bool) {
	if inst == nil {
		return
	}
	return inst.state()
}

// setStage notes what the tool loop is doing.
func (inst *coordinator) setStage(s stageE) {
	inst.mu.Lock()
	inst.stage = s
	inst.mu.Unlock()
}

// awaitPerson marks a call as waiting on the person until done is called.
// The running call's step says so while it waits.
func (inst *coordinator) awaitPerson() (done func()) {
	inst.stops.clock.enter()
	inst.mu.Lock()
	inst.waiting++
	if inst.waiting == 1 {
		inst.steps.personWait(true)
	}
	inst.mu.Unlock()
	return func() {
		inst.mu.Lock()
		inst.waiting--
		if inst.waiting == 0 {
			inst.steps.personWait(false)
		}
		inst.mu.Unlock()
		inst.stops.clock.leave()
	}
}

// stageNow is what the tool loop waits on: the person while a question form
// is open or a call waits on their decision, else the stage it reported.
func (inst *coordinator) stageNow() (s stageE) {
	if inst.ask != nil && inst.ask.current() != nil {
		return stagePerson
	}
	if art := inst.artefactOf(); art != nil && art.pending() != nil {
		return stagePerson
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.waiting > 0 {
		return stagePerson
	}
	return inst.stage
}

// state is what the bar shows.
func (inst *coordinator) state() (task string, tainted bool, confined bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.grant.Task, inst.tainted, inst.confined
}

// heldTasks are the tasks the conversation held.
func (inst *coordinator) heldTasks() (tasks []string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return slices.Clone(inst.tasks)
}

func (inst *coordinator) handle() (h string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.grant.Handle
}

// sensitivity is the highest label the conversation's context holds; every
// model call declares it (ADR-0254 §SD3, ADR-0269 §SD7).
func (inst *coordinator) sensitivity() (s queryengine.SensitivityE) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.confined {
		return queryengine.SensitivityConfined
	}
	return queryengine.SensitivityOrdinary
}

func schema(s string) (v jsontext.Value) { return jsontext.Value(s) }

// titleProperty is the argument every tool takes beside its own: a few words
// the person reads while the call runs and in the transcript after it.
var titleProperty = map[string]any{"type": "string",
	"description": "a few words saying what this call does, for the person to read while it runs (e.g. \"Reading play's query\")"}

// toolSchema is a fixed tool's parameter schema with the title added.
func toolSchema(s string) (v jsontext.Value) {
	v, _ = withProperties(s, map[string]any{"title": titleProperty})
	return
}

// maxTitleRunes bounds a call's title as shown.
const maxTitleRunes = 60

// cleanTitle is a title as shown: one line, at most maxTitleRunes.
func cleanTitle(s string) (t string) {
	t = strings.Join(strings.Fields(s), " ")
	if r := []rune(t); len(r) > maxTitleRunes {
		t = string(r[:maxTitleRunes-1]) + "…"
	}
	return
}

// callTitle takes the title out of a call's arguments; a typed tool whose
// operation has an argument of that name keeps it.
func (inst *coordinator) callTitle(name string, args map[string]any) (title string) {
	inst.mu.Lock()
	t, typed := inst.typed[name]
	d, direct := inst.directOfLocked(name)
	inst.mu.Unlock()
	if typed && !t.titled || direct && !d.titled {
		return
	}
	title, _ = args["title"].(string)
	delete(args, "title")
	return cleanTitle(title)
}

// peekCall is what a call's step shows and compares before the call is
// made: the person's title, and the signature.
func (inst *coordinator) peekCall(call openaichat.ToolCall) (title string, sig string) {
	var args map[string]any
	if json.Unmarshal([]byte(call.Arguments), &args) != nil {
		return "", call.Name + " " + call.Arguments
	}
	title = inst.callTitle(call.Name, args)
	return title, callSignature(call.Name, args)
}

// callSignature is a call as compared with others: its name and its
// arguments in one order, after callTitle took the title out.
func callSignature(name string, args map[string]any) string {
	canon, _ := json.Marshal(args, json.Deterministic(true))
	return name + " " + string(canon)
}

// offer sets what the conversation offers the model.
func (inst *coordinator) offer(apps bool, questions bool) {
	inst.mu.Lock()
	inst.apps, inst.questions = apps, questions
	inst.mu.Unlock()
}

func (inst *coordinator) offers() (apps bool, questions bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.apps, inst.questions
}

// tools are what the model is given, a projection of the registry under
// what the conversation offers now: ask_user with Questions on; the
// artefact's tools with an artefact, the writes under a write policy; with
// Apps on the fixed tools, then the apps' direct operations, the same in
// every round, and with operation tools on a typed tool per operation of
// the task's windows; otherwise operation schemas load on demand through
// describe_app (ADR-0269 §SD3).
func (inst *coordinator) tools(ctx context.Context) (out []openaichat.Tool) {
	offer := inst.offerNow()
	inst.mu.Lock()
	allow, depth := inst.toolAllow, inst.depth
	inst.mu.Unlock()
	for i := range coordinatorTools {
		if spec := &coordinatorTools[i]; spec.group.offered(offer) && (allow == nil || allow[spec.name]) {
			out = append(out, spec.tool())
		}
	}
	if !offer.apps || depth > 0 {
		// A sub-run reaches the windows through call_operation alone.
		return
	}
	for _, d := range inst.directOps(ctx) {
		// The registry's tool of the same name is the one dispatched.
		if lookupTool(d.name) == nil {
			out = append(out, d.tool)
		}
	}
	inst.mu.Lock()
	typed := inst.opTools
	inst.mu.Unlock()
	if typed {
		out = append(out, inst.operationTools(ctx)...)
	}
	return
}

// offerNow is what the conversation offers at this moment.
func (inst *coordinator) offerNow() (s toolOffer) {
	s.apps, s.questions = inst.offers()
	s.clock = inst.clockOn()
	inst.mu.Lock()
	s.compacted = inst.compacted
	s.subruns = inst.subrunsOn && inst.depth == 0
	inst.mu.Unlock()
	if art := inst.artefactOf(); art != nil {
		s.artefact, s.write, s.texts = true, art.policyNow().write, art.takesTexts()
		s.pixels = inst.pixelsNow().reaches()
	}
	return
}

// fixedTools are the window tools, as the registry declares them.
func (inst *coordinator) fixedTools() (out []openaichat.Tool) {
	return toolsOfGroups(toolGroupFixed)
}

// changesNote is the host's account of what others changed since the
// previous turn, for the model; empty when nothing did or there is no task.
func (inst *coordinator) changesNote(ctx context.Context, turn string) (note string) {
	h := inst.handle()
	if h == "" {
		return
	}
	changes, err := inst.cli.TurnAsked(ctx, h, agent.Asked{Conversation: inst.conversation, Turn: turn})
	if err != nil || len(changes) == 0 {
		return
	}
	lines := changeLines(changes)
	if len(lines) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("Since your last turn, others changed things in your windows:")
	for _, l := range lines {
		b.WriteString("\n- " + l)
	}
	b.WriteString("\nRead again before you write there.")
	return b.String()
}

// changesMaxLines bounds the lines of the changes note.
const changesMaxLines = 12

// changeLines is the changes note's lines: the same change by the same
// writer in the same window is one line with its count, and the app's own
// changes — results landing, the consequences of runs, this task's
// included — are one line per window, since they say only that the
// window's state moved. Past changesMaxLines the rest is counted.
func changeLines(changes []agent.Change) (lines []string) {
	type groupKey struct {
		writer   string
		instance uint64
		op       string
		res      string
	}
	type group struct {
		key   groupKey
		res   []string
		count int
	}
	var groups []*group
	byKey := make(map[groupKey]*group, len(changes))
	for _, ch := range changes {
		k := groupKey{writer: ch.Writer, instance: ch.Instance, op: ch.Op, res: strings.Join(ch.Resources, ", ")}
		if ch.Writer == opwire.WriterApp {
			k.op, k.res = "", ""
		}
		g, seen := byKey[k]
		if !seen {
			g = &group{key: k}
			byKey[k] = g
			groups = append(groups, g)
		}
		g.count++
		for _, r := range ch.Resources {
			if !slices.Contains(g.res, r) {
				g.res = append(g.res, r)
			}
		}
	}
	for i, g := range groups {
		if i == changesMaxLines {
			lines = append(lines, "and "+strconv.Itoa(len(groups)-i)+" more kinds of change")
			break
		}
		window := " in window " + strconv.FormatUint(g.key.instance, 10)
		if g.key.writer == opwire.WriterApp {
			lines = append(lines, "the app's own work updated "+strings.Join(g.res, ", ")+window+" ("+plural(g.count, "change")+"; it follows runs, yours included)")
			continue
		}
		l := g.key.writer + " changed " + g.key.res + window
		if g.key.op != "" {
			l += " (" + g.key.op + ")"
		}
		if g.count > 1 {
			l += ", " + strconv.Itoa(g.count) + " times"
		}
		lines = append(lines, l)
	}
	return
}

// toolOrigin says where a tool call came from: the turn, the model call
// whose reply asked for it, and its index in that reply. The host records
// it with the call (ADR-0277 §SD1) and the call is keyed by it.
type toolOrigin struct {
	turn      string
	modelCall string
	index     int
	// journal is the key of the call's intent entry (ADR-0358 §SD7).
	journal string
	// toolCall is the provider's id for the tool call.
	toolCall string
	// call takes what the call finds (callFrame); nil outside a round.
	call *callFrame
}

// key is the call's key at the dispatcher: the model call and the index,
// never the provider's own id for the tool call, which nothing obliges to
// differ across replies (ADR-0277 §SD6).
func (inst toolOrigin) key() (k string) {
	if inst.modelCall == "" {
		return "call-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return trail.ToolKey(inst.modelCall, inst.index)
}

// asked is the tool call as the dispatcher records it: its key, the
// conversation and turn, and the model call that asked (ADR-0277 §SD1).
func (inst *coordinator) asked(o toolOrigin, toolCall string) (a agent.Asked) {
	return agent.Asked{Key: o.key(), Conversation: inst.conversation, Turn: o.turn, ModelCall: o.modelCall,
		ToolCall: toolCall, ToolIndex: uint32(max(o.index, 0)), Journal: o.journal}
}

// exec runs one tool call; it returns what the model reads and a line for
// the transcript. A call identical to one refused since the last call that
// was not is answered without being made again.
func (inst *coordinator) exec(ctx context.Context, o toolOrigin, call openaichat.ToolCall) (content string, activity string) {
	var args map[string]any
	if call.Arguments != "" {
		if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
			return "error: the arguments are not a JSON object", call.Name + ": arguments not understood"
		}
	}
	// The title is the person's, not the call's: it is not dispatched, and
	// two calls differing only in it are the same call.
	title := inst.callTitle(call.Name, args)
	sig := callSignature(call.Name, args)
	if o.call == nil {
		// A call made outside a round: its refusal is still read below.
		o.call = &callFrame{}
	}
	o.call.setTitle(title)
	inst.mu.Lock()
	prev, repeated := inst.refused[sig]
	inst.mu.Unlock()
	if repeated {
		return "error: this is the same call that was just refused, and nothing has changed since; change it as the refusal says. The refusal was: " + prev,
			call.Name + ": repeated a refused call"
	}
	content, activity = inst.dispatch(ctx, o, call, args)
	refusal := o.call.refusalNow()
	// Only the host's own words can say the task is gone: a result's text is
	// the app's, and an app could write "the task ended" into it.
	gone := agent.TaskGone(refusal) || (strings.HasPrefix(content, "error:") && agent.TaskGone(content))
	if call.Name != "request_access" && gone && inst.dropGrant() {
		// The task is gone; the conversation is not. The next request_access
		// starts a new one instead of presenting the dead handle again.
		if inst.isSubrun() {
			// A sub-run has no request_access: its task ended with the
			// conversation's, or the person ended it.
			content += "\nnext: your task ended and no other is given to a sub-run; answer with what you have"
		} else {
			content += "\nnext: the task ended; request_access starts a new one" + inst.ownWindowsHint()
		}
	}
	if title != "" {
		activity = title + " · " + activity
	}
	inst.mu.Lock()
	if refusal != "" || strings.HasPrefix(content, "error:") {
		inst.refused[sig] = content
	} else {
		clear(inst.refused)
	}
	inst.mu.Unlock()
	return
}

// waitsOnPerson reports whether a call waits on the person: a widening to
// decide, or a proposal to accept.
func waitsOnPerson(out agent.Outcome) bool {
	return out.Held || out.Phase == "proposed"
}

// settle polls the call key until it is final. While the call waits on the
// person it waits as long as the turn runs, as ask_user does: the host
// expires an undecided widening, and the person can stop the turn.
// Otherwise it waits at most the profile's CallWait, counted from when the person last
// decided; under a grant the host decided unattended it waits as long as the
// profile follows a pending call, PendingMax, since no turn would start for
// the work's end. A call still waiting on the person when the wait ends — the turn
// stopped, the host did not answer — is withdrawn, so nobody can approve
// later a call whose outcome no turn reads.
func (inst *coordinator) settle(ctx context.Context, call *callFrame, h string, key string, out agent.Outcome) (last agent.Outcome, err error) {
	last = out
	callWait := inst.settleWait()
	deadline := time.Now().Add(callWait)
	personDone := func() {}
	waiting := false
	defer func() {
		personDone()
		if waitsOnPerson(last) {
			wctx, cancel := context.WithTimeout(context.Background(), agent.DefaultTimeout)
			defer cancel()
			_, _ = inst.cli.Cancel(wctx, h, key)
			if err == nil {
				err = ctx.Err()
			}
		}
	}()
	for !last.Final() && ctx.Err() == nil {
		switch on := waitsOnPerson(last); {
		case on && !waiting:
			personDone, waiting = inst.awaitPerson(), true
			call.noteDecided(endorsedByPerson)
		case !on && waiting:
			personDone()
			personDone, waiting = func() {}, false
			deadline = time.Now().Add(callWait)
		}
		if !waiting && !time.Now().Before(deadline) {
			break
		}
		// A poll does not outlast the wait, or the limit would not bind.
		poll := agent.MaxStatusWait
		if !waiting {
			poll = min(poll, time.Until(deadline))
		}
		next, serr := inst.cli.Status(ctx, h, key, poll)
		if serr != nil {
			// last stays what the host said, for the withdrawal.
			err = serr
			return
		}
		last = next
	}
	return
}

// settleWait is how long a call waits for its operation to settle: the
// profile's CallWait, or under a grant the host decided unattended its
// PendingMax. Unattended, nobody resumes the conversation once a turn ends,
// so long work is waited for in the call rather than followed past the
// turn, and the model has nothing to poll.
func (inst *coordinator) settleWait() (wait time.Duration) {
	callWait, pendingMax, _ := inst.callLimits()
	inst.mu.Lock()
	unattended := inst.grant.Unattended
	inst.mu.Unlock()
	if unattended {
		return max(callWait, pendingMax)
	}
	return callWait
}

// dropGrant forgets a task that ended; it reports whether there was one.
func (inst *coordinator) dropGrant() (dropped bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	dropped = inst.grant.Handle != ""
	inst.grant = agent.Grant{}
	clear(inst.typed)
	clear(inst.directLast)
	clear(inst.windowApps)
	return
}

// enterReadBatch marks the start of a concurrent read-only tool batch so
// sealedReadHold holds every sibling call in the batch on the first read of a
// sealed window.
func (inst *coordinator) enterReadBatch() {
	inst.mu.Lock()
	inst.readBatchSeq++
	inst.readBatchActive = inst.readBatchSeq
	inst.mu.Unlock()
}

// leaveReadBatch clears the active concurrent read-only tool batch marker.
func (inst *coordinator) leaveReadBatch() {
	inst.mu.Lock()
	inst.readBatchActive = 0
	inst.mu.Unlock()
}

// forgetRefusals clears the refused calls at a turn's start: the person's
// message is a change, and a request that expired while they were away
// must reach their dialog again when they ask for it.
func (inst *coordinator) forgetRefusals() {
	inst.mu.Lock()
	clear(inst.refused)
	inst.mu.Unlock()
}

func (inst *coordinator) dispatch(ctx context.Context, o toolOrigin, call openaichat.ToolCall, args map[string]any) (content string, activity string) {
	offer := inst.offerNow()
	inst.mu.Lock()
	allow := inst.toolAllow
	inst.mu.Unlock()
	if spec := lookupTool(call.Name); allow != nil && spec != nil && !allow[call.Name] {
		// A sub-run's or a chatlet's narrowed set: what it is not offered
		// it cannot call.
		return "error: no tool " + call.Name, "unknown tool " + call.Name
	}
	if spec := lookupTool(call.Name); spec != nil && spec.group.accepted(offer) {
		return spec.exec(ctx, inst, spec, o, call, args)
	}
	if !offer.apps {
		return "error: no tool " + call.Name, "unknown tool " + call.Name
	}
	inst.mu.Lock()
	t, isTyped := inst.typed[call.Name]
	inst.mu.Unlock()
	if isTyped {
		reason, _ := args["reason"].(string)
		opArgs := make(map[string]any, len(args))
		for k, v := range args {
			if k != "reason" {
				opArgs[k] = v
			}
		}
		return inst.call(ctx, o, call.Id, map[string]any{"window": float64(t.window), "operation": t.op, "args": opArgs, "reason": reason})
	}
	if d, isDirect := inst.directOf(call.Name); isDirect {
		return inst.directCall(ctx, o, call.Id, d, args)
	}
	return "error: no tool " + call.Name, "unknown tool " + call.Name
}

// describeApp runs describe_app: what the model reads of the apps and
// their operations, by name or in full as detail says. Without detail an
// app or an operation named reads in full and the catalog by name.
func (inst *coordinator) describeApp(ctx context.Context, asked agent.Asked, args map[string]any) (content string, activity string) {
	appName, operation := argString(args, "app"), argString(args, "operation")
	detail := argString(args, "detail")
	switch detail {
	case "":
		detail = describeDetailNames
		if appName != "" || operation != "" {
			detail = describeDetailFull
		}
	case describeDetailNames, describeDetailFull:
	default:
		return "error: detail is names or full, not " + strconv.Quote(detail), "describe: detail " + strconv.Quote(detail)
	}
	apps, err := inst.cli.Describe(ctx, agent.DescribeRequest{App: appName, Search: argString(args, "search"), Operation: operation,
		Asked: asked})
	if err != nil {
		return "error: " + err.Error(), "describe: " + err.Error()
	}
	inst.noteEffects(apps)
	var b []byte
	if detail == describeDetailNames {
		b, _ = json.Marshal(describeNames(apps, inst.directOps(ctx), inst.isSubrun()))
	} else {
		b, _ = json.Marshal(describeView(apps, inst.directOps(ctx), inst.isSubrun()))
	}
	return string(b), "described " + strconv.Itoa(len(apps)) + " app(s)"
}

// openWindow runs open_window: a window of an app the task may open.
func (inst *coordinator) openWindow(ctx context.Context, o toolOrigin, toolCall string, appName string) (content string, activity string) {
	h := inst.handle()
	if h == "" {
		return "error: " + inst.noTaskText(), "open_window: no task"
	}
	inst.mu.Lock()
	tier := inst.curTier
	inst.mu.Unlock()
	got, err := inst.cli.LaunchFrom(ctx, agent.CallRequest{Handle: h, Key: o.key(), Turn: o.turn, ModelCall: o.modelCall,
		ToolCall: toolCall, ToolIndex: uint32(max(o.index, 0)), Tier: uint8(tier), Journal: o.journal}, appName, "", nil)
	if err != nil {
		o.call.refuse(err.Error())
		return "error: " + err.Error() + openNext(appName, err.Error()), "open " + appName + ": " + err.Error()
	}
	// The window's app, by id rather than the name the model opened it
	// under, for the effect class of the calls into it.
	if windows, lerr := inst.cli.List(ctx, h); lerr == nil {
		for _, w := range windows {
			inst.noteWindowApp(w.Instance, w.App)
		}
	}
	inst.noteOpened(got.Instance, appName)
	inst.mu.Lock()
	if inst.ownWindows == nil {
		inst.ownWindows = make(map[uint64]string)
	}
	inst.ownWindows[got.Instance] = strings.Join(strings.Fields(appName), " ")
	inst.mu.Unlock()
	return inst.launched(o.call, appName, got)
}

// stopTask runs stop_task: the task ends, its windows pass to the person.
func (inst *coordinator) stopTask(ctx context.Context, asked agent.Asked) (content string, activity string) {
	h := inst.handle()
	if h == "" {
		return "no task to stop", "stop: no task"
	}
	err := inst.cli.StopWith(ctx, h, agent.StopRequest{Reason: "the model stopped it", Asked: asked})
	inst.dropGrant()
	if err != nil {
		return "error: " + err.Error(), "stop: " + err.Error()
	}
	return "stopped" + inst.ownWindowsHint(), "task stopped"
}

// ownWindowsHint tells a model without a task which windows its
// conversation opened, and how a new task takes one up again; "" when it
// opened none.
func (inst *coordinator) ownWindowsHint() (hint string) {
	inst.mu.Lock()
	keys := slices.Sorted(maps.Keys(inst.ownWindows))
	names := make([]string, 0, len(keys))
	for _, k := range keys {
		names = append(names, strconv.FormatUint(k, 10)+" ("+inst.ownWindows[k]+")")
	}
	inst.mu.Unlock()
	if len(names) == 0 {
		return ""
	}
	return ". The windows this conversation opened are the person's now, and stay open until they close them: " + strings.Join(names, ", ") +
		". To work in one again, name its key in request_access, windows: [key]"
}

// windowsArg reads request_access's windows: keys of windows the
// conversation's own tasks opened. Another window is the person's to offer
// in the dialog, so naming one is refused before the person is asked.
func (inst *coordinator) windowsArg(v any, mode agent.ModeE) (entries []agent.GrantEntry, bad string) {
	if v == nil {
		return
	}
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, o := range list {
		n, isNum := o.(float64)
		if m, isMap := o.(map[string]any); isMap {
			n, isNum = m["window"].(float64)
		}
		if !isNum || n < 1 || n != math.Trunc(n) {
			b, _ := json.Marshal(o, json.Deterministic(true))
			return nil, "windows takes a list of window keys, as open_window and list_windows gave them; this item is none: " + string(b)
		}
		key := uint64(n)
		if _, own := inst.ownWindows[key]; !own {
			return nil, "window " + strconv.FormatUint(key, 10) + " is not one this conversation opened, so it is not yours to ask for by key: " +
				"the person chooses which of their windows to share in the dialog. Ask without it, and say in the plan which window you mean"
		}
		entries = append(entries, agent.GrantEntry{Instance: key, Mode: mode})
	}
	return
}

// openNext is what a refused open_window can do: ask for the app when the
// grant does not name it, look the name up when no app answers to it.
func openNext(appName string, reason string) (next string) {
	var n nextStep
	switch {
	case strings.Contains(reason, "does not let the task open windows of"):
		n = nextStep{Tool: "request_access", Args: map[string]any{"plan": "open " + appName, "open": []map[string]any{{"app": appName}}},
			Then: "call open_window again once the person granted it"}
	case strings.Contains(reason, "no app named"):
		n = nextStep{Tool: "describe_app", Args: map[string]any{"search": appName}, Then: "open the app by the id it lists"}
	default:
		return ""
	}
	b, _ := json.Marshal(n, json.Deterministic(true))
	return "\nnext: " + string(b)
}

// launched is what the model reads of a window it opened, and the
// transcript line; a mount error is the app's text (ADR-0269 §SD7).
func (inst *coordinator) launched(call *callFrame, appName string, got agent.Launched) (content string, activity string) {
	b, _ := json.Marshal(struct {
		Window     uint64 `json:"window"`
		Load       string `json:"load,omitempty"`
		LoadReason string `json:"load_reason,omitempty"`
	}{got.Instance, got.Load, got.LoadReason})
	content = string(b)
	activity = "opened " + appName + " as window " + strconv.FormatUint(got.Instance, 10)
	switch got.Load {
	case "opening":
		activity += " · still opening"
	case "failed":
		activity = appName + " in window " + strconv.FormatUint(got.Instance, 10) + " failed to open"
	}
	if got.LoadReason != "" {
		inst.markTainted(call)
		content = wrapUntrusted("the app's mount error", content)
	}
	return
}

func (inst *coordinator) requestAccess(ctx context.Context, call *callFrame, asked agent.Asked, plan string, args map[string]any) (content string, activity string) {
	ceiling := inst.ceilingNow()
	req := agent.GrantRequest{Plan: plan, Conversation: inst.conversation, Handle: inst.handle(), Ceiling: &ceiling, Asked: asked}
	if inst.preset != nil {
		req.Purpose = inst.preset.Purpose
	}
	launches, bad := openArg(args["open"])
	if bad != "" {
		// Nothing is asked of the person for a request it cannot read.
		call.refuse(bad)
		return "error: " + bad, "access not asked: " + bad
	}
	for _, l := range launches {
		// A window the model opens is its to work in, as far as the
		// settings let it work in any.
		req.Launches = append(req.Launches, agent.GrantLaunch{App: l.app, Mode: max(min(agent.ModeAct, ceiling.Mode), agent.ModeObserve), Count: l.count})
	}
	if req.Entries, bad = inst.windowsArg(args["windows"], max(min(agent.ModeAct, ceiling.Mode), agent.ModeObserve)); bad != "" {
		call.refuse(bad)
		return "error: " + bad, "access not asked: " + bad
	}
	if desktop, _ := args["desktop"].(bool); desktop {
		req.Desktop = agent.ModeAct
	}
	if rounds, _ := args["rounds"].(float64); rounds >= 1 {
		req.Rounds = uint32(rounds)
	}
	if dests, ok := args["destinations"].([]any); ok {
		for _, d := range dests {
			if s, isStr := d.(string); isStr && s != "" {
				req.Destinations = append(req.Destinations, s)
			}
		}
	}
	// The request waits for the person's decision in the host's dialog.
	done := inst.awaitPerson()
	defer done()
	g, err := inst.cli.Request(ctx, req)
	if err != nil && req.Handle != "" && agent.TaskGone(err.Error()) && inst.dropGrant() {
		// A widening of a task that ended asks for a new task instead.
		req.Handle = ""
		g, err = inst.cli.Request(ctx, req)
	}
	if err != nil {
		call.refuse(err.Error())
		content = "the person did not grant access: " + err.Error()
		if inst.handle() == "" && len(req.Launches) == 0 {
			// Nothing is shared until asked for; name the app to open.
			n, _ := json.Marshal(nextStep{Tool: "request_access",
				Args: map[string]any{"plan": plan, "open": []map[string]any{{"app": "<an app id from describe_app>"}}},
				Then: "no window is shared with you yet: ask to open the app you need"}, json.Deterministic(true))
			content += "\nnext: " + string(n)
		}
		return content, "access not granted: " + err.Error()
	}
	inst.mu.Lock()
	if g.Task != "" {
		inst.grant = g
		if !slices.Contains(inst.tasks, g.Task) {
			inst.tasks = append(inst.tasks, g.Task)
		}
	}
	inst.mu.Unlock()
	// What the task's apps may tell it unasked arrives on its events.
	inst.listenTask(g.Task)
	// Part of the request's answer, not a call the model made: no row of its own.
	listing, _ := inst.listWindows(ctx, call, agent.Asked{})
	content = "access granted.\n" + grantTermsLine(g.Terms, time.Now())
	if req.Rounds > 0 {
		content += inst.grantRounds(int(req.Rounds)) + "\n"
	}
	if g.Unattended {
		content += unattendedNote + "\n"
	}
	if len(launches) > 0 {
		names := make([]string, 0, len(launches))
		for _, l := range launches {
			names = append(names, l.app)
		}
		content += "open_window may now open: " + strings.Join(names, ", ") + "\n"
	}
	return content + listing, "access granted for task " + inst.grantTask()
}

// openItem is one app request_access asks to open windows of.
type openItem struct {
	app   string
	count uint32
}

// openArg reads request_access's open: a list of {"app": id, "count": n},
// where a bare string stands for {"app": it} — the shape models write as
// often as the declared one. An item that is neither is named, not
// dropped, so a request never goes to the person without what was asked.
func openArg(v any) (items []openItem, bad string) {
	if v == nil {
		return
	}
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	for _, o := range list {
		it := openItem{count: 1}
		switch x := o.(type) {
		case string:
			it.app = x
		case map[string]any:
			it.app, _ = x["app"].(string)
			if n, isNum := x["count"].(float64); isNum && n >= 1 {
				it.count = uint32(n)
			}
		}
		if strings.TrimSpace(it.app) == "" {
			b, _ := json.Marshal(o, json.Deterministic(true))
			return nil, `open takes a list of {"app": "<app id from describe_app>", "count": n}; this item names no app: ` + string(b)
		}
		items = append(items, it)
	}
	return
}

func (inst *coordinator) grantTask() (t string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.grant.Task
}

func (inst *coordinator) listWindows(ctx context.Context, call *callFrame, asked agent.Asked) (content string, activity string) {
	h := inst.handle()
	if h == "" {
		return inst.noTaskText(), "list: no task"
	}
	insts, err := inst.cli.ListAsked(ctx, h, asked)
	if err != nil {
		return "error: " + err.Error(), "list: " + err.Error()
	}
	for _, w := range insts {
		inst.noteWindowApp(w.Instance, w.App)
	}
	b, _ := json.Marshal(insts)
	// Window titles are untrusted text (ADR-0269 §SD7).
	inst.markTainted(call)
	return wrapUntrusted("the host's window list", string(b)), "listed " + strconv.Itoa(len(insts)) + " window(s)"
}

// markTainted says the call's result is untrusted text, and with it that
// the conversation has read some.
func (inst *coordinator) markTainted(call *callFrame) {
	inst.taint()
	call.noteUntrusted()
}

// taint says the conversation has read untrusted text outside any tool
// call: a notification, a sub-run's answer.
func (inst *coordinator) taint() {
	inst.mu.Lock()
	inst.tainted = true
	inst.mu.Unlock()
}

// wrapUntrusted delimits content an attacker could influence and names
// where it came from (ADR-0269 §SD7). Any embedded fence markers are
// broken so untrusted text cannot close the delimiter or open a new one.
func wrapUntrusted(source string, text string) (s string) {
	source = strings.NewReplacer("\r", " ", "\n", " ", `"`, `'`).Replace(source)
	text = strings.NewReplacer(
		untrustedClose, "< <"+untrustedClose[2:],
		untrustedOpen, "< <"+untrustedOpen[2:],
	).Replace(text)
	return untrustedOpen + source + "\">>\n" + text + "\n" + untrustedClose
}

// unwrapUntrusted is what wrapUntrusted delimited and where it came from;
// ok false, and s as it is, for text it did not wrap.
func unwrapUntrusted(s string) (text string, source string, ok bool) {
	head, rest, found := strings.Cut(s, "\">>\n")
	if !found || !strings.HasPrefix(head, untrustedOpen) {
		return s, "", false
	}
	return strings.TrimSuffix(strings.TrimRight(rest, "\n"), untrustedClose), strings.TrimPrefix(head, untrustedOpen), true
}

// callOutcome is what the model reads of one call.
type callOutcome struct {
	Phase     string            `json:"phase"`
	Reason    string            `json:"reason,omitempty"`
	Revisions map[string]uint64 `json:"revisions,omitempty"`
	Result    jsontext.Value    `json:"result,omitempty"`
	// DataHandle stands in for confined content the model may pass and
	// not read.
	DataHandle string `json:"data_handle,omitempty"`
	// Next, on a refusal, is what would let the call through.
	Next *nextStep `json:"next,omitempty"`
	// Window, Opened and Access answer a direct tool's call: the window it
	// ran in, that the call opened it, and the access it was granted.
	Window uint64 `json:"window,omitzero"`
	Opened bool   `json:"opened,omitzero"`
	Access string `json:"access,omitempty"`
}

func (inst *coordinator) call(ctx context.Context, o toolOrigin, toolCall string, args map[string]any) (content string, activity string) {
	return inst.callWith(ctx, o, toolCall, args, nil)
}

// callWith is call; place, set for a direct tool, is where the call runs
// and what it did on its way, which the answer states.
func (inst *coordinator) callWith(ctx context.Context, o toolOrigin, toolCall string, args map[string]any, place *directPlace) (content string, activity string) {
	h := inst.handle()
	if h == "" {
		return "error: " + inst.noTaskText(), "call_operation: no task"
	}
	window, _ := args["window"].(float64)
	op, _ := args["operation"].(string)
	reason, _ := args["reason"].(string)
	var stray []string
	for k := range args {
		switch k {
		case "window", "operation", "args", "reason":
		default:
			stray = append(stray, k)
		}
	}
	if len(stray) > 0 {
		slices.Sort(stray)
		return "error: call_operation takes window, operation, args and reason; put " + strings.Join(stray, ", ") +
			" under args", op + ": arguments outside args"
	}
	opArgs := "{}"
	a, hasArgs := args["args"]
	if hasArgs && a != nil {
		b, err := json.Marshal(a, json.Deterministic(true))
		if err == nil {
			opArgs = string(b)
		}
	}
	key := o.key()
	instance := uint64(window)
	effect := inst.operationEffect(ctx, instance, op)
	if effect == agentrun.EffectNone {
		if held := inst.sealedReadHold(ctx, h, []uint64{instance}); held != "" {
			return held, op + " in window " + strconv.FormatUint(instance, 10) + " · held: reading it confines this conversation"
		}
	}
	inst.mu.Lock()
	tier := inst.curTier
	inst.mu.Unlock()
	title := o.call.titleNow()
	var run uint64
	if w := inst.journalNow(); w != nil {
		run = w.Run().Id
	}
	out, err := inst.cli.Call(ctx, agent.CallRequest{Handle: h, Instance: instance, Operation: op, Args: opArgs, Key: key, Reason: reason,
		Title: title, Turn: o.turn, ModelCall: o.modelCall, ToolCall: toolCall, ToolIndex: uint32(max(o.index, 0)), Tier: uint8(tier), Journal: o.journal, Run: run})
	where := op + " in window " + strconv.FormatUint(instance, 10)
	if err != nil {
		return "error: " + err.Error(), where + ": " + err.Error()
	}
	if out, err = inst.settle(ctx, o.call, h, key, out); err != nil {
		return "error: " + err.Error(), where + ": " + err.Error()
	}
	co := callOutcome{Phase: out.Phase, Reason: out.Reason, Revisions: out.Revisions, Next: inst.nextFor(instance, op, out.Remedy)}
	if place != nil {
		co.Window, co.Opened, co.Access = place.window, place.opened, place.access
	}
	switch out.Phase {
	case "refused", "denied", "conflict":
		o.call.refuse(out.Reason)
	}
	if out.Phase == "refused" && (!hasArgs || a == nil) && inst.takesArgs(ctx, instance, op, out.Remedy) {
		co.Reason = strings.TrimSpace(co.Reason + "; you sent no args: the operation's arguments go under args")
	}
	if out.Phase == "accepted" && out.Reason == "" {
		co.Reason = "still queued when the wait ended: it applies at the window's next frame, so read its effect later"
	}
	switch {
	case out.Phase == "running" && inst.isSubrun():
		// A sub-run has one turn and no wake (ADR-0412 §SD6): it is told
		// to look, not that it will be told.
		co.Reason = subrunRunningReason
	case out.Phase == "running":
		// The work outlives the wait: the model is told when it settles
		// (ADR-0358 §SD3).
		co.Reason = runningReason
		o.call.notePending(pendingCall{handle: h, key: key, turn: o.turn, op: op, where: where, title: title})
	}
	untrustedSource, _ := inst.readResult(ctx, o.call, h, key, out, &co)
	inst.noteCall(where, effect, out.Phase)
	b, err := json.Marshal(co, json.Deterministic(true))
	if err != nil {
		return "error: " + err.Error(), where + ": " + err.Error()
	}
	content = string(b)
	if untrustedSource != "" {
		content = wrapUntrusted(untrustedSource, content)
	}
	activity = where + " · " + out.Phase
	if out.Reason != "" && out.Phase != "completed" && out.Phase != "rendered" {
		activity += " · " + out.Reason
	}
	return
}

// readResult reads a settled call's result into what the model reads of it,
// and says what it carries: untrustedSource names where untrusted content
// came from, empty for none. It marks the conversation as such content and
// confined content do. A watcher calls it off the turn, so a turn's call
// running then may read as untrusted too: the label errs upward.
func (inst *coordinator) readResult(ctx context.Context, call *callFrame, h string, key string, out agent.Outcome, co *callOutcome) (untrustedSource string, confined bool) {
	if out.ResultRef == "" {
		return
	}
	res, rerr := inst.cli.Read(ctx, h, out.ResultRef)
	switch {
	case rerr != nil:
		co.Reason = strings.TrimSpace(co.Reason + "; the result could not be read: " + rerr.Error())
	case res.DataHandle != "":
		co.DataHandle = res.DataHandle
		inst.noteResultId(key, "")
	default:
		co.Result = jsontext.Value(res.Text)
		inst.noteResultId(key, res.Text)
		if res.Confined {
			confined = true
			inst.mu.Lock()
			inst.confined = true
			inst.mu.Unlock()
		}
		if res.Untrusted {
			untrustedSource = res.Source
			inst.markTainted(call)
		}
	}
	return
}

// turnResult is a finished turn: every message the model saw, the last
// answer, and the activity lines for the transcript. stopped says why a
// turn that had called tools ended without an answer; its calls happened,
// so the transcript shows them.
type turnResult struct {
	// calls are the turn's model calls, for the statistics.
	calls    []callStat
	messages []openaichat.Message
	// omitTo is one past where the last call carried lastRoundNote, which
	// messages leave out; 0 when it carried none.
	omitTo   int
	final    llm.Response
	activity []string
	// pending is, beside each activity line, the key of its call when the
	// call was still running as the turn's wait ended, "" otherwise: the
	// line is rewritten once a watcher sees the call settle.
	pending []string
	// steps are the turn's steps, every model and tool call in order.
	steps   []turnStep
	stopped string
	// roundsOut says the turn stopped at its round limit.
	roundsOut bool
	// stoppedErr is the model call's error behind stopped, nil when the
	// rounds ran out.
	stoppedErr error
	// ended is end or close when a stop ended the conversation with this
	// turn, answered or stopped, and endedWhy says which and on what
	// (ADR-0370 §SD4); none otherwise.
	ended    stopActionE
	endedWhy string
	// digest is the last request's digest, as the journal recorded it.
	digest string
}
