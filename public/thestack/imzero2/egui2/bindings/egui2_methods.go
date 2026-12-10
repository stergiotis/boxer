package bindings

import (
	"bytes"
	"encoding/binary"
	"github.com/rs/zerolog/log"
	"iter"
	"math"

	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/hashing/splitmix64"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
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

// --- egui_dock docking helper (iter-style wrapper over DockAreaRaw) ---

// DockLeafIdT names a leaf of the declared layout. Returned by InitRoot
// (always 0) and by every Split call (1, 2, …). Pass back to Split to
// nest further splits off that leaf.
type DockLeafIdT uint8

// DockSplitDirE is the direction of a Split, mirroring egui_dock
// 0.19's `Split::{Above,Below,Left,Right}`.
type DockSplitDirE uint8

const (
	DockAbove DockSplitDirE = 0
	DockBelow DockSplitDirE = 1
	DockLeft  DockSplitDirE = 2
	DockRight DockSplitDirE = 3
)

// dockSplitS is one entry in the recorded layout descriptor; serialised
// in declaration order when DockArea closes.
type dockSplitS struct {
	parent  DockLeafIdT
	newLeaf DockLeafIdT
	dir     DockSplitDirE
	frac    float32
	tabs    []uint64
}

// DockAreaFluid is the iter-yielded builder for a dock area. Tab() returns
// an iter.Seq so each tab's (id, title, body) reads as one grouped unit at
// the call site. Tab bodies are captured to detached buffers during
// iteration and flushed in declaration order when the enclosing DockArea
// iter exits, so tab order matches the source code regardless of HashMap
// iteration quirks on the Rust side.
//
// Declared layout: InitRoot + Split{Above,Below,Left,Right} record a
// layout descriptor, sent every frame as the initialLayout byte slice. The
// host builds the dock from it the first time it sees the dock; after that
// its stored state wins, so the person's drags survive. The declaration
// still decides where a tab that appears later goes (Tab). Calling neither
// InitRoot nor Split keeps the historical "everything in one leaf" default.
//
// Per tab: TabNoScroll drops the body's scroll area, Closable gives the tab
// a close button whose press CloseRequested reports, and HideTabBarWhenAlone
// drops the leaf's tab strip while the tab is alone in it.
type DockAreaFluid struct {
	idGen     WidgetIdCreatorI
	derivedId uint64
	ids       []uint64
	titles    []string
	bodies    [][]byte
	// bodyBufs parallels bodies: the buffers those slices alias, held so
	// send can hand them back to dockTabBodyBuffers once the bytes have
	// been copied out. Never release one before that copy — the slice in
	// bodies aliases it.
	bodyBufs      []*bytes.Buffer
	noScrollTabs  []uint64
	closableTabs  []uint64
	bareTabs      []uint64
	rootTabs      []uint64
	splits        []dockSplitS
	nextLeafId    DockLeafIdT
	activateTabId uint64
}

// dockTabBodyBuffers is the hinted pool behind every dock tab's detached
// capture buffer (ADR-0049). A tab body is captured into its own buffer each
// frame and consumed by send in that same frame, so the buffer can go
// straight back — and, pooled, it keeps the capacity it grew to instead of
// re-doubling from zero. Before this, an allocation profile attributed
// ~1.25 GB per 20 s of run time to those re-grows, over half of everything
// the process allocated; the ADR had already named this call site as the
// large detached buffer its scope hints do not cover.
var dockTabBodyBuffers = runtime.RegisterBufferHint("dockTabBody")

// DockArea opens an iter-style dock area scope.
//
// On entry it derives+pushes the dock id via DeriveStacked (matching the
// IdScope / KeepIter pattern used by every other block in the package).
// On exit it emits the dockArea opcode carrying all declared tabs and
// their captured bodies, then pops the dock id via PopIdFromStackChecked.
//
// Inside the scope, any PrepareStr / IdScope used within a tab body is
// combined with the dock id on its way down the stack, so two dock areas in
// the same app with identically-named internal widgets do not collide,
// and moving a tab around a dock does not shift sibling widget ids.
//
// The yielded *DockAreaFluid is valid only for the lifetime of the scope.
//
//	for dock := range c.DockArea(ids.PrepareStr("main")) {
//	    for range dock.Tab(1, "widgets") { /* widgets */ }
//	    for range dock.Tab(2, "data")    { /* etable here — composes fine */ }
//	}
func DockArea(id WidgetIdCreatorI) iter.Seq[*DockAreaFluid] {
	return func(yield func(*DockAreaFluid) bool) {
		fluid := &DockAreaFluid{
			idGen:     id,
			derivedId: id.DeriveStacked(),
		}
		defer func() {
			fluid.send()
			id.PopIdFromStackChecked(fluid.derivedId)
		}()
		yield(fluid)
	}
}

// Tab declares a tab with a stable u64 identifier and a plain-string title.
// The returned iter.Seq yields exactly once; the for-range body emits the
// widgets that become the tab's contents. Under the hood, body opcodes are
// captured into a detached buffer via BeginCapture/EndCapture; on scope
// exit the buffered bytes are injected back into the dock area's deferred
// block map in declaration order.
//
// Tab ids must be stable across frames — they name entries in the
// persistent layout state. A tab is shown while it is declared: stop
// calling Tab for an id and the host removes it, its leaf with it when it
// was the last one there. A tab declared again, or for the first time after
// the dock was built, goes where the layout declares it (ADR-0404 §SD8): in
// the leaf holding another tab of its InitRoot or Split list, in front; if
// none of those is shown, its Split is made again at the node that holds
// what the split was declared off; a tab the layout does not name goes to
// the first leaf. Tabs already in the dock stay where the person put them.
// So a pane that opens and closes is declared in the layout always and
// passed to Tab only while open.
func (inst *DockAreaFluid) Tab(tabId uint64, title string) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		buf := dockTabBodyBuffers.Acquire()
		fffi := typed.GetCurrentFffiCapture()
		fffi.BeginCapture(buf, binary.LittleEndian)
		defer func() {
			fffi.EndCapture()
			inst.ids = append(inst.ids, tabId)
			inst.titles = append(inst.titles, title)
			inst.bodies = append(inst.bodies, buf.Bytes())
			inst.bodyBufs = append(inst.bodyBufs, buf)
		}()
		yield(functional.NilIteratorValue)
	}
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
		capture.BeginCapture(buf, binary.LittleEndian)
		defer func() {
			capture.EndCapture()
			raw := buf.Bytes()
			if capture.IsCapturing() {
				capture.AppendRawToCapture(raw)
				return
			}
			// At the root: each message goes to the client as it would have.
			fffi := typed.GetCurrentFffiVar()
			for len(raw) >= 4 {
				n := int(binary.LittleEndian.Uint32(raw))
				if n > len(raw)-4 {
					break
				}
				_ = fffi.SendIntermediate(raw[4 : 4+n])
				raw = raw[4+n:]
			}
		}()
		yield(functional.NilIteratorValue)
	}
}

