package bindings

import (
	"encoding/binary"
	"iter"
	"math"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
)

// InputAreaKindE says what an input area row reports. The values are the
// client's (rust/imzero2/src/imzero2/input_area.rs, module kind).
type InputAreaKindE uint8

const (
	// InputAreaKindKey is a key going down or up; see Key, Pressed, Repeat and
	// Modifiers.
	InputAreaKindKey InputAreaKindE = 1
	// InputAreaKindText is typed text; see Text.
	InputAreaKindText InputAreaKindE = 2
	// InputAreaKindPaste is the paste shortcut with the local clipboard's text in
	// Text. No key is reported for it.
	InputAreaKindPaste InputAreaKindE = 3
	// InputAreaKindCopy and InputAreaKindCut are the shortcuts, reported in place of
	// their key.
	InputAreaKindCopy InputAreaKindE = 4
	InputAreaKindCut  InputAreaKindE = 5
	// InputAreaKindModifiers says that Modifiers are now held.
	InputAreaKindModifiers InputAreaKindE = 6
	// InputAreaKindMove is the pointer at X, Y.
	InputAreaKindMove InputAreaKindE = 16
	// InputAreaKindButton is a button going down or up at X, Y; see Button,
	// Pressed and Modifiers.
	InputAreaKindButton InputAreaKindE = 17
	// InputAreaKindGone says that the pointer left the area.
	InputAreaKindGone InputAreaKindE = 18
	// InputAreaKindWheel is a step of the wheel, X and Y, in Unit.
	InputAreaKindWheel InputAreaKindE = 19
	// InputAreaKindZoom is a pinch by the factor X.
	InputAreaKindZoom InputAreaKindE = 20
	// InputAreaKindFocus says whether the area has the keyboard: Pressed. Losing
	// it also ends every key and button held; no release follows for them.
	InputAreaKindFocus InputAreaKindE = 32
)

// InputAreaRow is one event over an input area.
type InputAreaRow struct {
	Kind InputAreaKindE
	// Modifiers held, with the bits of the carrier's messages: 1 alt, 2 ctrl,
	// 4 shift, 8 command on a Mac, 16 the platform's command key.
	Modifiers uint8
	Pressed   bool
	Repeat    bool
	// Button counts as egui does: primary, secondary, middle, extra 1 and 2.
	Button uint8
	// Unit of a wheel step: 0 points, 1 lines, 2 pages.
	Unit uint8
	// X and Y are a position in points from the area's top left corner, which
	// lies outside the area during a drag; a wheel step; or a zoom factor.
	X, Y float32
	// Key is egui's name of a key.
	Key  string
	Text string
}

// GetInputAreaRows returns last frame's events over the input area behind the
// handle, in the order they happened. An area that was not drawn reports the
// loss of the keyboard and the pointer, so read the rows also in a frame that
// leaves it out. The slice is valid until the next Sync.
func (inst *StateManager) GetInputAreaRows(h widgethandle.WidgetHandle) []InputAreaRow {
	return inst.r33InputAreas[h.Resolve()]
}

// inputAreaRowSizes is the least number of bytes a row of each kind has.
var inputAreaRowSizes = map[InputAreaKindE]int{
	InputAreaKindKey: 2, InputAreaKindText: 0, InputAreaKindPaste: 0, InputAreaKindCopy: 0, InputAreaKindCut: 0, InputAreaKindModifiers: 1,
	InputAreaKindMove: 8, InputAreaKindButton: 11, InputAreaKindGone: 0, InputAreaKindWheel: 10, InputAreaKindZoom: 4, InputAreaKindFocus: 1,
}

// decodeInputAreaRow reads one row; ok is false for a kind this build does not
// know and for a payload that is too short.
func decodeInputAreaRow(kind uint8, p []byte) (row InputAreaRow, ok bool) {
	f32 := func(at int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(p[at:])) }
	row.Kind = InputAreaKindE(kind)
	if n, known := inputAreaRowSizes[row.Kind]; !known || len(p) < n {
		return InputAreaRow{}, false
	}
	switch row.Kind {
	case InputAreaKindKey:
		row.Pressed, row.Repeat, row.Modifiers, row.Key = p[0]&1 != 0, p[0]&2 != 0, p[1], string(p[2:])
	case InputAreaKindText, InputAreaKindPaste:
		row.Text = string(p)
	case InputAreaKindModifiers:
		row.Modifiers = p[0]
	case InputAreaKindMove:
		row.X, row.Y = f32(0), f32(4)
	case InputAreaKindButton:
		row.X, row.Y, row.Button, row.Pressed, row.Modifiers = f32(0), f32(4), p[8], p[9] != 0, p[10]
	case InputAreaKindWheel:
		row.X, row.Y, row.Unit, row.Modifiers = f32(0), f32(4), p[8], p[9]
	case InputAreaKindZoom:
		row.X = f32(0)
	case InputAreaKindFocus:
		row.Pressed = p[0] != 0
	case InputAreaKindCopy, InputAreaKindCut, InputAreaKindGone:
	}
	return row, true
}

// collectInputAreaRows rebuilds r33InputAreas from one fetch, consuming data
// fully.
func (inst *StateManager) collectInputAreaRows(ids []uint64, kinds []uint8, lens []uint32, data iter.Seq[uint8]) {
	var buf []byte
	for b := range data {
		buf = append(buf, b)
	}
	clear(inst.r33InputAreas)
	at := 0
	for i, id := range ids {
		if i >= len(kinds) || i >= len(lens) {
			break
		}
		end := at + int(lens[i])
		if end > len(buf) {
			break
		}
		if row, ok := decodeInputAreaRow(kinds[i], buf[at:end]); ok {
			inst.r33InputAreas[id] = append(inst.r33InputAreas[id], row)
		}
		at = end
	}
}

// ScriptInputAreaRows sets the rows GetInputAreaRows returns for a widget id,
// for headless tests; ScriptReset clears them.
func (inst *StateManager) ScriptInputAreaRows(id uint64, rows []InputAreaRow) {
	inst.r33InputAreas[id] = rows
}
