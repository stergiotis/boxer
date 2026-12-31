package kanban

import (
	"errors"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// moveKindE is the one card action a frame can carry (a user can click at most
// one control per frame). Collected during the render pass and applied after it,
// so Cards is never mutated mid-iteration.
type moveKindE uint8

const (
	moveKindNone moveKindE = iota
	moveKindLeft
	moveKindRight
	moveKindUp
	moveKindDown
)

const (
	// bodyGap separates two lines of a card.
	bodyGap float32 = 2
	// headerBadgePad is what a count badge adds around its number.
	headerBadgePad float32 = 16
	// scrollAlignCenter is ScrollToCursor's alignment code (0 top, 1 centre,
	// 2 bottom).
	scrollAlignCenter uint8 = 1
	// emptyColumnHeaderClear offsets the drop insertion line below a column
	// header when the target column has no other cards, so it lands in the card
	// area rather than over the title.
	emptyColumnHeaderClear float32 = 34
	// ghostLineHeightRatio spaces the drag ghost's wrapped title lines, as a
	// multiple of the font size. paintText has no line height of its own —
	// every line is a separate call — so this stands in for the leading egui
	// gives a wrapped label, and it is the main font's own: Noto Sans reports
	// ascent + descent + gap = 1.362 em (measured off its hhea at 12, 13 and
	// 14 px, where it is that ratio at each). Tighter overlaps a capital with
	// the descender above it; a host on a different face gets that face's
	// leading rather than this one, which for a Latin proportional font is
	// within a few hundredths.
	ghostLineHeightRatio float32 = 1.362
)

// showMoveButtons toggles the per-card move footer. Off by default — the
// buttons are not yet styled well enough, and drag-and-drop already moves
// cards; flip to true to bring them back (they still work).
//
// One thing that made them look unstyled is now fixed: their glyphs were the
// geometric triangles, which no loaded text font covers, so each was drawn by
// whatever the fallback chain answered with. See renderControls.
const showMoveButtons = false

// Input is the per-frame render request.
type Input struct {
	// Ids is the widget id stack supplied by the host (the tour / window scopes
	// each instance so two boards never collide).
	Ids *c.WidgetIdStack
	// ScopeKey disambiguates instances that share one unscoped parent; Render
	// opens IdScope(Ids.PrepareStr(ScopeKey)) around the whole board.
	ScopeKey string
	// Model is the board's data, mutated in place on a move.
	Model *Model
	// State is the host-owned selection and drag; required (W9). A nil
	// State draws an error in place of the board.
	State *State
	// FillHost tells Render its host already gives it a bounded height, so it
	// fills that rect rather than flooring to boardMinHeight. Dock-tab leaves
	// set this true; a vertically-unbounded gallery ScrollArea leaves it false.
	FillHost bool
	// ReadOnly hides the move controls and suppresses moves; selection still
	// works.
	ReadOnly bool
	// ColumnWidth is the width of a lane's cards. 0 lets the lanes share the
	// pane where they fit side by side, within bounds, and takes a default
	// width where they do not.
	ColumnWidth float32
	// Whole draws every lane at its full height with no scrolling of its own
	// and every card in it, for a host that captures the board as a document
	// rather than showing it in a pane.
	Whole bool
	// Group selects the arrangement: GroupNone (flat, the default),
	// GroupByParent (a swimlane per parent), or GroupByField (a swimlane per
	// GroupField value). Pointer-drag is available in flat mode; grouped modes
	// are a read/select view for now.
	Group GroupModeE
	// GroupField maps a card to its swimlane key + display label, used when
	// Group == GroupByField (e.g. `return ownerByID[c.ID], ownerByID[c.ID]` to
	// group by owner). The caller keeps the attribute; Card stays lean. Ignored
	// in other modes; a nil func with GroupByField falls back to flat.
	GroupField func(c *Card) (key, label string)
}

// Result is what one Render reports.
type Result struct {
	// Moves are the lane or order changes applied to the Model this frame,
	// in the order they happened; nil when none.
	Moves []Move
	// Clicked is the card whose frame was clicked this frame, 0 for none.
	// The selection in State has already moved to it.
	Clicked uint64
	// Selected is the card the person moved the selection to this frame, by a
	// click or by the keyboard, 0 for none. The selection in State has
	// already moved to it.
	Selected uint64
	// Err is set when the board cannot be drawn: a nil State.
	Err error
}

// ErrNeedsState is Result.Err when Input.State is nil.
var ErrNeedsState = errors.New("kanban: Input.State is required")

// Render draws the board: columns left-to-right inside one sideways
// ScrollArea, each a lane with its header above its own scrolled stack of
// cards. A move made by a drop or by the keyboard is applied to the Model and
// reported in [Result.Moves].
func Render(in Input) (res Result) {
	m, st := in.Model, in.State
	if st == nil {
		for rt := range c.RichTextLabel(ErrNeedsState.Error()) {
			rt.Small().Weak()
		}
		res.Err = ErrNeedsState
		return
	}
	if m == nil || len(m.Columns) == 0 {
		for rt := range c.RichTextLabel("The board has no lanes.") {
			rt.Small().Weak()
		}
		return
	}
	st.clicked = 0
	defer func() {
		res.Clicked = st.clicked
		if st.clicked != 0 {
			res.Selected = st.clicked
		}
	}()
	grouped := in.Group == GroupByParent || (in.Group == GroupByField && in.GroupField != nil)

	var actCard uint64
	var act moveKindE
	var g geometry

	for range c.IdScope(in.Ids.PrepareStr(in.ScopeKey)) {
		g = st.plan(in, m)
		st.sizeSeqs(len(m.Columns), len(m.Cards))
		st.heights.learn(m, g.colW, g.density)
		applyKeys(in, m, st, !grouped, func() cells {
			if grouped {
				return m.laneCells(groupedSwimlanes(in, m))
			}
			return m.flatCells()
		}, &res)
		st.focused = st.keyFrameID != 0 &&
			c.CurrentApplicationState.StateManager.GetResponseByIdRaw(st.keyFrameID).HasFocus()
		kf := c.Frame(in.Ids.PrepareStr("keys")).CaptureKeys(uint64(boardKeyMask))
		st.keyFrameID = kf.Id()
		for range kf.KeepIter() {
			// The scroll areas keep their offsets under this id, so that two
			// boards in one ui do not share them.
			for range c.PushId(in.Ids.PrepareStr("board")).KeepIter() {
				if grouped {
					renderGrouped(in, m, st, g)
				} else {
					actCard, act = renderFlat(in, m, st, g)
				}
			}
		}
		if st.clicked != 0 {
			// Clicking a card focuses the board, so the arrow keys work
			// straight after. The capture Frame does not sense clicks, so
			// focus is asked for here rather than arriving on its own.
			c.RequestFocus(st.keyFrameID)
		}
	}
	if grouped {
		return
	}

	if act != moveKindNone && !in.ReadOnly {
		idx := m.cardIndex(actCard)
		var mv Move
		var ok bool
		switch act {
		case moveKindLeft:
			mv, ok = m.shiftColumn(idx, -1)
		case moveKindRight:
			mv, ok = m.shiftColumn(idx, +1)
		case moveKindUp:
			mv, ok = m.reorderWithin(idx, -1)
		case moveKindDown:
			mv, ok = m.reorderWithin(idx, +1)
		}
		if ok {
			res.Moves = append(res.Moves, mv)
		}
	}

	// Drag-and-drop: while a card is held, recompute the drop target from the
	// pointer + last frame's captured rects and paint the ghost + insertion
	// line over everything; apply on release. Uses the previous frame's rects
	// (one-frame lag), which is exact here because the layout is frozen for the
	// duration of a drag — nothing moves until the drop lands.
	if st.drag != nil {
		updateAndPaintDrag(st, m, g.density)
		if st.dragStop {
			if st.drag.dropOK && !in.ReadOnly {
				if mv, ok := m.moveTo(st.drag.cardID, st.drag.dropColumn, st.drag.dropIndex); ok {
					res.Moves = append(res.Moves, mv)
				}
			}
			st.drag = nil
			st.dragStop = false
		}
	}
	return
}

// plan probes the pane and lays the lanes out in it. The probe answers one
// frame late, and not at all while the host discards the board (a hidden
// tab), so the last good size is held.
func (st *State) plan(in Input, m *Model) (g geometry) {
	if w, h, ok := c.CapturePaneSize(in.Ids.ProbeSeq("pane")); ok {
		st.paneW, st.paneH = w, h
	}
	h := boardMinHeight
	if in.FillHost && st.paneH > 0 && st.paneH < boardMaxHeight {
		h = st.paneH
	}
	return planBoard(st.paneW, h, in.ColumnWidth, len(m.Columns), styletokens.ActiveDensity())
}

// renderFlat draws the lanes side by side. Each is placed at a computed rect,
// so its height is the board's and not its content's.
func renderFlat(in Input, m *Model, st *State, g geometry) (actCard uint64, act moveKindE) {
	take := func(card uint64, kind moveKindE) {
		if kind != moveKindNone {
			actCard, act = card, kind
		}
	}
	if in.Whole {
		for range c.HorizontalTop().KeepIter() {
			c.UiSetItemSpacing(0, 0)
			for i := range m.Columns {
				take(renderColumn(in, m, st, i, g))
				c.AddSpace(g.gap)
			}
		}
		return
	}
	for range c.ScrollArea().Hscroll(true).Vscroll(false).AutoShrink(false, false).KeepIter() {
		st.probeBoard(in.Ids)
		c.UiSetMinWidth(g.boardW())
		c.UiSetMinHeight(g.laneH())
		for i := range m.Columns {
			x := g.laneX(i)
			for range c.AllocateUiAtRect(x, 0, x+g.laneW(), g.laneH()).KeepIter() {
				c.UiClipToMaxRect()
				take(renderColumn(in, m, st, i, g))
			}
		}
		st.revealSideways(m, g)
	}
	return
}

// probeBoard reads how far the board is scrolled sideways.
func (st *State) probeBoard(ids *c.WidgetIdStack) {
	sm := c.CurrentApplicationState.StateManager
	content := ids.ProbeSeq("board")
	c.CaptureUiAvailableRect(content)
	pane, ok := sm.GetUiRect(ids.ProbeSeq("pane"))
	r, ok2 := sm.GetUiRect(content)
	if ok && ok2 {
		st.boardOff = pane.MinX - r.MinX
	}
}

// revealSideways scrolls the lane of the card to reveal into the pane and
// ends the request. The lane's own scroll was asked for inside the lane.
func (st *State) revealSideways(m *Model, g geometry) {
	if st.reveal == 0 {
		return
	}
	if st.revealWait {
		// The lane has not reported the heights the place follows from.
		st.revealWait = false
		c.RequestRepaint()
		return
	}
	card := m.cardByID(st.reveal)
	st.reveal = 0
	if card == nil || g.paneW <= 0 {
		return
	}
	x := g.laneX(m.columnIndex(card.ColumnID))
	if at, ok := scrollPoint(st.boardOff, g.paneW, x, x+g.laneW()); ok {
		scrollTo(at, 0)
	}
}

// scrollTo asks the enclosing scroll area to centre the point (x, y) of the
// content. It goes after the content it measures from.
func scrollTo(x, y float32) {
	for range c.AllocateUiAtRect(x, y, x, y).KeepIter() {
		c.ScrollToCursor(scrollAlignCenter)
	}
}

// RenderLegend draws the board's dot legend: an always-visible row of one
// coloured "●" + Label pair per entry, each carrying dk.Tooltip as a hover
// tooltip when set. It is a separate call from Render — not drawn
// automatically — so the host places it wherever it fits (above the board, a
// toolbar, a footer); a no-op when legend is empty, so it is safe to call
// unconditionally every frame.
func RenderLegend(legend []DotKind) {
	if len(legend) == 0 {
		return
	}
	density := styletokens.ActiveDensity()
	for range c.Horizontal().KeepIter() {
		for i, dk := range legend {
			renderLegendEntry(dk)
			if i < len(legend)-1 {
				c.AddSpace(styletokens.GapItems(density))
			}
		}
	}
}

// renderLegendEntry draws one legend swatch + label. The tooltip (when set)
// wraps only the label RichTextLabel call — a single widget, matching every
// other HoverText call site in this codebase (badge.Tooltip, the schemaview
// legend toggle, labeledField's HoverText-wrapped text field): wrapping a
// whole multi-widget Horizontal in HoverText was tried first and silently
// dropped its content, so the swatch dot stays outside the wrap.
func renderLegendEntry(dk DotKind) {
	for rt := range c.RichTextLabelColored(dk.Color, color.Transparent, swatchGlyph) {
		rt.Small()
	}
	if dk.Tooltip == "" {
		for rt := range c.RichTextLabel(dk.Label) {
			rt.Weak().Small()
		}
		return
	}
	for range c.HoverText(dk.Tooltip).KeepIter() {
		for rt := range c.RichTextLabel(dk.Label) {
			rt.Weak().Small()
		}
	}
}

// renderColumn draws one lane: a panel Frame around a width-pinned Vertical
// carrying the header and, scrolled under it, the lane's cards.
func renderColumn(in Input, m *Model, st *State, colIdx int, g geometry) (actCard uint64, act moveKindE) {
	ids := in.Ids
	col := m.Columns[colIdx]
	idxs := m.cardIndicesIn(col.ID)

	for range c.IdScope(ids.PrepareStr("col")) {
		for range c.IdScope(ids.PrepareSeq(col.ID)) {
			st.laneSeq[colIdx] = ids.ProbeSeq("rect")
			// The right margin is the scroll area's: its bar stands there,
			// clear of the cards.
			for range c.Frame(ids.PrepareStr("lane")).
				Fill(color.Hex(styletokens.NeutralBgPanel.AsHex())).
				CornerRadius(styletokens.RoundingMd).
				InnerMarginSides(g.pad, 0, g.pad, g.pad).
				KeepIter() {
				for range c.Vertical().KeepIter() {
					c.UiSetItemSpacing(0, 0)
					c.UiSetMinWidth(g.colW + g.pad)
					c.UiSetMaxWidth(g.colW + g.pad)
					renderColumnHeader(ids, col, len(idxs), len(m.Cards), g)
					c.AddSpace(g.cardGap)
					if in.Whole {
						actCard, act = renderCards(in, m, st, colIdx, idxs, g)
						continue
					}
					sm := c.CurrentApplicationState.StateManager
					viewSeq, contentSeq := ids.ProbeSeq("view"), ids.ProbeSeq("content")
					c.CaptureUiAvailableRect(viewSeq)
					// A scroll area keeps its offset under the id of the ui it
					// is in, which is the same for every lane without this.
					for range c.PushId(ids.PrepareStr("scroll")).KeepIter() {
						for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).MinScrolledHeight(0).KeepIter() {
							c.CaptureUiAvailableRect(contentSeq)
							view, ok := sm.GetUiRect(viewSeq)
							content, ok2 := sm.GetUiRect(contentSeq)
							if ok && ok2 {
								st.views[colIdx] = laneView{offset: view.MinY - content.MinY, height: view.MaxY - view.MinY, ok: true}
							}
							actCard, act = renderCards(in, m, st, colIdx, idxs, g)
						}
					}
				}
				// Snapshot the lane's rect (viewport-absolute, one-frame lag)
				// for drag hit-testing: which column is the pointer over.
				c.CaptureUiRect(st.laneSeq[colIdx])
			}
		}
	}
	return
}

