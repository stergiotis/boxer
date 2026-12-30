//! The IDS button kinds: egui's button, coloured by what it is for.
//!
//! A kind names the button's role — the one primary action of a view, a
//! destructive one, a quiet one — and resolves it to semantic palette tokens
//! (ADR-0273). egui's button reads its fill, stroke and text colour from
//! `widgets.{inactive,hovered,active}` for the state it is in, so the
//! wrapper writes the kind's colours into those three slots for the button's
//! own `ui` call and puts them back, the way [`super::slider::IdsSlider`]
//! does for the rail. Stroke widths, corner radii and the hover expansion
//! stay the theme's; a kind changes colours and, for the two ghost kinds,
//! whether a frame is drawn at rest.
//!
//! The colours are a table per theme rather than one rule over the role
//! tokens, because the themes disagree about which emphasis clears 4.5:1
//! under text on a fill: light text on `accent.default` does on the dark
//! spine and does not on `fresh`, which therefore rests a primary button on
//! `accent.strong`. The tests hold every kind, state and theme to the
//! contrast it needs.

use std::sync::atomic::{AtomicBool, Ordering};

use egui::style::WidgetVisuals;
use egui::{Button, Color32, Response, Ui, Vec2, Visuals, Widget, vec2};

use super::tokens::palette_fresh_generated as f;
use super::tokens::palette_generated as p;
use super::tokens::{self, Theme};

/// Button kinds. The discriminants are the wire values of the `kind` method
/// on the `button` IDL node and match `ButtonKindE` in the Go bindings.
pub const KIND_SECONDARY: u8 = 0;
pub const KIND_PRIMARY: u8 = 1;
pub const KIND_TERTIARY: u8 = 2;
pub const KIND_GHOST: u8 = 3;
pub const KIND_DANGER: u8 = 4;
pub const KIND_DANGER_GHOST: u8 = 5;

/// Set by [`super::apply_tour_neutral_overrides`]: a screenshot tour wants
/// hover and press strokes to look like rest, and a kind must not undo that.
static TOUR_NEUTRAL: AtomicBool = AtomicBool::new(false);

pub(super) fn set_tour_neutral() {
    TOUR_NEUTRAL.store(true, Ordering::Relaxed);
}

pub(super) fn tour_neutral() -> bool {
    TOUR_NEUTRAL.load(Ordering::Relaxed)
}

/// Wraps a built [`egui::Button`] with its kind; add it where the button
/// would be added. A [`KIND_SECONDARY`] or unknown kind keeps the theme's
/// colours.
///
/// The wrapper also holds a button to one size. egui frames a hovered or
/// pressed button with margins that add up to `button_padding` whatever the
/// stroke and expansion; at rest without a frame it keeps only the inner
/// margin, `button_padding + expansion - stroke`, so with the themes' hairline
/// rest stroke it is a point narrower on every side and hovering it pushes
/// what follows. Setting the rest state's expansion to its stroke width for
/// the button's own `ui` call brings the unframed margin to `button_padding`.
/// Nothing is drawn with that expansion: a selected button, which is framed at
/// rest, does not get it.
pub struct IdsButton<'a> {
    /// The button without `small` and `frame_when_inactive`, which egui does
    /// not let a wrapper read; the wrapper applies both.
    pub button: Button<'a>,
    /// One of the `KIND_*` constants.
    pub kind: u8,
    /// Whether the button draws its frame at rest; the ghost kinds never do.
    pub frame_when_inactive: bool,
    /// Take at rest the width and height of the framed states. Has no effect
    /// on a button framed at rest.
    pub reserve: bool,
    /// As low as its text and never narrower than egui's icon width, so that
    /// one holding a single glyph, a tree's fold arrow, can still be hit. It
    /// is the same size in every state, reserving or not ([`small_padding`]).
    pub small: bool,
    /// The button's own `selected`, for one of several choices; `None` for any
    /// other button. A selected button is framed at rest whatever its kind and
    /// `frame_when_inactive`, since the frame's fill is all that shows a
    /// selection. For the same reason a choice that is not selected never
    /// hovers in the selection's fill ([`hover_unlike_selection`]).
    pub choice: Option<bool>,
}

/// The least width of a small button: egui's icon width.
const SMALL_MIN_WIDTH: f32 = 14.0;

