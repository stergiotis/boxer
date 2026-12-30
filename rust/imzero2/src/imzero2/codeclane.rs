//! Codec lane — the per-codec configuration (ADR-0088 SD4) that turns the
//! generic encoder pipeline into a concrete codec. A lane bundles the
//! ffmpeg encoder argv and an optional bitstream filter; every lane muxes
//! through NUT, which [`crate::imzero2::nutreader`] demuxes to recover each
//! frame's native bitstream and key-frame flag. Adding a codec is therefore
//! just declarative config here — no per-codec depacketizer or keyframe
//! parser.
//!
//! Backend (hardware/software) selection is [`CodecLane::best`]: per codec it
//! prefers the hardware (VAAPI) lane when [`probe_lane`] confirms it actually
//! encodes on this host, else the software lane when that probes clean, else
//! the encoderless mesh lane (ADR-0088 SD5, ADR-0128). The
//! same rule drives both the startup default and the runtime `setVideoPipeline`
//! switch, so the encode backend reported to the Go control always matches what
//! is used. H.264 also has an explicit-args escape hatch ([`CodecLane::h264`] —
//! the `IMZERO2_HEADLESS_ENCODER_ARGS` override) for forcing software or pinning
//! specific encoder args.

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum VideoCodec {
    H264,
    Vp9,
    Av1,
    /// AV1 High profile, 4:4:4 chroma — full-chroma desktop/text fidelity for
    /// chart linework. Encoder is `av1_vaapi` (4:4:4 surface) when the GPU
    /// supports it, else `libaom-av1` (`libsvtav1` is 4:2:0-only). Browser
    /// decode is software (dav1d) on most GPUs; the capability handshake hides
    /// it from viewers that cannot decode it.
    Av1Hi444,
    /// The draw-stream lane (ADR-0128): tessellated meshes + texture deltas
    /// instead of encoded video. Not an encoder codec — no ffmpeg, no probe;
    /// the carrier broadcasts mesh frames and the viewer paints via WebGL2.
    /// Selected like any codec (`IMZERO2_HEADLESS_CODEC=mesh`, runtime
    /// `setVideoPipeline`), announced to the viewer as the hello codec string
    /// `"mesh"`.
    Mesh,
}

impl VideoCodec {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::H264 => "h264",
            Self::Vp9 => "vp9",
            Self::Av1 => "av1",
            Self::Av1Hi444 => "av1-444",
            Self::Mesh => "mesh",
        }
    }

    /// Parse a codec selector (e.g. `IMZERO2_HEADLESS_CODEC`), tolerant of
    /// common spellings.
    pub fn parse(s: &str) -> Option<Self> {
        match s.trim().to_ascii_lowercase().as_str() {
            "h264" | "avc" | "avc1" | "h.264" => Some(Self::H264),
            "vp9" | "vp09" => Some(Self::Vp9),
            "av1" | "av01" | "aom" => Some(Self::Av1),
            "av1-444" | "av1_444" | "av1444" | "av1-hi444" => Some(Self::Av1Hi444),
            "mesh" | "draw-stream" | "drawstream" => Some(Self::Mesh),
            _ => None,
        }
    }

    /// The Go-side codec id, the inverse of [`Self::from_u8`]; the ninth
    /// `fetchVideoStreamInfo` value carries it so the control names the lane
    /// actually served.
    pub fn as_u8(self) -> u8 {
        match self {
            Self::H264 => 0,
            Self::Vp9 => 1,
            Self::Av1 => 2,
            Self::Av1Hi444 => 3,
            Self::Mesh => 4,
        }
    }

    /// Map the Go-side codec id (ADR-0088 `setVideoPipeline`): 1=VP9, 2=AV1,
    /// 3=AV1 4:4:4, 4=mesh (ADR-0128), anything else = H.264.
    pub fn from_u8(v: u8) -> Self {
        match v {
            1 => Self::Vp9,
            2 => Self::Av1,
            3 => Self::Av1Hi444,
            4 => Self::Mesh,
            _ => Self::H264,
        }
    }
}

/// H.264 bitstream filter: repeat SPS/PPS on every key frame so a
/// (re)joining viewer can configure its decoder from the stream alone. NUT
/// supplies frame boundaries, so no AUD insertion is needed (ADR-0088 SD4 —
/// this replaces the retired `aud=insert` of the original Annex-B path).
const H264_BSF: &str = "dump_extra=freq=keyframe";

/// Periodic IDR interval in **frames** (ffmpeg `-g`), ADR-0086 SD5/SD10. Used
/// while a passive viewer is present: the single shared encoder must emit
/// periodic key frames so a late-joining passive viewer can begin at the next
/// *scheduled* IDR without forcing one (which would pulse viewers already
/// watching). `-bf 0` is kept, so the active latency target is unchanged; the
/// price is a tunable colour-pulse refresh, paid **only while serving a passive
/// viewer** (the conditional GOP — see [`CodecLane::with_gop`] and the carrier).
///
/// The unit is *encoded* frames, not wall-clock: blake3 dedup + reactive
/// cadence (ADR-0062) mean the encoder only sees changed frames, so on a
/// mostly-static dashboard a key frame (and a joiner's start) can lag in real
/// time — acceptable for the demo (a static screen has nothing to watch).
///
/// `IMZERO2_HEADLESS_ENCODER_ARGS` is a full encoder-arg override, but the GOP
/// is the one knob it does not keep: [`CodecLane::with_gop`] sets it for the
/// viewer mix, and while a passive viewer is present supplies one even if the
/// override named none (ADR-0242 SD3 — a viewer cannot join a stream with no
/// scheduled key frame). Changing this constant needs a rebuild.
const PERIODIC_IDR_GOP: &str = "120";

/// Effectively-infinite GOP (a single IDR at stream start) — ADR-0024 SD3's
/// pulse-free active stream. Used while **only the active viewer** is connected
/// (no passive viewer needs periodic key frames), so the common single-viewer
/// case never sees the colour pulse. The carrier raises the GOP to this when
/// alone and drops it to [`PERIODIC_IDR_GOP`] when a passive joins (ADR-0086
/// SD10 Update — a single-encoder, lighter form of the SD7 two-encoder split).
const INFINITE_GOP: &str = "100000";

#[derive(Clone, Debug)]
pub struct CodecLane {
    pub codec: VideoCodec,
    /// ffmpeg arguments between the rawvideo input and the muxer output
    /// (selects the encoder and its rate control; excludes the `-f` muxer).
    pub encoder_args: Vec<String>,
    /// Optional `-bsf:v` bitstream filter applied after the encoder.
    pub bsf: Option<&'static str>,
}

impl CodecLane {
    /// H.264 with explicit ffmpeg args — the `IMZERO2_HEADLESS_ENCODER_ARGS`
    /// escape hatch, used verbatim in place of [`CodecLane::best`]'s auto
    /// HW/SW pick. Muxed through NUT like every other codec (ADR-0088 Phase 2).
    pub fn h264(encoder_args: Vec<String>) -> Self {
        Self {
            codec: VideoCodec::H264,
            encoder_args,
            bsf: Some(H264_BSF),
        }
    }

