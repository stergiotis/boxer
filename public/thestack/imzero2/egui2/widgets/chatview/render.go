package chatview

import (
	"iter"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/keelson/designsystem/colors/contrast"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

const (
	// defaultBubbleFraction is the bubble's maximum width as a fraction of
	// the pane's — the common messaging-client value.
	defaultBubbleFraction float32 = 0.72
	// minHeight floors the transcript in an unbounded scroll host so its
	// ScrollArea has a bounded rect to scroll (the kanban board's idiom). A
	// bounded host (FillHost) lets it fill its rect instead.
	minHeight float32 = 360
	// fallbackPaneW stands in for the pane probe on the frame before it
	// answers.
	fallbackPaneW float32 = 640
	// avatarPx is the initials disc's side; avatarRounding makes it a disc —
	// egui clamps a corner radius to half the side, the badge's Pill idiom.
	avatarPx       float32 = 28
	avatarRounding float32 = 100
	// tailRadius is the sender-side corner on a cluster's last bubble; the
	// other three corners take RoundingLg.
	tailRadius uint8 = 1
	// fitSlack keeps a measured body from wrapping its widest line again at
	// exactly its own width.
	fitSlack float32 = 1
	// deletedText stands in for a retracted message's body.
	deletedText = "Message deleted"
	// instantLayout is a full instant, for a tooltip.
	instantLayout = "Monday, 2 January 2006, 15:04:05 MST"
	// messagesListName names the transcript's list to assistive technology.
	messagesListName = "Messages"
	// scrollAlignTop / scrollAlignCenter / scrollAlignBottom are
	// ScrollToCursor's alignment codes (0 top, 1 centre, 2 bottom).
	scrollAlignTop    uint8 = 0
	scrollAlignCenter uint8 = 1
	scrollAlignBottom uint8 = 2
)

// Render draws the transcript where it is called and reports the frame's
// clicks. See the package doc for the layout.
func Render(in Input) (res Result) {
	res = Result{Clicked: -1, JumpTo: -1}
	m, st, ids := in.Model, in.State, in.Ids
	if m == nil || st == nil || ids == nil {
		return
	}
	if err := m.Validate(); err != nil {
		for rt := range c.RichTextLabel(err.Error()) {
			rt.Small().Weak()
		}
		return
	}
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	dens := styletokens.ActiveDensity()

	for range c.IdScope(ids.PrepareStr(in.ScopeKey)) {
		// The pane probe goes first: the rect is the room left for the next
		// widget, and it answers one frame late — hold the last good width
		// so the bubbles do not flash to the fallback on a hidden→shown edge.
		if w, _, ok := c.CapturePaneSize(ids.ProbeSeq("pane")); ok {
			st.paneW = w
			st.shown = true
		} else {
			st.shown = false
		}
		paneW := st.paneW
		if paneW <= 0 {
			paneW = fallbackPaneW
		}
		frac := in.BubbleFraction
		if frac <= 0 {
			frac = defaultBubbleFraction
		}
		bubbleW := paneW * frac
		layout := chooseLayout(m, in.Viewer, in.Layout)

		n := m.Len()
		first := st.beginFrame(n)
		rows := plan(m, loc, first)

		renderHeader(ids, st, m, first, st.unseen)
		if !in.FillHost {
			c.UiSetMinHeight(minHeight)
		}

		// Last frame's readback, and from it the frame's plan: which units
		// are laid out, what the rest stand in with, and whether the scroll
		// is corrected for units above the viewport that changed height.
		vt := &st.virt
		viewSeq, contentSeq, unitsSeq := ids.ProbeSeq("view"), ids.ProbeSeq("content"), ids.ProbeSeq("units")
		gap := styletokens.GapItems(dens)
		textW := bubbleW
		if layout == LayoutThread {
			textW = paneW
		}
		fp := st.planFrame(c.CurrentApplicationState.StateManager.GetUiRect, viewSeq, contentSeq, unitsSeq,
			m, rows, gap, func(u unit) float32 {
				return estimate(m, rows, u, layout, in.Viewer, textW, dens)
			})

		st.noteSeen(m)

		c.CaptureUiAvailableRect(viewSeq)
		for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).Animated(!fp.correct).KeepIter() {
			c.UiSetMinWidthAvailable()
			c.CaptureUiAvailableRect(contentSeq)
			if first > 0 {
				for range c.VerticalCentered().KeepIter() {
					label := icons.PhArrowUp + " Older (" + strconv.Itoa(first) + " more)"
					if c.Button(ids.PrepareStr("older"), c.Atoms().Text(label).Keep()).Small().
						SendResp().HasPrimaryClicked() {
						res.OlderWanted = true
						st.window = st.Window() + olderStep
						st.unfollow = true
					}
				}
			}
			c.CaptureUiAvailableRect(unitsSeq)
			// The messages are one list to assistive technology: a row per
			// message laid out, at its ordinal among the model's messages,
			// named by its key so its node survives rows inserted before it.
			for range c.AccessibleList(messagesListName, uint32(n)).KeepIter() {
				vt.walk(fp.absorb, c.AddSpace, func(i int) {
					u := vt.units[i]
					top, bot := unitProbes(ids, u.ord)
					c.CaptureUiAvailableRect(top)
					for range c.AccessibleListItem(u.key, uint32(u.ord), 0, i == fp.current).KeepIter() {
						for _, r := range rows[u.from:u.to] {
							if i == fp.seekUnit && r.kind != rowKindDay {
								vt.seekProbe = ids.ProbeSeq("seek")
								c.CaptureUiAvailableRect(vt.seekProbe)
								c.ScrollToCursor(st.seekAlign)
							}
							renderRow(in, m, st, r, layout, bubbleW, dens, loc, &res)
						}
					}
					c.CaptureUiAvailableRect(bot)
					vt.drawn = append(vt.drawn, laidOut{key: u.key, ord: u.ord, assumed: vt.hs[i], top: top, bot: bot})
				})
			}
			if fp.correct {
				// Relative to wherever the offset is when the pass ends, so
				// the wheel of this frame is kept; last in the content, so no
				// scroll area inside a body takes it. Negative moves the
				// content up.
				c.UiScrollWithDelta(0, -fp.delta)
			}
			if st.Follow() {
				c.ScrollToCursor(scrollAlignBottom)
			}
		}
		// A wheel movement against the flow releases the tail. r16 is the
		// frame's scroll delta anywhere in the window, so only count it
		// while this transcript reached the screen last frame.
		if st.shown && st.Follow() {
			if d := c.CurrentApplicationState.StateManager.GetScrollDelta(); d.Y > 0 {
				st.unfollow = true
			}
		}
	}
	return
}

