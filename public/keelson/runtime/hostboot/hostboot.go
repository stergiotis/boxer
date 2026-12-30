package hostboot

import (
	"context"
	"encoding/binary"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/identity/identgen/leased/rowalloc"
	"github.com/stergiotis/boxer/public/keelson/data/chlocalbroker"
	"github.com/stergiotis/boxer/public/keelson/data/chlocalpool"
	"github.com/stergiotis/boxer/public/keelson/data/storeexec"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/agentrunstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/appcenter"
	appcenterlaunch "github.com/stergiotis/boxer/public/keelson/runtime/appcenter/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/appoverride"
	"github.com/stergiotis/boxer/public/keelson/runtime/appstate"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention/attentionchrome"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout"
	"github.com/stergiotis/boxer/public/keelson/runtime/audit"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/coveragebus"
	"github.com/stergiotis/boxer/public/keelson/runtime/covscrape"
	"github.com/stergiotis/boxer/public/keelson/runtime/covtrail"
	"github.com/stergiotis/boxer/public/keelson/runtime/docstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore/chstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker/pickerbridge"
	"github.com/stergiotis/boxer/public/keelson/runtime/headstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/heartbeat"
	"github.com/stergiotis/boxer/public/keelson/runtime/helphost"
	"github.com/stergiotis/boxer/public/keelson/runtime/hostchrome"
	"github.com/stergiotis/boxer/public/keelson/runtime/httpegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/introspecthost"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/launcher"
	"github.com/stergiotis/boxer/public/keelson/runtime/launchlimit"
	"github.com/stergiotis/boxer/public/keelson/runtime/linkhost"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/loghost"
	"github.com/stergiotis/boxer/public/keelson/runtime/moderator"
	"github.com/stergiotis/boxer/public/keelson/runtime/natsbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/registration"
	"github.com/stergiotis/boxer/public/keelson/runtime/schemacheck"
	"github.com/stergiotis/boxer/public/keelson/runtime/servicehost"
	"github.com/stergiotis/boxer/public/keelson/runtime/sessiondata"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/suggestions"
	"github.com/stergiotis/boxer/public/keelson/runtime/sysmetricsbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/sysmscrape"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	tasksupervisor "github.com/stergiotis/boxer/public/keelson/runtime/task/supervisor"
	"github.com/stergiotis/boxer/public/keelson/runtime/topo"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/keelson/runtime/trailviewer"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/lane"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
	"github.com/stergiotis/boxer/public/keelson/runtime/workstatelet"
	"github.com/stergiotis/boxer/public/observability/coverage"
	"github.com/stergiotis/boxer/public/observability/coverage/covsnap"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/runinfo"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/anchor"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	"github.com/stergiotis/boxer/public/thestack/imzero2/application"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/filepicker"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/runtimestatus"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostaudio"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
	"github.com/stergiotis/boxer/public/thestack/imzero2/lanesink"
)

const (
	// DefaultShutdownGrace bounds how long a signal-driven shutdown waits for
	// the render loop to reach a frame boundary before the process is forced
	// down.
	DefaultShutdownGrace = 10 * time.Second
	// DefaultFactsPingTimeout is how long the facts store waits for ClickHouse
	// before falling back to memory.
	DefaultFactsPingTimeout = 2 * time.Second
	// trailFlushInterval is how often the host's trail lands rows nothing
	// asked to land, such as bus requests; it bounds both their delay and
	// the seals they add, one per flush that lands rows.
	trailFlushInterval = time.Second
	// serviceStopTimeout bounds each service's shutdown in Close.
	serviceStopTimeout = 5 * time.Second
	// sysmetricsInterval is the co-located scraper's sampling period.
	sysmetricsInterval = time.Second
)

// persistOpenTimeout bounds the persist store backend's DDL over HTTP at
// boot, and each retry of a store the boot could not open (ADR-0408
// §SD7): a server that answered the ping and then stalls must not hang
// boot. App state does not move to a store that opens later, so the bound
// is what decides whether a slow server's run keeps its state; a variable
// so the package's tests can shorten it.
var persistOpenTimeout = 15 * time.Second

// Services selects the optional bus-backed services Boot wires (ADR-0211
// §SD2). The zero value boots identity, facts, heartbeat, the bus with its
// audit sink, the task supervisor and the window host — the pieces an app
// needs for the ADR-0026 lifecycle — and nothing else. Each true field
// adds one service; a service that fails to start is logged and skipped,
// never fatal, as in the carousel.
type Services struct {
	// Fs is the fs.* Powerbox: file dialogs driven by the per-frame picker
	// overlay (ADR-0026 §SD7).
	Fs bool
	// Persist is runtime.persist.*, backed by boxer.persiststate when the
	// facts store reached ClickHouse and by memory otherwise.
	Persist bool
	// Watchbill is the process's durable-work worker (ADR-0223 §SD8) over
	// the persist backend's database. It needs Persist on a live store;
	// without one the worker is not started.
	Watchbill bool
	// ChLocal is runtime.ch.local.exec.*: lazily created `clickhouse local` pools
	// (ADR-0028 §SD9).
	ChLocal bool
	// AdhocData is the ad-hoc dataset capability (ADR-0240): publish,
	// resolve, retract and the keelson('adhoc') catalog. Reading a dataset
	// still needs ChLocal and Introspect, which fail visibly on their own.
	AdhocData bool
	// SessionData is runtime.sessiondata.*: named data sets a statement
	// reads, held in ClickHouse sessions per task or per person (ADR-0406,
	// proposed), and keelson('session_datasets'). It reads ad-hoc datasets
	// through AdhocData when that is on.
	SessionData bool
	// LadingPublish is runtime.lading.publish.<tag>: writes into the lading store
	// under the caller's mount tag, after the placement check (ADR-0341,
	// proposed). It connects from the CLICKHOUSE_* variables on the first
	// publish; without a reachable store a publish fails with the reason.
	LadingPublish bool
	// Clipboard is clipboard.*: copies drained into egui copy ops each frame.
	Clipboard bool
	// AudioOut is runtime.audio.out.open: an audio output for an app that asks for
	// one, on Options.AudioDevice (ADR-0372 §SD2). Without it an
	// app that plays sound gets the device-less sink.
	AudioOut bool
	// Coverage samples Go coverage counters onto the bus when
	// IMZERO2_COVERAGE_INTERVAL asks for it (ADR-0169), and, when
	// IMZERO2_COVERAGE_TRAIL asks for it too, writes coverage to the trail
	// (ADR-0343).
	Coverage bool
	// Sysmetrics publishes system metrics onto the host bus (ADR-0090): a
	// co-located /proc scraper, or a bridge from NATS when
	// IMZERO2_SYSMETRICS_NATS_URL is set.
	Sysmetrics bool
	// Introspect serves the keelson introspection tables over loopback HTTP
	// (ADR-0094); KEELSON_INTROSPECT_ENABLE turns it off.
	Introspect bool
	// AppState is runtime.appstate.*: the app-state manager's delete seam
	// over the state store (ADR-0185 §SD3). Without a durable store it
	// still answers, refusing with the reason.
	AppState bool
	// LLM is runtime.llm.*: model inference through the host's one provider
	// (ADR-0254). Without BOXER_LLM_ENDPOINT and BOXER_LLM_MODEL it still
	// answers, saying no model is configured.
	LLM bool
	// HTTP is runtime.net.http.fetch.*: HTTP egress to the registered destinations
	// (ADR-0262). A destination that failed to resolve is refused with the
	// reason.
	HTTP bool
	// Streams is runtime.net.stream.open.*: connections to the endpoints the
	// deployment names, on this machine or over SSH (ADR-0447). An endpoint
	// that cannot be used is refused with the reason.
	Streams bool
	// Agent is runtime.agent.*: the services through which a caller
	// discovers and calls the operations apps declare (ADR-0269).
	Agent bool
	// SQLSurface reconciles leeway's SQL read surface (ADR-0171) on the
	// facts server at boot, off the boot path, and with it the views
	// registered as its dependents — the trail's (ADR-0277) wherever
	// boxer.facts is. Only when the facts store reached ClickHouse; a
	// failure is a warning, and play's own reconcile stays as it was.
	SQLSurface bool
}

// AllServices is every service on — the carousel's configuration.
func AllServices() Services {
	return Services{
		Fs: true, Persist: true, Watchbill: true, ChLocal: true, AdhocData: true, SessionData: true, LadingPublish: true,
		Clipboard: true, AudioOut: true, Coverage: true, Sysmetrics: true, Introspect: true,
		AppState: true, LLM: true, HTTP: true, Streams: true, Agent: true, SQLSurface: true,
	}
}

// SeedWindow is one window opened with a typed launch config at boot
// (ADR-0211 §SD3): the window-host form of ADR-0135's `runtime.windowhost.open`
// request. Kind must match the app manifest's LaunchKind and Config must
// pass that kind's registered probe; a failure is a boot error, unlike the
// best-effort LaunchApps seeds, because the caller asked for this exact
// window.
type SeedWindow struct {
	AppId  app.AppIdT
	Kind   string
	Config []byte
}

// Options configures Boot. The zero value is a usable minimal host over
// app.DefaultRegistry with no optional services and no seeded windows.
type Options struct {
	// Log is the base logger; the run id is stamped onto it by Boot.
	Log zerolog.Logger
	// Registry is the app registry the window host serves; nil is
	// app.DefaultRegistry.
	Registry *app.Registry
	// AppsOverrideSql restates the descriptive properties of the
	// registered apps for this process (ADR-0376, proposed): a ClickHouse
	// SELECT over keelson.apps returning id and any of display, summary,
	// icon, topics, keywords and maturity, evaluated once at boot before
	// the launch limit. It is a downstream binary's override;
	// KEELSON_APPS_OVERRIDE_SQL, the operator's, is applied after it and
	// reads the table as it left it. Empty overrides nothing.
	AppsOverrideSql string
	// Workstatelets is the catalog the window host opens workstatelet
	// documents from and captured ones are minted into (ADR-0369,
	// proposed); nil is workstatelet.DefaultCatalog.
	Workstatelets *workstatelet.Catalog
	// Services selects the optional services.
	Services Services
	// WatchbillAppId is the app opened when the person follows a job notice
	// from the attention chrome. Empty resolves the registered app declaring
	// the "watchbillLaunch" launch kind, if any.
	WatchbillAppId app.AppIdT
	// AudioDevice is what Services.AudioOut opens streams on. Nil picks by
	// where the person is: the audio lane to the active remote viewer's page
	// when IMZERO2_HEADLESS_LISTEN names a carrier and the client that was
	// launched has one, and otherwise audioout.PulseDevice, the sound server
	// of the machine the process runs on (ADR-0372 §SD2).
	AudioDevice audioout.DeviceI
	// LaunchApps are pre-resolved apps opened without a config, best-effort
	// (a failed open is logged and skipped). In screenshot mode
	// (IMZERO2_SCREENSHOT_DIR set) they are the tour renderers instead and
	// at least one is required.
	LaunchApps []app.AppI
	// SeedWindows are windows opened with a launch config; see SeedWindow.
	// Ignored in screenshot mode.
	SeedWindows []SeedWindow
	// SeedServices are launch configs delivered to services at their Mount
	// (ADR-0352 §SD1), the service form of SeedWindow: a seed
	// that does not fit its app is a boot error; one naming a service the
	// predicate did not select is logged and skipped. Ignored in screenshot
	// mode.
	SeedServices []servicehost.Seed
	// NoWindowHost boots a process without a window host and without the
	// imzero2 client (ADR-0352 §SD6): identity, facts, bus,
	// services and the service host, nothing drawn. Such a process hosts
	// headless apps only; Wait, not Run, holds it until a signal. Ignored in
	// screenshot mode.
	NoWindowHost bool
	// Facts, when non-nil, replaces the ClickHouse-or-memory facts store
	// chosen from the CLICKHOUSE_* environment. Tests and adopters that
	// never persist pass factsstore.NewInMemoryFactsStore().
	Facts factsstore.FactsStoreI
	// FactsRowIds says where the ClickHouse facts store's row ids come
	// from; the zero value is the lease table beside the facts table. A
	// deployment with an id authority of its own passes its allocator
	// here (chstore.RowIds). Ignored when Facts is set.
	FactsRowIds chstore.RowIds
	// FactsPingTimeout bounds the ClickHouse reachability probe; zero is
	// DefaultFactsPingTimeout.
	FactsPingTimeout time.Duration
	// ExtraAuditSinks receive every audited bus request beside the durable
	// trail sink (the carousel adds the capability inspector's counters).
	ExtraAuditSinks []audit.AuditSinkI
	// VideoOutput and HelpHost enable the corresponding chrome menus
	// (hostchrome.ChromeConfig).
	VideoOutput bool
	HelpHost    bool
	// KeepCoreDumps leaves core dumps enabled. By default they are disabled
	// before any key or decrypted buffer can exist (ADR-0134 §SD8).
	KeepCoreDumps bool
	// BeforeFirstFrame runs once before the first frame is rendered; may be
	// nil.
	BeforeFirstFrame func() error
	// AfterHost runs once the bus, services and window host exist and before
	// introspection starts — the place for registrations that need the bus
	// or the introspection registry (passes, SQL vocabularies, applet
	// stores). An error aborts Boot. May be nil.
	AfterHost func(rt *Runtime) error
	// ShutdownGrace bounds a signal-driven shutdown; zero is
	// DefaultShutdownGrace.
	ShutdownGrace time.Duration
	// Cell, when non-nil, is the deployment's declared boundary (ADR-0307
	// §SD1) in place of the one built from the BOXER_CELL_* environment;
	// Boot copies it and adds what the binary registers (the egress
	// destinations, the model host), so the caller's value is not changed.
	Cell *cell.Declaration
	// MountValues are app-owned values the host hands every window and
	// service it mounts (ADR-0335 §SD1). Built-in runtime keys (cell,
	// problems, suggestions) are populated by Boot and take precedence if
	// repeated.
	MountValues map[any]any
	// AgentPolicy holds optional host-level policy overrides for the agent
	// operations service (agent.Config.Policy). The zero value enforces
	// strict defaults.
	AgentPolicy agent.Policy
	// ScreenshotDir, when non-empty, selects screenshot mode with that
	// destination; empty reads IMZERO2_SCREENSHOT_DIR. Env values are cached
	// process-wide on first read, so tests set this rather than the variable.
	ScreenshotDir string
}

