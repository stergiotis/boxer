package imztop

import (
	"context"
	"sync"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/analytics/stats/tdigest"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colorscale"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/distsummary"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/lazypane"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/trendsmooth"
)

// Sampler is a system-wide singleton: one OS sampler feeds every open
// imztop window. Per-window state (current network interface, future
// per-window selections) lives on the *App value the registry hands
// back from each Open().
var (
	samplerOnce sync.Once
	// sampler is typed as SamplerI so the render path can be handed a replay
	// source as well as the live one (ADR-0197). Assign only a non-nil
	// implementation: storing a nil *Sampler in an interface makes the
	// `sampler != nil` guards (imztop_cpu_heatmap.go) true against a nil
	// receiver, which the concrete-typed variable could not do.
	sampler    SamplerI
	samplerErr error

	samplerBusMu sync.Mutex
	samplerBus   app.BusI
)

// setSamplerBus records the bus the singleton Sampler subscribes on. The first
// non-nil bus wins — captured from the first window's MountCtx.Bus() (carousel),
// or set by the tour/tests before ensureSampler. Ignored once the Sampler is
// built (samplerOnce has fired).
func setSamplerBus(bus app.BusI) {
	if bus == nil {
		return
	}
	samplerBusMu.Lock()
	if samplerBus == nil {
		samplerBus = bus
	}
	samplerBusMu.Unlock()
}

