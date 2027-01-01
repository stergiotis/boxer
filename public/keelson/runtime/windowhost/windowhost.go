package windowhost

import (
	"context"
	"github.com/stergiotis/boxer/public/keelson/runtime/inscribe"
	"runtime/pprof"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/kindcheck"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/keelson/runtime/workstatelet"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/ph"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/filepicker"
)

// DebugRender, when set to a non-empty value, logs every window-body
// invocation so we can confirm which windows the user actually saw
// painted. Off by default; enable via WINDOWHOST_DEBUG_RENDER=1 for an
// investigative session.
var DebugRender = env.NewString(env.Spec{
	Name:        "WINDOWHOST_DEBUG_RENDER",
	Description: "non-empty enables per-window-body render logging in the windowhost",
	Category:    env.CategoryDev,
})

// WindowSvgButton and WindowPauseButton show or hide the "Save as SVG…"
// and "Pause" items of the Window menu the host puts in every window's menu
// bar. Both are read once at init into windowSvgButton / windowPauseButton,
// so a frame pays one branch per window per item. Hiding an item removes
// only the affordance: a paused window still offers Resume in its body, and
// the pause and capture verbs stay reachable through their other routes.
// With both hidden, a window without menus of its own has no menu bar unless
// an agent's task works in it or left it.
var (
	WindowSvgButton = env.NewBool(env.Spec{
		Name:        "KEELSON_WINDOW_SVG_BUTTON",
		Default:     "true",
		Description: "show \"Save as SVG…\" in each window's Window menu; false hides it",
		Category:    env.CategoryE("keelson"),
	})
	WindowPauseButton = env.NewBool(env.Spec{
		Name:        "KEELSON_WINDOW_PAUSE_BUTTON",
		Default:     "true",
		Description: "show \"Pause\" / \"Resume\" in each window's Window menu; false hides it",
		Category:    env.CategoryE("keelson"),
	})
)

var (
	windowSvgButton   = WindowSvgButton.Get()
	windowPauseButton = WindowPauseButton.Get()
)

// WindowKeyT identifies one open window. Stable for the lifetime of
// the window; never reused. Encoded as a uint64 because egui's
// per-widget Memory state keys are u64-hashes — keeping the key
// itself a uint64 means the widget id derived for the window scope
// is stable across frames, so position/size/collapsed state persists
// for as long as the window stays open.
type WindowKeyT uint64

// window holds per-open-window state. One per active Open call.
type window struct {
	key      WindowKeyT
	manifest app.Manifest
	// use is what the person did with the window (ADR-0444).
	use      useMeter
	appInst  app.AppI
	mountCtx *app.StaticMountContext
	frameCtx *app.StaticFrameContext
	// frameCtxApp is what Frame() actually receives: frameCtx itself, or a
	// wrapper adding the column-width capability when this host has a state
	// store. frameCtx is kept alongside because the host calls its setters
	// (focus, egui scope) every frame; the wrapper embeds it, so those
	// still land.
	frameCtxApp app.FrameContextI
	// mount is the per-AppI-instance shared Mount/Unmount lifecycle state.
	// Singleton-registered apps return the same AppI for every Open, so two
	// windows over one instance must share one Mount (on first Frame) and one
	// Unmount (when the last window closes) — otherwise the instance sees
	// double Mount/Unmount, double-acquiring and double-releasing resources.
	// Factory-registered apps get a distinct instance (and thus a distinct
	// instMount with refs==1) per window.
	mount      *instMount
	closeReq   bool // set by the in-body Close button or external Close()
	stopReason string

	// stop is the channel behind this window's MountContextI.Cancel()
	// (ADR-0188 §SD2). The host closes it at the closing edge BEFORE the
	// app's Unmount — the "leave" step — so tasks spawned through
	// task.ForApp cascade-cancel and goroutines watching Cancel() wind
	// down while the app is still mounted. stopOnce keeps a shared
	// singleton's carried window from closing it twice.
	stop     chan struct{}
	stopOnce sync.Once
	// lifetime is the scope behind app.MountContextI.Lifetime (ADR-0322, proposed):
	// retired with stop, drained after Unmount and before the bus client
	// closes (windowhost_drain.go).
	lifetime *lifetime.Scope
	// labels carries the window's profiler labels (ADR-0351 §SD1), set on
	// the goroutine that runs its Mount, Frame and Unmount, so goroutines
	// those start inherit them.
	labels context.Context
	// The pause (windowhost_pause.go, ADR-0354): a request and where it
	// came from, under inst.mu, and since when the window is paused, zero
	// while it runs; written under inst.mu on the render goroutine.
	pauseReq    int8
	pauseFrom   string
	pausedSince time.Time
	// pauseH is the outer height the window had when paused, and pauseMinH
	// the paused body's minimum height that keeps it; render goroutine.
	pauseH, pauseMinH float32
	// faultH and faultMinH mirror pauseH/pauseMinH for the fault card
	// (windowhost_fault.go); faultReloadErr holds the last failed Reload
	// error shown inside the card. Render goroutine.
	faultH, faultMinH float32
	faultReloadErr    string

	// appIds is the per-window WidgetIdStack handed to the app via
	// MountCtx.Ids(). The host pre-pushes an instance-unique salt
	// derived from `key` onto this stack at the start of every Frame
	// pass via c.IdScope, so any widget id the app derives is scoped
	// under that salt and cannot collide with ids from another open
	// app whose own instance counter happens to land on the same
	// value. The stack persists across frames; the IdScope wrapper
	// pops the salt at the end of the pass, so the stack is empty
	// between frames.
	appIds *c.WidgetIdStack

	// openFlag is the Go-side companion to egui::Window's
	// `.open(&mut bool)` close affordance. The Rust interpreter mirrors
	// this bool into its window_open_bindings HashMap (keyed by
	// openBindingId, derived deterministically from window.key) and
	// passes &mut at .show() time. When the user clicks the title-bar
	// X, egui flips it to false; the Rust apply code pushes the
	// transition to r10, which StateManager.Sync writes back here via
	// the r10 databinding registered before each c.Window emit. The
	// Frame loop reads openFlag at the end of each pass and triggers
	// Close(key, "user-close") on the false transition.
	openFlag bool

	// focusHandle is the c.Window block handle of this window's last
	// emit. Frame reads WINDOW_TOPMOST off it — one frame late, like
	// every r7 signal — to decide the shell's active window; the zero
	// handle of a window that has not rendered yet resolves to empty
	// flags. Render-thread only.
	focusHandle widgethandle.WidgetHandle

	// place is a one-frame placement computed by an arrangement; placePending
	// emits it as c.WindowPlace before the window's next c.Window.
	// Render-thread only.
	place        Rect
	placePending bool
	// placed says a placement was emitted for the window; unstackSeen that
	// unstackNew looked at its first reported frame. Render-thread only.
	placed      bool
	unstackSeen bool

	// geom is the window's state as of the last completed frame, copied by
	// Frame under inst.mu for readers off the render thread (WindowInfos).
	geom WindowGeom

	// maximized pins the window to the desktop rect left free by the
	// shell's panels. A title-bar double-click toggles it, read off
	// focusHandle one frame late; egui keeps the rect to restore to.
	// Render-thread only.
	maximized bool

	// ops serves the app's operations catalog for this window (ADR-0269);
	// nil when the app declares none or the instance does not serve it.
	// Created on the render goroutine after Mount; read by the operation
	// service off it, hence the atomic.
	ops atomic.Pointer[opengine.Engine]
	// opsTried records that startOps ran. Render-thread only.
	opsTried bool
	// loaded is set once the window's body has met a returned Mount — its
	// own or the shared instance's — and says whether it failed; nil while
	// the window is opening. Read by the operation service off the render
	// goroutine, hence the atomic.
	loaded atomic.Pointer[windowLoad]
	// claimed are the services this window claims (ADR-0414
	// §SD3): written before the window is listed, released at its reap.
	claimed []app.AppIdT
	// opened is when the window was opened; it bounds how long an opening
	// window asks for frames.
	opened time.Time
}

// windowLoad is how a window's open ended.
type windowLoad struct {
	failed bool
	reason string
}

// loadState reports how far the window has come since it opened.
func (w *window) loadState() (load opwire.LoadE, reason string) {
	l := w.loaded.Load()
	switch {
	case l == nil:
		load = opwire.LoadOpening
	case l.failed:
		load, reason = opwire.LoadFailed, l.reason
	default:
		load = opwire.LoadReady
	}
	return
}

// instMount is the Mount/Unmount lifecycle shared by every window pointing
// at one AppI instance. refs is the number of open windows referencing the
// instance; Mount runs when the first window first Frames (capturing the
// mountCtx it used so the matching Unmount uses the same context), and
// Unmount runs when refs drops to zero. Factory-registered apps yield a
// fresh AppI per Open, so each gets its own instMount with refs==1 — the
// refcount only collapses for singleton-registered apps shown in >1 window.
type instMount struct {
	refs     int
	mounted  bool
	mountErr error // sticky; window body renders an error label when set
	mountCtx *app.StaticMountContext
	// carried holds windows that closed while the instance stayed
	// mounted through another window AND whose mount context is the one
	// the instance was Mounted with (singleton shown twice, the first
	// window closing first). Their stop channel and bus client are what
	// the app captured in Mount, so they are released at the LAST
	// release together with the final window's, not at their own reap
	// (ADR-0188 §SD1/§SD2).
	carried []*window
	// toldPaused is what the instance last heard through app.PausableAppI:
	// paused while every window over it is (ADR-0354 §SD2).
	toldPaused bool
	// fault records a recovered mid-Frame panic on this AppI instance
	// (ADR-0448). Written under inst.mu on the render goroutine so
	// WindowInfos off the render thread can read it safely.
	fault *windowFault
}