// Runtime is the booted host: every wired piece, exported so a caller can
// label, inspect or extend it, plus the render loop and the shutdown edge.
type Runtime struct {
	// coordinators are the names and ids resolved at boot from
	// BOXER_AGENT_COORDINATORS and its predicate.
	coordinators []string
	RunInfo      *runinfo.Inst
	// AgentRuns is the run journal's store (ADR-0308) and Anchors the
	// chain heads' (ADR-0314); nil when the service did not start.
	AgentRuns agentrun.StoreI
	Anchors   anchor.StoreI
	// Cell is the deployment's declared boundary (ADR-0307 §SD1), built
	// once before any service starts and shared by the model service, the
	// egress service, the clipboard broker and keelson('sinks'), so the
	// four enforce and show one declaration.
	Cell *cell.Declaration
	// Facts is the audit trail; IsChStore tells whether it reached ClickHouse.
	Facts     factsstore.FactsStoreI
	IsChStore bool
	Bus       *inprocbus.Inst
	// Fs, Persist, ChLocal, Adhoc, Clipboard, AudioOut and Tasks are nil when the
	// service is off or failed to start.
	Fs        *fsbroker.Service
	Persist   *persist.Service
	ChLocal   *chlocalbroker.Service
	Adhoc     *adhocdata.Service
	Lading    *ladingpublish.Service
	Clipboard *clipboardbroker.Service
	AudioOut  *audioout.Service
	Tasks     *tasksupervisor.Supervisor
	// persistStore is the backend behind runtime.persist, which host
	// services keep their own state in too.
	persistStore persist.StorageBackendI
	// PersistBackend is the persist backend label ("store" / "mem") and
	// PersistExec the executor behind a store backend, nil otherwise.
	PersistBackend string
	PersistExec    recordstore.ExecutorI
	// storeRetry retries, in the background, a store the boot reached and
	// could not open, until the held trail lands (ADR-0408); nil when the
	// boot opened it or never reached a server.
	storeRetry *storeRetry
	// Trail is the audit trail's one writer (ADR-0277): the model service,
	// the dispatcher and the egress service record through it. Durable where
	// PersistExec is set, held until the store retry releases it where the
	// server answered and the state table did not open (ADR-0408 §SD1);
	// never nil once the services have booted.
	Trail     *trail.Recorder
	auditSink *audit.AsyncSink
	// AppState is the app-state manager's delete seam (ADR-0185 §SD3); nil
	// when the service is off or failed to start.
	AppState *appstate.Service
	// LLM is the model-inference service (ADR-0254); nil when off or
	// failed to start.
	LLM *llm.Service
	// HTTP is the egress service (ADR-0262); nil when off or failed to
	// start.
	HTTP *httpegress.Service
	// Streams is the connection service (ADR-0447); nil when off or failed
	// to start.
	Streams *streamegress.Service
	// SessionData is the session data capability (ADR-0406, proposed); nil
	// when off or failed to start.
	SessionData *sessiondata.Service
	// Agent is the app operations service (ADR-0269); nil when off or
	// failed to start.
	Agent *agent.Service
	// Attention is the person's queue in host chrome (ADR-0324);
	// nil without the agent service.
	Attention *attentionchrome.Chrome
	// AttentionQueue is the queue the chrome reads, nil when the agent
	// service did not start; keelson('attention_queue') reads it too.
	AttentionQueue *attention.Queue
	// Moderator is the built-in moderator (ADR-0302); nil unless
	// BOXER_MODERATOR is set.
	Moderator *moderator.Service
	// State is where workingsets and column-width overrides live (ADR-0105
	// Update 2026-08-15): the durable persist backend when ClickHouse is
	// reachable, an in-memory twin otherwise. Never nil after Boot, and
	// set whether or not the persist service runs.
	State statestore.StoreI
	// Watchbill is the running worker and WatchbillStore its store; both
	// nil when the service is off or had no store to run over.
	// WatchbillPresence is the worker's declaration on the facts store
	// (ADR-0237) and WatchbillLiveness the heartbeat reader behind the
	// sweep; nil where the facts store reads no heartbeats.
	Watchbill      *watchbill.Worker
	WatchbillStore *watchbill.SqlStore
	// WatchbillLane runs agent-caused jobs in children of this executable
	// (ADR-0344 §SD4); nil unless KEELSON_WATCHBILL_ISOLATE_AGENT_JOBS.
	WatchbillLane     *lane.Coordinator
	WatchbillPresence *watchbill.Presence
	WatchbillLiveness watchbill.LivenessI
	// Introspect is the shared introspection registry (populated whether or
	// not the HTTP host serves it).
	Introspect *introspect.Registry
	// Problems lists every app instance's problem board (ADR-0413 §SD3),
	// handed to every app the host and the service host mount and served
	// as keelson('app_problems').
	Problems *problems.Registry
	// Schemas holds the schema verdicts of the stored tables this host
	// uses (ADR-0387), served as keelson('schema_tables').
	Schemas *schemacheck.Board
	// KeelsonQuery reports whether the keelson.query bus service
	// (ADR-0253) started with the introspection host.
	KeelsonQuery bool
	// HostServices names the registered host services that started.
	HostServices []string
	Coverage     *coverage.Sampler
	// CoverageTrail writes coverage to the trail (ADR-0343);
	// nil unless IMZERO2_COVERAGE_TRAIL asked for it on a sampling build.
	CoverageTrail *covtrail.Service
	Status        *runtimestatus.Snapshot
	// Host is the window host; nil in screenshot mode and under
	// NoWindowHost.
	Host *windowhost.Inst
	// Links is the link service (ADR-0409); nil without a
	// window host.
	Links *linkhost.Service
	// Services is the service host (ADR-0352 §SD2): the headless
	// apps KEELSON_SERVICES_WHERE selected, mounted at boot. nil in
	// screenshot mode.
	Services *servicehost.Inst
	// Renderers are the per-frame render functions in order.
	Renderers      []func() error
	ScreenshotMode bool

	// ctx is Boot's: the runtime's lifetime. The shutdown's ctx is cut
	// from it (shutdownCtx), keeping its values and not its cancellation.
	ctx       context.Context
	opts      Options
	heartbeat *heartbeat.Inst
	cleanups  []func(ctx context.Context)
	reapOnce  sync.Once
	closeOnce sync.Once
	// showRunning opens the app center on its Running tab, for the Window
	// menu (ADR-0348); nil where the app center cannot be launched.
	showRunning func() (err error)
	// openRunning opens it on the Running tab under a filter, for a slow
	// window's notice (ADR-0351 §SD6); nil where showRunning is.
	openRunning func(title string) (err error)
	// suggested gives each window the changes suggested to it (ADR-0433
	// §SD7).
	suggested suggestions.Host
	// workstateletMenu is the Window menu's "Save desktop as workstatelet"
	// (ADR-0369 §SD7); nil where captures cannot be stored.
	workstateletMenu *hostchrome.WorkstateletMenu
}

// Boot wires the runtime in the carousel's order (ADR-0211 §SD1): identity,
// facts store, runtime-start row, heartbeat, bus with audit, the selected
// services, task supervisor, status snapshot, window host or screenshot
// renderers, AfterHost, introspection. It does not create the imzero2
// application; Run does. Every failure of an optional service is logged and
// leaves that service nil; only a failed registration (ADR-0396 §2), a
// benchmark take the run row cannot carry,
// a seeded window that cannot open or an AfterHost error abort.
func Boot(ctx context.Context, opts Options) (rt *Runtime, err error) {
	// ADR-0396 §2: a registration that failed at package initialisation —
	// an app, a launch kind, a destination, a host service — stops the host,
	// with every failure listed, rather than leaving a hole found later.
	if err = registration.Err(); err != nil {
		return nil, eh.Errorf("hostboot: refusing to start; registrations failed:\n%w", err)
	}
	// Before the facts store sends its first statement (ADR-0403).
	installStatementPasses()
	// A run row that cannot carry the take it was started for would pass
	// for another run's (ADR-0344 §SD5).
	take, err := runinfo.BenchTakeFromEnv()
	if err != nil {
		return nil, eh.Errorf("the run's driver stamp: %w", err)
	}
	rt = &Runtime{ctx: ctx, opts: opts}
	defer func() {
		if err != nil && rt != nil {
			rt.closeForShutdown()
			rt = nil
		}
	}()
	logger := opts.Log
	if !opts.KeepCoreDumps {
		disableCoreDumps(logger)
	}

	// Identity first so every line below carries run_id.
	runInst, riErr := runinfo.Init()
	if riErr != nil {
		logger.Warn().Err(riErr).Msg("runinfo init failed; continuing without run identity")
	} else {
		// The log bridge was installed before the run existed; its rows
		// carry this run from here on (ADR-0345, the update of 2026-10-30).
		loghost.AdoptRun(runInst.RunId)
		logger = runinfo.TagLogger(logger, runInst)
		logger.Info().
			Str("run_id", runInst.RunId).
			Str("hostname", runInst.Hostname).
			Int("pid", runInst.Pid).
			Str("go_version", runInst.GoVersion).
			Str("vcs_revision", runInst.VcsRevision).
			Bool("vcs_modified", runInst.VcsModified).
			Str("module_path", runInst.ModulePath).
			Str("component", topo.Self()).
			Msg("runinfo: process boot")
	}
	rt.RunInfo = runInst
	rt.opts.Log = logger

	// Facts store: ConfigFromEnv, not Defaults — a server that needs
	// credentials is reached with CLICKHOUSE_USER / CLICKHOUSE_PASSWORD and
	// CLICKHOUSE_ENDPOINT repoints it. Every row carries the run (ADR-0191
	// §SD3).
	factsCfg := chstore.ConfigFromEnv()
	// The read table (ADR-0402 §SD3) is checked once, before any reader is
	// built: a malformed BOXER_FACTS_READ_TABLE fails the boot rather than
	// leaving the readers that cannot report it on the table written to.
	if _, err = factsschema.ReadTable(); err != nil {
		err = eh.Errorf("hostboot: %w", err)
		return
	}
	if runInst != nil {
		factsCfg.RunId = runInst.RunId
	}
	factsCfg.RowIds = opts.FactsRowIds
	if opts.Facts != nil {
		rt.Facts = opts.Facts
	} else {
		pingTimeout := opts.FactsPingTimeout
		if pingTimeout <= 0 {
			pingTimeout = DefaultFactsPingTimeout
		}
		rt.Facts, rt.IsChStore = chstore.NewWithFallback(ctx, factsCfg, logger, pingTimeout)
	}
	if runInst != nil {
		row := factsstore.RuntimeStartRow{
			RunId:        runInst.RunId,
			Hostname:     runInst.Hostname,
			Pid:          runInst.Pid,
			GoVersion:    runInst.GoVersion,
			VcsRevision:  runInst.VcsRevision,
			VcsModified:  runInst.VcsModified,
			VcsBuildInfo: runInst.VcsBuildInfo,
			BuildId:      runInst.BuildId,
			ModulePath:   runInst.ModulePath,
			Ts:           runInst.StartedAt,
		}
		stampDriver(&row, take, sceneOf())
		_, wErr := rt.Facts.WriteRuntimeStart(ctx, row)
		if wErr != nil {
			logger.Warn().Err(wErr).Msg("runtime-start audit write failed")
		}
		// Liveness signal: a crashed process is told from a clean shutdown by
		// the absence of a recent heartbeat. Stopped by Reap.
		hbInst, hbErr := heartbeat.Start(ctx, rt.Facts, runInst.RunId, heartbeat.DefaultInterval, logger)
		if hbErr != nil {
			logger.Warn().Err(hbErr).Msg("heartbeat: start failed")
		} else {
			rt.heartbeat = hbInst
		}
	}

	// In-proc subject router (ADR-0026 §SD3, §SD5), unconditional so apps
	// with declared Caps have a real BusI. Its audit sink is wired once the
	// trail it records through exists (bootServices).
	rt.Bus = inprocbus.NewInst(logger)

	rt.bootServices(ctx, factsCfg)
	if err = rt.checkSchemas(ctx, factsCfg); err != nil {
		err = eh.Errorf("hostboot: %w", err)
		return
	}

	taskSupBus := rt.Bus.NewClient(tasksupervisor.AppId, tasksupervisor.Caps())
	taskSup := tasksupervisor.New(taskSupBus, rt.Facts, logger, tasksupervisor.Opts{})
	if startErr := taskSup.Start(ctx); startErr != nil {
		logger.Warn().Err(startErr).Msg("task supervisor: start failed; runtime.task.* observable but un-audited")
	} else {
		rt.Tasks = taskSup
		rt.onClose(func() { _ = taskSup.Stop() })
	}

	rt.bootHostServices(ctx)

	rt.Status = rt.statusSnapshot()

	screenshotDir := opts.ScreenshotDir
	if screenshotDir == "" {
		screenshotDir = imzero2env.ScreenshotDir.Get()
	}
	rt.ScreenshotMode = screenshotDir != ""
	// The launch limit (ADR-0272) is in force before the first window, seeded
	// or toured, opens. Unset, it costs nothing and touches no chlocal.
	reg := opts.Registry
	if reg == nil {
		reg = app.DefaultRegistry
	}
	// The override (ADR-0376) lands before the launch limit, so the
	// predicates over keelson.apps select by the values it leaves.
	if err = appoverride.Apply(ctx, rt.Bus, reg, rt.ChLocal != nil, opts.AppsOverrideSql, logger); err != nil {
		err = eh.Errorf("hostboot: %w", err)
		return
	}
	if err = launchlimit.Apply(ctx, rt.Bus, reg, rt.ChLocal != nil, logger); err != nil {
		err = eh.Errorf("hostboot: %w", err)
		return
	}
	if err = rt.resolveCoordinators(ctx, reg); err != nil {
		err = eh.Errorf("hostboot: %w", err)
		return
	}
	if rt.ScreenshotMode {
		if len(opts.LaunchApps) == 0 {
			err = eh.Errorf("--launch must match at least one app in screenshot mode (IMZERO2_SCREENSHOT_DIR set)")
			return
		}
		for _, a := range opts.LaunchApps {
			if id := a.Manifest().Id; !reg.Launchable(id) {
				err = eb.Build().Str("id", string(id)).Errorf("hostboot: screenshot mode: app is not launchable under %s", launchlimit.Where.Spec().Name) //boxer:lint disable=CS013 reason="shape 3: the variable's name is what the reader changes"
				return
			}
		}
		for _, a := range opts.LaunchApps {
			logger.Info().Str("id", string(a.Manifest().Id)).Msg("screenshot mode: adding tour renderer")
			rt.Renderers = append(rt.Renderers, hostchrome.DecorateRenderer(hostchrome.AdaptToRenderer(a), rt.chrome(nil, nil)))
		}
	} else if opts.NoWindowHost {
		// A process without a window hosts headless apps only (ADR-0352
		// §SD6); the service host mints its own instance keys,
		// since no window shares the space.
		if err = rt.bootServiceHost(ctx, reg, nil); err != nil {
			return
		}
	} else {
		err = rt.bootWindowHost()
		if err != nil {
			return
		}
	}

	att := rt.bootAttention()
	rt.bootAgent(att)
	rt.bootModerator()

	if opts.AfterHost != nil {
		if err = opts.AfterHost(rt); err != nil {
			err = eh.Errorf("hostboot: after-host hook: %w", err)
			return
		}
	}

	rt.bootIntrospect()
	rt.startStoreRetry()
	return
}

