//! `egui_table` inside a scrolling parent: a table in a page (a notebook, a
//! report) that the page scrolls.
//!
//! Its rows stay where the page puts them. `egui_table` 0.10 read its scroll
//! offset off the clip rect, so a page that scrolled a table part way out of
//! view moved its rows as well; the vendored copy takes the offset from the
//! table (`vendor/egui_table/VENDORING.md`), and
//! `tests::rows_stay_put_when_the_page_cuts_the_table` holds it to that.
//!
//! The wheel is latched. egui's `ScrollArea` takes the wheel whenever the pointer is over it and it
//! can still move that way, and only what it leaves reaches the scroll area
//! around it. A table in a scrolled page (a notebook, a report) therefore
//! catches the page's wheel the moment it passes under the pointer: the page
//! stops and the table's rows run instead, until the table reaches its end.
//!
//! Browsers settle the same conflict by latching: a wheel gesture belongs to
//! the scroller under the pointer when the gesture began, and keeps going to
//! it while the wheel keeps turning, wherever the pointer is by then.
//! [`show_latched`] does that for a table: a table that lay under the pointer
//! when a gesture began owns that gesture; every other table has the wheel
//! hidden from it, and the wheel goes on to the parent. A rest of
//! [`GESTURE_GAP_S`] ends a gesture, so resting the pointer on a table and
//! turning the wheel again scrolls the table.
//!
//! The owner is a table, not a place: the page moves under a resting pointer
//! while it scrolls, and a table that arrives under the place the gesture
//! began must not take it over.
//!
//! Scroll bars and drags are untouched: only the wheel delta is latched.

use egui::{Id, Pos2, Rect, Ui};

/// How long the wheel may rest before the next turn starts a new gesture.
pub const GESTURE_GAP_S: f64 = 0.5;

/// The wheel gesture under way, kept once per context.
#[derive(Clone, Copy, Debug, Default)]
struct Gesture {
    /// The pass the record was last brought up to date in.
    pass: u64,
    /// The time the wheel last turned.
    last: f64,
    /// The pass the current gesture began in, and where the pointer was;
    /// None before any gesture, or when the pointer was not reported.
    began: Option<u64>,
    origin: Option<Pos2>,
    /// The table that lay under `origin` in the pass the gesture began;
    /// None for a gesture that began on no table.
    owner: Option<Id>,
}

impl Gesture {
    /// observe brings the record up to date for `pass`, once per pass however
    /// many tables ask. `turned` is a wheel event in the pass's raw input,
    /// which no scroller consumes, so the first table of a pass sees the turn
    /// even when a scroller drawn before it took the smoothed delta.
    fn observe(&mut self, pass: u64, now: f64, turned: bool, pointer: Option<Pos2>) {
        if self.pass == pass {
            return;
        }
        self.pass = pass;
        if !turned {
            return;
        }
        if self.began.is_none() || now - self.last > GESTURE_GAP_S {
            self.began = Some(pass);
            self.origin = pointer;
            self.owner = None;
        }
        self.last = now;
    }

    /// takes says whether table `id`, showing at `area`, may take the wheel
    /// this pass: it claims a gesture beginning this pass over it, and takes
    /// only the gesture it owns. `moving` is whether there is wheel left to
    /// take; with none there is nothing to hide.
    fn takes(&mut self, pass: u64, id: Id, area: Rect, moving: bool) -> bool {
        if self.began == Some(pass) && self.origin.is_some_and(|p| area.contains(p)) {
            self.owner = Some(id);
        }
        !moving || self.owner == Some(id)
    }
}

fn gesture_id() -> Id {
    Id::new("imzero2.etable_scroll.gesture")
}

/// `show_latched` runs `show`, which draws the table `id` filling `ui`, with the
/// wheel hidden from it unless the table owns the current gesture (see the
/// module doc). The hidden delta is put back afterwards for the parent.
pub fn show_latched<R>(ui: &mut Ui, id: Id, show: impl FnOnce(&mut Ui) -> R) -> R {
    let pass = ui.ctx().cumulative_pass_nr();
    let (now, turned, moving, pointer) = ui.input(|i| {
        (
            i.time,
            i.raw.events.iter().any(|e| matches!(e, egui::Event::MouseWheel { .. })),
            i.smooth_scroll_delta != egui::Vec2::ZERO,
            i.pointer.latest_pos(),
        )
    });
    let area = ui.max_rect().intersect(ui.clip_rect());
    let takes = ui.ctx().data_mut(|d| {
        let g: &mut Gesture = d.get_temp_mut_or_default(gesture_id());
        g.observe(pass, now, turned, pointer);
        g.takes(pass, id, area, moving)
    });
    if takes {
        return show(ui);
    }
    let held = ui.input_mut(|i| std::mem::take(&mut i.smooth_scroll_delta));
    let r = show(ui);
    ui.input_mut(|i| i.smooth_scroll_delta += held);
    r
}

