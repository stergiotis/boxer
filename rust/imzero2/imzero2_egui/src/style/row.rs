//! Rows of controls on one centre line.
//!
//! egui gives a horizontal layout an initial height of
//! `spacing.interact_size.y` and centres each item in the height the row has
//! by then. The IDS spacing sets that to `padding_outer`, less than a button,
//! so the centre line moved down with the first item taller than the ones
//! before it and those stayed where they were. egui reads the same value for
//! the height of a combo box, a check box and a slider, so the row and what is
//! in it have to be told the same, larger height: [`with_control_height`].
//!
//! A column inside a row is not on the row's line. Its controls keep the
//! spacing they have anywhere else: [`leave_row`] and [`with_own_height`].
//!
//! A frame in a row is stretched to the row's height, since egui gives what a
//! centred row holds all of it. That suits a box beside a box and not a badge,
//! which would look like a button: [`show_on_line`].
//!
//! In a row that wraps, egui moves a button or a label that does not fit to the
//! next line. A slider or a combo box is a row of its own to egui, takes what is
//! left of the line and runs over its end: [`keep_whole`] moves it.

use egui::emath::GuiRounding as _;
use egui::{Align, Frame, Id, InnerResponse, Rect, Ui, UiBuilder, pos2};

/// The height of a button: one line of its text and the padding around it.
/// Never more than `ui` itself is high, so that a row in a box made for a
/// line of text, such as a table cell, stays centred in the box.
fn control_height(ui: &Ui) -> f32 {
    let button =
        ui.text_style_height(&egui::TextStyle::Button) + 2.0 * ui.spacing().button_padding.y;
    button.min(ui.max_rect().height())
}

/// Runs `add` — one horizontal layout — with `interact_size.y` raised to a
/// button's height, for the layout and for what `add` puts in it. What `ui`
/// draws after it has its own value again.
pub fn with_control_height<R>(ui: &mut Ui, add: impl FnOnce(&mut Ui) -> R) -> R {
    let own = ui.spacing().interact_size.y;
    let height = control_height(ui);
    if height <= own {
        return add(ui);
    }
    with_height(ui, height, add)
}

/// Undoes [`with_control_height`] for the ui of a column: gives it the
/// `interact_size.y` of the style in force.
pub fn leave_row(ui: &mut Ui) {
    let own = ui.ctx().global_style().spacing.interact_size.y;
    if ui.spacing().interact_size.y != own {
        ui.spacing_mut().interact_size.y = own;
    }
}

/// [`leave_row`] for a container that reads the value from its parent before
/// it has a ui of its own: a grid, whose rows are at least that high.
pub fn with_own_height<R>(ui: &mut Ui, add: impl FnOnce(&mut Ui) -> R) -> R {
    let own = ui.ctx().global_style().spacing.interact_size.y;
    if ui.spacing().interact_size.y == own {
        return add(ui);
    }
    with_height(ui, own, add)
}

/// Shows `frame` at the height of its content, centred on the line of the row
/// `ui` lays out; outside a centred row, as egui does.
///
/// Where the frame goes follows from its height, which is known after it is
/// drawn: the last one is kept under `id`, and the first is taken to be a line
/// of small text. The content starts with no height given, so it is not for
/// content that fills or that holds a row of controls.
pub fn show_on_line<R>(
    ui: &mut Ui,
    id: Id,
    frame: Frame,
    add: impl FnOnce(&mut Ui) -> R,
) -> InnerResponse<R> {
    let layout = *ui.layout();
    if !layout.is_horizontal() || layout.vertical_align() != Align::Center {
        return frame.show(ui, add);
    }
    let key = id.with("imzero2_height_on_line");
    let margin = frame.total_margin().sum().y;
    let last: Option<f32> = ui.data(|d| d.get_temp(key));
    let height = last.unwrap_or_else(|| margin + ui.text_style_height(&egui::TextStyle::Small));
    let row = ui.available_rect_before_wrap();
    let top = (row.min.y + ((row.height() - height) / 2.0).max(0.0)).round_ui();
    let start = Rect::from_min_max(pos2(row.min.x, top), pos2(row.max.x, top + margin));
    let shown = ui.scope_builder(UiBuilder::new().max_rect(start), |ui| frame.show(ui, add)).inner;
    let now = shown.response.rect.height();
    if (now - height).abs() > 0.5 {
        ui.ctx().request_repaint();
    }
    if last != Some(now) {
        ui.data_mut(|d| d.insert_temp(key, now));
    }
    shown
}

