//! Keeps one place of a scrolled content where it is on screen while what
//! stands above it changes height.
//!
//! A height is known once the content is laid out, so a caller that measures
//! it and then scrolls shows at least one pass with everything below moved.
//! [`keep_place`] is called where the place is laid out, in the pass whose
//! layout moved it: what was painted above is moved instead, the layout goes
//! on where the place was, and the scroll offset that makes this the real
//! position is asked for at the end of the same pass ([`settle`]).

use std::collections::HashMap;

use egui::emath::TSTransform;
use egui::layers::ShapeIdx;
use egui::{Id, Rect, Ui, vec2};

/// A move smaller than this is let be, and added to the next. A table rounds
/// its height to where it stands, so a scroll by the point it grew by takes
/// the point back, and correcting that too would never end.
const SLACK: f32 = 1.5;

#[derive(Clone, Default)]
struct Places {
    pass: u64,
    /// The first shape of this pass that belongs to the content.
    start: Option<ShapeIdx>,
    /// What this pass was corrected by so far.
    applied: f32,
    /// The part of it [`settle`] has not asked the scroll area for yet.
    owed: f32,
    /// The places' tops within the content, in the pass before and in this.
    before: HashMap<u64, f32>,
    now: HashMap<u64, f32>,
}

/// Marks the cursor of `ui`, the content of a scroll area, as the top of
/// `slot`. With `keep`, that top stays where it was on screen in the pass
/// before, whatever was laid out above it since. Every slot that may be kept
/// later is marked in each pass; one at most is kept in a pass.
///
/// The scroll area has to call [`settle`] once its content is laid out.
///
/// What is above it takes one pass to accept input at its new position.
pub fn keep_place(ui: &mut Ui, slot: u64, keep: bool) {
    let ctx = ui.ctx().clone();
    let pass = ctx.cumulative_pass_nr();
    let key = places_id(ui);
    let mut st: Places = ctx.data_mut(|d| d.get_temp(key)).unwrap_or_default();
    if st.pass != pass || st.start.is_none() {
        st.before = if st.pass + 1 == pass {
            std::mem::take(&mut st.now)
        } else {
            HashMap::new()
        };
        st.now = HashMap::new();
        st.pass = pass;
        st.applied = 0.0;
        st.owed = 0.0;
        st.start = Some(ctx.graphics_mut(|g| g.entry(ui.layer_id()).next_idx()));
    }
    let mut top = ui.cursor().top() - ui.min_rect().top() + st.applied;
    if let (true, Some(&before)) = (keep, st.before.get(&slot)) {
        let delta = top - before;
        if delta.abs() < SLACK {
            top = before;
        } else {
            move_painted(ui, st.start.unwrap_or(ShapeIdx(0)), -delta);
            // The offset is bounded by this pass's content, which has not
            // grown yet: it has to reach what the view will show.
            let clip = ui.clip_rect();
            let reach = Rect::from_min_max(
                ui.min_rect().min,
                egui::pos2(ui.min_rect().min.x, clip.bottom() + delta),
            );
            if delta > 0.0 {
                ui.expand_to_include_rect(reach);
            }
            ui.add_space(-delta);
            st.applied += delta;
            st.owed += delta;
            ctx.request_repaint();
        }
    }
    st.now.insert(slot, top);
    ctx.data_mut(|d| d.insert_temp(key, st));
}

fn places_id(ui: &Ui) -> Id {
    ui.id().with("imzero2_keep_place")
}

/// Has the scroll area whose content `ui` is scroll by what [`keep_place`]
/// corrected the pass by. Called when the content is laid out and not where the
/// place is: egui gives a scroll by a delta to the next scroll area that ends,
/// and a table laid out under the place is one.
pub fn settle(ui: &Ui) {
    let pass = ui.ctx().cumulative_pass_nr();
    let key = places_id(ui);
    let Some(mut st) = ui.ctx().data(|d| d.get_temp::<Places>(key)) else {
        return;
    };
    if st.pass == pass && st.owed != 0.0 {
        let owed = std::mem::take(&mut st.owed);
        ui.ctx().data_mut(|d| d.insert_temp(key, st));
        ui.scroll_with_delta_animation(vec2(0.0, -owed), egui::style::ScrollAnimation::none());
    }
}

