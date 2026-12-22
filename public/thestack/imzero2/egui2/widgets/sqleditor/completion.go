package sqleditor

// The completion list at the caret and the signature hint above it
// (ADR-0432): what a person who is typing sees without looking away from the
// text. The pane ([RenderPane]) stays the reference view of the whole domain;
// this is the same answer, narrowed to what the typed letters match and
// driven from the keyboard.
//
// [Completion] is a semi-retained widget (ADR-0267). It draws two windows
// without a title bar, anchored at the caret's reported geometry, and takes
// no keyboard focus: the keys that drive the list are captured by the
// editor's text field while the list is open ([Completion.Capture]) and
// arrive one frame later in the editor's [Result], which
// [Completion.Update] applies. An accepted candidate comes back from Update
// as an edit; the embedder applies it with [Editor.Replace].
//
// Frame order, with an editor `ed` and a completion `cp`:
//
//	cap := cp.Capture()
//	res := ed.Bind(Frame{…, CaptureKeys: cap.Keys, CaptureChords: cap.Chords, CaptureTab: cap.Tab})
//	ev := cp.Update(CompletionInput{Editor: res, Result: engine.Complete(…),
//		Focused: ed.Focused(), KeyboardLeft: ed.KeyboardLeft()})
//	if ev.Refocus {
//		ed.Refocus()                     // Escape closed the list; keep typing
//	}
//	if (ev.Accepted || ev.LineBreak) && ed.Replace(ev.Edit) {
//		res = ed.Bind(…)                 // the buffer changed under this frame
//		cp.Update(CompletionInput{…})    // and so did what the list is about
//	}
//	ed.Render(…)
//	cp.Render(ed)
//
// The engine's answer must be computed against [Result.Buffer], in its
// coordinates: that is the buffer an accepted edit is applied to.

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/highlight"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

const (
	// CompletionRows is how many candidates the list shows at once; the
	// arrows scroll it past that.
	CompletionRows = 10

	// completionDrop is the gap between the caret's row and the list under
	// it; completionRise is how far above the row's top the hint's top sits.
	completionDrop float32 = 3
	completionRise float32 = 30
	// completionRowPadX and completionRowPadY are a row's inset.
	completionRowPadX float32 = 6
	completionRowPadY float32 = 2
	// completionMinWidth keeps the list from changing width with every
	// letter typed.
	completionMinWidth float32 = 300
	// completionDetailMax bounds the secondary text on a row.
	completionDetailMax = 32
	// completionGraceFrames is how long the list outlives the editor's
	// focus with the pointer away from it: a click on a row takes the focus
	// a frame before the row reports the click.
	completionGraceFrames = 3
)

var (
	completionEmphasis = color.Hex(styletokens.AccentDefault.AsHex())
	// The selected row carries the accent at the weight a selected table row
	// does; the row under the pointer carries a third of that.
	completionSelectedFill = color.Hex((styletokens.AccentDefault.AsHex() & 0xffffff00) | 0x59)
	completionHoverFill    = color.Hex((styletokens.AccentDefault.AsHex() & 0xffffff00) | 0x1e)
	completionTitle        = c.WidgetText().Text("completion").Keep()
	completionHint         = c.WidgetText().Text("signature").Keep()
)

// CompletionCapture is what the editor's text field must capture for the list
// to be driven on the next frame.
type CompletionCapture struct {
	// Keys are taken from the editor outright: the arrows, Escape and — where
	// Enter would accept — Enter, while the list is open.
	Keys keycodes.Mask
	// Chords are taken only with the command modifier held: Space, which
	// opens the list.
	Chords keycodes.Mask
	// Tab is taken while the list has something to accept.
	Tab bool
}

