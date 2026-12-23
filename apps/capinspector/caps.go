package capinspector

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appstate"
	"github.com/stergiotis/boxer/public/keelson/runtime/httpegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonquery"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist/persiststore"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
)

// CapId is the short identifier the desktop's System menu uses when
// asking the inspector to open with a pre-selected capability. The set
// is closed — exactly the entries in Registry.
type CapId = string

const (
	CapRun     CapId = "run"
	CapFacts   CapId = "facts"
	CapBus     CapId = "bus"
	CapFs      CapId = "fs"
	CapPersist CapId = "persist"
	CapTask    CapId = "task"
	// CapWatchbill is durable work (ADR-0223): the client verbs an app
	// holds and the worker service the host runs, one entry with both
	// sides as backends, the way CapTask pairs the primitive with its
	// supervisor.
	CapWatchbill CapId = "watchbill"
	// CapAppState is the app-state manager's delete seam (ADR-0185 §SD3):
	// the one capability that clears state other apps stored, so it is
	// declared, prompted for on every Mount, and audited per request.
	CapAppState CapId = "appstate"
	// CapKeelsonQuery is a read over one introspection table (ADR-0253):
	// the grant an app holds per keelson() table it reads, and the service
	// the host runs over the in-process engine.
	CapKeelsonQuery CapId = "keelsonquery"
	// CapAdhoc is the ad-hoc dataset capability (ADR-0240): an app hands
	// a table it computed to SQL for as long as its window lives, and the
	// service that holds the sealed files behind the aliases. The id is the
	// System menu item's id, so a click on that item opens this entry.
	CapAdhoc CapId = "adhoc"
	// CapLLM is model inference (ADR-0254): the grant an app holds to
	// send text to the host's one model, and the service that decides
	// what may reach it.
	CapLLM CapId = "llm"
	// CapHTTP is HTTP egress (ADR-0262): the grant an app holds per
	// registered destination, and the service that holds the transports.
	CapHTTP CapId = "http"
	// CapAgent is the app operations contract (ADR-0269): the services
	// through which a caller discovers and calls the operations apps
	// declare, under a task grant the person approved.
	CapAgent CapId = "agent"
)

// adhocSubjectPrefix is the common prefix of every adhocdata subject
// (adhocdata.SubjectPublish and siblings); the package names the subjects
// one by one and exports no prefix of its own.
const adhocSubjectPrefix = "runtime.adhoc."

// BackendImpl is one realisation of a capability's contract. A cap
// can have several (e.g. Facts: InMemoryFactsStore vs chstore.Store);
// the carousel reports which one is effective via SetActiveBackend.
// The inspector renders every available impl side-by-side in the
// backend row, with the effective one highlighted.
type BackendImpl struct {
	// Id is the stable identifier the carousel uses with
	// SetActiveBackend. Short and lower-case (e.g. "chstore", "inmem").
	Id string
	// Display is the short label rendered inside the backend box.
	// Must fit in ~70px at 10pt when the cap has 2 impls; 152px at
	// 11pt when the cap has 1 impl.
	Display string
}

// CapSchema is the durable table a capability's backend writes into:
// the ClickHouse coordinates plus a loader for the authored leeway
// schema, which the inspector renders with the schemaview widget
// (ADR-0075). Nil on caps whose backend owns no table — the bus / fs /
// task caps land their audit trail in the facts table rather than
// carrying one of their own. Facts and persist each own one.
type CapSchema struct {
	// Database / Table are the CH coordinates the backend writes to.
	// Rendered as the section header; nothing here connects to them.
	Database string
	Table    string
	// Load returns the authored TableDesc. Expected to be lazy and
	// memoised (see loadFactsTableDesc): building one runs the leeway
	// describe pipeline, which is what the generated ddl/dml packages
	// exist to keep off the runtime's startup path, and the result is
	// read-only, so every open inspector window can share it.
	Load func() (tbl *common.TableDesc, err error)
}

// Qualified renders the CH coordinates the conventional way.
func (inst CapSchema) Qualified() (s string) {
	s = inst.Database + "." + inst.Table
	return
}

