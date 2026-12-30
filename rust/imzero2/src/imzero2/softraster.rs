//! CPU rasterizer for the `headless_soft` pixel host.
//!
//! Drop-in companion to `headless.rs`'s `Gpu`: same five-method surface, same
//! output contract — tightly-packed sRGB **BGRA** in host memory, which is
//! what every downstream consumer already takes (the PNG dump, the ADR-0154
//! capture request, `encoderpipe`'s `rawvideo -pix_fmt bgra` input, and the
//! carrier). `headless.rs` picks one of the two behind the `Raster` alias, so
//! nothing downstream of a frame knows which one produced the bytes.
//!
//! What disappears relative to the wgpu path: the instance/adapter/device
//! request, the offscreen texture, the 256-byte-row-aligned staging buffer,
//! `copy_texture_to_buffer`, the async map plus its blocking poll, and the
//! row-by-row unpad copy. The rasterizer writes straight into the caller's
//! frame buffer, so the frame is already where the sinks want it.
//!
//! Configuration, and why (measurements in
//! `doc/adr-background-work/egui-software-backend-survey.md` §§12–13):
//!
//! - **`ColorFieldOrder::Bgra`** matches the wgpu host's
//!   `TextureFormat::Bgra8Unorm`, so the two hosts are byte-comparable.
//! - **`with_caching(true)` plus the crate's `rayon` feature.** These two are
//!   one decision, because the crate's parallelism lives entirely on its
//!   caching path — `render_direct` has no parallel variant at all. Uncached
//!   is the faster of the two *single-threaded* (3.17 ms vs 3.56 ms at
//!   1920×1200), which is why this host started there; cached with a warm pool
//!   is 0.70 ms, 4.5× better than either, and quicker than the wgpu host it
//!   stands in for. Fidelity is unchanged — marginally closer to the wgpu
//!   render, if anything.
//! - **Half the hardware threads.** The work splits into rows of 64-pixel
//!   tiles, so useful parallel width is the tile-row count (19 at 1920×1200,
//!   37 at 3840×2400) and one very uneven primitive list; past the peak,
//!   contention takes it back. Measured speedup peaks at 2.5× / 12 threads at
//!   1920×1200 and 5.1× / 16 at 3840×2400 on a 32-thread machine. Rayon's own
//!   default is every hardware thread, ~1.5× off the optimum.
//!
//! The costs of that choice, stated plainly, because they are larger than the
//! canvas alone suggests. Measured peak RSS of this process at 1920×1200:
//!
//! | pool | RSS | p50 | p99 |
//! | --- | --- | --- | --- |
//! | uncached, 1 thread (what this host started as) | 57 MiB | 3.17 ms | 4.57 ms |
//! | 1 worker | 179 MiB | 0.37 ms | 14.1 ms |
//! | 2 | 187 MiB | 0.26 ms | 9.5 ms |
//! | **4 — the default** | 228 MiB | 0.26 ms | 6.7 ms |
//! | 8 | 302 MiB | 0.30 ms | 6.5 ms |
//! | 16 | 406 MiB | 0.26 ms | 5.2 ms |
//! | 32 | — | 0.57 ms | 4.7 ms |
//!
//! **Since the blit became tile-scoped, the thread count is a tail-latency and
//! memory dial, not a throughput one.** p50 is flat from 2 to 16 workers — the
//! parallel speedup collapsed from 2.5× to about 1.4× because there is far
//! less work left to spread and what remains clusters into a few tile rows —
//! while p99 keeps improving all the way out, because the frames in the tail
//! are full repaints dominated by re-rasterizing primitives, which does still
//! parallelise. Note what that implies: one worker with tiling (0.37 ms,
//! 179 MiB) beats sixteen without it (0.76 ms, 406 MiB).
//!
//! Roughly 15 MiB per worker, most of it per-thread allocator arenas (imzero2
//! runs the system allocator) plus the in-flight per-primitive raster each worker
//! holds.
//! Going 4 → 16 workers buys ~1.5 ms of p99 for ~180 MiB and ~2 ms more CPU per
//! frame, and nothing at all on p50 — which is why the default is four rather
//! than half the hardware threads. Raise it with
//! `IMZERO2_HEADLESS_RASTER_THREADS` where the tail matters more than the RSS.
//!
//! The tail remains this host's weak point against a GPU — 5.2 ms at 16
//! workers versus ~3.0 ms through wgpu — and it is **not** a compositing
//! problem. Measured per phase, tail frames spend their time in
//! `render_prims_to_cache`, i.e. rasterizing primitives whose cache entry went
//! stale, while the blit stays at 0.2–0.6 ms even then. That is the cost of
//! drawing a whole frame on a CPU, so it is inherent rather than an
//! inefficiency waiting to be fixed.