// bootServices starts the selected optional services in the carousel's
// order: fs, persist, chlocal, adhoc, clipboard, coverage.
func (rt *Runtime) bootServices(ctx context.Context, factsCfg chstore.Config) {
	logger := rt.opts.Log
	svc := rt.opts.Services
	if svc.Fs {
		fsSvc, fsErr := fsbroker.NewService(rt.Bus, logger)
		if fsErr != nil {
			logger.Warn().Err(fsErr).Msg("fsbroker: service start failed; fs.* will be unbound")
		} else {
			rt.Fs = fsSvc
		}
	}
	// App state (ADR-0105 D3a and its Update of 2026-08-15): persist
	// values, workingsets and column-width overrides share one backend over
	// the state table. It opens whether or not the persist service runs:
	// workingsets and column widths rode the facts store, which every host
	// has, before they moved to the state table, and a host that runs
	// without runtime.persist keeps them.
	//
	// A host a scene launched never opens the state table (ADR-0396 §7): it
	// shares the server of the machine it runs on, so its reads would show
	// what that person last left and its writes would reach their next
	// window. It keeps its app state in memory, which ends with it.
	persistCtx, persistCancel := context.WithTimeout(ctx, persistOpenTimeout)
	scene := sceneLaunched()
	if scene && rt.IsChStore {
		logger.Info().Msg("persist: a scene's host keeps app state in memory, away from the live state table")
	}
	backend, label, backendClose, exec, unopened, openErr := selectPersistBackend(persistCtx, factsCfg, rt.IsChStore && !scene, logger)
	persistCancel()
	rt.onClose(backendClose)
	rt.State = stateStoreFor(backend)
	rt.persistStore = backend
	if svc.Persist {
		persistSvc, pErr := persist.NewService(rt.Bus, logger, backend)
		if pErr != nil {
			logger.Warn().Err(pErr).Msg("persist: service start failed; runtime.persist.* will be unbound")
		} else {
			if rt.opts.Registry != nil {
				persistSvc.SetRegistry(rt.opts.Registry)
			}
			rt.Persist = persistSvc
			rt.PersistBackend = label
			rt.PersistExec = exec
			rt.onClose(persistSvc.Close)
		}
	}
	// The audit trail (ADR-0277), durable where the persist backend is the
	// server that holds boxer.facts. It closes after the services that write
	// through it and before the backend they share.
	runId := ""
	if rt.RunInfo != nil {
		runId = rt.RunInfo.RunId
	}
	// The anchor store (ADR-0314 §SD2, by scope since ADR-0327 §SD7) is the
	// organisation's to run outside any person's control: the one
	// BOXER_ANCHOR_STORE_URL names, whose receipts are durable. Without it,
	// or when it cannot be reached, the host holds heads in memory, every
	// receipt is non-durable, the journal marks such heads local, and the
	// record says plainly that nothing outside the host anchors them. Built
	// before the trail, whose seals anchor through it.
	rt.Anchors = orgAnchorStore(ctx, runId, logger)
	// The host's own recorder: an audit event it writes has its origin
	// established by the host (ADR-0327 §SD6), and its seals anchor.
	// It flushes on an interval too: the bus requests it records are rows
	// nothing asks to land.
	trailExec := exec
	trailOpts := []trail.RecorderOption{trail.WithOriginBy(evidence.OriginByHost), trail.WithAnchors(rt.Anchors),
		trail.WithFlushInterval(trailFlushInterval),
		// Every row of the facts table carries an id minted from its
		// stream (ADR-0405): the trail mints from the facts store's.
		trail.WithRowIds(chstore.RowIdsOf(rt.Facts))}
	if rt.RunInfo != nil && rt.RunInfo.Hostname != "" {
		trailOpts = append(trailOpts, trail.WithCell(rt.RunInfo.Hostname))
	}
	switch {
	case trailExec == nil && unopened != nil:
		// The server answered and the store did not open within the
		// bound (ADR-0408 §SD1): the trail is built over the server held,
		// keeps its rows, and is released by the retry Boot starts once
		// the host is up.
		trailExec = unopened
		cause := openErr.Error()
		trailOpts = append(trailOpts, trail.WithHeld(heldReason(time.Now(), cause, 0, nil, time.Time{})))
		rt.storeRetry = &storeRetry{exec: unopened, cause: cause, log: logger,
			first: storeRetryFirst, ceiling: storeRetryCeiling, bound: persistOpenTimeout}
	case !rt.IsChStore && rt.opts.Facts == nil:
		// The facts store did not reach the server at boot, and nothing
		// built on it moves later (ADR-0408 §SD8).
		trailOpts = append(trailOpts, trail.WithNoBackendReason(noServerAtBoot))
	}
	rt.Trail = trail.NewRecorder(trailExec, runId, logger, trailOpts...)
	rt.onClose(rt.Trail.Close)
	if rt.storeRetry != nil {
		rt.storeRetry.trail = rt.Trail
	}
	// The settings the trail starts under, as its first row: the baseline
	// its later rows are read against (ADR-0296, the Update of 2026-10-31).
	recordTrailConfig(ctx, rt.Trail, trailSettingsOf(rt.Anchors, rt.RunInfo), logger)
	// Every audited bus request becomes an audit event on the trail
	// (ADR-0296's Update of 2026-10-30), recorded asynchronously so a
	// Request never waits on the recorder's lock. The sink closes before the
	// trail — cleanups run in reverse — so what it drains still lands.
	auditSink := audit.NewAsyncSink(trail.AsAuditSink(rt.Trail), 0)
	rt.auditSink = auditSink
	rt.onClose(auditSink.Close)
	sinks := make(audit.MultiSink, 0, 1+len(rt.opts.ExtraAuditSinks))
	sinks = append(sinks, auditSink)
	sinks = append(sinks, rt.opts.ExtraAuditSinks...)
	rt.Bus.SetAuditSink(sinks)
	switch {
	case !trail.RequiredEnv.Get() || rt.Trail.Durable():
	case rt.Trail.Held():
		logger.Warn().Msg("trail: BOXER_TRAIL_REQUIRED is set and the host's store has not opened; model calls and egress fetches are refused until the background retry opens it, with no restart")
	default:
		logger.Warn().Str("why", rt.Trail.NotDurable()).Msg("trail: BOXER_TRAIL_REQUIRED is set and this host has no durable backend; model calls and egress fetches will be refused")
	}
	// runtime.audit.{app}: an app's audit events, their origin the
	// envelope's sender (ADR-0327 §SD8).
	if auditSvc, aerr := trail.NewAuditService(rt.Bus, logger, rt.Trail); aerr != nil {
		logger.Warn().Err(aerr).Msg("trail: audit service start failed; runtime.audit.* will be unbound")
	} else {
		rt.onClose(auditSvc.Close)
	}
	rt.bootAgentRun(ctx)
	// After the journal's tables are provisioned, so the views over them
	// find them (ADR-0308, update of 2026-10-13).
	if rt.IsChStore && rt.opts.Services.SQLSurface {
		installSQLSurface(factsCfg, logger)
	}
	if svc.AppState {
		// Only the durable backend can clear what another run could see;
		// the in-memory fallbacks leave the service refusing with the
		// reason. Assigned only when it is one: a typed nil in the
		// interface would read as a store.
		var store appstate.StoreI
		if sb, ok := backend.(*persist.StoreBackend); ok {
			store = sb
		}
		asSvc, aErr := appstate.NewService(rt.Bus, logger, store)
		if aErr != nil {
			logger.Warn().Err(aErr).Msg("appstate: service start failed; runtime.appstate.* will be unbound")
		} else {
			rt.AppState = asSvc
			rt.onClose(asSvc.Close)
		}
	}
	// The cell (ADR-0307 §SD1, ADR-0312 §SD1): one declaration — the
	// caller's, or the registry's — with every registered egress
	// destination, before any sink is served; the services and the apps
	// read it and never the environment again.
	var decl cell.Declaration
	if rt.opts.Cell != nil {
		decl = *rt.opts.Cell
		decl.Egress = slices.Clone(decl.Egress)
		decl.Streams = slices.Clone(decl.Streams)
	} else {
		decl = cell.FromEnvLogged(llm.ParseTrustedHosts(llm.TrustedHosts.Get()), logger)
	}
	for _, d := range httpegress.DeclaredDestinations() {
		decl.Egress = append(decl.Egress, cell.EgressDestination{Name: d.Name, Local: d.Local})
	}
	for _, e := range streamegress.DeclaredEndpoints() {
		decl.Streams = append(decl.Streams, cell.StreamEndpoint{Name: e.Protocol + "." + e.Name, Local: e.Local})
	}
	decl.ModelHost, decl.ModelLocal = llm.EndpointHost(llm.Endpoint.Get()), false
	if ep := llm.TranscribeEndpoint.Get(); ep != "" {
		decl.TranscribeHost = llm.EndpointHost(ep)
	}
	rt.Cell = &decl
	if svc.LLM {
		// Durable where the trail is (ADR-0254 §SD4); the in-memory fallback
		// keeps the service's own record.
		llmCfg := llm.ConfigFromEnv()
		llmCfg.Trail = rt.Trail
		llmCfg.Cell = rt.Cell
		if rt.AgentRuns != nil {
			// The route verifies an approved exit against the journal
			// (ADR-0312 §SD3); without the store every approval is refused.
			llmCfg.Approvals = llm.StoreApprovals(rt.AgentRuns)
			// A call names the entry written before it (ADR-0357); without
			// the store every completion is refused.
			llmCfg.Journal = llm.StoreJournal(rt.AgentRuns)
		}
		llmCfg = withModerator(llmCfg)
		if path := llm.ScriptEnv.Get(); path != "" {
			// A scripted model, for scenes (ADR-0269 M6): on a host a scene
			// launched only, where no person reads its answers as a model's.
			if testLaneOnly(true, sceneLaunched()) {
				scripted, sErr := llm.LoadScript(path)
				if sErr != nil {
					logger.Warn().Err(sErr).Msg("llm: BOXER_LLM_SCRIPT does not load; no scripted model")
				} else {
					llmCfg.Client, llmCfg.Endpoint, llmCfg.Model = scripted, llm.ScriptedEndpoint, "scripted"
				}
			} else {
				logger.Warn().Msg("llm: BOXER_LLM_SCRIPT is honoured only on a host a scene launched; refused here")
			}
		}
		if path := llm.TranscribeScriptEnv.Get(); path != "" {
			// A scripted transcriber, for scenes (ADR-0383 §SD8): on a host
			// a scene launched only, as the scripted model.
			if testLaneOnly(true, sceneLaunched()) {
				scripted, sErr := llm.LoadTranscribeScript(path)
				if sErr != nil {
					logger.Warn().Err(sErr).Msg("llm: BOXER_LLM_TRANSCRIBE_SCRIPT does not load; no scripted transcriber")
				} else {
					llmCfg.Transcribe.Client, llmCfg.Transcribe.Endpoint = scripted, llm.ScriptedTranscribeEndpoint
					llmCfg.Transcribe.Model, llmCfg.Transcribe.DiarizeModel = "scripted", "scripted"
				}
			} else {
				logger.Warn().Msg("llm: BOXER_LLM_TRANSCRIBE_SCRIPT is honoured only on a host a scene launched; refused here")
			}
		}
		llmSvc, lErr := llm.NewService(rt.ctx, rt.Bus, logger, llmCfg)
		if lErr != nil {
			logger.Warn().Err(lErr).Msg("llm: service start failed; runtime.llm.* will be unbound")
		} else {
			rt.LLM = llmSvc
			rt.onClose(llmSvc.Close)
			d := llmSvc.Describe()
			logger.Info().Bool("configured", d.Configured).Str("model", d.Model).Str("endpointHost", d.EndpointHost).
				Bool("local", d.Local).Bool("durable", llmSvc.Durable()).Msg("llm: service listening on runtime.llm.*")
			if tr := d.Transcription; tr.Configured {
				logger.Info().Str("model", tr.Model).Str("diarizeModel", tr.DiarizeModel).Str("endpointHost", tr.EndpointHost).
					Bool("local", tr.Local).Msg("llm: transcription route offered on runtime.llm.transcribe")
			}
		}
	}
	if svc.HTTP {
		httpSvc, hErr := httpegress.NewService(rt.Bus, logger, httpegress.Config{Trail: rt.Trail, Cell: rt.Cell})
		if hErr != nil {
			logger.Warn().Err(hErr).Msg("httpegress: service start failed; runtime.net.http.fetch.* will be unbound")
		} else {
			rt.HTTP = httpSvc
			rt.onClose(httpSvc.Close)
			for _, d := range httpSvc.Destinations() {
				ev := logger.Info()
				if d.Error != "" {
					ev = logger.Warn()
				}
				ev.Str("destination", d.Name).Strs("prefixes", d.Prefixes).Bool("local", d.Local).Str("error", d.Error).Msg("httpegress: destination")
			}
		}
	}
	if svc.Streams {
		streamSvc, sErr := streamegress.NewService(rt.ctx, rt.Bus, logger, streamegress.Config{})
		if sErr != nil {
			logger.Warn().Err(sErr).Msg("streamegress: service start failed; runtime.net.stream.open.* will be unbound")
		} else {
			rt.Streams = streamSvc
			rt.onClose(streamSvc.Close)
			for _, e := range streamSvc.Endpoints() {
				ev := logger.Info()
				if e.Error != "" {
					ev = logger.Warn()
				}
				ev.Str("protocol", e.Protocol).Str("endpoint", e.Name).Str("address", e.Address).Bool("local", e.Local).Str("error", e.Error).Msg("streamegress: endpoint")
			}
		}
	}
	if svc.Watchbill {
		rt.bootWatchbill(ctx)
	}
	if svc.ChLocal {
		chlocalSvc, chErr := chlocalbroker.NewService(rt.Bus, chlocalpool.Config{}, logger)
		if chErr != nil {
			logger.Warn().Err(chErr).Msg("chlocalbroker: service start failed; ch.local.* will be unbound")
		} else {
			rt.ChLocal = chlocalSvc
			rt.OnClose(func(ctx context.Context) {
				stopCtx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
				defer cancel()
				_ = chlocalSvc.Stop(stopCtx)
			})
		}
	}
	rt.Introspect = introspect.NewRegistry()
	rt.Problems = problems.NewRegistry()
	rt.registerTrailViewer(rt.PersistExec)
	if svc.AdhocData {
		adhocSvc, adhocErr := adhocdata.NewService(adhocdata.Config{
			Bus:      rt.Bus,
			Registry: rt.Introspect,
			Log:      logger,
			Trail:    rt.Trail,
			Cell:     rt.Cell,
		})
		if adhocErr != nil {
			logger.Warn().Err(adhocErr).Msg("adhocdata: service start failed; runtime.adhoc.* will be unbound")
		} else {
			rt.Adhoc = adhocSvc
			rt.OnClose(func(ctx context.Context) {
				stopCtx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
				defer cancel()
				_ = adhocSvc.Close(stopCtx)
			})
		}
	}
	if svc.SessionData {
		cfg := sessiondata.Config{Bus: rt.Bus, Registry: rt.Introspect, Log: logger, Trail: rt.Trail}
		if rt.Adhoc != nil {
			cfg.Adhoc = rt.Adhoc
		}
		sdSvc, sdErr := sessiondata.NewService(cfg)
		if sdErr != nil {
			logger.Warn().Err(sdErr).Msg("sessiondata: service start failed; runtime.sessiondata.* will be unbound")
		} else {
			rt.SessionData = sdSvc
			rt.OnClose(func(ctx context.Context) {
				stopCtx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
				defer cancel()
				_ = sdSvc.Close(stopCtx)
			})
		}
	}
	if svc.LadingPublish {
		reg := rt.opts.Registry
		if reg == nil {
			reg = app.DefaultRegistry
		}
		ladingSvc, ladingErr := ladingpublish.NewService(ladingpublish.Config{
			Bus:      rt.Bus,
			Registry: reg,
			Connect:  connectLading,
			Limits:   ladingpublish.LimitsFromEnv(),
			Cell:     rt.Cell,
			Trail:    rt.Trail,
			Log:      logger,
		})
		if ladingErr != nil {
			logger.Warn().Err(ladingErr).Msg("ladingpublish: service start failed; runtime.lading.publish.* will be unbound")
		} else {
			rt.Lading = ladingSvc
			rt.onClose(ladingSvc.Close)
		}
	}
	if svc.Clipboard {
		// The clipboard policy is the cell's (ADR-0317 §SD4): the channel's
		// clearance is the free tier, the approval mapping says what may go
		// above it, and an organisation-managed host enforces where an
		// administered one records.
		clipSvc, clipErr := clipboardbroker.NewServiceWithPolicy(rt.Bus, logger, clipboardbroker.PolicyOf(*rt.Cell), clipboardbroker.WithCopyAudit(copyAuditOf(rt.Trail)))
		if clipErr != nil {
			logger.Warn().Err(clipErr).Msg("clipboardbroker: service start failed; clipboard.* will be unbound")
		} else {
			rt.Clipboard = clipSvc
			rt.onClose(clipSvc.Close)
		}
	}
	if svc.AudioOut {
		dev := rt.opts.AudioDevice
		switch {
		case dev != nil:
		case imzero2env.HeadlessListen.Get() != "":
			lane, closeLane := hostaudio.NewLaneDevice(lanesink.Traced(lanesink.Options{}, logger), func(err error) {
				logger.Warn().Err(err).Msg("audioout: audio lane message refused")
			})
			rt.onClose(closeLane)
			dev = &laneOrPulse{lane: lane}
		default:
			dev = audioout.PulseDevice{}
		}
		audioSvc, audioErr := audioout.NewService(rt.Bus, logger, dev)
		if audioErr != nil {
			logger.Warn().Err(audioErr).Msg("audioout: service start failed; runtime.audio.out.open will be unbound")
		} else {
			rt.AudioOut = audioSvc
			rt.onClose(audioSvc.Close)
		}
	}
	if svc.Coverage {
		if covInterval, covEnabled := coveragebus.IntervalFromEnv(); covEnabled {
			covPub := rt.Bus.NewClient(coveragebus.ServiceAppId, []app.SubjectFilter{
				{Pattern: coveragebus.SubjectWildcard, Direction: app.CapDirectionPub},
			})
			// The trail writer is built first so its sink rides the
			// producer's ticks from the first one (ADR-0343 §SD4), and
			// attached once the sampler has decoded the build.
			var covTrail *covtrail.Service
			var sinks []func(upd *covsnap.Update)
			if covtrail.Enabled.Get() {
				covTrail = covtrail.New(ctx, covtrail.Options{Trail: rt.Trail, Run: rt.RunInfo, Log: logger})
				sinks = append(sinks, covTrail.OnUpdate)
			}
			if s, stop, cerr := covscrape.StartCoverageSampler(context.Background(), covPub, covscrape.DefaultHostToken(), covInterval, logger, sinks...); cerr != nil {
				logger.Info().Err(cerr).Msg("hostboot: coverage sampling unavailable; coverage tables will be empty")
			} else {
				rt.Coverage = s
				// Cleanups run in reverse: the producer stops first and
				// takes its last sample (ADR-0344 §SD5), the trail writer
				// finishes its build rows, and the recorder, registered
				// earlier, closes after.
				rt.onClose(func() {
					if serr := stop(); serr != nil {
						logger.Debug().Err(serr).Msg("hostboot: coverage sampler stop")
					}
					if covTrail != nil {
						covTrail.Wait()
					}
				})
				if covTrail != nil {
					if aerr := covTrail.Attach(ctx, s); aerr != nil {
						logger.Warn().Err(aerr).Msg("hostboot: coverage trail unavailable")
					} else {
						rt.CoverageTrail = covTrail
					}
				}
			}
		} else if covtrail.Enabled.Get() {
			logger.Info().Msg("hostboot: IMZERO2_COVERAGE_TRAIL is set but coverage sampling is off; nothing is written")
		}
	}
}

