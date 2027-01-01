package bindings

import (
	"iter"
	"math"

	"github.com/stergiotis/boxer/public/containers"
	"github.com/stergiotis/boxer/public/containers/ragged"
	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/metrics"
)

// EtPrefetchValue is the per-table visible range reported by egui_table's
// prepare() callback on the previous frame. Available to Go with a
// one-frame lag — callers should have a sensible fallback (e.g. "emit
// everything") for the first frame after a table is shown.
//
// The effective visible column set is {0..NumStickyCols) ∪ [ColBegin..ColEnd).
// Columns before NumStickyCols are always visible regardless of horizontal
// scroll position; the ColBegin/End range covers the non-sticky window.
type EtPrefetchValue struct {
	RowBegin      uint64
	RowEnd        uint64
	ColBegin      uint32
	ColEnd        uint32
	NumStickyCols uint32
}

// EtColWidthsValue is the per-table column widths egui_table settled on
// after reconciling stored state, the user's drag, and its own
// grow-to-fit pass (ADR-0151 §SD4). Pushed only by tables that called
// ApplyWidths, and available with the same one-frame lag as
// EtPrefetchValue — the read happens during the previous frame's Rust
// render and is drained at end-of-frame Sync.
//
// Widths is owned by the state manager and reused across frames; a caller
// that needs to keep it past the current frame must copy it.
type EtColWidthsValue struct {
	Widths []float32
}

// R14, the single-slot canvas-pointer register, is retired. Every
// paintCanvas in a frame wrote it in turn, so a reader got whichever
// canvas rendered last — and with the same app open in two windows,
// the other window's. Read [StateManager.GetCanvasCursor] (R24, keyed
// by canvas id, drag-stable, carries modifiers) and the widget's own
// r7 response for the click.

// ScrollDeltaValue is the cached payload of the R16 scroll-delta drain.
// Smoothed scroll-wheel delta from egui's InputState for the previous
// frame. Positive Y = scroll up, positive X = scroll right; both in egui
// logical pixels. Use for pan/zoom gestures inside custom-drawn canvases.
type ScrollDeltaValue struct {
	X float32
	Y float32
}

// CanvasWheelValue is the cached payload of the R23 canvas-wheel drain
// (ADR-0140): the scroll/zoom a paintCanvas captured last frame while the
// pointer was over it, via .CaptureScroll() / .CaptureZoom(). ScrollX/ScrollY
// are in egui logical pixels (X+ = right, Y+ = up); Zoom is a multiplicative
// factor (1.0 = no change). HoverX/HoverY are the pointer relative to the
// canvas origin at capture time — the zoom anchor, scoped to this canvas so it
// does not depend on the single-slot global canvas pointer. Absent (the canvas
// did not own the wheel this frame) reads as the identity: {0, 0, 1, NaN, NaN}.
type CanvasWheelValue struct {
	ScrollX float32
	ScrollY float32
	Zoom    float32
	HoverX  float32
	HoverY  float32
}

// nilCanvasWheel is the value returned for a canvas that did not own the wheel
// last frame: no scroll, identity zoom, no hover anchor.
var nilCanvasWheel = CanvasWheelValue{
	Zoom:   1.0,
	HoverX: float32(math.NaN()),
	HoverY: float32(math.NaN()),
}

// CanvasCursorValue is one R24 canvas-pointer row: the canvas's screen
// origin plus the pointer in canvas-relative coordinates (NaN when the
// pointer is neither over the canvas nor dragging it). Per canvas id —
// unlike the R14 pointer it replaced (retired 2026-08-04), which was one
// slot that the frame's last canvas won. PosX/PosY are drag-stable
// (interact_pointer_pos first), so a drag keeps reporting positions after
// the pointer crosses the canvas edge. One-frame lag like every register.
type CanvasCursorValue struct {
	OriginX float32
	OriginY float32
	PosX    float32
	PosY    float32
	// Mods is the modifier state carried with the row (bit0 shift,
	// bit1 ctrl, bit2 alt, bit3 command). On a sense region's
	// drag-started frame it comes from the press event itself, so a
	// modifier pressed and released within one batched frame is still
	// seen; otherwise it is the frame-end state.
	Mods uint8
}

// CanvasCursorValue modifier accessors.
func (v CanvasCursorValue) Shift() bool   { return v.Mods&1 != 0 }
func (v CanvasCursorValue) Ctrl() bool    { return v.Mods&2 != 0 }
func (v CanvasCursorValue) Alt() bool     { return v.Mods&4 != 0 }
func (v CanvasCursorValue) Command() bool { return v.Mods&8 != 0 }

// TextRectsValue is one R28 row: what a textEdit that asked with
// .ReportCursorRects() laid out last frame, in screen points. Primary and
// Secondary are the two ends of egui's cursor range as caret rectangles —
// one glyph row tall, zero wide — primary being the end the person moved,
// so a selection keeps its direction; Text is the laid-out text and Clip
// the part of it the widget shows. Row is the primary caret's row and Rows
// the row count, so an edge-row test needs no geometry. A caret egui never
// placed (the editor was never focused) reports the text's end. One-frame
// lag like every register.
type TextRectsValue struct {
	Primary, Secondary, Text, Clip UiRectValue
	Row, Rows                      uint32
}

// CapturedKey is one R26 key-capture row (ADR-0177 SD6): a key a widget
// declared in its `.CaptureKeys()` mask, pressed while that widget had focus,
// and CONSUMED from egui's queue so nothing else acts on it.
//
// An event, not a state. A widget can see several in one frame (key repeat, or
// a fast typist), which is why GetCapturedKeys returns a slice rather than the
// single value the other per-id registers hold. The slice is empty on any frame
// with no key events — there is no "still held" reading here. A widget that
// wants held-key behaviour asks for releases with `.CaptureKeyEdges()` and
// folds the edges (ADR-0279 §SD1); a key released after the widget lost focus
// is not reported, so losing focus is the widget's cue that every key is up.
type CapturedKey struct {
	Code keycodes.Code
	// Mods is the modifier state at the moment of the press (bit0 shift,
	// bit1 ctrl, bit2 alt, bit3 command). The mask matches on the key ALONE
	// (SD5), so Shift+Down arrives as Down with Shift set rather than being
	// missed — read this to tell the two apart.
	Mods uint8
	// Edges is the event's edge byte (ADR-0279 §SD1): bit 0 set for a press,
	// clear for a release, bit 1 set for an auto-repeat press. Releases arrive
	// only for a Frame that called .CaptureKeyEdges().
	Edges uint8
}

// CapturedKey edge accessors.
func (v CapturedKey) Down() bool   { return v.Edges&1 != 0 }
func (v CapturedKey) Up() bool     { return v.Edges&1 == 0 }
func (v CapturedKey) Repeat() bool { return v.Edges&2 != 0 }

// CapturedKey modifier accessors.
func (v CapturedKey) Shift() bool   { return v.Mods&1 != 0 }
func (v CapturedKey) Ctrl() bool    { return v.Mods&2 != 0 }
func (v CapturedKey) Alt() bool     { return v.Mods&4 != 0 }
func (v CapturedKey) Command() bool { return v.Mods&8 != 0 }

