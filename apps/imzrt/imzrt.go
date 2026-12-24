package imzrt

import (
	"context"
	"sync"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/trendsmooth"
)

// Sampler is a process-wide singleton: there is exactly one Go runtime per
// process, so one shared history is the correct model (ADR-0061 SD3). Per-window
// UI state lives on the *App the registry hands back from each Open().
var (
	samplerOnce sync.Once
	sampler     *Sampler
	samplerErr  error
)

// App is the per-window imzrt instance. The registry's factory ctor allocates a
// fresh App per Open(); all instances read the one shared Sampler. M1 carries
// only chrome state (the WidgetIdStack and the spacing density); user-visible
// per-window selections land here as later milestones add panels with controls.
type App struct {
	// ids is the per-instance WidgetIdStack the host pre-prepares with a
	// window-unique salt every frame. Captured from MountCtx.Ids() at Mount; the
	// ctor seeds a fresh stack so tour mode and tests work without a Mount call.
	ids *c.WidgetIdStack
	// density resolves IDS spacing tokens at the active preset (ADR-0032 §SD2).
	density styletokens.DensityE
	// schedSpectro is the per-window scheduling-latency spectrogram state
	// (heatmapscroll texture + colormap), built lazily on the first frame that
	// carries the histogram's bucket layout. See imzrt_panel_sched.go.
	schedSpectro schedSpectroState

	// smooth is the per-window trend-smoothing overlay for the rate/latency
	// plots (ADR-0152; shared helper — see the trendsmooth package doc for
	// the design commitments, and ADR-0061's 2026-07-31 update for which
	// series are wired and which are excluded on purpose).
	smooth *trendsmooth.State

	// bus and tasks back the Profiles tab's capture→publish→explore path
	// (ADR-0061's 2026-08-01 update). Nil outside a real Mount (tour
	// mode); the affordances then surface the failure instead of acting.
	bus   app.BusI
	tasks task.TaskApiI

	// Operations state (imzrt_ops.go). frameCtx is the current frame's
	// context, for routing the person's controls through the catalog.
	// pendingTab is a dock tab show_tab asked for, activated once on the
	// next frame that draws the dock; shownTab names it, as the view
	// resource reports it. latchedView is the view resource as this
	// window last latched it.
	frameCtx    app.FrameContextI
	pendingTab  uint64
	shownTab    string
	latchedView viewValue

	// problems is the window's problem board (ADR-0413): the sampler's
	// start and each profile kind's capture and handover, re-stated every
	// frame from the shared state (publishProblems). problemsChip is the
	// status row chip's state, problemsBadge the Profiles header's,
	// problemsList the init-failure panel's.
	problems      *problems.Board
	problemsChip  problemview.State
	problemsBadge problemview.State
	problemsList  problemview.State
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{
		ids:     c.NewWidgetIdStack(),
		density: styletokens.ActiveDensity(),
		smooth:  trendsmooth.New(),
	}
	// A board only this window reads, for tour mode and tests; Mount
	// replaces it with the registered one.
	inst.problems = problems.NewBoard(manifest.Id, 0, zerolog.Nop())
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.bus = ctx.Bus()
	inst.tasks = task.ForApp(ctx)
	inst.problems = problems.Attach(ctx)
	return
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) { return }

// Frame renders one frame of the imzrt window body. The host has already
// pre-pushed a window-unique salt onto inst.ids, so widget ids derived from it
// are scoped per window.
func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	// Re-resolve: the density preset is runtime-switchable (Layout ▸ Density).
	inst.density = styletokens.ActiveDensity()
	inst.frameCtx = ctx
	// The shared sampler moves inside this window's frame, never between
	// frames (ADR-0329 §SD3).
	inst.latchView()
	s, sErr := ensureSampler()
	inst.publishProblems(sErr)
	if sErr != nil {
		inst.renderInitErrorPanel()
		return
	}
	snap := s.Latest()
	inst.renderApp(snap, s)
	return
}

