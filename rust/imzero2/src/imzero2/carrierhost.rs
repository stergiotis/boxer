//! The host's side of the remote-access carrier (ADR-0024): what a host does
//! with its [`WsCarrier`] before and after each pass, whoever puts the frame
//! into pixels.
//!
//! The CPU-rasterized host ([`crate::imzero2::headless`]) is one user. A host
//! that draws with a renderer of its own is another, and both then treat their
//! viewers alike: the same cancel-before-input on an owner change (ADR-0242
//! SD2), the same packing of capabilities and stream telemetry for the Go
//! control (ADR-0088), the same clamp on a viewer's resize, the same
//! acknowledgement of a capture (ADR-0154 SD4).
//!
//! A pass with a [`CarrierHost`], in the order the carrier's contract needs:
//!
//! 1. [`CarrierHost::take_cadence`], [`CarrierHost::take_lane`],
//!    [`CarrierHost::take_resize`] — what the viewer in control asked of the
//!    host since the last pass.
//! 2. [`CarrierHost::take_input`] and [`CarrierHost::focused`] — its input, as
//!    the events and the focus of this pass's `egui::RawInput`.
//! 3. [`CarrierHost::before_pass`], then [`PixelPath::take_capture`].
//! 4. The pass.
//! 5. [`CarrierHost::after_pass`], [`CarrierHost::switch_codec`] when the Go
//!    control asked for one, and [`CarrierHost::draw_stream`].
//! 6. [`PixelPath::frame`] with the pass's pixels when [`PixelPath::wants`]
//!    them, else [`PixelPath::no_frame`].
//!
//! A host that makes pixels keeps a [`PixelPath`] beside its carrier: the
//! sinks of its own, the capture a client asked of the pass in work, and the
//! rule for whether a pass is put into pixels at all.

use crate::imzero2::codeclane::{CodecLane, LaneProbe, VideoCodec};
#[cfg(feature = "headless_raster")]
use crate::imzero2::framesink::FrameSink;
use crate::imzero2::inputmap::{self, InputTranslator};
use crate::imzero2::inputproto as pb;
use crate::imzero2::interpreter::ImZeroFffi;
use crate::imzero2::treemap;
// As treemap does: the accesskit egui was built against.
use crate::imzero2::wscarrier::{InputItem, WsCarrier};
use egui::accesskit;

/// Render cadence of a served host (ADR-0062 brought to ADR-0024's host).
/// Initial mode comes from `IMZERO2_RENDER_CADENCE` — the same variable the
/// Go-side decorator reads at startup — and can be switched at runtime per
/// the wire's `SetCadence` message.
///
/// Continuous: fixed tick at the configured fps (the original behavior).
/// Reactive: a pass runs when egui schedules a repaint (animations,
/// caret blink, Go-side `RequestRepaint` opcodes), when wire activity
/// arrives (input, resize, connect), or at a 1 s idle heartbeat —
/// whichever is soonest, floored by the fps cap. A runtime switch (the
/// viewer's toggle) reaches the Go decorator too, closing the loop that
/// would otherwise defeat it: the host echoes the active cadence in the
/// fetchVideoStreamInfo telemetry and the decorator reads it back (Go's
/// videooutput.State.HostReactive) to drop its per-frame immediate
/// repaint. The switch settles a frame or two later, once that telemetry
/// has round-tripped. While no viewer is connected the decorator falls
/// back to the launch-time `IMZERO2_RENDER_CADENCE`.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Cadence {
    Continuous,
    Reactive,
}

impl Cadence {
    /// The cadence `IMZERO2_RENDER_CADENCE` asked for, as
    /// [`crate::imzero2::apphost::init_common`] reports it.
    pub fn from_reactive(reactive: bool) -> Self {
        if reactive {
            Self::Reactive
        } else {
            Self::Continuous
        }
    }
}

/// Idle repaint cadence in reactive mode: the only path by which
/// Go-side data changes surface when egui itself is idle (mirrors the
/// desktop host's heartbeat).
pub const IDLE_HEARTBEAT: std::time::Duration = std::time::Duration::from_secs(1);

/// Round up to the next even number — H.264 4:2:0 (the Phase 2 encoder)
/// requires even frame dimensions; bake that in from the start so the
/// dumped frames and the future encoded stream agree.
pub fn even_up(v: u32) -> u32 {
    v + (v & 1)
}

/// The stream's size in physical pixels, and how many of them make a point.
#[derive(Clone, Copy, PartialEq, Debug)]
pub struct Geometry {
    pub width_px: u32,
    pub height_px: u32,
    pub pixels_per_point: f32,
}

impl Geometry {
    /// The geometry of a screen of `width` by `height` points at this scale.
    /// Initial geometry only: a connected viewer's reported viewport and
    /// pixel scale take over via [`CarrierHost::take_resize`].
    pub fn of_points(width: f32, height: f32, pixels_per_point: f32) -> Self {
        Self {
            width_px: even_up(((width * pixels_per_point).round() as u32).max(2)),
            height_px: even_up(((height * pixels_per_point).round() as u32).max(2)),
            pixels_per_point,
        }
    }

    /// The screen in points, as `egui::RawInput::screen_rect` takes it.
    pub fn screen_rect(&self) -> egui::Rect {
        egui::Rect::from_min_size(
            egui::Pos2::ZERO,
            egui::vec2(
                self.width_px as f32 / self.pixels_per_point,
                self.height_px as f32 / self.pixels_per_point,
            ),
        )
    }
}

