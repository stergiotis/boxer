package cardgrid

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

const (
	// minHeight floors the grid in an unbounded scroll host so its
	// ScrollArea has a bounded rect to scroll (the kanban board's idiom). A
	// bounded host (FillHost) lets it fill its rect instead.
	minHeight float32 = 420
	// fallbackPaneW stands in for the pane probe on the frame before it
	// answers.
	fallbackPaneW float32 = 880
	// scrollbarW is kept clear of the last column so the grid does not
	// reflow when the page grows a scrollbar.
	scrollbarW float32 = 14
	// toolbarGap separates the toolbar's two groups.
	toolbarGap float32 = 10
	// toolbarH is the row's height: a segmented bar with its outline in the
	// theme with the tallest buttons. Known from the start, it has the
	// captions centred on the bars rather than on the row before them.
	toolbarH float32 = 36
	// toneW is the accent edge's width.
	toneW float32 = 3
	// glyphPx is the hero placeholder glyph's size.
	glyphPx float32 = 28
	// scrollAlignCenter is ScrollToCursor's alignment code (0 top, 1 centre,
	// 2 bottom).
	scrollAlignCenter uint8 = 1
)

// cullSlackRows is how many rows past the viewport are still drawn on each
// side: the viewport is last frame's, so a scroll this frame shows a row
// that is already there rather than a gap.
const cullSlackRows = 1

// gridKeyMask is what the grid eats while focused — only keys it acts on.
// Escape and Tab are absent for the tree's reasons (ADR-0177 §SD9): a
// container is one focus stop, not a trap.
var gridKeyMask = keycodes.MaskOf(
	keycodes.ArrowUp, keycodes.ArrowDown,
	keycodes.ArrowLeft, keycodes.ArrowRight,
	keycodes.Home, keycodes.End,
	keycodes.PageUp, keycodes.PageDown,
	keycodes.Space,
)

// Render draws the page where it is called and reports the frame's click and
// keys. See the package doc for the layout.
func Render(in Input) (res Result) {
	res = Result{Clicked: -1, Moved: -1, Toggled: -1}
	m, st, ids := in.Model, in.State, in.Ids
	if m == nil || st == nil || ids == nil {
		return
	}
	if m.Count == 0 {
		for rt := range c.RichTextLabel("No cards.") {
			rt.Small().Weak()
		}
		return
	}
	if err := m.Validate(); err != nil {
		for rt := range c.RichTextLabel(err.Error()) {
			rt.Small().Weak()
		}
		return
	}

	for range c.IdScope(ids.PrepareStr(in.ScopeKey)) {
		// The pane probe goes first: the rect is the room left for the next
		// widget, and it answers one frame late — hold the last good width
		// so the grid does not reflow to the fallback on a hidden→shown edge.
		paneSeq := ids.ProbeSeq("pane")
		if w, _, ok := c.CapturePaneSize(paneSeq); ok {
			st.paneW = w
		}
		// The same probe's top and height are the scroll viewport's.
		view, viewOK := c.CurrentApplicationState.StateManager.GetUiRect(paneSeq)
		if viewOK {
			st.viewTop, st.viewH = view.MinY, view.MaxY-view.MinY
		}
		paneW := st.paneW
		if paneW <= 0 {
			paneW = fallbackPaneW
		}
		lay := Plan(paneW-scrollbarW, st.density, st.aspect, m.Slots)
		applyKeys(st, lay, m.Count, &res)
		st.focused = st.keyFrameID != 0 &&
			c.CurrentApplicationState.StateManager.GetResponseByIdRaw(st.keyFrameID).HasFocus()

		// The capture Frame. CaptureKeys and NOT Focusable: a focusable rect
		// senses clicks and, registered after the body, would sit above every
		// card and eat the clicks selection is made of (the tree's finding).
		kf := c.Frame(ids.PrepareStr("keys")).CaptureKeys(uint64(gridKeyMask))
		st.keyFrameID = kf.Id()
		for range kf.KeepIter() {
			if !in.FillHost {
				c.UiSetMinHeight(minHeight)
			}
			// Under an id of its own: a scroll area keeps its offset by the id
			// of the ui it is in, which two grids in one ui would share.
			for range c.PushId(ids.PrepareStr("scroll")).KeepIter() {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					// The content's top, before anything moves the cursor: with
					// the viewport's, it gives the scroll offset.
					contentSeq := ids.ProbeSeq("content")
					c.CaptureUiAvailableRect(contentSeq)
					content, contentOK := c.CurrentApplicationState.StateManager.GetUiRect(contentSeq)
					if contentOK {
						st.contentTop = content.MinY
					}
					st.haveView = viewOK && contentOK
					// Pin the content to the grid's size: the cards are placed
					// at computed rects, and an unpinned parent would size to
					// whichever of them was laid out last — and the cards the
					// cull skips would otherwise take their room with them.
					c.UiSetMinWidth(lay.GridWidth())
					c.UiSetMinHeight(lay.GridHeight(m.Count))
					reveal := st.reveal
					st.reveal = 0
					lo, hi := 0, m.Count
					if st.haveView {
						lo, hi = lay.VisibleRange(m.Count, st.viewTop-st.contentTop, st.viewH, cullSlackRows)
					}
					if reveal > 0 && st.haveView {
						// Only as far as it takes: an arrow key within the cards
						// on screen moves the selection and not the page.
						_, y := lay.CardOrigin(int(reveal) - 1)
						if at, need := scrollPoint(st.viewTop-st.contentTop, st.viewH, y, y+lay.CardH); need && int(reveal) <= m.Count {
							for range c.AllocateUiAtRect(0, at, 0, at).KeepIter() {
								c.ScrollToCursor(scrollAlignCenter)
							}
						}
						reveal = 0
					}
					for i := range m.Count {
						// Off-screen cards are not emitted: a page of 96 costs
						// what the viewport shows. A card to reveal before the
						// viewport is known is drawn wherever it is, since the
						// scroll is then asked from inside it.
						if (i < lo || i >= hi) && reveal != int32(i)+1 {
							continue
						}
						for range c.IdScope(ids.PrepareSeq(uint64(i))) {
							renderCard(in, lay, i, reveal == int32(i)+1, &res)
						}
					}
				}
			}
		}
		if res.Clicked >= 0 && st.keyFrameID != 0 {
			// Clicking a card focuses the grid, so the arrow keys work
			// straight after. The capture Frame does not sense clicks, so
			// focus is asked for here rather than arriving on its own.
			c.RequestFocus(st.keyFrameID)
		}
	}
	return
}

