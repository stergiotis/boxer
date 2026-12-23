//! The body of an open menu, for a menu button and a context menu alike.
//!
//! egui moves a menu so that it stays on the screen, but one taller than the
//! screen has nowhere to go and its last items cannot be reached. Such a menu
//! scrolls here. One that fits is drawn without a scroll area, so nothing
//! about it changes.

use egui::accesskit::Role;
use egui::{ScrollArea, Ui};

/// The room a menu's items have on the screen: its height without the frame
/// around them.
fn room(ui: &Ui) -> f32 {
    let frame = egui::Frame::popup(ui.style()).total_margin().sum().y;
    ui.ctx().content_rect().height() - frame
}

/// Draws a menu's items in `ui`, the ui of its popup, and gives `ui` the role
/// of a menu with the rectangle that shows. Whether it has to scroll follows
/// from the height the items had the last time; a menu opened for the first
/// time is measured in the pass egui does not show.
pub fn menu_body<R>(ui: &mut Ui, add: impl FnOnce(&mut Ui) -> R) -> R {
    let key = ui.unique_id().with("imzero2_menu_height");
    let last: Option<f32> = ui.data(|d| d.get_temp(key));
    let room = room(ui);
    let (r, height) = if last.is_some_and(|h| h > room) {
        let shown = ScrollArea::vertical().max_height(room).show(ui, add);
        (shown.inner, shown.content_size.y)
    } else {
        let r = add(ui);
        (r, ui.min_rect().height())
    };
    if last != Some(height) {
        ui.data_mut(|d| d.insert_temp(key, height));
        if (height > room) != last.is_some_and(|h| h > room) {
            ui.ctx().request_repaint();
        }
    }
    super::a11y::mark_area(ui.ctx(), ui.unique_id(), Role::Menu, ui.min_rect());
    r
}

#[cfg(test)]
mod tests {
    use super::*;
    use egui::accesskit::{Node, TreeUpdate};
    use egui::{Context, Popup, Pos2, RawInput, Rect, pos2, vec2};
    use imzero2_egui::style::{apply_style_only, tokens::Density};

    const SCREEN: egui::Vec2 = vec2(800.0, 600.0);

    /// A menu of `items` buttons under a button at `at`, after a few passes.
    /// `wrapped` draws it through `menu_body`, else as egui does.
    fn open(items: usize, at: Pos2, wrapped: bool) -> (Rect, TreeUpdate) {
        let ctx = Context::default();
        apply_style_only(&ctx, Density::Standard);
        ctx.enable_accesskit();
        let mut last = None;
        for _ in 0..5 {
            let input = RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, SCREEN)),
                ..Default::default()
            };
            let mut rect = Rect::NOTHING;
            let mut out = ctx.run_ui(input, |ui| {
                let anchor = ui.put(
                    Rect::from_min_size(at, vec2(60.0, 20.0)),
                    egui::Button::new("Menu"),
                );
                let list = |ui: &mut Ui| {
                    for i in 0..items {
                        let _ = ui.button(format!("item {i}"));
                    }
                };
                rect = Popup::menu(&anchor)
                    .open(true)
                    .show(|ui| {
                        if wrapped {
                            menu_body(ui, list);
                        } else {
                            list(ui);
                        }
                    })
                    .expect("the menu is open")
                    .response
                    .rect;
            });
            out.textures_delta.clear();
            last = Some((
                rect,
                out.platform_output.accesskit_update.expect("accesskit is on"),
            ));
        }
        last.expect("a pass ran")
    }

    fn menu_node(update: &TreeUpdate) -> &Node {
        &update.nodes.iter().find(|(_, n)| n.role() == Role::Menu).expect("a menu in the tree").1
    }

    #[test]
    fn a_menu_that_fits_is_the_one_egui_draws() {
        let at = pos2(40.0, 10.0);
        assert_eq!(open(8, at, true).0, open(8, at, false).0);
    }

    #[test]
    fn a_menu_taller_than_the_screen_scrolls_inside_it() {
        for at in [pos2(40.0, 0.0), pos2(40.0, 300.0), pos2(40.0, 580.0)] {
            let (rect, update) = open(100, at, true);
            assert!(
                rect.top() >= 0.0 && rect.bottom() <= SCREEN.y,
                "{rect:?} for a button at {at:?}"
            );
            let b = menu_node(&update).bounds().expect("bounds");
            assert!(
                b.y0 >= 0.0 && b.y1 <= f64::from(SCREEN.y),
                "the node is at {b:?}"
            );
            assert!(
                b.height() > 0.9 * f64::from(SCREEN.y),
                "the menu uses the height there is"
            );
        }
        // Without it the end of the menu is off the screen.
        assert!(open(100, pos2(40.0, 0.0), false).0.height() > SCREEN.y);
    }
}
