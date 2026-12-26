//! One row of a navigation list in a side pane.
//!
//! The rows of such a list used to be small ghost buttons. A button is as wide
//! as its label, grows its highlight past its rectangle when hovered, opens
//! its tooltip over the rows under it, and on the dark theme hovers in the
//! fill of the pane it stands in. [`ListRow`] is as wide as the pane, draws
//! everything it draws inside its rectangle, is the same height in every
//! state, and puts its tooltip beside the list.
//!
//! What is cut first when the row is too narrow is decided here, because only
//! the client knows the widths: the state text goes first, then the label is
//! cut. The text at the right edge stays, up to half the row.

use std::sync::Arc;

use egui::containers::Tooltip;
use egui::emath::GuiRounding as _;
use egui::{
    Color32, Galley, Id, Rect, RectAlign, Response, RichText, Sense, Stroke, StrokeKind, TextStyle,
    TextWrapMode, Ui, Widget, WidgetInfo, WidgetText, WidgetType, pos2, vec2,
};

use super::button::tour_neutral;
use super::tokens::palette_fresh_generated as f;
use super::tokens::palette_generated as p;
use super::tokens::{self, Theme, spacing::PX_TABLE, stroke};

/// Tones of the state text. The discriminants are the wire values of the
/// `stateTone` method on the `listRow` IDL node and match `styletokens.Tone`.
pub const TONE_NEUTRAL: u8 = 0;
pub const TONE_PRIMARY: u8 = 1;
pub const TONE_SUCCESS: u8 = 2;
pub const TONE_WARNING: u8 = 3;
pub const TONE_ERROR: u8 = 4;
pub const TONE_INFO: u8 = 5;

/// The padding above and below the text: the hairline padding of the tight and
/// the standard density. The density reaches a widget only through egui's
/// spacing, which has no field for this one.
const PAD_Y: f32 = PX_TABLE[0][1];

/// Where the tooltip goes: right of the row, else left of it. Under it or
/// over it, where it covers other rows, only when neither side has room.
const BESIDE: [RectAlign; 5] = [
    RectAlign::LEFT_START,
    RectAlign::RIGHT_END,
    RectAlign::LEFT_END,
    RectAlign::BOTTOM_START,
    RectAlign::TOP_START,
];

/// One row, built from its label and added where it is to be drawn.
pub struct ListRow {
    id: Id,
    label: String,
    marked: bool,
    /// A glyph before the label.
    pub icon: String,
    /// A few words after the label, small and weak.
    pub state: String,
    /// The state's tone, one of the `TONE_*` constants.
    pub state_tone: u8,
    /// Small text at the row's right edge.
    pub right: String,
    /// Steps of indentation. The highlight keeps the full width.
    pub indent: u32,
    /// The tooltip. The label and the state are put before it when they are
    /// cut.
    pub tip: String,
    /// The accessible name, by default the row's texts.
    pub name: Option<String>,
}

impl ListRow {
    /// A row labelled `label`; `marked` when what it stands for is shown. `id`
    /// is what the row keeps its focus and its accessibility node under.
    pub fn new(id: Id, label: String, marked: bool) -> Self {
        Self {
            id,
            label,
            marked,
            icon: String::new(),
            state: String::new(),
            state_tone: TONE_NEUTRAL,
            right: String::new(),
            indent: 0,
            tip: String::new(),
            name: None,
        }
    }
}

impl Widget for ListRow {
    fn ui(self, ui: &mut Ui) -> Response {
        self.show(ui, tokens::theme::active())
    }
}

/// The laid-out texts of a row.
struct Texts {
    icon: Option<Arc<Galley>>,
    label: Arc<Galley>,
    state: Option<Arc<Galley>>,
    right: Option<Arc<Galley>>,
    /// Some text is not drawn whole.
    cut: bool,
}