// renderHeader is the one-line strip above the transcript: the count on the
// left, the "newest" affordance on the right — always drawn, so the scroll
// area below never shifts, and disabled while following, which the count's
// line says.
func renderHeader(ids *c.WidgetIdStack, st *State, m *Model, first int, unseen int) {
	for range c.HorizontalTop().KeepIter() {
		shown, n := countMessages(m, first)
		for rt := range c.RichTextLabel(headerText(shown, n, st.Follow())) {
			rt.Small().Weak()
		}
		for range c.UiWithLayout().MainDirRightToLeft().KeepIter() {
			for range c.EnabledUi(!st.Follow()).KeepIter() {
				label := icons.PhArrowDown + " Newest"
				if unseen > 0 {
					label += " (" + strconv.Itoa(unseen) + " new)"
				}
				if c.Button(ids.PrepareStr("newest"), c.Atoms().Text(label).Keep()).Small().
					SendResp().HasPrimaryClicked() {
					st.unfollow = false
				}
			}
		}
	}
}

func renderRow(in Input, m *Model, st *State, r row, layout LayoutE, bubbleW float32, dens styletokens.DensityE, loc *time.Location, res *Result) {
	ids := in.Ids
	switch r.kind {
	case rowKindDay:
		for range c.IdScope(ids.PrepareStr("day")) {
			for range c.IdScope(ids.PrepareSeq(uint64(r.msg))) {
				c.AddSpace(styletokens.GapItems(dens))
				for range c.VerticalCentered().KeepIter() {
					for rt := range c.RichTextLabel(time.UnixMilli(r.dayMS).In(loc).Format("Monday, 2 January 2006")) {
						rt.Small().Weak()
					}
				}
				c.AddSpace(styletokens.GapInline(dens))
			}
		}
	case rowKindSystem:
		i := int(r.msg)
		for range c.IdScope(ids.PrepareSeq(uint64(r.msg))) {
			c.AddSpace(styletokens.GapInline(dens))
			if in.SystemBlocks && in.Block != nil {
				if b, ok := in.Block(i); ok && b.Render != nil {
					b.Render()
					break
				}
			}
			for range c.VerticalCentered().KeepIter() {
				c.LabelAtoms(c.Atoms().BeginRichText(m.Body[i]).Small().Weak().Italics().End().Keep()).
					Wrap().Selectable(false).Send()
			}
		}
	case rowKindMessage:
		i := int(r.msg)
		mine := in.Viewer >= 0 && m.Sender[i] == in.Viewer
		if r.first {
			c.AddSpace(styletokens.GapItems(dens))
		} else {
			c.AddSpace(styletokens.GapInline(dens))
		}
		for range c.IdScope(ids.PrepareSeq(uint64(r.msg))) {
			switch {
			case layout == LayoutThread:
				renderThreadMessage(in, m, st, i, r, bubbleW, dens, loc, res)
			case mine:
				renderBubbleColumn(in, m, st, i, r, layout, true, bubbleW, dens, loc, res)
			case layout == LayoutGroup:
				for range c.HorizontalTop().KeepIter() {
					if r.first {
						renderAvatar(ids, m, m.Sender[i], dens)
					} else {
						// AddSpace brings no item spacing with it, which the
						// avatar has after it.
						c.AddSpace(avatarPx + styletokens.GapItems(dens))
					}
					renderBubbleColumn(in, m, st, i, r, layout, false, bubbleW, dens, loc, res)
				}
			default:
				for range c.HorizontalTop().KeepIter() {
					renderBubbleColumn(in, m, st, i, r, layout, false, bubbleW, dens, loc, res)
				}
			}
		}
	}
}