// bootWindowHost builds the window host over the registry, wires bus, audit,
// the metrics plane and the open service before any window opens (SetBus
// after Open has no retroactive effect), seeds the requested windows, and
// composes the decorated per-frame renderer.
func (rt *Runtime) bootWindowHost() (err error) {
	logger := rt.opts.Log
	reg := rt.opts.Registry
	if reg == nil {
		reg = app.DefaultRegistry
	}
	host := windowhost.NewInst(rt.ctx, reg, logger)
	host.SetBus(rt.Bus)
	if l, ok := windowhost.ParseLayout(imzero2env.DesktopLayout.Get()); ok && l.Tiled() {
		// The desktop's layout at launch (ADR-0346 §SD7); the Window menu
		// switches it afterwards.
		_ = host.SetLayout(l)
	}
	for k, v := range rt.opts.MountValues {
		host.SetMountValue(k, v)
	}
	if rt.Cell != nil {
		// The apps label by the host's declaration (cell.OfMount).
		host.SetMountValue(cell.MountKey{}, rt.Cell)
	}
	// Every app's problem board is listed (problems.Attach).
	host.SetMountValue(problems.MountKey{}, rt.Problems)
	// A window may show what a task suggests to it (suggestions.Attach); the
	// dispatcher, which holds it, starts later.
	host.SetMountValue(suggestions.MountKey{}, &rt.suggested)
	// Workstatelets (ADR-0369): the host opens a minted document's
	// windows, and where the persist service runs a capture of the desktop
	// is stored and minted. Before the seeds below, so a workstatelet named
	// by --launch opens.
	host.SetWorkstatelets(rt.workstatelets())
	if rt.Persist != nil {
		rt.bootWorkstateletStore(host, reg, logger)
	}
	// The shutdown drain (ADR-0322) is cut from the grace: the
	// signal handler forces the exit one grace after it reaps, and the
	// drain must end well before that.
	grace := rt.opts.ShutdownGrace
	if grace <= 0 {
		grace = DefaultShutdownGrace
	}
	host.SetDrainDeadlines(0, grace/2)
	// The services (ADR-0352 §SD2) start before the first window
	// opens, with instance keys from the window host's allocator so no
	// window and service share one.
	if err = rt.bootServiceHost(rt.ctx, reg, host.AllocateInstanceKey); err != nil {
		return
	}
	// A window claims the services its manifest names while it is open
	// (ADR-0414 §SD3).
	host.SetServiceClaims(rt.Services)
	// The launcher (ADR-0214 §SD1/§SD3). Registered at init like every other
	// app; what it cannot know until now is the host it opens through, so the
	// two halves meet here. *Inst satisfies launcher.HostI structurally —
	// neither package imports the other's types.
	lchr := launcher.Default
	lchr.SetHost(host)
	// The app center's Running tab closes windows through the host itself,
	// not over the bus (ADR-0348 §SD4).
	appcenter.SetHost(host)
	// Its services panel starts and stops services through the service
	// host, by the same door (ADR-0414 §SD7).
	if rt.Services != nil {
		appcenter.SetServices(rt.Services)
	}
	lchr.SetHelpApp(helphost.ManifestId)
	// The detail pane's Help opens the Help center on the app's book, through
	// the queue F1 uses (helphost.PushRef).
	lchr.SetHelpRef(helphost.PushRef)
	// The detail pane's Inspect (ADR-0260 §SD1): the app center, opened on
	// the app the pane shows. Wired only where the registry holds it, so a
	// host built over a narrower registry shows no dead action.
	// Nor where the launch limit (ADR-0272) refuses the app center.
	// The Window menu's Running windows opens it on no app, which is its
	// Running tab (ADR-0348 §SD1).
	if _, ok := reg.LookupManifest(appcenter.AppId); ok && reg.Launchable(appcenter.AppId) {
		openWith := func(launch appcenterlaunch.AppCenterLaunch) (err error) {
			launch.At = time.Now().UTC()
			cfg, err := buscodec.Encode(launch)
			if err != nil {
				return
			}
			_, err = host.OpenWithConfig(appcenter.AppId, appcenterlaunch.Kind, cfg)
			return
		}
		lchr.SetInspect(func(target app.AppIdT) error { return openWith(appcenterlaunch.AppCenterLaunch{AppId: string(target)}) })
		rt.showRunning = func() error { return openWith(appcenterlaunch.AppCenterLaunch{}) }
		// The tab's filter is a regex battery; a window's title is text.
		rt.openRunning = func(title string) error {
			return openWith(appcenterlaunch.AppCenterLaunch{Filter: regexp.QuoteMeta(title)})
		}
	}
	// Ranking, when the facts store can answer for it (ADR-0214 §SD7). A
	// no-op against the in-memory fallback, which is the correct behaviour
	// rather than a degraded one: a run with no server has no trail to rank
	// by, so the launcher orders by authored metadata as it did before.
	if rt.Facts != nil {
		// A bounded read on the boot path: the launcher's ordering is not
		// worth delaying the first frame for, and a server that cannot answer
		// in two seconds is one the rest of the boot is already tolerating.
		histCtx, histCancel := context.WithTimeout(context.Background(), 2*time.Second)
		lchr.BindHistory(histCtx, rt.Facts)
		histCancel()
	}
	rt.bootLauncherSettings(lchr, reg)
	host.SetLauncher(lchr)
	if rt.opts.Services.Sysmetrics {
		rt.bootSysmetrics()
	}
	if rt.RunInfo != nil {
		host.SetAudit(rt.RunInfo.RunId, rt.Facts)
	}
	if rt.State != nil {
		host.SetState(rt.State)
	}
	// App-launch requests (ADR-0135): apps holding the cap open other apps
	// with typed launch configs.
	if openSvc, osErr := windowhost.NewOpenService(rt.Bus, host, logger); osErr != nil {
		logger.Warn().Err(osErr).Msg("hostboot: windowhost open service unavailable; runtime.windowhost.open requests will time out")
	} else {
		rt.onClose(openSvc.Close)
	}
	// Links (ADR-0409): the host follows and describes every
	// boxer: link a surface renders, and keeps the records handles name.
	// A scene fixes the handle key, so its trace sees the same handle on
	// every run (§SD7).
	linkCfg := linkhost.Config{Bus: rt.Bus, Host: host, Registry: reg, Log: logger,
		Recorder: linkhost.TrailRecorder{Rec: rt.Trail, Log: logger}}
	if sceneLaunched() {
		linkCfg.Key = sceneLinkKey
	}
	if links, lErr := linkhost.New(linkCfg); lErr != nil {
		logger.Warn().Err(lErr).Msg("hostboot: link service unavailable; boxer: links will not open")
	} else {
		rt.Links = links
		rt.onClose(links.Close)
	}
	for _, a := range rt.opts.LaunchApps {
		id := a.Manifest().Id
		if _, openErr := host.Open(id); openErr != nil {
			logger.Warn().Err(openErr).Str("id", string(id)).Msg("windowhost seed: open failed, skipping")
			continue
		}
		logger.Info().Str("id", string(id)).Msg("windowhost seed: opened window")
	}
	for _, s := range rt.opts.SeedWindows {
		if _, openErr := host.OpenWithConfig(s.AppId, s.Kind, s.Config); openErr != nil {
			err = eb.Build().Str("id", string(s.AppId)).Str("kind", s.Kind).Errorf("hostboot: seed window: %w", openErr)
			return
		}
		logger.Info().Str("id", string(s.AppId)).Str("kind", s.Kind).Msg("windowhost seed: opened configured window")
	}
	if rt.CoverageTrail != nil {
		// Every window's engine gets its apply bracket (ADR-0343 §SD5).
		host.SetOpsBracket(rt.CoverageTrail.Bracket)
	}
	rt.Host = host
	if rec := rt.Trail; rec != nil && windowhost.UseEnv.Get() {
		// What the person did with each window, as it leaves (ADR-0444).
		host.SetUseAudit(func(u windowhost.WindowUse) { recordWindowUse(rec, u, logger) })
	}
	// The model service orders its queue by window state (ADR-0300 §SD6).
	if rt.LLM != nil {
		rt.LLM.SetWindows(llmWindowClass{host: host})
	}

	// Distinct id stacks for the body (reset at the top of each Frame), the
	// Apps menu (rendered in the top bar before the body's reset) and the
	// picker overlay, so none of them derives stale ids from another.
	bodyIds := c.NewWidgetIdStack()
	menuIds := c.NewWidgetIdStack()
	// The file dialogs are the host's own UI, raised by the window host (the
	// SVG-save picker) and by the fs Powerbox bridge. One column-width
	// resolver serves both (ADR-0151; ADR-0200's 2026-09-19 update), so a
	// column dragged in one is the width of the next, and it is flushed from
	// the frame below whether or not a dialog is open.
	var dialogWidths *colwidth.Resolver
	if rt.State != nil {
		var werr error
		dialogWidths, werr = filepicker.NewColumnWidths(rt.ctx, rt.State)
		if werr != nil {
			logger.Warn().Err(werr).Bool("usable", dialogWidths != nil).Msg("hostboot: file dialog column widths: stored widths unavailable")
		}
		host.SetDialogColumnWidths(dialogWidths)
	}
	// The dialogs' filter searches are background tasks (ADR-0038) of the
	// dialog's own identity, so the task monitor lists and cancels them.
	var dialogTasks task.TaskApiI
	if rt.Bus != nil {
		var runId string
		if rt.RunInfo != nil {
			runId = rt.RunInfo.RunId
		}
		dialogBus := rt.Bus.NewClient(filepicker.AppId, task.ProducerCaps())
		rt.onClose(func() { _ = dialogBus.Close() })
		dialogTasks = task.NewBusApi(task.ApiConfig{
			Bus:   dialogBus,
			AppId: filepicker.AppId,
			RunId: runId,
		})
		host.SetDialogTasks(dialogTasks)
	}
	var bridgeIds *c.WidgetIdStack
	var fsBridge *pickerbridge.Bridge
	if rt.Fs != nil {
		pickerCfg := pickerbridge.Config{ColumnWidths: dialogWidths, Tasks: dialogTasks}
		if imzero2env.HeadlessListen.Get() != "" {
			// A served host's viewer is remote: root the picker at a data
			// directory, never at "/" (ADR-0026 fs Powerbox).
			root, rootErr := fsbroker.ServedRoot()
			if rootErr != nil {
				// An empty temporary directory, or no picker at all: still
				// never "/".
				tmpRoot, mkErr := os.MkdirTemp("", "boxer-picker-")
				if mkErr != nil {
					logger.Warn().Err(mkErr).Msg("hostboot: no served picker root and temporary directory creation failed; picker disabled")
				} else {
					root = tmpRoot
					rt.onClose(func() { _ = os.RemoveAll(tmpRoot) })
					logger.Warn().Err(rootErr).Str("root", root).Msg("hostboot: no served picker root; the picker is rooted at an empty temporary directory")
				}
			}
			pickerCfg.FsRoot = root
		}
		if pickerCfg.FsRoot != "" || imzero2env.HeadlessListen.Get() == "" {
			fsBridge = pickerbridge.NewBridge(rt.Fs, logger, pickerCfg)
			bridgeIds = c.NewWidgetIdStack()
		}
	}
	clip := rt.Clipboard
	inner := func() (err error) {
		bodyIds.Reset()
		err = host.Frame(bodyIds)
		fileDialog := false
		if fsBridge != nil {
			bridgeIds.Reset()
			fsBridge.Render(bridgeIds)
			fileDialog = fsBridge.CurrentRequestId() != ""
		}
		// Marks last, over every window and dialog, and hidden while
		// one of the host's dialogs asks the person to decide (ADR-0297).
		host.FrameOverlay(fileDialog)
		if dialogWidths != nil {
			// A failed write stays dirty and is retried next frame.
			if _, ferr := dialogWidths.Flush(time.Now()); ferr != nil {
				logger.Warn().Err(ferr).Msg("hostboot: storing file dialog column widths failed; will retry")
			}
		}
		// Copies the broker accumulated off the bus this frame become one
		// CopyTextToClipboard op each; the op rides the frame-scoped egui
		// Context, so no panel or id stack is needed.
		if clip != nil {
			for _, text := range clip.DrainPending() {
				c.CopyTextToClipboard(text)
			}
		}
		return
	}
	rt.Renderers = append(rt.Renderers, hostchrome.DecorateRenderer(inner, rt.chrome(func() {
		menuIds.Reset()
		host.RenderAppsMenu(menuIds)
		if rt.Attention != nil {
			// F8: next by weight in the person's queue (ADR-0324). The
			// one poller of the consumed press, as F1 and F2 have theirs.
			if c.CurrentApplicationState.StateManager.GetF8KeyPressed() {
				rt.Attention.Jump()
			}
			rt.Attention.RenderControl(menuIds)
		}
	}, host)))
	logger.Info().Int("initialWindows", len(rt.opts.LaunchApps)+len(rt.opts.SeedWindows)).Msg("window host: started")
	return
}