// renderCards draws a lane's cards top to bottom. A card known to stand clear
// of the lane's viewport is not drawn; the space it takes is. While a card is
// dragged they are all drawn, since the drop is measured against their rects.
func renderCards(in Input, m *Model, st *State, colIdx int, idxs []int, g geometry) (actCard uint64, act moveKindE) {
	c.UiSetMinWidth(g.colW)
	c.UiSetMaxWidth(g.colW)
	if len(idxs) == 0 {
		for rt := range c.RichTextLabel("No cards") {
			rt.Weak().Small()
		}
		return
	}
	view := st.views[colIdx]
	cull := !in.Whole && st.drag == nil
	var y, skipped float32
	revealAt, revealKnown := float32(-1), true
	for _, ci := range idxs {
		id := m.Cards[ci].ID
		h, known := st.heights.byID[id]
		if id == st.reveal {
			revealAt, revealKnown = y, revealKnown && known && view.ok
		} else if revealAt < 0 {
			revealKnown = revealKnown && known
		}
		if cull && known && !view.visible(y, h) {
			skipped += h + g.cardGap
			y += h + g.cardGap
			continue
		}
		if skipped > 0 {
			c.AddSpace(skipped)
			skipped = 0
		}
		aCard, aKind := renderCard(in, m, st, ci, g, colIdx == 0, colIdx == len(m.Columns)-1, !in.ReadOnly)
		if aKind != moveKindNone {
			actCard, act = aCard, aKind
		}
		y += h + g.cardGap
	}
	if skipped > 0 {
		c.AddSpace(skipped)
	}
	if revealAt >= 0 && !in.Whole {
		if !revealKnown {
			st.revealWait = true
			return
		}
		h := st.heights.byID[st.reveal]
		if at, ok := scrollPoint(view.offset, view.height, revealAt, revealAt+h); ok {
			scrollTo(0, at)
		}
	}
	return
}