/// Whether a button of `kind` with `frame_when_inactive` draws no frame at
/// rest: the ghost kinds never do.
fn rests_unframed(kind: u8, frame_when_inactive: bool) -> bool {
    !frame_when_inactive || matches!(kind, KIND_GHOST | KIND_DANGER_GHOST)
}

impl Widget for IdsButton<'_> {
    fn ui(self, ui: &mut Ui) -> Response {
        self.show(ui, tokens::theme::active())
    }
}

impl IdsButton<'_> {
    fn show(self, ui: &mut Ui, theme: Theme) -> Response {
        let IdsButton {
            button,
            kind,
            frame_when_inactive,
            reserve,
            small,
            choice,
        } = self;
        let selected = choice == Some(true);
        let quiet = rests_unframed(kind, frame_when_inactive);
        let button = button.frame_when_inactive(!quiet || selected);
        let states = states(theme, kind);
        let reserve_rest = quiet && !selected && (reserve || small);
        if states.is_none() && !reserve_rest && !small && choice != Some(false) {
            return ui.add(button);
        }

        let visuals = ui.visuals_mut();
        let saved = (
            visuals.widgets.inactive,
            visuals.widgets.hovered,
            visuals.widgets.active,
            visuals.override_text_color,
            visuals.weak_text_color,
        );
        let rest = visuals.widgets.inactive;
        if let Some(states) = states {
            // The overlay sets an override text colour, which egui prefers to
            // the per-state foreground; the kind's text colour needs it gone.
            visuals.override_text_color = None;
            paint(&mut visuals.widgets.inactive, states[0]);
            paint(&mut visuals.widgets.hovered, states[1]);
            paint(&mut visuals.widgets.active, states[2]);
            if let Some(weak) = weak_text(&states) {
                visuals.weak_text_color = Some(weak);
            }
        }
        if reserve_rest {
            reserve_rest_frame(&mut visuals.widgets.inactive);
        }
        if choice == Some(false) {
            hover_unlike_selection(visuals);
        }
        if states.is_some() && tour_neutral() {
            let rest = visuals.widgets.inactive.bg_stroke;
            visuals.widgets.hovered.bg_stroke = rest;
            visuals.widgets.active.bg_stroke = rest;
        }
        let response = if small {
            // Not egui's `small`: see `small_padding`.
            let spacing = ui.spacing_mut();
            let saved = (spacing.button_padding, spacing.interact_size.y);
            spacing.button_padding = small_padding(spacing.button_padding.x, &rest, quiet, reserve);
            spacing.interact_size.y = 0.0;
            let response = ui.add(button.min_size(vec2(SMALL_MIN_WIDTH, 0.0)));
            let spacing = ui.spacing_mut();
            spacing.button_padding = saved.0;
            spacing.interact_size.y = saved.1;
            response
        } else {
            ui.add(button)
        };
        let visuals = ui.visuals_mut();
        visuals.widgets.inactive = saved.0;
        visuals.widgets.hovered = saved.1;
        visuals.widgets.active = saved.2;
        visuals.override_text_color = saved.3;
        visuals.weak_text_color = saved.4;
        response
    }
}

/// The margins of a small button, the same in every state: those egui's own
/// `Button::small` has at rest.
///
/// egui's `small` sets the vertical inner margin to zero in every state. What
/// is left of the frame's margin there is `stroke - expansion`, which differs
/// between the states, so on the dark theme a small button without a frame at
/// rest grew by two points when hovered, and on `fresh` a framed one shrank.
/// Given as the button's padding instead, egui takes stroke and expansion out
/// of the margin in every state and the sum stays. `padding_x` is the theme's
/// button padding and `rest` its rest state.
fn small_padding(padding_x: f32, rest: &WidgetVisuals, quiet: bool, reserve: bool) -> Vec2 {
    let frame = rest.bg_stroke.width - rest.expansion;
    match (quiet, reserve) {
        (false, _) => vec2(padding_x, frame),
        (true, true) => vec2(padding_x, 0.0),
        (true, false) => vec2(padding_x - frame, 0.0),
    }
}

/// The rest state of a button that reserves its frame ([`IdsButton`]).
fn reserve_rest_frame(v: &mut WidgetVisuals) {
    v.expansion = v.bg_stroke.width;
}

