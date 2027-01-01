//! Headless render host (ADR-0024 SD2, ADR-0205).
//!
//! Drives the FFFI2 interpreter against a hand-rolled `egui::Context` loop
//! instead of eframe: eframe's desktop responsibilities (`HiDPI`, multi-monitor,
//! persistence, viewport lifecycle) are non-issues server-side and are not
//! re-implemented. Under `headless_soft`, frames are rasterized on the CPU via
//! the vendored `egui_software_backend` into tightly-packed BGRA buffers and
//! passed to a [`FrameSink`].
//!
//! Sinks: PNG dumps (verification), the ffmpeg encoder to a file
//! ([`crate::imzero2::encoderpipe`], SD3), and the WebSocket carrier with
//! its embedded browser viewer ([`crate::imzero2::wscarrier`], SD4/SD6).
//! The interpreter and all context setup are shared verbatim with the
//! desktop host via [`apphost::init_common`].
//!
//! Feature split (ADR-0128 M3, ADR-0205): the bare `headless` build is the
//! lean appliance host (SD6): the carrier, the FFFI2 interpreter, and the mesh
//! draw-stream lane only — `ctx.run` + `ctx.tessellate` + serialize, no GPU,
//! no ffmpeg. The PNG dump, the `H264_OUT` file sink, the video-encode probe,
//! and every video codec live under `headless_raster` (enabled by
//! `headless_soft`); the bare `headless` build offers just the mesh lane, so
//! those env vars are inert there.
//!
//! Configuration rides env vars (precedent: `IMZERO2_RENDER_CADENCE`,
//! `IMZERO2_SCREENSHOT_DIR` — the Go launcher inherits its environment to
//! the client process, so no Go-side flag plumbing is needed at v1):
//!
//! - `IMZERO2_HEADLESS_FPS` — render cadence in Hz (default 60). The
//!   FFFI2 stream is consumed once per tick; Go's lockstep protocol is
//!   paced by this clock in place of eframe's vsync.
//! - `IMZERO2_HEADLESS_MAX_FRAMES` — stop after N frames (0 = unbounded;
//!   smoke-test hook).
//! - `IMZERO2_HEADLESS_DUMP_DIR` — when set, dump rendered frames as
//!   `frame_NNNNNN.png` into this directory. It is also where a client's
//!   `CaptureRequest` lands (ADR-0154 SD4) — the request names the file, the
//!   host owns the directory — so a scripted driver needs this set even when it
//!   wants no periodic dump at all (pair it with a large `DUMP_EVERY`).
//! - `IMZERO2_HEADLESS_DUMP_EVERY` — dump every Nth frame (default 60).
//! - `IMZERO2_HEADLESS_PIXELS_PER_POINT` — initial `HiDPI` scale of the
//!   offscreen target (default 1.0). A connected viewer's reported
//!   viewport + pixel scale (devicePixelRatio × zoom) take over via
//!   `ViewportResize`; this only covers the pre-connect default.
//! - `IMZERO2_HEADLESS_H264_OUT` — when set, spawn the ffmpeg encoder
//!   (ADR-0024 SD3) and append the raw Annex-B H.264 byte stream to this
//!   file. Phase 2 verification target; the Phase 4/5 WebSocket carrier
//!   replaces the file writer with a broadcaster.
//! - `IMZERO2_HEADLESS_ENCODER_ARGS` — whitespace-split override of the H.264
//!   encode arguments (between the rawvideo input and the muxer). Applies to
//!   H.264 only, and only when `IMZERO2_HEADLESS_CODEC` is unset or `h264`.
//!   When unset, the lane is chosen automatically (`CodecLane::best` — VAAPI
//!   when it encodes on this host, else `libopenh264`); set this to force
//!   software — e.g. `-c:v libopenh264 -rc_mode off -bf 0 -g 100000` (constant
//!   quality + infinite GOP, measured frame-stable) — or to pin specific
//!   encoder args. VP9/AV1 have no equivalent override; they always take
//!   `CodecLane::best`.
//! - `IMZERO2_HEADLESS_LISTEN` — bind address for the WebSocket carrier
//!   (e.g. `127.0.0.1:8089`); the embedded browser viewer page is served
//!   over HTTP on port+1. Unset = remote access disabled.
//! - `IMZERO2_HEADLESS_IGNORE_CLOSE` — truthy (`1`/`true`/`yes`/`on`) makes a
//!   viewport-close request (an app-emitted `ViewportCommand::Close`, e.g. a
//!   "Quit" menu item) a no-op instead of a host shutdown. Set it for a
//!   long-lived served deployment so one viewer cannot tear the shared host
//!   down for everyone (ADR-0085). The genuine shutdown path — the Go control
//!   closing the FFFI2 pipe (`PeerClosed`) — is unaffected. Unset = a close
//!   request shuts the host down (the right default for a one-shot run).

