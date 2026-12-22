//! Which keys a text field claims from egui's focus handling (ADR-0433 SD2).

use crate::imzero2::keycodes::imzero_key_code;

/// The event filter of a text field whose keys in `mask` are captured. egui
/// answers Escape by taking the focus away at the start of a pass, before a
/// capture looks for a focused field, unless the field claimed the key: one
/// that captures Escape does. The rest is what egui gives a text field.
pub fn text_edit_event_filter(mask: u64, lock_tab: bool) -> egui::EventFilter {
    egui::EventFilter {
        tab: lock_tab,
        horizontal_arrows: true,
        vertical_arrows: true,
        escape: mask & (1u64 << imzero_key_code(egui::Key::Escape)) != 0,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Presses Escape in a focused field and says whether it kept the focus.
    fn focused_after_escape(mask: u64) -> bool {
        let ctx = egui::Context::default();
        let id = egui::Id::new("field");
        let mut pass = |events: Vec<egui::Event>, focus: bool| {
            let mut text = String::from("abc");
            let input = egui::RawInput {
                events,
                ..Default::default()
            };
            let mut out = ctx.run_ui(input, |ui| {
                ui.add(
                    egui::TextEdit::singleline(&mut text)
                        .id(id)
                        .event_filter(text_edit_event_filter(mask, false)),
                );
                if focus {
                    ui.ctx().memory_mut(|m| m.request_focus(id));
                }
            });
            out.textures_delta.clear();
        };
        pass(vec![], true);
        pass(vec![], false);
        pass(
            vec![egui::Event::Key {
                key: egui::Key::Escape,
                physical_key: None,
                pressed: true,
                repeat: false,
                modifiers: egui::Modifiers::default(),
            }],
            false,
        );
        ctx.memory(|m| m.has_focus(id))
    }

    #[test]
    fn a_field_that_captures_escape_keeps_the_keyboard() {
        assert!(focused_after_escape(
            1u64 << imzero_key_code(egui::Key::Escape)
        ));
        assert!(!focused_after_escape(
            1u64 << imzero_key_code(egui::Key::Enter)
        ));
        assert!(!focused_after_escape(0));
    }
}