// App is the per-window imztop instance. The registry's factory ctor
// allocates a fresh App per Open() so two windows have independent UI
// state: the selected network interface, the process-panel sort key,
// filter and tree toggle, the Proc Map's area metric, and the panel
// widgets' own persistent state.
type App struct {
	// ids is the per-instance WidgetIdStack the host pre-prepares
	// with a window-unique salt every frame (windowhost wraps Frame
	// in c.IdScope keyed on the window key). Captured from
	// MountCtx.Ids() at Mount time. The ctor seeds it with a fresh
	// stack so tour mode and tests work without a Mount call.
	ids *c.WidgetIdStack

	// distStates holds the inspector state of each distsummary row, keyed
	// by the row's id suffix (renderDistsummaryRow).
	distStates map[string]*distsummary.State

	// lazyPanes holds one widgets/lazypane gate per heavy dock tab, keyed
	// by dock id and created on first use. While a tab is hidden the host
	// discards its body buffer, so the pane emits only a probe + loading
	// placeholder and skips the panel render; the CPU spectrograms
	// (heatmapscroll / scrollingTexture) and the Proc Map treemap are the
	// bodies that make this worth it. Persistent render-thread state — each
	// pane carries its hidden/warming/live phase machine across frames.
	lazyPanes map[uint64]*lazypane.Pane

	// tasks is the keelson task API (task.ForApp at Mount). The embedded
	// distsummary widgets thread it into their ECDF band warm-up so the
	// O(n²) inversion runs as a background job (ADR-0038) instead of on
	// the render thread. Zero value (tour/tests, no Mount) is nil — the
	// band still warms off-thread, just without task-framework audit.
	tasks task.TaskApiI

	// density resolves IDS spacing tokens at the active preset
	// (ADR-0032 §SD2); cached once at newApp.
	density styletokens.DensityE

	// smooth is the per-window trend-smoothing overlay for the history
	// plots (ADR-0152; shared helper — see the trendsmooth package doc for
	// the design commitments, and ADR-0020's 2026-07-31 update for which
	// series are wired here).
	smooth *trendsmooth.State

	// yTickStep is the step each history plot's y axis took last, by plot
	// id; the next layout keeps it while it serves (yTicks).
	yTickStep map[string]float64

	// netSelectedIfaceIdx is the index of the network interface the
	// user picked from this window's ComboBox. Defaults to 0; auto-
	// clamps if the sampler drops interfaces between frames.
	netSelectedIfaceIdx int

	// procFilterDraft is this window's in-flight TextEdit value for
	// the process-panel filter. Must be a persistent field — the
	// SendRespVal binding writes the user's keystrokes here between
	// frames, and the next frame's render reads it back as the
	// TextEdit's displayed value. A local var would be reset to
	// view.Filter each frame and the typed text would never appear.
	// Committed into procView below on every HasChanged response.
	procFilterDraft string
	// procFilterHl is the filter box's regexedit highlighter, per window
	// because the widget owns a highlight cache; procFilter is the view's
	// filter compiled once per query (viewProcs).
	procFilterHl regexedit.Cache
	procFilter   procFilter

	// procView is this window's process-panel sort key, direction,
	// filter and tree toggle. Per-window like the rest of the UI state
	// here: it was a package global while the singleton Sampler applied
	// it before publishing, which made two windows share one sort order.
	// Render-thread-only, so it needs no lock.
	procView procViewState

	// procViewMemo caches the last filter+sort of a published snapshot
	// so the work stays once-per-sample now that it happens at render
	// time. Keyed on the snapshot pointer and the view together.
	procViewMemo procViewMemo
	// procTbl is the process table's record and row order for the memoised
	// view; procSort and procGrid are its grid's sort glyph and state.
	procTbl  procTable
	procSort recordtable.SortState
	procGrid recordtable.State

	// cpuHeatmap holds the per-core CPU% scrolling heatmap state
	// (HeatmapScroll widget + colormap config + last-published
	// timestamp). Lazy-initialised on the first frame that carries a
	// non-empty PerCorePercent slice — the height (number of rows)
	// locks to the core count seen there. See imztop_cpu_heatmap.go.
	cpuHeatmap cpuHeatmapState

	// cpuCoresDigest summarises the cross-core CPU% distribution at the
	// current instant (one sample per logical CPU). cpuHistoryDigest
	// summarises the temporal distribution of aggregate CPU% over the
	// sampler's history window. Both are rebuilt each frame via
	// Reset+Push — keeping them on *App avoids a per-frame heap
	// allocation under ImZero2's continuous-repaint loop. See
	// renderCPUDistsummaries in imztop_panel_cpu.go.
	cpuCoresDigest   *tdigest.TDigest
	cpuHistoryDigest *tdigest.TDigest

	// diskDistsumDigest / gpuDistsumDigest summarise the cross-device
	// utilization distribution (block-device busy%, GPU busy%). Both
	// metrics are intrinsically % so the summary is commensurable.
	// Net intentionally omitted: utilization there requires a link-
	// capacity reading the net collector doesn't yet expose, and a
	// throughput-based summary would mix heterogeneous interfaces.
	// Same Reset+Push-per-frame idiom as the CPU pair; see
	// renderPerDeviceDistsummary in imztop_panel_cpu.go.
	diskDistsumDigest *tdigest.TDigest
	gpuDistsumDigest  *tdigest.TDigest

	// Topology panel state (imztop_panel_topology.go). The CPU topology is
	// static and arrives on the metric plane (ADR-0090 SD6); the treemap is
	// built once, on the first topology-bearing snapshot (initTopology), which
	// is also when inst.ids is the post-Mount stack the treemap must bind to.
	//
	//   topoTreemap  the squarify widget; nil until built / on error.
	//   topoNodeObj    layout node → source TopoObject (live tint + hover detail).
	//   topoLoad       per-frame per-core busy%; aliases the snapshot slice.
	//   topoFreq       per-frame per-core MHz; aliases the snapshot slice.
	//   topoFreqMaxMHz running max core MHz, for normalising the freq tint.
	//   topoDim        which dimension the continuous tint encodes (% or MHz).
	topoTreemap    *treemap.Treemap
	topoEvents     treemap.Events // the treemap's last Render
	topoNodeObj    map[*layout.Node]*sysmsnap.TopoObject
	topoLoad       []uint8
	topoFreq       []uint32
	topoFreqMaxMHz uint32
	topoDim        topoDimE

	// Colorscale legend state (imztop_panel_topology.go). topoScaleMax is the
	// value the gradient tops out at in real units (100 for %, the smoothed
	// peak MHz for frequency); it is the shared denominator for the tint and
	// the legend so the two agree. topoScale is rebuilt (keyed by topoScaleKey)
	// only when the dimension or rounded max changes. topoLastSampleMs gates
	// the frequency-max smoothing to once per new sample.
	topoScaleMax     uint32
	topoScale        *colorscale.ColorScale
	topoScaleKey     string
	topoLastSampleMs int64

	// topoActive aliases the latest cgroup-effective cpuset (CPUSnapshot.ActiveCPUs);
	// PU boxes whose logical CPU is outside it render inactive (greyed).
	topoActive []int32

	// Proc Map panel state (imztop_panel_procmap.go). The process treemap nests
	// live processes by PPID. Unlike the static topology tree it is rebuilt from
	// every sample (reconcileProcTree), so process nodes are pooled by
	// (PID,StartedAt) to keep the treemap's drill state stable across rebuilds.
	//
	//   procTreemap      the squarify widget; nil until the panel is first shown.
	//   procRoot         stable synthetic forest root the widget is anchored to.
	//   procNodes        pooled process node by EWMA key (stable pointer identity).
	//   procNodeObj      layout node → source process + smoothed CPU% (tint + hover).
	//   procMetric       the area encoding the user picked (RSS default / CPU%).
	//   procBuiltMetric / procLastSampleMs / procBuiltView gate the rebuild to
	//   sample, metric and view changes.
	procTreemap      *treemap.Treemap
	procEvents       treemap.Events // the treemap's last Render
	procRoot         *layout.Node
	procNodes        map[procEWMAKey]*layout.Node
	procNodeObj      map[*layout.Node]*procCell
	procMetric       procMetricE
	procBuiltMetric  procMetricE
	procBuiltView    procViewState
	procLastSampleMs int64
	// procCores is the logical-core count, for the CPU-load tint normalisation
	// (per-process CPU% ranges [0, cores*100]). Refreshed from the snapshot.
	procCores int

	// activateTab, when non-zero, forces a dock tab active each frame. Zero
	// (the production default) leaves tab focus entirely to the user; only the
	// screenshot tour sets it, so a capture can target an otherwise-hidden tab.
	activateTab uint64

	// frameSampler is the sampler the current frame is drawing, set at the top
	// of renderApp. Render-thread only, rewritten every frame.
	frameSampler SamplerI

	// frameReplay is the replay session's status for this frame, read once in
	// renderApp. Render-thread only.
	frameReplay ReplayStatus

	// availability is this window's coverage strip (ADR-0197 §SD9), built on
	// first use. Per-window because pan, zoom and the brush are view state;
	// the coverage it draws is process-wide.
	availability *timeline.Timeline

	// availabilityBrushFromMS / ToMS are the session window this strip last
	// mirrored onto its brush, in epoch milliseconds. They make the mirror
	// edge-triggered where it has to be: the brush is refreshed every frame,
	// but panning the view to a window the user picked elsewhere may only
	// happen when that window actually moved — doing it every frame would drag
	// the view back each time the user tried to look somewhere else.
	//
	// Milliseconds rather than the sysmreplay.Window itself: comparing
	// time.Time with == also compares the monotonic reading and the location,
	// so two values naming the same instant can differ.
	availabilityBrushFromMS int64
	availabilityBrushToMS   int64

	// Operations state (imztop_ops.go, ADR-0329). frameCtx is the current
	// frame's context, for routing the person's controls through the
	// catalog. pendingTab is a dock tab show_panel asked for, activated once
	// on the next frame that draws the dock; shownPanel names it, as the
	// resource show_panel writes. latchedFrozen / latchedReplay
	// are the process-wide resources as this window last latched them;
	// procFilterH is the filter box, for telling the person is typing in it.
	frameCtx      app.FrameContextI
	pendingTab    uint64
	shownPanel    string
	latchedFrozen bool
	latchedReplay replayValue
	procFilterH   widgethandle.WidgetHandle

	// scope is the instance's lifetime scope (W5): the replay open and the
	// coverage queries run as its work, so the host's drain waits for them
	// and their context ends with the window. Nil on a host without one.
	scope *lifetime.Scope

	// The replay session's phase, mirrored each frame from the process-wide
	// session (imztop_replay_machine.go), and the chip in the top bar that
	// draws it. The machine is per window: the session is one, the history
	// of what this window saw is its own.
	replayMachine *fsmview.Machine[ReplayStateE]
	replayChip    *fsmview.View[ReplayStateE]

	// problems is the window's problem board (ADR-0413), re-stated every
	// frame from the process-wide state by publishProblems
	// (imztop_problems.go). The states are the top bar chip's, the replay
	// bar badge's, the availability legend badge's and the init-failure
	// list's.
	problems          *problems.Board
	problemsChip      problemview.State
	problemsReplay    problemview.State
	problemsAvailable problemview.State
	problemsList      problemview.State
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{
		ids:               c.NewWidgetIdStack(),
		distStates:        map[string]*distsummary.State{},
		density:           styletokens.ActiveDensity(),
		cpuCoresDigest:    tdigest.NewTDigest(),
		cpuHistoryDigest:  tdigest.NewTDigest(),
		diskDistsumDigest: tdigest.NewTDigest(),
		gpuDistsumDigest:  tdigest.NewTDigest(),
		lazyPanes:         map[uint64]*lazypane.Pane{},
		procView:          defaultProcView(),
		smooth:            trendsmooth.New(),
		replayMachine:     newReplayMachine(),
	}
	// A board only this window reads, for the tour and tests; Mount
	// replaces it with the registered one.
	inst.problems = problems.NewBoard(manifest.Id, 0, zerolog.Nop())
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.ensureReplayChip()
	inst.tasks = task.ForApp(ctx)
	inst.scope = ctx.Lifetime()
	inst.problems = problems.Attach(ctx)
	// Capture the host-provided capability bus for the singleton Sampler to
	// subscribe on (ADR-0090): imztop consumes metrics, it never reads /proc.
	setSamplerBus(ctx.Bus())
	inst.claimController()
	return
}