// bootSysmetrics puts the system-metrics plane (ADR-0090) on the host bus:
// bridged from NATS when IMZERO2_SYSMETRICS_NATS_URL is set (an external
// sysmetricsd reads /proc in its own sandbox), otherwise a co-located
// scraper that samples only while a subscription wants its bundles.
// Process-lifetime; failures leave the metric panels empty.
func (rt *Runtime) bootSysmetrics() {
	logger := rt.opts.Log
	metricPub := rt.Bus.NewClient(sysmetricsbus.ServiceAppId, []app.SubjectFilter{
		{Pattern: sysmetricsbus.SubjectWildcard, Direction: app.CapDirectionPub},
	})
	if natsURL := sysmetricsbus.NatsURL.Get(); natsURL != "" {
		natsClient, nerr := natsbus.Connect(natsbus.Options{URL: natsURL, AppId: sysmetricsbus.ServiceAppId})
		if nerr != nil {
			logger.Warn().Err(nerr).Str("url", env.RedactURL(natsURL)).Msg("hostboot: sysmetrics NATS bridge connect failed; metric panels will be empty")
			_ = metricPub.Close()
			return
		}
		stopBridge, berr := sysmetricsbus.Bridge(natsClient, metricPub, sysmetricsbus.BundleSubjectWildcard())
		if berr != nil {
			logger.Warn().Err(berr).Msg("hostboot: sysmetrics NATS bridge subscribe failed")
			_ = natsClient.Close()
			_ = metricPub.Close()
			return
		}
		rt.onClose(func() {
			stopBridge()
			_ = natsClient.Close()
			_ = metricPub.Close()
		})
		logger.Info().Str("url", env.RedactURL(natsURL)).Msg("hostboot: bridging system metrics from NATS onto the host bus")
		return
	}
	subject := sysmetricsbus.BundleSubject(sysmetricsbus.DefaultHostToken())
	demand := func() bool { return rt.Bus.HasSubscriber(subject) }
	stopScraper, serr := sysmscrape.StartScraperWithDemand(context.Background(), metricPub, sysmetricsbus.DefaultHostToken(), sysmetricsInterval, demand, logger)
	if serr != nil {
		logger.Warn().Err(serr).Msg("hostboot: sysmetrics scraper unavailable; metric panels will be empty")
		_ = metricPub.Close()
		return
	}
	rt.onClose(func() {
		_ = stopScraper()
		_ = metricPub.Close()
	})
}

// observesTopology reports whether the deployment declares a topology for
// this host to observe: the process carries a component mark, or a metric
// plane is bridged from NATS. A run from a shell has neither.
func observesTopology() bool {
	return topo.Self() != "" || sysmetricsbus.NatsURL.Get() != ""
}

// bootAttention starts the person's attention queue, notices, pause audit,
// question bus service, and attention chrome independently of Services.Agent
// so hosts running without the agent service retain job notices, slow-window
// notices, pause auditing, and app questions.
func (rt *Runtime) bootAttention() (att *attention.Service) {
	if rt.Bus == nil {
		return nil
	}
	logger := rt.opts.Log
	// The person's decisions wait in a queue in host chrome, not in modals
	// (ADR-0324).
	att = attention.NewService()
	rt.AttentionQueue = att.Queue
	// A deployment that leaves this host's restart to the person lists it
	// as pending; the person is asked through the queue, and the host ends
	// its process on their word.
	if stopAsking := attention.StartRestartAsk(rt.ctx, att, attention.EndProcess, logger); stopAsking != nil {
		rt.onClose(stopAsking)
	}
	// The person's table of levels is kept with the host's state (ADR-0323
	// §SD4); loaded before the trail is attached, since loading is not the
	// person's change.
	if rt.persistStore != nil {
		if perr := attention.AttachPersonStore(rt.ctx, att.Levels, personStore{backend: rt.persistStore}, logger); perr != nil {
			logger.Warn().Err(perr).Msg("attention: the person's table of levels is not kept; the defaults stand and changes last until the host stops")
		}
	}
	// The person's acknowledgements, shelves and waiting-scale changes are
	// on the trail (ADR-0323 §SD5, ADR-0324 §SD4).
	attention.AttachTrail(att, rt.Trail, logger)
	// The watchbill worker reports a job's terminal state itself (ADR-0323
	// §SD7); the worker started before this service existed.
	if rt.Watchbill != nil {
		rt.Watchbill.SetNotices(jobNotices{n: att.Notices})
	}
	if rt.WatchbillLane != nil {
		rt.WatchbillLane.SetNotices(jobNotices{n: att.Notices})
	}
	// The window host reports a window whose Frame stays slow (ADR-0351
	// §SD6).
	if rt.Host != nil {
		rt.Host.SetSlowWindows(windowNotices{n: att.Notices})
		// A pause or resume is the person's, on the trail (ADR-0354 §SD5);
		// the window host writes the lifecycle row itself.
		if rt.Trail != nil {
			rec := rt.Trail
			rt.Host.SetPauseAudit(func(ev windowhost.PauseEvent) { recordPause(rec, ev, logger) })
		}
	}
	if qs, qerr := attention.NewBusService(rt.Bus, att, logger); qerr != nil {
		logger.Warn().Err(qerr).Msg("attention: question service start failed; apps' questions stay in their windows")
	} else {
		rt.onClose(qs.Close)
	}
	if rt.Host != nil {
		reg := rt.opts.Registry
		if reg == nil {
			reg = app.DefaultRegistry
		}
		host := rt.Host
		rt.Attention = attentionchrome.New(att, attentionchrome.Options{
			Display: func(id app.AppIdT) string {
				if m, ok := reg.LookupManifest(id); ok {
					return m.Display
				}
				return string(id)
			},
			Raise:     func(instance uint64) { _ = host.OpsRaise(instance) },
			Active:    host.ActiveWindow,
			LastInput: host.LastInputWindow,
			// A job's highlight points at the watchbill window (ADR-0323
			// §SD7).
			OpenJobs: func() {
				id := rt.opts.WatchbillAppId
				if id == "" {
					id, _ = host.ResolveLaunchKind("watchbillLaunch")
				}
				if id != "" {
					_, _, _ = host.OpenOrRaise(id)
				}
			},
			// A slow window's, at the Running tab filtered to it (ADR-0351
			// §SD6).
			OpenRunning: openRunningOrNil(rt.openRunning),
			// and Pause, beside it (ADR-0354 §SD4).
			Pause:    func(window uint64) { host.Pause(windowhost.WindowKeyT(window), windowhost.PauseFromSlowNotice) },
			OpenHelp: openAttentionHelpOrNil(reg, host),
		})
		rt.Host.SetCardsChrome(rt.Attention)
		if p := att.Presence; p != nil {
			// The person's input ends an Away set for idle time (ADR-0328).
			rt.Host.SetInputListener(p.Input)
		}
	}
	return att
}

// bootAgent starts the app operations service (ADR-0269) once the window
// host exists, since calls are served by the instances it holds.
func (rt *Runtime) bootAgent(att *attention.Service) {
	if !rt.opts.Services.Agent {
		return
	}
	logger := rt.opts.Log
	// Durable where the trail is (ADR-0269 §SD9), as for llm_calls.
	scene := sceneLaunched()
	cfg := agent.Config{TestGrants: testLaneOnly(agent.TestGrantsEnv.Get(), scene),
		Policy: rt.opts.AgentPolicy,
		Trail:  rt.Trail, Coordinators: rt.coordinators, Deadline: agent.DeadlineEnv.Get(),
		RequestTimeout: agent.RequestTimeoutEnv.Get(),
		Pace:           agent.PaceEnv.Get(), CallsMin: int(agent.CallsMinEnv.Get()), CallsMax: int(agent.CallsMaxEnv.Get()),
		Attention: att}
	// A call a model asked for names its intent (ADR-0358 §SD7). The
	// dispatcher boots before the journal, so the store is read per call;
	// without it every such call is refused.
	cfg.Journal = runIntents{rt: rt}
	// The unattended mode (ADR-0298) exists only in a binary built for it;
	// elsewhere the variable is refused, loudly.
	cfg.Unattended = agent.Unattended && agent.UnattendedEnv.Get()
	if agent.UnattendedEnv.Get() && !agent.Unattended {
		logger.Warn().Msg("agent: BOXER_AGENT_UNATTENDED is honoured only by a binary built with the boxer_unattended tag; refused here")
	}
	if rt.LLM != nil {
		// Confined content reaches a coordinator's model only where every
		// configured chat lane is local or trusted (ADR-0254 §SD3, ADR-0269 §SD7, ADR-0410).
		llmSvc := rt.LLM
		cfg.ModelLocal = func() bool { return llmSvc.Describe().AllLocal() }
	}
	if agent.TestGrantsEnv.Get() && !cfg.TestGrants {
		logger.Warn().Msg("agent: BOXER_AGENT_TEST_GRANTS is honoured only on a host a scene launched; refused here")
	}
	if path := agent.ActionsFileEnv.Get(); path != "" {
		if testLaneOnly(true, scene) {
			f, fErr := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
			if fErr != nil {
				logger.Warn().Err(fErr).Str("path", path).Msg("agent: BOXER_AGENT_ACTIONS_FILE does not open; no action file")
			} else {
				cfg.ActionsLog = f
				rt.onClose(func() { _ = f.Close() })
			}
		} else {
			logger.Warn().Msg("agent: BOXER_AGENT_ACTIONS_FILE is honoured only on a host a scene launched; refused here")
		}
	}
	if rt.Host != nil {
		cfg.Host = rt.Host
		ops, oErr := windowhost.NewOpsService(rt.Bus, rt.Host, logger)
		if oErr != nil {
			logger.Warn().Err(oErr).Msg("windowhost: ops service start failed; operation calls will go unanswered")
		} else {
			rt.onClose(ops.Close)
		}
	}
	svc, err := agent.NewService(rt.ctx, rt.Bus, logger, cfg)
	if err != nil {
		logger.Warn().Err(err).Msg("agent: service start failed; runtime.agent.* will be unbound")
		return
	}
	rt.Agent = svc
	if rt.Services != nil {
		// The service host booted first: a task whose grant names
		// notify:<service> hears from it (ADR-0411 §SD2).
		svc.SetServices(rt.Services)
	}
	rt.onClose(svc.Close)
	if rt.Status != nil {
		rt.Status.Unattended = unattendedStatus(svc.Unattended())
	}
	if svc.Unattended() {
		logger.Warn().Msg("agent: unattended mode on — the host approves grants and accepts suggest-mode proposals in the person's place (ADR-0298)")
	}
	// Host services that reach outside check agent-caused work against the
	// task's grant (ADR-0269 §SD6).
	if rt.HTTP != nil {
		rt.HTTP.SetDelegation(svc)
	}
	if rt.Watchbill != nil {
		// An agent-caused enqueue names its task; the worker records it
		// only once the dispatcher confirms the call (ADR-0344 §SD2).
		rt.Watchbill.SetDelegation(svc)
	}
	if rt.Lading != nil {
		// An agent-caused tree publish carries the run's attested tier and
		// integrity level (ADR-0438 §SD4).
		rt.Lading.SetDelegation(svc)
	}
	if rt.LLM != nil {
		rt.LLM.SetDelegation(svc)
		// A moderator's questions to the person go through the dispatcher's
		// dialog (ADR-0300 §SD9).
		rt.LLM.SetAsker(llmAsker{svc: svc})
	}
	// The moderators may stop tasks and lower their ceilings (ADR-0300
	// §SD8): the apps the model service admits to its rules, one list.
	if rt.LLM != nil {
		svc.SetModerators(rt.LLM.Moderators())
	} else {
		svc.SetModerators(llm.ParseTrustedHosts(llm.Moderators.Get()))
	}
	// The dataset service records an agent-caused bundle operation under
	// the call context the dispatcher attests (ADR-0288 §SD5).
	if rt.Adhoc != nil {
		rt.Adhoc.SetDispatcher(svc)
	}
	// The session data service attests an agent's call, checks its grant
	// and ends a task's data session with the task (ADR-0406, proposed).
	if rt.SessionData != nil {
		rt.SessionData.SetDispatcher(svc)
	}
	// A task mints links through the dispatcher, and a click on one runs
	// under the task's grant, checked again (ADR-0409).
	if rt.Links != nil {
		svc.SetLinks(rt.Links)
		rt.Links.SetFollower(svc)
	}
	if rt.Host != nil {
		// The person's side: the badge in each window a task works in and
		// the dialog in which requests are decided (ADR-0269 §SD5).
		rt.Host.SetAgentChrome(svc.Chrome())
		rt.suggested.SetSource(svc)
		if rt.Attention != nil {
			rt.Attention.AddSource(svc, svc.Chrome())
		}
		rt.Host.SetOpsListener(svc.Listener())
	}
	logger.Info().Bool("testGrants", cfg.TestGrants).Bool("durable", svc.Durable()).Msg("agent: service listening on runtime.agent.*")
}