/// ADR-0088: combine the host-encode probe with the viewer's reported decode
/// capabilities into the (codecId, flags) packing `fetchVideoCapabilities`
/// hands to Go. codecId 0=H.264, 1=VP9, 2=AV1, 3=AV1 4:4:4, 4=mesh
/// (ADR-0128); flags bit0=sw-encode, bit1=decode-supported, bit2=decode-smooth,
/// bit3=decode-hardware, bit4=hw-encode, bits5-7=hardware-lane fail reason,
/// bits8-10=software-lane fail reason (0=ok, see
/// `codeclane::LaneProbe::reason_code`).
///
/// The mesh lane (ADR-0128) is not a probed video codec — it has no encoder,
/// so it never appears in `host`. It is appended unconditionally (the lane is
/// compiled in every current build; the M3 appliance build compiles *only* it),
/// with no encode bits and decode-supported set iff the viewer reported a
/// usable WebGL2 context — its sole decode requirement.
fn build_video_caps(
    host: &[(VideoCodec, LaneProbe, LaneProbe)],
    decode: Option<&pb::DecodeCapabilities>,
) -> Vec<(u8, u32)> {
    let codec_id = |c: VideoCodec| match c {
        VideoCodec::H264 => 0u8,
        VideoCodec::Vp9 => 1,
        VideoCodec::Av1 => 2,
        VideoCodec::Av1Hi444 => 3,
        // ADR-0128: never probed (no encoder) and not yet in the Go video
        // dialog; selected via IMZERO2_HEADLESS_CODEC=mesh or setVideoPipeline.
        VideoCodec::Mesh => 4,
    };
    let mut out: Vec<(u8, u32)> = host
        .iter()
        .map(|&(c, sw, hw)| {
            let mut f = 0u32;
            if sw.is_ok() {
                f |= 1;
            }
            if hw.is_ok() {
                f |= 16;
            }
            // bits 5-7: hardware-lane fail reason; bits 8-10: software-lane.
            f |= ((hw.reason_code() as u32) & 0x7) << 5;
            f |= ((sw.reason_code() as u32) & 0x7) << 8;
            (codec_id(c), f)
        })
        .collect();
    let mut webgl2 = false;
    if let Some(dc) = decode {
        webgl2 = dc.webgl2;
        for cap in &dc.codecs {
            let id = if cap.codec.starts_with("avc") {
                0u8
            } else if cap.codec.starts_with("vp9") || cap.codec.starts_with("vp09") {
                1
            } else if cap.codec.starts_with("av01.1") {
                // AV1 High profile = 4:4:4 — must precede the generic av01 arm.
                3
            } else if cap.codec.starts_with("av1") || cap.codec.starts_with("av01") {
                2
            } else {
                continue;
            };
            if let Some(entry) = out.iter_mut().find(|(cid, _)| *cid == id) {
                if cap.supported {
                    entry.1 |= 2;
                }
                if cap.smooth {
                    entry.1 |= 4;
                }
                if cap.power_efficient {
                    entry.1 |= 8;
                }
            }
        }
    }
    // ADR-0128: append the mesh draw-stream lane (id 4). No encoder to probe,
    // so no encode bits; decode-supported (bit1) iff the viewer has WebGL2.
    // Unconditional here because the lane is always compiled today — M3's
    // appliance build gates the video lanes instead, leaving this the only one.
    out.push((4, if webgl2 { 2 } else { 0 }));
    out
}

/// The video codecs this host encodes, in software or hardware.
fn encodable(host: &[(VideoCodec, LaneProbe, LaneProbe)]) -> impl Iterator<Item = VideoCodec> + '_ {
    host.iter().filter(|(_, sw, hw)| sw.is_ok() || hw.is_ok()).map(|&(codec, _, _)| codec)
}

/// The codec for a viewer's lane request: meshes, the video codec it names if
/// this host encodes that one, or for no name the one sent last, else the
/// first this host encodes.
fn codec_for_request(
    req: &pb::SetLane,
    last: Option<VideoCodec>,
    host: &[(VideoCodec, LaneProbe, LaneProbe)],
) -> Option<VideoCodec> {
    if req.meshes {
        return Some(VideoCodec::Mesh);
    }
    if req.codec.is_empty() {
        return last.or_else(|| encodable(host).next());
    }
    let wanted = VideoCodec::parse(&req.codec)?;
    encodable(host).find(|&codec| codec == wanted)
}

/// Validate and clamp a viewer resize request into applicable physical
/// geometry. Returns None when the request is invalid or changes nothing.
fn clamp_resize(
    req: &pb::ViewportResize,
    max_texture_side: usize,
    cur: Geometry,
) -> Option<Geometry> {
    if !(req.logical_width.is_finite()
        && req.logical_height.is_finite()
        && req.pixel_scale.is_finite())
    {
        return None;
    }
    let ppp = req.pixel_scale.clamp(0.25, 4.0);
    let max_side = (max_texture_side as u32).min(8192);
    let w = even_up(((req.logical_width.max(1.0) * ppp).round() as u32).clamp(16, max_side));
    let h = even_up(((req.logical_height.max(1.0) * ppp).round() as u32).clamp(16, max_side));
    if w == cur.width_px && h == cur.height_px && (ppp - cur.pixels_per_point).abs() < 0.001 {
        return None;
    }
    Some(Geometry {
        width_px: w,
        height_px: h,
        pixels_per_point: ppp,
    })
}

