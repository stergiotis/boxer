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
//! left of the line and runs over its end: [`keep_whole`] moves it. A scope or
//! a badge gets the rest of the line as a ui of its own, and what is in it folds
//! there, down to a letter a line: [`keep_scope_whole`] moves that.

use egui::emath::GuiRounding as _;
use egui::{Align, Frame, Id, InnerResponse, Rect, TextWrapMode, Ui, UiBuilder, Vec2, pos2, vec2};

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
/// content that fills or that holds a row of controls. In a wrapping row the
/// frame moves to the next line as one ([`keep_scope_whole`]).
pub fn show_on_line<R>(
    ui: &mut Ui,
    id: Id,
    frame: Frame,
    add: impl FnOnce(&mut Ui) -> R,
) -> InnerResponse<R> {
    keep_scope_whole(ui, id, |ui, wrap| {
        show_centred(ui, id, frame, |ui| {
            if wrap.is_some() {
                ui.style_mut().wrap_mode = wrap;
            }
            add(ui)
        })
    })
}

fn show_centred<R>(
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
        next_line(ui);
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

/// Goes to the next line of a wrapping row. egui starts it with no height and
/// outside the ui's own extent, so what stands first on it would keep to its
/// top edge and not to the middle of what follows.
fn next_line(ui: &mut Ui) {
    ui.end_row();
    let height = ui.spacing().interact_size.y;
    ui.set_row_height(height);
    let start = ui.cursor().left_top();
    ui.expand_to_include_rect(Rect::from_min_size(start, vec2(0.0, height)));
}

/// What [`keep_scope_whole`] keeps of a scope between passes.
#[derive(Clone, Copy, PartialEq)]
struct ScopeSize {
    /// Its width with no text folded.
    whole: f32,
    /// Its size with its text folded, while it is wider than a whole line.
    folded: Option<Vec2>,
}

/// Draws a scope, a ui of its own around a few widgets, on the next line of a
/// wrapping row when what is left of this one is too short for it, as egui
/// does with a widget that is not in a scope.
///
/// `add` draws it; the wrap mode it is given is for the text in the scope. That
/// is [`TextWrapMode::Extend`] where the scope has room on a line, so that its
/// text does not fold into the rest of this one before it can move. A scope
/// wider than a whole line gets none and folds its text as anywhere else.
///
/// The width is known after the scope is drawn, so the last one is kept under
/// `id`. The text of one too wide is laid out unfolded again once it takes less
/// room than it did.
pub fn keep_scope_whole<R>(
    ui: &mut Ui,
    id: Id,
    add: impl FnOnce(&mut Ui, Option<TextWrapMode>) -> InnerResponse<R>,
) -> InnerResponse<R> {
    let layout = *ui.layout();
    if !layout.is_horizontal() || !layout.main_wrap() {
        return add(ui, None);
    }
    let key = id.with("imzero2_scope_in_row");
    let line = ui.max_rect().width();
    let left = ui.available_size_before_wrap().x;
    let starts_line = left > line - 1.0;
    let last: Option<ScopeSize> = ui.data(|d| d.get_temp(key));
    let fits_line = last.is_none_or(|l| l.whole <= line + 0.5);
    let too_long = |width: f32| width > left + 0.5 && !starts_line;
    let moved = fits_line && last.is_some_and(|l| too_long(l.whole));
    if moved {
        next_line(ui);
    }
    let shown = add(ui, fits_line.then_some(TextWrapMode::Extend));
    let size = shown.response.rect.size();
    let (now, settled) = if fits_line {
        let fits = size.x <= line + 0.5;
        (
            Some(ScopeSize {
                whole: size.x,
                folded: None,
            }),
            fits && too_long(size.x) == moved,
        )
    } else {
        let shrunk = last
            .and_then(|l| l.folded)
            .is_some_and(|f| size.y < f.y - 0.5 || (size.y <= f.y + 0.5 && size.x < f.x - 0.5));
        let kept = last.map(|l| ScopeSize {
            folded: Some(size),
            ..l
        });
        (kept.filter(|_| !shrunk), !shrunk)
    };
    if now != last {
        ui.data_mut(|d| match now {
            Some(now) => {
                d.insert_temp(key, now);
            }
            None => d.remove::<ScopeSize>(key),
        });
    }
    if !settled {
        ui.ctx().request_repaint();
    }
    shown
}

/// [`Ui::scope`] through [`keep_scope_whole`].
pub fn scope<R>(ui: &mut Ui, add: impl FnOnce(&mut Ui) -> R) -> InnerResponse<R> {
    let id = ui.next_auto_id();
    keep_scope_whole(ui, id, |ui, wrap| {
        ui.scope(|ui| {
            if wrap.is_some() {
                ui.style_mut().wrap_mode = wrap;
            }
            add(ui)
        })
    })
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
    use egui::{ComboBox, Context, Pos2, RawInput, Slider, TextEdit};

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

    /// A wrapping row 300 points wide: a button, then what `add` draws. The
    /// button's rect, the other's, and the row's right edge, once settled.
    fn after_a_button(width: f32, add: impl Fn(&mut Ui) -> Rect) -> (Rect, Rect, f32) {
        let mut out = (Rect::NOTHING, Rect::NOTHING, 0.0);
        let ctx = Context::default();
        apply_style_only(&ctx, Density::Standard);
        for _ in 0..5 {
            let input = RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, vec2(1200.0, 600.0))),
                ..Default::default()
            };
            ctx.run_ui(input, |ui| {
                ui.set_max_width(width);
                let edge = ui.max_rect().max.x;
                with_control_height(ui, |ui| {
                    ui.horizontal_wrapped(|ui| {
                        let first = ui.button("a button that takes most of it").rect;
                        out = (first, add(ui), edge);
                    });
                });
            })
            .textures_delta
            .clear();
        }
        out
    }

    /// What a test lays out after a button, and what it is called in a failure.
    type Case<'a> = (&'a str, &'a dyn Fn(&mut Ui) -> Rect);

    #[test]
    fn a_scope_and_a_badge_move_to_the_next_line_whole() {
        let label = "Leave out generated files";
        let mut one_line = 0.0;
        pass(Density::Standard, |ui| {
            one_line = ui.button(label).rect.height();
        });
        let scoped = |ui: &mut Ui| scope(ui, |ui| ui.button(label).rect).inner;
        let greyed = |ui: &mut Ui| {
            scope(ui, |ui| {
                ui.add_enabled_ui(false, |ui| ui.button(label).rect).inner
            })
            .inner
        };
        let badge = |ui: &mut Ui| {
            show_on_line(ui, Id::new("badge"), Frame::new().inner_margin(4.0), |ui| {
                ui.label("a badge of some length")
            })
            .response
            .rect
        };
        let hinted = |ui: &mut Ui| scope(ui, badge).inner;
        let cases: [Case<'_>; 4] = [
            ("scope", &scoped),
            ("greyed", &greyed),
            ("badge", &badge),
            ("hinted badge", &hinted),
        ];
        for (name, add) in cases {
            let (first, rect, edge) = after_a_button(300.0, |ui| add(ui));
            assert!(
                rect.min.y > first.max.y - 0.5,
                "{name}: {rect:?} is beside {first:?}"
            );
            assert!(rect.max.x <= edge + 0.5, "{name}: {rect:?} past {edge}");
            assert!(rect.height() < 1.5 * one_line, "{name}: folded, {rect:?}");
            // With the room, it stays where it is.
            let (first, rect, _) = after_a_button(900.0, |ui| add(ui));
            assert!(
                rect.min.x > first.max.x && rect.min.y < first.max.y,
                "{name}: moved for nothing"
            );
        }
    }

    /// What moved down shares the middle of its new line with what follows.
    #[test]
    fn the_first_on_the_next_line_is_on_its_line() {
        let small = |ui: &mut Ui| ui.small("a few small words of text").rect;
        let badge = |ui: &mut Ui| {
            show_on_line(ui, Id::new("badge"), Frame::new().inner_margin(1.0), small).response.rect
        };
        let scoped = |ui: &mut Ui| scope(ui, small).inner;
        let cases: [Case<'_>; 2] = [("badge", &badge), ("scope", &scoped)];
        for (name, add) in cases {
            let last = std::cell::Cell::new(Rect::NOTHING);
            let (first, rect, _) = after_a_button(300.0, |ui| {
                let rect = add(ui);
                last.set(ui.button("Go").rect);
                rect
            });
            assert!(rect.min.y > first.max.y - 0.5, "{name} did not move");
            let d = drift(&[rect, last.get()]);
            assert!(d <= 1.0, "{name}: {d} apart, {rect:?} {:?}", last.get());
        }
    }

    /// The case `scope` exists for. If this starts failing, egui moves a scope
    /// by itself and the helper can go.
    #[test]
    fn a_scope_of_egui_alone_stays_beside_the_button() {
        let (first, rect, edge) = after_a_button(300.0, |ui| {
            ui.scope(|ui| ui.button("Leave out generated files").rect).inner
        });
        assert!(
            rect.min.y <= first.max.y - 0.5 || rect.max.x > edge + 0.5 || rect.height() > 30.0,
            "{rect:?} beside {first:?}"
        );
    }

    #[test]
    fn a_scope_wider_than_the_row_folds_its_text() {
        let long = "words ".repeat(40);
        let (_, rect, edge) = after_a_button(300.0, |ui| {
            scope(ui, |ui| ui.label(long.as_str()).rect).inner
        });
        assert!(rect.max.x <= edge + 0.5, "{rect:?} past {edge}");
        assert!(rect.height() > 40.0, "{rect:?} is one line");
    }

    #[test]
    fn a_scope_that_was_too_wide_is_whole_again_when_its_text_is_short() {
        let ctx = Context::default();
        apply_style_only(&ctx, Density::Standard);
        let mut rect = Rect::NOTHING;
        for i in 0..8 {
            let text = if i < 4 {
                "words ".repeat(40)
            } else {
                "three short words here".into()
            };
            let input = RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, vec2(1200.0, 600.0))),
                ..Default::default()
            };
            ctx.run_ui(input, |ui| {
                ui.set_max_width(300.0);
                ui.horizontal_wrapped(|ui| {
                    let _ = ui.button("a button that takes most of it");
                    rect = scope(ui, |ui| ui.label(text.as_str()).rect).inner;
                });
            })
            .textures_delta
            .clear();
        }
        assert!(rect.height() < 30.0, "still folded: {rect:?}");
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