// Inst is the window host: the registry plus the list of open windows.
// The zero value is unusable; construct via NewInst.
//
// Goroutine safety: split. Open / OpenWithConfig / Close / CloseAll and
// the metadata snapshots guard every touch of host state with inst.mu
// and may be called off the render thread — the open service (ADR-0135)
// invokes OpenWithConfig from bus-handler goroutines, and a window
// opened that way is picked up by the next Frame. App factory ctors run
// on the calling goroutine and must not touch render state (the
// lifecycle contract already reserves rendering for Frame). The render
// surfaces themselves (Frame, RenderAppsMenu, the picker/search state)
// remain single-threaded: render-loop only.
type Inst struct {
	// ctx is the host's lifetime, handed to NewInst: the audit writes made
	// from the render loop (a window opened, paused, closed), which no
	// request carries, run under it. A write under a ctx without a
	// deadline is bounded by the store (chstore.WriteTimeout).
	ctx      context.Context
	registry *app.Registry
	logger   zerolog.Logger

	// density resolves IDS spacing tokens at the active preset
	// (ADR-0032 §SD2); cached once at NewInst.
	density styletokens.DensityE

	// runId + facts are the audit trail wiring. When facts is non-nil,
	// Open writes a "started" app-lifecycle row and reapClosed writes
	// a "stopped" row carrying the supplied runId. Both are best-
	// effort — write errors are logged but never block host activity.
	runId string
	facts factsstore.FactsStoreI
	// state is where workingsets are saved and restored (ADR-0148) and the
	// store the column-width capability hands apps (ADR-0151) — the state
	// table since ADR-0105's Update of 2026-08-15 moved both kinds off
	// `boxer.facts`. nil disables both: no restore, no save, no capability.
	state statestore.StoreI

	// busProvider mints per-app BusI clients over the host's chosen
	// transport (ADR-0026 §SD3/§SD5/§SD4). When non-nil, Open mints a
	// per-app client carrying the app's Manifest.Caps and passes it through
	// MountCtx.Bus(); inprocbus.Inst provides it co-located, natsbus.Provider
	// in a NATS deployment. When nil, MountCtx.Bus() falls back to NoopBus —
	// the M1 shape every app was bootstrapped against.
	busProvider app.BusProvider

	mu      sync.Mutex
	nextKey uint64
	windows []*window

	// frameTimes times each window's Frame on the render goroutine
	// (ADR-0261); read through FrameTimes.
	frameTimes frameTimes

	// pendingRaise queues one window to be raised to the top of egui's
	// stacking on the next Frame — OpenOrRaise's "focus the existing
	// window" half. Written under mu (OpenOrRaise may be called off the
	// render thread like Open); consumed and cleared by Frame on the
	// render thread, where the window's block handle is at hand. A key
	// whose window closed in between matches nothing and the raise is
	// dropped, which is the right answer. Zero = nothing pending.
	pendingRaise WindowKeyT

	// workstatelets is the catalog a workstatelet's id is opened from
	// (ADR-0369, proposed); nil until SetWorkstatelets. Under mu.
	workstatelets *workstatelet.Catalog
	// pendingCaptures are the capture requests the next Frame answers
	// (RequestWorkstateletCapture). Written under mu, consumed by Frame.
	pendingCaptures []func(doc workstatelet.Doc, err error)

	// pendingArrange queues one whole-desktop arrangement (Arrange) for the
	// next Frame. Written under mu, consumed by Frame like pendingRaise.
	pendingArrange ArrangeE
	// pendingArrangeKeys limits pendingArrange to these windows; empty is
	// every window (ArrangeWindows).
	pendingArrangeKeys []WindowKeyT
	// pendingPlaces queues one-frame placements by window key (Place).
	// Written under mu, consumed by Frame.
	pendingPlaces map[WindowKeyT]Rect
	// arranging is the arrangement in progress across frames (stepArrange);
	// nil when none. Render-thread only.
	arranging *arrangeRun

	// The tiled desktop (ADR-0346). layout, layoutParams, tileOrder (main
	// first) and floating (the windows out of the layout by choice) are
	// written under mu by their setters and read by Frame; tileDirty marks
	// an input change for the next Frame. tiling, tileCells, tileMins and
	// tileWork are the live plan (stepTiling): render-thread only.
	layout       LayoutE
	layoutParams LayoutParams
	tileOrder    []WindowKeyT
	// tilePinned are windows held right behind the main one, so a window
	// that opens does not push them out of the stack's visible part.
	tilePinned map[WindowKeyT]bool
	floating   map[WindowKeyT]bool
	tileDirty  bool
	tiling     *tileRun
	tileCells  map[WindowKeyT]Rect
	tileMins   map[WindowKeyT][2]float32
	tileWork   Rect
	// The shell's chords (ADR-0346 §SD5, stepChords). prevActiveKey is the
	// window that was active before the current one, for Alt+Tab;
	// layoutBeforeMonocle is what Alt+F returns to; snap is the last snap,
	// for the half-to-quarter step. All written on the render thread under
	// mu.
	prevActiveKey       WindowKeyT
	layoutBeforeMonocle LayoutE
	snap                snapState

	// mountState shares Mount/Unmount lifecycle across windows that point at
	// the same AppI instance (singleton-registered apps). Keyed by the AppI
	// interface value; an entry is created on Open and removed when its last
	// window is reaped.
	mountState map[app.AppI]*instMount

	// warnedNoComposer remembers which app ids have already been reported
	// as declaring Manifest.Workingset without implementing
	// app.WorkingsetComposerI (ADR-0148 §SD4) — the check can only run at
	// the first save attempt, and the mismatch is worth saying once, not
	// once per window close.
	warnedNoComposer map[app.AppIdT]struct{}

	// Per-window "Save as SVG" affordance (M2 of the per-window SVG
	// export plan). One singleton picker for all windows — when a
	// window's Save button is clicked, pendingExportKey records which
	// window the picker is collecting a path for; the picker render
	// runs once per Frame at the top level and, on commit, calls
	// `c.ExportSvgWindow(handle, path, true)` against the recorded
	// key. Re-preparing the window id at export time is mandatory
	// because the in-loop `c.Window(...)` call already consumed the
	// original handle this frame.
	pendingExportKey WindowKeyT
	// fpSaveSvg is built on the first Frame, when the id stack is at hand;
	// dialogWidths and dialogTasks hold what the setters were given before.
	fpSaveSvg    *filepicker.Dialog
	dialogWidths *colwidth.Resolver
	dialogTasks  task.TaskApiI

	// activeKey names the shell's active window — the one whose frame
	// context reads focused (FrameContextI.WindowFocused), and therefore the one
	// instance process-global input like the Ctrl+Enter chord belongs
	// to. Derived each Frame by pickActiveWindow from the windows' r7
	// WINDOW_TOPMOST reports; zero while no window is open. Mutated
	// only inside Frame: render-thread only, like searchText below.
	activeKey WindowKeyT

	// desktop is the desktop's state as of the last completed frame,
	// copied by Frame under mu (DesktopInfo).
	desktop DesktopInfo

	// launcher renders every launcher surface: the empty-state pane and the
	// Apps ▾ menu (ADR-0214 §SD2). The query, the facet filters and the
	// selection live on it rather than here — they used to be host fields
	// shared by two render paths that had drifted into unequal abilities, and
	// moving them behind one component is what makes that drift unexpressible.
	//
	// nil is tolerated: a host constructed without one renders an empty-state
	// pane that says so, which is what the screenshot-tour path and the
	// windowhost's own tests get.
	launcher launcherI

	// caps holds window captures the dispatcher asked for (ADR-0269
	// §SD11).
	caps captures
	// stages is the capture service a window's stage goes through
	// (windowhost_stage.go).
	stages stages
	// renderGoroutine is the id of the goroutine running Frame, recorded
	// each Frame so the dispatcher can refuse requests made on it.
	renderGoroutine atomic.Uint64

	// opsListener hears every change a window's engine logs (ADR-0269
	// §SD8); nil hears nothing. Set before the first Frame.
	opsListener func(key uint64, e opengine.LogEntry)
	// pauseAudit hears every pause and resume (ADR-0354 §SD5).
	pauseAudit func(PauseEvent)
	// useAudit hears what the person did with each window as it leaves
	// (ADR-0444); lastUse is where their latest input went, render
	// goroutine only.
	useAudit func(WindowUse)
	lastUse  lastUse
	// serviceClaims is where a window's needed services are claimed
	// (ADR-0414 §SD3); nil on a host without a service host.
	serviceClaims ServiceClaimsI
	// opsBracket gives each window's engine its apply bracket (ADR-0343
	// §SD5); nil gives none.
	opsBracket OpsBracketFactory

	// overlay draws the marks agents ask for (ADR-0297), after every
	// window; dialogModal is whether the agent chrome drew a modal this
	// frame, which hides it. Render goroutine.
	overlay     *inscribe.Overlay
	dialogModal bool
	// agentChrome draws the host chrome of the app operations contract
	// (ADR-0269 §SD5): its part of the Window menu of each window a task
	// works in, and the host's dialogs. nil draws nothing. Set before the
	// first Frame.
	agentChrome AgentChromeI
	// cards draws the cards of the person's queue (ADR-0324). nil
	// draws nothing. Set before the first Frame.
	cards CardsChromeI
	// onInput hears the person's input; lastInput is the last frame's
	// (windowhost_input.go).
	onInput   func(now time.Time)
	lastInput inputSeen
	// inputSeenOnce says lastInput holds a frame's input.
	inputSeenOnce bool
	// lastInputKey is the window that was active at the person's last input.
	lastInputKey atomic.Uint64

	// drains bounds and counts the drain step of the closing edge
	// (windowhost_drain.go).
	drains drainState

	// mountValues are handed to every app the host mounts
	// (MountContextI.MountValue); SetMountValue before the first Open.
	mountValues map[any]any
}

