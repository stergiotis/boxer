//! The painter lane's geometry budget and its batched meshes (ADR-0338).
//!
//! egui-wgpu uploads a frame's tessellated vertices into one GPU buffer and
//! grows it by doubling. A buffer past the device's `max_buffer_size` is a
//! wgpu validation error, which wgpu treats as fatal — so a frame with enough
//! geometry takes the whole host down rather than drawing slowly. The budget
//! here keeps the painter lane under the line: every `PaintCmd` is estimated
//! before it is realized, and a command that would cross the budget is cut
//! short (a batch) or skipped (anything else) and counted.
//!
//! The estimates follow epaint's own tessellation closely enough to bound it
//! — they are not exact, and do not need to be: the budget leaves a quarter of
//! the half-buffer to the widgets egui draws itself, which this does not see.

use super::PaintCmd;

/// wgpu's default `max_buffer_size` (256 MiB): the limit a device has unless
/// the host asked the adapter for more.
pub const DEFAULT_MAX_BUFFER_SIZE: u64 = 256 << 20;

const VERTEX_BYTES: u64 = std::mem::size_of::<egui::epaint::Vertex>() as u64;

/// The painter lane's vertex budget on a device whose largest buffer is
/// `max_buffer_size` bytes: half of it, because a doubling growth from just
/// under half overshoots, and three quarters of that half.
pub fn paint_vertex_budget_for(max_buffer_size: u64) -> u64 {
    max_buffer_size / 2 / VERTEX_BYTES / 4 * 3
}

/// The path points epaint lays a circle of `radius` out with (the cutoffs of
/// `Path::add_circle`).
fn epaint_circle_points(radius: f32) -> u64 {
    if radius <= 2.0 {
        8
    } else if radius <= 5.0 {
        16
    } else if radius < 18.0 {
        32
    } else if radius < 50.0 {
        64
    } else {
        128
    }
}

/// A feathered convex fill of `points` path points: an inner and an outer
/// ring.
fn feathered_fill(points: u64) -> u64 {
    2 * points
}

/// A feathered closed stroke of `points` path points: up to four rings.
fn feathered_stroke(points: u64) -> u64 {
    4 * points
}

/// A feathered line segment.
const LINE_VERTICES: u64 = 8;

