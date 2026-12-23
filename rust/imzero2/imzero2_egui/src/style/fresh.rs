//! The `fresh` theme (ADR-0258): light, friendly, a little playful.
//!
//! The alternative to the IDS dark overlay, chosen at launch with
//! `IMZERO2_THEME=fresh` (`tokens::theme`). Everything the IDS shares across
//! themes — spacing ladder, type scale, fonts, data-encoding palettes — is
//! untouched; this module only re-decides colour, rounding, stroke and
//! shadow. Its palette is `palette_fresh_generated`, emitted from
//! `assets/colors/palette-fresh.toml` by the same generator and graded by
//! the same APCA gate as the IDS palette.
//!
//! What it does differently from the IDS overlay, in one place:
//!
//! - **Light spine with a cool tint.** Panels are lavender-white paper,
//!   windows and cards a near-white step up, text a blue-black ink of the
//!   same hue rather than grey — the spine is one hue at ten lightnesses.
//! - **An orchid accent** (h = 315), far from all four status hues, so a
//!   hover ring or a selection never reads as info / success / warning /
//!   error.
//! - **Rounder.** Widgets 8 px, windows and menus 12 px; checkboxes 4 px,
//!   so they stay squares (`style::with_checkbox_radius`).
//! - **A hard offset shadow** on windows and popups — no blur — which is
//!   the one thing meant to be recognisable from across the room.
//! - **Sliders fill their trailing rail** in the accent, as a progress bar
//!   is filled ([`slider_fill`]).
//!
//! One egui coupling shapes the widget table: `Visuals::strong_text_color`
//! *is* `widgets.active.fg_stroke.color`, so a pressed control's text
//! colour is also every `RichText::strong` heading. It stays ink here, and
//! the pressed state is told by its fill and ring instead.

use egui::style::{Selection, Style, Visuals, WidgetVisuals, Widgets};
use egui::{Color32, CornerRadius, Shadow, Stroke};

use super::tokens::density::Density;
use super::tokens::palette_fresh_generated as p;
use super::tokens::stroke as s;

// ---- Rounding (px) ----

/// Buttons, text fields, checkboxes, chips.
pub const ROUND_WIDGET: u8 = 8;
/// Floating windows, menus, popups.
pub const ROUND_WINDOW: u8 = 12;
/// A checkbox's box. egui draws it with the widget radius, and
/// `ROUND_WIDGET` on its 14 px box is a circle — a radio button. Kept under
/// a third of the box so the corner still reads as a corner.
pub const ROUND_CHECKBOX: u8 = 4;

/// How far a hovered control grows on each side, in px. Integer, with an
/// integer ring, or egui's margin rounding lets the hovered widget allocate
/// a pixel more than the resting one (`tokens::apply_stroke`).
pub const HOVER_LIFT: f32 = 1.0;

/// The hovered radius: the resting one plus the lift, so both outlines
/// share their corner centres.
fn lifted_round() -> CornerRadius {
    CornerRadius::same(ROUND_WIDGET + HOVER_LIFT as u8)
}

/// A checkbox's radius per widget state, in `style::set_widget_radius`
/// order (noninteractive, inactive, hovered, active, open): the hovered box
/// is lifted like any control, so its corner grows with it.
pub fn checkbox_radii() -> [CornerRadius; 5] {
    let rest = CornerRadius::same(ROUND_CHECKBOX);
    let lifted = CornerRadius::same(ROUND_CHECKBOX + HOVER_LIFT as u8);
    [rest, rest, lifted, rest, rest]
}

/// The hard shadow's offset, in px, right and down.
pub const SHADOW_OFFSET: i8 = 4;

/// Ink at a quarter strength: the shadow colour.
fn shadow_color() -> Color32 {
    let c = p::NEUTRAL_TEXT_PRIMARY;
    Color32::from_rgba_unmultiplied(c.r(), c.g(), c.b(), 56)
}

/// A pressed control's fill: a third of the way from the accent tint to
/// the accent. Ink text keeps its contrast on it.
fn pressed_fill() -> Color32 {
    p::ACCENT_SUBTLE.lerp_to_gamma(p::ACCENT_DEFAULT, 0.35)
}

/// A progress bar's fill: the accent a tenth of the way back toward its
/// tint. egui paints the bar's label in one colour across the fill and the
/// empty rail, and no colour reads on both the accent and near-white; ink
/// does once the fill is this much lighter. The dark palette's pair is in
/// `style::progress`.
pub fn progress_fill() -> Color32 {
    p::ACCENT_SUBTLE.lerp_to_gamma(p::ACCENT_DEFAULT, 0.9)
}