#[cfg(test)]
mod tests {
    use super::*;
    use egui::Vec2;

    #[test]
    fn a_gesture_belongs_to_the_table_it_began_over() {
        let (a, b) = (Id::new("a"), Id::new("b"));
        let rect =
            |top: f32| Rect::from_min_max(Pos2::new(0.0, top), Pos2::new(400.0, top + 200.0));
        let mut g = Gesture::default();
        g.observe(1, 0.0, false, Some(Pos2::new(10.0, 50.0)));
        assert!(
            g.takes(1, a, rect(100.0), false),
            "a still wheel takes nothing away"
        );

        // Begun on the page above a; a then moves under the pointer.
        g.observe(2, 0.1, true, Some(Pos2::new(10.0, 50.0)));
        assert!(!g.takes(2, a, rect(100.0), true), "begun above a");
        g.observe(3, 0.2, true, Some(Pos2::new(10.0, 50.0)));
        assert!(
            !g.takes(3, a, rect(0.0), true),
            "a under the pointer now, the gesture still the page's"
        );

        // A rest, then a gesture begun over b, which then moves away.
        g.observe(4, 1.0, true, Some(Pos2::new(10.0, 450.0)));
        assert!(!g.takes(4, a, rect(0.0), true));
        assert!(g.takes(4, b, rect(400.0), true), "begun over b");
        g.observe(5, 1.1, true, Some(Pos2::new(10.0, 450.0)));
        assert!(g.takes(5, b, rect(200.0), true), "b keeps it");
        assert!(!g.takes(5, a, rect(0.0), true));

        // No pointer at the start: the gesture is the parent's.
        g.observe(6, 2.0, true, None);
        assert!(!g.takes(6, b, rect(400.0), true));
    }

    /// A page scroll area with a 200 pt high scroll area at y 100..300 in
    /// it, standing in for a table; returns both offsets after a frame.
    fn frame(ctx: &egui::Context, time: f64, pointer: Pos2, wheel: f32) -> (f32, f32) {
        let mut events = vec![egui::Event::PointerMoved(pointer)];
        if wheel != 0.0 {
            events.push(egui::Event::MouseWheel {
                unit: egui::MouseWheelUnit::Point,
                delta: Vec2::new(0.0, wheel),
                phase: egui::TouchPhase::Move,
                modifiers: egui::Modifiers::NONE,
            });
        }
        let raw = egui::RawInput {
            screen_rect: Some(Rect::from_min_size(Pos2::ZERO, Vec2::new(400.0, 600.0))),
            time: Some(time),
            events,
            ..Default::default()
        };
        let (mut page, mut table) = (0.0, 0.0);
        ctx.run_ui(raw, |ui| {
            let out = egui::ScrollArea::vertical().id_salt("page").show(ui, |ui| {
                ui.add_space(100.0);
                let layout = *ui.layout();
                let inner = ui
                    .allocate_ui_with_layout(Vec2::new(400.0, 200.0), layout, |ui| {
                        show_latched(ui, Id::new("table"), |ui| {
                            egui::ScrollArea::vertical()
                                .id_salt("table")
                                .auto_shrink(false)
                                .show(ui, |ui| ui.add_space(2000.0))
                                .state
                                .offset
                                .y
                        })
                    })
                    .inner;
                ui.add_space(3000.0);
                inner
            });
            page = out.state.offset.y;
            table = out.inner;
        })
        .textures_delta
        .clear();
        (page, table)
    }

