package capinspector

// capinspector_tour.go enrols the diagram into the imzero2 demo registry
// (ADR-0057), so the TestDriver captures it in the widgets tour. The tour's
// stage is a plain Ui and not a window, so a scene does not drive App.Frame: it
// selects one capability, seeds the backends a host would have reported, and
// draws the page's head and the diagram.

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

// capTourScenes is one entry per registered Demo: a stable name plus the cap to
// pin selected before rendering. facts (chstore vs InMem) shows the canonical
// available-vs-effective backend pair; task shows a second two-backend cap from
// a different position in the layout.
var capTourScenes = []struct {
	name  string
	capId CapId
	title string
	desc  string
}{
	{"capinspector-facts", CapFacts, icons.PhPlug + " capability inspector: facts store",
		"The wiring diagram on the layeredgraph widget (ADR-0069): the App over one card per capability, its " +
			"backends as rows, in a grid as wide as the pane. The facts store is selected; of its two backends " +
			"the running one is marked."},
	{"capinspector-task", CapTask, icons.PhPlug + " capability inspector: background tasks",
		"The same diagram with the background tasks selected, a card at another place of the grid."},
}

func init() {
	for _, sc := range capTourScenes {
		registry.Register(registry.Demo{
			Name:           sc.name,
			Category:       "Runtime",
			Title:          sc.title,
			Stage:          [2]float32{1040, 700},
			Flags:          registry.DemoFlagNeedsLargeArea,
			Kind:           registry.DemoKindUX,
			Description:    sc.desc,
			Init:           makeCapTourInit(sc.capId),
			RenderStateful: capTourRenderStateful,
			SourceFunc:     (*App).renderGraph,
		})
	}
}

// capTourState holds the inspector App instance bound to this scene plus the
// cap it pins selected each frame (Init runs for every Demo at setup, so the
// last writer would win there — pinning per-frame keeps each scene honest).
type capTourState struct {
	app   *App
	capId CapId
}

// makeCapTourInit seeds the effective backends and builds an inspector App with
// the scene's cap pre-selected. seedTourBackends is idempotent, so running it
// for every Demo's Init is harmless.
func makeCapTourInit(capId CapId) func(ids *c.WidgetIdStack) (state any) {
	return func(ids *c.WidgetIdStack) (state any) {
		seedTourBackends()
		inst := newApp()
		inst.ids = ids
		inst.selectedCap = capId
		return &capTourState{app: inst, capId: capId}
	}
}

func capTourRenderStateful(ids *c.WidgetIdStack, state any) {
	st, ok := state.(*capTourState)
	if !ok || st == nil {
		return
	}
	seedTourBackends()
	inst := st.app
	// Bind the tour-provided id stack onto the App each frame. The TestDriver has
	// already scoped it (testdriver.go) before calling RenderStateful — the same
	// role the host salt plays for App.Frame live — so we render on it directly,
	// with no Reset() or instance-salt scope of our own.
	inst.ids = ids
	inst.selectedCap = st.capId
	spec, ok := Registry[inst.selectedCap]
	if !ok {
		return
	}
	inst.renderHead(spec)
	inst.renderArchLegend()
	inst.renderGraph(spec)
}

// seedTourBackends marks one effective backend per cap, mirroring the carousel's
// boot-time SetActiveBackend calls (capinspector_active_backends.go) so the diagram
// shows them running.
func seedTourBackends() {
	SetActiveBackend(CapRun, "runinfo")
	SetActiveBackend(CapFacts, "chstore")
	SetActiveBackend(CapBus, "inprocbus")
	SetActiveBackend(CapFs, "fsbroker")
	SetActiveBackend(CapPersist, "store")
	SetActiveBackend(CapTask, "task")
	SetActiveBackend(CapWatchbill, "worker")
	SetActiveBackend(CapAppState, "service")
	SetActiveBackend(CapKeelsonQuery, "keelsonquery")
	SetActiveBackend(CapAdhoc, "adhocdata")
	SetActiveBackend(CapLLM, "llm")
	SetActiveBackend(CapHTTP, "httpegress")
	SetActiveBackend(CapStream, "streamegress")
	SetActiveBackend(CapAgent, "agent")
}