    /// The `WebCodecs` `VideoDecoder.configure` codec string the viewer needs
    /// (ADR-0088 SD6), at the stream's physical `width`×`height`. Empty for
    /// H.264 — the viewer derives `avc1.*` from the in-band SPS, which carries
    /// the exact profile/level. VP9/AV1 expose no in-band descriptor the viewer
    /// parses, so the host names them here, with the **level computed from the
    /// resolution**: `WebCodecs` validates the codec-string level against the
    /// coded dimensions at `configure`, so a level below what the resolution
    /// needs makes decode fail — the bug a fixed ~4.x level had once a viewer
    /// resized past ~2K (M2). The level is frame-rate-agnostic (rate is not part
    /// of `VideoDecoderConfig`). The `vp9_level` / `av1_level` tables are
    /// mirrored in the browser viewer's capability probe (`viewer/index.html`)
    /// and the Go `videopipeline` model — keep the three in sync.
    pub fn webcodecs_codec_string(&self, width: u32, height: u32) -> String {
        match self.codec {
            // Not a WebCodecs string: the literal `"mesh"` switches the viewer
            // page onto its WebGL2 painter (ADR-0128 SD3).
            VideoCodec::Mesh => "mesh".to_owned(),
            VideoCodec::H264 => String::new(),
            VideoCodec::Vp9 => format!("vp09.00.{}.08", vp9_level(width, height)),
            VideoCodec::Av1 => format!("av01.0.{}M.08", av1_level(width, height)),
            // Profile 1 (High), 8-bit, mono=0, chroma `000` = 4:4:4, then the
            // full color description `.cp.tc.mc.F` = BT.709/sRGB/BT.709/full. The
            // color fields are REQUIRED: browsers (verified Firefox 151) report
            // the truncated `av01.1…000` form as unsupported via
            // isConfigSupported, so without them the codec is listed but
            // unselectable. Mirrored in the Go model and the viewer probe.
            VideoCodec::Av1Hi444 => {
                format!("av01.1.{}M.08.0.000.01.13.01.1", av1_level(width, height))
            }
        }
    }

    /// A clone of this lane with its GOP (`-g`) chosen for the current viewer
    /// mix (ADR-0086 SD10 Update — the conditional GOP). `periodic` (a passive
    /// viewer is present, so the shared stream needs periodic key frames for it
    /// to join) selects [`PERIODIC_IDR_GOP`]; otherwise [`INFINITE_GOP`] keeps
    /// the lone active stream pulse-free (ADR-0024 SD3). The carrier applies
    /// this at each encoder (re)spawn.
    ///
    /// When the args carry no GOP at all — a raw `ENCODER_ARGS` override — the
    /// two directions are deliberately asymmetric (ADR-0242 SD3):
    ///
    /// - `periodic` **appends** one. A passive viewer joins at a scheduled key
    ///   frame, so "whatever GOP this ffmpeg defaults to" is not something the
    ///   host can promise bounded joining against; a finite GOP is the narrow
    ///   thing the override does not get to opt out of.
    /// - non-`periodic` leaves the argv alone. Nobody is waiting to join, and
    ///   injecting an effectively-infinite GOP into an override that never
    ///   asked about GOPs would silently change what it encodes.
    ///
    /// Nothing else in the argv is interpreted; see [`set_gop`] for what
    /// counts as the GOP knob.
    pub fn with_gop(&self, periodic: bool) -> Self {
        let gop = if periodic {
            PERIODIC_IDR_GOP
        } else {
            INFINITE_GOP
        };
        let mut lane = self.clone();
        lane.encoder_args = set_gop(&lane.encoder_args, gop, periodic);
        lane
    }

    /// Default software lane for a codec, muxed through NUT (ADR-0088 SD4).
    /// Every lane answers each picture at once: `-bf 0`, `-lag-in-frames 0` and
    /// `pred-struct=1` turn the look-ahead off, which would hold pictures back
    /// until later ones arrive, and a screen at rest sends none. The baked `-g`
    /// is a periodic-IDR default that the carrier overrides per viewer mix via
    /// [`CodecLane::with_gop`] (ADR-0086 SD10) — periodic while a passive viewer
    /// is present, otherwise effectively-infinite and pulse-free.
    pub fn software(codec: VideoCodec) -> Self {
        // `-pix_fmt yuv420p` is load-bearing: the render readback is BGRA, and
        // left to choose, ffmpeg converts it to a 4:4:4(+alpha) format the
        // software encoders reject (libvpx-vp9 picks gbrap and fails to open).
        // Forcing 4:2:0 also matches the chroma the browser path assumes.
        let args: &[&str] = match codec {
            // Defensive: mesh has no software encoder lane (see `best`).
            VideoCodec::Mesh => return Self::mesh(),
            VideoCodec::H264 => &[
                "-c:v",
                "libopenh264",
                "-rc_mode",
                "off",
                "-bf",
                "0",
                "-g",
                PERIODIC_IDR_GOP,
                "-pix_fmt",
                "yuv420p",
            ],
            VideoCodec::Vp9 => &[
                "-c:v",
                "libvpx-vp9",
                "-deadline",
                "realtime",
                "-cpu-used",
                "8",
                "-lag-in-frames",
                "0",
                "-b:v",
                "6M",
                "-g",
                PERIODIC_IDR_GOP,
                "-pix_fmt",
                "yuv420p",
            ],
            VideoCodec::Av1 => &[
                "-c:v",
                "libsvtav1",
                "-preset",
                "8",
                "-svtav1-params",
                "pred-struct=1",
                "-g",
                PERIODIC_IDR_GOP,
                "-pix_fmt",
                "yuv420p",
            ],
            // 4:4:4 lane: libsvtav1 is 4:2:0-only, so libaom-av1 (which does
            // yuv444p). Realtime usage + cpu-used 8 keeps it interactive
            // (verified ~6x realtime at 256²). `-pix_fmt yuv444p` is the whole
            // point — full chroma for chart/text linework.
            VideoCodec::Av1Hi444 => &[
                "-c:v",
                "libaom-av1",
                "-usage",
                "realtime",
                "-cpu-used",
                "8",
                "-g",
                PERIODIC_IDR_GOP,
                "-pix_fmt",
                "yuv444p",
            ],
        };
        Self {
            codec,
            encoder_args: args.iter().map(|s| (*s).to_owned()).collect(),
            bsf: match codec {
                VideoCodec::H264 => Some(H264_BSF),
                VideoCodec::Vp9 | VideoCodec::Av1 | VideoCodec::Av1Hi444 | VideoCodec::Mesh => None,
            },
        }
    }

    /// Hardware (VAAPI) lane for a codec, converting the BGRA readback to the
    /// encoder's surface format on the CPU. Probe it with [`probe_lane`] before
    /// use — VAAPI opens then ENOSYS-fails on stock Fedora mesa.
    pub fn hardware(codec: VideoCodec) -> Self {
        Self::vaapi(codec, false)
    }