    #[test]
    fn the_page_scrolls_on_past_a_table() {
        let ctx = egui::Context::default();
        let above = Pos2::new(50.0, 50.0);
        let mut t = 0.0;
        let mut step = |pointer: Pos2, wheel: f32| {
            t += 1.0 / 60.0;
            frame(&ctx, t, pointer, wheel)
        };
        step(above, 0.0);
        step(above, 0.0);

        // A gesture begun on the page, the pointer resting: the page carries
        // the table up under the pointer, and the page keeps moving.
        let mut last = (0.0, 0.0);
        for _ in 0..30 {
            last = step(above, -6.0);
        }
        for _ in 0..10 {
            last = step(above, 0.0);
        }
        let (page, table) = last;
        assert!(page > 100.0, "the page scrolled: {page}");
        assert_eq!(table, 0.0, "the table did not");

        // After a rest, a gesture begun over the table is the table's.
        let over = Pos2::new(50.0, 100.0 - page + 190.0);
        assert!(over.y > 0.0, "the table still shows: {over:?}");
        for _ in 0..60 {
            step(over, 0.0);
        }
        for _ in 0..10 {
            last = step(over, -6.0);
        }
        let (page2, table2) = last;
        assert!(table2 > 0.0, "the table scrolled: {table2}");
        assert_eq!(page2, page, "the page stayed");
    }

    struct RowTops(Vec<(u64, f32)>);
    impl egui_table::TableDelegate for RowTops {
        fn header_cell_ui(&mut self, _ui: &mut egui::Ui, _cell: &egui_table::HeaderCellInfo) {}
        fn cell_ui(&mut self, ui: &mut egui::Ui, cell: &egui_table::CellInfo) {
            self.0.push((cell.row_nr, ui.max_rect().top()));
        }
    }

    /// A page scrolled to `page`, a 48-row table 300 pt down it: where each
    /// drawn row lies against the table's top.
    fn row_tops(ctx: &egui::Context, page: f32) -> Vec<(u64, f32)> {
        let raw = egui::RawInput {
            screen_rect: Some(Rect::from_min_size(Pos2::ZERO, Vec2::new(400.0, 600.0))),
            ..Default::default()
        };
        let mut rows = RowTops(Vec::new());
        let mut top = 0.0;
        ctx.run_ui(raw, |ui| {
            egui::ScrollArea::vertical().id_salt("page").vertical_scroll_offset(page).show(
                ui,
                |ui| {
                    ui.add_space(300.0);
                    top = ui.cursor().top();
                    let layout = *ui.layout();
                    ui.allocate_ui_with_layout(Vec2::new(400.0, 360.0), layout, |ui| {
                        egui_table::Table::new()
                            .id_salt("t")
                            .num_rows(48)
                            .columns(vec![egui_table::Column::new(100.0)])
                            .headers(vec![egui_table::HeaderRow::new(20.0)])
                            .show(ui, &mut rows);
                    });
                    ui.add_space(3000.0);
                },
            );
        })
        .textures_delta
        .clear();
        rows.0.into_iter().map(|(r, y)| (r, y - top)).collect()
    }

    #[test]
    fn rows_stay_put_when_the_page_cuts_the_table() {
        let ctx = egui::Context::default();
        row_tops(&ctx, 0.0); // the first pass sizes the table
        // Whole, cut by the header, cut 100 and 200 pt into it.
        for page in [0.0, 310.0, 400.0, 500.0] {
            let rows = row_tops(&ctx, page);
            assert!(!rows.is_empty(), "page at {page}: rows drawn");
            for (r, y) in rows {
                assert_eq!(y, 20.0 + 20.0 * r as f32, "page at {page}: row {r}");
            }
        }
    }

    struct BareRows;
    impl egui_table::TableDelegate for BareRows {
        fn header_cell_ui(&mut self, _ui: &mut egui::Ui, _cell: &egui_table::HeaderCellInfo) {}
        fn cell_ui(&mut self, _ui: &mut egui::Ui, _cell: &egui_table::CellInfo) {}
        fn row_has_column_lines(&self, row_nr: u64) -> bool {
            row_nr != 1 && row_nr != 2
        }
    }

