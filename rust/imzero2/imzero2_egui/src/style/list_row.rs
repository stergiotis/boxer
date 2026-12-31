//! One row of a navigation list in a side pane.
//!
//! The rows of such a list used to be small ghost buttons. A button is as wide
//! as its label, grows its highlight past its rectangle when hovered, opens
//! its tooltip over the rows under it, and on the dark theme hovers in the
//! fill of the pane it stands in. [`ListRow`] is as wide as the pane, draws
//! everything it draws inside its rectangle, is the same height in every
//! state, and puts its tooltip beside the list. A row can have a second line,
//! which is part of the row, and a caret where it opens something under it.
//!
//! What gives way when the row is too narrow is decided here, because only the
//! client knows the widths. A weak state goes first, then the label is cut;
//! the text at the right edge has what the label leaves, and half the row in
//! any case. A state with a tone is a warning and outranks that text, which
//! goes first then.

use std::sync::Arc;

use egui::containers::Tooltip;
use egui::emath::GuiRounding as _;
use egui::{
    Color32, Galley, Id, Painter, Rect, RectAlign, Response, RichText, Sense, Stroke, StrokeKind,
    TextStyle, TextWrapMode, Ui, Widget, WidgetInfo, WidgetText, WidgetType, pos2, vec2,
};

use super::button::tour_neutral;
use super::tokens::palette_fresh_generated as f;
use super::tokens::palette_generated as p;
use super::tokens::{self, Theme, stroke};

/// Tones of the state text: the wire values of the `tone` argument of the
/// `listRow` IDL node's `state` method, which match `styletokens.Tone`.
pub const TONE_NEUTRAL: u8 = 0;
pub const TONE_PRIMARY: u8 = 1;
pub const TONE_SUCCESS: u8 = 2;
pub const TONE_WARNING: u8 = 3;
pub const TONE_ERROR: u8 = 4;
pub const TONE_INFO: u8 = 5;

/// The Phosphor carets of a row that opens in place: closed and open. They are
/// equally wide, so the label stands still.
const CARETS: [&str; 2] = ["\u{e13a}", "\u{e136}"];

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
    /// The padding above and below the text.
    pad_y: f32,
    /// Whether what the row opens under itself is open; `None` for a row that
    /// opens nothing there.
    pub open: Option<bool>,
    /// A glyph before the label.
    pub icon: String,
    /// A few words after the label, small and weak.
    pub state: String,
    /// The state's tone, one of the `TONE_*` constants.
    pub state_tone: u8,
    /// Small text at the row's right edge.
    pub right: String,
    /// A second line under the label, small and weak.
    pub below: String,
    /// Steps of indentation. The highlight keeps the full width.
    pub indent: u32,
    /// The tooltip. The row's own texts are put before it when one is cut.
    pub tip: String,
    /// The accessible name, by default the row's texts.
    pub name: Option<String>,
}

impl ListRow {
    /// A row labelled `label`; `marked` when what it stands for is shown. `id`
    /// is what the row keeps its focus and its accessibility node under. The
    /// host sends `pad_y`, a token of its density, which egui's spacing has no
    /// field for.
    pub fn new(id: Id, label: String, marked: bool, pad_y: f32) -> Self {
        Self {
            id,
            label,
            marked,
            pad_y,
            open: None,
            icon: String::new(),
            state: String::new(),
            state_tone: TONE_NEUTRAL,
            right: String::new(),
            below: String::new(),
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
    caret: Option<Arc<Galley>>,
    icon: Option<Arc<Galley>>,
    label: Arc<Galley>,
    state: Option<Arc<Galley>>,
    right: Option<Arc<Galley>>,
    below: Option<Arc<Galley>>,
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
            ((texts.width(gap) + around).ceil(), texts)
        } else {
            (room, self.texts(ui, room - around, gap, &ink))
        };
        // Whole points, or the gaps between the rows of a list are drawn a
        // pixel wider here than there.
        let first = ui.text_style_height(&TextStyle::Button).ceil();
        let second = if self.below.is_empty() {
            0.0
        } else {
            ui.text_style_height(&TextStyle::Small).ceil()
        };
        let height = first + second + 2.0 * self.pad_y;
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
            texts.paint(
                &ui.painter_at(rect),
                rect.shrink2(vec2(pad_x, self.pad_y)),
                [first, second],
                indent,
                gap,
            );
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
        ui.ctx().accesskit_node_builder(response.id, |b| {
            b.set_selected(self.marked);
            if let Some(open) = self.open {
                b.set_expanded(open);
            }
        });

        if let Some(tip) = self.tooltip(cut) {
            beside(&response, rect.intersect(ui.clip_rect()), tip);
        }
        response
    }