impl PaintCmd {
    /// The command's items and the vertices each costs. A batch (markers,
    /// segments, triangles, rects) reports its length so an over-budget batch
    /// can be cut short rather than dropped; everything else is one item.
    pub(crate) fn budget_items(&self) -> (usize, u64) {
        match self {
            Self::CircleFilled { radius, .. } => (1, feathered_fill(epaint_circle_points(*radius))),
            Self::CircleStroke { radius, .. } => {
                (1, feathered_stroke(epaint_circle_points(*radius)))
            }
            Self::RectFilled { rounding, .. } => (
                1,
                if *rounding > 0.0 {
                    feathered_fill(4 * 8)
                } else {
                    8
                },
            ),
            Self::RectStroke { rounding, .. } => (
                1,
                if *rounding > 0.0 {
                    feathered_stroke(4 * 8)
                } else {
                    16
                },
            ),
            Self::Line { .. } => (1, LINE_VERTICES),
            Self::DashedLine {
                from_x,
                from_y,
                to_x,
                to_y,
                dash_len,
                gap_len,
                ..
            } => {
                let len = (to_x - from_x).hypot(to_y - from_y);
                let period = (dash_len + gap_len).max(1.0);
                let dashes = (len / period).ceil();
                let dashes = if dashes.is_finite() {
                    dashes.max(1.0) as u64
                } else {
                    1
                };
                (1, dashes * LINE_VERTICES)
            }
            Self::Arrow { .. } => (1, 3 * LINE_VERTICES),
            Self::Text { text, .. } => (1, 4 * text.chars().count() as u64),
            Self::Polyline { points, .. } => (1, 4 * points.len() as u64),
            Self::PolygonFilled {
                points,
                stroke,
                concave,
                ..
            } => {
                let p = points.len() as u64;
                let fill = if *concave { p } else { feathered_fill(p) };
                let outline = if stroke.width > 0.0 {
                    feathered_stroke(p)
                } else {
                    0
                };
                (1, fill + outline)
            }
            Self::EllipseFilled { rx, ry, .. } => {
                (1, feathered_fill(epaint_circle_points(rx.max(*ry))))
            }
            Self::EllipseStroke { rx, ry, .. } => {
                (1, feathered_stroke(epaint_circle_points(rx.max(*ry))))
            }
            // epaint flattens a cubic to a tolerance; a long curve on a large
            // canvas stays well under this many points.
            Self::CubicBezier { .. } => (1, 4 * 64),
            Self::SenseRegion { .. }
            | Self::HitRegion { .. }
            | Self::ClipPush { .. }
            | Self::ClipPop => (0, 0),
            Self::Markers {
                xs,
                ys,
                shape,
                radius,
                color,
                mesh,
                outline,
                ..
            } => {
                let n = xs.len().min(ys.len());
                let per = match shape {
                    1..=6 => 8,
                    7..=9 => 3 * LINE_VERTICES,
                    _ => {
                        let ringed = outline.width > 0.0 && outline.color.a() > 0;
                        if *mesh {
                            disc_mesh_vertices(*radius, outline.width, ringed, color.a() > 0) as u64
                        } else {
                            let pts = epaint_circle_points(*radius);
                            feathered_fill(pts) + if ringed { feathered_stroke(pts) } else { 0 }
                        }
                    }
                };
                (n, per)
            }
            Self::RectsFilled {
                min_xs,
                min_ys,
                max_xs,
                max_ys,
                cols,
            } => (
                min_xs.len().min(min_ys.len()).min(max_xs.len()).min(max_ys.len()).min(cols.len()),
                8,
            ),
            Self::Segments {
                x0s,
                y0s,
                x1s,
                y1s,
                cols,
                tessellated,
                feathered,
                ..
            } => (
                x0s.len().min(y0s.len()).min(x1s.len()).min(y1s.len()).min(cols.len()),
                if *tessellated {
                    LINE_VERTICES
                } else if *feathered {
                    FEATHERED_SEGMENT_VERTICES
                } else {
                    4
                },
            ),
            Self::Triangles {
                xs,
                ys,
                cols,
                feathered,
            } => (
                triangle_count(xs, ys, cols),
                if *feathered {
                    FEATHERED_TRIANGLE_VERTICES
                } else {
                    3
                },
            ),
            Self::Image { .. } => (1, 4),
        }
    }

    /// Whether a budget cut can shorten this command to its first k items.
    pub(crate) fn is_batch(&self) -> bool {
        matches!(
            self,
            Self::Markers { .. }
                | Self::RectsFilled { .. }
                | Self::Segments { .. }
                | Self::Triangles { .. }
        )
    }
}

pub(crate) fn triangle_count(xs: &[f32], ys: &[f32], cols: &[u32]) -> usize {
    (xs.len() / 3).min(ys.len() / 3).min(cols.len())
}

/// Segments around one mesh disc of `radius` pixels: about one per 2.5 px of
/// circumference, from a hexagon up. epaint's sixteen-point floor is for a
/// feathered path; a fan this small reads as round.
pub(crate) fn disc_segments(radius: f32) -> usize {
    let n = (radius.max(0.0) * std::f32::consts::TAU / 2.5).ceil();
    if n.is_finite() {
        (n as usize).clamp(6, 64)
    } else {
        6
    }
}

/// The unit circle at every segment count `disc_segments` can return,
/// computed once: a batch of discs costs no trigonometry per vertex.
fn unit_circle(n: usize) -> &'static [(f32, f32)] {
    static TABLES: std::sync::OnceLock<Vec<Vec<(f32, f32)>>> = std::sync::OnceLock::new();
    let tables = TABLES.get_or_init(|| {
        (0..=64)
            .map(|n| {
                (0..n)
                    .map(|k| {
                        let (s, c) = (k as f32 * std::f32::consts::TAU / n as f32).sin_cos();
                        (c, s)
                    })
                    .collect()
            })
            .collect()
    });
    &tables[n.min(64)]
}

/// The vertices `push_disc` adds for one disc. A disc with no fill (a ring
/// marker) has no fan.
pub(crate) fn disc_mesh_vertices(
    radius: f32,
    outline_width: f32,
    ringed: bool,
    filled: bool,
) -> usize {
    let n = disc_segments(if ringed {
        radius + outline_width / 2.0
    } else {
        radius
    });
    match (filled, ringed) {
        (true, true) => 1 + 4 * n,
        (true, false) => 1 + 2 * n,
        (false, true) => 3 * n,
        (false, false) => 0,
    }
}