// ActivateTab programmatically focuses the given tab this frame (the user's
// later clicks still win — this sets the active tab once, it does not pin
// it). Use it when an affordance delivers content INTO a tab body — e.g. the
// snippet-library Insert splicing into the editor: a hidden tab's body buffer
// is discarded uninterpreted, so a delivery op would be silently lost, and
// the user could not see the result anyway. Passing an id not present this
// frame is a no-op.
func (inst *DockAreaFluid) ActivateTab(tabId uint64) {
	inst.activateTabId = tabId
}

// TabNoScroll declares a tab exactly like Tab, but with the dock's default
// per-tab body ScrollArea disabled on both axes. Use it when the tab body
// owns its pointer/scroll interaction (a map viewport, a canvas): egui
// widgets read wheel input globally, so the wrapping ScrollArea otherwise
// reacts to the same events the widget consumes for pan/zoom — one gesture
// then scrolls the panel AND moves the widget content (the play Map-tab
// zoom flicker). Content overflowing a no-scroll tab is clipped, not
// scrollable — size the body to the leaf.
//
// A paintCanvas that adopts .CaptureScroll() (ADR-0140) consumes the wheel
// itself while hovered, so it no longer needs this to avoid the double-scroll
// and can live under a plain Tab's ScrollArea. TabNoScroll remains for
// widgets that read the wheel globally without consuming, and for bodies
// that must clip rather than scroll. (The walkers map binding, which read
// without consuming, was the case that introduced it; it left with
// ADR-0204 M4 — the portolan map captures the wheel itself.)
func (inst *DockAreaFluid) TabNoScroll(tabId uint64, title string) iter.Seq[functional.NilIteratorValueType] {
	inst.noScrollTabs = append(inst.noScrollTabs, tabId)
	return inst.Tab(tabId, title)
}

