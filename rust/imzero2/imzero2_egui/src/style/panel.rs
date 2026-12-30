//! The frames of panels inside a window.
//!
//! egui gives every panel the theme's panel fill. At the root of the host
//! that is the ground the desktop stands on. Inside a window it painted a
//! square-cornered block of a second tint within the window's rounded frame,
//! so a window showed two grounds and, where a pane stood on it, three. A
//! panel inside a window therefore has no fill: the window's surface is the
//! one ground, and what separates panels is their divider. On the host's root
//! nothing is behind a panel, and there it keeps the fill.

use egui::{Color32, Frame, Order, Style, Ui};

/// The frame of a side, top or bottom panel shown in `ui`. Its vertical
/// margin is the menus' (the density's inner padding) where egui has 2: a
/// control framed at rest, lifted on hover or ringed by the focus stood
/// against the divider.
pub fn inside_frame(ui: &Ui) -> Frame {
    edge_frame(ui.style(), in_window(ui))
}

/// The frame of the central panel shown in `ui`.
pub fn inside_central_frame(ui: &Ui) -> Frame {
    grounded(Frame::central_panel(ui.style()), in_window(ui))
}

/// A window, and everything floating, is above the background layer that the
/// host's root draws on.
fn in_window(ui: &Ui) -> bool {
    ui.layer_id().order != Order::Background
}

fn edge_frame(style: &Style, in_window: bool) -> Frame {
    let mut frame = Frame::side_top_panel(style);
    let margin = &mut frame.inner_margin;
    margin.top = margin.top.max(style.spacing.menu_margin.top);
    margin.bottom = margin.bottom.max(style.spacing.menu_margin.bottom);
    grounded(frame, in_window)
}

fn grounded(frame: Frame, in_window: bool) -> Frame {
    if in_window {
        frame.fill(Color32::TRANSPARENT)
    } else {
        frame
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::style::fresh::HOVER_LIFT;
    use crate::style::tokens::{self, density::Density};

    #[test]
    fn an_edge_panel_has_room_for_the_lift_on_every_side() {
        for density in [Density::Tight, Density::Standard, Density::Roomy] {
            let mut style = Style::default();
            tokens::apply_spacing(&mut style.spacing, density);
            let m = edge_frame(&style, true).inner_margin;
            for side in [m.left, m.right, m.top, m.bottom] {
                assert!(f32::from(side) >= HOVER_LIFT, "{density:?}: {m:?}");
            }
        }
    }

    #[test]
    fn a_panel_takes_the_windows_ground_and_keeps_its_own_without_one() {
        let ctx = egui::Context::default();
        let mut fills = Vec::new();
        ctx.run_ui(egui::RawInput::default(), |root| {
            fills.clear();
            fills.push((inside_frame(root).fill, inside_central_frame(root).fill));
            egui::Window::new("w").show(root.ctx(), |ui| {
                fills.push((inside_frame(ui).fill, inside_central_frame(ui).fill));
            });
        })
        .textures_delta
        .clear();
        let panel = ctx.global_style().visuals.panel_fill;
        assert_eq!(
            fills,
            [(panel, panel), (Color32::TRANSPARENT, Color32::TRANSPARENT)]
        );
    }
}