// applyKeys turns last frame's captured keys into selection moves. Key
// repeat delivers several per frame; each starts where the last one landed,
// and a key the page cannot hold ends the frame's keys (Result.Past).
func applyKeys(st *State, lay Layout, n int, res *Result) {
	if st.keyFrameID == 0 || n == 0 {
		return
	}
	for _, k := range c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(st.keyFrameID)) {
		cur := int(st.Selected())
		if k.Code == keycodes.Space {
			if cur >= 0 {
				res.Toggled = int32(cur)
			}
			continue
		}
		next, past := lay.step(cur, n, k.Code)
		if past != 0 {
			res.Past = int32(past)
			return
		}
		if next >= 0 && next != cur {
			st.SetSelected(int32(next))
			st.Reveal(int32(next))
			res.Moved = int32(next)
		}
	}
}

// step is where a navigation key takes the selection from ordinal i among n
// cards: next, or — for a move past the page's edge — the ordinal delta the
// host pages by (Result.Past), next staying i. ← and → walk the reading
// order, ↑ and ↓ the rows, Home and End the page; PageUp and PageDown are
// always a page away. With nothing selected any key selects the first card.
func (inst Layout) step(i, n int, key keycodes.Code) (next int, past int) {
	if n <= 0 || inst.Cols <= 0 {
		return -1, 0
	}
	if i < 0 {
		return 0, 0
	}
	switch key {
	case keycodes.ArrowRight:
		if i == n-1 {
			return i, 1
		}
		return inst.Neighbour(i, n, 1, 0), 0
	case keycodes.ArrowLeft:
		if i == 0 {
			return i, -1
		}
		return inst.Neighbour(i, n, -1, 0), 0
	case keycodes.ArrowDown:
		if i/inst.Cols == inst.Rows(n)-1 {
			return i, inst.Cols
		}
		return inst.Neighbour(i, n, 0, 1), 0
	case keycodes.ArrowUp:
		if i < inst.Cols {
			return i, -inst.Cols
		}
		return inst.Neighbour(i, n, 0, -1), 0
	case keycodes.PageDown:
		return i, n
	case keycodes.PageUp:
		return i, -n
	case keycodes.Home:
		return 0, 0
	case keycodes.End:
		return n - 1, 0
	}
	return i, 0
}