/// Queue the SVG sidecar of a capture (ADR-0266 (proposed) §SD5) on the
/// export plugin, which writes it from this pass's shapes in `on_end_pass` —
/// the pass whose pixels the PNG is read back from. Returns the path it asked
/// for, which [`capture_svg_written`] checks after the pass. The backdrop is
/// the opaque black the raster is cleared to, so an uncovered region reads the
/// same in both files. Fonts are embedded only when the request asks: a
/// reader of the text does not need them, and they are most of the bytes.
#[cfg(feature = "headless_raster")]
fn queue_capture_svg(
    export: &crate::imzero2::svgexport::ExportStateHandle,
    dump_dir: Option<&std::path::Path>,
    name: &str,
    embed_fonts: bool,
) -> Option<std::path::PathBuf> {
    // No dump directory: the capture itself is refused below, with a warning.
    let dir = dump_dir?;
    let path = match crate::imzero2::framesink::capture_path(dir, name, "svg") {
        Ok(p) => p,
        Err(e) => {
            tracing::warn!(error=%e, name, "capture svg sidecar refused");
            return None;
        }
    };
    if let Err(e) = std::fs::create_dir_all(dir) {
        tracing::warn!(error=%e, dir=%dir.display(), "capture svg sidecar: no dump directory");
        return None;
    }
    if let Ok(mut st) = export.lock() {
        st.last_path = None;
        st.last_result = None;
    }
    crate::imzero2::svgexport::request_export(
        export,
        path.clone(),
        embed_fonts,
        crate::imzero2::svgexport::ExportScope::Viewport,
        Some(egui::Color32::BLACK),
    );
    Some(path)
}

/// Whether the export plugin wrote `path` during the pass just run. It is not
/// when the app queued its own `ExportSvg` in the same pass — the slot holds
/// one request and the later one wins — or when the export failed; either way
/// the capture is acknowledged without an SVG and the client decides.
#[cfg(feature = "headless_raster")]
fn capture_svg_written(
    export: &crate::imzero2::svgexport::ExportStateHandle,
    path: &std::path::Path,
) -> Option<String> {
    let st = export.lock().ok()?;
    match (&st.last_path, &st.last_result) {
        (Some(p), Some(Ok(_))) if p == path => Some(path.to_string_lossy().into_owned()),
        (Some(p), _) if p != path => {
            tracing::warn!(
                asked=%path.display(), written=%p.display(),
                "capture svg sidecar displaced by the app's own export this pass"
            );
            None
        }
        (_, Some(Err(e))) => {
            tracing::warn!(error=%e, path=%path.display(), "capture svg sidecar failed");
            None
        }
        _ => {
            tracing::warn!(path=%path.display(), "capture svg sidecar was not written");
            None
        }
    }
}

/// A carrier and what its host keeps between passes for it.
pub struct CarrierHost {
    carrier: WsCarrier,
    translator: InputTranslator,
    wire_input: Vec<InputItem>,
    /// SD5: which codecs this host can actually encode (a real probe-encode,
    /// not a listing — catches VAAPI ENOSYS). Fed to the Go control via
    /// fetchVideoCapabilities so unavailable codecs aren't offered. The lean
    /// build has no encoder at all — the probe is compiled out and the caps
    /// stay empty, so `build_video_caps` offers only the mesh lane (ADR-0128).
    encode_caps: Vec<(VideoCodec, LaneProbe, LaneProbe)>,
    fps: f32,
    /// Wire-bitrate EMA state (ADR-0088 telemetry), updated ~4×/s from the
    /// carrier's cumulative byte counter.
    bitrate_prev_bytes: u64,
    bitrate_prev_inst: std::time::Instant,
    bitrate_kbps: u64,
    /// ADR-0154 SD1: mirrors egui's own AccessKit flag so the toggle is only
    /// written when it actually changes.
    accesskit_on: bool,
    /// Draw-stream lane (ADR-0128 SD3): the callback sentinel warns once —
    /// content the mesh lane cannot carry; the M4 fallback policy will switch
    /// codecs instead.
    warned_mesh_callback: bool,
}

impl CarrierHost {
    /// Start the carrier on `listen` (ADR-0024 Phases 4–5) and probe what this
    /// host encodes. The carrier owns the per-connection encoder so the stream
    /// starts at an IDR for every viewer and nothing is encoded while nobody
    /// watches. `waker` is signalled whenever wire activity (input, resize,
    /// cadence change, connect) wants a pass soon; the host keeps a sender of
    /// its own so the channel never disconnects.
    pub fn start(
        listen: &str,
        geometry: Geometry,
        cadence: Cadence,
        fps: f32,
        lane: CodecLane,
        waker: std::sync::mpsc::Sender<()>,
    ) -> std::io::Result<Self> {
        #[cfg_attr(not(feature = "headless_raster"), allow(unused_mut))]
        let mut carrier = WsCarrier::start(
            listen,
            geometry.width_px,
            geometry.height_px,
            geometry.pixels_per_point,
            cadence as u32,
            fps,
            lane,
            waker,
        )?;
        // Only worth running when a viewer can connect: the probe is a handful
        // of ffmpeg trial-encodes and its result is consumed solely on the
        // connected-carrier path, so with no carrier it is pure startup cost
        // (L2).
        #[cfg(feature = "headless_raster")]
        let encode_caps = {
            let caps = crate::imzero2::codeclane::probe_host_encode();
            // A viewer can switch codecs at runtime; choose each codec's lane now,
            // off the render thread, so the switch does not probe on it.
            crate::imzero2::codeclane::warm_best_lanes();
            tracing::info!(
                encode = ?caps.iter().map(|(c, sw, hw)| format!("{}:sw={:?}hw={:?}", c.as_str(), sw, hw)).collect::<Vec<_>>(),
                "host video-encode probe"
            );
            carrier.announce_video_codecs(
                encodable(&caps).map(|codec| codec.as_str().to_owned()).collect(),
            );
            caps
        };
        #[cfg(not(feature = "headless_raster"))]
        let encode_caps: Vec<(VideoCodec, LaneProbe, LaneProbe)> = Vec::new();
        Ok(Self {
            carrier,
            translator: InputTranslator::default(),
            wire_input: Vec::new(),
            encode_caps,
            fps,
            bitrate_prev_bytes: 0,
            bitrate_prev_inst: std::time::Instant::now(),
            bitrate_kbps: 0,
            accesskit_on: false,
            warned_mesh_callback: false,
        })
    }

