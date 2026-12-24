package problemview

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/errorview"
)

const (
	popupDefaultW float32 = 520
	popupDefaultH float32 = 320
	popupMaxH     float32 = 480
	itemsMaxH     float32 = 160
)

// Render draws the list: every record of Input.Problems, or those about
// Input.Anchor when it is set, in the snapshot's order. An empty board says so in one line, unless HideEmpty.
func Render(in Input) (res Result) {
	if in.Ids == nil {
		return
	}
	if in.Anchor != "" {
		in.Problems = in.Problems.Anchored(in.Anchor)
	}
	for range c.IdScope(in.Ids.PrepareStr(in.scopeKey())) {
		res = in.list()
	}
	return
}

// RenderChip draws the status row's entry: the most severe record and how
// many more there are, and the floating list while it is open; Input.Note
// follows when it is newer than every record. An empty board draws the note
// alone, or nothing and reports Drawn false.
func RenderChip(in Input) (res Result) {
	if in.Ids == nil || in.Problems.Empty() {
		if in.State != nil {
			in.State.Open = false
		}
		if in.Ids != nil && in.Note != "" {
			// One line, the whole on hover: the chip sits in a status row,
			// where a wrapping label would take the row's width from what
			// follows it.
			c.Label(in.Note).Truncate().Send()
			res.Drawn = true
		}
		return
	}
	worst, _ := in.Problems.Worst()
	for range c.IdScope(in.Ids.PrepareStr(in.scopeKey())) {
		for range c.Horizontal().KeepIter() {
			in.toggle(severityLabel(worst.Severity), worst.Severity, "Show every problem of this window")
			// A named control opens the list too, so a scene, an agent and a
			// keyboard reach it: the badge is a label to them. It stands
			// before the message, which is cut to the room that is left: a
			// cut label takes all of it, and a control after one is laid out
			// past the pane's edge and widens what the pane reports.
			more := "Details"
			if n := len(in.Problems.Entries) - 1; n > 0 {
				more = "And " + strconv.Itoa(n) + " more"
			}
			if c.Button(in.Ids.PrepareStr("more"), c.Atoms().Text(more).Keep()).Kind(c.ButtonKindGhost).Small().SendResp().HasPrimaryClicked() && in.State != nil {
				in.State.Open = !in.State.Open
			}
			if in.Note != "" && in.NoteAt.After(in.Problems.Newest()) {
				// What the person did since the last record still reads.
				c.LabelAtoms(c.Atoms().Text(worst.Message).BeginRichText(" · " + in.Note).Weak().End().Keep()).Truncate().Send()
			} else {
				c.Label(worst.Message).Truncate().Send()
			}
		}
		res = in.popup()
		res.Drawn = true
	}
	return
}

// RenderBadge draws a pane's count: the records about Input.Anchor as one
// chip in the worst one's tone, their messages on hover; a click opens them.
// No record draws nothing and reports Drawn false.
func RenderBadge(in Input) (res Result) {
	in.Problems = in.Problems.Anchored(in.Anchor)
	if in.Ids == nil || in.Problems.Empty() {
		if in.State != nil {
			in.State.Open = false
		}
		return
	}
	worst, _ := in.Problems.Worst()
	var tip strings.Builder
	for i, e := range in.Problems.Entries {
		if i > 0 {
			tip.WriteString("\n")
		}
		tip.WriteString(e.Severity.Word() + ": " + e.Message)
	}
	for range c.IdScope(in.Ids.PrepareStr(in.scopeKey())) {
		in.toggle(IconOf(worst.Severity)+" "+strconv.Itoa(len(in.Problems.Entries)), worst.Severity, tip.String())
		res = in.popup()
		res.Drawn = true
	}
	return
}

// severityLabel is a severity as the chip says it: its icon and its word.
func severityLabel(s problems.SeverityE) string {
	return IconOf(s) + " " + s.Word()
}

// toggle is the clickable chip that opens and closes the floating window.
func (in Input) toggle(label string, s problems.SeverityE, tip string) {
	clicked := badge.New(in.Ids.PrepareStr("chip"), label).
		Tone(ToneOf(s)).
		Variant(badge.VariantSoft).
		Strong().
		Tooltip(tip).
		SendResp().HasPrimaryClicked()
	if clicked && in.State != nil {
		in.State.Open = !in.State.Open
	}
}

// popup draws the floating list while State.Open holds.
func (in Input) popup() (res Result) {
	if in.State == nil || !in.State.Open {
		return
	}
	title := in.title() + " · " + strconv.Itoa(len(in.Problems.Entries))
	// The one absolute id the part owns, derived from its scope (ADR-0267
	// W6).
	win := c.Window(c.MakeAbsoluteIdHighEntropy(in.Ids.PrepareStr("window").Derive()), c.WidgetText().Text(title).Keep()).
		DefaultOpen(true).
		Resizable(true).
		Collapsible(false).
		DefaultSize(popupDefaultW, popupDefaultH).
		MinWidth(320)
	bindId := win.Id()
	win = win.OpenBound(bindId)
	c.CurrentApplicationState.StateManager.AddR10Databinding(bindId, &in.State.Open)
	for range win.KeepIter() {
		in.MaxHeight = popupMaxH
		res = in.list()
	}
	return
}

