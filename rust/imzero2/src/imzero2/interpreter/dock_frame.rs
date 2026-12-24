//! The look of a dock's panes: one whole rounded frame each, with a gap
//! between them.
//!
//! `egui_dock` strokes a pane's body with its top edge pushed out of the clip
//! rectangle, so that the tab strip's line can stand in for it. With rounded
//! corners that shows the lower half of two arcs and no top edge, and a pane
//! drawn without a tab strip has no top edge at all. The divider is a line of
//! its own between the lines of the two panes, three in a row. Here the crate
//! draws neither the bodies' borders nor the strip's line; [`paint_pane_frames`]
//! draws the border of every pane after the dock has laid itself out, open
//! under the active tab, and the divider is a gap that shows itself under the
//! pointer.

use std::collections::HashMap;

use egui::{Color32, Rect, Stroke, StrokeKind, pos2};
use egui_dock::{DockState, SurfaceIndex};

/// The gap between two panes, in points.
const PANE_GAP: f32 = 4.0;

/// The width the gap is grabbed over. The crate's own three points are missed
/// by a hand on a pointer; what goes past the gap lies over the panes'
/// margins.
const PANE_GRAB: f32 = 9.0;

/// The dock's style, from egui's. `any_bare` says that a leaf of the dock may
/// be drawn without its tab strip.
pub fn dock_style(style: &egui::Style, any_bare: bool) -> egui_dock::Style {
    let mut s = egui_dock::Style::from_egui(style);
    s.tab.tab_body.stroke = Stroke::NONE;
    s.tab_bar.hline_color = Color32::TRANSPARENT;
    s.tab_bar.bg_fill = Color32::TRANSPARENT;
    s.buttons.collapse_tabs_border_color = Color32::TRANSPARENT;
    s.separator.width = PANE_GAP;
    s.separator.extra_interact_width = PANE_GRAB - PANE_GAP;
    s.separator.color_idle = Color32::TRANSPARENT;
    s.separator.color_hovered = style.visuals.widgets.hovered.bg_stroke.color;
    s.separator.color_dragged = style.visuals.widgets.active.bg_stroke.color;
    if any_bare {
        s.buttons.show_tab_bar_size = 0.0;
        s.tab.tab_body.hidden_tab_bar_drag_height = Some(0.0);
    }
    s
}

/// Draw the border of every pane of the dock's main surface. `tab_rects` has
/// the rectangle of each tab button drawn this frame. A pane torn off into a
/// window of its own has that window's border.
pub fn paint_pane_frames(
    painter: &egui::Painter,
    visuals: &egui::Visuals,
    state: &DockState<u64>,
    tab_rects: &HashMap<u64, Rect>,
) {
    let stroke = visuals.widgets.noninteractive.bg_stroke;
    let radius = visuals.widgets.active.corner_radius;
    for (path, leaf) in state.iter_leaves() {
        if path.surface != SurfaceIndex::main() || leaf.collapsed || !leaf.viewport.is_positive() {
            continue;
        }
        painter.rect_stroke(leaf.viewport, radius, stroke, StrokeKind::Inside);
        if leaf.tab_bar_hidden {
            continue;
        }
        let tab = leaf.tabs.get(leaf.active.0).and_then(|t| tab_rects.get(t));
        if let Some(open) = tab.and_then(|t| {
            open_under_tab(
                leaf.viewport,
                *t,
                f32::from(radius.nw.max(radius.ne)),
                stroke.width,
            )
        }) {
            painter.rect_filled(open, 0.0, visuals.window_fill);
        }
    }
}

/// The part of the top border of `body` that the active tab opens: the tab's
/// width without its own two side lines, clear of the rounded corners. None
/// for a tab scrolled out of the strip, and for one that does not stand on
/// the body: a strip too narrow for its tabs has its scroll bar between.
fn open_under_tab(body: Rect, tab: Rect, radius: f32, line: f32) -> Option<Rect> {
    if body.top() - tab.bottom() > 2.0 * line {
        return None;
    }
    let left = (tab.left() + line).max(body.left() + radius);
    let right = (tab.right() - line).min(body.right() - radius);
    (right > left)
        .then(|| Rect::from_min_max(pos2(left, body.top()), pos2(right, body.top() + line)))
}

#[cfg(test)]
mod tests {
    use super::*;

    const BODY: Rect = Rect {
        min: pos2(10.0, 24.0),
        max: pos2(210.0, 200.0),
    };

    fn tab(left: f32, right: f32) -> Rect {
        Rect::from_min_max(pos2(left, 0.0), pos2(right, 24.0))
    }

    #[test]
    fn the_border_opens_between_the_active_tabs_side_lines() {
        let open = open_under_tab(BODY, tab(34.0, 100.0), 8.0, 1.0).expect("the tab is in view");
        assert_eq!((open.left(), open.right()), (35.0, 99.0));
        assert_eq!((open.top(), open.bottom()), (24.0, 25.0));
    }

    #[test]
    fn the_opening_leaves_the_rounded_corners_whole() {
        let open = open_under_tab(BODY, tab(-40.0, 400.0), 8.0, 1.0).expect("the tab is in view");
        assert_eq!((open.left(), open.right()), (18.0, 202.0));
    }

    #[test]
    fn a_tab_scrolled_out_of_the_strip_opens_nothing() {
        assert_eq!(open_under_tab(BODY, tab(-90.0, -20.0), 8.0, 1.0), None);
        assert_eq!(open_under_tab(BODY, tab(220.0, 300.0), 8.0, 1.0), None);
    }

    #[test]
    fn a_tab_above_the_strips_scroll_bar_opens_nothing() {
        let raised = tab(34.0, 100.0).translate(egui::vec2(0.0, -8.0));
        assert_eq!(open_under_tab(BODY, raised, 8.0, 1.0), None);
    }

    #[test]
    fn the_crate_draws_no_line_of_its_own() {
        for bare in [false, true] {
            let s = dock_style(&egui::Style::default(), bare);
            assert_eq!(s.tab.tab_body.stroke, Stroke::NONE);
            assert_eq!(s.tab_bar.hline_color, Color32::TRANSPARENT);
            assert_eq!(s.separator.color_idle, Color32::TRANSPARENT);
            assert_eq!(
                s.separator.width + s.separator.extra_interact_width,
                PANE_GRAB
            );
        }
    }
}