// SetMountValue hands v under key to every app mounted after the call
// (MountContextI.MountValue): what the host built once — the cell declaration —
// reaches the app as that one copy. Call it before the first Open.
func (inst *Inst) SetMountValue(key any, v any) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.mountValues == nil {
		inst.mountValues = make(map[any]any)
	}
	inst.mountValues[key] = v
}

// NewInst constructs a WindowHost backed by registry. logger is used
// for per-window mount/frame errors; per-app loggers (with app_id pre-
// tagged) are derived from it at Open time.
//
// Audit-trail wiring (optional but recommended for production use):
// call SetAudit(runId, facts) after construction; once set, Open and
// reapClosed emit app-lifecycle rows so the persistence layer carries
// a per-window open/close trail correlated with the runtime-start row
// that runId points at.
func NewInst(ctx context.Context, registry *app.Registry, logger zerolog.Logger) (inst *Inst) {
	inst = &Inst{
		ctx:          ctx,
		registry:     registry,
		logger:       logger,
		density:      styletokens.ActiveDensity(),
		layoutParams: DefaultLayoutParams,
		mountState:   make(map[app.AppI]*instMount),
		overlay:      inscribe.NewOverlay(inscribe.NewScene()),
	}
	return
}

// saveDialog returns the SVG-save dialog, building it on first use under the
// frame's id stack with whatever SetDialogColumnWidths / SetDialogTasks
// supplied before.
func (inst *Inst) saveDialog(ids *c.WidgetIdStack) *filepicker.Dialog {
	if inst.fpSaveSvg == nil {
		inst.fpSaveSvg = filepicker.New(ids, "windowhost-save-svg", filepicker.Options{
			Mode:            filepicker.ModeSave,
			Extensions:      []string{".svg"},
			DefaultFilename: "window.svg",
			StartAtOsHome:   true,
			ColumnWidths:    inst.dialogWidths,
			Tasks:           inst.dialogTasks,
		})
	}
	return inst.fpSaveSvg
}

// SetBus attaches a bus provider to the window host. Once set, each Open
// mints a per-app BusI client (gated on the app's Manifest.Caps) and threads
// it through MountCtx.Bus() so apps can publish/subscribe/request (ADR-0026
// §SD3/§SD5). The provider chooses the transport: inprocbus.Inst co-located,
// natsbus.Provider in a NATS deployment (§SD4) — apps never see it. Passing
// nil clears the wiring (subsequent Opens hand out NoopBus). Calling SetBus
// after windows have been opened only affects subsequent Opens — already-
// mounted windows keep the bus they were given.
// AllocateInstanceKey mints an instance key from the allocator windows draw
// from, for a host-side instance that is not a window — a service the
// service host mounts (ADR-0352 §SD2) — so no two instances of
// this host, window or not, share a key.
func (inst *Inst) AllocateInstanceKey() (key uint64) {
	inst.mu.Lock()
	inst.nextKey++
	key = inst.nextKey
	inst.mu.Unlock()
	return
}

func (inst *Inst) SetBus(provider app.BusProvider) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.busProvider = provider
}

// SetAudit attaches a runId + FactsStoreI to the window host. Once
// set, every Open emits an "app-lifecycle started" row and every
// reapClosed emits a "stopped" row carrying the supplied StopReason.
// Both writes are best-effort; a failure to persist is logged at warn
// level but never bubbles up to the caller.
//
// Calling SetAudit after windows have been opened is supported but
// won't retroactively emit started rows for windows that are already
// open — audit is forward-only from the point of attachment.
func (inst *Inst) SetAudit(runId string, facts factsstore.FactsStoreI) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.runId = runId
	inst.facts = facts
}

// SetState attaches the state store workingsets and column-width overrides
// live in (ADR-0105 Update 2026-08-15). Once set, a plain open of a
// participating app restores its saved workingset, a close saves it, and
// every window opened afterwards carries the column-width capability over
// this store. Like SetAudit it is forward-only: windows already open keep
// the frame context they were opened with.
func (inst *Inst) SetState(state statestore.StoreI) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.state = state
}

// SetDialogColumnWidths persists the column widths of the dialogs the window
// host raises itself (the SVG-save picker) through res, which the caller
// builds with filepicker.NewColumnWidths, shares with any other dialog host
// and flushes each frame. It is separate from the per-app capability the
// frame context carries: these dialogs are the host's, not an app's.
func (inst *Inst) SetDialogColumnWidths(res *colwidth.Resolver) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.dialogWidths = res
	if inst.fpSaveSvg != nil {
		inst.fpSaveSvg.Opts.ColumnWidths = res
	}
}

// SetDialogTasks publishes the filter searches of the dialogs the window host
// raises itself as background tasks (ADR-0038) through tasks, an API the
// caller builds under filepicker.AppId — these dialogs are the host's, so
// their tasks are not any app's.
func (inst *Inst) SetDialogTasks(tasks task.TaskApiI) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.dialogTasks = tasks
	if inst.fpSaveSvg != nil {
		inst.fpSaveSvg.Opts.Tasks = tasks
	}
}

// Open allocates a new window for the given AppId. Returns the fresh
// key on success; an error if the registry doesn't know the Id or the
// ctor fails. The window is mounted lazily on first Frame; if Mount
// fails the window stays open with an error label so the user can
// Close it.
//
// For an app that declares Manifest.Workingset this is also the restore
// path: OpenWithConfig looks up the app's stored record and, when one is
// usable, opens the window carrying it (ADR-0148 §SD5).
//
// A workstatelet's id opens the windows its document lists instead of a
// window of its own (ADR-0369 (proposed) §SD3); key is then the document's
// first window that opened.
func (inst *Inst) Open(appId app.AppIdT) (key WindowKeyT, err error) {
	if m, ok := inst.registry.LookupManifest(appId); ok && m.Kind == app.KindWorkstatelet {
		var opened []WindowKeyT
		opened, _, err = inst.OpenWorkstatelet(appId)
		if len(opened) > 0 {
			key = opened[0]
		}
		return
	}
	key, err = inst.OpenWithConfig(appId, "", nil)
	return
}

// OpenOrRaise opens appId — unless a window over that app is already
// open, in which case that window is queued to be raised instead of a
// second one stacking. This is the affordance a recurring global
// shortcut wants (F1 → help): the first press opens, every further
// press brings the same window back to the front.
//
// The raise runs on the next Frame, and egui's stacking then reports
// the window topmost — so it also becomes the shell's active window
// (FrameContextI.WindowFocused), exactly as a fresh open would be: both halves
// end with the window on top and focused. The oldest window wins when
// several show the app. opened reports which half ran.
func (inst *Inst) OpenOrRaise(appId app.AppIdT) (key WindowKeyT, opened bool, err error) {
	inst.mu.Lock()
	for _, w := range inst.windows {
		if w.manifest.Id == appId && !w.closeReq {
			inst.pendingRaise = w.key
			key = w.key
			inst.mu.Unlock()
			return
		}
	}
	inst.mu.Unlock()
	opened = true
	key, err = inst.Open(appId)
	return
}

// maxLaunchConfigBytes caps the launch-config payload accepted at the
// host boundary (ADR-0135 §SD6 — the request is persisted as an audit
// fact, so the cap also bounds the row). Enforced before any decode.
const maxLaunchConfigBytes = 64 << 10

// OpenWithConfig allocates a new window for appId carrying a launch
// config (ADR-0135): kind names the config's vocabulary kind and cfg is
// the config DTO's facts-CBOR bytes, delivered untouched to the app via
// MountContextI.LaunchConfig at Mount (§SD4). Empty kind + nil cfg is a
// plain open, exactly Open's behaviour.
//
// Boundary validation, in order: target manifest exists → the manifest's
// LaunchKind accepts kind (an argument-carrying open of an app with an
// empty LaunchKind is refused, §SD3) → size cap → the bytes decode as
// the claimed kind (kindcheck). Refusals are returned as named errors —
// the bus-facing open service turns them into LaunchReply refusals,
// never silent drops (§SD1).
//
// A plain open of a workingset participant (ADR-0148 §SD5) is where the
// host supplies a config of its own: the stored record for the app is
// looked up and, when it survives the same boundary rules, the open
// proceeds as a config-carrying one with LaunchReasonRestore. Restore
// therefore has no second delivery channel — the app decodes a launch
// config in Mount either way, and reads MountContextI.LaunchReason to
// tell the two tiers apart.
func (inst *Inst) OpenWithConfig(appId app.AppIdT, kind string, cfg []byte) (key WindowKeyT, err error) {
	return inst.openBy(inst.defaultOpener(), appId, kind, cfg)
}

// openBy is OpenWithConfig with who asks for the window.
func (inst *Inst) openBy(by Opener, appId app.AppIdT, kind string, cfg []byte) (key WindowKeyT, err error) {
	return inst.openByOptions(by, appId, kind, cfg, false)
}