// ModifiersValue is the cached payload of the R17 modifiers drain.
// Modifier-key state from egui's InputState for the previous frame.
// Command is the platform-native primary modifier (Cmd on macOS, Ctrl
// elsewhere); prefer it for OS-convention shortcuts. Ctrl and MacCmd
// are the raw physical keys.
type ModifiersValue struct {
	Alt     bool
	Ctrl    bool
	Shift   bool
	MacCmd  bool
	Command bool
}

// ZoomDeltaValue is the cached payload of the R19 zoom-delta drain.
// Multiplicative zoom factor from egui's combined gesture detection
// (Ctrl+scroll, touchpad pinch, +/- keyboard). 1.0 = no change,
// >1.0 = zoom in, <1.0 = zoom out. Use instead of reading
// ScrollDelta + Modifiers because egui consumes Ctrl+scroll before it
// reaches smooth_scroll_delta.
type ZoomDeltaValue struct {
	Zoom float32
}

// PointerValue is the cached payload of the R20 pointer drain. X/Y are
// the most-recent observed pointer position in egui logical pixels
// (viewport-relative top-left origin). Valid is false until the pointer
// has been seen at least once (headless runs, freshly-opened viewport,
// first frame); X/Y are NaN in that case. Use for click-anchored popups,
// contextual menus, or any "open near the pointer" affordance that
// doesn't have a canvas / plot to anchor to.
type PointerValue struct {
	X     float32
	Y     float32
	Valid bool
}

// UiRectValue is one row of the R21 ui-rect drain — a viewport-absolute
// snapshot of ui.min_rect() taken by a captureUiRect op. Used by the
// bezier-connector affordance (and any future cross-scope affordance) to
// thread one Ui scope's screen rect into another scope's render code.
// One-frame lag, like every other capture/fetch pair in this file.
type UiRectValue struct {
	MinX float32
	MinY float32
	MaxX float32
	MaxY float32
}

// WindowGeomValue is one row of the R27 window drain: an egui::Window's
// outer rect as laid out last frame, in logical points with a viewport
// top-left origin, its stacking rank (larger is further front, 0 unknown),
// whether its body was collapsed, and the outer size its content needed as
// laid out (NeedW/NeedH). Need exceeds the rect where the content overflowed
// the body — after a WindowPlace, by how much the placed size fell short.
// It is not an intrinsic minimum: content that stretches to fill the body
// needs exactly what it was given.
type WindowGeomValue struct {
	MinX, MinY, MaxX, MaxY float32
	NeedW, NeedH           float32
	Z                      uint32
	Collapsed              bool
}

type StateManager struct {
	// pixelsPerPoint is fetchPixelsPerPoint's last answer (GetPixelsPerPoint).
	pixelsPerPoint float32

	responseFlags        *containers.BinarySearchGrowingKV[uint64, ResponseFlagsE]
	r10Databinds         *containers.BinarySearchGrowingKV[uint64, *bool]
	r9F64Databinds       *containers.BinarySearchGrowingKV[uint64, *float64]
	r9U64Databinds       *containers.BinarySearchGrowingKV[uint64, *uint64]
	r9I64Databinds       *containers.BinarySearchGrowingKV[uint64, *int64]
	r9SDatabinds         *containers.BinarySearchGrowingKV[uint64, *string]
	etPrefetch           *containers.BinarySearchGrowingKV[uint64, EtPrefetchValue]
	etPrefetchLastSeen   map[uint64]uint64
	etColWidths          *containers.BinarySearchGrowingKV[uint64, EtColWidthsValue]
	etColWidthsLastSeen  map[uint64]uint64
	overriddenBindingIds *containers.HashSet[uint64]
	fetcher              *Fetcher
	syncCount            uint64

	// Per-frame inline-fetcher caches. Drained by Sync at frame-end and
	// read by widget code on the following frame via the Get* methods.
	// Pre-M3 these were fetched inline during render; that violated the
	// "fetchers run only at frame end" convention and deadlocked when
	// the render scope was inside a deferred-block capture (e.g. a
	// dock.Tab body).
	r16ScrollDelta ScrollDeltaValue
	r17Modifiers   ModifiersValue
	r19ZoomDelta   ZoomDeltaValue
	r20Pointer     PointerValue
	r21UiRects     map[uint64]UiRectValue
	r27Windows     map[uint64]WindowGeomValue
	r27WorkArea    UiRectValue
	// captureWanted issues fetchCaptureResult at the next Sync; the reply
	// waits in captureResult for TakeCaptureResult (ADR-0281 §SD5).
	captureWanted   bool
	captureResult   CaptureResultValue
	captureResultOk bool
	// r23CanvasWheel holds LAST frame's per-canvas wheel captures (ADR-0140),
	// keyed by canvas widget id. Rebuilt each Sync; read via GetCanvasWheel.
	r23CanvasWheel map[uint64]CanvasWheelValue
	// r24CanvasPointers holds LAST frame's per-canvas pointer rows (ADR-0149
	// M1), keyed by canvas widget id. Rebuilt each Sync; read via
	// GetCanvasCursor.
	r24CanvasPointers map[uint64]CanvasCursorValue
	// r26KeyCaptures holds LAST frame's captured key events (ADR-0177 SD6),
	// grouped by capturing widget id. Rebuilt each Sync; read via
	// GetCapturedKeys. Backing arrays are reused across frames, so a caller
	// that needs to keep a slice past the next Sync must copy it.
	r26KeyCaptures map[uint64][]CapturedKey
	// r28TextRects holds LAST frame's cursor geometry rows (ADR-0130,
	// reportCursorRects), keyed by textEdit id. Rebuilt each Sync; read via
	// GetTextRects.
	r28TextRects map[uint64]TextRectsValue
	// r29Console holds LAST frame's console rows (ADR-0359 SD3), grouped by
	// console widget id, each widget's rows in the order it produced them.
	// Rebuilt each Sync; read via GetConsoleRows.
	r29Console map[uint64][]ConsoleRow

	// r33InputAreas holds LAST frame's input area rows (ADR-0446 SD1), grouped
	// by area id, each area's rows in the order they happened. Rebuilt each
	// Sync; read via GetInputAreaRows.
	r33InputAreas map[uint64][]InputAreaRow
	// r22StarvedTextures holds LAST frame's starved-texture report: ids the
	// host interpreted with no pixels and no usable cache entry (a send-once
	// upload lost to a discarded hidden-tab buffer, or an idle-LRU eviction).
	// Per-frame set, replaced each Sync. Senders consult TextureStarved (the
	// ImageVersionTracker does so via PixelsToSendFor) and re-ship.
	r22StarvedTextures map[uint64]struct{}
	// f1KeyPressed mirrors the per-frame fetchF1KeyPressed drain. True
	// exactly once per physical F1 press (egui's consume_key removes
	// the event from the input queue so other widgets in the same
	// frame don't also react). The carousel's decorateRenderer polls
	// this via GetF1KeyPressed and opens HelpHost on true; widgets
	// inside an app should NOT poll, since they'd race the carousel
	// for the same consumed event.
	f1KeyPressed bool
	// f2KeyPressed mirrors the per-frame fetchF2KeyPressed drain — the
	// launcher shortcut (ADR-0214 §SD9), the same contract as F1 one key over.
	// The shell chrome polls it via GetF2KeyPressed and opens-or-raises the
	// launcher; apps must not poll it, for the reason spelled out on
	// GetF1KeyPressed.
	f2KeyPressed bool
	// f8KeyPressed mirrors the per-frame fetchF8KeyPressed drain — "next by
	// weight" in the person's queue (ADR-0324), the same contract as F1.
	f8KeyPressed bool
	// commandEnter mirrors the per-frame fetchCommandEnterPressed drain: the
	// Ctrl/Cmd+Enter and Ctrl/Cmd+Shift+Enter "submit" pair, each true exactly
	// once per physical press and never both. Read via
	// GetCommandEnterPressed. Unlike F1 this is not a runtime binding — no
	// chrome-level consumer exists — and every poller in a frame sees the
	// same press, so an app consumer gates on its window being the shell's
	// active one (app.FrameContextI.WindowFocused); see GetCommandEnterPressed for the
	// contract.
	commandEnter      bool
	commandEnterShift bool
	// shellChords mirrors the per-frame fetchShellChords drain (ADR-0346
	// §SD5): the bit set of the shell's Alt chords pressed since the last
	// Sync, over keycodes.ShellChords' bits. The window host is its one
	// poller, as the chrome is for F1; apps must not poll it.
	shellChords uint64

	// Transactional staging buffers for RunIsolated: while staging is true,
	// databinding registrations and overrides accumulate here and either flush
	// on CommitStaging or drop cleanly on RollbackStaging without touching
	// bindings registered by earlier windows or the host chrome.
	staging         bool
	stagedR10       []stagedBinding[bool]
	stagedR9F64     []stagedBinding[float64]
	stagedR9U64     []stagedBinding[uint64]
	stagedR9I64     []stagedBinding[int64]
	stagedR9S       []stagedBinding[string]
	stagedOverrides []uint64
}