// spawn runs f off the render goroutine as work of the instance's lifetime
// scope (W5), so the host's drain waits for it and ctx ends when the window
// goes. started is false once the scope has retired, and f then does not run.
// A host without a scope (a bare test context, the tour) gets a plain
// goroutine on a context nobody cancels.
func (inst *App) spawn(f func(ctx context.Context)) (started bool) {
	if inst.scope != nil {
		started = inst.scope.Go(f)
		return
	}
	go f(context.Background())
	started = true
	return
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) {
	inst.releaseController()
	if inst.procTbl.rec != nil {
		inst.procTbl.rec.Release()
		inst.procTbl = procTable{}
	}
	return
}

// Frame renders one frame of the imztop window body. The host has
// already pre-pushed a window-unique salt onto inst.ids via c.IdScope
// (windowhost.renderWindowBody), so widget ids derived from inst.ids
// are scoped under that salt — no further package-level coordination
// is needed (every render helper is a method on *App).
func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	// Re-resolve: the density preset is runtime-switchable (Layout ▸ Density).
	inst.density = styletokens.ActiveDensity()
	inst.frameCtx = ctx
	// The process-wide resources move inside a frame of the controlling
	// window, never between frames (ADR-0329 §SD3).
	inst.claimController()
	inst.latchProcessWide()
	// activeSampler hands back the replay session while one is on and the live
	// singleton otherwise (ADR-0197 §SD5); the panels cannot tell which.
	s, sErr := activeSampler()
	inst.checkSampler(sErr)
	if sErr != nil {
		inst.renderInitErrorPanel()
		return
	}
	snap := s.Latest()
	inst.renderApp(snap, s)
	return
}