// renderThreadMessage is one message of LayoutThread: the quote strip, then
// a block as wide as the pane — the viewer's tinted, the others' plain —
// holding a line with the sender's name on a cluster's first message and
// the footer's parts, the body, and the reactions. Everything is laid out
// from the left edge, so a host body needs no measuring.
func renderThreadMessage(in Input, m *Model, st *State, i int, r row, bubbleW float32, dens styletokens.DensityE, loc *time.Location, res *Result) {
	ids := in.Ids
	mine := in.Viewer >= 0 && m.Sender[i] == in.Viewer
	if q := m.ReplyTo[i]; q >= 0 {
		renderQuote(ids, m, st, int(q), bubbleW, dens, res)
	}
	fill, ground := color.Transparent, styletokens.NeutralBgSurface
	stroke, strokeW := color.Transparent, float32(0)
	if mine {
		ground = styletokens.AccentSubtle
		fill = color.Hex(styletokens.AccentSubtle.AsHex())
		stroke, strokeW = color.Hex(styletokens.NeutralBorderFaint.AsHex()), styletokens.StrokeHair
	}
	if st.Selected() == int32(i) {
		stroke, strokeW = color.Hex(styletokens.AccentDefault.AsHex()), styletokens.StrokeStrong
	}
	frame := c.Frame(ids.PrepareStr("bubble")).
		Fill(fill).
		CornerRadius(styletokens.RoundingMd).
		Stroke(strokeW, stroke).
		InnerMargin(styletokens.PaddingDefault(dens))
	if !in.InteractiveBlocks {
		frame = frame.SenseClick()
	}
	fid := frame.Id()
	for range frame.KeepIter() {
		c.UiSetMinWidthAvailable()
		for range c.HorizontalTop().KeepIter() {
			if r.first && m.Sender[i] >= 0 && int(m.Sender[i]) < len(m.Participants) {
				for rt := range c.RichTextLabelColored(readable(participantColor(m, m.Sender[i]), ground), color.Transparent, m.Participants[m.Sender[i]].Name) {
					rt.Small().Strong()
				}
			}
			for _, item := range footerItems(m, i, mine, loc) {
				item()
			}
		}
		switch {
		case m.Flags[i]&FlagDeleted != 0:
			c.LabelAtoms(c.Atoms().BeginRichText(deletedText).Italics().Weak().End().Keep()).
				Wrap().Selectable(false).Send()
		default:
			drawn := false
			if in.Block != nil {
				if b, ok := in.Block(i); ok && b.Render != nil {
					renderBlock(ids, st, b, i, m.Body[i], false, bubbleW)
					drawn = true
				}
			}
			if !drawn {
				c.Label(m.Body[i]).Wrap().Selectable(false).Send()
			}
		}
		keys, counts, who := m.Reactions(i)
		if len(keys) > 0 {
			for range c.HorizontalTop().KeepIter() {
				for range c.IdScope(ids.PrepareStr("reactions")) {
					for j := range keys {
						b := badge.New(ids.PrepareSeq(uint64(j)), keys[j]+" "+strconv.Itoa(int(counts[j]))).
							Tone(badge.ToneNeutral).Variant(badge.VariantSoft).Size(badge.SizeSm).Pill()
						if who[j] != "" {
							b = b.Tooltip(who[j])
						}
						b.Send()
					}
				}
			}
		}
	}
	if !in.InteractiveBlocks && c.CurrentApplicationState.StateManager.GetResponseByIdRaw(fid).HasPrimaryClicked() {
		st.SetSelected(int32(i))
		res.Clicked = int32(i)
	}
}