    /// Runtime cadence switch (wire `SetCadence` — the viewer's toggle): the
    /// cadence to run at from now on, when it is another than `current`.
    pub fn take_cadence(&mut self, current: Cadence) -> Option<Cadence> {
        let req = self.carrier.take_cadence()?;
        let new = if req == 1 {
            Cadence::Reactive
        } else {
            Cadence::Continuous
        };
        if new == current {
            return None;
        }
        self.carrier.set_hello_cadence(new as u32);
        tracing::info!(cadence = ?new, "render cadence switched at runtime");
        Some(new)
    }

    /// Lane switch (wire `SetLane` — a viewer that shows either). Reports
    /// whether the lane changed, so the host draws its next frame at once.
    pub fn take_lane(&mut self) -> bool {
        let Some(req) = self.carrier.take_lane_request() else {
            return false;
        };
        let last = self.carrier.last_video_codec();
        if let Some(codec) = codec_for_request(&req, last, &self.encode_caps) {
            self.carrier.set_video_codec(codec);
            true
        } else {
            tracing::warn!(
                codec = req.codec,
                "a viewer asked for video this host cannot encode"
            );
            false
        }
    }

    /// Viewport resize: the viewer's reported geometry, clamped — by
    /// `max_texture_side` to what the host's renderer and a WebGL2 viewer can
    /// hold — and committed to the carrier, which re-announces the hello and
    /// restarts the encoder (fresh SPS/PPS + IDR at the new size). The host
    /// rebuilds its target and egui's scale to it before the next pass. None
    /// when nothing was asked, or what was asked is invalid or changes nothing.
    pub fn take_resize(&mut self, max_texture_side: usize, current: Geometry) -> Option<Geometry> {
        let req = self.carrier.take_resize()?;
        let new = clamp_resize(&req, max_texture_side, current)?;
        self.carrier.apply_geometry(new.width_px, new.height_px, new.pixels_per_point);
        tracing::info!(
            width_px = new.width_px,
            height_px = new.height_px,
            pixels_per_point = new.pixels_per_point,
            "viewport resize applied"
        );
        Some(new)
    }

    /// Remote input (ADR-0024 SD8): drain the input owner's items from the
    /// carrier and translate them at the host edge, appended to `out`; the
    /// interpreter sees ordinary egui events.
    pub fn take_input(&mut self, out: &mut Vec<egui::Event>) {
        self.wire_input.clear();
        // An owner change — admission, takeover, disconnect,
        // auto-promotion — cancels the previous owner's held keys,
        // buttons and modifiers *before* anything the new owner sent is
        // translated (ADR-0242 SD2). A press that crossed the wire under
        // the old owner must not complete as a click under the new one,
        // and the carrier reports this rather than the browser, so a
        // device that vanished without an unload message is covered.
        if self.carrier.drain_input(&mut self.wire_input) {
            // The focus interval ends with its owner: a `Focus(false)`
            // latched by the departed connection would otherwise leave a
            // new owner that never reports focus — an agent driver, or the
            // old viewer page ADR-0242's Migration allows — permanently
            // unfocused, with keyboard input silently dead.
            self.translator.reset_focus();
            self.translator.cancel(out);
        }
        for item in self.wire_input.drain(..) {
            match item {
                InputItem::Event(ev) => self.translator.translate(ev, out),
                // Clipboard paste from the active session (ADR-0082 SD6):
                // the viewer read its clipboard on a paste gesture and sent
                // the text; inject it as the egui paste event the
                // interpreter expects. It is consumed at its arrival
                // position, so a focus loss that preceded it drops it here
                // instead of the text landing on a surface the viewer has
                // already left.
                InputItem::Paste(text) => {
                    if self.translator.focused() {
                        out.push(egui::Event::Paste(text));
                    } else {
                        tracing::debug!("dropping paste — the remote input surface is not focused");
                    }
                }
            }
        }
    }

    /// ADR-0242 SD2: focus is an ordered input event, so the translator
    /// holds it. It defaults to focused, which is what a host with no
    /// carrier (local, screenshot, test driver) keeps reporting.
    pub fn focused(&self) -> bool {
        self.translator.focused()
    }

    /// The modifier keys the input owner holds, as of the events
    /// [`Self::take_input`] has translated.
    pub fn modifiers(&self) -> egui::Modifiers {
        self.translator.modifiers
    }