    /// The hardware lane with the BGRA → NV12 conversion on the GPU instead:
    /// the frame is uploaded as BGRA and `scale_vaapi` converts it, which takes
    /// most of the hardware lane's CPU cost off the host (the conversion costs
    /// about as much as rasterizing the frame). `None` for lanes that do not
    /// encode NV12. [`CodecLane::best`] uses it only where
    /// [`gpu_conversion_is_bt709`] holds, because the VA driver, not the
    /// filter's options, picks the conversion matrix, and the lane's stream
    /// says BT.709.
    pub fn hardware_gpu_conversion(codec: VideoCodec) -> Option<Self> {
        match codec {
            VideoCodec::H264 | VideoCodec::Vp9 | VideoCodec::Av1 => Some(Self::vaapi(codec, true)),
            VideoCodec::Av1Hi444 | VideoCodec::Mesh => None,
        }
    }

    fn vaapi(codec: VideoCodec, gpu_conversion: bool) -> Self {
        // `cv` is the VAAPI encoder; `upload` is the sw pixel format hwupload
        // maps onto the VA surface — `nv12` (4:2:0) for the standard lanes, the
        // packed 8-bit 4:4:4 surface `vuyx` for the High-4:4:4 lane. An
        // unsupported 4:4:4 surface only probe-fails and falls back to libaom.
        let (cv, upload) = match codec {
            VideoCodec::H264 => ("h264_vaapi", "nv12"),
            VideoCodec::Vp9 => ("vp9_vaapi", "nv12"),
            VideoCodec::Av1 => ("av1_vaapi", "nv12"),
            VideoCodec::Av1Hi444 => ("av1_vaapi", "vuyx"),
            // Defensive: the mesh lane never reaches an encoder constructor
            // (best() short-circuits); route it back to the encoderless lane.
            VideoCodec::Mesh => return Self::mesh(),
        };
        let mut encoder_args = vec![
            "-vaapi_device".to_owned(),
            "/dev/dri/renderD128".to_owned(),
            "-vf".to_owned(),
            if gpu_conversion {
                GPU_BT709_CONVERSION.to_owned()
            } else {
                format!("format={upload},hwupload")
            },
            "-c:v".to_owned(),
            cv.to_owned(),
        ];
        // h264_vaapi defaults to High profile, but the browser WebCodecs viewer
        // fails to decode it — it errors on the first frame and drops the
        // connection, so an auto-selected VAAPI H.264 encode renders the
        // headless host unreachable. The software libopenh264 lane emits
        // Constrained Baseline, which the viewer decodes; pin the hardware lane
        // to the same profile so HW encode produces a viewer-decodable stream
        // (ADR-0024 SD3). The other codecs name their profile via the codec
        // string instead, so only H.264 needs this.
        if codec == VideoCodec::H264 {
            encoder_args.push("-profile:v".to_owned());
            encoder_args.push("constrained_baseline".to_owned());
        }
        encoder_args.extend(["-bf", "0", "-g", PERIODIC_IDR_GOP].iter().map(|s| (*s).to_owned()));
        // One frame in flight. At the VAAPI encoders' default depth of 2 a
        // frame is emitted only when the next one is submitted, and this host
        // submits only frames whose pixels changed (ADR-0242 SD3): the frame
        // before the screen settles would wait for the next change, and every
        // frame would arrive one frame late. On an integrated AMD encode block
        // depth 1 cost no throughput (measured 2026-09-25, see the
        // multi-tenant display design space in doc/adr-background-work).
        encoder_args.extend(["-async_depth", "1"].iter().map(|s| (*s).to_owned()));
        // Say in the stream which colours the samples are, so a decoder need
        // not guess. The CPU conversion (swscale) writes limited-range BT.601;
        // the GPU conversion carries its BT.709 properties on the frames. The
        // 4:4:4 lane is left as it was.
        if !gpu_conversion && upload == "nv12" {
            encoder_args.extend(BT601_LABEL.iter().map(|s| (*s).to_owned()));
        }
        Self {
            codec,
            encoder_args,
            bsf: match codec {
                VideoCodec::H264 => Some(H264_BSF),
                VideoCodec::Vp9 | VideoCodec::Av1 | VideoCodec::Av1Hi444 | VideoCodec::Mesh => None,
            },
        }
    }

    /// The draw-stream lane (ADR-0128): no encoder, no args, no probe.
    pub fn mesh() -> Self {
        Self {
            codec: VideoCodec::Mesh,
            encoder_args: Vec::new(),
            bsf: None,
        }
    }

    /// The best working lane for a codec on this host: hardware (VAAPI) if it
    /// actually encodes here — converting on the GPU where this host's driver
    /// was checked to convert to BT.709, else on the CPU — else the portable
    /// software lane (SD5), else the
    /// encoderless mesh draw-stream lane (ADR-0128). The same rule drives the
    /// startup default and the runtime switch, so the encode backend reported
    /// to the Go control matches what is used. The mesh lane has no encoder to
    /// probe and short-circuits.
    ///
    /// The software lane is probed rather than assumed. It is the last encoder
    /// resort, so returning it unchecked hands [`crate::imzero2::encoderpipe`]
    /// a lane that cannot spawn, and the sink then reaps and respawns a
    /// doomed ffmpeg on every frame. That is not hypothetical on a trimmed
    /// build: an ffmpeg without `libopenh264` fails the H.264 software lane
    /// (see [`MISSING_COMPONENT`]), and a fully static ffmpeg — which cannot
    /// `dlopen` a VA driver — fails *every* hardware lane, so software is the
    /// only candidate left and its failure is terminal.
    ///
    /// Mesh is the honest fallback because it needs no encoder at all: the
    /// host serializes tessellated draw commands and the viewer rasterizes
    /// them in WebGL2. Losing video is worse than losing the requested codec,
    /// and a silently dead stream is worse than both.
    ///
    /// The choice is remembered per codec for the life of the process — the
    /// probes depend on the ffmpeg binary and the driver, neither of which
    /// changes under a running host — so a runtime switch to a codec already
    /// chosen, at startup or by [`warm_best_lanes`], runs no ffmpeg on the
    /// render thread. [`CodecLane::forget_best`] drops a choice whose lane
    /// failed at runtime, so the next switch probes afresh.
    pub fn best(codec: VideoCodec) -> Self {
        if codec == VideoCodec::Mesh {
            return Self::mesh();
        }
        if let Some(lane) = best_lanes().lock().ok().and_then(|m| m.get(&codec).cloned()) {
            return lane;
        }
        let lane = Self::probe_best(codec);
        if let Ok(mut m) = best_lanes().lock() {
            m.insert(codec, lane.clone());
        }
        lane
    }

    /// Drop the remembered [`CodecLane::best`] choice for `codec`, so the next
    /// call probes again. For a lane that probed clean but failed at runtime.
    pub fn forget_best(codec: VideoCodec) {
        if let Ok(mut m) = best_lanes().lock() {
            m.remove(&codec);
        }
    }

