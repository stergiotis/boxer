package imagescope

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/science/imaging/samples"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// Something that happened brings its tab forward, and never opens a pane the
// person closed; the person's own command opens it.
func TestAClosedSidePaneOpensOnlyWhenAsked(t *testing.T) {
	var l sideLayout
	l.front(sideRegions)
	assert.True(t, l.raising)
	assert.Equal(t, sideRegions, l.raise)

	l = sideLayout{closed: true}
	l.front(sideRegions)
	assert.True(t, l.closed)
	assert.False(t, l.raising)
	l.show(sideDetails)
	assert.False(t, l.closed)
	assert.True(t, l.raising)
	assert.Equal(t, sideDetails, l.raise)
}

// The status row says the newest of the outcomes it is told, and drops it
// when its own source takes it back, not when another does.
func TestTheStatusNoteIsTheNewestOutcome(t *testing.T) {
	at := func(s int) time.Time { return time.Unix(int64(s), 0) }
	var n outcomeNote
	n.step(at(1), [3]string{"opened", "", ""})
	assert.Equal(t, "opened", n.text)
	n.step(at(2), [3]string{"opened", "kept", ""})
	assert.Equal(t, "kept", n.text)
	assert.Equal(t, at(2), n.at)
	n.step(at(3), [3]string{"opened", "kept", ""})
	assert.Equal(t, at(2), n.at, "said again is not new")
	n.step(at(4), [3]string{"", "kept", ""})
	assert.Equal(t, "kept", n.text, "another source's note goes")
	n.step(at(5), [3]string{"", "", ""})
	assert.Empty(t, n.text)
}

// Mark is the tool with which a drag marks a rectangle.
func TestMarkIsATool(t *testing.T) {
	inst := withSample(t, samples.NameSmall)
	t.Cleanup(egui2test.Install())
	assert.Equal(t, "mark", toolMark.String())
	for _, tool := range allTools {
		assert.NotEmpty(t, tool.label(), tool.String())
		assert.NotEmpty(t, toolTips[tool], tool.String())
		inst.setTool(tool)
		assert.NotEmpty(t, inst.toolHint(), tool.String())
		inst.prepareViewer()
		assert.Equal(t, tool == toolMark, inst.viewer.Selecting(), tool.String())
	}
}

// The menus and every tab draw in each state a window can be in: empty,
// with an image, and with a stack.
func TestMenusAndTabsDrawInEveryState(t *testing.T) {
	installed := func(t *testing.T, inst *App) *App {
		t.Cleanup(egui2test.Install())
		return inst
	}
	for name, build := range map[string]func(t *testing.T) *App{
		"empty": func(t *testing.T) *App { return installed(t, testApp(t)) },
		"image": func(t *testing.T) *App { return installed(t, withSample(t, samples.NameColour)) },
		"stack": func(t *testing.T) *App { inst, _ := bandsApp(t); return inst },
	} {
		t.Run(name, func(t *testing.T) {
			inst := build(t)
			sm := c.CurrentApplicationState.StateManager
			mc := app.NewStaticMountContext("test/imagescope", zerolog.Nop(), nil, nil, nil)
			inst.RenderMenus(app.NewStaticFrameContext(mc))
			inst.renderStatusRow()
			if inst.pic != nil {
				inst.renderToolRow()
				for tab := range sideTabCount {
					inst.renderSide(tab)
				}
			}
			require.False(t, typed.HasErrors(), typed.GetError())
			sm.ScriptReset()
		})
	}
}