    /// What has to be settled before the interpreter dispatches this pass.
    pub fn before_pass<R: std::io::BufRead, W: std::io::Write>(
        &mut self,
        ctx: &egui::Context,
        fffi: &mut ImZeroFffi<'_, R, W>,
        geometry: Geometry,
        cadence: Cadence,
    ) {
        // ADR-0154 SD1: AccessKit generation is a runtime toggle and the tree
        // is built *during* a pass, so the decision has to be made before
        // the pass runs. Off by default and switched on only while someone is
        // asking, so a host nobody drives never pays for it — which is the
        // whole reason this is request/response and not a subscription.
        let tree_wanted = self.carrier.tree_wanted();
        if tree_wanted != self.accesskit_on {
            if tree_wanted {
                ctx.enable_accesskit();
            } else {
                ctx.disable_accesskit();
            }
            self.accesskit_on = tree_wanted;
            tracing::debug!(enabled = tree_wanted, "accesskit generation toggled");
        }
        // ADR-0088: publish current video-pipeline capabilities for the Go
        // control to fetch while it builds this frame (must precede dispatch).
        // Publish capabilities + stream geometry only while a viewer is
        // connected, so the Go control self-hides when there is no sink.
        if self.carrier.connected() {
            fffi.set_video_capabilities(&build_video_caps(
                &self.encode_caps,
                self.carrier.decode_caps().as_ref(),
            ));
            let (bytes_sent, frames_sent, frames_decoded, frames_dropped) = self.carrier.stats();
            let now = std::time::Instant::now();
            let dt = now.duration_since(self.bitrate_prev_inst).as_secs_f64();
            if dt >= 0.25 {
                let inst = (bytes_sent.saturating_sub(self.bitrate_prev_bytes) as f64 * 8.0
                    / dt
                    / 1000.0) as u64;
                self.bitrate_kbps = (self.bitrate_kbps * 3 + inst) / 4; // EMA, ~250 ms window
                self.bitrate_prev_bytes = bytes_sent;
                self.bitrate_prev_inst = now;
            }
            fffi.set_video_stream_info(&[
                geometry.width_px as u64,
                geometry.height_px as u64,
                self.fps as u64,
                cadence as u64,
                self.bitrate_kbps,
                frames_sent,
                frames_dropped,
                frames_sent.saturating_sub(frames_decoded),
                // The lane served, not the one requested: a degraded
                // host reports mesh here (videooutput's label).
                self.carrier.video_codec().as_u8() as u64,
            ]);
        } else {
            fffi.set_video_capabilities(&[]);
            fffi.set_video_stream_info(&[]);
        }
    }

    /// What egui resolved in the pass that a remote client cannot see in the
    /// pixels: [`Self::copied`] for each text the pass copied,
    /// [`Self::cursor`] and [`Self::tree`].
    pub fn after_pass(&mut self, platform: &egui::PlatformOutput, pass: u64) {
        for cmd in &platform.commands {
            if let egui::OutputCommand::CopyText(text) = cmd {
                self.copied(text);
            }
        }
        self.cursor(platform.cursor_icon);
        if let Some(update) = &platform.accesskit_update {
            self.tree(update, pass);
        }
    }

    /// Clipboard copy from the host toward the active session (ADR-0082
    /// SD6): the interpreter's `CopyTextToClipboard` opcode pushes an egui
    /// `OutputCommand::CopyText`. Only the active session syncs (enforced in
    /// the carrier).
    pub fn copied(&mut self, text: &str) {
        if !text.is_empty() {
            self.carrier.send_clipboard_to_active(text.to_owned());
        }
    }

    /// Mouse cursor shape (ADR-0024 Update 2026-07-28). egui resolves one
    /// `CursorIcon` per pass and never draws a pointer into its output —
    /// under the desktop host `egui-winit` applies it to the window; here
    /// the browser's own pointer is the only cursor there is, so the shape
    /// has to cross the wire for the viewer to set `canvas.style.cursor`.
    /// Sent unconditionally: the carrier holds the change-detection, since
    /// the memo has to survive a role handoff.
    pub fn cursor(&self, icon: egui::CursorIcon) {
        self.carrier.send_cursor_to_active(inputmap::cursor_shape_code(icon));
    }

    /// ADR-0154 SD1: the accessibility tree is the other thing egui resolves
    /// per pass that a remote client cannot see in the pixels. Present in a
    /// pass's output only while generation is on, i.e. only when someone
    /// asked.
    pub fn tree(&self, update: &accesskit::TreeUpdate, pass: u64) {
        self.carrier.send_tree_to_active(treemap::snapshot(update, pass));
    }

    /// ADR-0088: apply a runtime codec switch the Go control requested
    /// (`ImZeroFffi::take_video_pipeline_request`, drained after dispatch);
    /// the carrier re-points the encoder. The host draws its next frame at
    /// once.
    pub fn switch_codec(&mut self, code: u8) {
        self.carrier.set_video_codec(VideoCodec::from_u8(code));
    }

