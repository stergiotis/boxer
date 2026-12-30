package widgets

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "cmdwidget",
		Category: "Layout & widgets",
		Title:    icons.PhCommand + " cmdwidget",
		Stage:    [2]float32{640, 320},
		Kind:     registry.DemoKindMixed,
		Description: "widgets/cmdwidget: a menu's items, a menu's setting and toolbar buttons. A command that does not apply " +
			"is greyed and its hover says why in place of what it does. Here all but Refresh need a selected job.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			return &cmdWidgetDemoState{}
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoCmdWidget(ids, state.(*cmdWidgetDemoState))
		},
		SourceFunc: demoCmdWidget,
	})
}

type cmdWidgetDemoState struct {
	selected bool
	follow   bool
	last     string
	given    int
}

var atomsCmdWidgetDemoMenu = c.Atoms().Text("Job").Keep()

func demoCmdWidget(ids *c.WidgetIdStack, st *cmdWidgetDemoState) {
	noJob := cmdwidget.WhyUnless(st.selected, "No job is selected.")
	noFollow := cmdwidget.WhyUnless(st.selected, "Only a selected job's log can be followed.")
	give := func(what string) {
		st.last = what
		st.given++
	}
	for range c.MenuButton(atomsCmdWidgetDemoMenu).KeepIter() {
		for range c.IdScope(ids.PrepareStr("menu")) {
			if cmdwidget.Item(ids.PrepareStr("refresh"), "Refresh").Shortcut("F5").Tip("Read the jobs again").SendResp() {
				give("refresh")
			}
			if cmdwidget.Item(ids.PrepareStr("retry"), "Retry job").Tip("Run the job once more").Why(noJob).SendResp() {
				give("retry")
			}
			c.Separator().Send()
			if cmdwidget.Check(ids.PrepareStr("follow"), "Follow the log", st.follow).Tip("Keep the newest line in view").Why(noFollow).SendResp() {
				st.follow = !st.follow
				give("follow")
			}
		}
	}
	for range c.HorizontalWrapped().KeepIter() {
		if cmdwidget.Button(ids.PrepareStr("select"), "Select or deselect the job").Kind(c.ButtonKindPrimary).SendResp() {
			st.selected = !st.selected
		}
		if cmdwidget.Button(ids.PrepareStr("b-retry"), "Retry").Kind(c.ButtonKindGhost).Tip("Run the job once more").Why(noJob).SendResp() {
			give("retry")
		}
		if cmdwidget.Button(ids.PrepareStr("b-cancel"), "Cancel job").Kind(c.ButtonKindDangerGhost).Tip("Stop the job").Why(noJob).SendResp() {
			give("cancel")
		}
	}
	c.Label("given: " + strconv.Itoa(st.given) + " " + st.last).Send()
}