// CapSpec describes one capability for the inspector body. The schematic
// is live-generated from the registry by reading every Manifest's Caps
// and filtering with Matches; the prose fields are static and live
// here.
type CapSpec struct {
	// Id is the short capId the inspector key by; matches one of the
	// Cap* constants above.
	Id CapId
	// Display is the human label for the cap.
	Display string
	// SubjectFamily is the NATS-style subject pattern this capability
	// serves, or "(process identity)" / "(audit backend)" for the
	// non-subject ones.
	SubjectFamily string
	// Description is a single multi-line paragraph rendered above the
	// schematic. Keep concise; the schematic carries the live data.
	Description string
	// Backend names the package + key types that implement the cap.
	Backend string
	// AppFilter returns true when an app's SubjectFilter pattern
	// relates to this capability. Nil for non-subject caps (run,
	// facts) — those have no app-level wiring.
	AppFilter func(filter app.SubjectFilter) bool
	// HostInjected is the auto-grant pattern the windowhost minted
	// for an app declaring a related Manifest field (e.g. PersistedKeys
	// → runtime.persist.{ownAlias}.>). Empty when no host injection.
	HostInjected func(m app.Manifest) string
	// Schema is the table this cap's backend persists into, rendered as
	// a collapsed storage-schema section under the prose. Nil when the
	// cap owns no table.
	Schema *CapSchema
	// Backends is the set of available implementations of this cap.
	// One per shipping concrete impl. At runtime, the carousel calls
	// SetActiveBackend(capId, backendId) so the inspector knows which
	// one is in use; non-active impls render dimmed. Must be non-empty
	// (a cap with no impls would be a runtime bug, not a documentation
	// concern).
	Backends []BackendImpl
}