func ensureSampler() (s *Sampler, err error) {
	samplerOnce.Do(func() {
		built, buildErr := NewSampler(SamplerOptions{})
		if buildErr != nil {
			samplerErr = buildErr
			log.Error().Err(buildErr).Msg("imzrt: sampler init failed")
			return
		}
		built.Start(context.Background())
		sampler = built
	})
	s = sampler
	err = samplerErr
	return
}

// Stable dock tab identifiers. egui_dock keys its persistent layout state off
// them, so they must not be reused across tabs.
const (
	dockTabHeap     uint64 = 1
	dockTabGC       uint64 = 2
	dockTabSched    uint64 = 3
	dockTabProfiles uint64 = 4
)

// renderApp lays the body out inside the runtime-created window scope: a pinned
// top bar, a status row at the foot, and a DockArea holding the Heap and GC tabs. M3 adds the Scheduler tab
// to the same leaf (ADR-0061).
func (inst *App) renderApp(snap *PublishedSnapshot, s *Sampler) {
	inst.smooth.BeginFrame()
	if snap == nil {
		for range c.PanelCentralInside().KeepIter() {
			c.Label("Imzrt: waiting for first sample…").Send()
		}
		return
	}

	for range c.PanelTopInside(inst.ids.PrepareStr("imzrt-topbar")).Resizable(false).KeepIter() {
		inst.renderTopBar(s)
	}
	for range c.PanelBottomInside(inst.ids.PrepareStr("imzrt-status")).Resizable(false).KeepIter() {
		inst.renderStatusRow(snap)
	}
	for range c.PanelCentralInside().KeepIter() {
		for dock := range c.DockArea(inst.ids.PrepareStr("imzrt-dock")) {
			dock.InitRoot(dockTabHeap, dockTabGC, dockTabSched, dockTabProfiles)
			if inst.pendingTab != 0 {
				// show_tab: once, so the person's next click wins.
				dock.ActivateTab(inst.pendingTab)
				inst.pendingTab = 0
			}
			for range dock.Tab(dockTabHeap, "Heap") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderHeapPanel(snap)
				}
			}
			for range dock.Tab(dockTabGC, "GC") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderGCPanel(snap)
				}
			}
			for range dock.Tab(dockTabSched, "Scheduler") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderSchedPanel(snap)
				}
			}
			for range dock.Tab(dockTabProfiles, "Profiles") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderProfilesPanel()
				}
			}
		}
	}
}

// renderInitErrorPanel is the window when the sampler did not start: the
// board's list, which holds the sampler_failed record and its cause.
func (inst *App) renderInitErrorPanel() {
	for range c.PanelCentralInside().KeepIter() {
		res := problemview.Render(problemview.Input{Ids: inst.ids, ScopeKey: "problems-list",
			Problems: inst.problems.Snapshot(), State: &inst.problemsList})
		inst.applyProblemResult(res)
	}
}

// publishProblems re-states the board from the shared state: the sampler's
// start, and each profile kind's last capture and handover. The state is
// process-global, so every imzrt window's board carries the same records;
// a republish of an unchanged view changes nothing.
func (inst *App) publishProblems(samplerErr error) {
	inst.problems.Check("sampler", samplerErr, problems.Problem{Code: "sampler_failed",
		Message: "The runtime sampler did not start, so there is nothing to plot. Reopen imzrt once the cause is fixed."})
	for _, spec := range profileKinds {
		inst.problems.Set(profileSource(spec), profileProblems(spec)...)
	}
}

// applyProblemResult applies what a problemview part reported. imzrt's
// records carry no remedy, so only a dismissal is acted on.
func (inst *App) applyProblemResult(res problemview.Result) {
	if res.Dismiss != 0 {
		inst.problems.Dismiss(res.Dismiss)
	}
}

// sectionHeader renders a bold panel sub-heading followed by a horizontal rule.
func (inst *App) sectionHeader(title string) {
	for rt := range c.RichTextLabel(title) {
		rt.Strong()
	}
	c.Separator().Send()
}
