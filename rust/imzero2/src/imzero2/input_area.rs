//! The input area (ADR-0446): a block that takes the input meant for the
//! rectangle its body fills out of egui's queue and hands it to Go as rows,
//! in the order it happened.
//!
//! It is for a widget whose content belongs to somebody else, a remote screen
//! above all: egui's own widgets answer events here, this one passes them on.
//! What a row's payload holds is said at [`kind`]; the Go side is
//! `egui2_statemanagement_inputarea.go`.

use std::collections::HashMap;

use egui::{Pos2, Rect, Sense, Vec2};

use crate::imzero2::cursorshape;

/// Row kinds. Numbers in payloads are little-endian; a modifier byte has the
/// bits of the carrier's `Modifiers` (1 alt, 2 ctrl, 4 shift, 8 `mac_cmd`,
/// 16 command). Positions are points from the area's top left corner.
pub mod kind {
    /// An edge byte (bit 0 pressed, bit 1 repeat), the modifiers, egui's name
    /// of the key.
    pub const KEY: u8 = 1;
    /// Typed text.
    pub const TEXT: u8 = 2;
    /// The local clipboard's text.
    pub const PASTE: u8 = 3;
    /// Empty: the copy shortcut, which egui reports instead of the key.
    pub const COPY: u8 = 4;
    /// Empty: the cut shortcut.
    pub const CUT: u8 = 5;
    /// The modifiers now held.
    pub const MODIFIERS: u8 = 6;
    /// x and y as f32.
    pub const MOVE: u8 = 16;
    /// x and y as f32, the button (egui's order), 1 for a press, the modifiers.
    pub const BUTTON: u8 = 17;
    /// Empty: the pointer left the area.
    pub const GONE: u8 = 18;
    /// dx and dy as f32, the unit (0 points, 1 lines, 2 pages), the modifiers.
    pub const WHEEL: u8 = 19;
    /// The factor as f32.
    pub const ZOOM: u8 = 20;
    /// 1 when the area gained the keyboard, 0 when it lost it. A loss also ends
    /// every key and button held; no release follows for them.
    pub const FOCUS: u8 = 32;
}

/// One row for Go.
#[derive(Debug, PartialEq, Eq)]
pub struct InputAreaRow {
    pub id: u64,
    pub kind: u8,
    pub payload: Vec<u8>,
}

#[derive(Default)]
struct Area {
    focused: bool,
    /// The pointer was reported inside, and has not been reported gone.
    inside: bool,
    /// Keys and buttons reported pressed and not released. A release that has
    /// no press here is not reported.
    keys: Vec<egui::Key>,
    buttons: [bool; NUM_BUTTONS],
    drawn_at: u64,
}

const NUM_BUTTONS: usize = 5;

fn button_number(button: egui::PointerButton) -> u8 {
    match button {
        egui::PointerButton::Primary => 0,
        egui::PointerButton::Secondary => 1,
        egui::PointerButton::Middle => 2,
        egui::PointerButton::Extra1 => 3,
        egui::PointerButton::Extra2 => 4,
    }
}

fn modifier_bits(m: egui::Modifiers) -> u8 {
    u8::from(m.alt)
        | (u8::from(m.ctrl) << 1)
        | (u8::from(m.shift) << 2)
        | (u8::from(m.mac_cmd) << 3)
        | (u8::from(m.command) << 4)
}

/// The keys the window's own runtime listens for at the end of the frame
/// (fetchF1KeyPressed and its siblings). They are matched as `consume_key`
/// matches them there.
fn stays_local(key: egui::Key, m: egui::Modifiers) -> bool {
    match key {
        egui::Key::F1 | egui::Key::F2 | egui::Key::F8 => m.matches_logically(egui::Modifiers::NONE),
        egui::Key::Enter => m.matches_logically(egui::Modifiers::COMMAND),
        _ => false,
    }
}

fn floats(values: &[f32]) -> Vec<u8> {
    values.iter().flat_map(|v| v.to_le_bytes()).collect()
}

/// The areas and what they reported since Go last fetched it.
#[derive(Default)]
pub struct InputAreas {
    entries: HashMap<u64, Area>,
    frame: u64,
    rows: Vec<InputAreaRow>,
    /// Set while a capture replay runs (ADR-0281 §SD5): nothing is taken.
    pub read_only: bool,
}