use egui_software_backend::{BufferMutRef, ColorFieldOrder, EguiSoftwareRender};

use crate::imzero2::cputopo;
use crate::imzero2::headless::HeadlessError;

/// Cap handed to egui for its font-atlas texture, and the ceiling
/// [`crate::imzero2::headless`] clamps viewer resize requests to. With no GPU
/// adapter we pick a value large enough that the atlas is never the limiting
/// factor. egui only uses it to bound atlas growth, so an over-estimate is
/// harmless.
const MAX_TEXTURE_SIDE: usize = 8192;

/// What an unpainted pixel is left as. Opaque black is what the wgpu host's
/// `LoadOp::Clear(wgpu::Color::BLACK)` leaves, which keeps the two hosts
/// byte-comparable on any pixel the UI does not cover.
const CLEAR: [u8; 4] = [0, 0, 0, 255];

/// Default ceiling on the worker pool. Once the blit is tile-scoped, measured
/// p50 is flat from two workers to sixteen, so workers past this point buy only
/// tail latency — about 1.5 ms of p99 for 180 MiB going 4 → 16 — while the
/// memory is charged whether or not the tail matters. Four is where that trade
/// stops paying by default; a deployment that values p99 over RSS raises it
/// with the env var.
const DEFAULT_WORKERS: usize = 4;

/// Worker count for the rasterizer's pool. `IMZERO2_HEADLESS_RASTER_THREADS`
/// wins when set to a positive value; otherwise [`DEFAULT_WORKERS`], capped at
/// half the hardware threads so a small box keeps cores for the Go host, the
/// carrier and the encoder, and floored at one.
fn raster_threads() -> usize {
    let hw = std::thread::available_parallelism().map_or(1, std::num::NonZeroUsize::get);
    match std::env::var("IMZERO2_HEADLESS_RASTER_THREADS")
        .ok()
        .and_then(|v| v.trim().parse::<usize>().ok())
    {
        Some(n) if n > 0 => n,
        _ => DEFAULT_WORKERS.min((hw / 2).max(1)),
    }
}

/// CPU render state: the rasterizer plus the geometry it was last sized to.
/// There is no device, no queue and no staging buffer — the whole struct is
/// the renderer's own texture cache, a worker pool and three numbers.
pub struct Soft {
    render: EguiSoftwareRender,
    width_px: u32,
    height_px: u32,
    pixels_per_point: f32,
    /// Mirrors `Gpu::max_texture_side` so the two are interchangeable behind
    /// the `Raster` alias. Constant here — see [`MAX_TEXTURE_SIDE`].
    pub max_texture_side: usize,
    /// Cache topology, probed once. `None` when it cannot be read — containers
    /// and VMs commonly report no L3 at all — in which case no advice is given.
    topo: Option<cputopo::Topology>,
    /// Whether the last geometry was reported as over the L3 budget, so a
    /// resize only speaks up when the verdict actually changes.
    over_budget: bool,
    /// Byte length of the frame buffer this host last painted in full. While
    /// the caller keeps handing back a buffer of that size, its untouched
    /// tiles still hold the previous frame and only the changed ones need
    /// repainting; anything else (first frame, resize, a caller that swapped
    /// buffers) forces the full path. Zero means "not primed".
    primed_bytes: usize,
}