    /// The uncached [`CodecLane::best`]: probe the candidate lanes in order.
    fn probe_best(codec: VideoCodec) -> Self {
        if let Some(gpu) = Self::hardware_gpu_conversion(codec)
            && gpu_conversion_is_bt709()
            && probe_lane(&gpu).is_ok()
        {
            return gpu;
        }
        let hw = Self::hardware(codec);
        if probe_lane(&hw).is_ok() {
            return hw;
        }
        let sw = Self::software(codec);
        let reason = probe_lane(&sw);
        if reason.is_ok() {
            return sw;
        }
        tracing::warn!(
            ?codec,
            ?reason,
            ffmpeg = %ffmpeg_bin(),
            "no working encoder lane for this codec — falling back to the mesh draw-stream lane"
        );
        Self::mesh()
    }

    /// True when this lane uses a hardware (VAAPI) encoder.
    pub fn is_hardware(&self) -> bool {
        self.encoder_args.iter().any(|a| a.ends_with("_vaapi"))
    }
}

/// Set the GOP knob in an ffmpeg encoder argv to `gop`, appending it when
/// absent if `append_when_absent`.
///
/// The knob is `-g`, or `-g:<stream-spec>` (`-g:v`), and nothing else: this is
/// not an ffmpeg argument parser, and a raw `ENCODER_ARGS` override may name
/// options it knows nothing about. Three details are what make it usable
/// against an argv it did not write:
///
/// - **Only the first occurrence survives.** ffmpeg applies the *last* value
///   given for an option, so rewriting the first `-g` and leaving a later
///   duplicate in place changed nothing at all — and a stream-specific
///   `-g:v` outranks a generic `-g` regardless of order, so appending next to
///   one would be ignored too. Later GOP pairs are therefore dropped, and the
///   surviving one keeps the spelling it was written with.
/// - **A value is only consumed when it looks like one.** In a malformed
///   `-g -bf 0` the following token is another option; eating it as the GOP's
///   value would delete an unrelated flag. Tokens starting with `-` (and a
///   trailing `-g` with nothing after it) are left where they are.
/// - **An empty argv is left empty.** That is the encoderless mesh lane
///   ([`CodecLane::mesh`]), which spawns no ffmpeg; inventing arguments for it
///   would only make a nonsense command line if anything ever ran it.
fn set_gop(args: &[String], gop: &str, append_when_absent: bool) -> Vec<String> {
    let is_gop = |a: &String| a == "-g" || a.starts_with("-g:");
    let mut out: Vec<String> = Vec::with_capacity(args.len() + 2);
    let mut seen = false;
    let mut i = 0;
    while let Some(a) = args.get(i) {
        if !is_gop(a) {
            out.push(a.clone());
            i += 1;
            continue;
        }
        let has_value = args.get(i + 1).is_some_and(|v| !v.starts_with('-'));
        if !seen {
            out.push(a.clone());
            out.push(gop.to_owned());
            seen = true;
        }
        i += 1 + usize::from(has_value);
    }
    if !seen && append_when_absent && !args.is_empty() {
        out.push("-g".to_owned());
        out.push(gop.to_owned());
    }
    out
}

/// Why an encoder lane passed or failed its [`probe_lane`] trial encode.
/// Carried to the Go control packed into the capability flags (see
/// `headless::build_video_caps`) so the video-output dialog can name the
/// specific cause instead of a generic "unavailable".
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LaneProbe {
    /// The trial encode produced output — the lane works.
    Ok,
    /// This ffmpeg build lacks something the lane needs — the encoder itself,
    /// or the format/filter/bitstream-filter its argv names, or (when the
    /// encoder is absent) the private options it carries. See
    /// [`MISSING_COMPONENT`] for why those all land in one bucket.
    NotBuilt,
    /// The hardware device/driver could not be opened (no VAAPI display).
    NoDevice,
    /// The encoder opened but the driver rejected the encode — the Fedora-mesa
    /// `h264_vaapi` class ("No usable encoding profile" / ENOSYS).
    EncodeRejected,
    /// ffmpeg failed for some other reason, or could not be spawned.
    Other,
}

impl LaneProbe {
    /// True only for [`LaneProbe::Ok`].
    pub fn is_ok(self) -> bool {
        matches!(self, Self::Ok)
    }

    /// Wire reason code (0 = ok / no failure), mirrored by Go's
    /// `videopipeline.ProbeFailReason`. Packed into the capability flags.
    pub fn reason_code(self) -> u8 {
        match self {
            Self::Ok => 0,
            Self::NotBuilt => 1,
            Self::NoDevice => 2,
            Self::EncodeRejected => 3,
            Self::Other => 4,
        }
    }
}

/// stderr markers for "this ffmpeg build lacks something the lane's argv names"
/// → [`LaneProbe::NotBuilt`]. A trimmed build (`--disable-everything` plus an
/// explicit component list, which is what a size-constrained or airgapped
/// deployment ships) can be missing any of these, and each reports differently:
///
/// - the encoder is simply absent;
/// - a *format* is absent — the probe reads `-f lavfi` and writes `-f null`,
///   the stream path muxes `-f nut`, the file dump `-f h264`;
/// - a *filter* is absent — the hardware lanes run `-vf format=…,hwupload`;
/// - the *bitstream filter* is absent — the H.264 lanes append `dump_extra`;
/// - an absent encoder's **private option** is rejected by the argument parser
///   *before* ffmpeg ever gets far enough to say "Unknown encoder". This is the
///   one that reads least like a missing component: an ffmpeg without
///   libopenh264 fails `CodecLane::software(H264)` with
///   `Unrecognized option 'rc_mode'.` / `Error splitting the argument list:
///   Option not found`, never naming the encoder at all. The same shape hides
///   an absent VAAPI (`-vaapi_device` becomes an unrecognized option).
///
/// Caveat on the last pair: they also fire for a genuine typo in
/// `IMZERO2_HEADLESS_ENCODER_ARGS`, which is a bad-argument problem rather than
/// a missing component. Both mean "this lane cannot run on this ffmpeg", so
/// [`LaneProbe::NotBuilt`] is the honest answer to the question the probe asks;
/// the operator reads the inherited stderr for the distinction.
const MISSING_COMPONENT: &[&str] = &[
    "Unknown encoder",
    "Encoder not found",
    "Error selecting an encoder",
    "Unknown decoder",
    "Unknown input format",
    "Requested output format",
    "No such filter",
    "Filter not found",
    "Bitstream filter not found",
    "Unrecognized option",
    "Option not found",
];

/// stderr markers for "the hardware device could not be opened at all"
/// → [`LaneProbe::NoDevice`]. Note that a build with no VAAPI *at all* does not
/// land here — it never reaches device setup, because `-vaapi_device` is itself
/// an unrecognized option (see [`MISSING_COMPONENT`]).
const NO_DEVICE: &[&str] = &[
    "No VA display",
    "Device creation failed",
    "Failed to initialise VAAPI",
    "Cannot open the drm device",
];

/// stderr markers for "the encoder opened, then the driver refused the encode"
/// → [`LaneProbe::EncodeRejected`]. The Fedora-mesa `h264_vaapi` class.
const ENCODE_REJECTED: &[&str] = &[
    "No usable encoding profile",
    "Function not implemented",
    "Error while opening encoder",
    "Hardware does not support encoding at",
];

