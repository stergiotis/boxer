// Package imzero2env centralises the IMZERO2_* environment variables
// consumed across the imzero2 demo carousel, tours, and embedded
// applications. Each spec is registered with the boxer-wide registry
// (ADR-0058).
package imzero2env

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/extbin"
)

// Render cadence values for [RenderCadence].
const (
	RenderCadenceContinuous = "continuous"
	RenderCadenceReactive   = "reactive"
)

// Startup video codec values for [HeadlessCodec] (ADR-0088). A cross-language
// contract: the Rust client's VideoCodec::parse (codeclane.rs) accepts these
// canonical spellings when reading IMZERO2_HEADLESS_CODEC.
const (
	HeadlessCodecH264   = "h264"
	HeadlessCodecVP9    = "vp9"
	HeadlessCodecAV1    = "av1"
	HeadlessCodecAV1444 = "av1-444" // AV1 High profile, 4:4:4 chroma
	HeadlessCodecMesh   = "mesh"    // ADR-0128 draw-stream lane (no encoder; viewer paints via WebGL2)
)

var (
	// ScreenshotDir is the destination for per-window PNG captures
	// produced by the demo tour infrastructure. Empty means
	// "screenshot capture disabled".
	ScreenshotDir = env.NewPath(env.Spec{
		Name:        "IMZERO2_SCREENSHOT_DIR",
		Description: "destination directory for per-window PNG captures; empty disables capture",
		Category:    env.CategoryDev,
	})

	// ScreenshotDeterministic gates whether demos / tours with
	// non-deterministic content (time-of-day, live sysmetrics, randomised
	// initial state, etc.) participate in a screenshot capture run. Empty
	// = "include everything" (default — reviewers still see them).
	// Non-empty = "skip" — the widgets TestDriver omits demos tagged
	// with registry.DemoFlagNonDeterministic, and standalone tour
	// drivers (imztop, regex_explorer) return early so their PNGs aren't
	// produced. Used for byte-stable captures suitable for CI gating or
	// review diffs.
	ScreenshotDeterministic = env.NewString(env.Spec{
		Name:        "IMZERO2_SCREENSHOT_DETERMINISTIC",
		Description: "non-empty: skip non-deterministic demos / tours so captures are byte-stable across runs",
		Category:    env.CategoryDev,
	})

	// AllowNetwork gates the demo widgets that fetch external
	// resources (tiles, HTTP APIs). The legacy contract is "any
	// non-empty value other than \"1\" is treated as off".
	AllowNetwork = env.NewString(env.Spec{
		Name:        "IMZERO2_ALLOW_NETWORK",
		Description: "set to \"1\" to allow demo widgets to fetch external resources",
		Category:    env.CategoryDev,
	})

	// ClientBinary is the imzero2 GUI client the Go host launches and
	// speaks the command protocol to.
	//
	// Empty is not an error and not a headless mode: the host falls back to
	// reading and writing that protocol on stdin/stdout, so a caller who
	// merely forgot the path sees a process that starts, logs normally, and
	// never opens a window. That failure is quiet enough to cost an
	// afternoon, which is the argument for setting the path once in the
	// environment rather than retyping it per invocation.
	//
	// Declared as a path so a value like ~/repo/boxer/... expands.
	// ImZeroClientConfig derives its --clientBinary flag from this spec, so
	// the flag and the variable cannot drift apart.
	ClientBinary = env.NewPath(env.Spec{
		Name:        "IMZERO2_CLIENT_BINARY",
		Description: "path to the imzero2 GUI client the host launches; empty speaks the command protocol on stdin/stdout instead of opening a window",
		Category:    env.CategoryDev,
		CliFlagName: "clientBinary",
	})

	// DebugMode selects an imzero2 launch profile: "memcheck",
	// "massif", "flamegraph", or "heaptrack". Empty means the default
	// launch path.
	DebugMode = env.NewString(env.Spec{
		Name:        "BOXER_IMZERO_DEBUG_MODE",
		Description: "imzero2 debug profile: memcheck|massif|flamegraph|heaptrack; empty uses the default launcher",
		Category:    env.CategoryDev,
	})

	// RenderGoroutineCheck binds the FFFI channel to the render loop's
	// goroutine (ADR-0261): an imzero2 call from any other goroutine then
	// panics there, naming the caller, instead of interleaving into the
	// frame. Off by default because each message pays a stack read to learn
	// its goroutine.
	RenderGoroutineCheck = env.NewBool(env.Spec{
		Name:        "IMZERO2_RENDER_GOROUTINE_CHECK",
		Description: "true: panic when an imzero2 call reaches the FFFI channel off the render loop's goroutine (ADR-0261); costs about a nanosecond per message on amd64 and arm64, microseconds elsewhere",
		Category:    env.CategoryDev,
	})

	// Density is the IDS density preset (tight | standard | roomy).
	// Case-insensitive; anything else is treated as "standard".
	//
	// Launch-time seed only: the host chrome's Layout ▸ Density menu
	// switches the live preset on both sides of the FFFI boundary
	// (ADR-0032 §SD1, Update 2026-08-23), and the switch is not written
	// back here.
	Density = env.NewString(env.Spec{
		Name:        "IMZERO2_DENSITY",
		Description: "IDS density preset (tight|standard|roomy) at launch, switchable at runtime via the Layout > Density menu; empty defaults to standard",
		Category:    env.CategoryDev,
	})

	// DesktopLayout seeds the desktop's layout at launch (ADR-0346 §SD7):
	// the floating desktop, or a tiled layout the window host keeps live.
	// The set is windowhost.LayoutIdents, kept equal by a test there.
	DesktopLayout = env.NewCategorialString(env.Spec{
		Name:        "IMZERO2_DESKTOP_LAYOUT",
		Default:     "floating",
		Description: "the desktop's layout at launch (ADR-0346): floating, or a tiled layout the window host keeps live — main-stack, tile, columns, rows or monocle; switchable at runtime via Window > Desktop layout; for scenes and demos",
		Category:    env.CategoryDev,
	}, []string{"floating", "main-stack", "tile", "columns", "rows", "monocle"})

	// Theme is the IDS colour theme (dark | fresh), read once at launch
	// on both sides of the FFFI boundary (ADR-0258). Case-insensitive;
	// anything other than "fresh" is the IDS dark palette. There is no
	// runtime switch: widgets are free to resolve palette tokens at init,
	// so a process is one theme from its first frame to its last.
	Theme = env.NewString(env.Spec{
		Name:        "IMZERO2_THEME",
		Description: "IDS colour theme at launch: dark (the IDS palette, default) | fresh (the light theme of ADR-0258); chosen once per process, not switchable at runtime",
		Category:    env.CategoryDev,
	})

	// ScreenshotSize is the canonical capture size override for tours.
	// Parsed as "WxH" (e.g. "1600x900"). When set, the widgets
	// TestDriver uses these dimensions as the stage rect for every
	// demo (overriding per-demo Demo.Stage values); standalone tours
	// (imztop, regex_explorer) switch from full-viewport capture to
	// rect-based capture at the same size. The launch wrapper
	// (src/rust/hmi.sh) widens the eframe viewport to fit so the
	// captured rect does not silently clip. ADR-0057 SD5.
	ScreenshotSize = env.NewString(env.Spec{
		Name:        "IMZERO2_SCREENSHOT_SIZE",
		Description: "tour capture size as WxH (e.g. 1600x900); empty uses per-demo defaults",
		Category:    env.CategoryDev,
	})

	// IdsFonts swaps the client's faces for the IDS bundle built into it
	// (ADR-0030 §SD10), whatever font files it was launched with. Read by
	// the Rust client (src/imzero2/apphost.rs), which takes "on" in any
	// case and nothing else, and by the Go launcher, which then measures no
	// text from the font files it passed (ADR-0419): they are not the faces
	// drawn.
	IdsFonts = env.NewString(env.Spec{
		Name:        "IMZERO2_IDS_FONTS",
		Description: "on: the client draws in the IDS font bundle built into it instead of the font files it was launched with; text widths on the Go side are then estimates",
		Category:    env.CategoryDev,
	})

	// RenderCadence selects how the imzero2 frame loop schedules repaints
	// when the UI is idle (no input or animation):
	//   - "continuous" (default): request a repaint every pass, so the client
	//     paints at vsync rate. Most responsive; an occluded window is still
	//     throttled to the compositor's frame-callback rate for free, so this
	//     no longer floods the slow-frame log (that gate keys on real work,
	//     not wall-clock — see metrics.shouldWarnSlowFrame).
	//   - "reactive": after a short warmup, request only a slow idle heartbeat;
	//     egui still repaints immediately for input and animation, so
	//     interaction stays at vsync rate while a visible-but-idle window drops
	//     to a few fps, saving CPU/GPU.
	// Read by both the Go decorator (carousel.decorateRenderer) and the Rust
	// client (src/imzero2/app.rs), which inherits the variable as a child
	// process.
	RenderCadence = env.NewCategorialString(env.Spec{
		Name:        "IMZERO2_RENDER_CADENCE",
		Description: "frame-loop repaint cadence when idle: continuous (vsync rate) | reactive (idle heartbeat)",
		Category:    env.CategoryDev,
		Default:     RenderCadenceContinuous,
	}, []string{RenderCadenceContinuous, RenderCadenceReactive})

	// WakeFifo is set by the Go host for the client it launches, not by
	// hand: the path of a FIFO the host writes a byte to when the window
	// should run a pass now, between the reactive cadence's heartbeats
	// (ADR-0363 §M4, proposed). The client (src/imzero2/wake.rs) reads it with
	// std::env; the host sets it in application.newWaker. Unset, the client
	// keeps its cadence.
	WakeFifo = env.NewString(env.Spec{
		Name:        "IMZERO2_WAKE_FIFO",
		Description: "set by the host for its client: FIFO the host writes to when the window should run a pass between heartbeats",
		Category:    env.CategorySystem,
	})

	// AudioLaneToDevice and AudioLaneFromDevice are set by the Go host for
	// the client it launches, not by hand: the two FIFOs of the audio lane
	// (ADR-0372 §SD4), on which the host and the client's carrier
	// exchange the messages of a remote viewer's audio device. The client
	// (src/imzero2/audiolane.rs) reads them with std::env; the host sets
	// them in application.newAudioLane when IMZERO2_HEADLESS_LISTEN names a
	// carrier. Unset, the session has no audio device.
	AudioLaneToDevice = env.NewString(env.Spec{
		Name:        "IMZERO2_AUDIO_LANE_TO_DEVICE",
		Description: "set by the host for its client: FIFO the host writes audio lane messages for the active viewer's audio device to",
		Category:    env.CategorySystem,
	})
	AudioLaneFromDevice = env.NewString(env.Spec{
		Name:        "IMZERO2_AUDIO_LANE_FROM_DEVICE",
		Description: "set by the host for its client: FIFO the client writes what the active viewer's audio device announces and reports to",
		Category:    env.CategorySystem,
	})

	// Puffin gates the Rust client's puffin profiler: scope collection
	// (puffin::set_scopes_on) and the loopback puffin_http server on
	// 127.0.0.1:8585, which a `puffin_viewer --url 127.0.0.1:8585` attaches to.
	// Unset/falsy, the client compiles the scopes in but never turns them on,
	// so each puffin::profile_scope! costs one relaxed atomic load and the
	// port stays closed.
	//
	// This mirrors the EGUI_INSPECTION gate on the `inspection` feature: the
	// capability ships in the development build (build_rust.sh passes
	// --features puffin; the production build_rust_dist.sh does not) and the
	// runtime variable, not the compile flag, is the switch. Like that port, this one is unauthenticated — it exposes
	// internal frame timings and scope names to any local user — so it stays
	// closed until asked for. Read by the Rust client (main.rs), which
	// inherits the variable as a child process; registered here so the
	// ADR-0058 catalog stays the one place every IMZERO2_* knob is
	// discoverable. See ADR-0195 (2026-08-18 Update).
	Puffin = env.NewBool(env.Spec{
		Name:        "IMZERO2_PUFFIN",
		Description: "truthy enables the Rust client's puffin scope collection and its loopback profiler server on 127.0.0.1:8585; unset leaves the compiled-in scopes off and the port closed",
		Category:    env.CategoryDev,
	})

	// The IMZERO2_HEADLESS_* group configures the headless remote-access
	// host (ADR-0024): the Rust client renders offscreen, encodes H.264
	// via ffmpeg, and serves a browser viewer over one WebSocket. These
	// are read by the Rust client (which inherits the launcher's
	// environment), not by Go; they are registered here so the ADR-0058
	// catalog (doc/env-vars.md) is the single place every IMZERO2_* knob
	// is discoverable, as with the Rust-read IMZERO2_SCREENSHOT_* vars
	// above.

	// HeadlessListen is the carrier bind address (host:port); this port
	// and port+1 each serve the viewer page and accept the WebSocket
	// upgrade. Empty disables remote access.
	HeadlessListen = env.NewString(env.Spec{
		Name:        "IMZERO2_HEADLESS_LISTEN",
		Description: "headless carrier bind address host:port (port and port+1 both serve page + WebSocket); empty disables remote access",
		Category:    env.CategoryDev,
	})

	// HeadlessInsecureExpose is the opt-in to a non-loopback
	// HeadlessListen (ADR-0082 SD1). The carrier has no authentication or
	// TLS of its own, so without it the Rust client refuses to start on any
	// address that is not loopback; with it, whoever reaches the port
	// controls the session. Read by the Rust client (wscarrier.rs) and by
	// hmi_headless.sh, which applies the same rule before building.
	HeadlessInsecureExpose = env.NewBool(env.Spec{
		Name:        "IMZERO2_HEADLESS_INSECURE_EXPOSE",
		Description: "truthy lets the headless carrier bind a non-loopback IMZERO2_HEADLESS_LISTEN; it has no auth or TLS, so anyone who reaches the port controls the session. Unset, such a bind refuses to start",
		Category:    env.CategoryDev,
	})

	// HeadlessAllowedOrigins lists the origins, besides the request's own
	// host, whose pages may open the carrier's WebSocket. The carrier refuses
	// an upgrade whose Origin names another host than its Host header, so a
	// page on another site cannot drive the session from a visitor's
	// browser; a reverse proxy that rewrites Host names its public origin
	// here. A client that sends no Origin (not a browser page) is unaffected.
	// Read by the Rust client (wscarrier.rs).
	HeadlessAllowedOrigins = env.NewString(env.Spec{
		Name:        "IMZERO2_HEADLESS_ALLOWED_ORIGINS",
		Description: "comma-separated origins (scheme://host[:port], as a browser sends Origin) whose pages may open the headless carrier's WebSocket besides the request's own host; for a reverse proxy that rewrites Host",
		Category:    env.CategoryDev,
	})

	// HeadlessIgnoreClose, when truthy, makes a viewport-close request (an
	// app-emitted ViewportCommand::Close, e.g. a "Quit" menu item) a no-op
	// instead of a host shutdown — so one viewer of a served deployment cannot
	// terminate the shared host (ADR-0085). The genuine shutdown path (the Go
	// control closing the FFFI2 pipe) is unaffected. Read by the Rust client
	// (headless.rs); the carousel also reads HeadlessListen to drop the Quit
	// affordance entirely in served mode. Registered here for the env catalog.
	HeadlessIgnoreClose = env.NewBool(env.Spec{
		Name:        "IMZERO2_HEADLESS_IGNORE_CLOSE",
		Description: "truthy makes a UI viewport-close (e.g. a File→Quit item) a no-op instead of a host shutdown; set for a long-lived served deployment so one viewer can't take the host down for everyone",
		Category:    env.CategoryDev,
	})

	// HeadlessMaxConnections bounds how many viewers may be connected to the
	// carrier at once (ADR-0086 SD2 active/passive roster): one is active
	// (drives input), the rest passive (read-only), and a surplus connection
	// past this bound is refused. Read by the Rust client (wscarrier.rs).
	HeadlessMaxConnections = env.NewInt(env.Spec{
		Name:        "IMZERO2_HEADLESS_MAX_CONNECTIONS",
		Description: "max simultaneous viewers on the carrier (ADR-0086 active/passive roster): 1 active + the rest passive; a surplus connection is refused",
		Category:    env.CategoryDev,
		Default:     "8",
	})

	// HeadlessFps is the headless render tick in Hz (Rust clamps to
	// 1–240). Paces the FFFI2 loop in place of vsync.
	HeadlessFps = env.NewFloat(env.Spec{
		Name:        "IMZERO2_HEADLESS_FPS",
		Description: "headless render tick in Hz, 1-240; Rust clamps to that range",
		Category:    env.CategoryDev,
		Default:     "60",
	})

	// HeadlessPixelsPerPoint is the initial HiDPI scale of the offscreen
	// target (Rust clamps to 0.25–4.0); a connected viewer's reported
	// devicePixelRatio then takes over.
	HeadlessPixelsPerPoint = env.NewFloat(env.Spec{
		Name:        "IMZERO2_HEADLESS_PIXELS_PER_POINT",
		Description: "initial offscreen HiDPI scale, 0.25-4.0; a connected viewer's devicePixelRatio takes over",
		Category:    env.CategoryDev,
		Default:     "1.0",
	})

	// HeadlessEncoderArgs overrides the ffmpeg encode arguments between
	// the rawvideo input and the -f h264 output. Empty uses the VAAPI
	// default (h264_vaapi -bf 0 -qp:v 26 -g 100000); the documented
	// software fallback is "-c:v libopenh264 -rc_mode off -bf 0 -g 100000".
	HeadlessEncoderArgs = env.NewString(env.Spec{
		Name:        "IMZERO2_HEADLESS_ENCODER_ARGS",
		Description: "override ffmpeg encode args between rawvideo input and -f h264 output; empty uses the VAAPI default",
		Category:    env.CategoryDev,
	})

	// FfmpegBin pins the ffmpeg binary the Rust client spawns for both the
	// SD5 lane probe and the stream encoder (codeclane.rs, encoderpipe.rs),
	// replacing the bare PATH lookup. Set it when the host must use one
	// specific build — an airgapped target pointing at a bundled static
	// ffmpeg — without shadowing the system ffmpeg for other tools. Empty
	// keeps the PATH lookup. Declared beside extbin's ffmpeg program, which
	// honours the same variable, so the toolkit's Go spawns and the Rust
	// client agree on one build.
	FfmpegBin = extbin.FfmpegBin

	// HeadlessCodec picks the startup video codec lane (ADR-0088 SD4): the host
	// muxes through NUT and the viewer decodes via WebCodecs. h264 (default)
	// also honours IMZERO2_HEADLESS_ENCODER_ARGS; vp9/av1 use the built-in
	// lanes. The active codec is then runtime-switchable from the Go "video
	// output" control. Read by the Rust client (codeclane.rs), not by Go.
	HeadlessCodec = env.NewCategorialString(env.Spec{
		Name:        "IMZERO2_HEADLESS_CODEC",
		Description: "startup stream lane: h264 (default; honours ENCODER_ARGS) | vp9 | av1 | av1-444 (AV1 4:4:4) | mesh (ADR-0128 draw-stream, WebGL2 viewer); runtime-switchable from the Go control",
		Category:    env.CategoryDev,
		Default:     HeadlessCodecH264,
	}, []string{HeadlessCodecH264, HeadlessCodecVP9, HeadlessCodecAV1, HeadlessCodecAV1444, HeadlessCodecMesh})

	// HeadlessMaxFrames stops the host after N rendered frames (0 =
	// unbounded). A smoke-test hook.
	HeadlessMaxFrames = env.NewInt(env.Spec{
		Name:        "IMZERO2_HEADLESS_MAX_FRAMES",
		Description: "stop after N rendered frames (0 = unbounded); smoke-test hook",
		Category:    env.CategoryDev,
		Default:     "0",
	})

	// HeadlessDumpDir, when set, dumps rendered frames as PNG into the
	// directory for verification. Empty disables.
	HeadlessDumpDir = env.NewPath(env.Spec{
		Name:        "IMZERO2_HEADLESS_DUMP_DIR",
		Description: "directory for per-frame PNG dumps (verification) and for client-requested captures (ADR-0154 CaptureRequest); empty disables both",
		Category:    env.CategoryDev,
	})

	// HeadlessDumpEvery dumps every Nth frame when IMZERO2_HEADLESS_DUMP_DIR
	// is set.
	HeadlessDumpEvery = env.NewInt(env.Spec{
		Name:        "IMZERO2_HEADLESS_DUMP_EVERY",
		Description: "with IMZERO2_HEADLESS_DUMP_DIR, dump every Nth frame",
		Category:    env.CategoryDev,
		Default:     "60",
	})

	// HeadlessRasterStats turns on the headless host's per-frame raster
	// timer: microseconds spent turning one egui pass into a BGRA frame in
	// host memory (tessellation, plus the render pass + readback on the wgpu
	// host or the raster on the CPU host). A percentile summary is logged
	// when the host exits. Sampled at the same point in both pixel hosts, so
	// the two are directly comparable; off by default and costing one branch
	// per frame when off. Not the FFFI dispatch cost — that is already
	// reported to the Go side per frame (ADR-0062).
	HeadlessRasterStats = env.NewBool(env.Spec{
		Name:        "IMZERO2_HEADLESS_RASTER_STATS",
		Description: "log a per-frame raster-cost percentile summary (tessellate + frame into host memory) when the headless host exits; comparable across the wgpu and CPU pixel hosts",
		Category:    env.CategoryDev,
	})

	// HeadlessRasterThreads sizes the CPU rasterizer's worker pool in the
	// headless_soft build. 0 (the default) means half the hardware threads,
	// which is where the measured curve peaks: the work splits into rows of
	// 64px tiles, so useful width is bounded by the tile-row count (19 at
	// 1920x1200), and past the peak contention makes it slower again. Rayon's
	// own default -- every hardware thread -- is about 1.5x off that optimum.
	// Ignored by the wgpu host, which has no such pool.
	HeadlessRasterThreads = env.NewInt(env.Spec{
		Name:        "IMZERO2_HEADLESS_RASTER_THREADS",
		Description: "CPU rasterizer worker threads in the headless_soft build; 0 = half the hardware threads (where the measured curve peaks)",
		Category:    env.CategoryDev,
		Default:     "0",
	})

	// HeadlessH264Out appends the raw Annex-B H.264 elementary stream to
	// this file for verification. Empty disables.
	HeadlessH264Out = env.NewPath(env.Spec{
		Name:        "IMZERO2_HEADLESS_H264_OUT",
		Description: "append the raw Annex-B H.264 stream to this file (verification); empty disables",
		Category:    env.CategoryDev,
	})

	// HeadlessSelect, in a dual-feature (desktop + headless) build, picks
	// the headless host at runtime when set to "1" or "on"; ignored in
	// single-host builds (the compiled feature decides).
	HeadlessSelect = env.NewString(env.Spec{
		Name:        "IMZERO2_HEADLESS",
		Description: "dual-feature builds only: 1 or on selects the headless host at runtime; ignored in single-host builds",
		Category:    env.CategoryDev,
	})

	// The IMZERO2_DEPLOY_* group configures the on-box pull-build-and-atomic-
	// deploy tool (ADR-0085, `imzero2 deploy`): a build-capable box polls
	// boxer's release tags, builds on-box, gates with ws_probe, and atomically
	// swaps a `current` symlink. Read by the Go deploy command; each has a
	// matching cli flag that overrides the env value.

	DeployRoot = env.NewPath(env.Spec{
		Name:        "IMZERO2_DEPLOY_ROOT",
		Description: "on-box deploy root (ADR-0085); workspace/releases/current derive from it unless overridden",
		Category:    env.CategorySystem,
		Default:     "/opt/imzero2",
		CliFlagName: "root",
	})

	DeployWorkspace = env.NewPath(env.Spec{
		Name:        "IMZERO2_DEPLOY_WORKSPACE",
		Description: "persistent git clone + build caches; empty derives <root>/workspace",
		Category:    env.CategorySystem,
		CliFlagName: "workspace",
	})

	DeployReleasesDir = env.NewPath(env.Spec{
		Name:        "IMZERO2_DEPLOY_RELEASES_DIR",
		Description: "immutable release snapshots releases/<tag>/; empty derives <root>/releases",
		Category:    env.CategorySystem,
		CliFlagName: "releases-dir",
	})

	DeployCurrent = env.NewPath(env.Spec{
		Name:        "IMZERO2_DEPLOY_CURRENT",
		Description: "the `current` symlink the demo unit runs through; empty derives <root>/current",
		Category:    env.CategorySystem,
		CliFlagName: "current",
	})

	DeployRemote = env.NewString(env.Spec{
		Name:        "IMZERO2_DEPLOY_REMOTE",
		Description: "git remote name in the workspace clone (read-only)",
		Category:    env.CategorySystem,
		Default:     "origin",
		CliFlagName: "remote",
	})

	DeployService = env.NewString(env.Spec{
		Name:        "IMZERO2_DEPLOY_SERVICE",
		Description: "systemd unit restarted on an atomic swap",
		Category:    env.CategorySystem,
		Default:     "imzero2-demo.service",
		CliFlagName: "service",
	})

	DeployScratchPort = env.NewInt(env.Spec{
		Name:        "IMZERO2_DEPLOY_SCRATCH_PORT",
		Description: "loopback port the pre-swap gate binds the candidate carrier on",
		Category:    env.CategorySystem,
		Default:     "18089",
		CliFlagName: "scratch-port",
	})

	DeployLivePort = env.NewInt(env.Spec{
		Name:        "IMZERO2_DEPLOY_LIVE_PORT",
		Description: "the demo service's listen port (post-restart health-probe target)",
		Category:    env.CategorySystem,
		Default:     "8089",
		CliFlagName: "live-port",
	})

	DeployGateAUs = env.NewInt(env.Spec{
		Name:        "IMZERO2_DEPLOY_GATE_AUS",
		Description: "access units ws_probe must decode for the gate and post-restart health check to pass",
		Category:    env.CategorySystem,
		Default:     "30",
		CliFlagName: "gate-aus",
	})

	DeployGateTimeout = env.NewDuration(env.Spec{
		Name:        "IMZERO2_DEPLOY_GATE_TIMEOUT",
		Description: "overall budget for the gate and the post-restart health probe",
		Category:    env.CategorySystem,
		Default:     "120s",
		CliFlagName: "gate-timeout",
	})

	DeployKeep = env.NewInt(env.Spec{
		Name:        "IMZERO2_DEPLOY_KEEP",
		Description: "release dirs to retain for rollback history",
		Category:    env.CategorySystem,
		Default:     "5",
		CliFlagName: "keep",
	})

	DeployRequireSignedTags = env.NewBool(env.Spec{
		Name:        "IMZERO2_DEPLOY_REQUIRE_SIGNED_TAGS",
		Description: "verify a tag's GPG/SSH signature (git verify-tag) before building; disable only on a trusted/loopback box",
		Category:    env.CategorySystem,
		Default:     "true",
		CliFlagName: "require-signed-tags",
	})
)

// ScreenshotSizeWH parses [ScreenshotSize] as "WxH". Returns (0,0,false)
// when the env var is unset, empty, or malformed; ok=true implies both
// dimensions are strictly positive. The 'x' separator is
// case-insensitive ("1600x900" and "1600X900" both parse).
func ScreenshotSizeWH() (w int32, h int32, ok bool) {
	raw := ScreenshotSize.Get()
	if raw == "" {
		return
	}
	idx := strings.IndexAny(raw, "xX")
	if idx <= 0 || idx == len(raw)-1 {
		return
	}
	wInt, wErr := strconv.ParseInt(raw[:idx], 10, 32)
	if wErr != nil || wInt <= 0 {
		return
	}
	hInt, hErr := strconv.ParseInt(raw[idx+1:], 10, 32)
	if hErr != nil || hInt <= 0 {
		return
	}
	w = int32(wInt)
	h = int32(hInt)
	ok = true
	return
}