    /// Draw-stream lane (ADR-0128): mirror the pass's texture deltas — every
    /// pass, cheap when empty, since a later runtime switch to the mesh lane
    /// must find the complete store for joiner bootstrap. While the lane is
    /// active and someone watches, `tessellated` is asked for the pass's
    /// primitives, which are serialized and broadcast in place of pixels.
    /// `pixels_per_point` is the pass's own (`egui::FullOutput`'s), which
    /// carries egui's zoom beside the geometry's scale.
    pub fn draw_stream<P: AsRef<[egui::ClippedPrimitive]>>(
        &mut self,
        delta: &egui::TexturesDelta,
        geometry: Geometry,
        pixels_per_point: f32,
        tessellated: impl FnOnce() -> P,
    ) {
        self.carrier.ingest_textures(delta);
        if self.carrier.is_mesh() {
            if self.carrier.connected() {
                let clipped = tessellated();
                let frame = crate::imzero2::meshlane::serialize(clipped.as_ref(), pixels_per_point);
                if frame.callbacks > 0 && !self.warned_mesh_callback {
                    self.warned_mesh_callback = true;
                    tracing::warn!(
                        callbacks = frame.callbacks,
                        "paint callbacks under the mesh lane are dropped (ADR-0128 SD3) — use a video codec for this content"
                    );
                }
                self.carrier.on_meshes(
                    pixels_per_point,
                    geometry.width_px as f32,
                    geometry.height_px as f32,
                    &frame,
                );
            } else {
                // `mesh_reap` covers the no-viewer transition.
                self.carrier.mesh_reap();
            }
        }
        self.carrier.finish_texture_frame();
    }

    /// True while a connected viewer is served pixels. The mesh lane consumes
    /// [`Self::draw_stream`] only. A host asks [`PixelPath::wants`], which
    /// knows who else takes a pass's pixels.
    pub fn wants_pixels(&self) -> bool {
        self.carrier.connected() && self.carrier.wants_pixels()
    }

    /// True while at least one viewer is connected.
    pub fn connected(&self) -> bool {
        self.carrier.connected()
    }

    /// Idle video joins temporarily need the configured cadence, not a
    /// heartbeat: a reactive host keeps its frames coming while this holds.
    pub fn needs_join_progress(&self) -> bool {
        self.carrier.needs_join_progress()
    }

    /// One pass's pixels, tightly-packed BGRA of this geometry, for the
    /// viewers. A host hands them to [`PixelPath::frame`].
    pub fn frame(&mut self, bgra: &[u8], width_px: u32, height_px: u32, frame_idx: u64) {
        self.carrier.on_frame(bgra, width_px, height_px, frame_idx);
    }

    /// A pass nobody consumes pixels of. The empty frame lets the carrier reap
    /// a just-disconnected session's encoder promptly (a race to connected
    /// here only feeds a zero-length frame, which the encoder ignores). A
    /// host that makes pixels says so with [`PixelPath::no_frame`].
    pub fn no_frame(&mut self, width_px: u32, height_px: u32, frame_idx: u64) {
        self.carrier.on_frame(&[], width_px, height_px, frame_idx);
    }

    /// ADR-0154 SD4: write the capture a client asked for — `bgra` is the
    /// pass's frame — into `dump_dir` under the request's name, and tell the
    /// client where it is. `svg_path` gives the sidecar's path, or nothing.
    ///
    /// No ack on failure: the client is waiting for one, and a silent timeout
    /// there is a better signal than a "done" naming a file that is not on
    /// disk.
    // One capture, whole: what to write, where, and the frame it is.
    #[allow(clippy::too_many_arguments)]
    #[cfg(feature = "headless_raster")]
    fn capture(
        &self,
        name: &str,
        dump_dir: Option<&std::path::Path>,
        bgra: &[u8],
        width_px: u32,
        height_px: u32,
        frame_idx: u64,
        svg_path: impl FnOnce() -> String,
    ) {
        let Some(dir) = dump_dir else {
            tracing::warn!(
                name,
                "capture requested but IMZERO2_HEADLESS_DUMP_DIR is unset — ignoring"
            );
            return;
        };
        match crate::imzero2::framesink::capture_named(dir, name, bgra, width_px, height_px) {
            Ok(path) => {
                let svg_path = svg_path();
                tracing::info!(path=%path.display(), svg_path, frame_idx, "capture written");
                self.carrier.send_capture_done(pb::CaptureDone {
                    path: path.to_string_lossy().into_owned(),
                    width: width_px,
                    height: height_px,
                    frame_index: frame_idx,
                    svg_path,
                });
            }
            Err(e) => {
                tracing::warn!(error=%e, name, "capture request failed");
            }
        }
    }
}

/// The pixel path of a host (ADR-0024): who takes a pass's pixels beside the
/// viewers of its carrier, and the capture a client asked of the pass in work.
/// It decides whether a pass is put into pixels at all — rasterized by the CPU
/// host, read back from the graphics card by a host that draws there.
#[cfg(feature = "headless_raster")]
pub struct PixelPath {
    sinks: Vec<Box<dyn FrameSink + Send>>,
    /// Where a capture is written (`IMZERO2_HEADLESS_DUMP_DIR`).
    dump_dir: Option<std::path::PathBuf>,
    export: crate::imzero2::svgexport::ExportStateHandle,
    /// The capture asked of the pass in work, and the SVG sidecar queued for
    /// it.
    capture: Option<(pb::CaptureRequest, Option<std::path::PathBuf>)>,
}

#[cfg(feature = "headless_raster")]
impl PixelPath {
    /// `sinks` get the frames they want, `dump_dir` the captures, and
    /// `export` is the interpreter's export state, which writes a capture's
    /// SVG sidecar.
    pub fn new(
        sinks: Vec<Box<dyn FrameSink + Send>>,
        dump_dir: Option<std::path::PathBuf>,
        export: crate::imzero2::svgexport::ExportStateHandle,
    ) -> Self {
        Self {
            sinks,
            dump_dir,
            export,
            capture: None,
        }
    }

