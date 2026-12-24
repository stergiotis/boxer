package bindings

import (
	"bytes"
	"encoding/binary"
	"iter"
	"math"

	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/hashing/splitmix64"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
)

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
// leaf's handle so further splits can nest off it. The `frac` is where the
// separator goes, as a fraction of the parent from its left or top edge: what
// the OLD node keeps for DockRight and DockBelow, and what the NEW one takes
// for DockLeft and DockAbove (egui_dock's own documentation says the old node
// in all four cases).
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