// Closable gives the tab egui_dock's close button. Pressing it, choosing
// Close in the tab's context menu or middle-clicking the tab does not remove
// the tab: the host keeps it and reports the request, which
// [DockAreaFluid.CloseRequested] reads on the next frame. The app closes the
// tab by no longer declaring it, as it would from a menu, so whatever else
// follows the tab being open (a View menu's check) follows the close too
// (ADR-0404 §SD8). Call it in the dock's scope, before or after the tab's Tab.
// A tab not marked has no close button.
func (inst *DockAreaFluid) Closable(tabId uint64) {
	inst.closableTabs = append(inst.closableTabs, tabId)
}

// CloseRequested reports whether the person asked, on the frame before, to
// close tab tabId from the tab itself (its close button, its context menu,
// or a middle click). It is true on one frame per request; the tab is still
// in the dock on that frame, and goes once the app stops declaring it. Only
// a [DockAreaFluid.Closable] tab can be asked to close.
func (inst *DockAreaFluid) CloseRequested(tabId uint64) bool {
	return CurrentApplicationState.StateManager.GetResponseByIdRaw(dockTabCloseId(inst.derivedId, tabId)).HasShouldClose()
}

// dockCloseSalt keeps a tab's close id apart from the id of a widget the
// app declares under the dock with the tab's id.
const dockCloseSalt uint64 = 0x646f_636b_636c_6f73

// dockTabCloseId is the id the host reports a close of tab under; the host
// derives the same (dock_tab_close_id in interpreter/dock_layout.rs).
func dockTabCloseId(dockId uint64, tab uint64) (id uint64) {
	id = splitmix64.Forward(dockId) ^ splitmix64.Forward(tab^dockCloseSalt)
	if id == 0 {
		id = dockCloseSalt
	}
	return
}

// HideTabBarWhenAlone draws the tab without its leaf's tab strip while it is
// the only tab in that leaf: a pane that holds one view needs no strip to
// switch views. When the person drags another tab into that leaf the strip
// comes back, and goes again when the leaf holds the tab alone. A leaf
// without its strip cannot be dragged by it, so use this for views that stay
// where they are declared (a transcript, a composer). In a dock with such a
// tab the tabs' context menus are off. Call it in the dock's scope.
func (inst *DockAreaFluid) HideTabBarWhenAlone(tabId uint64) {
	inst.bareTabs = append(inst.bareTabs, tabId)
}

// InitRoot declares the tabs that live in the root leaf of the initial
// layout. Must be called before any Split. Returns DockLeafIdT(0); pass
// that handle to Split as the parent for the first horizontal/vertical
// division. Calling InitRoot with no tabs (or omitting it entirely) is
// equivalent to the historical default: every declared Tab goes into a
// single leaf.
func (inst *DockAreaFluid) InitRoot(tabs ...uint64) (h DockLeafIdT) {
	inst.rootTabs = append(inst.rootTabs[:0], tabs...)
	if inst.nextLeafId == 0 {
		inst.nextLeafId = 1
	}
	return DockLeafIdT(0)
}

// Split records a new leaf split off from `parent`. Returns the new
// leaf's handle so further splits can nest off it. The `frac` is the
// fraction of the parent the OLD node keeps after the split (egui_dock
// semantics — see Tree::split_{above,below,left,right} in the upstream
// crate).
//
// Splits build the dock the first time the host sees it. Once the user
// drags a tab the persistent state wins; declared splits are a preset, not
// a constraint. They are also where a tab that appears later is placed
// (Tab): a split whose tabs are all hidden is made again, in its declared
// direction and fraction, when one of them is declared. A split with no
// tabs is skipped.
func (inst *DockAreaFluid) Split(parent DockLeafIdT, dir DockSplitDirE, frac float32, tabs ...uint64) (h DockLeafIdT) {
	if inst.nextLeafId == 0 {
		inst.nextLeafId = 1
	}
	h = inst.nextLeafId
	inst.nextLeafId++
	tabsCopy := append([]uint64(nil), tabs...)
	inst.splits = append(inst.splits, dockSplitS{
		parent: parent, newLeaf: h, dir: dir, frac: frac, tabs: tabsCopy,
	})
	return
}