func (inst *Inst) openByOptions(by Opener, appId app.AppIdT, kind string, cfg []byte, skipRestore bool) (key WindowKeyT, err error) {
	if len(cfg) == 0 {
		// The wire cannot distinguish nil from empty; normalise so a
		// plain open always delivers nil through LaunchConfig (§SD4).
		cfg = nil
	}
	m, ok := inst.registry.LookupManifest(appId)
	if !ok {
		err = eb.Build().Str("id", string(appId)).Errorf("windowhost: app not registered")
		return
	}
	// A workstatelet is opened by the person, through Open; a launch
	// request or a task's launch reaches this door directly and is refused
	// (ADR-0369 (proposed) §SD5).
	if m.Kind == app.KindWorkstatelet {
		err = eb.Build().Str("id", string(appId)).
			Errorf("a workstatelet opens from the launcher or at boot, not through a launch request")
		return
	}
	// Every open passes here — launcher, launch request, agent, seed — so
	// this is where the launch limit holds (ADR-0272 §SD3).
	if !inst.registry.Launchable(appId) {
		err = eb.Build().Str("id", string(appId)).
			Errorf("windowhost: app is not launchable in this process (KEELSON_LAUNCHABLE_APPS_WHERE)")
		return
	}
	if kind == "" && len(cfg) > 0 {
		err = eb.Build().Str("id", string(appId)).Int("len", len(cfg)).
			Errorf("windowhost: launch config bytes without a config kind")
		return
	}
	reason := app.LaunchReasonPlain
	if kind != "" {
		reason = app.LaunchReasonCaller
	} else if !skipRestore {
		if restored := inst.restoreWorkingset(m); len(restored) > 0 {
			// From here the open is indistinguishable from a config-carrying
			// one — same validation ladder, same singleton refusal, same
			// delivery at Mount. Only the reason on the mount context, and
			// the caller on the audit row, say where the bytes came from.
			kind = m.LaunchKind
			cfg = restored
			reason = app.LaunchReasonRestore
		}
	}
	if kind != "" {
		if len(cfg) == 0 {
			err = eb.Build().Str("id", string(appId)).Str("kind", kind).
				Errorf("windowhost: config kind claimed but config is empty")
			return
		}
		if m.LaunchKind == "" {
			err = eb.Build().Str("id", string(appId)).Str("kind", kind).
				Errorf("windowhost: app accepts no launch config (manifest LaunchKind is empty)")
			return
		}
		if m.LaunchKind != kind {
			err = eb.Build().Str("id", string(appId)).Str("kind", kind).Str("launchKind", m.LaunchKind).
				Errorf("windowhost: config kind does not match the app's LaunchKind")
			return
		}
		if len(cfg) > maxLaunchConfigBytes {
			err = eb.Build().Str("id", string(appId)).Int("len", len(cfg)).Int("max", maxLaunchConfigBytes).
				Errorf("windowhost: launch config exceeds the size cap")
			return
		}
		if cErr := kindcheck.Check(kind, cfg); cErr != nil {
			err = eb.Build().Str("id", string(appId)).Str("kind", kind).
				Errorf("windowhost: launch config bytes refused: %w", cErr)
			return
		}
		// The config crosses into host-owned state at Mount; copy so a
		// caller recycling its buffer can't mutate the delivered bytes.
		cfg = append([]byte(nil), cfg...)
	}
	a, err := inst.registry.Open(appId)
	if err != nil {
		err = eh.Errorf("windowhost: open: %w", err)
		return
	}
	inst.mu.Lock()
	// Config is delivered at Mount and Mount runs once per AppI instance;
	// a singleton-registered app that already has a window can never
	// consume a fresh config, so refuse rather than drop it silently.
	if kind != "" {
		if ms := inst.mountState[a]; ms != nil && ms.refs > 0 {
			inst.mu.Unlock()
			// A restore is a config delivery too (ADR-0148 §SD5), so it
			// meets the same refusal — which is how the requirement that
			// participants be factory-registered gets enforced. The reason
			// rides the structured data so the two cases are tellable
			// apart in the log.
			err = eb.Build().Str("id", string(appId)).Str("kind", kind).Str("reason", reason.String()).
				Errorf("windowhost: app instance is already open (singleton registration); launch config would never be delivered")
			return
		}
	}
	inst.nextKey++
	key = WindowKeyT(inst.nextKey)
	// Mint a per-app bus client when a provider is attached. The provider
	// chooses the transport (inprocbus co-located, natsbus in deployment);
	// the per-app caps below are baked in at construction. When no provider
	// is set, busC stays nil and falls through to NoopBus inside
	// NewStaticMountContext.
	var busC app.BusI
	var storageC app.StorageI
	if inst.busProvider != nil {
		// Compute the full cap set before minting: manifest caps plus the
		// host-injected persist cap for apps declaring PersistedKeys, so the
		// transport-agnostic provider needs no post-hoc AddCap.
		// Copy the manifest caps before minting so a later AddCap on the client
		// (capbroker grants) can never alias-mutate the manifest's slice.
		caps := append([]app.SubjectFilter(nil), m.Caps...)
		caps = append(caps, persist.CapsFor(m.SubjectAlias(), m.PersistedKeys)...)
		client, busErr := inst.busProvider.NewBusClient(m.Id, caps)
		if busErr != nil {
			inst.logger.Warn().Err(busErr).Str("appId", string(m.Id)).
				Msg("windowhost: bus client construction failed; using NoopBus")
		} else {
			busC = client
			// Per-instance attribution for the live subscription table
			// (ADR-0188 §SD1); optional capability, so a transport that
			// does not carry it is simply unattributed.
			if bi, ok := client.(app.BusInstanceI); ok {
				bi.SetInstanceKey(uint64(key))
			}
			// Storage client wraps the same bus client so MountCtx.Storage()
			// shares the per-app permission set with MountCtx.Bus().
			sc, sErr := persist.NewClient(busC, m.SubjectAlias())
			if sErr != nil {
				inst.logger.Warn().Err(sErr).Str("appId", string(m.Id)).
					Msg("windowhost: persist client construction failed; using NoopStorage")
			} else {
				storageC = sc
			}
		}
	}
	// Per-window logger: app_id + instance_id pre-tagged so any zerolog
	// event the app emits surfaces with the full identity tuple
	// (run_id is added by runinfo.TagLogger on the carousel's global
	// logger; AppLogger adds app_id; we add instance_id here).
	perWindowLogger := app.AppLogger(inst.logger, m.Id).
		With().Uint64("instance_id", uint64(key)).Logger()
	// A real stop channel per window (ADR-0188 §SD2): Cancel() fires at
	// the closing edge, before Unmount. Before this the host passed nil,
	// which selects never, so task.ForApp's cascade-cancel was inert.
	stop := make(chan struct{})
	scope := lifetime.New(nil)
	mountCtx := app.NewStaticMountContext(m.Id, perWindowLogger, storageC, busC, stop)
	mountCtx.SetLifetime(scope)
	mountCtx.SetInstanceKey(uint64(key))
	mountCtx.SetRunId(inst.runId)
	mountCtx.SetLaunchConfig(cfg)
	mountCtx.SetLaunchReason(reason)
	for k, v := range inst.mountValues {
		mountCtx.SetMountValue(k, v)
	}
	// The column-width store (ADR-0151 M4) is a mount value under colwidth's
	// key (ADR-0396 §4), set only when a state store exists: its absence is
	// how an app learns there is nowhere durable to put widths.
	if inst.state != nil {
		mountCtx.SetMountValue(colwidth.StoreKey{}, colwidth.StoreI(inst.state))
	}
	appIds := c.NewWidgetIdStack()
	mountCtx.SetIds(appIds)
	frameCtx := app.NewStaticFrameContext(mountCtx)
	// The window may ask to be closed (FrameContextI.CloseWindow). Close marks the
	// request under inst.mu, which the render loop does not hold across an
	// app's Frame, and the window is reaped at the end of the frame.
	frameCtx.SetWindowClose(func(reason string) { inst.Close(key, selfCloseReason(reason)) })
	// The window may have the host draw what it emitted into buffers off
	// the window (FrameContextI.RenderStage, ADR-0417 §SD5).
	frameCtx.SetStageHost(inst.newStageHost(key, m.Id))
	var frameCtxApp app.FrameContextI = frameCtx
	// Share Mount/Unmount state per AppI instance: a second window over a
	// singleton-registered app reuses the existing instMount (refs++), so the
	// instance is Mounted once and Unmounted only when its last window closes.
	ms := inst.mountState[a]
	if ms == nil {
		ms = &instMount{}
		inst.mountState[a] = ms
	}
	ms.refs++
	w := &window{
		key:         key,
		manifest:    m,
		appInst:     a,
		mountCtx:    mountCtx,
		frameCtx:    frameCtx,
		frameCtxApp: frameCtxApp,
		appIds:      appIds,
		mount:       ms,
		openFlag:    true,
		stop:        stop,
		lifetime:    scope,
		labels:      task.LabelContext(m.Id, uint64(key)),
		opened:      time.Now(),
	}
	// Before Mount, which the first frame runs. Taken under mu so the
	// window is never seen without the claims its close releases.
	inst.claimServicesLocked(w)
	inst.windows = append(inst.windows, w)
	runId := inst.runId
	facts := inst.facts
	inst.mu.Unlock()

	if facts != nil {
		_, wErr := facts.WriteAppLifecycle(inst.ctx, factsstore.AppLifecycleRow{ //boxer:lint disable=CS020 reason="the host's lifetime ctx, given at construction (ADR-0395): a window opens from the render loop, which carries no ctx per call"
			RunId:   runId,
			AppId:   m.Id,
			TileKey: uint64(key),
			Phase:   factsstore.AppLifecyclePhaseStarted,
			Opener:  by.By, OpenerApp: by.App,
		})
		if wErr != nil {
			inst.logger.Warn().Err(wErr).
				Str("id", string(m.Id)).
				Uint64("windowKey", uint64(key)).
				Msg("windowhost: write app-lifecycle started failed")
		}
		if reason == app.LaunchReasonRestore {
			// Audit the restore as what it is — a launch nobody asked for
			// by name (ADR-0148 §SD6). Caller-delivered opens are attributed
			// by the open service from the bus envelope; this one has no
			// envelope, so the synthetic id stands in. A plain open that
			// arrived over the bus and then restored writes both rows — the
			// caller's plain request and this restore — which is the honest
			// record of what happened. Best-effort, like every audit write.
			_, lErr := facts.WriteLaunch(inst.ctx, factsstore.LaunchRow{ //boxer:lint disable=CS020 reason="the host's lifetime ctx, given at construction (ADR-0395): a window opens from the render loop, which carries no ctx per call"
				RunId:       runId,
				CallerAppId: WorkingsetCallerAppId,
				TargetAppId: m.Id,
				TileKey:     uint64(key),
				ConfigKind:  kind,
				Config:      cfg,
			})
			if lErr != nil {
				inst.logger.Warn().Err(lErr).
					Str("id", string(m.Id)).
					Uint64("windowKey", uint64(key)).
					Msg("windowhost: write restored-launch fact failed")
			}
		}
	}
	return
}

