package bindings

import (
	"bytes"
	"encoding/binary"
	"iter"

	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
)

// Id returns the widget id stamped on this Frame at construction time,
// suitable for looking up the previous-frame response flags via
// [StateManager.GetResponseByIdRaw]. Used by out-of-package widget
// compositions (e.g. widgets/badge) that emit a Frame and want SendResp
// semantics.
func (inst FrameFluid) Id() uint64 { return inst.id }

// Id returns the widget id stamped on this Window at construction time,
// suitable for binding the title-bar X to a `*bool` via OpenBound +
// [StateManager.AddR10Databinding] (the egui::Window `.open(&mut bool)`
// idiom — see ADR-0026, `feedback_egui_native_affordances`). Mirrors
// [FrameFluid.Id] so out-of-package widget compositions can wire native
// close affordances without reaching into the unexported `id` field.
func (inst WindowFluid) Id() uint64 { return inst.id }

// Id returns the widget id stamped on this TextEdit at construction time.
// Needed by the two ops that address a field rather than being chained onto
// it: [RequestFocus] / [SurrenderFocus], and the R26 capture read-back
// [StateManager.GetCapturedKeys] that .CaptureKeys() feeds (ADR-0214 §SD9's
// launcher keyboard path). Mirrors [FrameFluid.Id].
func (inst TextEditFluid) Id() uint64 { return inst.id }

func (inst ButtonFluid) SendResp() ResponseFlagsE {
	inst.Send()
	return CurrentApplicationState.StateManager.GetResponseByIdRaw(inst.id)
}
func (inst ListRowFluid) SendResp() ResponseFlagsE {
	inst.Send()
	return CurrentApplicationState.StateManager.GetResponseByIdRaw(inst.id)
}
func (inst RadioButtonFluid) SendRespVal(val *bool) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR10Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}
func (inst SliderF64Fluid) SendRespVal(val *float64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9F64Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}
func (inst SliderU64Fluid) SendRespVal(val *uint64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9U64Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}
func (inst SliderI64Fluid) SendRespVal(val *int64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9I64Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}
func (inst CheckboxFluid) SendRespVal(val *bool) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR10Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}

// SendRespVal flushes a labelAtomsLinked and binds `clicked` to its r9_u64
// readout: the index of the link clicked in the frame the label was
// interpreted. A frame without a click writes nothing, so the caller sets
// `clicked` to a no-link value (the markdown renderer uses ^uint64(0)) and
// resets it after each read. The readout lands when that frame's responses
// arrive, so `clicked` must outlive the frame — a field of the retained
// state the label renders from, not a local. Returns the response flags, as
// every SendRespVal does.
func (inst LabelAtomsLinkedFluid) SendRespVal(clicked *uint64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9U64Databinding(id, clicked)
	return s.GetResponseByIdRaw(id)
}
func (inst TextEditFluid) SendRespVal(val *string) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9SDatabinding(id, val)
	return s.GetResponseByIdRaw(id)
}

// SendRespValCursor is [TextEditFluid.SendRespVal] plus the ADR-0130 L3 caret
// channel: the editor's cursor range, packed low=start / high=end as CHAR
// offsets, lands in *cursor. Requires the widget to have opted in via
// .ReportCursor() — without it Rust pushes nothing and *cursor keeps its
// previous value.
//
// Two typed channels on one widget id is not a special case: the r9_s and
// r9_u64 databindings live in separate maps keyed by id, so text and caret
// travel independently. Both carry the usual one-frame lag, and both must be
// re-registered every frame — FFFI databindings reset each Sync.
//
// Use [UnpackCursorRange] to split the value; convert the char offsets to
// bytes against your own copy of the buffer, not against the live one.
func (inst TextEditFluid) SendRespValCursor(val *string, cursor *uint64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9SDatabinding(id, val)
	s.AddR9U64Databinding(id, cursor)
	return s.GetResponseByIdRaw(id)
}

// UnpackCursorRange splits the packed caret value into its sorted char
// offsets. A collapsed caret reports start == end.
func UnpackCursorRange(packed uint64) (start, end int) {
	return int(packed & 0xffff_ffff), int(packed >> 32)
}

// PackCursorRange is the inverse of [UnpackCursorRange], for handing a range
// to [TextEditFluid.SetCursor]. Pass start == end for a collapsed caret.
//
// Offsets are CHAR offsets, the same unit the report carries — convert from
// byte offsets against your own copy of the buffer, never the live one.
// Negatives clamp to zero and each half saturates at 32 bits, which is where
// the wire format ends; Rust clamps again to the buffer it actually holds, so
// a range describing a longer buffer lands at its end rather than out of it.
func PackCursorRange(start, end int) (packed uint64) {
	// uint64, not int: int(0xffff_ffff) overflows where int is 32 bits
	// (TinyGo's wasm targets, GOARCH=386), and there no int exceeds it anyway.
	const half = uint64(0xffff_ffff)
	clamp := func(v int) uint64 {
		if v < 0 {
			return 0
		}
		if uint64(v) > half {
			return half
		}
		return uint64(v)
	}
	if start > end {
		start, end = end, start
	}
	return clamp(start) | clamp(end)<<32
}
func (inst DragValueF64Fluid) SendRespVal(val *float64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9F64Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}
func (inst DragValueU64Fluid) SendRespVal(val *uint64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9U64Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}
func (inst DragValueI64Fluid) SendRespVal(val *int64) ResponseFlagsE {
	inst.Send()
	s := CurrentApplicationState.StateManager
	id := inst.id
	s.AddR9I64Databinding(id, val)
	return s.GetResponseByIdRaw(id)
}
func (inst SelectableLabelFluid) SendResp() ResponseFlagsE {
	inst.Send()
	return CurrentApplicationState.StateManager.GetResponseByIdRaw(inst.id)
}