// renderColumnHeader draws the lane title and a pill count of its cards. A
// title longer than the lane is cut and shown whole on hover.
func renderColumnHeader(ids *c.WidgetIdStack, col Column, count, total int, g geometry) {
	for range c.Horizontal().KeepIter() {
		c.UiSetItemSpacing(g.cardGap, 0)
		n := humanize.Comma(int64(count))
		font := textmetrics.Proportional(styletokens.ScaledPt(styletokens.HeadingPt, g.density))
		badgeW := textmetrics.Width(n, textmetrics.Proportional(styletokens.ScaledPt(styletokens.CaptionPt, g.density))) + headerBadgePad
		title := textmetrics.Elide(col.Title, g.colW-badgeW-g.cardGap, font)
		draw := func() {
			c.LabelAtoms(c.Atoms().BeginRichText(title).Strong().Heading().End().Keep()).Extend().Selectable(false).Send()
		}
		if title != col.Title {
			for range c.HoverText(col.Title).KeepIter() {
				draw()
			}
		} else {
			draw()
		}
		badge.New(ids.PrepareStr("count"), n).
			Tone(badge.ToneNeutral).
			Variant(badge.VariantSoft).
			Size(badge.SizeSm).
			Pill().
			Tooltip(laneShareText(count, total)).
			Send()
	}
}