// encodeInitialLayout serialises the rootTabs + splits into the wire
// format the Rust side parses (interpreter/dock_layout.rs). Empty
// rootTabs + zero splits returns an empty (non-nil) slice — Rust falls
// back to the default "all tabs in one leaf" behaviour. Must not be
// nil: PutUint8SliceArg writes 0xFFFFFFFF for nil, which read_plain_u8h
// would treat as a 4-billion-byte length and deadlock the interpreter.
func (inst *DockAreaFluid) encodeInitialLayout() (out []byte) {
	if len(inst.rootTabs) == 0 && len(inst.splits) == 0 {
		out = []byte{}
		return
	}
	var buf bytes.Buffer
	buf.WriteByte(1)
	var u32 [4]byte
	binary.LittleEndian.PutUint32(u32[:], uint32(len(inst.rootTabs)))
	buf.Write(u32[:])
	var u64 [8]byte
	for _, t := range inst.rootTabs {
		binary.LittleEndian.PutUint64(u64[:], t)
		buf.Write(u64[:])
	}
	buf.WriteByte(byte(len(inst.splits)))
	for _, s := range inst.splits {
		buf.WriteByte(byte(s.parent))
		buf.WriteByte(byte(s.newLeaf))
		buf.WriteByte(byte(s.dir))
		binary.LittleEndian.PutUint32(u32[:], math.Float32bits(s.frac))
		buf.Write(u32[:])
		binary.LittleEndian.PutUint32(u32[:], uint32(len(s.tabs)))
		buf.Write(u32[:])
		for _, t := range s.tabs {
			binary.LittleEndian.PutUint64(u64[:], t)
			buf.Write(u64[:])
		}
	}
	out = buf.Bytes()
	return
}

// send emits the dockArea opcode. Constructs the low-level DockAreaRaw
// factory with the accumulated ids/titles + encoded initial layout,
// then flushes each buffered tab body into the generated deferred
// block map by opening BeginTabBody and writing the pre-captured bytes
// raw (they are already framed), closing with EndTabBody, and
// forwarding to the raw .Send(). Called by the DockArea iter's
// deferred cleanup — never called directly by users.
func (inst *DockAreaFluid) send() {
	noScroll := inst.noScrollTabs
	if noScroll == nil {
		// nil wire-encodes as WriteNilSlice (0xFFFFFFFF length), which the
		// Rust u64h reader would misparse — same hazard encodeInitialLayout
		// documents for the u8 slice. Always send a real (empty) slice.
		noScroll = []uint64{}
	}
	closable := inst.closableTabs
	if closable == nil {
		closable = []uint64{}
	}
	bare := inst.bareTabs
	if bare == nil {
		bare = []uint64{}
	}
	d := DockAreaRaw(AbsoluteWidgetId(inst.derivedId), inst.ids, inst.titles, inst.encodeInitialLayout(), noScroll, inst.activateTabId, closable, bare)
	fffi := typed.GetCurrentFffiCapture()
	for i, id := range inst.ids {
		d.BeginTabBody(id)
		fffi.AppendRawToCapture(inst.bodies[i])
		d.EndTabBody()
	}
	d.Send()
	// AppendRawToCapture copied each body into the deferred scope's slab
	// (DeferredBlockScope.End), and Send has shipped it, so nothing aliases
	// the tab buffers any more and they can be recycled.
	for _, buf := range inst.bodyBufs {
		dockTabBodyBuffers.Release(buf)
	}
	inst.bodyBufs = nil
	inst.bodies = nil
}

// RichTextScope is a typed wrapper around AtomsFluid that restricts the
// available methods to only those valid inside a RichText/EndRichText pair.
// Use AtomsFluid.BeginRichText(text) to enter this scope and .End() to exit.
type RichTextScope struct{ a AtomsFluid }