impl Soft {
    /// Infallible in practice; the `Result` exists so the call site reads the
    /// same under either host (`Raster::new(..)?`).
    pub fn new(
        width_px: u32,
        height_px: u32,
        pixels_per_point: f32,
    ) -> Result<Self, HeadlessError> {
        // Sizing the global pool rather than letting rayon default to every
        // hardware thread. `build_global` fails only if something already
        // initialised it, in which case that pool is what we get — worth a
        // line in the log, not worth failing a render host over.
        let threads = raster_threads();
        if let Err(e) = rayon::ThreadPoolBuilder::new().num_threads(threads).build_global() {
            tracing::warn!(error = %e, threads, "rayon global pool already initialised — keeping it");
        }
        // Advice, not enforcement: this process cannot know what else the box
        // is for, so it names the pin rather than taking it.
        let topo = cputopo::probe();
        match &topo {
            Some(t) if t.pinning_would_pay(threads) => tracing::warn!(
                domains = t.domains_spanned,
                l3_mib = t.l3_bytes / (1024 * 1024),
                threads,
                "worker pool of {} may be scheduled across {} L3 domains; a pool this size was \
                 measured 1.32x faster pinned to one while the frame fits that domain — e.g. \
                 taskset -c {} (or systemd CPUAffinity=)",
                threads,
                t.domains_spanned,
                t.pin_hint
            ),
            _ => {}
        }
        tracing::info!(
            width_px,
            height_px,
            pixels_per_point,
            threads,
            hardware_threads =
                std::thread::available_parallelism().map_or(1, std::num::NonZeroUsize::get),
            simd = cfg!(any(target_arch = "x86_64", target_arch = "aarch64")),
            l3_domains = topo.as_ref().map(|t| t.domains_spanned),
            l3_budget_px = topo.as_ref().map(cputopo::Topology::max_pixels),
            "headless CPU rasterizer up (no wgpu, no Vulkan loader, no ICD)"
        );
        let mut soft = Self {
            render: EguiSoftwareRender::new(ColorFieldOrder::Bgra).with_caching(true),
            width_px,
            height_px,
            pixels_per_point,
            max_texture_side: MAX_TEXTURE_SIDE,
            topo,
            over_budget: false,
            primed_bytes: 0,
        };
        // Also at startup, not only on resize: a host launched straight into a
        // 4K viewport would otherwise never hear about it.
        soft.advise_working_set(width_px, height_px);
        Ok(soft)
    }

    /// Consume a pass's texture deltas without rendering. Used when no sink
    /// wants pixels (no viewer, no dump): deltas are incremental, so dropping
    /// them would permanently corrupt the renderer's texture state for a
    /// viewer that connects later. Mirrors `Gpu::apply_textures_only`.
    pub fn apply_textures_only(&mut self, textures_delta: &egui::TexturesDelta) {
        self.render.set_textures(textures_delta);
        self.render.free_textures(textures_delta);
    }

    /// Adopt a new physical size and scale (viewport resize). Nothing to
    /// rebuild: the frame buffer is the caller's and is resized per frame, and
    /// the rasterizer's texture cache is size-agnostic. It does drop its
    /// primitive cache on a size change, which costs nothing here because
    /// caching is off.
    pub fn resize(&mut self, width_px: u32, height_px: u32, pixels_per_point: f32) {
        self.width_px = width_px;
        self.height_px = height_px;
        self.pixels_per_point = pixels_per_point;
        // The frame buffer is about to change size, so nothing in it survives.
        self.primed_bytes = 0;
        self.advise_working_set(width_px, height_px);
    }