// Registry is the lookup table the inspector reads to render any cap
// detail page. The set is intentionally small (one entry per shipped
// M2 cap); adding a new cap means appending here.
var Registry = map[CapId]CapSpec{
	CapRun: {
		Id:            CapRun,
		Display:       "Run identity",
		SubjectFamily: "(process identity)",
		Description: "Per-process identifier minted by runinfo.Init() at boot " +
			"and exported as BOXER_RUN_ID for child processes (incl. the Rust " +
			"client). Every audit row carries this id so a session's activity " +
			"groups under one runtime-start fact. ADR-0026 §SD12 / 2026-05-12 " +
			"runtime-run amendment.",
		Backend: "runtime/runinfo + runtime/heartbeat",
		Backends: []BackendImpl{
			// runinfo holds the identity; heartbeat is a sibling
			// emitter — collaborators, not alternatives. Modelled as
			// one impl since they always ship together.
			{Id: "runinfo", Display: "runinfo + heartbeat"},
		},
	},
	CapFacts: {
		Id:            CapFacts,
		Display:       "Audit + facts backend",
		SubjectFamily: "(audit backend — not a subject)",
		Description: "Where grants, audit records, app-lifecycle rows and " +
			"heartbeats land — the trail. App state of every kind (persisted " +
			"values, workingsets, column widths) has its own store, " +
			"boxer.persiststate — see the persist capability. " +
			"chstore.NewWithFallback returns a live " +
			"ClickHouse-backed Store when reachable; otherwise " +
			"InMemoryFactsStore. Read paths: the reader interfaces beside " +
			"FactsStoreI (run events, app trail, launch history, log rows).",
		Backend: "runtime/factsstore + runtime/factsstore/chstore",
		// Two true alternatives — the canonical example of the
		// "available vs effective" visual. The carousel picks one at
		// boot via chstore.NewWithFallback.
		Backends: []BackendImpl{
			{Id: "inmem", Display: "InMem"},
			{Id: "chstore", Display: "chstore"},
		},
		// The physical home of every row the chstore backend writes —
		// the ADR-0026 §SD6 leeway table. The in-memory backend keeps
		// the same rows in process memory and never materialises this
		// shape, so the section describes what durability looks like,
		// not what the current backend is doing.
		Schema: &CapSchema{
			Database: factsschema.DatabaseName,
			Table:    factsschema.TableName,
			Load:     loadFactsTableDesc,
		},
	},
	CapBus: {
		Id:            CapBus,
		Display:       "In-proc subject router",
		SubjectFamily: "(all subjects)",
		Description: "inprocbus.Inst routes Publish/Subscribe/Request between " +
			"per-app inprocbus.Client instances minted from Manifest.Caps. M4 " +
			"swaps the in-proc transport for NATS; the BusI surface is stable " +
			"across the swap. Every request lands an audit event on the " +
			"trail via the trail.AsAuditSink sink the host attaches.",
		Backend: "runtime/inprocbus",
		// Matches every app — bus is the universal substrate.
		AppFilter: func(_ app.SubjectFilter) bool { return true },
		// One impl today; M4 lands NATS and that becomes a second
		// entry here (Id: "nats"). The inspector then shows both
		// with whichever the carousel constructed highlighted.
		Backends: []BackendImpl{
			{Id: "inprocbus", Display: "inprocbus"},
		},
	},
	CapFs: {
		Id:            CapFs,
		Display:       "runtime.fs.* Powerbox",
		SubjectFamily: "runtime.fs.dialog.{read|write|bundle|watch}, runtime.fs.handle.{uuid}.{read|close|watch|unwatch|event}",
		Description: "User-mediated filesystem access. Apps publish " +
			"runtime.fs.dialog.read to request a file pick; fsbroker.Service queues " +
			"the request; the picker overlay resolves with a user-selected " +
			"path; the broker mints an opaque handle uuid and augments the " +
			"app's caps with runtime.fs.handle.{uuid}.>. The path is never exposed " +
			"to the app — only the handle subject is. runtime.fs.dialog.watch adds " +
			"streaming directory-change notifications on the conventional " +
			"runtime.fs.handle.{uuid}.event subject; the broker grants Pub+Sub on " +
			"the per-uuid handle pattern so the app can subscribe. Watch " +
			"requests carry an optional WatchRequest.Recursive flag — when " +
			"set, events fire for the entire subtree and Name carries the " +
			"forward-slash relpath under the watch root.",
		Backend: "runtime/fsbroker (inotify primary, poller fallback for inotify-blind FS) + runtime/fsbroker/pickerbridge",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, "runtime.fs.")
		},
		// One Powerbox impl today; the inotify/poller dichotomy lives
		// *inside* fsbroker as a per-watch strategy choice, not as
		// alternative cap-broker implementations. A future "remote-fs"
		// Powerbox (e.g. routing through an SSH agent) would land here
		// as a second entry alongside fsbroker.
		Backends: []BackendImpl{
			{Id: "fsbroker", Display: "fsbroker"},
		},
	},
	CapPersist: {
		Id:            CapPersist,
		Display:       "runtime.persist.* state",
		SubjectFamily: "runtime.persist.{appAlias}.{key}.{get|set|delete}",
		Description: "Per-app key-value cold-state surface. " +
			"persist.NewClient(busC, alias) is the StorageI MountCtx hands to " +
			"every app; the wire subject is runtime.persist.{ownAlias}.{key}.{op}. " +
			"Keys must be a single NATS token (no dots). The windowhost auto- " +
			"injects the runtime.persist.{ownAlias}.> cap when Manifest.PersistedKeys " +
			"is non-empty — apps declare keys, not caps.",
		Backend: "runtime/persist (Service + Client; StoreBackend over boxer.persiststate, MemoryBackend fallback)",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, "runtime.persist.")
		},
		HostInjected: func(m app.Manifest) string {
			if len(m.PersistedKeys) == 0 {
				return ""
			}
			return "runtime.persist." + m.SubjectAlias() + ".>"
		},
		// Two impls: the durable generated store on boxer.persiststate
		// (ADR-0105 D3a) when ClickHouse is reachable, else the in-process
		// memory backend. The carousel reports the resolved one under the
		// same state the System menu shows (App state: stored / in memory only).
		Backends: []BackendImpl{
			{Id: "store", Display: "StoreBackend"},
			{Id: "mem", Display: "MemBackend"},
		},
		// The store backend's own table — the authored persist TableDesc,
		// not a live DESCRIBE — rendered whichever backend is effective,
		// for the same reason the facts section is: it describes what
		// durability looks like.
		Schema: &CapSchema{
			Database: persiststore.DatabaseName,
			Table:    persiststore.TableName,
			Load:     loadPersistTableDesc,
		},
	},
	CapTask: {
		Id:            CapTask,
		Display:       "runtime.task.* background primitive",
		SubjectFamily: "runtime.task.<id>.{created|progress|cancel|done|error}, runtime.task.list.inflight",
		Description: "Cancellable, observable background work over the bus " +
			"(ADR-0038). Apps spawn handles through task.ForApp(MountCtx); the " +
			"API auto-injects OwnerAppId / OwnerTileKey / OwnerRunId so audit " +
			"rows join back to AppLifecycleRow + RuntimeStartRow. " +
			"task.PatternAll (\"runtime.task.>\") is the universal observer subscription; " +
			"task.SubjectListInflight (\"runtime.task.list.inflight\") is a request/reply " +
			"the M3 supervisor serves with a buscodec-encoded snapshot. The " +
			"runtime/task package owns the protocol; runtime/task/supervisor is " +
			"the opt-in audit + heartbeat layer that lands rows in factsstore.",
		Backend: "runtime/task + runtime/task/supervisor",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, "runtime.task.")
		},
		// task and supervisor are co-deployed: the supervisor is the
		// audit hook for the producer surface, not an alternative impl.
		// Modeled as one entry covering both packages, matching how
		// runinfo + heartbeat compose under CapRun.
		Backends: []BackendImpl{
			{Id: "task", Display: "task"},
			{Id: "supervisor", Display: "+supervisor"},
		},
	},
	CapWatchbill: {
		Id:            CapWatchbill,
		Display:       "watchbill durable work",
		SubjectFamily: "runtime.watchbill.job.{enqueue|cancel|retry|get|list} (request/reply), runtime.watchbill.wake, runtime.watchbill.changed",
		Description: "Durable work as rows on one substrate (ADR-0223): a job is a " +
			"row on a store-owned table claimed by one guarded update, every " +
			"transition is an event row, and a running job is a keelson task " +
			"with the job's id, so its progress and cancel are runtime.task.* . An app " +
			"holds the capability by declaring watchbill.ClientCaps() and " +
			"drives it through watchbill.Client — River's five client verbs on " +
			"the bus (ADR-0234), answered by the worker the host runs under " +
			"runtime.watchbill. The worker polls, claims, runs the handlers " +
			"registered in its binary, sweeps abandoned claims by the runtime " +
			"heartbeat, and declares what it drains as a presence row on " +
			"boxer.facts (ADR-0237). The two doorbell subjects carry a job id " +
			"and nothing else: the table is the truth.",
		Backend: "runtime/watchbill + runtime/watchbill/watchbillstore + runtime/watchbill/watchbillpresence",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, "runtime.watchbill.")
		},
		// The worker is the service; the store is the table it writes,
		// with the memory double beside it; presence is the worker's
		// declaration on the facts table.
		Backends: []BackendImpl{
			{Id: "worker", Display: "worker"},
			{Id: "sqlstore", Display: "SqlStore"},
			{Id: "memstore", Display: "MemStore"},
		},
		// The job table, updated in place under the guarded-update rules
		// (recordstore/rowcas); the event table and the presence rows are
		// its siblings and are read through keelson('watchbill_event') and
		// keelson('watchbill_worker').
		Schema: &CapSchema{
			Database: watchbillstore.DatabaseName,
			Table:    watchbillstore.TableNameJob,
			Load:     loadWatchbillTableDesc,
		},
	},
	CapAppState: {
		Id:            CapAppState,
		Display:       "runtime.appstate.* clearing",
		SubjectFamily: "runtime.appstate.{delete|forget} (request/reply)",
		Description: "Clearing what other apps have stored (ADR-0185): delete " +
			"clears one entry — a persisted value, a workingset or a " +
			"column-width override, named as keelson('app_state') shows it — " +
			"and forget clears every entry one app keeps, reporting per kind " +
			"and never stopping at the first failure. A clear is a tombstone, " +
			"not erasure: the trail keeps the superseded rows. An app holds " +
			"the capability by declaring appstate.ClientCaps(), which is not " +
			"sticky, so the broker asks on every Mount; the verbs are " +
			"requests, so every call — refused ones included — lands an " +
			"audit row. The host serves them under runtime.appstate over the " +
			"durable state store and refuses with the reason when there is " +
			"none. Reading is keelson('app_state'); the family has no list " +
			"verb.",
		Backend: "runtime/appstate over runtime/persist (StoreBackend)",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, appstate.SubjectPrefix)
		},
		// One service; the table it clears is the persist state table,
		// whose schema CapPersist already renders.
		Backends: []BackendImpl{
			{Id: "service", Display: "appstate.Service"},
		},
	},
	CapKeelsonQuery: {
		Id:            CapKeelsonQuery,
		Display:       "runtime.keelson.query.* reads",
		SubjectFamily: "runtime.keelson.query.{table} (request/reply)",
		Description: "Reading one introspection table from an app (ADR-0253): " +
			"the statement travels as a request on the table's own subject, " +
			"the host's service holds it to that table — no second table, no " +
			"table function, no mutation — and runs it on the in-process " +
			"engine (ADR-0094 §SD4), which snapshots the provider and " +
			"projects it to the referenced columns. The body comes back in " +
			"the FORMAT the request named. An app holds the capability by " +
			"declaring keelsonquery.ClientCaps(tables...), one sticky grant " +
			"per table, so the broker prompt names exactly what is read; the " +
			"read is a request, so every call lands an audit row with the app " +
			"as sender. The loopback HTTP endpoint stays for SQL consoles and " +
			"external url() joins.",
		Backend: "introspect/keelsonquery over introspectengine (chlocal broker)",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, keelsonquery.SubjectPrefix)
		},
		// The id is not "service": CapAppState's backend already is, and
		// the graph's node ids are one flat space per kind.
		Backends: []BackendImpl{
			{Id: "keelsonquery", Display: "keelsonquery.Service"},
		},
	},
	CapAdhoc: {
		Id:            CapAdhoc,
		Display:       "runtime.adhoc.* ad-hoc datasets",
		SubjectFamily: "runtime.adhoc.{publish|retract|resolve|read} (request/reply), runtime.adhoc.bundle.*, runtime.adhoc.event.*",
		Description: "Handing a table an app computed to SQL without storing it " +
			"(ADR-0240): the app publishes an Arrow stream under an alias, " +
			"the service seals it into a file with no name under a key that " +
			"exists only in the process, and registers it under an " +
			"unguessable handle a keelson() query can name. The dataset lives " +
			"as long as the publishing window unless the publisher says " +
			"otherwise; closing the window retracts it. Publishing is a " +
			"request, so every publish lands an audit row with the app as " +
			"sender; keelson('adhoc') lists what is live.",
		Backend: "runtime/adhocdata over runtime/sealed",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, adhocSubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "adhocdata", Display: "adhocdata.Service"},
		},
	},
	CapLLM: {
		Id:            CapLLM,
		Display:       "runtime.llm.* model inference",
		SubjectFamily: "runtime.llm.{describe|complete}, runtime.llm.retain.complete (request/reply)",
		Description: "Sending text to a model from an app (ADR-0254): describe " +
			"says whether the host offers a model, which one and where it is; " +
			"complete is one chat completion through the host's one client, " +
			"configured once by BOXER_LLM_*. The service is the single point " +
			"where content leaves: a request declares the sensitivity of what " +
			"it was composed from, and confined content (sealed data, " +
			"ADR-0145) is refused unless the endpoint is loopback. A model's " +
			"tool calls come back unexecuted — the app runs them under its " +
			"own grants, so the service never holds a capability the app " +
			"lacks. An app holds the capability by declaring " +
			"llm.ClientCaps(reason), not sticky; the read is a request, so " +
			"every call lands an audit row, and keelson('llm_calls') keeps " +
			"the record of what was asked, at what cost, and how it ended. " +
			"A completion names the journal's request entry written before " +
			"it, or the service refuses it (ADR-0357). " +
			"An app that asks the host to keep its conversations also " +
			"declares llm.RetainCaps(reason) (ADR-0264); the text lands on " +
			"boxer.facts as llmMessage rows only where BOXER_LLM_RETAIN is " +
			"durable.",
		Backend: "runtime/llm over public/llm/openaichat",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, llm.SubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "llm", Display: "llm.Service"},
		},
	},
	CapHTTP: {
		Id:            CapHTTP,
		Display:       "runtime.net.http.fetch.* HTTP egress",
		SubjectFamily: "runtime.net.http.fetch.{destination} (request/reply)",
		Description: "Fetching a URL from an app (ADR-0262): a destination is a " +
			"name the host registers for a set of URL prefixes and the " +
			"transport policy that reaches them — trust, user agent, " +
			"timeout, body cap. An app declares httpegress.ClientCaps per " +
			"destination, sticky; the bus refuses a request on a destination " +
			"the app did not declare, and the service refuses a URL outside " +
			"the destination's prefixes, a redirect that leaves them, and " +
			"confined content (ADR-0145) bound for a destination that is not " +
			"loopback. GET and HEAD only. keelson('http_destinations') lists " +
			"every destination any app could name; keelson('http_calls') " +
			"keeps the record of what was fetched, by whom, and how it ended.",
		Backend: "runtime/httpegress over net/http",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, httpegress.SubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "httpegress", Display: "httpegress.Service"},
		},
	},
	CapAgent: {
		Id:            CapAgent,
		Display:       "runtime.agent.* app operations",
		SubjectFamily: "runtime.agent.{service} (request/reply)",
		Description: "Operating apps on the person's behalf (ADR-0269): an app " +
			"declares the commands and queries it offers in its manifest, " +
			"and a caller — a coordinator running a model's tool loop — " +
			"reaches them only through the host's runtime.agent services. " +
			"describe needs no grant; every call past it is checked against " +
			"a task grant the person approved. keelson('app_operations') " +
			"lists every registered catalog, including those withdrawn at " +
			"registration and why.",
		Backend: "runtime/agent",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, agent.SubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "agent", Display: "agent.Service"},
		},
	},
}

// allCapIdsOrdered returns the canonical render order so the
// inspector picker UI doesn't shuffle entries across frames (Go map
// iteration is randomised).
func allCapIdsOrdered() (ids []CapId) {
	ids = []CapId{CapRun, CapFacts, CapBus, CapFs, CapPersist, CapTask, CapWatchbill, CapAppState, CapKeelsonQuery, CapAdhoc, CapLLM, CapHTTP, CapAgent}
	return
}
