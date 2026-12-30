// Package introspecthost is the in-process start hook for the keelson
// introspection tables (ADR-0094 §SD3/§SD4). A keelson GUI host calls
// [Start] once, and the tables become queryable three ways: by an external
// clickhouse-local/-server over `url()`, by a co-resident SQL console
// (apps/play) that points at the loopback `/query` endpoint, and by an app
// holding a `runtime.keelson.query.<table>` grant over the bus (ADR-0253).
//
// The server MUST run in the host's own OS process: the providers read live
// in-process state (the running window host, live env values, the app/demo
// registries), which a separate process cannot see. That is why this is a
// host hook rather than a standalone daemon — see the ADR-0094 §SD3 update.
package introspecthost

import (
	"context"
	"io"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/data/chlocalbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentschema"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/headstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/httpegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/introspecthttp"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonquery"
	introspectproviders "github.com/stergiotis/boxer/public/keelson/runtime/introspect/providers"
	introspectprovidersgui "github.com/stergiotis/boxer/public/keelson/runtime/introspect/providersgui"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/promptbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/moderator"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryendpoint"
	"github.com/stergiotis/boxer/public/keelson/runtime/schemacheck"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/sysmetricsbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/task/supervisor"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
	"github.com/stergiotis/boxer/public/keelson/runtime/workstatelet"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/anchor"
)

// Enabled gates whether a host that calls [Start] actually stands up the
// table source. Default on (preserves the historical always-start carousel
// behaviour); set falsey to suppress. The bind address is the separate
// introspecthttp.ListenAddr (KEELSON_INTROSPECT_HTTP_LISTEN) knob.
var Enabled = env.NewBool(env.Spec{
	Name:        "KEELSON_INTROSPECT_ENABLE",
	Default:     "true",
	Description: "start the keelson introspection HTTP table source in-process (ADR-0094 §SD3); set falsey to disable",
	Category:    env.CategorySystem,
})

// queryPoolName is the chlocal pool the `/query` runner targets. It matches
// introspectengine.DefaultPoolName; kept a local literal so this host hook
// need not import the heavier engine package just for the constant.
const queryPoolName = "introspect"

// queryBusAppId is the bus client identity the `/query` runner publishes as.
const queryBusAppId runtimeapp.AppIdT = "runtime.introspect.query"

// topoBusAppId is the bus client identity of the metric-plane consumer
// feeding the observed-topology tables (ADR-0126 §SD5).
const topoBusAppId runtimeapp.AppIdT = "runtime.introspect.topo"