    /// Say something when the frame's hot working set crosses the L3 budget,
    /// and only when the verdict changes — a viewer dragging a window edge
    /// resizes on every frame.
    fn advise_working_set(&mut self, width_px: u32, height_px: u32) {
        let Some(topo) = &self.topo else { return };
        let px = u64::from(width_px) * u64::from(height_px);
        let over = px > topo.max_pixels();
        if over == self.over_budget {
            return;
        }
        self.over_budget = over;
        if over {
            // A 16:10 frame at the budget: w = sqrt(px * a), h = sqrt(px / a).
            // Scaling sqrt(px) by `a` directly would square the aspect ratio.
            const ASPECT: f64 = 1.6;
            let budget = topo.max_pixels() as f64;
            let (w, h) = ((budget * ASPECT).sqrt(), (budget / ASPECT).sqrt());
            tracing::info!(
                width_px,
                height_px,
                frame_px = px,
                l3_budget_px = topo.max_pixels(),
                l3_mib = topo.l3_bytes / (1024 * 1024),
                "frame working set (frame buffer + canvas) no longer fits one L3 domain — cost \
                 per pixel rises past here, and pinning the pool stops helping; roughly {:.0}x{:.0} \
                 is the budget on this machine",
                w,
                h
            );
        } else {
            tracing::info!(frame_px = px, "frame working set fits one L3 domain again");
        }
    }