impl ListRow {
    fn show(self, ui: &mut Ui, theme: Theme) -> Response {
        let ink = Ink::of(theme);
        let pad_x = ui.spacing().button_padding.x;
        let gap = ui.spacing().icon_spacing;
        let indent = self.indent as f32 * ui.spacing().indent;
        let around = 2.0 * pad_x + indent;
        let room = ui.available_width();
        let (width, texts) = if ui.is_sizing_pass() || !room.is_finite() {
            let texts = self.texts(ui, f32::INFINITY, gap, &ink);
            let natural = texts.width(gap) + around;
            (natural, texts)
        } else {
            (room, self.texts(ui, room - around, gap, &ink))
        };
        // Whole points, or the gaps between the rows of a list are drawn a
        // pixel wider here than there.
        let height = ui.text_style_height(&TextStyle::Button).ceil() + 2.0 * PAD_Y;
        let (_, rect) = ui.allocate_space(vec2(width, height));
        let response = ui.interact(rect, self.id, Sense::click());

        let cut = texts.cut;
        if ui.is_rect_visible(rect) {
            let look = ink.look(
                self.marked,
                response.hovered(),
                response.is_pointer_button_down_on(),
                response.has_focus() && !tour_neutral(),
            );
            if look.fill != Color32::TRANSPARENT || look.stroke != Stroke::NONE {
                let radius = ui.visuals().widgets.inactive.corner_radius;
                ui.painter().rect(rect, radius, look.fill, look.stroke, StrokeKind::Inside);
            }
            texts.paint(ui, rect.shrink2(vec2(pad_x, 0.0)), indent, gap);
            if let Some(cursor) = ui.visuals().interact_cursor
                && response.hovered()
            {
                ui.ctx().set_cursor_icon(cursor);
            }
        }
        // The arrow keys move the focus from row to row, past the edge of a
        // scrolled list too.
        if response.gained_focus() {
            response.scroll_to_me(None);
        }

        let name = self.name.clone().unwrap_or_else(|| self.spoken());
        response
            .widget_info(|| WidgetInfo::labeled(WidgetType::Button, ui.is_enabled(), name.clone()));
        // Selected rather than toggled, egui's reading of a button's
        // `selected`: pressing a marked row again need not unmark it.
        ui.ctx().accesskit_node_builder(response.id, |b| b.set_selected(self.marked));

        if let Some(tip) = self.tooltip(cut) {
            for tooltip in [
                Tooltip::for_enabled(&response),
                Tooltip::for_disabled(&response),
            ] {
                beside(tooltip, rect.intersect(ui.clip_rect()), &tip);
            }
        }
        response
    }

    fn texts(&self, ui: &Ui, room: f32, gap: f32, ink: &Ink) -> Texts {
        let mut cut = false;
        let mut lay = |text: &str, style: TextStyle, color: Color32, room: f32| {
            if text.is_empty() {
                return None;
            }
            let text = WidgetText::from(RichText::new(text).color(color));
            let g = text.into_galley(ui, Some(TextWrapMode::Truncate), room.max(0.0), style);
            cut |= g.elided;
            Some(g)
        };
        let taken = |g: &Option<Arc<Galley>>| g.as_ref().map_or(0.0, |g| g.size().x + gap);
        let label_ink = if self.marked {
            ink.marked_text
        } else {
            ink.text
        };
        let icon = lay(&self.icon, TextStyle::Button, label_ink, room);
        let right = lay(&self.right, TextStyle::Small, ink.weak, room / 2.0);
        let room = room - taken(&icon) - taken(&right);
        // An empty label still gives the row its place in the layout.
        let label = lay(
            if self.label.is_empty() {
                " "
            } else {
                &self.label
            },
            TextStyle::Button,
            label_ink,
            room,
        )
        .expect("a text that is not empty is laid out");
        let room = room - label.size().x - gap;
        let state = lay(
            &self.state,
            TextStyle::Small,
            ink.tone(self.state_tone),
            room,
        );
        // Less than a couple of letters and an ellipsis says nothing.
        let least = 2.0 * ui.text_style_height(&TextStyle::Small);
        let state = state.filter(|g| !g.elided || room >= least);
        Texts {
            icon,
            label,
            state,
            right,
            cut,
        }
    }

