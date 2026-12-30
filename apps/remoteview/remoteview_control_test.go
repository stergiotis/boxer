package remoteview

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// recorder is a host that notes what it gets, in order.
type recorder struct{ got []any }

func (inst *recorder) Send(events ...*carrierclient.InputEvent) (sent bool) {
	for _, ev := range events {
		inst.got = append(inst.got, ev)
	}
	return true
}

func (inst *recorder) Paste(text string) (sent bool) {
	inst.got = append(inst.got, text)
	return true
}

func (inst *recorder) event(t *testing.T, i int) (ev *carrierclient.InputEvent) {
	t.Helper()
	require.Greater(t, len(inst.got), i)
	ev, ok := inst.got[i].(*carrierclient.InputEvent)
	require.True(t, ok, "%d is a paste", i)
	return ev
}

func TestForwardKeepsTheOrderAndScalesPositions(t *testing.T) {
	to := &recorder{}
	require.True(t, forward(to, []c.InputAreaRow{
		{Kind: c.InputAreaKindFocus, Pressed: true},
		{Kind: c.InputAreaKindMove, X: 10, Y: 20},
		{Kind: c.InputAreaKindButton, X: -5, Y: 20, Button: 1, Pressed: true, Modifiers: 4},
		{Kind: c.InputAreaKindKey, Key: "Enter", Pressed: true, Repeat: true, Modifiers: 1},
		{Kind: c.InputAreaKindText, Text: "é"},
		{Kind: c.InputAreaKindPaste, Text: "pasted"},
		{Kind: c.InputAreaKindWheel, X: 1, Y: -2, Unit: 1, Modifiers: 2},
		{Kind: c.InputAreaKindZoom, X: 1.5},
		{Kind: c.InputAreaKindGone},
	}, 2, 3, true))
	require.Len(t, to.got, 9)
	assert.True(t, to.event(t, 0).GetFocus().GetFocused())
	assert.Equal(t, float32(20), to.event(t, 1).GetMouseMove().GetX())
	assert.Equal(t, float32(60), to.event(t, 1).GetMouseMove().GetY())
	b := to.event(t, 2).GetMouseButton()
	assert.Equal(t, float32(-10), b.GetX(), "a drag may leave the picture")
	assert.Equal(t, uint32(1), b.GetButton())
	assert.Equal(t, uint32(4), b.GetModifiers())
	k := to.event(t, 3).GetKey()
	assert.Equal(t, "Enter", k.GetKey())
	assert.True(t, k.GetPressed() && k.GetRepeat())
	assert.Equal(t, uint32(1), k.GetModifiers())
	assert.Equal(t, "é", to.event(t, 4).GetText().GetText())
	assert.Equal(t, "pasted", to.got[5], "between what was typed around it")
	w := to.event(t, 6).GetMouseWheel()
	assert.Equal(t, float32(-2), w.GetDy())
	assert.Equal(t, uint32(1), w.GetUnit())
	assert.Equal(t, float32(1.5), to.event(t, 7).GetPinchZoom().GetFactor())
	assert.NotNil(t, to.event(t, 8).GetPointerGone())
}

func TestCopyAndCutAreTheirShortcutsAgain(t *testing.T) {
	to := &recorder{}
	forward(to, []c.InputAreaRow{{Kind: c.InputAreaKindCopy}, {Kind: c.InputAreaKindCut}}, 1, 1, false)
	for i, name := range []string{"C", "X"} {
		k := to.event(t, i).GetKey()
		assert.Equal(t, name, k.GetKey())
		assert.True(t, k.GetPressed())
		assert.Equal(t, uint32(modCommand), k.GetModifiers())
	}
}

func TestAPasteStaysWhenItMust(t *testing.T) {
	rows := func(text string) []c.InputAreaRow {
		return []c.InputAreaRow{{Kind: c.InputAreaKindText, Text: "a"}, {Kind: c.InputAreaKindPaste, Text: text}, {Kind: c.InputAreaKindText, Text: "b"}}
	}
	to := &recorder{}
	assert.True(t, forward(to, rows("p"), 1, 1, false), "turned off is no failure")
	assert.Len(t, to.got, 2)
	to = &recorder{}
	assert.False(t, forward(to, rows(strings.Repeat("p", carrierwatch.MaxPaste+1)), 1, 1, true))
	assert.Len(t, to.got, 2, "what was typed still goes")
}

func TestTheClipboardSettingIsReadBack(t *testing.T) {
	for _, v := range allClipboards {
		assert.Equal(t, v, decodeClipboard([]byte(storedClipboards[v])))
		assert.NotEqual(t, "?", v.String())
	}
	assert.Equal(t, clipboardOff, decodeClipboard([]byte("something newer")))
	assert.True(t, clipboardBoth.toHost() && clipboardBoth.fromHost(), "the default")
	assert.True(t, clipboardToHost.toHost() && !clipboardToHost.fromHost())
	assert.True(t, !clipboardFromHost.toHost() && clipboardFromHost.fromHost())
	assert.True(t, !clipboardOff.toHost() && !clipboardOff.fromHost())
}

func TestCopiesFromTheHostFollowTheSettingAndKeepTheNewest(t *testing.T) {
	inst := newApp()
	queue := make(copies, 1)
	inst.fromHost(queue, "one")
	inst.fromHost(queue, "two")
	assert.Equal(t, "two", <-queue)
	inst.fromHost(queue, "")
	for _, v := range []clipboardE{clipboardToHost, clipboardOff} {
		inst.setClipboard(v)
		inst.fromHost(queue, "three")
	}
	assert.Empty(t, queue)
}