use crate::imzero2::appconfig::AppConfig;
use crate::imzero2::apphost;
#[cfg(feature = "headless_raster")]
use crate::imzero2::carrierhost;
use crate::imzero2::carrierhost::{Cadence, CarrierHost, Geometry, IDLE_HEARTBEAT};
use crate::imzero2::codeclane::CodecLane;
#[cfg(feature = "headless_raster")]
use crate::imzero2::codeclane::VideoCodec;
#[cfg(feature = "headless_raster")]
use crate::imzero2::encoderpipe::{EncoderSink, EncoderTarget};
#[cfg(feature = "headless_raster")]
use crate::imzero2::framesink::{FrameSink, NullSink, PngDumpSink};
use crate::imzero2::interpreter::InterpretError;

#[derive(thiserror::Error, Debug)]
pub enum HeadlessError {
    #[error("io error: {0}")]
    Io(#[from] std::io::Error),
}

/// Env-var configuration of the headless host. See the module doc. Public so
/// that a host with a renderer of its own reads the same variables the same
/// way.
pub struct HeadlessOpts {
    pub fps: f32,
    pub max_frames: u64,
    /// PNG-dump directory — raster only, so `headless_raster`.
    #[cfg(feature = "headless_raster")]
    pub dump_dir: Option<std::path::PathBuf>,
    #[cfg(feature = "headless_raster")]
    pub dump_every: u64,
    pub pixels_per_point: f32,
    /// H.264 file-sink target — raster + encoder, so `headless_raster`.
    #[cfg(feature = "headless_raster")]
    pub h264_out: Option<std::path::PathBuf>,
    pub lane: CodecLane,
    /// WebSocket carrier bind address (e.g. "127.0.0.1:8089"); the viewer
    /// page is served on port+1. None = carrier disabled.
    pub listen: Option<String>,
    /// When true, a viewport-close request (app-emitted `ViewportCommand::Close`)
    /// is logged and ignored rather than shutting the host down — so one viewer
    /// of a served deployment cannot terminate the shared host (ADR-0085). The
    /// `PeerClosed` shutdown path (the Go control exiting) is unaffected.
    pub ignore_close: bool,
}

impl HeadlessOpts {
    pub fn from_env() -> Self {
        fn parse<T: std::str::FromStr>(name: &str, default: T) -> T {
            std::env::var(name).ok().and_then(|v| v.parse::<T>().ok()).unwrap_or(default)
        }
        #[cfg(feature = "headless_raster")]
        fn path_var(name: &str) -> Option<std::path::PathBuf> {
            std::env::var(name).ok().filter(|v| !v.is_empty()).map(std::path::PathBuf::from)
        }
        // `bool::from_str` only accepts "true"/"false"; accept the usual env
        // truthy spellings so a unit can set `=1` (systemd's idiom).
        fn flag(name: &str) -> bool {
            std::env::var(name)
                .map(|v| {
                    matches!(
                        v.trim().to_ascii_lowercase().as_str(),
                        "1" | "true" | "yes" | "on"
                    )
                })
                .unwrap_or(false)
        }
        let listen = std::env::var("IMZERO2_HEADLESS_LISTEN").ok().filter(|v| !v.is_empty());
        // Resolve (and thus probe) the encoder lane only under `headless_raster`,
        // and only when something will actually encode — a remote carrier or the
        // file dump. PNG-only / null runs never spawn ffmpeg, so probing the
        // VAAPI lane (CodecLane::best) would be pure startup cost (L2). The lean
        // (no-wgpu) build has no encoder at all, so it forces the mesh
        // draw-stream lane (ADR-0128 SD6) — the only lane it can serve.
        #[cfg(feature = "headless_raster")]
        let h264_out = path_var("IMZERO2_HEADLESS_H264_OUT");
        #[cfg(feature = "headless_raster")]
        let lane = if listen.is_some() || h264_out.is_some() {
            build_codec_lane()
        } else {
            CodecLane::software(VideoCodec::H264)
        };
        #[cfg(not(feature = "headless_raster"))]
        let lane = CodecLane::mesh();
        Self {
            fps: parse("IMZERO2_HEADLESS_FPS", 60.0f32).clamp(1.0, 240.0),
            max_frames: parse("IMZERO2_HEADLESS_MAX_FRAMES", 0u64),
            #[cfg(feature = "headless_raster")]
            dump_dir: path_var("IMZERO2_HEADLESS_DUMP_DIR"),
            #[cfg(feature = "headless_raster")]
            dump_every: parse("IMZERO2_HEADLESS_DUMP_EVERY", 60u64).max(1),
            pixels_per_point: parse("IMZERO2_HEADLESS_PIXELS_PER_POINT", 1.0f32).clamp(0.25, 4.0),
            #[cfg(feature = "headless_raster")]
            h264_out,
            lane,
            listen,
            ignore_close: flag("IMZERO2_HEADLESS_IGNORE_CLOSE"),
        }
    }
}

/// Select the startup codec lane (ADR-0088 SD4). `IMZERO2_HEADLESS_CODEC`
/// picks `h264` | `vp9` | `av1` | `av1-444` | `mesh` (the ADR-0128
/// draw-stream lane; default `h264`); the runtime
/// `setVideoPipeline` switch re-selects the same way. The backend is
/// `CodecLane::best` — hardware (VAAPI) when it encodes on this host, else the
/// portable software lane (SD5; avoids the Fedora-mesa `h264_vaapi` ENOSYS
/// respawn loop). For H.264, a non-empty `IMZERO2_HEADLESS_ENCODER_ARGS`
/// short-circuits that with the given args verbatim — the escape hatch to
/// force software (`-c:v libopenh264 …`) or pin a specific encoder — so an
/// existing deployment that sets it behaves exactly as before.
///
/// Under `headless_raster` only — the bare `headless` build has no encoder and
/// forces the mesh lane (see [`HeadlessOpts::from_env`]).
#[cfg(feature = "headless_raster")]
fn build_codec_lane() -> CodecLane {
    let codec = std::env::var("IMZERO2_HEADLESS_CODEC")
        .ok()
        .and_then(|v| VideoCodec::parse(&v))
        .unwrap_or(VideoCodec::H264);
    // Legacy explicit H.264 encoder args (IMZERO2_HEADLESS_ENCODER_ARGS) are
    // honoured verbatim; otherwise pick the best working lane — hardware
    // (VAAPI) if it encodes on this host, else the portable software lane
    // (SD5; avoids the Fedora-mesa h264_vaapi ENOSYS respawn loop).
    if codec == VideoCodec::H264
        && let Some(args) =
            std::env::var("IMZERO2_HEADLESS_ENCODER_ARGS").ok().filter(|v| !v.trim().is_empty())
    {
        // Verbatim, but probed like the automatic lanes: an encoder the
        // box lacks (`-c:v libopenh264` against an ffmpeg built without
        // it) would otherwise hand the sink a lane that can never spawn,
        // and the stream would be dead from the first viewer on.
        let lane = CodecLane::h264(args.split_whitespace().map(str::to_owned).collect());
        let probe = crate::imzero2::codeclane::probe_lane(&lane);
        if probe.is_ok() {
            return lane;
        }
        tracing::warn!(
            ?probe,
            args = %args,
            "IMZERO2_HEADLESS_ENCODER_ARGS lane failed its probe — choosing the lane automatically instead"
        );
    }
    CodecLane::best(codec)
}

/// The rasterizer this build uses (`headless_soft`, CPU-rasterized via
/// `egui_software_backend`).
#[cfg(feature = "headless_soft")]
type Raster = crate::imzero2::softraster::Soft;

/// Per-frame cost of producing one BGRA frame in host memory, sampled at the
/// one point both rasterizers share. What it spans is deliberately the whole
/// comparable unit: tessellation plus whatever each host does to turn the
/// result into bytes a sink can take — for wgpu that includes the render pass,
/// the readback and the row unpad; for the CPU host, the clear and the raster.
/// It is *not* the FFFI dispatch cost, which `ImZeroFffi::last_interpret_us`
/// already reports to the Go side (ADR-0062).
///
/// Off unless `IMZERO2_HEADLESS_RASTER_STATS` is truthy, and when off it costs
/// one branch per frame and never reads the clock.
#[cfg(feature = "headless_raster")]
struct RasterStats {
    /// Per-frame microseconds. Capped so a long-lived served host cannot grow
    /// this without bound; once full it reports what it has and stops sampling.
    us: Vec<u32>,
    /// The tessellation half, sampled on the same frames. Identical work under
    /// either host, so reporting it separately is what lets a reader tell a
    /// rasterizer difference from a scene that is simply expensive to
    /// tessellate.
    tess_us: Vec<u32>,
    /// Shape of the most recent sampled frame: clipped primitives and the
    /// triangles they carry. A CPU rasterizer's cost tracks covered pixels and
    /// overdraw, so "how much was on screen" is the first thing to check when
    /// two measurements of the same host disagree.
    last_prims: usize,
    last_tris: usize,
    enabled: bool,
    full_logged: bool,
}

#[cfg(feature = "headless_raster")]
impl RasterStats {
    const CAP: usize = 100_000;
    /// Report cadence, in sampled frames. There is a report at exit too, but
    /// a host is not always allowed to reach it — a scripted driver tears the
    /// client down once it has its capture, and `play-screenshot-tour.sh`
    /// does exactly that — so the periodic one is what usually carries the
    /// numbers. Each report is cumulative, not per-window.
    const EVERY: usize = 60;