/// Appends one disc to `mesh`: a fan to the fill's edge, the outline as a
/// ring centred on the radius when `outline` has width and colour, and a
/// one-pixel feather outside the outermost edge — the only antialiased edge,
/// which is the one against the background. A transparent fill draws the ring
/// alone, which is how a batch of ring markers costs no fans.
pub(crate) fn push_disc(
    mesh: &mut egui::Mesh,
    center: egui::Pos2,
    radius: f32,
    fill: egui::Color32,
    outline: egui::Stroke,
) {
    if !(center.x.is_finite() && center.y.is_finite() && radius.is_finite()) || radius <= 0.0 {
        return;
    }
    let ringed = outline.width > 0.0 && outline.color.a() > 0;
    let filled = fill.a() > 0;
    if !filled && !ringed {
        return;
    }
    // `edge` is the disc's visible boundary; the feather straddles it, half a
    // pixel either side, as epaint's does.
    let edge = if ringed {
        radius + outline.width / 2.0
    } else {
        radius
    };
    let fill_r = if ringed {
        (radius - outline.width / 2.0).max(0.0)
    } else {
        (radius - 0.5).max(0.0)
    };
    let solid_r = (edge - 0.5).max(fill_r);
    let feather_r = edge + 0.5;
    let n = disc_segments(edge);
    let unit = unit_circle(n);
    let base = mesh.vertices.len() as u32;
    let ring = |mesh: &mut egui::Mesh, r: f32, col: egui::Color32| {
        for &(c, s) in unit {
            mesh.colored_vertex(egui::Pos2::new(center.x + r * c, center.y + r * s), col);
        }
    };
    let n32 = n as u32;
    let strip = |mesh: &mut egui::Mesh, inner: u32, outer: u32| {
        for k in 0..n32 {
            let k1 = (k + 1) % n32;
            mesh.add_triangle(inner + k, outer + k, outer + k1);
            mesh.add_triangle(inner + k, outer + k1, inner + k1);
        }
    };
    let mut outermost = base + 1;
    if filled {
        // The fan to the fill's edge.
        mesh.colored_vertex(center, fill);
        ring(mesh, fill_r, fill);
        for k in 0..n32 {
            mesh.add_triangle(base, base + 1 + k, base + 1 + (k + 1) % n32);
        }
    }
    if ringed {
        // The outline, starting at the fill's edge in its own colour, so the
        // boundary between fill and outline is sharp. With no fill its inner
        // edge is unfeathered: a ring marker is a hairline, where that does
        // not show.
        let r1 = mesh.vertices.len() as u32;
        ring(mesh, fill_r, outline.color);
        let r2 = r1 + n32;
        ring(mesh, solid_r, outline.color);
        strip(mesh, r1, r2);
        outermost = r2;
    }
    // The feather: the outermost colour fading to nothing over a pixel.
    let feather = mesh.vertices.len() as u32;
    ring(mesh, feather_r, egui::Color32::TRANSPARENT);
    strip(mesh, outermost, feather);
}

/// Appends the first `limit` triangles of a `paintTriangles` batch to `mesh`,
/// skipping any with a non-finite corner.
pub(crate) fn push_triangles(
    mesh: &mut egui::Mesh,
    origin: egui::Pos2,
    xs: &[f32],
    ys: &[f32],
    cols: &[u32],
    limit: usize,
    color: impl Fn(u32) -> egui::Color32,
) {
    let n = triangle_count(xs, ys, cols).min(limit);
    mesh.vertices.reserve(3 * n);
    mesh.indices.reserve(3 * n);
    for ((tx, ty), &c) in xs.chunks_exact(3).zip(ys.chunks_exact(3)).zip(cols).take(n) {
        let corners = [(tx[0], ty[0]), (tx[1], ty[1]), (tx[2], ty[2])];
        if corners.iter().any(|(x, y)| !x.is_finite() || !y.is_finite()) {
            continue;
        }
        let col = color(c);
        let base = mesh.vertices.len() as u32;
        for (x, y) in corners {
            mesh.colored_vertex(egui::Pos2::new(origin.x + x, origin.y + y), col);
        }
        mesh.add_triangle(base, base + 1, base + 2);
    }
}