// personStore keeps the attention service's person table in the persist
// backend, under the service's own id.
type personStore struct{ backend persist.StorageBackendI }

var attentionRef = persist.StorageRef{Alias: attention.ServiceAppId.DerivedAlias(), AppId: attention.ServiceAppId}

func (inst personStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	return inst.backend.Get(ctx, attentionRef, key)
}

func (inst personStore) Set(ctx context.Context, key string, value []byte) error {
	return inst.backend.Set(ctx, attentionRef, key, value)
}

// unattendedStatus is the status bar's unattended segment: absent from a
// binary built without the mode, so that one never advertises it.
func unattendedStatus(on bool) (st runtimestatus.UnattendedE) {
	switch {
	case !agent.Unattended:
		return runtimestatus.UnattendedAbsent
	case on:
		return runtimestatus.UnattendedOn
	}
	return runtimestatus.UnattendedOff
}

// testLaneOnly decides whether a test-lane knob takes effect: only when
// asked for, and only on a host a scene launched. Every other host has a
// person behind it — the desktop, and a headless host served to a viewer
// (an appliance, a showcase): a grant there needs the person (ADR-0269
// §SD6), a script's answers would read as a model's, and the action record
// has its own home (§SD9). It gates BOXER_AGENT_TEST_GRANTS,
// BOXER_LLM_SCRIPT, BOXER_LLM_TRANSCRIBE_SCRIPT and BOXER_AGENT_ACTIONS_FILE.
func testLaneOnly(requested bool, scene bool) (on bool) {
	return requested && scene
}

// copyWindowLink is the Window menu's Copy link to this window: off the
// render goroutine, since the clipboard broker answers over the bus; nil
// without the link service.
func (rt *Runtime) copyWindowLink() func(key uint64) {
	links := rt.Links
	if links == nil {
		return nil
	}
	logger := rt.opts.Log
	return func(key uint64) {
		go func() {
			if err := links.CopyWindowLink(rt.ctx, key); err != nil {
				logger.Warn().Err(err).Uint64("window", key).Msg("Window menu: the window's link was not copied")
			}
		}()
	}
}

// sceneLinkKey is the handle key a scene's host mints under: fixed, so a
// scene's trace sees the same handle on every run (ADR-0409 §SD7). Only a
// host a scene launched uses it.
var sceneLinkKey = applink.Key{'s', 'c', 'e', 'n', 'e'}

// sceneLaunched says this host is one scene.Launch started: headless, and
// under a scene-* component mark. Being headless alone is not the test: a
// served appliance is headless too.
func sceneLaunched() (yes bool) {
	return imzero2env.HeadlessListen.Get() != "" && strings.HasPrefix(topo.Self(), sceneComponentPrefix)
}

// sceneOf is the scene that launched this host, "" when none did.
func sceneOf() (name string) {
	if !sceneLaunched() {
		return ""
	}
	return strings.TrimPrefix(topo.Self(), sceneComponentPrefix)
}

// bootIntrospect starts the introspection HTTP host when the service is on;
// the registry itself exists regardless so late registrations land.
func (rt *Runtime) bootIntrospect() {
	if !rt.opts.Services.Introspect {
		return
	}
	logger := rt.opts.Log
	deps := introspecthost.Deps{
		WindowHost:       rt.Host,
		Bus:              rt.Bus,
		ChlocalAvailable: rt.ChLocal != nil,
		ObserveTopology:  observesTopology(),
		QueryStarted:     func() { rt.KeelsonQuery = true },
		Registry:         rt.Introspect,
		Facts:            rt.Facts,
		PersistExec:      rt.PersistExec,
		Schemas:          rt.Schemas,
		Workstatelets:    rt.workstatelets(),
		Problems:         rt.Problems,
		Log:              logger,
	}
	if rt.AgentRuns != nil {
		deps.AgentRuns = rt.AgentRuns
	}
	if rt.Anchors != nil {
		deps.Anchors = rt.Anchors
	}
	if rt.Trail != nil {
		deps.Trail = rt.Trail
		if rt.RunInfo != nil {
			deps.Run = rt.RunInfo.RunId
		}
	}
	if rt.auditSink != nil {
		deps.AuditSinkDropped = rt.auditSink.Dropped
	}
	if rt.LLM != nil {
		// The declaration as the model service enforces it, its route's
		// locality filled in.
		deps.Cell = rt.LLM.Cell
	} else if rt.Cell != nil {
		c := *rt.Cell
		deps.Cell = func() cell.Declaration { return c }
	}
	if rt.State != nil {
		deps.State = rt.State
	}
	if rt.Coverage != nil {
		deps.Coverage = rt.Coverage
	}
	if rt.Tasks != nil {
		deps.Tasks = rt.Tasks
	}
	if rt.WatchbillStore != nil {
		deps.Watchbill = rt.WatchbillStore
	}
	if rt.Watchbill != nil {
		deps.WatchbillWorker = rt.Watchbill
	}
	if rt.WatchbillPresence != nil {
		deps.WatchbillPresence = rt.WatchbillPresence
	}
	if rt.WatchbillLiveness != nil {
		deps.WatchbillLiveness = rt.WatchbillLiveness
	}
	if rt.LLM != nil {
		deps.LLMCalls = rt.LLM
	}
	if rt.Moderator != nil {
		deps.Moderator = rt.Moderator
	}
	if rt.HTTP != nil {
		deps.HTTPCalls = rt.HTTP
	}
	if rt.Streams != nil {
		deps.Streams = rt.Streams
	}
	if rt.Agent != nil {
		deps.Agent = rt.Agent
	}
	if rt.AttentionQueue != nil {
		deps.Attention = rt.AttentionQueue
	}
	if rt.Clipboard != nil {
		deps.Clipboard = rt.Clipboard
	}
	stop, ierr := introspecthost.Start(rt.ctx, deps)
	if ierr != nil {
		logger.Warn().Err(ierr).Msg("introspect: table source unavailable")
		return
	}
	rt.OnClose(func(ctx context.Context) {
		stopCtx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
		defer cancel()
		_ = stop(stopCtx)
	})
}

// sceneComponentPrefix begins the component mark of a host a scene launched
// (scene.Launch sets it).
const sceneComponentPrefix = "scene-"

// workstatelets is the catalog this runtime mints into and opens from.
func (rt *Runtime) workstatelets() (cat *workstatelet.Catalog) {
	cat = rt.opts.Workstatelets
	if cat == nil {
		cat = workstatelet.DefaultCatalog
	}
	return
}

// bootLauncherSettings hands the launcher its own app store, where it keeps
// the filters the person set (ADR-0214 §Updates 2026-12-26). The host mints
// the client as it does for a window, under the launcher's id and the keys its
// manifest declares, because the empty-state pane draws the launcher with no
// window mounted. Without the persist service the filters last until the host
// stops.
func (rt *Runtime) bootLauncherSettings(lchr *launcher.Inst, reg *app.Registry) {
	m, ok := reg.LookupManifest(launcher.ManifestId)
	if rt.Persist == nil || !ok {
		return
	}
	alias := m.SubjectAlias()
	client := rt.Bus.NewClient(m.Id, persist.CapsFor(alias, m.PersistedKeys))
	storage, err := persist.NewClient(client, alias)
	if err != nil {
		rt.opts.Log.Warn().Err(err).Msg("hostboot: launcher settings unavailable; its filters are not remembered")
		_ = client.Close()
		return
	}
	// Bounded as the history read is: this is on the boot path, before the
	// first frame. The cleanup waits for a write still queued, and runs before
	// the persist service's own.
	flush := lchr.BindSettings(rt.ctx, 2*time.Second, storage)
	rt.onClose(func() {
		flush()
		_ = client.Close()
	})
}

// workstateletMenuFor is the Window menu's save entry, offered only by a
// chrome that has the window host the capture reads.
func (rt *Runtime) workstateletMenuFor(host *windowhost.Inst) (menu *hostchrome.WorkstateletMenu) {
	if host != nil {
		menu = rt.workstateletMenu
	}
	return
}

// bootWorkstateletStore starts the store of captured workstatelet documents
// (ADR-0369 §SD8) and builds the Window menu's save over it. A
// store that does not start leaves the menu without the entry; documents of
// committed books open either way.
func (rt *Runtime) bootWorkstateletStore(host *windowhost.Inst, reg *app.Registry, logger zerolog.Logger) {
	var store *workstatelet.Store
	if sceneLaunched() {
		// A scene's host shares the persist store of the machine it runs
		// on. Its captures stay in the process, and the documents a person
		// stored there are not minted into a scene's launcher.
		var err error
		if store, err = workstatelet.NewStore(reg, rt.workstatelets(), docstore.NewMemoryStorage(), appbook.Default, logger); err != nil {
			logger.Warn().Err(err).Msg("hostboot: workstatelet store unavailable; the desktop cannot be saved as a workstatelet")
			return
		}
	} else {
		var err error
		store, err = workstatelet.StartStore(rt.ctx, reg, rt.workstatelets(), rt.Bus, appbook.Default, logger)
		if err != nil {
			logger.Warn().Err(err).Msg("hostboot: workstatelet store unavailable; the desktop cannot be saved as a workstatelet")
			return
		}
		rt.onClose(store.Close)
	}
	var mu sync.Mutex
	status := ""
	setStatus := func(text string) {
		mu.Lock()
		status = text
		mu.Unlock()
	}
	rt.workstateletMenu = &hostchrome.WorkstateletMenu{
		Save: func(title string) (saveErr error) {
			title = strings.TrimSpace(title)
			slug, ok := workstatelet.SlugOf(title)
			if !ok {
				saveErr = eh.Errorf("a title needs at least one letter or digit")
				return
			}
			setStatus("Saving…")
			host.RequestWorkstateletCapture(func(doc workstatelet.Doc, captureErr error) {
				if captureErr != nil {
					setStatus("Not saved: " + captureErr.Error())
					return
				}
				doc.Slug, doc.Title = slug, title
				doc.Note = "Captured from the desktop on " + time.Now().Format(time.DateOnly) + "."
				// The persist round trip stays off the render goroutine,
				// which is where the capture is handed over.
				go func() {
					id, replaced, storeErr := store.Save(rt.ctx, doc)
					switch {
					case storeErr != nil:
						logger.Warn().Err(storeErr).Str("slug", slug).Msg("hostboot: workstatelet not saved")
						setStatus("Not saved: " + storeErr.Error())
					case replaced:
						logger.Info().Str("id", string(id)).Int("windows", len(doc.Windows)).Msg("hostboot: workstatelet replaced")
						setStatus("Replaced " + app.AliasOf(id) + " (" + strconv.Itoa(len(doc.Windows)) + " windows)")
					default:
						logger.Info().Str("id", string(id)).Int("windows", len(doc.Windows)).Msg("hostboot: workstatelet saved")
						setStatus("Saved as " + app.AliasOf(id) + " (" + strconv.Itoa(len(doc.Windows)) + " windows); it is in the launcher")
					}
				}()
			})
			return
		},
		Status: func() (text string) {
			mu.Lock()
			text = status
			mu.Unlock()
			return
		},
	}
}

func (rt *Runtime) chrome(extraMenus func(), host *windowhost.Inst) hostchrome.ChromeConfig {
	// Running windows opens through the window host, so a chrome without one
	// does not offer it.
	var showRunning func() (err error)
	if host != nil {
		showRunning = rt.showRunning
	}
	return hostchrome.ChromeConfig{
		ExtraMenus:     extraMenus,
		Status:         rt.Status,
		Host:           host,
		VideoOutput:    rt.opts.VideoOutput,
		HelpHost:       rt.opts.HelpHost,
		ShowRunning:    showRunning,
		Workstatelets:  rt.workstateletMenuFor(host),
		CopyWindowLink: rt.copyWindowLink(),
		// The launcher is bound wherever a window host exists — it is that
		// host's own surface (ADR-0214 §SD1), not an optional service, and the
		// only path that has no window host is the screenshot tour, which does
		// not build chrome from here.
		Launcher: launcher.ManifestId,
	}
}

func (rt *Runtime) statusSnapshot() (s *runtimestatus.Snapshot) {
	s = &runtimestatus.Snapshot{
		BusActive:      rt.Bus != nil,
		FsBrokerActive: rt.Fs != nil,
		AdhocActive:    rt.Adhoc != nil,
	}
	if rt.RunInfo != nil && len(rt.RunInfo.RunId) >= 8 {
		s.RunIdShort = rt.RunInfo.RunId[:8]
	} else {
		s.RunIdShort = "standalone"
	}
	if rt.IsChStore {
		s.FactsBackend = "ch"
	} else {
		s.FactsBackend = "mem"
	}
	if rt.Persist != nil {
		s.PersistBackend = rt.PersistBackend
	}
	// A trail whose rows do not land — no ClickHouse, no run id, a store
	// still being opened — says so where the person looks (ADR-0330's
	// Update of 2026-10-30), read each frame since a held trail becomes
	// durable while the host runs (ADR-0408 §SD6).
	s.TrailNotDurable = rt.Trail.NotDurable()
	s.TrailWhy = rt.Trail.NotDurable
	return
}

// runIntents checks a call's intent against the runtime's journal store,
// which is set after the dispatcher starts and before any call reaches it.
type runIntents struct{ rt *Runtime }

func (inst runIntents) CheckIntent(ctx context.Context, sender string, key string, callKey string) (err error) {
	if inst.rt.AgentRuns == nil {
		return eh.Errorf("no run journal is wired to the dispatcher")
	}
	return agent.StoreIntents(inst.rt.AgentRuns).CheckIntent(ctx, sender, key, callKey)
}