/// Keeps the hover fill of a choice that is not selected apart from the
/// selection's. On `fresh` both are the accent tint, so in a list the line
/// under the pointer read as a second selected one; it takes the faint
/// neutral instead, and the theme's ring still says it is under the pointer.
/// A hover fill that already differs stays as it is.
fn hover_unlike_selection(v: &mut Visuals) {
    if v.widgets.hovered.weak_bg_fill == v.selection.bg_fill {
        v.widgets.hovered.weak_bg_fill = v.faint_bg_color;
    }
}

/// One state's colours. `None` leaves that slot as the theme has it.
#[derive(Clone, Copy, Debug, PartialEq)]
struct Paint {
    fill: Option<Color32>,
    stroke: Option<Color32>,
    text: Option<Color32>,
}

const fn all(fill: Color32, stroke: Color32, text: Color32) -> Paint {
    Paint {
        fill: Some(fill),
        stroke: Some(stroke),
        text: Some(text),
    }
}

/// A slot the kind leaves to the theme.
const THEME: Paint = Paint {
    fill: None,
    stroke: None,
    text: None,
};

fn paint(v: &mut WidgetVisuals, pt: Paint) {
    if let Some(c) = pt.fill {
        v.weak_bg_fill = c;
    }
    if let Some(c) = pt.stroke {
        v.bg_stroke.color = c;
    }
    if let Some(c) = pt.text {
        v.fg_stroke.color = c;
    }
}

/// The colour of weak text, a button's shortcut, on a kind with a fill of its
/// own; `None` for the others, which keep the theme's. The theme's weak colour
/// is made for its grounds and all but vanishes on a role fill, so there the
/// shortcut takes the label's colour. The states share one text colour, which
/// egui needs: it lays the shortcut out before it knows the state.
fn weak_text(states: &[Paint; 3]) -> Option<Color32> {
    match states[0].fill {
        Some(fill) if fill != CLEAR => states[0].text,
        _ => None,
    }
}

/// Inactive, hovered and active colours of a kind under a theme; `None` for
/// the kinds that take the theme's button unchanged.
fn states(theme: Theme, kind: u8) -> Option<[Paint; 3]> {
    match theme {
        Theme::Dark => dark(kind),
        Theme::Fresh => fresh(kind),
    }
}

const CLEAR: Color32 = Color32::TRANSPARENT;

/// The IDS dark spine: role fills are light, so text on them is
/// `bg.extreme` and hover moves one emphasis lighter.
fn dark(kind: u8) -> Option<[Paint; 3]> {
    let ring = p::NEUTRAL_TEXT_EXTREME;
    Some(match kind {
        KIND_PRIMARY => [
            all(p::ACCENT_DEFAULT, p::ACCENT_DEFAULT, p::NEUTRAL_BG_EXTREME),
            all(p::ACCENT_STRONG, p::ACCENT_STRONG, p::NEUTRAL_BG_EXTREME),
            all(p::ACCENT_STRONG, ring, p::NEUTRAL_BG_EXTREME),
        ],
        KIND_DANGER => [
            all(p::ERROR_DEFAULT, p::ERROR_DEFAULT, p::NEUTRAL_BG_EXTREME),
            all(p::ERROR_STRONG, p::ERROR_STRONG, p::NEUTRAL_BG_EXTREME),
            all(p::ERROR_STRONG, ring, p::NEUTRAL_BG_EXTREME),
        ],
        KIND_TERTIARY => [
            all(CLEAR, p::ACCENT_DEFAULT, p::ACCENT_STRONG),
            all(p::ACCENT_SUBTLE, p::ACCENT_STRONG, p::ACCENT_STRONG),
            all(p::ACCENT_SUBTLE, ring, p::ACCENT_STRONG),
        ],
        // Hover without the theme's accent ring: the stroke takes the
        // theme's hover fill, so only the fill says "hovered".
        KIND_GHOST => [
            THEME,
            Paint {
                stroke: Some(tokens::visuals::hover_fill()),
                ..THEME
            },
            THEME,
        ],
        KIND_DANGER_GHOST => [
            all(CLEAR, CLEAR, p::ERROR_STRONG),
            all(p::ERROR_SUBTLE, p::ERROR_SUBTLE, p::ERROR_STRONG),
            all(p::ERROR_SUBTLE, ring, p::ERROR_STRONG),
        ],
        _ => return None,
    })
}

