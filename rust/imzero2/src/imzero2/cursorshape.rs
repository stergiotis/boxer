//! The carrier's cursor-shape codes (`CursorShape` in `input.proto`): from
//! egui's cursor icon for the host that sends one, and back for a client that
//! shows a remote screen.

/// egui's per-frame cursor request → the wire's shape code
/// (`CursorShape.shape`; ADR-0024 Update 2026-07-28).
///
/// Deliberately an explicit exhaustive match rather than `icon as u32`:
/// `egui::CursorIcon` has no `#[repr]` and no declared ordering stability, so
/// a variant inserted upstream would silently renumber every shape on the
/// wire — a class of bug that would only surface after a routine dependency
/// bump, as a browser showing the wrong cursor. This way an egui that gains a
/// variant fails the build here, where the numbering is decided. The codes are
/// documented (with their CSS keywords) in `input.proto`.
pub fn cursor_shape_code(icon: egui::CursorIcon) -> u32 {
    use egui::CursorIcon as C;
    match icon {
        C::Default => 0,
        C::None => 1,
        C::ContextMenu => 2,
        C::Help => 3,
        C::PointingHand => 4,
        C::Progress => 5,
        C::Wait => 6,
        C::Cell => 7,
        C::Crosshair => 8,
        C::Text => 9,
        C::VerticalText => 10,
        C::Alias => 11,
        C::Copy => 12,
        C::Move => 13,
        C::NoDrop => 14,
        C::NotAllowed => 15,
        C::Grab => 16,
        C::Grabbing => 17,
        C::AllScroll => 18,
        C::ResizeHorizontal => 19,
        C::ResizeNeSw => 20,
        C::ResizeNwSe => 21,
        C::ResizeVertical => 22,
        C::ResizeEast => 23,
        C::ResizeSouthEast => 24,
        C::ResizeSouth => 25,
        C::ResizeSouthWest => 26,
        C::ResizeWest => 27,
        C::ResizeNorthWest => 28,
        C::ResizeNorth => 29,
        C::ResizeNorthEast => 30,
        C::ResizeColumn => 31,
        C::ResizeRow => 32,
        C::ZoomIn => 33,
        C::ZoomOut => 34,
    }
}

/// The cursor for a shape code; a code this build does not know is the default
/// cursor.
pub fn cursor_icon(code: u32) -> egui::CursorIcon {
    egui::CursorIcon::ALL
        .iter()
        .copied()
        .find(|icon| cursor_shape_code(*icon) == code)
        .unwrap_or(egui::CursorIcon::Default)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_code_leads_back_to_its_cursor() {
        for icon in egui::CursorIcon::ALL {
            assert_eq!(cursor_icon(cursor_shape_code(icon)), icon);
        }
        assert_eq!(cursor_icon(9999), egui::CursorIcon::Default);
    }
}
