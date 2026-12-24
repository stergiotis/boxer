package imzrt

import (
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConforms runs the conformance kit (apptest, ADR-0396 §8): the manifest
// registers as it is, the help book is sound and names every operation and
// resource, an instance serves the declared catalog, and the window mounts,
// draws two frames headless with no id used twice, and unmounts.
func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, manifest.Id)
	apptest.HelpNamesCatalog(t, manifest.Id)
	apptest.CatalogNotWithdrawn(t, app.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, app.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}

// TestEveryPanelAndMenuDraws: the window's rows, panels and menus over a
// measured sample, live and frozen, use no id twice.
func TestEveryPanelAndMenuDraws(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	t.Cleanup(func() { c.OnIdViolation(prev) })
	s := opsFixture(t)
	s.tick()
	s.tick()
	require.NotNil(t, s.Latest())
	inst := newApp()
	inst.ids = c.NewWidgetIdStack()
	for _, frozen := range []bool{false, false, true} {
		s.Pause(frozen)
		for _, sc := range imzrtScenes {
			c.CurrentApplicationState.StateManager.ScriptReset()
			inst.renderTourScene(s.Latest(), s, sc.scene)
			inst.RenderMenus(nil)
		}
	}
	assert.Empty(t, violations)
}

// TestIntervalChoicesAreTheSamplers: every interval the menu offers is one the
// sampler keeps as it is.
func TestIntervalChoicesAreTheSamplers(t *testing.T) {
	s := opsFixture(t)
	for _, d := range intervalChoices {
		s.SetInterval(d)
		assert.Equal(t, d, s.Interval())
	}
}