    /// The row's texts as one, for the accessibility tree.
    fn spoken(&self) -> String {
        let texts = [&self.label, &self.state, &self.right];
        texts.into_iter().filter(|t| !t.is_empty()).cloned().collect::<Vec<_>>().join(" ")
    }

    /// The tooltip's text: the caller's, after the row's own texts when they
    /// are cut and it does not open with them.
    fn tooltip(&self, cut: bool) -> Option<String> {
        if !cut {
            return (!self.tip.is_empty()).then(|| self.tip.clone());
        }
        let texts = [&self.label, &self.state, &self.right];
        let whole =
            texts.into_iter().filter(|t| !t.is_empty()).cloned().collect::<Vec<_>>().join(" · ");
        if self.tip.is_empty() {
            Some(whole)
        } else if self.tip.starts_with(&whole) {
            Some(self.tip.clone())
        } else {
            Some(format!("{whole}\n{}", self.tip))
        }
    }
}

impl Texts {
    fn width(&self, gap: f32) -> f32 {
        let after = |g: &Option<Arc<Galley>>| g.as_ref().map_or(0.0, |g| g.size().x + gap);
        self.label.size().x + after(&self.icon) + after(&self.state) + after(&self.right)
    }

    fn paint(self, ui: &Ui, inner: Rect, indent: f32, gap: f32) {
        // Every galley's sections carry their own colour.
        let put = |g: Arc<Galley>, x: f32| {
            let at = pos2(x, inner.center().y - g.size().y / 2.0).round_ui();
            ui.painter().galley(at, g, Color32::PLACEHOLDER);
        };
        if let Some(g) = self.right {
            let x = inner.right() - g.size().x;
            put(g, x);
        }
        let mut x = inner.left() + indent;
        for g in [self.icon, Some(self.label), self.state].into_iter().flatten() {
            let next = x + g.size().x + gap;
            put(g, x);
            x = next;
        }
    }
}

/// Shows `tooltip`, when it is open, beside `row`.
fn beside(mut tooltip: Tooltip<'_>, row: Rect, text: &str) {
    tooltip.popup =
        tooltip.popup.anchor(row).align(RectAlign::RIGHT_START).align_alternatives(&BESIDE);
    tooltip.show(|ui| {
        // As egui's `on_hover_text`: the width it may have, not the one it
        // had for another row's text.
        ui.set_max_width(ui.spacing().tooltip_width);
        ui.add(egui::Label::new(text));
    });
}

/// How a row looks in one state.
#[derive(Clone, Copy, Debug, PartialEq)]
struct Look {
    fill: Color32,
    stroke: Stroke,
}

/// The colours of a theme's rows, from palette tokens.
///
/// The hover is a neutral step from the surface toward the border colour: the
/// surface itself, which a ghost button hovers in, is what a window's panes
/// are filled with. On the dark theme it takes a longer step to be seen. The mark is the selection's accent tint and an accent
/// ring, as on a segmented bar.
struct Ink {
    text: Color32,
    marked_text: Color32,
    weak: Color32,
    tones: [Color32; 5],
    neutral: [Color32; 2],
    /// How far the hover and the press step along `neutral`.
    steps: [f32; 2],
    accent: [Color32; 2],
    focus: Color32,
}

impl Ink {
    fn of(theme: Theme) -> Self {
        match theme {
            Theme::Dark => Self {
                text: p::NEUTRAL_TEXT_PRIMARY,
                marked_text: p::NEUTRAL_TEXT_EXTREME,
                weak: p::NEUTRAL_TEXT_SECONDARY,
                tones: [
                    p::ACCENT_STRONG,
                    p::SUCCESS_STRONG,
                    p::WARNING_STRONG,
                    p::ERROR_STRONG,
                    p::INFO_STRONG,
                ],
                neutral: [p::NEUTRAL_BG_SURFACE, p::NEUTRAL_BORDER_FAINT],
                steps: [0.3, 0.4],
                accent: [p::ACCENT_SUBTLE, p::ACCENT_DEFAULT],
                focus: p::NEUTRAL_TEXT_EXTREME,
            },
            Theme::Fresh => Self {
                text: f::NEUTRAL_TEXT_PRIMARY,
                marked_text: f::NEUTRAL_TEXT_EXTREME,
                weak: f::NEUTRAL_TEXT_SECONDARY,
                tones: [
                    f::ACCENT_STRONG,
                    f::SUCCESS_STRONG,
                    f::WARNING_STRONG,
                    f::ERROR_STRONG,
                    f::INFO_STRONG,
                ],
                neutral: [f::NEUTRAL_BG_SURFACE, f::NEUTRAL_BORDER_FAINT],
                steps: [0.2, 0.3],
                accent: [f::ACCENT_SUBTLE, f::ACCENT_DEFAULT],
                focus: f::NEUTRAL_TEXT_EXTREME,
            },
        }
    }

