package recordtable

import (
	"math"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// CellFrameSalt lifts a body cell's *inset-frame* id off the cell's own
// (button) id, so the frame and the button it wraps get distinct widget ids.
// [Chrome.SelectableCell] mints it for every cell. A host that packs its cell
// ids as base + row*stride + col keeps bit 40 clear for any result it can
// hold; [RenderGrid] scopes its cells per row and keys them by column
// position, far below it.
const CellFrameSalt uint64 = 1 << 40

// SparklineSalt derives a companion sparkline canvas id inside a cell that
// also draws text, keeping the button id on the unsalted cell id.
const SparklineSalt uint64 = 1 << 50

// HeaderFrameSalt does the same for a header cell's inset frame, on a bit of
// its own so a header frame can never collide with a body-cell frame.
const HeaderFrameSalt uint64 = 1 << 60

// MinContentWidth is the narrowest run of *content* a column keeps when the
// user drags it in — a couple of monospace glyphs, enough to see that
// something is there and to find the resize handle again. The width floor a
// grid actually enforces is this plus the cell inset on both sides
// ([DragMinWidth]): counting only the leading inset left the trailing
// gridline sitting in the glyphs of the header.
const MinContentWidth float32 = 24

// MaxColumnWidth is the widest a column may be dragged, and the ceiling stored
// overrides are clamped to. One constant for both so the live drag and the
// stored value cannot disagree — a column pinned at the drag ceiling would
// otherwise be re-clamped on load and read as a change.
const MaxColumnWidth float32 = 1200

// CellPadX is the horizontal inset [Chrome.Inset] gives a cell on each side at
// density d.
func CellPadX(d styletokens.DensityE) (pad float32) {
	return styletokens.PaddingTight(d)
}

// DragMinWidth is the narrowest a resizable column may get: the content floor
// plus the inset [Chrome.Inset] spends on *each* side. Hand it both to
// egui_table (EtColumn.RangeMinMax, the live drag floor) and to the width
// resolver (colwidth.Opts.MinPoints, the floor stored overrides are clamped
// to): a drag floor below the stored floor would be corrected only on the next
// load, and a column would appear to jump on restart.
func DragMinWidth(d styletokens.DensityE) (w float32) {
	return MinContentWidth + 2*CellPadX(d)
}

// RowHeight is a grid row's default height at density d: Tight 16, Standard
// [DefaultRowHeight] (18), Roomy 22 — each on the 2 px design-system grid.
func RowHeight(d styletokens.DensityE) (h float32) {
	switch d {
	case styletokens.DensityTight:
		return 16
	case styletokens.DensityRoomy:
		return 22
	default:
		return DefaultRowHeight
	}
}

// SelectionFill is the accent wash painted behind a selected cell when
// [Cell.SelectedFill] asks for one. It is styletokens.AccentDefault at ~35%
// alpha — the same accent, and roughly the same weight, as egui_table's own
// selected-row tint (ACCENT_DEFAULT.gamma_multiply(0.35), interpreter.rs).
// Built via color.Hex(token.AsHex()) with the alpha byte overridden, so it
// stays a token reference (designlint L2 flags raw color.RGBA, not Hex).
var SelectionFill = color.Hex((styletokens.AccentDefault.AsHex() & 0xffffff00) | 0x59)

// DefaultBarFill is the translucent data-bar fill painted behind a cell's text
// when [Cell.HasBar] is set and [Cell.BarColor] is zero (ADR-0440 (proposed) §SD6).
var DefaultBarFill = color.Hex((styletokens.AccentDefault.AsHex() & 0xffffff00) | 0x40)

// SparklineStroke and SparklineFill are the default polyline stroke and subtle
// area wash for [Cell.Sparkline] when [Cell.Toned] is unset.
var (
	SparklineStroke = color.Hex(styletokens.AccentDefault.AsHex())
	SparklineFill   = color.Hex((styletokens.AccentDefault.AsHex() & 0xffffff00) | 0x26)
)

// Chrome draws the parts every egui_table grid cell needs and egui_table does
// not provide: an inset on both sides, a header that lines up with its values,
// and a body cell whose whole rect is the click target.
//
// It is the cell layer only — the host still emits the columns, the table and
// the header/cell blocks. [RenderGrid] is built on it; a grid whose rows are
// not record rows (play's per-attribute view, several grid rows per entity)
// uses it directly. The zero value is unusable: Ids is required.
type Chrome struct {
	// Ids derives every frame and button id from the id the caller passes.
	Ids *c.WidgetIdStack
	// Note, when set, is handed the wire id of every cell button or sparkline
	// canvas [Chrome.SelectableCell] emits. A grid that replays captured cell
	// bytes ([RenderGrid] with a CellsKey) uses it to learn which response ids
	// gate a replay.
	Note func(wire uint64)
}

// ElideE is the end a text loses where its column is too narrow.
type ElideE uint8

const (
	// ElideHost leaves the cut to the client, at the text's end; the
	// accessibility tree keeps the whole text.
	ElideHost ElideE = iota
	// ElideEnd cuts the text's end in Go, so the tree and a scene read what
	// is drawn.
	ElideEnd
	// ElideStart cuts the text's start, in Go too: for paths, which are alike
	// at the front.
	ElideStart
)

// AlignE is the horizontal edge a column's header, aggregate and body cells
// stand against.
type AlignE uint8

const (
	// AlignAuto leaves alignment to the column's schema default or cell flags:
	// right for numeric columns, left for string-like columns, and centred
	// where neither applies.
	AlignAuto AlignE = iota
	// AlignLeft places text at the cell's leading edge.
	AlignLeft
	// AlignCenter centres text across the cell.
	AlignCenter
	// AlignRight places text at the cell's trailing edge.
	AlignRight
)

// Cell is one body cell's content and look for [Chrome.SelectableCell]. The
// zero value is an empty, unselected, centred, truncated cell; [Render]
// moves an auto-aligned cell of a numeric column to the right edge unless
// [Column.Align] says otherwise.
type Cell struct {
	Text string
	// Elide says which end a [Render] cell loses where its column is too
	// narrow. The grid puts the whole text on hover either way.
	Elide ElideE
	// Proportional renders Text in the proportional Body face instead of
	// Body.Mono (ADR-0440 (proposed) §SD6); [Column.Proportional] enables it
	// across a whole column.
	Proportional bool
	// Weak dims the text (a placeholder, a gutter).
	Weak bool
	// Selected marks the cell's button selected.
	Selected bool
	// SelectedFill paints [SelectionFill] behind the cell while it is
	// Selected. Leave it off where egui_table already paints the selected
	// row (EndETable.SelectedRow); turn it on where one source row spans
	// several grid rows, or under multi-row selection, which a single
	// SelectedRow index cannot cover.
	SelectedFill bool
	// Align sets the cell's horizontal alignment; when non-zero it wins over
	// LeftAlign, RightAlign and [Column.Align].
	Align AlignE
	// LeftAlign moves the text to the cell's left edge instead of centring
	// it, for free-text columns so their values line up under the
	// left-aligned header. Read when Align is [AlignAuto].
	LeftAlign bool
	// RightAlign moves the text to the cell's right edge, for numbers, whose
	// digits then stand under each other. LeftAlign wins over it; both yield
	// to a non-zero Align.
	RightAlign bool
	// Tone colours the text (or sparkline stroke) when Toned is set (a ✓ in
	// success, a ✗ in error).
	Tone  color.Color
	Toned bool
	// Fill paints the cell's background when Filled is set — a heat tint on
	// the value a list is ordered by. A selected cell's SelectedFill wins.
	Fill   color.Color
	Filled bool
	// Bar is a [0, 1] left-anchored horizontal magnitude bar painted behind
	// the cell's text when HasBar is set (ADR-0440 (proposed) §SD6); BarColor
	// overrides [DefaultBarFill].
	Bar      float32
	HasBar   bool
	BarColor color.Color
	// Sparkline, when non-empty, draws a miniature polyline with area wash and
	// terminal dot inside the cell inset (alone or beside Text).
	Sparkline []float32
	// Link, when non-empty, makes the cell a hyperlink to that URL instead
	// of a button: clicking it opens the link through the host's opener and
	// does not select the row — the row's other cells still do — since a
	// hyperlink's click is consumed by the widget and not reported back.
	Link string
	// Hover, when non-empty, is shown over the cell (the full value of a
	// shortened one).
	Hover string
	// Untruncated lets the text overflow the column. Set it on the one frame
	// a grid asks egui_table to fit its columns: egui_table sizes a column in
	// a sizing pass with each cell rect shrunk to the column minimum and
	// takes the cell's allocated width, so a truncated button reports its
	// truncated width and a cell wider than its header (`4111 •••• •••• 1111
	// ✓`, a long URL) stays truncated for good. Untruncated on that frame,
	// the button reports its intrinsic width and the column fits it;
	// egui_table discards and re-runs the frame, so the overflow is never
	// shown. Cut the text with [FitRunes] on that frame, so a column is not
	// sized to a paragraph.
	Untruncated bool
	// Wrap breaks the text into lines at the column's width, its own line
	// breaks kept, in place of cutting it at the edge. The row must be tall
	// enough to show them ([Input.WrapText]).
	Wrap bool
	// Probe, when non-zero, captures the rect of the cell's content under
	// this probe slot, for the grid to read its height a frame later.
	Probe uint64

	// colWidth and rowHeight pass the column's outer width and row pitch from
	// Render to SelectableCellResp for Bar and Sparkline geometry.
	colWidth  float32
	rowHeight float32
}

// Inset gives one grid cell — header or body — the same horizontal margin on
// each side and cuts its content at the inner edge.
//
// egui_table adds no margins of its own ("Does not add any margins to cells",
// its docs say, "add them yourself") and clips each cell to the column rect.
// A bare leading AddSpace pads the left only: the column reads off-centre, and
// anything wider than the column — a header label, a truncated value — is cut
// on the gridline itself, so the vertical border sits in the glyphs. It is
// most obvious at the narrowest width a column can be dragged to, where every
// header is wider than its column.
//
// A Frame carries the margin on both sides. Its background, when it has one,
// still spans the whole cell: egui paints the frame's *outer* rect, margins
// included, so a selected cell's accent band stays continuous across the row
// while its text is inset. UiClipToMaxRect then moves the cut from the
// gridline to the inner edge, which is what keeps the border off the glyphs;
// without it the Frame would pad content that fits and change nothing for
// content that does not. The margin also joins what a sizing pass measures,
// so an auto-fitted column fits its content *and* its insets.
//
// fill is painted behind the cell when filled is set; an unfilled Frame is
// transparent and paints nothing. id is the frame's own id; callers that
// wrap a widget keyed by the same number salt it ([HeaderFrameSalt],
// [CellFrameSalt]).
func (inst *Chrome) Inset(id uint64, padX float32, fill color.Color, filled bool, body func()) {
	inst.InsetBar(id, padX, fill, filled, 0, color.Transparent, body)
}

// InsetBar is [Chrome.Inset] with an optional left-anchored horizontal data
// bar painted above the cell fill and beneath body's widgets.
func (inst *Chrome) InsetBar(id uint64, padX float32, fill color.Color, filled bool, barWidth float32, barColor color.Color, body func()) {
	fr := c.Frame(inst.Ids.PrepareSeq(id)).
		InnerMarginSides(padX, padX, 0, 0)
	if filled {
		fr = fr.Fill(fill)
	}
	if barWidth > 0 {
		fr = fr.FillBarLeft(barWidth, barColor)
	}
	for range fr.KeepIter() {
		c.UiClipToMaxRect()
		body()
	}
}

// HeaderCell insets a header cell the same way body cells are inset, so a
// column title lines up with the values beneath it on both edges. id is the
// header's own number (a column position); the frame takes it salted with
// [HeaderFrameSalt], so the body may key a sort button by id unsalted.
func (inst *Chrome) HeaderCell(id uint64, padX float32, body func()) {
	inst.Inset(id^HeaderFrameSalt, padX, color.Transparent, false, body)
}

// headerCellAlign is HeaderCell aligned to match the column's values: at the
// right edge over numbers (with any type tag to the caption's left), centred
// when the column centres and carries no inline Sub tags, and left-aligned
// otherwise.
func (inst *Chrome) headerCellAlign(id uint64, padX float32, align AlignE, hasSub bool, body func()) {
	switch {
	case align == AlignRight:
		inst.HeaderCell(id, padX, func() {
			for range c.UiWithLayout().MainDirRightToLeft().CrossAlignCenter().KeepIter() {
				body()
			}
		})
	case align == AlignCenter && !hasSub:
		inst.HeaderCell(id, padX, func() {
			for range c.VerticalCenteredJustified().KeepIter() {
				body()
			}
		})
	default:
		inst.HeaderCell(id, padX, body)
	}
}

// SelectableCell renders one grid cell as a full-width, cross-justified
// selectable button so a primary click anywhere in the cell — not only on the
// painted glyphs — selects the row.
func (inst *Chrome) SelectableCell(id uint64, padX float32, cell Cell) (clicked bool) {
	return inst.SelectableCellResp(id, padX, cell).HasPrimaryClicked()
}

// SelectableCellResp is [Chrome.SelectableCell] with the whole response of
// the cell's button or sparkline canvas, for a host that reads more than the
// primary click. A link cell without a sparkline has no button and reports
// nothing.
func (inst *Chrome) SelectableCellResp(id uint64, padX float32, cell Cell) (resp c.ResponseFlagsE) {
	if cell.Hover != "" {
		hover := cell.Hover
		cell.Hover = ""
		for range c.HoverText(hover).KeepIter() {
			resp = inst.SelectableCellResp(id, padX, cell)
		}
		return
	}
	emitButton := func() (btnResp c.ResponseFlagsE) {
		if cell.Link != "" {
			c.HyperlinkTo(cell.Text, cell.Link).OpenInNewTab(true).Send()
			return
		}
		var rt c.RichTextScope
		if cell.Toned {
			rt = c.Atoms().BeginRichTextColored(cell.Tone, color.Transparent, cell.Text)
		} else {
			rt = c.Atoms().BeginRichText(cell.Text)
		}
		if !cell.Proportional {
			rt = rt.Monospace()
		}
		if cell.Weak {
			rt = rt.Weak()
		}
		// Derive once and hand the button the derived id: Note keys a
		// response gate on the wire id, and Derive consumes the prepared seq.
		wire := inst.Ids.PrepareSeq(id).Derive()
		if inst.Note != nil {
			inst.Note(wire)
		}
		btn := c.Button(c.MakeAbsoluteIdHighEntropy(wire), rt.End().Keep()).
			Frame(false).
			Selected(cell.Selected)
		switch {
		case cell.Wrap:
			btn = btn.Wrap()
		case !cell.Untruncated:
			btn = btn.Truncate()
		}
		btnResp = btn.SendResp()
		if cell.Probe != 0 {
			c.CaptureUiRect(cell.Probe)
		}
		return
	}
	fill, filled := cell.Fill, cell.Filled
	if cell.SelectedFill && cell.Selected {
		fill, filled = SelectionFill, true
	}
	barW, barCol := cell.barSpec()
	inst.InsetBar(id^CellFrameSalt, padX, fill, filled, barW, barCol, func() {
		if len(cell.Sparkline) > 0 {
			rowH := cell.rowHeight
			if rowH <= 0 {
				rowH = DefaultRowHeight
			}
			sparkH := max(rowH-4, 8)
			if cell.Text == "" && cell.Link == "" {
				wire := inst.Ids.PrepareSeq(id).Derive()
				if inst.Note != nil {
					inst.Note(wire)
				}
				sparkW := float32(64)
				if !cell.Untruncated && cell.colWidth > 0 {
					sparkW = max(cell.colWidth-2*padX, 16)
				}
				resp = emitSparkline(wire, sparkW, sparkH, cell.Sparkline, cell.Toned, cell.Tone)
				if cell.Probe != 0 {
					c.CaptureUiRect(cell.Probe)
				}
				return
			}
			sparkWire := inst.Ids.PrepareSeq(id ^ SparklineSalt).Derive()
			if inst.Note != nil {
				inst.Note(sparkWire)
			}
			availW := float32(96)
			if !cell.Untruncated && cell.colWidth > 0 {
				availW = max(cell.colWidth-2*padX, 32)
			}
			sparkW := min(max(availW*0.45, 20), max(availW-24, 16))
			sparkResp := emitSparkline(sparkWire, sparkW, sparkH, cell.Sparkline, cell.Toned, cell.Tone)
			var btnResp c.ResponseFlagsE
			cell.justify(func() { btnResp = emitButton() })
			resp = sparkResp | btnResp
			return
		}
		cell.justify(func() { resp = emitButton() })
	})
	return
}

func emitSparkline(wire uint64, w, h float32, series []float32, toned bool, tone color.Color) c.ResponseFlagsE {
	stroke, area := SparklineStroke, SparklineFill
	if toned && tone.Kind() != color.ColorKindNone {
		stroke = tone
		if lit := tone.Literal(); lit != 0 {
			area = color.Hex((lit & 0xffffff00) | 0x26)
		}
	}
	lo, hi := float32(math.Inf(1)), float32(math.Inf(-1))
	validCount := 0
	for _, v := range series {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
		validCount++
	}
	const margin float32 = 2
	x0, x1 := margin, max(w-margin, margin)
	y0, y1 := margin, max(h-margin, margin)
	if validCount == 1 {
		c.PaintCircleFilled((x0+x1)*0.5, (y0+y1)*0.5, 1.75, stroke).Send()
	} else if validCount >= 2 {
		spanX := max(float32(len(series)-1), 1)
		spanY := hi - lo
		xs := make([]float32, 0, validCount)
		ys := make([]float32, 0, validCount)
		for i, v := range series {
			f := float64(v)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				continue
			}
			px := x0 + (float32(i)/spanX)*(x1-x0)
			py := (y0 + y1) * 0.5
			if spanY > 0 {
				py = y1 - ((v-lo)/spanY)*(y1-y0)
			}
			xs = append(xs, px)
			ys = append(ys, py)
		}
		polyXs := make([]float32, 0, len(xs)+2)
		polyYs := make([]float32, 0, len(ys)+2)
		polyXs = append(polyXs, xs[0])
		polyYs = append(polyYs, y1)
		polyXs = append(polyXs, xs...)
		polyYs = append(polyYs, ys...)
		polyXs = append(polyXs, xs[len(xs)-1])
		polyYs = append(polyYs, y1)
		c.PaintPolygonFilled(polyXs, polyYs, area).Concave().Send()
		c.PaintPolyline(xs, ys, stroke, 1.25).Send()
		c.PaintCircleFilled(xs[len(xs)-1], ys[len(ys)-1], 1.75, stroke).Send()
	}
	c.PaintCanvas(c.MakeAbsoluteIdHighEntropy(wire), w, h).
		Sense(true, false, true).
		Send()
	return c.CurrentApplicationState.StateManager.GetResponseByIdRaw(wire)
}