// renderCard draws one card Frame (click-sensed for selection) and its controls.
// A card with dots says on hover what they count.
func renderCard(in Input, m *Model, st *State, ci int, g geometry, atFirst, atLast bool, dragEnabled bool) (actCard uint64, act moveKindE) {
	ids := in.Ids
	card := m.Cards[ci]
	kinds, counts, total := m.tally(card.Dots)

	for range c.IdScope(ids.PrepareStr("card")) {
		for range c.IdScope(ids.PrepareSeq(card.ID)) {
			st.cardSeq[ci] = ids.ProbeSeq("rect")
			st.heights.drawn = append(st.heights.drawn, drawnCard{id: card.ID, seq: st.cardSeq[ci]})
			// Wrap the frame + footer in one Vertical so the CaptureUiRect below
			// snapshots the whole card *unit*, not just the frame's inner content.
			// The drag insertion line is placed in the gaps between these unit
			// rects — capturing only the content rect (as an earlier cut did) put
			// the line inside the card, above its footer, instead of in the gap.
			for range c.Vertical().KeepIter() {
				if total > 0 {
					// Around the frame and not inside it: the frame's click
					// sense is above its body and takes the hover from it.
					for range c.HoverText(tallyText(kinds, counts)).KeepIter() {
						renderCardFrame(in, m, st, ci, g, dragEnabled, kinds, counts, total)
					}
				} else {
					renderCardFrame(in, m, st, ci, g, dragEnabled, nil, nil, 0)
				}
				// The controls are a footer row OUTSIDE the card Frame (a click-
				// sensed Frame wins the pointer over buttons drawn inside it). They
				// are gated behind showMoveButtons — off until they are styled;
				// drag-and-drop and Ctrl with an arrow key are the move
				// mechanisms meanwhile.
				if showMoveButtons && !in.ReadOnly {
					aCard, aKind := renderControls(ids, card, atFirst, atLast, g.density)
					if aKind != moveKindNone {
						actCard, act = aCard, aKind
					}
				}
				// Snapshot the whole card unit (frame + footer) for drag hit-testing,
				// the insertion line, and the ghost's grab offset + size.
				c.CaptureUiRect(st.cardSeq[ci])
			}
		}
		c.AddSpace(g.cardGap)
	}
	return
}