// CompletionInput is one frame's binding of the list.
type CompletionInput struct {
	// Editor is this frame's [Editor.Bind] result: the buffer, the caret and
	// the keys captured last frame.
	Editor Result
	// Result is the engine's answer for that buffer and caret.
	Result sqlcomplete.Result
	// Focused reports that the editor holds the keyboard focus
	// ([Editor.Focused]).
	Focused bool
	// KeyboardLeft reports that a key took the focus from the editor
	// ([Editor.KeyboardLeft]). While the list is open this is how Escape
	// arrives: the host drops a text field's focus on Escape before the
	// field's key capture runs, so the key itself is never reported. Tab,
	// the other key that moves the focus, is the list's while it is open.
	KeyboardLeft bool
}

// CompletionEvents is what one [Completion.Update] reports.
type CompletionEvents struct {
	// Accepted is true on the frame a candidate was chosen, by key or by
	// click; Edit is what to apply to [Result.Buffer] and Item the candidate.
	Accepted bool
	Edit     sqlcomplete.Edit
	Item     sqlcomplete.Item
	// LineBreak is true when a bare Enter was taken from the editor for a
	// list that, by the time the key arrived, no longer accepts on Enter: it
	// has closed, or the letter typed just before made the token the
	// candidate itself. The key is the person's line break; Edit is the
	// break at the caret, applied the way an accepted candidate is. Never
	// set together with Accepted.
	LineBreak bool
	// Unhandled are captured keys the list did not use — Enter with a
	// modifier held, which is the embedder's chord and was taken from the
	// editor along with the bare key.
	//
	// A Tab taken for a list that has since closed is dropped: the focus
	// move it would have been cannot be made a frame late, and there is
	// nothing left to accept.
	Unhandled []c.CapturedKey
	// Refocus asks the embedder to give the editor the keyboard back
	// ([Editor.Refocus]): the focus left on the Escape that closed the list,
	// and the person is still typing. It is the embedder's call
	// because only it knows whether the focus went somewhere on purpose — to
	// another window of the shell, say — which looks the same from here.
	//
	// deferred: have the host keep the focus while Escape is captured (the
	// field's focus filter, as a Frame's capture declares it), and drop this.
	Refocus bool
}

// Completion is the list at the caret and the signature hint. Keep one per
// editor across frames.
type Completion struct {
	ids      *c.WidgetIdStack
	scopeKey string

	// What the list is about, as of the last Update: the engine's answer and
	// the buffer it describes. A click that arrives next frame is applied to
	// this, and only if the buffer is still that one; a key is applied to
	// the answer of the frame it arrives in.
	res     sqlcomplete.Result
	buffer  string
	caret   int
	have    bool
	focused bool
	unfocus int
	hovered bool
	// accepted says the last Update chose a candidate, so the buffer change
	// that follows is the list's own edit.
	accepted bool
	// hidden says the list is open and the last Render had nowhere to draw
	// it: the caret is scrolled out of the editor's view. It takes no keys
	// then.
	hidden   bool
	armed    bool
	clicked  int
	clickOk  bool
	open     bool
	explicit bool
	// openStart is the start of the token the list opened for; it closes when
	// the caret's token starts elsewhere.
	openStart int
	// sel indexes res.Matches; moved says the person moved it. top is the
	// first row shown.
	sel   int
	moved bool
	top   int
	// query identifies what sel was chosen among.
	query string

	// dismissStart is the token start Escape or an accept closed the list
	// for; it stays closed until the caret's token starts elsewhere, or the
	// token is erased — what is typed there next is another token.
	// dismissTyped says the token has had letters since.
	dismissStart int
	dismissOk    bool
	dismissTyped bool
	hintShown    bool

	list anchorSeq
	// listStart and listRow are the token start and editor row the list's
	// horizontal anchor was taken for, so it holds still while the token
	// grows.
	listStart int
	listRow   uint32
	listX     float32
	listOk    bool
	hint      anchorSeq
	hintOpen  int
	hintRow   uint32
	hintX     float32
	hintOk    bool

	pos []int
}