    /// A tone's text colour; an unknown tone is neutral.
    fn tone(&self, tone: u8) -> Color32 {
        match tone {
            TONE_PRIMARY..=TONE_INFO => self.tones[usize::from(tone - TONE_PRIMARY)],
            _ => self.weak,
        }
    }

    fn look(&self, marked: bool, hovered: bool, pressed: bool, focused: bool) -> Look {
        let step = |[from, to]: [Color32; 2], t: f32| from.lerp_to_gamma(to, t);
        let fill = match (marked, pressed, hovered) {
            (false, false, false) => Color32::TRANSPARENT,
            (false, false, true) => step(self.neutral, self.steps[0]),
            (false, true, _) => step(self.neutral, self.steps[1]),
            (true, false, false) => self.accent[0],
            (true, false, true) => step(self.accent, 0.06),
            (true, true, _) => step(self.accent, 0.1),
        };
        let stroke = if focused {
            Stroke::new(stroke::STRONG, self.focus)
        } else if marked {
            Stroke::new(stroke::HAIR, self.accent[1])
        } else {
            Stroke::NONE
        };
        Look { fill, stroke }
    }
}

#[cfg(test)]
mod tests {
    use super::super::button::tests::{DENSITIES, contrast, styled};
    use super::*;
    use tokens::density::Density;

    const THEMES: [Theme; 2] = [Theme::Dark, Theme::Fresh];

    fn grounds(theme: Theme) -> [Color32; 2] {
        match theme {
            Theme::Dark => [p::NEUTRAL_BG_PANEL, p::NEUTRAL_BG_SURFACE],
            Theme::Fresh => [f::NEUTRAL_BG_PANEL, f::NEUTRAL_BG_SURFACE],
        }
    }

    #[test]
    fn every_text_is_readable_in_every_state() {
        for theme in THEMES {
            let ink = Ink::of(theme);
            for marked in [false, true] {
                for (hovered, pressed) in [(false, false), (true, false), (true, true)] {
                    let look = ink.look(marked, hovered, pressed, false);
                    let behind = if look.fill == Color32::TRANSPARENT {
                        grounds(theme).to_vec()
                    } else {
                        vec![look.fill]
                    };
                    let mut texts = vec![if marked { ink.marked_text } else { ink.text }];
                    texts.extend((TONE_NEUTRAL..=TONE_INFO).map(|t| ink.tone(t)));
                    for b in behind {
                        for (i, t) in texts.iter().enumerate() {
                            let r = contrast(*t, b);
                            assert!(
                                r >= 4.5,
                                "{theme:?} marked {marked} hovered {hovered} pressed {pressed} text {i}: {r:.2}:1"
                            );
                        }
                    }
                }
            }
        }
    }