// bootAgentRun starts the run journal service (ADR-0308 §SD1, §SD10): its
// tables in the house layout over the persist executor where the host has
// one, an in-process store otherwise, whose runs last the process. The
// service scopes every call to its sender; the coordinator is each run's
// writer.
func (rt *Runtime) bootAgentRun(ctx context.Context) {
	logger := rt.opts.Log
	var store agentrun.StoreI
	if rt.PersistExec != nil {
		layout := agentrunstore.Layout{}
		pctx, cancel := context.WithTimeout(ctx, persistOpenTimeout)
		err := agentrunstore.ProvisionIn(pctx, rt.PersistExec, layout)
		// The id-stream lease table sits beside the journal's, the tables
		// whose ids it will lease (ADR-0319 §SD3, Migration).
		if lerr := rowalloc.ProvisionIn(pctx, rt.PersistExec, rowalloc.Layout{}); lerr != nil {
			logger.Warn().Err(lerr).Msg("idlease: provisioning failed; no id stream can lease a block on this host")
		}
		cancel()
		if err != nil {
			logger.Warn().Err(err).Msg("agentrun: provisioning failed; runs are kept in process only")
		} else {
			// The ledger and its vault, under the evidence profile
			// (ADR-0327 §SD9); the SQL store holds both.
			sql := agentrun.NewSqlStore(rt.PersistExec, layout)
			sql.Log = logger
			rt.onClose(sql.Close)
			store = sql
		}
	}
	if store == nil {
		// In process the ledger and the vault are both memory; the
		// separation holds all the same, so an erasure drops the row.
		mem := agentrun.NewMemStore()
		mem.Log = logger
		store = mem
	}
	svc, err := agentrun.NewService(rt.Bus, logger, store)
	if err != nil {
		logger.Warn().Err(err).Msg("agentrun: service start failed; runtime.agentrun.* will be unbound")
		return
	}
	rt.AgentRuns = store
	rt.onClose(svc.Close)
	// runtime.anchor.* over the host's anchor store.
	asvc, aerr := headstore.NewService(rt.Bus, logger, rt.Anchors)
	if aerr != nil {
		logger.Warn().Err(aerr).Msg("headstore: service start failed; runtime.anchor.* will be unbound")
		return
	}
	// Heads are scoped to the run's owner as the journal records it, so an
	// app cannot read or pre-anchor another app's run.
	asvc.Owners = headstore.RunOwners(store)
	rt.onClose(asvc.Close)
}

// bootWatchbill starts the process's worker (ADR-0223 §SD8) over the
// executor the persist store backend was opened on — the runtime's own
// database, where the job table lives in the default layout. Without a
// store backend there is no queue at all, the posture every durable thing
// in the runtime takes; the failure is logged and the host boots on.
//
// The worker runs under a background context and is stopped from the
// cleanups: a stopped worker leaves its running rows for the next run's
// sweep, which is what a dead run's rows get too.
func (rt *Runtime) bootWatchbill(ctx context.Context) {
	logger := rt.opts.Log
	if rt.PersistExec == nil {
		logger.Warn().Msg("watchbill: no store executor; the worker is not started and watchbill.* stays unbound")
		return
	}
	if rt.RunInfo == nil || rt.RunInfo.RunId == "" {
		logger.Warn().Msg("watchbill: no run id; the worker is not started")
		return
	}
	layout := watchbillstore.Layout{}
	pctx, cancel := context.WithTimeout(ctx, persistOpenTimeout)
	err := watchbillstore.ProvisionIn(pctx, rt.PersistExec, layout)
	if err == nil {
		// A table IF NOT EXISTS left older fails every poll; refuse it here.
		err = watchbillstore.VerifyIn(pctx, rt.PersistExec, layout)
	}
	cancel()
	if err != nil {
		logger.Warn().Err(err).Msg("watchbill: provisioning or the schema check failed; the worker is not started")
		return
	}
	store := watchbill.NewSqlStore(rt.PersistExec, layout)
	cfg := watchbill.Config{
		Store: store, RunId: rt.RunInfo.RunId, Log: logger,
		Bus:              rt.Bus.NewClient(watchbill.WorkerAppId, watchbill.WorkerCaps()),
		IsolateAgentJobs: watchbill.IsolateAgentJobs.Get(),
	}
	if l := watchbill.NewRunEventLiveness(rt.Facts); l != nil {
		cfg.Liveness = l
		rt.WatchbillLiveness = l
	} else {
		logger.Debug().Msg("watchbill: the facts store reads no heartbeats; abandoned claims are not swept by this run")
	}
	// The worker's declaration lives on the facts store, which the persist
	// executor reaches on the same server (ADR-0237 §SD1); with the facts
	// store fallen back to memory there is no such table to write.
	if rt.IsChStore {
		presence := watchbill.NewPresence(rt.PersistExec, chstore.KeyedIdsOf(rt.Facts, watchbill.PresenceIdScope))
		cfg.Presence = presence
		rt.WatchbillPresence = presence
		rt.onClose(presence.Close)
	}
	worker, err := watchbill.New(cfg)
	if err != nil {
		store.Close()
		logger.Warn().Err(err).Msg("watchbill: worker construction failed")
		return
	}
	if err = worker.Start(context.Background()); err != nil {
		store.Close()
		logger.Warn().Err(err).Msg("watchbill: worker start failed")
		return
	}
	rt.Watchbill = worker
	rt.WatchbillStore = store
	rt.onClose(func() {
		worker.Stop()
		store.Close()
	})
	if cfg.IsolateAgentJobs {
		rt.bootWatchbillLane(store)
	}
}

// bootWatchbillLane starts the lane coordinator (ADR-0344 §SD4): the
// enqueue service routes attested agent-caused jobs onto the reserved
// queue, and the coordinator runs each in a child of this executable,
// `watchbill run --job <id>`, so the host binary must carry the watchbill
// CLI command. Failure to start is logged; lane rows then wait for an
// operator's `watchbill run --job`.
func (rt *Runtime) bootWatchbillLane(store *watchbill.SqlStore) {
	logger := rt.opts.Log
	exe, err := os.Executable()
	if err != nil {
		logger.Warn().Err(err).Msg("watchbill lane: this executable's path is unknown; the coordinator is not started")
		return
	}
	coord, err := lane.New(lane.Config{
		Store: store, RunId: rt.RunInfo.RunId, Log: logger,
		Launcher: lane.ExecLauncher{Path: exe, Log: logger},
		Bus:      rt.Bus.NewClient(lane.AppId, lane.Caps()),
	})
	if err != nil {
		logger.Warn().Err(err).Msg("watchbill lane: coordinator construction failed")
		return
	}
	if err = coord.Start(context.Background()); err != nil {
		logger.Warn().Err(err).Msg("watchbill lane: coordinator start failed")
		return
	}
	rt.WatchbillLane = coord
	rt.onClose(coord.Stop)
}

// registerTrailViewer hands the trail viewer its source: it reads the
// trail marts through exec, verifies runs through the recorder, and reads
// the current run's verdict from keelson('evidence_checks') in this
// registry (ADR-0350 §SD3, §SD6, proposed). The store retry registers it
// again with the executor the trail reached the server through (ADR-0408
// §SD6).
func (rt *Runtime) registerTrailViewer(exec recordstore.ExecutorI) {
	runId := ""
	if rt.RunInfo != nil {
		runId = rt.RunInfo.RunId
	}
	trailviewer.Register(&trailviewer.Source{
		Exec: exec, Trail: rt.Trail, Run: func() string { return runId }, Registry: rt.Introspect,
		NotPersisted: "the persist service is off, or its backend is not ClickHouse",
	})
}

// startStoreRetry starts the retry of a store the boot could not open
// (ADR-0408 §SD3), once the host is up, and stops it first at Close.
func (rt *Runtime) startStoreRetry() {
	r := rt.storeRetry
	if r == nil || !rt.Trail.Held() {
		return
	}
	if rt.LLM != nil {
		r.ledger = rt.LLM.RebuildLedger
	}
	r.opened = rt.registerTrailViewer
	r.start(rt.ctx)
	rt.onClose(r.stop)
}

// noServerAtBoot is what a trail says when the facts store did not reach
// ClickHouse at boot.
const noServerAtBoot = "ClickHouse did not answer when this host started, so this run keeps its facts and its trail in memory; the host does not retry them, and only a restart reaches the server once it answers"

// stateStoreFor is the workingset and column-width store over the persist
// backend's choice: the durable backend serves every kind of state, and the
// in-memory fallback pairs with statestore's own in-memory twin — neither
// survives the process, and both answer the same contract.
func stateStoreFor(backend persist.StorageBackendI) (state statestore.StoreI) {
	if sb, ok := backend.(*persist.StoreBackend); ok {
		return sb
	}
	return statestore.NewMemory()
}

// selectPersistBackend follows the facts-store verdict: a live ClickHouse
// gets the store backend on boxer.persiststate so app state outlives the
// process; otherwise memory, since a durable path that cannot reach a server
// gains nothing. The labels are the ones the status bar and the capability
// inspector show. When the executor was built and the store did not open,
// unopened is that executor and openErr why (ADR-0408 §SD1).
func selectPersistBackend(ctx context.Context, cfg chstore.Config, isChStore bool, logger zerolog.Logger) (backend persist.StorageBackendI, label string, closeFn func(), exec recordstore.ExecutorI, unopened recordstore.ExecutorI, openErr error) {
	closeFn = func() {}
	if isChStore {
		storeExec, err := storeexec.New(chclient.New(chclient.Config{
			URL: cfg.URL, User: cfg.User, Password: cfg.Password,
		}, nil), nil)
		if err == nil {
			var sb *persist.StoreBackend
			sb, err = persist.OpenStoreBackend(ctx, storeExec, nil)
			if err == nil {
				backend = sb
				label = "store"
				closeFn = sb.Close
				exec = storeExec
				return
			}
			unopened, openErr = storeExec, err
		}
		logger.Error().Err(err).
			Msg("persist: store backend construction failed; falling back to in-memory (app state will not survive restart); keelson('schema_tables') shows the state table's verdict")
	}
	backend = persist.NewMemoryBackend()
	label = "mem"
	return
}

// Context is the runtime's lifetime: Boot's ctx. A hook that starts
// something of its own (AfterHost) hands it what it runs under.
func (rt *Runtime) Context() (ctx context.Context) {
	return rt.ctx
}

// OnClose registers fn to run at Close, after the window host is reaped and
// before the services started earlier stop (cleanups run in reverse
// registration order). For callers that start something of their own on the
// bus, typically from AfterHost. fn receives Close's ctx, the shutdown's: a
// cleanup that does I/O does it under that ctx and so within the grace.
func (rt *Runtime) OnClose(fn func(ctx context.Context)) {
	rt.cleanups = append(rt.cleanups, fn)
}

// onClose registers a cleanup that does no I/O of its own worth bounding.
func (rt *Runtime) onClose(fn func()) {
	rt.cleanups = append(rt.cleanups, func(context.Context) { fn() })
}

// shutdownBudget is the part of the grace the shutdown's ctx gets: the
// rest is the margin before the forced exit, which stays the backstop for
// work that does not honour a ctx.
func shutdownBudget(grace time.Duration) (budget time.Duration) {
	return grace - grace/5
}

// shutdownCtx is the ctx a shutdown runs under: Boot's values without its
// cancellation — Boot's ctx may be what ended — and the shutdown budget as
// its deadline.
func (rt *Runtime) shutdownCtx() (ctx context.Context, cancel context.CancelFunc) {
	grace := rt.opts.ShutdownGrace
	if grace <= 0 {
		grace = DefaultShutdownGrace
	}
	base := rt.ctx
	if base == nil {
		base = context.Background() //boxer:lint disable=CS020 reason="a Runtime not made by Boot has no lifetime; the shutdown still needs a root"
	}
	return context.WithTimeout(context.WithoutCancel(base), shutdownBudget(grace))
}

// Reap runs the closing edge once: every window is left, unmounted and
// unloaded (ADR-0188), then the heartbeat stops, all under ctx, the
// shutdown's. Safe to call more than once and before Close.
func (rt *Runtime) Reap(ctx context.Context) {
	rt.reapOnce.Do(func() {
		if rt.Host != nil {
			rt.Host.ReapAll(ctx, "shutdown")
		}
		// Windows first, services after: a window may still be talking to a
		// service while it unmounts, the reverse never (ADR-0352
		// §SD2).
		if rt.Services != nil {
			rt.Services.ReapAll(ctx, servicehost.StopReasonShutdown)
		}
		rt.heartbeat.Stop(ctx)
	})
}

// bootServiceHost selects the services (ADR-0352 §SD3) after the
// launch limit has been applied to reg, mounts them, records the selection
// on the trail, and registers keelson('services'). A set predicate that
// cannot be evaluated is a boot error, as the launch limit's is; unset, no
// service runs and the host still answers for every headless app.
func (rt *Runtime) bootServiceHost(ctx context.Context, reg *app.Registry, allocateKey func() uint64) (err error) {
	logger := rt.opts.Log
	ids, set, err := servicehost.Select(ctx, rt.Bus, reg, rt.ChLocal != nil, logger)
	if err != nil {
		err = eh.Errorf("hostboot: %w", err)
		return
	}
	// The deny predicate (ADR-0414 §SD5) is evaluated whether or
	// not the service predicate is set: it also bounds every start made
	// while the host runs.
	denied, denySet, err := servicehost.SelectDenied(ctx, rt.Bus, reg, rt.ChLocal != nil, logger)
	if err != nil {
		err = eh.Errorf("hostboot: %w", err)
		return
	}
	grace := rt.opts.ShutdownGrace
	if grace <= 0 {
		grace = DefaultShutdownGrace
	}
	runId := ""
	if rt.RunInfo != nil {
		runId = rt.RunInfo.RunId
	}
	cfg := servicehost.Config{
		Registry: reg, Bus: rt.Bus, Facts: rt.Facts, RunId: runId, Log: logger,
		AllocateKey: allocateKey, Subscriptions: rt.Bus.Subscriptions, ShutdownDrain: grace / 2,
		Denied: denied, Linger: servicehost.Linger.Get(),
	}
	if rt.Trail != nil {
		rec := rt.Trail
		cfg.Audit = func(ev servicehost.Event) { recordServiceEvent(rec, ev, logger) }
	}
	cfg.MountValues = make(map[any]any, len(rt.opts.MountValues)+2)
	for k, v := range rt.opts.MountValues {
		cfg.MountValues[k] = v
	}
	cfg.MountValues[problems.MountKey{}] = rt.Problems
	if rt.Cell != nil {
		cfg.MountValues[cell.MountKey{}] = rt.Cell
	}
	svcs := servicehost.New(cfg)
	if err = svcs.Start(ctx, ids, rt.opts.SeedServices); err != nil {
		err = eh.Errorf("hostboot: services: %w", err)
		return
	}
	rt.Services = svcs
	if rt.Agent != nil {
		// A task whose grant names notify:<service> hears from it
		// (ADR-0411 §SD2).
		rt.Agent.SetServices(svcs)
	}
	if set || denySet {
		where, deny := servicehost.Where.Get(), servicehost.DenyWhere.Get()
		logger.Info().Str("where", where).Int("selected", len(ids)).Str("deny", deny).Int("denied", len(denied)).Msg("servicehost: services selected")
		recordServicesSelected(rt.Trail, where, ids, deny, denied, logger)
	}
	if rt.Introspect != nil {
		if iErr := servicehost.RegisterIntrospect(rt.Introspect, svcs); iErr != nil {
			logger.Warn().Err(iErr).Msg("servicehost: keelson('services') registration failed")
		}
	}
	return
}