    /// Rasterize one already-tessellated pass into `frame` as tightly-packed
    /// BGRA. Same signature and same output as `Gpu::render_and_readback`,
    /// minus the readback — there is nothing to read back from.
    pub fn render_and_readback(
        &mut self,
        clipped: &[egui::ClippedPrimitive],
        textures_delta: &egui::TexturesDelta,
        frame: &mut Vec<u8>,
    ) -> Result<(), HeadlessError> {
        let (w, h) = (self.width_px as usize, self.height_px as usize);

        let bytes = w * h * 4;
        let primed = self.primed_bytes == bytes && frame.len() == bytes;
        frame.resize(bytes, 0);
        // `[u8; 4]` is align-1 and `w * h * 4` divides by 4, so this cast can
        // only succeed; `bytemuck` is here purely to spell it without
        // `unsafe`, which the workspace lints deny.
        let pixels: &mut [[u8; 4]] = bytemuck::cast_slice_mut(frame.as_mut_slice());

        if primed {
            // Steady state. The buffer still holds the previous frame, so only
            // the tiles the rasterizer marked dirty need repainting; it resets
            // each to CLEAR before compositing, which is what stops the alpha
            // blend from stacking on itself. This is the bulk of the frame:
            // the unconditional blit paints every *occupied* tile, and in a
            // full-viewport UI that is all of them.
            self.render.render_to_canvas(w, h, clipped, textures_delta, self.pixels_per_point);
            let mut buffer = BufferMutRef::new(pixels, w, h);
            self.render.blit_dirty_to_buffer(&mut buffer, CLEAR);
        } else {
            // First frame, a resize, or a caller that handed back a different
            // buffer: nothing in it can be trusted, so clear and paint whole.
            pixels.fill(CLEAR);
            let mut buffer = BufferMutRef::new(pixels, w, h);
            self.render.render(&mut buffer, clipped, textures_delta, self.pixels_per_point);
            self.primed_bytes = bytes;
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const W: u32 = 320;
    const H: u32 = 256;

    /// Run one egui pass and hand the result to `soft`, writing into `frame`.
    fn render_into(
        soft: &mut Soft,
        ctx: &egui::Context,
        i: usize,
        content: impl Fn(&egui::Context),
        frame: &mut Vec<u8>,
    ) {
        let raw = egui::RawInput {
            screen_rect: Some(egui::Rect::from_min_size(
                egui::Pos2::ZERO,
                egui::vec2(W as f32, H as f32),
            )),
            max_texture_side: Some(MAX_TEXTURE_SIDE),
            time: Some(i as f64 / 60.0),
            predicted_dt: 1.0 / 60.0,
            focused: true,
            ..Default::default()
        };
        let mut out = ctx.run_ui(raw, |ui| content(ui.ctx()));
        let clipped = ctx.tessellate(out.shapes, out.pixels_per_point);
        soft.render_and_readback(&clipped, &out.textures_delta, frame)
            .expect("render_and_readback");
        out.textures_delta.clear();
    }

    /// An opaque square sliding across an otherwise untouched frame. Content
    /// that *moves* is what distinguishes the incremental path: a tile it
    /// leaves has to be repainted, not merely left alone.
    fn sliding_square(ctx: &egui::Context, i: usize) {
        egui::Area::new("sq".into()).fixed_pos(egui::Pos2::ZERO).show(ctx, |ui| {
            let x = 8.0 + (i as f32) * 12.0;
            ui.painter().rect_filled(
                egui::Rect::from_min_size(egui::pos2(x, 90.0), egui::Vec2::splat(40.0)),
                0.0,
                egui::Color32::from_rgb(210, 50, 50),
            );
            ui.allocate_space(ui.available_size());
        });
    }

    /// The incremental path (a frame buffer handed back each time) must land on
    /// the same pixels as the full path (a fresh buffer every frame, which is
    /// what `primed_bytes` refuses to trust). Guards the dirty-tile contract:
    /// under-reporting a dirty tile shows up here as a smear left behind by the
    /// square.
    #[test]
    fn incremental_frames_match_full_frames() {
        let frames = 8;

        let ctx_full = egui::Context::default();
        let mut full = Soft::new(W, H, 1.0).expect("Soft::new");
        let mut last_full = Vec::new();
        for i in 0..frames {
            // A fresh buffer each pass never matches `primed_bytes`, so this
            // takes the clear-and-paint-whole branch every time.
            let mut fresh = Vec::new();
            render_into(
                &mut full,
                &ctx_full,
                i,
                |c| sliding_square(c, i),
                &mut fresh,
            );
            last_full = fresh;
        }

        let ctx_inc = egui::Context::default();
        let mut inc = Soft::new(W, H, 1.0).expect("Soft::new");
        let mut persistent = Vec::new();
        for i in 0..frames {
            render_into(
                &mut inc,
                &ctx_inc,
                i,
                |c| sliding_square(c, i),
                &mut persistent,
            );
        }

        assert_eq!(last_full.len(), persistent.len(), "frame sizes differ");
        let differing = last_full
            .chunks_exact(4)
            .zip(persistent.chunks_exact(4))
            .filter(|(a, b)| a != b)
            .count();
        assert_eq!(
            differing,
            0,
            "incremental path diverged from the full path on {differing} of {} pixels",
            last_full.len() / 4
        );
    }

    /// A resize must drop the priming, or the next frame composites onto a
    /// buffer of the wrong geometry.
    #[test]
    fn resize_forces_a_full_repaint() {
        let ctx = egui::Context::default();
        let mut soft = Soft::new(W, H, 1.0).expect("Soft::new");
        let mut frame = Vec::new();
        render_into(&mut soft, &ctx, 0, |c| sliding_square(c, 0), &mut frame);
        assert_eq!(frame.len(), (W * H * 4) as usize);

        soft.resize(W / 2, H / 2, 1.0);
        assert_eq!(
            soft.primed_bytes, 0,
            "resize must un-prime the frame buffer"
        );
        render_into(&mut soft, &ctx, 1, |c| sliding_square(c, 1), &mut frame);
        assert_eq!(
            frame.len(),
            (W / 2 * (H / 2) * 4) as usize,
            "frame did not follow the resize"
        );
    }

    /// The left part of a picture that starts at a texel boundary shows that
    /// texel and nothing of the one before it, which is how a ring texture is
    /// drawn (`scrolling_texture`).
    #[test]
    fn a_nearest_texture_shows_the_texel_under_the_uv() {
        let ctx = egui::Context::default();
        let mut soft = Soft::new(W, H, 1.0).expect("Soft::new");
        let mut frame = Vec::new();
        let (before, after) = (
            egui::Color32::from_rgb(200, 20, 20),
            egui::Color32::from_rgb(20, 20, 200),
        );
        let tex = ctx.load_texture(
            "ring",
            egui::ColorImage::new([4, 1], vec![before, after, after, after]),
            egui::TextureOptions::NEAREST,
        );
        let id = tex.id();
        let draw = move |c: &egui::Context| {
            egui::Area::new("ring".into()).fixed_pos(egui::Pos2::ZERO).fade_in(false).show(
                c,
                |ui| {
                    ui.painter().image(
                        id,
                        egui::Rect::from_min_size(egui::pos2(40.0, 40.0), egui::Vec2::splat(60.0)),
                        egui::Rect::from_min_max(egui::pos2(0.25, 0.0), egui::pos2(1.0, 1.0)),
                        egui::Color32::WHITE,
                    );
                    ui.allocate_space(ui.available_size());
                },
            );
        };
        for i in 0..3 {
            render_into(&mut soft, &ctx, i, draw, &mut frame);
        }
        let reddish = |p: &[u8]| p[0].abs_diff(p[2]) > 100 && (p[1] < 60);
        let colours: std::collections::HashSet<[u8; 4]> = frame
            .chunks_exact(4)
            .filter(|p| reddish(p))
            .map(|p| [p[0], p[1], p[2], p[3]])
            .collect();
        assert_eq!(colours.len(), 1, "a neighbouring texel shows: {colours:?}");
    }

    /// The failure mode the incremental path takes on, and the reason it is
    /// worth a test rather than a comment: a cached primitive is keyed on what
    /// it drew, and unless the texture's contents are part of that key, a
    /// texture mutated in place under an unchanged mesh produces no dirty tile
    /// and the old pixels survive. `egui::TextureHandle::set` and
    /// `set_partial` are exactly that shape — same id, same mesh, new pixels.
    ///
    /// The frame has to have settled first, or the test proves nothing: an
    /// `Area` draws nothing on its first pass and then fades in, so for several
    /// passes the mesh changes by itself and the frame changes whether or not
    /// the rasterizer noticed the texture. Hence no fade-in, three passes, and
    /// a check that a fourth leaves the frame as it was.
    #[test]
    fn texture_mutated_in_place_still_repaints() {
        let ctx = egui::Context::default();
        let mut soft = Soft::new(W, H, 1.0).expect("Soft::new");
        let mut frame = Vec::new();

        let solid = |c: egui::Color32| egui::ColorImage::new([16, 16], vec![c; 16 * 16]);
        let mut tex = ctx.load_texture(
            "probe",
            solid(egui::Color32::from_rgb(20, 200, 20)),
            egui::TextureOptions::NEAREST,
        );
        let id = tex.id();
        let draw = move |c: &egui::Context| {
            // No fade-in: it changes the mesh's colours over the first passes.
            egui::Area::new("tex".into()).fixed_pos(egui::Pos2::ZERO).fade_in(false).show(
                c,
                |ui| {
                    let mut mesh = egui::Mesh::with_texture(id);
                    mesh.add_rect_with_uv(
                        egui::Rect::from_min_size(egui::pos2(40.0, 40.0), egui::Vec2::splat(64.0)),
                        egui::Rect::from_min_max(egui::Pos2::ZERO, egui::pos2(1.0, 1.0)),
                        egui::Color32::WHITE,
                    );
                    ui.painter().add(egui::Shape::mesh(mesh));
                    ui.allocate_space(ui.available_size());
                },
            );
        };
        let differing = |a: &[u8], b: &[u8]| {
            a.chunks_exact(4).zip(b.chunks_exact(4)).filter(|(x, y)| x != y).count()
        };

        for i in 0..3 {
            render_into(&mut soft, &ctx, i, draw, &mut frame);
        }
        let settled = frame.clone();
        render_into(&mut soft, &ctx, 3, draw, &mut frame);
        assert_eq!(differing(&settled, &frame), 0, "the frame had not settled");

        // Same id, same mesh, every pixel new.
        tex.set(
            solid(egui::Color32::from_rgb(200, 20, 200)),
            egui::TextureOptions::NEAREST,
        );
        render_into(&mut soft, &ctx, 4, draw, &mut frame);
        assert!(
            differing(&settled, &frame) > 0,
            "a texture replaced under a settled frame did not reach it"
        );
        let replaced = frame.clone();

        // Same id, same mesh, a quarter of the pixels new.
        tex.set_partial(
            [0, 0],
            egui::ColorImage::new([8, 8], vec![egui::Color32::from_rgb(20, 20, 220); 8 * 8]),
            egui::TextureOptions::NEAREST,
        );
        render_into(&mut soft, &ctx, 5, draw, &mut frame);
        assert!(
            differing(&replaced, &frame) > 0,
            "a partial update of a texture under a settled frame did not reach it"
        );
    }

    /// A quad that fills an axis-aligned rectangle with its texture turned a
    /// quarter turn inside it — which is what a glyph of text turned on its
    /// side is — must be drawn turned. The rasterizer's rectangle path steps
    /// the texture along the screen axes, and used to take such a quad.
    #[test]
    fn quad_with_a_turned_texture_is_drawn_turned() {
        let ctx = egui::Context::default();
        let mut soft = Soft::new(W, H, 1.0).expect("Soft::new");
        let mut frame = Vec::new();

        // Left half one colour, right half another: u tells them apart.
        let mut px = vec![egui::Color32::from_rgb(220, 30, 30); 16 * 16];
        for y in 0..16 {
            for x in 8..16 {
                px[y * 16 + x] = egui::Color32::from_rgb(30, 30, 220);
            }
        }
        let tex = ctx.load_texture(
            "halves",
            egui::ColorImage::new([16, 16], px),
            egui::TextureOptions::NEAREST,
        );
        let id = tex.id();
        let draw = move |c: &egui::Context| {
            egui::Area::new("turned".into()).fixed_pos(egui::Pos2::ZERO).fade_in(false).show(
                c,
                |ui| {
                    let mut mesh = egui::Mesh::with_texture(id);
                    // Two quads: the rectangle path looks at a pair only
                    // while more indices follow it.
                    for x0 in [40.0_f32, 140.0] {
                        let (x1, y0, y1) = (x0 + 64.0, 40.0_f32, 104.0_f32);
                        let base = mesh.vertices.len() as u32;
                        // u runs down the screen, v across it.
                        for (pos, uv) in [
                            (egui::pos2(x0, y0), egui::pos2(0.0, 0.0)),
                            (egui::pos2(x1, y0), egui::pos2(0.0, 1.0)),
                            (egui::pos2(x0, y1), egui::pos2(1.0, 0.0)),
                            (egui::pos2(x1, y1), egui::pos2(1.0, 1.0)),
                        ] {
                            mesh.vertices.push(egui::epaint::Vertex {
                                pos,
                                uv,
                                color: egui::Color32::WHITE,
                            });
                        }
                        mesh.indices.extend([
                            base,
                            base + 1,
                            base + 2,
                            base + 2,
                            base + 1,
                            base + 3,
                        ]);
                    }
                    ui.painter().add(egui::Shape::mesh(mesh));
                    ui.allocate_space(ui.available_size());
                },
            );
        };
        for i in 0..3 {
            render_into(&mut soft, &ctx, i, draw, &mut frame);
        }
        let at = |x: usize, y: usize| {
            let o = (y * W as usize + x) * 4;
            [frame[o], frame[o + 1], frame[o + 2], frame[o + 3]]
        };
        // Quarter points of the first quad.
        let (top_left, top_right) = (at(56, 56), at(88, 56));
        let (bottom_left, bottom_right) = (at(56, 88), at(88, 88));
        assert_eq!(
            top_left, top_right,
            "the texture's halves must meet along a horizontal line"
        );
        assert_eq!(
            bottom_left, bottom_right,
            "the texture's halves must meet along a horizontal line"
        );
        assert_ne!(
            top_left, bottom_left,
            "the upper and the lower half are different colours"
        );
    }
}