// renderBubbleColumn stacks the quote strip, the bubble and its reactions.
//
// The viewer's column is a top-down layout aligned to the cross axis's end,
// which is how egui right-aligns content of unknown width: every child is
// placed at the right edge, a max width shrinks the column from the left,
// and a frame wraps its content's min rect. Nothing inside may reopen a
// Vertical — that resets the alignment and the content lands at the left
// while the frame stays where the column put it — so the rows inside are
// right-to-left ones, drawn in reverse (hrow).
func renderBubbleColumn(in Input, m *Model, st *State, i int, r row, layout LayoutE, mine bool, bubbleW float32, dens styletokens.DensityE, loc *time.Location, res *Result) {
	ids := in.Ids
	for range column(mine) {
		if q := m.ReplyTo[i]; q >= 0 {
			renderQuote(ids, m, st, int(q), bubbleW, dens, res)
		}
		renderBubble(in, m, st, i, r, layout, mine, bubbleW, dens, loc, res)
		keys, counts, who := m.Reactions(i)
		if len(keys) > 0 {
			for range hrow(mine) {
				for range c.IdScope(ids.PrepareStr("reactions")) {
					for j := range ordered(len(keys), mine) {
						b := badge.New(ids.PrepareSeq(uint64(j)), keys[j]+" "+strconv.Itoa(int(counts[j]))).
							Tone(badge.ToneNeutral).Variant(badge.VariantSoft).Size(badge.SizeSm).Pill()
						if who[j] != "" {
							b = b.Tooltip(who[j])
						}
						b.Send()
					}
				}
			}
		}
	}
}

// column is the bubble column's layout: left-aligned top-down for the
// other parties, right-aligned for the viewer.
func column(mine bool) iter.Seq[functional.NilIteratorValueType] {
	if mine {
		return c.UiWithLayout().MainDirTopDown().CrossAlignMax().KeepIter()
	}
	return c.Vertical().KeepIter()
}

// hrow is a row inside the column: left-to-right for the other parties,
// right-to-left for the viewer, so the row hugs the column's aligned edge.
// In a right-to-left row the first child drawn sits rightmost; iterate
// the items with ordered so they read the same either way.
func hrow(mine bool) iter.Seq[functional.NilIteratorValueType] {
	if mine {
		return c.UiWithLayout().MainDirRightToLeft().KeepIter()
	}
	return c.HorizontalTop().KeepIter()
}

// ordered yields 0..n-1, reversed for a right-to-left row.
func ordered(n int, reverse bool) iter.Seq[int] {
	return func(yield func(int) bool) {
		if reverse {
			for j := n - 1; j >= 0; j-- {
				if !yield(j) {
					return
				}
			}
			return
		}
		for j := range n {
			if !yield(j) {
				return
			}
		}
	}
}