impl InputAreas {
    /// Starts a frame. An area the last frame did not draw, because its tab or
    /// window is hidden or Go left it out, has lost the keyboard and the
    /// pointer, and says so here.
    pub fn tick(&mut self) {
        let last = self.frame;
        self.frame = self.frame.wrapping_add(1);
        let rows = &mut self.rows;
        self.entries.retain(|id, area| {
            if area.drawn_at == last {
                return true;
            }
            lose_pointer(*id, area, rows);
            lose_focus(*id, area, rows);
            false
        });
    }

    /// The rows since the last call.
    pub fn take_rows(&mut self) -> Vec<InputAreaRow> {
        std::mem::take(&mut self.rows)
    }

    /// Takes this frame's input for the area over `rect`. Call it after what
    /// the area lies on was drawn, so that it is in front.
    pub fn show(&mut self, ui: &egui::Ui, id: u64, name: &str, rect: Rect, cursor: u32) {
        if self.read_only {
            return;
        }
        let focus_id = egui::Id::new(id).with("imzero-focus");
        let resp = ui.interact(rect, focus_id, Sense::click_and_drag());
        resp.widget_info(|| egui::WidgetInfo::labeled(egui::WidgetType::Other, true, name));
        let pressed_here = resp.is_pointer_button_down_on();
        // While another widget is dragged across, hovered() is false.
        let owned = resp.hovered() || pressed_here;
        let press = owned && ui.input(|i| i.pointer.any_pressed());
        // A click by accessibility action has no press to see.
        if press || resp.clicked() {
            resp.request_focus();
        }
        if resp.hovered() {
            ui.ctx().set_cursor_icon(cursorshape::cursor_icon(cursor));
        }
        // Response::has_focus() would mix in the native window's focus, which
        // changes at a point of the queue below.
        let has_keyboard = ui.memory(|m| m.has_focus(focus_id));
        if has_keyboard {
            ui.memory_mut(|m| {
                m.set_focus_lock_filter(
                    focus_id,
                    egui::EventFilter {
                        tab: true,
                        horizontal_arrows: true,
                        vertical_arrows: true,
                        escape: true,
                    },
                );
            });
        }

        let frame = self.frame;
        let area = self.entries.entry(id).or_default();
        area.drawn_at = frame;
        let rows = &mut self.rows;
        let before = rows.len();
        let visible = rect.intersect(ui.clip_rect());
        let (layer, ctx) = (ui.layer_id(), ui.ctx().clone());
        let over =
            |pos: Pos2| owned && visible.contains(pos) && ctx.layer_id_at(pos) == Some(layer);
        // The native window's focus as the queue starts: an event in it says
        // what it changes to, so without one it is what it is now.
        let (window_now, events) = ui.input_mut(|i| (i.focused, std::mem::take(&mut i.events)));
        let mut window = events
            .iter()
            .find_map(|e| match e {
                egui::Event::WindowFocused(to) => Some(!to),
                _ => None,
            })
            .unwrap_or(window_now);
        let held = ui.input(|i| i.modifiers);
        // A press that takes the keyboard takes it from there on: what was
        // typed before it in the same frame was meant for somebody else.
        let mut pass = Pass {
            id,
            area,
            rows,
            origin: rect.min,
            held,
            press_focuses: press && window,
        };
        let from_the_start = has_keyboard && (pass.area.focused || !press);
        pass.set_focus(from_the_start && window);
        let rest: Vec<egui::Event> = events
            .into_iter()
            .filter(|e| {
                if let egui::Event::WindowFocused(to) = e {
                    window = *to;
                    pass.press_focuses = press && window;
                    pass.set_focus(from_the_start && window);
                    return true;
                }
                !pass.take(e, &over)
            })
            .collect();
        let focused = pass.area.focused;
        // The pointer can leave without an event of its own: something came to
        // lie over the area, or the area moved.
        if pass.area.inside && !pass.captured() {
            let here = ui.input(|i| i.pointer.latest_pos()).is_some_and(&over);
            if !here {
                lose_pointer(id, pass.area, pass.rows);
            }
        }
        if pass.rows.len() > before {
            // Go sees the rows in the next frame, which nothing else asks for.
            ctx.request_repaint();
        }
        ui.input_mut(|i| {
            i.events = rest;
            // egui turned the wheel into scrolling before any widget ran, and
            // goes on doing so for some frames after the last step.
            if focused && owned {
                i.smooth_scroll_delta = Vec2::ZERO;
            }
        });
    }
}