    /// ADR-0154 SD4: takes the capture a client asked for. Before the pass, so
    /// that its SVG sidecar (ADR-0266 (proposed) §SD5) is queued for the
    /// export plugin to write from the same pass the PNG is of. A request
    /// replaces one whose pass has not come to pixels yet.
    pub fn take_capture(&mut self, carrier: Option<&CarrierHost>) {
        let Some(req) = carrier.and_then(|c| c.carrier.take_capture_request()) else {
            return;
        };
        let svg = if req.svg {
            queue_capture_svg(
                &self.export,
                self.dump_dir.as_deref(),
                &req.name,
                req.svg_fonts,
            )
        } else {
            None
        };
        self.capture = Some((req, svg));
    }

    /// Whether anybody takes the pixels of the pass `frame_idx`: a sink, the
    /// capture asked of it, or a viewer of `carrier` on a video lane. A
    /// capture forces the pixel path even when nothing else consumes pixels —
    /// an idle host with no viewer is exactly the case a scripted capture runs
    /// in. A pass nobody takes is not put into pixels.
    pub fn wants(&self, carrier: Option<&CarrierHost>, frame_idx: u64) -> bool {
        self.capture.is_some()
            || self.sinks.iter().any(|sink| sink.wants(frame_idx))
            || carrier.is_some_and(CarrierHost::wants_pixels)
    }

    /// One pass's pixels, tightly-packed BGRA, for all who take them: the
    /// sinks, the capture asked of this pass, and the viewers of `carrier`.
    pub fn frame(
        &mut self,
        carrier: Option<&mut CarrierHost>,
        bgra: &[u8],
        width_px: u32,
        height_px: u32,
        frame_idx: u64,
    ) {
        for sink in &mut self.sinks {
            sink.on_frame(bgra, width_px, height_px, frame_idx);
        }
        let capture = self.capture.take();
        let Some(carrier) = carrier else { return };
        if let Some((req, svg)) = capture {
            carrier.capture(
                &req.name,
                self.dump_dir.as_deref(),
                bgra,
                width_px,
                height_px,
                frame_idx,
                || {
                    svg.as_deref()
                        .and_then(|path| capture_svg_written(&self.export, path))
                        .unwrap_or_default()
                },
            );
        }
        carrier.frame(bgra, width_px, height_px, frame_idx);
    }