// NewCompletion returns a list scoped under scopeKey on the host's ids; empty
// scopeKey uses "sqlcompletionlist".
func NewCompletion(ids *c.WidgetIdStack, scopeKey string) (inst *Completion) {
	if scopeKey == "" {
		scopeKey = "sqlcompletionlist"
	}
	inst = &Completion{ids: ids, scopeKey: scopeKey}
	return
}

// Open reports whether the list is showing.
func (inst *Completion) Open() bool { return inst.open }

// Selected is the candidate the list has selected: its index in the result's
// Items, ok=false when the list is closed or has nothing to select.
func (inst *Completion) Selected() (item int, ok bool) {
	if !inst.open || inst.sel < 0 || inst.sel >= len(inst.res.Matches) {
		return
	}
	return inst.res.Matches[inst.sel], true
}

// Capture is what the editor must capture this frame, from the state the
// last [Completion.Update] left.
func (inst *Completion) Capture() (cap CompletionCapture) {
	cap.Chords = keycodes.MaskOf(keycodes.Space)
	switch {
	case inst.open && inst.hidden:
		// Not on screen: the keys are the editor's.
	case inst.open && len(inst.res.Matches) > 0:
		cap.Keys = keycodes.MaskOf(keycodes.ArrowUp, keycodes.ArrowDown,
			keycodes.PageUp, keycodes.PageDown, keycodes.Escape)
		cap.Tab = true
		if inst.enterAccepts() {
			cap.Keys |= keycodes.MaskOf(keycodes.Enter)
		}
	case inst.open:
		cap.Keys = keycodes.MaskOf(keycodes.Escape)
	}
	return
}

// enterAccepts says whether Enter chooses the selected candidate or stays a
// line break (ADR-0432 §SD4).
//
// It accepts when the person asked for the list, moved in it, or has typed
// something that can only be a reach for a candidate. It does not where
// nothing is typed yet; not where the token already is the candidate —
// someone who typed `FROM` and pressed Enter wants the next line; and not
// where what is typed may be a name of the person's own, which the engine
// cannot know ([sqlcomplete.Result.OwnName]): the `o` of `FROM orders o` is an
// alias more often than the start of ORDER BY. Tab accepts in all of these.
func (inst *Completion) enterAccepts() bool {
	i, ok := inst.Selected()
	if !ok {
		return false
	}
	if inst.explicit || inst.moved {
		return true
	}
	return inst.res.Typed != "" && !inst.res.OwnName && !inst.res.Written(i, inst.buffer)
}

// insertedAtCaret reports whether now is was with text put in that ends at
// the caret: what typing and pasting do, and what a buffer set from elsewhere
// does only by chance.
func insertedAtCaret(was string, now string, caret int) bool {
	d := len(now) - len(was)
	if d <= 0 || caret < d || caret > len(now) {
		return false
	}
	return now[:caret-d] == was[:caret-d] && now[caret:] == was[caret-d:]
}

