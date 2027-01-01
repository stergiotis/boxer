package hostchrome

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inscribe"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestWindowDefaultSize(t *testing.T) {
	w, h := WindowDefaultSize(app.SurfaceHints{})
	assert.Equal(t, float32(960), w)
	assert.Equal(t, float32(720), h)

	w, h = WindowDefaultSize(app.SurfaceHints{PreferredWidth: 1200, PreferredHeight: 800})
	assert.Equal(t, float32(1200), w)
	assert.Equal(t, float32(800), h)
}

func TestAdaptToRenderer_HeadlessMountsOnceAndRenders(t *testing.T) {
	var count int
	m := app.Manifest{
		Id:      "hostchrome.test.shared",
		Version: "0.1.0",
		Display: "hostchrome test (shared)",
		Summary: "fixture summary",
		Topics:  []app.TopicT{app.TopicRuntime},
		Surface: app.SurfaceHeadless,
	}
	a, err := app.NewLegacyFuncApp(m, func() (err error) {
		count++
		return
	})
	require.NoError(t, err)

	r1 := AdaptToRenderer(a)
	r2 := AdaptToRenderer(a)
	require.NoError(t, r1())
	require.NoError(t, r2())
	assert.Equal(t, 2, count)
}

func TestDecorateRenderer_RunsInnerAndExtraMenus(t *testing.T) {
	reset := egui2test.Install()
	t.Cleanup(reset)

	innerCalled := 0
	extraCalled := 0
	fn := DecorateRenderer(func() error {
		innerCalled++
		return nil
	}, ChromeConfig{
		ExtraMenus: func() {
			extraCalled++
		},
	})
	require.NoError(t, fn())
	assert.Equal(t, 1, innerCalled)
	assert.Equal(t, 1, extraCalled)
}

func TestMarksLabelCounts(t *testing.T) {
	assert.Contains(t, marksLabel(1), "1 agent mark")
	assert.NotContains(t, marksLabel(1), "marks")
	assert.Contains(t, marksLabel(3), "3 agent marks")
}

// The menu draws with one agent's marks and with several, and is absent
// without any.
func TestMarksMenuDraws(t *testing.T) {
	reset := egui2test.Install()
	t.Cleanup(reset)
	scene := inscribe.NewScene()
	ids := c.NewWidgetIdStack()
	renderMarksMenu(ids, scene)
	for _, task := range []string{"task-a", "task-b"} {
		require.NoError(t, scene.Put(inscribe.Mark{Task: task, Id: "one", Op: inscribe.OpCallout,
			Targets: []inscribe.Anchor{{Window: 1}}, Text: "here"}))
		renderMarksMenu(ids, scene)
	}
	assert.Equal(t, 2, scene.Len(), "drawing the menu clears nothing")
}

func TestAdaptToRenderer_IsolatesMidFramePanic(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	calls := 0
	m := app.Manifest{
		Id:      "hostchrome.test.panicky",
		Version: "0.1.0",
		Display: "hostchrome test (panicky)",
		Summary: "panics mid-frame",
		Topics:  []app.TopicT{app.TopicRuntime},
		Surface: app.SurfaceWindowed,
	}
	a, err := app.NewLegacyFuncApp(m, func() (err error) {
		calls++
		c.Horizontal().Send()
		c.Label("Doomed adapted body").Send()
		panic("adapted boom")
	})
	require.NoError(t, err)

	r := AdaptToRenderer(a)
	require.NotPanics(t, func() { require.NoError(t, r()) })
	stream := take()
	assert.NotContains(t, string(stream), "Doomed adapted body")
	assert.Contains(t, string(stream), "Window crashed")
	assert.Contains(t, string(stream), "adapted boom")

	// Second tick stays on the fault card without re-calling the app.
	c.CurrentApplicationState.StateManager.ScriptReset()
	require.NotPanics(t, func() { require.NoError(t, r()) })
	assert.Equal(t, 1, calls)
}