// CloseAll marks every open window for reaping with the supplied
// StopReason. Used by the carousel on shutdown to leave a clean audit
// trail — without it, windows still mounted at process exit would
// have "started" rows in the facts table but no matching "stopped"
// rows. Call Frame once after CloseAll to drive reap; or call ReapAll
// for out-of-render-loop teardown.
func (inst *Inst) CloseAll(reason string) {
	inst.mu.Lock()
	for _, w := range inst.windows {
		w.closeReq = true
		w.stopReason = reason
	}
	inst.mu.Unlock()
}

// ReapAll runs Unmount and writes "stopped" lifecycle rows for every
// currently-open window, then empties the slice. Unlike reapClosed
// (which fires after the render pass), this is the shutdown path —
// call it from a defer in the carousel main after the render loop
// has exited so closing-window audit rows still get written. ctx is the
// shutdown's: the drains run within the shutdown budget cut from it and
// the stop rows are written under it.
func (inst *Inst) ReapAll(ctx context.Context, reason string) {
	inst.mu.Lock()
	wins := inst.windows
	inst.windows = nil
	runId := inst.runId
	facts := inst.facts
	inst.mu.Unlock()

	// Every instance is unmounted first, on this goroutine; their drains
	// then run in parallel within one shutdown budget (ADR-0322, proposed).
	cls := make([]closing, 0, len(wins))
	for _, w := range wins {
		cls = append(cls, inst.reapWindow(ctx, w, reason, "windowhost: unmount on shutdown error"))
	}
	inst.releaseAll(ctx, cls, facts, runId)
}

// releaseMount decrements the shared per-AppI-instance mount refcount for w
// and returns the context to Unmount with when w was the last window
// referencing that instance (nil otherwise — another window still holds it,
// or the instance was never mounted). Removes the mountState entry on last
// release. Takes the host lock; the returned Unmount runs outside it so an
// Unmount that re-enters the host cannot deadlock.
//
// stillShared distinguishes the two nil cases: true means another window
// kept the instance alive (only possible for a singleton-registered app
// shown more than once), false with a nil context means the instance was
// never mounted. The workingset save (ADR-0148) needs the distinction —
// there is nothing to save from an unmounted instance, and nothing this
// window may save from a shared one.
func (inst *Inst) releaseMount(w *window) (unmountCtx *app.StaticMountContext, stillShared bool, carried []*window) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	ms := w.mount
	if ms == nil {
		return
	}
	ms.refs--
	if ms.refs > 0 {
		stillShared = true
		if ms.mounted && ms.mountCtx == w.mountCtx {
			// The instance was Mounted with THIS window's context; its
			// stop channel and bus client are what the app holds. Carry
			// them to the last release (ADR-0188 §SD1/§SD2).
			ms.carried = append(ms.carried, w)
			carried = ms.carried
		}
		return
	}
	delete(inst.mountState, w.appInst)
	carried = ms.carried
	if ms.mounted {
		unmountCtx = ms.mountCtx
	}
	return
}

// setLabels gives the calling goroutine the window's profiler labels
// (ADR-0351 §SD1); a window built without them, as tests build one, sets
// none.
func (w *window) setLabels() {
	if w.labels != nil {
		pprof.SetGoroutineLabels(w.labels)
	}
}

// leave closes a window's stop channel and retires its lifetime scope — the
// first step of the closing edge (ADR-0188 §SD2). Idempotent.
func (w *window) leave() {
	w.stopOnce.Do(func() {
		if w.stop != nil {
			close(w.stop)
		}
	})
	if w.lifetime != nil {
		w.lifetime.Retire()
	}
}

// unload closes a window's bus client — the last step of the closing edge
// (ADR-0188 §SD1): every subscription the instance created and every
// runtime grant it received are released with it. Hosts without a
// transport hold a NoopBus, which has no closer, and skip. Idempotent
// through the client.
func (w *window) unload(logger zerolog.Logger) {
	bc, ok := w.mountCtx.Bus().(app.BusCloserI)
	if !ok {
		return
	}
	if cErr := bc.Close(); cErr != nil {
		logger.Warn().Err(cErr).
			Str("id", string(w.manifest.Id)).
			Uint64("windowKey", uint64(w.key)).
			Msg("windowhost: bus client close")
	}
}

// reapWindow runs one reaped window's closing-edge work, outside the host
// lock so an Unmount that re-enters the host cannot deadlock: pull the
// workingset (ADR-0148 §SD4 — before Unmount, which tears the app down),
// then Unmount. reason is the stop reason the caller settled on; it also
// lands on the workingset row as save provenance. unmountMsg names the
// caller's context in the failure log (reap vs shutdown).
//
// The closing edge runs in a fixed order (ADR-0188 §SD2, documented on
// AppI): leave — close the stop channel and retire the lifetime scope, so
// Cancel() fires and tasks cascade-cancel while the app is still mounted;
// unmount — the workingset pull and the app's own Unmount, with its bus
// still usable; drain — wait for the lifetime scope (ADR-0322, proposed);
// unload — close the bus client, releasing every subscription and runtime
// grant the instance still held. reapWindow runs leave and unmount and
// returns the rest as cl, for the caller to drain and release
// (windowhost_drain.go). A window that closes while its singleton instance
// stays mounted through another window releases nothing the app may still
// be holding: if it is the mounting window its resources are carried to
// the last release, otherwise its own (unobserved) stop channel and client
// close now.
func (inst *Inst) reapWindow(ctx context.Context, w *window, reason string, unmountMsg string) (cl closing) {
	cl = closing{w: w, reason: reason}
	inst.reportUse(w)
	inst.frameTimes.forget(w.key)
	inst.releaseServices(w)
	inst.releaseStages(w.key)
	uc, shared, carried := inst.releaseMount(w)
	if shared {
		inst.warnWorkingsetSharedInstance(w)
		if !containsWindow(carried, w) {
			w.leave()
			w.unload(inst.logger)
		}
		inst.mu.Lock()
		tell, paused := inst.instancePausedLocked(w)
		inst.mu.Unlock()
		if p, ok := w.appInst.(app.PausableAppI); ok && tell {
			w.setLabels()
			pErr := ph.Guard(func() error {
				p.SetPaused(paused)
				return nil
			})
			pprof.SetGoroutineLabels(context.Background())
			if pErr != nil {
				inst.logger.Warn().Err(pErr).Str("id", string(w.manifest.Id)).Uint64("windowKey", uint64(w.key)).Bool("paused", paused).
					Msg("windowhost: SetPaused panicked on shared-window close")
			}
		}
		return
	}
	if uc == nil {
		// Never mounted: no state was ever built, so there is nothing to
		// compose and nothing to unmount; only this window's own
		// resources go.
		w.leave()
		w.unload(inst.logger)
		return
	}
	// leave
	for _, cw := range carried {
		cw.leave()
	}
	w.leave()
	// unmount, under the window's profiler labels
	w.setLabels()
	inst.saveWorkingset(ctx, w, reason)
	// A panic in one app's Unmount is that app's failed Unmount: the reap
	// goes on to the other windows (ADR-0386).
	umErr := ph.Guard(func() error { return w.appInst.Unmount(uc) })
	pprof.SetGoroutineLabels(context.Background())
	if umErr != nil {
		inst.logger.Warn().Err(umErr).
			Str("id", string(w.manifest.Id)).
			Uint64("windowKey", uint64(w.key)).
			Msg(unmountMsg)
	}
	// drain, then unload: the caller's
	cl.unload = append(append(cl.unload, carried...), w)
	return
}

// selfCloseReason is the lifecycle row's reason for a window its own app
// asked to close, so the row tells that close from the person's and from
// the host's.
func selfCloseReason(reason string) string {
	if reason == "" {
		return "self-close"
	}
	return "self-close: " + reason
}

func containsWindow(ws []*window, w *window) (found bool) {
	if slices.Contains(ws, w) {
		found = true
		return
	}
	return
}

// Close requests removal of the window with the given key, attaching
// an optional reason that lands in the "stopped" app-lifecycle row.
// The actual Unmount + slice removal happens at the end of the
// current frame (Frame()) so we don't pull state out from under an
// in-flight body. Closing an unknown key is a no-op.
func (inst *Inst) Close(windowKey WindowKeyT, reason string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, w := range inst.windows {
		if w.key == windowKey {
			w.closeReq = true
			if reason != "" {
				w.stopReason = reason
			}
			return
		}
	}
}

// OpenWindows returns the keys of currently open windows in
// declaration order (== the order in which they were Open()'d).
// Primarily a test helper.
func (inst *Inst) OpenWindows() (keys []WindowKeyT) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	keys = make([]WindowKeyT, 0, len(inst.windows))
	for _, w := range inst.windows {
		keys = append(keys, w.key)
	}
	return
}

// Len returns the number of open windows.
func (inst *Inst) Len() (n int) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	n = len(inst.windows)
	return
}