// Update applies last frame's click to what the list showed, decides from this
// frame's answer whether the list and the hint show, and then applies last
// frame's keys to that.
//
// The keys come after the answer because the buffer may have moved on under
// them: a letter and the Tab behind it can arrive in one frame, and the Tab
// is then for the best match of what the letter made — the person did not
// wait for the list to redraw. A click names a row that was on screen, so it
// counts only while the buffer is still the one that row was drawn for.
//
// It draws nothing, so the frame's [Frame] can still be changed by what it
// reports: call it between [Editor.Bind] and [Editor.Render].
func (inst *Completion) Update(in CompletionInput) (ev CompletionEvents) {
	same := inst.have && inst.buffer == in.Editor.Buffer
	// Whether the buffer change this frame brings is the list's own edit.
	own := inst.accepted
	inst.accepted = false
	accept := func(sel int) {
		if ev.Accepted || ev.LineBreak || !inst.open || sel < 0 || sel >= len(inst.res.Matches) {
			return
		}
		i := inst.res.Matches[sel]
		e, ok := inst.res.Accept(i)
		if !ok {
			return
		}
		ev.Accepted, ev.Edit, ev.Item = true, e, inst.res.Items[i]
		// The token just written is not one to offer again.
		inst.dismissStart, inst.dismissOk, inst.dismissTyped = e.Range.Start, true, true
		inst.armed, inst.accepted = false, true
		inst.close()
	}
	// Escape closes the list for its token. With only the hint up it is not
	// the list's key: it leaves the editor, as it does with nothing up, and
	// the hint goes with the focus.
	escape := func() (used bool) {
		if !inst.open {
			return false
		}
		inst.dismissStart, inst.dismissOk, inst.dismissTyped = inst.openStart, true, inst.res.Typed != ""
		inst.close()
		return true
	}
	if inst.clickOk {
		inst.clickOk = false
		if same {
			accept(inst.clicked)
		}
	}
	if in.KeyboardLeft && !ev.Accepted && escape() {
		ev.Refocus = true
	}
	explicit, escaped := false, false
	for _, k := range in.Editor.Keys {
		switch {
		case k.Code == keycodes.Space && k.Command():
			explicit = true
		case k.Code == keycodes.Escape && !escaped:
			escaped = escape()
		}
	}

	res := in.Result
	start := res.Partial.Start
	changed := inst.have && in.Editor.Buffer != inst.buffer
	moved := inst.have && !changed && in.Editor.Caret != inst.caret
	// A candidate the person chose is their typing as much as a letter is:
	// what the position behind it offers opens the same way.
	typed := changed && (own || insertedAtCaret(inst.buffer, in.Editor.Buffer, in.Editor.Caret))
	switch {
	case ev.Accepted:
		inst.armed = false
	case typed && in.Focused:
		// The answer for what was just typed may arrive later than the
		// letter — a probe of the endpoint — so the edit stays in mind until
		// the caret moves on.
		inst.armed = true
	case changed, moved, !in.Focused:
		// A deletion, or a buffer set from elsewhere, is not a reason to
		// open; neither is the caret walking through the text.
		inst.armed = false
	}

	if inst.dismissOk {
		switch {
		case inst.dismissStart != start:
			inst.dismissOk = false
		case res.Typed != "":
			inst.dismissTyped = true
		case inst.dismissTyped:
			// The token the list was closed for has been erased.
			inst.dismissOk = false
		}
	}
	if inst.open && start != inst.openStart {
		inst.close()
	}
	inst.focused = in.Focused
	if in.Focused || inst.hovered {
		inst.unfocus = 0
	} else if inst.unfocus++; inst.unfocus > completionGraceFrames {
		inst.close()
	}

	offered := len(res.Matches) > 0 && (res.Typed != "" || res.Eager)
	switch {
	case ev.Accepted:
	case explicit:
		inst.open, inst.explicit, inst.openStart = true, true, start
		inst.dismissOk = false
	case inst.open && !inst.explicit && !offered:
		inst.close()
	case !inst.open && inst.armed && !inst.dismissOk && offered:
		inst.open, inst.explicit, inst.openStart = true, false, start
		inst.armed = false
	}

	// The selection belongs to a query: new letters, a new token or a new set
	// of candidates start it at the best match again.
	query := strconv.Itoa(start) + "\x00" + res.Typed + "\x00" + strconv.Itoa(len(res.Items))
	if query != inst.query {
		inst.query = query
		inst.sel, inst.top, inst.moved = 0, 0, false
	}
	inst.sel = max(min(inst.sel, len(res.Matches)-1), 0)
	inst.scroll()

	inst.hintShown = res.Signature != nil && in.Focused

	inst.res, inst.buffer, inst.caret, inst.have = res, in.Editor.Buffer, in.Editor.Caret, true

	if in.Editor.TabPressed && !in.Editor.TabShift {
		accept(inst.sel)
	}
	for _, k := range in.Editor.Keys {
		n := len(inst.res.Matches)
		live := inst.open && n > 0
		switch {
		case k.Code == keycodes.Space && k.Command():
		case k.Code == keycodes.Escape && escaped:
			// Used above, once.
			escaped = false
		case k.Code == keycodes.Enter && k.Mods == 0:
			switch {
			case ev.Accepted || ev.LineBreak:
				ev.Unhandled = append(ev.Unhandled, k)
			case live && inst.enterAccepts():
				accept(inst.sel)
			default:
				// Taken from the editor for a list that does not accept on
				// Enter any more: the person's line break.
				at := min(max(in.Editor.Caret, 0), len(in.Editor.Buffer))
				ev.LineBreak = true
				ev.Edit = sqlcomplete.Edit{Range: highlight.Range{Start: at, Stop: at}, Text: "\n", Caret: at + 1}
			}
		case !live:
			ev.Unhandled = append(ev.Unhandled, k)
		case k.Code == keycodes.ArrowDown:
			inst.move((inst.sel + 1) % n)
		case k.Code == keycodes.ArrowUp:
			inst.move((inst.sel + n - 1) % n)
		case k.Code == keycodes.PageDown:
			inst.move(min(inst.sel+CompletionRows, n-1))
		case k.Code == keycodes.PageUp:
			inst.move(max(inst.sel-CompletionRows, 0))
		default:
			ev.Unhandled = append(ev.Unhandled, k)
		}
	}
	return
}