/// Draws a control made of several parts, a slider or a combo box, on the next
/// line of a wrapping row when what is left of this one is too short for it.
/// `add` returns the control's width with its result.
///
/// The width is known after the control is drawn, so the last one is kept
/// under `id`; a control wider than the row stays where a line starts.
pub fn keep_whole<R>(ui: &mut Ui, id: Id, add: impl FnOnce(&mut Ui) -> (R, f32)) -> R {
    let layout = *ui.layout();
    if !layout.is_horizontal() || !layout.main_wrap() {
        return add(ui).0;
    }
    let key = id.with("imzero2_width_in_row");
    let left = ui.available_size_before_wrap().x;
    let last: Option<f32> = ui.data(|d| d.get_temp(key));
    let starts_line = left > ui.max_rect().width() - 1.0;
    let moved = last.is_some_and(|w| w > left) && !starts_line;
    if moved {
        ui.end_row();
    }
    let (r, now) = add(ui);
    if last.is_none_or(|w| (w - now).abs() > 0.5) {
        ui.data_mut(|d| d.insert_temp(key, now));
        if now > left && !moved && !starts_line {
            ui.ctx().request_repaint();
        }
    }
    r
}

fn with_height<R>(ui: &mut Ui, height: f32, add: impl FnOnce(&mut Ui) -> R) -> R {
    let before = std::mem::replace(&mut ui.spacing_mut().interact_size.y, height);
    let r = add(ui);
    ui.spacing_mut().interact_size.y = before;
    r
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::style::apply_style_only;
    use crate::style::tokens::Density;
    use egui::{ComboBox, Context, Pos2, RawInput, Rect, Slider, TextEdit, UiBuilder, vec2};

    /// Lays `add` out in a 1200×600 screen, twice, so sizes egui remembers
    /// have settled.
    fn pass(density: Density, mut add: impl FnMut(&mut Ui)) {
        let ctx = Context::default();
        apply_style_only(&ctx, density);
        for _ in 0..2 {
            let input = RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, vec2(1200.0, 600.0))),
                ..Default::default()
            };
            ctx.run_ui(input, &mut add).textures_delta.clear();
        }
    }

    /// Controls in the order that shows the fault: the tallest come late.
    fn mixed(ui: &mut Ui) -> Vec<Rect> {
        let (mut text, mut value, mut on) = (String::new(), 0.5_f32, true);
        let combo = |ui: &mut Ui, id: u8| {
            ComboBox::from_id_salt(id).selected_text("run").show_ui(ui, |_| {}).response.rect
        };
        vec![
            ui.label("Case:").rect,
            ui.add(TextEdit::singleline(&mut text).desired_width(80.0)).rect,
            combo(ui, 1),
            ui.checkbox(&mut on, "live").rect,
            ui.button("Apply").rect,
            ui.add(Slider::new(&mut value, 0.0..=1.0)).rect,
            combo(ui, 2),
            ui.label("rows").rect,
        ]
    }

    /// The widest distance between two centre lines on one line of the row; a
    /// new line starts where x goes back.
    fn drift(rects: &[Rect]) -> f32 {
        let mut worst = 0.0_f32;
        let (mut lo, mut hi, mut x) = (f32::MAX, f32::MIN, f32::MIN);
        for r in rects {
            if r.min.x < x {
                (lo, hi) = (f32::MAX, f32::MIN);
            }
            x = r.min.x;
            (lo, hi) = (lo.min(r.center().y), hi.max(r.center().y));
            worst = worst.max(hi - lo);
        }
        worst
    }

    const DENSITIES: [Density; 3] = [Density::Tight, Density::Standard, Density::Roomy];

    #[test]
    fn a_slider_and_a_combo_box_move_to_the_next_line() {
        for density in DENSITIES {
            for whole in [false, true] {
                let mut over = 0.0_f32;
                let (mut first, mut last) = (Rect::NOTHING, Rect::NOTHING);
                pass(density, |ui| {
                    ui.set_max_width(420.0);
                    let edge = ui.max_rect().max.x;
                    over = 0.0;
                    let mut value = 0.5_f32;
                    let rects = with_control_height(ui, |ui| {
                        ui.horizontal_wrapped(|ui| {
                            let mut rects = vec![ui.button("Recompute").rect];
                            for k in 0..4_u8 {
                                let id = Id::new(("control", k));
                                let mut draw = |ui: &mut Ui| {
                                    let rect = if k % 2 == 0 {
                                        ui.add(Slider::new(&mut value, 0.0..=1.0).text("caption"))
                                            .rect
                                    } else {
                                        ComboBox::new(id, "features")
                                            .selected_text("structure")
                                            .show_ui(ui, |_| {})
                                            .response
                                            .rect
                                    };
                                    (rect, rect.width())
                                };
                                rects.push(if whole {
                                    keep_whole(ui, id, draw)
                                } else {
                                    draw(ui).0
                                });
                            }
                            rects
                        })
                        .inner
                    });
                    over = rects.iter().map(|r| r.max.x - edge).fold(f32::MIN, f32::max);
                    (first, last) = (rects[0], *rects.last().unwrap());
                });
                if whole {
                    assert!(over <= 0.5, "{density:?}: {over} past the row's end");
                    assert!(last.min.y > first.max.y, "{density:?}: nothing moved down");
                } else {
                    assert!(over > 0.5, "egui now wraps these itself");
                }
            }
        }
    }

    #[test]
    fn mixed_controls_share_a_centre_line() {
        for density in DENSITIES {
            for wrap in [false, true] {
                let mut rects = vec![];
                pass(density, |ui| {
                    if wrap {
                        ui.set_max_width(330.0);
                    }
                    rects = with_control_height(ui, |ui| {
                        if wrap {
                            ui.horizontal_wrapped(mixed).inner
                        } else {
                            ui.horizontal(mixed).inner
                        }
                    });
                });
                let d = drift(&rects);
                assert!(d <= 1.0, "{density:?} wrap={wrap}: {d} apart");
            }
        }
    }

    /// The case the helper exists for. If this starts failing, egui centres a
    /// row by itself and the helper can go.
    #[test]
    fn egui_alone_lets_the_centre_line_move() {
        let mut rects = vec![];
        pass(Density::Standard, |ui| rects = ui.horizontal(mixed).inner);
        assert!(drift(&rects) > 2.0);
    }

    #[test]
    fn what_follows_the_row_has_its_own_height_again() {
        pass(Density::Standard, |ui| {
            let own = ui.spacing().interact_size.y;
            with_control_height(ui, |ui| {
                assert!(ui.spacing().interact_size.y > own);
                ui.vertical(|ui| {
                    leave_row(ui);
                    assert_eq!(ui.spacing().interact_size.y, own);
                });
            });
            assert_eq!(ui.spacing().interact_size.y, own);
        });
    }

    #[test]
    fn a_label_stays_centred_in_a_box_lower_than_a_button() {
        pass(Density::Standard, |ui| {
            let cell = Rect::from_min_size(Pos2::new(10.0, 10.0), vec2(100.0, 18.0));
            ui.scope_builder(UiBuilder::new().max_rect(cell), |ui| {
                let label =
                    with_control_height(ui, |ui| ui.horizontal(|ui| ui.label("cell")).inner);
                let off = (label.rect.center().y - cell.center().y).abs();
                assert!(off <= 1.0, "{off} off the middle of the cell");
            });
        });
    }

    /// A badge keeps its height and stands on the row's line, before a button
    /// and after one; shown as egui does, it is as high as the button.
    #[test]
    fn a_badge_keeps_its_height_on_the_line() {
        let badge = Frame::new().inner_margin(egui::Margin::symmetric(5, 1));
        let small = |ui: &mut Ui| ui.small("demo");
        for density in DENSITIES {
            for wrap in [false, true] {
                let (mut rects, mut stretched, mut alone) = (vec![], 0.0, 0.0);
                pass(density, |ui| {
                    alone = ui.vertical(|ui| badge.show(ui, small).response.rect.height()).inner;
                    let mut row = |ui: &mut Ui| {
                        rects = vec![
                            ui.label("Agent console").rect,
                            show_on_line(ui, Id::new("a"), badge, small).response.rect,
                            ui.button("Open").rect,
                            show_on_line(ui, Id::new("b"), badge, small).response.rect,
                        ];
                        stretched = badge.show(ui, small).response.rect.height();
                    };
                    with_control_height(ui, |ui| {
                        if wrap {
                            ui.horizontal_wrapped(&mut row);
                        } else {
                            ui.horizontal(&mut row);
                        }
                    });
                });
                let d = drift(&rects);
                assert!(d <= 1.0, "{density:?} wrap={wrap}: {d} apart, {rects:?}");
                for k in [1, 3] {
                    let h = rects[k].height();
                    assert!(
                        (h - alone).abs() < 0.5,
                        "{density:?} wrap={wrap}: {h}, not {alone}"
                    );
                    assert!(rects[k].min.x >= rects[k - 1].max.x);
                }
                assert!(stretched > alone + 2.0, "egui no longer stretches a frame");
            }
        }
    }
}