/// The `fresh` light theme (ADR-0258): role fills are dark, so text on
/// them is `bg.extreme` (near white) and the fill must be the emphasis
/// that clears 4.5:1 under it — `strong` for the accent, whose `default`
/// does not.
fn fresh(kind: u8) -> Option<[Paint; 3]> {
    let ring = f::NEUTRAL_TEXT_EXTREME;
    Some(match kind {
        // The theme's hover ring is a hairline, too faint on a filled
        // button to say "hovered" by itself, so hover deepens the fill a
        // step past `strong` — the way danger steps from `default` to
        // `strong` — and the ring takes the fill's colour.
        KIND_PRIMARY => [
            all(f::ACCENT_STRONG, f::ACCENT_STRONG, f::NEUTRAL_BG_EXTREME),
            all(
                fresh_primary_hover(),
                fresh_primary_hover(),
                f::NEUTRAL_BG_EXTREME,
            ),
            all(f::ACCENT_STRONG, ring, f::NEUTRAL_BG_EXTREME),
        ],
        KIND_DANGER => [
            all(f::ERROR_DEFAULT, f::ERROR_DEFAULT, f::NEUTRAL_BG_EXTREME),
            all(f::ERROR_STRONG, f::ERROR_STRONG, f::NEUTRAL_BG_EXTREME),
            all(f::ERROR_STRONG, ring, f::NEUTRAL_BG_EXTREME),
        ],
        KIND_TERTIARY => [
            all(CLEAR, f::ACCENT_DEFAULT, f::ACCENT_STRONG),
            all(f::ACCENT_SUBTLE, f::ACCENT_STRONG, f::ACCENT_STRONG),
            all(f::ACCENT_SUBTLE, ring, f::ACCENT_STRONG),
        ],
        KIND_GHOST => [
            THEME,
            Paint {
                stroke: Some(f::ACCENT_SUBTLE),
                ..THEME
            },
            THEME,
        ],
        KIND_DANGER_GHOST => [
            all(CLEAR, CLEAR, f::ERROR_STRONG),
            all(f::ERROR_SUBTLE, f::ERROR_SUBTLE, f::ERROR_STRONG),
            all(f::ERROR_SUBTLE, ring, f::ERROR_STRONG),
        ],
        _ => return None,
    })
}

