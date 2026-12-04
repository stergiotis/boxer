package docheader

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

const sceneKey = "scene"

// scene renders a header with no host behind it, one scripted frame at a
// time.
type scene struct {
	sm  *c.StateManager
	ids *c.WidgetIdStack
}

func newScene(t *testing.T) (s *scene) {
	t.Cleanup(egui2test.Install())
	return &scene{sm: c.CurrentApplicationState.StateManager, ids: c.NewWidgetIdStack()}
}

// handle derives a child's handle the way the widget does, under scope.
func (s *scene) handle(scope string, child string) (h widgethandle.WidgetHandle) {
	for range c.IdScope(s.ids.PrepareStr(scope)) {
		h = widgethandle.Make(s.ids.PrepareStr(child).Derive())
	}
	return
}

// frame plays one frame of in, with the named children of the header
// clicked.
func (s *scene) frame(in Input, clicked ...string) Result {
	s.sm.ScriptReset()
	for _, child := range clicked {
		s.sm.ScriptResponse(s.handle(sceneKey, child), c.PrimaryClickedResponseFlags)
	}
	in.Ids, in.ScopeKey = s.ids, sceneKey
	return Render(in)
}

func TestAnEmptyHeaderDrawsNothingAndReportsNothing(t *testing.T) {
	s := newScene(t)
	require.NotPanics(t, func() {
		assert.Equal(t, Result{}, Render(Input{}), "no id stack")
		assert.Equal(t, Result{}, s.frame(Input{}))
		assert.Equal(t, Result{}, s.frame(Input{Provenance: "samples · report.md"}))
	})
}

func TestAClickIsReportedForTheControlItFellOn(t *testing.T) {
	s := newScene(t)
	full := Input{Provenance: "samples · report.md", BaseTool: "notebook", Definition: true}
	assert.Equal(t, Result{}, s.frame(full))
	assert.Equal(t, Result{ToggleDefinition: true}, s.frame(full, "definition"))
	assert.Equal(t, Result{Open: true}, s.frame(full, "open"))
}

// A hand-over in flight takes no second click, and a control the family
// does not offer reports none.
func TestAControlThatIsNotOfferedTakesNoClick(t *testing.T) {
	s := newScene(t)
	assert.Equal(t, Result{}, s.frame(Input{BaseTool: "play", Opening: true}, "open"))
	assert.Equal(t, Result{}, s.frame(Input{Definition: true}, "open"), "no base tool")
	assert.Equal(t, Result{}, s.frame(Input{BaseTool: "play"}, "definition"), "no definition")
}

func TestTheHandOverIsNamedForItsTool(t *testing.T) {
	assert.Equal(t, "Open in play", OpenLabel("play"))
	assert.Equal(t, "Open in notebook", OpenLabel("notebook"))
}

func TestTheDefinitionDrawsWithAndWithoutADocument(t *testing.T) {
	s := newScene(t)
	doc := markdown.Parse([]byte("---\ntitle: Report\n---\n\n# Report\n\nA sentence.\n"))
	require.NotPanics(t, func() {
		RenderDefinition(DefinitionInput{})
		RenderDefinition(DefinitionInput{Provenance: "samples · report.md", Note: "how to read it"})
		RenderDefinition(DefinitionInput{Provenance: "stored", Doc: markdown.Input{Ids: s.ids, ScopeKey: "doc", Doc: doc}})
	})
}

func TestTheDrawerReportsItsClose(t *testing.T) {
	s := newScene(t)
	drawn := 0
	in := DrawerInput{Ids: s.ids, ScopeKey: sceneKey, Body: func() { drawn++ }}
	s.sm.ScriptReset()
	assert.False(t, RenderDrawer(in).Close)
	assert.Equal(t, 1, drawn)

	s.sm.ScriptReset()
	// The close button stands inside the panel, whose id scopes it.
	var closeHandle widgethandle.WidgetHandle
	for range c.IdScope(s.ids.PrepareStr(sceneKey)) {
		for range c.IdScope(s.ids.PrepareStr("panel")) {
			closeHandle = widgethandle.Make(s.ids.PrepareStr("close").Derive())
		}
	}
	s.sm.ScriptResponse(closeHandle, c.PrimaryClickedResponseFlags)
	assert.True(t, RenderDrawer(in).Close)

	s.sm.ScriptReset()
	require.NotPanics(t, func() {
		assert.False(t, RenderDrawer(DrawerInput{}).Close, "no id stack")
		assert.False(t, RenderDrawer(DrawerInput{Ids: s.ids}).Close, "no body")
	})
}
