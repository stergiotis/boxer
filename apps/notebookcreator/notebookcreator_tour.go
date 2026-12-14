package notebookcreator

// notebookcreator_tour.go enrols one scene into the imzero2 demo registry
// (ADR-0057, keelson-app A8) so the central TestDriver captures the
// window's own parts: the status row and the revision list with a diff.
// The scene builds a draft of three revisions with no mount behind it, so
// it is deterministic and reaches no server; the Notebook tab, which is
// the notebook window's pane and needs a mount, says so instead of
// drawing. Screenshot scaffolding only.

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

// tourTexts are the scene's revisions, oldest first.
var tourTexts = [...]struct{ note, text string }{
	{"the records", "```sql\nSELECT region, count() AS orders FROM shop.orders GROUP BY region\n```\n\n^by-region\n"},
	{"a heading and a table", "# Orders by region\n\n```sql table\nSELECT region, orders FROM by_region\n```\n\n```sql\nSELECT region, count() AS orders FROM shop.orders GROUP BY region\n```\n\n^by-region\n"},
	{"sorted, with a chart", "# Orders by region\n\n```sql chart\nSELECT region AS x, orders FROM by_region\n```\n\n```sql\nSELECT region, count() AS orders FROM shop.orders GROUP BY region ORDER BY orders DESC\n```\n\n^by-region\n"},
}

func init() {
	registry.Register(registry.Demo{
		Name:     "notebookcreator-revisions",
		Category: "UX",
		Title:    icons.PhNotePencil + " Notebook creator — a draft's revisions",
		Stage:    [2]float32{760, 560},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindMixed,
		Description: "The window an agent writes a notebook in, without its notebook pane: the status row with the " +
			"draft's phase, name and size, and the Revisions tab with one revision opened on what it changed. " +
			"In the live window the text is written through the operations catalog by a chat the window was " +
			"shared with, and the Notebook tab draws it and runs its records.",
		Init:           tourInit,
		RenderStateful: tourRender,
		SourceFunc:     (*App).renderRevisions,
	})
}

func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := newApp()
	inst.ids = ids
	inst.d.name = "orders-by-region"
	for i, r := range tourTexts {
		// The times are fixed so the scene draws the same every run.
		if _, _, err := inst.d.commit(r.text, revSourceAgent, "task:tour", r.note); err != nil {
			return inst
		}
		inst.d.revs[i].AtMs = 1765700000000 + int64(i)*90_000
	}
	inst.view, inst.raise, inst.selected = viewRevisions, true, len(tourTexts)
	return inst
}

func tourRender(ids *c.WidgetIdStack, state any) {
	if inst, ok := state.(*App); ok && inst != nil {
		inst.ids = ids
		inst.renderBody(nil)
	}
}