func (inst *Completion) close() {
	inst.open, inst.explicit, inst.moved, inst.hidden = false, false, false, false
	inst.list.hide()
	inst.listOk = false
}

func (inst *Completion) move(sel int) {
	inst.sel, inst.moved = sel, true
	inst.scroll()
}

// scroll keeps the selected row among the ones shown.
func (inst *Completion) scroll() {
	if inst.sel < inst.top {
		inst.top = inst.sel
	}
	if inst.sel >= inst.top+CompletionRows {
		inst.top = inst.sel - CompletionRows + 1
	}
	inst.top = max(inst.top, 0)
}

// Render draws the list and the hint at the editor's caret. Call it after
// [Editor.Render] in the frame; a completion without ids draws nothing.
func (inst *Completion) Render(ed *Editor) {
	if inst.ids == nil || ed == nil {
		return
	}
	r, ok := ed.CaretRects()
	// A caret scrolled out of the editor's view has nowhere to hang a list.
	visible := ok && r.Primary.MaxY >= r.Clip.MinY && r.Primary.MinY <= r.Clip.MaxY &&
		r.Primary.MaxX >= r.Clip.MinX && r.Primary.MinX <= r.Clip.MaxX
	inst.hovered = false
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		inst.hidden = inst.open && !visible
		if inst.open && visible {
			inst.renderList(r, ed.CharWidth())
		} else {
			inst.list.hide()
			inst.listOk = false
		}
		if inst.hintShown && visible && inst.res.Signature != nil {
			inst.renderHint(r, *inst.res.Signature)
		} else {
			inst.hint.hide()
			inst.hintOk = false
		}
	}
}

// renderList draws the candidates under the caret's row, left edge at the
// start of the token being completed.
func (inst *Completion) renderList(r c.TextRectsValue, charPx float32) {
	res := inst.res
	if !inst.listOk || inst.listStart != inst.openStart || inst.listRow != r.Row {
		// Taken once per token and row: the caret moves right as the token
		// grows, and a list that followed it would slide under the eye.
		typedChars := len([]rune(res.Typed))
		inst.listX = r.Primary.MinX - float32(typedChars)*charPx
		inst.listStart, inst.listRow, inst.listOk = inst.openStart, r.Row, true
	}
	x, y := inst.listX, r.Primary.MaxY+completionDrop
	seq := inst.list.at(x, y)
	for range c.IdScope(inst.ids.PrepareStr("list")) {
		for range c.Window(inst.ids.PrepareSeq(seq), completionTitle).
			TitleBar(false).Resizable(false).Movable(false).AlwaysOnTop(true).
			DefaultPos(x, y).KeepIter() {
			c.UiSetMinWidth(completionMinWidth)
			inst.renderRows(res)
		}
	}
}