    fn from_env() -> Self {
        let enabled = std::env::var("IMZERO2_HEADLESS_RASTER_STATS")
            .map(|v| {
                matches!(
                    v.trim().to_ascii_lowercase().as_str(),
                    "1" | "true" | "yes" | "on"
                )
            })
            .unwrap_or(false);
        Self {
            us: Vec::new(),
            tess_us: Vec::new(),
            last_prims: 0,
            last_tris: 0,
            enabled,
            full_logged: false,
        }
    }

    /// `None` when disabled, so the caller pays no clock read.
    fn start(&self) -> Option<std::time::Instant> {
        if self.enabled && self.us.len() < Self::CAP {
            Some(std::time::Instant::now())
        } else {
            None
        }
    }

    fn record_tessellate(
        &mut self,
        t: Option<std::time::Instant>,
        clipped: &[egui::ClippedPrimitive],
    ) {
        if let Some(t) = t {
            self.tess_us.push(t.elapsed().as_micros().min(u32::MAX as u128) as u32);
            self.last_prims = clipped.len();
            self.last_tris = clipped
                .iter()
                .map(|p| match &p.primitive {
                    egui::epaint::Primitive::Mesh(m) => m.indices.len() / 3,
                    egui::epaint::Primitive::Callback(_) => 0,
                })
                .sum();
        }
    }