// renderCardFrame draws the card itself and reads its click and drag.
func renderCardFrame(in Input, m *Model, st *State, ci int, g geometry, dragEnabled bool, kinds []DotKind, counts []int, total int) {
	ids := in.Ids
	card := m.Cards[ci]
	frame := c.Frame(ids.PrepareStr("frame"))
	fid := frame.Id()
	resp := c.CurrentApplicationState.StateManager.GetResponseByIdRaw(fid)

	// Every card's selection looks the same: a stroke in the card's own
	// accent read as a state of the card.
	stroke, strokeW := styletokens.NeutralBorderFaint, styletokens.StrokeHair
	switch {
	case st.sel == card.ID || (st.drag != nil && st.drag.cardID == card.ID):
		stroke, strokeW = styletokens.AccentDefault, styletokens.StrokeStrong
	case resp.HasHovered():
		stroke = styletokens.NeutralBorderDefault
	}
	// The stroke is part of the frame's size, so the margin gives back what a
	// stronger one takes and a card keeps its size when it is selected.
	margin := styletokens.PaddingTight(g.density) + styletokens.StrokeStrong - strokeW
	frame = frame.
		Fill(color.Hex(styletokens.NeutralBgSurface.AsHex())).
		CornerRadius(styletokens.RoundingMd).
		Stroke(strokeW, color.Hex(stroke.AsHex())).
		InnerMargin(margin).
		SenseClick().
		HoverCursorPointer()
	if dragEnabled {
		frame = frame.SenseDrag()
	}
	for range frame.KeepIter() {
		for range c.Vertical().KeepIter() {
			bodyW := g.colW - 2*(margin+strokeW)
			c.UiSetMinWidth(bodyW)
			c.UiSetMaxWidth(bodyW)
			c.UiSetItemSpacing(g.cardGap, bodyGap)

			for range c.HorizontalTop().KeepIter() {
				switch {
				case card.ParentID != 0:
					for rt := range c.RichTextLabel(icons.PhArrowElbowDownRight) {
						rt.Weak()
					}
				case card.Accent.Kind() != color.ColorKindNone:
					for rt := range c.RichTextLabelColored(card.Accent, color.Transparent, swatchGlyph) {
						rt.Small()
					}
				}
				// Wrapped, not plain: an unwrapped label is sized by its
				// text, and a title longer than the lane pushes straight
				// through the UiSetMaxWidth pin above — widening the card,
				// the lane, and every lane after it. Wrapping keeps the
				// card at colW and lets it grow downwards instead.
				titleAtoms := c.Atoms()
				if card.Title == "" {
					titleAtoms = titleAtoms.BeginRichText("(no title)").Weak().Italics().End()
				} else {
					titleAtoms = titleAtoms.BeginRichText(card.Title).Strong().End()
				}
				c.LabelAtoms(titleAtoms.Keep()).Wrap().Send()
			}
			if card.Subtitle != "" {
				for rt := range c.RichTextLabel(card.Subtitle) {
					rt.Weak().Small()
				}
			}
			renderRelations(ids, m, card)
			renderDots(kinds, counts, total, g.density)
		}
	}
	if resp.HasPrimaryClicked() {
		st.sel = card.ID
		st.clicked = card.ID
	}
	if dragEnabled {
		if resp.HasDragStarted() {
			beginDrag(st, m, card, ci)
		}
		if st.drag != nil && st.drag.cardID == card.ID && resp.HasDragStopped() {
			st.dragStop = true
		}
	}
}

// renderDots paints a card's tally along its bottom edge, in one label so the
// runs sit side by side: a dot per counted thing while there are few enough to
// count, else one dot and the number per kind. The kinds and their colours are
// explained board-wide by [RenderLegend] and in words on the card's hover.
func renderDots(kinds []DotKind, counts []int, total int, density styletokens.DensityE) {
	if total == 0 {
		return
	}
	pt := styletokens.ScaledPt(styletokens.CaptionPt, density)
	a := c.Atoms()
	for i, dk := range kinds {
		n := counts[i]
		if total > maxTallyDots {
			a = a.BeginRichTextColored(dk.Color, color.Transparent, swatchGlyph).Size(pt).End().
				BeginRichText(" " + humanize.Comma(int64(n)) + "   ").Size(pt).End()
			continue
		}
		a = a.BeginRichTextColored(dk.Color, color.Transparent, strings.Repeat(swatchGlyph, n)).Size(pt).End()
	}
	c.LabelAtoms(a.Keep()).Truncate().Send()
}

// renderRelations surfaces the one-level parent link: a "sub-item of …" trailer
// on a child, a "◱ N sub" chip on a parent. Deliberately minimal — see the
// deferred sub-item presentation note in the package doc.
func renderRelations(ids *c.WidgetIdStack, m *Model, card Card) {
	if card.ParentID != 0 {
		if p := m.cardByID(card.ParentID); p != nil {
			for rt := range c.RichTextLabel("sub-item of " + p.Title) {
				rt.Weak().Small().Italics()
			}
		}
		return
	}
	if done, total := m.rollup(card.ID); total > 0 {
		badge.New(ids.PrepareStr("kids"), icons.PhSquareHalfBottom+" "+strconv.Itoa(done)+"/"+strconv.Itoa(total)).
			Tooltip(rollupText(done, total, "sub-items")).
			Tone(rollupTone(done, total)).
			Variant(badge.VariantSoft).
			Size(badge.SizeSm).
			Send()
	}
}

// rollupText is the rollup pill's tooltip.
func rollupText(done, total int, of string) string {
	return strconv.Itoa(done) + " of " + strconv.Itoa(total) + " " + of + " done"
}

// swatchGlyph stands for a colour: a legend entry, a card's accent, a dot of
// its tally. The icon font's own dot is a point a pixel or two wide at these
// sizes.
const swatchGlyph = "●"

// rollupTone greens the pill once every child is done, else stays neutral.
func rollupTone(done, total int) badge.ToneE {
	if total > 0 && done == total {
		return badge.ToneSuccess
	}
	return badge.ToneNeutral
}