// list draws the records; the caller has opened the scope.
func (in Input) list() (res Result) {
	res.Drawn = true
	if in.Problems.Empty() {
		if !in.HideEmpty {
			c.LabelAtoms(c.Atoms().BeginRichText("Nothing is wrong here.").Weak().End().Keep()).Send()
		} else {
			res.Drawn = false
		}
		return
	}
	body := func() {
		d := styletokens.ActiveDensity()
		for i, e := range in.Problems.Entries {
			if i > 0 {
				c.AddSpace(styletokens.GapInline(d))
			}
			for range c.IdScope(in.Ids.PrepareSeq(e.Id)) {
				in.row(e, d, &res)
			}
		}
	}
	if in.MaxHeight > 0 {
		for range c.ScrollArea().Vscroll(true).MaxHeight(in.MaxHeight).AutoShrink(false, true).KeepIter() {
			body()
		}
		return
	}
	body()
	return
}

// row draws one record behind a bar in its tone.
func (in Input) row(e problems.Entry, d styletokens.DensityE, res *Result) {
	tone := ToneOf(e.Severity)
	bar := styletokens.StrokeStrong
	fg := color.Hex(tone.Strong().AsHex())
	for range c.Frame(in.Ids.PrepareStr("frame")).
		EdgeBarLeft(bar, color.Hex(tone.Fill().AsHex())).
		InnerMarginSides(bar+styletokens.PaddingDefault(d), 0, styletokens.StrokeHair, styletokens.StrokeHair).
		KeepIter() {
		c.LabelAtoms(c.Atoms().
			BeginRichTextColored(fg, color.Transparent, severityLabel(e.Severity)+": ").Strong().End().
			Text(e.Message).Keep()).Wrap().Send()
		if meta := metaLine(e); meta != "" {
			c.LabelAtoms(c.Atoms().BeginRichText(meta).Small().Weak().End().Keep()).Wrap().Send()
		}
		if e.CauseText != "" && e.CauseText != e.Message {
			// The verbatim text, once, under the plain sentence (N5).
			c.LabelAtoms(c.Atoms().BeginRichText(e.CauseText).Monospace().Small().End().Keep()).Wrap().Send()
		}
		if len(e.Items) > 0 {
			// The affected things, folded and scrolled within a bound, so a
			// long list does not push the window out.
			title := strconv.Itoa(len(e.Items)) + " listed"
			for range c.CollapsingHeader(in.Ids.PrepareStr("items"), c.WidgetText().Text(title).Keep()).KeepIter() {
				for range c.ScrollArea().Vscroll(true).MaxHeight(itemsMaxH).AutoShrink(false, true).KeepIter() {
					for i, it := range e.Items {
						for range c.IdScope(in.Ids.PrepareSeq(uint64(i))) {
							c.LabelAtoms(c.Atoms().BeginRichText(it).Small().End().Keep()).Wrap().Send()
						}
					}
				}
			}
		}
		if cap := in.State.captured(e, in.Problems.Version); !cap.IsEmpty() {
			chain := cap.Chain()
			if hasDetail(chain) {
				errorview.Render(errorview.Input{Ids: in.Ids, ScopeKey: "cause", Chain: chain, StartCollapsed: true})
			}
		}
		hasAction := !e.Action.IsZero()
		dismissible := e.Life == problems.LifeEvent
		if hasAction || dismissible {
			for range c.Horizontal().KeepIter() {
				if hasAction {
					label := e.Action.Label
					if label == "" {
						label = e.Action.Op
					}
					if c.Button(in.Ids.PrepareStr("action"), c.Atoms().Text(label).Keep()).Kind(c.ButtonKindSecondary).SendResp().HasPrimaryClicked() {
						res.Invoked, res.Action, res.ActionId = true, e.Action, e.Id
					}
				}
				if dismissible {
					if c.Button(in.Ids.PrepareStr("dismiss"), c.Atoms().Text(icons.IconClose+" Dismiss").Keep()).Kind(c.ButtonKindGhost).SendResp().HasPrimaryClicked() {
						res.Dismiss = e.Id
					}
				}
			}
		}
	}
}

// metaLine is what is known about a record beside its message: where, from
// which source, how often, since when.
func metaLine(e problems.Entry) string {
	parts := make([]string, 0, 5)
	if e.Anchor != "" {
		parts = append(parts, e.Anchor)
	}
	parts = append(parts, e.Source)
	for _, v := range e.Values {
		parts = append(parts, v.Key+" "+v.Value)
	}
	if e.Count > 1 {
		parts = append(parts, strconv.FormatUint(uint64(e.Count), 10)+" times, last "+e.Last.Format("15:04:05"))
	} else if !e.First.IsZero() {
		parts = append(parts, "since "+e.First.Format("15:04:05"))
	}
	return strings.Join(parts, " · ")
}

// hasDetail reports whether a chain says more than its one line: frames, or
// more than one fact. A plain error's chain is its message alone, which the
// row already shows.
func hasDetail(chain errorview.Context) bool {
	facts := 0
	for _, s := range chain.Streams {
		for _, f := range s.Facts {
			facts++
			if f.Source != "" || len(f.Data) > 0 {
				return true
			}
		}
	}
	return facts > 1
}