type stagedBinding[V any] struct {
	id  uint64
	ptr *V
}

func NewStateManager() *StateManager {
	return &StateManager{
		responseFlags:        containers.NewBinarySearchGrowingKVOrdered[uint64, ResponseFlagsE](1024),
		r10Databinds:         containers.NewBinarySearchGrowingKVOrdered[uint64, *bool](128),
		r9F64Databinds:       containers.NewBinarySearchGrowingKVOrdered[uint64, *float64](128),
		r9U64Databinds:       containers.NewBinarySearchGrowingKVOrdered[uint64, *uint64](128),
		r9I64Databinds:       containers.NewBinarySearchGrowingKVOrdered[uint64, *int64](128),
		r9SDatabinds:         containers.NewBinarySearchGrowingKVOrdered[uint64, *string](128),
		etPrefetch:           containers.NewBinarySearchGrowingKVOrdered[uint64, EtPrefetchValue](16),
		etPrefetchLastSeen:   make(map[uint64]uint64, 16),
		etColWidths:          containers.NewBinarySearchGrowingKVOrdered[uint64, EtColWidthsValue](8),
		etColWidthsLastSeen:  make(map[uint64]uint64, 8),
		overriddenBindingIds: containers.NewHashSet[uint64](128),
		fetcher:              NewFetcher(),
		r21UiRects:           make(map[uint64]UiRectValue, 8),
		r27Windows:           make(map[uint64]WindowGeomValue, 8),
		r23CanvasWheel:       make(map[uint64]CanvasWheelValue, 8),
		r24CanvasPointers:    make(map[uint64]CanvasCursorValue, 8),
		r26KeyCaptures:       make(map[uint64][]CapturedKey, 4),
		r28TextRects:         make(map[uint64]TextRectsValue, 8),
		r29Console:           make(map[uint64][]ConsoleRow, 2),
		r33InputAreas:        make(map[uint64][]InputAreaRow, 2),
		r22StarvedTextures:   make(map[uint64]struct{}, 8),
	}
}

// GetScrollDelta returns last frame's R16 smoothed scroll-wheel delta.
// Values are in egui logical pixels; X positive = scroll right, Y positive
// = scroll up.
//
// This is the whole-Context global: it is UNSCOPED (every reader in a frame
// sees the same value, regardless of which widget the pointer is over) and
// NON-CONSUMING. For a canvas that should own the wheel only while hovered —
// and fence egui-native ScrollAreas out of the same gesture — prefer
// [StateManager.GetCanvasWheel] with a paintCanvas .CaptureScroll() (ADR-0140).
// Reserve this for a genuine whole-viewport scroll reader.
func (inst *StateManager) GetScrollDelta() ScrollDeltaValue {
	return inst.r16ScrollDelta
}

// GetModifiers returns last frame's R17 modifier-key state. Prefer
// Command over Ctrl when implementing OS-convention shortcuts (it maps
// to Cmd on macOS, Ctrl elsewhere).
func (inst *StateManager) GetModifiers() ModifiersValue {
	return inst.r17Modifiers
}

// GetZoomDelta returns last frame's R19 multiplicative zoom factor from
// egui's combined gesture detection. 1.0 = no change. Prefer this over
// reading scroll + modifiers for zoom because Ctrl+scroll is consumed
// by egui before reaching smooth_scroll_delta.
//
// Whole-Context global (unscoped, non-consuming): any hovered canvas in the
// frame sees the same value. For per-canvas zoom ownership — so a gesture over
// one canvas does not also zoom a sibling — prefer [StateManager.GetCanvasWheel]
// with a paintCanvas .CaptureZoom() (ADR-0140).
func (inst *StateManager) GetZoomDelta() ZoomDeltaValue {
	return inst.r19ZoomDelta
}

// GetF1KeyPressed reports whether the user pressed F1 between this
// frame's Sync and the previous one. egui's consume_key has already
// removed the event from the input queue, and the value here is
// per-frame state every reader sees alike — so a global key binding
// is only sane in one of two consumer shapes:
//
//   - a PROCESS-SINGLETON consumer, which is what F1 has: the host
//     chrome (DecorateRenderer) polls it and opens-or-raises HelpHost.
//     Apps must not poll it too — they would act on the same press.
//   - a PER-INSTANCE consumer gated on the shell's active window
//     (the app.FrameContextI.WindowFocused capability), which is what Ctrl+Enter has
//     — see [StateManager.GetCommandEnterPressed]. Without the gate,
//     one press fans out into every open instance of the app.
//
// Apps that need help-focused affordances expose their own buttons /
// shortcuts on top of [app.OpenRef] rather than polling this.
func (inst *StateManager) GetF1KeyPressed() (pressed bool) {
	pressed = inst.f1KeyPressed
	return
}

// GetF2KeyPressed reports whether the user pressed F2 between this frame's
// Sync and the previous one — the launcher shortcut (ADR-0214 §SD9).
//
// The consumer shape is F1's, and for F1's reason: one process-singleton
// poller in the host chrome, which opens-or-raises the launcher. An app that
// polled it too would act on the same consumed press.
func (inst *StateManager) GetF2KeyPressed() (pressed bool) {
	pressed = inst.f2KeyPressed
	return
}

// GetF8KeyPressed reports whether the user pressed F8 between this frame's
// Sync and the previous one — "next by weight" in the person's queue
// (ADR-0324). One poller, in the host chrome, as for F1.
func (inst *StateManager) GetF8KeyPressed() (pressed bool) {
	pressed = inst.f8KeyPressed
	return
}