// renderControls draws the compact move row. Edge buttons are omitted (no left
// control in the first column, no right control in the last) rather than shown
// disabled.
//
// The glyphs come from the bundled Phosphor font rather than the geometric
// triangles they replaced (◀▶▲▼, U+25C0/25B6/25B2/25BC). None of those four is
// in Noto Sans, so each resolved through the fallback chain to the CJK face,
// which draws them at ideographic full-em and centres them on the ideographic
// box — visibly oversized and off the line the button sits on, and only on
// hosts that load a CJK fallback. See the imzero2 skill, §12 "Oversized,
// Off-Centre Glyph".
func renderControls(ids *c.WidgetIdStack, card Card, atFirst, atLast bool, density styletokens.DensityE) (actCard uint64, act moveKindE) {
	c.AddSpace(styletokens.PaddingHair(density))
	for range c.Horizontal().KeepIter() {
		if !atFirst {
			if c.Button(ids.PrepareStr("mL"), c.Atoms().Text(icons.PhCaretLeft).Keep()).AccessibleName("Move left").HoverText("Move left").Small().SendResp().HasPrimaryClicked() {
				actCard, act = card.ID, moveKindLeft
			}
		}
		if !atLast {
			if c.Button(ids.PrepareStr("mR"), c.Atoms().Text(icons.PhCaretRight).Keep()).AccessibleName("Move right").HoverText("Move right").Small().SendResp().HasPrimaryClicked() {
				actCard, act = card.ID, moveKindRight
			}
		}
		c.AddSpace(styletokens.GapInline(density))
		if c.Button(ids.PrepareStr("mU"), c.Atoms().Text(icons.PhCaretUp).Keep()).AccessibleName("Move up").HoverText("Move up").Small().SendResp().HasPrimaryClicked() {
			actCard, act = card.ID, moveKindUp
		}
		if c.Button(ids.PrepareStr("mD"), c.Atoms().Text(icons.PhCaretDown).Keep()).AccessibleName("Move down").HoverText("Move down").Small().SendResp().HasPrimaryClicked() {
			actCard, act = card.ID, moveKindDown
		}
	}
	return
}

// beginDrag starts a drag for the card at slice index ci, seeding the ghost's
// grab offset and size from the previous frame's captured rect so it tracks the
// pointer without jumping to a corner.
func beginDrag(st *State, m *Model, card Card, ci int) {
	sm := c.CurrentApplicationState.StateManager
	d := &dragState{cardID: card.ID, title: card.Title, accent: card.Accent}
	p := sm.GetPointer()
	if r, ok := sm.GetUiRect(st.cardSeq[ci]); ok && p.Valid {
		d.grabDX = p.X - r.MinX
		d.grabDY = p.Y - r.MinY
		d.w = r.MaxX - r.MinX
		d.h = r.MaxY - r.MinY
	}
	st.drag = d
}

// updateAndPaintDrag recomputes the drop target for the held card and paints the
// insertion line + floating ghost into the foreground overlay. Called once per
// frame while a drag is active, after the board rendered (so it reads the rects
// captured for the previous frame). The drop column is the lane whose x-range
// contains the pointer; the drop index counts that column's other cards whose
// vertical midpoint sits above the pointer.
func updateAndPaintDrag(st *State, m *Model, density styletokens.DensityE) {
	sm := c.CurrentApplicationState.StateManager
	d := st.drag
	p := sm.GetPointer()
	d.dropOK = false

	accent := d.accent
	if accent.Kind() == color.ColorKindNone {
		accent = color.Hex(styletokens.AccentDefault.AsHex())
	}

	if p.Valid {
		for i := range m.Columns {
			lr, ok := sm.GetUiRect(st.laneSeq[i])
			if !ok || p.X < lr.MinX || p.X > lr.MaxX {
				continue
			}
			col := m.Columns[i].ID
			// The target column's other cards' unit rects, in render order.
			var rects []c.UiRectValue
			for _, ci := range m.cardIndicesIn(col) {
				if m.Cards[ci].ID == d.cardID {
					continue // a card never counts toward its own drop
				}
				if cr, ok := sm.GetUiRect(st.cardSeq[ci]); ok {
					rects = append(rects, cr)
				}
			}
			// Drop index = cards whose vertical midpoint sits above the pointer.
			idx := 0
			for _, cr := range rects {
				if p.Y > (cr.MinY+cr.MaxY)*0.5 {
					idx++
				}
			}
			// Place the insertion line in the gap for that index: above the
			// first card, below the last, or midway between the two it splits.
			var lineY float32
			switch {
			case len(rects) == 0:
				lineY = lr.MinY + emptyColumnHeaderClear
			case idx == 0:
				lineY = rects[0].MinY - 3
			case idx >= len(rects):
				lineY = rects[len(rects)-1].MaxY + 3
			default:
				lineY = (rects[idx-1].MaxY + rects[idx].MinY) * 0.5
			}
			d.dropColumn, d.dropIndex, d.dropOK = col, idx, true
			c.PaintLine(lr.MinX, lineY, lr.MaxX, lineY, color.Hex(styletokens.AccentStrong.AsHex()), styletokens.StrokeStrong).Send()
			break
		}
	}

	if p.Valid {
		w, h := d.w, d.h
		if w < 60 {
			w = 180
		}
		if h < 24 {
			h = 44
		}
		gx, gy := p.X-d.grabDX, p.Y-d.grabDY
		pad := styletokens.PaddingTight(density)
		c.PaintRectFilled(gx, gy, gx+w, gy+h, styletokens.RoundingMd, color.Hex(styletokens.NeutralBgSurface.AsHex())).Send()
		c.PaintRectStroke(gx, gy, gx+w, gy+h, styletokens.RoundingMd, accent, styletokens.StrokeStrong).Send()
		paintGhostTitle(d.title, gx+pad, gy+pad, w-2*pad, h-2*pad, styletokens.ScaledPt(styletokens.BodyPt, density))
	}
	c.PaintAbsoluteOverlay()
}