/// Classify a failed `ffmpeg` probe from its stderr, most-specific first: a
/// missing component beats a device failure beats an encode rejection, because
/// a build that lacks the encoder can also emit device noise on the way down.
/// Every substring is taken from real ffmpeg 7 output and pinned by the unit
/// tests below. Only called when the trial encode exited non-zero.
fn classify_probe_stderr(stderr: &str) -> LaneProbe {
    let any = |set: &[&str]| set.iter().any(|m| stderr.contains(m));
    if any(MISSING_COMPONENT) {
        LaneProbe::NotBuilt
    } else if any(NO_DEVICE) {
        LaneProbe::NoDevice
    } else if any(ENCODE_REJECTED) {
        LaneProbe::EncodeRejected
    } else {
        LaneProbe::Other
    }
}

/// The ffmpeg binary every lane spawns — the [`probe_lane`] trial encode and
/// the [`crate::imzero2::encoderpipe`] stream encoder alike.
///
/// `IMZERO2_FFMPEG_BIN` replaces the bare `ffmpeg` PATH lookup with an explicit
/// path, so a deployment can pin one known-good build without shadowing the
/// system ffmpeg for every other tool on the host: an airgapped target ships a
/// static ffmpeg under its own prefix and points this at it. Unset or blank
/// keeps the PATH lookup, which is what every developer host does.
pub fn ffmpeg_bin() -> String {
    resolve_ffmpeg_bin(std::env::var("IMZERO2_FFMPEG_BIN").ok())
}

/// [`ffmpeg_bin`] minus the environment read, so the fallback rule is testable
/// without mutating process-wide state from a parallel test binary.
fn resolve_ffmpeg_bin(configured: Option<String>) -> String {
    configured.filter(|v| !v.trim().is_empty()).unwrap_or_else(|| "ffmpeg".to_owned())
}

/// SD5 host-encode probe: per codec, the **software** and **hardware** lane
/// outcomes on this host. A 2-frame probe-encode to `-f null` per lane — a
/// *listing* would miss the Fedora-mesa `h264_vaapi`→ENOSYS class, where the
/// encoder opens and only fails at encode time. The result feeds the Go control
/// so an unavailable codec is never offered, the encode backend (HW vs SW) is
/// reported truthfully, and a disabled lane carries why it failed.
pub fn probe_host_encode() -> Vec<(VideoCodec, LaneProbe, LaneProbe)> {
    [
        VideoCodec::H264,
        VideoCodec::Vp9,
        VideoCodec::Av1,
        VideoCodec::Av1Hi444,
    ]
    .into_iter()
    .map(|c| {
        (
            c,
            probe_lane(&CodecLane::software(c)),
            probe_lane(&CodecLane::hardware(c)),
        )
    })
    .collect()
}

/// The GPU conversion: upload BGRA, convert to limited-range NV12 on the GPU,
/// and mark the frames BT.709 — which the encoder then writes into the stream.
/// Without `out_range=tv` the conversion is full range and the stream says
/// the samples are RGB; without the colour properties it says nothing.
const GPU_BT709_CONVERSION: &str = "hwupload,scale_vaapi=format=nv12:out_range=tv:\
out_color_matrix=bt709:out_color_primaries=bt709:out_color_transfer=bt709";

/// What the CPU conversion writes: limited-range BT.601.
const BT601_LABEL: [&str; 8] = [
    "-colorspace",
    "bt470bg",
    "-color_primaries",
    "bt470bg",
    "-color_trc",
    "smpte170m",
    "-color_range",
    "tv",
];

/// Whether this host's VA driver converts BGRA to BT.709, so that the GPU
/// conversion's stream says what its samples are. The driver, not
/// `scale_vaapi`'s options, picks the matrix — Mesa's radeonsi converts to
/// BT.709 whatever is asked — so it is checked once per process: pure red is
/// converted on the GPU and its luma read back. `false` when the check cannot
/// run, which leaves the conversion on the CPU.
pub fn gpu_conversion_is_bt709() -> bool {
    static CHECKED: std::sync::OnceLock<bool> = std::sync::OnceLock::new();
    *CHECKED.get_or_init(|| {
        let luma = gpu_converted_red_luma();
        let bt709 = luma.is_some_and(is_bt709_red_luma);
        tracing::info!(?luma, bt709, "VAAPI colour conversion check");
        bt709
    })
}

/// Luma of a pure-red frame after the GPU conversion, or `None` if it could
/// not be converted here.
fn gpu_converted_red_luma() -> Option<u8> {
    let (w, h) = (256usize, 256usize);
    let out = std::process::Command::new(ffmpeg_bin())
        .args([
            "-hide_banner",
            "-loglevel",
            "error",
            "-f",
            "lavfi",
            "-i",
            "color=c=red:s=256x256:r=30,format=bgra",
            "-frames:v",
            "1",
            "-vaapi_device",
            "/dev/dri/renderD128",
            "-vf",
            &format!("{GPU_BT709_CONVERSION},hwdownload,format=nv12"),
            "-f",
            "rawvideo",
            "pipe:1",
        ])
        .stdin(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .output()
        .ok()?;
    if !out.status.success() {
        return None;
    }
    out.stdout.get(w * (h / 2) + w / 2).copied()
}

/// Limited-range luma of pure red is 16 + 219 × 0.2126 ≈ 63 under BT.709 and
/// 16 + 219 × 0.299 ≈ 81 under BT.601.
fn is_bt709_red_luma(y: u8) -> bool {
    (60..=66).contains(&y)
}

/// [`CodecLane::best`]'s per-process choices.
fn best_lanes() -> &'static std::sync::Mutex<std::collections::HashMap<VideoCodec, CodecLane>> {
    static LANES: std::sync::OnceLock<
        std::sync::Mutex<std::collections::HashMap<VideoCodec, CodecLane>>,
    > = std::sync::OnceLock::new();
    LANES.get_or_init(Default::default)
}

/// Choose [`CodecLane::best`] for every encoder codec on a background thread,
/// so a later runtime `setVideoPipeline` switch finds its lane chosen instead
/// of running up to three trial encodes on the render thread. Worth calling
/// only where a viewer can switch codecs, i.e. with a carrier.
pub fn warm_best_lanes() {
    let spawned = std::thread::Builder::new().name("codec-lane-warm".into()).spawn(|| {
        for codec in [
            VideoCodec::H264,
            VideoCodec::Vp9,
            VideoCodec::Av1,
            VideoCodec::Av1Hi444,
        ] {
            let _ = CodecLane::best(codec);
        }
    });
    if let Err(e) = spawned {
        tracing::warn!(error = %e, "could not start the codec-lane warm-up thread");
    }
}

/// How long one [`probe_lane`] trial encode may take. Two 256×256 frames
/// encode well inside a second on any working lane, software AV1 included;
/// the bound is for an ffmpeg that never returns — a wedged VA driver can
/// block device init indefinitely — which is killed and read as
/// [`LaneProbe::Other`].
pub const PROBE_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(20);