// renderCard draws card i at its computed rect: the click-sensing surface
// first, then the slots over it (see the package doc for why that order).
func renderCard(in Input, lay Layout, i int, reveal bool, res *Result) {
	m, st, ids := in.Model, in.State, in.Ids
	x, y := lay.CardOrigin(i)
	const strokeW = styletokens.StrokeHair
	var flags c.ResponseFlagsE
	for range c.AllocateUiAtRect(x, y, x+lay.CardW, y+lay.CardH).KeepIter() {
		c.UiClipToMaxRect()
		if reveal {
			c.ScrollToCursor(scrollAlignCenter)
		}
		frame := c.Frame(ids.PrepareStr("card"))
		flags = c.CurrentApplicationState.StateManager.GetResponseByIdRaw(frame.Id())
		stroke := styletokens.NeutralBorderFaint
		if flags.HasContainsPointer() {
			// Over the card or anything on it, a hero that senses the
			// pointer itself included.
			stroke = styletokens.NeutralBorderDefault
		}
		for range frame.
			Fill(tok(styletokens.NeutralBgSurface)).
			CornerRadius(styletokens.RoundingLg).
			Stroke(strokeW, tok(stroke)).
			InnerMargin(0).
			SenseClick().
			HoverCursorPointer().
			KeepIter() {
			// The stroke is part of the frame's size; the content makes up
			// the rest of the rect.
			c.UiSetMinWidth(lay.CardW - 2*strokeW)
			c.UiSetMinHeight(lay.CardH - 2*strokeW)
		}
	}
	if flags.HasPrimaryClicked() {
		st.SetSelected(int32(i))
		res.Clicked = int32(i)
	}

	if lay.Hero.H > 0 {
		renderHero(in, lay, i, x, y, res)
	}
	if m.Tone != nil && m.Tone[i].Kind() != color.ColorKindNone {
		// Inside the stroke, so the selection outline stays whole; below the
		// hero, whose bottom edge is square.
		toneEdge(ids.PrepareStr("tone"), x+strokeW, y+max(lay.Hero.H, strokeW), x+lay.CardW-strokeW, y+lay.CardH-strokeW,
			lay.Hero.H == 0, m.Tone[i], styletokens.RoundingLg-strokeW)
	}

	tx0, tx1 := x+cardPad, x+lay.CardW-cardPad
	if s := lay.Head; s.H > 0 {
		renderHead(m, st, lay, i, tx0, y+s.Y, tx1, y+s.Y+s.H)
	}
	if s := lay.Body; s.H > 0 {
		renderBody(in, lay, i, tx0, y+s.Y, tx1, y+s.Y+s.H, res)
	}
	if s := lay.Facts; s.H > 0 {
		renderFacts(in, lay, i, tx0, y+s.Y, tx1)
	}
	if s := lay.Tags; s.H > 0 {
		renderTags(in, i, tx0, y+s.Y, tx1, y+s.Y+s.H)
	}
	if s := lay.Footer; s.H > 0 && m.Footer[i] != "" {
		text, cut := st.fitLines(m.Footer[i], lay.textW(), smallFont(), 1)
		for range slot(tx0, y+s.Y, tx1, y+s.Y+s.H) {
			hover(cut, m.Footer[i], func() {
				c.LabelAtoms(c.Atoms().BeginRichText(text).Small().Weak().End().Keep()).
					Truncate().Selectable(false).Send()
			})
		}
	}
	if st.Selected() == int32(i) {
		// Last, over the hero and the accent edge: drawn as the card's own
		// stroke it was cut wherever the hero met the border.
		for range c.AllocateUiAtRect(x, y, x+lay.CardW, y+lay.CardH).KeepIter() {
			const w = styletokens.StrokeStrong
			for range c.Frame(ids.PrepareStr("ring")).
				CornerRadius(styletokens.RoundingLg).
				Stroke(w, tok(styletokens.AccentDefault)).
				InnerMargin(0).
				KeepIter() {
				c.UiSetMinWidth(lay.CardW - 2*w)
				c.UiSetMinHeight(lay.CardH - 2*w)
			}
		}
	}
}