// Deps are the host-supplied collaborators [Start] needs.
type Deps struct {
	// WindowHost is the running window host. nil is allowed (e.g. screenshot
	// mode) and drops only the live keelson.windows table.
	WindowHost *windowhost.Inst
	// Bus is the host's in-process bus. Required to back POST /query with the
	// chlocal broker; nil leaves /query disabled (answers 503).
	Bus *inprocbus.Inst
	// ChlocalAvailable reports whether the chlocalbroker service is running.
	// When false, /query is left disabled even if Bus is set.
	ChlocalAvailable bool
	// ObserveTopology starts a process-lifetime metric-plane consumer that
	// feeds the observed rows of keelson.procs, keelson.sockets and the
	// topology graph. When false those tables are still registered and carry
	// only declared rows. It needs Bus.
	ObserveTopology bool
	// QueryStarted, when set, is called once the keelson.query bus service
	// (ADR-0253) is up, so the host can report that it runs. It is not
	// called when the service is off or failed to start.
	QueryStarted func()
	// Registry, when set, is the introspection registry to serve instead of
	// a fresh private one. The runtime passes a shared registry so an
	// ad-hoc dataset capability (ADR-0134) registering handles into it
	// becomes queryable through this endpoint. nil builds a private
	// registry (the historical behaviour).
	Registry *introspect.Registry
	// Facts is the runtime's facts store, backing the facts half of
	// keelson.runtime_events (ADR-0191 §SD7). nil is allowed and leaves that
	// half empty.
	Facts factsstore.FactsStoreI
	// State is the runtime's state store, backing keelson.workingsets
	// (ADR-0148 §SD7) — the workingset records moved there from Facts with
	// ADR-0105's Update of 2026-08-15. nil is allowed and leaves that table
	// empty rather than absent, so the set of table names does not depend on
	// whether a store was wired. Same typed-nil trap as Coverage: assign
	// only a non-nil store.
	State statestore.WorkingsetStoreI
	// Workstatelets is the catalog of minted workstatelet documents, backing
	// keelson.workstatelets (ADR-0369 §SD8). nil is allowed and
	// leaves that table empty.
	Workstatelets *workstatelet.Catalog
	// Problems is the registry of every app instance's problem board,
	// backing keelson.app_problems (ADR-0413 §SD4). nil is allowed and
	// leaves that table empty.
	Problems *problems.Registry
	// Coverage is the live coverage sampler, backing the
	// keelson.coverage_* tables (ADR-0169 §SD5). nil is allowed — an
	// uninstrumented build leaves the tables empty rather than absent, so
	// the table names do not depend on the build lane. Beware the
	// typed-nil interface trap: assign only a non-nil sampler.
	Coverage introspectproviders.CoverageSourceI
	// Tasks is the running task supervisor, backing keelson.tasks
	// (ADR-0188 §SD4). nil is allowed and leaves that table empty rather
	// than absent; keelson.subscriptions and keelson.client_caps read Bus.
	// Same typed-nil trap: assign only a supervisor that started.
	Tasks *supervisor.Supervisor
	// Cell is the cell declaration, backing keelson.sinks (ADR-0312 §SD1);
	// nil registers the default declaration's sinks.
	Cell func() cell.Declaration
	// Anchors is the anchor store, backing keelson.anchors (ADR-0314,
	// by scope since ADR-0327 §SD7); nil registers an empty table.
	Anchors anchor.StoreI
	// Trail is the trail's recorder and Run this run's id, backing the
	// trail's rows of keelson.evidence_checks (ADR-0327 §SD7); nil leaves
	// those rows out, and an empty run, or a trail that is not durable,
	// leaves only the row saying whether it is. Same typed-nil trap: assign
	// only a recorder.
	Trail            SealVerifierI
	Run              string
	AuditSinkDropped func() uint64
	// AgentRuns is the run journal's store, backing keelson.agent_runs and
	// keelson.agent_run_entries (ADR-0308 §SD10). nil leaves them empty
	// rather than absent; same typed-nil trap: assign only a started store.
	AgentRuns agentrun.StoreI
	// PersistExec is the executor the app-state store was opened over,
	// backing the persist half of keelson.runtime_events (ADR-0191 §SD7)
	// and keelson.app_state (ADR-0185 §SD1).
	// nil is allowed and leaves the trail to its facts half — a host with no
	// durable persist backend has no app-state rows to show anyway.
	//
	// The executor rather than the live backend: the provider opens its own
	// read-only store on it, so a scan never contends with the writer's
	// pending buffer.
	PersistExec recordstore.ExecutorI
	// Schemas holds the stored tables' schema verdicts (ADR-0387), served
	// as keelson('schema_tables'); nil leaves the table empty.
	Schemas *schemacheck.Board
	// Watchbill is the read side of the job table, backing
	// keelson.watchbill and keelson.watchbill_event (ADR-0223 §SD7). nil
	// is allowed and leaves both empty rather than absent.
	Watchbill watchbill.ListerI
	// WatchbillWorker is this process's worker, backing
	// keelson.watchbill_worker (ADR-0234 §SD5). nil leaves it empty.
	WatchbillWorker watchbill.StatusI
	// WatchbillPresence lists the cell's worker declarations and
	// WatchbillLiveness says which are alive (ADR-0237 §SD4); nil for
	// either leaves the table with this process's worker alone.
	WatchbillPresence watchbill.PresenceReaderI
	WatchbillLiveness watchbill.LivenessI
	// LLMCalls is the host's llm service as a read side, backing
	// keelson.llm_calls (ADR-0254 §SD4). nil leaves it empty rather than
	// absent. Same typed-nil trap: assign only a service that started.
	LLMCalls llm.CallsI
	// Moderator is the built-in moderator as a read side, backing
	// keelson.moderator_signals (ADR-0302 §SD3). nil leaves it empty
	// rather than absent. Same typed-nil trap: assign only one that
	// started.
	Moderator moderator.StatesI
	// HTTPCalls is the host's egress service as a read side, backing
	// keelson.http_calls and keelson.http_destinations (ADR-0262 §SD5).
	// Same typed-nil trap: assign only a service that started.
	HTTPCalls httpegress.CallsI
	// Streams is the host's connection service as a read side, backing
	// keelson.streams and keelson.stream_endpoints (ADR-0447 §SD4). Same
	// typed-nil trap: assign only a service that started.
	Streams streamegress.StreamsI
	// Agent is the app operations service as a read side, backing
	// keelson.agent_grants and keelson.agent_actions (ADR-0269 §SD9). Same
	// typed-nil trap: assign only a service that started.
	Agent agent.RecordsI
	// Attention is the person's queue as a read side, backing
	// keelson.attention_queue (ADR-0324, update of 2026-10-13). Same
	// typed-nil trap: assign only a queue the host built.
	Attention attention.PendingI
	// Clipboard is the clipboard broker as a read side, backing
	// keelson.clipboard_copies (ADR-0317, update of 2026-10-13). Same
	// typed-nil trap: assign only a broker that started.
	Clipboard clipboardbroker.RecordsI
	// Log is the host logger.
	Log zerolog.Logger
}