// BeginRichText starts a rich text segment. Chain style methods, then call .End().
//
// This is the only public way to open a rich-text segment: the raw sub-protocol
// methods (richText/richTextColored/endRichText and the style methods) are
// unexported on AtomsFluid (see egui2_definition_d_evaluated.go), so an
// unbalanced chain like Atoms().RichTextColored(...).Text(...) no longer
// compiles — the balancing endRichText is issued by RichTextScope.End().
func (inst AtomsFluid) BeginRichText(text string) RichTextScope {
	return RichTextScope{a: inst.richText(text)}
}

// BeginRichTextColored starts a colored rich text segment.
func (inst AtomsFluid) BeginRichTextColored(cl, bk color.Color, text string) RichTextScope {
	return RichTextScope{a: inst.richTextColored(text, cl, bk)}
}

// Strong applies bold styling to the rich-text segment. Strong, Weak, Italics,
// Underline, Strikethrough, Code, Monospace, Small, Heading, Raised, Lowered,
// and the *Color variants each return RichTextScope for chaining.
func (inst RichTextScope) Strong() RichTextScope { return RichTextScope{a: inst.a.strong()} }

// Bold sets the segment in the host's bold face. Strong is a colour (egui's
// strong text colour); Bold is a weight, and a host without a bold face
// shows it at regular weight.
func (inst RichTextScope) Bold() RichTextScope      { return RichTextScope{a: inst.a.bold()} }
func (inst RichTextScope) Weak() RichTextScope      { return RichTextScope{a: inst.a.weak()} }
func (inst RichTextScope) Italics() RichTextScope   { return RichTextScope{a: inst.a.italics()} }
func (inst RichTextScope) Underline() RichTextScope { return RichTextScope{a: inst.a.underline()} }
func (inst RichTextScope) Strikethrough() RichTextScope {
	return RichTextScope{a: inst.a.strikethrough()}
}
func (inst RichTextScope) Code() RichTextScope           { return RichTextScope{a: inst.a.code()} }
func (inst RichTextScope) Monospace() RichTextScope      { return RichTextScope{a: inst.a.monospace()} }
func (inst RichTextScope) Heading() RichTextScope        { return RichTextScope{a: inst.a.heading()} }
func (inst RichTextScope) Small() RichTextScope          { return RichTextScope{a: inst.a.small()} }
func (inst RichTextScope) SmallRaised() RichTextScope    { return RichTextScope{a: inst.a.smallRaised()} }
func (inst RichTextScope) Raised() RichTextScope         { return RichTextScope{a: inst.a.raised()} }
func (inst RichTextScope) Size(sz float32) RichTextScope { return RichTextScope{a: inst.a.size(sz)} }
func (inst RichTextScope) ExtraLetterSpacing(sp float32) RichTextScope {
	return RichTextScope{a: inst.a.extraLetterSpacing(sp)}
}
func (inst RichTextScope) LineHeight(lh float32) RichTextScope {
	return RichTextScope{a: inst.a.lineHeight(lh)}
}
func (inst RichTextScope) LineHeightDefault() RichTextScope {
	return RichTextScope{a: inst.a.lineHeightDefault()}
}

// TextStyleName selects a custom TextStyle::Name slot — most commonly
// the IDS-bound "ids-display" or "ids-micro" tiers (ADR-0030 §SD3).
// Built-in tiers (Heading/Body/Small/Monospace/Button) stay on their
// dedicated methods (Heading()/Small()/Monospace()).
func (inst RichTextScope) TextStyleName(name string) RichTextScope {
	return RichTextScope{a: inst.a.textStyleName(name)}
}

// End closes the rich text segment and returns to the AtomsFluid scope.
func (inst RichTextScope) End() AtomsFluid { return inst.a.endRichText() }

// --- iter.Seq-based rich text scoping ---

// StyledText opens a rich text scope as an iterator. The defer inside the
// iterator writes EndRichText, so the scope cannot be left unclosed.
//
//	a := c.Atoms()
//	for rt := range a.StyledText("bold") {
//	    rt.Strong()
//	}
//	c.Button(ids, a.Keep()).Send()
func (inst AtomsFluid) StyledText(text string) iter.Seq[RichTextScope] {
	return func(yield func(RichTextScope) bool) {
		scope := inst.BeginRichText(text)
		defer func() { scope.End() }()
		yield(scope)
	}
}