// GetCommandEnterPressed reports whether the user pressed Ctrl+Enter
// (Cmd+Enter on macOS) or Ctrl+Shift+Enter between this frame's Sync
// and the previous one — the conventional "submit what I am editing"
// pair. The two are mutually exclusive: the modified form is consumed
// first, so a press with Shift down never also reports as plain.
//
// egui's consume_key has already removed the event, so as with
// [StateManager.GetF1KeyPressed] this is the single opportunity to
// react. The value is per-frame state every reader sees alike — with
// the app open in more than one shell window, every instance's poll
// observes the same press, so a consumer must gate on whether ITS
// window is the shell's active one (the app.FrameContextI.WindowFocused frame-context
// capability; absent capability = single-surface host = focused).
// play's claimRunChord is the reference consumer — one press ran a
// query in every open playground before that gate existed. A focused
// TextEdit does not compete for the chord: egui acts on Enter only
// through its return_key, which requires no modifiers.
func (inst *StateManager) GetCommandEnterPressed() (pressed bool, shiftPressed bool) {
	return inst.commandEnter, inst.commandEnterShift
}

// GetShellChords reports the shell's chords pressed between this frame's
// Sync and the previous one (ADR-0346 §SD5), as a bit set over
// keycodes.ShellChords' bits; keycodes.ShellChordBit.Has reads one. egui's
// queue no longer holds the events, so as with [StateManager.GetF1KeyPressed]
// this is the single opportunity to react, and the consumer shape is F1's:
// one process-singleton poller, the window host.
func (inst *StateManager) GetShellChords() (chords uint64) {
	chords = inst.shellChords
	return
}

// GetWindowGeom returns last frame's R27 geometry for the egui::Window
// identified by the given handle. ok is false for a window that was not
// shown last frame (closed, or opened this frame).
func (inst *StateManager) GetWindowGeom(h widgethandle.WidgetHandle) (v WindowGeomValue, ok bool) {
	v, ok = inst.r27Windows[h.Resolve()]
	return
}

// GetWindowWorkArea returns the desktop rect the shell's panels left free
// last frame — the rect a maximized window fills and window arrangements
// lay out into. ok is false on a frame that showed no egui::Window.
func (inst *StateManager) GetWindowWorkArea() (v UiRectValue, ok bool) {
	v = inst.r27WorkArea
	ok = !math.IsNaN(float64(v.MinX)) && v.MaxX > v.MinX && v.MaxY > v.MinY
	return
}

// GetUiRect returns last frame's R21 captured ui.min_rect for the given
// seq, plus whether a capture for that seq landed. Callers stamp a Ui
// scope via [c.CaptureUiRect](seq) inside that scope; one frame later
// the rect is readable here. Used by the bezier-connector affordance to
// learn the inspector window's viewport-absolute rect without exposing a
// per-widget rect query.
//
// Semantics worth knowing:
//   - The rect is ui.min_rect (bbox of widgets placed so far). Inside a
//     c.Window body, that's the WINDOW'S CONTENT AREA — title bar and
//     frame padding are NOT included. Use this for "where the window
//     content meets the world" anchoring; for outer-window framing,
//     query egui's stored area rect directly (no API exposed yet).
//   - For a Horizontal layout the rect captured after widget N is the
//     cumulative bbox of widgets 0..=N. Right edge = N's right edge,
//     vertical span = the row's full height. The Horizontal must not
//     wrap or the bottom-right widget's coords will leak in.
//   - One-frame lag: a capture this frame is readable next frame.
//     Frame 1 returns ok=false.
func (inst *StateManager) GetUiRect(seq uint64) (v UiRectValue, ok bool) {
	v, ok = inst.r21UiRects[seq]
	return
}

// GetCanvasWheel returns last frame's R23 wheel capture for the paintCanvas
// identified by the given handle (ADR-0140) — the scroll/zoom that canvas owned
// while the pointer was over it, having opted in via .CaptureScroll() /
// .CaptureZoom(). A canvas that did not own the wheel (pointer elsewhere, or no
// opt-in) reads as the identity {0, 0, 1, NaN, NaN}, so callers can act
// unconditionally: Zoom==1 and ScrollX/Y==0 mean "no gesture for me". Because
// capture is gated on egui's own contains_pointer() hit-test, exactly one
// canvas owns a given gesture — a sibling canvas or a wrapping ScrollArea will
// not also see it. One-frame lag, like every register here.
func (inst *StateManager) GetCanvasWheel(h widgethandle.WidgetHandle) CanvasWheelValue {
	if v, ok := inst.r23CanvasWheel[h.Resolve()]; ok {
		return v
	}
	return nilCanvasWheel
}

// GetCanvasCursor returns last frame's R24 pointer row for the paintCanvas
// identified by the handle: the canvas screen origin plus the drag-stable
// pointer in canvas-relative coordinates (NaN when the pointer is neither
// over the canvas nor dragging it). ok=false means that canvas did not
// render last frame (hidden tab, culled block, first frame).
func (inst *StateManager) GetCanvasCursor(h widgethandle.WidgetHandle) (v CanvasCursorValue, ok bool) {
	v, ok = inst.r24CanvasPointers[h.Resolve()]
	return
}

// GetCapturedKeys returns the keys the widget behind the handle captured last
// frame (ADR-0177 SD6) — those it named in `.CaptureKeys()` and that were
// pressed while it had focus. Empty on any frame with no presses, which is
// most of them.
//
// These events were CONSUMED: an enclosing ScrollArea did not scroll on them
// and no sibling saw them. That is the point (SD2), and also the obligation —
// a widget that declares a mask and then ignores the result has swallowed the
// key rather than merely skipped it.
//
// The returned slice aliases the manager's buffer and is invalidated by the
// next Sync; copy it if it must outlive the frame.
func (inst *StateManager) GetCapturedKeys(h widgethandle.WidgetHandle) []CapturedKey {
	return inst.r26KeyCaptures[h.Resolve()]
}

// GetTextRects returns last frame's R28 row for the textEdit behind the
// handle (see TextRectsValue). ok=false when the widget did not render last
// frame or did not ask with .ReportCursorRects().
func (inst *StateManager) GetTextRects(h widgethandle.WidgetHandle) (v TextRectsValue, ok bool) {
	v, ok = inst.r28TextRects[h.Resolve()]
	return
}

// GetPointer returns last frame's R20 latest-pointer-position from egui's
// InputState. Valid is false until the pointer has been observed at least
// once; X/Y are NaN in that case. Use for click-anchored popups and
// contextual menus that should open near the cursor — read on the same
// frame as the triggering [ResponseFlagsE.HasPrimaryClicked], the pointer
// will reflect the position the click landed on (one-frame lag).
func (inst *StateManager) GetPointer() PointerValue {
	return inst.r20Pointer
}

// GetEtPrefetch returns the previous frame's visible (row, col) ranges for
// the ETable identified by h. The second return is false before the table
// has been rendered once — callers should fall back to emitting everything
// in that case.
func (inst *StateManager) GetEtPrefetch(h widgethandle.WidgetHandle) (EtPrefetchValue, bool) {
	return inst.etPrefetch.Get(h.Resolve())
}

// GetEtColWidths returns the previous frame's settled column widths for
// an etable, for tables that opted in via ApplyWidths. The slice is
// owned by the state manager and reused; copy it to keep it.
func (inst *StateManager) GetEtColWidths(h widgethandle.WidgetHandle) (EtColWidthsValue, bool) {
	return inst.etColWidths.Get(h.Resolve())
}

