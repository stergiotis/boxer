package mdedit

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// The source pane's keyboard (ADR-0334 §SD4, M2). Three captures ride the
// editor's TextEdit:
//
//   - Enter, as a plain capture: every newline the reader types reaches Go
//     first, so a list or quote line continues its marker on the next line,
//     an empty item exits the list, and everything else gets the newline it
//     asked for. Shift+Enter is always a bare newline.
//   - Tab, through captureTab: a list line indents, Shift+Tab outdents, and
//     any other line gets the tab character the code editor used to insert.
//   - Ctrl+B / I / K / E as chords (ADR-0177, update of 2026-10-24): the
//     formatting bar's wraps from the keyboard. The letters without the
//     modifier are never captured and type as before.
//   - Ctrl+0..6 as chords: the caret's line becomes a heading of that
//     level, or a paragraph for 0 (mdline.SetHeading).
//
// Each capture is read back one frame after the press and applied before the
// editor re-renders, the same cadence the find field's Enter has. What it
// applies is either a snippet spliced at the caret (insertAtCursor, inside
// the widget's own edit path) or, for the two gestures that rewrite a line
// start, a buffer rebind with the caret moved along — the standing trade
// ADR-0178 M3 records: a rebind is outside egui's undo. Several keys of one
// frame land together as one of the two.

// editorKeyMask is what the source editor captures plainly.
var editorKeyMask = keycodes.MaskOf(keycodes.Enter)

// editorChordMask is what the source editor captures only under the command
// modifier, and editorChords maps each key to the bar action it triggers.
var editorChordMask = keycodes.MaskOf(keycodes.KeyB, keycodes.KeyI, keycodes.KeyK, keycodes.KeyE,
	keycodes.Digit0, keycodes.Digit1, keycodes.Digit2, keycodes.Digit3, keycodes.Digit4, keycodes.Digit5, keycodes.Digit6)

// headingChords maps Ctrl+0..6 to a heading level, 0 a paragraph: the
// caret's line is rewritten through mdline.SetHeading, the same rewrite the
// block editor's chord makes.
var headingChords = map[keycodes.Code]int{
	keycodes.Digit0: 0, keycodes.Digit1: 1, keycodes.Digit2: 2, keycodes.Digit3: 3,
	keycodes.Digit4: 4, keycodes.Digit5: 5, keycodes.Digit6: 6,
}

var editorChords = map[keycodes.Code]string{
	keycodes.KeyB: "bold",
	keycodes.KeyI: "italic",
	keycodes.KeyK: "link",
	keycodes.KeyE: "code",
}

// applyEditorKeys consumes last frame's captures on the source editor. Called
// at the top of renderSource, before the editor is emitted, so a rebind it
// issues lands in the same frame's databinding override.
func (inst *App) applyEditorKeys() {
	if inst.editorFieldId == 0 {
		return
	}
	inst.applyKeys(c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(inst.editorFieldId)))
}

// applyKeys applies the keys captured in one frame, in order. The widget has
// consumed all of them, so none may be left out; each acts on the text and
// caret the one before it left. The outcome lands once: as a snippet when the
// keys only inserted — every insert goes where the last one ended, so they
// join up — and as a rebind when one of them rewrote a line.
func (inst *App) applyKeys(keys []c.CapturedKey) {
	if len(keys) == 0 {
		return
	}
	src := inst.src
	selStart, selEnd := c.UnpackCursorRange(inst.cursor)
	caret, anchor := mdline.CharToByte(src, selStart), mdline.CharToByte(src, selEnd)
	inserted, rewritten := "", false
	for _, k := range keys {
		act := keyAction(src, caret, anchor, k)
		switch {
		case act.Rebind:
			src, caret, rewritten = act.Next, act.Caret, true
		case act.Insert != "":
			lo, hi := min(caret, anchor), max(caret, anchor)
			src, caret = src[:lo]+act.Insert+src[hi:], lo+len(act.Insert)
			inserted += act.Insert
		default:
			continue
		}
		anchor = caret
	}
	switch {
	case rewritten:
		if inst.rebindBuffer(src) {
			inst.requestCaret(caret, caret, true)
		}
	case inserted != "":
		inst.pendingInsert = inserted
	}
}

// keyAction is what one captured key does to src with the caret at caret and
// the selection's other end at anchor, in bytes: a line gesture (mdline), or
// a formatting chord, which does exactly what its bar button would.
func keyAction(src string, caret, anchor int, k c.CapturedKey) (act mdline.Action) {
	switch {
	case k.Code == keycodes.Enter:
		return mdline.Enter(src, caret, k.Shift())
	case k.Code == keycodes.Tab:
		return mdline.Tab(src, caret, k.Shift())
	case !k.Command():
		return
	}
	if level, ok := headingChords[k.Code]; ok {
		return mdline.SetHeading(src, caret, level)
	}
	if name, ok := editorChords[k.Code]; ok {
		act.Insert = mdline.WrapSnippet(src, mdline.Wraps[name], mdline.ByteToChar(src, caret), mdline.ByteToChar(src, anchor))
	}
	return
}