// WindowInfo is a public, read-only snapshot of one open window's
// metadata, returned by WindowInfos for runtime introspection (ADR-0094
// §SD8) without exposing the private window state.
type WindowInfo struct {
	Key     WindowKeyT
	AppId   app.AppIdT
	Display string
	Title   string
	Surface app.SurfaceE
	// Topics is the app's subject classification (ADR-0158 §SD2), copied
	// from the manifest so a window row is readable without joining the
	// app table. Multi-valued: a window has no single category.
	Topics []app.TopicT
	// Kind is the app's provenance (ADR-0158 §SD5) — a filter dimension,
	// not a section.
	Kind       app.KindE
	StopReason string

	// LaunchReason says where this window's content came from: nobody
	// delivered a config, a caller did, or the host restored the app's
	// stored workingset (ADR-0148 §SD5). The distinction is invisible in
	// the window itself, and it is what "which of my windows came back
	// from stored state" asks about.
	LaunchReason app.LaunchReasonE
	// ConfigKind is the vocabulary kind of the delivered launch config,
	// empty for a plain open. It is the manifest's LaunchKind — the host
	// refuses any other at the boundary — repeated here so a row is
	// readable without joining the app table.
	ConfigKind string
	// ConfigBytes is the delivered config's size, 0 for a plain open. The
	// bytes themselves stay inside the window: they are the app's own DTO,
	// may carry a user's query text, and the audit trail already records
	// them where that is intended (ADR-0135 §SD6).
	ConfigBytes int
	// PausedSince is since when the person has paused the window
	// (ADR-0354); zero while it runs.
	PausedSince time.Time
	// FaultedSince is since when the window was isolated after a mid-Frame
	// panic (ADR-0448); zero while healthy. FaultReason carries the concise
	// panic summary.
	FaultedSince time.Time
	FaultReason  string
	// SharesInstance reports that another open window points at the same
	// AppI instance — only possible for a singleton-registered app shown
	// more than once. Load-bearing rather than trivia: such a window can
	// neither be handed a config nor have its workingset saved, because
	// the state is not this window's alone.
	SharesInstance bool
	// Geom is the window's geometry and shell state as of the last
	// completed frame (ADR-0276 §SD1).
	Geom WindowGeom
}

// WindowInfos returns a metadata snapshot of the currently open windows
// in declaration order.
//
// Every field it reads is either immutable for the window's lifetime
// (the manifest, the key, the mount context's delivered config and
// reason — both set at Open before the window is published) or mutated
// only under inst.mu (stop reason, the shared-instance refcount, fault
// state), so the snapshot is safe to take off the render thread — which the
// introspection provider does, serving a query from an HTTP handler.
// Deliberately absent for that reason: the lazy Mount flags, which the
// render thread writes without the lock.
func (inst *Inst) WindowInfos() (out []WindowInfo) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	out = make([]WindowInfo, 0, len(inst.windows))
	for _, w := range inst.windows {
		cfg := w.mountCtx.LaunchConfig()
		kind := ""
		if len(cfg) > 0 {
			kind = w.manifest.LaunchKind
		}
		var faultedSince time.Time
		var faultReason string
		if w.mount != nil && w.mount.fault != nil {
			faultedSince = w.mount.fault.at
			faultReason = w.mount.fault.summary
		}
		out = append(out, WindowInfo{
			Key:            w.key,
			AppId:          w.manifest.Id,
			Display:        w.manifest.Display,
			Title:          w.manifest.WindowTitle(),
			Surface:        w.manifest.Surface,
			Topics:         w.manifest.Topics,
			Kind:           w.manifest.Kind,
			StopReason:     w.stopReason,
			LaunchReason:   w.mountCtx.LaunchReason(),
			ConfigKind:     kind,
			ConfigBytes:    len(cfg),
			SharesInstance: w.mount != nil && w.mount.refs > 1,
			Geom:           w.geom,
			PausedSince:    w.pausedSince,
			FaultedSince:   faultedSince,
			FaultReason:    faultReason,
		})
	}
	return
}

// reapClosed unmounts and removes windows whose closeReq flag is set.
// Called at the end of Frame() so we never mutate the slice mid-
// render. Emits app-lifecycle "stopped" rows for each reaped window
// when the audit wiring is attached (SetAudit).
func (inst *Inst) reapClosed() {
	inst.mu.Lock()
	if len(inst.windows) == 0 {
		inst.mu.Unlock()
		return
	}
	// Build the reap set + the kept set under the lock; do the actual
	// Unmount / facts writes outside the lock so an Unmount that calls
	// back into the host (rare, but possible via the bus) doesn't
	// deadlock.
	kept := make([]*window, 0, len(inst.windows))
	var reaped []*window
	for _, w := range inst.windows {
		if w.closeReq {
			reaped = append(reaped, w)
			continue
		}
		kept = append(kept, w)
	}
	inst.windows = kept
	runId := inst.runId
	facts := inst.facts
	inst.mu.Unlock()

	for _, w := range reaped {
		cl := inst.reapWindow(inst.ctx, w, defaultStopReason(w), "windowhost: unmount error")
		if cl.isDrained() {
			// Nothing to wait for: released now, as before the drain step.
			inst.drainAndRelease(inst.ctx, time.Time{}, cl, facts, runId)
			continue
		}
		inst.releaseLater(cl, facts, runId)
	}
}

// defaultStopReason picks a reason for a window being reaped when the
// caller didn't supply one. Windows that failed Mount get
// "mount-error"; everything else defaults to "user-close" (the most
// likely path: user clicked the in-body × Close button).
func defaultStopReason(w *window) (reason string) {
	if w.stopReason != "" {
		reason = w.stopReason
		return
	}
	if w.mount != nil && w.mount.mountErr != nil {
		reason = "mount-error"
		return
	}
	if w.isFaulted() {
		reason = "frame-panic"
		return
	}
	reason = "user-close"
	return
}

// emitStopped writes one app-lifecycle "stopped" row and logs on failure.
func emitStopped(ctx context.Context, facts factsstore.FactsStoreI, logger zerolog.Logger, runId string, w *window, reason string) {
	_, err := facts.WriteAppLifecycle(ctx, factsstore.AppLifecycleRow{
		RunId:      runId,
		AppId:      w.manifest.Id,
		TileKey:    uint64(w.key),
		Phase:      factsstore.AppLifecyclePhaseStopped,
		StopReason: reason,
	})
	if err != nil {
		logger.Warn().Err(err).
			Str("id", string(w.manifest.Id)).
			Uint64("windowKey", uint64(w.key)).
			Str("reason", reason).
			Msg("windowhost: write app-lifecycle stopped failed")
	}
}