    /// Marked, hovered and both are three looks, and none is the ground's.
    #[test]
    fn the_states_differ_from_each_other_and_from_the_ground() {
        for theme in THEMES {
            let ink = Ink::of(theme);
            let looks = [
                ink.look(false, true, false, false),
                ink.look(true, false, false, false),
                ink.look(true, true, false, false),
            ];
            for (i, a) in looks.iter().enumerate() {
                for b in &looks[i + 1..] {
                    assert_ne!(a.fill, b.fill, "{theme:?}");
                }
                for g in grounds(theme) {
                    let far = |a: Color32, b: Color32| {
                        a.to_array()
                            .iter()
                            .zip(b.to_array())
                            .map(|(x, y)| x.abs_diff(y))
                            .max()
                            .unwrap_or(0)
                    };
                    assert!(
                        far(a.fill, g) >= 6,
                        "{theme:?} look {i} on {g:?}: {:?}",
                        a.fill
                    );
                }
            }
            // The ring is what tells a mark at a glance (WCAG 1.4.11).
            for g in grounds(theme) {
                let r = contrast(looks[1].stroke.color, g);
                assert!(r >= 3.0, "{theme:?}: {r:.2}:1");
            }
        }
    }

    struct Drawn {
        rows: Vec<Response>,
        shapes: Vec<egui::epaint::ClippedShape>,
        ctx: egui::Context,
        names: Vec<(String, Option<bool>)>,
    }

    /// Three rows a point apart, the middle one marked, in a pane `width`
    /// wide at `left`, after the pointer has rested on row `on`.
    fn drawn(
        theme: Theme,
        density: Density,
        [left, width]: [f32; 2],
        on: Option<usize>,
        press: bool,
        make: impl Fn(usize) -> ListRow,
    ) -> Drawn {
        let ctx = styled(theme, density);
        ctx.enable_accesskit();
        let screen = Rect::from_min_size(pos2(0.0, 0.0), vec2(1000.0, 600.0));
        let mut out = Drawn {
            rows: Vec::new(),
            shapes: Vec::new(),
            ctx: ctx.clone(),
            names: Vec::new(),
        };
        for pass in 0..8 {
            let mut input = egui::RawInput {
                screen_rect: Some(screen),
                time: Some(f64::from(pass)),
                ..Default::default()
            };
            if let Some(on) = on {
                if pass == 1 {
                    input.events.push(egui::Event::PointerMoved(out.rows[on].rect.center()));
                }
                if press && pass == 7 {
                    input.events.push(egui::Event::PointerButton {
                        pos: out.rows[on].rect.center(),
                        button: egui::PointerButton::Primary,
                        pressed: true,
                        modifiers: egui::Modifiers::NONE,
                    });
                }
            }
            out.rows.clear();
            let mut full = ctx.run_ui(input, |ui| {
                let pane = Rect::from_min_size(pos2(left, 100.0), vec2(width, 400.0));
                ui.scope_builder(egui::UiBuilder::new().max_rect(pane), |ui| {
                    ui.spacing_mut().item_spacing.y = 1.0;
                    for i in 0..3 {
                        out.rows.push(make(i).show(ui, theme));
                    }
                });
            });
            full.textures_delta.clear();
            out.shapes = full.shapes;
            if let Some(update) = full.platform_output.accesskit_update {
                out.names = update
                    .nodes
                    .iter()
                    .filter(|(_, n)| n.role() == egui::accesskit::Role::Button)
                    .map(|(_, n)| (n.label().unwrap_or_default().to_owned(), n.is_selected()))
                    .collect();
                out.names.sort();
            }
        }
        out
    }

    fn full_row(i: usize) -> ListRow {
        let mut row = ListRow::new(Id::new(("row", i)), format!("Hexagon {i}"), i == 1);
        row.icon = "x".to_owned();
        row.state = "needs a time".to_owned();
        row.right = "12 apps".to_owned();
        row.indent = i as u32;
        row.tip = "What the row stands for.".to_owned();
        row
    }

