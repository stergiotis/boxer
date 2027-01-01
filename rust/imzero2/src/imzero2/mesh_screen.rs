//! `mesh_screen` — another host's screen, drawn from the meshes it sends.
//!
//! The mesh lane (`meshlane`) carries a screen as textures and tessellated
//! meshes. This widget takes those messages as they came over the wire, keeps
//! the textures as egui textures of this context, and paints each mesh as an
//! egui shape at the widget's place. From there on they are shapes like any
//! others: what is drawn later covers them, and a host that serves the mesh
//! lane itself sends them on without a word about where they came from.
//!
//! Go owns the stream and holds its full state. It sends what changed between
//! two revisions; a screen that does not hold the first of them reports
//! itself starved and is sent everything.
//!
//! The bytes come from another machine, so every length, index and offset is
//! checked before use, and a message that does not hold together is dropped.

use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use egui::{Color32, ColorImage, Pos2, Rect, TextureHandle, TextureOptions, Vec2, pos2, vec2};

use crate::imzero2::scrolling_texture::{IdleClock, Touched};

const MSG_FRAME: u8 = 1;
const MSG_TEXTURE: u8 = 2;
const MSG_RETIRE: u8 = 3;

/// The wire's position unit: 1/8 pixel.
const SUBPIXELS: f32 = 8.0;

type Placement = (Pos2, Vec2);

struct Body {
    clip: [u16; 4],
    texture: u32,
    /// Vertex positions are in wire units.
    mesh: egui::Mesh,
    /// The mesh where it was painted last, so that a screen at rest is not
    /// placed again every frame.
    placed: Option<(Placement, Arc<egui::Mesh>)>,
}

#[derive(Default)]
struct Screen {
    revision: u64,
    size_px: Vec2,
    order: Vec<u64>,
    bodies: HashMap<u64, Body>,
    textures: HashMap<u32, TextureHandle>,
}

#[derive(Default)]
pub struct MeshScreens {
    entries: HashMap<u64, (Screen, Touched)>,
    clock: IdleClock,
    /// Set while a capture replay runs: nothing is applied then.
    pub read_only: bool,
}

/// Reads little-endian values off the front of a message; `None` past its end.
struct Reader<'a>(&'a [u8]);

impl<'a> Reader<'a> {
    fn take(&mut self, n: usize) -> Option<&'a [u8]> {
        let (head, rest) = self.0.split_at_checked(n)?;
        self.0 = rest;
        Some(head)
    }
    fn u8(&mut self) -> Option<u8> {
        self.take(1).map(|b| b[0])
    }
    fn u16(&mut self) -> Option<u16> {
        self.take(2).map(|b| u16::from_le_bytes([b[0], b[1]]))
    }
    fn u32(&mut self) -> Option<u32> {
        self.take(4).map(|b| u32::from_le_bytes([b[0], b[1], b[2], b[3]]))
    }
    fn u64(&mut self) -> Option<u64> {
        Some(u64::from(self.u32()?) | (u64::from(self.u32()?) << 32))
    }
    fn f32(&mut self) -> Option<f32> {
        self.u32().map(f32::from_bits)
    }
}