/// Moves what `ui`'s layer has painted since `start` by `dy`, inside the clip
/// it was painted with.
fn move_painted(ui: &Ui, start: ShapeIdx, dy: f32) {
    let by = TSTransform::from_translation(vec2(0.0, dy));
    ui.ctx().graphics_mut(|g| {
        let list = g.entry(ui.layer_id());
        for i in start.0..list.next_idx().0 {
            list.mutate_shape(ShapeIdx(i), |s| s.shape.transform(by));
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use egui::{Context, Pos2, RawInput, ScrollArea, Sense, Shape};

    const VIEW: f32 = 200.0;

    /// Draws cells of `heights` in a scroll area and returns the painted top
    /// of each in the pass, as the output has it.
    fn pass(
        ctx: &Context,
        heights: &[(u64, f32)],
        keep: u64,
        scroll: Option<f32>,
    ) -> HashMap<u64, f32> {
        let input = RawInput {
            screen_rect: Some(Rect::from_min_size(Pos2::ZERO, vec2(300.0, VIEW))),
            ..Default::default()
        };
        let mut out = ctx.run_ui(input, |ui| {
            let mut area = ScrollArea::vertical().animated(false).auto_shrink(false);
            if let Some(y) = scroll {
                area = area.vertical_scroll_offset(y);
            }
            area.show(ui, |ui| {
                ui.spacing_mut().item_spacing = egui::Vec2::ZERO;
                for &(slot, h) in heights {
                    keep_place(ui, slot, slot == keep);
                    let (r, _) = ui.allocate_exact_size(vec2(100.0, h), Sense::hover());
                    // The slot is told from the others by its width.
                    let mark = Rect::from_min_size(r.min, vec2(slot as f32, h));
                    ui.ctx()
                        .layer_painter(ui.layer_id())
                        .with_clip_rect(Rect::EVERYTHING)
                        .add(Shape::rect_filled(mark, 0.0, egui::Color32::RED));
                }
                settle(ui);
            });
        });
        out.textures_delta.clear();
        out.shapes
            .iter()
            .filter_map(|s| match &s.shape {
                Shape::Rect(r) if r.fill == egui::Color32::RED => {
                    Some((r.rect.width().round() as u64, r.rect.top()))
                }
                _ => None,
            })
            .collect()
    }

    fn cells(second: f32) -> Vec<(u64, f32)> {
        vec![(1, 300.0), (2, second), (3, 50.0), (4, 900.0)]
    }

    #[test]
    fn the_kept_place_stays_in_the_pass_that_moves_it_and_after() {
        let ctx = Context::default();
        pass(&ctx, &cells(80.0), 3, Some(290.0));
        let was = pass(&ctx, &cells(80.0), 3, None);
        for grown in [108.0, 108.0, 108.0, 60.0, 60.0] {
            let now = pass(&ctx, &cells(grown), 3, None);
            assert_eq!(now[&3], was[&3], "the kept cell");
            assert_eq!(now[&4], was[&4], "what is under it");
            assert_eq!(now[&2] + grown, now[&3], "what is above it ends at it");
        }
    }

    #[test]
    fn a_cell_put_in_above_moves_nothing_kept() {
        let ctx = Context::default();
        pass(&ctx, &cells(80.0), 3, Some(290.0));
        let was = pass(&ctx, &cells(80.0), 3, None);
        let mut more = cells(80.0);
        more.insert(1, (9, 45.0));
        for _ in 0..3 {
            assert_eq!(pass(&ctx, &more, 3, None)[&3], was[&3]);
        }
    }

    #[test]
    fn at_the_end_of_the_content_the_place_is_kept_too() {
        let ctx = Context::default();
        let end = |h: f32| vec![(1, 600.0), (2, h), (3, 50.0)];
        pass(&ctx, &end(80.0), 3, Some(530.0));
        let was = pass(&ctx, &end(80.0), 3, None);
        for _ in 0..3 {
            assert_eq!(pass(&ctx, &end(120.0), 3, None)[&3], was[&3]);
        }
    }

    #[test]
    fn a_scroll_is_not_undone_and_another_cell_may_be_kept_next() {
        let ctx = Context::default();
        pass(&ctx, &cells(80.0), 3, Some(290.0));
        let was = pass(&ctx, &cells(80.0), 3, None);
        let scrolled = pass(&ctx, &cells(80.0), 3, Some(300.0));
        assert_eq!(scrolled[&3], was[&3] - 10.0);
        pass(&ctx, &cells(110.0), 3, None);
        let next = pass(&ctx, &cells(110.0), 4, None);
        assert_eq!(next[&4], scrolled[&4]);
    }

    /// A scroll area laid out under the kept place, a table say, is not
    /// scrolled in the page's stead.
    #[test]
    fn a_scroll_area_under_the_place_keeps_its_offset() {
        let ctx = Context::default();
        let run = |above: f32, scroll: Option<f32>| {
            let input = RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, vec2(300.0, VIEW))),
                ..Default::default()
            };
            let (mut top, mut page, mut table) = (0.0, 0.0, 0.0);
            let mut out = ctx.run_ui(input, |ui| {
                let mut area = ScrollArea::vertical().animated(false).auto_shrink(false);
                if let Some(y) = scroll {
                    area = area.vertical_scroll_offset(y);
                }
                let shown = area.show(ui, |ui| {
                    keep_place(ui, 1, false);
                    ui.allocate_exact_size(vec2(100.0, above), Sense::hover());
                    keep_place(ui, 2, true);
                    top = ui.cursor().top();
                    let inner =
                        ScrollArea::vertical().id_salt("table").max_height(80.0).show(ui, |ui| {
                            ui.allocate_exact_size(vec2(100.0, 900.0), Sense::hover())
                        });
                    table = inner.state.offset.y;
                    ui.allocate_exact_size(vec2(100.0, 900.0), Sense::hover());
                    settle(ui);
                });
                page = shown.state.offset.y;
            });
            out.textures_delta.clear();
            (top, page, table)
        };
        run(300.0, Some(250.0));
        let (was, page, _) = run(300.0, None);
        for _ in 0..3 {
            let (top, now, table) = run(500.0, None);
            assert_eq!(top, was, "the kept place");
            assert_eq!(table, 0.0, "the table was not scrolled");
            assert_eq!(now, page + 200.0, "the page was");
        }
    }
}