// applyEtColWidths unpacks the R25 drain into the per-table cache.
//
// The layout is ragged rather than fixed-stride like R9's: ids[i] owns
// counts[i] consecutive entries in vals. The values iterator is consumed
// to exhaustion whatever the ids and counts say, because a partially
// drained fetch desynchronizes the FFI channel for every later reader in
// the frame — a wrong width is a cosmetic bug, a desynced channel is not.
func (inst *StateManager) applyEtColWidths(ids []uint64, counts []uint64, vals iter.Seq[float32]) {
	next, stop := iter.Pull(vals)
	defer stop()
	for i, id := range ids {
		var n int
		if i < len(counts) {
			n = int(counts[i])
		}
		// Reuse the previous frame's backing array: a table's column count
		// is stable frame to frame, so the steady state allocates nothing.
		prev, had := inst.etColWidths.Get(id)
		buf := prev.Widths
		if !had || cap(buf) < n {
			buf = make([]float32, n)
		} else {
			buf = buf[:n]
		}
		for j := range buf {
			v, ok := next()
			if !ok {
				// Truncated payload: keep what arrived rather than
				// publishing zeros a resolver would capture as overrides.
				buf = buf[:j]
				break
			}
			buf[j] = v
		}
		inst.etColWidths.UpsertBatch(id, EtColWidthsValue{Widths: buf})
	}
	for {
		if _, more := next(); !more {
			break
		}
	}
}
func (inst *StateManager) Fetcher() *Fetcher {
	return inst.fetcher
}

// GetResponse returns the response flags for the widget identified by the given handle.
func (inst *StateManager) GetResponse(h widgethandle.WidgetHandle) ResponseFlagsE {
	return inst.responseFlags.GetDefault(h.Resolve(), NilResponseFlags)
}

// TextureStarved reports whether the host flagged the given texture id as
// starved LAST frame: it was interpreted with no pixels and no usable cache
// entry — a send-once upload that went into a discarded hidden-tab buffer,
// or an entry the idle LRU evicted while the widget went uninterpreted. A
// sender that keeps "already sent" memory (ImageVersionTracker, the Map
// raster's lastSentVersion, heatmapscroll's head) must consult this and
// re-ship. One-frame lag, like every register in this file. Ids are in the
// sender's own id space (widget ids; a raster overlay's own id).
func (inst *StateManager) TextureStarved(id uint64) bool {
	_, ok := inst.r22StarvedTextures[id]
	return ok
}

// GetResponseByIdRaw is the raw-id variant used by Fluid struct methods
// (and out-of-package widget packages such as widgets/badge) that already
// hold the widget's u64 id.
func (inst *StateManager) GetResponseByIdRaw(id uint64) ResponseFlagsE {
	return inst.responseFlags.GetDefault(id, NilResponseFlags)
}

// BeginStaging opens a databinding rollback scope paired with CommitStaging or
// RollbackStaging (used by RunIsolated).
func (inst *StateManager) BeginStaging() {
	inst.staging = true
	inst.clearStaged()
}

// CommitStaging flushes staged databindings and overrides into the active frame
// tables and closes the staging scope.
func (inst *StateManager) CommitStaging() {
	if !inst.staging {
		return
	}
	inst.staging = false
	for _, b := range inst.stagedR10 {
		inst.r10Databinds.UpsertBatch(b.id, b.ptr)
	}
	for _, b := range inst.stagedR9F64 {
		inst.r9F64Databinds.UpsertBatch(b.id, b.ptr)
	}
	for _, b := range inst.stagedR9U64 {
		inst.r9U64Databinds.UpsertBatch(b.id, b.ptr)
	}
	for _, b := range inst.stagedR9I64 {
		inst.r9I64Databinds.UpsertBatch(b.id, b.ptr)
	}
	for _, b := range inst.stagedR9S {
		inst.r9SDatabinds.UpsertBatch(b.id, b.ptr)
	}
	for _, id := range inst.stagedOverrides {
		inst.overriddenBindingIds.Add(id)
	}
	inst.clearStaged()
}

// RollbackStaging discards staged databindings and overrides and closes the
// staging scope. Idempotent.
func (inst *StateManager) RollbackStaging() {
	if !inst.staging {
		return
	}
	inst.staging = false
	inst.clearStaged()
}

func (inst *StateManager) clearStaged() {
	if len(inst.stagedR10) > 0 {
		clear(inst.stagedR10)
		inst.stagedR10 = inst.stagedR10[:0]
	}
	if len(inst.stagedR9F64) > 0 {
		clear(inst.stagedR9F64)
		inst.stagedR9F64 = inst.stagedR9F64[:0]
	}
	if len(inst.stagedR9U64) > 0 {
		clear(inst.stagedR9U64)
		inst.stagedR9U64 = inst.stagedR9U64[:0]
	}
	if len(inst.stagedR9I64) > 0 {
		clear(inst.stagedR9I64)
		inst.stagedR9I64 = inst.stagedR9I64[:0]
	}
	if len(inst.stagedR9S) > 0 {
		clear(inst.stagedR9S)
		inst.stagedR9S = inst.stagedR9S[:0]
	}
	inst.stagedOverrides = inst.stagedOverrides[:0]
}

func (inst *StateManager) AddR10Databinding(id uint64, ptr *bool) {
	if inst.staging {
		inst.stagedR10 = append(inst.stagedR10, stagedBinding[bool]{id: id, ptr: ptr})
		return
	}
	inst.r10Databinds.UpsertBatch(id, ptr)
}
func (inst *StateManager) AddR9F64Databinding(id uint64, ptr *float64) {
	if inst.staging {
		inst.stagedR9F64 = append(inst.stagedR9F64, stagedBinding[float64]{id: id, ptr: ptr})
		return
	}
	inst.r9F64Databinds.UpsertBatch(id, ptr)
}
func (inst *StateManager) AddR9U64Databinding(id uint64, ptr *uint64) {
	if inst.staging {
		inst.stagedR9U64 = append(inst.stagedR9U64, stagedBinding[uint64]{id: id, ptr: ptr})
		return
	}
	inst.r9U64Databinds.UpsertBatch(id, ptr)
}
func (inst *StateManager) AddR9I64Databinding(id uint64, ptr *int64) {
	if inst.staging {
		inst.stagedR9I64 = append(inst.stagedR9I64, stagedBinding[int64]{id: id, ptr: ptr})
		return
	}
	inst.r9I64Databinds.UpsertBatch(id, ptr)
}
func (inst *StateManager) AddR9SDatabinding(id uint64, ptr *string) {
	if inst.staging {
		inst.stagedR9S = append(inst.stagedR9S, stagedBinding[string]{id: id, ptr: ptr})
		return
	}
	inst.r9SDatabinds.UpsertBatch(id, ptr)
}

// OverrideDatabinding marks the widget identified by the given handle as overridden,
// preventing automatic data-binding updates for it.
func (inst *StateManager) OverrideDatabinding(h widgethandle.WidgetHandle) {
	inst.overrideDatabindingRaw(h.Resolve())
}

