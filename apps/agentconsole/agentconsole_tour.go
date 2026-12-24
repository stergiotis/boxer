// Demo-registry enrollment for agentconsole (ADR-0057): the window after a
// grant, with a seeded call log, without window chrome. No host serves
// runtime.agent here — the window is mounted on a static context whose bus
// answers nothing — so the buttons report errors in the note; the picture is
// the seeded state.

package agentconsole

import (
	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/opsdemo"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

// tourRows is the seeded log, oldest first: a query whose result the app
// marked untrusted, a command that applied, a refused command with the
// app's reason, and a capture.
var tourRows = []row{
	{key: "k1", op: "get_state", phase: "completed",
		from: "window 2 · github.com/stergiotis/boxer/apps/opsdemo · get_state", result: shownResult("{\"note\":\"A note both of you can edit.\",\"level\":50}")},
	{key: "k2", op: "set_note", phase: "rendered"},
	{key: "k3", op: "set_level", phase: "refused", reason: "the level is between 0 and 100"},
	{key: "k4", op: "capture svg", phase: "completed", result: "image/svg+xml · 18342 bytes, sealed"},
}

// tourCatalog is what the host would describe of the operations demo, read
// from its manifest.
func tourCatalog() (cat catalog) {
	cat = catalog{app: string(opsdemo.AppId), display: displayOf(opsdemo.AppId), schemas: map[string]string{}, asked: map[string]bool{}, gen: 1}
	m, ok := app.LookupManifest(opsdemo.AppId)
	if !ok || m.Operations == nil {
		return
	}
	for _, o := range m.Operations.Operations {
		if !o.Agents {
			continue
		}
		cat.ops = append(cat.ops, agent.Operation{Name: o.Name, Summary: o.Summary, Class: o.Class.String(), Effect: o.Effect.String()})
		cat.schemas[o.Name], cat.asked[o.Name] = appops.ViewOf(m, o).ArgsSchema, true
	}
	return
}

func init() {
	registry.Register(registry.Demo{
		Name:     "agentconsole-call-log",
		Category: "Runtime",
		Title:    icons.PhTerminalWindow + " Agent console — a call log",
		Stage:    [2]float32{float32(styletokens.SurfaceApp.W), float32(styletokens.SurfaceApp.H)},
		Kind:     registry.DemoKindDX,
		Flags:    registry.DemoFlagNeedsLargeArea,
		Description: "A coordinator driven by hand (ADR-0269): the console holds a task grant over window 2 of the " +
			"operations demo, lists what the demo offers, and has the next call written with its arguments explained. The log " +
			"holds four requests: a query whose result the app marked untrusted, a command that applied, a command the app " +
			"refused, and a capture. The query is selected, so its result is shown attributed and as data.",
		Init:           tourInit,
		RenderStateful: tourRender,
		SourceFunc:     (*App).Frame,
	})
}

// tourInit mounts the console on a static context, which gives it a client
// and a lifetime scope of its own, then seeds the grant and the log.
func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := newApp()
	mc := app.NewStaticMountContext(AppId, zerolog.Nop(), nil, nil, nil)
	mc.SetIds(ids)
	_ = inst.Mount(mc)
	inst.windowKey = "2"
	inst.op, inst.args = "set_level", "{\"level\": 72}"
	inst.grant = agent.Grant{Task: "task-tour", Handle: "tour"}
	inst.granted, inst.cat = 2, tourCatalog()
	for i := range tourRows {
		r := tourRows[i]
		inst.rows = append(inst.rows, &r)
	}
	inst.n, inst.logGen = len(tourRows), 1
	inst.sel = inst.rows[0]
	inst.note = inst.rows[len(inst.rows)-1].line()
	return inst
}

func tourRender(ids *c.WidgetIdStack, state any) {
	inst, ok := state.(*App)
	if !ok || inst == nil {
		return
	}
	inst.ids = ids
	_ = inst.Frame(nil)
}