    /// The row's texts laid out in `room`.
    fn texts(&self, ui: &Ui, room: f32, gap: f32, ink: &Ink) -> Texts {
        let lay = |text: &str, style: TextStyle, color: Color32, room: f32| {
            let text = WidgetText::from(RichText::new(text).color(color));
            text.into_galley(ui, Some(TextWrapMode::Truncate), room.max(0.0), style)
        };
        let some = |text: &str, style: TextStyle, color: Color32| {
            (!text.is_empty()).then(|| lay(text, style, color, f32::INFINITY))
        };
        let taken = |g: &Option<Arc<Galley>>| g.as_ref().map_or(0.0, |g| g.size().x + gap);
        // Less than a couple of letters and an ellipsis says nothing.
        let least = 2.0 * ui.text_style_height(&TextStyle::Small);
        let label_ink = if self.marked {
            ink.marked_text
        } else {
            ink.text
        };
        let state_ink = ink.tone(self.state_tone);

        let caret =
            self.open.and_then(|o| some(CARETS[usize::from(o)], TextStyle::Button, label_ink));
        let icon = some(&self.icon, TextStyle::Button, label_ink);
        // An empty label still gives the row its place in the layout.
        let label = if self.label.is_empty() {
            " "
        } else {
            &self.label
        };
        let mut label_galley = lay(label, TextStyle::Button, label_ink, f32::INFINITY);
        let mut state = some(&self.state, TextStyle::Small, state_ink);
        let mut right = some(&self.right, TextStyle::Small, ink.weak);

        let room = room - taken(&caret) - taken(&icon);
        let label_width = label_galley.size().x;
        // The second line has the row's width after the icon to itself.
        let below =
            (!self.below.is_empty()).then(|| lay(&self.below, TextStyle::Small, ink.weak, room));
        // A second line of a text is never drawn.
        let texts = [&Some(label_galley.clone()), &state, &right, &below];
        let mut cut = texts.into_iter().flatten().any(|g| g.elided);
        if let Some(g) = &right {
            let own = g.size().x;
            let left_over = room - label_width - gap;
            let keep;
            if state.is_some() && self.state_tone != TONE_NEUTRAL {
                // Whole or not at all: a piece of a count is another count.
                keep = own <= left_over - taken(&state);
            } else {
                let most = left_over.max(room / 2.0);
                let width = own.min(most);
                keep = width >= least.min(own) && room - width - gap >= least.min(label_width);
                if own > most && keep {
                    right = Some(lay(&self.right, TextStyle::Small, ink.weak, most));
                    cut = true;
                }
            }
            if !keep {
                right = None;
                cut = true;
            }
        }
        let room = room - taken(&right);
        if label_width > room {
            label_galley = lay(label, TextStyle::Button, label_ink, room);
            cut = true;
        }
        let room = room - label_galley.size().x - gap;
        if let Some(g) = &state
            && g.size().x > room
        {
            state = (room >= least).then(|| lay(&self.state, TextStyle::Small, state_ink, room));
            cut = true;
        }
        Texts {
            caret,
            icon,
            label: label_galley,
            state,
            right,
            below,
            cut,
        }
    }

    /// The first line's texts that are not empty, one after the other.
    fn whole(&self, between: &str) -> String {
        let texts = [&self.label, &self.state, &self.right];
        let texts: Vec<&str> =
            texts.into_iter().map(String::as_str).filter(|t| !t.is_empty()).collect();
        texts.join(between)
    }

    /// The row's name in the accessibility tree unless it was given one: its
    /// texts, without the icons in them.
    fn spoken(&self) -> String {
        let icon = |c: char| ('\u{e000}'..='\u{f8ff}').contains(&c);
        let mut words = self.whole(", ");
        if !self.below.is_empty() {
            words = format!("{words}, {}", self.below);
        }
        let words = words.replace(icon, "");
        words.split_whitespace().collect::<Vec<_>>().join(" ")
    }