// renderHead draws the overline, title and subtitle as one flowing block. A
// slot the page declares and this card leaves empty takes no room in it, so
// what the card does carry stays together at the top.
func renderHead(m *Model, st *State, lay Layout, i int, x0, y0, x1, y1 float32) {
	for range slot(x0, y0, x1, y1) {
		c.UiSetItemSpacing(0, headGap)
		if m.Slots.Has(SlotsOverline) && m.Overline[i] != "" {
			text, cut := st.fitLines(m.Overline[i], lay.textW(), smallFont(), 1)
			hover(cut, m.Overline[i], func() {
				c.LabelAtoms(c.Atoms().BeginRichText(text).Small().Weak().End().Keep()).
					Truncate().Selectable(false).Send()
			})
		}
		if m.Slots.Has(SlotsTitle) && m.Title[i] != "" {
			text, cut := st.fitLines(m.Title[i], lay.textW(), bodyFont(), titleLines)
			hover(cut, m.Title[i], func() {
				c.LabelAtoms(c.Atoms().BeginRichText(text).Strong().End().Keep()).
					Wrap().Selectable(false).Send()
			})
		}
		if m.Slots.Has(SlotsSubtitle) && m.Subtitle[i] != "" {
			text, cut := st.fitLines(m.Subtitle[i], lay.textW(), bodyFont(), 1)
			hover(cut, m.Subtitle[i], func() {
				c.LabelAtoms(c.Atoms().BeginRichTextColored(tok(styletokens.NeutralTextSecondary), color.Transparent, text).
					End().Keep()).Truncate().Selectable(false).Send()
			})
		}
	}
}

// renderHero fills the hero box and draws the host's block centred in it,
// or what stands in for one: a skeleton while the host builds it, the
// reason when it cannot be shown, a muted glyph when the card has none —
// the box stays either way, so the row keeps its line.
func renderHero(in Input, lay Layout, i int, x, y float32, res *Result) {
	ids := in.Ids
	w, h := lay.CardW-2, lay.Hero.H-1
	x0, y0 := x+1, y+1
	for range c.AllocateUiAtRect(x0, y0, x0+w, y0+h).KeepIter() {
		c.UiClipToMaxRect()
		r := uint8(styletokens.RoundingLg)
		sw, se := r, r
		if lay.CardH > lay.Hero.H {
			sw, se = 0, 0 // a text column follows: only the top is rounded
		}
		for range c.Frame(ids.PrepareStr("hero-bg")).
			Fill(tok(styletokens.NeutralBgFaint)).
			CornerRadiusSides(r, r, sw, se).
			InnerMargin(0).
			KeepIter() {
			c.UiSetMinWidth(w)
			c.UiSetMinHeight(h)
		}
	}
	var b Block
	ok := false
	if in.Hero != nil {
		b, ok = in.Hero(i, Box{W: w, H: h})
	}
	switch {
	case !ok:
		centred(x0, y0, w, h, glyphPx, glyphPx, func() {
			c.LabelAtoms(c.Atoms().BeginRichTextColored(tok(styletokens.NeutralTextDisabled), color.Transparent, icons.PhImage).
				Size(glyphPx).End().Keep()).Selectable(false).Send()
		})
	case b.Pending:
		centred(x0, y0, w, h, glyphPx, glyphPx, func() { c.Spinner().Size(glyphPx).Send() })
	case b.Reason != "" || b.Render == nil:
		renderReason(b.Reason, x0+cardPad, y0+cardPad, x0+w-cardPad, y0+h-cardPad)
	default:
		bw, bh := b.W, b.H
		if bw <= 0 || bw > w {
			bw = w
		}
		if bh <= 0 || bh > h {
			bh = h
		}
		centred(x0, y0, w, h, bw, bh, func() {
			for range c.PushId(ids.PrepareStr("hero")).KeepIter() {
				if b.Render() {
					in.State.SetSelected(int32(i))
					res.Clicked = int32(i)
				}
			}
		})
	}
}

// renderBody draws the host's body block, or Model.Body wrapped and clipped
// at the slot's line budget.
func renderBody(in Input, lay Layout, i int, x0, y0, x1, y1 float32, res *Result) {
	m, ids := in.Model, in.Ids
	if in.Body != nil {
		if b, ok := in.Body(i, Box{W: x1 - x0, H: y1 - y0}); ok {
			switch {
			case b.Pending:
				centred(x0, y0, x1-x0, y1-y0, lineBody, lineBody, func() { c.Spinner().Size(lineBody).Send() })
			case b.Reason != "" || b.Render == nil:
				renderReason(b.Reason, x0, y0, x1, y1)
			default:
				for range slot(x0, y0, x1, y1) {
					for range c.PushId(ids.PrepareStr("body")).KeepIter() {
						if b.Render() {
							in.State.SetSelected(int32(i))
							res.Clicked = int32(i)
						}
					}
				}
			}
			return
		}
	}
	if m.Body[i] == "" {
		return
	}
	text, cut := in.State.fitLines(m.Body[i], x1-x0, bodyFont(), max(1, int((y1-y0)/lineBody)))
	for range slot(x0, y0, x1, y1) {
		hover(cut, m.Body[i], func() {
			c.LabelAtoms(c.Atoms().BeginRichTextColored(tok(styletokens.NeutralTextSecondary), color.Transparent, text).
				End().Keep()).Wrap().Selectable(false).Send()
		})
	}
}