// paintGhostTitle draws the drag ghost's title into the box (x, y, availW,
// availH), broken the way the card it stands for is broken.
//
// paintText lays one unwrapped line, so the title used to run straight out
// through the ghost's right edge: the card underneath wraps at the lane width
// via LabelAtoms(...).Wrap(), and for as long as the drag lasted the two
// disagreed. The opcode carries no wrap width to hand the host instead, so the
// break is decided here, with the painter lane's shared width estimate
// ([implot.Wrap]).
//
// That estimate errs the safe way on the text a card carries: against Noto
// Sans at 13 px its 0.62 em per rune over-charges a mixed-case title by around
// a fifth (real advances measure 0.48-0.56 em per rune), so a line breaks a
// word or so early rather than overflowing. What it under-charges is a run of
// the widest capitals — W and M measure about 0.93 em — which is why the clip
// below is not redundant: it, and not the estimate, is what holds the boundary.
// Clipped, an under-wrapped line loses a few pixels of its last glyph;
// unclipped it would put the overflow this function exists to stop back on the
// screen.
//
// Lines past what availH holds are dropped and the last one kept carries the
// rest of the title as an ellipsis, so a long title cannot run out of the
// bottom edge either.
func paintGhostTitle(title string, x, y, availW, availH, pt float32) {
	lines := ghostTitleLines(title, availW, availH, pt)
	if len(lines) == 0 {
		return
	}
	lineH := pt * ghostLineHeightRatio
	col := color.Hex(styletokens.NeutralTextPrimary.AsHex())
	c.PaintClipPush(x, y, x+availW, y+availH).Send()
	for i, line := range lines {
		c.PaintText(x, y+float32(i)*lineH, 0 /*left*/, 0 /*top*/, line, pt, col).Send()
	}
	c.PaintClipPop().Send()
}

// ghostTitleLines is paintGhostTitle's decision without its opcodes: the title
// wrapped to availW, cut to the lines availH has room for, with the rest of the
// title elided onto the last one.
func ghostTitleLines(title string, availW, availH, pt float32) (lines []string) {
	lines = implot.Wrap(title, availW, pt)
	if len(lines) == 0 {
		return
	}
	n := int(availH / (pt * ghostLineHeightRatio))
	if n >= len(lines) {
		return
	}
	if n < 1 {
		n = 1 // one line always draws — a titleless ghost reads as empty
	}
	lines[n-1] = implot.Elide(strings.Join(lines[n-1:], " "), availW, pt)
	lines = lines[:n]
	return
}

// --- GroupByParent (swimlanes) ---

// swimlaneSpec describes one swimlane. parent is set for a GroupByParent lane
// (the lane represents that card, drives the status chip); label is the header
// text for a non-parent lane (a field value, or "Standalone"). cardIdxs are the
// slice indices of the cards that fill the lane's columns.
type swimlaneSpec struct {
	key      string
	label    string
	parent   *Card
	cardIdxs []int
}

// groupedSwimlanes builds the ordered swimlane list for the active grouped mode:
// one lane per field value (GroupByField), or one lane per parent plus a
// Standalone lane (GroupByParent).
func groupedSwimlanes(in Input, m *Model) (lanes []swimlaneSpec) {
	if in.Group == GroupByField {
		for _, fl := range m.fieldLanes(in.GroupField) {
			label := fl.label
			if label == "" {
				label = "Unassigned"
			}
			lanes = append(lanes, swimlaneSpec{key: "f:" + fl.key, label: label, cardIdxs: fl.idxs})
		}
		return
	}
	for _, pi := range m.topLevelParentIndices() {
		parent := m.Cards[pi]
		lanes = append(lanes, swimlaneSpec{
			key:      "p" + strconv.FormatUint(parent.ID, 10),
			parent:   &parent,
			cardIdxs: m.childIndicesOf(parent.ID),
		})
	}
	if sa := m.standaloneIndices(); len(sa) > 0 {
		lanes = append(lanes, swimlaneSpec{key: "standalone", label: "Standalone", cardIdxs: sa})
	}
	return
}

// renderGrouped lays the board out as a vertical stack of swimlanes: the shared
// column titles on top, which stay while the swimlanes scroll under them, then
// one band per lane. Grouped modes are a read/select view — pointer-drag is
// disabled (flat mode owns moves), so any in-flight drag is cancelled here.
func renderGrouped(in Input, m *Model, st *State, g geometry) {
	st.drag = nil
	st.dragStop = false
	ids := in.Ids
	lanes := groupedSwimlanes(in, m)
	body := func() {
		for i := range lanes {
			renderSwimlane(in, m, st, g, lanes[i])
		}
	}
	if in.Whole {
		for range c.Vertical().KeepIter() {
			c.UiSetItemSpacing(0, 0)
			renderColumnTitleRow(ids, m, lanes, g)
			body()
		}
		return
	}
	for range c.ScrollArea().Hscroll(true).Vscroll(false).AutoShrink(false, false).KeepIter() {
		st.probeBoard(ids)
		c.UiSetMinWidth(g.boardW())
		c.UiSetMinHeight(g.laneH())
		for range c.AllocateUiAtRect(0, 0, g.boardW(), g.laneH()).KeepIter() {
			c.UiClipToMaxRect()
			c.UiSetItemSpacing(0, 0)
			renderColumnTitleRow(ids, m, lanes, g)
			sm := c.CurrentApplicationState.StateManager
			viewSeq, contentSeq := ids.ProbeSeq("view"), ids.ProbeSeq("content")
			c.CaptureUiAvailableRect(viewSeq)
			for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).MinScrolledHeight(0).KeepIter() {
				c.CaptureUiAvailableRect(contentSeq)
				body()
				if ci := m.cardIndex(st.reveal); st.reveal != 0 && ci >= 0 {
					view, ok := sm.GetUiRect(viewSeq)
					content, ok2 := sm.GetUiRect(contentSeq)
					card, ok3 := sm.GetUiRect(st.cardSeq[ci])
					if ok && ok2 && ok3 {
						if at, need := scrollPoint(view.MinY-content.MinY, view.MaxY-view.MinY, card.MinY-content.MinY, card.MaxY-content.MinY); need {
							scrollTo(0, at)
						}
					}
				}
			}
		}
		st.revealSideways(m, g)
	}
}