    /// The tooltip's text: the caller's, after the row's own texts when one of
    /// them is cut.
    fn tooltip(&self, cut: bool) -> Option<String> {
        let (whole, below) = if cut {
            (self.whole(" · "), self.below.as_str())
        } else {
            (String::new(), "")
        };
        let parts = [whole.as_str(), below, self.tip.as_str()];
        let tip = parts.into_iter().filter(|t| !t.is_empty()).collect::<Vec<_>>().join("\n");
        (!tip.is_empty()).then_some(tip)
    }
}

impl Texts {
    fn width(&self, gap: f32) -> f32 {
        let after = |g: &Option<Arc<Galley>>| g.as_ref().map_or(0.0, |g| g.size().x + gap);
        let first = self.label.size().x + after(&self.state) + after(&self.right);
        let second = self.below.as_ref().map_or(0.0, |g| g.size().x);
        after(&self.caret) + after(&self.icon) + first.max(second)
    }

    /// Paints the texts into `inner`, whose two lines are `lines` high.
    fn paint(self, painter: &Painter, inner: Rect, lines: [f32; 2], indent: f32, gap: f32) {
        // Every galley's sections carry their own colour.
        let put = |g: Arc<Galley>, x: f32, middle: f32| {
            let at = pos2(x, middle - g.size().y / 2.0).round_ui();
            painter.galley(at, g, Color32::PLACEHOLDER);
        };
        let first = inner.top() + lines[0] / 2.0;
        let second = inner.top() + lines[0] + lines[1] / 2.0;
        if let Some(g) = self.right {
            let x = inner.right() - g.size().x;
            put(g, x, first);
        }
        let mut x = inner.left() + indent;
        for g in [self.caret, self.icon].into_iter().flatten() {
            let next = x + g.size().x + gap;
            put(g, x, first);
            x = next;
        }
        if let Some(g) = self.below {
            put(g, x, second);
        }
        for g in [Some(self.label), self.state].into_iter().flatten() {
            let next = x + g.size().x + gap;
            put(g, x, first);
            x = next;
        }
    }
}