// renderFacts draws card i's facts, one row each, label left and value
// right, and spends the last row on "+k more" when they do not all fit; its
// hover lists them.
func renderFacts(in Input, lay Layout, i int, x0, y0, x1 float32) {
	m, st := in.Model, in.State
	lo, hi, more := m.facts(i)
	n := int(hi - lo)
	rows := lay.FactRows
	shown := n
	if n > rows || (more > 0 && n == rows) {
		shown = rows - 1
	}
	hidden := more
	more += int32(n - shown)
	split := x0 + (x1-x0)*factLabelShare
	font := smallFont()
	for j := range shown {
		k := int(lo) + j
		ry := y0 + float32(j)*lineFact
		label, labelCut := st.fitLines(m.FactLabel[k], split-slotGap-x0, font, 1)
		value, cut := st.fitLines(m.FactValue[k], x1-split, font, 1)
		whole := m.FactLabel[k] + ": " + m.FactValue[k]
		for range slot(x0, ry, split-slotGap, ry+lineFact) {
			hover(labelCut, whole, func() {
				c.LabelAtoms(c.Atoms().BeginRichText(label).Small().Weak().End().Keep()).
					Truncate().Selectable(false).Send()
			})
		}
		for range slot(split, ry, x1, ry+lineFact) {
			hover(cut, whole, func() {
				if m.FactColor != nil && m.FactColor[k].Kind() != color.ColorKindNone {
					c.LabelAtoms(c.Atoms().BeginRichTextColored(m.FactColor[k], color.Transparent, value).
						Small().End().Keep()).Truncate().Selectable(false).Send()
					return
				}
				c.LabelAtoms(c.Atoms().BeginRichText(value).Small().End().Keep()).
					Truncate().Selectable(false).Send()
			})
		}
	}
	if more > 0 {
		ry := y0 + float32(shown)*lineFact
		for range slot(x0, ry, x1, ry+lineFact) {
			hover(true, m.moreFacts(int(lo)+shown, int(hi), hidden), func() {
				c.LabelAtoms(c.Atoms().BeginRichText("+" + strconv.Itoa(int(more)) + " more").Small().Weak().Italics().End().Keep()).
					Truncate().Selectable(false).Send()
			})
		}
	}
}

// renderTags draws as many of card i's tags as the row is estimated to hold
// and counts the rest, which its hover lists. A badge's width is its label's
// plus its padding, and the slot's clip is the backstop.
func renderTags(in Input, i int, x0, y0, x1, y1 float32) {
	tags := in.Model.tags(i)
	if len(tags) == 0 {
		return
	}
	const badgePad, moreW float32 = 16, 30
	font := smallFont()
	room := x1 - x0
	shown := 0
	for shown < len(tags) {
		w := textmetrics.Width(tags[shown], font) + badgePad
		reserve := float32(0)
		if shown+1 < len(tags) {
			reserve = moreW
		}
		if w+reserve > room && shown > 0 {
			break
		}
		room -= w
		shown++
	}
	for range slot(x0, y0, x1, y1) {
		for range c.HorizontalTop().KeepIter() {
			for range c.IdScope(in.Ids.PrepareStr("tags")) {
				for j := range shown {
					badge.New(in.Ids.PrepareSeq(uint64(j)), tags[j]).
						Tone(badge.ToneNeutral).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
				}
			}
			if rest := len(tags) - shown; rest > 0 {
				hover(true, strings.Join(tags[shown:], "\n"), func() {
					c.LabelAtoms(c.Atoms().BeginRichText("+" + strconv.Itoa(rest)).Small().Weak().End().Keep()).
						Selectable(false).Send()
				})
			}
		}
	}
}