    /// A pass that has no pixels: nobody wanted them, or the host could not
    /// get them. A capture asked of it is lost, without an acknowledgement.
    pub fn no_frame(
        &mut self,
        carrier: Option<&mut CarrierHost>,
        width_px: u32,
        height_px: u32,
        frame_idx: u64,
    ) {
        if let Some((req, _)) = self.capture.take() {
            tracing::warn!(
                name = req.name,
                frame_idx,
                "capture request dropped: its pass has no pixels"
            );
        }
        if let Some(carrier) = carrier {
            carrier.no_frame(width_px, height_px, frame_idx);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::imzero2::inputproto::DecodeCapabilities;

    #[test]
    fn a_request_for_video_gets_the_last_codec_or_one_that_encodes() {
        let host = [
            (VideoCodec::H264, LaneProbe::NotBuilt, LaneProbe::NoDevice),
            (VideoCodec::Vp9, LaneProbe::Ok, LaneProbe::NoDevice),
        ];
        let any = pb::SetLane::default();
        assert_eq!(
            codec_for_request(&any, Some(VideoCodec::Av1), &host),
            Some(VideoCodec::Av1)
        );
        assert_eq!(codec_for_request(&any, None, &host), Some(VideoCodec::Vp9));
        assert_eq!(codec_for_request(&any, None, &host[..1]), None);
        assert_eq!(codec_for_request(&any, None, &[]), None);
    }

    #[test]
    fn a_request_for_a_codec_gets_that_one_or_nothing() {
        let host = [
            (VideoCodec::H264, LaneProbe::NotBuilt, LaneProbe::NoDevice),
            (VideoCodec::Vp9, LaneProbe::Ok, LaneProbe::NoDevice),
            (VideoCodec::Av1Hi444, LaneProbe::NotBuilt, LaneProbe::Ok),
        ];
        let ask = |meshes, codec: &str| {
            let req = pb::SetLane {
                meshes,
                codec: codec.to_owned(),
            };
            codec_for_request(&req, Some(VideoCodec::Vp9), &host)
        };
        for codec in encodable(&host) {
            assert_eq!(ask(false, codec.as_str()), Some(codec));
        }
        assert_eq!(encodable(&host).count(), 2);
        assert_eq!(ask(false, "h264"), None, "not encoded here");
        assert_eq!(ask(false, "mesh"), None, "no video codec");
        assert_eq!(ask(false, "vp10"), None, "unknown");
        assert_eq!(ask(true, "vp9"), Some(VideoCodec::Mesh));
    }

    // ADR-0128: build_video_caps appends the mesh lane (id 4) even though it
    // never appears in the host-encode probe. It carries no encode bits
    // (bit0 sw / bit4 hw stay clear) and its decode-supported bit (bit1)
    // tracks the viewer's WebGL2 signal — mesh's sole decode requirement.
    #[test]
    fn build_video_caps_appends_mesh_gated_on_webgl2() {
        const ENCODE_BITS: u32 = 0b1_0001; // bit0 sw-encode | bit4 hw-encode
        const DECODE_SUPPORTED: u32 = 0b10; // bit1
        let host = [(VideoCodec::H264, LaneProbe::Ok, LaneProbe::Ok)];

        // No decode caps yet: mesh is still offered structurally, but with
        // nothing set — no encoder is ever advertised, decode not yet known.
        let mesh = |caps: &[(u8, u32)]| caps.iter().find(|(id, _)| *id == 4).map(|&(_, f)| f);
        let f = mesh(&build_video_caps(&host, None)).expect("mesh id 4 present");
        assert_eq!(f & (ENCODE_BITS | DECODE_SUPPORTED), 0);

        // WebGL2 present → decode-supported; still never an encoder.
        let dc = DecodeCapabilities {
            webgl2: true,
            ..Default::default()
        };
        let f = mesh(&build_video_caps(&host, Some(&dc))).unwrap();
        assert_eq!(
            f & DECODE_SUPPORTED,
            DECODE_SUPPORTED,
            "WebGL2 → mesh decodable"
        );
        assert_eq!(f & ENCODE_BITS, 0, "mesh never advertises an encoder");

        // WebGL2 absent → not decodable (viewer would black-screen on switch).
        let dc = DecodeCapabilities {
            webgl2: false,
            ..Default::default()
        };
        let f = mesh(&build_video_caps(&host, Some(&dc))).unwrap();
        assert_eq!(f & DECODE_SUPPORTED, 0, "no WebGL2 → mesh not decodable");
    }

    #[test]
    fn a_screen_in_points_becomes_even_pixels() {
        let g = Geometry::of_points(1400.0, 900.0, 1.0);
        assert_eq!((g.width_px, g.height_px), (1400, 900));
        let g = Geometry::of_points(1401.0, 0.4, 1.0);
        assert_eq!((g.width_px, g.height_px), (1402, 2));
        let g = Geometry::of_points(700.5, 450.0, 2.0);
        assert_eq!((g.width_px, g.height_px), (1402, 900));
        assert_eq!(g.screen_rect().size(), egui::vec2(701.0, 450.0));
    }

    #[test]
    fn a_resize_is_clamped_and_one_that_changes_nothing_is_none() {
        let cur = Geometry {
            width_px: 1400,
            height_px: 900,
            pixels_per_point: 1.0,
        };
        let ask = |w: f32, h: f32, scale: f32| pb::ViewportResize {
            logical_width: w,
            logical_height: h,
            pixel_scale: scale,
        };
        assert_eq!(clamp_resize(&ask(1400.0, 900.0, 1.0), 8192, cur), None);
        assert_eq!(clamp_resize(&ask(f32::NAN, 900.0, 1.0), 8192, cur), None);
        assert_eq!(
            clamp_resize(&ask(1400.0, 900.0, f32::INFINITY), 8192, cur),
            None
        );
        let g = clamp_resize(&ask(801.0, 600.0, 2.0), 8192, cur).unwrap();
        assert_eq!(
            (g.width_px, g.height_px, g.pixels_per_point),
            (1602, 1200, 2.0)
        );
        // too small, too large, and a scale out of range
        let g = clamp_resize(&ask(1.0, 100_000.0, 9.0), 4096, cur).unwrap();
        assert_eq!(
            (g.width_px, g.height_px, g.pixels_per_point),
            (16, 4096, 4.0)
        );
    }

    /// Takes every `every`-th frame, and says which ones it got.
    #[cfg(feature = "headless_raster")]
    struct Every(u64, std::sync::Arc<std::sync::Mutex<Vec<u64>>>);

    #[cfg(feature = "headless_raster")]
    impl FrameSink for Every {
        fn wants(&self, frame_idx: u64) -> bool {
            frame_idx.is_multiple_of(self.0)
        }
        fn on_frame(&mut self, _bgra: &[u8], _width: u32, _height: u32, frame_idx: u64) {
            if let Ok(mut got) = self.1.lock() {
                got.push(frame_idx);
            }
        }
    }

    #[cfg(feature = "headless_raster")]
    fn pixel_path(sinks: Vec<Box<dyn FrameSink + Send>>) -> PixelPath {
        PixelPath::new(sinks, None, Default::default())
    }

    #[cfg(feature = "headless_raster")]
    #[test]
    fn a_pass_is_put_into_pixels_only_for_a_sink_that_wants_it() {
        let got = std::sync::Arc::new(std::sync::Mutex::new(Vec::new()));
        assert!(!pixel_path(Vec::new()).wants(None, 0));
        let mut path = pixel_path(vec![Box::new(Every(3, got.clone()))]);
        let wanted: Vec<u64> = (0..7).filter(|&i| path.wants(None, i)).collect();
        assert_eq!(wanted, [0, 3, 6]);
        for i in wanted {
            path.frame(None, &[0; 16], 2, 2, i);
        }
        path.no_frame(None, 2, 2, 7);
        assert_eq!(*got.lock().unwrap(), [0, 3, 6]);
        // a sink of every frame makes every pass wanted, beside one that is not
        let sinks: Vec<Box<dyn FrameSink + Send>> = vec![
            Box::new(Every(3, got.clone())),
            Box::new(crate::imzero2::framesink::NullSink),
        ];
        let path = pixel_path(sinks);
        assert!((0..7).all(|i| path.wants(None, i)));
    }

    #[cfg(feature = "headless_raster")]
    #[test]
    fn a_capture_forces_the_pixel_path_until_its_pass_has_ended() {
        let mut path = pixel_path(Vec::new());
        let asked = pb::CaptureRequest {
            name: "a".into(),
            ..Default::default()
        };
        path.capture = Some((asked.clone(), None));
        assert!(path.wants(None, 1));
        path.frame(None, &[0; 16], 2, 2, 1);
        assert!(!path.wants(None, 2));
        path.capture = Some((asked, None));
        path.no_frame(None, 2, 2, 2);
        assert!(!path.wants(None, 3));
    }
}
