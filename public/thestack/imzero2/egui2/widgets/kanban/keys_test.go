package kanban

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

func TestStepWalksLanesAndSwimlanes(t *testing.T) {
	flat := cells{{{0, 1, 2}, {}, {3}}}
	grouped := cells{{{0}, {1}}, {{}, {}}, {{2, 3}, {}}}
	for _, tc := range []struct {
		name  string
		cells cells
		from  int
		key   keycodes.Code
		want  int
	}{
		{"nothing selected takes the first card", flat, -1, keycodes.ArrowDown, 0},
		{"down", flat, 0, keycodes.ArrowDown, 1},
		{"down at the lane's end stays", flat, 2, keycodes.ArrowDown, 2},
		{"up", flat, 2, keycodes.ArrowUp, 1},
		{"right skips an empty lane and takes its last card", flat, 2, keycodes.ArrowRight, 3},
		{"left goes to the same position", flat, 3, keycodes.ArrowLeft, 0},
		{"right at the board's edge stays", flat, 3, keycodes.ArrowRight, 3},
		{"home", flat, 2, keycodes.Home, 0},
		{"end", flat, 0, keycodes.End, 2},
		{"a page stops at the end", flat, 0, keycodes.PageDown, 2},
		{"and at the start", flat, 2, keycodes.PageUp, 0},
		{"down crosses an empty swimlane", grouped, 0, keycodes.ArrowDown, 2},
		{"up crosses it back", grouped, 2, keycodes.ArrowUp, 0},
		{"right stays in the swimlane", grouped, 2, keycodes.ArrowRight, 2},
	} {
		assert.Equal(t, tc.want, tc.cells.step(tc.from, tc.key), tc.name)
	}
	assert.Equal(t, -1, cells{{{}, {}}}.step(-1, keycodes.ArrowDown), "an empty board has nowhere to go")
}

// ctrl is a captured key's Ctrl bit.
const ctrl uint8 = 2

// press renders the board once with keys captured by its frame.
func press(in Input, keys ...c.CapturedKey) Result {
	sm := c.CurrentApplicationState.StateManager
	sm.ScriptReset()
	in.Ids = c.NewWidgetIdStack()
	Render(in) // the frame that gives the board its key frame
	sm.ScriptCapturedKeys(widgethandle.Make(in.State.keyFrameID), keys)
	in.Ids = c.NewWidgetIdStack()
	res := Render(in)
	sm.ScriptReset()
	return res
}

func TestKeysSelectAndMove(t *testing.T) {
	t.Cleanup(egui2test.Install())
	m := NewModel([]Column{{ID: 1, Title: "A"}, {ID: 2, Title: "B"}},
		[]Card{{ID: 10, ColumnID: 1}, {ID: 11, ColumnID: 1}, {ID: 12, ColumnID: 2}})
	var st State
	st.SetSelected(10)
	in := Input{ScopeKey: "t", Model: m, State: &st}

	res := press(in, c.CapturedKey{Code: keycodes.ArrowDown})
	assert.Equal(t, uint64(11), res.Selected)
	assert.Zero(t, res.Clicked, "a key is not a click")
	assert.Equal(t, uint64(11), st.Selected())

	right := c.CapturedKey{Code: keycodes.ArrowRight, Mods: ctrl}
	in.ReadOnly = true
	assert.Empty(t, press(in, right).Moves, "a read-only board moves nothing")
	in.ReadOnly = false
	res = press(in, right)
	if assert.Len(t, res.Moves, 1) {
		assert.Equal(t, uint64(11), res.Moves[0].CardID)
	}
	assert.Equal(t, []uint64{12, 11}, m.orderIn(2))
	assert.Equal(t, uint64(11), st.Selected(), "the moved card stays selected")

	in.Group = GroupByParent
	assert.Empty(t, press(in, c.CapturedKey{Code: keycodes.ArrowLeft, Mods: ctrl}).Moves,
		"a grouped board selects only")
}