func ensureSampler() (s SamplerI, err error) {
	samplerOnce.Do(func() {
		samplerBusMu.Lock()
		bus := samplerBus
		samplerBusMu.Unlock()
		built, buildErr := NewSampler(SamplerOptions{}, bus)
		if buildErr != nil {
			samplerErr = buildErr
			log.Error().Err(buildErr).Msg("Imztop: sampler init failed")
			return
		}
		built.Start(context.Background())
		sampler = built
	})
	s = sampler
	err = samplerErr
	return
}

// Stable tab identifiers for the dock area. These must not be reused
// across panels — egui_dock's persistent layout state is keyed off
// them, and the Rust-side reconciler (interpreter/dock_layout.rs) trusts
// them as a stable identity.
const (
	dockTabCPU      uint64 = 1
	dockTabMem      uint64 = 2
	dockTabBattery  uint64 = 3
	dockTabSensors  uint64 = 4
	dockTabDisk     uint64 = 5
	dockTabNet      uint64 = 6
	dockTabGPU      uint64 = 7
	dockTabProc     uint64 = 8
	dockTabTopo     uint64 = 9
	dockTabPressure uint64 = 10
	dockTabProcMap  uint64 = 11
)

// lazyBody gates a heavy dock-tab body through its persistent lazypane,
// created on first use (widgets/lazypane). Call it as the first thing
// inside the tab's for-range and return early on true: while the tab is
// hidden the host discards its body buffer, so the pane emits only a probe
// plus a loading placeholder and the panel render is skipped. title names
// the region in the placeholder and seeds the (stable, unique) probe key.
func (inst *App) lazyBody(dockID uint64, title string) (skip bool) {
	pane := inst.lazyPanes[dockID]
	if pane == nil {
		pane = lazypane.New("imztop-dock-tab-"+title, title)
		inst.lazyPanes[dockID] = pane
	}
	return pane.Skip()
}