/// A progress bar's label, on its fill and on the empty rail alike.
pub const PROGRESS_LABEL: Color32 = p::NEUTRAL_TEXT_EXTREME;

/// The slider rail at rest — see `style::slider` and `style::slider_rail`.
/// Clears WCAG 1.4.11's 3:1 against both the panel and the surface fill.
pub const RAIL: Color32 = p::NEUTRAL_BORDER_DEFAULT;

/// A slider's trailing fill: a progress bar's. egui paints it in
/// `selection.bg_fill`, which here is a tint lighter than the rail, so the
/// filled part read as the empty one. `style::slider` sets it for the
/// slider alone.
pub fn slider_fill() -> Color32 {
    progress_fill()
}

/// Full colour + rounding + stroke + shadow overlay for the fresh theme.
/// Replaces the IDS `apply_visuals` / `apply_rounding` / `apply_stroke`
/// trio; spacing and typography are applied by the caller as usual.
pub fn apply(style: &mut Style, density: Density) {
    // Start from egui's light visuals so every field this overlay does not
    // name (text cursor, disabled alpha, striping, …) is already tuned for
    // a light background.
    let mut v = Visuals::light();
    v.dark_mode = false;

    v.panel_fill = p::NEUTRAL_BG_PANEL;
    v.window_fill = p::NEUTRAL_BG_SURFACE;
    v.faint_bg_color = p::NEUTRAL_BG_FAINT;
    v.extreme_bg_color = p::NEUTRAL_BG_EXTREME;
    v.text_edit_bg_color = Some(p::NEUTRAL_BG_EXTREME);
    v.code_bg_color = p::NEUTRAL_BG_FAINT;

    // Text: no global override, so a pressed button can switch to light
    // text on its accent fill. Labels read `widgets.noninteractive.fg_stroke`.
    v.override_text_color = None;
    v.weak_text_color = Some(p::NEUTRAL_TEXT_SECONDARY);
    v.hyperlink_color = p::INFO_STRONG;
    v.warn_fg_color = p::WARNING_STRONG;
    v.error_fg_color = p::ERROR_STRONG;

    // The stroke is the text colour of whatever is selected: a button, a
    // run of text, a table row. A row is striped in the accent at 35 %, on
    // which the strong accent is 4.1:1, so selected text is ink like the
    // rest and the fill alone says it is selected. egui draws a focused
    // text field's outline with the same stroke.
    v.selection = Selection {
        bg_fill: p::ACCENT_SUBTLE,
        stroke: Stroke::new(s::STRONG, p::NEUTRAL_TEXT_EXTREME),
    };

    v.window_stroke = Stroke::new(s::REGULAR, p::NEUTRAL_BORDER_DEFAULT);
    v.window_corner_radius = CornerRadius::same(ROUND_WINDOW);
    v.menu_corner_radius = CornerRadius::same(ROUND_WINDOW);
    v.window_shadow = Shadow {
        offset: [SHADOW_OFFSET, SHADOW_OFFSET],
        blur: 0,
        spread: 0,
        color: shadow_color(),
    };
    v.popup_shadow = Shadow {
        offset: [SHADOW_OFFSET - 1, SHADOW_OFFSET - 1],
        blur: 0,
        spread: 0,
        color: shadow_color(),
    };
    v.slider_trailing_fill = true;

    apply_widgets(&mut v.widgets);
    style.visuals = v;

    // A touch more air inside buttons than the IDS ladder gives, still on
    // the 2 px grid at every density. Everything else in `Spacing` is the
    // shared ladder, which the caller applied for `density` already.
    let _ = density;
    style.spacing.button_padding += egui::vec2(2.0, 2.0);
}