// Frame renders every open window as a top-level c.Window
// (egui::Window — floating, movable, resizable). Each window's body
// is a small × Close header followed by the app's Frame call. Mount
// runs lazily on the first pass per window; sticky mountErr displays
// an error label and skips Frame so the host stays responsive.
//
// ids must be a stable WidgetIdStack supplied by the caller (usually
// the carousel renderer's bodyIds). Per-window egui Memory (position,
// size, collapsed flag) is keyed by the window's widget id, which is
// derived from `ids.PrepareStr("window-<key>")` — stable for the
// window's lifetime because window keys are monotonic and never
// reused.
//
// When zero windows are open, an empty-state pane is rendered
// instead. The empty-state pane lists every registered app with an
// "open" button per app and runs inside a c.PanelCentral so the user
// can at least see something on the desktop after launch.
func (inst *Inst) Frame(ids *c.WidgetIdStack) (err error) {
	now := time.Now()
	inst.frameTimes.beginLoop(now)
	inst.frameTimes.checkSlow(now)
	inst.renderGoroutine.Store(opwire.GoroutineId())
	// Re-resolve: the density preset is runtime-switchable (Layout ▸ Density).
	inst.density = styletokens.ActiveDensity()
	// The shell's chords of the last frame act first, so a raise or a
	// placement they queue is taken by this frame's snapshot below.
	inst.stepChords(c.CurrentApplicationState.StateManager)
	// Snapshot the slice under lock; the iteration runs without the
	// lock held so AppI.Frame can re-enter (e.g., to call Open via the
	// Apps menu, which would otherwise deadlock).
	inst.mu.Lock()
	snapshot := make([]*window, len(inst.windows))
	copy(snapshot, inst.windows)
	raiseKey := inst.pendingRaise
	inst.pendingRaise = 0
	arrangeCmd, arrangeKeys := inst.pendingArrange, inst.pendingArrangeKeys
	inst.pendingArrange, inst.pendingArrangeKeys = ArrangeNone, nil
	places := inst.pendingPlaces
	inst.pendingPlaces = nil
	inst.mu.Unlock()

	sm := c.CurrentApplicationState.StateManager
	inst.pixelFrameBegin(sm)
	defer inst.pixelFrameEnd()
	if len(snapshot) == 0 {
		// renderEmptyState needs a ui scope — egui's interpret_outer
		// starts each frame with `u = &mut None`; after the carousel's
		// PanelTop / PanelBottom close, we're back at the egui Context
		// root with u=None and c.Label / c.Button would silently no-op.
		// PanelCentral establishes the scope.
		for range c.PanelCentral().KeepIter() {
			inst.renderEmptyState(ids)
		}
		inst.activeKey = 0
		inst.noteInput(sm, time.Now())
		inst.arranging = nil
		inst.stepTiling(nil)
		inst.snapshotGeometry(nil)
		inst.stepCaptures()
		inst.reapClosed()
		return
	}

	// c.Window is a top-level egui::Window; it does not need a parent
	// ui scope (it uses egui::Context directly), so no PanelCentral
	// wrap here.
	// Decide the shell's active window from last frame's stacking
	// reports, then stamp every window's frame context below so each
	// app's Frame can gate process-global input (FrameContextI.WindowFocused) on
	// whether ITS window is the active one — the seam that keeps one
	// Ctrl+Enter from running a query in every open playground.
	{
		facts := make([]windowFocusFact, 0, len(snapshot))
		for _, w := range snapshot {
			facts = append(facts, windowFocusFact{
				key:     w.key,
				topmost: sm.GetResponse(w.focusHandle).HasWindowTopmost(),
			})
		}
		if next := pickActiveWindow(inst.activeKey, facts); next != inst.activeKey {
			inst.mu.Lock()
			inst.prevActiveKey = inst.activeKey
			inst.mu.Unlock()
			inst.activeKey = next
		}
	}
	inst.noteInput(sm, time.Now())
	inst.stepArrange(arrangeCmd, arrangeKeys, snapshot)
	inst.applyPlaces(places, snapshot)
	inst.stepTiling(snapshot)
	inst.snapshotGeometry(snapshot)
	inst.unstackNew(snapshot)
	inst.applyPauses(snapshot, now)
	for _, w := range snapshot {
		// A pixel capture replays a window's emission, from its placement to
		// its body's end (ADR-0281 §SD4).
		spanBegin := inst.pixelRecordingPosition()
		title := w.manifest.WindowTitle()
		if title == "" {
			title = string(w.manifest.Id)
		}
		if w.placePending {
			// Emitted before the window it places, with last frame's
			// handle: the id is stable for the window's lifetime.
			w.placePending = false
			w.placed = true
			c.WindowPlace(w.focusHandle, w.place.MinX, w.place.MinY, w.place.W(), w.place.H())
		}
		winId := ids.PrepareStr("window-" + strconv.FormatUint(uint64(w.key), 10))
		// Register the r10 databinding for the title-bar X. Re-registers
		// every frame because applyDataBindingsConst2 resets the
		// databindings map after each Sync; the bindingId is derived
		// deterministically from the window key so the Rust side keys
		// the bool in its window_open_bindings HashMap stably across
		// frames. After this frame's Sync, w.openFlag reflects the
		// post-egui state; we check for the false transition below.
		openBindingId := openBindingIdFor(w.key)
		sm.AddR10Databinding(openBindingId, &w.openFlag)
		ww, hh := windowDefaultSize(w.manifest.SurfaceHints)
		if sm.GetResponse(w.focusHandle).HasTitleDoubleClicked() {
			w.maximized = !w.maximized
		}
		// Not collapsible: egui collapses on a title-bar double-click,
		// which here maximizes instead. Dragging by the title bar only
		// gives egui's title widget (the double-click source) a place on a
		// non-collapsible window, and keeps drags in app content from
		// moving the window.
		wf := c.Window(winId, c.WidgetText().Text(title).Keep()).
			Resizable(true).
			Collapsible(false).
			TitleBar(true).
			DragFromTitleBar(true).
			DefaultOpen(true).
			DefaultSize(ww, hh).
			Maximized(w.maximized).
			OfShell(true).
			OpenBound(openBindingId)
		// The handle feeds next frame's active-window decision; the
		// focus stamp is this frame's answer, set before the app's
		// Frame runs inside the block body.
		w.focusHandle = wf.Handle()
		w.frameCtx.SetWindowFocused(w.key == inst.activeKey)
		if w.key == raiseKey {
			// OpenOrRaise's queued raise: bring the existing window to
			// the front of egui's stacking. The topmost report follows a
			// frame later and moves the active window here with it.
			c.MoveWindowToTop(w.focusHandle)
		}
		for range wf.KeepIter() {
			bar := menuBar{inst: inst, w: w, ids: ids}
			if !w.pausedSince.IsZero() && !w.isFaulted() {
				bar.render(nil)
				inst.renderPaused(w, ids, now)
			} else {
				inst.renderWindowBody(w, inst.closeRequested(w), ids, bar, now)
			}
		}
		// The rect is the last completed frame's, one frame before the one
		// recorded.
		inst.pixelWindowSpan(w.key, spanBegin, inst.pixelRecordingPosition(), w.geom.Rect)
	}
	// Render the SVG-save picker once per Frame. It draws its own
	// egui::Window so it sits at top level; Render returns
	// ActionNone for non-commit frames. On Save, re-prepare the
	// originating window's widget id (the in-loop c.Window already
	// consumed the handle this pass — see SKILLS:fffi2) and queue
	// the ExportSvgWindow opcode. The SvgExportPlugin drains it in
	// on_end_pass this same frame, so the captured shapes match what
	// the user just saw.
	if opsBusy(snapshot) {
		c.RequestRepaintAfter(opsRepaintIntervalSecs)
	}
	inst.dialogModal = false
	if inst.agentChrome != nil {
		inst.dialogModal = inst.agentChrome.RenderDialogs(ids)
	}
	if inst.cards != nil {
		inst.dialogModal = inst.dialogModal || inst.cards.RenderCards(ids)
	}
	saveEv := inst.saveDialog(ids).Render()
	switch act, paths := saveEv.Action, saveEv.Paths; act {
	case filepicker.ActionSave:
		if inst.pendingExportKey != 0 && len(paths) > 0 {
			key := inst.pendingExportKey
			inst.pendingExportKey = 0
			p := paths[0]
			// Re-prepare the window's widget id and wrap the derived
			// value in a WidgetHandle. The in-loop `c.Window(...)`
			// already consumed the prepared id and pushed/popped its
			// stacked scope this pass, so the WidgetIdStack is back at
			// the same outer state — derive here gives the same wire
			// id the window painted under (derivation is deterministic
			// for the same input + stack state).
			ids.PrepareStr("window-" +
				strconv.FormatUint(uint64(key), 10))
			h := widgethandle.Make(ids.Derive())
			// Faithful mode (0) + dark VIEWPORT_BG so the saved SVG
			// reads as a screenshot of the window as the user sees
			// it. M3 introduces a `ContentOnly` mode (1) + transparent
			// bg for HTML-embedding reports; expose it on the UI with
			// a second affordance when there's user demand.
			c.ExportSvgWindow(h, p, true, 0, 0x1e1e1eff)
			inst.logger.Info().
				Uint64("windowKey", uint64(key)).
				Str("path", p).
				Msg("windowhost: queued ExportSvgWindow")
		}
	case filepicker.ActionCancel:
		inst.pendingExportKey = 0
	}
	// Detect title-bar X clicks: any window whose openFlag flipped to
	// false since last frame gets queued for reap with reason
	// "user-close". Reads after Frame because StateManager.Sync runs
	// after this Frame returns, so openFlag won't be updated this
	// frame — instead we read whatever Sync set on the previous frame.
	// The one-frame lag is invisible at interactive cadence; the
	// canonical close-button latency is identical to every other
	// r7/r10-mediated widget response.
	inst.mu.Lock()
	for _, w := range inst.windows {
		if !w.openFlag && !w.closeReq {
			w.closeReq = true
			w.stopReason = "user-close"
		}
	}
	inst.mu.Unlock()
	inst.stepCaptures()
	inst.reapClosed()
	return
}

// windowFocusFact is one open window's contribution to the active-window
// decision, in Frame order (oldest open first).
type windowFocusFact struct {
	key     WindowKeyT
	topmost bool
}

// pickActiveWindow decides which open window is the shell's active one.
//
// The primary signal is egui's own stacking: the window whose Area is the
// top layer of the Middle order (r7 WINDOW_TOPMOST, one frame late like
// every response signal) — egui raises a window on any press inside it, so
// topmost tracks where the user last clicked. When NO host window is
// topmost — an app's tethered child window, the SVG-save picker, or the
// help host holds the top layer — the previous answer stands: a child
// surface belongs to the interaction that opened it, and "the window I am
// working in" does not change because something popped up over it. A
// previous answer that is gone (window closed, or nothing decided yet)
// falls to the newest window, which is also the one egui opens on top.
func pickActiveWindow(prev WindowKeyT, facts []windowFocusFact) (active WindowKeyT) {
	if len(facts) == 0 {
		return 0
	}
	for _, f := range facts {
		if f.topmost {
			return f.key
		}
	}
	for _, f := range facts {
		if f.key == prev {
			return prev
		}
	}
	return facts[len(facts)-1].key
}

// openBindingIdFor derives the r10 binding id for a window key. The
// derivation is deterministic and never collides with other r10
// binding ids in the same process because window keys are monotonic
// uint64s allocated by Inst.nextKey, and PrepareStr-derived widget
// ids share the same 64-bit namespace via different hash seeds —
// XOR'ing the key with a high-entropy magic ensures no accidental
// hash collision while keeping the value stable for the window's
// lifetime.
func openBindingIdFor(key WindowKeyT) (id uint64) {
	const magic uint64 = 0xC4B7_E0B1_0B7E_D9E5
	id = uint64(key) ^ magic
	return
}

// windowDefaultSize returns the initial size for a new window.
// Honours SurfaceHints when set, otherwise falls back to the medium
// SurfaceApp archetype (ADR-0065) — a sensible pair that fits most laptop
// screens without occupying the whole viewport. No registered app currently
// hits this fallback; every windowed app sets hints.
func windowDefaultSize(h app.SurfaceHints) (w, height float32) {
	w = float32(h.PreferredWidth)
	if w == 0 {
		w = float32(styletokens.SurfaceApp.W)
	}
	height = float32(h.PreferredHeight)
	if height == 0 {
		height = float32(styletokens.SurfaceApp.H)
	}
	return
}

// OpenOrRaiseApp opens appId or raises its existing window, discarding the
// window key and the opened flag. It exists so *Inst satisfies the launcher's
// host interface (ADR-0214 §SD3) structurally, without either package naming
// the other's types: the launcher declares what it needs of a host in
// app-level terms, and this is the host answering in those terms.
func (inst *Inst) OpenOrRaiseApp(appId app.AppIdT) (err error) {
	_, _, err = inst.OpenOrRaise(appId)
	return
}