// renderQuote is the line above a reply that names what it answers: the
// sender and the first line of the quoted message, cut at the bubble's limit.
// It is one line without a box, so it does not outweigh the reply, and it
// stands outside the bubble, because a click-sensed Frame wins the pointer
// over anything drawn inside it (the kanban card's finding). A click asks for
// a jump to the quoted message.
func renderQuote(ids *c.WidgetIdStack, m *Model, st *State, q int, bubbleW float32, dens styletokens.DensityE, res *Result) {
	who, excerpt := quoteParts(m, q)
	pad := styletokens.PaddingTight(dens)
	for range c.Frame(ids.PrepareStr("quote")).
		InnerMarginSides(pad, 0, 0, 0).
		EdgeBarLeft(styletokens.StrokeStrong, participantColor(m, m.Sender[q])).
		KeepIter() {
		c.UiSetMaxWidth(bubbleW)
		text := c.Atoms().
			BeginRichText(icons.PhArrowBendUpLeft + " " + who + ": ").Small().Strong().End().
			BeginRichText(excerpt).Small().Weak().End()
		if c.Button(ids.PrepareStr("jump"), text.Keep()).Frame(false).Small().Truncate().
			AccessibleName("Go to the message from " + who + ": " + excerpt).
			HoverText("Go to this message").
			SendResp().HasPrimaryClicked() {
			st.JumpTo(int32(q))
			res.JumpTo = int32(q)
		}
	}
}

// quoteParts is who wrote message q and the line that stands for it.
func quoteParts(m *Model, q int) (who string, excerpt string) {
	who = "System"
	if s := m.Sender[q]; s >= 0 {
		who = m.Participants[s].Name
	}
	if m.Flags[q]&FlagDeleted != 0 {
		return who, deletedText
	}
	return who, firstLine(m.Body[q])
}

func renderBubble(in Input, m *Model, st *State, i int, r row, layout LayoutE, mine bool, bubbleW float32, dens styletokens.DensityE, loc *time.Location, res *Result) {
	ids := in.Ids
	selected := st.Selected() == int32(i)
	fill := color.Hex(styletokens.NeutralBgSurface.AsHex())
	if mine {
		fill = color.Hex(styletokens.AccentSubtle.AsHex())
	}
	stroke := color.Hex(styletokens.NeutralBorderFaint.AsHex())
	strokeW := styletokens.StrokeHair
	if selected {
		stroke = color.Hex(styletokens.AccentDefault.AsHex())
		strokeW = styletokens.StrokeStrong
	}
	nw, ne, sw, se := uint8(styletokens.RoundingLg), uint8(styletokens.RoundingLg), uint8(styletokens.RoundingLg), uint8(styletokens.RoundingLg)
	if r.last {
		if mine {
			se = tailRadius
		} else {
			sw = tailRadius
		}
	}
	frame := c.Frame(ids.PrepareStr("bubble")).
		Fill(fill).
		CornerRadiusSides(nw, ne, sw, se).
		Stroke(strokeW, stroke).
		InnerMargin(styletokens.PaddingDefault(dens))
	if !in.InteractiveBlocks {
		frame = frame.SenseClick()
	}
	fid := frame.Id()
	for range frame.KeepIter() {
		// The frame's content inherits the column's layout (see
		// renderBubbleColumn); the max width shrinks it from the column's
		// far side.
		c.UiSetMaxWidth(bubbleW)
		if layout == LayoutGroup && r.first && !mine {
			p := m.Sender[i]
			for rt := range c.RichTextLabelColored(readable(participantColor(m, p), styletokens.NeutralBgSurface), color.Transparent, m.Participants[p].Name) {
				rt.Small().Strong()
			}
		}
		switch {
		case m.Flags[i]&FlagDeleted != 0:
			c.LabelAtoms(c.Atoms().BeginRichText(deletedText).Italics().Weak().End().Keep()).
				Wrap().Selectable(false).Send()
		default:
			drawn := false
			if in.Block != nil {
				if b, ok := in.Block(i); ok && b.Render != nil {
					renderBlock(ids, st, b, i, m.Body[i], mine, bubbleW)
					drawn = true
				}
			}
			if !drawn {
				c.Label(m.Body[i]).Wrap().Selectable(false).Send()
			}
		}
		renderFooter(m, i, mine, loc)
	}
	if !in.InteractiveBlocks && c.CurrentApplicationState.StateManager.GetResponseByIdRaw(fid).HasPrimaryClicked() {
		st.SetSelected(int32(i))
		res.Clicked = int32(i)
	}
}

