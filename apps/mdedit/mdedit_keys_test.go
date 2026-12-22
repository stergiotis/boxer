package mdedit

import (
	"testing"

	"github.com/stretchr/testify/assert"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// key is a captured press of code with the modifiers mods.
func key(code keycodes.Code, mods keycodes.Mods) c.CapturedKey {
	return c.CapturedKey{Code: code, Mods: uint8(mods)}
}

// at is a window holding src with the caret on the char offset, or the
// selection between two.
func at(src string, start, stop int) *App {
	return &App{src: src, cursor: c.PackCursorRange(start, stop)}
}

// The line gestures themselves are mdline's and tested there; these pin the
// app's side of the wiring — what reaches the widget as a snippet and what
// becomes a rebind with a caret request.
func TestApplyKeys_OneKey(t *testing.T) {
	for _, tc := range []struct {
		name   string
		inst   *App
		key    c.CapturedKey
		insert string
		src    string // "" is untouched, no rebind
		caret  int
	}{
		{"enter continues a list", at("- one\n- two", 11, 11), key(keycodes.Enter, 0), "\n- ", "", 0},
		{"shift enter is a newline", at("- one", 5, 5), key(keycodes.Enter, keycodes.ModShift), "\n", "", 0},
		{"enter exits an empty item", at("- one\n- ", 8, 8), key(keycodes.Enter, 0), "", "- one\n", 6},
		{"tab indents a list", at("- one", 5, 5), key(keycodes.Tab, 0), "", "\t- one", 6},
		{"tab in prose", at("prose", 5, 5), key(keycodes.Tab, 0), "\t", "", 0},
		{"heading", at("para\n\nmore", 2, 2), key(keycodes.Digit2, keycodes.ModCommand), "", "## para\n\nmore", 5},
		{"heading leaves a list item", at("- item", 3, 3), key(keycodes.Digit1, keycodes.ModCommand), "", "", 0},
		{"bold wraps the selection", at("Über uns", 8, 5), key(keycodes.KeyB, keycodes.ModCommand), "**uns**", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.inst.src
			tc.inst.applyKeys([]c.CapturedKey{tc.key})
			assert.Equal(t, tc.insert, tc.inst.pendingInsert)
			if tc.src == "" {
				assert.False(t, tc.inst.rebindSrc)
				assert.Equal(t, before, tc.inst.src)
				return
			}
			assert.True(t, tc.inst.rebindSrc)
			assert.Equal(t, tc.src, tc.inst.src)
			assert.Equal(t, caretRequest{Start: tc.caret, Stop: tc.caret, Focus: true}, tc.inst.pendingCaret)
		})
	}
}

// Every key captured in a frame counts, each on what the last one left.
func TestApplyKeys_SeveralInOneFrame(t *testing.T) {
	enter, tab := key(keycodes.Enter, 0), key(keycodes.Tab, 0)

	inst := at("prose", 5, 5)
	inst.applyKeys([]c.CapturedKey{enter, enter, tab})
	assert.Equal(t, "\n\n\t", inst.pendingInsert, "inserts join up and stay in the widget's undo")
	assert.False(t, inst.rebindSrc)

	inst = at("- one", 5, 5)
	inst.applyKeys([]c.CapturedKey{enter, enter})
	assert.Empty(t, inst.pendingInsert)
	assert.Equal(t, "- one\n", inst.src, "the second leaves the list the first continued")
	assert.Equal(t, 6, inst.pendingCaret.Start)

	inst = at("- one", 5, 5)
	inst.applyKeys([]c.CapturedKey{enter, tab})
	assert.Equal(t, "- one\n\t- ", inst.src)
	assert.Equal(t, 9, inst.pendingCaret.Start)

	inst = at("a selected b", 2, 10)
	inst.applyKeys([]c.CapturedKey{key(keycodes.KeyB, keycodes.ModCommand), enter})
	assert.Equal(t, "**selected**\n", inst.pendingInsert, "the selection is replaced once")
}