/// The fresh primary button's hover fill: `accent.strong` a fifth of the way
/// to ink. The palette has no emphasis past `strong`.
fn fresh_primary_hover() -> Color32 {
    f::ACCENT_STRONG.lerp_to_gamma(f::NEUTRAL_TEXT_EXTREME, 0.2)
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;
    use egui::Rect;
    use tokens::density::Density;

    /// A filled kind's hover must be visible without its ring: under the
    /// fresh theme the ring is a hairline.
    #[test]
    fn a_fresh_filled_kind_changes_its_fill_on_hover() {
        for kind in [KIND_PRIMARY, KIND_DANGER] {
            let [rest, hover, _] = fresh(kind).unwrap();
            assert_ne!(rest.fill, hover.fill, "kind {kind}");
        }
    }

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

    pub(in crate::style) fn contrast(a: Color32, b: Color32) -> f32 {
        let (la, lb) = (luminance(a), luminance(b));
        (la.max(lb) + 0.05) / (la.min(lb) + 0.05)
    }

    const KINDS: [u8; 5] = [
        KIND_PRIMARY,
        KIND_TERTIARY,
        KIND_GHOST,
        KIND_DANGER,
        KIND_DANGER_GHOST,
    ];

    /// The surfaces a button is placed on, per theme.
    fn grounds(theme: Theme) -> [Color32; 2] {
        match theme {
            Theme::Dark => [p::NEUTRAL_BG_PANEL, p::NEUTRAL_BG_SURFACE],
            Theme::Fresh => [f::NEUTRAL_BG_PANEL, f::NEUTRAL_BG_SURFACE],
        }
    }

    /// Body text needs 4.5:1 (WCAG 1.4.3) against what is behind it: the
    /// kind's fill, or the ground when the fill is clear.
    #[test]
    fn every_label_is_readable_in_every_state() {
        for theme in [Theme::Dark, Theme::Fresh] {
            for kind in KINDS {
                for (si, st) in states(theme, kind).unwrap().iter().enumerate() {
                    let Some(text) = st.text else { continue };
                    let behind: Vec<Color32> = match st.fill {
                        Some(fill) if fill != CLEAR => vec![fill],
                        _ => grounds(theme).to_vec(),
                    };
                    for b in behind {
                        let r = contrast(text, b);
                        assert!(r >= 4.5, "{theme:?} kind {kind} state {si}: {r:.2}:1");
                    }
                }
            }
        }
    }

    /// The shortcut on a filled kind is read against every state's fill.
    #[test]
    fn a_shortcut_is_readable_on_a_filled_kind() {
        for theme in [Theme::Dark, Theme::Fresh] {
            for kind in [KIND_PRIMARY, KIND_DANGER] {
                let states = states(theme, kind).unwrap();
                let weak = weak_text(&states).unwrap();
                for (si, st) in states.iter().enumerate() {
                    let r = contrast(weak, st.fill.unwrap());
                    assert!(r >= 4.5, "{theme:?} kind {kind} state {si}: {r:.2}:1");
                }
            }
            for kind in [KIND_TERTIARY, KIND_GHOST, KIND_DANGER_GHOST] {
                assert_eq!(
                    weak_text(&states(theme, kind).unwrap()),
                    None,
                    "kind {kind}"
                );
            }
        }
    }

    /// A filled kind must be told from its ground (WCAG 1.4.11, 3:1) — by
    /// its fill, since its rest stroke is the fill's own colour.
    #[test]
    fn filled_kinds_stand_out_from_the_ground() {
        for theme in [Theme::Dark, Theme::Fresh] {
            for kind in [KIND_PRIMARY, KIND_DANGER] {
                let fill = states(theme, kind).unwrap()[0].fill.unwrap();
                for g in grounds(theme) {
                    let r = contrast(fill, g);
                    assert!(r >= 3.0, "{theme:?} kind {kind}: {r:.2}:1");
                }
            }
        }
    }

    /// An outline is the tertiary button's only boundary at rest.
    #[test]
    fn the_tertiary_outline_can_be_seen() {
        for theme in [Theme::Dark, Theme::Fresh] {
            let stroke = states(theme, KIND_TERTIARY).unwrap()[0].stroke.unwrap();
            for g in grounds(theme) {
                let r = contrast(stroke, g);
                assert!(r >= 3.0, "{theme:?}: {r:.2}:1");
            }
        }
    }

    #[test]
    fn secondary_and_unknown_kinds_are_the_theme_button() {
        for theme in [Theme::Dark, Theme::Fresh] {
            assert!(states(theme, KIND_SECONDARY).is_none());
            assert!(states(theme, 200).is_none());
        }
    }

    /// A button that rests unframed and reserves its frame allocates the
    /// size it has when hovered, in both themes; without the reserve it is
    /// narrower at rest, which is what moved a segmented bar on hover.
    #[test]
    fn a_reserved_unframed_button_keeps_its_size_on_hover() {
        for theme in [Theme::Dark, Theme::Fresh] {
            let style = || {
                let mut style = egui::Style::default();
                tokens::apply_spacing(&mut style.spacing, tokens::density::Density::Standard);
                match theme {
                    Theme::Dark => {
                        tokens::apply_visuals(&mut style.visuals);
                        tokens::apply_rounding(&mut style.visuals);
                        tokens::apply_stroke(&mut style.visuals);
                    }
                    Theme::Fresh => {
                        super::super::fresh::apply(&mut style, tokens::density::Density::Standard);
                    }
                }
                style
            };
            let classes = egui::widget_style::Classes::default();
            let unframed = |style: &egui::Style| {
                // egui's unframed rest layout: the inner margin alone.
                let f =
                    style.button_style(&classes, egui::widget_style::WidgetState::Inactive).frame;
                egui::epaint::MarginF32::from(f.inner_margin)
            };
            let hovered = |style: &egui::Style| {
                style
                    .button_style(&classes, egui::widget_style::WidgetState::Hovered)
                    .frame
                    .total_margin()
            };
            let plain = style();
            assert_ne!(
                unframed(&plain),
                hovered(&plain),
                "{theme:?}: the defect this guards"
            );
            let mut reserved = style();
            reserve_rest_frame(&mut reserved.visuals.widgets.inactive);
            assert_eq!(unframed(&reserved), hovered(&reserved), "{theme:?}");
        }
    }

    /// In a list the line under the pointer must not pass for the selected
    /// one, whatever the kind; and its label still reads.
    #[test]
    fn a_choice_not_taken_hovers_unlike_the_selection() {
        for theme in [Theme::Dark, Theme::Fresh] {
            let mut style = egui::Style::default();
            match theme {
                Theme::Dark => tokens::apply_visuals(&mut style.visuals),
                Theme::Fresh => {
                    super::super::fresh::apply(&mut style, tokens::density::Density::Standard);
                }
            }
            for kind in std::iter::once(KIND_SECONDARY).chain(KINDS) {
                let mut v = style.visuals.clone();
                if let Some(states) = states(theme, kind) {
                    paint(&mut v.widgets.hovered, states[1]);
                }
                hover_unlike_selection(&mut v);
                let hovered = v.widgets.hovered;
                assert_ne!(
                    hovered.weak_bg_fill, v.selection.bg_fill,
                    "{theme:?} kind {kind}"
                );
                let r = contrast(hovered.fg_stroke.color, hovered.weak_bg_fill);
                assert!(r >= 4.5, "{theme:?} kind {kind}: {r:.2}:1");
            }
        }
    }

    /// How far two colours are apart in the channel that differs most. A
    /// contrast ratio would miss a tint as light as its ground.
    fn apart(a: Color32, b: Color32) -> u8 {
        let d = |i: usize| a[i].abs_diff(b[i]);
        d(0).max(d(1)).max(d(2))
    }

    /// What has no ring under the pointer, a ghost button and an entry of a
    /// menu, shows it by the fill alone, so the fill has to differ from the
    /// ground, pressed or not. On the dark theme it was the ground's colour.
    #[test]
    fn a_control_without_a_ring_shows_the_pointer() {
        for theme in [Theme::Dark, Theme::Fresh] {
            let mut style = egui::Style::default();
            match theme {
                Theme::Dark => tokens::apply_visuals(&mut style.visuals),
                Theme::Fresh => super::super::fresh::apply(&mut style, Density::Standard),
            }
            egui::containers::menu::menu_style(&mut style);
            for kind in [KIND_SECONDARY, KIND_GHOST, KIND_DANGER_GHOST] {
                let mut w = style.visuals.widgets.clone();
                if let Some([_, hover, press]) = states(theme, kind) {
                    paint(&mut w.hovered, hover);
                    paint(&mut w.active, press);
                }
                for ground in grounds(theme) {
                    for (state, fill) in [
                        ("hovered", w.hovered.weak_bg_fill),
                        ("pressed", w.active.weak_bg_fill),
                        ("hovered check box", w.hovered.bg_fill),
                        ("pressed check box", w.active.bg_fill),
                    ] {
                        let d = apart(fill, ground);
                        assert!(d >= 12, "{theme:?} kind {kind} {state}: {d}");
                    }
                }
            }
        }
    }

    #[test]
    fn unframed_at_rest() {
        assert!(rests_unframed(KIND_GHOST, true));
        assert!(rests_unframed(KIND_DANGER_GHOST, true));
        assert!(rests_unframed(KIND_SECONDARY, false));
        assert!(!rests_unframed(KIND_TERTIARY, true));
    }

    /// The fill is all that shows a selection, so a button without a frame at
    /// rest paints one when it is selected; an unselected one does not.
    #[test]
    fn a_selected_button_shows_at_rest() {
        let fills = |kind: u8, selected: bool| {
            let ctx = egui::Context::default();
            super::super::apply_style_only(&ctx, tokens::density::Density::Standard);
            let mut out = ctx.run_ui(egui::RawInput::default(), |ui| {
                ui.add(IdsButton {
                    button: Button::new("x").selected(selected),
                    kind,
                    frame_when_inactive: false,
                    reserve: true,
                    small: false,
                    choice: Some(selected),
                });
            });
            out.textures_delta.clear();
            out.shapes
                .iter()
                .filter(
                    |s| matches!(&s.shape, egui::Shape::Rect(r) if r.fill != Color32::TRANSPARENT),
                )
                .count()
        };
        for kind in KINDS {
            assert_eq!(fills(kind, false), 0, "kind {kind}");
            assert_eq!(fills(kind, true), 1, "kind {kind}");
        }
    }

    #[derive(Clone, Copy, Debug, PartialEq)]
    enum At {
        Rest,
        Hovered,
        Pressed,
    }

    #[derive(Clone, Copy, Debug)]
    struct Spec {
        kind: u8,
        frame_when_inactive: bool,
        small: bool,
        reserve: bool,
        choice: Option<bool>,
    }

    /// A context in the look of `theme`, whichever this process runs with.
    pub(in crate::style) fn styled(theme: Theme, density: Density) -> egui::Context {
        let ctx = egui::Context::default();
        ctx.global_style_mut(|style| {
            tokens::apply_spacing(&mut style.spacing, density);
            match theme {
                Theme::Dark => {
                    tokens::apply_visuals(&mut style.visuals);
                    tokens::apply_rounding(&mut style.visuals);
                    tokens::apply_stroke(&mut style.visuals);
                }
                Theme::Fresh => super::super::fresh::apply(style, density),
            }
            tokens::apply_typography(style, density);
        });
        ctx
    }

    /// Draws a button as the interpreter builds it from `spec` and returns the
    /// rectangle it allocates and the one its frame is painted in, if it has
    /// one, once the pointer has settled as `at` says.
    fn drawn(theme: Theme, density: Density, spec: Spec, at: At) -> (Rect, Option<Rect>) {
        let ctx = styled(theme, density);
        let mut rect = Rect::NOTHING;
        let mut painted = None;
        for pass in 0..4 {
            let mut input = egui::RawInput::default();
            if at != At::Rest && pass == 1 {
                input.events.push(egui::Event::PointerMoved(rect.center()));
            }
            if at == At::Pressed && pass == 2 {
                input.events.push(egui::Event::PointerButton {
                    pos: rect.center(),
                    button: egui::PointerButton::Primary,
                    pressed: true,
                    modifiers: egui::Modifiers::NONE,
                });
            }
            let mut out = ctx.run_ui(input, |ui| {
                ui.add_space(20.0);
                let button = Button::new("Hexagon");
                let button = match spec.choice {
                    Some(on) => button.selected(on),
                    None => button,
                };
                let r = IdsButton {
                    button,
                    kind: spec.kind,
                    frame_when_inactive: spec.frame_when_inactive,
                    reserve: spec.reserve,
                    small: spec.small,
                    choice: spec.choice,
                }
                .show(ui, theme);
                rect = r.rect;
                if pass == 3 {
                    assert_eq!(r.hovered(), at != At::Rest, "{spec:?} {at:?}");
                    assert_eq!(
                        r.is_pointer_button_down_on(),
                        at == At::Pressed,
                        "{spec:?} {at:?}"
                    );
                }
            });
            out.textures_delta.clear();
            // The panel's own ground is a rectangle too, and larger.
            painted = out.shapes.iter().find_map(|s| match &s.shape {
                egui::Shape::Rect(r) if r.rect.height() < 100.0 => Some(r.rect),
                _ => None,
            });
        }
        (rect, painted)
    }

    fn specs(small: bool) -> Vec<Spec> {
        let mut out = Vec::new();
        for kind in std::iter::once(KIND_SECONDARY).chain(KINDS) {
            for frame_when_inactive in [true, false] {
                for reserve in [true, false] {
                    for choice in [None, Some(false), Some(true)] {
                        out.push(Spec {
                            kind,
                            frame_when_inactive,
                            small,
                            reserve,
                            choice,
                        });
                    }
                }
            }
        }
        out
    }

    pub(in crate::style) const DENSITIES: [Density; 3] =
        [Density::Tight, Density::Standard, Density::Roomy];

    /// Several buttons of a list stand a point apart, so a selected one must
    /// not be drawn over its neighbours while nothing points at it.
    #[test]
    fn a_selected_reserving_button_is_drawn_inside_its_rect() {
        let mut bad = Vec::new();
        for theme in [Theme::Dark, Theme::Fresh] {
            for density in DENSITIES {
                for spec in specs(true).into_iter().chain(specs(false)) {
                    if !spec.reserve || spec.choice != Some(true) {
                        continue;
                    }
                    let (rect, painted) = drawn(theme, density, spec, At::Rest);
                    let painted = painted.expect("a selected button is framed");
                    if !rect.contains_rect(painted) {
                        bad.push(format!(
                            "{theme:?} {density:?} {spec:?}: {painted:?} of {rect:?}"
                        ));
                    }
                }
            }
        }
        assert!(bad.is_empty(), "{} cases\n{}", bad.len(), bad.join("\n"));
    }

    /// A small button has no vertical padding for its frame to come out of,
    /// and is what lists and rows of text are made of.
    #[test]
    fn a_small_button_keeps_its_size_in_every_state() {
        let mut bad = Vec::new();
        for theme in [Theme::Dark, Theme::Fresh] {
            for density in DENSITIES {
                for spec in specs(true) {
                    let rest = drawn(theme, density, spec, At::Rest).0.size();
                    for at in [At::Hovered, At::Pressed] {
                        let size = drawn(theme, density, spec, at).0.size();
                        if size != rest {
                            bad.push(format!(
                                "{theme:?} {density:?} {spec:?} {at:?}: {size:?}, rest {rest:?}"
                            ));
                        }
                    }
                }
            }
        }
        assert!(bad.is_empty(), "{} cases\n{}", bad.len(), bad.join("\n"));
    }

    /// At rest a small button takes what egui's own does, so holding its size
    /// moves nothing that is not pointed at. The one exception is a selected
    /// button of a quiet kind that does not reserve: egui frames it a point
    /// larger on every side than its unselected neighbours.
    #[test]
    fn a_small_button_rests_at_the_size_of_eguis() {
        for theme in [Theme::Dark, Theme::Fresh] {
            for density in DENSITIES {
                for spec in specs(true) {
                    let quiet = rests_unframed(spec.kind, spec.frame_when_inactive);
                    if quiet && (spec.reserve || spec.choice == Some(true)) {
                        continue;
                    }
                    let ctx = styled(theme, density);
                    let mut egui_size = Vec2::ZERO;
                    ctx.run_ui(egui::RawInput::default(), |ui| {
                        let button = Button::new("Hexagon").small().frame_when_inactive(!quiet);
                        egui_size = ui.add(button).rect.size();
                    })
                    .textures_delta
                    .clear();
                    let ours = drawn(theme, density, spec, At::Rest).0.size();
                    assert_eq!(ours, egui_size, "{theme:?} {density:?} {spec:?}");
                }
            }
        }
    }

    /// Taking a choice moves nothing: a small button, or one that reserves its
    /// frame, is the same size selected and not.
    #[test]
    fn a_choice_keeps_its_size_when_taken() {
        for theme in [Theme::Dark, Theme::Fresh] {
            for density in DENSITIES {
                for spec in specs(true).into_iter().chain(specs(false)) {
                    if spec.choice != Some(false) || !(spec.small || spec.reserve) {
                        continue;
                    }
                    let taken = Spec {
                        choice: Some(true),
                        ..spec
                    };
                    assert_eq!(
                        drawn(theme, density, spec, At::Rest).0.size(),
                        drawn(theme, density, taken, At::Rest).0.size(),
                        "{theme:?} {density:?} {spec:?}"
                    );
                }
            }
        }
    }

    #[test]
    fn the_override_does_not_outlive_the_button() {
        let ctx = egui::Context::default();
        super::super::apply_style_only(&ctx, tokens::density::Density::Standard);
        ctx.run_ui(egui::RawInput::default(), |ui| {
            let before = ui.style().as_ref().clone();
            for spec in specs(true).into_iter().chain(specs(false)) {
                ui.add(IdsButton {
                    button: Button::new("x"),
                    kind: spec.kind,
                    frame_when_inactive: spec.frame_when_inactive,
                    reserve: spec.reserve,
                    small: spec.small,
                    choice: spec.choice,
                });
            }
            assert_eq!(before, **ui.style());
        })
        .textures_delta
        .clear();
    }
}