/// Shows `text` beside `row` while the pointer rests on it, also when the row
/// is disabled.
fn beside(response: &Response, row: Rect, text: String) {
    let mut tooltip = Tooltip::for_widget(response);
    let open = Tooltip::should_show_tooltip(response, true);
    tooltip.popup = tooltip
        .popup
        .open(open)
        .anchor(row)
        .align(RectAlign::RIGHT_START)
        .align_alternatives(&BESIDE);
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
/// are filled with. The mark is the selection's accent tint and an accent ring,
/// as on a segmented bar.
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
                steps: tokens::visuals::NEUTRAL_STEPS,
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
                steps: [0.28, 0.32],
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
                    let r = contrast(a.fill, g);
                    let least = if i == 0 { 1.15 } else { 1.0 };
                    assert!(
                        r >= least && a.fill != g,
                        "{theme:?} look {i} on {g:?}: {r:.2}:1"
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
        let mut row = ListRow::new(Id::new(("row", i)), format!("Hexagon {i}"), i == 1, 2.0);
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

    /// The rows' texts, from left to right, with what is seen of them.
    fn texts_of(d: &Drawn) -> Vec<(String, Rect)> {
        let mut texts = Vec::new();
        for s in &d.shapes {
            if let egui::Shape::Text(t) = &s.shape
                && d.rows.iter().any(|r| s.clip_rect == r.rect)
            {
                let seen = t.visual_bounding_rect().intersect(s.clip_rect);
                texts.push((t.galley.job.text.clone(), seen));
            }
        }
        texts.sort_by(|a, b| a.1.left().total_cmp(&b.1.left()));
        texts
    }

    /// Each text stands where it belongs, and none is drawn over another or
    /// past the row, however narrow the pane and deep the indent.
    #[test]
    fn the_texts_stand_in_their_row() {
        let d = drawn(
            Theme::Dark,
            Density::Standard,
            [20.0, 300.0],
            None,
            false,
            full_row,
        );
        let step = d.ctx.global_style().spacing.indent;
        let icons: Vec<f32> =
            texts_of(&d).iter().filter(|t| t.0 == "x").map(|t| t.1.left()).collect();
        assert_eq!(icons.len(), 3);
        for i in 0..2 {
            assert!((icons[i + 1] - icons[i] - step).abs() < 1.0, "{icons:?}");
        }
        let shown = texts_of(&d).iter().filter(|t| t.1.is_positive()).count();
        assert_eq!(shown, 12, "every text of the three rows");
        let pad = d.ctx.global_style().spacing.button_padding.x;
        for (text, at) in texts_of(&d) {
            if text == "12 apps" {
                assert!((at.right() - (320.0 - pad)).abs() < 1.5, "{at:?}");
            }
        }
        for width in (0..=300).step_by(5) {
            let d = drawn(
                Theme::Dark,
                Density::Standard,
                [20.0, width as f32],
                None,
                false,
                full_row,
            );
            for r in &d.rows {
                let row: Vec<_> = texts_of(&d)
                    .into_iter()
                    .filter(|t| t.1.is_positive() && r.rect.contains(t.1.center()))
                    .collect();
                for two in row.windows(2) {
                    assert!(
                        two[0].1.right() <= two[1].1.left() + 1.0,
                        "{width}: {two:?}"
                    );
                }
            }
        }
    }

    /// The text at the right has the room a short label leaves, more than
    /// half the row too; a state with a tone outranks it.
    #[test]
    fn the_right_text_gives_way_to_a_toned_state_only() {
        let ctx = styled(Theme::Dark, Density::Standard);
        ctx.run_ui(egui::RawInput::default(), |ui| {
            let ink = Ink::of(Theme::Dark);
            let mut row = ListRow::new(Id::new("r"), "Ab".to_owned(), false, 2.0);
            row.right = "2026-12-26 10:42:00".to_owned();
            let t = row.texts(ui, 130.0, 4.0, &ink);
            assert!(!t.cut && t.right.expect("shown").size().x > 65.0);

            row.state = "not running".to_owned();
            let whole = row.texts(ui, f32::INFINITY, 4.0, &ink).width(4.0);
            let t = row.texts(ui, whole - 1.0, 4.0, &ink);
            assert!(t.cut && t.right.is_some_and(|g| !g.elided));
            row.state_tone = TONE_ERROR;
            let t = row.texts(ui, whole - 1.0, 4.0, &ink);
            assert!(t.cut && t.right.is_none() && t.state.is_some_and(|g| !g.elided));
            assert!(!row.texts(ui, whole, 4.0, &ink).cut);
        })
        .textures_delta
        .clear();
    }

    /// A row in a popup that takes its content's width is as wide as its texts,
    /// and at that width none of them is cut.
    #[test]
    fn a_sizing_pass_gets_the_natural_width() {
        let ctx = styled(Theme::Dark, Density::Standard);
        ctx.run_ui(egui::RawInput::default(), |ui| {
            let mut sized = ui.new_child(egui::UiBuilder::new().sizing_pass());
            let width = full_row(2).show(&mut sized, Theme::Dark).rect.width();
            assert!(width < 300.0, "{width}");
            let space = ui.spacing();
            let (gap, around) = (
                space.icon_spacing,
                2.0 * (space.button_padding.x + space.indent),
            );
            let t = full_row(2).texts(ui, width - around, gap, &Ink::of(Theme::Dark));
            assert!(!t.cut);
        })
        .textures_delta
        .clear();
    }

    /// A row the focus reaches below the edge of a scrolled list is brought
    /// into view, with the ring around it.
    #[test]
    fn a_focused_row_is_seen() {
        let ctx = styled(Theme::Dark, Density::Standard);
        let tab = egui::Event::Key {
            key: egui::Key::Tab,
            physical_key: None,
            pressed: true,
            repeat: false,
            modifiers: egui::Modifiers::NONE,
        };
        let mut seen = (Rect::NOTHING, Rect::NOTHING, false);
        for pass in 0..60 {
            let input = egui::RawInput {
                screen_rect: Some(Rect::from_min_size(pos2(0.0, 0.0), vec2(300.0, 200.0))),
                time: Some(f64::from(pass) * 0.1),
                events: (0..40).contains(&pass).then_some(tab.clone()).into_iter().collect(),
                ..Default::default()
            };
            let mut full = ctx.run_ui(input, |ui| {
                egui::ScrollArea::vertical().show(ui, |ui| {
                    for i in 0..40 {
                        let row =
                            ListRow::new(Id::new(("many", i)), format!("Row {i}"), false, 2.0);
                        let r = row.show(ui, Theme::Dark);
                        if i == 39 {
                            seen = (r.rect, ui.clip_rect(), false);
                        }
                    }
                });
            });
            full.textures_delta.clear();
            seen.2 = full.shapes.iter().any(|s| {
                matches!(&s.shape, egui::Shape::Rect(s)
                    if s.rect == seen.0 && s.stroke.color == Ink::of(Theme::Dark).focus)
            });
        }
        assert!(seen.1.contains_rect(seen.0), "{seen:?}");
        assert!(seen.2, "no focus ring");
    }

    /// A disabled row is not lit, and still says in its tooltip why.
    #[test]
    fn a_disabled_row_has_its_tooltip() {
        let ctx = styled(Theme::Dark, Density::Standard);
        let mut last = None;
        for pass in 0..8 {
            let input = egui::RawInput {
                time: Some(f64::from(pass)),
                events: (pass == 1)
                    .then_some(egui::Event::PointerMoved(pos2(30.0, 12.0)))
                    .into_iter()
                    .collect(),
                ..Default::default()
            };
            ctx.run_ui(input, |ui| {
                ui.disable();
                last = Some(full_row(0).show(ui, Theme::Dark));
            })
            .textures_delta
            .clear();
        }
        let r = last.expect("drawn");
        assert!(r.contains_pointer() && !r.hovered(), "{:?}", r.rect);
        assert!(egui::AreaState::load(&ctx, Tooltip::tooltip_id(r.id, 0)).is_some());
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
                ("Hexagon 0, needs a time, 12 apps".to_owned(), Some(false)),
                ("Hexagon 1, needs a time, 12 apps".to_owned(), Some(true)),
                ("the last".to_owned(), Some(false)),
            ]
        );
    }

    fn two_lines(i: usize) -> ListRow {
        let mut row = full_row(i);
        row.open = Some(i == 1);
        row.below = "A line that says more of it, in a book".to_owned();
        row
    }

    /// The second line is inside the row, under the label and over nothing,
    /// and the caret moves the texts in without moving them when it turns.
    #[test]
    fn the_second_line_belongs_to_the_row() {
        for density in DENSITIES {
            let one = drawn(Theme::Dark, density, [20.0, 400.0], None, false, full_row);
            for on in [None, Some(0), Some(1)] {
                let d = drawn(Theme::Dark, density, [20.0, 400.0], on, false, two_lines);
                let height = d.rows[0].rect.height();
                assert!(height > one.rows[0].rect.height() + 5.0, "{density:?}");
                let texts = texts_of(&d);
                for (i, r) in d.rows.iter().enumerate() {
                    assert_eq!(r.rect.height(), height, "{density:?}");
                    let find = |what: &str| {
                        let t = texts
                            .iter()
                            .find(|t| t.0.starts_with(what) && r.rect.contains(t.1.center()));
                        t.unwrap_or_else(|| panic!("{what} in row {i}")).1
                    };
                    let (label, below) = (find("Hexagon"), find("A line"));
                    assert!(r.rect.contains_rect(label) && r.rect.contains_rect(below));
                    assert!(r.interact_rect.contains(below.center()), "takes the click");
                    assert!(label.bottom() <= below.top() + 2.0, "{label:?} {below:?}");
                    assert!((label.left() - below.left()).abs() < 2.0);
                    let caret = find(CARETS[usize::from(i == 1)]);
                    assert!(caret.right() <= find("x").left() + 1.0);
                }
            }
        }
        let ctx = styled(Theme::Dark, Density::Standard);
        ctx.run_ui(egui::RawInput::default(), |ui| {
            let ink = Ink::of(Theme::Dark);
            let wide = |open| {
                let mut row = two_lines(0);
                row.open = Some(open);
                row.texts(ui, 400.0, 4.0, &ink).caret.expect("a caret").size().x
            };
            assert_eq!(wide(true), wide(false));
            // Cut by itself, it is in the tooltip under the first line.
            let mut row = two_lines(0);
            row.state.clear();
            row.right.clear();
            let t = row.texts(ui, 120.0, 4.0, &ink);
            assert!(t.cut && !t.label.elided && t.below.is_some_and(|g| g.elided));
            assert_eq!(
                row.tooltip(true).as_deref(),
                Some("Hexagon 0\nA line that says more of it, in a book\nWhat the row stands for.")
            );
            assert_eq!(
                row.spoken(),
                "Hexagon 0, A line that says more of it, in a book"
            );
        })
        .textures_delta
        .clear();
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
            let two = ListRow::new(Id::new("two"), "Two\nlines".to_owned(), false, 2.0);
            assert!(two.texts(ui, 200.0, 4.0, &ink).cut);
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
                assert!(
                    !t.right.is_none_or(|g| g.elided) || t.state.is_none(),
                    "{room}"
                );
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
        row.tip.clear();
        assert_eq!(row.tooltip(false), None);
    }
}