func (inst *Completion) renderRows(res sqlcomplete.Result) {
	n := len(res.Matches)
	if n == 0 {
		// Only a list the person asked for stays open with nothing in it, and
		// it owes them the reason.
		msg := res.Silent
		if msg == "" {
			msg = "nothing here matches " + strconv.Quote(res.Typed)
		}
		for rt := range c.RichTextLabel(msg) {
			rt.Small().Weak()
		}
		return
	}
	stop := min(inst.top+CompletionRows, n)
	sm := c.CurrentApplicationState.StateManager
	for row := inst.top; row < stop; row++ {
		i := res.Matches[row]
		it := res.Items[i]
		// A row is a frame that senses the click, not a button: a button
		// lays its text segments out with a gap between them, which would
		// break a name apart at every emphasised letter, where a label sets
		// them as one line of text.
		frame := c.Frame(inst.ids.PrepareSeq(uint64(i))).
			InnerMarginSides(completionRowPadX, completionRowPadX, completionRowPadY, completionRowPadY).
			CornerRadius(styletokens.RoundingSm).
			SenseClick()
		fid := frame.Id()
		resp := sm.GetResponseByIdRaw(fid)
		over := resp.HasContainsPointer() || resp.HasHovered()
		switch {
		case row == inst.sel:
			frame = frame.Fill(completionSelectedFill)
		case over:
			frame = frame.Fill(completionHoverFill)
		}
		for range frame.KeepIter() {
			// Every row as wide as the list, so the fill and the click reach
			// the right edge and the details line up there.
			c.UiSetMinWidthAvailable()
			for range c.Horizontal().KeepIter() {
				for rt := range c.RichTextLabel(completionGlyph(it.Kind)) {
					rt.Weak()
				}
				c.LabelAtoms(inst.rowAtoms(it, res.Typed)).Selectable(false).Send()
				if detail := completionDetail(it); detail != "" {
					for range c.UiWithLayout().MainDirRightToLeft().CrossAlignCenter().KeepIter() {
						for rt := range c.RichTextLabel(detail) {
							rt.Small().Weak()
						}
					}
				}
			}
		}
		if over {
			inst.hovered = true
		}
		if resp.HasPrimaryClicked() {
			inst.clicked, inst.clickOk = row, true
			// The click is applied by the next Update; make sure there is a
			// next frame to run it.
			c.RequestRepaint()
		}
	}
	if n > CompletionRows {
		for rt := range c.RichTextLabel(strconv.Itoa(inst.sel+1) + " of " + strconv.Itoa(n)) {
			rt.Small().Weak()
		}
	}
}

// rowAtoms is a candidate's name with the letters the typed text matched
// emphasised.
func (inst *Completion) rowAtoms(it sqlcomplete.Item, typed string) (a typed.RetainedFffiHolderTyped[c.AtomsS]) {
	b := c.Atoms()
	inst.pos = sqlcomplete.MatchPositions(inst.pos[:0], it.Text, typed)
	at := 0
	for p := 0; p < len(inst.pos); {
		q := p
		for q+1 < len(inst.pos) && inst.pos[q+1] == inst.pos[q]+1 {
			q++
		}
		lo, hi := inst.pos[p], inst.pos[q]+1
		if lo > at {
			b = b.BeginRichText(it.Text[at:lo]).Monospace().End()
		}
		b = b.BeginRichTextColored(completionEmphasis, color.Transparent, it.Text[lo:hi]).Monospace().Strong().End()
		at = hi
		p = q + 1
	}
	if at < len(it.Text) {
		b = b.BeginRichText(it.Text[at:]).Monospace().End()
	}
	return b.Keep()
}