    /// A column's line is there in the header and in the plain rows, and not
    /// in the rows the delegate names.
    #[test]
    fn column_lines_leave_out_the_bare_rows() {
        let ctx = egui::Context::default();
        let mut lines: Vec<egui::Rangef> = Vec::new();
        let mut top = 0.0;
        for _ in 0..2 {
            let raw = egui::RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, Vec2::new(400.0, 600.0))),
                ..Default::default()
            };
            let mut out = ctx.run_ui(raw, |ui| {
                top = ui.cursor().top();
                egui_table::Table::new()
                    .id_salt("t")
                    .num_rows(5)
                    .columns(vec![egui_table::Column::new(100.0)])
                    .headers(vec![egui_table::HeaderRow::new(20.0)])
                    .show(ui, &mut BareRows);
            });
            out.textures_delta.clear();
            lines = out
                .shapes
                .iter()
                .filter_map(|s| match &s.shape {
                    egui::Shape::LineSegment { points: [a, b], .. } if a.x == b.x => {
                        Some(egui::Rangef::new(a.y - top, b.y - top))
                    }
                    _ => None,
                })
                .collect();
        }
        let drawn = |y: f32| lines.iter().any(|r| r.contains(y));
        // The header, then rows of 20 pt.
        let want = [true, true, false, false, true, true];
        for (i, want) in want.into_iter().enumerate() {
            let y = 20.0 * i as f32 + 10.0;
            assert_eq!(drawn(y), want, "at {y}, lines {lines:?}");
        }
    }

    struct CellLefts(f32);
    impl egui_table::TableDelegate for CellLefts {
        fn header_cell_ui(&mut self, _ui: &mut egui::Ui, _cell: &egui_table::HeaderCellInfo) {}
        fn cell_ui(&mut self, ui: &mut egui::Ui, cell: &egui_table::CellInfo) {
            if cell.col_nr == 0 {
                self.0 = ui.max_rect().left();
            }
        }
    }

    /// Two tables, one under the other, each in a block of its own as a page
    /// of Go blocks lays them out: the first 900 pt wide in a 400 pt page,
    /// the second narrow enough to show whole. Returns how far the first
    /// column of each has been scrolled to the left.
    fn stacked_tables(ctx: &egui::Context, time: f64, wheel_x: f32) -> [f32; 2] {
        let mut events = vec![egui::Event::PointerMoved(Pos2::new(50.0, 60.0))];
        if wheel_x != 0.0 {
            events.push(egui::Event::MouseWheel {
                unit: egui::MouseWheelUnit::Point,
                delta: Vec2::new(wheel_x, 0.0),
                phase: egui::TouchPhase::Move,
                modifiers: egui::Modifiers::NONE,
            });
        }
        let raw = egui::RawInput {
            screen_rect: Some(Rect::from_min_size(Pos2::ZERO, Vec2::new(400.0, 600.0))),
            time: Some(time),
            events,
            ..Default::default()
        };
        let mut scrolled = [0.0; 2];
        ctx.run_ui(raw, |ui| {
            for (nr, width) in [300.0, 50.0].into_iter().enumerate() {
                ui.vertical(|ui| {
                    let left = ui.cursor().left();
                    let mut cells = CellLefts(left);
                    let layout = *ui.layout();
                    ui.allocate_ui_with_layout(Vec2::new(400.0, 200.0), layout, |ui| {
                        show_latched(ui, Id::new(("table", nr)), |ui| {
                            let column = egui_table::Column::new(width)
                                .range(width..=width)
                                .resizable(false);
                            egui_table::Table::new()
                                .id_salt(nr)
                                .num_rows(4)
                                .columns(vec![column; 3])
                                .headers(vec![egui_table::HeaderRow::new(20.0)])
                                .show(ui, &mut cells);
                        });
                    });
                    scrolled[nr] = left - cells.0;
                });
            }
        })
        .textures_delta
        .clear();
        scrolled
    }

    #[test]
    fn tables_in_one_page_scroll_apart() {
        let ctx = egui::Context::default();
        let mut t = 0.0;
        let mut step = |wheel_x: f32| {
            t += 1.0 / 60.0;
            stacked_tables(&ctx, t, wheel_x)
        };
        step(0.0);
        step(0.0);
        for _ in 0..10 {
            step(-10.0);
        }
        let mut last = [0.0; 2];
        for _ in 0..30 {
            last = step(0.0);
        }
        assert!(last[0] > 50.0, "the wide table scrolled: {}", last[0]);
        assert_eq!(last[1], 0.0, "the narrow one did not");
    }

    #[derive(Default)]
    struct FooterProbe {
        body_col_x: [f32; 3],
        footer_rects: [Option<Rect>; 3],
    }

    impl egui_table::TableDelegate for FooterProbe {
        fn header_cell_ui(&mut self, _ui: &mut egui::Ui, _cell: &egui_table::HeaderCellInfo) {}
        fn cell_ui(&mut self, ui: &mut egui::Ui, cell: &egui_table::CellInfo) {
            if ui.clip_rect().width() <= 0.0 {
                return;
            }
            if cell.col_nr < 3 {
                self.body_col_x[cell.col_nr] = ui.max_rect().left();
            }
        }
        fn footer_cell_ui(&mut self, ui: &mut egui::Ui, cell: &egui_table::FooterCellInfo) {
            if ui.clip_rect().width() <= 0.0 {
                return;
            }
            if cell.col_nr < 3 {
                self.footer_rects[cell.col_nr] = Some(ui.max_rect());
            }
        }
    }

    #[test]
    fn footer_stays_pinned_vertically_and_scrolls_horizontally() {
        let ctx = egui::Context::default();
        let mut t = 0.0;
        let mut step = |wheel: Vec2| -> (f32, FooterProbe) {
            t += 1.0 / 60.0;
            let mut events = vec![egui::Event::PointerMoved(Pos2::new(150.0, 80.0))];
            if wheel != Vec2::ZERO {
                events.push(egui::Event::MouseWheel {
                    unit: egui::MouseWheelUnit::Point,
                    delta: wheel,
                    phase: egui::TouchPhase::Move,
                    modifiers: egui::Modifiers::NONE,
                });
            }
            let raw = egui::RawInput {
                screen_rect: Some(Rect::from_min_size(Pos2::ZERO, Vec2::new(300.0, 400.0))),
                time: Some(t),
                events,
                ..Default::default()
            };
            let mut probe = FooterProbe::default();
            let mut top = 0.0;
            ctx.run_ui(raw, |ui| {
                top = ui.cursor().top();
                let layout = *ui.layout();
                ui.allocate_ui_with_layout(Vec2::new(300.0, 200.0), layout, |ui| {
                    let col = egui_table::Column::new(150.0).range(150.0..=150.0).resizable(false);
                    egui_table::Table::new()
                        .id_salt("footer_tbl")
                        .num_rows(30)
                        .num_sticky_cols(1)
                        .columns(vec![col; 3])
                        .headers(vec![egui_table::HeaderRow::new(20.0)])
                        .footer_height(18.0)
                        .show(ui, &mut probe);
                });
            })
            .textures_delta
            .clear();
            (top, probe)
        };

        // Sizing pass + initial layout pass.
        step(Vec2::ZERO);
        let (top0, p0) = step(Vec2::ZERO);
        let f0 = p0.footer_rects[0].expect("sticky footer col 0 rendered");
        let f1 = p0.footer_rects[1].expect("scrolling footer col 1 rendered");
        assert_eq!(
            f0.top() - top0,
            182.0,
            "footer sits at bottom 18 pt of 200 pt table"
        );
        assert_eq!(f0.height(), 18.0);
        assert_eq!(f0.left(), p0.body_col_x[0]);
        assert_eq!(f1.left(), p0.body_col_x[1]);

        // Scroll both vertically and horizontally: footer stays at y=182..200,
        // sticky col 0 stays pinned at x=f0.left(), and col 1 moves with body col 1.
        for _ in 0..10 {
            step(Vec2::new(-12.0, -15.0));
        }
        let mut last = step(Vec2::ZERO);
        for _ in 0..20 {
            last = step(Vec2::ZERO);
        }
        let (top1, p1) = last;
        let f0_after = p1.footer_rects[0].expect("sticky footer col 0 rendered after scroll");
        let f1_after = p1.footer_rects[1].expect("scrolling footer col 1 rendered after scroll");
        assert_eq!(
            f0_after.top() - top1,
            182.0,
            "footer vertical position stays pinned"
        );
        assert_eq!(
            f0_after.left(),
            f0.left(),
            "sticky footer column stays pinned"
        );
        assert!(
            f1_after.left() < f1.left(),
            "scrolling footer column moved left"
        );
        assert_eq!(
            f1_after.left(),
            p1.body_col_x[1],
            "scrolling footer column tracks body column horizontally"
        );
    }
}