// StyledTextColored opens a colored rich text scope as an iterator.
func (inst AtomsFluid) StyledTextColored(cl, bk color.Color, text string) iter.Seq[RichTextScope] {
	return func(yield func(RichTextScope) bool) {
		scope := inst.BeginRichTextColored(cl, bk, text)
		defer func() { scope.End() }()
		yield(scope)
	}
}

// RichTextLabel displays a single styled rich text label. Style the text inside the loop body.
//
//	for rt := range c.RichTextLabel("hello") {
//	    rt.Strong().Italics()
//	}
func RichTextLabel(text string) iter.Seq[RichTextScope] {
	a := Atoms()
	return func(yield func(RichTextScope) bool) {
		scope := a.BeginRichText(text)
		defer func() { LabelAtoms(scope.End().Keep()).Send() }()
		yield(scope)
	}
}

// RichTextLabelColored displays a single colored styled rich text label.
func RichTextLabelColored(cl, bk color.Color, text string) iter.Seq[RichTextScope] {
	a := Atoms()
	return func(yield func(RichTextScope) bool) {
		scope := a.BeginRichTextColored(cl, bk, text)
		defer func() { LabelAtoms(scope.End().Keep()).Send() }()
		yield(scope)
	}
}

// --- iter.Seq-based deferred block scoping for EndETable ---

// Headers opens a deferred header capture scope as an iterator.
// Replaces the BeginHeaders/EndHeaders pair.
//
//	for range et.Headers(0, 0) {
//	    c.Label("Name").Send()
//	}
func (inst EndETableFluid) Headers(key0 uint32, key1 uint32) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.BeginHeaders(key0, key1)
		defer func() { inst.EndHeaders() }()
		yield(functional.NilIteratorValue)
	}
}

// VisibleRange returns the previous frame's visible (row, col) ranges
// reported by egui_table::prepare. Callers use it to skip emitting cells
// and headers that egui_table would immediately cull. The second return
// is false on the first frame a table is shown (no data yet) — callers
// should fall back to emitting the full range in that case.
//
// The effective visible column set is
//
//	[0..numStickyCols) ∪ [colBegin..colEnd)
//
// Sticky columns are always visible regardless of the scrolled window.
// Use ColVisible to test a single column index.
//
// One-frame lag is inherent: prepare() runs during the PREVIOUS frame's
// Rust render, and the drain happens at end-of-frame Sync. When the
// layout or visible range changes abruptly (scroll jumps, resize), the
// first frame after still emits with the stale window; egui_table fills
// the gaps from its block-map cache on the next frame.
//
// Works for both dense and sparse cell-emission patterns: the caller
// decides how to interpret the ranges — typically by guarding each
// `for range et.Cells(row, col)` with ColVisible.
func (inst EndETableFluid) VisibleRange() (rowBegin, rowEnd uint64, colBegin, colEnd, numStickyCols uint32, ok bool) {
	v, ok := CurrentApplicationState.StateManager.GetEtPrefetch(
		widgethandle.Make(inst.id))
	if !ok {
		return 0, 0, 0, 0, 0, false
	}
	return v.RowBegin, v.RowEnd, v.ColBegin, v.ColEnd, v.NumStickyCols, true
}

// ColumnWidths returns the widths egui_table settled on for this table
// last frame, for tables that opted in by calling ApplyWidths (ADR-0151
// §SD4). ok is false until the first frame after such a table has shown —
// the same one-frame lag and first-frame semantics VisibleRange has.
//
// The widths reflect egui_table's reconciliation, not only the user's
// drag: its store-back pass grows a column to fit the widest visible cell
// (table.rs:860). A caller feeding these into a width resolver therefore
// captures grow-to-fit the same way it captures a drag, which matches the
// "fit it, keep it" stance for double-click autofit but does mean widths
// ratchet upward as wider content scrolls into view.
//
// The slice is owned by the state manager and reused across frames; copy
// it if it must outlive this frame.
func (inst EndETableFluid) ColumnWidths() (widths []float32, ok bool) {
	v, ok := CurrentApplicationState.StateManager.GetEtColWidths(
		widgethandle.Make(inst.id))
	if !ok {
		return nil, false
	}
	return v.Widths, true
}

