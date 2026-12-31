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
	require.Empty(t, forward(to, []c.InputAreaRow{
		{Kind: c.InputAreaKindFocus, Pressed: true},
		{Kind: c.InputAreaKindMove, X: 10, Y: 20},
		{Kind: c.InputAreaKindButton, X: -5, Y: 20, Button: 1, Pressed: true, Modifiers: 4},
		{Kind: c.InputAreaKindKey, Key: "Enter", Pressed: true, Repeat: true, Modifiers: 1},
		{Kind: c.InputAreaKindText, Text: "é"},
		{Kind: c.InputAreaKindPaste, Text: "pasted"},
		{Kind: c.InputAreaKindWheel, X: 1, Y: -2, Unit: 1, Modifiers: 2},
		{Kind: c.InputAreaKindZoom, X: 1.5},
		{Kind: c.InputAreaKindGone},
	}, 2, 3, &hostCopy{}, true))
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
	forward(to, []c.InputAreaRow{{Kind: c.InputAreaKindCopy}, {Kind: c.InputAreaKindCut}}, 1, 1, &hostCopy{}, false)
	for i, name := range []string{"C", "X"} {
		k := to.event(t, i).GetKey()
		assert.Equal(t, name, k.GetKey())
		assert.True(t, k.GetPressed())
		assert.Equal(t, uint32(modCommand), k.GetModifiers())
	}
}

func TestWhatAPasteOnTheHostTakes(t *testing.T) {
	focus := c.InputAreaRow{Kind: c.InputAreaKindFocus, Pressed: true}
	long := strings.Repeat("p", carrierwatch.MaxPaste+1)
	for name, tc := range map[string]struct {
		copied string // on the host, before the rows
		local  string
		toHost bool
		moved  bool // the keyboard, between the copy and the paste
		pasted string
		said   string
	}{
		"the local text":                    {local: "here", toHost: true, pasted: "here"},
		"nothing that may go":               {local: "here", said: noteKept},
		"a copy on the host just now":       {copied: "there", local: "here", toHost: true, pasted: "there"},
		"the same, with the local one kept": {copied: "there", local: "here", pasted: "there"},
		"a copy here may be newer":          {copied: "there", local: "here", toHost: true, moved: true, pasted: "here"},
		"but stays here":                    {copied: "there", local: "here", moved: true, pasted: "there", said: noteOwn},
		"the same text on both":             {copied: "same", local: "same", moved: true, pasted: "same"},
		"too long from here":                {local: long, toHost: true, said: noteTooLong},
		"too long from there":               {copied: long, local: "here", said: noteTooLong},
	} {
		held, to := &hostCopy{}, &recorder{}
		if tc.copied != "" {
			held.copied(tc.copied)
		}
		if tc.moved {
			forward(&recorder{}, []c.InputAreaRow{focus}, 1, 1, held, tc.toHost)
		}
		said := forward(to, []c.InputAreaRow{
			{Kind: c.InputAreaKindText, Text: "a"}, {Kind: c.InputAreaKindPaste, Text: tc.local}, {Kind: c.InputAreaKindText, Text: "b"},
		}, 1, 1, held, tc.toHost)
		assert.Equal(t, tc.said, said, name)
		if tc.pasted == "" {
			assert.Len(t, to.got, 2, "%s: what was typed still goes", name)
			continue
		}
		require.Len(t, to.got, 3, name)
		assert.Equal(t, tc.pasted, to.got[1], name)
	}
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
	queue, held := make(copies, 1), &hostCopy{}
	inst.fromHost(held, queue, "one")
	inst.fromHost(held, queue, "two")
	assert.Equal(t, "two", <-queue)
	inst.fromHost(held, queue, "")
	for _, v := range []clipboardE{clipboardToHost, clipboardOff} {
		inst.setClipboard(v)
		inst.fromHost(held, queue, "three")
	}
	assert.Empty(t, queue)
	text, _ := held.paste("", false)
	assert.Equal(t, "three", text, "a paste on the host still has it")
}