// tasksOf maps each window key to the tasks whose grant holds it, read from
// the agent service's grants; nil without one. A revoked grant holds nothing.
func tasksOf(svc agent.RecordsI) introspectprovidersgui.TasksOfI {
	if svc == nil {
		return nil
	}
	return func() (tasks map[uint64][]string) {
		tasks = make(map[uint64][]string)
		for _, g := range svc.Grants() {
			if g.Revoked != "" {
				continue
			}
			for _, k := range g.Instances {
				tasks[k] = append(tasks[k], g.Task)
			}
		}
		return
	}
}

// noopStop is returned whenever there is nothing to shut down, so callers can
// always `defer stop(ctx)` unconditionally.
func noopStop(context.Context) error { return nil }

// Start builds the introspection registry, optionally backs POST /query with
// the chlocal broker, starts the loopback HTTP table source, and publishes
// its `/query` URL via [introspect.SetLocalQueryEndpoint] for co-resident
// apps. It is best-effort and never blocks boot: a disabled gate or a bind
// failure returns a no-op stop (and, on failure, the error) rather than
// aborting the host. The returned stop is always non-nil. ctx bounds the
// bind; the listener serves until stop.
func Start(ctx context.Context, deps Deps) (stop func(context.Context) error, err error) {
	stop = noopStop
	if !Enabled.Get() {
		deps.Log.Debug().Msg("introspecthost: disabled via KEELSON_INTROSPECT_ENABLE")
		return
	}

	reg := deps.Registry
	if reg == nil {
		reg = introspect.NewRegistry()
	}
	if e := introspectproviders.RegisterStatic(reg); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: static provider registration failed")
	}
	if e := introspectprovidersgui.RegisterAll(reg, deps.WindowHost, tasksOf(deps.Agent)); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: GUI provider registration failed")
	}
	// ADR-0148 §SD7: the stored workingset records, read through the facts
	// store this process writes them with. Registered unconditionally — a nil
	// store answers with an empty table, so the table name is always there.
	if e := introspectproviders.RegisterWorkingsets(reg, deps.State); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: workingsets provider registration failed")
	}
	// ADR-0369 §SD8: the minted workstatelet documents.
	// Registered unconditionally — a nil catalog answers with an empty table.
	// ADR-0413 §SD4: every app instance's problems. Registered
	// unconditionally — a nil registry answers with an empty table.
	if e := introspectproviders.RegisterAppProblems(reg, deps.Problems); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: app problems provider registration failed")
	}
	if e := introspectproviders.RegisterWorkstatelets(reg, deps.Workstatelets); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: workstatelets provider registration failed")
	}
	// ADR-0191 §SD7: this run's own event trail, read through the facts
	// store that wrote it and the persist store beside it. Registered
	// unconditionally — a nil store, a store that cannot read, or a host
	// with no runinfo all answer with an empty table.
	if e := introspectproviders.RegisterRunEvents(reg, deps.Facts, deps.PersistExec); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: run-events provider registration failed")
	}
	// ADR-0260 §SD5: sessions, log tails and audit folds across runs, for
	// the app center. Registered unconditionally, like runtime_events: a
	// store that cannot read the trail answers with empty tables.
	if e := introspectproviders.RegisterAppTrail(reg, deps.Facts); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: app trail provider registration failed")
	}
	if e := introspectproviders.RegisterAppState(reg, deps.PersistExec); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: app_state provider registration failed")
	}
	// ADR-0387: the schema verdicts of the stored tables. Registered
	// unconditionally — a host that checked nothing answers with an empty
	// table.
	if e := schemacheck.RegisterIntrospect(reg, deps.Schemas); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: schema_tables provider registration failed")
	}
	// ADR-0223 §SD7: the job table and its transitions. Registered
	// unconditionally — a host with no worker answers with empty tables.
	if e := watchbill.RegisterIntrospect(reg, watchbill.IntrospectDeps{
		Lister: deps.Watchbill, Status: deps.WatchbillWorker,
		Presence: deps.WatchbillPresence, Liveness: deps.WatchbillLiveness,
	}); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: watchbill provider registration failed")
	}
	// ADR-0169 §SD5: live coverage tables over the in-process sampler.
	// Registered unconditionally — nil (an uninstrumented build) answers
	// with empty tables.
	if e := introspectproviders.RegisterCoverage(reg, deps.Coverage); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: coverage provider registration failed")
	}
	// ADR-0188 §SD4: the live effect graph — subscriptions and caps per
	// bus client, tasks per instance. Registered unconditionally; a nil bus
	// or supervisor answers with empty tables.
	if e := introspectproviders.RegisterEffects(reg, deps.Bus, deps.Tasks); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: effects provider registration failed")
	}
	// ADR-0126 §SD5, narrowed by ADR-0349: the topology tables
	// are registered on every host; a process-lifetime metric-plane consumer
	// feeds their observed rows only where the deployment declares a
	// topology. imztop's consumer is mount-gated, so the host holds its own.
	// Best-effort: a failed consumer leaves the observed rows empty.
	var topoHolder *sysmetricsbus.LatestHolder
	if deps.ObserveTopology && deps.Bus != nil {
		topoBus := deps.Bus.NewClient(topoBusAppId, []runtimeapp.SubjectFilter{
			{Pattern: sysmetricsbus.SubjectWildcard, Direction: runtimeapp.CapDirectionSub, Reason: "keelson.procs/keelson.sockets serve the latest metric-plane snapshot (ADR-0126)"},
		})
		holder, herr := sysmetricsbus.StartLatestHolder(sysmetricsbus.LatestHolderOptions{Bus: topoBus, Log: deps.Log})
		if herr != nil {
			deps.Log.Warn().Err(herr).Msg("introspecthost: metric-plane consumer failed; keelson.procs/sockets stay empty")
		} else {
			topoHolder = holder
		}
	}
	if e := introspectproviders.RegisterTopology(reg, topoHolder); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: topology provider registration failed")
	}
	// ADR-0254 §SD4: the completions this process answered. Registered
	// unconditionally — a host with no llm service answers with an empty
	// table.
	if e := llm.RegisterIntrospect(reg, deps.LLMCalls); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: llm_calls provider registration failed")
	}
	// ADR-0302 §SD3: the windows the built-in moderator watches. Registered
	// unconditionally — a host without it answers with an empty table.
	if e := moderator.RegisterIntrospect(reg, deps.Moderator); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: moderator_signals provider registration failed")
	}
	// ADR-0262 §SD2, §SD5: the fetches this process answered, and every
	// destination any app could name. Registered unconditionally.
	if e := httpegress.RegisterIntrospect(reg, deps.HTTPCalls); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: http_calls provider registration failed")
	}
	// ADR-0447 §SD4: the connections this process was asked for, and every
	// endpoint any app could name. Registered unconditionally.
	if e := streamegress.RegisterIntrospect(reg, deps.Streams); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: streams provider registration failed")
	}
	// ADR-0308 §SD10: the run journal's runs and entries. Registered
	// unconditionally.
	if e := agentrun.RegisterIntrospect(reg, deps.AgentRuns); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: agent run provider registration failed")
	}
	// ADR-0327 §SD7: the evidence laws over the journal, the anchors and
	// the trail, served in-process. Registered unconditionally.
	if e := registerEvidenceChecks(reg, deps); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: evidence_checks provider registration failed")
	}
	if e := registerTrailStatus(reg, deps); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: trail_status provider registration failed")
	}
	// ADR-0312 §SD1: the sinks the cell declaration derives; ADR-0313 §SD6:
	// the agent's declared relations.
	decl := deps.Cell
	if decl == nil {
		decl = cell.Defaults
	}
	if e := cell.RegisterIntrospect(reg, decl); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: sinks provider registration failed")
	}
	if e := agentschema.RegisterIntrospect(reg, agentschema.JournalRelations()); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: agent relations provider registration failed")
	}
	// ADR-0310 §SD7: the harness profiles the apps in this process
	// published; ADR-0314 §SD2: the chain heads the anchor store holds.
	if e := harness.RegisterIntrospect(reg); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: harness profiles provider registration failed")
	}
	if e := headstore.RegisterIntrospect(reg, deps.Anchors); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: anchors provider registration failed")
	}
	// ADR-0269 §SD9: the task grants and the action record. Registered
	// unconditionally.
	if e := agent.RegisterIntrospect(reg, deps.Agent); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: agent tables registration failed")
	}
	// ADR-0324: the decisions the person owes. Registered unconditionally.
	if e := attention.RegisterIntrospect(reg, deps.Attention); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: attention_queue provider registration failed")
	}
	// ADR-0317: how each copy left. Registered unconditionally.
	if e := clipboardbroker.RegisterIntrospect(reg, deps.Clipboard); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: clipboard_copies provider registration failed")
	}
	// And what a model may be asked to do: every registered prompt
	// document, joinable to llm_calls on purpose.
	if e := promptbook.RegisterIntrospect(reg); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: llm_prompts provider registration failed")
	}
	if e := introspect.RegisterCatalog(reg); e != nil {
		deps.Log.Warn().Err(e).Msg("introspecthost: catalog registration failed")
	}

	// ADR-0253 §SD1: the bus side of the tables. Stood up before the HTTP
	// source and independent of it — a window reads its table through this
	// wherever the chlocal pool runs, whether or not a socket is bound.
	var querySvc *keelsonquery.Service
	if deps.ChlocalAvailable && deps.Bus != nil {
		svc, qerr := keelsonquery.NewService(deps.Bus, deps.Log, reg, queryPoolName)
		if qerr != nil {
			deps.Log.Warn().Err(qerr).Msg("introspecthost: keelson.query service start failed; runtime.keelson.query.* will be unbound")
		} else {
			querySvc = svc
			if deps.QueryStarted != nil {
				deps.QueryStarted()
			}
		}
	}
	closeQuery := func() {
		if querySvc != nil {
			querySvc.Close()
		}
	}

	cfg := introspecthttp.Config{Registry: reg}
	switch {
	case querySvc != nil:
		// Back POST /query with the same in-process engine the bus service
		// answers on (ADR-0253 §SD5): an ordinary table is snapshotted and
		// projected here rather than fetched back over url(); only a sealed
		// dataset still goes through this server's /table route, which is
		// the one place it is decrypted. The handler hands the macros over
		// intact, and params ride the broker's SET-prelude channel
		// (ADR-0133 §SD2).
		engine := querySvc.Engine()
		cfg.Runner = introspecthttp.MacroRunnerFunc(func(ctx context.Context, sql string, params map[string]string) (body []byte, runErr error) {
			body, _, runErr = engine.QueryParams(ctx, sql, "", params)
			return
		})
	case deps.ChlocalAvailable && deps.Bus != nil:
		// The bus service failed to start; keep the historical route so
		// /query still answers: the broker runs the url()-rewritten SQL,
		// which fetches tables from this server's own /table endpoints
		// (ADR-0094 §SD4).
		queryBus := deps.Bus.NewClient(queryBusAppId, []runtimeapp.SubjectFilter{
			{Pattern: chlocalbroker.SubjectExecAll, Direction: runtimeapp.CapDirectionPub, Reason: "introspect /query runs SQL via clickhouse-local"},
		})
		closeQuery = func() { _ = queryBus.Close() }
		cfg.Runner = introspecthttp.RunnerFunc(func(ctx context.Context, sql string, params map[string]string) (body []byte, runErr error) {
			rep, reqErr := chlocalbroker.ExecOnPool(ctx, queryBus, queryPoolName, chlocalbroker.ExecRequest{SQL: sql, Params: params})
			if reqErr != nil {
				return nil, reqErr
			}
			defer func() { _ = rep.Close() }()
			if repErr := rep.Err(); repErr != nil {
				return nil, repErr
			}
			return io.ReadAll(rep)
		})
	}

	srv := introspecthttp.New(cfg, deps.Log)
	if startErr := srv.Start(ctx); startErr != nil {
		deps.Log.Warn().Err(startErr).Msg("introspecthost: HTTP table source start failed; keelson.* url()/query endpoint unavailable")
		if topoHolder != nil {
			_ = topoHolder.Close()
		}
		closeQuery()
		return noopStop, startErr
	}
	endpoint := srv.BaseURL() + "/query"
	if querySvc != nil {
		// Known only now: the source binds an ephemeral port. A sealed
		// dataset named on either transport is read from here by handle
		// authenticated with the server's per-process bearer token.
		querySvc.Engine().SetSealedBaseURLToken(srv.BaseURL(), srv.SealedToken())
	}
	// Publish /query for co-resident apps (apps/play) only when it is backed
	// by a runner — an unbacked endpoint answers 503, so offering it as a
	// query target would be a foot-gun. External consumers still reach the
	// tables via url('<BaseURL>/table/<name>') regardless.
	retractEndpoint := func() {}
	if cfg.Runner != nil {
		introspect.SetLocalQueryEndpoint(endpoint)
		introspect.SetLocalQueryToken(srv.SealedToken())
		// Listed by name too, beside whatever else this process serves.
		if retract, perr := queryendpoint.Publish(queryendpoint.Endpoint{
			Name:    queryendpoint.NameIntrospection,
			Display: "Keelson introspection",
			Summary: "Read the runtime's own tables and ad-hoc datasets as keelson('<name>')",
			URL:     endpoint,
		}); perr != nil {
			deps.Log.Warn().Err(perr).Msg("introspecthost: the /query endpoint is not listed among the process's query endpoints")
		} else {
			retractEndpoint = retract
		}
		// Published together: a co-resident dispatcher needs both the plane
		// and the one question about it that decides confinement (ADR-0145).
		introspect.SetLocalSealedPredicate(reg.IsSealed)
		// And its catalog: whether keelson('<name>') names a table of the
		// plane or an ad-hoc dataset alias is the plane's answer too.
		introspect.SetLocalCatalog(reg)
		// And the probe primitive, so a dispatcher can establish that an
		// engine reaches THIS plane rather than infer it (R3, ADR-0145 §SD5).
		introspect.SetLocalProbe(srv)
	}
	deps.Log.Info().
		Str("addr", srv.Addr()).
		Strs("tables", reg.Names()).
		Str("queryEndpoint", endpoint).
		Bool("queryBacked", cfg.Runner != nil).
		Bool("busQuery", querySvc != nil).
		Msg("introspecthost: table source listening (external join via url(); co-resident apps target queryEndpoint or runtime.keelson.query.<table>)")

	stop = func(ctx context.Context) error {
		introspect.SetLocalQueryEndpoint("")
		introspect.SetLocalQueryToken("")
		retractEndpoint()
		introspect.SetLocalSealedPredicate(nil)
		introspect.SetLocalCatalog(nil)
		introspect.SetLocalProbe(nil)
		if topoHolder != nil {
			_ = topoHolder.Close()
		}
		closeQuery()
		return srv.Stop(ctx)
	}
	return stop, nil
}