fn apply_widgets(w: &mut Widgets) {
    let round = CornerRadius::same(ROUND_WIDGET);
    w.noninteractive = WidgetVisuals {
        bg_fill: p::NEUTRAL_BG_PANEL,
        weak_bg_fill: p::NEUTRAL_BG_FAINT,
        bg_stroke: Stroke::new(s::HAIR, p::NEUTRAL_BORDER_FAINT),
        // Body text colour, since override_text_color is None.
        fg_stroke: Stroke::new(s::HAIR, p::NEUTRAL_TEXT_PRIMARY),
        corner_radius: round,
        expansion: 0.0,
    };
    w.inactive = WidgetVisuals {
        bg_fill: p::NEUTRAL_BG_SURFACE,
        weak_bg_fill: p::NEUTRAL_BG_FAINT,
        bg_stroke: Stroke::new(s::HAIR, p::NEUTRAL_BORDER_DEFAULT),
        fg_stroke: Stroke::new(s::HAIR, p::NEUTRAL_TEXT_PRIMARY),
        corner_radius: round,
        expansion: 0.0,
    };
    // Hover lifts the control by `HOVER_LIFT` on every side and tints it;
    // the ring stays a hairline, as at rest. Two things keep the lifted
    // outline clean: the radius grows by the lift, so the hovered outline
    // is concentric with the resting one rather than a tighter corner on a
    // bigger box; and the ring is one pixel, because egui's anti-aliased
    // 2 px stroke thins across the diagonal of an 8 px corner and reads as
    // a lumpy ring.
    w.hovered = WidgetVisuals {
        bg_fill: p::ACCENT_SUBTLE,
        weak_bg_fill: p::ACCENT_SUBTLE,
        bg_stroke: Stroke::new(s::HAIR, p::ACCENT_DEFAULT),
        fg_stroke: Stroke::new(s::HAIR, p::NEUTRAL_TEXT_EXTREME),
        corner_radius: lifted_round(),
        expansion: HOVER_LIFT,
    };
    // egui reads `active.fg_stroke.color` as `strong_text_color()` — every
    // `RichText::strong()` heading, not just a pressed button's label — so
    // it must stay ink (module doc). The pressed fill is therefore a deeper
    // accent tint that ink still reads on, not the accent itself. A press
    // settles the lift: the control drops back to its resting outline.
    w.active = WidgetVisuals {
        bg_fill: pressed_fill(),
        weak_bg_fill: pressed_fill(),
        bg_stroke: Stroke::new(s::HAIR, p::ACCENT_STRONG),
        fg_stroke: Stroke::new(s::HAIR, p::NEUTRAL_TEXT_EXTREME),
        corner_radius: round,
        expansion: 0.0,
    };
    w.open = WidgetVisuals {
        bg_fill: p::NEUTRAL_BG_FAINT,
        weak_bg_fill: p::NEUTRAL_BG_FAINT,
        bg_stroke: Stroke::new(s::REGULAR, p::NEUTRAL_BORDER_DEFAULT),
        fg_stroke: Stroke::new(s::HAIR, p::NEUTRAL_TEXT_PRIMARY),
        corner_radius: round,
        expansion: 0.0,
    };
}

#[cfg(test)]
mod tests {
    use super::*;
    use egui::style::Style;

    fn applied() -> Visuals {
        let mut style = Style::default();
        apply(&mut style, Density::Standard);
        style.visuals
    }

    /// WCAG relative luminance of an opaque colour.
    fn luminance(c: Color32) -> f32 {
        let lin = |v: u8| {
            let s = f32::from(v) / 255.0;
            if s <= 0.04045 {
                s / 12.92
            } else {
                ((s + 0.055) / 1.055).powf(2.4)
            }
        };
        0.2126 * lin(c.r()) + 0.7152 * lin(c.g()) + 0.0722 * lin(c.b())
    }

    fn contrast(a: Color32, b: Color32) -> f32 {
        let (la, lb) = (luminance(a), luminance(b));
        (la.max(lb) + 0.05) / (la.min(lb) + 0.05)
    }

    #[test]
    fn strong_text_is_ink_not_the_pressed_fill_colour() {
        // The coupling the module doc names: strong text reads the active
        // fg stroke, so it must stay dark on this light theme.
        let v = applied();
        assert_eq!(v.strong_text_color(), p::NEUTRAL_TEXT_EXTREME);
        assert!(contrast(v.strong_text_color(), v.panel_fill) >= 7.0);
    }

    #[test]
    fn body_text_reads_on_every_surface() {
        let v = applied();
        let text = v.text_color();
        for bg in [
            v.panel_fill,
            v.window_fill,
            v.faint_bg_color,
            v.extreme_bg_color,
        ] {
            assert!(
                contrast(text, bg) >= 7.0,
                "text on {bg:?}: {}",
                contrast(text, bg)
            );
        }
    }

    #[test]
    fn pressed_fill_still_carries_ink() {
        let v = applied();
        assert!(contrast(v.widgets.active.fg_stroke.color, v.widgets.active.bg_fill) >= 4.5);
        assert!(contrast(v.widgets.hovered.fg_stroke.color, v.widgets.hovered.bg_fill) >= 4.5);
    }