// OpenNewApp opens a further window for appId, discarding the window key.
// It is the launcher host interface's explicit second-instance verb.
func (inst *Inst) OpenNewApp(appId app.AppIdT) (err error) {
	_, err = inst.Open(appId)
	return
}

// OpenAppIds reports which apps currently hold a window, for the launcher's
// "open" badge. Duplicates are possible and meaningful to nobody here — two
// windows of one app are still one "open" — so callers build a set.
func (inst *Inst) OpenAppIds() (ids []app.AppIdT) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	ids = make([]app.AppIdT, 0, len(inst.windows))
	for _, w := range inst.windows {
		ids = append(ids, w.manifest.Id)
	}
	return
}

// launcherI is the launcher surface the host renders when no window is open,
// and delegates its Apps ▾ menu to (ADR-0214 §SD2). Declared here rather than
// taken as the concrete type so this package keeps compiling against a fake
// in its own tests, and so the seam names exactly what the host asks of it.
//
// The launcher package is the implementing side: it must not import
// windowhost, because windowhost imports it (§SD3).
type launcherI interface {
	Render(ids *c.WidgetIdStack)
	RenderMenu(ids *c.WidgetIdStack)
}

// SetLauncher installs the launcher surface. Optional — a host without one
// renders an empty-state pane that says the launcher is unavailable, which is
// what the screenshot-tour path gets and what the host's own tests run with.
func (inst *Inst) SetLauncher(l launcherI) {
	inst.launcher = l
}

// renderEmptyState draws the pane shown when no window is open. Since
// ADR-0214 §SD2 that is the launcher component itself rather than a second,
// differently-abled browse surface: the pane and the menu had drifted into
// "the one that can search" and "the one that is reachable", and the fix is
// that there is now one component with one state value.
func (inst *Inst) renderEmptyState(ids *c.WidgetIdStack) {
	if inst.launcher == nil {
		c.Label("No applications open.").Send()
		c.Label("(launcher unavailable — no launcher was wired into this host)").Send()
		return
	}
	inst.launcher.Render(ids)
}

// windowhostDebugRender mirrors DebugRender.Get() != "" at init time.
var windowhostDebugRender = DebugRender.Get() != ""

// windowhostInstanceSalt derives the per-window widget-id salt that
// renderWindowBody pushes around each app's Frame, so two windows of one app
// do not share widget ids. The key is spread by the golden-ratio odd
// constant and tagged with a domain constant, which keeps the salt clear of
// the ids PrepareSeq draws from small integers.
func windowhostInstanceSalt(key WindowKeyT) uint64 {
	const saltTag = 0x57696e486f737421 // "WinHost!"
	return (uint64(key) * 0x9e3779b97f4a7c15) ^ saltTag
}

// closeRequested reads w.closeReq under inst.mu: Close and CloseAll
// write it from off the render thread, so the render loop must not
// read it bare.
func (inst *Inst) closeRequested(w *window) (closeReq bool) {
	inst.mu.Lock()
	closeReq = w.closeReq
	inst.mu.Unlock()
	return
}

// renderWindowBody draws one window's body: the app's Frame call,
// gated by lazy Mount + sticky mountErr handling and isolated against
// mid-Frame panics (ADR-0448). The close affordance is the egui::Window
// title-bar X (wired via openBound + the r10 openFlag databinding registered
// in Frame); there is no in-body close button on a healthy window.
//
// The Frame call runs under a per-window salt from
// windowhostInstanceSalt(w.key) pushed onto the per-window appIds stack, so
// two open apps that happen to share a label string ("btm", "cheat", …)
// on their outermost panel cannot collide on the wire id — each derives
// its id under a different salt. The salt is popped on normal exit and
// restored via WidgetIdStackCheckpoint on panic rollback so the stack is
// empty between frames.
func (inst *Inst) renderWindowBody(w *window, closeReq bool, ids *c.WidgetIdStack, bar menuBar, now time.Time) {
	if windowhostDebugRender {
		inst.logger.Info().
			Uint64("windowKey", uint64(w.key)).
			Str("id", string(w.manifest.Id)).
			Msg("windowhost: rendering window body")
	}
	if closeReq {
		// closeReq was set this frame (external Close or shutdown
		// reap). Skip Frame to avoid drawing content the next reap is
		// about to tear down anyway.
		return
	}
	if w.isFaulted() {
		bar.render(nil)
		inst.renderFaulted(w, ids)
		return
	}
	// The window's profiler labels hold for everything below, which is the
	// window's work: Mount, its queued commands, Frame (ADR-0351 §SD1).
	w.setLabels()
	defer pprof.SetGoroutineLabels(context.Background())
	// Mount runs once per AppI instance (shared via w.mount), capturing the
	// first window's mountCtx so the eventual Unmount uses the same context.
	if !w.mount.mounted && w.mount.mountErr == nil {
		mountStart := time.Now()
		mErr := mountGuarded(w, ids, inst.logger)
		inst.frameTimes.recordMount(w, time.Since(mountStart))
		if mErr != nil {
			w.mount.mountErr = mErr
		} else {
			w.mount.mounted = true
			w.mount.mountCtx = w.mountCtx
		}
	}
	if w.mount.mountErr != nil {
		if w.loaded.Load() == nil {
			w.loaded.Store(&windowLoad{failed: true, reason: w.mount.mountErr.Error()})
		}
		bar.render(nil)
		c.Label("windowhost: mount failed: " + w.mount.mountErr.Error()).Send()
		return
	}
	// ADR-0269 §SD4: the previous frame's write-back has landed, so the
	// person's changes are in Go state; queued commands apply now, and the
	// app's Frame draws their effects.
	w.startOps(inst.logger, inst.opsListener, inst.opsBracket)
	if w.loaded.Load() == nil {
		// Ready only once the engine exists, so a reader seeing ready
		// also sees whether the window serves a catalog.
		w.loaded.Store(&windowLoad{})
	}
	msgs := frameMessages()
	start := time.Now()
	iso, fErr := frameIsolated(w, ids, bar)
	if iso.Panicked {
		inst.recordFault(w, iso, now)
		bar.render(nil)
		inst.renderFaulted(w, ids)
		return
	}
	inst.frameTimes.recordFrame(w, time.Since(start), frameMessages()-msgs)
	if fErr != nil {
		c.Label("windowhost: frame error: " + fErr.Error()).Send()
	}
}

// mountGuarded runs the window's Mount inside an atomic UI rollback boundary
// (c.RunIsolated). Any panic — even after Mount drew widgets, opened
// containers, pushed ids, or started a deferred-block capture — is rolled back
// cleanly and turned into a failed mount so the host and sibling windows keep
// running (ADR-0448).
func mountGuarded(w *window, ids *c.WidgetIdStack, logger zerolog.Logger) (err error) {
	res := c.RunIsolated(func() {
		err = w.appInst.Mount(w.mountCtx)
	}, w.appIds, ids)
	if res.Panicked {
		err = res.Err
		logPanickedWindow(w, logger, err, "windowhost: Mount panicked; rolled back as a failed mount")
	}
	return
}

// frameIsolated runs the window's operations command stage, its menu bar (with
// the app's menus when it has any), its Frame, and its operations end-of-frame
// hook inside an atomic UI rollback boundary (c.RunIsolated). On normal
// completion every staged wire message and databinding commits cleanly. On a
// panic — or an unclosed deferred-block capture — every staged message, leaked
// capture, databinding, seenIds entry, and WidgetIdStack push is rolled back
// and returned in iso so the caller can isolate the window and draw its fault
// card in the same frame (ADR-0448).
func frameIsolated(w *window, ids *c.WidgetIdStack, bar menuBar) (iso c.IsolateResult, err error) {
	iso = c.RunIsolated(func() {
		w.beginOps()
		salt := w.appIds.PrepareHighEntropy(windowhostInstanceSalt(w.key)).DeriveStacked()
		menus, _ := w.appInst.(app.MenuBarAppI)
		bar.render(menus)
		err = w.appInst.Frame(w.frameCtxApp)
		// Pop on normal exit only (no defer): if Frame panicked with an
		// unconsumed PrepareStr on w.appIds, deferring PopIdFromStackChecked
		// would trigger a secondary "builder is in wrong state" panic that
		// overwrites the original panic value; RunIsolated restores w.appIds
		// cleanly from its checkpoint instead.
		w.appIds.PopIdFromStackChecked(salt)
		w.endOps()
	}, w.appIds, ids)
	return
}

func logPanickedWindow(w *window, logger zerolog.Logger, err error, msg string) {
	logger.Error().Err(err).
		Str("id", string(w.manifest.Id)).
		Uint64("windowKey", uint64(w.key)).
		Msg(msg)
}

// RenderAppsMenu draws the shell's top-bar "Apps ▾" menu.
//
// A delegate since ADR-0214 §SD2: the launcher owns every launcher surface,
// and this method exists so the shell chrome keeps one call site. What the
// menu holds also changed — recents plus a door to the launcher, instead of a
// submenu per topic over every registered app. The reasoning is in the
// launcher package's menu.go; the short version is that a menu cannot hold a
// search box, and at this corpus size a cascade without one is unusable.
//
// ids is the caller's stack. Place inside a MenuBar (typically the shell's
// top PanelTop), alongside the File / Layout menus.
func (inst *Inst) RenderAppsMenu(ids *c.WidgetIdStack) {
	if inst.launcher == nil {
		for range c.MenuButton(c.Atoms().Text("Apps").Keep()).KeepIter() {
			c.Label("(launcher unavailable)").Send()
		}
		return
	}
	inst.launcher.RenderMenu(ids)
}