// recordServicesSelected writes the selection as one audit event (ADR-0352
// §SD5, ADR-0414 §SD5): the two predicates, their counts, and
// the selected ids then the denied ones as refs up to the row's cap.
func recordServicesSelected(rec *trail.Recorder, where string, ids []app.AppIdT, deny string, denied []app.AppIdT, log zerolog.Logger) {
	if !keeps(rec) {
		return
	}
	row := servicesSelectedRow(where, ids, deny, denied)
	c := trail.Context{Origin: rec.OriginOf(servicehost.AppId, 0)}
	if err := rec.Event(context.Background(), time.Now().UTC(), c, row); err != nil {
		log.Warn().Err(err).Msg("servicehost: write the selection's audit event")
	}
	rec.FlushSoon()
}

// servicesSelectedRow is the boot selection's audit event.
func servicesSelectedRow(where string, ids []app.AppIdT, deny string, denied []app.AppIdT) (row trail.AuditEvent) {
	row = trail.AuditEvent{Domain: "services", Action: "selected", Outcome: trail.OutcomeOk, Retention: trail.RetentionTrail,
		AttrKeys:   []string{"where", "count", "deny", "denied"},
		AttrValues: []string{trail.Bounded(where), strconv.Itoa(len(ids)), trail.Bounded(deny), strconv.Itoa(len(denied))}}
	add := func(refType string, list []app.AppIdT) {
		for _, id := range list {
			if len(row.RefTypes) >= trail.MaxRefs {
				return
			}
			row.RefTypes = append(row.RefTypes, refType)
			row.RefValues = append(row.RefValues, trail.Bounded(string(id)))
		}
	}
	add("app", ids)
	add("denied-app", denied)
	return
}

// recordServiceEvent writes one start, stop, pause or resume of a service
// as an audit event (ADR-0414 §SD9).
func recordServiceEvent(rec *trail.Recorder, ev servicehost.Event, log zerolog.Logger) {
	if !keeps(rec) {
		return
	}
	row := serviceEventRow(ev)
	c := trail.Context{Origin: rec.OriginOf(ev.AppId, ev.InstanceKey)}
	if err := rec.Event(context.Background(), ev.At.UTC(), c, row); err != nil {
		log.Warn().Err(err).Str("action", row.Action).Msg("servicehost: write the service's audit event")
	}
	rec.FlushSoon()
}

// serviceEventRow is a service event's audit row: the service and its run,
// who caused it — boot, person, task:<id>, window:<key>, linger or host —
// and the claim it started for, the reason it stopped, or where a pause or
// a resume was asked.
func serviceEventRow(ev servicehost.Event) (row trail.AuditEvent) {
	row = trail.AuditEvent{Domain: "services", Action: ev.Action, Outcome: trail.OutcomeOk, Retention: trail.RetentionTrail,
		RefTypes: []string{"app", "instance"}, RefValues: []string{trail.Bounded(string(ev.AppId)), strconv.FormatUint(ev.InstanceKey, 10)},
		AttrKeys: []string{"by", "cause"}, AttrValues: []string{trail.Bounded(ev.By), trail.Bounded(ev.Cause)}}
	if ev.Err != "" {
		row.Outcome = trail.OutcomeFailed
		row.AttrKeys, row.AttrValues = append(row.AttrKeys, "error"), append(row.AttrValues, trail.Bounded(ev.Err))
	}
	return
}

// Wait holds a process booted with NoWindowHost until SIGINT, SIGTERM or
// ctx ends, then Closes the runtime, which reaps the services through their
// closing edge. A shutdown that does not finish within the grace is forced.
// It is Run's counterpart for a host with nothing to draw; calling it on a
// host that has a window host is an error.
func (rt *Runtime) Wait(ctx context.Context) (err error) {
	if rt.Host != nil || rt.ScreenshotMode {
		err = eh.Errorf("hostboot: Wait is for a host booted with NoWindowHost; a host with windows runs through Run")
		return
	}
	logger := rt.opts.Log
	grace := rt.opts.ShutdownGrace
	if grace <= 0 {
		grace = DefaultShutdownGrace
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	select {
	case sig := <-sigCh:
		logger.Info().Str("signal", sig.String()).Msg("hostboot: caught signal, shutting down")
	case <-ctx.Done():
		logger.Info().Msg("hostboot: context ended, shutting down")
	}
	forced := time.AfterFunc(grace, func() {
		logger.Warn().Dur("grace", grace).Msg("hostboot: shutdown did not complete within the grace period, forcing exit")
		os.Exit(1)
	})
	rt.closeForShutdown()
	forced.Stop()
	return
}

// Close reaps, then stops the services in reverse start order: the bus's
// audit sink drains into the trail just before the trail's final flush.
// Everything runs under ctx, the shutdown's: a store that does not answer
// costs the shutdown at most ctx's deadline. Idempotent.
func (rt *Runtime) Close(ctx context.Context) {
	rt.closeOnce.Do(func() {
		rt.Reap(ctx)
		for i := len(rt.cleanups) - 1; i >= 0; i-- {
			rt.cleanups[i](ctx)
		}
	})
}

// closeForShutdown is Close under a fresh shutdown ctx.
func (rt *Runtime) closeForShutdown() {
	ctx, cancel := rt.shutdownCtx()
	defer cancel()
	rt.Close(ctx)
}

// reapForShutdown is Reap under a fresh shutdown ctx.
func (rt *Runtime) reapForShutdown() {
	ctx, cancel := rt.shutdownCtx()
	defer cancel()
	rt.Reap(ctx)
}

// shutdownOnSignal waits for one signal, asks the loop to stop, and leaves
// the reaping to Close on the render goroutine (ADR-0261). If the loop has
// not returned within grace it is wedged — no frame boundary will come — and
// the windows are reaped here instead. Either way, exit runs a grace period
// later if the process is still up: a Close that hangs must not keep it
// alive.
func shutdownOnSignal(sigCh <-chan os.Signal, loopDone <-chan struct{}, grace time.Duration, logger zerolog.Logger,
	stopLoop func(), reap func(), exit func()) {
	sig, ok := <-sigCh
	if !ok {
		return
	}
	logger.Info().Str("signal", sig.String()).Msg("hostboot: caught signal, shutting down")
	stopLoop()
	select {
	case <-loopDone:
		// Close reaps on the render goroutine once Run's loop returns.
	case <-time.After(grace):
		logger.Warn().Dur("grace", grace).Msg("hostboot: render loop did not stop within the grace period; reaping off the render goroutine")
		reap()
	}
	time.AfterFunc(grace, func() {
		logger.Warn().Dur("grace", grace).Msg("hostboot: shutdown did not complete within the grace period, forcing exit")
		exit()
	})
}

// Run creates the imzero2 application from cfg, installs the signal handler,
// runs the render loop until the window closes, and Closes the runtime. It
// returns the application's error.
//
// SIGINT / SIGTERM stop the loop at its next frame boundary; Run then returns
// through Close, which reaps the windows on this goroutine — the render
// goroutine — so no app's Unmount overlaps its Frame (ADR-0261). A loop that
// does not stop within the grace period is wedged, most likely blocked on a
// client that no longer answers: the handler then reaps from its own
// goroutine, the one case where Unmount runs off the render goroutine, so
// that state is still saved before the forced exit a grace period later.
func (rt *Runtime) Run(cfg *application.Config) (err error) {
	defer rt.closeForShutdown()
	logger := rt.opts.Log
	u := runtime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	application_ := application.NewApplication(cfg, u)
	grace := rt.opts.ShutdownGrace
	if grace <= 0 {
		grace = DefaultShutdownGrace
	}
	// A panic out of the loop, such as a Frame that stopped midway
	// (ADR-0386), reaps every window before it ends the process, and a reap
	// that hangs is cut at the grace, as after a signal.
	defer func() {
		if r := recover(); r != nil {
			forced := time.AfterFunc(grace, func() {
				logger.Error().Dur("grace", grace).Msg("hostboot: the reap after a panic did not complete within the grace period, forcing exit")
				os.Exit(2)
			})
			rt.closeForShutdown()
			forced.Stop()
			panic(r)
		}
	}()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	// Closed when Run returns, before the deferred Close reaps: on every
	// path, so a signal after a failed Launch does not wait out the grace.
	loopDone := make(chan struct{})
	defer close(loopDone)
	go shutdownOnSignal(sigCh, loopDone, grace, logger, application_.Shutdown, rt.reapForShutdown, func() { os.Exit(1) })

	application_.FffiEstablishedHandler = func(fffi *runtime.Fffi2[*runtime.Unmarshaller]) error {
		typed.SetCurrentFffiVar(fffi)
		return nil
	}
	application_.BeforeFirstFrameInitHandler = func() error {
		if rt.opts.BeforeFirstFrame != nil {
			return rt.opts.BeforeFirstFrame()
		}
		return nil
	}
	renderers := rt.Renderers
	application_.RenderLoopHandler = func() (err error) {
		for _, r := range renderers {
			if err = r(); err != nil {
				return
			}
		}
		return
	}
	if err = application_.Launch(); err != nil {
		err = eh.Errorf("unable to launch application: %w", err)
		return
	}
	if err = application_.Run(); err != nil {
		err = eh.Errorf("unable to run application: %w", err)
		return
	}
	return
}

// jobNotices hands the watchbill worker's terminal states to the attention
// service (ADR-0323 §SD6, §SD7): the state is the kind, the owning app the
// key the table narrows by.
type jobNotices struct{ n *attention.Notices }

func (inst jobNotices) JobEnded(at time.Time, job watchbillstore.Job, state string, note string) {
	var kind string
	switch state {
	case watchbillstore.StateFailed:
		kind = attention.KindJobFailed
	case watchbillstore.StateDiscarded:
		kind = attention.KindJobDiscarded
	case watchbillstore.StateAbandoned:
		kind = attention.KindJobAbandoned
	default:
		return
	}
	text := job.Kind + ": " + state
	if note != "" {
		text += ", " + note
	}
	inst.n.NotifyJob(app.AppIdT(job.OwnerAppId), job.ID, kind, text, at)
}

// windowNotices hands the window host's slow windows to the attention
// service (ADR-0351 §SD6): a window's notice goes when it closes.
type windowNotices struct{ n *attention.Notices }

func (inst windowNotices) WindowSlow(key windowhost.WindowKeyT, appId app.AppIdT, title string, p95 time.Duration) {
	inst.n.NotifyWindow(appId, uint64(key), attention.KindWindowSlow, title,
		"Frame slow: p95 "+p95.Round(100*time.Microsecond).String()+", which every window waits for", time.Now())
}

func (inst windowNotices) WindowGone(key windowhost.WindowKeyT) { inst.n.SeenWindow(uint64(key)) }

// recordPause writes a window's pause or resume on the trail as the
// person's, its origin the window.
func recordPause(rec *trail.Recorder, ev windowhost.PauseEvent, log zerolog.Logger) {
	if !keeps(rec) {
		return
	}
	row := pauseRow(ev)
	c := trail.Context{Origin: rec.OriginOf(ev.AppId, uint64(ev.Key))}
	if err := rec.Event(context.Background(), ev.At.UTC(), c, row); err != nil {
		log.Warn().Err(err).Str("action", row.Action).Msg("windowhost: write the pause's audit event")
	}
	rec.FlushSoon()
}

// recordWindowUse writes what the person did with a window on the trail, its
// origin the window.
func recordWindowUse(rec *trail.Recorder, u windowhost.WindowUse, log zerolog.Logger) {
	if !keeps(rec) {
		return
	}
	c := trail.Context{Origin: rec.OriginOf(u.AppId, uint64(u.Key))}
	if err := rec.WindowUse(context.Background(), u.At.UTC(), c, windowUseRow(u)); err != nil {
		log.Warn().Err(err).Str("app", string(u.AppId)).Msg("windowhost: write what the person did with a window")
	}
	rec.FlushSoon()
}

func windowUseRow(u windowhost.WindowUse) (row trail.WindowUse) {
	row.ActiveMs = uint64(max(u.Active.Milliseconds(), 0))
	if !u.LastInput.IsZero() {
		row.LastInputMs = uint64(u.LastInput.UnixMilli())
	}
	for _, cu := range u.Commands {
		row.Commands = append(row.Commands, cu.Name)
		row.CommandCounts = append(row.CommandCounts, cu.Count)
	}
	return
}

// pauseRow is a pause's or a resume's audit event: the window and its app,
// that the person did it and from where, and on a resume for how long.
func pauseRow(ev windowhost.PauseEvent) (row trail.AuditEvent) {
	row = trail.AuditEvent{Domain: "window", Action: "pause", Outcome: trail.OutcomeOk, Retention: trail.RetentionTrail,
		RefTypes: []string{"app", "window"}, RefValues: []string{trail.Bounded(string(ev.AppId)), strconv.FormatUint(uint64(ev.Key), 10)},
		AttrKeys: []string{"by", "from"}, AttrValues: []string{"person", trail.Bounded(ev.From)}}
	if !ev.Paused {
		row.Action = "resume"
		row.AttrKeys, row.AttrValues = append(row.AttrKeys, "paused-for"), append(row.AttrValues, ev.For.Round(time.Second).String())
	}
	return
}

// openRunningOrNil adapts open for the attention chrome; nil stays nil, so
// the chrome offers no Open.
func openRunningOrNil(open func(filter string) error) func(filter string) {
	if open == nil {
		return nil
	}
	return func(filter string) { _ = open(filter) }
}

// connectLading is the lading publish service's connection: the server the
// CLICKHOUSE_* variables name, pinged before it is used.
func connectLading(ctx context.Context) (exec recordstore.ExecutorI, err error) {
	return storeexec.ConnectFromEnv(ctx)
}

// stampDriver writes the driver stamp of a window host's run row (ADR-0344
// §SD5): the host, the benchmark take the run was started for, or the scene
// that launched it (ADR-0444 §SD2). A take a scene drives is the take's.
func stampDriver(row *factsstore.RuntimeStartRow, take runinfo.BenchTake, scene string) {
	if take.IsZero() {
		row.Driver = factsstore.DriverHost
		if scene != "" {
			row.Driver, row.DriverJob = factsstore.DriverScene, scene
		}
		return
	}
	row.Driver, row.DriverJob, row.DriverAttempt, row.DriverJobKind = factsstore.DriverBench, take.Job, take.Attempt, take.Kind
}