fn read_body(raw: &[u8]) -> Option<Body> {
    let mut r = Reader(raw);
    let clip = [r.u16()?, r.u16()?, r.u16()?, r.u16()?];
    let texture = r.u32()?;
    let n_vertices = r.u32()? as usize;
    let index_width = usize::from(r.u8()?);
    let n_indices = r.u32()? as usize;
    let mut mesh = egui::Mesh::default();
    let raw_vertices = r.take(n_vertices.checked_mul(12)?)?;
    mesh.vertices.extend(raw_vertices.chunks_exact(12).map(|v| {
        let at = |o: usize| f32::from(u16::from_le_bytes([v[o], v[o + 1]]));
        egui::epaint::Vertex {
            pos: pos2(at(0), at(2)),
            uv: pos2(at(4) / 65535.0, at(6) / 65535.0),
            color: Color32::from_rgba_premultiplied(v[8], v[9], v[10], v[11]),
        }
    }));
    let raw_indices = r.take(n_indices.checked_mul(index_width)?)?;
    match index_width {
        2 => mesh.indices.extend(
            raw_indices.chunks_exact(2).map(|i| u32::from(u16::from_le_bytes([i[0], i[1]]))),
        ),
        4 => mesh.indices.extend(
            raw_indices.chunks_exact(4).map(|i| u32::from_le_bytes([i[0], i[1], i[2], i[3]])),
        ),
        _ => return None,
    }
    if !n_indices.is_multiple_of(3) || !mesh.is_valid() || !r.0.is_empty() {
        return None;
    }
    Some(Body {
        clip,
        texture,
        mesh,
        placed: None,
    })
}

impl Screen {
    fn apply(&mut self, ctx: &egui::Context, id: u64, mut data: &[u8]) -> Option<()> {
        while !data.is_empty() {
            let mut r = Reader(data);
            let n = r.u32()? as usize;
            let msg = r.take(n)?;
            data = r.0;
            let mut m = Reader(msg);
            match m.u8()? {
                MSG_FRAME => self.apply_frame(m)?,
                MSG_TEXTURE => self.apply_texture(ctx, id, m)?,
                MSG_RETIRE => {
                    let mut live = HashSet::new();
                    for _ in 0..m.u32()? {
                        live.insert(m.u32()?);
                    }
                    self.textures.retain(|key, _| live.contains(key));
                }
                _ => return None,
            }
        }
        Some(())
    }

    fn apply_frame(&mut self, mut m: Reader<'_>) -> Option<()> {
        let _ppp = m.f32()?;
        let size_px = vec2(m.f32()?, m.f32()?);
        if !(size_px.x >= 1.0 && size_px.y >= 1.0 && size_px.is_finite()) {
            return None;
        }
        let n = m.u32()? as usize;
        let order: Vec<u64> = m
            .take(n.checked_mul(8)?)?
            .chunks_exact(8)
            .filter_map(|h| h.try_into().ok().map(u64::from_le_bytes))
            .collect();
        for _ in 0..m.u32()? {
            let hash = m.u64()?;
            let len = m.u32()? as usize;
            self.bodies.insert(hash, read_body(m.take(len)?)?);
        }
        if order.iter().any(|h| !self.bodies.contains_key(h)) {
            return None;
        }
        let drawn: HashSet<u64> = order.iter().copied().collect();
        self.bodies.retain(|h, _| drawn.contains(h));
        self.size_px = size_px;
        self.order = order;
        Some(())
    }

    fn apply_texture(&mut self, ctx: &egui::Context, id: u64, mut m: Reader<'_>) -> Option<()> {
        let key = m.u32()?;
        let mut dim = || m.u32().map(|v| v as usize);
        let (full_w, full_h, x, y, w, h) = (dim()?, dim()?, dim()?, dim()?, dim()?, dim()?);
        let n = w.checked_mul(h)?.checked_mul(4)?;
        if m.0.len() != n || w == 0 || h == 0 {
            return None;
        }
        if x.checked_add(w)? > full_w || y.checked_add(h)? > full_h {
            return None;
        }
        // An oversized texture is refused here, since wgpu would panic on it.
        if full_w.max(full_h) > ctx.input(|i| i.max_texture_side) {
            return None;
        }
        let pixels =
            m.0.chunks_exact(4)
                .map(|p| Color32::from_rgba_premultiplied(p[0], p[1], p[2], p[3]))
                .collect();
        let image = ColorImage::new([w, h], pixels);
        let whole = (w, h) == (full_w, full_h);
        match self.textures.get_mut(&key) {
            Some(tex) if whole => tex.set(image, TextureOptions::LINEAR),
            Some(tex) if tex.size() == [full_w, full_h] => {
                tex.set_partial([x, y], image, TextureOptions::LINEAR);
            }
            None if whole => {
                let name = format!("mesh_screen:{id}:{key}");
                self.textures.insert(key, ctx.load_texture(name, image, TextureOptions::LINEAR));
            }
            _ => return None,
        }
        Some(())
    }