    #[test]
    fn a_row_fills_the_pane_and_paints_inside_itself() {
        for theme in THEMES {
            for density in DENSITIES {
                let rest = drawn(theme, density, [20.0, 300.0], None, false, full_row);
                for on in 0..3 {
                    for press in [false, true] {
                        let d = drawn(theme, density, [20.0, 300.0], Some(on), press, full_row);
                        for (r, at_rest) in d.rows.iter().zip(&rest.rows) {
                            assert_eq!(r.rect, at_rest.rect, "{theme:?} {density:?}");
                            assert_eq!(r.rect.x_range(), egui::Rangef::new(20.0, 320.0));
                        }
                        assert!(
                            d.rows[on].hovered(),
                            "{theme:?} {density:?} on {on} press {press}"
                        );
                        assert_eq!(d.rows[on].is_pointer_button_down_on(), press);
                        // Every highlight is exactly a row's rectangle.
                        let mut lit = Vec::new();
                        for s in &d.shapes {
                            let egui::Shape::Rect(s) = &s.shape else {
                                continue;
                            };
                            if s.rect.left() == 20.0 {
                                assert_eq!(s.stroke_kind, StrokeKind::Inside);
                                lit.push(d.rows.iter().position(|r| r.rect == s.rect));
                            }
                        }
                        let mut want = vec![Some(on), Some(1)];
                        want.sort_unstable();
                        want.dedup();
                        assert_eq!(lit, want, "{theme:?} {density:?} on {on}");
                    }
                }
            }
        }
    }

    fn tooltip_rect(d: &Drawn, on: usize) -> Option<Rect> {
        egui::AreaState::load(&d.ctx, Tooltip::tooltip_id(d.rows[on].id, 0)).map(|a| a.rect())
    }

    #[test]
    fn the_tooltip_covers_no_row() {
        for theme in THEMES {
            for left in [20.0, 650.0] {
                let d = drawn(
                    theme,
                    Density::Standard,
                    [left, 300.0],
                    Some(0),
                    false,
                    full_row,
                );
                let tip = tooltip_rect(&d, 0).expect("the tooltip is open");
                assert!(tip.is_positive());
                for r in &d.rows {
                    assert!(
                        !tip.intersects(r.rect),
                        "{theme:?} at {left}: {tip:?} {:?}",
                        r.rect
                    );
                }
            }
        }
    }

    #[test]
    fn a_row_says_its_name_and_its_mark() {
        let d = drawn(
            Theme::Dark,
            Density::Standard,
            [20.0, 300.0],
            None,
            false,
            |i| {
                let mut row = full_row(i);
                if i == 2 {
                    row.name = Some("the last".to_owned());
                }
                row
            },
        );
        assert_eq!(
            d.names,
            [
                ("Hexagon 0 needs a time 12 apps".to_owned(), Some(false)),
                ("Hexagon 1 needs a time 12 apps".to_owned(), Some(true)),
                ("the last".to_owned(), Some(false)),
            ]
        );
    }

    /// The state goes before a letter of the label does, and what is cut is
    /// in the tooltip.
    #[test]
    fn the_state_is_cut_before_the_label() {
        let ctx = styled(Theme::Dark, Density::Standard);
        ctx.run_ui(egui::RawInput::default(), |ui| {
            let ink = Ink::of(Theme::Dark);
            let row = full_row(0);
            let whole = row.texts(ui, f32::INFINITY, 4.0, &ink);
            assert!(!whole.cut);
            let mut label_cut_at = None;
            for room in (20..=whole.width(4.0).ceil() as u32).rev() {
                let room = room as f32;
                let t = row.texts(ui, room, 4.0, &ink);
                assert!(
                    t.width(4.0) <= room + 0.5 || t.label.size().x < 20.0,
                    "{room}"
                );
                if t.label.elided {
                    label_cut_at.get_or_insert(room);
                    assert!(t.state.is_none(), "{room}: the label is cut beside a state");
                }
                assert!(t.cut || t.state.is_some());
            }
            assert!(label_cut_at.is_some());
        })
        .textures_delta
        .clear();
        let mut row = full_row(0);
        assert_eq!(
            row.tooltip(false).as_deref(),
            Some("What the row stands for.")
        );
        assert_eq!(
            row.tooltip(true).as_deref(),
            Some("Hexagon 0 · needs a time · 12 apps\nWhat the row stands for.")
        );
        row.tip = "Hexagon 0 · needs a time · 12 apps, and more".to_owned();
        assert_eq!(row.tooltip(true), Some(row.tip.clone()));
        row.tip.clear();
        assert_eq!(row.tooltip(false), None);
    }
}