// renderBlock draws a host body left-aligned. A viewer's bubble sits in a
// right-aligned column and hugs only content drawn against its right edge,
// so a left-aligned body would stretch it to the bubble limit: the body is
// measured once at that limit (its min rect, one frame late) and the
// bubble's width is then capped at what it measured, which shrinks the
// bubble from the left. The other side's bubble starts at the left edge and
// hugs its content already.
func renderBlock(ids *c.WidgetIdStack, st *State, b Block, i int, body string, mine bool, bubbleW float32) {
	var probe uint64
	measure := false
	if mine {
		probe = ids.ProbeSeq("block")
		var w float32
		if w, measure = st.blockWidth(i, body, bubbleW, probe); w > 0 {
			c.UiSetMaxWidth(min(w+fitSlack, bubbleW))
		}
	}
	for range c.PushId(ids.PrepareStr("block")).KeepIter() {
		for range c.UiWithLayout().MainDirTopDown().CrossAlignMin().KeepIter() {
			b.Render()
			if measure {
				c.CaptureUiRect(probe)
			}
		}
	}
}

// blockWidth is the measured width of message i's body under bubbleW, or
// measure=true when it has to be measured this frame; a measurement armed
// last frame is read back here.
func (inst *State) blockWidth(i int, body string, bubbleW float32, probe uint64) (w float32, measure bool) {
	if inst.fits == nil {
		inst.fits = map[int]blockFit{}
	}
	f, ok := inst.fits[i]
	if ok && f.body == body && f.bubbleW == bubbleW {
		if !f.measuring {
			return f.w, false
		}
		if r, got := c.CurrentApplicationState.StateManager.GetUiRect(probe); got {
			f.w, f.measuring = r.MaxX-r.MinX, false
			inst.fits[i] = f
			return f.w, false
		}
	}
	inst.fits[i] = blockFit{body: body, bubbleW: bubbleW, measuring: true}
	return 0, true
}

// renderFooter is the bubble's last line: the time (the full instant on
// hover), an "edited" mark, and on the viewer's own bubbles the status.
func renderFooter(m *Model, i int, mine bool, loc *time.Location) {
	items := footerItems(m, i, mine, loc)
	for range hrow(mine) {
		for j := range ordered(len(items), mine) {
			items[j]()
		}
	}
}

// footerItems are the footer's parts in reading order: the time, an
// "edited" mark, and on the viewer's own messages the status.
func footerItems(m *Model, i int, mine bool, loc *time.Location) (items []func()) {
	t := time.UnixMilli(m.TimeMS[i]).In(loc)
	items = make([]func(), 0, 3)
	items = append(items, func() {
		for range c.HoverText(t.Format(instantLayout)).KeepIter() {
			for rt := range c.RichTextLabel(t.Format("15:04")) {
				rt.Small().Weak()
			}
		}
	})
	if m.Flags[i]&FlagDeleted != 0 {
		return // what became of a text that is gone says nothing
	}
	if m.Flags[i]&FlagEdited != 0 {
		tip := "edited"
		if len(m.EditedMS) == m.Len() && m.EditedMS[i] != 0 {
			tip = "edited " + time.UnixMilli(m.EditedMS[i]).In(loc).Format(instantLayout)
		}
		items = append(items, func() {
			for range c.HoverText(tip).KeepIter() {
				for rt := range c.RichTextLabel("edited") {
					rt.Small().Weak().Italics()
				}
			}
		})
	}
	if mine {
		if glyph, tone, tip, ok := statusMark(m.Status[i]); ok {
			items = append(items, func() {
				for range c.HoverText(tip).KeepIter() {
					for rt := range c.RichTextLabelColored(tone, color.Transparent, glyph) {
						rt.Small()
					}
				}
			})
		}
	}
	return
}