    /// Paints the screen into `rect` over whatever is there.
    fn paint(&mut self, painter: &egui::Painter, rect: Rect) {
        let k = rect.size() / (self.size_px * SUBPIXELS);
        let at = |x: f32, y: f32| rect.min + vec2(x, y) * k;
        // A host paints over black, which is not part of what it sends.
        painter.with_clip_rect(rect.intersect(painter.clip_rect())).rect_filled(
            rect,
            0.0,
            Color32::BLACK,
        );
        for hash in &self.order {
            let Some(body) = self.bodies.get_mut(hash) else {
                continue;
            };
            let Some(texture) = self.textures.get(&body.texture) else {
                continue;
            };
            let c = body.clip.map(f32::from);
            let clip = Rect::from_min_max(at(c[0], c[1]), at(c[2], c[3]))
                .intersect(rect)
                .intersect(painter.clip_rect());
            if !clip.is_positive() {
                continue;
            }
            let place: Placement = (rect.min, k);
            let mesh = match &body.placed {
                Some((p, mesh)) if *p == place => mesh.clone(),
                _ => {
                    let mut mesh = body.mesh.clone();
                    mesh.texture_id = texture.id();
                    for v in &mut mesh.vertices {
                        v.pos = at(v.pos.x, v.pos.y);
                    }
                    let mesh = Arc::new(mesh);
                    body.placed = Some((place, mesh.clone()));
                    mesh
                }
            };
            painter.with_clip_rect(clip).add(egui::Shape::Mesh(mesh));
        }
    }
}

impl MeshScreens {
    /// Advances the clock and drops screens that were not drawn for long.
    /// Called once per real frame.
    pub fn tick(&mut self) {
        self.clock.advance(crate::imzero2::clock::Instant::now());
        let clock = &self.clock;
        self.entries.retain(|_, (_, touched)| !clock.is_idle(*touched));
    }

    /// Brings the screen `id` from revision `base` to `revision` with `data`,
    /// a sequence of length-prefixed messages of the mesh lane, and paints it
    /// into a rectangle of `size` points. A `base` of 0 replaces everything.
    /// `starved` says that the screen cannot get there from what it holds.
    #[allow(clippy::too_many_arguments)]
    pub fn show(
        &mut self,
        ui: &mut egui::Ui,
        ctx: &egui::Context,
        id: u64,
        size: Vec2,
        base: u64,
        revision: u64,
        opacity: f32,
        data: &[u8],
    ) -> (egui::Response, bool) {
        let touched = self.clock.touch();
        let (screen, last) = self.entries.entry(id).or_insert_with(|| (Screen::default(), touched));
        *last = touched;
        let mut starved = false;
        if screen.revision != revision && !self.read_only {
            if base == 0 && !data.is_empty() {
                *screen = Screen::default();
            }
            if screen.revision == base && !data.is_empty() {
                if screen.apply(ctx, id, data).is_some() {
                    screen.revision = revision;
                } else {
                    tracing::warn!(
                        id,
                        base,
                        revision,
                        "mesh_screen: an update does not hold together"
                    );
                    *screen = Screen::default();
                    starved = true;
                }
            } else {
                starved = true;
            }
        }
        let (rect, resp) = ui.allocate_exact_size(size, egui::Sense::hover());
        if ui.is_rect_visible(rect) {
            let mut painter = ui.painter().clone();
            if opacity < 1.0 {
                painter.multiply_opacity(opacity);
            }
            screen.paint(&painter, rect);
        }
        (resp, starved)
    }
}

#[cfg(test)]
mod tests;