// Handle returns the runtime-scoped widget handle for the block. Use for
// app-level skip on heavy bodies that should short-circuit when the parent
// is collapsed: `if c.IsBlockSkipped(ch.Handle()) { continue }`.
//
// Reads the previous frame's BLOCK_SKIPPED flag, so it carries the same
// one-frame lag as any r7-derived signal — bodies on the click-to-open
// frame still emit their opcodes (the gate is gone per ADR-0012). The
// short-circuit is a perf hint, not a correctness gate.
func (inst CollapsingHeaderFluid) Handle() widgethandle.WidgetHandle {
	return widgethandle.Make(inst.id)
}
func (inst WindowFluid) Handle() widgethandle.WidgetHandle {
	return widgethandle.Make(inst.id)
}
func (inst ComboBoxFluid) Handle() widgethandle.WidgetHandle {
	return widgethandle.Make(inst.id)
}

// IsBlockSkipped reports whether Rust set BLOCK_SKIPPED on the block in the
// previous frame. Advisory only — see ADR-0012. Bodies emit unconditionally;
// app-level skip is opt-in for callers that want to short-circuit heavy work.
func IsBlockSkipped(h widgethandle.WidgetHandle) bool {
	return CurrentApplicationState.StateManager.GetResponse(h).HasBlockSkipped()
}

// Render captures the two closure bodies as the tooltip's tip and target
// content and sends the hoverUi opcode. The target is rendered in-place
// inside a `ui.scope(...)`; the tip is rendered inside the egui tooltip
// layer when the scope is hovered.
//
//	c.HoverUi().Render(
//	    func() { c.Label("rich tooltip").Send() },
//	    func() { c.Button(ids.PrepareStr("btn"), atoms).Send() },
//	)
func (inst HoverUiFluid) Render(tipBody, targetBody func()) {
	inst.BeginTip(0)
	tipBody()
	inst.EndTip()
	inst.BeginTarget(0)
	targetBody()
	inst.EndTarget()
	inst.Send()
}

// Render captures the two closure bodies as the menu and target content
// and sends the contextMenu opcode. The target renders in place inside a
// `ui.scope(...)`; the menu renders in a popup at the pointer when the
// target is secondary-clicked, and closes on a primary click.
//
//	c.ContextMenu().Render(
//	    func() {
//	        if c.Button(ids.PrepareStr("reset"), resetAtoms).SendResp().HasPrimaryClicked() {
//	            resetWidths()
//	        }
//	    },
//	    func() { c.LabelAtoms(headerAtoms).Send() },
//	)
//
// Unlike a click-sensed Frame, this does not steal clicks from widgets
// drawn inside the target: the overlay it registers senses hover only and
// the secondary click is read from the pointer. A sortable header keeps
// its sort click.
//
// Menu items are ordinary widgets and need their own stable ids. Because
// the popup body only renders while open, ids inside it must not be drawn
// from a per-frame counter — the same id-stability rule every conditional
// body follows.
func (inst ContextMenuFluid) Render(menuBody, targetBody func()) {
	inst.BeginMenu(0)
	menuBody()
	inst.EndMenu()
	inst.BeginTarget(0)
	targetBody()
	inst.EndTarget()
	inst.Send()
}

// CaptureStream yields once; what the body emits goes into buf, as whole
// messages, in place of the window. The bytes are what a host replays off
// the window as a stage (app.FrameContextI.RenderStage, ADR-0417 §SD3):
// the body draws into the root of a context of the stage's size, so it
// emits widgets, not a window. Nothing the body emits is drawn live, and
// no response comes back for it; a widget keeps the state it has by being
// drawn live, in other frames, under the same ids.
func CaptureStream(buf *bytes.Buffer) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		fffi := typed.GetCurrentFffiCapture()
		fffi.BeginCapture(buf, binary.LittleEndian)
		defer fffi.EndCapture()
		yield(functional.NilIteratorValue)
	}
}

// TeeStream yields once; what the body emits is drawn where it stands and
// also kept in buf, as whole messages. It is [CaptureStream] for a body
// that is to be seen while it is taken: the bytes a host replays as a
// stage picture are the bytes this frame draws, so the body is emitted
// once and the picture is of what was on screen.
func TeeStream(buf *bytes.Buffer) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		capture := typed.GetCurrentFffiCapture()
		start := buf.Len()
		capture.BeginCapture(buf, binary.LittleEndian)
		defer func() {
			capture.EndCapture()
			raw := buf.Bytes()[start:]
			if capture.IsCapturing() {
				capture.AppendRawToCapture(raw)
				return
			}
			// At the root: each message goes to the client as it would have.
			for len(raw) >= 4 {
				n := int(binary.LittleEndian.Uint32(raw))
				if n > len(raw)-4 {
					break
				}
				typed.SendEphemeral(raw[4 : 4+n])
				raw = raw[4+n:]
			}
		}()
		yield(functional.NilIteratorValue)
	}
}

// HasPrimaryClicked reports whether the previous frame's interact-sense
// for this TintedScope registered a primary-button click.
//
// senseClick must have been called on the fluid before KeepIter,
// otherwise no response is published and this returns false.
//
// As with all r7-routed responses there is a one-frame delay: the
// click that fires this frame's render is the click the user made
// on the previous frame's geometry.
func (inst TintedScopeFluid) HasPrimaryClicked() bool {
	return CurrentApplicationState.StateManager.GetResponse(
		widgethandle.Make(inst.id),
	).HasPrimaryClicked()
}