// ColVisible reports whether a given column index will actually be drawn
// this frame, given the prefetched window and sticky count from the
// previous frame. On the first frame after a table is shown (no prefetch
// yet) it returns true for every column so the fallback path still emits
// a full set — ok=false in that case.
func (inst EndETableFluid) ColVisible(col uint32) (visible, ok bool) {
	v, ok := CurrentApplicationState.StateManager.GetEtPrefetch(
		widgethandle.Make(inst.id))
	if !ok {
		return true, false
	}
	if col < v.NumStickyCols {
		return true, true
	}
	return col >= v.ColBegin && col < v.ColEnd, true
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

// Cells opens a deferred cell capture scope as an iterator.
// Replaces the BeginCells/EndCells pair.
//
//	for range et.Cells(row, col) {
//	    c.Label(value).Send()
//	}
func (inst EndETableFluid) Cells(key0 uint64, key1 uint32) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.BeginCells(key0, key1)
		defer func() { inst.EndCells() }()
		yield(functional.NilIteratorValue)
	}
}

// CellsBytes returns this frame's cells map as Send would splice it: a
// self-contained copy a later frame may hand to SendWithRawCells when nothing
// that produced the cells has changed. Call it before Send, which releases
// the scope.
func (inst EndETableFluid) CellsBytes() []byte {
	var b bytes.Buffer
	if err := inst.deferredCells.WriteToFixedKey(&b); err != nil {
		log.Panic().Err(err).Msg("unable to copy the cells deferred-block map")
	}
	return b.Bytes()
}

// SendWithRawCells is Send with the cells map taken from raw — a CellsBytes
// result of an earlier frame — instead of this frame's captures; the headers
// and rows maps are this frame's. The host cannot tell the difference, so
// the caller must have checked that every input to those cells is unchanged,
// and that no cell carries a response it would act on: a cell widget the
// host reports as clicked or hovered needs the live path, which reads the
// response, not this one, which does not.
func (inst EndETableFluid) SendWithRawCells(raw []byte) {
	r := inst.r
	r.WriteOpCode(uint32(EndETableMethodIdBuild))
	r.SpliceRaw(raw)
	r.SpliceDeferredBlockMap(inst.deferredHeaders)
	r.SpliceDeferredBlockMap(inst.deferredRows)
	inst.deferredCells.ReleaseWithHint()
	inst.deferredHeaders.ReleaseWithHint()
	inst.deferredRows.ReleaseWithHint()
	r.SendIntermediate()
}

// Rows opens a deferred row capture scope as an iterator (ADR-0176 SD5).
// Replaces the BeginRows/EndRows pair.
//
//	for range et.Rows(row) {
//	    c.Frame(ids.PrepareSeq(base + row)).Fill(bg).SenseClick().Send()
//	}
//
// The body is replayed into a Ui spanning the WHOLE row across every column,
// before that row's cells run. That makes it the seam for a full-row
// background, hover or click sense — a row painted here reads as continuous
// across egui_table's inter-column gutters, which per-cell painting cannot do.
//
// Because the row body runs first, its widgets sit BEHIND the cells in
// hit-test order. A click-sensing frame here is therefore won by any
// interactive widget in a cell above it (a button, a SelectableLabel) and wins
// everywhere else in the row — which is usually what a selectable row wants,
// but means a row sense cannot override a cell control.
//
// Emit row blocks under the same [EndETableFluid.VisibleRange] gate as cells:
// a row block for a culled row is built and marshalled for nothing. The body
// is replayed at most once per row per frame even though egui_table calls its
// row hook once per region — see the row_ui guard in
// egui2_definition_d_table2.go for why that matters and what it prevents.
func (inst EndETableFluid) Rows(key0 uint64) iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.BeginRows(key0)
		defer func() { inst.EndRows() }()
		yield(functional.NilIteratorValue)
	}
}

// --- iter.Seq-based scoping for NewTable (egui_extras::TableBuilder) ---

// NewTableBody is the body-scope handle yielded by NewTableFluid.Body().
// Tracks the auto-incrementing header / row indices used as deferred
// block map keys. Header() and Row() each capture the current index,
// then push their cells via the inner iterator.
type NewTableBody struct {
	fluid     NewTableFluid
	headerIdx uint32
	rowIdx    uint64
}