    fn record(&mut self, t: Option<std::time::Instant>, width_px: u32, height_px: u32) {
        if let Some(t) = t {
            self.us.push(t.elapsed().as_micros().min(u32::MAX as u128) as u32);
            if self.us.len().is_multiple_of(Self::EVERY) {
                self.report(width_px, height_px);
            }
            if self.us.len() == Self::CAP && !self.full_logged {
                self.full_logged = true;
                tracing::info!(
                    cap = Self::CAP,
                    "raster-stats sample buffer full — no longer sampling"
                );
            }
        }
    }

    /// Percentiles rather than a mean: frame cost is bounded below by the work
    /// and unbounded above by scheduling, so the tail is the interesting half.
    fn report(&mut self, width_px: u32, height_px: u32) {
        if !self.enabled || self.us.is_empty() {
            return;
        }
        self.us.sort_unstable();
        self.tess_us.sort_unstable();
        let n = self.us.len();
        let at = |q: f64| self.us[(((n - 1) as f64) * q).round() as usize];
        let mean = self.us.iter().map(|&v| v as u64).sum::<u64>() as f64 / n as f64;
        let tn = self.tess_us.len().max(1);
        let tess_p50 = *self.tess_us.get(tn / 2).unwrap_or(&0);
        let tess_mean = self.tess_us.iter().map(|&v| v as u64).sum::<u64>() as f64 / tn as f64;
        tracing::info!(
            backend = "cpu",
            frames = n,
            width_px,
            height_px,
            mean_us = mean.round() as u64,
            p50_us = at(0.50),
            p90_us = at(0.90),
            p99_us = at(0.99),
            min_us = self.us[0],
            max_us = self.us[n - 1],
            tess_mean_us = tess_mean.round() as u64,
            tess_p50_us = tess_p50,
            prims = self.last_prims,
            tris = self.last_tris,
            "raster stats (per frame: rasterize, then tessellate separately)"
        );
    }
}

/// Returns true when any viewport command requests a close — the
/// interpreter signals graceful shutdown this way (matches the desktop
/// host, where eframe acts on the same command).
fn close_requested(out: &egui::FullOutput) -> bool {
    out.viewport_output
        .values()
        .any(|vo| vo.commands.iter().any(|c| matches!(c, egui::ViewportCommand::Close)))
}

/// Sleep until `deadline`, returning early — but never before
/// `min_next` (the fps cap) — when the carrier signals activity.
/// Pending wake tokens are drained so a burst counts once.
fn sleep_until_or_wake(
    deadline: std::time::Instant,
    min_next: std::time::Instant,
    waker: &std::sync::mpsc::Receiver<()>,
) {
    let now = std::time::Instant::now();
    if now >= deadline {
        return;
    }
    match waker.recv_timeout(deadline - now) {
        Ok(()) => {
            while waker.try_recv().is_ok() {}
            let now = std::time::Instant::now();
            if now < min_next {
                std::thread::sleep(min_next - now);
            }
        }
        Err(std::sync::mpsc::RecvTimeoutError::Timeout) => (),
        Err(std::sync::mpsc::RecvTimeoutError::Disconnected) => {
            // No carrier holds a sender (host keeps one, so this is
            // defensive): plain sleep.
            std::thread::sleep(deadline - now);
        }
    }
}

pub fn run_main_loop(config: AppConfig) -> Result<(), HeadlessError> {
    let opts = HeadlessOpts::from_env();
    // Initial geometry only: a connected viewer's reported viewport and
    // pixel scale take over via ViewportResize (clamped per tick below).
    let mut geometry = Geometry::of_points(
        config.initial_main_window_width,
        config.initial_main_window_height,
        opts.pixels_per_point,
    );
    tracing::info!(
        args = ?config,
        width_px = geometry.width_px,
        height_px = geometry.height_px,
        pixels_per_point = geometry.pixels_per_point,
        fps = opts.fps,
        max_frames = opts.max_frames,
        "headless host up and running (ADR-0024 Phase 1)"
    );

    // The rasterizer — pixel builds only (`headless_soft` on the CPU).
    // The lean (ADR-0128 SD6) build has none: it tessellates and serializes
    // the mesh lane instead.
    #[cfg(feature = "headless_raster")]
    let mut raster = Raster::new(
        geometry.width_px,
        geometry.height_px,
        geometry.pixels_per_point,
    )?;
    #[cfg(not(feature = "headless_raster"))]
    tracing::info!(
        "mesh-only appliance host (no-raster build, ADR-0128 SD6): the draw-stream lane is the only \
         codec; video codecs, PNG dump (IMZERO2_HEADLESS_DUMP_DIR), and H264_OUT are unavailable here"
    );
    // Clamp resizes to a conservative WebGL2 MAX_TEXTURE_SIZE floor.
    #[cfg(feature = "headless_raster")]
    let max_texture_side = raster.max_texture_side;
    #[cfg(not(feature = "headless_raster"))]
    let max_texture_side: usize = 8192;

    let ctx = egui::Context::default();
    let (mut fffi, reactive) = apphost::init_common(
        &ctx,
        &config,
        std::io::stdin().lock(),
        std::io::stdout().lock(),
    );
    // ADR-0281 §SD5: captures rasterize on the CPU, apart from the live frame.
    #[cfg(feature = "capture_raster")]
    fffi.set_capture_raster(Box::new(
        crate::imzero2::captureraster::SoftCaptureRaster::default(),
    ));
    let mut cadence = Cadence::from_reactive(reactive);
    tracing::info!(
        ?cadence,
        "render cadence (IMZERO2_RENDER_CADENCE; runtime-switchable via the wire)"
    );

    // Pixel sinks (PNG dump, H.264 file) — raster, so full build only.
    #[cfg(feature = "headless_raster")]
    let mut sinks: Vec<Box<dyn FrameSink>> = Vec::new();
    #[cfg(feature = "headless_raster")]
    if let Some(dir) = &opts.dump_dir {
        sinks.push(Box::new(PngDumpSink::new(dir.clone(), opts.dump_every)?));
    }
    #[cfg(feature = "headless_raster")]
    if let Some(out) = &opts.h264_out {
        sinks.push(Box::new(EncoderSink::new(
            geometry.width_px,
            geometry.height_px,
            opts.fps,
            opts.lane.clone(),
            EncoderTarget::File(out.clone()),
        )?));
    }
    // The waker lets carrier activity (input, resize, cadence change,
    // connect) interrupt a reactive sleep; the host keeps one sender so
    // the channel never disconnects.
    let (waker_tx, waker_rx) = std::sync::mpsc::channel::<()>();
    let _waker_keepalive = waker_tx.clone();
    // The WebSocket carrier (ADR-0024 Phases 4–5), with what this host keeps
    // for it between passes. Starting it probes what the host encodes.
    let mut carrier: Option<CarrierHost> = match &opts.listen {
        Some(listen) => Some(CarrierHost::start(
            listen,
            geometry,
            cadence,
            opts.fps,
            opts.lane.clone(),
            waker_tx,
        )?),
        None => None,
    };
    #[cfg(feature = "headless_raster")]
    if sinks.is_empty() && carrier.is_none() {
        sinks.push(Box::new(NullSink));
    }

    let frame_dt = std::time::Duration::from_secs_f32(1.0 / opts.fps);
    let start = std::time::Instant::now();
    let mut next_deadline = std::time::Instant::now();
    // Reactive bookkeeping: when the last pass ran, and how soon egui
    // asked to be run again (repaint_delay of the last pass).
    let mut last_pass = std::time::Instant::now().checked_sub(frame_dt).unwrap();
    let mut repaint_hint = std::time::Duration::ZERO;
    let mut frame_idx: u64 = 0;
    // Latch so an app that re-emits ViewportCommand::Close every frame under
    // `ignore_close` logs once, not once per frame.
    let mut warned_ignore_close = false;
    #[cfg(feature = "headless_raster")]
    let mut bgra_frame: Vec<u8> = Vec::new();
    #[cfg(feature = "headless_raster")]
    let mut raster_stats = RasterStats::from_env();
    let mut egui_events: Vec<egui::Event> = Vec::new();

    loop {
        match cadence {
            Cadence::Continuous => {
                let now = std::time::Instant::now();
                if now < next_deadline {
                    // Fixed tick: wake tokens are drained but do not move
                    // the deadline (predictable cadence).
                    sleep_until_or_wake(next_deadline, next_deadline, &waker_rx);
                }
                next_deadline += frame_dt;
                if next_deadline < std::time::Instant::now() {
                    // Fell behind (slow frame); skip missed ticks instead of bursting.
                    next_deadline = std::time::Instant::now();
                }
            }
            Cadence::Reactive => {
                // Next pass when egui asked for one (animations, scheduled
                // repaints, Go-side RequestRepaint) or at the idle
                // heartbeat — whichever is sooner, floored by the fps cap.
                // Wire activity (input/resize/connect) wakes us early.
                let min_next = last_pass + frame_dt;
                let hint = if carrier.as_ref().is_some_and(|c| c.needs_join_progress()) {
                    frame_dt
                } else {
                    repaint_hint.min(IDLE_HEARTBEAT)
                };
                let deadline = (last_pass + hint).max(min_next);
                sleep_until_or_wake(deadline, min_next, &waker_rx);
                // Keep the continuous anchor fresh so a runtime switch
                // doesn't burst to catch up.
                next_deadline = std::time::Instant::now() + frame_dt;
            }
        }
        last_pass = std::time::Instant::now();

        // Runtime cadence switch (wire SetCadence — the viewer's toggle).
        if let Some(c) = &mut carrier
            && let Some(new) = c.take_cadence(cadence)
        {
            cadence = new;
            next_deadline = std::time::Instant::now();
        }

        // Lane switch (wire SetLane — a viewer that shows either).
        if let Some(c) = &mut carrier
            && c.take_lane()
        {
            next_deadline = std::time::Instant::now();
        }

        // Viewport resize: apply the viewer's reported geometry — rebuild
        // the offscreen target and update egui's scale; the carrier has
        // re-announced the hello and restarted the encoder.
        if let Some(c) = &mut carrier
            && let Some(new) = c.take_resize(max_texture_side, geometry)
        {
            // A pixel build re-sizes its target; the lean build only
            // tracks geometry (mesh coords cross in points).
            #[cfg(feature = "headless_raster")]
            raster.resize(new.width_px, new.height_px, new.pixels_per_point);
            geometry = new;
        }

        // Remote input (ADR-0024 SD8), translated at the host edge; the
        // interpreter sees ordinary egui events.
        egui_events.clear();
        if let Some(c) = &mut carrier {
            c.take_input(&mut egui_events);
        }

        let mut raw_input = egui::RawInput {
            screen_rect: Some(geometry.screen_rect()),
            max_texture_side: Some(max_texture_side),
            time: Some(start.elapsed().as_secs_f64()),
            predicted_dt: frame_dt.as_secs_f32(),
            // ADR-0242 SD2: focus is an ordered input event, so the carrier's
            // translator holds it. A host with no carrier (local, screenshot,
            // test driver) is focused.
            focused: carrier.as_ref().is_none_or(|c| c.focused()),
            events: std::mem::take(&mut egui_events),
            ..Default::default()
        };
        raw_input.viewports.entry(egui::ViewportId::ROOT).or_default().native_pixels_per_point =
            Some(geometry.pixels_per_point);

        let mut shutdown = false;
        // The accessibility tree is switched on while someone asks for it, and
        // the Go control is told what video this host and its viewer can do:
        // both before `run_ui` below, whose dispatch reads them.
        if let Some(c) = &mut carrier {
            c.before_pass(&ctx, &mut fffi, geometry, cadence);
        }
        // ADR-0154 SD4: a capture request is taken before the pass, so that an
        // SVG sidecar (ADR-0266 (proposed) §SD5) can be queued for the export
        // plugin to write from the same pass the PNG below rasterizes.
        #[cfg(feature = "headless_raster")]
        let capture = carrier.as_ref().and_then(|c| c.take_capture());
        #[cfg(feature = "headless_raster")]
        let capture_svg = capture.as_ref().filter(|r| r.svg).and_then(|r| {
            carrierhost::queue_capture_svg(
                &fffi.export_state,
                opts.dump_dir.as_deref(),
                &r.name,
                r.svg_fonts,
            )
        });
        // Mirrors eframe 0.34's epi_integration: `run_ui(raw_input, |ui| {
        // app.logic(ui.ctx(), ..) })` — the interpreter dispatches against
        // the live pass exactly as it does under the desktop host.
        let mut out = ctx.run_ui(raw_input, |ui| {
            if let Err(e) = fffi.interpret_commands_outer(ui.ctx()) {
                match e {
                    InterpretError::PeerClosed => {
                        tracing::info!("peer closed pipe — initiating graceful shutdown");
                        shutdown = true;
                    }
                    other => {
                        // Mirrors the desktop host: log and continue; transient
                        // vs. fatal classification is future field experience.
                        tracing::error!(error = %other, "interpret error during dispatch");
                    }
                }
            }
        });
        if close_requested(&out) {
            if opts.ignore_close {
                // Served deployment (ADR-0085): a viewport-close from the UI
                // (e.g. an app "Quit") must not shut the shared host down for
                // every viewer. Ignore it; the genuine shutdown is PeerClosed
                // (the Go control exiting), handled above. Latched to one log.
                if !warned_ignore_close {
                    tracing::warn!(
                        "viewport close requested — ignored (IMZERO2_HEADLESS_IGNORE_CLOSE set)"
                    );
                    warned_ignore_close = true;
                }
            } else {
                tracing::info!("viewport close requested — shutting down headless host");
                shutdown = true;
            }
        }
        repaint_hint = out
            .viewport_output
            .get(&egui::ViewportId::ROOT)
            .map(|v| v.repaint_delay)
            .unwrap_or(std::time::Duration::ZERO);

        // What the pass resolved that a viewer cannot see in the pixels: text
        // copied to the clipboard (ADR-0082 SD6), the cursor shape (ADR-0024
        // Update 2026-07-28) and the accessibility tree (ADR-0154 SD1).
        if let Some(c) = &mut carrier {
            c.after_pass(&out.platform_output, frame_idx);
        }

        // ADR-0088: apply a runtime codec switch the Go control requested
        // (drained after dispatch; the carrier re-points the encoder).
        if let Some(req) = fffi.take_video_pipeline_request()
            && let Some(c) = &mut carrier
        {
            c.switch_codec(req);
            next_deadline = std::time::Instant::now();
        }
        // Draw-stream lane (ADR-0128): texture deltas are mirrored every
        // frame; while the lane is active, this frame's tessellation is
        // serialized and broadcast in place of rasterizing.
        if let Some(c) = &mut carrier {
            c.draw_stream(&out.textures_delta, geometry, out.pixels_per_point, || {
                ctx.tessellate(out.shapes.clone(), out.pixels_per_point)
            });
        }
        // Pixel path — full build only. The lean build already emitted this
        // frame on the mesh lane above (or has no viewer), and has no GPU to
        // rasterize with, so it does nothing here.
        #[cfg(feature = "headless_raster")]
        {
            // ADR-0154 SD4: a capture request forces the pixel path for this
            // frame even when nothing else consumes pixels — an idle host with
            // no viewer is exactly the case a scripted capture runs in.
            let need_pixels = !sinks.is_empty()
                || capture.is_some()
                || carrier.as_ref().is_some_and(|c| c.wants_pixels());
            if need_pixels {
                let t_tess = raster_stats.start();
                let clipped = ctx.tessellate(out.shapes, out.pixels_per_point);
                raster_stats.record_tessellate(t_tess, &clipped);
                let t_raster = raster_stats.start();
                let rendered =
                    raster.render_and_readback(&clipped, &out.textures_delta, &mut bgra_frame);
                // Applied above, failed or not; egui asserts (debug builds)
                // that a dropped TexturesDelta is empty.
                out.textures_delta.clear();
                rendered?;
                let (width_px, height_px) = (geometry.width_px, geometry.height_px);
                raster_stats.record(t_raster, width_px, height_px);
                for sink in &mut sinks {
                    sink.on_frame(&bgra_frame, width_px, height_px, frame_idx);
                }
                if let (Some(req), Some(c)) = (capture, carrier.as_ref()) {
                    c.capture(
                        &req.name,
                        opts.dump_dir.as_deref(),
                        &bgra_frame,
                        width_px,
                        height_px,
                        frame_idx,
                        || {
                            capture_svg
                                .as_deref()
                                .and_then(|p| {
                                    carrierhost::capture_svg_written(&fffi.export_state, p)
                                })
                                .unwrap_or_default()
                        },
                    );
                }
                if let Some(c) = &mut carrier {
                    c.frame(&bgra_frame, width_px, height_px, frame_idx);
                }
            } else {
                // Nobody consumes pixels: skip tessellation, the render pass
                // and the readback, but keep the renderer's texture state
                // current, and let the carrier reap a just-disconnected
                // session's encoder.
                raster.apply_textures_only(&out.textures_delta);
                if let Some(c) = &mut carrier {
                    c.no_frame(geometry.width_px, geometry.height_px, frame_idx);
                }
            }
        }
        // Every consumer above has read the deltas by reference. The lean
        // build with no carrier has none, and has nothing to keep in sync.
        out.textures_delta.clear();
        frame_idx += 1;

        if shutdown {
            break;
        }
        if opts.max_frames > 0 && frame_idx >= opts.max_frames {
            tracing::info!(
                frames = frame_idx,
                "IMZERO2_HEADLESS_MAX_FRAMES reached — exiting"
            );
            break;
        }
    }
    #[cfg(feature = "headless_raster")]
    raster_stats.report(geometry.width_px, geometry.height_px);
    tracing::info!(
        frames = frame_idx,
        elapsed_s = start.elapsed().as_secs_f64(),
        "headless host done"
    );
    Ok(())
}