// overrideDatabindingRaw is the package-internal variant.
func (inst *StateManager) overrideDatabindingRaw(id uint64) {
	if inst.staging {
		inst.stagedOverrides = append(inst.stagedOverrides, id)
		return
	}
	inst.overriddenBindingIds.Add(id)
}
func (inst *StateManager) IterateDatabindingWidgetsByF64Ptr(ptr *float64) iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		for id, p := range inst.r9F64Databinds.IteratePairs() {
			if p == ptr {
				if !yield(id) {
					return
				}
			}
		}
		for _, b := range inst.stagedR9F64 {
			if b.ptr == ptr {
				if !yield(b.id) {
					return
				}
			}
		}
	}
}
func (inst *StateManager) OverrideDatabindingF64Ptr(ptr *float64) {
	for id := range inst.IterateDatabindingWidgetsByF64Ptr(ptr) {
		inst.overrideDatabindingRaw(id)
	}
}
func (inst *StateManager) IterateDatabindingWidgetsByU64Ptr(ptr *uint64) iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		for id, p := range inst.r9U64Databinds.IteratePairs() {
			if p == ptr {
				if !yield(id) {
					return
				}
			}
		}
		for _, b := range inst.stagedR9U64 {
			if b.ptr == ptr {
				if !yield(b.id) {
					return
				}
			}
		}
	}
}
func (inst *StateManager) OverrideDatabindingU64Ptr(ptr *uint64) {
	for id := range inst.IterateDatabindingWidgetsByU64Ptr(ptr) {
		inst.overrideDatabindingRaw(id)
	}
}
func (inst *StateManager) IterateDatabindingWidgetsByI64Ptr(ptr *int64) iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		for id, p := range inst.r9I64Databinds.IteratePairs() {
			if p == ptr {
				if !yield(id) {
					return
				}
			}
		}
		for _, b := range inst.stagedR9I64 {
			if b.ptr == ptr {
				if !yield(b.id) {
					return
				}
			}
		}
	}
}
func (inst *StateManager) OverrideDatabindingI64Ptr(ptr *int64) {
	for id := range inst.IterateDatabindingWidgetsByI64Ptr(ptr) {
		inst.overrideDatabindingRaw(id)
	}
}
func (inst *StateManager) IterateDatabindingWidgetsBySPtr(ptr *string) iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		for id, p := range inst.r9SDatabinds.IteratePairs() {
			if p == ptr {
				if !yield(id) {
					return
				}
			}
		}
		for _, b := range inst.stagedR9S {
			if b.ptr == ptr {
				if !yield(b.id) {
					return
				}
			}
		}
	}
}
func (inst *StateManager) OverrideDatabindingSPtr(ptr *string) {
	for id := range inst.IterateDatabindingWidgetsBySPtr(ptr) {
		inst.overrideDatabindingRaw(id)
	}
}
func (inst *StateManager) IterateDatabindingWidgetsByBPtr(ptr *bool) iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		for id, p := range inst.r10Databinds.IteratePairs() {
			if p == ptr {
				if !yield(id) {
					return
				}
			}
		}
		for _, b := range inst.stagedR10 {
			if b.ptr == ptr {
				if !yield(b.id) {
					return
				}
			}
		}
	}
}
func (inst *StateManager) OverrideDatabindingBPtr(ptr *bool) {
	for id := range inst.IterateDatabindingWidgetsByBPtr(ptr) {
		inst.overrideDatabindingRaw(id)
	}
}
func applyDataBindings[V any](blacklist *containers.HashSet[uint64], bindings *containers.BinarySearchGrowingKV[uint64, *V], fetcher func() (ids []uint64, vals iter.Seq[V])) {
	ids, vals := fetcher()
	if !bindings.IsEmpty() {
		if blacklist.IsEmpty() {
			for id, val := range ragged.Zip2R(ids, vals) {
				f := bindings.GetDefault(id, nil)
				if f != nil {
					*f = val
				}
			}
		} else {
			for id, val := range ragged.Zip2R(ids, vals) {
				if blacklist.Has(id) {
					continue
				}
				f := bindings.GetDefault(id, nil)
				if f != nil {
					*f = val
				}
			}
		}
		bindings.Reset()
	} else {
		functional.ConsumeIterator(vals)
	}
}
func applyDataBindingsConst2[V any](blacklist *containers.HashSet[uint64], bindings *containers.BinarySearchGrowingKV[uint64, *V], fetcher func() (idsVal1 []uint64, idsVal2 iter.Seq[uint64]), val1 V, val2 V) {
	idsVal1, idsVal2 := fetcher()
	if !bindings.IsEmpty() {
		if blacklist.IsEmpty() {
			for _, id := range idsVal1 {
				f := bindings.GetDefault(id, nil)
				if f != nil {
					*f = val1
				}
			}
			for id := range idsVal2 {
				f := bindings.GetDefault(id, nil)
				if f != nil {
					*f = val2
				}
			}
		} else {
			for _, id := range idsVal1 {
				if blacklist.Has(id) {
					continue
				}
				f := bindings.GetDefault(id, nil)
				if f != nil {
					*f = val1
				}
			}
			for id := range idsVal2 {
				if blacklist.Has(id) {
					continue
				}
				f := bindings.GetDefault(id, nil)
				if f != nil {
					*f = val2
				}
			}
		}
		bindings.Reset()
	} else {
		functional.ConsumeIterator(idsVal2)
	}
}
func (inst *StateManager) Sync() {
	seenIds.Clear()
	seenIdsCommitStaging()
	inst.syncCount++
	fetcher := inst.fetcher

	// Every fetch of a Sync is issued before the first reply is read, and
	// the replies are collected below in the same order (ADR-0077 SD3):
	// the requests take no arguments and the peer answers messages in the
	// order it reads them, so one flush and one wait serve the whole batch
	// instead of one round trip per fetch. The two lists must stay in
	// step — a collect out of order reads the wrong reply.
	fetcher.IssueFetchR7()
	fetcher.IssueFetchR9F64()
	fetcher.IssueFetchR9U64()
	fetcher.IssueFetchR9I64()
	fetcher.IssueFetchR9S()
	fetcher.IssueFetchR10()
	fetcher.IssueFetchR9EtPrefetch()
	fetcher.IssueFetchR25EtColWidths()
	fetcher.IssueFetchR16ScrollDelta()
	fetcher.IssueFetchR17Modifiers()
	fetcher.IssueFetchR19ZoomDelta()
	fetcher.IssueFetchR20Pointer()
	fetcher.IssueFetchF1KeyPressed()
	fetcher.IssueFetchF2KeyPressed()
	fetcher.IssueFetchF8KeyPressed()
	fetcher.IssueFetchCommandEnterPressed()
	fetcher.IssueFetchShellChords()
	fetcher.IssueFetchR21UiRects()
	fetcher.IssueFetchR27Windows()
	fetcher.IssueFetchR23CanvasWheel()
	fetcher.IssueFetchR24CanvasPointers()
	fetcher.IssueFetchR26KeyCaptures()
	fetcher.IssueFetchR28TextRects()
	fetcher.IssueFetchR29Console()
	fetcher.IssueFetchR33InputAreas()
	fetcher.IssueFetchR22StarvedTextures()
	fetcher.IssueFetchFrameMetrics()
	fetcher.IssueFetchPaintBudget()
	fetcher.IssueFetchPixelsPerPoint()
	captureWanted := inst.captureWanted
	inst.captureWanted = false
	if captureWanted {
		fetcher.IssueFetchCaptureResult()
	}

	ids, resps := fetcher.CollectFetchR7()
	d := inst.responseFlags
	for id, resp := range ragged.Zip2R(ids, resps) {
		d.UpsertBatch(id, ResponseFlagsE(resp))
	}

	// important: we need to consume all iterators as these directly read from the fffi channel!
	blacklist := inst.overriddenBindingIds

	applyDataBindings(blacklist, inst.r9F64Databinds, fetcher.CollectFetchR9F64)
	applyDataBindings(blacklist, inst.r9U64Databinds, fetcher.CollectFetchR9U64)
	applyDataBindings(blacklist, inst.r9I64Databinds, fetcher.CollectFetchR9I64)
	applyDataBindings(blacklist, inst.r9SDatabinds, fetcher.CollectFetchR9S)
	applyDataBindingsConst2(blacklist, inst.r10Databinds, fetcher.CollectFetchR10, true, false)

	// ETable prefetch — packed 5×u64 per id (rowBegin, rowEnd, colBegin,
	// colEnd, numStickyCols). Must consume the iterator fully even if
	// unused so the FFI channel stays in sync.
	{
		etIds, etVals := fetcher.CollectFetchR9EtPrefetch()
		next, stop := iter.Pull(etVals)
		for _, id := range etIds {
			rb, ok1 := next()
			re, ok2 := next()
			cb, ok3 := next()
			ce, ok4 := next()
			ns, ok5 := next()
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
				break
			}
			inst.etPrefetch.UpsertBatch(id, EtPrefetchValue{
				RowBegin: rb, RowEnd: re,
				ColBegin: uint32(cb), ColEnd: uint32(ce),
				NumStickyCols: uint32(ns),
			})
			inst.etPrefetchLastSeen[id] = inst.syncCount
		}
		// Drain any trailing values (shouldn't happen; defensive).
		for {
			_, more := next()
			if !more {
				break
			}
		}
		stop()
	}

	// ETable settled column widths (ADR-0151 §SD4) — ids[i] owns counts[i]
	// entries in widths, laid end to end. Only tables that called
	// ApplyWidths push here, so this is usually empty. As above, the
	// iterator must be consumed fully even when unused or the FFI channel
	// desynchronizes.
	{
		cwIds, cwCounts, cwVals := fetcher.CollectFetchR25EtColWidths()
		for _, id := range cwIds {
			inst.etColWidthsLastSeen[id] = inst.syncCount
		}
		inst.applyEtColWidths(cwIds, cwCounts, cwVals)
	}

	blacklist.Clear()
	{
		x, y := fetcher.CollectFetchR16ScrollDelta()
		inst.r16ScrollDelta = ScrollDeltaValue{X: x, Y: y}
	}
	{
		alt, ctrl, shift, macCmd, command := fetcher.CollectFetchR17Modifiers()
		inst.r17Modifiers = ModifiersValue{
			Alt: alt, Ctrl: ctrl, Shift: shift,
			MacCmd: macCmd, Command: command,
		}
	}
	{
		z := fetcher.CollectFetchR19ZoomDelta()
		inst.r19ZoomDelta = ZoomDeltaValue{Zoom: z}
	}
	{
		x, y, valid := fetcher.CollectFetchR20Pointer()
		inst.r20Pointer = PointerValue{X: x, Y: y, Valid: valid}
	}
	{
		// F1 / F2 global bindings — help and the launcher. consume_key
		// drains each event from egui's input queue so other widgets in the
		// same frame don't also react: the runtime owns these two shortcuts
		// exclusively, and each has its own fetcher so that ownership is
		// explicit per binding rather than pooled behind one "any key" drain.
		inst.f1KeyPressed = fetcher.CollectFetchF1KeyPressed()
		inst.f2KeyPressed = fetcher.CollectFetchF2KeyPressed()
		inst.f8KeyPressed = fetcher.CollectFetchF8KeyPressed()
	}
	{
		// Ctrl/Cmd+Enter and Ctrl/Cmd+Shift+Enter. Draining these at
		// frame end is safe where plain Enter would not be: a focused
		// TextEdit reacts to Enter only through its return_key, which
		// carries no modifiers, so the widgets have already declined
		// these two by the time Sync runs.
		inst.commandEnter, inst.commandEnterShift = fetcher.CollectFetchCommandEnterPressed()
	}
	{
		// The shell's Alt chords (ADR-0346 §SD5), one bit set for the frame.
		inst.shellChords = fetcher.CollectFetchShellChords()
	}
	{
		seqs, minX, minY, maxX, maxYSeq := fetcher.CollectFetchR21UiRects()
		clear(inst.r21UiRects)
		i := 0
		for maxY := range maxYSeq {
			if i >= len(seqs) || i >= len(minX) || i >= len(minY) || i >= len(maxX) {
				continue
			}
			inst.r21UiRects[seqs[i]] = UiRectValue{
				MinX: minX[i],
				MinY: minY[i],
				MaxX: maxX[i],
				MaxY: maxY,
			}
			i++
		}
	}
	{
		ids, minX, minY, maxX, maxY, z, collapsed, needW, needH, wMinX, wMinY, wMaxX, wMaxY := fetcher.CollectFetchR27Windows()
		clear(inst.r27Windows)
		for i, id := range ids {
			if i >= len(minX) || i >= len(minY) || i >= len(maxX) || i >= len(maxY) ||
				i >= len(needW) || i >= len(needH) || i >= len(z) || i >= len(collapsed) {
				break
			}
			inst.r27Windows[id] = WindowGeomValue{
				MinX: minX[i], MinY: minY[i], MaxX: maxX[i], MaxY: maxY[i],
				NeedW: needW[i], NeedH: needH[i],
				Z: z[i], Collapsed: collapsed[i] != 0,
			}
		}
		inst.r27WorkArea = UiRectValue{MinX: wMinX, MinY: wMinY, MaxX: wMaxX, MaxY: wMaxY}
	}
	{
		ids, scrollXs, scrollYs, zooms, hoverXs, hoverYSeq := fetcher.CollectFetchR23CanvasWheel()
		clear(inst.r23CanvasWheel)
		i := 0
		for hoverY := range hoverYSeq {
			if i >= len(ids) || i >= len(scrollXs) || i >= len(scrollYs) || i >= len(zooms) || i >= len(hoverXs) {
				continue
			}
			inst.r23CanvasWheel[ids[i]] = CanvasWheelValue{
				ScrollX: scrollXs[i],
				ScrollY: scrollYs[i],
				Zoom:    zooms[i],
				HoverX:  hoverXs[i],
				HoverY:  hoverY,
			}
			i++
		}
	}
	{
		ids, originXs, originYs, posXs, posYs, modsSeq := fetcher.CollectFetchR24CanvasPointers()
		clear(inst.r24CanvasPointers)
		i := 0
		for mods := range modsSeq {
			if i >= len(ids) || i >= len(originXs) || i >= len(originYs) || i >= len(posXs) || i >= len(posYs) {
				continue
			}
			inst.r24CanvasPointers[ids[i]] = CanvasCursorValue{
				OriginX: originXs[i],
				OriginY: originYs[i],
				PosX:    posXs[i],
				PosY:    posYs[i],
				Mods:    mods,
			}
			i++
		}
	}
	{
		ids, codes, mods, edgesSeq := fetcher.CollectFetchR26KeyCaptures()
		for k, v := range inst.r26KeyCaptures {
			if len(v) == 0 {
				delete(inst.r26KeyCaptures, k)
			} else {
				inst.r26KeyCaptures[k] = v[:0]
			}
		}
		i := 0
		for edges := range edgesSeq {
			if i >= len(ids) || i >= len(codes) || i >= len(mods) {
				continue
			}
			id := ids[i]
			inst.r26KeyCaptures[id] = append(inst.r26KeyCaptures[id], CapturedKey{
				Code:  keycodes.Code(codes[i]),
				Mods:  mods[i],
				Edges: edges,
			})
			i++
		}
	}
	{
		// Sixteen floats per row, four rectangles in a fixed order; the
		// row count iterator paces the loop as the mods one does above.
		ids, rects, rows, rowCountsSeq := fetcher.CollectFetchR28TextRects()
		clear(inst.r28TextRects)
		i := 0
		for rowCount := range rowCountsSeq {
			if i >= len(ids) || i >= len(rows) || (i+1)*16 > len(rects) {
				continue
			}
			v := rects[i*16 : (i+1)*16]
			rect := func(k int) UiRectValue {
				return UiRectValue{MinX: v[k], MinY: v[k+1], MaxX: v[k+2], MaxY: v[k+3]}
			}
			inst.r28TextRects[ids[i]] = TextRectsValue{
				Primary: rect(0), Secondary: rect(4), Text: rect(8), Clip: rect(12),
				Row: rows[i], Rows: rowCount,
			}
			i++
		}
	}
	inst.collectConsoleRows(fetcher.CollectFetchR29Console())
	inst.collectInputAreaRows(fetcher.CollectFetchR33InputAreas())
	{
		ids := fetcher.CollectFetchR22StarvedTextures()
		clear(inst.r22StarvedTextures)
		for id := range ids {
			inst.r22StarvedTextures[id] = struct{}{}
		}
	}

	// Drain the per-frame Rust-side timing one extra round-trip per Sync.
	// Cost is one opcode + a 16-byte response; reported with one-frame lag
	// because this fetcher fires inside the very interpret_commands_outer
	// call whose elapsed it would otherwise need to peek at.
	interpretUs, passNr := inst.fetcher.CollectFetchFrameMetrics()
	metrics.Current.RecordRust(interpretUs, passNr)
	// The painter lane's geometry against the host's vertex budget
	// (ADR-0338), collected in the position it was issued.
	metrics.Current.RecordPaintBudget(inst.fetcher.CollectFetchPaintBudget())

	// Collected in the position it was issued, after the frame metrics.
	inst.pixelsPerPoint = inst.fetcher.CollectFetchPixelsPerPoint()
	if captureWanted {
		var r CaptureResultValue
		var status uint8
		r.RequestId, status, r.Width, r.Height, r.Reason, r.Data, r.RefusedUploads, r.UnknownTextures = inst.fetcher.CollectFetchCaptureResult()
		r.Status = CaptureStatusE(status)
		inst.captureResult, inst.captureResultOk = r, r.Status != CaptureStatusNone
	}
	inst.sweepStaleTableCaches()
}