// NewTableHeaderRow is yielded by NewTableBody.Header(). Inside the loop
// body, repeated calls to Col() emit one cell each, auto-incrementing
// colIdx for keying into the headers deferred block map.
//
// egui_extras 0.34 only supports a single header row, so multiple calls
// to Header() within one Body() are silently treated as one row by the
// Rust apply (only entries keyed (0, col) are read). The Go helper does
// not enforce this — callers are expected to call Header() at most once.
type NewTableHeaderRow struct {
	body      *NewTableBody
	headerIdx uint32
	colIdx    uint32
}

// NewTableDataRow is yielded by NewTableBody.Row(). One Row() call =
// one row in the body, with a height pushed onto new_table_row_heights.
type NewTableDataRow struct {
	body   *NewTableBody
	rowIdx uint64
	colIdx uint32
}

// Body opens the table-scope iterator. The yielded NewTableBody hands out
// Header() and Row() iterators; Send() is dispatched when the loop exits
// (one frame's table = one Send call). Columns must be pushed via
// NewTableColumn().*.Send() BEFORE entering this loop — the columns are
// drained in registration order at apply time.
//
//	c.NewTableColumn().Initial(200).Resizable(true).Send()
//	c.NewTableColumn().Remainder().AtLeast(240).Send()
//
//	for tbl := range c.NewTable(id).Striped(true).HeaderHeight(28).Body() {
//	    for hdr := range tbl.Header() {
//	        for range hdr.Col() { /* cell 0 */ }
//	        for range hdr.Col() { /* cell 1 */ }
//	    }
//	    for range rows {
//	        for r := range tbl.Row(rowHeight(...)) {
//	            for range r.Col() { /* cell 0 */ }
//	            for range r.Col() { /* cell 1 */ }
//	        }
//	    }
//	}
func (inst NewTableFluid) Body() iter.Seq[*NewTableBody] {
	return func(yield func(*NewTableBody) bool) {
		b := &NewTableBody{fluid: inst}
		defer inst.Send()
		yield(b)
	}
}

// Header opens a header-row scope. egui_extras renders the row at the
// height set via NewTableFluid.HeaderHeight(...) on the parent fluid;
// if HeaderHeight is 0 (default), the Rust apply skips header rendering
// entirely and any cells captured here are dropped at replay.
func (inst *NewTableBody) Header() iter.Seq[*NewTableHeaderRow] {
	return func(yield func(*NewTableHeaderRow) bool) {
		hdr := &NewTableHeaderRow{body: inst, headerIdx: inst.headerIdx}
		inst.headerIdx++
		yield(hdr)
	}
}

// Row opens a data-row scope. The supplied height is pushed onto the
// new_table_row_heights register; row heights drive
// egui_extras::TableBody::heterogeneous_rows on the apply side, so
// per-row variable height is native (no manual fix-up).
func (inst *NewTableBody) Row(height float32) iter.Seq[*NewTableDataRow] {
	return func(yield func(*NewTableDataRow) bool) {
		NewTableRowHeight(height).Send()
		r := &NewTableDataRow{body: inst, rowIdx: inst.rowIdx}
		inst.rowIdx++
		yield(r)
	}
}

// Col opens a header-cell deferred block. Body opcodes between yield
// and return are captured into the headers deferred block map keyed by
// (headerIdx, colIdx), then replayed inside egui_extras' header.col(|ui|...)
// callback at apply time.
func (inst *NewTableHeaderRow) Col() iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.body.fluid.BeginHeaders(inst.headerIdx, inst.colIdx)
		defer func() {
			inst.body.fluid.EndHeaders()
			inst.colIdx++
		}()
		yield(functional.NilIteratorValue)
	}
}

// Col opens a row-cell deferred block. Body opcodes between yield and
// return are captured into the rows deferred block map keyed by
// (rowIdx, colIdx), then replayed inside egui_extras' row.col(|ui|...)
// callback at apply time.
func (inst *NewTableDataRow) Col() iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		inst.body.fluid.BeginRows(inst.rowIdx, inst.colIdx)
		defer func() {
			inst.body.fluid.EndRows()
			inst.colIdx++
		}()
		yield(functional.NilIteratorValue)
	}
}