// renderApp arranges the body inside the runtime-created window scope
// (ADR-0026 Amendment 2026-05-12: the host wraps Frame in c.Window
// using Manifest.WindowTitle/Icon).
//
// Layout — top bar pinned via PanelTopInside; everything else lives in
// a single DockArea pre-split (via the new InitRoot/Split layout
// descriptor) to mirror the historical static geometry: left column
// stacks CPU/MEM/BATTERY/SENSORS, right column stacks DISK/NET/GPU,
// PROC spans the bottom. Once the user drags a pane, the persistent
// dock_state on the Rust side wins and the initial layout is no
// longer consulted (ADR-0020 follow-on: DockArea pre-split bindings).
func (inst *App) renderApp(snap *PublishedSnapshot, s SamplerI) {
	// Record which sampler this frame is drawing, so a panel reached without
	// the value threaded to it (the CPU heatmap's cursor) reads the active one
	// rather than the live singleton — they differ during replay.
	inst.frameSampler = s
	// One status read per frame, shared by the top bar and the panels that
	// have to say "not recorded" rather than draw an empty pane (§SD8).
	inst.frameReplay = CurrentReplayStatus()
	inst.mirrorReplay(inst.frameReplay)
	inst.publishProblems(snap)
	inst.smooth.BeginFrame()

	// The top bar draws in every state, including the one with no snapshot.
	// It carries the only way out of a replay session, so a session with
	// nothing to show must not be able to strand the user inside it — an
	// early return here removed the "Go live" button along with everything
	// else, which is how a host with no stored history looked like a hung app.
	for range c.PanelTopInside(inst.ids.PrepareStr("imztop-topbar")).Resizable(false).KeepIter() {
		inst.renderTopBar(snap, s)
		// The transport is a second row, present only while a session exists.
		// Scoped so its appearing and disappearing cannot shift the ids of
		// anything drawn after it.
		if inst.frameReplay.State != ReplayOff {
			for range c.IdScope(inst.ids.PrepareStr("imztop-replaybar")) {
				inst.renderReplayBar(inst.frameReplay)
			}
		}
	}
	for range c.PanelCentralInside().KeepIter() {
		// The availability strip is the range control (ADR-0197 §SD9), so it
		// only exists while a session does. It lives here rather than in the
		// top panel with the transport: a timeline is tall, and a tall top
		// panel stretches that row's vertical separators down the whole
		// window — egui gives a separator the available height, which in a
		// panel is whatever the panel grew to.
		//
		// It draws whether or not there is a snapshot, and that is the point.
		// A window with nothing stored in it is exactly when the user needs to
		// see where something IS stored; hiding the strip then would repeat
		// the mistake the empty state itself was fixed for, and its own advice
		// to "jog to an earlier window" would have nothing to aim at.
		if inst.frameReplay.State == ReplayOn {
			for range c.IdScope(inst.ids.PrepareStr("imztop-availability-scope")) {
				inst.renderAvailability(inst.frameReplay, snap)
			}
			c.Separator().Send()
		}
		if snap == nil {
			for range c.IdScope(inst.ids.PrepareStr("imztop-nodata")) {
				inst.renderNoDataPanel()
			}
			continue
		}
		for dock := range c.DockArea(inst.ids.PrepareStr("imztop-dock")) {
			// Left column groups CPU + slower-changing stats as a single
			// 4-tab leaf with CPU active (first). Right column groups Net
			// + I/O panels as a 3-tab leaf with Net active. PROC spans
			// the bottom on its own leaf. Fewer leaves = more room per
			// panel at the 1280×694 compositor-clamped viewport size.
			cpuLeaf := dock.InitRoot(dockTabCPU, dockTabTopo, dockTabProcMap, dockTabPressure, dockTabMem, dockTabBattery, dockTabSensors)
			_ = dock.Split(cpuLeaf, c.DockBelow, 0.55, dockTabProc) // PROC at bottom (~45%)
			_ = dock.Split(cpuLeaf, c.DockRight, 0.27, dockTabNet, dockTabDisk, dockTabGPU)

			// Tour-only: force a specific tab active so a capture can target an
			// otherwise-hidden one. Zero in production — tab focus stays the
			// user's (ActivateTab does not pin, but calling it every frame in a
			// non-interactive capture keeps the target tab selected).
			if inst.activateTab != 0 {
				dock.ActivateTab(inst.activateTab)
			} else if inst.pendingTab != 0 {
				// show_panel: once, so the person's next click wins.
				dock.ActivateTab(inst.pendingTab)
				inst.pendingTab = 0
			}

			for range dock.Tab(dockTabCPU, "CPU") {
				// Heaviest panel: imzrt spectrograms drive heatmapscroll
				// (scrollingTexture). Safe to skip while hidden — the ring
				// resets honestly on the starved-texture report when the tab
				// re-shows (the r22 fix; see the lazypane / Lost Sends notes).
				if inst.lazyBody(dockTabCPU, "CPU") {
					continue
				}
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderCPUPanel(snap)
				}
			}
			for range dock.Tab(dockTabTopo, "Topology") {
				if inst.lazyBody(dockTabTopo, "Topology") {
					continue
				}
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderTopologyPanel(snap)
				}
			}
			for range dock.Tab(dockTabProcMap, "Proc Map") {
				if inst.lazyBody(dockTabProcMap, "Proc Map") {
					continue
				}
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderProcMapPanel(snap)
				}
			}
			for range dock.Tab(dockTabPressure, "Pressure") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderPressurePanel(snap)
				}
			}
			for range dock.Tab(dockTabMem, "Memory") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderMemPanel(snap)
				}
			}
			for range dock.Tab(dockTabBattery, "Battery") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderBatteryPanel(snap)
				}
			}
			for range dock.Tab(dockTabSensors, "Sensors") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderSensorsPanel(snap)
				}
			}
			for range dock.Tab(dockTabDisk, "Disk") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderDiskPanel(snap)
				}
			}
			for range dock.Tab(dockTabNet, "Network") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderNetPanel(snap)
				}
			}
			for range dock.Tab(dockTabGPU, "GPU") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderGPUPanel(snap)
				}
			}
			for range dock.Tab(dockTabProc, "Processes") {
				inst.renderProcPanel(snap)
			}
		}
	}
}

// renderInitErrorPanel is the window when the sampler did not start: the
// board's list, which holds the sampler_failed record and its cause.
func (inst *App) renderInitErrorPanel() {
	for range c.PanelCentralInside().KeepIter() {
		inst.applyProblemResult(problemview.Render(problemview.Input{Ids: inst.ids, ScopeKey: "problems-list",
			Problems: inst.problems.Snapshot(), State: &inst.problemsList}))
	}
}