// completionDetail is the row's secondary text: the candidate's type where it
// has one, what kind of thing it is otherwise, after its provisioning marks.
func completionDetail(it sqlcomplete.Item) (s string) {
	s = it.Type
	if s == "" {
		s = it.Kind.String()
	}
	if len(it.Marks) > 0 {
		s = strings.Join(it.Marks, " ") + " " + s
	}
	if r := []rune(s); len(r) > completionDetailMax {
		s = string(r[:completionDetailMax-1]) + "…"
	}
	return
}

// completionGlyph is the Phosphor glyph for a kind: an affordance's glyph
// comes from a font the client loads.
func completionGlyph(k sqlcomplete.ItemKindE) string {
	switch k {
	case sqlcomplete.ItemFunction:
		return icons.PhFunction
	case sqlcomplete.ItemKeyword:
		return icons.PhTextAa
	case sqlcomplete.ItemTable, sqlcomplete.ItemDictionary:
		return icons.PhTable
	case sqlcomplete.ItemDatabase:
		return icons.PhDatabase
	case sqlcomplete.ItemColumn, sqlcomplete.ItemField, sqlcomplete.ItemAlias:
		return icons.PhColumns
	case sqlcomplete.ItemComponentKind, sqlcomplete.ItemSection:
		return icons.PhCube
	case sqlcomplete.ItemSetting:
		return icons.PhGear
	case sqlcomplete.ItemTypeName, sqlcomplete.ItemCanonicalType:
		return icons.PhBracketsCurly
	case sqlcomplete.ItemTimeZone:
		return icons.PhClock
	case sqlcomplete.ItemParam:
		return icons.PhAt
	}
	return icons.PhTag
}

// renderHint draws the call's parameters above the caret's row, the one the
// caret is at emphasised.
func (inst *Completion) renderHint(r c.TextRectsValue, sig sqlcomplete.Signature) {
	if !inst.hintOk || inst.hintOpen != sig.Open || inst.hintRow != r.Row {
		inst.hintX = r.Primary.MinX
		inst.hintOpen, inst.hintRow, inst.hintOk = sig.Open, r.Row, true
	}
	x, y := inst.hintX, r.Primary.MinY-completionRise
	seq := inst.hint.at(x, y)
	b := c.Atoms().BeginRichText(sig.Name + "(").Monospace().Small().End()
	for i, p := range sig.Params {
		if i > 0 {
			b = b.BeginRichText(", ").Monospace().Small().Weak().End()
		}
		if i == sig.Active {
			b = b.BeginRichTextColored(completionEmphasis, color.Transparent, p).Monospace().Small().Strong().End()
		} else {
			b = b.BeginRichText(p).Monospace().Small().Weak().End()
		}
	}
	b = b.BeginRichText(")").Monospace().Small().End()
	if d := inst.res.Domain.Kind; sig.Active >= 0 && inst.res.Callee != "" && d != 0 {
		b = b.BeginRichText("   " + d.String()).Small().Weak().End()
	}
	atoms := b.Keep()
	for range c.IdScope(inst.ids.PrepareStr("hint")) {
		for range c.Window(inst.ids.PrepareSeq(seq), completionHint).
			TitleBar(false).Resizable(false).Movable(false).AlwaysOnTop(true).
			Interactable(false).DefaultPos(x, y).KeepIter() {
			c.LabelAtoms(atoms).Selectable(false).Send()
		}
	}
}

// anchorSeq is a window's place on screen and the id sequence that re-anchors
// it when the place moves: egui honours a window's default position only while
// the window has none yet, so a moved anchor is a new window.
type anchorSeq struct {
	x, y  float32
	seq   uint64
	shown bool
}

func (inst *anchorSeq) at(x float32, y float32) uint64 {
	dx, dy := x-inst.x, y-inst.y
	if !inst.shown || dx > 1 || dx < -1 || dy > 1 || dy < -1 {
		inst.seq++
		inst.x, inst.y = x, y
	}
	inst.shown = true
	return inst.seq
}

func (inst *anchorSeq) hide() { inst.shown = false }