// sweepStaleTableCaches evicts etPrefetch and etColWidths entries for tables
// that have not reported for 3600 frames (~60s at 60 fps), keeping the
// BinarySearchGrowingKV maps bounded in long-lived sessions.
func (inst *StateManager) sweepStaleTableCaches() {
	const sweepEvery = 512
	const retainSyncs = 3600
	if inst.syncCount%sweepEvery != 0 {
		return
	}
	now := inst.syncCount
	if len(inst.etPrefetchLastSeen) > 0 {
		hasStale := false
		for id, seen := range inst.etPrefetchLastSeen {
			if now-seen > retainSyncs {
				delete(inst.etPrefetchLastSeen, id)
				hasStale = true
			}
		}
		if hasStale {
			kept := make([]struct {
				id uint64
				v  EtPrefetchValue
			}, 0, len(inst.etPrefetchLastSeen))
			for id, v := range inst.etPrefetch.IteratePairs() {
				if _, ok := inst.etPrefetchLastSeen[id]; ok {
					kept = append(kept, struct {
						id uint64
						v  EtPrefetchValue
					}{id, v})
				}
			}
			inst.etPrefetch.Reset()
			for _, kv := range kept {
				inst.etPrefetch.UpsertBatch(kv.id, kv.v)
			}
		}
	}
	if len(inst.etColWidthsLastSeen) > 0 {
		hasStale := false
		for id, seen := range inst.etColWidthsLastSeen {
			if now-seen > retainSyncs {
				delete(inst.etColWidthsLastSeen, id)
				hasStale = true
			}
		}
		if hasStale {
			kept := make([]struct {
				id uint64
				v  EtColWidthsValue
			}, 0, len(inst.etColWidthsLastSeen))
			for id, v := range inst.etColWidths.IteratePairs() {
				if _, ok := inst.etColWidthsLastSeen[id]; ok {
					kept = append(kept, struct {
						id uint64
						v  EtColWidthsValue
					}{id, v})
				}
			}
			inst.etColWidths.Reset()
			for _, kv := range kept {
				inst.etColWidths.UpsertBatch(kv.id, kv.v)
			}
		}
	}
}

