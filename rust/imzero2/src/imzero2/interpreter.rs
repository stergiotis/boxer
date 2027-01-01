//#![feature(closure_lifetime_binder)]
//#![feature(explicit_tail_calls)]
use crate::fffi::common::{FffiError, FffiResult};
use crate::fffi::io::ImZeroFffiIo;

pub mod capture_replay;
pub mod dock_frame;
pub mod dock_layout;
pub mod hit_regions;
pub mod optree;
pub mod paint_budget;
use dock_frame::{dock_style, paint_pane_frames};
use dock_layout::{
    dock_tab_close_id, hide_bare_tab_bars, parse_dock_initial_layout, reconcile_dock_tabs,
};
use hit_regions::HitShape;
use paint_budget::{DEFAULT_MAX_BUFFER_SIZE, paint_vertex_budget_for};

// Errors produced by the interpreter dispatch. Boundary between FFFI I/O
// (typed-error already) and the previously-panicking interpreter loop:
// graceful EOF (peer closed the pipe) is now distinguishable from a genuine
// I/O failure or an interpreter invariant violation.
#[derive(Debug, thiserror::Error)]
pub enum InterpretError {
    #[error("peer closed pipe (EOF on frame length)")]
    PeerClosed,
    #[error("FFFI error: {0}")]
    Fffi(#[from] FffiError),
    #[error("frame stack underflow during {0}")]
    FrameStackUnderflow(&'static str),
    #[error(
        "function {func_proc_id_raw} consumed beyond frame: {overshoot} B overshot, {consumed} B total"
    )]
    FrameOvershoot {
        func_proc_id_raw: u32,
        consumed: usize,
        overshoot: usize,
    },
}
pub type InterpretResult<T> = Result<T, InterpretError>;

use crate::imzero2::code_view;
use crate::imzero2::console::{ConsoleArgs, ConsoleCache, ConsoleRow};
use crate::imzero2::debugtools::DebugTools;
use crate::imzero2::enums_out::{
    AtomsBuilderMethodId, ButtonBuilderMethodId, CheckboxBuilderMethodId, CodeViewBuilderMethodId,
    CodeViewJobBuilderMethodId, CollapsingHeaderBuilderMethodId, ColorBuilderMethodId,
    ComboBoxBuilderMethodId, ConsoleBuilderMethodId, DatePickerButtonBuilderMethodId,
    DateTimePickerButtonBuilderMethodId, DragValueF64BuilderMethodId, DragValueI64BuilderMethodId,
    DragValueU64BuilderMethodId, EndETableBuilderMethodId, EtColumnBuilderMethodId,
    FrameBuilderMethodId, FuncProcId, GridBuilderMethodId, HyperlinkBuilderMethodId,
    HyperlinkToBuilderMethodId, LabelAtomsBuilderMethodId, LabelAtomsLinkedBuilderMethodId,
    LabelBuilderMethodId, ListRowBuilderMethodId, NewTableBuilderMethodId,
    NewTableColumnBuilderMethodId, PaintCanvasBuilderMethodId, PaintHitCircleBuilderMethodId,
    PaintHitPolygonBuilderMethodId, PaintHitRectBuilderMethodId, PaintImageBuilderMethodId,
    PaintMarkersBuilderMethodId, PaintPolygonFilledBuilderMethodId, PaintSegmentsBuilderMethodId,
    PaintTextBuilderMethodId, PaintTrianglesBuilderMethodId, PanelBottomBuilderMethodId,
    PanelBottomInsideBuilderMethodId, PanelLeftBuilderMethodId, PanelLeftInsideBuilderMethodId,
    PanelRightBuilderMethodId, PanelRightInsideBuilderMethodId, PanelTopBuilderMethodId,
    PanelTopInsideBuilderMethodId, ProgressBarBuilderMethodId, ScrollAreaBuilderMethodId,
    ScrollingTextureBuilderMethodId, SeparatorBuilderMethodId, SliderF64BuilderMethodId,
    SliderI64BuilderMethodId, SliderU64BuilderMethodId, SpinnerBuilderMethodId,
    StyledSectionsBuilderMethodId, TableBuilderMethodId, TableColumnBuilderMethodId,
    TextEditBuilderMethodId, TimeRangePickerBuilderMethodId, TintedScopeBuilderMethodId,
    UiWithLayoutBuilderMethodId, WidgetTextBuilderMethodId, WindowBuilderMethodId,
};
use crate::imzero2::fenums::ResponseFlags;
use crate::imzero2::image::ImageCache;
use crate::imzero2::scrolling_texture::ScrollingTextureCache;
use crate::imzero2::svgexport::{
    ExportState, ExportStateHandle, LinkZonesHandle, TexturePixelCache, TexturePixelCacheHandle,
};
use crate::imzero2::text_edit_highlight;

// Payload attached via `egui::UserData` to a `ViewportCommand::Screenshot` issued
// by `requestScreenshotRect`. The screenshot event handler downcasts to this
// struct when a rect crop is requested; `requestScreenshot` (no crop) continues
// to carry a bare `String` path.
pub struct ScreenshotRequest {
    pub path: String,
    pub rect: Option<egui::Rect>,
}

/// Splice `ins` into `text` over the char range `range` — a selection to
/// replace, or an empty range used as a plain insertion point — returning the
/// new caret as a char index just past the inserted text. Char-indexed
/// throughout via egui's `TextBuffer` (UTF-8-safe); the caller maps egui's
/// `CCursorRange` to `range`. Backs TextEditFluid.InsertAtCursor (ADR-0063).
fn splice_text_at_cursor(text: &mut String, ins: &str, range: std::ops::Range<usize>) -> usize {
    use egui::TextBuffer as _;
    // egui 0.35 wraps text offsets in the `CharIndex` newtype; convert at the
    // TextBuffer boundary and keep this helper's own arithmetic in plain `usize`.
    use egui::text::CharIndex;
    let start = range.start;
    text.delete_char_range(CharIndex(range.start)..CharIndex(range.end));
    let n = text.insert_text(ins, CharIndex(start));
    start + n
}

#[cfg(test)]
mod insert_at_cursor_tests {
    use super::splice_text_at_cursor;

    #[test]
    fn inserts_at_caret() {
        let mut t = String::from("SELECT  FROM t");
        let caret = splice_text_at_cursor(&mut t, "*", 7..7);
        assert_eq!(t, "SELECT * FROM t");
        assert_eq!(caret, 8);
    }

    #[test]
    fn replaces_selection() {
        let mut t = String::from("SELECT a FROM t");
        // range 7..8 selects the 'a'
        let caret = splice_text_at_cursor(&mut t, "bb", 7..8);
        assert_eq!(t, "SELECT bb FROM t");
        assert_eq!(caret, 9);
    }

    #[test]
    fn appends_at_end() {
        let mut t = String::from("abc");
        let caret = splice_text_at_cursor(&mut t, "XYZ", 3..3);
        assert_eq!(t, "abcXYZ");
        assert_eq!(caret, 6);
    }

    #[test]
    fn char_indexed_not_byte_indexed() {
        // 'é' is one char but two UTF-8 bytes; a byte-indexed splice at 2
        // would land mid-codepoint. Char index 2 is right after "hé".
        let mut t = String::from("héllo");
        let caret = splice_text_at_cursor(&mut t, "!", 2..2);
        assert_eq!(t, "hé!llo");
        assert_eq!(caret, 3);
    }
}
fn color32_from_rgba_u32(v: u32) -> egui::Color32 {
    // Go-side packers (color.Hex, styletokens.AsHex) emit STRAIGHT alpha:
    // 0xRRGGBBAA where R/G/B are unscaled by A. Use from_rgba_unmultiplied
    // so egui pre-multiplies internally. The previous from_rgba_premultiplied
    // silently treated source RGB as already-scaled, leaving non-opaque
    // fills over-saturated (alpha only modulated the background blend).
    let r = ((v >> 24) & 0xff) as u8;
    let g = ((v >> 16) & 0xff) as u8;
    let b = ((v >> 8) & 0xff) as u8;
    let a = (v & 0xff) as u8;
    egui::Color32::from_rgba_unmultiplied(r, g, b, a)
}

// Painter drawing commands (accumulated via register-drain pattern)
// All coordinates are relative to canvas origin; translated at render time.
pub enum PaintCmd {
    CircleFilled {
        cx: f32,
        cy: f32,
        radius: f32,
        fill: egui::Color32,
    },
    CircleStroke {
        cx: f32,
        cy: f32,
        radius: f32,
        stroke: egui::Stroke,
    },
    RectFilled {
        min_x: f32,
        min_y: f32,
        max_x: f32,
        max_y: f32,
        rounding: f32,
        fill: egui::Color32,
    },
    RectStroke {
        min_x: f32,
        min_y: f32,
        max_x: f32,
        max_y: f32,
        rounding: f32,
        stroke: egui::Stroke,
    },
    Line {
        from_x: f32,
        from_y: f32,
        to_x: f32,
        to_y: f32,
        stroke: egui::Stroke,
    },
    DashedLine {
        from_x: f32,
        from_y: f32,
        to_x: f32,
        to_y: f32,
        dash_len: f32,
        gap_len: f32,
        stroke: egui::Stroke,
    },
    Arrow {
        ox: f32,
        oy: f32,
        dx: f32,
        dy: f32,
        stroke: egui::Stroke,
    },
    Text {
        px: f32,
        py: f32,
        anchor_h: u8,
        anchor_v: u8,
        text: String,
        font_size: f32,
        color: egui::Color32,
        monospace: bool,
        /// Radians clockwise about the anchor point; 0 is upright.
        angle: f32,
    },
    Polyline {
        points: Vec<[f32; 2]>,
        stroke: egui::Stroke,
    },
    PolygonFilled {
        points: Vec<[f32; 2]>,
        fill: egui::Color32,
        stroke: egui::Stroke,
        concave: bool,
    },
    EllipseFilled {
        cx: f32,
        cy: f32,
        rx: f32,
        ry: f32,
        fill: egui::Color32,
    },
    EllipseStroke {
        cx: f32,
        cy: f32,
        rx: f32,
        ry: f32,
        stroke: egui::Stroke,
    },
    CubicBezier {
        x0: f32,
        y0: f32,
        x1: f32,
        y1: f32,
        x2: f32,
        y2: f32,
        x3: f32,
        y3: f32,
        stroke: egui::Stroke,
    },
    SenseRegion {
        id: egui::Id,
        px: f32,
        py: f32,
        sw: f32,
        sh: f32,
    },
    ClipPush {
        min_x: f32,
        min_y: f32,
        max_x: f32,
        max_y: f32,
    },
    ClipPop,
    Markers {
        xs: Vec<f32>,
        ys: Vec<f32>,
        shape: u8,
        radius: f32,
        color: egui::Color32,
        weight: f32,
        // A circle batch drawn as one mesh (ADR-0338); other shapes ignore it.
        mesh: bool,
        // The ring around each circle; zero width draws none.
        outline: egui::Stroke,
    },
    Triangles {
        xs: Vec<f32>,
        ys: Vec<f32>,
        cols: Vec<u32>,
        // A fringe that fades over a pixel around each triangle (ADR-0338).
        feathered: bool,
    },
    RectsFilled {
        min_xs: Vec<f32>,
        min_ys: Vec<f32>,
        max_xs: Vec<f32>,
        max_ys: Vec<f32>,
        cols: Vec<u32>,
    },
    Segments {
        x0s: Vec<f32>,
        y0s: Vec<f32>,
        x1s: Vec<f32>,
        y1s: Vec<f32>,
        cols: Vec<u32>,
        width: f32,
        tessellated: bool,
        // The same mesh with its long sides fading over a pixel (ADR-0338).
        feathered: bool,
    },
    Image {
        id: u64,
        min_x: f32,
        min_y: f32,
        max_x: f32,
        max_y: f32,
        width_px: u32,
        height_px: u32,
        content_version: u64,
        pixels: Vec<u32>,
        nearest: bool,
        opacity: f32,
    },
    /// A hover/tooltip/accessibility region over a painted mark; resolved
    /// after the frame's paint commands (see `hit_regions`).
    HitRegion {
        id: egui::Id,
        shape: HitShape,
        label: String,
        tip: String,
        tip_body: Option<Vec<u8>>,
        focusable: bool,
    },
}

// ---------------------------------------------------------------------------
// 1. TableConfig — holds builder settings until apply time
//
// We can't use TableBuilder directly as {{Instance}} because
// TableBuilder::new(ui) requires &mut Ui at construction time.
// ---------------------------------------------------------------------------
pub struct TableConfig {
    pub row_height: f32,
    pub num_rows: usize,
    pub striped: bool,
    pub vscroll: bool,
    pub scroll_to_row: Option<usize>,
    pub min_scrolled_height: f32,
    pub max_scroll_height: f32,
}

impl TableConfig {
    pub fn new(row_height: f32, num_rows: u64) -> Self {
        Self {
            row_height,
            num_rows: num_rows as usize,
            striped: false,
            vscroll: true,
            scroll_to_row: None,
            min_scrolled_height: 0.0,
            max_scroll_height: 0.0,
        }
    }
}
// ---------------------------------------------------------------------------
// 2. TableCell — cell content enum
//
// Each variant holds pre-collected data that can be rendered without
// any IPC pipe reads. The render() method draws into the cell's Ui.
//
// Extend this enum to support more cell types (buttons, checkboxes, etc.)
// ---------------------------------------------------------------------------
pub enum TableCell {
    Text(String),
    RichText(egui::WidgetText), // from atoms register
}

impl TableCell {
    pub fn render(&self, ui: &mut egui::Ui) {
        match self {
            Self::Text(text) => {
                ui.label(text.as_str());
            }
            Self::RichText(widget_text) => {
                ui.label(widget_text.clone());
            }
        }
    }
}

/// Draws one table cell's content under the column's alignment. A left
/// column keeps the cell's own layout, which `egui_extras` inherits from
/// the table's surroundings; the other two keep that layout's vertical
/// placement and move only the horizontal one, so the three read on one
/// baseline. Under a vertical layout that is its cross alignment; under
/// a horizontal one the direction is reversed for the right edge, and
/// the centre takes egui's centred layout.
pub fn table_cell_aligned(
    ui: &mut egui::Ui,
    align: Option<egui::Align>,
    add: impl FnOnce(&mut egui::Ui),
) {
    let a = match align {
        Some(a) if a != egui::Align::Min => a,
        _ => return add(ui),
    };
    let base = *ui.layout();
    let layout = if base.is_vertical() {
        base.with_cross_align(a)
    } else if a == egui::Align::Max {
        egui::Layout::right_to_left(base.cross_align)
    } else {
        egui::Layout::centered_and_justified(egui::Direction::LeftToRight)
    };
    ui.with_layout(layout, add);
}
/// Delegate that bridges `egui_dock`'s `TabViewer` trait to FFFI2's deferred
/// opcode block replay. The Go side owns tab identity (u64) and emits each
/// tab's body as a deferred block; `egui_dock` owns the layout (splits, active
/// tab, drag-to-reorder) and calls `ui(&mut tab)` for the active tab only.
///
/// The library never removes a tab on its own — the Go side is the sole
/// authority on which tabs exist, and reconciles the dock state each frame by
/// sending an up-to-date tab id list (see the dockArea apply code). A tab Go
/// marks closable shows `egui_dock`'s close button; a close is recorded in
/// `closed` and refused (`on_close`), and the apply code reports it to Go.
pub struct FffiDockTabViewer<'a, 'b, 'c, R: std::io::BufRead, W: std::io::Write> {
    pub interpreter: &'b mut ImZeroFffi<'a, R, W>,
    pub ctx: &'c egui::Context,
    pub bodies: std::collections::HashMap<u64, Vec<u8>>,
    pub titles: std::collections::HashMap<u64, String>,
    /// Tab ids whose body is NOT wrapped in a live `ScrollArea` (see
    /// `scroll_bars`). Populated from the Go-side `noScrollTabIds` arg.
    pub no_scroll: std::collections::HashSet<u64>,
    /// Tab ids that show the close button. From `closableTabIds`.
    pub closable: std::collections::HashSet<u64>,
    /// The tabs the person asked to close this frame, in the order asked.
    pub closed: Vec<u64>,
    /// Where each tab button was drawn this frame, for the opening the active
    /// tab leaves in its pane's border (`dock_frame`).
    pub tab_rects: std::collections::HashMap<u64, egui::Rect>,
    /// The `Ui` the dock stands in is drawn, and how opaque. `egui_dock`
    /// makes a body's `Ui` from scratch, so without these a body showed on
    /// the bare desktop in the frame a window is measured in, and stood
    /// opaque in a window that was fading in.
    pub visible: bool,
    pub opacity: f32,
}

impl<R: std::io::BufRead, W: std::io::Write> egui_dock::TabViewer
    for FffiDockTabViewer<'_, '_, '_, R, W>
{
    type Tab = u64;

    fn title(&mut self, tab: &mut u64) -> egui::WidgetText {
        self.titles.get(tab).cloned().unwrap_or_else(|| format!("tab {tab}")).into()
    }

    fn ui(&mut self, ui: &mut egui::Ui, tab: &mut u64) {
        if self.visible {
            ui.multiply_opacity(self.opacity);
        } else {
            ui.set_invisible();
        }
        if let Some(block) = self.bodies.get(tab)
            && !block.is_empty()
        {
            // Disjoint field access: bodies (immutable borrow via .get)
            // and interpreter (mutable reborrow) are separate fields of
            // self, so this compiles under NLL.
            let _ = self.interpreter.replay_deferred_block(self.ctx, ui, block);
        }
        // What the tab shows, not what a scrolled body lays out.
        super::a11y::mark_area(
            self.ctx,
            ui.unique_id(),
            egui::accesskit::Role::Pane,
            ui.clip_rect(),
        );
    }

    fn is_closeable(&self, tab: &u64) -> bool {
        self.closable.contains(tab)
    }

    /// A close from the tab's button, its context menu or a middle click:
    /// recorded for Go and refused, so the tab stays until Go stops
    /// declaring it (ADR-0404 §SD8).
    fn on_close(&mut self, tab: &mut u64) -> egui_dock::tab_viewer::OnCloseResponse {
        if !self.closed.contains(tab) {
            self.closed.push(*tab);
        }
        egui_dock::tab_viewer::OnCloseResponse::Ignore
    }

    /// Name the tab button in the accessibility tree. `egui_dock` draws a tab
    /// with a bare `interact`, which registers no AccessKit node, so the
    /// headless driver (ADR-0154) could not click a tab by its title and had
    /// to fall back to coordinates. The title is registered as a button
    /// label here, on the response `egui_dock` hands back for every tab. A
    /// closable tab's close button, drawn the same way under the tab's id
    /// with "close-button", is named "Close <title>".
    fn on_tab_button(&mut self, tab: &mut u64, response: &egui::Response) {
        self.tab_rects.insert(*tab, response.rect);
        let title = self.titles.get(tab).cloned().unwrap_or_else(|| format!("tab {tab}"));
        response.widget_info(|| {
            egui::WidgetInfo::labeled(egui::WidgetType::Button, true, title.clone())
        });
        if self.closable.contains(tab)
            && let Some(close) = self.ctx.read_response(response.id.with("close-button"))
        {
            let label = format!("Close {title}");
            close.widget_info(|| {
                egui::WidgetInfo::labeled(egui::WidgetType::Button, true, label.clone())
            });
        }
    }

    /// Key the tab body's ui id on the Go-assigned tab id rather than
    /// `egui_dock`'s default (`Id::new(self.title(tab).text())`). Titles here are
    /// per-frame view state — play appends graph marks and renames a bound tab
    /// after its node — so a title-derived id churns whenever the title does,
    /// silently resetting that body's `ScrollArea` offset, and two tabs that
    /// happen to share a title in one surface collide. The u64 is stable for
    /// the life of the tab by construction (Go owns tab existence).
    fn id(&mut self, tab: &mut u64) -> egui::Id {
        egui::Id::new(*tab)
    }

    /// `egui_dock` wraps every tab body in `ScrollArea::new(scroll_bars(tab))`
    /// (leaf.rs, default `[true, true]`). For a tab whose body owns its
    /// pointer/scroll interaction — e.g. a map canvas that reads wheel and
    /// zoom input — that wrapper reacts to the same wheel events as the
    /// widget, so one gesture scrolls the panel AND pans the map (the play
    /// Map-tab zoom flicker). Go marks such tabs via `noScrollTabIds`; their
    /// overflow clips instead of scrolling.
    fn scroll_bars(&self, tab: &Self::Tab) -> [bool; 2] {
        if self.no_scroll.contains(tab) {
            [false, false]
        } else {
            [true, true]
        }
    }
}

/// Delegate that bridges `egui_table`'s callback-driven API to FFFI2's
/// deferred opcode block replay. Each cell's buffered opcodes are replayed
/// via `interpreter.replay_deferred_block()` when `egui_table` calls `cell_ui`.
pub struct FffiTableDelegate<'a, 'b, 'c, R: std::io::BufRead, W: std::io::Write> {
    pub interpreter: &'b mut ImZeroFffi<'a, R, W>,
    pub cells: &'c crate::fffi::io::DenseBlockMap,
    pub header_blocks: &'c std::collections::HashMap<(u32, u32), Vec<u8>>,
    pub header_texts: &'c [String],
    pub row_offsets: &'c [f32],
    pub col_count: usize,
    pub default_row_height: f32,
}

impl<R: std::io::BufRead, W: std::io::Write> egui_table::TableDelegate
    for FffiTableDelegate<'_, '_, '_, R, W>
{
    fn prepare(&mut self, _info: &egui_table::PrefetchInfo) {
        // Future: push info.visible_rows / info.visible_columns back to Go
        // via r9 so Go can optimize which cells it emits next frame.
    }

    fn header_cell_ui(&mut self, ui: &mut egui::Ui, cell: &egui_table::HeaderCellInfo) {
        let col = cell.col_range.start;
        let key = (cell.row_nr as u32, col as u32);
        if let Some(block) = self.header_blocks.get(&key)
            && !block.is_empty()
        {
            let _ = self.interpreter.replay_deferred_block(&ui.ctx().clone(), ui, block);
            return;
        }
        if col < self.header_texts.len() {
            ui.heading(self.header_texts[col].as_str());
        }
    }

    fn cell_ui(&mut self, ui: &mut egui::Ui, cell: &egui_table::CellInfo) {
        let block = self.cells.get(cell.row_nr, cell.col_nr as u32);
        if !block.is_empty() {
            let _ = self.interpreter.replay_deferred_block(&ui.ctx().clone(), ui, block);
        }
    }

    fn default_row_height(&self) -> f32 {
        self.default_row_height
    }

    fn row_top_offset(&self, _ctx: &egui::Context, _table_id: egui::Id, row_nr: u64) -> f32 {
        if !self.row_offsets.is_empty() && (row_nr as usize) < self.row_offsets.len() {
            self.row_offsets[row_nr as usize]
        } else {
            row_nr as f32 * self.default_row_height
        }
    }
}

/// One row of the fetchR27Windows drain: a window's outer rect as egui
/// laid it out this frame, whether its body was collapsed, and the outer
/// size its content needed at that layout (`need`). `need` exceeds the
/// rect where the content overflowed the body — after a windowPlace, by
/// how much the placed size fell short. It is not an intrinsic minimum:
/// content that stretches to fill the body needs exactly what it got.
#[derive(Clone, Copy, Debug)]
pub struct WindowGeomRow {
    pub id: u64,
    pub rect: egui::Rect,
    pub collapsed: bool,
    pub need: egui::Vec2,
}

pub struct ImZeroFffi<'a, R: std::io::BufRead, W: std::io::Write> {
    pub(crate) io: ImZeroFffiIo<R, W>,

    r0_atoms: egui::Atoms<'a>,
    r1_widget_text: egui::WidgetText,

    r7_ids: Vec<u64>,
    r7_responses: Vec<ResponseFlags>,
    r8_response_flags_filter: ResponseFlags,

    r9_u64_ids: Vec<u64>,
    r9_u64_values: Vec<u64>,
    r9_f64_ids: Vec<u64>,
    r9_f64_values: Vec<f64>,
    r9_i64_ids: Vec<u64>,
    r9_i64_values: Vec<i64>,
    r9_s_ids: Vec<u64>,
    r9_s_values: Vec<String>,
    // Texture ids interpreted this frame while starved — no usable cache
    // entry AND no pixels in the payload to (re)build one (a send-once
    // uploader whose full send went into a discarded hidden-tab buffer, or
    // whose entry the idle LRU evicted). Drained by fetchR22StarvedTextures;
    // the Go sender re-arms and re-ships. Ids are in the sender's own id
    // space (widget ids; `paintImage`'s Go-derived image ids).
    r22_starved_texture_ids: Vec<u64>,
    // Scratch slot for TextEditFluid.InsertAtCursor: the `insertAtCursor`
    // builder-method arm stashes the snippet here; the TextEdit apply code
    // splices it at the caret and clears the slot within the same handler
    // invocation for the same widget id (so it never leaks across widgets,
    // even when the editor is culled). See ADR-0063.
    text_edit_pending_insert: Option<String>,
    // Scratch slot for TextEditFluid.HighlightJob (ADR-0130): the
    // `highlightJob` builder-method arm stashes the evaluated CodeViewJob
    // here; the TextEdit apply code turns it into a layouter for the same
    // widget and clears the slot within the same handler invocation.
    // Sections are advisory — text_edit_highlight reconciles them against
    // the live buffer and gap-fills, so a stale or malformed job degrades
    // to plain text, never to dropped glyphs.
    text_edit_pending_highlight: Option<code_view::CodeViewJobData>,
    // Scratch slots for TextEditFluid.SectionStyled / .NoWrapLayout
    // (ADR-0130 L3), consumed by the same TextEdit apply as the highlight
    // job above. Styled sections are the sparse overlay channel (underline,
    // background, strikethrough, italics); no-wrap is the gutter's alignment
    // contract — galley rows equal logical lines.
    text_edit_pending_styled: Option<Vec<text_edit_highlight::StyledSection>>,
    text_edit_pending_no_wrap: bool,
    // Scratch slot for TextEditFluid.ReportCursor (ADR-0130 L3): the apply
    // block reads the persisted TextEditState it already loads for
    // insertAtCursor and pushes the sorted cursor char range as a packed u64.
    text_edit_pending_report_cursor: bool,
    text_edit_pending_report_rects: bool,
    // Scratch slot for TextEditFluid.SetCursor: the inbound half of the caret
    // channel, packed exactly like ReportCursor's outbound value (low half
    // start, high half end, CHAR offsets). One-shot like insertAtCursor —
    // applied only on frames the method is present, because a range re-applied
    // every frame would pin the caret and make the editor unusable.
    text_edit_pending_set_cursor: Option<(u64, bool)>,
    // Scratch slot for TextEditFluid.CaptureTab (ADR-0147 SD10, built for
    // ADR-0190 SD5): take Tab away from the editor for ONE frame and report it
    // on the ADR-0177 key-capture register. One-shot like insertAtCursor — a
    // completion pane emits it only while it has something to complete, so Tab
    // means a tab character every other frame.
    text_edit_pending_capture_tab: bool,
    // captureKeys (ADR-0214 §SD9): the mask form of the flag above. One bit
    // per keycodes::Code; drained by the textEdit apply block before the
    // widget runs, so a masked key never reaches the editor as text.
    text_edit_pending_capture_keys: u64,
    text_edit_pending_capture_chords: (u64, u8),
    // Scratch slot for TextEditFluid.AccessibleName: the name the textEdit
    // apply block sets as the AccessKit node's label once the widget has
    // filled the node. One-shot like insertAtCursor, taken by the next
    // TextEdit's apply.
    text_edit_pending_accessible_name: Option<String>,
    // ADR-0088 runtime codec pipeline: `setVideoPipeline` stashes the
    // requested codec here (0=H.264, 1=VP9, 2=AV1); the headless host drains
    // it after dispatch and re-points the encoder. `video_cap_*` are pushed
    // by the host each frame (browser-decode ∩ host-encode capabilities) and
    // drained to Go by `fetchVideoCapabilities`.
    video_pipeline_request: Option<u8>,
    video_cap_ids: Vec<u64>,
    video_cap_flags: Vec<u32>,
    video_stream_info: Vec<u64>,
    // egui_table prefetch feedback: per-table visible range, filled by
    // EtStripedDelegate::prepare (declared in the endETable IDL apply
    // code) and drained by fetchR9EtPrefetch. 5 values per id:
    // (rowBegin, rowEnd, colBegin, colEnd, numStickyCols) — all u64 for
    // a single uniform column stream on the wire.
    pub r9_et_prefetch_ids: Vec<u64>,
    pub r9_et_prefetch_values: Vec<u64>,

    r10_true_ids: Vec<u64>,
    r10_false_ids: Vec<u64>,

    // Scratch slot for the current Window arm's OpenBound method.
    // The codegen wraps construction code on the RHS of `let mut w = …`
    // which has no room for an outer-scope scratch let; the openBound
    // builder method writes here and the Window apply block drains it
    // with std::mem::take so each invocation starts from zero.
    scratch_open_binding_id: u64,
    // Scratch slot for the Window arm's `maximized` method, drained the
    // same way as scratch_open_binding_id.
    scratch_window_maximized: bool,
    // The same for its `ofShell` method.
    scratch_window_of_shell: bool,
    // The shell's chords pressed this frame (ADR-0346 §SD5), drained from
    // egui's input queue at the start of the frame — before any widget
    // runs — and taken by fetchShellChords at its end.
    shell_chords: u64,
    // One-frame window placements queued by the windowPlace procedural op,
    // keyed by window id; the Window apply block consumes its entry (as a
    // fixed rect for that frame), and prepare_next_frame drops any left
    // over from a window that was not emitted.
    pending_window_place: std::collections::HashMap<u64, egui::Rect>,
    // Window geometry reported to Go (fetchR27Windows): one row per
    // egui::Window shown this frame, plus the desktop rect the shell's
    // panels left free (NaN until a window has been shown). Z-order is
    // read at fetch time, after every window of the frame has run.
    pub r27_windows: Vec<WindowGeomRow>,
    pub r27_work_rect: egui::Rect,

    r11_color32: egui::Color32,

    debug_tools: DebugTools,
    pub animation_freeze: bool,

    message_offsets: Vec<usize>,
    message_lengths: Vec<u32>,
    message_func_proc_ids_raw: Vec<u32>,
    // Most recent frame that successfully parsed and completed (matched
    // its declared msg_len exactly). Logged alongside any wire-desync
    // error so the operator can see the last *good* point of the
    // protocol — the bad frame is almost always emitted by the opcode
    // immediately after it (Go-side encoder writes more/less than the
    // Rust apply reads, leaving extra/missing bytes in the pipe).
    last_good_func_proc_id_raw: Option<u32>,
    last_good_msg_len: Option<u32>,
    last_good_byte_offset: Option<usize>,
    // Ring buffer of the most recent FRAME_TRAIL_LEN cleanly-parsed
    // frames (oldest at trail_head, newest at trail_head-1 mod len).
    // Dumped once per desync event so the operator can read the full
    // approach. Combined with desync_already_logged to suppress the
    // cascade — `let _ = self.interpret_outer(...)` call sites (e.g.
    // line 2362) silently drop inner errors, so a single Go-side
    // encoder bug fires every nested closure body and floods the log
    // with downstream noise. We log the trail exactly once per error
    // and reset the flag on the next clean frame.
    frame_trail: [(u32, u32, usize); 16],
    frame_trail_head: usize,
    frame_trail_count: u64,
    desync_already_logged: bool,

    pub table_columns: Vec<egui_extras::Column>,
    // One per table_columns entry: the column's text alignment, which
    // egui_extras::Column cannot carry.
    pub table_column_aligns: Vec<egui::Align>,
    pub table_header_texts: Vec<String>,
    pub table_cells: Vec<TableCell>,
    pub et_columns: Vec<egui_table::Column>,
    pub et_header_texts: Vec<String>,
    pub et_row_heights: Vec<f32>,
    // newTable (egui_extras::TableBuilder via deferred block maps).
    // Independent of table_* registers so c.Table and c.NewTable can coexist
    // in one frame without aliasing.
    pub new_table_columns: Vec<egui_extras::Column>,
    pub new_table_row_heights: Vec<f32>,
    // Painter registers
    pub paint_cmds: Vec<PaintCmd>,

    // CodeView register + cache
    pub r12_code_view_job: code_view::CodeViewJobData,
    pub code_view_cache: code_view::CodeViewCache,

    // Styled-section register (ADR-0130 L3): the parallel overlay channel a
    // `styledSections` evaluated arg accumulates into and a consuming node
    // takes. Separate from r12 so the color-only Section the read-only
    // codeview producers share does not move.
    pub r24_styled_sections: Vec<text_edit_highlight::StyledSection>,

    // r14 (single-slot PaintCanvas pointer) is retired — see the note where
    // its fetcher used to be, in the fetchers IDL. Per-canvas pointer state is
    // r24; the canvas-local hover the wheel row carries is a local in the
    // paintCanvas apply code.

    // ADR-0140 canvas wheel capture: per-id scroll/zoom (and canvas-local
    // hover) a paintCanvas owned this frame while the pointer was over it, via
    // .CaptureZoom() / .CaptureScroll(). Parallel arrays keyed by the canvas
    // widget id, drained by FetchR23CanvasWheel; cleared in prepare_next_frame.
    r23_canvas_wheel_ids: Vec<u64>,
    r23_canvas_wheel_scroll_x: Vec<f32>,
    r23_canvas_wheel_scroll_y: Vec<f32>,
    r23_canvas_wheel_zoom: Vec<f32>,
    r23_canvas_wheel_hover_x: Vec<f32>,
    r23_canvas_wheel_hover_y: Vec<f32>,

    // ADR-0149 M1 canvas pointer, per id: every paintCanvas contributes one
    // row per frame — its screen origin plus the pointer in canvas-relative
    // coordinates (NaN when the pointer is neither over it nor dragging it).
    // Unlike the single-slot r14 registers this survives multiple canvases
    // per frame; unlike r23 it is unconditional, not capture-gated. The
    // pointer is interact_pointer_pos-first so a drag that leaves the canvas
    // keeps reporting (pan beyond the edge). Parallel arrays keyed by the
    // canvas widget id, drained by FetchR24CanvasPointers; cleared in
    // prepare_next_frame.
    r24_canvas_pointer_ids: Vec<u64>,
    r24_canvas_pointer_origin_x: Vec<f32>,
    r24_canvas_pointer_origin_y: Vec<f32>,
    r24_canvas_pointer_pos_x: Vec<f32>,
    r24_canvas_pointer_pos_y: Vec<f32>,
    r24_canvas_pointer_mods: Vec<u8>,

    // reportCursorRects rows, keyed by the textEdit id: sixteen floats per
    // row (the primary and the secondary cursor's, the text's and the clip
    // rectangle), the primary cursor's row and the row count. Drained by
    // FetchR28TextRects; cleared in prepare_next_frame.
    r28_text_rect_ids: Vec<u64>,
    r28_text_rect_vals: Vec<f32>,
    r28_text_rect_rows: Vec<u32>,
    r28_text_rect_row_counts: Vec<u32>,

    // Console rows (ADR-0359 SD3), in the order the consoles produced them:
    // the widget id, the row's kind (console::kind), and its payload, the
    // payloads concatenated with their lengths beside. Drained by
    // FetchR29Console; cleared in prepare_next_frame.
    r29_console_ids: Vec<u64>,
    r29_console_kinds: Vec<u8>,
    r29_console_lens: Vec<u32>,
    r29_console_data: Vec<u8>,

    // ADR-0177 SD6 key captures, per id: one row per captured key EVENT, so a
    // widget that sees two presses in a frame contributes two rows — unlike
    // r24, where each canvas contributes exactly one. Parallel arrays keyed by
    // the capturing widget's id, drained by FetchR26KeyCaptures and cleared in
    // prepare_next_frame.
    //
    // Drained rather than retained, and that is the decision: a key press is an
    // event, not a state. Retaining it would replay last frame's press every
    // frame until the next one arrived, which for a tree cursor means one
    // ArrowDown scrolling forever.
    r26_key_capture_ids: Vec<u64>,
    r26_key_capture_codes: Vec<u8>,
    r26_key_capture_mods: Vec<u8>,
    // Edge byte per captured event (ADR-0279 §SD1): bit 0 down, bit 1 repeat.
    r26_key_capture_edges: Vec<u8>,

    // Per-frame ui.min_rect() snapshots stamped by the captureUiRect
    // procedural op, drained by fetchR21UiRects. Parallel arrays of
    // equal length — one row per capture in registration order. Used
    // by the bezier-connector affordance to learn viewport-absolute
    // rects of named Ui scopes (host, inspector window content)
    // without exposing a per-widget rect query.
    pub r21_ui_rect_seqs: Vec<u64>,
    pub r21_ui_rect_min_x: Vec<f32>,
    pub r21_ui_rect_min_y: Vec<f32>,
    pub r21_ui_rect_max_x: Vec<f32>,
    pub r21_ui_rect_max_y: Vec<f32>,

    // egui_table settled column widths (ADR-0151 §SD4), pushed after
    // Table::show by tables that opted in via applyWidths. ids[i] owns
    // counts[i] entries in values, laid end to end — the column count
    // varies per table, so this cannot use the fixed stride r9 uses.
    pub r25_et_colwidth_ids: Vec<u64>,
    pub r25_et_colwidth_counts: Vec<u64>,
    pub r25_et_colwidth_values: Vec<f32>,

    // Last width epoch applied per table widget id, across every table
    // surface (egui_table's endETable, egui_extras' table and newTable).
    // Retained across frames with tick-based LRU eviction.
    pub width_epochs: std::collections::HashMap<u64, u32>,
    width_epoch_last_used: std::collections::HashMap<u64, u64>,

    // egui_dock layout state keyed by dock-area id. Persisted across frames
    // with tick-based LRU eviction.
    pub dock_states: std::collections::HashMap<u64, egui_dock::DockState<u64>>,
    dock_state_last_used: std::collections::HashMap<u64, u64>,
    retained_tick: u64,

    // scrollingTexture (ADR-0009) — ring-buffer pixel widget; texture cache
    // keyed by widget id, caller-owned scroll head. Module: scrolling_texture.
    pub scrolling_texture: ScrollingTextureCache,
    // Console widgets (ADR-0359): the VT core and its screen per widget id,
    // kept across frames, evicted when long undrawn. Module: console.
    pub consoles: ConsoleCache,
    // Input areas (ADR-0446): what each reported and holds pressed, and the
    // rows FetchR33InputAreas drains. Module: input_area.
    pub input_areas: crate::imzero2::input_area::InputAreas,

    // image — RGBA pixel widget; texture cache keyed by widget id, upload
    // gated by Go-supplied content_version. Module: image.
    pub image_cache: ImageCache,

    // ADR-0149 M4 paintImage — a second ImageCache for painter-lane textured
    // rects (heatmap texture route and raster underlays), keyed by a
    // Go-derived image id. Same content-version + starved-report protocol
    // as image_cache.
    pub paint_image_cache: ImageCache,
    // Screens of other hosts, drawn from their meshes. Module: mesh_screen.
    pub mesh_screens: crate::imzero2::mesh_screen::MeshScreens,

    // ADR-0363 §M2 (proposed): what the `announce` op queued this pass, spoken
    // through two live-region nodes emitted after the body; and the
    // `accessibleList` blocks open around the op being interpreted, innermost
    // last, which their `accessibleListItem` rows report to. Module: a11y.
    pub announcer: crate::imzero2::a11y::Announcer,
    pub a11y_lists: Vec<crate::imzero2::a11y::ListFrame>,

    // Frame-metrics introspection — captured at the bottom of
    // interpret_commands_outer, drained by the fetchFrameMetrics fetcher
    // with one-frame display lag. Reported in microseconds; saturates at
    // u32::MAX (~71 minutes per frame, well past anything we want to see).
    pub last_interpret_us: u32,
    /// Set while a capture replay runs (ADR-0281 §SD5); the generated apply
    /// code of host-effect nodes and fetchers is skipped then.
    pub(crate) capture_replay: bool,
    /// Set while a replay fitted to its content runs (ADR-0417 §SD4): a
    /// scroll area does not scroll then, and grows to its content.
    pub(crate) capture_fit: bool,
    /// Tooltip hit regions collected while a capture replay runs, emitted as
    /// native SVG `<title>` elements.
    pub(crate) capture_tip_zones: Vec<crate::imzero2::svgexport::TipZone>,
    /// The host's rasterizer for captures; `None` on a host without one,
    /// which answers a capture as unsupported (ADR-0281 §SD5).
    pub(crate) capture_raster: Option<Box<dyn capture_replay::CaptureRasterI>>,
    /// The last capture's result, until `fetchCaptureResult` takes it.
    pub(crate) capture_result: Option<capture_replay::CaptureResult>,
    /// Records which widgets each message drew while a `tree` capture
    /// replays (ADR-0301); `None` otherwise, including on the live frame.
    pub(crate) op_tree: Option<optree::OpTreeRecorder>,
    /// The fonts an SVG capture embeds: the export plugin's resolver.
    pub(crate) capture_fonts: Option<std::sync::Arc<crate::imzero2::svgexport::FontResolver>>,
    pub last_pass_nr: u64,

    // Paint geometry budget (ADR-0338). Every painter-lane command adds an
    // estimate of the vertices it tessellates into; a command that would take
    // the frame past `paint_vertex_budget` is skipped and counted instead.
    // The budget is half the device's largest buffer in vertices, because
    // egui-wgpu grows its vertex buffer by doubling — a frame needing just
    // over half the limit can already ask for a buffer past it, which wgpu
    // treats as fatal. The running pair resets at the top of each pass; the
    // `last_` pair is the previous pass's, drained by `fetchPaintBudget`.
    pub paint_vertex_budget: u64,
    paint_vertices: u64,
    paint_skipped: u32,
    pub last_paint_vertices: u64,
    pub last_paint_skipped: u32,

    // Nanoseconds this pass spent BLOCKED waiting for Go to emit the next
    // opcode, accumulated by `begin_consume_message` and subtracted from the
    // wall-clock span in `interpret_commands_outer`.
    //
    // Go streams a frame opcode by opcode (each `SendSingleUseMsg` flushes),
    // and the lock-step keeps Go from running ahead — it is released only when
    // this pass serves the previous frame's fetches. So Go builds its widgets
    // *while this pass is already inside the read loop*, and an unadjusted
    // span bills Go's whole widget build to Rust. Subtracting the blocked time
    // is what keeps `last_interpret_us` a measure of Rust dispatch rather than
    // a second copy of the Go side's `render_us`. See ADR-0062.
    read_blocked_ns: u64,

    // SVG export hand-off — written by the `exportSvg` IDL opcode (during
    // FFFI dispatch), read by `SvgExportPlugin::on_end_pass` later the same
    // pass. The plugin is registered in `App::new` with a clone of this
    // handle, so the path Go writes here becomes the file the plugin
    // produces before tessellation.
    pub export_state: ExportStateHandle,

    // CPU-side mirror of texture pixels for SVG `<image>` embedding.
    // Populated by `ImageCache::upload` whenever a Go-supplied image is
    // uploaded; read by the SVG visitor when `Shape::Mesh.texture_id`
    // points at a known texture. Shared with the plugin via a clone.
    pub texture_cache: TexturePixelCacheHandle,

    // Per-frame hyperlink registry. The Hyperlink / HyperlinkTo apply
    // code pushes (rect, url) after the widget renders; the SVG visitor
    // drains it at export time and wraps overlapping text shapes in
    // `<a href="…">`. Cleared in `prepare_next_frame`. Future: the Go
    // side can rewrite URLs (e.g. resolve relative-paths for SVG
    // viewers) by mutating the underlying String before the next frame.
    pub link_zones: LinkZonesHandle,
}

impl<R: std::io::BufRead, W: std::io::Write> ImZeroFffi<'_, R, W> {
    /// ADR-0088: take a pending runtime codec-pipeline request (set by the
    /// `setVideoPipeline` opcode); the headless host applies it to the encoder.
    pub fn take_video_pipeline_request(&mut self) -> Option<u8> {
        self.video_pipeline_request.take()
    }

    /// ADR-0088: publish the video-pipeline capabilities for Go to drain via
    /// `fetchVideoCapabilities`. Each entry is (codecId, flags); flags bit0 =
    /// host-can-encode, bit1 = browser-decode-supported, bit2 = smooth,
    /// bit3 = power-efficient. Replaces any not-yet-fetched set.
    pub fn set_video_capabilities(&mut self, caps: &[(u8, u32)]) {
        self.video_cap_ids.clear();
        self.video_cap_flags.clear();
        for &(id, flags) in caps {
            self.video_cap_ids.push(id as u64);
            self.video_cap_flags.push(flags);
        }
    }

    /// ADR-0088: publish the active stream telemetry for Go to drain via
    /// `fetchVideoStreamInfo`. The headless host packs `[width, height, fps,
    /// cadence, bitrate_kbps, frames_sent, frames_dropped, frames_in_flight,
    /// codec]` — the last is the lane actually served (`VideoCodec::as_u8`).
    pub fn set_video_stream_info(&mut self, values: &[u64]) {
        self.video_stream_info.clear();
        self.video_stream_info.extend_from_slice(values);
    }
}

impl<R: std::io::BufRead, W: std::io::Write> ImZeroFffi<'_, R, W> {
    pub fn new(r: R, w: W) -> Self {
        let mut r8 = ResponseFlags::all();
        r8.remove(ResponseFlags::ENABLED);
        let mut s = Self {
            io: ImZeroFffiIo::new(r, w),
            r0_atoms: egui::Atoms::default(),
            r1_widget_text: egui::WidgetText::default(),
            r7_ids: Vec::with_capacity(1024),
            r7_responses: Vec::with_capacity(1024),
            r8_response_flags_filter: r8,
            r9_u64_ids: Vec::with_capacity(1024),
            r9_u64_values: Vec::with_capacity(1024),
            r9_f64_ids: Vec::with_capacity(1024),
            r9_f64_values: Vec::with_capacity(1024),
            r9_i64_ids: Vec::with_capacity(1024),
            r9_i64_values: Vec::with_capacity(1024),
            r9_s_ids: Vec::with_capacity(1024),
            r9_s_values: Vec::with_capacity(1024),
            r22_starved_texture_ids: Vec::with_capacity(8),
            text_edit_pending_insert: None,
            text_edit_pending_highlight: None,
            text_edit_pending_styled: None,
            text_edit_pending_no_wrap: false,
            text_edit_pending_report_cursor: false,
            text_edit_pending_report_rects: false,
            text_edit_pending_set_cursor: None,
            text_edit_pending_capture_tab: false,
            text_edit_pending_capture_keys: 0,
            text_edit_pending_capture_chords: (0, 0),
            text_edit_pending_accessible_name: None,
            r9_et_prefetch_ids: Vec::with_capacity(8),
            r9_et_prefetch_values: Vec::with_capacity(32),
            r10_true_ids: Vec::with_capacity(1024),
            r10_false_ids: Vec::with_capacity(1024),
            scratch_open_binding_id: 0,
            scratch_window_maximized: false,
            scratch_window_of_shell: false,
            shell_chords: 0,
            pending_window_place: std::collections::HashMap::with_capacity(8),
            r27_windows: Vec::with_capacity(16),
            r27_work_rect: egui::Rect::NAN,
            debug_tools: DebugTools::new(),
            animation_freeze: false,
            message_offsets: vec![],
            message_lengths: vec![],
            message_func_proc_ids_raw: vec![],
            last_good_func_proc_id_raw: None,
            last_good_msg_len: None,
            last_good_byte_offset: None,
            frame_trail: [(0u32, 0u32, 0usize); 16],
            frame_trail_head: 0,
            frame_trail_count: 0,
            desync_already_logged: false,
            r11_color32: egui::Color32::TRANSPARENT,
            table_columns: Vec::with_capacity(16),
            table_column_aligns: Vec::with_capacity(16),
            table_header_texts: Vec::with_capacity(16),
            table_cells: Vec::with_capacity(256),
            et_columns: Vec::with_capacity(16),
            et_header_texts: Vec::with_capacity(16),
            et_row_heights: Vec::new(),
            new_table_columns: Vec::with_capacity(16),
            new_table_row_heights: Vec::with_capacity(64),
            paint_cmds: Vec::with_capacity(32),
            r12_code_view_job: code_view::CodeViewJobData::default(),
            code_view_cache: code_view::CodeViewCache::new(),
            r24_styled_sections: Vec::with_capacity(8),
            r23_canvas_wheel_ids: Vec::with_capacity(16),
            r23_canvas_wheel_scroll_x: Vec::with_capacity(16),
            r23_canvas_wheel_scroll_y: Vec::with_capacity(16),
            r23_canvas_wheel_zoom: Vec::with_capacity(16),
            r23_canvas_wheel_hover_x: Vec::with_capacity(16),
            r23_canvas_wheel_hover_y: Vec::with_capacity(16),
            r24_canvas_pointer_ids: Vec::with_capacity(16),
            r24_canvas_pointer_origin_x: Vec::with_capacity(16),
            r24_canvas_pointer_origin_y: Vec::with_capacity(16),
            r24_canvas_pointer_pos_x: Vec::with_capacity(16),
            r24_canvas_pointer_pos_y: Vec::with_capacity(16),
            r24_canvas_pointer_mods: Vec::with_capacity(16),
            r28_text_rect_ids: Vec::with_capacity(8),
            r28_text_rect_vals: Vec::with_capacity(8 * 16),
            r28_text_rect_rows: Vec::with_capacity(8),
            r28_text_rect_row_counts: Vec::with_capacity(8),
            r29_console_ids: Vec::with_capacity(8),
            r29_console_kinds: Vec::with_capacity(8),
            r29_console_lens: Vec::with_capacity(8),
            r29_console_data: Vec::with_capacity(256),
            r26_key_capture_ids: Vec::with_capacity(8),
            r26_key_capture_codes: Vec::with_capacity(8),
            r26_key_capture_mods: Vec::with_capacity(8),
            r26_key_capture_edges: Vec::with_capacity(8),
            r21_ui_rect_seqs: Vec::with_capacity(8),
            r21_ui_rect_min_x: Vec::with_capacity(8),
            r21_ui_rect_min_y: Vec::with_capacity(8),
            r21_ui_rect_max_x: Vec::with_capacity(8),
            r21_ui_rect_max_y: Vec::with_capacity(8),
            r25_et_colwidth_ids: Vec::with_capacity(4),
            r25_et_colwidth_counts: Vec::with_capacity(4),
            r25_et_colwidth_values: Vec::with_capacity(32),
            width_epochs: std::collections::HashMap::new(),
            width_epoch_last_used: std::collections::HashMap::new(),
            dock_states: std::collections::HashMap::new(),
            dock_state_last_used: std::collections::HashMap::new(),
            retained_tick: 0,
            video_pipeline_request: None,
            video_cap_ids: Vec::new(),
            video_cap_flags: Vec::new(),
            video_stream_info: Vec::new(),
            scrolling_texture: ScrollingTextureCache::new(),
            consoles: ConsoleCache::default(),
            input_areas: Default::default(),
            image_cache: ImageCache::new(),
            paint_image_cache: ImageCache::new(),
            mesh_screens: Default::default(),
            announcer: Default::default(),
            a11y_lists: Vec::new(),
            last_interpret_us: 0,
            capture_replay: false,
            capture_fit: false,
            capture_tip_zones: Vec::new(),
            capture_raster: None,
            capture_result: None,
            op_tree: None,
            capture_fonts: None,
            last_pass_nr: 0,
            paint_vertex_budget: paint_vertex_budget_for(DEFAULT_MAX_BUFFER_SIZE),
            paint_vertices: 0,
            paint_skipped: 0,
            last_paint_vertices: 0,
            last_paint_skipped: 0,
            read_blocked_ns: 0,
            export_state: std::sync::Arc::new(std::sync::Mutex::new(ExportState::default())),
            texture_cache: std::sync::Arc::new(std::sync::Mutex::new(TexturePixelCache::default())),
            link_zones: std::sync::Arc::new(std::sync::Mutex::new(Vec::new())),
        };
        // Wire ImageCache + ScrollingTextureCache so both mirror their
        // RGBA pixels into the shared texture_cache. This lets the SVG
        // visitor embed `Shape::Mesh.texture_id` as an `<image>` data
        // URL for image widgets, heatmaps, and scrolling textures alike.
        s.image_cache.attach_texture_cache(s.texture_cache.clone());
        s.paint_image_cache.attach_texture_cache(s.texture_cache.clone());
        s.scrolling_texture.attach_texture_cache(s.texture_cache.clone());
        s
    }
    pub fn render_debug_tools(&mut self, ctx: &egui::Context, ui: &mut egui::Ui) {
        self.debug_tools.render_debug_tools(&self.io, ctx, ui);
    }
    pub fn prepare_next_frame(&mut self) {
        self.io.reset_counts();
        {
            if !self.r7_ids.is_empty() {
                tracing::debug!(
                    len = self.r7_ids.len(),
                    "r7 is not empty (widget responses not fetched), clearing"
                );
            }
            self.r7_ids.clear();
            self.r7_responses.clear();
        }
        // Clear any unfetched per-frame value/toggle/starved registers so
        // stale rows from a frame that skipped its fetchers cannot leak into
        // a later frame.
        self.r9_u64_ids.clear();
        self.r9_u64_values.clear();
        self.r9_f64_ids.clear();
        self.r9_f64_values.clear();
        self.r9_i64_ids.clear();
        self.r9_i64_values.clear();
        self.r9_s_ids.clear();
        self.r9_s_values.clear();
        self.r9_et_prefetch_ids.clear();
        self.r9_et_prefetch_values.clear();
        self.r10_true_ids.clear();
        self.r10_false_ids.clear();
        self.r22_starved_texture_ids.clear();

        {
            if !self.r23_canvas_wheel_ids.is_empty() {
                tracing::debug!(
                    len = self.r23_canvas_wheel_ids.len(),
                    "r23 canvas-wheel not empty (captures not fetched), clearing"
                );
            }
            self.r23_canvas_wheel_ids.clear();
            self.r23_canvas_wheel_scroll_x.clear();
            self.r23_canvas_wheel_scroll_y.clear();
            self.r23_canvas_wheel_zoom.clear();
            self.r23_canvas_wheel_hover_x.clear();
            self.r23_canvas_wheel_hover_y.clear();
        }

        {
            // r24 rows are re-stamped by every canvas every frame; an unfetched
            // frame is normal (no reader registered), so no debug log here.
            self.r24_canvas_pointer_ids.clear();
            self.r24_canvas_pointer_origin_x.clear();
            self.r24_canvas_pointer_origin_y.clear();
            self.r24_canvas_pointer_pos_x.clear();
            self.r24_canvas_pointer_pos_y.clear();
            self.r24_canvas_pointer_mods.clear();
            // r28 rows likewise: re-stamped by every asking textEdit.
            self.r28_text_rect_ids.clear();
            self.r28_text_rect_vals.clear();
            self.r28_text_rect_rows.clear();
            self.r28_text_rect_row_counts.clear();
        }

        if !self.r29_console_ids.is_empty() {
            // Unlike r24 and r28 these rows are not re-stamped: a key typed
            // into a console is in them once. A frame whose rows went unfetched
            // lost input, which is worth a line.
            tracing::debug!(
                rows = self.r29_console_ids.len(),
                "r29 console rows were not fetched"
            );
            self.r29_console_ids.clear();
            self.r29_console_kinds.clear();
            self.r29_console_lens.clear();
            self.r29_console_data.clear();
        }

        {
            // r25 is re-stamped every frame by every opted-in etable, so an
            // unfetched frame is normal (a table using applyWidths without a
            // resolver reading back). Cleared without a log, as r24 is.
            //
            // width_epochs is deliberately NOT cleared: it is retained
            // state, and forgetting it would make every frame look like an
            // epoch change and re-apply widths on top of a live drag.
            self.r25_et_colwidth_ids.clear();
            self.r25_et_colwidth_counts.clear();
            self.r25_et_colwidth_values.clear();
        }

        {
            // Logged when non-empty, unlike r24/r25: reaching here with rows
            // means keys were CONSUMED from egui's queue and then dropped
            // without being read. That is strictly worse than an unfetched
            // snapshot register — the event is gone, so nothing downstream can
            // act on it either, and the symptom is a widget that ignores the
            // keyboard while the parent ScrollArea has also stopped scrolling.
            if !self.r26_key_capture_ids.is_empty() {
                tracing::debug!(
                    len = self.r26_key_capture_ids.len(),
                    "r26 key captures not empty (consumed but not fetched), clearing"
                );
            }
            self.r26_key_capture_ids.clear();
            self.r26_key_capture_codes.clear();
            self.r26_key_capture_mods.clear();
            self.r26_key_capture_edges.clear();
        }

        // Hyperlink zones — cleared so a removed link doesn't carry into
        // the next frame's SVG export. Cheap: typically <10 entries per
        // frame and most demos have zero.
        if let Ok(mut zones) = self.link_zones.lock() {
            zones.clear();
        }

        self.table_columns.clear();
        self.table_column_aligns.clear();
        self.table_header_texts.clear();
        self.table_cells.clear();
        self.et_columns.clear();
        self.et_header_texts.clear();
        self.et_row_heights.clear();
        self.new_table_columns.clear();
        self.new_table_row_heights.clear();
        self.paint_cmds.clear();
        self.r21_ui_rect_seqs.clear();
        self.r27_windows.clear();
        self.r27_work_rect = egui::Rect::NAN;
        self.pending_window_place.clear();
        self.r21_ui_rect_min_x.clear();
        self.r21_ui_rect_min_y.clear();
        self.r21_ui_rect_max_x.clear();
        self.r21_ui_rect_max_y.clear();
        self.r12_code_view_job.text.clear();
        self.r12_code_view_job.sections.clear();
        self.r24_styled_sections.clear();
    }
    pub fn interpret_commands_outer(&mut self, ctx: &egui::Context) -> InterpretResult<()> {
        let t0 = crate::imzero2::clock::Instant::now();
        self.read_blocked_ns = 0;
        self.paint_vertices = 0;
        self.paint_skipped = 0;
        Self::handle_screenshot_event(ctx);
        // The shell's chords leave the queue before any widget sees them, so
        // a focused text edit neither types the letter nor moves on the
        // arrow (ADR-0346 §SD5). fetchShellChords takes the set at frame end.
        self.shell_chords |= crate::imzero2::keychord::drain_shell_chords(ctx);
        // Advance per-frame state for widgets that need it. Must run exactly
        // once per real frame; `interpret_outer` alone does not qualify
        // because it is re-entered from `replay_deferred_block`.
        self.scrolling_texture.tick();
        self.consoles.tick();
        self.input_areas.tick();
        self.image_cache.tick();
        self.paint_image_cache.tick();
        self.mesh_screens.tick();
        self.evict_retained_maps();
        // egui 0.35: root panels (`Panel::{top,bottom,left,right}`, `CentralPanel`)
        // now render *inside* a `Ui` — the `Panel::show(&Context)` that attached
        // straight to the screen in 0.34 was removed. Every host drives us from a
        // `run_ui`/`logic` scope that owns the real root `Ui` but only hands us its
        // `Context` (the desktop host deliberately runs from `logic()` so it keeps
        // draining Go's stream while the window is startup-hidden — see app.rs).
        // So we build our own background-layer `Ui` spanning the viewport, with an
        // id distinct from egui's own `__top_ui` to avoid a clash, and thread it as
        // the root — exactly what `Panel::show(ctx)` did internally. Widgets never
        // dispatch at the root (Go always opens a container first, and
        // `apply_widget` late-culls when `u` is `None`), so a `Some` root only
        // supplies root panels the `Ui` they now require.
        let mut root_ui = egui::Ui::new(
            ctx.clone(),
            egui::Id::new((ctx.viewport_id(), "__imzero2_root")),
            egui::UiBuilder::new()
                .layer_id(egui::LayerId::background())
                .max_rect(ctx.viewport_rect()),
        );
        let mut root = Some(&mut root_ui);
        let result = self.interpret_outer(ctx, &mut root);
        self.announcer.show(ctx);
        // A list left open by a body that failed must not catch next pass's rows.
        self.a11y_lists.clear();
        // The export plugin runs at the end of this pass. Bring the ring
        // textures' mirror up to date only when it will read it: the copy
        // is the whole texture, too much to repeat on every push.
        if self.export_state.lock().is_ok_and(|s| s.pending.is_some()) {
            self.scrolling_texture.sync_export_mirror();
        }
        // Capture even on error so the overlay keeps reporting the time spent
        // before the failure rather than freezing on a stale value. The span is
        // net of the time spent blocked on Go's stream (see `read_blocked_ns`),
        // so what lands here is Rust's own dispatch cost and not a second copy
        // of the Go side's widget-build time. saturating_sub because the two
        // clocks are sampled independently and a pass that did nothing but wait
        // can measure a hair of blocked time past its own span.
        let micros = t0
            .elapsed()
            .saturating_sub(std::time::Duration::from_nanos(self.read_blocked_ns))
            .as_micros();
        self.last_interpret_us = if micros > u32::MAX as u128 {
            u32::MAX
        } else {
            micros as u32
        };
        self.last_pass_nr = ctx.cumulative_pass_nr();
        if self.paint_skipped > 0 && self.last_paint_skipped == 0 {
            tracing::warn!(
                vertices = self.paint_vertices,
                budget = self.paint_vertex_budget,
                skipped = self.paint_skipped,
                "paint geometry past the vertex budget: commands skipped this frame"
            );
        }
        self.last_paint_vertices = self.paint_vertices;
        self.last_paint_skipped = self.paint_skipped;
        result
    }
    /// Check for Screenshot events and write images to disk as PNG.
    /// The event arrives one frame after `ViewportCommand::Screenshot` was sent.
    /// `UserData` carries either a bare `String` path (from `requestScreenshot`
    /// — full viewport capture) or a `ScreenshotRequest { path, rect }` (from
    /// `requestScreenshotRect` — cropped to `rect` before PNG encode).
    fn handle_screenshot_event(ctx: &egui::Context) {
        ctx.input(|i| {
            for e in &i.events {
                if let egui::Event::Screenshot {
                    image, user_data, ..
                } = e
                {
                    let Some(data) = user_data.data.as_ref() else {
                        continue;
                    };
                    if let Some(req) = data.downcast_ref::<ScreenshotRequest>() {
                        Self::write_screenshot_png(image, &req.path, req.rect, i.pixels_per_point);
                    } else if let Some(path) = data.downcast_ref::<String>() {
                        Self::write_screenshot_png(image, path, None, i.pixels_per_point);
                    }
                }
            }
        });
    }
    /// Encode an (optionally cropped) `ColorImage` to PNG. Rect is in logical
    /// points; converted to physical pixels via `pixels_per_point`. A clamp
    /// guards against off-viewport rects.
    fn write_screenshot_png(
        image: &egui::ColorImage,
        path: &str,
        rect: Option<egui::Rect>,
        pixels_per_point: f32,
    ) {
        let full_w = image.size[0] as u32;
        let full_h = image.size[1] as u32;
        let (rgba, width, height) = if let Some(r) = rect {
            let x = (r.min.x * pixels_per_point).round().max(0.0) as u32;
            let y = (r.min.y * pixels_per_point).round().max(0.0) as u32;
            let w = (r.width() * pixels_per_point).round().max(1.0) as u32;
            let h = (r.height() * pixels_per_point).round().max(1.0) as u32;
            let x_end = (x + w).min(full_w);
            let y_end = (y + h).min(full_h);
            let cw = x_end.saturating_sub(x);
            let ch = y_end.saturating_sub(y);
            let mut buf = Vec::with_capacity((cw * ch * 4) as usize);
            for row in y..y_end {
                let row_start = (row * full_w + x) as usize;
                let row_end = (row * full_w + x_end) as usize;
                for px in &image.pixels[row_start..row_end] {
                    buf.extend_from_slice(&px.to_array());
                }
            }
            (buf, cw, ch)
        } else {
            let buf: Vec<u8> = image.pixels.iter().flat_map(|c| c.to_array()).collect();
            (buf, full_w, full_h)
        };
        match Self::write_png(path, &rgba, width, height) {
            Ok(()) => {
                tracing::info!(%path, width, height, "screenshot saved");
            }
            Err(e) => {
                tracing::error!(%path, error = %e, "failed to save screenshot");
            }
        }
    }
    /// Encode RGBA pixels as PNG and write to the given file path.
    fn write_png(path: &str, rgba: &[u8], width: u32, height: u32) -> std::io::Result<()> {
        let file = std::fs::File::create(path)?;
        let w = std::io::BufWriter::new(file);
        let mut encoder = png::Encoder::new(w, width, height);
        encoder.set_color(png::ColorType::Rgba);
        encoder.set_depth(png::BitDepth::Eight);
        let mut writer = encoder.write_header().map_err(std::io::Error::other)?;
        writer.write_image_data(rgba).map_err(std::io::Error::other)?;
        Ok(())
    }
    pub fn begin_consume_message<T: std::fmt::Debug>(
        &mut self,
        from_repr: fn(discriminator: u32) -> Option<T>,
    ) -> InterpretResult<Option<T>> {
        // The message-length word is where a pass parks when Go has not yet
        // emitted the next opcode, so this is the read to charge to waiting.
        // Go flushes each message whole (`SendSingleUseMsg` → `FlushMessages`),
        // so once the length word arrives the rest of the message is already in
        // the pipe buffer and the field reads that follow do not block — one
        // clock pair per message captures essentially all of the wait, instead
        // of one per field. A message large enough for Go's bufio writer to
        // split is the exception: the tail of that write is charged to Rust,
        // which is bulk transfer rather than idling, so it is left in.
        // Replay reads come from an in-memory cursor and can never block, so
        // they skip the timer entirely.
        let header = if self.io.is_replaying() {
            self.io.read_plain_u32()
        } else {
            let t_wait = crate::imzero2::clock::Instant::now();
            let r = self.io.read_plain_u32();
            self.read_blocked_ns =
                self.read_blocked_ns.saturating_add(t_wait.elapsed().as_nanos() as u64);
            r
        };
        match header {
            Ok(msg_len) => {
                let msg_len_offset = self.io.read_bytes_count - 4;
                tracing::trace!(msg_len = msg_len, "read msg");
                let offset = self.io.read_bytes_count; // position of this line matters
                let raw = self.io.read_plain_u32()?;
                let Some(func_proc_id) = from_repr(raw) else {
                    // Wire desync: the 4 bytes we just decoded don't map to any
                    // known opcode. Log the last frame that DID parse cleanly —
                    // the suspect Go-side encoder is the opcode IMMEDIATELY
                    // AFTER that one (it wrote more or fewer bytes than the
                    // Rust apply consumed, so the cursor landed in the middle
                    // of a payload or past the end of a frame, and the next
                    // msg_len read picked up garbage). The 16-deep trail
                    // below shows the approach. The desync_already_logged
                    // flag suppresses the cascade from `let _ =
                    // self.interpret_outer(...)` closures (e.g. line 2362)
                    // that silently drop inner errors and re-enter the
                    // broken stream — exactly one rich log per failure.
                    if !self.desync_already_logged {
                        let last_good = FuncProcId::from_repr(
                            self.last_good_func_proc_id_raw.unwrap_or(u32::MAX),
                        );
                        let trail = self.render_frame_trail();
                        let stack = self.render_message_stack();
                        tracing::error!(
                            raw_opcode = raw,
                            raw_opcode_hex = format!("0x{:08x}", raw),
                            msg_len = msg_len,
                            msg_len_byte_offset = msg_len_offset,
                            opcode_byte_offset = offset,
                            live_cursor = self.io.read_bytes_count,
                            in_flight_depth = self.message_offsets.len(),
                            last_good_func_proc_id_raw = ?self.last_good_func_proc_id_raw,
                            last_good_msg_len = ?self.last_good_msg_len,
                            last_good_byte_offset = ?self.last_good_byte_offset,
                            last_good_name = ?last_good,
                            frame_trail_count = self.frame_trail_count,
                            "FFFI wire desync: opcode 0x{:08x} ({}) does not decode to a known FuncProcId. \
                             The Go-side encoder of the opcode AFTER {:?} (the trail's last entry) is the suspect.\n  Recent clean frames (oldest → newest):{}\n  In-flight frames (begun but not ended — non-empty = an earlier apply errored mid-frame and is the real cause):{}",
                            raw, raw, last_good, trail, stack,
                        );
                        self.desync_already_logged = true;
                    }
                    return Err(InterpretError::Fffi(FffiError::FromRepr(raw)));
                };
                let func_proc_id_raw = raw;

                self.message_lengths.push(msg_len);
                self.message_offsets.push(offset);
                self.message_func_proc_ids_raw.push(func_proc_id_raw);
                let depth = self.message_offsets.len();
                tracing::trace!(
                    msg_len = msg_len,
                    depth = depth,
                    func_proc_id_raw = func_proc_id_raw,
                    "handling msg func_proc_id {:?}({})",
                    func_proc_id,
                    func_proc_id_raw
                );
                Ok(Some(func_proc_id))
            }
            Err(FffiError::Io(ref e))
                if self.io.is_replaying() && e.kind() == std::io::ErrorKind::UnexpectedEof =>
            {
                // Clean exit: deferred block buffer exhausted
                Ok(None)
            }
            Err(FffiError::Io(ref e)) if e.kind() == std::io::ErrorKind::UnexpectedEof => {
                // Peer closed the pipe — graceful shutdown signal, not a panic.
                Err(InterpretError::PeerClosed)
            }
            // A reader that holds whole messages and has none left (the
            // browser host's inbox) says so at a message boundary; that is
            // the end of what can be interpreted now, not of the peer.
            Err(FffiError::Io(ref e)) if e.kind() == std::io::ErrorKind::WouldBlock => Ok(None),
            Err(e) => Err(InterpretError::Fffi(e)),
        }
    }
    pub fn end_consume_message(&mut self) -> InterpretResult<()> {
        let after = self.io.read_bytes_count;
        let func_proc_id_raw = self
            .message_func_proc_ids_raw
            .pop()
            .ok_or(InterpretError::FrameStackUnderflow("func_proc_id_raw"))?;
        let frame_len =
            self.message_lengths.pop().ok_or(InterpretError::FrameStackUnderflow("frame_len"))?
                as usize;
        let frame_offset = self
            .message_offsets
            .pop()
            .ok_or(InterpretError::FrameStackUnderflow("frame_offset"))?;
        let consumed = after.checked_sub(frame_offset).ok_or(
            InterpretError::FrameStackUnderflow("frame_offset past cursor"),
        )?;
        if consumed != frame_len {
            let func_proc_id = FuncProcId::from_repr(func_proc_id_raw);
            if consumed < frame_len {
                let delta = frame_len - consumed;
                if !self.desync_already_logged {
                    let trail = self.render_frame_trail();
                    let stack = self.render_message_stack();
                    tracing::warn!(
                        func_proc_id_raw = func_proc_id_raw,
                        consumed = consumed,
                        frame_len = frame_len,
                        frame_offset = frame_offset,
                        delta_skipped = delta,
                        live_cursor = self.io.read_bytes_count,
                        in_flight_depth = self.message_offsets.len(),
                        last_good_func_proc_id_raw = ?self.last_good_func_proc_id_raw,
                        last_good_msg_len = ?self.last_good_msg_len,
                        frame_trail_count = self.frame_trail_count,
                        "FFFI underread: {:?} consumed {} of {} declared bytes — skipping {} unread bytes. \
                         Go-side encoder for {:?} writes more bytes than the Rust apply reads.\n  Recent clean frames (oldest → newest):{}\n  In-flight frames (begun but not ended):{}",
                        func_proc_id, consumed, frame_len, delta, func_proc_id, trail, stack,
                    );
                    self.desync_already_logged = true;
                }
                self.io.skip(delta)?;
            } else {
                let overshoot = consumed - frame_len;
                if !self.desync_already_logged {
                    let trail = self.render_frame_trail();
                    let stack = self.render_message_stack();
                    tracing::error!(
                        func_proc_id_raw = func_proc_id_raw,
                        consumed = consumed,
                        frame_len = frame_len,
                        frame_offset = frame_offset,
                        overshoot = overshoot,
                        live_cursor = self.io.read_bytes_count,
                        in_flight_depth = self.message_offsets.len(),
                        last_good_func_proc_id_raw = ?self.last_good_func_proc_id_raw,
                        last_good_msg_len = ?self.last_good_msg_len,
                        frame_trail_count = self.frame_trail_count,
                        "FFFI overshoot: {:?} consumed {} bytes past its {}-byte frame. \
                         Either the Go-side encoder writes fewer bytes than the Rust apply reads, \
                         or this is downstream junk after a desync that started at last_good={:?}.\n  Recent clean frames (oldest → newest):{}\n  In-flight frames (begun but not ended — non-empty = an earlier apply errored mid-frame; THAT opcode is the real cause):{}",
                        func_proc_id, overshoot, frame_len, FuncProcId::from_repr(
                            self.last_good_func_proc_id_raw.unwrap_or(u32::MAX),
                        ),
                        trail, stack,
                    );
                    self.desync_already_logged = true;
                }
                return Err(InterpretError::FrameOvershoot {
                    func_proc_id_raw,
                    consumed,
                    overshoot,
                });
            }
        } else {
            // Clean match: this frame parsed exactly. Record it as the
            // last known-good landmark for diagnostics on the next
            // desync (see begin_consume_message) AND push to the ring
            // buffer so we can dump the recent trail on the next error.
            self.last_good_func_proc_id_raw = Some(func_proc_id_raw);
            self.last_good_msg_len = Some(frame_len as u32);
            self.last_good_byte_offset = Some(frame_offset);
            self.frame_trail[self.frame_trail_head] =
                (func_proc_id_raw, frame_len as u32, frame_offset);
            self.frame_trail_head = (self.frame_trail_head + 1) % self.frame_trail.len();
            self.frame_trail_count += 1;
            // A clean frame after a previous desync re-arms the
            // cascade-suppression flag so the next genuine desync
            // dumps a fresh trail.
            self.desync_already_logged = false;
        }
        Ok(())
    }
    /// Format the `frame_trail` ring buffer in chronological order
    /// (oldest first). Called from desync sites to give the operator
    /// a 16-deep view of what was parsed cleanly just before the
    /// failure — the Go-side encoder of the opcode IMMEDIATELY AFTER
    /// the last entry is the suspect.
    fn render_frame_trail(&self) -> String {
        let n = self.frame_trail.len();
        let total = self.frame_trail_count as usize;
        let count = total.min(n);
        if count == 0 {
            return "(empty — desync occurred before any frame parsed cleanly)".to_owned();
        }
        let start = if total < n { 0 } else { self.frame_trail_head };
        let mut out = String::with_capacity(count * 64);
        for i in 0..count {
            let idx = (start + i) % n;
            let (raw, msg_len, offset) = self.frame_trail[idx];
            let name = FuncProcId::from_repr(raw);
            out.push_str(&format!(
                "\n    [{:>2}] offset={:<7} msg_len={:<6} opcode={:<3} {:?}",
                total - count + i,
                offset,
                msg_len,
                raw,
                name,
            ));
        }
        out
    }
    /// Format the `begin/end_consume_message` stack — frames that have
    /// been BEGUN but not yet ENDED. Healthy steady state is 1 entry
    /// (the currently-dispatching opcode) or 0 (between top-level
    /// frames). Anything deeper means an apply errored before
    /// `if d == 0 { self.end_consume_message()? }` ran, leaving a
    /// stale entry — that earlier opcode is the actual cause of the
    /// gap between `last_good` and the reported desync site.
    fn render_message_stack(&self) -> String {
        let depth = self.message_offsets.len();
        if depth == 0 {
            return "(empty)".to_owned();
        }
        let mut out = String::with_capacity(depth * 64);
        for i in 0..depth {
            let raw = self.message_func_proc_ids_raw[i];
            let msg_len = self.message_lengths[i];
            let offset = self.message_offsets[i];
            let name = FuncProcId::from_repr(raw);
            out.push_str(&format!(
                "\n    [{i}] offset={offset:<7} msg_len={msg_len:<6} opcode={raw:<3} {name:?}",
            ));
        }
        out
    }
    pub fn interpret_outer(
        &mut self,
        c: &egui::Context,
        u: &mut Option<&mut egui::Ui>,
    ) -> InterpretResult<()> {
        loop {
            let Some(func_proc_id) = self.begin_consume_message(FuncProcId::from_repr)? else {
                return Ok(());
            };
            if self.op_tree.is_none() {
                if self.interpret_inner(c, u, &func_proc_id, 0)? {
                    return Ok(());
                }
                continue;
            }
            // A `tree` capture (ADR-0301): bracket the message so the
            // widgets egui registers while it runs are attributed to it.
            let blocks = self.io.deferred_blocks_read;
            let at = self.io.replay_position();
            if let Some(t) = self.op_tree.as_mut() {
                t.begin(c, format!("{func_proc_id:?}"), blocks, at);
            }
            let r = self.interpret_inner(c, u, &func_proc_id, 0);
            let blocks = self.io.deferred_blocks_read;
            if let Some(t) = self.op_tree.as_mut() {
                t.end(c, matches!(r, Ok(true)), blocks);
            }
            if r? {
                return Ok(());
            }
        }
    }
    /// Wrapper around `interpret_outer` for the ~30 block-iterator call
    /// sites whose return value cannot propagate (`let _ = self
    /// .interpret_outer(...)` — egui APIs like `ui.horizontal(|ui| {…})`,
    /// `Window::show(c, |ui| {…})`, `parent_ui.allocate_ui_at_rect(…,
    /// |ui| {…})` etc. take closures with no `Result` return). Without
    /// this wrapper any inner protocol error is dropped silently and
    /// the next outer iteration reads a misaligned cursor — exactly the
    /// failure mode the boxer.facts desync exposed. Codegen
    /// (`egui2_definition_d_blocks.go`) emits this wrapper at every
    /// such site so the inner error always surfaces.
    ///
    /// Cascade-suppression is shared with `begin/end_consume_message`:
    /// if the inner failure already logged a rich diagnostic (`FromRepr`
    /// / overshoot / underread), we don't duplicate it. `PeerClosed` is
    /// an expected shutdown signal and never logs.
    pub fn interpret_outer_logged(
        &mut self,
        c: &egui::Context,
        u: &mut Option<&mut egui::Ui>,
    ) -> InterpretResult<()> {
        let r = self.interpret_outer(c, u);
        if let Err(ref e) = r {
            match e {
                InterpretError::PeerClosed => {}
                _ => {
                    if !self.desync_already_logged {
                        tracing::error!(
                            error = %e,
                            in_flight_depth = self.message_offsets.len(),
                            live_cursor = self.io.read_bytes_count,
                            "interpret_outer error in a silent-drop closure (let _ =) — \
                             the caller cannot propagate; logging here so the cause is visible. \
                             For protocol-level context see the preceding FFFI desync log."
                        );
                        self.desync_already_logged = true;
                    }
                }
            }
        }
        r
    }
    /// Replay a captured deferred opcode block in the given Ui context.
    ///
    /// Sets the io overlay reader to a Cursor over the block bytes,
    /// runs `interpret_outer` (which reads opcodes from the Cursor and
    /// renders widgets into the provided Ui), then clears the overlay.
    ///
    /// Widget responses (r7, r9, r10) accumulate in the normal registers
    /// and are returned to Go via the standard Fetch* mechanism.
    pub fn replay_deferred_block(
        &mut self,
        ctx: &egui::Context,
        ui: &mut egui::Ui,
        block: &[u8],
    ) -> InterpretResult<()> {
        if block.is_empty() {
            return Ok(());
        }
        let depth = self.message_offsets.len();
        // A window tree (ADR-0301) gives each replay of a block a row.
        let blocks = self.io.deferred_blocks_read;
        if let Some(t) = self.op_tree.as_mut() {
            t.begin_block(ctx, blocks);
        }
        self.io.begin_replay(block);
        // Capture so end_replay() runs even on Err — the replay overlay state
        // must be cleaned up regardless of whether dispatch propagated an error.
        let r = self.interpret_outer(ctx, &mut Some(ui));
        self.io.end_replay();
        let blocks = self.io.deferred_blocks_read;
        if let Some(t) = self.op_tree.as_mut() {
            t.end(ctx, false, blocks);
        }
        if r.is_err() {
            // A message that errored mid-block leaves its begin_consume_message
            // entry on the frame stacks. The block is length-bounded and the
            // pipe cursor was restored by end_replay, so drop those entries;
            // otherwise the enclosing message's end_consume_message would pop
            // a replay-relative offset and fail a pipe that is in sync.
            self.message_offsets.truncate(depth);
            self.message_lengths.truncate(depth);
            self.message_func_proc_ids_raw.truncate(depth);
        }
        r
    }
    /// Logged variant of `replay_deferred_block` — same wrapping rationale
    /// as `interpret_outer_logged`, for the on-hover-tip / collapsible
    /// callback sites that emit `let _ = self.replay_deferred_block(...)`.
    pub fn replay_deferred_block_logged(
        &mut self,
        ctx: &egui::Context,
        ui: &mut egui::Ui,
        block: &[u8],
    ) -> InterpretResult<()> {
        let r = self.replay_deferred_block(ctx, ui, block);
        if let Err(ref e) = r {
            match e {
                InterpretError::PeerClosed => {}
                _ => {
                    if !self.desync_already_logged {
                        tracing::error!(
                            error = %e,
                            block_len = block.len(),
                            "replay_deferred_block error in a silent-drop closure (let _ =) — \
                             the captured opcode block did not parse cleanly."
                        );
                        self.desync_already_logged = true;
                    }
                }
            }
        }
        r
    }

    // TODO use https://docs.rs/recursive/latest/recursive/?
    pub fn interpret_inner(
        &mut self,
        c: &egui::Context,
        u: &mut Option<&mut egui::Ui>,
        f: &FuncProcId,
        d: u32,
    ) -> InterpretResult<bool> {
        #[cfg(feature = "puffin")]
        puffin::profile_function!();
        let mut r = false;
        //IMZERO2_INCLUDE_FFFI_DISPATCH_OUT
        /*--------------------- //IMZERO2_INCLUDE_FFFI_DISPATCH_OUT -----------------------*/
        // Code generated by TheStack (github.com/stergiotis/boxer/public/app); DO NOT EDIT.

        #[allow(
            unused_variables,
            unused_assignments,
            unused_mut,
            clippy::allow_attributes,
            clippy::assign_op_pattern,
            clippy::collapsible_if,
            clippy::elidable_lifetime_names,
            clippy::explicit_into_iter_loop,
            clippy::explicit_iter_loop,
            clippy::indexing_slicing,
            clippy::let_underscore_must_use,
            clippy::let_underscore_untyped,
            clippy::let_unit_value,
            clippy::missing_assert_message,
            clippy::mut_mut,
            clippy::needless_return,
            clippy::redundant_type_annotations,
            clippy::semicolon_if_nothing_returned,
            clippy::unnecessary_unwrap,
            clippy::unused_unit,
            clippy::unwrap_used,
            clippy::useless_conversion,
            clippy::useless_let_if_seq
        )]
        match f {
            FuncProcId::AccessibleList => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AccessibleList");
                // arguments
                let mut name = self.io.read_plain_s()?;
                let mut len = self.io.read_plain_u32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1272 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    ui.scope(|ui| {
                        let frame = crate::imzero2::a11y::begin_list(ui, name.as_str(), len);
                        self.a11y_lists.push(frame);
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        if let Some(frame) = self.a11y_lists.pop() {
                            crate::imzero2::a11y::end_list(ui.ctx(), frame, ui.min_rect());
                        }
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::AccessibleListItem => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AccessibleListItem");
                // arguments
                let mut key = self.io.read_plain_u64()?;
                let mut index = self.io.read_plain_u32()?;
                let mut selected = self.io.read_plain_u8()?;
                let mut current = self.io.read_plain_b()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1304 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let builder =
                        crate::imzero2::a11y::row_builder(ui, key, self.a11y_lists.last());
                    let r = ui.scope_builder(builder, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        ui.unique_id()
                    });
                    crate::imzero2::a11y::mark_row(
                        ui.ctx(),
                        self.a11y_lists.last_mut(),
                        r.inner,
                        r.response.rect,
                        index,
                        selected,
                        current,
                    );
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::AccessibleRegion => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AccessibleRegion");
                // arguments
                let mut name = self.io.read_plain_s()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1235 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let scope_resp = imzero2_egui::style::row::scope(ui, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    })
                    .response;
                    scope_resp.widget_info(|| {
                        egui::WidgetInfo::labeled(egui::WidgetType::Other, true, name.as_str())
                    });
                    let visible = scope_resp.rect.intersect(ui.clip_rect());
                    ui.ctx().accesskit_node_builder(scope_resp.id, |b| {
                        b.set_bounds(egui::accesskit::Rect {
                            x0: visible.min.x.into(),
                            y0: visible.min.y.into(),
                            x1: visible.max.x.into(),
                            y1: visible.max.y.into(),
                        });
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::AddSpace => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AddSpace");
                // arguments
                let mut amount = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:18 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().add_space(amount);
                }
            }
            FuncProcId::AllocateUiAtRect => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AllocateUiAtRect");
                // arguments
                let mut min_x = self.io.read_plain_f32()?;
                let mut min_y = self.io.read_plain_f32()?;
                let mut max_x = self.io.read_plain_f32()?;
                let mut max_y = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:974 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let parent_ui = u.as_mut().unwrap();
                    let origin = parent_ui.min_rect().min;
                    parent_ui.scope_builder(
                        egui::UiBuilder::new().max_rect(egui::Rect::from_min_max(
                            egui::pos2(origin.x + min_x, origin.y + min_y),
                            egui::pos2(origin.x + max_x, origin.y + max_y),
                        )),
                        |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        },
                    );
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::AnimateBoolResponsive => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AnimateBoolResponsive");
                // arguments
                let mut anim_id = self.io.read_plain_u64()?;
                let mut target = self.io.read_plain_b()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:338 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                let aid = egui::Id::new(anim_id);
                let val = if self.animation_freeze {
                    if target { 1.0f32 } else { 0.0f32 }
                } else {
                    c.animate_bool_responsive(aid, target)
                };
                self.r9_f64_push(anim_id, val as f64);
            }
            FuncProcId::AnimateBoolWithTime => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AnimateBoolWithTime");
                // arguments
                let mut anim_id = self.io.read_plain_u64()?;
                let mut target = self.io.read_plain_b()?;
                let mut dur_secs = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:323 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                let aid = egui::Id::new(anim_id);
                let val = if self.animation_freeze {
                    if target { 1.0f32 } else { 0.0f32 }
                } else {
                    c.animate_bool_with_time(aid, target, dur_secs)
                };
                self.r9_f64_push(anim_id, val as f64);
            }
            FuncProcId::AnimateValueWithTime => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::AnimateValueWithTime");
                // arguments
                let mut anim_id = self.io.read_plain_u64()?;
                let mut target = self.io.read_plain_f32()?;
                let mut dur_secs = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:354 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                let aid = egui::Id::new(anim_id);
                let val = if self.animation_freeze {
                    target
                } else {
                    c.animate_value_with_time(aid, target, dur_secs)
                };
                self.r9_f64_push(anim_id, val as f64);
            }
            FuncProcId::Announce => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Announce");
                // arguments
                let mut text = self.io.read_plain_s()?;
                let mut assertive = self.io.read_plain_b()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    self.announcer.say(text.as_str(), assertive);
                }
            }
            FuncProcId::Atoms => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Atoms");
                // arguments
                // construct
                // methods
                loop {
                    let (m, _) = self.read_from_repr(AtomsBuilderMethodId::from_repr)?;
                    match m {
                        AtomsBuilderMethodId::Build => {
                            break;
                        }
                        AtomsBuilderMethodId::Text => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Text");
                            let mut val = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_evaluated.go:85 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEvaluated(...)
                            self.r0_atoms.push_right(val);
                        }
                        AtomsBuilderMethodId::RichText => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::RichText");
                            let mut val = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_evaluated.go:18 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEvaluated.func1(...)

                            {
                                let mut rt = egui::RichText::new(val);
                                loop {
                                    let (m2, _) =
                                        self.read_from_repr(AtomsBuilderMethodId::from_repr)?;
                                    match m2 {
                                        AtomsBuilderMethodId::EndRichText => {
                                            self.r0_atoms.push_right(rt);
                                            break;
                                        }
                                        AtomsBuilderMethodId::Size => {
                                            let sz = self.io.read_plain_f32()?;
                                            rt = rt.size(sz);
                                        }
                                        AtomsBuilderMethodId::ExtraLetterSpacing => {
                                            let sp = self.io.read_plain_f32()?;
                                            rt = rt.extra_letter_spacing(sp);
                                        }
                                        AtomsBuilderMethodId::LineHeight => {
                                            let lh = self.io.read_plain_f32()?;
                                            rt = rt.line_height(Some(lh));
                                        }
                                        AtomsBuilderMethodId::LineHeightDefault => {
                                            rt = rt.line_height(None);
                                        }
                                        AtomsBuilderMethodId::Heading => {
                                            rt = rt.heading();
                                        }
                                        AtomsBuilderMethodId::Monospace => {
                                            rt = rt.monospace();
                                        }
                                        AtomsBuilderMethodId::Code => {
                                            rt = rt.code();
                                        }
                                        AtomsBuilderMethodId::Strong => {
                                            rt = rt.strong();
                                        }
                                        AtomsBuilderMethodId::Bold => {
                                            rt = rt.family(imzero2_egui::style::tokens::typography::bold_family());
                                        }
                                        AtomsBuilderMethodId::Weak => {
                                            rt = rt.weak();
                                        }
                                        AtomsBuilderMethodId::Underline => {
                                            rt = rt.underline();
                                        }
                                        AtomsBuilderMethodId::Strikethrough => {
                                            rt = rt.strikethrough();
                                        }
                                        AtomsBuilderMethodId::Italics => {
                                            rt = rt.italics();
                                        }
                                        AtomsBuilderMethodId::Small => {
                                            rt = rt.small();
                                        }
                                        AtomsBuilderMethodId::SmallRaised => {
                                            rt = rt.small_raised();
                                        }
                                        AtomsBuilderMethodId::Raised => {
                                            rt = rt.raised();
                                        }
                                        AtomsBuilderMethodId::TextStyleName => {
                                            let name = self.io.read_plain_s()?;
                                            rt = rt.text_style(egui::TextStyle::Name(name.into()));
                                        }
                                        AtomsBuilderMethodId::Text => {
                                            self.r0_atoms.push_right(rt);
                                            let v = self.io.read_plain_s()?;
                                            self.r0_atoms.push_right(v);
                                            break;
                                        }
                                        _ => {
                                            self.r0_atoms.push_right(rt);
                                            tracing::warn!(
                                                "unexpected method {:?} inside richText sub-loop — closing segment",
                                                m2
                                            );
                                            break;
                                        }
                                    }
                                }
                            }
                        }
                        AtomsBuilderMethodId::RichTextColored => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::RichTextColored");
                            let mut val = self.io.read_plain_s()?;

                            let cl = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };

                            let bk = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_evaluated.go:18 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEvaluated.func1(...)

                            {
                                let mut rt =
                                    egui::RichText::new(val).color(cl).background_color(bk);
                                loop {
                                    let (m2, _) =
                                        self.read_from_repr(AtomsBuilderMethodId::from_repr)?;
                                    match m2 {
                                        AtomsBuilderMethodId::EndRichText => {
                                            self.r0_atoms.push_right(rt);
                                            break;
                                        }
                                        AtomsBuilderMethodId::Size => {
                                            let sz = self.io.read_plain_f32()?;
                                            rt = rt.size(sz);
                                        }
                                        AtomsBuilderMethodId::ExtraLetterSpacing => {
                                            let sp = self.io.read_plain_f32()?;
                                            rt = rt.extra_letter_spacing(sp);
                                        }
                                        AtomsBuilderMethodId::LineHeight => {
                                            let lh = self.io.read_plain_f32()?;
                                            rt = rt.line_height(Some(lh));
                                        }
                                        AtomsBuilderMethodId::LineHeightDefault => {
                                            rt = rt.line_height(None);
                                        }
                                        AtomsBuilderMethodId::Heading => {
                                            rt = rt.heading();
                                        }
                                        AtomsBuilderMethodId::Monospace => {
                                            rt = rt.monospace();
                                        }
                                        AtomsBuilderMethodId::Code => {
                                            rt = rt.code();
                                        }
                                        AtomsBuilderMethodId::Strong => {
                                            rt = rt.strong();
                                        }
                                        AtomsBuilderMethodId::Bold => {
                                            rt = rt.family(imzero2_egui::style::tokens::typography::bold_family());
                                        }
                                        AtomsBuilderMethodId::Weak => {
                                            rt = rt.weak();
                                        }
                                        AtomsBuilderMethodId::Underline => {
                                            rt = rt.underline();
                                        }
                                        AtomsBuilderMethodId::Strikethrough => {
                                            rt = rt.strikethrough();
                                        }
                                        AtomsBuilderMethodId::Italics => {
                                            rt = rt.italics();
                                        }
                                        AtomsBuilderMethodId::Small => {
                                            rt = rt.small();
                                        }
                                        AtomsBuilderMethodId::SmallRaised => {
                                            rt = rt.small_raised();
                                        }
                                        AtomsBuilderMethodId::Raised => {
                                            rt = rt.raised();
                                        }
                                        AtomsBuilderMethodId::TextStyleName => {
                                            let name = self.io.read_plain_s()?;
                                            rt = rt.text_style(egui::TextStyle::Name(name.into()));
                                        }
                                        AtomsBuilderMethodId::Text => {
                                            self.r0_atoms.push_right(rt);
                                            let v = self.io.read_plain_s()?;
                                            self.r0_atoms.push_right(v);
                                            break;
                                        }
                                        _ => {
                                            self.r0_atoms.push_right(rt);
                                            tracing::warn!(
                                                "unexpected method {:?} inside richTextColored sub-loop — closing segment",
                                                m2
                                            );
                                            break;
                                        }
                                    }
                                }
                            }
                        }
                        AtomsBuilderMethodId::EndRichText => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::EndRichText");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Size => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Size");
                            let mut sz = self.io.read_plain_f32()?;
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::ExtraLetterSpacing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match AtomsBuilderMethodId::ExtraLetterSpacing"
                            );
                            let mut sp = self.io.read_plain_f32()?;
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::LineHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::LineHeight");
                            let mut lh = self.io.read_plain_f32()?;
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::LineHeightDefault => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::LineHeightDefault");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Heading => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Heading");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Monospace => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Monospace");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Code => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Code");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Strong => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Strong");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Bold => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Bold");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Weak => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Weak");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Underline => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Underline");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Strikethrough => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Strikethrough");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Italics => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Italics");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Small => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Small");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::SmallRaised => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::SmallRaised");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::Raised => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::Raised");
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::TextStyleName => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::TextStyleName");
                            let mut name = self.io.read_plain_s()?;
                            tracing::warn!(
                                "rich text style method called outside richText/endRichText scope, ignoring"
                            );
                        }
                        AtomsBuilderMethodId::ShrinkLast => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match AtomsBuilderMethodId::ShrinkLast");
                            // generating location: egui2_definition_d_evaluated.go:128 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEvaluated(...)
                            let last = self.r0_atoms.len();
                            for (k, atom) in self.r0_atoms.iter_mut().enumerate() {
                                atom.shrink = k + 1 == last;
                            }
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
            }
            FuncProcId::Button => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Button");
                // arguments
                let i = self.read_id()?;

                let atoms = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r0_atoms)
                };
                // construct

                let mut w = egui::Button::new(atoms);
                let mut ids_kind: u8 = 0;
                let mut hover_text: Option<String> = None;
                let mut accessible_name: Option<String> = None;
                let mut frame_when_inactive = true;
                let mut reserve = false;
                let mut small = false;
                let mut ids_selected: Option<bool> = None;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ButtonBuilderMethodId::from_repr)?;
                    match m {
                        ButtonBuilderMethodId::Build => {
                            break;
                        }
                        ButtonBuilderMethodId::Frame => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Frame");
                            let mut val = self.io.read_plain_b()?;
                            w = w.frame(val);
                        }
                        ButtonBuilderMethodId::Small => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Small");
                            small = true;
                        }
                        ButtonBuilderMethodId::Wrap => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Wrap");
                            w = w.wrap();
                        }
                        ButtonBuilderMethodId::Truncate => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Truncate");
                            w = w.truncate();
                        }
                        ButtonBuilderMethodId::Extend => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Extend");
                            // generating location: egui2_definition_d_widgets.go:478 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.wrap_mode(egui::TextWrapMode::Extend);
                        }
                        ButtonBuilderMethodId::Selected => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Selected");
                            let mut selected = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:485 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.selected(selected);
                            ids_selected = Some(selected);
                        }
                        ButtonBuilderMethodId::FrameWhenInactive => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ButtonBuilderMethodId::FrameWhenInactive"
                            );
                            let mut val = self.io.read_plain_b()?;
                            frame_when_inactive = val;
                        }
                        ButtonBuilderMethodId::ReserveFrame => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::ReserveFrame");
                            reserve = true;
                        }
                        ButtonBuilderMethodId::Fill => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Fill");

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_widgets.go:499 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fill(col);
                        }
                        ButtonBuilderMethodId::RightText => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::RightText");
                            let mut text = self.io.read_plain_s()?;
                            w = w.right_text(text);
                        }
                        ButtonBuilderMethodId::ShortcutText => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::ShortcutText");
                            let mut text = self.io.read_plain_s()?;
                            w = w.shortcut_text(text);
                        }
                        ButtonBuilderMethodId::Kind => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::Kind");
                            let mut ki = self.io.read_plain_u8()?;
                            ids_kind = ki;
                        }
                        ButtonBuilderMethodId::HoverText => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::HoverText");
                            let mut text = self.io.read_plain_s()?;
                            hover_text = Some(text);
                        }
                        ButtonBuilderMethodId::AccessibleName => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ButtonBuilderMethodId::AccessibleName");
                            let mut name = self.io.read_plain_s()?;
                            accessible_name = Some(name);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:523 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                if let Some(r) = self.apply_widget(
                    imzero2_egui::style::button::IdsButton {
                        button: w,
                        kind: ids_kind,
                        frame_when_inactive,
                        reserve,
                        small,
                        choice: ids_selected,
                    },
                    u,
                    f,
                    Some(i),
                ) {
                    if let Some(name) = accessible_name {
                        r.ctx.accesskit_node_builder(r.id, |b| b.set_label(name));
                    }
                    if let Some(t) = hover_text {
                        let _ = r.on_hover_text(t.clone()).on_disabled_hover_text(t);
                    }
                }
            }
            FuncProcId::CaptureReplay => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CaptureReplay");
                // arguments
                let mut request_id = self.io.read_plain_u64()?;
                let mut format = self.io.read_plain_u8()?;
                let mut stream = self.io.read_plain_u8h()?;
                let mut width_pt = self.io.read_plain_f32()?;
                let mut height_pt = self.io.read_plain_f32()?;
                let mut bg_rgba = self.io.read_plain_u32()?;
                let mut embed_fonts = self.io.read_plain_b()?;
                let mut fit_content = self.io.read_plain_b()?;
                let mut id_prefix = self.io.read_plain_s()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_specials.go:230 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                    let flavour = crate::imzero2::interpreter::capture_replay::CaptureFlavour {
                        width_pt,
                        height_pt,
                        bg_rgba,
                        embed_fonts,
                        fit_content,
                        id_prefix,
                    };
                    self.capture_render(c, request_id, format, &stream, &flavour);
                }
            }
            FuncProcId::CaptureUiAvailableRect => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CaptureUiAvailableRect");
                // arguments
                let mut seq = self.io.read_plain_u64()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:485 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial.func1(...)

                if let Some(ui) = u.as_mut() {
                    self.r21_ui_rect_push(seq, ui.available_rect_before_wrap());
                }
            }
            FuncProcId::CaptureUiClipRect => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CaptureUiClipRect");
                // arguments
                let mut seq = self.io.read_plain_u64()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:485 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial.func1(...)

                if let Some(ui) = u.as_mut() {
                    self.r21_ui_rect_push(seq, ui.clip_rect());
                }
            }
            FuncProcId::CaptureUiRect => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CaptureUiRect");
                // arguments
                let mut seq = self.io.read_plain_u64()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:485 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial.func1(...)

                if let Some(ui) = u.as_mut() {
                    self.r21_ui_rect_push(seq, ui.min_rect());
                }
            }
            FuncProcId::Checkbox => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Checkbox");
                // arguments
                let i = self.read_id()?;
                let mut checked = self.io.read_plain_b()?;
                let mut text = self.io.read_plain_s()?;
                // construct

                let mut w = egui::Checkbox::new(&mut checked, text);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(CheckboxBuilderMethodId::from_repr)?;
                    match m {
                        CheckboxBuilderMethodId::Build => {
                            break;
                        }
                        CheckboxBuilderMethodId::Indeterminate => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CheckboxBuilderMethodId::Indeterminate");
                            let mut indeterminate = self.io.read_plain_b()?;
                            w = w.indeterminate(indeterminate);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
self.apply_widget(w,u,f,Some(i));
                if resp.is_some() && resp.unwrap().changed() {
                    // generating location: egui2_definition_d_widgets.go:653 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r10_push(i.value(), checked);
                }
            }
            FuncProcId::CodeView => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CodeView");
                // arguments
                let i = self.read_id()?;

                let job = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r12_code_view_job)
                };
                // construct

                let mut w = {
                    let layout_job =
                        code_view::get_or_build_layout_job(&mut self.code_view_cache, &job, c);
                    egui::Label::new(layout_job).selectable(true)
                };
                // methods
                loop {
                    let (m, _) = self.read_from_repr(CodeViewBuilderMethodId::from_repr)?;
                    match m {
                        CodeViewBuilderMethodId::Build => {
                            break;
                        }
                        CodeViewBuilderMethodId::Selectable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CodeViewBuilderMethodId::Selectable");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_code_view.go:87 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
                            w = w.selectable(val);
                        }
                        CodeViewBuilderMethodId::Wrap => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CodeViewBuilderMethodId::Wrap");
                            // generating location: egui2_definition_d_code_view.go:89 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
                            w = w.wrap_mode(egui::TextWrapMode::Wrap);
                        }
                        CodeViewBuilderMethodId::Truncate => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CodeViewBuilderMethodId::Truncate");
                            // generating location: egui2_definition_d_code_view.go:91 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
                            w = w.wrap_mode(egui::TextWrapMode::Truncate);
                        }
                        CodeViewBuilderMethodId::Extend => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CodeViewBuilderMethodId::Extend");
                            // generating location: egui2_definition_d_code_view.go:93 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
                            w = w.wrap_mode(egui::TextWrapMode::Extend);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, Some(i));
            }
            FuncProcId::CodeViewJob => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CodeViewJob");
                // arguments
                let mut text = self.io.read_plain_s()?;
                // construct

                let mut w = // generating location: egui2_definition_d_code_view.go:25 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
{
	self.r12_code_view_job.sections.clear();
	self.r12_code_view_job.text = text;
	()
};
                // methods
                loop {
                    let (m, _) = self.read_from_repr(CodeViewJobBuilderMethodId::from_repr)?;
                    match m {
                        CodeViewJobBuilderMethodId::Build => {
                            break;
                        }
                        CodeViewJobBuilderMethodId::Section => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CodeViewJobBuilderMethodId::Section");
                            let mut byte_start = self.io.read_plain_u32()?;
                            let mut byte_stop = self.io.read_plain_u32()?;

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_code_view.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
                            self.r12_code_view_job.sections.push(code_view::Section {
                                byte_start,
                                byte_stop,
                                color: col,
                            });
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
            }
            FuncProcId::CollapsingHeader => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CollapsingHeader");
                // arguments
                let i = self.read_id()?;

                let label = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r1_widget_text)
                };
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:306 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::CollapsingHeader::new(label).id_salt(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(CollapsingHeaderBuilderMethodId::from_repr)?;
                    match m {
                        CollapsingHeaderBuilderMethodId::Build => {
                            break;
                        }
                        CollapsingHeaderBuilderMethodId::DefaultOpen => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match CollapsingHeaderBuilderMethodId::DefaultOpen"
                            );
                            let mut val = self.io.read_plain_b()?;
                            w = w.default_open(val);
                        }
                        CollapsingHeaderBuilderMethodId::Open => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CollapsingHeaderBuilderMethodId::Open");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_blocks.go:300 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.open(Some(val))
                        }
                        CollapsingHeaderBuilderMethodId::Close => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match CollapsingHeaderBuilderMethodId::Close");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_blocks.go:301 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            if val {
                                w = w.open(Some(false));
                            }
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:307 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    if w.show(u.as_mut().unwrap(), |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    })
                    .body_returned
                    .is_none()
                    {
                        self.r7_push(i.value(), ResponseFlags::BLOCK_SKIPPED);
                        self.interpret_outer(c, &mut None)?;
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::Color => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Color");
                // arguments
                // construct

                let mut w = egui::Color32::TRANSPARENT;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ColorBuilderMethodId::from_repr)?;
                    match m {
                        ColorBuilderMethodId::Build => {
                            break;
                        }
                        ColorBuilderMethodId::FromRgb => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::FromRgb");
                            let mut rv = self.io.read_plain_u8()?;
                            let mut gv = self.io.read_plain_u8()?;
                            let mut bv = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_colors.go:14 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::from_rgb(rv, gv, bv);
                        }
                        ColorBuilderMethodId::FromRgbaUnmultiplied => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ColorBuilderMethodId::FromRgbaUnmultiplied"
                            );
                            let mut rv = self.io.read_plain_u8()?;
                            let mut gv = self.io.read_plain_u8()?;
                            let mut bv = self.io.read_plain_u8()?;
                            let mut av = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_colors.go:15 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::from_rgba_unmultiplied(rv, gv, bv, av);
                        }
                        ColorBuilderMethodId::FromRgbaPremultiplied => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ColorBuilderMethodId::FromRgbaPremultiplied"
                            );
                            let mut rv = self.io.read_plain_u8()?;
                            let mut gv = self.io.read_plain_u8()?;
                            let mut bv = self.io.read_plain_u8()?;
                            let mut av = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_colors.go:16 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::from_rgba_premultiplied(rv, gv, bv, av);
                        }
                        ColorBuilderMethodId::FromGray => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::FromGray");
                            let mut lv = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_colors.go:17 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::from_gray(lv);
                        }
                        ColorBuilderMethodId::FromBlackAlpha => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::FromBlackAlpha");
                            let mut av = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_colors.go:18 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::from_black_alpha(av);
                        }
                        ColorBuilderMethodId::GammaMultiplyU8 => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::GammaMultiplyU8");
                            let mut factor = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_colors.go:19 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = w.gamma_multiply_u8(factor);
                        }
                        ColorBuilderMethodId::GammaMultiplyF32 => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::GammaMultiplyF32");
                            let mut factor = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_colors.go:20 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = w.gamma_multiply(factor);
                        }
                        ColorBuilderMethodId::LinearMultiplyF32 => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::LinearMultiplyF32");
                            let mut factor = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_colors.go:21 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = w.linear_multiply(factor);
                        }
                        ColorBuilderMethodId::ToOpaque => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ToOpaque");
                            // generating location: egui2_definition_d_colors.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = w.to_opaque();
                        }
                        ColorBuilderMethodId::ColorTransparent => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorTransparent");
                            // generating location: egui2_definition_d_colors.go:23 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::TRANSPARENT;
                        }
                        ColorBuilderMethodId::ColorBlack => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorBlack");
                            // generating location: egui2_definition_d_colors.go:24 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::BLACK;
                        }
                        ColorBuilderMethodId::ColorDarkGray => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorDarkGray");
                            // generating location: egui2_definition_d_colors.go:25 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::DARK_GRAY;
                        }
                        ColorBuilderMethodId::ColorGray => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorGray");
                            // generating location: egui2_definition_d_colors.go:26 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::GRAY;
                        }
                        ColorBuilderMethodId::ColorLightGray => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorLightGray");
                            // generating location: egui2_definition_d_colors.go:27 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::LIGHT_GRAY;
                        }
                        ColorBuilderMethodId::ColorWhite => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorWhite");
                            // generating location: egui2_definition_d_colors.go:28 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::WHITE;
                        }
                        ColorBuilderMethodId::ColorBrown => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorBrown");
                            // generating location: egui2_definition_d_colors.go:29 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::BROWN;
                        }
                        ColorBuilderMethodId::ColorDarkRed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorDarkRed");
                            // generating location: egui2_definition_d_colors.go:30 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::DARK_RED;
                        }
                        ColorBuilderMethodId::ColorLightRed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorLightRed");
                            // generating location: egui2_definition_d_colors.go:31 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::LIGHT_RED;
                        }
                        ColorBuilderMethodId::ColorCyan => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorCyan");
                            // generating location: egui2_definition_d_colors.go:32 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::CYAN;
                        }
                        ColorBuilderMethodId::ColorMagenta => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorMagenta");
                            // generating location: egui2_definition_d_colors.go:33 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::MAGENTA;
                        }
                        ColorBuilderMethodId::ColorYellow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorYellow");
                            // generating location: egui2_definition_d_colors.go:34 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::YELLOW;
                        }
                        ColorBuilderMethodId::ColorOrange => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorOrange");
                            // generating location: egui2_definition_d_colors.go:35 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::ORANGE;
                        }
                        ColorBuilderMethodId::ColorLightYellow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorLightYellow");
                            // generating location: egui2_definition_d_colors.go:36 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::LIGHT_YELLOW;
                        }
                        ColorBuilderMethodId::ColorKhaki => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorKhaki");
                            // generating location: egui2_definition_d_colors.go:37 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::KHAKI;
                        }
                        ColorBuilderMethodId::ColorDarkGreen => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorDarkGreen");
                            // generating location: egui2_definition_d_colors.go:38 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::DARK_GREEN;
                        }
                        ColorBuilderMethodId::ColorGreen => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorGreen");
                            // generating location: egui2_definition_d_colors.go:39 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::GREEN;
                        }
                        ColorBuilderMethodId::ColorLightGreen => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorLightGreen");
                            // generating location: egui2_definition_d_colors.go:40 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::LIGHT_GREEN;
                        }
                        ColorBuilderMethodId::ColorDarkBlue => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorDarkBlue");
                            // generating location: egui2_definition_d_colors.go:41 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::DARK_BLUE;
                        }
                        ColorBuilderMethodId::ColorBlue => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorBlue");
                            // generating location: egui2_definition_d_colors.go:42 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::BLUE;
                        }
                        ColorBuilderMethodId::ColorLightBlue => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorLightBlue");
                            // generating location: egui2_definition_d_colors.go:43 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::LIGHT_BLUE;
                        }
                        ColorBuilderMethodId::ColorPurple => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorPurple");
                            // generating location: egui2_definition_d_colors.go:44 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::PURPLE;
                        }
                        ColorBuilderMethodId::ColorGold => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorGold");
                            // generating location: egui2_definition_d_colors.go:45 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::GOLD;
                        }
                        ColorBuilderMethodId::ColorDebugColor => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorDebugColor");
                            // generating location: egui2_definition_d_colors.go:46 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::DEBUG_COLOR;
                        }
                        ColorBuilderMethodId::ColorPlaceholder => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ColorBuilderMethodId::ColorPlaceholder");
                            // generating location: egui2_definition_d_colors.go:47 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                            w = egui::Color32::PLACEHOLDER;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_colors.go:50 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsColor(...)
                self.r11_color32 = w;
            }
            FuncProcId::ComboBox => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ComboBox");
                // arguments
                let i = self.read_id()?;

                let label = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r1_widget_text)
                };

                let selected_text = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r1_widget_text)
                };
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:558 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::ComboBox::new(i,label).selected_text(selected_text);
                let mut accessible_name: Option<String> = None;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ComboBoxBuilderMethodId::from_repr)?;
                    match m {
                        ComboBoxBuilderMethodId::Build => {
                            break;
                        }
                        ComboBoxBuilderMethodId::Width => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ComboBoxBuilderMethodId::Width");
                            let mut width = self.io.read_plain_f32()?;
                            w = w.width(width);
                        }
                        ComboBoxBuilderMethodId::Height => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ComboBoxBuilderMethodId::Height");
                            let mut height = self.io.read_plain_f32()?;
                            w = w.height(height);
                        }
                        ComboBoxBuilderMethodId::Wrap => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ComboBoxBuilderMethodId::Wrap");
                            w = w.wrap();
                        }
                        ComboBoxBuilderMethodId::Truncate => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ComboBoxBuilderMethodId::Truncate");
                            w = w.truncate();
                        }
                        ComboBoxBuilderMethodId::AccessibleName => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ComboBoxBuilderMethodId::AccessibleName");
                            let mut name = self.io.read_plain_s()?;
                            accessible_name = Some(name);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:562 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    // In a wrapping row it moves to the next line as one.
                    if imzero2_egui::style::row::keep_whole(u.as_mut().unwrap(), i, |ui| {
                        let shown = w.show_ui(ui, |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                            return Some(true);
                        });
                        if let Some(name) = accessible_name {
                            ui.ctx()
                                .accesskit_node_builder(shown.response.id, |b| b.set_label(name));
                        }
                        let width = shown.response.rect.width();
                        (shown.inner, width)
                    })
                    .is_none()
                    {
                        self.r7_push(i.value(), ResponseFlags::BLOCK_SKIPPED);
                        self.interpret_outer(c, &mut None)?;
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::Console => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Console");
                // arguments
                let i = self.read_id()?;
                let mut offset = self.io.read_plain_u64()?;
                let mut feed = self.io.read_plain_u8h()?;
                // construct

                let mut w = 0u8;
                let mut history_bytes = 0u32;
                let mut font_size = 0f32;
                let mut size_w = 0f32;
                let mut size_h = 0f32;
                let mut grid_cols = 0u16;
                let mut grid_rows = 0u16;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ConsoleBuilderMethodId::from_repr)?;
                    match m {
                        ConsoleBuilderMethodId::Build => {
                            break;
                        }
                        ConsoleBuilderMethodId::HistoryBytes => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ConsoleBuilderMethodId::HistoryBytes");
                            let mut hb = self.io.read_plain_u32()?;
                            history_bytes = hb;
                        }
                        ConsoleBuilderMethodId::Size => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ConsoleBuilderMethodId::Size");
                            let mut wd = self.io.read_plain_f32()?;
                            let mut ht = self.io.read_plain_f32()?;
                            size_w = wd;
                            size_h = ht;
                        }
                        ConsoleBuilderMethodId::FontSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ConsoleBuilderMethodId::FontSize");
                            let mut fs = self.io.read_plain_f32()?;
                            font_size = fs;
                        }
                        ConsoleBuilderMethodId::Grid => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ConsoleBuilderMethodId::Grid");
                            let mut cols = self.io.read_plain_u16()?;
                            let mut rows = self.io.read_plain_u16()?;
                            grid_cols = cols;
                            grid_rows = rows;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_console.go:65 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsConsole(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    self.console_show(
                        ui,
                        crate::imzero2::console::ConsoleArgs {
                            id: i.value(),
                            offset,
                            feed: &feed,
                            history_bytes,
                            font_size,
                            size: egui::vec2(size_w, size_h),
                            grid: (grid_cols, grid_rows),
                        },
                    );
                }
            }
            FuncProcId::ConsoleRelease => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ConsoleRelease");
                // arguments
                let i = self.read_id()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_console.go:89 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsConsole(...)
                self.consoles.release(i.value());
            }
            FuncProcId::ContextInspectionUi => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ContextInspectionUi");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:93 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                if u.is_some() {
                    c.inspection_ui(u.as_mut().unwrap());
                }
            }
            FuncProcId::ContextMenu => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ContextMenu");
                // arguments
                // construct
                // apply
                // generating location: egui2_definition_d_blocks.go:1397 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let mut menu_blocks = self.io.read_deferred_block_map_u32()?;
                    let mut target_blocks = self.io.read_deferred_block_map_u32()?;
                    let menu = menu_blocks.drain().next().map(|(_, v)| v);
                    let target = target_blocks.drain().next().map(|(_, v)| v);
                    let ui = u.as_mut().unwrap();
                    let scope_resp = ui
                        .scope(|ui| {
                            if let Some(block) = &target {
                                let _ = self.replay_deferred_block_logged(c, ui, block);
                            }
                        })
                        .response;
                    let anchor = ui.interact(
                        scope_resp.rect,
                        scope_resp.id.with("imzero2_context_menu"),
                        egui::Sense::hover(),
                    );
                    if let Some(block) = menu {
                        let (secondary, primary) = anchor.ctx.input(|i| {
                            (i.pointer.secondary_clicked(), i.pointer.primary_clicked())
                        });
                        let hovered = anchor.hovered();
                        let cmd = if hovered && secondary {
                            Some(egui::SetOpenCommand::Bool(true))
                        } else if hovered && primary {
                            Some(egui::SetOpenCommand::Bool(false))
                        } else {
                            None
                        };
                        let ctx_cloned = anchor.ctx.clone();
                        let _ = egui::Popup::menu(&anchor)
                            .open_memory(cmd)
                            .at_pointer_fixed()
                            .show(|ui| {
                                super::menu::menu_body(ui, |ui| {
                                    let _ =
                                        self.replay_deferred_block_logged(&ctx_cloned, ui, &block);
                                });
                            });
                    }
                } else {
                    self.io.skip_deferred_block_map_u32()?;
                    self.io.skip_deferred_block_map_u32()?;
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::ContextSendViewPortCommandClose => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ContextSendViewPortCommandClose");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_specials.go:90 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)
                    c.send_viewport_cmd(egui::ViewportCommand::Close);
                }
            }
            FuncProcId::CopyTextToClipboard => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::CopyTextToClipboard");
                // arguments
                let mut text = self.io.read_plain_s()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    c.copy_text(text);
                }
            }
            FuncProcId::DatePickerButton => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::DatePickerButton");
                // arguments
                let i = self.read_id()?;
                let mut packed_ymd = self.io.read_plain_u64()?;
                // construct

                let mut w = crate::imzero2::date_picker_button::DatePickerButtonRequest::default();
                // methods
                loop {
                    let (m, _) = self.read_from_repr(DatePickerButtonBuilderMethodId::from_repr)?;
                    match m {
                        DatePickerButtonBuilderMethodId::Build => {
                            break;
                        }
                        DatePickerButtonBuilderMethodId::Format => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DatePickerButtonBuilderMethodId::Format");
                            let mut format = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:1098 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.format = Some(format);
                        }
                        DatePickerButtonBuilderMethodId::HighlightWeekends => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DatePickerButtonBuilderMethodId::HighlightWeekends"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1099 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.highlight_weekends = Some(enabled);
                        }
                        DatePickerButtonBuilderMethodId::ShowIcon => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DatePickerButtonBuilderMethodId::ShowIcon"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1100 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.show_icon = Some(enabled);
                        }
                        DatePickerButtonBuilderMethodId::Calendar => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DatePickerButtonBuilderMethodId::Calendar"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1101 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.calendar = Some(enabled);
                        }
                        DatePickerButtonBuilderMethodId::CalendarWeek => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DatePickerButtonBuilderMethodId::CalendarWeek"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1102 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.calendar_week = Some(enabled);
                        }
                        DatePickerButtonBuilderMethodId::StartEndYears => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DatePickerButtonBuilderMethodId::StartEndYears"
                            );
                            let mut start_year = self.io.read_plain_i16()?;
                            let mut end_year = self.io.read_plain_i16()?;
                            // generating location: egui2_definition_d_widgets.go:1103 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.start_end_years = Some((start_year, end_year));
                        }
                        DatePickerButtonBuilderMethodId::Arrows => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DatePickerButtonBuilderMethodId::Arrows");
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1104 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.arrows = Some(enabled);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:1109 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                self.apply_date_picker_button(w, u, f, i, packed_ymd);
            }
            FuncProcId::DateTimePickerButton => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::DateTimePickerButton");
                // arguments
                let i = self.read_id()?;
                let mut packed_epoch_ms = self.io.read_plain_u64()?;
                // construct

                let mut w = crate::imzero2::datetime_picker::DateTimePickerButtonRequest::default();
                // methods
                loop {
                    let (m, _) =
                        self.read_from_repr(DateTimePickerButtonBuilderMethodId::from_repr)?;
                    match m {
                        DateTimePickerButtonBuilderMethodId::Build => {
                            break;
                        }
                        DateTimePickerButtonBuilderMethodId::Format => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DateTimePickerButtonBuilderMethodId::Format"
                            );
                            let mut format = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:1125 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.format = Some(format);
                        }
                        DateTimePickerButtonBuilderMethodId::HighlightWeekends => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DateTimePickerButtonBuilderMethodId::HighlightWeekends"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1126 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.highlight_weekends = Some(enabled);
                        }
                        DateTimePickerButtonBuilderMethodId::ShowIcon => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DateTimePickerButtonBuilderMethodId::ShowIcon"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1127 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.show_icon = Some(enabled);
                        }
                        DateTimePickerButtonBuilderMethodId::Calendar => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DateTimePickerButtonBuilderMethodId::Calendar"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1128 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.calendar = Some(enabled);
                        }
                        DateTimePickerButtonBuilderMethodId::CalendarWeek => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DateTimePickerButtonBuilderMethodId::CalendarWeek"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1129 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.calendar_week = Some(enabled);
                        }
                        DateTimePickerButtonBuilderMethodId::StartEndYears => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DateTimePickerButtonBuilderMethodId::StartEndYears"
                            );
                            let mut start_year = self.io.read_plain_i16()?;
                            let mut end_year = self.io.read_plain_i16()?;
                            // generating location: egui2_definition_d_widgets.go:1130 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.start_end_years = Some((start_year, end_year));
                        }
                        DateTimePickerButtonBuilderMethodId::Arrows => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DateTimePickerButtonBuilderMethodId::Arrows"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:1131 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.arrows = Some(enabled);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:1136 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                self.apply_date_time_picker_button(w, u, f, i, packed_epoch_ms);
            }
            FuncProcId::DockAreaRaw => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::DockAreaRaw");
                // arguments
                let i = self.read_id()?;
                let mut tab_ids = self.io.read_plain_u64h()?;
                let mut tab_titles = self.io.read_plain_sh()?;
                let mut initial_layout = self.io.read_plain_u8h()?;
                let mut no_scroll_tab_ids = self.io.read_plain_u64h()?;
                let mut activate_tab_id = self.io.read_plain_u64()?;
                let mut closable_tab_ids = self.io.read_plain_u64h()?;
                let mut bare_tab_ids = self.io.read_plain_u64h()?;
                // construct
                // apply
                // generating location: egui2_definition_d_dock.go:73 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsDock(...)

                let bodies = self.io.read_deferred_block_map_u64()?;
                if u.is_some() {
                    use std::collections::HashSet;

                    // Build title lookup. tab_ids and tab_titles have matching length by
                    // construction (DockAreaBuilder.Send enforces this on the Go side).
                    let mut titles: std::collections::HashMap<u64, String> =
                        std::collections::HashMap::with_capacity(tab_ids.len());
                    for (id, t) in tab_ids.iter().copied().zip(tab_titles.into_iter()) {
                        titles.insert(id, t);
                    }

                    // Tabs whose body must not be wrapped in a live ScrollArea (both axes
                    // off — overflow clips). Viewport-style bodies (a slippy map, canvases)
                    // read wheel/zoom input globally without consuming it, so the default
                    // per-tab ScrollArea would scroll the panel in the same gesture that
                    // pans/zooms the widget content.
                    let no_scroll: HashSet<u64> = no_scroll_tab_ids.iter().copied().collect();
                    let closable: HashSet<u64> = closable_tab_ids.iter().copied().collect();
                    let bare: HashSet<u64> = bare_tab_ids.iter().copied().collect();

                    // Take DockState out of the map so the subsequent TabViewer can hold
                    // &mut self.interpreter without aliasing the HashMap entry. When
                    // the dock area is first seen (no entry yet), parse the Go-side
                    // initialLayout descriptor to build the desired split tree; on
                    // subsequent frames the stored DockState wins so user drag/drop
                    // changes are preserved. Empty initialLayout falls back to the
                    // "everything in one leaf" default.
                    let area_id = i.value();
                    let mut dock_state = self
                        .take_dock_state(area_id)
                        .unwrap_or_else(|| parse_dock_initial_layout(&initial_layout, &tab_ids));

                    // Reconcile stored layout with Go's authoritative tab list: a tab
                    // that appears goes to its declared leaf (interpreter/dock_layout.rs,
                    // ADR-0404 §SD8).
                    reconcile_dock_tabs(&mut dock_state, &tab_ids, &initial_layout);

                    // Programmatic tab activation (0 = none). Go-side affordances that
                    // deliver content INTO a tab body (the snippet-library Insert splicing
                    // into the editor) focus that tab first: a hidden tab's body buffer is
                    // discarded uninterpreted, so the delivery op would be silently lost —
                    // and the user could not see the result anyway.
                    if activate_tab_id != 0 {
                        if let Some(loc) = dock_state.find_tab(&activate_tab_id) {
                            let _ = dock_state.set_active_tab(loc);
                        }
                    }

                    // A bare tab alone in its leaf is drawn without the leaf's tab strip;
                    // every other leaf shows its strip. Set every frame, so a tab dragged
                    // in beside a bare one brings the strip back, and dragged out again
                    // takes it away (interpreter/dock_layout.rs).
                    let any_bare = !bare.is_empty();
                    if any_bare {
                        hide_bare_tab_bars(&mut dock_state, &bare);
                    }

                    let ui = u.as_mut().unwrap();
                    // egui_dock 0.19 quirk: DockArea::show_inside takes
                    // ui.available_rect_before_wrap() greedily, and its per-leaf renderer
                    // overrides — not intersects — the parent clip via ui.set_clip_rect.
                    // Inside an unbounded parent (ScrollArea, auto-resize Window) this
                    // lets dock content paint past the visible region.
                    //
                    // Allocate a child ui whose max_rect is the visible region from the
                    // cursor down — this both bounds the dock for clip purposes AND lets
                    // the parent advance its cursor past the dock cleanly, so widgets
                    // declared above the dock keep their reserved space. (Earlier
                    // attempts used ui.set_max_size on the parent; Placer::set_max_height
                    // in egui 0.34 placer.rs:255 ends with cursor.min = max_rect.min,
                    // which silently teleports the parent cursor back to the top of the
                    // panel and clobbers everything placed above the dock.)
                    //
                    // That bounds the bottom edge only. Scrolled so the dock's top passes
                    // above the clip, the leaves still painted — and took clicks — over
                    // whatever sits above the scroll area. So the dock itself is shown in
                    // the visible part of the allocation only, its tab strip held at the
                    // clip's top edge while the rest scrolls away, and the full
                    // allocation is still reserved so the parent's layout does not move.
                    let cursor = ui.cursor().min;
                    let bound_corner = ui.max_rect().max.min(ui.clip_rect().max);
                    let avail = (bound_corner - cursor).max(egui::Vec2::ZERO);
                    let layout = *ui.layout();
                    let ctx_cloned = ui.ctx().clone();
                    let closed = ui
                        .allocate_ui_with_layout(avail, layout, |child_ui| {
                            let full = child_ui.max_rect();
                            let visible = full.intersect(child_ui.clip_rect());
                            child_ui.expand_to_include_rect(full);
                            if !visible.is_positive() {
                                return Vec::new();
                            }
                            let mut dock_ui = child_ui
                                .new_child(egui::UiBuilder::new().max_rect(visible).layout(layout));
                            let mut viewer = FffiDockTabViewer {
                                interpreter: self,
                                ctx: &ctx_cloned,
                                bodies,
                                titles,
                                no_scroll,
                                closable,
                                closed: Vec::new(),
                                tab_rects: std::collections::HashMap::new(),
                                visible: dock_ui.is_visible(),
                                opacity: dock_ui.opacity(),
                            };
                            // Key the library's own id derivation on the Go-side dock id, not
                            // egui_dock's default Id::new("egui_dock::DockArea") constant. A tab
                            // body is built with Ui::new(tab_body_id(dock_area_id, path, tab_id))
                            // (egui_dock show/leaf.rs), which deliberately does NOT mix in the
                            // parent ui id — so with the default constant two windows of the same
                            // app derive the SAME body ui, and the ScrollArea egui_dock wraps
                            // every body in (auto-id off that ui) shares one offset across them:
                            // scrolling one window scrolled the other. area_id is already the
                            // per-instance-salted widget id, so this separates every id below the
                            // dock as well.
                            // Only a closable tab shows the close button
                            // (FffiDockTabViewer::is_closeable). The leaf's close-all stays
                            // off: it would close tabs the app has not offered to close.
                            //
                            // A leaf whose strip is hidden takes no space for it: no "show
                            // the strip" triangle and no drag handle in the body's top margin,
                            // since the strip comes back by rule, not by a gesture. The tab
                            // context menus are off in a dock with bare tabs, because their
                            // "Hide tab bar" would be undone on the next frame.
                            let mut area = egui_dock::DockArea::new(&mut dock_state)
                                .id(egui::Id::new(area_id))
                                .show_close_buttons(true)
                                .show_leaf_close_all_buttons(false);
                            if any_bare {
                                area = area.hidable_tab_bars(true).tab_context_menus(false);
                            }
                            area.style(dock_style(dock_ui.style(), any_bare))
                                .show_inside(&mut dock_ui, &mut viewer);
                            let FffiDockTabViewer {
                                closed, tab_rects, ..
                            } = viewer;
                            // The panes' borders, over the bodies (interpreter/dock_frame.rs).
                            paint_pane_frames(
                                dock_ui.painter(),
                                dock_ui.visuals(),
                                &dock_state,
                                &tab_rects,
                            );
                            closed
                        })
                        .inner;

                    // A close the person asked for, reported to Go under the tab's close
                    // id; the tab stays until Go stops declaring it.
                    for tab in closed {
                        self.r7_push(dock_tab_close_id(area_id, tab), ResponseFlags::SHOULD_CLOSE);
                    }

                    self.put_dock_state(area_id, dock_state);
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::DragValueF64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::DragValueF64");
                // arguments
                let i = self.read_id()?;
                let mut val = self.io.read_plain_f64()?;
                // construct

                let mut w = egui::DragValue::new(&mut val);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(DragValueF64BuilderMethodId::from_repr)?;
                    match m {
                        DragValueF64BuilderMethodId::Build => {
                            break;
                        }
                        DragValueF64BuilderMethodId::Speed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueF64BuilderMethodId::Speed");
                            let mut speed = self.io.read_plain_f64()?;
                            w = w.speed(speed);
                        }
                        DragValueF64BuilderMethodId::Prefix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueF64BuilderMethodId::Prefix");
                            let mut prefix = self.io.read_plain_s()?;
                            w = w.prefix(prefix);
                        }
                        DragValueF64BuilderMethodId::Suffix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueF64BuilderMethodId::Suffix");
                            let mut suffix = self.io.read_plain_s()?;
                            w = w.suffix(suffix);
                        }
                        DragValueF64BuilderMethodId::MinDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueF64BuilderMethodId::MinDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:613 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.min_decimals(digits as usize);
                        }
                        DragValueF64BuilderMethodId::MaxDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueF64BuilderMethodId::MaxDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:614 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.max_decimals(digits as usize);
                        }
                        DragValueF64BuilderMethodId::FixedDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueF64BuilderMethodId::FixedDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:615 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fixed_decimals(digits as usize);
                        }
                        DragValueF64BuilderMethodId::Binary => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueF64BuilderMethodId::Binary");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:616 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.binary(min_width as usize, twos_complement);
                        }
                        DragValueF64BuilderMethodId::Octal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueF64BuilderMethodId::Octal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:617 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.octal(min_width as usize, twos_complement);
                        }
                        DragValueF64BuilderMethodId::Hexadecimal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueF64BuilderMethodId::Hexadecimal"
                            );
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            let mut upper = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:618 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.hexadecimal(min_width as usize, twos_complement, upper);
                        }
                        DragValueF64BuilderMethodId::UpdateWhileEditing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueF64BuilderMethodId::UpdateWhileEditing"
                            );
                            let mut update = self.io.read_plain_b()?;
                            w = w.update_while_editing(update);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
self.apply_widget(w,u,f,Some(i));
                if resp.is_some() && resp.unwrap().changed() {
                    // generating location: egui2_definition_d_widgets.go:625 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r9_f64_push(i.value(), val);
                }
            }
            FuncProcId::DragValueI64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::DragValueI64");
                // arguments
                let i = self.read_id()?;
                let mut val = self.io.read_plain_i64()?;
                // construct

                let mut w = egui::DragValue::new(&mut val);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(DragValueI64BuilderMethodId::from_repr)?;
                    match m {
                        DragValueI64BuilderMethodId::Build => {
                            break;
                        }
                        DragValueI64BuilderMethodId::Speed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueI64BuilderMethodId::Speed");
                            let mut speed = self.io.read_plain_f64()?;
                            w = w.speed(speed);
                        }
                        DragValueI64BuilderMethodId::Prefix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueI64BuilderMethodId::Prefix");
                            let mut prefix = self.io.read_plain_s()?;
                            w = w.prefix(prefix);
                        }
                        DragValueI64BuilderMethodId::Suffix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueI64BuilderMethodId::Suffix");
                            let mut suffix = self.io.read_plain_s()?;
                            w = w.suffix(suffix);
                        }
                        DragValueI64BuilderMethodId::MinDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueI64BuilderMethodId::MinDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:613 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.min_decimals(digits as usize);
                        }
                        DragValueI64BuilderMethodId::MaxDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueI64BuilderMethodId::MaxDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:614 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.max_decimals(digits as usize);
                        }
                        DragValueI64BuilderMethodId::FixedDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueI64BuilderMethodId::FixedDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:615 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fixed_decimals(digits as usize);
                        }
                        DragValueI64BuilderMethodId::Binary => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueI64BuilderMethodId::Binary");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:616 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.binary(min_width as usize, twos_complement);
                        }
                        DragValueI64BuilderMethodId::Octal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueI64BuilderMethodId::Octal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:617 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.octal(min_width as usize, twos_complement);
                        }
                        DragValueI64BuilderMethodId::Hexadecimal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueI64BuilderMethodId::Hexadecimal"
                            );
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            let mut upper = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:618 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.hexadecimal(min_width as usize, twos_complement, upper);
                        }
                        DragValueI64BuilderMethodId::UpdateWhileEditing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueI64BuilderMethodId::UpdateWhileEditing"
                            );
                            let mut update = self.io.read_plain_b()?;
                            w = w.update_while_editing(update);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
self.apply_widget(w,u,f,Some(i));
                if resp.is_some() && resp.unwrap().changed() {
                    // generating location: egui2_definition_d_widgets.go:625 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r9_i64_push(i.value(), val);
                }
            }
            FuncProcId::DragValueU64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::DragValueU64");
                // arguments
                let i = self.read_id()?;
                let mut val = self.io.read_plain_u64()?;
                // construct

                let mut w = egui::DragValue::new(&mut val);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(DragValueU64BuilderMethodId::from_repr)?;
                    match m {
                        DragValueU64BuilderMethodId::Build => {
                            break;
                        }
                        DragValueU64BuilderMethodId::Speed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueU64BuilderMethodId::Speed");
                            let mut speed = self.io.read_plain_f64()?;
                            w = w.speed(speed);
                        }
                        DragValueU64BuilderMethodId::Prefix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueU64BuilderMethodId::Prefix");
                            let mut prefix = self.io.read_plain_s()?;
                            w = w.prefix(prefix);
                        }
                        DragValueU64BuilderMethodId::Suffix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueU64BuilderMethodId::Suffix");
                            let mut suffix = self.io.read_plain_s()?;
                            w = w.suffix(suffix);
                        }
                        DragValueU64BuilderMethodId::MinDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueU64BuilderMethodId::MinDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:613 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.min_decimals(digits as usize);
                        }
                        DragValueU64BuilderMethodId::MaxDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueU64BuilderMethodId::MaxDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:614 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.max_decimals(digits as usize);
                        }
                        DragValueU64BuilderMethodId::FixedDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueU64BuilderMethodId::FixedDecimals"
                            );
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:615 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fixed_decimals(digits as usize);
                        }
                        DragValueU64BuilderMethodId::Binary => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueU64BuilderMethodId::Binary");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:616 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.binary(min_width as usize, twos_complement);
                        }
                        DragValueU64BuilderMethodId::Octal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match DragValueU64BuilderMethodId::Octal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:617 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.octal(min_width as usize, twos_complement);
                        }
                        DragValueU64BuilderMethodId::Hexadecimal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueU64BuilderMethodId::Hexadecimal"
                            );
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            let mut upper = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:618 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.hexadecimal(min_width as usize, twos_complement, upper);
                        }
                        DragValueU64BuilderMethodId::UpdateWhileEditing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match DragValueU64BuilderMethodId::UpdateWhileEditing"
                            );
                            let mut update = self.io.read_plain_b()?;
                            w = w.update_while_editing(update);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
self.apply_widget(w,u,f,Some(i));
                if resp.is_some() && resp.unwrap().changed() {
                    // generating location: egui2_definition_d_widgets.go:625 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r9_u64_push(i.value(), val);
                }
            }
            FuncProcId::EnabledUi => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::EnabledUi");
                // arguments
                let mut enabled = self.io.read_plain_b()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:921 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    // Ui::add_enabled_ui, moving to the next line of a
                    // wrapping row as one.
                    imzero2_egui::style::row::scope(u.as_mut().unwrap(), |ui| {
                        if !enabled {
                            ui.disable();
                        }
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::End => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::End");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                r = true;
            }
            FuncProcId::EndETable => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::EndETable");
                // arguments
                let i = self.read_id()?;
                let mut num_rows = self.io.read_plain_u64()?;
                let mut default_row_height = self.io.read_plain_f32()?;
                let mut num_sticky_headers = self.io.read_plain_u32()?;
                let mut num_sticky_cols = self.io.read_plain_u32()?;
                // construct

                let mut w = 0u8;
                let mut scroll_to_row: Option<(u64, Option<egui::Align>)> = None;
                let mut scroll_to_column: Option<(usize, Option<egui::Align>)> = None;
                let mut scroll_to_row_range: Option<(
                    std::ops::RangeInclusive<u64>,
                    Option<egui::Align>,
                )> = None;
                let mut scroll_to_col_range: Option<(
                    std::ops::RangeInclusive<usize>,
                    Option<egui::Align>,
                )> = None;
                let mut auto_size_mode = egui_table::AutoSizeMode::Never;
                let mut striped_flag = false;
                let mut selected_row_opt: Option<u64> = None;
                let mut bare_rows: std::collections::HashSet<u64> =
                    std::collections::HashSet::new();
                let mut max_height_override: Option<f32> = None;
                let mut footer_height_override: Option<f32> = None;
                let mut fill_pane = false;
                let mut apply_widths_epoch: Option<u32> = None;
                fn decode_scroll_align(v: u8) -> Option<egui::Align> {
                    match v {
                        1 => Some(egui::Align::TOP),
                        2 => Some(egui::Align::Center),
                        3 => Some(egui::Align::BOTTOM),
                        _ => None,
                    }
                }
                // methods
                loop {
                    let (m, _) = self.read_from_repr(EndETableBuilderMethodId::from_repr)?;
                    match m {
                        EndETableBuilderMethodId::Build => {
                            break;
                        }
                        EndETableBuilderMethodId::ScrollToRow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::ScrollToRow");
                            let mut row = self.io.read_plain_u64()?;
                            let mut align = self.io.read_plain_u8()?;
                            scroll_to_row = Some((row, decode_scroll_align(align)));
                        }
                        EndETableBuilderMethodId::ScrollToColumn => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match EndETableBuilderMethodId::ScrollToColumn"
                            );
                            let mut col = self.io.read_plain_u32()?;
                            let mut align = self.io.read_plain_u8()?;
                            scroll_to_column = Some((col as usize, decode_scroll_align(align)));
                        }
                        EndETableBuilderMethodId::ScrollToRows => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::ScrollToRows");
                            let mut row_begin = self.io.read_plain_u64()?;
                            let mut row_end = self.io.read_plain_u64()?;
                            let mut align = self.io.read_plain_u8()?;
                            scroll_to_row_range =
                                Some((row_begin..=row_end, decode_scroll_align(align)));
                        }
                        EndETableBuilderMethodId::ScrollToColumns => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match EndETableBuilderMethodId::ScrollToColumns"
                            );
                            let mut col_begin = self.io.read_plain_u32()?;
                            let mut col_end = self.io.read_plain_u32()?;
                            let mut align = self.io.read_plain_u8()?;
                            scroll_to_col_range = Some((
                                col_begin as usize..=col_end as usize,
                                decode_scroll_align(align),
                            ));
                        }
                        EndETableBuilderMethodId::AutoSizeMode => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::AutoSizeMode");
                            let mut mode = self.io.read_plain_u8()?;
                            auto_size_mode = match mode {
                                1 => egui_table::AutoSizeMode::Always,
                                2 => egui_table::AutoSizeMode::OnParentResize,
                                _ => egui_table::AutoSizeMode::Never,
                            };
                        }
                        EndETableBuilderMethodId::Striped => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::Striped");
                            let mut val = self.io.read_plain_b()?;
                            striped_flag = val;
                        }
                        EndETableBuilderMethodId::SelectedRow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::SelectedRow");
                            let mut row = self.io.read_plain_u64()?;
                            selected_row_opt = Some(row);
                        }
                        EndETableBuilderMethodId::BareRow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::BareRow");
                            let mut row = self.io.read_plain_u64()?;
                            bare_rows.insert(row);
                        }
                        EndETableBuilderMethodId::MaxHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::MaxHeight");
                            let mut height = self.io.read_plain_f32()?;
                            max_height_override = Some(height);
                        }
                        EndETableBuilderMethodId::FillPane => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::FillPane");
                            let mut val = self.io.read_plain_b()?;
                            fill_pane = val;
                        }
                        EndETableBuilderMethodId::ApplyWidths => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::ApplyWidths");
                            let mut epoch = self.io.read_plain_u32()?;
                            apply_widths_epoch = Some(epoch);
                        }
                        EndETableBuilderMethodId::FooterHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EndETableBuilderMethodId::FooterHeight");
                            let mut height = self.io.read_plain_f32()?;
                            footer_height_override = Some(height);
                        }
                    }
                }
                // apply
                // generating location: egui2_definition_d_table2.go:202 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEtBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();

                    let col_count = self.et_columns.len();

                    // Read deferred block maps from the IPC stream.
                    // Cell blocks use a dense flat layout (single slab + O(1) indexed lookup)
                    // instead of a HashMap — eliminates per-block Vec allocations and hashing.
                    let cells =
                        self.io.read_deferred_block_map_dense_u64_u32(num_rows, col_count)?;
                    let header_blocks = self.io.read_deferred_block_map_u32_u32()?;
                    // ADR-0176 SD5. Sparse HashMap rather than the dense slab cells use: a
                    // row block is optional (most tables emit none at all), so a slab of
                    // num_rows entries would cost more than it saves.
                    let row_blocks = self.io.read_deferred_block_map_u64()?;
                    let footer_blocks = self.io.read_deferred_block_map_u32()?;

                    let columns: Vec<egui_table::Column> = self.et_columns.drain(..).collect();
                    let header_texts: Vec<String> = self.et_header_texts.drain(..).collect();

                    // Snapshot the Go-supplied widths before the columns move into the
                    // table. They are the read-back fallback for columns egui_table never
                    // records: its store-back loop skips non-resizable columns, so their
                    // entry in TableState.col_widths never exists. Reporting 0.0 for those
                    // would read Go-side as "the user changed it to zero" and be captured
                    // as an override; reporting what we supplied reads as "unchanged",
                    // which for a column that cannot be dragged is simply true.
                    let col_currents: Vec<f32> = columns.iter().map(|cc| cc.current).collect();

                    // Compute cumulative row offsets from per-row heights (prefix sum).
                    // Pushes N+1 entries: offsets[i] is the top of row i, and offsets[N] is
                    // the bottom of the last row — egui_table queries row_top_offset(num_rows)
                    // to compute the total scroll content height. Without the trailing entry
                    // the FffiTableDelegate falls through to the default linear formula and
                    // reports a content height that ignores per-row variability, clipping
                    // the tail when the actual cumulative height exceeds num_rows × default.
                    let row_heights: Vec<f32> = self.et_row_heights.drain(..).collect();
                    let row_offsets: Vec<f32> = if row_heights.is_empty() {
                        Vec::new()
                    } else {
                        let mut offsets = Vec::with_capacity(row_heights.len() + 1);
                        let mut acc = 0.0f32;
                        for h in &row_heights {
                            offsets.push(acc);
                            acc += h;
                        }
                        offsets.push(acc);
                        offsets
                    };

                    // Create header rows if we have either text headers or deferred header blocks
                    let has_headers = !header_texts.is_empty() || !header_blocks.is_empty();
                    let mut headers = Vec::new();
                    if has_headers {
                        for _ in 0..(num_sticky_headers as usize).max(1) {
                            headers.push(egui_table::HeaderRow::new(default_row_height));
                        }
                    }
                    let footer_height = if !footer_blocks.is_empty() {
                        footer_height_override.filter(|h| *h > 0.0).unwrap_or(default_row_height)
                    } else {
                        0.0
                    };

                    // Always pass headers (even when empty): egui_table::Table::default()
                    // pre-populates one 16 pt HeaderRow, which would leave a blank header
                    // band on headerless tables (ADR-0440 (proposed) §SD2).
                    let mut table = egui_table::Table::new()
                        .id_salt(i)
                        .num_rows(num_rows)
                        .columns(columns)
                        .num_sticky_cols(num_sticky_cols as usize)
                        .headers(headers)
                        .footer_height(footer_height)
                        .auto_size_mode(auto_size_mode);

                    if let Some((row, align)) = scroll_to_row {
                        table = table.scroll_to_row(row, align);
                    }
                    if let Some((col, align)) = scroll_to_column {
                        table = table.scroll_to_column(col, align);
                    }
                    if let Some((rows, align)) = scroll_to_row_range {
                        table = table.scroll_to_rows(rows, align);
                    }
                    if let Some((cols, align)) = scroll_to_col_range {
                        table = table.scroll_to_columns(cols, align);
                    }

                    // Striping + selection live in a locally-scoped decorator so the feature
                    // stays in this IDL rather than in interpreter.rs (which is regenerated).
                    // Stripes use the active visuals; the selection stripe is anchored to
                    // the active theme's accent.default (style::accent_default, ADR-0258;
                    // L=0.80 on the IDS palette) instead of visuals.selection.bg_fill because
                    // IDS pins that token at ACCENT_SUBTLE (L=0.20) for SelectableLabel
                    // contrast (ADR-0037) — 0.35× of L=0.20 is invisible against
                    // extreme_bg_color (L=0.06). Same fix pattern as ProgressBar's default
                    // fill in egui2_definition_d_widgets.go.
                    // prepare() also pushes the visible (row, col) ranges into the
                    // r9_et_prefetch register so the Go side can, on the next frame, skip
                    // emitting cells that egui_table will immediately cull.
                    struct EtStripedDelegate<
                        'sa,
                        'sb,
                        'sc,
                        'sd,
                        SR: std::io::BufRead,
                        SW: std::io::Write,
                    > {
                        inner: FffiTableDelegate<'sa, 'sb, 'sc, SR, SW>,
                        table_id: u64,
                        striped: bool,
                        selected_row: Option<u64>,
                        // ADR-0176 SD5/SD6: the row blocks, and the per-frame set of rows
                        // already replayed. The delegate is constructed fresh each frame, so
                        // the set needs no explicit reset.
                        rows: &'sd std::collections::HashMap<u64, Vec<u8>>,
                        footers: &'sd std::collections::HashMap<u32, Vec<u8>>,
                        replayed_rows: std::collections::HashSet<u64>,
                        bare_rows: std::collections::HashSet<u64>,
                    }
                    impl<'sa, 'sb, 'sc, 'sd, SR: std::io::BufRead, SW: std::io::Write>
                        egui_table::TableDelegate
                        for EtStripedDelegate<'sa, 'sb, 'sc, 'sd, SR, SW>
                    {
                        fn prepare(&mut self, info: &egui_table::PrefetchInfo) {
                            let interp = &mut self.inner.interpreter;
                            interp.r9_et_prefetch_ids.push(self.table_id);
                            interp.r9_et_prefetch_values.push(info.visible_rows.start);
                            interp.r9_et_prefetch_values.push(info.visible_rows.end);
                            interp.r9_et_prefetch_values.push(info.visible_columns.start as u64);
                            interp.r9_et_prefetch_values.push(info.visible_columns.end as u64);
                            interp.r9_et_prefetch_values.push(info.num_sticky_columns as u64);
                            self.inner.prepare(info);
                        }
                        // egui_table calls header_ui once per REGION — left_top_ui (sticky
                        // columns) and right_top_ui (scrolling columns) — and each call walks
                        // EVERY column, leaving it to the clip rect to hide the copy that
                        // belongs to the other region. Clipping hides pixels, not widgets:
                        // without this guard every header cell ran twice per frame, so the
                        // AccessKit tree listed each header label twice, and a deferred
                        // header block replayed its widget ids twice, which breaks r7
                        // read-back the way the row_ui guard below describes.
                        //
                        // The cell ui's clip rect is the header rect intersected with the
                        // region's clip, so it has positive width in exactly one region: a
                        // sticky column lies wholly left of the scrolling region's clip, and
                        // a scrolling column lies wholly right of the sticky one (empty when
                        // num_sticky_cols = 0). Only the x-extent is tested, so a table the
                        // parent has scrolled out of view vertically still emits its headers
                        // once, as it did before.
                        fn header_cell_ui(
                            &mut self,
                            ui: &mut egui::Ui,
                            cell: &egui_table::HeaderCellInfo,
                        ) {
                            if ui.clip_rect().width() <= 0.0 {
                                return;
                            }
                            self.inner.header_cell_ui(ui, cell);
                        }
                        // ADR-0176 SD5/SD6. row_ui hands us a Ui spanning the whole row across
                        // every column, before that row's cells run — the seam a full-row
                        // background, hover or click sense needs, and the one that makes a row
                        // read as continuous across egui_table's inter-column gutters.
                        //
                        // The guard is not defensive: egui_table calls row_ui once per REGION,
                        // not once per row. region_ui runs for both the fully-scrollable half
                        // (right_bottom_ui) and the sticky-column half (left_bottom_ui), and
                        // its row_range is computed from the vertical extent WITHOUT
                        // consulting col_range. With num_sticky_cols = 0 the sticky region is
                        // zero-width but full-height, so its row loop still runs, and
                        // split_scroll.rs calls left_bottom_ui unconditionally.
                        //
                        // Replaying the block in both would emit every widget id inside it
                        // twice. That breaks nothing visible — egui hit-tests on its own auto
                        // ids — but r7 read-back is a flat map compacted newest-wins, so the
                        // first copy would read NilResponseFlags forever: a row that still
                        // renders and still accepts clicks while its handler never fires.
                        //
                        // First call wins, which is the right one: split_scroll.rs runs
                        // right_bottom_ui before left_bottom_ui, so the block lands in the
                        // region that is actually visible rather than the degenerate one.
                        fn row_ui(&mut self, ui: &mut egui::Ui, row_nr: u64) {
                            if !self.replayed_rows.insert(row_nr) {
                                return;
                            }
                            if let Some(block) = self.rows.get(&row_nr) {
                                if !block.is_empty() {
                                    let ctx = ui.ctx().clone();
                                    let _ = self
                                        .inner
                                        .interpreter
                                        .replay_deferred_block(&ctx, ui, block);
                                }
                            }
                        }
                        // The same guard as header_cell_ui, for the body. region_ui picks its
                        // columns from the viewport, but its column lookup resolves the
                        // scrolling region's left edge — which sits exactly on the sticky
                        // boundary when not scrolled — to the LAST STICKY column, and a
                        // sizing pass walks every column in both regions. Either way a
                        // sticky cell ran a second time clipped to zero width: its widgets
                        // doubled in the AccessKit tree and its ids in r7.
                        fn cell_ui(&mut self, ui: &mut egui::Ui, cell: &egui_table::CellInfo) {
                            if ui.clip_rect().width() <= 0.0 {
                                return;
                            }
                            let visuals = ui.style().visuals.clone();
                            let rect = ui.max_rect();
                            if self.selected_row == Some(cell.row_nr) {
                                let bg = imzero2_egui::style::accent_default().gamma_multiply(0.35);
                                ui.painter().rect_filled(rect, 0.0, bg);
                            } else if self.striped && cell.row_nr % 2 == 1 {
                                ui.painter().rect_filled(rect, 0.0, visuals.faint_bg_color);
                            }
                            self.inner.cell_ui(ui, cell);
                        }
                        // Same region clip-width guard as header_cell_ui so sticky and
                        // scrolling footer cells each replay at most once per frame.
                        fn footer_cell_ui(
                            &mut self,
                            ui: &mut egui::Ui,
                            cell: &egui_table::FooterCellInfo,
                        ) {
                            if ui.clip_rect().width() <= 0.0 {
                                return;
                            }
                            if let Some(block) = self.footers.get(&(cell.col_nr as u32)) {
                                if !block.is_empty() {
                                    let ctx = ui.ctx().clone();
                                    let _ = self
                                        .inner
                                        .interpreter
                                        .replay_deferred_block(&ctx, ui, block);
                                }
                            }
                        }
                        fn row_has_column_lines(&self, row_nr: u64) -> bool {
                            !self.bare_rows.contains(&row_nr)
                        }
                        fn default_row_height(&self) -> f32 {
                            self.inner.default_row_height()
                        }
                        fn row_top_offset(
                            &self,
                            ctx: &egui::Context,
                            table_id: egui::Id,
                            row_nr: u64,
                        ) -> f32 {
                            self.inner.row_top_offset(ctx, table_id, row_nr)
                        }
                    }

                    let mut delegate = EtStripedDelegate {
                        inner: FffiTableDelegate {
                            interpreter: self,
                            cells: &cells,
                            header_blocks: &header_blocks,
                            header_texts: &header_texts,
                            row_offsets: &row_offsets,
                            col_count,
                            default_row_height,
                        },
                        table_id: i.value(),
                        striped: striped_flag,
                        selected_row: selected_row_opt,
                        rows: &row_blocks,
                        footers: &footer_blocks,
                        replayed_rows: std::collections::HashSet::new(),
                        bare_rows,
                    };

                    // Bound table.show() inside a child ui so egui_table's SplitScroll
                    // doesn't greedily eat ui.available_size() — see table.rs:468 in
                    // egui_table 0.8.0. Without this wrap, the cursor advances past
                    // "all remaining vertical space" after table.show() returns, and
                    // every subsequent widget in a vertically flowing parent
                    // (CollapsingHeader / ScrollArea / Vertical) gets pushed off-screen.
                    // Pattern mirrors the egui_dock 0.19 wrap in d_dock.go (DockArea's
                    // show_inside has the same greedy-alloc bug).
                    //
                    // Height, in three cases:
                    //   - fillPane: the room left in the parent, whatever the rows need.
                    //   - otherwise: natural, capped. natural = header rows + body rows
                    //     (from the row_offsets prefix sum when per-row heights are set,
                    //     else num_rows × default) + footer + a scrollbar margin. The cap is
                    //     maxHeight when the caller set one, else ETABLE_AUTOFIT_CAP_PX.
                    //   - both: the room left, capped by maxHeight.
                    //
                    // The default cap exists for the unbounded parent — an auto-sized Window
                    // whose inner ui reaches the bottom of the screen, a Vscroll ScrollArea
                    // that would happily accept an absurd 10_000-row content size. There is
                    // no way to tell such a parent from a pane by measuring it, which is why
                    // filling one is opt-in rather than the default.
                    const ETABLE_AUTOFIT_CAP_PX: f32 = 400.0;
                    const ETABLE_SCROLLBAR_MARGIN_PX: f32 = 16.0;

                    let header_height = if has_headers {
                        (num_sticky_headers as f32).max(1.0) * default_row_height
                    } else {
                        0.0
                    };
                    let body_height = if let Some(last) = row_offsets.last() {
                        *last
                    } else {
                        num_rows as f32 * default_row_height
                    };
                    let natural_height =
                        header_height + body_height + footer_height + ETABLE_SCROLLBAR_MARGIN_PX;

                    // The pane, for fillPane: available_rect_before_wrap() is the room from
                    // the cursor to the parent's max_rect corner — the same rect the Go-side
                    // CaptureUiAvailableRect probe reports, read here a frame earlier.
                    //
                    // Not clip_rect(): inside a ScrollArea the cursor legitimately advances
                    // past clip_rect.max.y, since the area renders off-viewport content for
                    // the user to scroll to. max_rect is the right one and is well-defined in
                    // the parents fillPane is meant for — egui 0.35 gives a ScrollArea's
                    // content ui a max_rect the size of the visible viewport
                    // (scroll_area.rs, content_max_size = inner_size), so a dock tab body
                    // measures its leaf rather than infinity.
                    //
                    // Floored at one header plus one row (plus footer when present): a pane
                    // dragged shorter than that gets a clipped table instead of a header over
                    // nothing, which at least keeps a row and the scrollbar reachable.
                    //
                    // The parent extends itself to fit our allocation — the behaviour
                    // ScrollArea / Window / CollapsingHeader / AllocateUiAtRect all share —
                    // so a table larger than a tightly bounded parent simply scrolls
                    // internally, which is what egui_table does for any bound anyway.
                    let natural_width: f32 = col_currents.iter().copied().sum();
                    let raw_avail_x = (ui.max_rect().max.x - ui.cursor().min.x).max(0.0);
                    let avail_x = if raw_avail_x.is_finite() {
                        raw_avail_x
                    } else {
                        natural_width
                    };
                    let raw_pane_height = ui.available_rect_before_wrap().height();
                    let pane_height = if raw_pane_height.is_finite() {
                        raw_pane_height.max(header_height + default_row_height + footer_height)
                    } else {
                        natural_height.min(ETABLE_AUTOFIT_CAP_PX)
                    };
                    let bounded_height = match (fill_pane, max_height_override) {
                        (true, Some(h)) if h > 0.0 => pane_height.min(h),
                        (true, _) => pane_height,
                        (false, Some(h)) if h > 0.0 => natural_height.min(h),
                        (false, _) => natural_height.min(ETABLE_AUTOFIT_CAP_PX),
                    };
                    let bound_size = egui::Vec2::new(avail_x, bounded_height);
                    // Sizing-pass bail-out: egui_table's column-resize loop (table.rs:901)
                    // shrinks every column to its content's used_width whenever
                    // ui.is_sizing_pass() is true — on a newly opened egui::Window's first
                    // frame or at the start of a window resize drag — and persists those
                    // shrunken widths into TableState. Skipping the render, epoch apply, and
                    // r25_et_colwidth read-back on a discarded sizing pass preserves seeded
                    // and user-dragged widths; the IPC maps and staging vectors have already
                    // been drained above.
                    if ui.is_sizing_pass() {
                        ui.allocate_exact_size(bound_size, egui::Sense::hover());
                    } else {
                        let layout = *ui.layout();
                        let table_gid = i.value();
                        ui.allocate_ui_with_layout(bound_size, layout, |child_ui| {
                            // The state id must be derived from the SAME ui table.show() will
                            // receive: TableState::id is ui.make_persistent_id(salt), so
                            // computing it from the outer ui would address a different slot.
                            let state_id =
                                egui_table::TableState::id(child_ui, egui::IdSalt::new(i));

                            if let Some(epoch) = apply_widths_epoch {
                                if !delegate.inner.interpreter.width_epoch_matches(table_gid, epoch)
                                {
                                    // Seeding TableState does two things at once, and both are
                                    // wanted. egui_table copies col_widths over each column's
                                    // current width before laying out (table.rs:390), so ours
                                    // win; and because it treats a present state as "not new"
                                    // (is_new = state.is_none(), table.rs:384), storing one also
                                    // suppresses the first-show force-autofit that would
                                    // otherwise overwrite them on the very first frame.
                                    let mut st = egui_table::TableState::load(child_ui, state_id)
                                        .unwrap_or_default();
                                    for (idx, wpt) in col_currents.iter().enumerate() {
                                        if *wpt > 0.0 {
                                            // Key must match Column::id_for(i), which is
                                            // egui::Id::new(col_idx) over a usize. Taken from the
                                            // crate rather than from whatever integer is in hand;
                                            // see etable_widths.rs, which asserts the match.
                                            st.col_widths.insert(egui::Id::new(idx), *wpt);
                                        } else {
                                            // 0.0 means autofit: clear any stale dragged width so
                                            // egui_table re-derives the column's width.
                                            st.col_widths.remove(&egui::Id::new(idx));
                                        }
                                    }
                                    st.store(child_ui.ctx(), state_id);
                                    delegate.inner.interpreter.set_width_epoch(table_gid, epoch);
                                }
                            }

                            // Latched wheel: a table in a scrolled page takes only a wheel
                            // gesture that began over it, so the page's own scrolling runs on
                            // past it (etable_scroll.rs).
                            crate::imzero2::etable_scroll::show_latched(
                                child_ui,
                                egui::Id::new(("etable", table_gid)),
                                |ui| table.show(ui, &mut delegate),
                            );

                            if apply_widths_epoch.is_some() {
                                // Read back AFTER show: this is the width egui_table settled on
                                // once it had reconciled stored state, the user's drag, and its
                                // own grow-to-fit pass.
                                let after = egui_table::TableState::load(child_ui, state_id);
                                let interp = &mut delegate.inner.interpreter;
                                interp.r25_et_colwidth_ids.push(table_gid);
                                interp.r25_et_colwidth_counts.push(col_currents.len() as u64);
                                for (idx, fallback) in col_currents.iter().enumerate() {
                                    let wpt = after
                                        .as_ref()
                                        .and_then(|st| {
                                            st.col_widths.get(&egui::Id::new(idx)).copied()
                                        })
                                        .unwrap_or(*fallback);
                                    interp.r25_et_colwidth_values.push(wpt);
                                }
                            }
                        });
                    }
                } else {
                    self.et_columns.clear();
                    self.et_header_texts.clear();
                    self.et_row_heights.clear();
                    self.io.skip_deferred_block_map_u64_u32()?;
                    self.io.skip_deferred_block_map_u32_u32()?;
                    self.io.skip_deferred_block_map_u64()?;
                    self.io.skip_deferred_block_map_u32()?;
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::EndRow => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::EndRow");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:137 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().end_row();
                }
            }
            FuncProcId::EtColumn => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::EtColumn");
                // arguments
                let mut current_width = self.io.read_plain_f32()?;
                // construct

                let mut w = egui_table::Column::new(current_width);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(EtColumnBuilderMethodId::from_repr)?;
                    match m {
                        EtColumnBuilderMethodId::Build => {
                            break;
                        }
                        EtColumnBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EtColumnBuilderMethodId::Resizable");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table2.go:44 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEtRegistered(...)
                            w = w.resizable(val);
                        }
                        EtColumnBuilderMethodId::RangeMinMax => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match EtColumnBuilderMethodId::RangeMinMax");
                            let mut min = self.io.read_plain_f32()?;
                            let mut max = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table2.go:46 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEtRegistered(...)
                            w = w.range(egui::Rangef::new(min, max));
                        }
                        EtColumnBuilderMethodId::AutoSizeThisFrame => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match EtColumnBuilderMethodId::AutoSizeThisFrame"
                            );
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table2.go:48 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEtRegistered(...)
                            w = w.auto_size_this_frame(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_table2.go:51 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEtRegistered(...)
                self.et_columns.push(w);
            }
            FuncProcId::EtHeaderText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::EtHeaderText");
                // arguments
                let mut text = self.io.read_plain_s()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.et_header_texts.push(text);
            }
            FuncProcId::EtRowHeight => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::EtRowHeight");
                // arguments
                let mut height = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.et_row_heights.push(height);
            }
            FuncProcId::ExportSvg => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ExportSvg");
                // arguments
                let mut path = self.io.read_plain_s()?;
                let mut embed_fonts = self.io.read_plain_b()?;
                let mut bg_rgba = self.io.read_plain_u32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    let bg = if (bg_rgba & 0xff) == 0 {
                        None
                    } else {
                        Some(egui::Color32::from_rgba_unmultiplied(
                            ((bg_rgba >> 24) & 0xff) as u8,
                            ((bg_rgba >> 16) & 0xff) as u8,
                            ((bg_rgba >> 8) & 0xff) as u8,
                            (bg_rgba & 0xff) as u8,
                        ))
                    };
                    self.export_state.lock().expect("svg_export state poisoned").pending =
                        Some(crate::imzero2::svgexport::ExportRequest {
                            path: std::path::PathBuf::from(path),
                            embed_fonts,
                            scope: crate::imzero2::svgexport::ExportScope::Viewport,
                            bg,
                        });
                }
            }
            FuncProcId::ExportSvgWindow => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ExportSvgWindow");
                // arguments
                let i = self.read_id()?;
                let mut path = self.io.read_plain_s()?;
                let mut embed_fonts = self.io.read_plain_b()?;
                let mut mode = self.io.read_plain_u8()?;
                let mut bg_rgba = self.io.read_plain_u32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_specials.go:173 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                    let window_mode = if mode == 1 {
                        crate::imzero2::svgexport::WindowMode::ContentOnly
                    } else {
                        crate::imzero2::svgexport::WindowMode::Faithful
                    };
                    let bg = if (bg_rgba & 0xff) == 0 {
                        None
                    } else {
                        Some(egui::Color32::from_rgba_unmultiplied(
                            ((bg_rgba >> 24) & 0xff) as u8,
                            ((bg_rgba >> 16) & 0xff) as u8,
                            ((bg_rgba >> 8) & 0xff) as u8,
                            (bg_rgba & 0xff) as u8,
                        ))
                    };
                    self.export_state.lock().expect("svg_export state poisoned").pending =
                        Some(crate::imzero2::svgexport::ExportRequest {
                            path: std::path::PathBuf::from(path),
                            embed_fonts,
                            scope: crate::imzero2::svgexport::ExportScope::Window {
                                id: i,
                                mode: window_mode,
                            },
                            bg,
                        });
                }
            }
            FuncProcId::FetchCaptureResult => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchCaptureResult");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:44 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    self.write_capture_result()?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchCommandEnterPressed => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchCommandEnterPressed");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:522 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let shift = c.input_mut(|i| {
                        i.consume_key(
                            egui::Modifiers::COMMAND | egui::Modifiers::SHIFT,
                            egui::Key::Enter,
                        )
                    });
                    let plain =
                        c.input_mut(|i| i.consume_key(egui::Modifiers::COMMAND, egui::Key::Enter));
                    self.io.write_plain_b(plain)?;
                    self.io.write_plain_b(shift)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchF1KeyPressed => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchF1KeyPressed");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:367 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let pressed =
                        c.input_mut(|i| i.consume_key(egui::Modifiers::NONE, egui::Key::F1));
                    self.io.write_plain_b(pressed)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchF2KeyPressed => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchF2KeyPressed");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:388 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let pressed =
                        c.input_mut(|i| i.consume_key(egui::Modifiers::NONE, egui::Key::F2));
                    self.io.write_plain_b(pressed)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchF8KeyPressed => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchF8KeyPressed");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:403 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let pressed =
                        c.input_mut(|i| i.consume_key(egui::Modifiers::NONE, egui::Key::F8));
                    self.io.write_plain_b(pressed)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchFrameMetrics => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchFrameMetrics");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:140 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    self.io.write_plain_u64(self.last_interpret_us as u64)?;
                    self.io.write_plain_u64(self.last_pass_nr)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchPaintBudget => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchPaintBudget");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:158 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    self.io.write_plain_u64(self.last_paint_vertices)?;
                    self.io.write_plain_u64(self.paint_vertex_budget)?;
                    self.io.write_plain_u32(self.last_paint_skipped)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchPixelsPerPoint => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchPixelsPerPoint");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:558 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    self.io.write_plain_f32(c.pixels_per_point())?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR10 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR10");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:123 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    self.io
                        .write_plain_u64h(self.r10_true_ids.len(), self.r10_true_ids.drain(..))?;
                    self.io
                        .write_plain_u64h(self.r10_false_ids.len(), self.r10_false_ids.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR16ScrollDelta => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR16ScrollDelta");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:183 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let d = c.input(|i| i.smooth_scroll_delta);
                    self.io.write_plain_f32(d.x)?;
                    self.io.write_plain_f32(d.y)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR17Modifiers => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR17Modifiers");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:199 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let m = c.input(|i| i.modifiers);
                    self.io.write_plain_b(m.alt)?;
                    self.io.write_plain_b(m.ctrl)?;
                    self.io.write_plain_b(m.shift)?;
                    self.io.write_plain_b(m.mac_cmd)?;
                    self.io.write_plain_b(m.command)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR19ZoomDelta => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR19ZoomDelta");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:221 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let z = c.input(|i| i.zoom_delta());
                    self.io.write_plain_f32(z)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR20Pointer => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR20Pointer");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:338 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let pos = c.input(|i| i.pointer.latest_pos());
                    let (px, py, valid) = match pos {
                        Some(p) => (p.x, p.y, true),
                        None => (f32::NAN, f32::NAN, false),
                    };
                    self.io.write_plain_f32(px)?;
                    self.io.write_plain_f32(py)?;
                    self.io.write_plain_b(valid)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR21UiRects => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR21UiRects");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:237 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r21_ui_rect_seqs.len();
                    debug_assert_eq!(len, self.r21_ui_rect_min_x.len());
                    debug_assert_eq!(len, self.r21_ui_rect_min_y.len());
                    debug_assert_eq!(len, self.r21_ui_rect_max_x.len());
                    debug_assert_eq!(len, self.r21_ui_rect_max_y.len());
                    self.io.write_plain_u64h(len, self.r21_ui_rect_seqs.drain(..))?;
                    self.io.write_plain_f32h(len, self.r21_ui_rect_min_x.drain(..))?;
                    self.io.write_plain_f32h(len, self.r21_ui_rect_min_y.drain(..))?;
                    self.io.write_plain_f32h(len, self.r21_ui_rect_max_x.drain(..))?;
                    self.io.write_plain_f32h(len, self.r21_ui_rect_max_y.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR22StarvedTextures => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR22StarvedTextures");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:321 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r22_starved_texture_ids.len();
                    self.io.write_plain_u64h(len, self.r22_starved_texture_ids.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR23CanvasWheel => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR23CanvasWheel");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:420 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r23_canvas_wheel_ids.len();
                    debug_assert_eq!(len, self.r23_canvas_wheel_scroll_x.len());
                    debug_assert_eq!(len, self.r23_canvas_wheel_scroll_y.len());
                    debug_assert_eq!(len, self.r23_canvas_wheel_zoom.len());
                    debug_assert_eq!(len, self.r23_canvas_wheel_hover_x.len());
                    debug_assert_eq!(len, self.r23_canvas_wheel_hover_y.len());
                    self.io.write_plain_u64h(len, self.r23_canvas_wheel_ids.drain(..))?;
                    self.io.write_plain_f32h(len, self.r23_canvas_wheel_scroll_x.drain(..))?;
                    self.io.write_plain_f32h(len, self.r23_canvas_wheel_scroll_y.drain(..))?;
                    self.io.write_plain_f32h(len, self.r23_canvas_wheel_zoom.drain(..))?;
                    self.io.write_plain_f32h(len, self.r23_canvas_wheel_hover_x.drain(..))?;
                    self.io.write_plain_f32h(len, self.r23_canvas_wheel_hover_y.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR24CanvasPointers => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR24CanvasPointers");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:452 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r24_canvas_pointer_ids.len();
                    debug_assert_eq!(len, self.r24_canvas_pointer_origin_x.len());
                    debug_assert_eq!(len, self.r24_canvas_pointer_origin_y.len());
                    debug_assert_eq!(len, self.r24_canvas_pointer_pos_x.len());
                    debug_assert_eq!(len, self.r24_canvas_pointer_pos_y.len());
                    debug_assert_eq!(len, self.r24_canvas_pointer_mods.len());
                    self.io.write_plain_u64h(len, self.r24_canvas_pointer_ids.drain(..))?;
                    self.io.write_plain_f32h(len, self.r24_canvas_pointer_origin_x.drain(..))?;
                    self.io.write_plain_f32h(len, self.r24_canvas_pointer_origin_y.drain(..))?;
                    self.io.write_plain_f32h(len, self.r24_canvas_pointer_pos_x.drain(..))?;
                    self.io.write_plain_f32h(len, self.r24_canvas_pointer_pos_y.drain(..))?;
                    self.io.write_plain_u8h(len, self.r24_canvas_pointer_mods.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR25EtColWidths => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR25EtColWidths");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:109 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r25_et_colwidth_ids.len();
                    let vlen = self.r25_et_colwidth_values.len();
                    self.io.write_plain_u64h(len, self.r25_et_colwidth_ids.drain(..))?;
                    self.io.write_plain_u64h(len, self.r25_et_colwidth_counts.drain(..))?;
                    self.io.write_plain_f32h(vlen, self.r25_et_colwidth_values.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR26KeyCaptures => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR26KeyCaptures");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_keys.go:154 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsKeysFetchers(...)

                    let len = self.r26_key_capture_ids.len();
                    debug_assert_eq!(len, self.r26_key_capture_codes.len());
                    debug_assert_eq!(len, self.r26_key_capture_mods.len());
                    debug_assert_eq!(len, self.r26_key_capture_edges.len());
                    self.io.write_plain_u64h(len, self.r26_key_capture_ids.drain(..))?;
                    self.io.write_plain_u8h(len, self.r26_key_capture_codes.drain(..))?;
                    self.io.write_plain_u8h(len, self.r26_key_capture_mods.drain(..))?;
                    self.io.write_plain_u8h(len, self.r26_key_capture_edges.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR27Windows => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR27Windows");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:268 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r27_windows.len();
                    let order: Vec<egui::Id> = c.memory(|m| m.layer_ids().map(|l| l.id).collect());
                    let z: Vec<u32> = self
                        .r27_windows
                        .iter()
                        .map(|r| {
                            order
                                .iter()
                                .rposition(|id| id.value() == r.id)
                                .map_or(0, |p| p as u32 + 1)
                        })
                        .collect();
                    self.io.write_plain_u64h(len, self.r27_windows.iter().map(|r| r.id))?;
                    self.io.write_plain_f32h(len, self.r27_windows.iter().map(|r| r.rect.min.x))?;
                    self.io.write_plain_f32h(len, self.r27_windows.iter().map(|r| r.rect.min.y))?;
                    self.io.write_plain_f32h(len, self.r27_windows.iter().map(|r| r.rect.max.x))?;
                    self.io.write_plain_f32h(len, self.r27_windows.iter().map(|r| r.rect.max.y))?;
                    self.io.write_plain_u32h(len, z)?;
                    self.io.write_plain_u8h(
                        len,
                        self.r27_windows.iter().map(|r| u8::from(r.collapsed)),
                    )?;
                    self.io.write_plain_f32h(len, self.r27_windows.iter().map(|r| r.need.x))?;
                    self.io.write_plain_f32h(len, self.r27_windows.iter().map(|r| r.need.y))?;
                    self.r27_windows.clear();
                    let w = self.r27_work_rect;
                    self.io.write_plain_f32(w.min.x)?;
                    self.io.write_plain_f32(w.min.y)?;
                    self.io.write_plain_f32(w.max.x)?;
                    self.io.write_plain_f32(w.max.y)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR28TextRects => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR28TextRects");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:482 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r28_text_rect_ids.len();
                    debug_assert_eq!(len * 16, self.r28_text_rect_vals.len());
                    debug_assert_eq!(len, self.r28_text_rect_rows.len());
                    debug_assert_eq!(len, self.r28_text_rect_row_counts.len());
                    self.io.write_plain_u64h(len, self.r28_text_rect_ids.drain(..))?;
                    self.io.write_plain_f32h(len * 16, self.r28_text_rect_vals.drain(..))?;
                    self.io.write_plain_u32h(len, self.r28_text_rect_rows.drain(..))?;
                    self.io.write_plain_u32h(len, self.r28_text_rect_row_counts.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR29Console => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR29Console");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_console.go:99 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsConsole(...)

                    let len = self.r29_console_ids.len();
                    debug_assert_eq!(len, self.r29_console_kinds.len());
                    debug_assert_eq!(len, self.r29_console_lens.len());
                    self.io.write_plain_u64h(len, self.r29_console_ids.drain(..))?;
                    self.io.write_plain_u8h(len, self.r29_console_kinds.drain(..))?;
                    self.io.write_plain_u32h(len, self.r29_console_lens.drain(..))?;
                    self.io.write_plain_u8_slice(&self.r29_console_data)?;
                    self.r29_console_data.clear();
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR33InputAreas => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR33InputAreas");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_inputarea.go:54 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsInputArea(...)

                    let rows = self.input_areas.take_rows();
                    let len = rows.len();
                    let data: Vec<u8> =
                        rows.iter().flat_map(|r| r.payload.iter().copied()).collect();
                    self.io.write_plain_u64h(len, rows.iter().map(|r| r.id))?;
                    self.io.write_plain_u8h(len, rows.iter().map(|r| r.kind))?;
                    self.io.write_plain_u32h(len, rows.iter().map(|r| r.payload.len() as u32))?;
                    self.io.write_plain_u8_slice(&data)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR7 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR7");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:58 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r7_ids.len();
                    self.io.write_plain_u64h(len, self.r7_ids.drain(..))?;
                    self.io.write_plain_u32h(len, self.r7_responses.drain(..).map(|c| c.bits()))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR9EtPrefetch => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR9EtPrefetch");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:92 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r9_et_prefetch_ids.len();
                    self.io.write_plain_u64h(len, self.r9_et_prefetch_ids.drain(..))?;
                    self.io.write_plain_u64h(len * 5, self.r9_et_prefetch_values.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR9F64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR9F64");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:76 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r9_f64_ids.len();
                    self.io.write_plain_u64h(len, self.r9_f64_ids.drain(..))?;
                    self.io.write_plain_f64h(len, self.r9_f64_values.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR9I64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR9I64");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:76 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r9_i64_ids.len();
                    self.io.write_plain_u64h(len, self.r9_i64_ids.drain(..))?;
                    self.io.write_plain_i64h(len, self.r9_i64_values.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR9S => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR9S");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:76 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r9_s_ids.len();
                    self.io.write_plain_u64h(len, self.r9_s_ids.drain(..))?;
                    self.io.write_plain_sh(len, self.r9_s_values.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchR9U64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchR9U64");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:76 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.r9_u64_ids.len();
                    self.io.write_plain_u64h(len, self.r9_u64_ids.drain(..))?;
                    self.io.write_plain_u64h(len, self.r9_u64_values.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchShellChords => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchShellChords");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:546 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let chords = std::mem::take(&mut self.shell_chords);
                    self.io.write_plain_u64(chords)?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchVideoCapabilities => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchVideoCapabilities");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:20 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.video_cap_ids.len();
                    self.io.write_plain_u64h(len, self.video_cap_ids.drain(..))?;
                    self.io.write_plain_u32h(len, self.video_cap_flags.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::FetchVideoStreamInfo => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::FetchVideoStreamInfo");
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_fetchers.go:32 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsFetcher(...)

                    let len = self.video_stream_info.len();
                    self.io.write_plain_u64h(len, self.video_stream_info.drain(..))?;
                    self.io.flush()?;
                }
            }
            FuncProcId::Frame => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Frame");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = egui::Frame::new();
                let mut on_line = false;
                let mut sense_click = false;
                let mut sense_drag = false;
                let mut hover_cursor_pointer = false;
                let mut focusable = false;
                let mut capture_keys_mask: u64 = 0;
                let mut capture_chord_mask: u64 = 0;
                let mut capture_chord_mods: u8 = 0;
                let mut capture_key_edges = false;
                let mut edge_bar_left: Option<(f32, egui::Color32)> = None;
                let mut fill_bar_left: Option<(f32, egui::Color32)> = None;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(FrameBuilderMethodId::from_repr)?;
                    match m {
                        FrameBuilderMethodId::Build => {
                            break;
                        }
                        FrameBuilderMethodId::InnerMargin => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::InnerMargin");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.inner_margin(val);
                        }
                        FrameBuilderMethodId::OuterMargin => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::OuterMargin");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.outer_margin(val);
                        }
                        FrameBuilderMethodId::CornerRadius => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::CornerRadius");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.corner_radius(val);
                        }
                        FrameBuilderMethodId::InnerMarginSides => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::InnerMarginSides");
                            let mut left = self.io.read_plain_f32()?;
                            let mut right = self.io.read_plain_f32()?;
                            let mut top = self.io.read_plain_f32()?;
                            let mut bottom = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:328 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.inner_margin(egui::Margin {
                                left: left as i8,
                                right: right as i8,
                                top: top as i8,
                                bottom: bottom as i8,
                            });
                        }
                        FrameBuilderMethodId::OuterMarginSides => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::OuterMarginSides");
                            let mut left = self.io.read_plain_f32()?;
                            let mut right = self.io.read_plain_f32()?;
                            let mut top = self.io.read_plain_f32()?;
                            let mut bottom = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:330 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.outer_margin(egui::Margin {
                                left: left as i8,
                                right: right as i8,
                                top: top as i8,
                                bottom: bottom as i8,
                            });
                        }
                        FrameBuilderMethodId::CornerRadiusSides => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::CornerRadiusSides");
                            let mut nw = self.io.read_plain_u8()?;
                            let mut ne = self.io.read_plain_u8()?;
                            let mut sw = self.io.read_plain_u8()?;
                            let mut se = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_blocks.go:333 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.corner_radius(egui::CornerRadius { nw, ne, sw, se });
                        }
                        FrameBuilderMethodId::Fill => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::Fill");

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_blocks.go:336 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.fill(col);
                        }
                        FrameBuilderMethodId::Stroke => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::Stroke");
                            let mut width = self.io.read_plain_f32()?;

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_blocks.go:338 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.stroke(egui::Stroke::new(width, col));
                        }
                        FrameBuilderMethodId::Shadow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::Shadow");
                            let mut offset_x = self.io.read_plain_f32()?;
                            let mut offset_y = self.io.read_plain_f32()?;
                            let mut blur = self.io.read_plain_u8()?;
                            let mut spread = self.io.read_plain_u8()?;

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_blocks.go:341 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.shadow(egui::Shadow {
                                offset: [offset_x as i8, offset_y as i8],
                                blur,
                                spread,
                                color: col,
                            });
                        }
                        FrameBuilderMethodId::MultiplyWithOpacity => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match FrameBuilderMethodId::MultiplyWithOpacity"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.multiply_with_opacity(val);
                        }
                        FrameBuilderMethodId::SenseClick => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::SenseClick");
                            sense_click = true;
                        }
                        FrameBuilderMethodId::SenseDrag => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::SenseDrag");
                            sense_drag = true;
                        }
                        FrameBuilderMethodId::Focusable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::Focusable");
                            focusable = true;
                        }
                        FrameBuilderMethodId::CaptureKeys => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::CaptureKeys");
                            let mut mask = self.io.read_plain_u64()?;
                            capture_keys_mask = mask;
                        }
                        FrameBuilderMethodId::CaptureKeyChords => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::CaptureKeyChords");
                            let mut mask = self.io.read_plain_u64()?;
                            let mut mods = self.io.read_plain_u8()?;
                            capture_chord_mask = mask;
                            capture_chord_mods = mods;
                        }
                        FrameBuilderMethodId::CaptureKeyEdges => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::CaptureKeyEdges");
                            capture_key_edges = true;
                        }
                        FrameBuilderMethodId::HoverCursorPointer => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match FrameBuilderMethodId::HoverCursorPointer"
                            );
                            hover_cursor_pointer = true;
                        }
                        FrameBuilderMethodId::EdgeBarLeft => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::EdgeBarLeft");
                            let mut width = self.io.read_plain_f32()?;

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            edge_bar_left = Some((width, col));
                        }
                        FrameBuilderMethodId::FillBarLeft => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::FillBarLeft");
                            let mut width = self.io.read_plain_f32()?;

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            fill_bar_left = Some((width, col));
                        }
                        FrameBuilderMethodId::OnLine => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::OnLine");
                            on_line = true;
                        }
                        FrameBuilderMethodId::PresetGroup => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::PresetGroup");
                            // generating location: egui2_definition_d_blocks.go:426 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::group(c.style_of(c.theme()).as_ref());
                        }
                        FrameBuilderMethodId::PresetWindow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::PresetWindow");
                            // generating location: egui2_definition_d_blocks.go:428 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::window(c.style_of(c.theme()).as_ref());
                        }
                        FrameBuilderMethodId::PresetPopup => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::PresetPopup");
                            // generating location: egui2_definition_d_blocks.go:430 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::popup(c.style_of(c.theme()).as_ref());
                        }
                        FrameBuilderMethodId::PresetMenu => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::PresetMenu");
                            // generating location: egui2_definition_d_blocks.go:432 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::menu(c.style_of(c.theme()).as_ref());
                        }
                        FrameBuilderMethodId::PresetCanvas => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::PresetCanvas");
                            // generating location: egui2_definition_d_blocks.go:434 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::canvas(c.style_of(c.theme()).as_ref());
                        }
                        FrameBuilderMethodId::PresetDarkCanvas => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match FrameBuilderMethodId::PresetDarkCanvas");
                            // generating location: egui2_definition_d_blocks.go:436 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::dark_canvas(c.style_of(c.theme()).as_ref());
                        }
                        FrameBuilderMethodId::PresetSideTopPanel => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match FrameBuilderMethodId::PresetSideTopPanel"
                            );
                            // generating location: egui2_definition_d_blocks.go:438 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::side_top_panel(c.style_of(c.theme()).as_ref());
                        }
                        FrameBuilderMethodId::PresetCentralPanel => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match FrameBuilderMethodId::PresetCentralPanel"
                            );
                            // generating location: egui2_definition_d_blocks.go:440 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = egui::Frame::central_panel(c.style_of(c.theme()).as_ref());
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:446 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let frame_outer_margin = w.outer_margin;
                    let frame_corner_radius = w.corner_radius;
                    let mut fill_bar_slot: Option<egui::layers::ShapeIdx> = None;
                    let body = |ui: &mut egui::Ui| {
                        if fill_bar_left.is_some() {
                            fill_bar_slot = Some(ui.painter().add(egui::Shape::Noop));
                        }
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    };
                    let r2 = if on_line {
                        imzero2_egui::style::row::show_on_line(
                            ui,
                            egui::Id::new(i.value()),
                            w,
                            body,
                        )
                    } else {
                        w.show(ui, body)
                    };
                    if let (Some((bar_width, bar_col)), Some(slot)) = (fill_bar_left, fill_bar_slot)
                    {
                        let r = r2.response.rect - frame_outer_margin;
                        let w = bar_width.clamp(0.0, r.width().max(0.0));
                        if w > 0.0 {
                            let bar =
                                egui::Rect::from_min_max(r.min, egui::pos2(r.min.x + w, r.max.y));
                            let cr = egui::CornerRadius {
                                nw: frame_corner_radius.nw,
                                sw: frame_corner_radius.sw,
                                ne: 0,
                                se: 0,
                            };
                            ui.painter().set(slot, egui::Shape::rect_filled(bar, cr, bar_col));
                        }
                    }
                    if let Some((bar_width, bar_col)) = edge_bar_left {
                        // The response rect carries the outer margin; the bar
                        // goes where the stroke would, inside it.
                        let r = r2.response.rect - frame_outer_margin;
                        let bar = egui::Rect::from_min_max(
                            r.min,
                            egui::pos2(r.min.x + bar_width, r.max.y),
                        );
                        let cr = egui::CornerRadius {
                            nw: frame_corner_radius.nw,
                            sw: frame_corner_radius.sw,
                            ne: 0,
                            se: 0,
                        };
                        ui.painter().rect_filled(bar, cr, bar_col);
                    }
                    let mut resp2 = ResponseFlags::empty();
                    if sense_click || sense_drag {
                        let mut sense = egui::Sense::hover();
                        if sense_click {
                            sense = sense | egui::Sense::click();
                        }
                        if sense_drag {
                            sense = sense | egui::Sense::drag();
                        }
                        let response = ui.interact(
                            r2.response.rect,
                            egui::Id::new(i.value()).with("sense"),
                            sense,
                        );
                        let response = if hover_cursor_pointer {
                            response.on_hover_cursor(egui::CursorIcon::PointingHand)
                        } else {
                            response
                        };
                        resp2.populate(&response);
                    } else {
                        resp2.populate(&r2.response);
                    }
                    // ADR-0177 SD8: the focus registration is its own
                    // interact, after the body, so it sits ABOVE the content
                    // in hit-test order and a click anywhere in the Frame
                    // reaches it. request_focus on click rather than relying
                    // on egui to focus clickables, so the behaviour does not
                    // depend on what the sense flags happen to say.
                    //
                    // The id expression MUST match focusIdExpr() in
                    // egui2_definition_d_keys.go — requestFocus asks for
                    // exactly this id, and a mismatch is silent (SD7).
                    if focusable || capture_keys_mask != 0 || capture_chord_mask != 0 {
                        // click() only when the caller asked to be
                        // focusable: that sense makes this overlay eat
                        // clicks meant for the body. A capture-only Frame
                        // still needs egui to KNOW the id, so it registers
                        // with FOCUSABLE alone and stays out of the way.
                        let focus_sense = if focusable {
                            egui::Sense::click()
                        } else {
                            egui::Sense::FOCUSABLE
                        };
                        let fr = ui.interact(
                            r2.response.rect,
                            egui::Id::new(i.value()).with("imzero-focus"),
                            focus_sense,
                        );
                        if fr.clicked() {
                            fr.request_focus();
                        }
                        if fr.has_focus() {
                            resp2 |= ResponseFlags::HAS_FOCUS;
                        }
                        if fr.gained_focus() {
                            resp2 |= ResponseFlags::GAINED_FOCUS;
                        }
                        if fr.lost_focus() {
                            resp2 |= ResponseFlags::LOST_FOCUS;
                        }
                        if (capture_keys_mask != 0 || capture_chord_mask != 0) && fr.has_focus() {
                            // Consuming the event is NOT enough on its own, and this is the part that
                            // is easy to get wrong: egui latches its focus-navigation direction in
                            // Focus::begin_pass, from the RAW input, before any widget runs. By the
                            // time this apply code removes an arrow key from the queue, egui has
                            // already decided to move focus at end_pass, so the widget would capture
                            // one keypress and immediately lose focus — capturing exactly once and
                            // then appearing dead.
                            //
                            // The filter is egui's own mechanism for this, and it takes the same
                            // declaration SD3 already makes: a mask naming the vertical arrows means
                            // "they act on me", which is precisely what vertical_arrows encodes. So the
                            // filter is DERIVED from the mask rather than being a second thing to keep
                            // in sync — a widget that captures ↑/↓ keeps focus on them, and one that
                            // does not still Tabs and arrows away normally.
                            //
                            // set_focus_lock_filter requires focus to have been held since last frame,
                            // so the filter takes effect on the second frame of focus. The first
                            // keypress in the same frame focus arrives can still navigate; egui's own
                            // TextEdit has the same edge and it has not been worth more machinery.
                            ui.memory_mut(|m| {
                                m.set_focus_lock_filter(
                                    fr.id,
                                    egui::EventFilter {
                                        tab: (capture_keys_mask & (1u64 << 12)) != 0,
                                        horizontal_arrows: (capture_keys_mask
                                            & ((1u64 << 3) | (1u64 << 4)))
                                            != 0,
                                        vertical_arrows: (capture_keys_mask
                                            & ((1u64 << 1) | (1u64 << 2)))
                                            != 0,
                                        escape: (capture_keys_mask & (1u64 << 11)) != 0,
                                    },
                                )
                            });
                            self.capture_keys_from_ctx(
                                ui.ctx(),
                                i.value(),
                                capture_keys_mask,
                                capture_chord_mask,
                                capture_chord_mods,
                                capture_key_edges,
                            );
                        }
                    }
                    self.r7_push(i.value(), resp2);
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::Grid => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Grid");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1183 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Grid::new(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(GridBuilderMethodId::from_repr)?;
                    match m {
                        GridBuilderMethodId::Build => {
                            break;
                        }
                        GridBuilderMethodId::NumColumns => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match GridBuilderMethodId::NumColumns");
                            let mut val = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_blocks.go:1171 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.num_columns(val as usize);
                        }
                        GridBuilderMethodId::Striped => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match GridBuilderMethodId::Striped");
                            let mut val = self.io.read_plain_b()?;
                            w = w.striped(val);
                        }
                        GridBuilderMethodId::MinColWidth => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match GridBuilderMethodId::MinColWidth");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.min_col_width(val);
                        }
                        GridBuilderMethodId::MinRowHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match GridBuilderMethodId::MinRowHeight");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.min_row_height(val);
                        }
                        GridBuilderMethodId::MaxColWidth => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match GridBuilderMethodId::MaxColWidth");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_col_width(val);
                        }
                        GridBuilderMethodId::StartRow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match GridBuilderMethodId::StartRow");
                            let mut val = self.io.read_plain_u64()?;
                            // generating location: egui2_definition_d_blocks.go:1176 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.start_row(val as usize);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1159 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    imzero2_egui::style::row::with_own_height(u.as_mut().unwrap(), |ui| {
                        w.show(ui, |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        });
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::Group => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Group");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:866 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().group(|ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::GuiZoomZoomMenuButtons => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::GuiZoomZoomMenuButtons");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:76 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                if u.is_some() {
                    egui::gui_zoom::zoom_menu_buttons(u.as_mut().unwrap());
                }
            }
            FuncProcId::Horizontal => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Horizontal");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:657 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    imzero2_egui::style::row::with_control_height(u.as_mut().unwrap(), |ui| {
                        ui.horizontal(|ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        });
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::HorizontalCentered => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::HorizontalCentered");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:694 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().horizontal_centered(|ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::HorizontalLeftToRight => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::HorizontalLeftToRight");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:677 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    imzero2_egui::style::row::with_control_height(u.as_mut().unwrap(), |ui| {
                        let initial = egui::vec2(
                            ui.available_size_before_wrap().x,
                            ui.spacing().interact_size.y,
                        );
                        ui.allocate_ui_with_layout(
                            initial,
                            egui::Layout::left_to_right(egui::Align::Center),
                            |ui| {
                                let _ = self.interpret_outer_logged(c, &mut Some(ui));
                            },
                        );
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::HorizontalTop => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::HorizontalTop");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:708 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().horizontal_top(|ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::HorizontalWrapped => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::HorizontalWrapped");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:722 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    imzero2_egui::style::row::with_control_height(u.as_mut().unwrap(), |ui| {
                        ui.horizontal_wrapped(|ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        });
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::HoverText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::HoverText");
                // arguments
                let mut text = self.io.read_plain_s()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1204 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let scope_resp = imzero2_egui::style::row::scope(ui, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    })
                    .response;
                    let hover_resp = ui.interact(
                        scope_resp.rect,
                        scope_resp.id.with("imzero2_hover_text"),
                        egui::Sense::hover(),
                    );
                    let _ = hover_resp.on_hover_text(text);
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::HoverUi => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::HoverUi");
                // arguments
                // construct
                // apply
                // generating location: egui2_definition_d_blocks.go:1337 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let mut tip_blocks = self.io.read_deferred_block_map_u32()?;
                    let mut target_blocks = self.io.read_deferred_block_map_u32()?;
                    let tip = tip_blocks.drain().next().map(|(_, v)| v);
                    let target = target_blocks.drain().next().map(|(_, v)| v);
                    let ui = u.as_mut().unwrap();
                    let scope_resp = imzero2_egui::style::row::scope(ui, |ui| {
                        if let Some(block) = &target {
                            let _ = self.replay_deferred_block_logged(c, ui, block);
                        }
                    })
                    .response;
                    let hover_resp = ui.interact(
                        scope_resp.rect,
                        scope_resp.id.with("imzero2_hover_ui"),
                        egui::Sense::hover(),
                    );
                    if let Some(block) = tip {
                        let ctx_cloned = hover_resp.ctx.clone();
                        let _ = hover_resp.on_hover_ui(|ui| {
                            // As wide as it may be, not as it was in the last
                            // frame: egui's on_hover_text does the same.
                            ui.set_max_width(ui.spacing().tooltip_width);
                            let _ = self.replay_deferred_block_logged(&ctx_cloned, ui, &block);
                        });
                    }
                } else {
                    self.io.skip_deferred_block_map_u32()?;
                    self.io.skip_deferred_block_map_u32()?;
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::Hyperlink => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Hyperlink");
                // arguments
                let mut url = self.io.read_plain_s()?;
                // construct

                let mut w = egui::Hyperlink::from_label_and_url(url.clone(), url.clone());
                // methods
                loop {
                    let (m, _) = self.read_from_repr(HyperlinkBuilderMethodId::from_repr)?;
                    match m {
                        HyperlinkBuilderMethodId::Build => {
                            break;
                        }
                        HyperlinkBuilderMethodId::OpenInNewTab => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match HyperlinkBuilderMethodId::OpenInNewTab");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.open_in_new_tab(enabled);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply

                let resp = self.apply_widget(w, u, f, None);
                if let Some(r) = resp {
                    if let Ok(mut zones) = self.link_zones.lock() {
                        zones.push(crate::imzero2::svgexport::LinkZone {
                            rect: r.rect,
                            url: url.clone(),
                        });
                    }
                }
            }
            FuncProcId::HyperlinkTo => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::HyperlinkTo");
                // arguments
                let mut label = self.io.read_plain_s()?;
                let mut url = self.io.read_plain_s()?;
                // construct

                let mut w = egui::Hyperlink::from_label_and_url(label, url.clone());
                // methods
                loop {
                    let (m, _) = self.read_from_repr(HyperlinkToBuilderMethodId::from_repr)?;
                    match m {
                        HyperlinkToBuilderMethodId::Build => {
                            break;
                        }
                        HyperlinkToBuilderMethodId::OpenInNewTab => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match HyperlinkToBuilderMethodId::OpenInNewTab"
                            );
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.open_in_new_tab(enabled);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply

                let resp = self.apply_widget(w, u, f, None);
                if let Some(r) = resp {
                    if let Ok(mut zones) = self.link_zones.lock() {
                        zones.push(crate::imzero2::svgexport::LinkZone {
                            rect: r.rect,
                            url: url.clone(),
                        });
                    }
                }
            }
            FuncProcId::Image => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Image");
                // arguments
                let i = self.read_id()?;
                let mut width_px = self.io.read_plain_u32()?;
                let mut height_px = self.io.read_plain_u32()?;
                let mut content_version = self.io.read_plain_u64()?;
                let mut fit = self.io.read_plain_u8()?;
                let mut fixed_w = self.io.read_plain_u32()?;
                let mut fixed_h = self.io.read_plain_u32()?;
                let mut filter = self.io.read_plain_u8()?;
                let mut tint_rgba = self.io.read_plain_u32()?;
                let mut pixels = self.io.read_plain_u32h()?;
                // construct

                let mut w = 0u8;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_image.go:71 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsImage(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let (resp, hover_rc, starved) = self.image_cache.show(
                        ui,
                        c,
                        i.value(),
                        width_px,
                        height_px,
                        content_version,
                        fit,
                        fixed_w,
                        fixed_h,
                        filter,
                        tint_rgba,
                        &pixels,
                    );
                    if starved {
                        // Interpreted with no pixels and no cache entry — report so the
                        // Go-side sender re-arms and re-ships (fetchR22StarvedTextures).
                        self.r22_starved_texture_ids.push(i.value());
                    }
                    if self.r8_response_flags_filter.match_response_any(&resp) {
                        let mut res = ResponseFlags::empty();
                        res.populate(&resp);
                        self.r7_push(i.value(), res);
                    }
                    self.r9_u64_push(i.value(), hover_rc);
                }
            }
            FuncProcId::ImageRelease => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ImageRelease");
                // arguments
                let i = self.read_id()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_image.go:109 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsImage(...)
                self.image_cache.release(i.value());
            }
            FuncProcId::Indent => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Indent");
                // arguments
                let i = self.read_id()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:893 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().indent(i, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::InputArea => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::InputArea");
                // arguments
                let i = self.read_id()?;
                let mut name = self.io.read_plain_s()?;
                let mut cursor = self.io.read_plain_u32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_inputarea.go:37 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsInputArea(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let rect = ui
                        .scope(|ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        })
                        .response
                        .rect;
                    self.input_areas.show(ui, i.value(), &name, rect, cursor);
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::Label => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Label");
                // arguments
                let mut text = self.io.read_plain_s()?;
                // construct

                let mut w = egui::Label::new(text);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(LabelBuilderMethodId::from_repr)?;
                    match m {
                        LabelBuilderMethodId::Build => {
                            break;
                        }
                        LabelBuilderMethodId::Selectable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelBuilderMethodId::Selectable");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:314 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.selectable(val);
                        }
                        LabelBuilderMethodId::Wrap => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelBuilderMethodId::Wrap");
                            w = w.wrap();
                        }
                        LabelBuilderMethodId::Truncate => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelBuilderMethodId::Truncate");
                            w = w.truncate();
                        }
                        LabelBuilderMethodId::Extend => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelBuilderMethodId::Extend");
                            w = w.extend();
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:24 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, None);
            }
            FuncProcId::LabelAtoms => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::LabelAtoms");
                // arguments

                let atoms = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r0_atoms)
                };
                // construct

                let mut w = {
                    // Flatten atoms into a single LayoutJob so egui's text shaper word-wraps
                    // across style boundaries.
                    let style = c.style_of(c.theme());
                    let mut lj = egui::text::LayoutJob::default();
                    for atom in atoms.into_iter() {
                        if let egui::AtomKind::Text(wt) = atom.kind {
                            ImZeroFffi::<R, W>::append_widget_text_to_layout_job(
                                wt, &style, &mut lj,
                            );
                        }
                    }
                    // A Label whose inline backgrounds (code spans, highlights, tags) are
                    // painted as pills at the design system's chip radius; a job without
                    // one is the plain Label (imzero2_egui::style::pill).
                    imzero2_egui::style::pill::PillLabel::new(lj)
                };
                let mut accessible_name: Option<String> = None;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(LabelAtomsBuilderMethodId::from_repr)?;
                    match m {
                        LabelAtomsBuilderMethodId::Build => {
                            break;
                        }
                        LabelAtomsBuilderMethodId::Selectable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelAtomsBuilderMethodId::Selectable");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:344 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.selectable(val);
                        }
                        LabelAtomsBuilderMethodId::Wrap => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelAtomsBuilderMethodId::Wrap");
                            // generating location: egui2_definition_d_widgets.go:345 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.wrap_mode(egui::TextWrapMode::Wrap);
                        }
                        LabelAtomsBuilderMethodId::Truncate => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelAtomsBuilderMethodId::Truncate");
                            // generating location: egui2_definition_d_widgets.go:346 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.wrap_mode(egui::TextWrapMode::Truncate);
                        }
                        LabelAtomsBuilderMethodId::Extend => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelAtomsBuilderMethodId::Extend");
                            // generating location: egui2_definition_d_widgets.go:347 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.wrap_mode(egui::TextWrapMode::Extend);
                        }
                        LabelAtomsBuilderMethodId::AccessibleName => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match LabelAtomsBuilderMethodId::AccessibleName"
                            );
                            let mut name = self.io.read_plain_s()?;
                            accessible_name = Some(name);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:358 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                if let Some(r) = self.apply_widget(w, u, f, None) {
                    if let Some(name) = accessible_name {
                        r.ctx.accesskit_node_builder(r.id, |b| b.set_value(name));
                    }
                }
            }
            FuncProcId::LabelAtomsLinked => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::LabelAtomsLinked");
                // arguments
                let i = self.read_id()?;
                let mut link_atoms = self.io.read_plain_u32h()?;
                let mut link_urls = self.io.read_plain_sh()?;
                let mut link_open = self.io.read_plain_u8h()?;

                let atoms = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r0_atoms)
                };
                // construct

                let mut w = {
                    // One LayoutJob for the whole paragraph, as labelAtoms builds it; the
                    // sections an atom contributes are mapped to the link it is, if any.
                    let style = c.style_of(c.theme());
                    let mut lj = egui::text::LayoutJob::default();
                    let mut link_of_section: Vec<Option<usize>> = Vec::new();
                    for (atom_index, atom) in (0u32..).zip(atoms) {
                        let link = link_atoms.iter().position(|&a| a == atom_index);
                        let before = lj.sections.len();
                        if let egui::AtomKind::Text(wt) = atom.kind {
                            ImZeroFffi::<R, W>::append_widget_text_to_layout_job(
                                wt, &style, &mut lj,
                            );
                        }
                        for _ in before..lj.sections.len() {
                            link_of_section.push(link);
                        }
                    }
                    imzero2_egui::style::linked::LinkedLabel::new(lj, link_of_section)
                };
                let mut link_tips: Vec<String> = Vec::new();
                // methods
                loop {
                    let (m, _) = self.read_from_repr(LabelAtomsLinkedBuilderMethodId::from_repr)?;
                    match m {
                        LabelAtomsLinkedBuilderMethodId::Build => {
                            break;
                        }
                        LabelAtomsLinkedBuilderMethodId::Selectable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match LabelAtomsLinkedBuilderMethodId::Selectable"
                            );
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:399 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.selectable(val);
                        }
                        LabelAtomsLinkedBuilderMethodId::Wrap => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match LabelAtomsLinkedBuilderMethodId::Wrap");
                            // generating location: egui2_definition_d_widgets.go:400 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.wrap_mode(egui::TextWrapMode::Wrap);
                        }
                        LabelAtomsLinkedBuilderMethodId::SelectionColumn => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match LabelAtomsLinkedBuilderMethodId::SelectionColumn"
                            );
                            // generating location: egui2_definition_d_widgets.go:406 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.selection_column();
                        }
                        LabelAtomsLinkedBuilderMethodId::LinkTips => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match LabelAtomsLinkedBuilderMethodId::LinkTips"
                            );
                            let mut tips = self.io.read_plain_sh()?;
                            link_tips = tips;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:435 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let out = w.show(ui);
                    self.record_response(i.value(), &out.response);
                    if let Some(tip) =
                        out.hovered.and_then(|k| link_tips.get(k)).filter(|t| !t.is_empty())
                    {
                        let _ = out.response.clone().on_hover_text_at_pointer(tip.as_str());
                    }
                    if let Some(k) = out.clicked {
                        if link_open.get(k).copied().unwrap_or(0) != 0 {
                            if let Some(url) = link_urls.get(k) {
                                ui.ctx().open_url(egui::OpenUrl::new_tab(url));
                            }
                        }
                        self.r9_u64_push(i.value(), k as u64);
                    }
                    if let Ok(mut zones) = self.link_zones.lock() {
                        for (k, rect) in out.zones {
                            if let Some(url) = link_urls.get(k) {
                                zones.push(crate::imzero2::svgexport::LinkZone {
                                    rect,
                                    url: url.clone(),
                                });
                            }
                        }
                    }
                }
            }
            FuncProcId::LabelWidgetText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::LabelWidgetText");
                // arguments

                let widget_text = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r1_widget_text)
                };
                // construct

                let mut w = egui::Label::new(widget_text);
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:24 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, None);
            }
            FuncProcId::ListRow => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ListRow");
                // arguments
                let i = self.read_id()?;
                let mut label = self.io.read_plain_s()?;
                let mut marked = self.io.read_plain_b()?;
                let mut pad_y = self.io.read_plain_f32()?;
                // construct

                let mut w = // generating location: egui2_definition_d_widgets.go:558 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
imzero2_egui::style::list_row::ListRow::new(i, label, marked, pad_y);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ListRowBuilderMethodId::from_repr)?;
                    match m {
                        ListRowBuilderMethodId::Build => {
                            break;
                        }
                        ListRowBuilderMethodId::Icon => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::Icon");
                            let mut glyph = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:541 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.icon = glyph;
                        }
                        ListRowBuilderMethodId::State => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::State");
                            let mut text = self.io.read_plain_s()?;
                            let mut tone = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_widgets.go:544 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.state = text;
                            w.state_tone = tone;
                        }
                        ListRowBuilderMethodId::Right => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::Right");
                            let mut text = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:546 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.right = text;
                        }
                        ListRowBuilderMethodId::Below => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::Below");
                            let mut text = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:548 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.below = text;
                        }
                        ListRowBuilderMethodId::Open => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::Open");
                            let mut open = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:550 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.open = Some(open);
                        }
                        ListRowBuilderMethodId::Indent => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::Indent");
                            let mut level = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:552 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.indent = level;
                        }
                        ListRowBuilderMethodId::Tip => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::Tip");
                            let mut text = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:554 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.tip = text;
                        }
                        ListRowBuilderMethodId::AccessibleName => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ListRowBuilderMethodId::AccessibleName");
                            let mut name = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:556 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.name = Some(name);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, Some(i));
            }
            FuncProcId::MeasureText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::MeasureText");
                // arguments
                let mut measure_id = self.io.read_plain_u64()?;
                let mut text = self.io.read_plain_s()?;
                let mut font_size = self.io.read_plain_f32()?;
                let mut monospace = self.io.read_plain_b()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:384 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                let font_id = if monospace {
                    egui::FontId::monospace(font_size)
                } else {
                    egui::FontId::proportional(font_size)
                };
                // layout_no_wrap needs &mut FontsView (galley cache is mutable);
                // hence fonts_mut rather than fonts.
                let width = c.fonts_mut(|f| {
                    f.layout_no_wrap(text, font_id, egui::Color32::WHITE).rect.width()
                });
                self.r9_f64_push(measure_id, width as f64);
            }
            FuncProcId::MeasureTextSize => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::MeasureTextSize");
                // arguments
                let mut width_measure_id = self.io.read_plain_u64()?;
                let mut height_measure_id = self.io.read_plain_u64()?;
                let mut text = self.io.read_plain_s()?;
                let mut font_size = self.io.read_plain_f32()?;
                let mut monospace = self.io.read_plain_b()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:414 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                let font_id = if monospace {
                    egui::FontId::monospace(font_size)
                } else {
                    egui::FontId::proportional(font_size)
                };
                // layout_no_wrap needs &mut FontsView (galley cache is mutable);
                // hence fonts_mut rather than fonts.
                let size = c.fonts_mut(|f| {
                    f.layout_no_wrap(text, font_id, egui::Color32::WHITE).rect.size()
                });
                self.r9_f64_push(width_measure_id, size.x as f64);
                self.r9_f64_push(height_measure_id, size.y as f64);
            }
            FuncProcId::MemoryResetAreas => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::MemoryResetAreas");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:48 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)
                c.memory_mut(|mem| mem.reset_areas());
            }
            FuncProcId::MenuBar => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::MenuBar");
                // arguments
                // construct

                let mut w = egui::MenuBar::new();
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:939 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    w.ui(u.as_mut().unwrap(), |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::MenuButton => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::MenuButton");
                // arguments

                let atoms = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r0_atoms)
                };
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:952 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let retr = u.as_mut().unwrap().menu_button(atoms, |ui| {
                        super::menu::menu_body(ui, |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        });
                    });
                    if retr.inner.is_none() {
                        self.interpret_outer(c, &mut None)?;
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::MeshScreen => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::MeshScreen");
                // arguments
                let i = self.read_id()?;
                let mut width_pt = self.io.read_plain_f32()?;
                let mut height_pt = self.io.read_plain_f32()?;
                let mut base_revision = self.io.read_plain_u64()?;
                let mut revision = self.io.read_plain_u64()?;
                let mut opacity = self.io.read_plain_f32()?;
                let mut data = self.io.read_plain_u8h()?;
                // construct

                let mut w = 0u8;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_mesh_screen.go:26 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsMeshScreen(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let (resp, starved) = self.mesh_screens.show(
                        ui,
                        c,
                        i.value(),
                        egui::vec2(width_pt, height_pt),
                        base_revision,
                        revision,
                        opacity,
                        &data,
                    );
                    if starved {
                        self.r22_starved_texture_ids.push(i.value());
                    }
                    if self.r8_response_flags_filter.match_response_any(&resp) {
                        let mut res = ResponseFlags::empty();
                        res.populate(&resp);
                        self.r7_push(i.value(), res);
                    }
                }
            }
            FuncProcId::Modal => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Modal");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:286 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Modal::new(i);
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:287 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                let shown = w.show(c, |ui| {
                    let _ = self.interpret_outer_logged(c, &mut Some(ui));
                });
                let mut resp = ResponseFlags::empty();
                resp.populate(&shown.response);
                self.r7_push(i.value(), resp);
            }
            FuncProcId::MoveWindowToTop => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::MoveWindowToTop");
                // arguments
                let i = self.read_id()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:279 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                c.move_to_top(egui::LayerId::new(egui::Order::Middle, i));
            }
            FuncProcId::NewTable => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::NewTable");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = 0u8;
                let mut header_height: f32 = 0.0;
                let mut striped_flag: bool = false;
                let mut vscroll_flag: bool = true;
                let mut min_scrolled_height: f32 = 0.0;
                let mut max_scroll_height: f32 = 0.0;
                let mut scroll_to_row: Option<usize> = None;
                let mut auto_shrink_h: bool = true;
                let mut auto_shrink_v: bool = true;
                let mut auto_shrink_set: bool = false;
                let mut apply_widths_epoch: Option<u32> = None;
                let mut cells_centered_v: bool = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(NewTableBuilderMethodId::from_repr)?;
                    match m {
                        NewTableBuilderMethodId::Build => {
                            break;
                        }
                        NewTableBuilderMethodId::Striped => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableBuilderMethodId::Striped");
                            let mut val = self.io.read_plain_b()?;
                            striped_flag = val;
                        }
                        NewTableBuilderMethodId::Vscroll => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableBuilderMethodId::Vscroll");
                            let mut val = self.io.read_plain_b()?;
                            vscroll_flag = val;
                        }
                        NewTableBuilderMethodId::MinScrolledHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match NewTableBuilderMethodId::MinScrolledHeight"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            min_scrolled_height = val;
                        }
                        NewTableBuilderMethodId::MaxScrollHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match NewTableBuilderMethodId::MaxScrollHeight"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            max_scroll_height = val;
                        }
                        NewTableBuilderMethodId::ScrollToRow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableBuilderMethodId::ScrollToRow");
                            let mut row = self.io.read_plain_u64()?;
                            scroll_to_row = Some(row as usize);
                        }
                        NewTableBuilderMethodId::HeaderHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableBuilderMethodId::HeaderHeight");
                            let mut val = self.io.read_plain_f32()?;
                            header_height = val;
                        }
                        NewTableBuilderMethodId::ApplyWidths => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableBuilderMethodId::ApplyWidths");
                            let mut epoch = self.io.read_plain_u32()?;
                            apply_widths_epoch = Some(epoch);
                        }
                        NewTableBuilderMethodId::AutoShrink => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableBuilderMethodId::AutoShrink");
                            let mut horiz = self.io.read_plain_b()?;
                            let mut vert = self.io.read_plain_b()?;
                            auto_shrink_h = horiz;
                            auto_shrink_v = vert;
                            auto_shrink_set = true;
                        }
                        NewTableBuilderMethodId::CellsCenteredVertically => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match NewTableBuilderMethodId::CellsCenteredVertically"
                            );
                            let mut val = self.io.read_plain_b()?;
                            cells_centered_v = val;
                        }
                    }
                }
                // apply
                // generating location: egui2_definition_d_new_table.go:162 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsNewTableBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let ctx_cloned = ui.ctx().clone();
                    let auto_shrink_opt = if auto_shrink_set {
                        Some((auto_shrink_h, auto_shrink_v))
                    } else {
                        None
                    };
                    self.render_new_table(
                        i.value(),
                        &ctx_cloned,
                        ui,
                        header_height,
                        striped_flag,
                        vscroll_flag,
                        min_scrolled_height,
                        max_scroll_height,
                        scroll_to_row,
                        auto_shrink_opt,
                        apply_widths_epoch,
                        cells_centered_v,
                    )?;
                } else {
                    self.new_table_columns.clear();
                    self.new_table_row_heights.clear();
                    self.io.skip_deferred_block_map_u32_u32()?;
                    self.io.skip_deferred_block_map_u64_u32()?;
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::NewTableColumn => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::NewTableColumn");
                // arguments
                // construct

                let mut w = egui_extras::Column::auto();
                // methods
                loop {
                    let (m, _) = self.read_from_repr(NewTableColumnBuilderMethodId::from_repr)?;
                    match m {
                        NewTableColumnBuilderMethodId::Build => {
                            break;
                        }
                        NewTableColumnBuilderMethodId::Auto => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableColumnBuilderMethodId::Auto");
                            // generating location: egui2_definition_d_table.go:56 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::auto();
                        }
                        NewTableColumnBuilderMethodId::Exact => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableColumnBuilderMethodId::Exact");
                            let mut width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:58 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::exact(width);
                        }
                        NewTableColumnBuilderMethodId::Initial => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableColumnBuilderMethodId::Initial");
                            let mut width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:60 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::initial(width);
                        }
                        NewTableColumnBuilderMethodId::Remainder => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match NewTableColumnBuilderMethodId::Remainder"
                            );
                            // generating location: egui2_definition_d_table.go:62 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::remainder();
                        }
                        NewTableColumnBuilderMethodId::AtLeast => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableColumnBuilderMethodId::AtLeast");
                            let mut min_width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:64 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.at_least(min_width);
                        }
                        NewTableColumnBuilderMethodId::AtMost => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match NewTableColumnBuilderMethodId::AtMost");
                            let mut max_width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:66 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.at_most(max_width);
                        }
                        NewTableColumnBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match NewTableColumnBuilderMethodId::Resizable"
                            );
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table.go:68 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.resizable(val);
                        }
                        NewTableColumnBuilderMethodId::ClipContents => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match NewTableColumnBuilderMethodId::ClipContents"
                            );
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table.go:70 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.clip(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_new_table.go:77 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsNewTableRegistered(...)
                self.new_table_columns.push(w);
            }
            FuncProcId::NewTableRowHeight => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::NewTableRowHeight");
                // arguments
                let mut height = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.new_table_row_heights.push(height);
            }
            FuncProcId::PaintAbsoluteOverlay => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintAbsoluteOverlay");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:510 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                {
                    let screen = c.viewport_rect();
                    let layer_id = egui::LayerId::new(
                        egui::Order::Foreground,
                        egui::Id::new("imzero-absolute-overlay"),
                    );
                    let painter = egui::Painter::new(c.clone(), layer_id, screen);
                    self.drain_paint_cmds_to_painter(&painter, egui::Pos2::ZERO, None);
                }
            }
            FuncProcId::PaintArrow => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintArrow");
                // arguments
                let mut ox = self.io.read_plain_f32()?;
                let mut oy = self.io.read_plain_f32()?;
                let mut dx = self.io.read_plain_f32()?;
                let mut dy = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::Arrow {
                    ox,
                    oy,
                    dx,
                    dy,
                    stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                });
            }
            FuncProcId::PaintCanvas => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintCanvas");
                // arguments
                let i = self.read_id()?;
                let mut canvas_width = self.io.read_plain_f32()?;
                let mut canvas_height = self.io.read_plain_f32()?;
                // construct

                let mut w = 0u8;
                let mut bg_color: Option<egui::Color32> = None;
                let mut opacity: Option<f32> = None;
                let mut sense_click = false;
                let mut sense_drag = false;
                let mut sense_hover = false;
                let mut capture_zoom = false;
                let mut capture_scroll = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintCanvasBuilderMethodId::from_repr)?;
                    match m {
                        PaintCanvasBuilderMethodId::Build => {
                            break;
                        }
                        PaintCanvasBuilderMethodId::Background => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintCanvasBuilderMethodId::Background");
                            let mut col = self.io.read_plain_u32()?;
                            bg_color = Some(color32_from_rgba_u32(col));
                        }
                        PaintCanvasBuilderMethodId::Opacity => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintCanvasBuilderMethodId::Opacity");
                            let mut op = self.io.read_plain_f32()?;
                            opacity = Some(op);
                        }
                        PaintCanvasBuilderMethodId::Sense => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintCanvasBuilderMethodId::Sense");
                            let mut click = self.io.read_plain_b()?;
                            let mut drag = self.io.read_plain_b()?;
                            let mut hover = self.io.read_plain_b()?;
                            sense_click = click;
                            sense_drag = drag;
                            sense_hover = hover;
                        }
                        PaintCanvasBuilderMethodId::CaptureZoom => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintCanvasBuilderMethodId::CaptureZoom");
                            capture_zoom = true;
                        }
                        PaintCanvasBuilderMethodId::CaptureScroll => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PaintCanvasBuilderMethodId::CaptureScroll"
                            );
                            capture_scroll = true;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_painter.go:652 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsPainterBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let desired = egui::Vec2::new(canvas_width, canvas_height);
                    let mut sense = egui::Sense::empty();
                    if sense_click {
                        sense = sense.union(egui::Sense::click());
                    }
                    if sense_drag {
                        sense = sense.union(egui::Sense::drag());
                    }
                    if sense_hover {
                        sense = sense.union(egui::Sense::hover());
                    }
                    let (resp, mut painter) = ui.allocate_painter(desired, sense);
                    let origin = resp.rect.min;
                    // Canvas-local hover, in canvas coordinates, NaN when the pointer is
                    // elsewhere. A LOCAL: its only reader is this canvas's own r23 wheel row
                    // below. It used to be written to the r14 register, which was one slot for
                    // the whole frame — every canvas overwrote the previous one's, so what a
                    // reader got depended on render order, and r14 is retired.
                    let (hover_x, hover_y) = match resp.hover_pos() {
                        Some(hp) => (hp.x - origin.x, hp.y - origin.y),
                        None => (f32::NAN, f32::NAN),
                    };
                    // ADR-0149 M1: the per-id pointer row (r24), keyed by canvas id.
                    // interact_pointer_pos first, so an active drag keeps reporting after
                    // the pointer leaves the canvas (edge-crossing pan); hover_pos otherwise.
                    {
                        let pp = resp.interact_pointer_pos().or_else(|| resp.hover_pos());
                        let (ppx, ppy) = match pp {
                            Some(p) => (p.x - origin.x, p.y - origin.y),
                            None => (f32::NAN, f32::NAN),
                        };
                        let m = ui.input(|inp| inp.modifiers);
                        let mods = (m.shift as u8)
                            | ((m.ctrl as u8) << 1)
                            | ((m.alt as u8) << 2)
                            | ((m.command as u8) << 3);
                        self.r24_canvas_pointer_push(i.value(), origin.x, origin.y, ppx, ppy, mods);
                    }
                    // ADR-0140 hover-scoped wheel capture: own the wheel only while the pointer
                    // is over this canvas (egui's own topmost-under-pointer hit-test). Scroll is
                    // consumed (zeroed) so egui-native ScrollAreas and later readers this frame
                    // do not also scroll; zoom needs no global mutation. Delivered per canvas id
                    // with the canvas-local hover, so the Go side anchors zoom without the racy
                    // single-slot global r14 pointer.
                    if (capture_zoom || capture_scroll) && resp.contains_pointer() {
                        self.capture_hover_wheel(
                            ui,
                            i.value(),
                            capture_zoom,
                            capture_scroll,
                            hover_x,
                            hover_y,
                        );
                    }
                    if let Some(op) = opacity {
                        painter.set_opacity(op);
                    }
                    if let Some(bg) = bg_color {
                        painter.rect_filled(resp.rect, 0.0, bg);
                    }
                    self.drain_paint_cmds_to_painter(&painter, origin, Some(ui));
                    let mut resp_flags = ResponseFlags::empty();
                    resp_flags.populate(&resp);
                    self.r7_push(i.value(), resp_flags);
                } else {
                    self.paint_cmds.clear();
                }
            }
            FuncProcId::PaintCircleFilled => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintCircleFilled");
                // arguments
                let mut cx = self.io.read_plain_f32()?;
                let mut cy = self.io.read_plain_f32()?;
                let mut radius = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::CircleFilled {
                    cx,
                    cy,
                    radius,
                    fill: color32_from_rgba_u32(col),
                });
            }
            FuncProcId::PaintCircleStroke => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintCircleStroke");
                // arguments
                let mut cx = self.io.read_plain_f32()?;
                let mut cy = self.io.read_plain_f32()?;
                let mut radius = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::CircleStroke {
                    cx,
                    cy,
                    radius,
                    stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                });
            }
            FuncProcId::PaintClipPop => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintClipPop");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::ClipPop);
            }
            FuncProcId::PaintClipPush => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintClipPush");
                // arguments
                let mut min_x = self.io.read_plain_f32()?;
                let mut min_y = self.io.read_plain_f32()?;
                let mut max_x = self.io.read_plain_f32()?;
                let mut max_y = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::ClipPush {
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                });
            }
            FuncProcId::PaintCubicBezier => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintCubicBezier");
                // arguments
                let mut start_x = self.io.read_plain_f32()?;
                let mut start_y = self.io.read_plain_f32()?;
                let mut cp1x = self.io.read_plain_f32()?;
                let mut cp1y = self.io.read_plain_f32()?;
                let mut cp2x = self.io.read_plain_f32()?;
                let mut cp2y = self.io.read_plain_f32()?;
                let mut end_x = self.io.read_plain_f32()?;
                let mut end_y = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::CubicBezier {
                    x0: start_x,
                    y0: start_y,
                    x1: cp1x,
                    y1: cp1y,
                    x2: cp2x,
                    y2: cp2y,
                    x3: end_x,
                    y3: end_y,
                    stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                });
            }
            FuncProcId::PaintDashedLine => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintDashedLine");
                // arguments
                let mut from_x = self.io.read_plain_f32()?;
                let mut from_y = self.io.read_plain_f32()?;
                let mut to_x = self.io.read_plain_f32()?;
                let mut to_y = self.io.read_plain_f32()?;
                let mut dash_len = self.io.read_plain_f32()?;
                let mut gap_len = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::DashedLine {
                    from_x,
                    from_y,
                    to_x,
                    to_y,
                    dash_len,
                    gap_len,
                    stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                });
            }
            FuncProcId::PaintEllipseFilled => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintEllipseFilled");
                // arguments
                let mut cx = self.io.read_plain_f32()?;
                let mut cy = self.io.read_plain_f32()?;
                let mut rx = self.io.read_plain_f32()?;
                let mut ry = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::EllipseFilled {
                    cx,
                    cy,
                    rx,
                    ry,
                    fill: color32_from_rgba_u32(col),
                });
            }
            FuncProcId::PaintEllipseStroke => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintEllipseStroke");
                // arguments
                let mut cx = self.io.read_plain_f32()?;
                let mut cy = self.io.read_plain_f32()?;
                let mut rx = self.io.read_plain_f32()?;
                let mut ry = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::EllipseStroke {
                    cx,
                    cy,
                    rx,
                    ry,
                    stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                });
            }
            FuncProcId::PaintHitCircle => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintHitCircle");
                // arguments
                let i = self.read_id()?;
                let mut cx = self.io.read_plain_f32()?;
                let mut cy = self.io.read_plain_f32()?;
                let mut radius = self.io.read_plain_f32()?;
                // construct

                let mut w = 0u8;
                let mut hit_label = String::new();
                let mut hit_tip = String::new();
                let mut hit_focusable = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintHitCircleBuilderMethodId::from_repr)?;
                    match m {
                        PaintHitCircleBuilderMethodId::Build => {
                            break;
                        }
                        PaintHitCircleBuilderMethodId::Label => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintHitCircleBuilderMethodId::Label");
                            let mut tx = self.io.read_plain_s()?;
                            hit_label = tx;
                        }
                        PaintHitCircleBuilderMethodId::Tooltip => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintHitCircleBuilderMethodId::Tooltip");
                            let mut tx = self.io.read_plain_s()?;
                            hit_tip = tx;
                        }
                        PaintHitCircleBuilderMethodId::Focusable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PaintHitCircleBuilderMethodId::Focusable"
                            );
                            hit_focusable = true;
                        }
                    }
                }
                // apply
                // generating location: egui2_definition_d_painter.go:556 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsPainterHitRegions.func2(...)
                {
                    let mut tip_blocks = self.io.read_deferred_block_map_u32()?;
                    let tip_body =
                        tip_blocks.drain().next().map(|(_, v)| v).filter(|v| !v.is_empty());
                    self.paint_cmds.push(PaintCmd::HitRegion {
                        id: i,
                        shape: HitShape::Circle { cx, cy, radius },
                        label: hit_label,
                        tip: hit_tip,
                        tip_body,
                        focusable: hit_focusable,
                    });
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::PaintHitPolygon => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintHitPolygon");
                // arguments
                let i = self.read_id()?;
                let mut xs = self.io.read_plain_f32h()?;
                let mut ys = self.io.read_plain_f32h()?;
                // construct

                let mut w = 0u8;
                let mut hit_label = String::new();
                let mut hit_tip = String::new();
                let mut hit_focusable = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintHitPolygonBuilderMethodId::from_repr)?;
                    match m {
                        PaintHitPolygonBuilderMethodId::Build => {
                            break;
                        }
                        PaintHitPolygonBuilderMethodId::Label => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintHitPolygonBuilderMethodId::Label");
                            let mut tx = self.io.read_plain_s()?;
                            hit_label = tx;
                        }
                        PaintHitPolygonBuilderMethodId::Tooltip => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintHitPolygonBuilderMethodId::Tooltip");
                            let mut tx = self.io.read_plain_s()?;
                            hit_tip = tx;
                        }
                        PaintHitPolygonBuilderMethodId::Focusable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PaintHitPolygonBuilderMethodId::Focusable"
                            );
                            hit_focusable = true;
                        }
                    }
                }
                // apply
                // generating location: egui2_definition_d_painter.go:556 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsPainterHitRegions.func2(...)
                {
                    let mut tip_blocks = self.io.read_deferred_block_map_u32()?;
                    let tip_body =
                        tip_blocks.drain().next().map(|(_, v)| v).filter(|v| !v.is_empty());
                    self.paint_cmds.push(PaintCmd::HitRegion {
                        id: i,
                        shape: HitShape::Polygon { xs, ys },
                        label: hit_label,
                        tip: hit_tip,
                        tip_body,
                        focusable: hit_focusable,
                    });
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::PaintHitRect => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintHitRect");
                // arguments
                let i = self.read_id()?;
                let mut min_x = self.io.read_plain_f32()?;
                let mut min_y = self.io.read_plain_f32()?;
                let mut max_x = self.io.read_plain_f32()?;
                let mut max_y = self.io.read_plain_f32()?;
                // construct

                let mut w = 0u8;
                let mut hit_label = String::new();
                let mut hit_tip = String::new();
                let mut hit_focusable = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintHitRectBuilderMethodId::from_repr)?;
                    match m {
                        PaintHitRectBuilderMethodId::Build => {
                            break;
                        }
                        PaintHitRectBuilderMethodId::Label => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintHitRectBuilderMethodId::Label");
                            let mut tx = self.io.read_plain_s()?;
                            hit_label = tx;
                        }
                        PaintHitRectBuilderMethodId::Tooltip => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintHitRectBuilderMethodId::Tooltip");
                            let mut tx = self.io.read_plain_s()?;
                            hit_tip = tx;
                        }
                        PaintHitRectBuilderMethodId::Focusable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintHitRectBuilderMethodId::Focusable");
                            hit_focusable = true;
                        }
                    }
                }
                // apply
                // generating location: egui2_definition_d_painter.go:556 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsPainterHitRegions.func2(...)
                {
                    let mut tip_blocks = self.io.read_deferred_block_map_u32()?;
                    let tip_body =
                        tip_blocks.drain().next().map(|(_, v)| v).filter(|v| !v.is_empty());
                    self.paint_cmds.push(PaintCmd::HitRegion {
                        id: i,
                        shape: HitShape::Rect {
                            min_x,
                            min_y,
                            max_x,
                            max_y,
                        },
                        label: hit_label,
                        tip: hit_tip,
                        tip_body,
                        focusable: hit_focusable,
                    });
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
            FuncProcId::PaintImage => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintImage");
                // arguments
                let mut image_id = self.io.read_plain_u64()?;
                let mut min_x = self.io.read_plain_f32()?;
                let mut min_y = self.io.read_plain_f32()?;
                let mut max_x = self.io.read_plain_f32()?;
                let mut max_y = self.io.read_plain_f32()?;
                let mut width_px = self.io.read_plain_u32()?;
                let mut height_px = self.io.read_plain_u32()?;
                let mut content_version = self.io.read_plain_u64()?;
                let mut pixels = self.io.read_plain_u32h()?;
                // construct

                let mut w = 0u8;
                let mut opacity: f32 = 1.0;
                let mut nearest: bool = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintImageBuilderMethodId::from_repr)?;
                    match m {
                        PaintImageBuilderMethodId::Build => {
                            break;
                        }
                        PaintImageBuilderMethodId::Opacity => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintImageBuilderMethodId::Opacity");
                            let mut op = self.io.read_plain_f32()?;
                            opacity = op;
                        }
                        PaintImageBuilderMethodId::Nearest => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintImageBuilderMethodId::Nearest");
                            let mut on = self.io.read_plain_b()?;
                            nearest = on;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::Image {
                    id: image_id,
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                    width_px,
                    height_px,
                    content_version,
                    pixels,
                    nearest,
                    opacity,
                });
            }
            FuncProcId::PaintLine => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintLine");
                // arguments
                let mut from_x = self.io.read_plain_f32()?;
                let mut from_y = self.io.read_plain_f32()?;
                let mut to_x = self.io.read_plain_f32()?;
                let mut to_y = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::Line {
                    from_x,
                    from_y,
                    to_x,
                    to_y,
                    stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                });
            }
            FuncProcId::PaintMarkers => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintMarkers");
                // arguments
                let mut xs = self.io.read_plain_f32h()?;
                let mut ys = self.io.read_plain_f32h()?;
                let mut shape = self.io.read_plain_u8()?;
                let mut radius = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut weight = self.io.read_plain_f32()?;
                // construct

                let mut w = 0u8;
                let mut mesh = false;
                let mut outline_col: u32 = 0;
                let mut outline_width: f32 = 0.0;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintMarkersBuilderMethodId::from_repr)?;
                    match m {
                        PaintMarkersBuilderMethodId::Build => {
                            break;
                        }
                        PaintMarkersBuilderMethodId::Mesh => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintMarkersBuilderMethodId::Mesh");
                            mesh = true;
                        }
                        PaintMarkersBuilderMethodId::Outline => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintMarkersBuilderMethodId::Outline");
                            let mut oc = self.io.read_plain_u32()?;
                            let mut ow = self.io.read_plain_f32()?;
                            outline_col = oc;
                            outline_width = ow;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::Markers {
                    xs,
                    ys,
                    shape,
                    radius,
                    color: color32_from_rgba_u32(col),
                    weight,
                    mesh,
                    outline: egui::Stroke::new(outline_width, color32_from_rgba_u32(outline_col)),
                });
            }
            FuncProcId::PaintPolygonFilled => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintPolygonFilled");
                // arguments
                let mut xs = self.io.read_plain_f32h()?;
                let mut ys = self.io.read_plain_f32h()?;
                let mut col = self.io.read_plain_u32()?;
                // construct

                let mut w = 0u8;
                let mut concave = false;
                let mut stroke_col: u32 = 0;
                let mut stroke_width: f32 = 0.0;
                // methods
                loop {
                    let (m, _) =
                        self.read_from_repr(PaintPolygonFilledBuilderMethodId::from_repr)?;
                    match m {
                        PaintPolygonFilledBuilderMethodId::Build => {
                            break;
                        }
                        PaintPolygonFilledBuilderMethodId::Concave => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PaintPolygonFilledBuilderMethodId::Concave"
                            );
                            concave = true;
                        }
                        PaintPolygonFilledBuilderMethodId::Stroke => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PaintPolygonFilledBuilderMethodId::Stroke"
                            );
                            let mut sc = self.io.read_plain_u32()?;
                            let mut sw = self.io.read_plain_f32()?;
                            stroke_col = sc;
                            stroke_width = sw;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                {
                    let n = xs.len().min(ys.len());
                    let mut points: Vec<[f32; 2]> = Vec::with_capacity(n);
                    for i in 0..n {
                        points.push([xs[i], ys[i]]);
                    }
                    self.paint_cmds.push(PaintCmd::PolygonFilled {
                        points,
                        fill: color32_from_rgba_u32(col),
                        stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(stroke_col)),
                        concave,
                    });
                }
            }
            FuncProcId::PaintPolyline => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintPolyline");
                // arguments
                let mut xs = self.io.read_plain_f32h()?;
                let mut ys = self.io.read_plain_f32h()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                {
                    let n = xs.len().min(ys.len());
                    let mut points: Vec<[f32; 2]> = Vec::with_capacity(n);
                    for i in 0..n {
                        points.push([xs[i], ys[i]]);
                    }
                    self.paint_cmds.push(PaintCmd::Polyline {
                        points,
                        stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                    });
                }
            }
            FuncProcId::PaintRectFilled => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintRectFilled");
                // arguments
                let mut min_x = self.io.read_plain_f32()?;
                let mut min_y = self.io.read_plain_f32()?;
                let mut max_x = self.io.read_plain_f32()?;
                let mut max_y = self.io.read_plain_f32()?;
                let mut rounding = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::RectFilled {
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                    rounding,
                    fill: color32_from_rgba_u32(col),
                });
            }
            FuncProcId::PaintRectStroke => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintRectStroke");
                // arguments
                let mut min_x = self.io.read_plain_f32()?;
                let mut min_y = self.io.read_plain_f32()?;
                let mut max_x = self.io.read_plain_f32()?;
                let mut max_y = self.io.read_plain_f32()?;
                let mut rounding = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::RectStroke {
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                    rounding,
                    stroke: egui::Stroke::new(stroke_width, color32_from_rgba_u32(col)),
                });
            }
            FuncProcId::PaintRectsFilled => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintRectsFilled");
                // arguments
                let mut min_xs = self.io.read_plain_f32h()?;
                let mut min_ys = self.io.read_plain_f32h()?;
                let mut max_xs = self.io.read_plain_f32h()?;
                let mut max_ys = self.io.read_plain_f32h()?;
                let mut cols = self.io.read_plain_u32h()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::RectsFilled {
                    min_xs,
                    min_ys,
                    max_xs,
                    max_ys,
                    cols,
                });
            }
            FuncProcId::PaintSegments => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintSegments");
                // arguments
                let mut x0s = self.io.read_plain_f32h()?;
                let mut y0s = self.io.read_plain_f32h()?;
                let mut x1s = self.io.read_plain_f32h()?;
                let mut y1s = self.io.read_plain_f32h()?;
                let mut cols = self.io.read_plain_u32h()?;
                let mut stroke_width = self.io.read_plain_f32()?;
                // construct

                let mut w = 0u8;
                let mut tessellated = false;
                let mut feathered = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintSegmentsBuilderMethodId::from_repr)?;
                    match m {
                        PaintSegmentsBuilderMethodId::Build => {
                            break;
                        }
                        PaintSegmentsBuilderMethodId::Tessellated => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PaintSegmentsBuilderMethodId::Tessellated"
                            );
                            tessellated = true;
                        }
                        PaintSegmentsBuilderMethodId::Feathered => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintSegmentsBuilderMethodId::Feathered");
                            feathered = true;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::Segments {
                    x0s,
                    y0s,
                    x1s,
                    y1s,
                    cols,
                    width: stroke_width,
                    tessellated,
                    feathered,
                });
            }
            FuncProcId::PaintSenseRegion => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintSenseRegion");
                // arguments
                let i = self.read_id()?;
                let mut px = self.io.read_plain_f32()?;
                let mut py = self.io.read_plain_f32()?;
                let mut sw = self.io.read_plain_f32()?;
                let mut sh = self.io.read_plain_f32()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_painter.go:505 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsPainterRegistered(...)
                self.paint_cmds.push(PaintCmd::SenseRegion {
                    id: i,
                    px,
                    py,
                    sw,
                    sh,
                });
            }
            FuncProcId::PaintText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintText");
                // arguments
                let mut px = self.io.read_plain_f32()?;
                let mut py = self.io.read_plain_f32()?;
                let mut anchor_h = self.io.read_plain_u8()?;
                let mut anchor_v = self.io.read_plain_u8()?;
                let mut text = self.io.read_plain_s()?;
                let mut font_size = self.io.read_plain_f32()?;
                let mut col = self.io.read_plain_u32()?;
                // construct

                let mut w = 0u8;
                let mut monospace = false;
                let mut angle = 0f32;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintTextBuilderMethodId::from_repr)?;
                    match m {
                        PaintTextBuilderMethodId::Build => {
                            break;
                        }
                        PaintTextBuilderMethodId::Monospace => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintTextBuilderMethodId::Monospace");
                            monospace = true;
                        }
                        PaintTextBuilderMethodId::Angle => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PaintTextBuilderMethodId::Angle");
                            let mut radians = self.io.read_plain_f32()?;
                            angle = radians;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::Text {
                    px,
                    py,
                    anchor_h,
                    anchor_v,
                    text,
                    font_size,
                    color: color32_from_rgba_u32(col),
                    monospace,
                    angle,
                });
            }
            FuncProcId::PaintTriangles => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PaintTriangles");
                // arguments
                let mut xs = self.io.read_plain_f32h()?;
                let mut ys = self.io.read_plain_f32h()?;
                let mut cols = self.io.read_plain_u32h()?;
                // construct

                let mut w = 0u8;
                let mut feathered = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PaintTrianglesBuilderMethodId::from_repr)?;
                    match m {
                        PaintTrianglesBuilderMethodId::Build => {
                            break;
                        }
                        PaintTrianglesBuilderMethodId::Feathered => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PaintTrianglesBuilderMethodId::Feathered"
                            );
                            feathered = true;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.paint_cmds.push(PaintCmd::Triangles {
                    xs,
                    ys,
                    cols,
                    feathered,
                });
            }
            FuncProcId::PanelBottom => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelBottom");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1112 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::bottom(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PanelBottomBuilderMethodId::from_repr)?;
                    match m {
                        PanelBottomBuilderMethodId::Build => {
                            break;
                        }
                        PanelBottomBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelBottomBuilderMethodId::Resizable");
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelBottomBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelBottomBuilderMethodId::DefaultSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelBottomBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelBottomBuilderMethodId::MaxSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelBottomBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelBottomBuilderMethodId::ExactSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1113 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown = w.show(ui, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        ui.unique_id()
                    });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelBottomInside => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelBottomInside");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1112 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::bottom(i);
                // methods
                loop {
                    let (m, _) =
                        self.read_from_repr(PanelBottomInsideBuilderMethodId::from_repr)?;
                    match m {
                        PanelBottomInsideBuilderMethodId::Build => {
                            break;
                        }
                        PanelBottomInsideBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelBottomInsideBuilderMethodId::Resizable"
                            );
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelBottomInsideBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelBottomInsideBuilderMethodId::DefaultSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelBottomInsideBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelBottomInsideBuilderMethodId::MaxSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelBottomInsideBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelBottomInsideBuilderMethodId::ExactSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1113 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown =
                        w.frame(imzero2_egui::style::panel::inside_frame(ui)).show(ui, |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                            ui.unique_id()
                        });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelCentral => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelCentral");
                // arguments
                // construct

                let mut w = egui::CentralPanel::default();
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1151 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    w.show(u.as_mut().unwrap(), |ui| {
                        super::a11y::mark_area(
                            ui.ctx(),
                            ui.unique_id(),
                            egui::accesskit::Role::Main,
                            ui.max_rect(),
                        );
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelCentralInside => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelCentralInside");
                // arguments
                // construct

                let mut w = egui::CentralPanel::default();
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1151 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    w.frame(imzero2_egui::style::panel::inside_central_frame(
                        u.as_ref().unwrap(),
                    ))
                    .show(u.as_mut().unwrap(), |ui| {
                        super::a11y::mark_area(
                            ui.ctx(),
                            ui.unique_id(),
                            egui::accesskit::Role::Main,
                            ui.max_rect(),
                        );
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelLeft => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelLeft");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1130 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::left(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PanelLeftBuilderMethodId::from_repr)?;
                    match m {
                        PanelLeftBuilderMethodId::Build => {
                            break;
                        }
                        PanelLeftBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelLeftBuilderMethodId::Resizable");
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelLeftBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelLeftBuilderMethodId::DefaultSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelLeftBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelLeftBuilderMethodId::MaxSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelLeftBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelLeftBuilderMethodId::ExactSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1131 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown = w.show(ui, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        ui.unique_id()
                    });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelLeftInside => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelLeftInside");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1130 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::left(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PanelLeftInsideBuilderMethodId::from_repr)?;
                    match m {
                        PanelLeftInsideBuilderMethodId::Build => {
                            break;
                        }
                        PanelLeftInsideBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelLeftInsideBuilderMethodId::Resizable"
                            );
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelLeftInsideBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelLeftInsideBuilderMethodId::DefaultSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelLeftInsideBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelLeftInsideBuilderMethodId::MaxSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelLeftInsideBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelLeftInsideBuilderMethodId::ExactSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1131 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown =
                        w.frame(imzero2_egui::style::panel::inside_frame(ui)).show(ui, |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                            ui.unique_id()
                        });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelRight => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelRight");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1137 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::right(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PanelRightBuilderMethodId::from_repr)?;
                    match m {
                        PanelRightBuilderMethodId::Build => {
                            break;
                        }
                        PanelRightBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelRightBuilderMethodId::Resizable");
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelRightBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelRightBuilderMethodId::DefaultSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelRightBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelRightBuilderMethodId::MaxSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelRightBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelRightBuilderMethodId::ExactSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1138 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown = w.show(ui, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        ui.unique_id()
                    });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelRightInside => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelRightInside");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1137 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::right(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PanelRightInsideBuilderMethodId::from_repr)?;
                    match m {
                        PanelRightInsideBuilderMethodId::Build => {
                            break;
                        }
                        PanelRightInsideBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelRightInsideBuilderMethodId::Resizable"
                            );
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelRightInsideBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelRightInsideBuilderMethodId::DefaultSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelRightInsideBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelRightInsideBuilderMethodId::MaxSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelRightInsideBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelRightInsideBuilderMethodId::ExactSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1138 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown =
                        w.frame(imzero2_egui::style::panel::inside_frame(ui)).show(ui, |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                            ui.unique_id()
                        });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelTop => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelTop");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1105 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::top(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PanelTopBuilderMethodId::from_repr)?;
                    match m {
                        PanelTopBuilderMethodId::Build => {
                            break;
                        }
                        PanelTopBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelTopBuilderMethodId::Resizable");
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelTopBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelTopBuilderMethodId::DefaultSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelTopBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelTopBuilderMethodId::MaxSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelTopBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelTopBuilderMethodId::ExactSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1106 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown = w.show(ui, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        ui.unique_id()
                    });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::PanelTopInside => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PanelTopInside");
                // arguments
                let i = self.read_id()?;
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:1105 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Panel::top(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(PanelTopInsideBuilderMethodId::from_repr)?;
                    match m {
                        PanelTopInsideBuilderMethodId::Build => {
                            break;
                        }
                        PanelTopInsideBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelTopInsideBuilderMethodId::Resizable"
                            );
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        PanelTopInsideBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelTopInsideBuilderMethodId::DefaultSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.default_size(val);
                        }
                        PanelTopInsideBuilderMethodId::MaxSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match PanelTopInsideBuilderMethodId::MaxSize");
                            let mut val = self.io.read_plain_f32()?;
                            w = w.max_size(val);
                        }
                        PanelTopInsideBuilderMethodId::ExactSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match PanelTopInsideBuilderMethodId::ExactSize"
                            );
                            let mut val = self.io.read_plain_f32()?;
                            w = w.exact_size(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1106 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let kept = if ui.is_sizing_pass() {
                        egui::containers::panel::PanelState::load(ui.ctx(), i)
                    } else {
                        None
                    };
                    let shown =
                        w.frame(imzero2_egui::style::panel::inside_frame(ui)).show(ui, |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                            ui.unique_id()
                        });
                    super::a11y::mark_area(
                        ui.ctx(),
                        shown.inner,
                        egui::accesskit::Role::Pane,
                        shown.response.rect,
                    );
                    if let Some(state) = kept {
                        ui.ctx().data_mut(|d| d.insert_persisted(i, state));
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::Passthrough => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Passthrough");
                // arguments
                let i = self.read_id()?;
                let mut input = self.io.read_plain_u64()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:44 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)
                self.r9_u64_push(i.value(), input + 1);
            }
            FuncProcId::PrepareNextFrame => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PrepareNextFrame");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    self.prepare_next_frame();
                }
            }
            FuncProcId::ProgressBar => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ProgressBar");
                // arguments
                let mut progress = self.io.read_plain_f32()?;
                // construct

                let mut w = egui::ProgressBar::new(progress)
                    .fill(imzero2_egui::style::progress_fill())
                    .desired_height(imzero2_egui::style::progress_bar_height(c))
                    .corner_radius(imzero2_egui::style::progress_bar_corner_radius(c));
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ProgressBarBuilderMethodId::from_repr)?;
                    match m {
                        ProgressBarBuilderMethodId::Build => {
                            break;
                        }
                        ProgressBarBuilderMethodId::Text => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ProgressBarBuilderMethodId::Text");
                            let mut text = self.io.read_plain_s()?;
                            w = w.text(text);
                        }
                        ProgressBarBuilderMethodId::Animate => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ProgressBarBuilderMethodId::Animate");
                            let mut enabled = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:729 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.animate(enabled && !self.animation_freeze);
                        }
                        ProgressBarBuilderMethodId::ShowPercentage => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ProgressBarBuilderMethodId::ShowPercentage"
                            );
                            w = w.show_percentage();
                        }
                        ProgressBarBuilderMethodId::DesiredWidth => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ProgressBarBuilderMethodId::DesiredWidth"
                            );
                            let mut width = self.io.read_plain_f32()?;
                            w = w.desired_width(width);
                        }
                        ProgressBarBuilderMethodId::DesiredHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ProgressBarBuilderMethodId::DesiredHeight"
                            );
                            let mut height = self.io.read_plain_f32()?;
                            w = w.desired_height(height);
                        }
                        ProgressBarBuilderMethodId::CornerRadius => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ProgressBarBuilderMethodId::CornerRadius"
                            );
                            let mut radius = self.io.read_plain_u8()?;
                            // generating location: egui2_definition_d_widgets.go:733 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.corner_radius(radius);
                        }
                        ProgressBarBuilderMethodId::Fill => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ProgressBarBuilderMethodId::Fill");

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_widgets.go:734 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fill(col);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:24 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, None);
            }
            FuncProcId::PushId => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::PushId");
                // arguments
                let i = self.read_id()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:907 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().push_id(i, |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::RadioButton => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::RadioButton");
                // arguments
                let i = self.read_id()?;
                let mut checked = self.io.read_plain_b()?;

                let atoms = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r0_atoms)
                };
                // construct

                let mut w = egui::RadioButton::new(checked, atoms);
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
self.apply_widget(w,u,f,Some(i));
                if resp.is_some() && resp.unwrap().clicked() {
                    // generating location: egui2_definition_d_widgets.go:668 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r10_push(i.value(), true);
                }
            }
            FuncProcId::RequestFocus => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::RequestFocus");
                // arguments
                let mut id = self.io.read_plain_u64()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_keys.go:190 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsKeys(...)

                self.request_focus_by_id(c, id);
            }
            FuncProcId::RequestRepaint => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::RequestRepaint");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:26 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)
                c.request_repaint();
            }
            FuncProcId::RequestRepaintAfter => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::RequestRepaintAfter");
                // arguments
                let mut dur_secs = self.io.read_plain_f64()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:368 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                c.request_repaint_after(
                    std::time::Duration::try_from_secs_f64(dur_secs)
                        .unwrap_or(std::time::Duration::ZERO),
                );
            }
            FuncProcId::RequestScreenshot => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::RequestScreenshot");
                // arguments
                let mut path = self.io.read_plain_s()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_specials.go:110 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                    c.send_viewport_cmd(egui::ViewportCommand::Screenshot(egui::UserData::new(
                        path,
                    )));
                }
            }
            FuncProcId::RequestScreenshotRect => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::RequestScreenshotRect");
                // arguments
                let mut path = self.io.read_plain_s()?;
                let mut rect_x = self.io.read_plain_f32()?;
                let mut rect_y = self.io.read_plain_f32()?;
                let mut rect_w = self.io.read_plain_f32()?;
                let mut rect_h = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_specials.go:254 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                    let req = crate::imzero2::interpreter::ScreenshotRequest {
                        path,
                        rect: Some(egui::Rect::from_min_size(
                            egui::pos2(rect_x, rect_y),
                            egui::vec2(rect_w, rect_h),
                        )),
                    };
                    c.send_viewport_cmd(egui::ViewportCommand::Screenshot(egui::UserData::new(
                        req,
                    )));
                }
            }
            FuncProcId::Scope => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Scope");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:879 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().scope(|ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::ScrollArea => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ScrollArea");
                // arguments
                // construct

                let mut w = egui::ScrollArea::neither();
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ScrollAreaBuilderMethodId::from_repr)?;
                    match m {
                        ScrollAreaBuilderMethodId::Build => {
                            break;
                        }
                        ScrollAreaBuilderMethodId::Hscroll => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ScrollAreaBuilderMethodId::Hscroll");
                            let mut val = self.io.read_plain_b()?;
                            w = w.hscroll(val);
                        }
                        ScrollAreaBuilderMethodId::Vscroll => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ScrollAreaBuilderMethodId::Vscroll");
                            let mut val = self.io.read_plain_b()?;
                            w = w.vscroll(val);
                        }
                        ScrollAreaBuilderMethodId::Animated => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ScrollAreaBuilderMethodId::Animated");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_blocks.go:588 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.animated(val && !self.animation_freeze);
                        }
                        ScrollAreaBuilderMethodId::AutoShrink => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ScrollAreaBuilderMethodId::AutoShrink");
                            let mut horiz = self.io.read_plain_b()?;
                            let mut vert = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_blocks.go:596 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.auto_shrink([horiz, vert]);
                        }
                        ScrollAreaBuilderMethodId::MaxHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match ScrollAreaBuilderMethodId::MaxHeight");
                            let mut height = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:609 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.max_height(height);
                        }
                        ScrollAreaBuilderMethodId::MinScrolledHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ScrollAreaBuilderMethodId::MinScrolledHeight"
                            );
                            let mut height = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:618 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.min_scrolled_height(height);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:629 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if self.capture_fit {
                    w = w.scroll([false, false]).scroll_offset(egui::Vec2::ZERO);
                }
                if u.is_some() {
                    w.show(u.as_mut().unwrap(), |ui| {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        // What uiKeepPlace corrected this area's content by.
                        crate::imzero2::keep_place::settle(ui);
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::ScrollToCursor => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ScrollToCursor");
                // arguments
                let mut align = self.io.read_plain_u8()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:155 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    let a = match align {
                        0 => egui::Align::Min,
                        1 => egui::Align::Center,
                        _ => egui::Align::Max,
                    };
                    u.as_mut().unwrap().scroll_to_cursor(Some(a));
                }
            }
            FuncProcId::ScrollingTexture => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ScrollingTexture");
                // arguments
                let i = self.read_id()?;
                let mut width_slots = self.io.read_plain_u32()?;
                let mut height_slots = self.io.read_plain_u32()?;
                let mut orientation = self.io.read_plain_u8()?;
                let mut filter = self.io.read_plain_u8()?;
                let mut head = self.io.read_plain_u32()?;
                let mut new_count = self.io.read_plain_u32()?;
                let mut new_columns = self.io.read_plain_u32h()?;
                let mut display_width_px = self.io.read_plain_f32()?;
                let mut display_height_px = self.io.read_plain_f32()?;
                // construct

                let mut w = 0u8;
                let mut capture_zoom = false;
                let mut capture_scroll = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(ScrollingTextureBuilderMethodId::from_repr)?;
                    match m {
                        ScrollingTextureBuilderMethodId::Build => {
                            break;
                        }
                        ScrollingTextureBuilderMethodId::CaptureZoom => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ScrollingTextureBuilderMethodId::CaptureZoom"
                            );
                            capture_zoom = true;
                        }
                        ScrollingTextureBuilderMethodId::CaptureScroll => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match ScrollingTextureBuilderMethodId::CaptureScroll"
                            );
                            capture_scroll = true;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_scrolling_texture.go:67 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsScrollingTexture(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let resp = self.scrolling_texture.push_and_draw(
                        ui,
                        c,
                        i.value(),
                        width_slots,
                        height_slots,
                        orientation,
                        filter,
                        head,
                        new_count,
                        &new_columns,
                        display_width_px,
                        display_height_px,
                    );
                    if resp.fresh_texture {
                        // The ring texture was (re)created this frame: any columns the
                        // sender pushed while this widget went uninterpreted (hidden dock
                        // tab) or while the idle LRU held its entry are gone. Report so
                        // the Go side can reset its head honestly instead of desyncing
                        // (fetchR22StarvedTextures).
                        self.r22_starved_texture_ids.push(i.value());
                    }
                    self.r9_u64_push(i.value(), resp.hover_rc);
                    self.r10_push(i.value(), resp.clicked);
                    // ADR-0140 hover-scoped wheel capture, keyed by this widget's id: own the
                    // wheel only while the pointer is over the texture rect; scroll is
                    // consumed so the enclosing ScrollArea does not also scroll.
                    if (capture_zoom || capture_scroll) && resp.contains_pointer {
                        self.capture_hover_wheel(
                            ui,
                            i.value(),
                            capture_zoom,
                            capture_scroll,
                            resp.hover_x,
                            resp.hover_y,
                        );
                    }
                }
            }
            FuncProcId::ScrollingTextureRelease => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ScrollingTextureRelease");
                // arguments
                let i = self.read_id()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_scrolling_texture.go:110 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsScrollingTexture(...)
                self.scrolling_texture.release(i.value());
            }
            FuncProcId::SelectableLabel => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SelectableLabel");
                // arguments
                let i = self.read_id()?;
                let mut checked = self.io.read_plain_b()?;
                let mut text = self.io.read_plain_s()?;
                // construct

                let mut w = egui::Button::selectable(checked, text);
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:22 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, Some(i));
            }
            FuncProcId::Separator => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Separator");
                // arguments
                // construct

                let mut w = egui::Separator::default();
                // methods
                loop {
                    let (m, _) = self.read_from_repr(SeparatorBuilderMethodId::from_repr)?;
                    match m {
                        SeparatorBuilderMethodId::Build => {
                            break;
                        }
                        SeparatorBuilderMethodId::Horizontal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SeparatorBuilderMethodId::Horizontal");
                            // generating location: egui2_definition_d_widgets.go:301 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.horizontal();
                        }
                        SeparatorBuilderMethodId::Vertical => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SeparatorBuilderMethodId::Vertical");
                            // generating location: egui2_definition_d_widgets.go:302 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.vertical();
                        }
                        SeparatorBuilderMethodId::Spacing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SeparatorBuilderMethodId::Spacing");
                            let mut spacing = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_widgets.go:303 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.spacing(spacing);
                        }
                        SeparatorBuilderMethodId::Grow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SeparatorBuilderMethodId::Grow");
                            let mut extra = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_widgets.go:304 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.grow(extra);
                        }
                        SeparatorBuilderMethodId::Shrink => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SeparatorBuilderMethodId::Shrink");
                            let mut shrink = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_widgets.go:305 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.shrink(shrink);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:24 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, None);
            }
            FuncProcId::SetAnimationFreeze => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SetAnimationFreeze");
                // arguments
                let mut freeze = self.io.read_plain_b()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    self.animation_freeze = freeze;
                }
            }
            FuncProcId::SetIdsDensity => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SetIdsDensity");
                // arguments
                let mut density = self.io.read_plain_u32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:63 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                imzero2_egui::style::apply_style_only(
                    c,
                    match density {
                        0 => imzero2_egui::style::tokens::Density::Tight,
                        2 => imzero2_egui::style::tokens::Density::Roomy,
                        _ => imzero2_egui::style::tokens::Density::Standard,
                    },
                );
                c.request_repaint();
            }
            FuncProcId::SetVideoPipeline => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SetVideoPipeline");
                // arguments
                let mut codec = self.io.read_plain_u32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    self.video_pipeline_request = Some(codec as u8);
                }
            }
            FuncProcId::SetWindowCollapsed => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SetWindowCollapsed");
                // arguments
                let i = self.read_id()?;
                let mut collapsed = self.io.read_plain_b()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:306 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                let collapsing_id = i.with("collapsing");
                let mut state = egui::collapsing_header::CollapsingState::load_with_default_open(
                    c,
                    collapsing_id,
                    true,
                );
                state.set_open(!collapsed);
                state.store(c);
            }
            FuncProcId::ShowDebugTools => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::ShowDebugTools");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:29 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                if u.is_some() {
                    self.render_debug_tools(c, u.as_mut().unwrap());
                }
            }
            FuncProcId::SliderF64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SliderF64");
                // arguments
                let i = self.read_id()?;
                let mut val = self.io.read_plain_f64()?;
                let mut range_begin_incl = self.io.read_plain_f64()?;
                let mut range_end_incl = self.io.read_plain_f64()?;
                // construct

                let mut w = egui::Slider::new(&mut val, range_begin_incl..=range_end_incl);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(SliderF64BuilderMethodId::from_repr)?;
                    match m {
                        SliderF64BuilderMethodId::Build => {
                            break;
                        }
                        SliderF64BuilderMethodId::ShowValue => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::ShowValue");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.show_value(enabled);
                        }
                        SliderF64BuilderMethodId::Prefix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Prefix");
                            let mut prefix = self.io.read_plain_s()?;
                            w = w.prefix(prefix);
                        }
                        SliderF64BuilderMethodId::Suffix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Suffix");
                            let mut suffix = self.io.read_plain_s()?;
                            w = w.suffix(suffix);
                        }
                        SliderF64BuilderMethodId::Text => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Text");
                            let mut text = self.io.read_plain_s()?;
                            w = w.text(text);
                        }
                        SliderF64BuilderMethodId::Vertical => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Vertical");
                            w = w.vertical();
                        }
                        SliderF64BuilderMethodId::Logarithmic => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Logarithmic");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.logarithmic(enabled);
                        }
                        SliderF64BuilderMethodId::SmallestPositive => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderF64BuilderMethodId::SmallestPositive"
                            );
                            let mut smallest_num = self.io.read_plain_f64()?;
                            w = w.smallest_positive(smallest_num);
                        }
                        SliderF64BuilderMethodId::LargestFinite => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::LargestFinite");
                            let mut largest_num = self.io.read_plain_f64()?;
                            w = w.largest_finite(largest_num);
                        }
                        SliderF64BuilderMethodId::SmartAim => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::SmartAim");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.smart_aim(enabled);
                        }
                        SliderF64BuilderMethodId::DragValueSpeed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderF64BuilderMethodId::DragValueSpeed"
                            );
                            let mut speed = self.io.read_plain_f64()?;
                            w = w.drag_value_speed(speed);
                        }
                        SliderF64BuilderMethodId::MinDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::MinDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:585 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.min_decimals(digits as usize);
                        }
                        SliderF64BuilderMethodId::MaxDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::MaxDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:586 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.max_decimals(digits as usize);
                        }
                        SliderF64BuilderMethodId::FixedDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::FixedDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:587 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fixed_decimals(digits as usize);
                        }
                        SliderF64BuilderMethodId::TrailingFill => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::TrailingFill");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.trailing_fill(enabled);
                        }
                        SliderF64BuilderMethodId::Binary => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Binary");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:589 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.binary(min_width as usize, twos_complement);
                        }
                        SliderF64BuilderMethodId::Octal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Octal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:590 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.octal(min_width as usize, twos_complement);
                        }
                        SliderF64BuilderMethodId::Hexadecimal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Hexadecimal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            let mut upper = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:591 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.hexadecimal(min_width as usize, twos_complement, upper);
                        }
                        SliderF64BuilderMethodId::Integer => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderF64BuilderMethodId::Integer");
                            w = w.integer();
                        }
                        SliderF64BuilderMethodId::UpdateWhileEditing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderF64BuilderMethodId::UpdateWhileEditing"
                            );
                            let mut update = self.io.read_plain_b()?;
                            w = w.update_while_editing(update);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:35 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWrappedWidgetRustOnEvent(...)
self.apply_widget(imzero2_egui::style::slider::IdsSlider(w),u,f,Some(i));
                if resp.is_some() && resp.unwrap().changed() {
                    // generating location: egui2_definition_d_widgets.go:602 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r9_f64_push(i.value(), val);
                }
            }
            FuncProcId::SliderI64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SliderI64");
                // arguments
                let i = self.read_id()?;
                let mut val = self.io.read_plain_i64()?;
                let mut range_begin_incl = self.io.read_plain_i64()?;
                let mut range_end_incl = self.io.read_plain_i64()?;
                // construct

                let mut w = egui::Slider::new(&mut val, range_begin_incl..=range_end_incl);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(SliderI64BuilderMethodId::from_repr)?;
                    match m {
                        SliderI64BuilderMethodId::Build => {
                            break;
                        }
                        SliderI64BuilderMethodId::ShowValue => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::ShowValue");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.show_value(enabled);
                        }
                        SliderI64BuilderMethodId::Prefix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Prefix");
                            let mut prefix = self.io.read_plain_s()?;
                            w = w.prefix(prefix);
                        }
                        SliderI64BuilderMethodId::Suffix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Suffix");
                            let mut suffix = self.io.read_plain_s()?;
                            w = w.suffix(suffix);
                        }
                        SliderI64BuilderMethodId::Text => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Text");
                            let mut text = self.io.read_plain_s()?;
                            w = w.text(text);
                        }
                        SliderI64BuilderMethodId::Vertical => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Vertical");
                            w = w.vertical();
                        }
                        SliderI64BuilderMethodId::Logarithmic => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Logarithmic");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.logarithmic(enabled);
                        }
                        SliderI64BuilderMethodId::SmallestPositive => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderI64BuilderMethodId::SmallestPositive"
                            );
                            let mut smallest_num = self.io.read_plain_f64()?;
                            w = w.smallest_positive(smallest_num);
                        }
                        SliderI64BuilderMethodId::LargestFinite => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::LargestFinite");
                            let mut largest_num = self.io.read_plain_f64()?;
                            w = w.largest_finite(largest_num);
                        }
                        SliderI64BuilderMethodId::SmartAim => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::SmartAim");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.smart_aim(enabled);
                        }
                        SliderI64BuilderMethodId::DragValueSpeed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderI64BuilderMethodId::DragValueSpeed"
                            );
                            let mut speed = self.io.read_plain_f64()?;
                            w = w.drag_value_speed(speed);
                        }
                        SliderI64BuilderMethodId::MinDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::MinDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:585 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.min_decimals(digits as usize);
                        }
                        SliderI64BuilderMethodId::MaxDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::MaxDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:586 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.max_decimals(digits as usize);
                        }
                        SliderI64BuilderMethodId::FixedDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::FixedDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:587 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fixed_decimals(digits as usize);
                        }
                        SliderI64BuilderMethodId::TrailingFill => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::TrailingFill");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.trailing_fill(enabled);
                        }
                        SliderI64BuilderMethodId::Binary => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Binary");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:589 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.binary(min_width as usize, twos_complement);
                        }
                        SliderI64BuilderMethodId::Octal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Octal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:590 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.octal(min_width as usize, twos_complement);
                        }
                        SliderI64BuilderMethodId::Hexadecimal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Hexadecimal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            let mut upper = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:591 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.hexadecimal(min_width as usize, twos_complement, upper);
                        }
                        SliderI64BuilderMethodId::Integer => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderI64BuilderMethodId::Integer");
                            w = w.integer();
                        }
                        SliderI64BuilderMethodId::UpdateWhileEditing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderI64BuilderMethodId::UpdateWhileEditing"
                            );
                            let mut update = self.io.read_plain_b()?;
                            w = w.update_while_editing(update);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:35 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWrappedWidgetRustOnEvent(...)
self.apply_widget(imzero2_egui::style::slider::IdsSlider(w),u,f,Some(i));
                if resp.is_some() && resp.unwrap().changed() {
                    // generating location: egui2_definition_d_widgets.go:602 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r9_i64_push(i.value(), val);
                }
            }
            FuncProcId::SliderU64 => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SliderU64");
                // arguments
                let i = self.read_id()?;
                let mut val = self.io.read_plain_u64()?;
                let mut range_begin_incl = self.io.read_plain_u64()?;
                let mut range_end_incl = self.io.read_plain_u64()?;
                // construct

                let mut w = egui::Slider::new(&mut val, range_begin_incl..=range_end_incl);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(SliderU64BuilderMethodId::from_repr)?;
                    match m {
                        SliderU64BuilderMethodId::Build => {
                            break;
                        }
                        SliderU64BuilderMethodId::ShowValue => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::ShowValue");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.show_value(enabled);
                        }
                        SliderU64BuilderMethodId::Prefix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Prefix");
                            let mut prefix = self.io.read_plain_s()?;
                            w = w.prefix(prefix);
                        }
                        SliderU64BuilderMethodId::Suffix => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Suffix");
                            let mut suffix = self.io.read_plain_s()?;
                            w = w.suffix(suffix);
                        }
                        SliderU64BuilderMethodId::Text => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Text");
                            let mut text = self.io.read_plain_s()?;
                            w = w.text(text);
                        }
                        SliderU64BuilderMethodId::Vertical => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Vertical");
                            w = w.vertical();
                        }
                        SliderU64BuilderMethodId::Logarithmic => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Logarithmic");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.logarithmic(enabled);
                        }
                        SliderU64BuilderMethodId::SmallestPositive => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderU64BuilderMethodId::SmallestPositive"
                            );
                            let mut smallest_num = self.io.read_plain_f64()?;
                            w = w.smallest_positive(smallest_num);
                        }
                        SliderU64BuilderMethodId::LargestFinite => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::LargestFinite");
                            let mut largest_num = self.io.read_plain_f64()?;
                            w = w.largest_finite(largest_num);
                        }
                        SliderU64BuilderMethodId::SmartAim => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::SmartAim");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.smart_aim(enabled);
                        }
                        SliderU64BuilderMethodId::DragValueSpeed => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderU64BuilderMethodId::DragValueSpeed"
                            );
                            let mut speed = self.io.read_plain_f64()?;
                            w = w.drag_value_speed(speed);
                        }
                        SliderU64BuilderMethodId::MinDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::MinDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:585 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.min_decimals(digits as usize);
                        }
                        SliderU64BuilderMethodId::MaxDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::MaxDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:586 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.max_decimals(digits as usize);
                        }
                        SliderU64BuilderMethodId::FixedDecimals => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::FixedDecimals");
                            let mut digits = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:587 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.fixed_decimals(digits as usize);
                        }
                        SliderU64BuilderMethodId::TrailingFill => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::TrailingFill");
                            let mut enabled = self.io.read_plain_b()?;
                            w = w.trailing_fill(enabled);
                        }
                        SliderU64BuilderMethodId::Binary => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Binary");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:589 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.binary(min_width as usize, twos_complement);
                        }
                        SliderU64BuilderMethodId::Octal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Octal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:590 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.octal(min_width as usize, twos_complement);
                        }
                        SliderU64BuilderMethodId::Hexadecimal => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Hexadecimal");
                            let mut min_width = self.io.read_plain_u32()?;
                            let mut twos_complement = self.io.read_plain_b()?;
                            let mut upper = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:591 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.hexadecimal(min_width as usize, twos_complement, upper);
                        }
                        SliderU64BuilderMethodId::Integer => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SliderU64BuilderMethodId::Integer");
                            w = w.integer();
                        }
                        SliderU64BuilderMethodId::UpdateWhileEditing => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match SliderU64BuilderMethodId::UpdateWhileEditing"
                            );
                            let mut update = self.io.read_plain_b()?;
                            w = w.update_while_editing(update);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                let resp =
// generating location: egui2_definition_d_codeblocks.go:35 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWrappedWidgetRustOnEvent(...)
self.apply_widget(imzero2_egui::style::slider::IdsSlider(w),u,f,Some(i));
                if resp.is_some() && resp.unwrap().changed() {
                    // generating location: egui2_definition_d_widgets.go:602 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                    self.r9_u64_push(i.value(), val);
                }
            }
            FuncProcId::Spinner => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Spinner");
                // arguments
                // construct

                let mut w = egui::Spinner::new();
                // methods
                loop {
                    let (m, _) = self.read_from_repr(SpinnerBuilderMethodId::from_repr)?;
                    match m {
                        SpinnerBuilderMethodId::Build => {
                            break;
                        }
                        SpinnerBuilderMethodId::Size => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match SpinnerBuilderMethodId::Size");
                            let mut size = self.io.read_plain_f32()?;
                            w = w.size(size);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_codeblocks.go:24 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.applyCodeWidgetRust(...)
                self.apply_widget(w, u, f, None);
            }
            FuncProcId::StyledSections => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::StyledSections");
                // arguments
                // construct

                let mut w = // generating location: egui2_definition_d_code_view.go:71 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
{
	self.r24_styled_sections.clear();
	()
};
                // methods
                loop {
                    let (m, _) = self.read_from_repr(StyledSectionsBuilderMethodId::from_repr)?;
                    match m {
                        StyledSectionsBuilderMethodId::Build => {
                            break;
                        }
                        StyledSectionsBuilderMethodId::Section => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match StyledSectionsBuilderMethodId::Section");
                            let mut byte_start = self.io.read_plain_u32()?;
                            let mut byte_stop = self.io.read_plain_u32()?;
                            let mut flags = self.io.read_plain_u32()?;

                            let col = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                self.r11_color32
                            };
                            // generating location: egui2_definition_d_code_view.go:55 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
                            self.r24_styled_sections.push(text_edit_highlight::StyledSection {
                                byte_start,
                                byte_stop,
                                flags,
                                color: col,
                                family: text_edit_highlight::FONT_FAMILY_INHERIT,
                                size: 0.0,
                            });
                        }
                        StyledSectionsBuilderMethodId::SectionFont => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match StyledSectionsBuilderMethodId::SectionFont"
                            );
                            let mut byte_start = self.io.read_plain_u32()?;
                            let mut byte_stop = self.io.read_plain_u32()?;
                            let mut family = self.io.read_plain_u32()?;
                            let mut size = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_code_view.go:68 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsCodeView(...)
                            self.r24_styled_sections.push(text_edit_highlight::StyledSection {
                                byte_start,
                                byte_stop,
                                flags: text_edit_highlight::STYLE_FONT,
                                color: egui::Color32::TRANSPARENT,
                                family,
                                size,
                            });
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
            }
            FuncProcId::SurrenderFocus => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::SurrenderFocus");
                // arguments
                let mut id = self.io.read_plain_u64()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_keys.go:201 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsKeys(...)

                self.surrender_focus_by_id(c, id);
            }
            FuncProcId::Table => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Table");
                // arguments
                let i = self.read_id()?;
                let mut row_height = self.io.read_plain_f32()?;
                let mut num_rows = self.io.read_plain_u64()?;
                // construct

                let mut w = TableConfig::new(row_height, num_rows);
                let mut apply_widths_epoch: Option<u32> = None;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(TableBuilderMethodId::from_repr)?;
                    match m {
                        TableBuilderMethodId::Build => {
                            break;
                        }
                        TableBuilderMethodId::Striped => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableBuilderMethodId::Striped");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table.go:149 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsTableBlock(...)
                            w.striped = val;
                        }
                        TableBuilderMethodId::Vscroll => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableBuilderMethodId::Vscroll");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table.go:151 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsTableBlock(...)
                            w.vscroll = val;
                        }
                        TableBuilderMethodId::ScrollToRow => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableBuilderMethodId::ScrollToRow");
                            let mut row = self.io.read_plain_u64()?;
                            // generating location: egui2_definition_d_table.go:153 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsTableBlock(...)
                            w.scroll_to_row = Some(row as usize);
                        }
                        TableBuilderMethodId::MinScrolledHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableBuilderMethodId::MinScrolledHeight");
                            let mut val = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:155 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsTableBlock(...)
                            w.min_scrolled_height = val;
                        }
                        TableBuilderMethodId::MaxScrollHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableBuilderMethodId::MaxScrollHeight");
                            let mut val = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:157 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsTableBlock(...)
                            w.max_scroll_height = val;
                        }
                        TableBuilderMethodId::ApplyWidths => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableBuilderMethodId::ApplyWidths");
                            let mut epoch = self.io.read_plain_u32()?;
                            apply_widths_epoch = Some(epoch);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_table.go:180 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsTableBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    // The node's widget id becomes an egui Ui id scope for the duration of
                    // the table. egui_extras derives its per-table state — column widths,
                    // resize drags, scroll offset — from ui.id() plus a CONSTANT salt
                    // ("__table_state"), so two tables drawn under one Ui land on one
                    // state id: check_for_id_clash fires every frame, and because
                    // TableState::load discards state whose column count does not match,
                    // two tables of differing widths wipe each other's widths on every
                    // frame and no resize can ever stick. TableBuilder::id_salt would
                    // separate the state but not the double-click-to-autosize probe,
                    // which reads an unsalted ui.id().with("resize_column") — push_id
                    // moves ui.id() itself and so covers both.
                    ui.push_id(i, |ui| {
                        let col_count = self.table_columns.len();
                        let num_rows = w.num_rows;
                        let row_height = w.row_height;

                        let mut builder = egui_extras::TableBuilder::new(ui);
                        for col in self.table_columns.drain(..) {
                            builder = builder.column(col);
                        }
                        if w.striped {
                            builder = builder.striped(true);
                        }
                        // Both arms, not just the true one. egui_extras defaults vscroll ON,
                        // so a one-sided apply made Vscroll(false) a silent no-op and a long
                        // table always became a nested scroll region — capturing the wheel
                        // inside a document pane that is itself scrolling. TableConfig::new
                        // also defaults vscroll true, so the else arm fires only for an
                        // explicit false and no existing caller moves.
                        if w.vscroll {
                            builder = builder.vscroll(true);
                        } else {
                            builder = builder.vscroll(false);
                        }
                        if let Some(row) = w.scroll_to_row {
                            builder = builder.scroll_to_row(row, None);
                        }
                        if w.min_scrolled_height > 0.0 {
                            builder = builder.min_scrolled_height(w.min_scrolled_height);
                        }
                        if w.max_scroll_height > 0.0 {
                            builder = builder.max_scroll_height(w.max_scroll_height);
                        }

                        // Width apply (ADR-0151 §SD4). Must sit before header()/body(): those
                        // are what call TableState::load, and reset() only has an effect if the
                        // state is already gone by then. reset() addresses ui.id().with(id_salt),
                        // the same id load() reads, so the push_id above covers both.
                        if let Some(epoch) = apply_widths_epoch {
                            let gid = i.value();
                            if !self.width_epoch_matches(gid, epoch) {
                                builder.reset();
                                self.set_width_epoch(gid, epoch);
                            }
                        }

                        let cells: Vec<TableCell> = self.table_cells.drain(..).collect();
                        let header_texts: Vec<String> = self.table_header_texts.drain(..).collect();
                        let aligns: Vec<egui::Align> = self.table_column_aligns.drain(..).collect();

                        if header_texts.is_empty() {
                            builder.body(|body| {
                                body.rows(row_height, num_rows, |mut row| {
                                    let row_idx = row.index();
                                    let cell_offset = row_idx * col_count;
                                    for col_idx in 0..col_count {
                                        let cell_idx = cell_offset + col_idx;
                                        row.col(|ui| {
                                            if cell_idx < cells.len() {
                                                table_cell_aligned(
                                                    ui,
                                                    aligns.get(col_idx).copied(),
                                                    |ui| cells[cell_idx].render(ui),
                                                );
                                            }
                                        });
                                    }
                                });
                            });
                        } else {
                            builder
                                .header(row_height, |mut header| {
                                    for (col_idx, ht) in header_texts.iter().enumerate() {
                                        header.col(|ui| {
                                            table_cell_aligned(
                                                ui,
                                                aligns.get(col_idx).copied(),
                                                |ui| {
                                                    ui.heading(ht.as_str());
                                                },
                                            );
                                        });
                                    }
                                })
                                .body(|body| {
                                    body.rows(row_height, num_rows, |mut row| {
                                        let row_idx = row.index();
                                        let cell_offset = row_idx * col_count;
                                        for col_idx in 0..col_count {
                                            let cell_idx = cell_offset + col_idx;
                                            row.col(|ui| {
                                                if cell_idx < cells.len() {
                                                    table_cell_aligned(
                                                        ui,
                                                        aligns.get(col_idx).copied(),
                                                        |ui| cells[cell_idx].render(ui),
                                                    );
                                                }
                                            });
                                        }
                                    });
                                });
                        }
                    });
                } else {
                    self.table_columns.clear();
                    self.table_column_aligns.clear();
                    self.table_header_texts.clear();
                    self.table_cells.clear();
                }
            }
            FuncProcId::TableCellRichText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::TableCellRichText");
                // arguments

                let widget_text = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r1_widget_text)
                };
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.table_cells.push(TableCell::RichText(widget_text));
            }
            FuncProcId::TableCellText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::TableCellText");
                // arguments
                let mut text = self.io.read_plain_s()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.table_cells.push(TableCell::Text(text));
            }
            FuncProcId::TableColumn => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::TableColumn");
                // arguments
                // construct

                let mut w = egui_extras::Column::auto();
                let mut align = egui::Align::Min;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(TableColumnBuilderMethodId::from_repr)?;
                    match m {
                        TableColumnBuilderMethodId::Build => {
                            break;
                        }
                        TableColumnBuilderMethodId::Auto => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::Auto");
                            // generating location: egui2_definition_d_table.go:56 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::auto();
                        }
                        TableColumnBuilderMethodId::Exact => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::Exact");
                            let mut width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:58 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::exact(width);
                        }
                        TableColumnBuilderMethodId::Initial => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::Initial");
                            let mut width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:60 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::initial(width);
                        }
                        TableColumnBuilderMethodId::Remainder => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::Remainder");
                            // generating location: egui2_definition_d_table.go:62 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = egui_extras::Column::remainder();
                        }
                        TableColumnBuilderMethodId::AtLeast => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::AtLeast");
                            let mut min_width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:64 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.at_least(min_width);
                        }
                        TableColumnBuilderMethodId::AtMost => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::AtMost");
                            let mut max_width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_table.go:66 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.at_most(max_width);
                        }
                        TableColumnBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::Resizable");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table.go:68 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.resizable(val);
                        }
                        TableColumnBuilderMethodId::ClipContents => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match TableColumnBuilderMethodId::ClipContents"
                            );
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_table.go:70 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.eguiExtrasColumnMethods(...)
                            w = w.clip(val);
                        }
                        TableColumnBuilderMethodId::AlignCenter => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::AlignCenter");
                            align = egui::Align::Center;
                        }
                        TableColumnBuilderMethodId::AlignRight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TableColumnBuilderMethodId::AlignRight");
                            align = egui::Align::Max;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_table.go:90 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsTableRegistered(...)
                self.table_columns.push(w);
                self.table_column_aligns.push(align);
            }
            FuncProcId::TableHeaderText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::TableHeaderText");
                // arguments
                let mut text = self.io.read_plain_s()?;
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                self.table_header_texts.push(text);
            }
            FuncProcId::TextEdit => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::TextEdit");
                // arguments
                let i = self.read_id()?;
                let mut text = self.io.read_plain_s()?;
                let mut multiline = self.io.read_plain_b()?;
                // construct

                let mut w = // generating location: egui2_definition_d_widgets.go:913 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
if multiline { egui::TextEdit::multiline(&mut text).id(i) } else { egui::TextEdit::singleline(&mut text).id(i) };
                let mut te_lock_tab = false;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(TextEditBuilderMethodId::from_repr)?;
                    match m {
                        TextEditBuilderMethodId::Build => {
                            break;
                        }
                        TextEditBuilderMethodId::CodeEditor => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::CodeEditor");
                            w = w.code_editor();
                        }
                        TextEditBuilderMethodId::Frame => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::Frame");
                            let mut frame = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_widgets.go:762 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            if !frame {
                                w = w.frame(egui::Frame::NONE);
                            }
                        }
                        TextEditBuilderMethodId::HintText => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::HintText");
                            let mut hint = self.io.read_plain_s()?;
                            w = w.hint_text(hint);
                        }
                        TextEditBuilderMethodId::AccessibleName => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::AccessibleName");
                            let mut name = self.io.read_plain_s()?;
                            self.text_edit_pending_accessible_name = Some(name);
                        }
                        TextEditBuilderMethodId::Password => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::Password");
                            let mut password = self.io.read_plain_b()?;
                            w = w.password(password);
                        }
                        TextEditBuilderMethodId::Interactive => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::Interactive");
                            let mut interactive = self.io.read_plain_b()?;
                            w = w.interactive(interactive);
                        }
                        TextEditBuilderMethodId::DesiredWidth => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::DesiredWidth");
                            let mut width = self.io.read_plain_f32()?;
                            w = w.desired_width(width);
                        }
                        TextEditBuilderMethodId::DesiredRows => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::DesiredRows");
                            let mut rows = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:777 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.desired_rows(rows as usize);
                        }
                        TextEditBuilderMethodId::LockFocus => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::LockFocus");
                            let mut lock = self.io.read_plain_b()?;
                            te_lock_tab = lock;
                        }
                        TextEditBuilderMethodId::CursorAtEnd => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::CursorAtEnd");
                            let mut val = self.io.read_plain_b()?;
                            w = w.cursor_at_end(val);
                        }
                        TextEditBuilderMethodId::ClipText => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::ClipText");
                            let mut val = self.io.read_plain_b()?;
                            w = w.clip_text(val);
                        }
                        TextEditBuilderMethodId::CharLimit => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::CharLimit");
                            let mut chars = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:785 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w = w.char_limit(chars as usize);
                        }
                        TextEditBuilderMethodId::InsertAtCursor => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::InsertAtCursor");
                            let mut snippet = self.io.read_plain_s()?;
                            self.text_edit_pending_insert = Some(snippet);
                        }
                        TextEditBuilderMethodId::HighlightJob => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::HighlightJob");

                            let job = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                std::mem::take(&mut self.r12_code_view_job)
                            };
                            self.text_edit_pending_highlight = Some(job);
                        }
                        TextEditBuilderMethodId::SectionStyled => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::SectionStyled");

                            let styled = {
                                let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                                let u2: &mut Option<&mut egui::Ui> = &mut None;
                                if u2.is_some() {
                                    self.interpret_inner(c, u2, &f2, d + 1)?;
                                } else {
                                    self.interpret_inner(c, u, &f2, d + 1)?;
                                }

                                std::mem::take(&mut self.r24_styled_sections)
                            };
                            self.text_edit_pending_styled = Some(styled);
                        }
                        TextEditBuilderMethodId::NoWrapLayout => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::NoWrapLayout");
                            self.text_edit_pending_no_wrap = true;
                        }
                        TextEditBuilderMethodId::ReportCursor => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::ReportCursor");
                            self.text_edit_pending_report_cursor = true;
                        }
                        TextEditBuilderMethodId::ReportCursorRects => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match TextEditBuilderMethodId::ReportCursorRects"
                            );
                            self.text_edit_pending_report_rects = true;
                        }
                        TextEditBuilderMethodId::SetCursor => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::SetCursor");
                            let mut sel = self.io.read_plain_u64()?;
                            let mut focus = self.io.read_plain_b()?;
                            self.text_edit_pending_set_cursor = Some((sel, focus));
                        }
                        TextEditBuilderMethodId::CaptureTab => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::CaptureTab");
                            self.text_edit_pending_capture_tab = true;
                        }
                        TextEditBuilderMethodId::CaptureKeys => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TextEditBuilderMethodId::CaptureKeys");
                            let mut mask = self.io.read_plain_u64()?;
                            self.text_edit_pending_capture_keys = mask;
                        }
                        TextEditBuilderMethodId::CaptureKeyChords => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match TextEditBuilderMethodId::CaptureKeyChords"
                            );
                            let mut mask = self.io.read_plain_u64()?;
                            let mut mods = self.io.read_plain_u8()?;
                            self.text_edit_pending_capture_chords = (mask, mods);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:921 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                // ADR-0130: builder methods stashed an evaluated CodeViewJob on
                // self.text_edit_pending_highlight, the L3 overlay list on
                // self.text_edit_pending_styled, and the no-wrap switch on
                // self.text_edit_pending_no_wrap. Build the layouter closure as a stack
                // local — closure and widget are same-scope locals, and the widget is
                // consumed by apply below, so the &mut FnMut borrow stays sound.
                //
                // The styled list and the no-wrap switch are taken unconditionally so
                // neither leaks into the next TextEdit; they only reach a layouter when a
                // highlight job is present, which is the only thing that installs one.
                let styled_sections = self.text_edit_pending_styled.take().unwrap_or_default();
                let no_wrap_layout = std::mem::take(&mut self.text_edit_pending_no_wrap);
                let mut hl_layouter = self.text_edit_pending_highlight.take().map(|job| {
                    crate::imzero2::text_edit_highlight::make_layouter(
                        job,
                        styled_sections,
                        no_wrap_layout,
                    )
                });
                if let Some(cl) = hl_layouter.as_mut() {
                    w = w.layouter(cl);
                }
                // captureTab / captureKeys / captureKeyChords: consume matched key presses
                // from the input queue BEFORE the TextEdit sees them, preserving each event's
                // own modifiers and repeat edge.
                {
                    let mut te_mask = std::mem::take(&mut self.text_edit_pending_capture_keys);
                    if std::mem::take(&mut self.text_edit_pending_capture_tab) {
                        te_mask |=
                            1u64 << crate::imzero2::keycodes::imzero_key_code(egui::Key::Tab);
                    }
                    let (te_chord_mask, te_chord_mods) =
                        std::mem::take(&mut self.text_edit_pending_capture_chords);
                    // egui takes the focus away on Escape at the start of a pass, before any
                    // capture looks for a focused field, unless the field claimed the key the
                    // pass before (ADR-0433 SD2). A field that captures Escape claims it, as a
                    // focusable frame does; a chord is no bare Escape and claims nothing.
                    w = w.event_filter(crate::imzero2::text_edit_filter::text_edit_event_filter(
                        te_mask,
                        te_lock_tab,
                    ));
                    if te_mask != 0 || te_chord_mask != 0 {
                        if let Some(ctx) = u.as_deref().map(|ui| ui.ctx().clone()) {
                            if ctx.memory(|m| m.has_focus(i)) {
                                self.capture_keys_from_ctx(
                                    &ctx,
                                    i.value(),
                                    te_mask,
                                    te_chord_mask,
                                    te_chord_mods,
                                    false,
                                );
                            }
                        }
                    }
                }
                let out = self.apply_text_edit(w, u, f, Some(i));
                // accessibleName: TextEdit::show filled the node from its WidgetInfo, which
                // carries the hint as placeholder and no label. Setting the label afterwards
                // on the same node names the input without touching the placeholder. Taken
                // unconditionally so a name never leaks onto the next TextEdit; does nothing
                // while AccessKit is off.
                if let Some(name) = self.text_edit_pending_accessible_name.take() {
                    if let Some(o) = out.as_ref() {
                        o.response.ctx.accesskit_node_builder(o.response.id, |b| b.set_label(name));
                    }
                }
                let mut changed = out.as_ref().map(|o| o.response.changed()).unwrap_or(false);
                // A builder method stashed the snippet on self.text_edit_pending_insert.
                // Splice it at the editor's persisted caret (replacing any selection) and
                // force the push: a programmatic edit never sets egui's .changed(). With no
                // stored cursor (editor never focused) we append at end.
                if let Some(ins) = self.text_edit_pending_insert.take() {
                    let ctx_opt = u.as_deref().map(|ui| ui.ctx().clone());
                    let end = text.chars().count();
                    let range = ctx_opt
                        .as_ref()
                        .and_then(|ctx| egui::text_edit::TextEditState::load(ctx, i))
                        .and_then(|st| st.cursor.char_range())
                        // egui 0.35 returns a Range<CharIndex>; splice_text_at_cursor works in
                        // plain usize, so unwrap the newtype at this boundary.
                        .map(|cr| {
                            let r = cr.as_sorted_char_range();
                            r.start.0..r.end.0
                        })
                        .unwrap_or(end..end);
                    let caret = splice_text_at_cursor(&mut text, &ins, range);
                    if let Some(ctx) = ctx_opt {
                        if let Some(mut st) = egui::text_edit::TextEditState::load(&ctx, i) {
                            st.cursor.set_char_range(Some(egui::text::CCursorRange::one(
                                egui::text::CCursor::new(caret),
                            )));
                            st.store(&ctx, i);
                        }
                    }
                    changed = true;
                }
                // setCursor: write the caret / selection the caller asked for.
                //
                // Placed HERE deliberately, between the two blocks it sits among. After the
                // insert, so an explicit position wins over the caret the splice would have
                // left behind when a frame carries both. Before the report, so this frame's
                // report already reflects it and Go is never told a caret it just replaced.
                //
                // Both halves are clamped to the buffer and then sorted, so a stale range
                // from a longer buffer lands at the end rather than panicking the char
                // splice — this arrives from Go one frame after the text it described.
                //
                // What this does NOT do is scroll the caret into view. egui only scrolls when
                // the widget has focus AND either the response changed or its selection
                // changed (text_edit/builder.rs). That selection-changed test compares two
                // reads of the same stored state within one frame, so a range stored from
                // outside reads back equal and is invisible to it. Revealing an off-screen
                // caret needs the galley, which lives on the other side of this seam.
                if let Some((packed, want_focus)) = self.text_edit_pending_set_cursor.take() {
                    if let Some(ctx) = u.as_deref().map(|ui| ui.ctx().clone()) {
                        let end = text.chars().count();
                        let a = ((packed & 0xffff_ffff) as usize).min(end);
                        let b = ((packed >> 32) as usize).min(end);
                        let (lo, hi) = if a <= b { (a, b) } else { (b, a) };
                        let mut st =
                            egui::text_edit::TextEditState::load(&ctx, i).unwrap_or_default();
                        st.cursor.set_char_range(Some(egui::text::CCursorRange::two(
                            egui::text::CCursor::new(lo),
                            egui::text::CCursor::new(hi),
                        )));
                        st.store(&ctx, i);
                        if want_focus {
                            ctx.memory_mut(|m| m.request_focus(i));
                        }
                    }
                }
                // ADR-0130 L3 caret report: push the persisted cursor's sorted CHAR range
                // packed low=start / high=end. Runs BEFORE the text push below, which moves
                // the buffer out. Unconditional while the method is present — a caret move
                // with no text change must still be reported, and change detection around
                // end-of-frame value application never fires. No stored state (the editor
                // was never focused) reports (end, end), matching the insert path's
                // convention above; Go clamps against its own copy of the buffer.
                if std::mem::take(&mut self.text_edit_pending_report_cursor) {
                    const CARET_HALF_MAX: u64 = 0xffff_ffff;
                    let end = text.chars().count() as u64;
                    let (cs, ce) = u
                        .as_deref()
                        .map(|ui| ui.ctx().clone())
                        .and_then(|ctx| egui::text_edit::TextEditState::load(&ctx, i))
                        .and_then(|st| st.cursor.char_range())
                        .map(|cr| {
                            let r = cr.as_sorted_char_range();
                            (r.start.0 as u64, r.end.0 as u64)
                        })
                        .unwrap_or((end, end));
                    self.r9_u64_push(
                        i.value(),
                        cs.min(CARET_HALF_MAX) | (ce.min(CARET_HALF_MAX) << 32),
                    );
                }
                // reportCursorRects: the galley this frame laid out, read before the text
                // moves out below. The cursor range is egui's own, primary first — the end
                // the person moved — so a selection's direction is kept. The output
                // carries a range only while the widget has focus; without focus the
                // persisted state's range stands, the one the caret report reads, so a
                // popup that takes focus from the editor does not see the caret jump; no
                // range at all (the editor was never focused) reports the text's end, as
                // the caret report does. Galley coordinates are translated to the screen
                // by galley_pos.
                if std::mem::take(&mut self.text_edit_pending_report_rects) {
                    if let Some(o) = out.as_ref() {
                        let end = egui::text::CCursor::new(text.chars().count());
                        let (p, s) = o
                            .cursor_range
                            .or_else(|| o.state.cursor.char_range())
                            .map(|cr| (cr.primary, cr.secondary))
                            .unwrap_or((end, end));
                        let off = o.galley_pos.to_vec2();
                        let pr = o.galley.pos_from_cursor(p).translate(off);
                        let sr = o.galley.pos_from_cursor(s).translate(off);
                        let tr = egui::Rect::from_min_size(o.galley_pos, o.galley.size());
                        let row = o.galley.layout_from_cursor(p).row as u32;
                        let rows = o.galley.rows.len() as u32;
                        self.r28_text_rect_push(
                            i.value(),
                            [pr, sr, tr, o.text_clip_rect],
                            row,
                            rows,
                        );
                    }
                }
                if changed {
                    self.r9_s_push(i.value(), text);
                }
            }
            FuncProcId::TimeRangePicker => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::TimeRangePicker");
                // arguments
                let i = self.read_id()?;
                let mut from_initial = self.io.read_plain_s()?;
                let mut to_initial = self.io.read_plain_s()?;
                // construct

                let mut w = crate::imzero2::time_range_picker::TimeRangePickerRequest::default();
                // methods
                loop {
                    let (m, _) = self.read_from_repr(TimeRangePickerBuilderMethodId::from_repr)?;
                    match m {
                        TimeRangePickerBuilderMethodId::Build => {
                            break;
                        }
                        TimeRangePickerBuilderMethodId::AddPreset => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match TimeRangePickerBuilderMethodId::AddPreset"
                            );
                            let mut label = self.io.read_plain_s()?;
                            let mut from_sql = self.io.read_plain_s()?;
                            let mut to_sql = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:1158 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.presets.push(crate::imzero2::time_range_picker::PresetEntry {
                                label,
                                from_sql,
                                to_sql,
                            });
                        }
                        TimeRangePickerBuilderMethodId::Tz => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TimeRangePickerBuilderMethodId::Tz");
                            let mut zone = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_widgets.go:1159 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.tz = Some(zone);
                        }
                        TimeRangePickerBuilderMethodId::RefreshInterval => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match TimeRangePickerBuilderMethodId::RefreshInterval"
                            );
                            let mut interval_ms = self.io.read_plain_u32()?;
                            // generating location: egui2_definition_d_widgets.go:1160 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.refresh_interval_ms = Some(interval_ms);
                        }
                        TimeRangePickerBuilderMethodId::EvaluatedBounds => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match TimeRangePickerBuilderMethodId::EvaluatedBounds"
                            );
                            let mut from_ms = self.io.read_plain_i64()?;
                            let mut to_ms = self.io.read_plain_i64()?;
                            // generating location: egui2_definition_d_widgets.go:1169 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                            w.evaluated_from_ms = Some(from_ms);
                            w.evaluated_to_ms = Some(to_ms);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:1174 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidget(...)
                self.apply_time_range_picker(w, u, f, i, from_initial, to_initial);
            }
            FuncProcId::TintedScope => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::TintedScope");
                // arguments
                let i = self.read_id()?;
                let mut col = self.io.read_plain_u32()?;
                // construct

                let mut w = 0u8;
                let mut sense_click: bool = false;
                let mut stroke_set: bool = false;
                let mut stroke_width: f32 = 0.0;
                let mut stroke_col_u32: u32 = 0;
                let mut outer_margin: f32 = 0.0;
                let mut inner_margin: f32 = 0.0;
                // methods
                loop {
                    let (m, _) = self.read_from_repr(TintedScopeBuilderMethodId::from_repr)?;
                    match m {
                        TintedScopeBuilderMethodId::Build => {
                            break;
                        }
                        TintedScopeBuilderMethodId::SenseClick => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TintedScopeBuilderMethodId::SenseClick");
                            sense_click = true;
                        }
                        TintedScopeBuilderMethodId::Stroke => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TintedScopeBuilderMethodId::Stroke");
                            let mut width = self.io.read_plain_f32()?;
                            let mut stroke_col = self.io.read_plain_u32()?;
                            stroke_width = width;
                            stroke_col_u32 = stroke_col;
                            stroke_set = true;
                        }
                        TintedScopeBuilderMethodId::OuterMargin => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TintedScopeBuilderMethodId::OuterMargin");
                            let mut width = self.io.read_plain_f32()?;
                            outer_margin = width;
                        }
                        TintedScopeBuilderMethodId::InnerMargin => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match TintedScopeBuilderMethodId::InnerMargin");
                            let mut width = self.io.read_plain_f32()?;
                            inner_margin = width;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:824 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let cell_rect = ui.max_rect();
                    let outer_rect = cell_rect.shrink(outer_margin);
                    let fill_col = color32_from_rgba_u32(col);
                    if fill_col.a() > 0 {
                        ui.painter().rect_filled(outer_rect, 0.0, fill_col);
                    }
                    if stroke_set && stroke_width > 0.0 {
                        let stroke =
                            egui::Stroke::new(stroke_width, color32_from_rgba_u32(stroke_col_u32));
                        ui.painter().rect_stroke(outer_rect, 0.0, stroke, egui::StrokeKind::Inside);
                    }
                    if outer_margin == 0.0 && inner_margin == 0.0 {
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    } else {
                        let inner_rect = outer_rect.shrink(inner_margin);
                        ui.scope_builder(egui::UiBuilder::new().max_rect(inner_rect), |ui| {
                            let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        });
                    }
                    if sense_click {
                        let response = ui.interact(
                            outer_rect,
                            egui::Id::new(i.value()).with("tinted_scope_sense"),
                            egui::Sense::click() | egui::Sense::hover(),
                        );
                        let mut resp_flags = ResponseFlags::empty();
                        resp_flags.populate(&response);
                        self.r7_push(i.value(), resp_flags);
                    }
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::UiClipToMaxRect => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiClipToMaxRect");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:246 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let r = ui.max_rect();
                    ui.shrink_clip_rect(r);
                }
            }
            FuncProcId::UiClipToMaxRectX => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiClipToMaxRectX");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:261 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let clip = ui.clip_rect();
                    let x = ui.max_rect().x_range();
                    ui.shrink_clip_rect(egui::Rect::from_x_y_ranges(x, clip.y_range()));
                }
            }
            FuncProcId::UiDisable => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiDisable");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:287 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().disable();
                }
            }
            FuncProcId::UiKeepPlace => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiKeepPlace");
                // arguments
                let mut slot = self.io.read_plain_u64()?;
                let mut keep = self.io.read_plain_b()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:71 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    crate::imzero2::keep_place::keep_place(u.as_mut().unwrap(), slot, keep);
                }
            }
            FuncProcId::UiLowerControls => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiLowerControls");
                // arguments
                let mut dy = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:128 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    let spacing = u.as_mut().unwrap().spacing_mut();
                    spacing.button_padding.y = (spacing.button_padding.y - dy).max(0.0);
                    spacing.interact_size.y = (spacing.interact_size.y - 2.0 * dy).max(0.0);
                }
            }
            FuncProcId::UiMultiplyOpacity => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiMultiplyOpacity");
                // arguments
                let mut factor = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:83 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().multiply_opacity(factor);
                }
            }
            FuncProcId::UiScrollWithDelta => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiScrollWithDelta");
                // arguments
                let mut dx = self.io.read_plain_f32()?;
                let mut dy = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:51 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().scroll_with_delta_animation(
                        egui::vec2(dx, dy),
                        egui::style::ScrollAnimation::none(),
                    );
                }
            }
            FuncProcId::UiSetHeight => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetHeight");
                // arguments
                let mut height = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:280 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().set_height(height);
                }
            }
            FuncProcId::UiSetItemSpacing => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetItemSpacing");
                // arguments
                let mut sx = self.io.read_plain_f32()?;
                let mut sy = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:114 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    ui.spacing_mut().item_spacing = egui::vec2(sx, sy);
                }
            }
            FuncProcId::UiSetMaxHeight => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetMaxHeight");
                // arguments
                let mut height = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:229 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().set_max_height(height);
                }
            }
            FuncProcId::UiSetMaxWidth => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetMaxWidth");
                // arguments
                let mut width = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:221 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().set_max_width(width);
                }
            }
            FuncProcId::UiSetMinHeight => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetMinHeight");
                // arguments
                let mut height = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:213 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().set_min_height(height);
                }
            }
            FuncProcId::UiSetMinWidth => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetMinWidth");
                // arguments
                let mut width = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:188 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().set_min_width(width);
                }
            }
            FuncProcId::UiSetMinWidthAvailable => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetMinWidthAvailable");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:203 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    let ui = u.as_mut().unwrap();
                    let aw = ui.available_width();
                    ui.set_min_width(aw);
                }
            }
            FuncProcId::UiSetWidth => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiSetWidth");
                // arguments
                let mut width = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_widgets.go:272 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsWidgetProc(...)

                if u.is_some() {
                    u.as_mut().unwrap().set_width(width);
                }
            }
            FuncProcId::UiWithLayout => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::UiWithLayout");
                // arguments
                // construct

                let mut w = false;
                let mut layout = egui::Layout::default(); // methods
                loop {
                    let (m, _) = self.read_from_repr(UiWithLayoutBuilderMethodId::from_repr)?;
                    match m {
                        UiWithLayoutBuilderMethodId::Build => {
                            break;
                        }
                        UiWithLayoutBuilderMethodId::MainDirLeftToRight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::MainDirLeftToRight"
                            );
                            layout.main_dir = egui::Direction::LeftToRight;
                        }
                        UiWithLayoutBuilderMethodId::MainDirRightToLeft => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::MainDirRightToLeft"
                            );
                            layout.main_dir = egui::Direction::RightToLeft;
                        }
                        UiWithLayoutBuilderMethodId::MainDirTopDown => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::MainDirTopDown"
                            );
                            layout.main_dir = egui::Direction::TopDown;
                        }
                        UiWithLayoutBuilderMethodId::MainDirBottomUp => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::MainDirBottomUp"
                            );
                            layout.main_dir = egui::Direction::BottomUp;
                        }
                        UiWithLayoutBuilderMethodId::MainWrap => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match UiWithLayoutBuilderMethodId::MainWrap");
                            let mut wrap = self.io.read_plain_b()?;
                            layout.main_wrap = wrap;
                        }
                        UiWithLayoutBuilderMethodId::MainJustify => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::MainJustify"
                            );
                            let mut justify = self.io.read_plain_b()?;
                            layout.main_justify = justify;
                        }
                        UiWithLayoutBuilderMethodId::CrossAlignMin => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::CrossAlignMin"
                            );
                            layout.cross_align = egui::Align::Min;
                        }
                        UiWithLayoutBuilderMethodId::CrossAlignCenter => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::CrossAlignCenter"
                            );
                            layout.cross_align = egui::Align::Center;
                        }
                        UiWithLayoutBuilderMethodId::CrossAlignMax => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::CrossAlignMax"
                            );
                            layout.cross_align = egui::Align::Max;
                        }
                        UiWithLayoutBuilderMethodId::CrossJustify => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!(
                                "match UiWithLayoutBuilderMethodId::CrossJustify"
                            );
                            let mut justify = self.io.read_plain_b()?;
                            layout.cross_justify = justify;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:1007 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().with_layout(layout, |ui| {
                        if layout.is_vertical() {
                            imzero2_egui::style::row::leave_row(ui);
                        }
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::Vertical => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Vertical");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:737 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().vertical(|ui| {
                        imzero2_egui::style::row::leave_row(ui);
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::VerticalCentered => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::VerticalCentered");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:751 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().vertical_centered(|ui| {
                        imzero2_egui::style::row::leave_row(ui);
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::VerticalCenteredJustified => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::VerticalCenteredJustified");
                // arguments
                // construct
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:765 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                if u.is_some() {
                    u.as_mut().unwrap().vertical_centered_justified(|ui| {
                        imzero2_egui::style::row::leave_row(ui);
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                    });
                } else {
                    self.interpret_outer(c, &mut None)?;
                }
            }
            FuncProcId::WarnIfDebugBuild => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::WarnIfDebugBuild");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:100 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                if u.is_some() {
                    egui::warn_if_debug_build(u.as_mut().unwrap());
                }
            }
            FuncProcId::WidgetText => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::WidgetText");
                // arguments
                // construct
                // methods
                loop {
                    let (m, _) = self.read_from_repr(WidgetTextBuilderMethodId::from_repr)?;
                    match m {
                        WidgetTextBuilderMethodId::Build => {
                            break;
                        }
                        WidgetTextBuilderMethodId::Text => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WidgetTextBuilderMethodId::Text");
                            let mut val = self.io.read_plain_s()?;
                            // generating location: egui2_definition_d_evaluated.go:136 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsEvaluated(...)
                            self.r1_widget_text = egui::WidgetText::Text(val);
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
            }
            FuncProcId::WidgetsGlobalThemePreferenceButtons => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::WidgetsGlobalThemePreferenceButtons");
                // arguments
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_specials.go:83 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                if u.is_some() {
                    egui::widgets::global_theme_preference_buttons(u.as_mut().unwrap());
                }
            }
            FuncProcId::Window => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::Window");
                // arguments
                let i = self.read_id()?;

                let label = {
                    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)?;
                    let u2: &mut Option<&mut egui::Ui> = &mut None;
                    if u2.is_some() {
                        self.interpret_inner(c, u2, &f2, d + 1)?;
                    } else {
                        self.interpret_inner(c, u, &f2, d + 1)?;
                    }

                    std::mem::take(&mut self.r1_widget_text)
                };
                // construct

                let mut w = // generating location: egui2_definition_d_blocks.go:111 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
egui::Window::new(label).id(i);
                // methods
                loop {
                    let (m, _) = self.read_from_repr(WindowBuilderMethodId::from_repr)?;
                    match m {
                        WindowBuilderMethodId::Build => {
                            break;
                        }
                        WindowBuilderMethodId::DefaultOpen => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::DefaultOpen");
                            let mut val = self.io.read_plain_b()?;
                            w = w.default_open(val);
                        }
                        WindowBuilderMethodId::Enabled => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::Enabled");
                            let mut val = self.io.read_plain_b()?;
                            w = w.enabled(val);
                        }
                        WindowBuilderMethodId::Interactable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::Interactable");
                            let mut val = self.io.read_plain_b()?;
                            w = w.interactable(val);
                        }
                        WindowBuilderMethodId::Movable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::Movable");
                            let mut val = self.io.read_plain_b()?;
                            w = w.movable(val);
                        }
                        WindowBuilderMethodId::Resizable => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::Resizable");
                            let mut val = self.io.read_plain_b()?;
                            w = w.resizable(val);
                        }
                        WindowBuilderMethodId::Collapsible => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::Collapsible");
                            let mut val = self.io.read_plain_b()?;
                            w = w.collapsible(val);
                        }
                        WindowBuilderMethodId::TitleBar => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::TitleBar");
                            let mut val = self.io.read_plain_b()?;
                            w = w.title_bar(val);
                        }
                        WindowBuilderMethodId::DefaultWidth => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::DefaultWidth");
                            let mut width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:27 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.default_width(width);
                        }
                        WindowBuilderMethodId::DefaultHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::DefaultHeight");
                            let mut height = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:29 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.default_height(height);
                        }
                        WindowBuilderMethodId::DefaultSize => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::DefaultSize");
                            let mut width = self.io.read_plain_f32()?;
                            let mut height = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:31 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.default_size(egui::vec2(width, height));
                        }
                        WindowBuilderMethodId::DefaultPos => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::DefaultPos");
                            let mut pos_x = self.io.read_plain_f32()?;
                            let mut pos_y = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:40 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.default_pos(egui::pos2(pos_x, pos_y));
                        }
                        WindowBuilderMethodId::MinWidth => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::MinWidth");
                            let mut width = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:42 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.min_width(width);
                        }
                        WindowBuilderMethodId::MinHeight => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::MinHeight");
                            let mut height = self.io.read_plain_f32()?;
                            // generating location: egui2_definition_d_blocks.go:44 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            w = w.min_height(height);
                        }
                        WindowBuilderMethodId::AlwaysOnTop => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::AlwaysOnTop");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_blocks.go:59 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            if val {
                                w = w.order(egui::Order::Foreground);
                            }
                        }
                        WindowBuilderMethodId::OpenBound => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::OpenBound");
                            let mut binding_id = self.io.read_plain_u64()?;
                            self.scratch_open_binding_id = binding_id;
                        }
                        WindowBuilderMethodId::DragFromTitleBar => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::DragFromTitleBar");
                            let mut val = self.io.read_plain_b()?;
                            // generating location: egui2_definition_d_blocks.go:80 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)
                            if val {
                                w = w.drag_area(egui::WindowDrag::TitleBar);
                            }
                        }
                        WindowBuilderMethodId::Maximized => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::Maximized");
                            let mut val = self.io.read_plain_b()?;
                            self.scratch_window_maximized = val;
                        }
                        WindowBuilderMethodId::OfShell => {
                            #[cfg(feature = "puffin")]
                            puffin::profile_scope!("match WindowBuilderMethodId::OfShell");
                            let mut val = self.io.read_plain_b()?;
                            self.scratch_window_of_shell = val;
                        }
                    }
                }
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                // generating location: egui2_definition_d_blocks.go:112 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsBlock(...)

                let open_binding_id = std::mem::take(&mut self.scratch_open_binding_id);
                // maximized: save the outer rect on the first maximized
                // frame, pin to the free rect while the flag holds, and on
                // the first frame without it re-seed position and size from
                // the saved rect once (pinning for a single frame writes the
                // Area and Resize state back; the next frame is movable and
                // resizable again).
                let maximized = std::mem::take(&mut self.scratch_window_maximized);
                let restore_id = i.with("__imzero2_restore_rect");
                // The rect left free by the shell's panels — what maximized
                // fills and, for a window of the shell, the work area
                // reported to Go (fetchR27Windows).
                let free = u
                    .as_ref()
                    .map(|u| u.available_rect_before_wrap())
                    .unwrap_or_else(|| c.content_rect());
                if std::mem::take(&mut self.scratch_window_of_shell) {
                    self.r27_work_rect = free;
                }
                // Set before the placements below, which lift it for the
                // frame they pin.
                if self.r27_work_rect.is_finite() && self.r27_work_rect.is_positive() {
                    w = w.constrain_to(self.r27_work_rect);
                }
                // windowPlace: a one-frame placement from Go wins over the
                // maximized pin and over a pending restore, whose saved rect
                // it supersedes. Pinned the same way as the restore below.
                if let Some(r) = self.pending_window_place.remove(&i.value()) {
                    c.data_mut(|d| d.remove::<egui::Rect>(restore_id));
                    w = w.fixed_pos(r.min).fixed_size(r.size()).constrain(false);
                } else if maximized {
                    let saved = c.data(|d| d.get_temp::<egui::Rect>(restore_id)).is_some();
                    if !saved {
                        if let Some(r) = c.memory(|m| m.area_rect(i)) {
                            c.data_mut(|d| d.insert_temp(restore_id, r));
                        }
                    }
                    // fixed_rect makes the Area unmovable, and egui then
                    // places no title-bar widget; the double-click that
                    // restores the window is read off the pointer below.
                    // (current_pos would keep it movable, but in title-drag
                    // mode egui re-applies the stored pivot after
                    // Area::begin and the position is lost.)
                    w = w.fixed_rect(free);
                } else if let Some(r) = c.data(|d| d.get_temp::<egui::Rect>(restore_id)) {
                    c.data_mut(|d| d.remove::<egui::Rect>(restore_id));
                    // fixed_pos rather than current_pos for the same
                    // reason as above: only an unmovable Area keeps the
                    // position it is given. Not constrained: the Area still
                    // carries the maximized size this frame, and fitting
                    // that to the screen would shove the window into the
                    // corner. One frame, then movable again.
                    w = w.fixed_pos(r.min).fixed_size(r.size()).constrain(false);
                }
                // window_open always defaults to true: Go re-emitting this
                // opcode IS the "I want to be open" signal. egui itself
                // doesn't persist window visibility across frames (only
                // position/size/collapsed are stored in egui::Memory keyed
                // by .id()), so reseeding to true every apply matches the
                // caller's intent. If the user clicks the title-bar X
                // inside the show() body, egui mutates window_open to false
                // via the &mut bool; the post-show transition check pushes
                // that change to r10 so Go's *openFlag flips to false and
                // the next frame skips this opcode entirely. Without the
                // cache reseed, the X-then-toggle reopen path was broken:
                // the stale "false" persisted and w.open(&mut false)
                // silently returned None on every subsequent emit.
                let mut window_open: bool = true;
                let was_open = window_open;
                // Top of the content area; the band above it is the title
                // bar. NaN when the body did not run (collapsed).
                let mut content_top = f32::NAN;
                // How far the content, as laid out this frame, claims more
                // than the body was given. egui grows the window by that much
                // on the next frame, so after a windowPlace it is what the
                // placed size fell short by.
                let mut content_overflow = egui::Vec2::ZERO;
                let retr = if open_binding_id != 0 {
                    w.open(&mut window_open).show(c, |ui| {
                        content_top = ui.max_rect().top();
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        content_overflow =
                            (ui.min_rect().size() - ui.max_rect().size()).max(egui::Vec2::ZERO);
                    })
                } else {
                    w.show(c, |ui| {
                        content_top = ui.max_rect().top();
                        let _ = self.interpret_outer_logged(c, &mut Some(ui));
                        content_overflow =
                            (ui.min_rect().size() - ui.max_rect().size()).max(egui::Vec2::ZERO);
                    })
                };
                if open_binding_id != 0 && was_open != window_open {
                    self.r10_push(open_binding_id, window_open);
                }
                let mut resp2 = ResponseFlags::empty();
                if retr.is_none() {
                    // closed (egui::Window::open(false), or the user
                    // clicked the title-bar X on this frame)
                    resp2.insert(ResponseFlags::BLOCK_SKIPPED);
                    self.interpret_outer(c, &mut None)?;
                } else {
                    let inner = retr.unwrap();
                    resp2.populate(&inner.response);
                    // WINDOW_TOPMOST: this window's Area is the top layer of
                    // egui's Middle order — the shell notion of "the active
                    // window" (egui raises a window's layer on any press
                    // inside it). Computed here rather than in populate()
                    // because it is a fact about the window's LAYER, not its
                    // response. Tooltips and combo popups live in Foreground
                    // and cannot take it; another egui::Window can — including
                    // a collapsed one, whose title bar still holds the layer,
                    // which is why this sits above the collapsed check.
                    let topmost = c.memory(|m| {
                        m.areas().top_layer_id(egui::Order::Middle) == Some(inner.response.layer_id)
                    });
                    resp2.set(ResponseFlags::WINDOW_TOPMOST, topmost);
                    // TITLE_DOUBLE_CLICKED: egui's own title-bar widget,
                    // present when the window is collapsible or dragged by
                    // its title bar (dragFromTitleBar) — on a collapsible
                    // window egui has already toggled collapse on it. A
                    // window egui made unmovable (fixed_rect, as while
                    // maximized) has no such widget, so a primary
                    // double-click in the band above the content, on this
                    // window's layer, counts too.
                    let wrect = inner.response.rect;
                    let layer = inner.response.layer_id;
                    let in_band = content_top.is_finite()
                        && c.input(|i| {
                            i.pointer.button_double_clicked(egui::PointerButton::Primary)
                                && i.pointer.interact_pos().is_some_and(|p| {
                                    p.y >= wrect.top()
                                        && p.y < content_top
                                        && p.x >= wrect.left()
                                        && p.x <= wrect.right()
                                })
                        })
                        && c.input(|i| i.pointer.interact_pos()).and_then(|p| c.layer_id_at(p))
                            == Some(layer);
                    let title_dbl = in_band
                        || c.read_response(i.with("__title_click"))
                            .is_some_and(|r| r.double_clicked());
                    resp2.set(ResponseFlags::TITLE_DOUBLE_CLICKED, title_dbl);
                    self.r27_windows.push(WindowGeomRow {
                        id: i.value(),
                        rect: wrect,
                        collapsed: inner.inner.is_none(),
                        need: wrect.size() + content_overflow,
                    });
                    if inner.inner.is_none() {
                        // collapsed
                        resp2.insert(ResponseFlags::BLOCK_SKIPPED);
                        self.interpret_outer(c, &mut None)?;
                    } else {
                        // open
                    }
                }
                self.r7_push(i.value(), resp2);
            }
            FuncProcId::WindowPlace => {
                #[cfg(feature = "puffin")]
                puffin::profile_scope!("match FuncProcId::WindowPlace");
                // arguments
                let i = self.read_id()?;
                let mut pos_x = self.io.read_plain_f32()?;
                let mut pos_y = self.io.read_plain_f32()?;
                let mut width = self.io.read_plain_f32()?;
                let mut height = self.io.read_plain_f32()?;
                if d == 0 {
                    self.end_consume_message()?;
                }
                // apply
                if !self.capture_replay {
                    // generating location: egui2_definition_d_specials.go:297 github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition.definitionsSpecial(...)

                    self.pending_window_place.insert(
                        i.value(),
                        egui::Rect::from_min_size(
                            egui::pos2(pos_x, pos_y),
                            egui::vec2(width, height),
                        ),
                    );
                }
            }

            #[allow(unreachable_patterns)]
            _ => {
                tracing::warn!("received unhandled procedure {:?}", f);
                if d == 0 {
                    self.end_consume_message()?;
                }
            }
        }

        /*===================== //IMZERO2_INCLUDE_FFFI_DISPATCH_OUT =======================*/
        Ok(r)
    }
    pub fn r7_push(&mut self, i: u64, r: ResponseFlags) {
        self.r7_ids.push(i);
        self.r7_responses.push(r);
    }
    pub fn record_response(&mut self, id: u64, resp: &egui::Response) {
        if self.r8_response_flags_filter.match_response_any(resp) {
            let mut res = ResponseFlags::empty();
            res.populate(resp);
            self.r7_push(id, res);
        }
    }
    pub fn r21_ui_rect_push(&mut self, seq: u64, r: egui::Rect) {
        self.r21_ui_rect_seqs.push(seq);
        self.r21_ui_rect_min_x.push(r.min.x);
        self.r21_ui_rect_min_y.push(r.min.y);
        self.r21_ui_rect_max_x.push(r.max.x);
        self.r21_ui_rect_max_y.push(r.max.y);
        debug_assert_eq!(
            self.r21_ui_rect_seqs.len(),
            self.r21_ui_rect_min_x.len(),
            "r21_ui_rect_min_x out of sync with seqs"
        );
        debug_assert_eq!(
            self.r21_ui_rect_seqs.len(),
            self.r21_ui_rect_min_y.len(),
            "r21_ui_rect_min_y out of sync with seqs"
        );
        debug_assert_eq!(
            self.r21_ui_rect_seqs.len(),
            self.r21_ui_rect_max_x.len(),
            "r21_ui_rect_max_x out of sync with seqs"
        );
        debug_assert_eq!(
            self.r21_ui_rect_seqs.len(),
            self.r21_ui_rect_max_y.len(),
            "r21_ui_rect_max_y out of sync with seqs"
        );
    }
    pub fn capture_hover_wheel(
        &mut self,
        ui: &mut egui::Ui,
        id: u64,
        capture_zoom: bool,
        capture_scroll: bool,
        hover_x: f32,
        hover_y: f32,
    ) {
        let mut wheel_scroll_x = 0.0f32;
        let mut wheel_scroll_y = 0.0f32;
        let wheel_zoom = if capture_zoom {
            ui.input(|inp| inp.zoom_delta())
        } else {
            1.0f32
        };
        if capture_scroll {
            let sd = ui.input(|inp| inp.smooth_scroll_delta);
            wheel_scroll_x = sd.x;
            wheel_scroll_y = sd.y;
            ui.input_mut(|inp| inp.smooth_scroll_delta = egui::Vec2::ZERO);
        }
        self.r23_canvas_wheel_push(
            id,
            wheel_scroll_x,
            wheel_scroll_y,
            wheel_zoom,
            hover_x,
            hover_y,
        );
    }
    /// Consumes matching key events from `ctx` and pushes one R26 row per event
    /// using each event's own modifiers and repeat edge. `mask` takes a key
    /// whatever its modifiers (ADR-0177 SD5); `chord_mask` only with
    /// `chord_mods` held (ADR-0334 SD7), so the same letter without them stays
    /// in the queue for whoever types it. Releases are taken only with
    /// `capture_edges` (ADR-0279 SD1).
    ///
    /// For a widget that reads keys itself, call this before the widget runs:
    /// a `TextEdit` turns Tab into a tab character while it runs.
    pub fn capture_keys_from_ctx(
        &mut self,
        ctx: &egui::Context,
        widget_id: u64,
        mask: u64,
        chord_mask: u64,
        chord_mods: u8,
        capture_edges: bool,
    ) {
        if mask == 0 && chord_mask == 0 {
            return;
        }
        let mut hits: Vec<(u8, u8, u8)> = Vec::new();
        let code_c = crate::imzero2::keycodes::imzero_key_code(egui::Key::C);
        let capture_copy = code_c != 0
            && code_c < 64
            && (chord_mask & (1u64 << code_c)) != 0
            && chord_mods == crate::imzero2::keychord::MOD_COMMAND;
        ctx.input_mut(|inp| {
            inp.events.retain(|ev| {
                // ADR-0440 (proposed) §SD1: desktop (egui-winit) and browser
                // (inputmap.rs) hosts translate Command+C into Event::Copy
                // rather than Event::Key. Convert it back into a captured R26
                // Command+C event only when the focused widget requested that
                // chord; widgets without it (such as TextEdit) keep Event::Copy.
                if capture_copy && matches!(ev, egui::Event::Copy) {
                    hits.push((code_c, crate::imzero2::keychord::MOD_COMMAND, 1));
                    return false;
                }
                if let egui::Event::Key {
                    key,
                    pressed,
                    repeat,
                    modifiers,
                    ..
                } = ev
                {
                    if !*pressed && !capture_edges {
                        return true;
                    }
                    let code = crate::imzero2::keycodes::imzero_key_code(*key);
                    if code == 0 || code >= 64 {
                        return true;
                    }
                    let matched = (mask & (1u64 << code)) != 0
                        || ((chord_mask & (1u64 << code)) != 0
                            && crate::imzero2::keychord::chord_matches(modifiers, chord_mods));
                    if matched {
                        let mods = crate::imzero2::keychord::mods_byte(modifiers);
                        let edges = (*pressed as u8) | ((*repeat as u8) << 1);
                        hits.push((code, mods, edges));
                        return false;
                    }
                }
                true
            });
        });
        if !hits.is_empty() {
            for (code, mods, edges) in hits {
                self.r26_key_capture_push(widget_id, code, mods, edges);
            }
            // R26 is read back at the end of this frame, so Go acts on the
            // capture while it builds the next one, and the keypress that
            // would have asked for that frame has just been consumed. Under a
            // reactive cadence (ADR-0062) an idle window would build none and
            // the capture would be dropped. This is the current viewport's
            // repaint: a hosted window does not repaint because the root did.
            ctx.request_repaint();
        }
    }
    #[allow(unsafe_code)]
    pub fn request_focus_by_id(&self, ctx: &egui::Context, id: u64) {
        let focus_id = egui::Id::new(id).with("imzero-focus");
        let target = if ctx.read_response(focus_id).is_some() {
            focus_id
        } else if id != 0 {
            // SAFETY: id != 0 is checked immediately above; Go derives high-entropy widget ids.
            let bare = unsafe { egui::Id::from_high_entropy_bits(id) };
            if ctx.read_response(bare).is_some()
                || egui::text_edit::TextEditState::load(ctx, bare).is_some()
            {
                bare
            } else {
                focus_id
            }
        } else {
            focus_id
        };
        ctx.memory_mut(|m| m.request_focus(target));
    }
    #[allow(unsafe_code)]
    pub fn surrender_focus_by_id(&self, ctx: &egui::Context, id: u64) {
        let focus_id = egui::Id::new(id).with("imzero-focus");
        let bare = if id != 0 {
            // SAFETY: id != 0 is checked immediately above; Go derives high-entropy widget ids.
            Some(unsafe { egui::Id::from_high_entropy_bits(id) })
        } else {
            None
        };
        ctx.memory_mut(|m| {
            m.surrender_focus(focus_id);
            if let Some(bare) = bare {
                m.surrender_focus(bare);
            }
        });
    }
    /// Appends one text atom to `lj`, so that a label is a single run the
    /// shaper breaks on word boundaries. Laid out as atoms, only one of them
    /// wraps and the others keep their intrinsic width; in a paragraph where
    /// those exceed the available width the wrapping one collapses to
    /// character-by-character breaks.
    pub fn append_widget_text_to_layout_job(
        wt: egui::WidgetText,
        style: &egui::Style,
        lj: &mut egui::text::LayoutJob,
    ) {
        match wt {
            egui::WidgetText::RichText(rt) => {
                std::sync::Arc::unwrap_or_clone(rt).append_to(
                    lj,
                    style,
                    egui::FontSelection::Default,
                    egui::Align::Center,
                );
            }
            egui::WidgetText::Text(s) => {
                let format = egui::TextFormat {
                    font_id: egui::FontSelection::Default.resolve(style),
                    color: style.visuals.text_color(),
                    // As the styled runs are: a job mixing the two in a row
                    // taller than its text keeps one baseline.
                    valign: egui::Align::Center,
                    ..Default::default()
                };
                lj.append(&s, 0.0, format);
            }
            egui::WidgetText::LayoutJob(j) => {
                let mut j = std::sync::Arc::unwrap_or_clone(j);
                let base = lj.text.len();
                lj.text.push_str(&j.text);
                for mut sec in j.sections.drain(..) {
                    sec.byte_range.start += base;
                    sec.byte_range.end += base;
                    lj.sections.push(sec);
                }
            }
            egui::WidgetText::Galley(_) => {}
        }
    }
    pub fn width_epoch_matches(&mut self, id: u64, epoch: u32) -> bool {
        if self.width_epochs.get(&id).copied() == Some(epoch) {
            self.width_epoch_last_used.insert(id, self.retained_tick);
            true
        } else {
            false
        }
    }
    pub fn set_width_epoch(&mut self, id: u64, epoch: u32) {
        self.width_epochs.insert(id, epoch);
        self.width_epoch_last_used.insert(id, self.retained_tick);
    }
    pub fn take_dock_state(&mut self, id: u64) -> Option<egui_dock::DockState<u64>> {
        self.dock_state_last_used.remove(&id);
        self.dock_states.remove(&id)
    }
    pub fn put_dock_state(&mut self, id: u64, state: egui_dock::DockState<u64>) {
        self.dock_states.insert(id, state);
        self.dock_state_last_used.insert(id, self.retained_tick);
    }
    fn evict_lru_cap<V>(
        entries: &mut std::collections::HashMap<u64, V>,
        last_used: &mut std::collections::HashMap<u64, u64>,
        now: u64,
        max_entries: usize,
    ) {
        if entries.len() <= max_entries {
            return;
        }
        let mut order: Vec<(u64, u64)> =
            entries.keys().map(|&k| (k, last_used.get(&k).copied().unwrap_or(now))).collect();
        order.sort_by_key(|&(_, t)| now.wrapping_sub(t));
        for (k, _) in order.into_iter().skip(max_entries) {
            entries.remove(&k);
            last_used.remove(&k);
        }
        last_used.retain(|k, _| entries.contains_key(k));
    }
    fn evict_retained_maps(&mut self) {
        const MAX_ENTRIES: usize = 512;
        self.retained_tick = self.retained_tick.wrapping_add(1);
        let now = self.retained_tick;
        Self::evict_lru_cap(
            &mut self.width_epochs,
            &mut self.width_epoch_last_used,
            now,
            MAX_ENTRIES,
        );
        Self::evict_lru_cap(
            &mut self.dock_states,
            &mut self.dock_state_last_used,
            now,
            MAX_ENTRIES,
        );
    }
    // ADR-0140 canvas wheel capture push — one row per canvas that owned the
    // wheel this frame (see paintCanvas apply). Drained by FetchR23CanvasWheel.
    pub fn r23_canvas_wheel_push(&mut self, i: u64, sx: f32, sy: f32, zoom: f32, hx: f32, hy: f32) {
        self.r23_canvas_wheel_ids.push(i);
        self.r23_canvas_wheel_scroll_x.push(sx);
        self.r23_canvas_wheel_scroll_y.push(sy);
        self.r23_canvas_wheel_zoom.push(zoom);
        self.r23_canvas_wheel_hover_x.push(hx);
        self.r23_canvas_wheel_hover_y.push(hy);
    }
    /// Feeds, draws and reads one console widget, appending its rows to r29.
    pub fn console_show(&mut self, ui: &mut egui::Ui, args: ConsoleArgs<'_>) {
        let mut rows: Vec<ConsoleRow> = Vec::new();
        self.consoles.show(ui, args, &mut rows);
        for row in rows {
            self.r29_console_ids.push(row.id);
            self.r29_console_kinds.push(row.kind);
            self.r29_console_lens.push(u32::try_from(row.payload.len()).unwrap_or(u32::MAX));
            self.r29_console_data.extend_from_slice(&row.payload);
        }
    }
    /// One captured key event for a widget (ADR-0177 SD6). Called from the
    /// capturing widget's own apply code, so `i` is that widget's id.
    pub fn r26_key_capture_push(&mut self, i: u64, code: u8, mods: u8, edges: u8) {
        self.r26_key_capture_ids.push(i);
        self.r26_key_capture_codes.push(code);
        self.r26_key_capture_mods.push(mods);
        self.r26_key_capture_edges.push(edges);
    }
    pub fn r24_canvas_pointer_push(
        &mut self,
        i: u64,
        ox: f32,
        oy: f32,
        px: f32,
        py: f32,
        mods: u8,
    ) {
        self.r24_canvas_pointer_ids.push(i);
        self.r24_canvas_pointer_origin_x.push(ox);
        self.r24_canvas_pointer_origin_y.push(oy);
        self.r24_canvas_pointer_pos_x.push(px);
        self.r24_canvas_pointer_pos_y.push(py);
        self.r24_canvas_pointer_mods.push(mods);
    }
    pub fn r28_text_rect_push(&mut self, i: u64, rects: [egui::Rect; 4], row: u32, rows: u32) {
        self.r28_text_rect_ids.push(i);
        for r in rects {
            self.r28_text_rect_vals.extend_from_slice(&[r.min.x, r.min.y, r.max.x, r.max.y]);
        }
        self.r28_text_rect_rows.push(row);
        self.r28_text_rect_row_counts.push(rows);
    }
    pub fn r9_u64_push(&mut self, i: u64, r: u64) {
        self.r9_u64_ids.push(i);
        self.r9_u64_values.push(r);
    }
    pub fn r9_f64_push(&mut self, i: u64, r: f64) {
        self.r9_f64_ids.push(i);
        self.r9_f64_values.push(r);
    }
    pub fn r9_i64_push(&mut self, i: u64, r: i64) {
        self.r9_i64_ids.push(i);
        self.r9_i64_values.push(r);
    }
    pub fn r9_s_push(&mut self, i: u64, r: String) {
        self.r9_s_ids.push(i);
        self.r9_s_values.push(r);
    }
    pub fn r10_push(&mut self, i: u64, r: bool) {
        if r {
            self.r10_true_ids.push(i);
        } else {
            self.r10_false_ids.push(i);
        }
    }

    // `f` is the opcode the widget came from. A checkbox gets its theme's
    // own corner radius (`style::with_checkbox_radius`) and a progress bar
    // its label colour (`style::with_progress_bar_label`); egui has a slot
    // for neither.
    pub fn apply_widget(
        &mut self,
        w: impl egui::Widget,
        u: &mut Option<&mut egui::Ui>,
        f: &FuncProcId,
        i: Option<egui::Id>,
    ) -> Option<egui::Response> {
        if u.is_some() {
            let ui = u.as_mut().unwrap();
            let r = match f {
                FuncProcId::Checkbox => {
                    imzero2_egui::style::with_checkbox_radius(ui, |ui| w.ui(ui))
                }
                FuncProcId::ProgressBar => {
                    imzero2_egui::style::with_progress_bar_label(ui, |ui| w.ui(ui))
                }
                FuncProcId::SliderF64 | FuncProcId::SliderI64 if i.is_some() => {
                    imzero2_egui::style::row::keep_whole(ui, i.unwrap(), |ui| {
                        let r = w.ui(ui);
                        let width = r.rect.width();
                        (r, width)
                    })
                }
                _ => w.ui(ui),
            };
            if let Some(i) = i {
                self.record_response(i.value(), &r);
            }
            return Some(r);
        }
        None
    }
    /// `apply_widget` for a `TextEdit`: shown through `TextEdit::show` so the
    /// galley it laid out is kept for reportCursorRects, with the response
    /// sent through r7 exactly as `apply_widget` sends it.
    pub fn apply_text_edit(
        &mut self,
        w: egui::TextEdit<'_>,
        u: &mut Option<&mut egui::Ui>,
        _f: &FuncProcId,
        i: Option<egui::Id>,
    ) -> Option<egui::text_edit::TextEditOutput> {
        let ui = u.as_mut()?;
        let out = w.show(ui);
        if let Some(i) = i {
            self.record_response(i.value(), &out.response);
        }
        Some(out)
    }
    pub fn read_from_repr<T>(
        &mut self,
        from_repr: fn(discriminator: u32) -> Option<T>,
    ) -> FffiResult<(T, u32)> {
        let f = self.io.read_plain_u32()?;
        let r = from_repr(f).ok_or(FffiError::FromRepr(f))?;
        Ok((r, f))
    }
    #[allow(unsafe_code)]
    pub fn read_id(&mut self) -> FffiResult<egui::Id> {
        let id = self.io.read_plain_u64()?;
        if id == 0 {
            return Err(FffiError::NullWidgetId);
        }
        // SAFETY: egui asks that the bits carry enough entropy to not collide
        // in its id maps. Go builds every id with the XOR id stack, whose
        // output is a hash, and ships it whole over the wire. Zero is rejected
        // above so egui::Id::NULL is never synthesised.
        unsafe { Ok(egui::Id::from_high_entropy_bits(id)) }
    }
}

impl<R: std::io::BufRead, W: std::io::Write> ImZeroFffi<'_, R, W> {
    /// Sizes the paint vertex budget (ADR-0338) to a device whose largest
    /// buffer is `max_buffer_size` bytes. A host with a wgpu device calls it
    /// once the device exists; without the call the budget assumes wgpu's
    /// default limit, which every device meets.
    pub fn set_paint_max_buffer_size(&mut self, max_buffer_size: u64) {
        self.paint_vertex_budget = paint_vertex_budget_for(max_buffer_size);
    }

    /// Admits `cmd` against the frame's vertex budget: how many of its items
    /// to draw — all of them, a batch's leading part, or none. Every refusal
    /// or cut counts once in `paint_skipped`. A capture replay is not held to
    /// it: it rasterises on the CPU, apart from the GPU frame (ADR-0281).
    fn admit_paint_cmd(&mut self, cmd: &PaintCmd) -> usize {
        let (items, per) = cmd.budget_items();
        if per == 0 || self.capture_replay {
            return items;
        }
        let left = self.paint_vertex_budget.saturating_sub(self.paint_vertices);
        let fits = if cmd.is_batch() {
            (left / per).min(items as u64) as usize
        } else if per <= left {
            items
        } else {
            0
        };
        if fits < items {
            self.paint_skipped = self.paint_skipped.saturating_add(1);
        }
        self.paint_vertices += fits as u64 * per;
        fits
    }

    /// Drains the per-frame `paint_cmds` buffer into the given painter,
    /// offsetting every coordinate by `origin`. Single source of truth
    /// for the cmd-match loop — used by `PaintCanvas` (with origin =
    /// canvas's resp.rect.min and `ui_for_sense` = Some(ui), so
    /// `SenseRegion` can fire) and by paintAbsoluteOverlay (origin =
    /// `Pos2::ZERO` since the overlay painter already paints in
    /// viewport-absolute coords, `ui_for_sense` = None so `SenseRegion`
    /// logs and skips).
    ///
    /// Adding a new `PaintCmd` variant: extend the match here and both
    /// call sites pick it up automatically — no drift risk between
    /// canvas and overlay drains.
    pub fn drain_paint_cmds_to_painter(
        &mut self,
        painter: &egui::Painter,
        origin: egui::Pos2,
        mut ui_for_sense: Option<&mut egui::Ui>,
    ) {
        let cmds: Vec<PaintCmd> = self.paint_cmds.drain(..).collect();
        // ClipPush swaps the active painter for a clip-intersected clone; the
        // stack restores the previous clip on ClipPop, and an underflowing pop
        // restores the canvas painter.
        let mut cur = painter.clone();
        let mut clip_stack: Vec<egui::Painter> = Vec::new();
        let mut hits: Vec<hit_regions::PendingHit> = Vec::new();
        for (cmd_idx, cmd) in cmds.iter().enumerate() {
            // The budget's cut (ADR-0338): a batch draws its first `limit`
            // items, anything else draws whole or not at all.
            let limit = self.admit_paint_cmd(cmd);
            if limit == 0
                && !matches!(
                    cmd,
                    PaintCmd::ClipPush { .. }
                        | PaintCmd::ClipPop
                        | PaintCmd::SenseRegion { .. }
                        | PaintCmd::HitRegion { .. }
                )
            {
                continue;
            }
            match cmd {
                PaintCmd::HitRegion { .. } => {
                    // Resolved after the loop, against the clip in effect here:
                    // the winner is the topmost region, whatever was painted
                    // after it.
                    hits.push(hit_regions::PendingHit {
                        idx: cmd_idx,
                        clip: cur.clip_rect(),
                    });
                }
                PaintCmd::CircleFilled {
                    cx,
                    cy,
                    radius,
                    fill,
                } => {
                    cur.circle_filled(
                        egui::Pos2::new(origin.x + cx, origin.y + cy),
                        *radius,
                        *fill,
                    );
                }
                PaintCmd::CircleStroke {
                    cx,
                    cy,
                    radius,
                    stroke,
                } => {
                    cur.circle_stroke(
                        egui::Pos2::new(origin.x + cx, origin.y + cy),
                        *radius,
                        *stroke,
                    );
                }
                PaintCmd::RectFilled {
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                    rounding,
                    fill,
                } => {
                    cur.rect_filled(
                        egui::Rect::from_min_max(
                            egui::Pos2::new(origin.x + min_x, origin.y + min_y),
                            egui::Pos2::new(origin.x + max_x, origin.y + max_y),
                        ),
                        *rounding,
                        *fill,
                    );
                }
                PaintCmd::RectStroke {
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                    rounding,
                    stroke,
                } => {
                    cur.rect_stroke(
                        egui::Rect::from_min_max(
                            egui::Pos2::new(origin.x + min_x, origin.y + min_y),
                            egui::Pos2::new(origin.x + max_x, origin.y + max_y),
                        ),
                        *rounding,
                        *stroke,
                        egui::StrokeKind::Outside,
                    );
                }
                PaintCmd::Line {
                    from_x,
                    from_y,
                    to_x,
                    to_y,
                    stroke,
                } => {
                    cur.line_segment(
                        [
                            egui::Pos2::new(origin.x + from_x, origin.y + from_y),
                            egui::Pos2::new(origin.x + to_x, origin.y + to_y),
                        ],
                        *stroke,
                    );
                }
                PaintCmd::DashedLine {
                    from_x,
                    from_y,
                    to_x,
                    to_y,
                    dash_len,
                    gap_len,
                    stroke,
                } => {
                    let path = [
                        egui::Pos2::new(origin.x + from_x, origin.y + from_y),
                        egui::Pos2::new(origin.x + to_x, origin.y + to_y),
                    ];
                    let shapes = egui::Shape::dashed_line(&path, *stroke, *dash_len, *gap_len);
                    for shape in shapes {
                        cur.add(shape);
                    }
                }
                PaintCmd::Arrow {
                    ox,
                    oy,
                    dx,
                    dy,
                    stroke,
                } => {
                    cur.arrow(
                        egui::Pos2::new(origin.x + ox, origin.y + oy),
                        egui::Vec2::new(*dx, *dy),
                        *stroke,
                    );
                }
                PaintCmd::Polyline { points, stroke } => {
                    let pts: Vec<egui::Pos2> = points
                        .iter()
                        .map(|p| egui::Pos2::new(origin.x + p[0], origin.y + p[1]))
                        .collect();
                    cur.line(pts, *stroke);
                }
                PaintCmd::PolygonFilled {
                    points,
                    fill,
                    stroke,
                    concave,
                } => {
                    let pts: Vec<egui::Pos2> = points
                        .iter()
                        .map(|p| egui::Pos2::new(origin.x + p[0], origin.y + p[1]))
                        .collect();
                    if *concave && pts.len() >= 3 {
                        // epaint fan-fills assuming convexity; ear-clip into a
                        // mesh instead. A raw mesh gets no feathering — the
                        // optional outline stroke below covers the hard edge.
                        let flat: Vec<f64> =
                            pts.iter().flat_map(|p| [p.x as f64, p.y as f64]).collect();
                        match earcutr::earcut(&flat, &[], 2) {
                            Ok(indices) => {
                                let mut mesh = egui::Mesh::default();
                                mesh.vertices.reserve(pts.len());
                                for p in &pts {
                                    mesh.colored_vertex(*p, *fill);
                                }
                                mesh.indices = indices.into_iter().map(|ix| ix as u32).collect();
                                cur.add(egui::Shape::mesh(mesh));
                            }
                            Err(err) => {
                                tracing::warn!(
                                    ?err,
                                    n = pts.len(),
                                    "paintPolygonFilled: earcut failed; dropping fill"
                                );
                            }
                        }
                        if stroke.width > 0.0 {
                            cur.add(egui::Shape::closed_line(pts, *stroke));
                        }
                    } else if *concave {
                        // < 3 points: nothing fillable; honour a stroke if any.
                        if stroke.width > 0.0 {
                            cur.add(egui::Shape::closed_line(pts, *stroke));
                        }
                    } else {
                        cur.add(egui::Shape::convex_polygon(pts, *fill, *stroke));
                    }
                }
                PaintCmd::EllipseFilled {
                    cx,
                    cy,
                    rx,
                    ry,
                    fill,
                } => {
                    cur.add(egui::Shape::ellipse_filled(
                        egui::Pos2::new(origin.x + cx, origin.y + cy),
                        egui::Vec2::new(*rx, *ry),
                        *fill,
                    ));
                }
                PaintCmd::EllipseStroke {
                    cx,
                    cy,
                    rx,
                    ry,
                    stroke,
                } => {
                    cur.add(egui::Shape::ellipse_stroke(
                        egui::Pos2::new(origin.x + cx, origin.y + cy),
                        egui::Vec2::new(*rx, *ry),
                        *stroke,
                    ));
                }
                PaintCmd::Text {
                    px,
                    py,
                    anchor_h,
                    anchor_v,
                    text,
                    font_size,
                    color,
                    monospace,
                    angle,
                } => {
                    let align2 = match (anchor_h, anchor_v) {
                        (0, 1) => egui::Align2::LEFT_CENTER,
                        (0, 2) => egui::Align2::LEFT_BOTTOM,
                        (1, 0) => egui::Align2::CENTER_TOP,
                        (1, 1) => egui::Align2::CENTER_CENTER,
                        (1, 2) => egui::Align2::CENTER_BOTTOM,
                        (2, 0) => egui::Align2::RIGHT_TOP,
                        (2, 1) => egui::Align2::RIGHT_CENTER,
                        (2, 2) => egui::Align2::RIGHT_BOTTOM,
                        // (0, 0) lands here too: LEFT_TOP is the default anchor.
                        _ => egui::Align2::LEFT_TOP,
                    };
                    let font = if *monospace {
                        egui::FontId::monospace(*font_size)
                    } else {
                        egui::FontId::proportional(*font_size)
                    };
                    let at = egui::Pos2::new(origin.x + px, origin.y + py);
                    if *angle == 0.0 {
                        cur.text(at, align2, text, font, *color);
                    } else {
                        // The galley is placed as upright text would be, then
                        // turned about its anchor, so the anchor point of the
                        // box stays on (px, py) at every angle.
                        let galley = cur.layout_no_wrap(text.clone(), font, *color);
                        let rect = align2.anchor_size(at, galley.size());
                        cur.add(
                            egui::epaint::TextShape::new(rect.min, galley, *color)
                                .with_angle_and_anchor(*angle, align2),
                        );
                    }
                }
                PaintCmd::CubicBezier {
                    x0,
                    y0,
                    x1,
                    y1,
                    x2,
                    y2,
                    x3,
                    y3,
                    stroke,
                } => {
                    let shape = egui::epaint::CubicBezierShape::from_points_stroke(
                        [
                            egui::Pos2::new(origin.x + x0, origin.y + y0),
                            egui::Pos2::new(origin.x + x1, origin.y + y1),
                            egui::Pos2::new(origin.x + x2, origin.y + y2),
                            egui::Pos2::new(origin.x + x3, origin.y + y3),
                        ],
                        false,
                        egui::Color32::TRANSPARENT,
                        *stroke,
                    );
                    cur.add(shape);
                }
                PaintCmd::SenseRegion { id, px, py, sw, sh } => {
                    if let Some(ui) = ui_for_sense.as_deref_mut() {
                        let rect = egui::Rect::from_min_size(
                            egui::Pos2::new(origin.x + *px, origin.y + *py),
                            egui::Vec2::new(*sw, *sh),
                        );
                        let sub_resp = ui.interact(rect, *id, egui::Sense::click_and_drag());
                        let mut flags = ResponseFlags::empty();
                        flags.populate(&sub_resp);
                        self.r7_push(id.value(), flags);
                        // ADR-0149 M1: the region's own r24 pointer row. On the
                        // drag-started frame report the press origin, not the
                        // end-of-frame pointer — fast input batches several
                        // move events into the press frame, and a box/pan
                        // anchor read one frame later would otherwise start
                        // mid-gesture (canvas-relative, like the canvas row).
                        {
                            let pp = if sub_resp.drag_started() {
                                ui.input(|inp| inp.pointer.press_origin())
                            } else if sub_resp.dragged() {
                                sub_resp.interact_pointer_pos()
                            } else {
                                sub_resp.hover_pos()
                            };
                            let (ppx, ppy) = match pp {
                                Some(p) => (p.x - origin.x, p.y - origin.y),
                                None => (f32::NAN, f32::NAN),
                            };
                            // Modifiers travel with the row. On the drag-started
                            // frame take them from the press event itself — the
                            // frame-end modifier state misses a modifier that was
                            // pressed and released within one batched frame
                            // (machine-speed input); the press event's modifiers
                            // are exact at any speed.
                            let m = ui.input(|inp| {
                                if sub_resp.drag_started() {
                                    inp.events
                                        .iter()
                                        .rev()
                                        .find_map(|e| match e {
                                            egui::Event::PointerButton {
                                                pressed: true,
                                                modifiers,
                                                ..
                                            } => Some(*modifiers),
                                            _ => None,
                                        })
                                        .unwrap_or(inp.modifiers)
                                } else {
                                    inp.modifiers
                                }
                            });
                            let mods = (m.shift as u8)
                                | ((m.ctrl as u8) << 1)
                                | ((m.alt as u8) << 2)
                                | ((m.command as u8) << 3);
                            self.r24_canvas_pointer_push(
                                id.value(),
                                origin.x,
                                origin.y,
                                ppx,
                                ppy,
                                mods,
                            );
                        }
                    } else {
                        tracing::warn!(
                            id = id.value(),
                            "PaintCmd::SenseRegion drained without a Ui scope (paintAbsoluteOverlay?); skipped"
                        );
                    }
                }
                PaintCmd::ClipPush {
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                } => {
                    let clip = egui::Rect::from_min_max(
                        egui::Pos2::new(origin.x + min_x, origin.y + min_y),
                        egui::Pos2::new(origin.x + max_x, origin.y + max_y),
                    )
                    .intersect(cur.clip_rect());
                    clip_stack.push(cur.clone());
                    cur = cur.with_clip_rect(clip);
                }
                PaintCmd::ClipPop => {
                    cur = clip_stack.pop().unwrap_or_else(|| painter.clone());
                }
                PaintCmd::Markers {
                    xs,
                    ys,
                    shape,
                    radius,
                    color,
                    weight,
                    mesh,
                    outline,
                } => {
                    // Shape numbering is the IDL/ImPlot contract: 0=circle
                    // 1=square 2=diamond 3=up 4=down 5=left 6=right 7=cross
                    // 8=plus 9=asterisk; 0-6 filled, 7-9 stroked at weight.
                    // Polygon vertices are inscribed in the radius-ra circle.
                    const SIN60: f32 = 0.866_025_4;
                    const INV_SQRT2: f32 = 0.707_106_77;
                    let n = xs.len().min(ys.len()).min(limit);
                    let ra = *radius;
                    let st = egui::Stroke::new(*weight, *color);
                    let circle = !(1..=9).contains(shape);
                    if circle && *mesh {
                        // One mesh for the batch (ADR-0338): a fan per disc,
                        // the outline as a ring, a feather on the outer edge.
                        let mut m = egui::Mesh::default();
                        m.vertices.reserve(
                            n * paint_budget::disc_mesh_vertices(
                                ra,
                                outline.width,
                                outline.width > 0.0 && outline.color.a() > 0,
                                color.a() > 0,
                            ),
                        );
                        for k in 0..n {
                            let p = egui::Pos2::new(origin.x + xs[k], origin.y + ys[k]);
                            paint_budget::push_disc(&mut m, p, ra, *color, *outline);
                        }
                        if !m.indices.is_empty() {
                            cur.add(egui::Shape::mesh(m));
                        }
                        continue;
                    }
                    let ringed = circle && outline.width > 0.0 && outline.color.a() > 0;
                    for k in 0..n {
                        let p = egui::Pos2::new(origin.x + xs[k], origin.y + ys[k]);
                        match *shape {
                            1 => {
                                let hs = ra * INV_SQRT2;
                                cur.rect_filled(
                                    egui::Rect::from_center_size(p, egui::Vec2::splat(2.0 * hs)),
                                    0.0,
                                    *color,
                                );
                            }
                            2 => {
                                cur.add(egui::Shape::convex_polygon(
                                    vec![
                                        egui::Pos2::new(p.x - ra, p.y),
                                        egui::Pos2::new(p.x, p.y - ra),
                                        egui::Pos2::new(p.x + ra, p.y),
                                        egui::Pos2::new(p.x, p.y + ra),
                                    ],
                                    *color,
                                    egui::Stroke::NONE,
                                ));
                            }
                            3 => {
                                cur.add(egui::Shape::convex_polygon(
                                    vec![
                                        egui::Pos2::new(p.x, p.y - ra),
                                        egui::Pos2::new(p.x - ra * SIN60, p.y + ra * 0.5),
                                        egui::Pos2::new(p.x + ra * SIN60, p.y + ra * 0.5),
                                    ],
                                    *color,
                                    egui::Stroke::NONE,
                                ));
                            }
                            4 => {
                                cur.add(egui::Shape::convex_polygon(
                                    vec![
                                        egui::Pos2::new(p.x, p.y + ra),
                                        egui::Pos2::new(p.x + ra * SIN60, p.y - ra * 0.5),
                                        egui::Pos2::new(p.x - ra * SIN60, p.y - ra * 0.5),
                                    ],
                                    *color,
                                    egui::Stroke::NONE,
                                ));
                            }
                            5 => {
                                cur.add(egui::Shape::convex_polygon(
                                    vec![
                                        egui::Pos2::new(p.x - ra, p.y),
                                        egui::Pos2::new(p.x + ra * 0.5, p.y - ra * SIN60),
                                        egui::Pos2::new(p.x + ra * 0.5, p.y + ra * SIN60),
                                    ],
                                    *color,
                                    egui::Stroke::NONE,
                                ));
                            }
                            6 => {
                                cur.add(egui::Shape::convex_polygon(
                                    vec![
                                        egui::Pos2::new(p.x + ra, p.y),
                                        egui::Pos2::new(p.x - ra * 0.5, p.y + ra * SIN60),
                                        egui::Pos2::new(p.x - ra * 0.5, p.y - ra * SIN60),
                                    ],
                                    *color,
                                    egui::Stroke::NONE,
                                ));
                            }
                            7 => {
                                let dd = ra * INV_SQRT2;
                                cur.line_segment(
                                    [
                                        egui::Pos2::new(p.x - dd, p.y - dd),
                                        egui::Pos2::new(p.x + dd, p.y + dd),
                                    ],
                                    st,
                                );
                                cur.line_segment(
                                    [
                                        egui::Pos2::new(p.x - dd, p.y + dd),
                                        egui::Pos2::new(p.x + dd, p.y - dd),
                                    ],
                                    st,
                                );
                            }
                            8 => {
                                cur.line_segment(
                                    [
                                        egui::Pos2::new(p.x - ra, p.y),
                                        egui::Pos2::new(p.x + ra, p.y),
                                    ],
                                    st,
                                );
                                cur.line_segment(
                                    [
                                        egui::Pos2::new(p.x, p.y - ra),
                                        egui::Pos2::new(p.x, p.y + ra),
                                    ],
                                    st,
                                );
                            }
                            9 => {
                                cur.line_segment(
                                    [
                                        egui::Pos2::new(p.x, p.y - ra),
                                        egui::Pos2::new(p.x, p.y + ra),
                                    ],
                                    st,
                                );
                                cur.line_segment(
                                    [
                                        egui::Pos2::new(p.x - ra * SIN60, p.y - ra * 0.5),
                                        egui::Pos2::new(p.x + ra * SIN60, p.y + ra * 0.5),
                                    ],
                                    st,
                                );
                                cur.line_segment(
                                    [
                                        egui::Pos2::new(p.x - ra * SIN60, p.y + ra * 0.5),
                                        egui::Pos2::new(p.x + ra * SIN60, p.y - ra * 0.5),
                                    ],
                                    st,
                                );
                            }
                            _ => {
                                cur.circle_filled(p, ra, *color);
                                if ringed {
                                    cur.circle_stroke(p, ra, *outline);
                                }
                            }
                        }
                    }
                }
                PaintCmd::Triangles {
                    xs,
                    ys,
                    cols,
                    feathered,
                } => {
                    let mut m = egui::Mesh::default();
                    if *feathered {
                        paint_budget::push_triangles_feathered(
                            &mut m,
                            origin,
                            (xs, ys),
                            cols,
                            limit,
                            1.0 / cur.pixels_per_point(),
                            color32_from_rgba_u32,
                        );
                    } else {
                        paint_budget::push_triangles(
                            &mut m,
                            origin,
                            xs,
                            ys,
                            cols,
                            limit,
                            color32_from_rgba_u32,
                        );
                    }
                    if !m.indices.is_empty() {
                        cur.add(egui::Shape::mesh(m));
                    }
                }
                PaintCmd::Image {
                    id,
                    min_x,
                    min_y,
                    max_x,
                    max_y,
                    width_px,
                    height_px,
                    content_version,
                    pixels,
                    nearest,
                    opacity,
                } => {
                    let opts = if *nearest {
                        egui::TextureOptions::NEAREST
                    } else {
                        egui::TextureOptions::LINEAR
                    };
                    let ctx2 = cur.ctx().clone();
                    if let Some(tex) = self.paint_image_cache.ensure(
                        &ctx2,
                        *id,
                        *width_px,
                        *height_px,
                        *content_version,
                        opts,
                        pixels,
                    ) {
                        let rect = egui::Rect::from_min_max(
                            egui::Pos2::new(origin.x + min_x, origin.y + min_y),
                            egui::Pos2::new(origin.x + max_x, origin.y + max_y),
                        );
                        let tint = egui::Color32::WHITE.gamma_multiply(*opacity);
                        cur.image(
                            tex,
                            rect,
                            egui::Rect::from_min_max(
                                egui::Pos2::new(0.0, 0.0),
                                egui::Pos2::new(1.0, 1.0),
                            ),
                            tint,
                        );
                    } else {
                        // No cache entry and no pixels: the upload went into a
                        // discarded buffer or the LRU evicted the texture.
                        // Report starved so Go re-ships (fetchR22).
                        self.r22_starved_texture_ids.push(*id);
                    }
                }
                PaintCmd::RectsFilled {
                    min_xs,
                    min_ys,
                    max_xs,
                    max_ys,
                    cols,
                } => {
                    let n = min_xs
                        .len()
                        .min(min_ys.len())
                        .min(max_xs.len())
                        .min(max_ys.len())
                        .min(cols.len())
                        .min(limit);
                    for k in 0..n {
                        cur.rect_filled(
                            egui::Rect::from_min_max(
                                egui::Pos2::new(origin.x + min_xs[k], origin.y + min_ys[k]),
                                egui::Pos2::new(origin.x + max_xs[k], origin.y + max_ys[k]),
                            ),
                            0.0,
                            color32_from_rgba_u32(cols[k]),
                        );
                    }
                }
                PaintCmd::Segments {
                    x0s,
                    y0s,
                    x1s,
                    y1s,
                    cols,
                    width,
                    tessellated,
                    feathered,
                } => {
                    let n = x0s
                        .len()
                        .min(y0s.len())
                        .min(x1s.len())
                        .min(y1s.len())
                        .min(cols.len())
                        .min(limit);
                    if *tessellated {
                        // The hinted path: a feathered epaint line per segment.
                        for k in 0..n {
                            cur.line_segment(
                                [
                                    egui::Pos2::new(origin.x + x0s[k], origin.y + y0s[k]),
                                    egui::Pos2::new(origin.x + x1s[k], origin.y + y1s[k]),
                                ],
                                egui::Stroke::new(*width, color32_from_rgba_u32(cols[k])),
                            );
                        }
                    } else if *feathered {
                        let mut mesh = egui::Mesh::default();
                        paint_budget::push_segments_feathered(
                            &mut mesh,
                            origin,
                            (&x0s[..n], &y0s[..n], &x1s[..n], &y1s[..n]),
                            &cols[..n],
                            *width,
                            1.0 / cur.pixels_per_point(),
                            color32_from_rgba_u32,
                        );
                        if !mesh.indices.is_empty() {
                            cur.add(egui::Shape::mesh(mesh));
                        }
                    } else {
                        // One untextured mesh for the batch: a quad per segment,
                        // no feathering (ADR-0249 SD5). A degenerate segment has
                        // no direction to extrude along and is skipped.
                        let half = 0.5 * width.max(0.0);
                        let mut mesh = egui::Mesh::default();
                        mesh.vertices.reserve(4 * n);
                        mesh.indices.reserve(6 * n);
                        for k in 0..n {
                            let dx = x1s[k] - x0s[k];
                            let dy = y1s[k] - y0s[k];
                            let len = dx.hypot(dy);
                            // NaN is not finite, so this skips it as well.
                            if !len.is_finite() || len <= 0.0 {
                                continue;
                            }
                            let nx = -dy / len * half;
                            let ny = dx / len * half;
                            let ax = origin.x + x0s[k];
                            let ay = origin.y + y0s[k];
                            let bx = origin.x + x1s[k];
                            let by = origin.y + y1s[k];
                            let col = color32_from_rgba_u32(cols[k]);
                            let base = mesh.vertices.len() as u32;
                            mesh.colored_vertex(egui::Pos2::new(ax + nx, ay + ny), col);
                            mesh.colored_vertex(egui::Pos2::new(bx + nx, by + ny), col);
                            mesh.colored_vertex(egui::Pos2::new(bx - nx, by - ny), col);
                            mesh.colored_vertex(egui::Pos2::new(ax - nx, ay - ny), col);
                            mesh.add_triangle(base, base + 1, base + 2);
                            mesh.add_triangle(base, base + 2, base + 3);
                        }
                        if !mesh.indices.is_empty() {
                            cur.add(egui::Shape::mesh(mesh));
                        }
                    }
                }
            }
        }
        if !hits.is_empty() {
            if let Some(ui) = ui_for_sense {
                self.resolve_hit_regions(painter, origin, ui, &cmds, &hits);
            } else {
                tracing::warn!(
                    count = hits.len(),
                    "PaintCmd::HitRegion drained without a Ui scope (paintAbsoluteOverlay?); skipped"
                );
            }
        }
    }

    /// Renders an `egui_extras::TableBuilder` driven by `newTable` IDL state.
    ///
    /// Drains `self.new_table_columns` and `self.new_table_row_heights`, reads
    /// the two deferred block maps (header cells / row cells) from the IPC
    /// stream, then drives `builder.header()` (zero or one) followed by
    /// `builder.body()`. Cell content is replayed via `replay_deferred_block`.
    ///
    /// Borrow strategy: the closures `egui_extras` takes don't have a
    /// delegate trait to lean on, so each `col()` callback re-borrows
    /// `self` by name (the closure captures `&mut self` once and re-uses
    /// it on each `col()` call — the borrow is local to each `FnOnce`
    /// invocation, no overlap). The cell `HashMaps` are also captured by
    /// shared ref since lookups happen inside `col()`.
    // The table's IDL arguments, passed straight through from the dispatch.
    #[allow(clippy::too_many_arguments)]
    pub fn render_new_table(
        &mut self,
        table_id: u64,
        ctx: &egui::Context,
        ui: &mut egui::Ui,
        header_height: f32,
        striped: bool,
        vscroll: bool,
        min_scrolled_height: f32,
        max_scroll_height: f32,
        scroll_to_row: Option<usize>,
        auto_shrink: Option<(bool, bool)>,
        apply_widths_epoch: Option<u32>,
        cells_centered_v: bool,
    ) -> InterpretResult<()> {
        // Read deferred block maps in declaration order (matches
        // SpliceDeferredBlockMap order on the Go side). These reads
        // happen unconditionally so the IPC stream stays balanced —
        // including on the sizing-pass bail-out below.
        let header_blocks = self.io.read_deferred_block_map_u32_u32()?;
        let row_blocks = self.io.read_deferred_block_map_u64_u32()?;

        let columns: Vec<egui_extras::Column> = self.new_table_columns.drain(..).collect();
        let row_heights: Vec<f32> = self.new_table_row_heights.drain(..).collect();
        let col_count = columns.len();

        if col_count == 0 {
            return Ok(());
        }

        // Sizing-pass bail-out.
        //
        // egui_extras' column-resize loop (table.rs line 814+) checks
        // `ui.is_sizing_pass()`. When true (the parent egui::Window is
        // running its initial content-sizing pass), every column is
        // forcibly shrunk to its content's max_used_width and then
        // clamped against width_range — and the resulting tiny widths
        // are persisted into TableState. Subsequent non-sizing-pass
        // frames load that persisted state and use Size::exact(prev)
        // for resizable columns, locking the table at the shrunken
        // size.
        //
        // Skipping the table render on sizing-pass frames avoids
        // poisoning the persisted state. Allocate a placeholder rect
        // of the full available space so the parent's content_size
        // sizing reads "table fills the panel", and let the first
        // non-sizing-pass frame initialize TableState cleanly via
        // egui_extras' to_lengths.
        if ui.is_sizing_pass() {
            let avail = ui.available_size_before_wrap();
            ui.allocate_exact_size(avail, egui::Sense::hover());
            drop((columns, row_heights, header_blocks, row_blocks));
            return Ok(());
        }
        let _ = (header_height, ctx, auto_shrink);
        let ctx_cloned = ctx.clone();
        ui.push_id(egui::Id::new(table_id), |ui| {
            let mut builder = egui_extras::TableBuilder::new(ui).id_salt(egui::Id::new(table_id));
            for col in columns {
                builder = builder.column(col);
            }

            // Width apply (ADR-0151 §SD4), before header()/body() call
            // TableState::load. reset() addresses ui.id().with(id_salt) — the
            // same id_salt set above — so it drops exactly this table's state
            // and the next layout rebuilds from each column's initial width.
            if let Some(epoch) = apply_widths_epoch
                && !self.width_epoch_matches(table_id, epoch)
            {
                builder.reset();
                self.set_width_epoch(table_id, epoch);
            }
            if striped {
                builder = builder.striped(true);
            }
            if cells_centered_v {
                builder = builder.cell_layout(egui::Layout::left_to_right(egui::Align::Center));
            }
            builder = builder.vscroll(vscroll);
            if min_scrolled_height > 0.0 {
                builder = builder.min_scrolled_height(min_scrolled_height);
            }
            if max_scroll_height > 0.0 {
                builder = builder.max_scroll_height(max_scroll_height);
            }
            if let Some(row) = scroll_to_row {
                builder = builder.scroll_to_row(row, None);
            }
            if let Some((h, v)) = auto_shrink {
                builder = builder.auto_shrink([h, v]);
            }

            let interp = self;
            if header_height > 0.0 {
                let table = builder.header(header_height, |mut header| {
                    for col_idx in 0..col_count as u32 {
                        let block = header_blocks.get(&(0u32, col_idx));
                        header.col(|ui| {
                            if let Some(block) = block
                                && !block.is_empty()
                            {
                                let _ = interp.replay_deferred_block(&ctx_cloned, ui, block);
                            }
                        });
                    }
                });
                table.body(|body| {
                    new_table_render_rows(
                        body,
                        &row_heights,
                        &row_blocks,
                        col_count,
                        interp,
                        &ctx_cloned,
                    );
                });
            } else {
                builder.body(|body| {
                    new_table_render_rows(
                        body,
                        &row_heights,
                        &row_blocks,
                        col_count,
                        interp,
                        &ctx_cloned,
                    );
                });
            }
        });

        Ok(())
    }
}

/// Drains row content blocks into an `egui_extras::TableBody`.
fn new_table_render_rows<R: std::io::BufRead, W: std::io::Write>(
    body: egui_extras::TableBody<'_>,
    row_heights: &[f32],
    row_blocks: &std::collections::HashMap<(u64, u32), Vec<u8>>,
    col_count: usize,
    interp: &mut ImZeroFffi<'_, R, W>,
    ctx: &egui::Context,
) {
    body.heterogeneous_rows(row_heights.iter().copied(), |mut row| {
        let row_idx = row.index() as u64;
        for col_idx in 0..col_count as u32 {
            let block = row_blocks.get(&(row_idx, col_idx));
            row.col(|ui| {
                if let Some(block) = block
                    && !block.is_empty()
                {
                    let _ = interp.replay_deferred_block(ctx, ui, block);
                }
            });
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The paint budget (ADR-0338) cuts a batch to what fits, skips a single
    /// shape that does not, never holds back clip bookkeeping, and counts
    /// each cut once.
    #[test]
    fn paint_budget_cuts_batches_and_skips_shapes() {
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(Vec::<u8>::new()), Vec::<u8>::new());
        interp.paint_vertex_budget = 100;
        let segs = |n: usize| PaintCmd::Segments {
            x0s: vec![0.0; n],
            y0s: vec![0.0; n],
            x1s: vec![1.0; n],
            y1s: vec![1.0; n],
            cols: vec![0; n],
            width: 1.0,
            tessellated: false,
            feathered: false,
        };
        assert_eq!(interp.admit_paint_cmd(&segs(10)), 10, "40 of 100");
        assert_eq!(
            interp.admit_paint_cmd(&segs(100)),
            15,
            "the 60 left hold 15 quads"
        );
        assert_eq!(interp.paint_skipped, 1);
        let circle = PaintCmd::CircleFilled {
            cx: 0.0,
            cy: 0.0,
            radius: 4.0,
            fill: egui::Color32::RED,
        };
        assert_eq!(
            interp.admit_paint_cmd(&circle),
            0,
            "nothing left for a whole shape"
        );
        assert_eq!(
            interp.admit_paint_cmd(&PaintCmd::ClipPop),
            0,
            "costs nothing, so never cut"
        );
        assert_eq!(interp.paint_skipped, 2);
        interp.capture_replay = true;
        assert_eq!(
            interp.admit_paint_cmd(&circle),
            1,
            "a capture replay is not held to it"
        );
    }

    /// A deferred block whose message errors mid-apply must not leave that
    /// message's entry on the frame stacks: the enclosing pipe message's
    /// `end_consume_message` would otherwise pop the stale replay entry.
    #[test]
    fn replay_error_leaves_frame_stacks_balanced() {
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(Vec::<u8>::new()), Vec::<u8>::new());
        // AddSpace declares 4 argument bytes, but the block ends before them.
        let mut block = Vec::new();
        block.extend_from_slice(&8u32.to_le_bytes());
        block.extend_from_slice(&(FuncProcId::AddSpace as u32).to_le_bytes());
        let ctx = egui::Context::default();
        let mut replay_result = None;
        ctx.run_ui(egui::RawInput::default(), |ui| {
            let ctx = ui.ctx().clone();
            replay_result = Some(interp.replay_deferred_block(&ctx, ui, &block));
        })
        .textures_delta
        .clear();
        assert!(matches!(replay_result, Some(Err(_))));
        assert!(interp.message_offsets.is_empty());
        assert!(interp.message_lengths.is_empty());
        assert!(interp.message_func_proc_ids_raw.is_empty());
    }

    /// An offset above the live cursor is a stack inconsistency, reported as
    /// an error rather than an integer underflow.
    #[test]
    fn end_consume_message_offset_past_cursor_is_an_error() {
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(Vec::<u8>::new()), Vec::<u8>::new());
        interp.message_offsets.push(16);
        interp.message_lengths.push(4);
        interp.message_func_proc_ids_raw.push(FuncProcId::AddSpace as u32);
        assert!(matches!(
            interp.end_consume_message(),
            Err(InterpretError::FrameStackUnderflow(_))
        ));
    }

    #[test]
    fn test_write_png_creates_valid_file() {
        let dir = std::env::temp_dir();
        let path = dir.join("imzero2_test_screenshot.png");
        let path_str = path.to_str().expect("valid path");

        // 2x2 red/green/blue/white RGBA image
        #[allow(clippy::indexing_slicing)]
        let rgba: Vec<u8> = vec![
            255, 0, 0, 255, // red
            0, 255, 0, 255, // green
            0, 0, 255, 255, // blue
            255, 255, 255, 255, // white
        ];

        ImZeroFffi::<std::io::BufReader<std::io::Empty>, std::io::Sink>::write_png(
            path_str, &rgba, 2, 2,
        )
        .expect("write_png should succeed");

        // Verify file exists and is a valid PNG
        let file_data = std::fs::read(&path).expect("should read file");
        assert!(file_data.len() > 8, "PNG file should not be empty");
        // PNG magic bytes
        assert_eq!(&file_data[..8], &[137, 80, 78, 71, 13, 10, 26, 10]);

        // Decode and verify dimensions + pixels
        let decoder = png::Decoder::new(std::io::Cursor::new(&file_data));
        let mut reader = decoder.read_info().expect("valid PNG header");
        let info = reader.info();
        assert_eq!(info.width, 2);
        assert_eq!(info.height, 2);
        assert_eq!(info.color_type, png::ColorType::Rgba);
        assert_eq!(info.bit_depth, png::BitDepth::Eight);

        let mut decoded =
            vec![0u8; reader.output_buffer_size().expect("buffer size computable for 2x2 image")];
        let frame = reader.next_frame(&mut decoded).expect("decode frame");
        let decoded = &decoded[..frame.buffer_size()];
        assert_eq!(decoded, &rgba[..], "decoded pixels must match input");

        // Cleanup
        std::fs::remove_file(&path).ok();
    }

    #[test]
    fn test_write_png_fails_on_invalid_path() {
        let result = ImZeroFffi::<std::io::BufReader<std::io::Empty>, std::io::Sink>::write_png(
            "/nonexistent/dir/screenshot.png",
            &[0, 0, 0, 255],
            1,
            1,
        );
        assert!(result.is_err());
    }

    #[test]
    fn read_id_rejects_zero_widget_id() {
        let mut payload = Vec::new();
        // U64 varint/leb or fixed little-endian? Use the same binary format read_u64 expects:
        // write 8 zero bytes (read_u64 reads 8-byte little-endian u64).
        payload.extend_from_slice(&0u64.to_le_bytes());
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(payload), Vec::<u8>::new());
        let res = interp.read_id();
        assert!(matches!(
            res,
            Err(crate::fffi::common::FffiError::NullWidgetId)
        ));
    }

    #[test]
    fn capture_keys_records_per_event_modifiers_and_repeat_edges() {
        let ctx = egui::Context::default();
        let tab_code = crate::imzero2::keycodes::imzero_key_code(egui::Key::Tab);
        assert_ne!(tab_code, 0);
        let mask = 1u64 << tab_code;

        let raw = egui::RawInput {
            events: vec![
                egui::Event::Key {
                    key: egui::Key::Tab,
                    physical_key: None,
                    pressed: true,
                    repeat: false,
                    modifiers: egui::Modifiers::NONE,
                },
                egui::Event::Key {
                    key: egui::Key::Tab,
                    physical_key: None,
                    pressed: true,
                    repeat: true,
                    modifiers: egui::Modifiers::SHIFT,
                },
            ],
            ..Default::default()
        };
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(Vec::<u8>::new()), Vec::<u8>::new());
        ctx.run_ui(raw, |_ui| {
            interp.capture_keys_from_ctx(&ctx, 42, mask, 0, 0, false);
        })
        .textures_delta
        .clear();
        assert_eq!(interp.r26_key_capture_ids, vec![42, 42]);
        assert_eq!(interp.r26_key_capture_codes, vec![tab_code, tab_code]);
        assert_eq!(
            interp.r26_key_capture_mods,
            vec![
                crate::imzero2::keychord::mods_byte(&egui::Modifiers::NONE),
                crate::imzero2::keychord::mods_byte(&egui::Modifiers::SHIFT),
            ]
        );
        // edges: bit 0 = pressed, bit 1 = repeat
        assert_eq!(interp.r26_key_capture_edges, vec![1, 3]);
    }

    #[test]
    fn capture_keys_translates_copy_event_only_when_command_c_chord_is_requested() {
        let ctx = egui::Context::default();
        let code_c = crate::imzero2::keycodes::imzero_key_code(egui::Key::C);
        let code_a = crate::imzero2::keycodes::imzero_key_code(egui::Key::A);
        assert_ne!(code_c, 0);
        assert_ne!(code_a, 0);

        // Without KeyC + MOD_COMMAND in chord_mask, Event::Copy stays in the queue.
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(Vec::<u8>::new()), Vec::<u8>::new());
        let raw_keep = egui::RawInput {
            events: vec![egui::Event::Copy],
            ..Default::default()
        };
        let mut kept_after = 0usize;
        ctx.run_ui(raw_keep, |_ui| {
            interp.capture_keys_from_ctx(
                &ctx,
                11,
                0,
                1u64 << code_a,
                crate::imzero2::keychord::MOD_COMMAND,
                false,
            );
            kept_after = ctx.input(|i| i.events.len());
        })
        .textures_delta
        .clear();
        assert_eq!(
            kept_after, 1,
            "Event::Copy must remain untouched for non-capturing widgets"
        );
        assert!(interp.r26_key_capture_ids.is_empty());

        // With KeyC + MOD_COMMAND in chord_mask, Event::Copy is consumed and pushed onto R26.
        let raw_take = egui::RawInput {
            events: vec![egui::Event::Copy],
            ..Default::default()
        };
        let mut remaining = 99usize;
        ctx.run_ui(raw_take, |_ui| {
            interp.capture_keys_from_ctx(
                &ctx,
                77,
                0,
                (1u64 << code_a) | (1u64 << code_c),
                crate::imzero2::keychord::MOD_COMMAND,
                false,
            );
            remaining = ctx.input(|i| i.events.len());
        })
        .textures_delta
        .clear();
        assert_eq!(remaining, 0, "Event::Copy must be consumed once captured");
        assert_eq!(interp.r26_key_capture_ids, vec![77]);
        assert_eq!(interp.r26_key_capture_codes, vec![code_c]);
        assert_eq!(
            interp.r26_key_capture_mods,
            vec![crate::imzero2::keychord::MOD_COMMAND]
        );
        assert_eq!(interp.r26_key_capture_edges, vec![1]);
    }

    #[test]
    fn prepare_next_frame_clears_transient_registers() {
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(Vec::<u8>::new()), Vec::<u8>::new());
        interp.r9_u64_ids.push(1);
        interp.r9_u64_values.push(2);
        interp.r9_i64_ids.push(3);
        interp.r9_i64_values.push(-4);
        interp.r9_f64_ids.push(5);
        interp.r9_f64_values.push(6.0);
        interp.r9_s_ids.push(7);
        interp.r9_s_values.push("stale".to_owned());
        interp.r10_true_ids.push(8);
        interp.r10_false_ids.push(9);
        interp.et_row_heights.push(24.0);
        interp.r27_work_rect =
            egui::Rect::from_min_max(egui::pos2(0.0, 0.0), egui::pos2(10.0, 10.0));

        interp.prepare_next_frame();

        assert!(interp.r9_u64_ids.is_empty());
        assert!(interp.r9_i64_ids.is_empty());
        assert!(interp.r9_f64_ids.is_empty());
        assert!(interp.r9_s_ids.is_empty());
        assert!(interp.r10_true_ids.is_empty());
        assert!(interp.r10_false_ids.is_empty());
        assert!(interp.et_row_heights.is_empty());
        assert!(interp.r27_work_rect.min.x.is_nan());
    }

    #[test]
    fn evict_retained_maps_caps_by_lru_without_idle_ttl() {
        let mut interp = ImZeroFffi::new(std::io::Cursor::new(Vec::<u8>::new()), Vec::<u8>::new());
        interp.set_width_epoch(100, 7);
        assert!(interp.width_epoch_matches(100, 7));

        // Idle entries below the 512-entry cap are retained across arbitrary tick advances.
        interp.retained_tick = 50_000;
        interp.evict_retained_maps();
        assert!(interp.width_epoch_matches(100, 7));

        // Exceeding the 512-entry cap evicts the oldest entries while preserving recently touched ones.
        for id in 1_u64..=600 {
            interp.retained_tick = interp.retained_tick.wrapping_add(1);
            interp.set_width_epoch(id, id as u32);
        }
        // Touch id 1 so it becomes the most recently used entry.
        interp.retained_tick = interp.retained_tick.wrapping_add(1);
        assert!(interp.width_epoch_matches(1, 1));

        interp.evict_retained_maps();
        assert_eq!(interp.width_epochs.len(), 512);
        assert_eq!(interp.width_epoch_last_used.len(), 512);
        assert!(interp.width_epoch_matches(1, 1));
        assert!(interp.width_epoch_matches(600, 600));
        assert!(!interp.width_epoch_matches(2, 2));
    }
}
