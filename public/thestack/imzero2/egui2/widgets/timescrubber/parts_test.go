package timescrubber

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// A hidden part takes its keys with it; Home and End stay while either of
// the two parts they serve is shown (ADR-0251 §SD10).
func TestAHiddenPartTakesItsKeys(t *testing.T) {
	mask := func(hide PartE) keycodes.Mask { return (&Scrubber{Opts: Options{Hide: hide}}).keyMask() }
	all := keycodes.MaskOf(keycodes.Space, keycodes.ArrowLeft, keycodes.ArrowRight,
		keycodes.Home, keycodes.End, keycodes.PageUp, keycodes.PageDown, keycodes.Delete)
	assert.Equal(t, all, mask(0))
	assert.Equal(t, all&^keycodes.MaskOf(keycodes.Space), mask(PartPlay))
	assert.Equal(t, all&^keycodes.MaskOf(keycodes.Delete), mask(PartRange), "Home and End still step")
	assert.Equal(t, keycodes.MaskOf(keycodes.Space, keycodes.Home, keycodes.End, keycodes.Delete), mask(PartStepping), "Shift+Home and Shift+End still set the range")
	assert.Equal(t, keycodes.MaskOf(keycodes.Space), mask(PartStepping|PartRange))
	assert.Equal(t, keycodes.Mask(0), mask(AllParts))
	assert.Equal(t, all, mask(PartRate|PartMode|PartNow|PartTimeField|PartReadout), "parts without keys take none")
}

// Hiding every part leaves the strip alone: the frame costs fewer messages,
// and hiding the parts of one row only costs fewer still than hiding none.
func TestHiddenPartsAreNotDrawn(t *testing.T) {
	messages, zero, reset := egui2test.InstallCounting()
	t.Cleanup(reset)
	steps := stepsAt(0, 1, 2, 3, 4, 5)
	count := func(opts Options) int {
		opts.NoKeyboard = true
		sc := New(c.NewWidgetIdStack(), "parts", opts)
		sm := c.CurrentApplicationState.StateManager
		sm.ScriptReset()
		sc.Render(sceneW, steps)
		sm.ScriptReset()
		zero()
		sc.Render(sceneW, steps)
		return messages()
	}
	full, transport, readout, none := count(Options{}), count(Options{Hide: transportParts}), count(Options{Hide: PartTimeField | PartReadout}), count(Options{Hide: AllParts})
	assert.Less(t, transport, full, "the transport row is gone")
	assert.Less(t, readout, full, "the readout row is gone")
	assert.Less(t, none, transport)
	assert.Less(t, none, readout)
	compact, compactBare := count(Options{Compact: true}), count(Options{Compact: true, Hide: PartPlay | PartReadout})
	assert.Less(t, compactBare, compact, "the one-line form honours it too")
}

// The host's own controls are drawn once a frame, in the row under the strip
// and also when that row would hold nothing else.
func TestTheHostsControlsLeadTheRow(t *testing.T) {
	t.Cleanup(egui2test.Install())
	steps := stepsAt(0, 1, 2, 3)
	for _, hide := range []PartE{0, transportParts, AllParts} {
		drawn := 0
		sc := New(c.NewWidgetIdStack(), "controls", Options{NoKeyboard: true, Hide: hide, Controls: func() { drawn++ }})
		sc.Render(sceneW, steps)
		assert.Equal(t, 1, drawn, "hide %b", hide)
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	drawn := 0
	sc := New(c.NewWidgetIdStack(), "controls", Options{NoKeyboard: true, Compact: true, Controls: func() { drawn++ }})
	sc.Render(sceneW, steps)
	assert.Zero(t, drawn, "the one-line form has no such row")
}

// With nothing at the position the playhead and the time are left out; a
// click still says where it landed, and a drag shows the playhead it moves.
func TestAnUnplacedStripHasNoPlayhead(t *testing.T) {
	s := newScene(t, stepsAt(0, 1, 2, 3, 4), Options{Unplaced: true})
	assert.False(t, s.sc.placed())
	assert.Empty(t, s.sc.timeText)
	assert.Equal(t, "No time picked", s.sc.readout(s.steps))
	assert.Equal(t, "No time picked", s.sc.compactReadout(s.steps))

	ev := s.frame(c.PrimaryClickedResponseFlags, s.x(3), onBodyY, s.x(3), onBodyY)
	assert.True(t, ev.Settled)
	assert.Equal(t, 3, ev.Step)
	assert.Empty(t, s.sc.timeText, "the host has not placed it")

	s.frame(c.DragStartedResponseFlags|c.DraggedResponseFlags, s.x(1), onBodyY, s.x(1), onBodyY)
	assert.True(t, s.sc.placed(), "the playhead is under the pointer")
	s.frame(c.DragStoppedResponseFlags, s.x(1), onBodyY, s.x(1), onBodyY)
	assert.False(t, s.sc.placed())

	s.sc.Opts.Unplaced = false
	s.frame(0, 0, 0, 0, 0)
	assert.NotEmpty(t, s.sc.timeText)
}

// The now label ends with the strip, over its line where it must.
func TestTheNowLabelStaysOnTheStrip(t *testing.T) {
	x0, over := nowLabelAt(500, 24, 1000)
	assert.Equal(t, float32(503), x0)
	assert.False(t, over)
	x0, over = nowLabelAt(980, 24, 1000)
	assert.Equal(t, float32(976), x0)
	assert.True(t, over)
}

// The key stands left of whatever is at the end of the label row.
func TestTheKeyStandsClear(t *testing.T) {
	at := func(taken ...[2]float32) (float32, bool) { return keyEnd(40, 990, 110, taken) }
	end, ok := at(noSpan)
	assert.True(t, ok)
	assert.Equal(t, float32(990), end)
	end, ok = at([2]float32{960, 962}, [2]float32{975, 1000})
	assert.True(t, ok)
	assert.Equal(t, float32(954), end, "past both, the first met again after the second")
	_, ok = keyEnd(40, 150, 110, [][2]float32{{130, 160}})
	assert.False(t, ok, "no room left")
}

// The key names a cap only while a step has one.
func TestTheKeyNamesWhatIsDrawn(t *testing.T) {
	sc := New(c.NewWidgetIdStack(), "key", Options{ValueName: "rows"})
	nan := float32(math.NaN())
	assert.Equal(t, "Bar rows", sc.keyText([]Step{{Value: 1, Peak: nan}}))
	sc.Opts.ValueUnit = "m/s"
	assert.Equal(t, "Bar rows · cap max · m/s", sc.keyText([]Step{{Value: 1, Peak: nan}, {Value: 1, Peak: 2}}))
}
