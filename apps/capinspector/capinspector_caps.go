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
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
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
	// the capability that clears state other apps stored, declared in
	// Manifest.Caps and audited per request.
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
	// CapStream is connections to named endpoints (ADR-0447): the grant an
	// app holds per endpoint or protocol, and the service that dials.
	CapStream CapId = "stream"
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
// The diagram draws every one that ships, with the running one marked.
type BackendImpl struct {
	// Id is the stable identifier the carousel uses with
	// SetActiveBackend. Short and lower-case (e.g. "chstore", "inmem").
	Id string
	// Display is its name in the code, a row of the diagram's card.
	Display string
	// State is how the capability stands while this backend runs, in words.
	State string
	// Lossy, when set, is what is lost with this backend: the window shows
	// the state as a warning, with this beside it.
	Lossy string
}

// CapSchema is the durable table a capability's backend writes into:
// the ClickHouse coordinates plus a loader for the authored leeway
// schema, which the inspector renders with the schemaview widget
// (ADR-0075). Nil on caps whose backend owns no table — the bus / fs /
// task caps land their audit trail in the facts table rather than
// carrying one of their own.
type CapSchema struct {
	// Database / Table are the CH coordinates the backend writes to.
	// Nothing here connects to them.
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

// CapSpec describes one capability: what the window says of it, and how to
// find the apps that use it in the app registry.
type CapSpec struct {
	// Id is one of the Cap* constants above.
	Id CapId
	// Display is its name in the list, the page and the diagram; the
	// System menu uses the same word where it has an item for it.
	Display string
	// Purpose is the one sentence under the name: what it does for a person.
	Purpose string
	// SubjectFamily is the subject patterns it answers on; "" where it is
	// not reached by a subject.
	SubjectFamily string
	// Backend names the packages and types that implement it.
	Backend string
	// Everyone, when set, is why no list of apps is shown: every app has
	// the capability without declaring it.
	Everyone string
	// AppFilter says whether a declared subject belongs to this capability;
	// nil where apps declare none.
	AppFilter func(filter app.SubjectFilter) bool
	// HostInjected is the subject pattern the window host grants an app for
	// another field of its manifest (PersistedKeys); "" for none.
	HostInjected func(m app.Manifest) string
	// Needs is what its service cannot start without, said where it does not
	// run; "" where nothing outside the program is needed.
	Needs string
	// Schema is the table its backend writes; nil when it owns none.
	Schema *CapSchema
	// Backends are the implementations that ship, at least one. The host
	// says which of them runs through SetActiveBackend.
	Backends []BackendImpl
}

// backend is the one that runs in this session; ok is false when none does.
func (inst CapSpec) backend() (b BackendImpl, ok bool) {
	id := ActiveBackend(inst.Id)
	for _, b = range inst.Backends {
		if b.Id == id {
			return b, true
		}
	}
	return BackendImpl{}, false
}

// Registry holds every capability. A new one is added here, to groups, and
// with a text in caps/<id>.md.
var Registry = map[CapId]CapSpec{
	CapRun: {
		Id:       CapRun,
		Display:  "Run identity",
		Purpose:  "Names this run of the program, so everything it records can be found again as one session.",
		Everyone: "Every app has it without asking: each row an app leaves behind carries the run it came from.",
		Backend:  "runtime/runinfo + runtime/heartbeat",
		Backends: []BackendImpl{
			// runinfo holds the identity; heartbeat is a sibling
			// emitter — collaborators, not alternatives. Modelled as
			// one impl since they always ship together.
			{Id: "runinfo", Display: "runinfo + heartbeat", State: "Running"},
		},
	},
	CapFacts: {
		Id:       CapFacts,
		Display:  "Facts store",
		Purpose:  "Keeps the record of what happened: what was granted and asked for, and which windows were open when.",
		Everyone: "No app asks for it: the runtime writes down what every app was granted, what it requested and when its windows opened.",
		Backend:  "runtime/factsstore + runtime/factsstore/chstore",
		// Two true alternatives — the canonical example of the
		// "available vs effective" visual. The carousel picks one at
		// boot via chstore.NewWithFallback.
		Backends: []BackendImpl{
			{Id: "inmem", Display: "InMem", State: "In memory only", Lossy: "ClickHouse did not answer at start, and what is not written there is lost when the program ends."},
			{Id: "chstore", Display: "chstore", State: "Stored in ClickHouse"},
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
		Display:       "Message bus",
		SubjectFamily: ">",
		Purpose:       "Carries every request between apps and services, and refuses the ones an app did not declare.",
		Everyone:      "Every app uses it: whatever an app asks of the runtime or of another app is a message on it.",
		Backend:       "runtime/inprocbus",
		// One impl today; M4 lands NATS and that becomes a second
		// entry here (Id: "nats"). The inspector then shows both
		// with whichever the carousel constructed highlighted.
		Backends: []BackendImpl{
			{Id: "inprocbus", Display: "inprocbus", State: "Running"},
		},
	},
	CapFs: {
		Id:            CapFs,
		Display:       "File access",
		SubjectFamily: "runtime.fs.dialog.{read|write|watch}, runtime.fs.handle.{uuid}.{read|write|close|watch|unwatch|event}",
		Purpose:       "Lets an app read and write the files a person picks, without giving it the disk.",
		Backend:       "runtime/fsbroker (inotify primary, poller fallback for inotify-blind FS) + runtime/fsbroker/pickerbridge",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, "runtime.fs.")
		},
		// One Powerbox impl today; the inotify/poller dichotomy lives
		// *inside* fsbroker as a per-watch strategy choice, not as
		// alternative cap-broker implementations. A future "remote-fs"
		// Powerbox (e.g. routing through an SSH agent) would land here
		// as a second entry alongside fsbroker.
		Backends: []BackendImpl{
			{Id: "fsbroker", Display: "fsbroker", State: "Running"},
		},
	},
	CapPersist: {
		Id:            CapPersist,
		Display:       "App state",
		SubjectFamily: "runtime.persist.{appAlias}.{key}.{get|set|delete}",
		Purpose:       "Keeps an app's settings and drafts from one session to the next.",
		Backend:       "runtime/persist (Service + Client; StoreBackend over boxer.persiststate, MemoryBackend fallback)",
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
			{Id: "store", Display: "StoreBackend", State: "Stored in ClickHouse"},
			{Id: "mem", Display: "MemBackend", State: "In memory only", Lossy: "No ClickHouse table is behind it, so what apps keep is lost when the program ends."},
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
		Display:       "Background tasks",
		SubjectFamily: "runtime.task.<id>.{created|progress|cancel|done|error}, runtime.task.list.inflight",
		Purpose:       "Runs work beside the window, with progress to look at and a way to cancel it.",
		Backend:       "runtime/task + runtime/task/supervisor",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, "runtime.task.")
		},
		// task and supervisor are co-deployed: the supervisor is the
		// audit hook for the producer surface, not an alternative impl.
		// Modeled as one entry covering both packages, matching how
		// runinfo + heartbeat compose under CapRun.
		Backends: []BackendImpl{
			{Id: "task", Display: "task", State: "Running"},
			{Id: "supervisor", Display: "+supervisor", State: "Running"},
		},
	},
	CapWatchbill: {
		Id:            CapWatchbill,
		Display:       "Durable jobs",
		SubjectFamily: "runtime.watchbill.job.{enqueue|cancel|retry|get|list} (request/reply), runtime.watchbill.wake, runtime.watchbill.changed",
		Purpose:       "Runs work that outlives the window and the program: it is queued, retried and recorded.",
		Backend:       "runtime/watchbill + runtime/watchbill/watchbillstore + runtime/watchbill/watchbillpresence",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, "runtime.watchbill.")
		},
		Needs: "It needs ClickHouse, where the queue is a table.",
		// The worker is the service; the store is the table it writes,
		// with the memory double beside it; presence is the worker's
		// declaration on the facts table.
		Backends: []BackendImpl{
			{Id: "worker", Display: "worker", State: "Running"},
			{Id: "sqlstore", Display: "SqlStore", State: "Running"},
			{Id: "memstore", Display: "MemStore", State: "Running"},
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
		Display:       "Clearing app state",
		SubjectFamily: "runtime.appstate.{delete|forget} (request/reply)",
		Purpose:       "Deletes what apps have stored, one entry or everything one app keeps.",
		Backend:       "runtime/appstate over runtime/persist (StoreBackend)",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, appstate.SubjectPrefix)
		},
		// One service; the table it clears is the persist state table,
		// whose schema CapPersist already renders.
		Backends: []BackendImpl{
			{Id: "service", Display: "appstate.Service", State: "Running"},
		},
	},
	CapKeelsonQuery: {
		Id:            CapKeelsonQuery,
		Display:       "Runtime tables",
		SubjectFamily: "runtime.keelson.query.{table} (request/reply)",
		Purpose:       "Lets an app read the tables the runtime keeps about itself, one grant per table.",
		Backend:       "introspect/keelsonquery over introspectengine (chlocal broker)",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, keelsonquery.SubjectPrefix)
		},
		// The id is not "service": CapAppState's backend already is, and
		// the graph's node ids are one flat space per kind.
		Backends: []BackendImpl{
			{Id: "keelsonquery", Display: "keelsonquery.Service", State: "Running"},
		},
	},
	CapAdhoc: {
		Id:            CapAdhoc,
		Display:       "Data sets",
		SubjectFamily: "runtime.adhoc.{publish|retract|resolve|read} (request/reply), runtime.adhoc.bundle.*, runtime.adhoc.event.*",
		Purpose:       "Hands a table one app computed to another, without storing it.",
		Backend:       "runtime/adhocdata over runtime/sealed",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, adhocSubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "adhocdata", Display: "adhocdata.Service", State: "Running"},
		},
	},
	CapLLM: {
		Id:            CapLLM,
		Display:       "Language models",
		SubjectFamily: "runtime.llm.{describe|complete}, runtime.llm.retain.complete (request/reply)",
		Purpose:       "Sends text to the language model this host is set up with, and decides what may leave.",
		Backend:       "runtime/llm over public/llm/openaichat",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, llm.SubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "llm", Display: "llm.Service", State: "Running"},
		},
	},
	CapHTTP: {
		Id:            CapHTTP,
		Display:       "Web requests",
		SubjectFamily: "runtime.net.http.fetch.{destination} (request/reply)",
		Purpose:       "Fetches from the web, only from the destinations an app declared by name.",
		Backend:       "runtime/httpegress over net/http",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, httpegress.SubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "httpegress", Display: "httpegress.Service", State: "Running"},
		},
	},
	CapStream: {
		Id:            CapStream,
		Display:       "Connections",
		SubjectFamily: "runtime.net.stream.open.{protocol}.{endpoint} (request/reply)",
		Purpose:       "Opens connections to hosts this deployment names, also over SSH, for the apps that declared them.",
		Backend:       "runtime/streamegress over net and ssh",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, streamegress.SubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "streamegress", Display: "streamegress.Service", State: "Running"},
		},
	},
	CapAgent: {
		Id:            CapAgent,
		Display:       "App operations",
		SubjectFamily: "runtime.agent.{service} (request/reply)",
		Purpose:       "Lets the model work in windows the person shares with it, within what the person approved.",
		Backend:       "runtime/agent",
		AppFilter: func(f app.SubjectFilter) bool {
			return strings.HasPrefix(f.Pattern, agent.SubjectPrefix)
		},
		Backends: []BackendImpl{
			{Id: "agent", Display: "agent.Service", State: "Running"},
		},
	},
}

// Group is one heading of the list, named for what its capabilities are for.
type Group struct {
	Title string
	Caps  []CapId
}

// groups is the list in the order it is drawn: what apps keep and hand on
// first, the runtime's own parts last.
func groups() []Group {
	return []Group{
		{Title: "Data", Caps: []CapId{CapPersist, CapAdhoc, CapFacts, CapKeelsonQuery, CapAppState}},
		{Title: "Files", Caps: []CapId{CapFs}},
		{Title: "Work", Caps: []CapId{CapTask, CapWatchbill}},
		{Title: "Models and network", Caps: []CapId{CapLLM, CapHTTP, CapStream}},
		{Title: "Runtime", Caps: []CapId{CapBus, CapAgent, CapRun}},
	}
}

// allCapIdsOrdered is every capability in the order of the list.
func allCapIdsOrdered() (ids []CapId) {
	for _, g := range groups() {
		ids = append(ids, g.Caps...)
	}
	return
}