// statusMark is the delivery glyph: one check sent, two delivered, two in
// the accent read, a warning failed.
func statusMark(s StatusE) (glyph string, tone color.Color, tip string, ok bool) {
	switch s {
	case StatusSent:
		return icons.PhCheck, color.Hex(styletokens.NeutralTextSecondary.AsHex()), "sent", true
	case StatusDelivered:
		return icons.PhChecks, color.Hex(styletokens.NeutralTextSecondary.AsHex()), "delivered", true
	case StatusRead:
		return icons.PhChecks, color.Hex(styletokens.AccentDefault.AsHex()), "read", true
	case StatusFailed:
		return icons.PhWarning, color.Hex(styletokens.ErrorDefault.AsHex()), "failed", true
	}
	return "", color.Transparent, "", false
}

// renderAvatar is the initials disc beside a group cluster's first bubble.
func renderAvatar(ids *c.WidgetIdStack, m *Model, p int32, dens styletokens.DensityE) {
	name := m.Participants[p].Name
	for range c.HoverText(name).KeepIter() {
		for range c.Frame(ids.PrepareStr("avatar")).
			Fill(readable(participantColor(m, p), styletokens.NeutralBgPanel)).
			CornerRadius(avatarRounding). // designlint:ignore=L4 (a disc: egui clamps the radius to half the side, the badge's Pill idiom)
			InnerMargin(styletokens.PaddingTight(dens)).
			KeepIter() {
			// A fixed box, then a top-down layout centred on the cross axis
			// for the glyph. Not VerticalCentered: that one takes the whole
			// width it is offered, and the disc became a bar across the pane.
			inner := avatarPx - 2*styletokens.PaddingTight(dens)
			c.UiSetMinWidth(inner)
			c.UiSetMaxWidth(inner)
			c.UiSetMinHeight(inner)
			c.UiSetMaxHeight(inner)
			for range c.UiWithLayout().MainDirTopDown().CrossAlignCenter().KeepIter() {
				for rt := range c.RichTextLabelColored(color.Hex(styletokens.NeutralBgPanel.AsHex()), color.Transparent, initials(name)) {
					rt.Small().Strong()
				}
			}
		}
	}
}

// participantColor is the declared colour, else the qualitative cycle by
// index.
func participantColor(m *Model, p int32) color.Color {
	if p < 0 || int(p) >= len(m.Participants) {
		return color.Hex(styletokens.NeutralTextSecondary.AsHex())
	}
	if col := m.Participants[p].Color; col.Kind() != color.ColorKindNone {
		return col
	}
	return color.Hex(styletokens.QualitativeCycle(int(p)).AsHex())
}

// readable is col moved towards the primary text colour until text in it, or
// on it, holds the body-text contrast against ground. A participant's colour
// is picked to be told apart, not to be read: several of the cycle's are too
// light for small text on the light theme.
func readable(col color.Color, ground styletokens.RGBA8) color.Color {
	const steps = 8
	from, to := col.Literal(), styletokens.NeutralTextPrimary.AsHex()
	floor := contrast.AAFloor(contrast.KindBody)
	out := from
	for i := 1; i <= steps; i++ {
		if contrast.Ratio(uint8(out>>24), uint8(out>>16), uint8(out>>8), ground.R, ground.G, ground.B) >= floor {
			break
		}
		out = 0xff
		for shift := 8; shift <= 24; shift += 8 {
			a, b := from>>shift&0xff, to>>shift&0xff
			out |= (a*uint32(steps-i) + b*uint32(i)) / steps << shift
		}
	}
	return color.Hex(out)
}

// headerText is the count line: how many messages, which part of them when
// the window holds only the newest, and that the view keeps to the tail.
func headerText(shown, n int, follow bool) (text string) {
	switch {
	case shown < n:
		text = "Newest " + strconv.Itoa(shown) + " of " + strconv.Itoa(n) + " messages"
	case n == 1:
		text = "1 message"
	default:
		text = strconv.Itoa(n) + " messages"
	}
	if follow {
		text += " · following the newest"
	}
	return
}

// countMessages is how many of the model's rows are messages, all and from
// first on: a FlagMarker row is not one.
func countMessages(m *Model, first int) (shown int, n int) {
	for i, f := range m.Flags {
		if f&FlagMarker != 0 {
			continue
		}
		n++
		if i >= first {
			shown++
		}
	}
	return
}