/// Vertices of one feathered segment: four rows across the stroke, at both
/// ends. A stroke thinner than the feather has three rows; the estimate
/// charges it the same.
pub(crate) const FEATHERED_SEGMENT_VERTICES: u64 = 8;

/// Vertices of one feathered triangle: the triangle drawn in, and its
/// outline drawn out, by half the feather.
pub(crate) const FEATHERED_TRIANGLE_VERTICES: u64 = 6;

/// Appends a batch of segments to `mesh` with their long sides feathered:
/// the stroke's colour holds over `width - feather` and fades to nothing
/// over `feather` on either side, as an epaint line does, so the ink across
/// the stroke adds up to `width` wherever the stroke lies on the pixel grid.
/// A stroke no wider than the feather is drawn one feather wide and fainter
/// in proportion. The ends are cut square and not feathered. A segment
/// without a direction, or with a coordinate that is not finite, is skipped.
pub(crate) fn push_segments_feathered(
    mesh: &mut egui::Mesh,
    origin: egui::Pos2,
    (x0s, y0s, x1s, y1s): (&[f32], &[f32], &[f32], &[f32]),
    cols: &[u32],
    width: f32,
    feather: f32,
    color: impl Fn(u32) -> egui::Color32,
) {
    let n = x0s.len().min(y0s.len()).min(x1s.len()).min(y1s.len()).min(cols.len());
    let width = width.max(0.0);
    if width <= 0.0 || feather <= 0.0 {
        return;
    }
    let thin = width <= feather;
    mesh.vertices.reserve(FEATHERED_SEGMENT_VERTICES as usize * n);
    mesh.indices.reserve(18 * n);
    let clear = egui::Color32::TRANSPARENT;
    for k in 0..n {
        let dx = x1s[k] - x0s[k];
        let dy = y1s[k] - y0s[k];
        let len = dx.hypot(dy);
        // NaN is not finite, so this skips it as well.
        if !len.is_finite() || len <= 0.0 {
            continue;
        }
        let (nx, ny) = (-dy / len, dx / len);
        let a = egui::Pos2::new(origin.x + x0s[k], origin.y + y0s[k]);
        let b = egui::Pos2::new(origin.x + x1s[k], origin.y + y1s[k]);
        let col = color(cols[k]);
        let base = mesh.vertices.len() as u32;
        // Rows across the stroke, each a vertex at a and one at b.
        let row = |mesh: &mut egui::Mesh, off: f32, c: egui::Color32| {
            let d = egui::vec2(nx * off, ny * off);
            mesh.colored_vertex(a + d, c);
            mesh.colored_vertex(b + d, c);
        };
        let rows = if thin {
            // The centre carries the stroke's share of a pixel.
            row(mesh, feather, clear);
            row(mesh, 0.0, col.gamma_multiply(width / feather));
            row(mesh, -feather, clear);
            3
        } else {
            let inner = 0.5 * (width - feather);
            let outer = 0.5 * (width + feather);
            row(mesh, outer, clear);
            row(mesh, inner, col);
            row(mesh, -inner, col);
            row(mesh, -outer, clear);
            4
        };
        for r in 0..rows - 1 {
            let i = base + 2 * r;
            mesh.add_triangle(i, i + 1, i + 3);
            mesh.add_triangle(i, i + 3, i + 2);
        }
    }
}

