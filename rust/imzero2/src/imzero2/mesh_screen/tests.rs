use super::*;

fn message(kind: u8, parts: &[&[u8]]) -> Vec<u8> {
    let len: usize = 1 + parts.iter().map(|p| p.len()).sum::<usize>();
    let mut out = (len as u32).to_le_bytes().to_vec();
    out.push(kind);
    for p in parts {
        out.extend_from_slice(p);
    }
    out
}

fn words(v: &[u32]) -> Vec<u8> {
    v.iter().flat_map(|w| w.to_le_bytes()).collect()
}

fn texture(key: u32) -> Vec<u8> {
    message(MSG_TEXTURE, &[&words(&[key, 1, 1, 0, 0, 1, 1]), &[255; 4]])
}

fn triangle(texture: u32, last_index: u16) -> Vec<u8> {
    let mut b = Vec::new();
    for v in [0u16, 0, 800, 800] {
        b.extend_from_slice(&v.to_le_bytes());
    }
    b.extend_from_slice(&words(&[texture, 3]));
    b.push(2);
    b.extend_from_slice(&words(&[3]));
    for (x, y) in [(0u16, 0u16), (800, 0), (0, 800)] {
        for v in [x, y, 0, 0] {
            b.extend_from_slice(&v.to_le_bytes());
        }
        b.extend_from_slice(&[10, 20, 30, 255]);
    }
    for i in [0u16, 1, last_index] {
        b.extend_from_slice(&i.to_le_bytes());
    }
    b
}

fn frame(order: &[u64], bodies: &[(u64, Vec<u8>)]) -> Vec<u8> {
    let mut b = Vec::new();
    for v in [1.0f32, 100.0, 100.0] {
        b.extend_from_slice(&v.to_le_bytes());
    }
    b.extend_from_slice(&words(&[order.len() as u32]));
    for h in order {
        b.extend_from_slice(&h.to_le_bytes());
    }
    b.extend_from_slice(&words(&[bodies.len() as u32]));
    for (h, body) in bodies {
        b.extend_from_slice(&h.to_le_bytes());
        b.extend_from_slice(&words(&[body.len() as u32]));
        b.extend_from_slice(body);
    }
    message(MSG_FRAME, &[&b])
}

#[test]
fn a_mesh_lands_in_the_rectangle_with_its_clip() {
    let ctx = egui::Context::default();
    let mut screens = MeshScreens::default();
    let data = [texture(0), frame(&[7], &[(7, triangle(0, 2))])].concat();
    let mut place = Rect::NOTHING;
    let mut out = ctx.run_ui(egui::RawInput::default(), |ui| {
        let ctx = ui.ctx().clone();
        let (resp, starved) = screens.show(ui, &ctx, 1, vec2(50.0, 50.0), 0, 1, 1.0, &data);
        assert!(!starved);
        place = resp.rect;
    });
    // No renderer takes them; egui asserts that a delta is not dropped unapplied.
    out.textures_delta.clear();
    let shapes = std::mem::take(&mut out.shapes);
    let found = shapes
        .iter()
        .find_map(|s| match &s.shape {
            egui::Shape::Mesh(m) if m.vertices.len() == 3 => Some((s.clip_rect, m.clone())),
            _ => None,
        })
        .expect("the mesh is among the frame's shapes");
    assert_eq!(found.0, place);
    assert_eq!(found.1.vertices[1].pos, place.min + vec2(50.0, 0.0));
    assert_eq!(found.1.vertices[2].pos, place.min + vec2(0.0, 50.0));
    assert_eq!(
        found.1.vertices[0].color,
        Color32::from_rgba_premultiplied(10, 20, 30, 255)
    );
}

#[test]
fn a_screen_without_the_base_revision_reports_itself_starved() {
    let ctx = egui::Context::default();
    let mut screens = MeshScreens::default();
    let full = [texture(0), frame(&[7], &[(7, triangle(0, 2))])].concat();
    let same = frame(&[7, 7], &[]);
    let mut show = |base, rev, data: &[u8]| {
        let mut starved = false;
        let mut out = ctx.run_ui(egui::RawInput::default(), |ui| {
            let ctx = ui.ctx().clone();
            starved = screens.show(ui, &ctx, 1, vec2(50.0, 50.0), base, rev, 1.0, data).1;
        });
        // No renderer takes them; egui asserts that a delta is not dropped unapplied.
        out.textures_delta.clear();
        starved
    };
    assert!(show(4, 5, &same), "nothing to build on");
    assert!(show(5, 5, &[]), "nothing held, nothing sent");
    assert!(!show(0, 5, &full));
    assert!(!show(5, 6, &same));
    assert!(!show(6, 6, &[]), "at rest");
    assert!(show(7, 8, &same), "an update was lost");
    assert!(!show(0, 8, &full), "and everything again repairs it");
}

#[test]
fn what_does_not_hold_together_is_refused() {
    let ctx = egui::Context::default();
    let good = [texture(0), frame(&[7], &[(7, triangle(0, 2))])].concat();
    for n in 1..good.len() {
        let mut s = Screen::default();
        let whole_messages = n == texture(0).len();
        assert_eq!(
            s.apply(&ctx, 1, &good[..n]).is_some(),
            whole_messages,
            "cut at {n}"
        );
    }
    let bad = [
        frame(&[7], &[(7, triangle(0, 3))]),
        frame(&[8], &[(7, triangle(0, 2))]),
        message(MSG_TEXTURE, &[&words(&[0, 1, 1, 1, 0, 1, 1]), &[255; 4]]),
        message(
            MSG_TEXTURE,
            &[
                &words(&[0, u32::MAX, 1, 0, 0, u32::MAX, u32::MAX]),
                &[255; 4],
            ],
        ),
        message(MSG_FRAME, &[&words(&[0, 0, 0, u32::MAX, 0])]),
        message(9, &[]),
    ];
    for (i, b) in bad.iter().enumerate() {
        assert!(Screen::default().apply(&ctx, 1, b).is_none(), "case {i}");
    }
}