// CaptureStatusE is a capture replay's outcome as the client reports it.
type CaptureStatusE uint8

const (
	CaptureStatusNone        CaptureStatusE = 0
	CaptureStatusCompleted   CaptureStatusE = 1
	CaptureStatusFailed      CaptureStatusE = 2
	CaptureStatusUnsupported CaptureStatusE = 3
)

// CaptureResultValue is one fetchCaptureResult reply: a captureReplay's
// pixels — RGBA, Width × Height, top-left origin — or its SVG document.
type CaptureResultValue struct {
	RequestId       uint64
	Status          CaptureStatusE
	Width           uint32
	Height          uint32
	Reason          string
	Data            []byte
	RefusedUploads  uint64
	UnknownTextures uint64
}

// WantCaptureResult asks the next Sync to fetch the client's capture result.
// Call it in the frame that emits CaptureReplay; the reply is read in that
// frame's Sync, after the replay ran.
func (inst *StateManager) WantCaptureResult() {
	inst.captureWanted = true
}

// TakeCaptureResult returns the capture result the last Sync fetched, once.
func (inst *StateManager) TakeCaptureResult() (r CaptureResultValue, ok bool) {
	r, ok = inst.captureResult, inst.captureResultOk
	inst.captureResult, inst.captureResultOk = CaptureResultValue{}, false
	return
}

// GetPixelsPerPoint is the display's physical pixels per logical point as of
// the last frame; 1 before the first Sync has read it.
func (inst *StateManager) GetPixelsPerPoint() float32 {
	if inst.pixelsPerPoint <= 0 {
		return 1
	}
	return inst.pixelsPerPoint
}

// ResponseFlagsAny reports whether any widget the host answered for in the
// last Sync carries one of the flags in mask and satisfies in. It is the
// gate a retained widget tree needs: a caller that would replay captured
// bytes instead of re-emitting widgets must not do so on a frame where one
// of those widgets has a response its live path would read.
func (inst *StateManager) ResponseFlagsAny(mask ResponseFlagsE, in func(id uint64) bool) bool {
	for id, flags := range inst.responseFlags.IteratePairs() {
		if flags&mask != 0 && in(id) {
			return true
		}
	}
	return false
}

func (inst *StateManager) Reset() {
	inst.responseFlags.Reset()
}
