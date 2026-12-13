package imzhost

import (
	"fmt"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/apps/capinspector"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/helphost"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/distsummary"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/metricsoverlay"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/runtimestatus"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/videooutput"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics/hostcheck"
	"strconv"
)

// idleRepaintIntervalSecs is the steady-state repaint cadence requested by
// DecorateRenderer in interactive mode. egui overrides it with sooner
// repaints for input and animation (it keeps the earliest deadline), so it
// only bounds how often a fully idle window refreshes. Matches the imztop
// sampler's 1 s tick; the Rust side mirrors it (src/imzero2/app.rs's
// IDLE_REPAINT_INTERVAL). Apps that change without interaction faster than
// this can request a sooner repaint themselves.
const idleRepaintIntervalSecs = 1.0

// ChromeConfig configures the shared imzero2 host chrome wrapped around an
// inner renderer by DecorateRenderer. The zero value renders bare chrome
// (no extra menus, no status line, no video-output control, no F1 help).
type ChromeConfig struct {
	// ExtraMenus, when non-nil, is invoked inside the top MenuBar scope
	// after the built-in File / Layout / Window menus (used by the dock host to
	// inject its "Apps" menu). May be nil.
	ExtraMenus func()
	// Status, when non-nil, renders the runtime status line in the bottom
	// panel. May be nil — the bottom row collapses to the metrics overlay
	// alone.
	Status *runtimestatus.Snapshot
	// Host, when non-nil, makes the status segments clickable (opening the
	// capinspector) and is required for HelpHost. May be nil.
	Host *windowhost.Inst
	// VideoOutput renders the ADR-0088 videooutput codec control (carousel:
	// true; elle: false).
	VideoOutput bool
	// HelpHost wires the F1 shortcut to open/focus the HelpHost (carousel:
	// true; elle: false). Requires Host != nil.
	HelpHost bool
	// Launcher, when non-empty, wires the F2 shortcut to open-or-raise this
	// app (ADR-0214 §SD1) — the launcher. Empty leaves F2 unbound, which is
	// what the screenshot-tour path and any host without a launcher want.
	// Requires Host != nil.
	Launcher app.AppIdT
	// ShowRunning, when non-nil, puts "Running windows" at the top of the
	// Window menu: it opens the app center on its Running tab, every open
	// window with what it costs (ADR-0348). Host boot sets it where the app
	// center can be launched. May be nil.
	ShowRunning func() (err error)
	// Workstatelets, when non-nil, puts "Save desktop as workstatelet" in the
	// Window menu (ADR-0369). Host boot sets it where captured
	// documents can be stored. May be nil.
	Workstatelets *WorkstateletMenu
	// CopyWindowLink, when non-nil, puts "Copy link to this window" in the
	// Window menu: the active window's boxer: link on the clipboard, which
	// raises that window when followed (ADR-0409). Host boot sets
	// it where the link service runs; it is called on the render goroutine
	// and must not block. May be nil.
	CopyWindowLink func(key uint64)
}

// WorkstateletMenu is what the Window menu's "Save desktop as workstatelet"
// calls (ADR-0369 §SD7).
type WorkstateletMenu struct {
	// Save asks for a capture of the open windows, stored under title. It
	// returns once the capture is queued, with an error for a title that
	// cannot name a document; the outcome of the capture is Status.
	Save func(title string) (err error)
	// Status is the last save's outcome in a line of text, empty before the
	// first one.
	Status func() (text string)
}