/// Appends the first `limit` triangles of a `paintTriangles` batch to `mesh`
/// with a fringe: each triangle is drawn in by half of `feather` in its
/// colour, and a strip from there out to half of `feather` beyond its outline
/// fades to nothing. A triangle with a corner that is not finite, or without
/// area, is skipped. A corner sharper than the fringe can follow is drawn
/// out no further than four fringes.
pub(crate) fn push_triangles_feathered(
    mesh: &mut egui::Mesh,
    origin: egui::Pos2,
    (xs, ys): (&[f32], &[f32]),
    cols: &[u32],
    limit: usize,
    feather: f32,
    color: impl Fn(u32) -> egui::Color32,
) {
    let n = triangle_count(xs, ys, cols).min(limit);
    mesh.vertices.reserve(FEATHERED_TRIANGLE_VERTICES as usize * n);
    mesh.indices.reserve(21 * n);
    let half = 0.5 * feather;
    for ((tx, ty), &c) in xs.chunks_exact(3).zip(ys.chunks_exact(3)).zip(cols).take(n) {
        if tx.iter().chain(ty.iter()).any(|v| !v.is_finite()) {
            continue;
        }
        let mut p = [
            egui::pos2(origin.x + tx[0], origin.y + ty[0]),
            egui::pos2(origin.x + tx[1], origin.y + ty[1]),
            egui::pos2(origin.x + tx[2], origin.y + ty[2]),
        ];
        let area2 = (p[1].x - p[0].x) * (p[2].y - p[0].y) - (p[2].x - p[0].x) * (p[1].y - p[0].y);
        if area2 == 0.0 || !area2.is_finite() {
            continue;
        }
        // One winding, so that an edge's normal points out of the triangle.
        if area2 < 0.0 {
            p.swap(1, 2);
        }
        // The outward unit normal of the edge leaving corner i.
        let mut normal = [egui::Vec2::ZERO; 3];
        for i in 0..3 {
            let e = p[(i + 1) % 3] - p[i];
            let l = e.length();
            if l <= 0.0 {
                normal[i] = egui::Vec2::ZERO;
            } else {
                normal[i] = egui::vec2(e.y, -e.x) / l;
            }
        }
        // A triangle smaller than the fringe keeps a solid core: the fringe
        // narrows to what its inscribed circle has room for.
        let perimeter = (p[1] - p[0]).length() + (p[2] - p[1]).length() + (p[0] - p[2]).length();
        let half = half.min(0.5 * area2.abs() / perimeter);
        let col = color(c);
        let base = mesh.vertices.len() as u32;
        for i in 0..3 {
            // The corner's miter: along it, both edges move by one unit.
            let (n_in, n_out) = (normal[(i + 2) % 3], normal[i]);
            let m = (n_in + n_out) / (1.0 + n_in.dot(n_out)).max(0.125);
            let m = if m.length() > 4.0 {
                m.normalized() * 4.0
            } else {
                m
            };
            mesh.colored_vertex(p[i] - m * half, col);
            mesh.colored_vertex(p[i] + m * half, egui::Color32::TRANSPARENT);
        }
        mesh.add_triangle(base, base + 2, base + 4);
        for i in 0..3u32 {
            let (a, b) = (base + 2 * i, base + 2 * ((i + 1) % 3));
            mesh.add_triangle(a, a + 1, b + 1);
            mesh.add_triangle(a, b + 1, b);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_feathered_segment_spends_its_width_in_ink_whatever_its_width() {
        // Across the stroke the colour's alpha, integrated, is the width:
        // full over width - feather and a ramp of half a feather's worth on
        // either side; under a feather, a triangle of height width / feather.
        for width in [0.4_f32, 1.0, 1.5, 4.0] {
            let mut mesh = egui::Mesh::default();
            push_segments_feathered(
                &mut mesh,
                egui::Pos2::ZERO,
                (&[0.0], &[0.0], &[10.0], &[0.0]),
                &[0xffff_ffff],
                width,
                1.0,
                |_| egui::Color32::WHITE,
            );
            // The rows at the segment's start, by their offset across it.
            let mut rows: Vec<(f32, f32)> = mesh
                .vertices
                .iter()
                .filter(|v| v.pos.x == 0.0)
                .map(|v| (v.pos.y, f32::from(v.color.a()) / 255.0))
                .collect();
            rows.sort_by(|a, b| a.0.total_cmp(&b.0));
            let ink: f32 =
                rows.windows(2).map(|w| (w[1].0 - w[0].0) * 0.5 * (w[0].1 + w[1].1)).sum();
            assert!((ink - width).abs() < 0.02, "width {width}: ink {ink}");
            assert!(mesh.vertices.len() as u64 <= FEATHERED_SEGMENT_VERTICES);
            assert_eq!(rows.first().map(|r| r.1), Some(0.0));
            assert_eq!(rows.last().map(|r| r.1), Some(0.0));
        }
    }

    #[test]
    fn a_feathered_triangle_is_its_outline_moved_half_a_feather_each_way() {
        for (xs, ys) in [
            ([0.0, 10.0, 0.0], [0.0, 0.0, 10.0]),
            ([0.0, 0.0, 10.0], [0.0, 10.0, 0.0]),
        ] {
            let mut mesh = egui::Mesh::default();
            push_triangles_feathered(
                &mut mesh,
                egui::Pos2::ZERO,
                (&xs, &ys),
                &[0],
                usize::MAX,
                1.0,
                |_| egui::Color32::WHITE,
            );
            assert_eq!(mesh.vertices.len() as u64, FEATHERED_TRIANGLE_VERTICES);
            assert_eq!(mesh.indices.len(), 21);
            // The right angle at the origin: its solid corner sits half a
            // pixel inside both legs and its clear one half a pixel outside.
            let solid = mesh.vertices[0];
            let clear = mesh.vertices[1];
            assert!((solid.pos.x - 0.5).abs() < 1e-4 && (solid.pos.y - 0.5).abs() < 1e-4);
            assert!((clear.pos.x + 0.5).abs() < 1e-4 && (clear.pos.y + 0.5).abs() < 1e-4);
            assert_eq!(solid.color, egui::Color32::WHITE);
            assert_eq!(clear.color, egui::Color32::TRANSPARENT);
        }
    }

    #[test]
    fn feathered_batches_skip_what_has_no_shape() {
        let mut mesh = egui::Mesh::default();
        push_segments_feathered(
            &mut mesh,
            egui::Pos2::ZERO,
            (&[0.0, f32::NAN], &[0.0, 0.0], &[0.0, 1.0], &[0.0, 1.0]),
            &[0, 0],
            1.5,
            1.0,
            |_| egui::Color32::WHITE,
        );
        push_triangles_feathered(
            &mut mesh,
            egui::Pos2::ZERO,
            (
                &[0.0, 1.0, 2.0, 0.0, f32::NAN, 0.0],
                &[0.0, 0.0, 0.0, 0.0, 1.0, 1.0],
            ),
            &[0, 0],
            usize::MAX,
            1.0,
            |_| egui::Color32::WHITE,
        );
        assert!(mesh.vertices.is_empty() && mesh.indices.is_empty());
    }

    #[test]
    fn budget_is_half_the_buffer_less_a_quarter() {
        // 256 MiB / 2 / 20 B = 6.7 M vertices; three quarters of that.
        assert_eq!(paint_vertex_budget_for(DEFAULT_MAX_BUFFER_SIZE), 5_033_163);
    }

    #[test]
    fn disc_vertex_count_matches_the_estimate() {
        for fill in [egui::Color32::RED, egui::Color32::TRANSPARENT] {
            for (r, w) in [(1.0, 0.0), (5.0, 1.5), (5.0, 0.0), (40.0, 2.0)] {
                let mut mesh = egui::Mesh::default();
                let stroke = egui::Stroke::new(w, egui::Color32::WHITE);
                push_disc(&mut mesh, egui::Pos2::new(10.0, 10.0), r, fill, stroke);
                let want = disc_mesh_vertices(r, w, w > 0.0, fill.a() > 0);
                assert_eq!(mesh.vertices.len(), want, "r={r} w={w} fill={fill:?}");
                assert!(mesh.is_valid());
            }
        }
    }

    #[test]
    fn a_small_mesh_disc_is_cheaper_than_the_feathered_shapes() {
        let mesh = disc_mesh_vertices(5.0, 1.5, true, true) as u64;
        let shapes =
            feathered_fill(epaint_circle_points(5.0)) + feathered_stroke(epaint_circle_points(5.0));
        assert!(mesh * 3 < shapes * 2, "mesh {mesh} vs shapes {shapes}");
    }

    #[test]
    fn triangles_skip_non_finite_corners_and_honour_the_limit() {
        let xs = [0.0, 1.0, 0.0, f32::NAN, 1.0, 0.0, 0.0, 1.0, 0.0];
        let ys = [0.0, 0.0, 1.0, 0.0, 0.0, 1.0, 0.0, 0.0, 1.0];
        let cols = [0xff0000ff, 0x00ff00ff, 0x0000ffff];
        let mut mesh = egui::Mesh::default();
        push_triangles(&mut mesh, egui::Pos2::ZERO, &xs, &ys, &cols, 2, |_| {
            egui::Color32::WHITE
        });
        assert_eq!(
            mesh.indices.len(),
            3,
            "the second is non-finite, the third past the limit"
        );
    }
}