func (inst *Cell) barSpec() (w float32, col color.Color) {
	if !inst.HasBar || inst.Bar <= 0 {
		return 0, color.Transparent
	}
	outerW := inst.colWidth
	if outerW <= 0 {
		outerW = DefaultColumnWidth
	}
	w = min(max(inst.Bar, 0), 1) * outerW
	col = inst.BarColor
	if col.Kind() == color.ColorKindNone {
		col = DefaultBarFill
	}
	return w, col
}

func (inst *Cell) resolvedAlign(fallback AlignE) AlignE {
	switch {
	case inst.Align != AlignAuto:
		return inst.Align
	case inst.LeftAlign:
		return AlignLeft
	case inst.RightAlign:
		return AlignRight
	case fallback != AlignAuto:
		return fallback
	default:
		return AlignCenter
	}
}

// justify runs body in the layout that stretches it across the cell with its
// text at the edge the cell asks for.
func (inst *Cell) justify(body func()) {
	switch inst.resolvedAlign(AlignCenter) {
	case AlignLeft:
		for range c.UiWithLayout().MainDirTopDown().CrossAlignMin().CrossJustify(true).KeepIter() {
			body()
		}
	case AlignRight:
		for range c.UiWithLayout().MainDirTopDown().CrossAlignMax().CrossJustify(true).KeepIter() {
			body()
		}
	default:
		for range c.VerticalCenteredJustified().KeepIter() {
			body()
		}
	}
}