    #[test]
    fn the_rail_can_be_seen_on_a_panel_and_in_a_window() {
        assert!(contrast(RAIL, p::NEUTRAL_BG_PANEL) >= 3.0);
        assert!(contrast(RAIL, p::NEUTRAL_BG_SURFACE) >= 3.0);
    }

    #[test]
    fn hover_lifts_a_concentric_hairline_outline() {
        let v = applied();
        let (rest, hover, press) = (v.widgets.inactive, v.widgets.hovered, v.widgets.active);
        // A hairline ring in every state: a 2 px one goes lumpy on the corner.
        for w in [rest, hover, press] {
            assert_eq!(w.bg_stroke.width, s::HAIR);
        }
        // The lifted outline shares its corner centres with the resting one.
        assert_eq!(hover.expansion, HOVER_LIFT);
        assert_eq!(
            f32::from(hover.corner_radius.nw),
            f32::from(rest.corner_radius.nw) + hover.expansion
        );
        // A press settles back onto the resting outline.
        assert_eq!(press.expansion, rest.expansion);
        assert_eq!(press.corner_radius, rest.corner_radius);
        // The press is told by its fill, which is what a button paints.
        assert_ne!(press.weak_bg_fill, hover.weak_bg_fill);
    }

    #[test]
    fn a_button_frame_has_the_same_margin_in_every_state() {
        // `tokens::apply_stroke` documents why: egui rounds the margins
        // `button_padding + expansion - stroke` and `-expansion` apart, so a
        // state whose sum differs allocates a different size on hover.
        let mut style = Style::default();
        apply(&mut style, Density::Standard);
        let classes = egui::widget_style::Classes::default();
        let margin = |state| style.button_style(&classes, state).frame.total_margin();
        let rest = margin(egui::widget_style::WidgetState::Inactive);
        assert_eq!(margin(egui::widget_style::WidgetState::Hovered), rest);
        assert_eq!(margin(egui::widget_style::WidgetState::Active), rest);
    }

    #[test]
    fn a_progress_label_reads_on_the_fill_and_the_rail() {
        // The rail is `extreme_bg_color`; the label straddles both.
        let v = applied();
        assert!(contrast(PROGRESS_LABEL, progress_fill()) >= 4.5);
        assert!(contrast(PROGRESS_LABEL, v.extreme_bg_color) >= 4.5);
        // WCAG 1.4.11: the filled part still stands off the rail.
        assert!(contrast(progress_fill(), v.extreme_bg_color) >= 3.0);
    }

    #[test]
    fn selected_text_reads_on_every_selection_fill() {
        let v = applied();
        let text = v.selection.stroke.color;
        // The etable and record grid stripe: the accent at 35 % over the row.
        for under in [v.panel_fill, v.window_fill, v.faint_bg_color] {
            let stripe = under.lerp_to_gamma(p::ACCENT_DEFAULT, 0.35);
            assert!(
                contrast(text, stripe) >= 4.5,
                "on the stripe over {under:?}"
            );
        }
        assert!(contrast(text, v.selection.bg_fill) >= 4.5);
        // The value box of a slider selects its text on the slider's fill.
        assert!(contrast(text, slider_fill()) >= 4.5);
    }

    #[test]
    fn a_sliders_fill_is_darker_than_its_rail() {
        // The rail is what is left to fill: it is the lighter of the two.
        assert!(luminance(slider_fill()) < luminance(RAIL));
        assert!(contrast(slider_fill(), p::NEUTRAL_BG_PANEL) >= 3.0);
    }

    #[test]
    fn a_checkbox_keeps_its_corners() {
        // At half the box or more egui's rounded rect is a circle: the
        // checkbox would read as a radio button.
        let icon = Style::default().spacing.icon_width;
        assert!(f32::from(ROUND_CHECKBOX) * 3.0 <= icon + 2.0);
        assert!(
            f32::from(ROUND_WIDGET) * 2.0 >= icon,
            "the override is still needed"
        );
    }

    #[test]
    fn it_is_a_light_theme_with_a_hard_shadow() {
        let v = applied();
        assert!(!v.dark_mode);
        assert!(luminance(v.panel_fill) > 0.8);
        assert_eq!(v.window_shadow.blur, 0);
        assert_eq!(v.window_shadow.offset, [SHADOW_OFFSET, SHADOW_OFFSET]);
        assert_eq!(v.window_corner_radius, CornerRadius::same(ROUND_WINDOW));
    }
}