/// Probe whether a specific lane actually encodes on this host (SD5): a 2-frame
/// probe-encode to `-f null`. Returns [`LaneProbe::Ok`] on success, else the
/// classified failure cause (e.g. `h264_vaapi` → [`LaneProbe::EncodeRejected`]
/// on stock Fedora mesa). stderr is captured to classify the failure and
/// discarded on success.
pub fn probe_lane(lane: &CodecLane) -> LaneProbe {
    let mut cmd = std::process::Command::new(ffmpeg_bin());
    // The probe frame must clear hardware encoders' minimum coded size: AMD VCN
    // rejects anything below 128×128 ("Hardware does not support encoding at
    // size …" → "Error while opening encoder"), which classify_probe_stderr
    // would otherwise read as EncodeRejected and wrongly disqualify a VAAPI lane
    // that encodes fine at real stream sizes. 256×256 clears the floor for both
    // H.264 (128–4096) and AV1 (128–8192 × 128–4352).
    cmd.args([
        "-hide_banner",
        "-loglevel",
        "error",
        "-f",
        "lavfi",
        "-i",
        // BGRA, as the host feeds its encoder: a lane whose upload or
        // conversion cannot take BGRA must fail here, not on the first frame.
        "color=c=black:s=256x256:r=30,format=bgra",
        "-frames:v",
        "2",
    ])
    .args(&lane.encoder_args);
    if let Some(bsf) = lane.bsf {
        cmd.arg("-bsf:v").arg(bsf);
    }
    cmd.args(["-f", "null", "-"]);
    match run_probe(cmd, PROBE_TIMEOUT) {
        Ok(Some((true, _))) => LaneProbe::Ok,
        Ok(Some((false, stderr))) => classify_probe_stderr(&stderr),
        Ok(None) => {
            tracing::warn!(
                ffmpeg = %ffmpeg_bin(), timeout = ?PROBE_TIMEOUT, args = ?lane.encoder_args,
                "lane probe did not finish in time — killed, lane treated as unusable"
            );
            LaneProbe::Other
        }
        Err(e) => {
            // The binary could not be spawned at all — every lane will fail
            // identically and the dialog would just say "unavailable". Name the
            // path, since IMZERO2_FFMPEG_BIN may be pointing somewhere wrong.
            tracing::warn!(
                ffmpeg = %ffmpeg_bin(), error = %e,
                "ffmpeg could not be spawned for the lane probe"
            );
            LaneProbe::Other
        }
    }
}

/// Run a probe command with stdin and stdout closed, capturing stderr, and
/// wait at most `timeout`. `Ok(Some((success, stderr)))` when it exited,
/// `Ok(None)` when it was killed at the deadline, `Err` when it could not be
/// spawned. stderr is drained on its own thread so a chatty child cannot
/// block on a full pipe while the deadline runs.
fn run_probe(
    mut cmd: std::process::Command,
    timeout: std::time::Duration,
) -> std::io::Result<Option<(bool, String)>> {
    use std::io::Read as _;
    let mut child = cmd
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::piped())
        .spawn()?;
    let mut stderr_pipe = child.stderr.take();
    let reader = std::thread::spawn(move || {
        let mut buf = Vec::new();
        if let Some(p) = stderr_pipe.as_mut() {
            let _ = p.read_to_end(&mut buf);
        }
        String::from_utf8_lossy(&buf).into_owned()
    });
    let deadline = std::time::Instant::now() + timeout;
    let status = loop {
        if let Some(status) = child.try_wait()? {
            break Some(status);
        }
        if std::time::Instant::now() >= deadline {
            let _ = child.kill();
            let _ = child.wait();
            break None;
        }
        std::thread::sleep(std::time::Duration::from_millis(10));
    };
    let stderr = reader.join().unwrap_or_default();
    Ok(status.map(|s| (s.success(), stderr)))
}

/// Smallest VP9 level code (the `LL` field of `vp09.PP.LL.BD`) whose max luma
/// picture size covers `width*height`. `WebCodecs` validates the codec-string
/// level against the coded dimensions at `configure`, so the level must be ≥
/// what the resolution needs; it is frame-rate-agnostic. Mirrored in
/// `viewer/index.html` and the Go `videopipeline` model — keep them identical.
fn vp9_level(width: u32, height: u32) -> &'static str {
    match width as u64 * height as u64 {
        s if s <= 36_864 => "10",
        s if s <= 73_728 => "11",
        s if s <= 122_880 => "20",
        s if s <= 245_760 => "21",
        s if s <= 552_960 => "30",
        s if s <= 983_040 => "31",
        s if s <= 2_228_224 => "40",
        s if s <= 8_912_896 => "50",
        s if s <= 35_651_584 => "60",
        _ => "61",
    }
}