// DecorateRenderer wraps an inner renderer in the shared host chrome:
// top PanelTop with the File / Layout / Window menus + an optional ExtraMenus
// callback (used by the dock host to inject its "Apps" menu), bottom
// PanelBottom with a runtime status line + the metrics overlay.
// cc.ExtraMenus may be nil — the screenshot tour path uses nil since
// there is no WindowHost in tour mode. cc.Status may be nil — the
// bottom row collapses to the metrics overlay alone. cc.Host may be nil
// — the status segments stay non-clickable when no windowhost is
// available to open the capinspector.
func DecorateRenderer(inner func() error, cc ChromeConfig) func() error {
	ids := c.NewWidgetIdStack()
	_ = ids
	// Screenshot/tour mode (IMZERO2_SCREENSHOT_DIR set). Drives two things,
	// captured once so the per-frame closure doesn't repeat the env read:
	//   1. Skips the bottom status panel — the metrics overlay (Go ms / Rust
	//      ms / vsync / network / fps) and the run_id chip in runtimestatus
	//      change byte-for-byte every frame, producing 30+ "modified" file
	//      diffs every tour rerun without any visual content change.
	//   2. Keeps requesting immediate repaints (continuous mode) so every
	//      pass renders for capture, rather than the interactive idle
	//      heartbeat below.
	screenshotMode := imzero2env.ScreenshotDir.Get() != ""
	// served: this process is a headless pixel-streaming carrier listening for
	// remote viewers (IMZERO2_HEADLESS_LISTEN set by imzero2-demo.service / the
	// nix module), as opposed to the desktop host or a screenshot tour. The
	// "viewport" is then a shared remote stream, not a per-viewer window, so the
	// File→Quit affordance below is omitted: it maps to ViewportCommand::Close,
	// which the headless host treats as a process shutdown — a single remote
	// click would take the demo down for everyone (ADR-0085). A remote viewer
	// closes their browser tab instead. Captured once; the env is read by the
	// Rust client too but the Go process inherits it.
	served := imzero2env.HeadlessListen.Get() != ""
	// Render cadence (IMZERO2_RENDER_CADENCE), captured once — the launch-time
	// default, and the fallback when no remote stream is live. Continuous
	// (default) paints at vsync rate; reactive drops to an idle heartbeat when
	// nothing is happening. The Rust client reads the same variable; both sides
	// must agree, since egui takes the soonest repaint deadline (an immediate
	// request on either side overrides the other's heartbeat). The headless
	// host's cadence is also runtime-switchable from the viewer, so the
	// per-frame closure prefers that live value (videoState.HostReactive) over
	// this flag when a stream is connected.
	reactive := imzero2env.RenderCadence.Get() == imzero2env.RenderCadenceReactive
	// ADR-0088: the remote-stream codec control. Persists the selected codec
	// across frames; renders only when a remote viewer has reported decode
	// capabilities (so it is invisible under the desktop host).
	videoState := &videooutput.State{}
	textCheck := hostcheck.New()
	// The frame-rate inspector's pinned state, owned here as the widget asks.
	fpsState := &distsummary.State{}
	// The title typed into Window ▸ Save desktop as workstatelet, at one
	// address across frames as a bound text field needs, and what Save
	// answered on the click.
	workstateletTitle := new(string)
	workstateletRefusal := ""
	return func() error {
		// F1 global shortcut: open or raise HelpHost. The cached value
		// was drained from egui's input queue during StateManager.Sync
		// of the previous frame (consume_key already removed it), and
		// this chrome is a process singleton — the safe shape for a
		// consumer of process-global input (the other shape is a
		// per-instance consumer gated on app.FrameContextI.WindowFocused; see
		// GetF1KeyPressed). OpenOrRaise is what makes the recurring
		// press sane: the first opens the help window, every further
		// one brings the same window back to the front instead of
		// stacking another. Skipped in tour mode (host == nil) since
		// there's no windowhost to open into.
		if cc.HelpHost && cc.Host != nil && c.CurrentApplicationState.StateManager.GetF1KeyPressed() {
			// Help opens on the active window's help book, so F1 over an
			// app reads that app's help; over a window without a book, or
			// with nothing active, help opens (or stays) where it was.
			helphost.PushRef(helphost.RefForApp(help.DefaultLibrary, activeAppId(cc.Host)))
			if _, _, openErr := cc.Host.OpenOrRaise(helphost.ManifestId); openErr != nil {
				log.Warn().Err(openErr).Msg("F1: helphost open failed")
			}
		}
		// F2: the launcher (ADR-0214 §SD1). Same shape as F1 and for the same
		// reasons — a process-singleton consumer of a consumed key, and
		// OpenOrRaise so a second press raises the launcher rather than
		// stacking another window. This is what makes the corpus searchable
		// while apps are open, which the empty-state pane could not do because
		// it exists only while nothing is.
		if cc.Launcher != "" && cc.Host != nil && c.CurrentApplicationState.StateManager.GetF2KeyPressed() {
			if _, _, openErr := cc.Host.OpenOrRaise(cc.Launcher); openErr != nil {
				log.Warn().Err(openErr).Msg("F2: launcher open failed")
			}
		}
		// Drive the next frame. Continuous mode (the default) and screenshot
		// capture always request an immediate repaint. Reactive mode requests
		// a slow idle heartbeat instead; egui still repaints immediately for
		// input and animation (it keeps the earliest deadline), so interaction
		// stays at vsync rate while a visible-but-idle window drops to a few
		// fps. The Rust side mirrors this (src/imzero2/app.rs).
		//
		// The headless host's cadence is runtime-switchable from the browser
		// viewer (ADR-0088/0024): prefer the host's live cadence over the
		// launch-time flag so a viewer-driven switch takes effect on the Go side
		// too. videoState carries the value the host reported on the previous
		// frame (refreshed by videooutput.RenderStatus below — a one-frame lag).
		// Without this the Go side stays pinned to the launch cadence, and the
		// immediate repaint defeats a runtime switch to reactive since egui
		// takes the soonest repaint deadline. Falls back to the launch-time flag
		// when no stream is live (desktop host, or before a viewer connects).
		reactiveNow := reactive
		if live, ok := videoState.HostReactive(); ok {
			reactiveNow = live
		}
		if screenshotMode || !reactiveNow {
			c.RequestRepaint()
		} else {
			c.RequestRepaintAfter(idleRepaintIntervalSecs)
		}
		c.CurrentApplicationState.StartServersideFrame()
		defer c.CurrentApplicationState.FinishServersideFrame()
		// The first frames compare the Go side's text widths with the
		// host's (ADR-0419 §SD9).
		textCheck.Frame()
		// Resolved per frame rather than captured at setup: the Density
		// submenu below switches the preset at runtime (ADR-0032 §SD1,
		// Update 2026-08-23). ActiveDensity is an atomic load, so this is
		// cheaper than the env-var handle it replaced. ADR-0032 §SD2 — IDS
		// spacing tokens at the active density preset.
		density := styletokens.ActiveDensity()
		for range c.PanelTop(ids.PrepareStr("topPanel")).KeepIter() {
			for range c.MenuBar().KeepIter() {
				// File menu holds only Quit, which terminates the host — omit the
				// whole menu when served headlessly (see `served` above). Restore
				// the menu (not just the item) if File gains a safe entry.
				if !served {
					for range c.MenuButton(c.Atoms().Text("File").Keep()).KeepIter() {
						if c.Button(ids.PrepareStr("quit"), c.Atoms().Text("Quit").Keep()).SendResp().HasPrimaryClicked() {
							c.ContextSendViewPortCommandClose()
						}
					}
				}
				for range c.MenuButton(c.Atoms().Text("Layout").Keep()).KeepIter() {
					c.GuiZoomZoomMenuButtons()
					// IDS density preset (ADR-0032 §SD1). The switch has to
					// land on both sides of the FFFI boundary: the Go token
					// tables feed every widget's own spacing arithmetic, while
					// SetIdsDensity re-applies the Rust style overlay that
					// drives egui's built-in spacing and the type scale. The
					// selection reads back from ActiveDensity every frame, so
					// a switch from anywhere else (another host, a future
					// config reload) shows up here without extra state.
					for range c.MenuButton(c.Atoms().Text("Density").Keep()).KeepIter() {
						selected := density
						if selector.Segmented(ids, "density", &selected).
							Style(selector.StyleRadio).
							Vertical().
							Option(styletokens.DensityTight, "Tight").
							Option(styletokens.DensityStandard, "Standard").
							Option(styletokens.DensityRoomy, "Roomy").
							SendResp() {
							styletokens.SetActiveDensity(selected)
							c.SetIdsDensity(uint32(selected))
						}
					}
				}
				for range c.MenuButton(c.Atoms().Text("Window").Keep()).KeepIter() {
					if cc.ShowRunning != nil {
						if c.Button(ids.PrepareStr("showRunning"), c.Atoms().Text("Running windows").Keep()).SendResp().HasPrimaryClicked() {
							if err := cc.ShowRunning(); err != nil {
								log.Warn().Err(err).Msg("Window menu: the app center did not open")
							}
						}
						c.Separator().Horizontal().Send()
					}
					// Whole-desktop arrangements over the windowhost's windows,
					// computed in Go from the geometry the host reports.
					if cc.Host != nil {
						// The desktop's layout (ADR-0346 §SD1, §SD7): the
						// floating desktop, or a layout the host keeps live.
						// Read back each frame so a switch from elsewhere (the
						// env var at launch, an agent) shows here.
						layout := cc.Host.Layout()
						for range c.MenuButton(c.Atoms().Text("Desktop layout").Keep()).KeepIter() {
							selected := layout
							sel := selector.Segmented(ids, "desktopLayout", &selected).Style(selector.StyleRadio).Vertical()
							for _, l := range windowhost.Layouts {
								sel = sel.Option(l, l.String())
							}
							if sel.SendResp() {
								_ = cc.Host.SetLayout(selected)
							}
							if layout == windowhost.LayoutMainStack {
								c.Separator().Horizontal().Send()
								p := cc.Host.LayoutParams()
								c.Label(fmt.Sprintf("Main ratio %d%%, main windows %d", int(p.MainRatio*100+0.5), p.MainCount)).Send()
								for range c.HorizontalTop().KeepIter() {
									if c.Button(ids.PrepareStr("mainRatioDown"), c.Atoms().Text("Ratio -").Keep()).SendResp().HasPrimaryClicked() {
										p.MainRatio -= windowhost.MainRatioStep
										cc.Host.SetLayoutParams(p)
									}
									if c.Button(ids.PrepareStr("mainRatioUp"), c.Atoms().Text("Ratio +").Keep()).SendResp().HasPrimaryClicked() {
										p.MainRatio += windowhost.MainRatioStep
										cc.Host.SetLayoutParams(p)
									}
									if c.Button(ids.PrepareStr("mainCountDown"), c.Atoms().Text("Main -").Keep()).SendResp().HasPrimaryClicked() {
										p.MainCount--
										cc.Host.SetLayoutParams(p)
									}
									if c.Button(ids.PrepareStr("mainCountUp"), c.Atoms().Text("Main +").Keep()).SendResp().HasPrimaryClicked() {
										p.MainCount++
										cc.Host.SetLayoutParams(p)
									}
								}
							}
							// Per-window float (ADR-0346 §SD4), on the active
							// window until the chords of §SD5 land.
							if active := windowhost.WindowKeyT(cc.Host.ActiveWindow()); layout.Tiled() && active != 0 {
								c.Separator().Horizontal().Send()
								floating := cc.Host.WindowFloating(active)
								label := "Float active window"
								if floating {
									label = "Tile active window"
								}
								if c.Button(ids.PrepareStr("floatActive"), c.Atoms().Text(label).Keep()).SendResp().HasPrimaryClicked() {
									_ = cc.Host.FloatWindow(active, !floating)
								}
							}
						}
						c.Separator().Horizontal().Send()
						// One-shot arrangements are floating-desktop commands;
						// on a tiled desktop the layout is what moves windows.
						if !layout.Tiled() {
							for _, cmd := range windowhost.ArrangeCommands {
								if c.Button(ids.PrepareStr("arrange-"+cmd.String()), c.Atoms().Text(cmd.String()).Keep()).SendResp().HasPrimaryClicked() {
									cc.Host.Arrange(cmd)
								}
							}
							c.Separator().Horizontal().Send()
						}
					}
					// The active window's link, which raises it from any
					// surface for as long as this session lasts.
					if cc.CopyWindowLink != nil && cc.Host != nil {
						if key := cc.Host.ActiveWindow(); key != 0 {
							if c.Button(ids.PrepareStr("copyWindowLink"), c.Atoms().Text("Copy link to this window").Keep()).SendResp().HasPrimaryClicked() {
								cc.CopyWindowLink(uint64(key))
							}
						}
					}
					// Forgets every window's position and size; egui then
					// re-places each one from its defaults.
					if c.Button(ids.PrepareStr("arrangeWindows"), c.Atoms().Text("Reset window positions").Keep()).SendResp().HasPrimaryClicked() {
						c.MemoryResetAreas()
					}
					// The open windows and the layout as one document, listed
					// in the launcher from then on (ADR-0369 §SD7).
					if cc.Workstatelets != nil {
						c.Separator().Horizontal().Send()
						for range c.MenuButton(c.Atoms().Text("Save desktop as workstatelet").Keep()).KeepIter() {
							for range c.IdScope(ids.PrepareStr("workstatelet")) {
								c.TextEdit(ids.PrepareStr("title"), *workstateletTitle, false).
									HintText("Title").
									AccessibleName("Workstatelet title").
									DesiredWidth(220).
									SendRespVal(workstateletTitle)
								// The button is drawn whatever the title holds; an
								// empty title is refused by Save, with the reason.
								if c.Button(ids.PrepareStr("save"), c.Atoms().Text("Save").Keep()).SendResp().HasPrimaryClicked() {
									workstateletRefusal = ""
									if err := cc.Workstatelets.Save(*workstateletTitle); err != nil {
										workstateletRefusal = err.Error()
									}
								}
								status := workstateletRefusal
								if status == "" && cc.Workstatelets.Status != nil {
									status = cc.Workstatelets.Status()
								}
								if status != "" {
									c.Label(status).Wrap().Send()
								}
							}
						}
					}
					if cc.Host != nil {
						// Every agent's marks at once; a task's own
						// clear is on its badge (ADR-0297 §SD8).
						c.Separator().Horizontal().Send()
						if c.Button(ids.PrepareStr("clearMarks"), c.Atoms().Text("Clear agent marks").Keep()).SendResp().HasPrimaryClicked() {
							cc.Host.Marks().ClearAll()
						}
					}
				}
				if cc.ExtraMenus != nil {
					cc.ExtraMenus()
				}
				c.AddSpace(styletokens.GapSections(density))
			}
		}
		if !screenshotMode {
			for range c.PanelBottom(ids.PrepareStr("bottomPanel")).Resizable(false).KeepIter() {
				// Right to left, so the codec indicator is drawn first and
				// keeps the right edge; the rest runs left to right in what
				// is left and is clipped there. Laid out left to right, the
				// frame-time quantiles pushed the indicator past the window's
				// edge below about 1700 points (ADR-0363 (proposed) M1).
				for range c.Horizontal().KeepIter() {
					for range c.UiWithLayout().MainDirRightToLeft().CrossAlignCenter().KeepIter() {
						// ADR-0088: compact active-codec indicator; clicking it opens
						// the video-output settings dialog (ShowDialog, below).
						if cc.VideoOutput {
							videooutput.RenderStatus(videooutput.Input{Ids: ids, State: videoState})
						}
						for range c.HorizontalLeftToRight().KeepIter() {
							c.UiClipToMaxRectX()
							c.AddSpace(styletokens.GapItems(density))
							// While agents' marks are on the overlay (ADR-0297): say
							// so where the person looks, with the way to clear them.
							if cc.Host != nil {
								if n := cc.Host.Marks().Len(); n > 0 {
									label := icons.PhHighlighter + " " + strconv.Itoa(n) + " agent mark"
									if n != 1 {
										label += "s"
									}
									c.Label(label).Send()
									if c.Button(ids.PrepareStr("statusClearMarks"), c.Atoms().Text("Clear").Keep()).SendResp().HasPrimaryClicked() {
										cc.Host.Marks().ClearAll()
									}
									c.AddSpace(styletokens.GapSections(density))
								}
							}
							if cc.Status != nil {
								rs := runtimestatus.Render(runtimestatus.Input{
									Ids: ids, ScopeKey: "runtimestatus", Snapshot: cc.Status, Clickable: cc.Host != nil,
								})
								if capId := rs.Clicked; capId != "" && cc.Host != nil {
									// Push the selection first: a fresh open pops it in
									// newApp(), a raise leaves it for the live instance's
									// next Frame (consumePendingSelection). OpenOrRaise
									// keeps the status bar at one inspector — clicking
									// another chip retargets and raises that window
									// rather than stacking a sibling per click.
									capinspector.PushSelection(capinspector.CapId(capId))
									_, _, openErr := cc.Host.OpenOrRaise(capinspector.ManifestId)
									if openErr != nil {
										log.Warn().Err(openErr).Str("capId", capId).
											Msg("status-bar: capinspector open failed")
									}
								}
								// Visual separator before the metrics block; the
								// status segment is process-static info, metrics
								// is per-frame telemetry — the gap signals the
								// shift in cadence.
								c.AddSpace(styletokens.GapSections(density))
							}
							metricsoverlay.Render(metricsoverlay.Input{Ids: ids, ScopeKey: "metrics", Fps: fpsState})
						}
					}
				}
			}
		}
		// ADR-0088: the video-output settings dialog floats over the app when
		// opened from the status-bar indicator (self-hides otherwise).
		if cc.VideoOutput {
			videooutput.RenderDialog(videooutput.Input{Ids: ids, State: videoState})
		}
		return inner()
	}
}

// activeAppId returns the app of the shell's active window, or "" when no
// window is active.
func activeAppId(host *windowhost.Inst) (appId app.AppIdT) {
	key := windowhost.WindowKeyT(host.ActiveWindow())
	if key == 0 {
		return
	}
	for _, w := range host.WindowInfos() {
		if w.Key == key {
			appId = w.AppId
			return
		}
	}
	return
}