// renderColumnTitleRow draws the shared column headers above the swimlanes — one
// lane-wide cell per column so they line up with every lane's columns below,
// each with the number of cards the swimlanes show in it.
func renderColumnTitleRow(ids *c.WidgetIdStack, m *Model, lanes []swimlaneSpec, g geometry) {
	total := 0
	counts := make([]int, len(m.Columns))
	for li := range lanes {
		total += len(lanes[li].cardIdxs)
		for _, ci := range lanes[li].cardIdxs {
			if col := m.columnIndex(m.Cards[ci].ColumnID); col >= 0 {
				counts[col]++
			}
		}
	}
	for range c.HorizontalTop().KeepIter() {
		c.UiSetItemSpacing(0, 0)
		for i := range m.Columns {
			c.AddSpace(g.pad)
			for range c.IdScope(ids.PrepareSeq(m.Columns[i].ID)) {
				for range c.Vertical().KeepIter() {
					c.UiSetMinWidth(g.colW)
					c.UiSetMaxWidth(g.colW)
					renderColumnHeader(ids, m.Columns[i], counts[i], total, g)
				}
			}
			c.AddSpace(g.pad + g.gap)
		}
	}
	c.AddSpace(g.cardGap)
}

// renderSwimlane draws one lane: a faint full-width band with a header row
// (parent + rollup + own-status chip, or a "Standalone" label) over a row of the
// same columns, each showing this lane's cards.
func renderSwimlane(in Input, m *Model, st *State, g geometry, s swimlaneSpec) {
	ids := in.Ids
	for range c.IdScope(ids.PrepareStr(s.key)) {
		for range c.Frame(ids.PrepareStr("band")).
			Fill(color.Hex(styletokens.NeutralBgFaint.AsHex())).
			CornerRadius(styletokens.RoundingMd).
			InnerMarginSides(0, 0, g.pad, g.pad-g.cardGap/2).
			KeepIter() {
			for range c.Vertical().KeepIter() {
				c.UiSetItemSpacing(0, 0)
				renderSwimlaneHeader(ids, m, g, s)
				c.AddSpace(g.cardGap)
				for range c.HorizontalTop().KeepIter() {
					c.UiSetItemSpacing(0, 0)
					for i := range m.Columns {
						col := m.Columns[i]
						c.AddSpace(g.pad)
						for range c.IdScope(ids.PrepareSeq(col.ID)) {
							for range c.Vertical().KeepIter() {
								c.UiSetMinWidth(g.colW) // an empty cell keeps its width
								c.UiSetMaxWidth(g.colW)
								for _, ci := range s.cardIdxs {
									if m.Cards[ci].ColumnID == col.ID {
										renderCard(in, m, st, ci, g, false, false, false)
									}
								}
							}
						}
						c.AddSpace(g.pad)
						if i < len(m.Columns)-1 {
							c.AddSpace(g.gap)
						}
					}
				}
			}
		}
		c.AddSpace(g.cardGap)
	}
}

// renderSwimlaneHeader draws the lane label: for a parent lane, its accent +
// title + rollup pill + its own column chip; for the Standalone lane, a plain
// label.
func renderSwimlaneHeader(ids *c.WidgetIdStack, m *Model, g geometry, s swimlaneSpec) {
	for range c.HorizontalTop().KeepIter() {
		c.UiSetItemSpacing(g.cardGap, 0)
		c.AddSpace(g.pad)
		// Title: a parent lane shows the parent's accent bullet + title; a field
		// or Standalone lane shows its label.
		title := s.label
		if s.parent != nil {
			if s.parent.Accent.Kind() != color.ColorKindNone {
				for rt := range c.RichTextLabelColored(s.parent.Accent, color.Transparent, swatchGlyph) {
					rt.Small()
				}
			}
			title = s.parent.Title
		}
		for rt := range c.RichTextLabel(title) {
			rt.Strong()
		}
		// Rollup over the lane's cards (children for a parent lane, the lane's
		// own cards for a field/Standalone lane).
		done, total := m.rollupOfIdxs(s.cardIdxs)
		badge.New(ids.PrepareStr("roll"), icons.PhSquareHalfBottom+" "+strconv.Itoa(done)+"/"+strconv.Itoa(total)).
			Tooltip(rollupText(done, total, "cards")).
			Tone(rollupTone(done, total)).
			Variant(badge.VariantSoft).
			Size(badge.SizeSm).
			Send()
		// A parent lane also shows the parent's own column, since here it is a
		// lane header rather than a card in a column.
		if s.parent != nil {
			badge.New(ids.PrepareStr("st"), "in "+m.columnTitle(s.parent.ColumnID)).
				Tone(badge.ToneNeutral).
				Variant(badge.VariantSoft).
				Size(badge.SizeSm).
				Send()
		}
	}
}