/// Smallest AV1 `seq_level_idx` code (the `LL` field of `av01.P.LLT.BD`) whose
/// max picture size covers `width*height`. Mirrored in the viewer and Go model.
fn av1_level(width: u32, height: u32) -> &'static str {
    match width as u64 * height as u64 {
        s if s <= 147_456 => "00",
        s if s <= 278_784 => "01",
        s if s <= 665_856 => "04",
        s if s <= 1_065_024 => "05",
        s if s <= 2_359_296 => "08",
        s if s <= 8_912_896 => "12",
        _ => "16",
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // A probe that never exits is killed at its deadline instead of holding
    // the caller: the render thread must not wait on a wedged ffmpeg.
    #[test]
    fn run_probe_kills_at_the_deadline() {
        let mut cmd = std::process::Command::new("sleep");
        cmd.arg("30");
        let started = std::time::Instant::now();
        let got = run_probe(cmd, std::time::Duration::from_millis(100)).expect("sleep spawns");
        assert!(got.is_none(), "a probe past its deadline reports no exit");
        assert!(
            started.elapsed() < std::time::Duration::from_secs(5),
            "killed, not waited out"
        );
    }

    #[test]
    fn run_probe_reports_exit_and_stderr() {
        let mut cmd = std::process::Command::new("sh");
        cmd.args(["-c", "echo nope >&2; exit 3"]);
        let got = run_probe(cmd, std::time::Duration::from_secs(10)).expect("sh spawns");
        assert_eq!(got, Some((false, "nope\n".to_owned())));
        let got = run_probe(
            std::process::Command::new("true"),
            std::time::Duration::from_secs(10),
        )
        .expect("true spawns");
        assert_eq!(got.map(|(ok, _)| ok), Some(true));
    }

    // IMZERO2_FFMPEG_BIN: an explicit path wins, anything blank falls back to
    // the PATH lookup. Blank-is-unset matters because a deployment env file
    // may always write the key, empty when no ffmpeg is bundled.
    #[test]
    fn ffmpeg_bin_defaults_to_path_lookup() {
        assert_eq!(resolve_ffmpeg_bin(None), "ffmpeg");
        assert_eq!(resolve_ffmpeg_bin(Some(String::new())), "ffmpeg");
        assert_eq!(resolve_ffmpeg_bin(Some("   ".to_owned())), "ffmpeg");
    }

    #[test]
    fn ffmpeg_bin_honours_explicit_path() {
        assert_eq!(
            resolve_ffmpeg_bin(Some("/opt/airgap/bin/ffmpeg".to_owned())),
            "/opt/airgap/bin/ffmpeg"
        );
    }

    // Real ffmpeg 7 stderr captured on a Fedora-mesa host for each failure
    // class. These pin classify_probe_stderr against the actual wording so a
    // regression (or an ffmpeg phrasing change) is caught without a GPU.
    #[test]
    fn classifies_encode_rejected_h264_vaapi() {
        // h264_vaapi on stock Fedora mesa: opens, then ENOSYS at encode.
        let s = "[h264_vaapi @ 0x0] No usable encoding profile found.\n\
                 [enc:h264_vaapi @ 0x0] Error while opening encoder - maybe incorrect parameters\n\
                 [vf#0:0 @ 0x0] Task finished with error code: -38 (Function not implemented)\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::EncodeRejected);
    }

    #[test]
    fn classifies_not_built_unknown_encoder() {
        let s = "[vost#0:0 @ 0x0] Unknown encoder 'libsvtav1'\n\
                 Error opening output files: Encoder not found\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    // The rest of the missing-component family, captured verbatim from a
    // --disable-everything ffmpeg 7.1.1 that omits each component in turn.
    // A size-trimmed build is the realistic way to hit these, and before they
    // were classified every one of them degraded to LaneProbe::Other — the Go
    // video-output dialog then said "unavailable" with no cause.

    #[test]
    fn classifies_absent_encoder_private_option_as_not_built() {
        // No libopenh264 in the build: the argument parser rejects that
        // encoder's private option before "Unknown encoder" is ever reached,
        // so the encoder is never named. This is CodecLane::software(H264)
        // on a royalty-free build.
        let s = "Unrecognized option 'rc_mode'.\n\
                 Error splitting the argument list: Option not found\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    #[test]
    fn classifies_absent_vaapi_as_not_built_not_no_device() {
        // A build without VAAPI fails the same way — `-vaapi_device` is simply
        // not a known option. It must NOT read as NoDevice: the device is fine,
        // the build cannot address it. This is every hardware lane on a fully
        // static ffmpeg, which cannot dlopen a VA driver at all.
        let s = "Unrecognized option 'vaapi_device'.\n\
                 Error splitting the argument list: Option not found\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    #[test]
    fn classifies_missing_filter_as_not_built() {
        // The hardware lanes run -vf format=nv12,hwupload.
        let s = "[AVFilterGraph @ 0x0] No such filter: 'hwupload'\n\
                 Error opening output file -.\n\
                 Error opening output files: Filter not found\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    #[test]
    fn classifies_missing_muxer_as_not_built() {
        let s = "[AVFormatContext @ 0x0] Requested output format 'matroska' is not known.\n\
                 [out#0 @ 0x0] Error initializing the muxer for pipe:: Invalid argument\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    #[test]
    fn classifies_missing_input_device_as_not_built() {
        // -f lavfi is an input *device*: a build without libavdevice loses the
        // whole probe path, every lane at once.
        let s = "[in#0 @ 0x0] Unknown input format: 'lavfi'\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    #[test]
    fn classifies_missing_bsf_as_not_built() {
        // The H.264 lanes append -bsf:v dump_extra.
        let s = "[vost#0:0/libopenh264 @ 0x0] Error parsing bitstream filter \
                 sequence 'dump_extra=freq=keyframe': Bitstream filter not found\n\
                 Error opening output files: Bitstream filter not found\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    #[test]
    fn missing_component_outranks_a_trailing_device_or_encode_error() {
        // Ordering guard: a build that lacks the encoder can still emit device
        // or encoder-open noise on the way down. The specific cause wins.
        let s = "[vost#0:0 @ 0x0] Unknown encoder 'h264_vaapi'\n\
                 Device creation failed: -22.\n\
                 Error while opening encoder - maybe incorrect parameters\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NotBuilt);
    }

    #[test]
    fn classifies_no_device_no_va_display() {
        let s = "[VAAPI @ 0x0] No VA display found for device /dev/dri/renderD128.\n\
                 Device creation failed: -22.\n";
        assert_eq!(classify_probe_stderr(s), LaneProbe::NoDevice);
    }

    #[test]
    fn unrecognised_failure_is_other() {
        assert_eq!(
            classify_probe_stderr("some unrelated error\n"),
            LaneProbe::Other
        );
    }

    #[test]
    fn reason_codes_match_go_contract() {
        // Mirrors videopipeline.ProbeFailReason (0=ok..4=other).
        assert_eq!(LaneProbe::Ok.reason_code(), 0);
        assert_eq!(LaneProbe::NotBuilt.reason_code(), 1);
        assert_eq!(LaneProbe::NoDevice.reason_code(), 2);
        assert_eq!(LaneProbe::EncodeRejected.reason_code(), 3);
        assert_eq!(LaneProbe::Other.reason_code(), 4);
    }

    // The conditional GOP against an argv the host did not write (ADR-0242
    // SD3). `with_gop` used to rewrite the value after the *first* `-g` and do
    // nothing when there was none, which loses the GOP in both of the shapes a
    // raw IMZERO2_HEADLESS_ENCODER_ARGS override actually takes.

    fn args(v: &[&str]) -> Vec<String> {
        v.iter().map(|s| (*s).to_owned()).collect()
    }

    #[test]
    fn gop_replaces_the_baked_value_in_both_directions() {
        let lane = CodecLane::software(VideoCodec::Vp9);
        let periodic = lane.with_gop(true).encoder_args;
        let alone = lane.with_gop(false).encoder_args;
        let gop_of = |a: &[String]| {
            let i = a.iter().position(|x| x == "-g").expect("-g present");
            a[i + 1].clone()
        };
        assert_eq!(gop_of(&periodic), PERIODIC_IDR_GOP);
        assert_eq!(gop_of(&alone), INFINITE_GOP);
        // Nothing else moves: same length, same neighbours.
        assert_eq!(periodic.len(), lane.encoder_args.len());
        assert_eq!(alone.len(), lane.encoder_args.len());
    }

    #[test]
    fn gop_is_appended_for_a_passive_viewer_when_the_override_named_none() {
        // A raw override with no -g left ffmpeg's default GOP, so a passive
        // viewer had no scheduled key frame to join at.
        let raw = args(&["-c:v", "libopenh264", "-bf", "0"]);
        let lane = CodecLane::h264(raw.clone());
        assert_eq!(
            lane.with_gop(true).encoder_args,
            args(&["-c:v", "libopenh264", "-bf", "0", "-g", PERIODIC_IDR_GOP])
        );
        // Alone, the override is left exactly as written: no viewer is waiting
        // to join, and an injected GOP would change what it encodes.
        assert_eq!(lane.with_gop(false).encoder_args, raw);
    }

    #[test]
    fn gop_drops_later_duplicates_because_ffmpeg_takes_the_last() {
        // Rewriting only the first -g left the later one in force, so the
        // conditional GOP was silently whatever the override said.
        let lane = CodecLane::h264(args(&[
            "-c:v",
            "libopenh264",
            "-g",
            "30",
            "-bf",
            "0",
            "-g",
            "7",
        ]));
        assert_eq!(
            lane.with_gop(true).encoder_args,
            args(&["-c:v", "libopenh264", "-g", PERIODIC_IDR_GOP, "-bf", "0"])
        );
    }

    #[test]
    fn gop_handles_the_stream_specified_spelling() {
        // -g:v outranks a generic -g for the video stream, so appending one
        // next to it would have been ignored; the spelling is kept and the
        // value replaced.
        let lane = CodecLane::h264(args(&["-c:v", "libopenh264", "-g:v", "30"]));
        assert_eq!(
            lane.with_gop(true).encoder_args,
            args(&["-c:v", "libopenh264", "-g:v", PERIODIC_IDR_GOP])
        );
    }

    #[test]
    fn gop_does_not_eat_a_neighbouring_flag_or_invent_mesh_args() {
        // Malformed override: `-g` with no value of its own. The GOP is
        // supplied and -bf survives.
        let lane = CodecLane::h264(args(&["-c:v", "libopenh264", "-g", "-bf", "0"]));
        assert_eq!(
            lane.with_gop(true).encoder_args,
            args(&["-c:v", "libopenh264", "-g", PERIODIC_IDR_GOP, "-bf", "0"])
        );
        // Trailing -g with nothing after it.
        let lane = CodecLane::h264(args(&["-c:v", "libopenh264", "-g"]));
        assert_eq!(
            lane.with_gop(true).encoder_args,
            args(&["-c:v", "libopenh264", "-g", PERIODIC_IDR_GOP])
        );
        // The mesh lane has no encoder at all — it must stay argument-free.
        assert!(CodecLane::mesh().with_gop(true).encoder_args.is_empty());
        assert!(CodecLane::mesh().with_gop(false).encoder_args.is_empty());
    }

    #[test]
    fn every_encoder_lane_has_a_finite_gop_for_a_passive_viewer() {
        // All supported lanes, hardware and software: while a passive is
        // present each must carry exactly one finite -g. A lane that grew args
        // without one would silently stop bounding joins.
        for codec in [
            VideoCodec::H264,
            VideoCodec::Vp9,
            VideoCodec::Av1,
            VideoCodec::Av1Hi444,
        ] {
            let lanes = [
                Some(CodecLane::software(codec)),
                Some(CodecLane::hardware(codec)),
                CodecLane::hardware_gpu_conversion(codec),
            ];
            for lane in lanes.into_iter().flatten() {
                let a = lane.with_gop(true).encoder_args;
                let gops: Vec<usize> =
                    (0..a.len()).filter(|&i| a[i] == "-g" || a[i].starts_with("-g:")).collect();
                assert_eq!(gops.len(), 1, "{codec:?}: exactly one GOP knob in {a:?}");
                assert_eq!(a[gops[0] + 1], PERIODIC_IDR_GOP, "{codec:?}: {a:?}");
                assert!(
                    a[gops[0] + 1].parse::<u32>().is_ok_and(|g| g > 0),
                    "{codec:?}: GOP must be a finite frame count"
                );
            }
        }
    }

    /// M2: the codec-string level must scale with resolution. A fixed ~4.x
    /// level under-declared once a viewer resized past ~2K, failing decode.
    #[test]
    fn codec_string_level_tracks_resolution() {
        let vp9 = CodecLane::software(VideoCodec::Vp9);
        let av1 = CodecLane::software(VideoCodec::Av1);
        // H.264 self-describes via its in-band SPS — the host names nothing.
        assert_eq!(
            CodecLane::software(VideoCodec::H264).webcodecs_codec_string(3840, 2160),
            ""
        );
        // Default 1280×800: minimal sufficient level.
        assert_eq!(vp9.webcodecs_codec_string(1280, 800), "vp09.00.40.08");
        assert_eq!(av1.webcodecs_codec_string(1280, 800), "av01.0.05M.08");
        // AV1 4:4:4: profile 1, chroma 000, full color description (required by
        // browsers); level tracks resolution like AV1.
        assert_eq!(
            CodecLane::software(VideoCodec::Av1Hi444).webcodecs_codec_string(1280, 800),
            "av01.1.05M.08.0.000.01.13.01.1"
        );
        // 4K must declare a higher level than the ~2K default (the M2 fix).
        assert_eq!(vp9.webcodecs_codec_string(3840, 2160), "vp09.00.50.08");
        assert_eq!(av1.webcodecs_codec_string(3840, 2160), "av01.0.12M.08");
        // Up to the clamp_resize ceiling (8192²).
        assert_eq!(vp9.webcodecs_codec_string(7680, 4320), "vp09.00.60.08");
        assert_eq!(av1.webcodecs_codec_string(7680, 4320), "av01.0.16M.08");
    }

    #[test]
    fn the_cpu_conversion_says_bt601_and_the_gpu_conversion_bt709() {
        // A stream that does not say which colours its samples are is decoded
        // by guesswork, and one that says the wrong thing is decoded wrongly.
        for codec in [VideoCodec::H264, VideoCodec::Vp9, VideoCodec::Av1] {
            let cpu = CodecLane::hardware(codec).encoder_args.join(" ");
            assert!(cpu.contains("format=nv12,hwupload"), "{codec:?}: {cpu}");
            assert!(cpu.contains("-colorspace bt470bg"), "{codec:?}: {cpu}");
            assert!(cpu.contains("-color_range tv"), "{codec:?}: {cpu}");
            let gpu = CodecLane::hardware_gpu_conversion(codec)
                .expect("an NV12 lane has a GPU conversion")
                .encoder_args
                .join(" ");
            assert!(
                gpu.contains("scale_vaapi=format=nv12:out_range=tv"),
                "{codec:?}: {gpu}"
            );
            assert!(gpu.contains("out_color_matrix=bt709"), "{codec:?}: {gpu}");
            assert!(
                !gpu.contains("bt470bg"),
                "{codec:?}: one label, not two: {gpu}"
            );
            assert!(gpu.contains("-async_depth 1"), "{codec:?}: {gpu}");
        }
        assert!(CodecLane::hardware_gpu_conversion(VideoCodec::Av1Hi444).is_none());
        assert!(CodecLane::hardware_gpu_conversion(VideoCodec::Mesh).is_none());
        assert!(
            !CodecLane::hardware(VideoCodec::Av1Hi444)
                .encoder_args
                .iter()
                .any(|a| a == "-colorspace"),
            "the 4:4:4 lane is left as it was"
        );
    }

    #[test]
    fn red_luma_tells_bt709_from_bt601() {
        assert!(is_bt709_red_luma(63), "BT.709 limited range");
        assert!(!is_bt709_red_luma(81), "BT.601 limited range");
        assert!(!is_bt709_red_luma(54), "BT.709 full range");
        assert!(!is_bt709_red_luma(0));
    }

    #[test]
    fn best_converts_on_the_gpu_only_where_the_driver_was_checked() {
        let lane = CodecLane::best(VideoCodec::H264);
        if !lane.is_hardware() {
            eprintln!("no VAAPI H.264 lane here; skipping");
            return;
        }
        let on_gpu = lane.encoder_args.iter().any(|a| a.contains("scale_vaapi"));
        assert_eq!(
            on_gpu,
            gpu_conversion_is_bt709(),
            "GPU conversion exactly when the driver converts to BT.709: {:?}",
            lane.encoder_args
        );
    }
}