// renderReason says why a block cannot be shown, in the block's own room.
func renderReason(reason string, x0, y0, x1, y1 float32) {
	if reason == "" {
		reason = "nothing to show"
	}
	for range slot(x0, y0, x1, y1) {
		c.LabelAtoms(c.Atoms().BeginRichTextColored(tok(styletokens.WarningDefault), color.Transparent, icons.PhWarning).
			Small().End().Keep()).Selectable(false).Send()
		c.LabelAtoms(c.Atoms().BeginRichText(reason).Small().Weak().End().Keep()).
			Wrap().Selectable(false).Send()
	}
}

// slot is one clipped rect of the card: whatever is drawn inside cannot
// paint past it.
func slot(x0, y0, x1, y1 float32) func(func(struct{}) bool) {
	return func(yield func(struct{}) bool) {
		for range c.AllocateUiAtRect(x0, y0, x1, y1).KeepIter() {
			c.UiClipToMaxRect()
			yield(struct{}{})
		}
	}
}

// centred runs body in a clipped rect of (cw, ch) centred in the box at
// (x, y) of (w, h).
func centred(x, y, w, h, cw, ch float32, body func()) {
	cx, cy := x+(w-cw)/2, y+(h-ch)/2
	for range slot(cx, cy, cx+cw, cy+ch) {
		body()
	}
}

// hover wraps body in a tooltip carrying the whole text when the drawn text
// was cut; otherwise it just runs body.
func hover(on bool, full string, body func()) {
	if !on {
		body()
		return
	}
	for range c.HoverText(full).KeepIter() {
		body()
	}
}

// toneEdge paints the accent edge along the left side of the rect x0..x1,
// y0..y1: a rounded rect of that shape, clipped to a toneW-wide column, so
// the edge follows the corners and tapers along them instead of stopping
// where they begin. roundTop is false when the rect's top edge is square.
func toneEdge(id c.WidgetIdCreatorI, x0, y0, x1, y1 float32, roundTop bool, fill color.Color, rounding float32) {
	if x1-x0 <= toneW || y1 <= y0 {
		return
	}
	r := uint8(max(rounding, 0))
	nw, ne := r, r
	if !roundTop {
		nw, ne = 0, 0
	}
	for range c.AllocateUiAtRect(x0, y0, x0+toneW, y1).KeepIter() {
		c.UiClipToMaxRect()
		// Relative to the column; the child keeps the column's clip.
		for range c.AllocateUiAtRect(0, 0, x1-x0, y1-y0).KeepIter() {
			for range c.Frame(id).Fill(fill).CornerRadiusSides(nw, ne, r, r).InnerMargin(0).KeepIter() {
				c.UiSetMinWidth(x1 - x0)
				c.UiSetMinHeight(y1 - y0)
			}
		}
	}
}

func tok(t styletokens.RGBA8) color.Color { return color.Hex(t.AsHex()) }

// Toolbar draws the card size and picture shape controls inline — the host
// places it in its own row, beside a pager. Its ids sit under the same
// scopeKey the grid's Render uses, in a "toolbar" scope of their own. The
// picture shape is drawn only for a page that has heroes.
func Toolbar(ids *c.WidgetIdStack, scopeKey string, st *State, slots SlotsE) {
	if st == nil || ids == nil {
		return
	}
	for range c.IdScope(ids.PrepareStr(scopeKey)) {
		for range c.IdScope(ids.PrepareStr("toolbar")) {
			for range c.Horizontal().KeepIter() {
				c.UiSetMinHeight(toolbarH)
				c.Label("Card size").Send()
				selector.Segmented(ids, "density", &st.density).
					OptionIcon(DensitySmall, "", "S", "Small cards: more of them in a row").
					OptionIcon(DensityMedium, "", "M", "Medium cards").
					OptionIcon(DensityLarge, "", "L", "Large cards: more of each one's text and facts").
					Send()
				if !slots.Has(SlotsHero) {
					continue
				}
				c.AddSpace(toolbarGap)
				c.Label("Picture shape").Send()
				selector.Segmented(ids, "aspect", &st.aspect).
					OptionIcon(Aspect16x9, "", "16:9", "Wide picture box; a picture is never cropped").
					OptionIcon(Aspect4x3, "", "4:3", "Picture box a little wider than tall; a picture is never cropped").
					OptionIcon(Aspect1x1, "", "1:1", "Square picture box; a picture is never cropped").
					Send()
			}
		}
	}
}

// countOf is "1 card" or "12 cards".
func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
