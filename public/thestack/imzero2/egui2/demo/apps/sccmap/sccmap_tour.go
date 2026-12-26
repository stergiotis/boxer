// Demo-registry enrollment for the sccmap "Repo code exploration" app
// (ADR-0057). sccmap is a stateful AppI, so each scene registers via the
// Init / RenderStateful pair: Init builds an App bound to the host-supplied
// WidgetIdStack, pins the scene's measures and filters, scans synchronously and
// builds the map; RenderStateful draws the header, the controls and the map at
// a fixed size. The dock and the status row need a window to fill and are left
// to the app's own scene (scenes/sccmap.scene.md).

package sccmap

import (
	"context"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

// sccmapScenes is one entry per registered Demo: a name plus the metric
// selection and toggle state to pin before rendering.
var sccmapScenes = []struct {
	name         string
	title        string
	desc         string
	sizeIdx      int
	colorIdx     int
	includeTests bool
}{
	{
		"sccmap-treemap",
		icons.PhGridNine + " Repo code exploration — treemap",
		"This repository as a treemap: a cell is as large as its lines of code and coloured by its complexity per 100 lines, both written under its name. Tests and generated files are left out.",
		0, 0, false,
	},
	{
		"sccmap-bytes-tests",
		icons.PhGridNine + " Repo code exploration — bytes, tests included",
		"The same map sized by bytes and coloured by the sum of the complexity, with the test files in it.",
		2, 1, true,
	},
}

func init() {
	for _, sc := range sccmapScenes {
		registry.Register(registry.Demo{
			Name:           sc.name,
			Category:       "Tools",
			Title:          sc.title,
			Stage:          [2]float32{1100, 720},
			Flags:          registry.DemoFlagNeedsLargeArea,
			Kind:           registry.DemoKindMixed,
			Description:    sc.desc,
			Init:           makeTourInit(sc.sizeIdx, sc.colorIdx, sc.includeTests),
			RenderStateful: tourRenderStateful,
			SourceFunc:     (*App).Frame,
		})
	}
}

// makeTourInit returns an Init that scans inline, so that a scene has its data
// before the first capture; the window scans in the background. ids is set
// before the map is built, which derives its widget ids from it.
func makeTourInit(sizeIdx, colorIdx int, includeTests bool) func(ids *c.WidgetIdStack) (state any) {
	return func(ids *c.WidgetIdStack) (state any) {
		inst := newApp()
		inst.ids = ids
		inst.sizeMetricIdx = sizeIdx
		inst.colorMetricIdx = colorIdx
		inst.includeTests = includeTests
		// Screenshot harness: scan synchronously so the scene has data at Init
		// time (the interactive app scans on a background job instead). The
		// header box shows "." — the current repo — rather than a
		// machine-specific absolute path that would leak into a committed PNG.
		inst.repoPath = "."
		if d, scanErr := scanScc(context.Background(), inst.repoPath, nil); scanErr == nil {
			inst.data = d
		}
		inst.rebuild()
		state = inst
		return
	}
}

// tourRenderStateful rebinds the App to the host's id stack and draws it.
func tourRenderStateful(ids *c.WidgetIdStack, state any) {
	inst, ok := state.(*App)
	if !ok || inst == nil {
		return
	}
	inst.ids = ids
	inst.renderHeader(tourMapW)
	inst.renderKnobs()
	inst.drawMap(tourMapW, tourMapH)
}

const (
	tourMapW float32 = 1060
	tourMapH float32 = 500
)