fn lose_focus(id: u64, area: &mut Area, rows: &mut Vec<InputAreaRow>) {
    area.keys.clear();
    area.buttons = [false; NUM_BUTTONS];
    if std::mem::take(&mut area.focused) {
        rows.push(InputAreaRow {
            id,
            kind: kind::FOCUS,
            payload: vec![0],
        });
    }
}

fn lose_pointer(id: u64, area: &mut Area, rows: &mut Vec<InputAreaRow>) {
    if std::mem::take(&mut area.inside) {
        rows.push(InputAreaRow {
            id,
            kind: kind::GONE,
            payload: Vec::new(),
        });
    }
}

/// One area's walk over one frame's events.
struct Pass<'a> {
    id: u64,
    area: &'a mut Area,
    rows: &'a mut Vec<InputAreaRow>,
    origin: Pos2,
    /// The modifiers held.
    held: egui::Modifiers,
    /// A press inside gives the area the keyboard.
    press_focuses: bool,
}

impl Pass<'_> {
    fn row(&mut self, kind: u8, payload: Vec<u8>) {
        self.rows.push(InputAreaRow {
            id: self.id,
            kind,
            payload,
        });
    }

    /// A press inside keeps the pointer until every button is up.
    fn captured(&self) -> bool {
        self.area.buttons.contains(&true)
    }

    fn set_focus(&mut self, focused: bool) {
        if focused == self.area.focused {
            return;
        }
        if !focused {
            lose_focus(self.id, self.area, self.rows);
            return;
        }
        self.area.focused = true;
        self.row(kind::FOCUS, vec![1]);
        if self.held.any() {
            self.row(kind::MODIFIERS, vec![modifier_bits(self.held)]);
        }
    }

    fn position(&self, pos: Pos2) -> Vec<u8> {
        floats(&[pos.x - self.origin.x, pos.y - self.origin.y])
    }

    /// Reports the event if it is the area's, and says whether it was: such an
    /// event leaves the queue. Pointer moves stay in it, since other widgets
    /// read them to know that the pointer is elsewhere.
    fn take(&mut self, event: &egui::Event, over: &dyn Fn(Pos2) -> bool) -> bool {
        match event {
            egui::Event::PointerMoved(pos) => {
                if self.captured() || over(*pos) {
                    self.area.inside = true;
                    let at = self.position(*pos);
                    self.row(kind::MOVE, at);
                } else {
                    lose_pointer(self.id, self.area, self.rows);
                }
                false
            }
            egui::Event::PointerGone => {
                if !self.captured() {
                    lose_pointer(self.id, self.area, self.rows);
                }
                false
            }
            egui::Event::PointerButton {
                pos,
                button,
                pressed,
                modifiers,
            } => {
                let number = button_number(*button);
                let slot = usize::from(number);
                if *pressed && !over(*pos) || !*pressed && !self.area.buttons[slot] {
                    return false;
                }
                if *pressed && self.press_focuses {
                    self.set_focus(true);
                }
                self.area.buttons[slot] = *pressed;
                self.area.inside = true;
                let mut payload = self.position(*pos);
                payload.extend([number, u8::from(*pressed), modifier_bits(*modifiers)]);
                self.row(kind::BUTTON, payload);
                true
            }
            _ if !self.area.focused => false,
            egui::Event::MouseWheel {
                unit,
                delta,
                modifiers,
                ..
            } => {
                if !self.area.inside {
                    return false;
                }
                let unit = match unit {
                    egui::MouseWheelUnit::Point => 0,
                    egui::MouseWheelUnit::Line => 1,
                    egui::MouseWheelUnit::Page => 2,
                };
                let mut payload = floats(&[delta.x, delta.y]);
                payload.extend([unit, modifier_bits(*modifiers)]);
                self.row(kind::WHEEL, payload);
                true
            }
            egui::Event::Zoom(factor) => {
                if !self.area.inside {
                    return false;
                }
                self.row(kind::ZOOM, floats(&[*factor]));
                true
            }
            egui::Event::Key {
                key,
                pressed,
                repeat,
                modifiers,
                ..
            } => {
                if *pressed {
                    if stays_local(*key, *modifiers) {
                        return false;
                    }
                    if !self.area.keys.contains(key) {
                        self.area.keys.push(*key);
                    }
                } else {
                    let before = self.area.keys.len();
                    self.area.keys.retain(|k| k != key);
                    if self.area.keys.len() == before {
                        return false;
                    }
                }
                let edges = u8::from(*pressed) | (u8::from(*pressed && *repeat) << 1);
                let mut payload = vec![edges, modifier_bits(*modifiers)];
                payload.extend_from_slice(key.name().as_bytes());
                self.row(kind::KEY, payload);
                true
            }
            egui::Event::ModifiersChanged(m) => {
                self.row(kind::MODIFIERS, vec![modifier_bits(*m)]);
                false
            }
            egui::Event::Text(text) => {
                self.row(kind::TEXT, text.as_bytes().to_vec());
                true
            }
            egui::Event::Paste(text) => {
                self.row(kind::PASTE, text.as_bytes().to_vec());
                true
            }
            egui::Event::Copy => {
                self.row(kind::COPY, Vec::new());
                true
            }
            egui::Event::Cut => {
                self.row(kind::CUT, Vec::new());
                true
            }
            _ => false,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use egui::{Event, Key, Modifiers, PointerButton, pos2, vec2};

    const ID: u64 = 7;
    const AREA: Rect = Rect {
        min: pos2(100.0, 50.0),
        max: pos2(300.0, 150.0),
    };

    /// A window with the area at [`AREA`] and a text field above it.
    struct Bench {
        ctx: egui::Context,
        areas: InputAreas,
        text: String,
        time: f64,
        drawn: bool,
        window_focused: bool,
        /// What the field, drawn first, and a listener after the area saw.
        left_over: Vec<Event>,
        scroll: Vec2,
    }

    impl Bench {
        fn new() -> Self {
            let mut inst = Self {
                ctx: egui::Context::default(),
                areas: InputAreas::default(),
                text: String::new(),
                time: 0.0,
                drawn: true,
                window_focused: true,
                left_over: Vec::new(),
                scroll: Vec2::ZERO,
            };
            inst.pass(vec![]);
            inst
        }

        /// One frame; returns what the area reported in it.
        fn pass(&mut self, events: Vec<Event>) -> Vec<InputAreaRow> {
            for e in &events {
                if let Event::WindowFocused(to) = e {
                    self.window_focused = *to;
                }
            }
            self.time += 0.02;
            let raw = egui::RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, vec2(400.0, 200.0))),
                time: Some(self.time),
                focused: self.window_focused,
                events,
                ..Default::default()
            };
            self.areas.tick();
            let (areas, text, drawn) = (&mut self.areas, &mut self.text, self.drawn);
            let (left_over, scroll) = (&mut self.left_over, &mut self.scroll);
            let mut out = self.ctx.run_ui(raw, |ui| {
                let field = Rect::from_min_size(pos2(100.0, 10.0), vec2(200.0, 20.0));
                ui.put(field, egui::TextEdit::singleline(text));
                if drawn {
                    areas.show(ui, ID, "remote", AREA, 0);
                }
                ui.input(|i| {
                    left_over.clone_from(&i.events);
                    *scroll = i.smooth_scroll_delta;
                });
            });
            out.textures_delta.clear();
            self.areas.take_rows()
        }

        fn focused() -> Self {
            let mut inst = Self::new();
            let at = pos2(110.0, 60.0);
            inst.pass(vec![Event::PointerMoved(at)]);
            inst.pass(vec![button(at, true), button(at, false)]);
            inst.pass(vec![]);
            inst
        }
    }

    fn button(pos: Pos2, pressed: bool) -> Event {
        Event::PointerButton {
            pos,
            button: PointerButton::Primary,
            pressed,
            modifiers: Modifiers::NONE,
        }
    }

    fn key(key: Key, pressed: bool, modifiers: Modifiers) -> Event {
        Event::Key {
            key,
            physical_key: None,
            pressed,
            repeat: false,
            modifiers,
        }
    }

    fn wheel() -> Event {
        Event::MouseWheel {
            unit: egui::MouseWheelUnit::Line,
            delta: vec2(0.0, -2.0),
            phase: egui::TouchPhase::Move,
            modifiers: Modifiers::NONE,
        }
    }

    fn kinds(rows: &[InputAreaRow]) -> Vec<u8> {
        rows.iter().map(|r| r.kind).collect()
    }

    #[test]
    fn a_click_takes_the_keyboard_and_is_reported() {
        let mut b = Bench::new();
        let at = pos2(110.0, 65.0);
        let moved = b.pass(vec![Event::PointerMoved(at)]);
        assert_eq!(kinds(&moved), [kind::MOVE]);
        assert_eq!(
            moved[0].payload,
            floats(&[10.0, 15.0]),
            "points from the area's corner"
        );
        let rows = b.pass(vec![
            Event::Text("early".into()),
            button(at, true),
            Event::Text("x".into()),
            button(at, false),
        ]);
        assert_eq!(
            kinds(&rows),
            [kind::FOCUS, kind::BUTTON, kind::TEXT, kind::BUTTON]
        );
        assert_eq!(
            rows[2].payload, b"x",
            "what was typed before the press is not the area's"
        );
        assert!(
            b.pass(vec![]).is_empty(),
            "the keyboard stays, and nothing repeats"
        );
    }

    #[test]
    fn the_order_between_kinds_is_kept_and_nothing_reaches_a_neighbour() {
        let mut b = Bench::focused();
        let at = pos2(120.0, 60.0);
        let rows = b.pass(vec![
            key(Key::A, true, Modifiers::NONE),
            Event::Text("a".into()),
            Event::PointerMoved(at),
            button(at, true),
            key(Key::A, false, Modifiers::NONE),
            wheel(),
            button(at, false),
            Event::Copy,
            Event::Cut,
            Event::Paste("p".into()),
            Event::Zoom(1.5),
        ]);
        assert_eq!(
            kinds(&rows),
            [
                kind::KEY,
                kind::TEXT,
                kind::MOVE,
                kind::BUTTON,
                kind::KEY,
                kind::WHEEL,
                kind::BUTTON,
                kind::COPY,
                kind::CUT,
                kind::PASTE,
                kind::ZOOM
            ]
        );
        assert_eq!(rows[0].payload, [&[1u8, 0][..], b"A"].concat());
        assert_eq!(rows[5].payload, [floats(&[0.0, -2.0]), vec![1, 0]].concat());
        assert!(
            matches!(b.left_over[..], [Event::PointerMoved(_)]),
            "{:?}",
            b.left_over
        );
        assert_eq!(b.scroll, Vec2::ZERO);
        assert_eq!(b.text, "");
    }

    #[test]
    fn tab_arrows_and_escape_go_to_the_area() {
        let mut b = Bench::focused();
        for k in [Key::Tab, Key::ArrowDown, Key::Escape] {
            let rows = b.pass(vec![
                key(k, true, Modifiers::NONE),
                key(k, false, Modifiers::NONE),
            ]);
            assert_eq!(kinds(&rows), [kind::KEY, kind::KEY], "{k:?}");
        }
        assert_eq!(kinds(&b.pass(vec![Event::Text("t".into())])), [kind::TEXT]);
    }

    #[test]
    fn keys_of_the_window_stay_in_the_queue_with_their_release() {
        let mut b = Bench::focused();
        for (k, m) in [
            (Key::F1, Modifiers::NONE),
            (Key::F2, Modifiers::NONE),
            (Key::F8, Modifiers::NONE),
            (Key::Enter, Modifiers::COMMAND),
            (Key::Enter, Modifiers::COMMAND | Modifiers::SHIFT),
        ] {
            assert!(
                b.pass(vec![key(k, true, m), key(k, false, m)]).is_empty(),
                "{k:?}"
            );
            assert_eq!(b.left_over.len(), 2);
        }
        for (k, m) in [
            (Key::F1, Modifiers::CTRL),
            (Key::Enter, Modifiers::NONE),
            (Key::F3, Modifiers::NONE),
        ] {
            assert_eq!(kinds(&b.pass(vec![key(k, true, m)])), [kind::KEY], "{k:?}");
        }
    }

    #[test]
    fn a_release_without_a_press_is_not_reported() {
        let mut b = Bench::focused();
        let at = pos2(120.0, 60.0);
        b.pass(vec![Event::PointerMoved(at)]);
        assert!(b.pass(vec![key(Key::B, false, Modifiers::NONE), button(at, false)]).is_empty());
    }

    #[test]
    fn a_drag_keeps_the_pointer_outside_until_the_release() {
        let mut b = Bench::focused();
        let (inside, outside) = (pos2(120.0, 60.0), pos2(390.0, 190.0));
        assert_eq!(
            kinds(&b.pass(vec![Event::PointerMoved(inside), button(inside, true)])),
            [kind::MOVE, kind::BUTTON]
        );
        let rows = b.pass(vec![Event::PointerMoved(outside)]);
        assert_eq!(kinds(&rows), [kind::MOVE]);
        assert_eq!(rows[0].payload, floats(&[290.0, 140.0]));
        assert_eq!(
            kinds(&b.pass(vec![button(outside, false)])),
            [kind::BUTTON, kind::GONE]
        );
        assert!(b.pass(vec![Event::PointerMoved(pos2(380.0, 190.0))]).is_empty());
    }

    #[test]
    fn a_press_beside_the_area_is_not_its_own_and_takes_the_keyboard_away() {
        let mut b = Bench::focused();
        let field = pos2(120.0, 20.0);
        assert_eq!(
            kinds(&b.pass(vec![Event::PointerMoved(field)])),
            [kind::GONE]
        );
        let rows = b.pass(vec![button(field, true), button(field, false)]);
        assert_eq!(kinds(&rows), [kind::FOCUS]);
        assert_eq!(rows[0].payload, [0]);
        assert!(b.pass(vec![Event::Text("t".into())]).is_empty());
        assert_eq!(b.text, "t");
    }

    #[test]
    fn the_wheel_is_taken_only_with_the_keyboard() {
        let mut b = Bench::new();
        b.pass(vec![Event::PointerMoved(pos2(110.0, 60.0))]);
        assert!(b.pass(vec![wheel()]).is_empty());
        assert_ne!(b.scroll, Vec2::ZERO);
    }

    #[test]
    fn losing_the_native_window_is_one_message_and_ends_what_is_held() {
        let mut b = Bench::focused();
        let at = pos2(120.0, 60.0);
        b.pass(vec![
            Event::PointerMoved(at),
            key(Key::W, true, Modifiers::NONE),
            button(at, true),
        ]);
        let rows = b.pass(vec![Event::Text("z".into()), Event::WindowFocused(false)]);
        assert_eq!(
            kinds(&rows),
            [kind::TEXT, kind::FOCUS],
            "in the order it happened"
        );
        assert!(b.pass(vec![key(Key::W, false, Modifiers::NONE), button(at, false)]).is_empty());
        let rows = b.pass(vec![Event::WindowFocused(true), Event::Text("y".into())]);
        assert_eq!(kinds(&rows), [kind::FOCUS, kind::TEXT]);
    }

    #[test]
    fn an_area_that_is_not_drawn_says_it_lost_everything() {
        let mut b = Bench::focused();
        b.drawn = false;
        b.pass(vec![]);
        assert_eq!(kinds(&b.pass(vec![])), [kind::GONE, kind::FOCUS]);
        assert!(b.pass(vec![]).is_empty());
    }

    #[test]
    fn modifiers_alone_are_reported() {
        let mut b = Bench::focused();
        let rows = b.pass(vec![Event::ModifiersChanged(Modifiers::SHIFT)]);
        assert_eq!(kinds(&rows), [kind::MODIFIERS]);
        assert_eq!(rows[0].payload, [4]);
    }

    #[test]
    fn a_window_on_top_keeps_the_pointer() {
        let mut b = Bench::focused();
        let at = pos2(200.0, 90.0);
        for events in [
            vec![],
            vec![],
            vec![Event::PointerMoved(at)],
            vec![button(at, true), button(at, false)],
        ] {
            b.time += 0.02;
            let raw = egui::RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, vec2(400.0, 200.0))),
                time: Some(b.time),
                events,
                ..Default::default()
            };
            b.areas.tick();
            let areas = &mut b.areas;
            let mut out = b.ctx.run_ui(raw, |ui| {
                areas.show(ui, ID, "remote", AREA, 0);
                egui::Area::new("top".into()).fixed_pos(pos2(180.0, 80.0)).show(ui.ctx(), |ui| {
                    let _ = ui.button("a button on top of the area");
                });
            });
            out.textures_delta.clear();
        }
        // The window is new in the first frame and covers the area from the next.
        assert_eq!(kinds(&b.areas.take_rows()), [kind::GONE, kind::FOCUS]);
    }
}
