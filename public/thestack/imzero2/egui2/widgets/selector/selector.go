// Package selector renders an "exactly one of N" choice bound directly to a
// Go enum value, filling the gap left by the egui2 bindings: egui's own
// enum-native helpers — `Ui::radio_value(&mut current, value, text)` and
// `Ui::selectable_value(...)`, whose whole point is to compare-and-assign an
// enum in one call — are not exposed in the IDL. Only the raw *bool-shaped
// primitives are (`RadioButton::new(checked)`, `Button::selectable(checked)`,
// `Button.Selected(bool)`), so every mutually-exclusive-choice site otherwise
// hand-rolls the same derive-checked / catch-click / assign loop.
//
// This package is that loop, written once. Like badge it is pure Go
// composition over existing FFFI2 primitives — no IDL or Rust changes — so the
// wire format is identical to the hand-written button/radio it replaces.
//
// Entry points:
//
//   - [RadioValue]   — one control bound to one value; call it standalone or in
//     your own loop. The direct analogue of egui's `radio_value`.
//   - [Segmented]    — a whole option bar over one *T, addressed through a
//     [c.WidgetIdStack] + scope key (the fsmview / kanban convention).
//   - [Dropdown]     — the same choice in one line, with its options in a list.
//
// All replicate egui's exact change-rule: a primary click assigns
// `*current = value` and reports changed only when the value actually moved
// (re-clicking the already-selected option is not a change). The bridge to
// [c.ResponseFlagsE.HasPrimaryClicked] rather than a change flag is deliberate:
// egui's RadioButton / selectable never call `mark_changed`, so `HasChanged`
// would never fire — this is the apply-side gate of ADR-0013.
//
// The [Style] knob picks the visual skin; all three are the same databinding
// underneath, so a radio group and a segmented bar differ only in looks:
//
//	selector.Segmented(ids, "granularity", &opts.granularity).
//	    Option(rowPerDBRow, "per DB row").
//	    Option(rowPerAttr, "per attribute").
//	    SendResp()
//
//	selector.RadioValue(ids.PrepareStr("theme"), &cfg.theme, themeDark).
//	    Icon(icons.IconColorMode).Text("Dark").SendResp()
//
// In a menu, one choice of several is a RadioValue per value: its dot says
// that the others go off, where the tick of a cmdwidget.Check says that the
// item is on by itself. A caller that sets the value through an operation
// binds a copy, as with a Dropdown.
package selector

import (
	"fmt"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// Style selects the visual skin. The three are interchangeable at the call
// site because they share one *bool databinding — the choice is purely visual.
type Style uint8

const (
	// StyleRadio renders egui's classic ○/● RadioButton dot. Default for
	// [RadioValue]; the natural fit for a vertical settings-style group.
	StyleRadio Style = iota
	// StyleSegmented is the segmented control, the default for [Segmented]:
	// the options sit under one outline, a hairline apart, and the selected
	// one is filled, so at rest the bar reads as one control and not as a
	// row of command buttons (ADR-0404 §SD5). Only the selected option is
	// ringed in the accent, at rest and under the pointer; an unselected one
	// shows a neutral fill only while hovered, and takes the same width at
	// rest as hovered, so hovering never moves the options after it. The
	// outline's corners follow the active theme's button radius
	// (styletokens.RoundingButton). A lone
	// [RadioValue] in this style is a framed button whose Selected state
	// fills it.
	StyleSegmented
	// StyleSelectable renders a frameless highlighted label
	// (egui `Button::selectable`) — the filter-chip / tag-picker look.
	StyleSelectable
)

// commit is the shared change-rule for both entry points, mirroring egui's
// radio_value: assign only on a click that actually moves the value, and report
// that edge. Keeping it in one place stops the single and group paths drifting.
func commit[T comparable](current *T, value T, clicked bool) (changed bool) {
	if clicked && *current != value {
		*current = value
		return true
	}
	return false
}

// sendGreyable draws one control, greyed when why is not "", with why or else
// tip in its hover, and says whether it was clicked while it applied.
func sendGreyable(tip string, why string, draw func() (clicked bool)) (clicked bool) {
	body := func() {
		if why == "" {
			clicked = draw()
			return
		}
		for range c.EnabledUi(false).KeepIter() {
			draw()
		}
	}
	text := cmdwidget.FirstWhy(why, tip)
	if text == "" {
		body()
		return
	}
	// Around the greyed scope: egui shows no such tooltip in a disabled ui,
	// which is where the reason is needed.
	for range c.HoverText(text).KeepIter() {
		body()
	}
	return
}

// segmentHoverFill is a hovered unselected segment's fill: the neutral
// background that stands furthest from the panel, the surface in the dark
// theme and the faint ground in the light one. The selected segment's fill
// is the selection's accent tint, which the light theme also uses for a
// hovered control, so a hovered segment does not borrow it.
func segmentHoverFill() color.Color {
	if styletokens.ActiveTheme() == styletokens.ThemeFresh {
		return color.Hex(styletokens.NeutralBgFaint.AsHex())
	}
	return color.Hex(styletokens.NeutralBgSurface.AsHex())
}

// renderControl draws one selectable control in the given style and returns
// whether it was primary-clicked this frame. It never mutates state — the
// caller owns the compare/assign via [commit] so both entry points share one
// rule. A non-empty tooltip wraps the single control in a HoverText scope;
// that is safe here precisely because a control is one widget (HoverText
// silently drops all but the first child of a multi-widget body).
//
// joined draws a [StyleSegmented] option as one segment of a joined bar
// (ADR-0404 §SD5); the bar's outline is drawn by the caller. The selected
// segment is filled and ringed in the accent, at rest and under the pointer.
// The others are ghost buttons: no frame at rest and, hovered, a neutral fill
// without the accent ring (segmentHoverFill), so a hovered segment is never
// taken for the selected one in either theme. Each unselected segment
// reserves the frame it draws when hovered (ButtonFluid.ReserveFrame), so
// hovering one does not move the segments after it.
func renderControl(id c.WidgetIdCreatorI, style Style, frameless, joined, checked bool, label, icon, tooltip string) (clicked bool) {
	text := label
	if icon != "" {
		// U+00A0 NBSP keeps the glyph and label on one line, as badge does.
		text = icon + " " + label
	}
	render := func() {
		switch style {
		case StyleSegmented:
			b := c.Button(id, c.Atoms().Text(text).Keep()).Selected(checked)
			if joined {
				if checked {
					// The tertiary kind's ring is the accent in both themes:
					// the dark theme's selection fill alone is close to the
					// panel, and a selected segment read as one at rest.
					b = b.Kind(c.ButtonKindTertiary)
				} else {
					b = b.Kind(c.ButtonKindGhost).ReserveFrame().Fill(segmentHoverFill())
				}
			}
			if frameless {
				// Frame(false) drops the button chrome — the borderless
				// segment used in ComboBox popups, where what is selected is
				// said by the popup rather than by the row.
				//
				// It ALSO drops the selected fill, since that fill IS the
				// frame: a bar of these renders its checked and unchecked
				// options identically. Only combine the two where something
				// else states the selection — a standalone options bar wants
				// StyleSelectable, which is frameless AND highlights.
				b = b.Frame(false)
			}
			clicked = b.SendResp().HasPrimaryClicked()
		case StyleSelectable:
			clicked = c.SelectableLabel(id, checked, text).
				SendResp().HasPrimaryClicked()
		default: // StyleRadio
			// egui's RadioButton has no plain SendResp; SendRespVal wants a
			// *bool sink. We recompute `checked` from the source of truth every
			// frame, so the written-back value is unread — a throwaway per the
			// standard-widgets demo pattern.
			var sink bool
			clicked = c.RadioButton(id, c.Atoms().Text(text).Keep(), checked).
				SendRespVal(&sink).HasPrimaryClicked()
		}
	}
	if tooltip != "" {
		for range c.HoverText(tooltip).KeepIter() {
			render()
		}
	} else {
		render()
	}
	return
}

// -----------------------------------------------------------------------------
// RadioValue — a single control bound to one value (egui radio_value analogue)
// -----------------------------------------------------------------------------

// ValueFluid is the chained builder for one selectable control. Zero value is
// not valid; always start from [RadioValue].
type ValueFluid[T comparable] struct {
	id      c.WidgetIdCreatorI
	current *T
	value   T
	label   string
	icon    string
	tooltip string
	why     string
	style   Style
}

// RadioValue binds one control to one enum value. It takes any
// [c.WidgetIdCreatorI] — like badge — because it is a single widget:
// `ids.PrepareStr("x")`, `ids.PrepareSeq(i)` inside a loop, or an absolute id.
// The control shows selected when `*current == value` and, on a primary click,
// assigns `*current = value`. Defaults to [StyleRadio].
func RadioValue[T comparable](id c.WidgetIdCreatorI, current *T, value T) ValueFluid[T] {
	return ValueFluid[T]{id: id, current: current, value: value, style: StyleRadio}
}

// Text sets the label shown beside the control.
func (inst ValueFluid[T]) Text(label string) ValueFluid[T] { inst.label = label; return inst }

// Icon prefixes the label with a glyph (typically an `icons.IconXxx` rune),
// joined by a non-breaking space so it never wraps off the control.
func (inst ValueFluid[T]) Icon(glyph string) ValueFluid[T] { inst.icon = glyph; return inst }

// Tooltip shows the given string on hover. Empty is a no-op.
func (inst ValueFluid[T]) Tooltip(text string) ValueFluid[T] { inst.tooltip = text; return inst }

// Why greys the control when one of the reasons is not "", and shows the first
// such in the hover, in place of the tooltip.
func (inst ValueFluid[T]) Why(whys ...string) ValueFluid[T] {
	inst.why = cmdwidget.FirstWhy(whys...)
	return inst
}

// Style overrides the visual skin (default [StyleRadio]).
func (inst ValueFluid[T]) Style(s Style) ValueFluid[T] { inst.style = s; return inst }

// SendResp renders the control and returns true only on the frame a click moves
// the selection to this value (re-clicking the current value is not a change),
// so callers can gate a requery or other side effect on the edge. A click that
// arrives after the control was greyed is dropped.
func (inst ValueFluid[T]) SendResp() (changed bool) {
	clicked := sendGreyable(inst.tooltip, inst.why, func() bool {
		return renderControl(inst.id, inst.style, false, false, *inst.current == inst.value,
			inst.label, inst.icon, "")
	})
	return commit(inst.current, inst.value, clicked)
}

// Send renders the control and discards the change edge — for callers that read
// `*current` next frame rather than reacting to the edge.
func (inst ValueFluid[T]) Send() { _ = inst.SendResp() }

// -----------------------------------------------------------------------------
// Segmented — an option bar over one *T (loops RadioValue, scopes child ids)
// -----------------------------------------------------------------------------

type option[T comparable] struct {
	value   T
	key     string // what the option's id is derived from
	label   string
	icon    string
	tooltip string
}

// GroupFluid is the chained builder for an option bar. Zero value is not valid;
// always start from [Segmented].
type GroupFluid[T comparable] struct {
	ids       *c.WidgetIdStack
	scopeKey  string // id scope name
	current   *T
	opts      []option[T]
	style     Style
	vertical  bool
	inline    bool
	frameless bool
	gap       float32
}

// Segmented builds an exclusive option bar bound to `current`. Unlike
// [RadioValue] it takes the concrete `*c.WidgetIdStack` plus a `scopeKey`
// (the fsmview / kanban multi-child convention): the bar renders N children,
// so it needs to prepare the stack once per option, and the scope namespaces
// those ids so two bars on the same stack cannot collide. Defaults to
// [StyleSegmented]; add [GroupFluid.Vertical] + [GroupFluid.Style] with
// [StyleRadio] for a settings-style radio list.
func Segmented[T comparable](ids *c.WidgetIdStack, scopeKey string, current *T) GroupFluid[T] {
	return GroupFluid[T]{ids: ids, scopeKey: scopeKey, current: current, style: StyleSegmented}
}

// Option appends a choice. Order is render order.
//
// The option's id is derived from its value, not its place: a click is read
// back a frame after it was made, and a bar whose options change in between
// (an option that comes and goes, options from data) would otherwise commit
// whichever option then stands where the click was. See [GroupFluid.OptionKeyed]
// for a value whose spelling is not a good key.
func (inst GroupFluid[T]) Option(value T, label string) GroupFluid[T] {
	inst.opts = append(inst.opts, option[T]{value: value, key: valueKey(value), label: label})
	return inst
}

// OptionIcon appends a choice with a leading glyph and an optional hover
// tooltip (pass "" for none). Its id is derived as [GroupFluid.Option]'s.
func (inst GroupFluid[T]) OptionIcon(value T, icon, label, tooltip string) GroupFluid[T] {
	inst.opts = append(inst.opts, option[T]{value: value, key: valueKey(value), label: label, icon: icon, tooltip: tooltip})
	return inst
}

// OptionKeyed appends a choice whose id is derived from key rather than from
// the value's spelling: for a value that spells differently from frame to
// frame (a pointer, a struct holding one) or one that is expensive to spell.
// Keys must be distinct within the bar.
func (inst GroupFluid[T]) OptionKeyed(value T, key string, label string) GroupFluid[T] {
	inst.opts = append(inst.opts, option[T]{value: value, key: key, label: label})
	return inst
}

// valueKey spells v as an option key: Go syntax (%#v), so a named type's
// String method, which two values may share, does not decide it.
func valueKey[T comparable](v T) string {
	switch x := any(v).(type) {
	case string:
		return strconv.Quote(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case bool:
		return strconv.FormatBool(x)
	}
	return fmt.Sprintf("%#v", v)
}

// Style overrides the visual skin (default [StyleSegmented]).
func (inst GroupFluid[T]) Style(s Style) GroupFluid[T] { inst.style = s; return inst }

// Vertical stacks the options top-to-bottom instead of left-to-right — the
// settings-style layout, usually paired with [StyleRadio]. A vertical
// [StyleSegmented] bar is one column of segments under one outline.
func (inst GroupFluid[T]) Vertical() GroupFluid[T] { inst.vertical = true; return inst }

// Inline emits the options straight into the caller's existing layout instead
// of opening the bar's own HorizontalTop. Use it when the bar shares a row with
// other widgets (a label, a gap, sibling checkboxes) and the nested-horizontal
// vertical offset would misalign them. The id scope is still opened, so two
// inline bars on one stack stay collision-free. When set, [GroupFluid.Vertical]
// is ignored — orientation is then the caller's layout. An inline
// [StyleSegmented] bar still draws its outline: the outline is one block in
// the caller's row, and the segments inside it follow the caller's
// orientation.
func (inst GroupFluid[T]) Inline() GroupFluid[T] { inst.inline = true; return inst }

// Gap inserts px logical points of space between adjacent options (never before
// the first or after the last) — matches the AddSpace(GapInline(density)) that
// hand-rolled tab bars put between segments. Zero (the default) packs them flush.
// In a [StyleSegmented] bar the space falls inside the shared outline, on
// top of the hairline the bar keeps between segments: the bar stays one
// control with its segments set further apart.
func (inst GroupFluid[T]) Gap(px float32) GroupFluid[T] { inst.gap = px; return inst }

// Frameless drops the button chrome on [StyleSegmented] (renders each segment
// with Frame(false)); it is a no-op for [StyleSelectable] (already frameless)
// and [StyleRadio].
//
// It also drops the SELECTED STATE, because [StyleSegmented] shows selection by
// filling the segment and the fill is the frame — a frameless segmented bar
// draws its checked and unchecked options identically. That is tolerable inside
// a ComboBox popup, where the popup says what is selected, and wrong for a
// standalone options bar.
//
// Reach for [StyleSelectable] instead: it is frameless too, and highlights the
// selected option. Four `play` panels reached here first and rendered
// unreadable bars until a pair of screenshots differing only in one toggle came
// back pixel-identical.
//
// A frameless bar draws no shared outline either (ADR-0404 SD5) and keeps
// egui's item spacing between its options: a plain row of borderless
// buttons.
func (inst GroupFluid[T]) Frameless() GroupFluid[T] { inst.frameless = true; return inst }

// SendResp lays out the bar and returns true on the frame a click moves the
// selection. The bar renders under one IdScope keyed by scopeKey.
func (inst GroupFluid[T]) SendResp() (changed bool) {
	withLayout := func() {
		switch {
		case inst.joined():
			changed = inst.renderJoined()
		case inst.inline:
			// Caller owns the surrounding layout row; emit options into it.
			changed = inst.renderOptions()
		case inst.vertical:
			for range c.Vertical().KeepIter() {
				changed = inst.renderOptions()
			}
		default:
			for range c.HorizontalTop().KeepIter() {
				changed = inst.renderOptions()
			}
		}
	}
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		withLayout()
	}
	return
}

// joined reports whether the bar takes the joined segmented look: the
// segmented style with its frames on.
func (inst GroupFluid[T]) joined() bool {
	return inst.style == StyleSegmented && !inst.frameless
}

// renderJoined draws a segmented bar as one control (ADR-0404 §SD5, §SD8):
// one outline in the border token around the segments. Two things follow the
// theme the bar is drawn in. The outline's radius is the theme's button
// radius plus the inset, so its corners are concentric with a selected
// segment's. And the segments sit PaddingHair apart and as far inside the
// line, which is at least the lift a hovered control grows by in the light
// theme: a hovered or selected segment never touches its neighbour or the
// outline. The frame pushes its id, so the options' ids sit under it.
func (inst GroupFluid[T]) renderJoined() (changed bool) {
	inset := styletokens.PaddingHair(styletokens.ActiveDensity())
	flush := func() {
		c.UiSetItemSpacing(inset, inset)
		if !inst.vertical {
			// The outline comes off the segments, so the bar is as high as
			// the button or the drop-down beside it.
			c.UiLowerControls(inset + styletokens.StrokeHair)
		}
		changed = inst.renderOptions()
	}
	for range c.Frame(inst.ids.PrepareStr("outline")).
		Stroke(styletokens.StrokeHair, color.Hex(styletokens.NeutralBorderDefault.AsHex())).
		CornerRadius(styletokens.RoundingButton() + inset).
		InnerMargin(inset).
		OnLine().
		KeepIter() {
		switch {
		case inst.inline:
			// The frame's content takes the caller's orientation.
			flush()
		case inst.vertical:
			for range c.Vertical().KeepIter() {
				flush()
			}
		default:
			for range c.HorizontalTop().KeepIter() {
				flush()
			}
		}
	}
	return
}

// renderOptions draws every option once, gap-separated, and reports whether any
// click moved the selection. At most one option can be clicked per frame, so
// the running OR yields that option's change edge.
func (inst GroupFluid[T]) renderOptions() (changed bool) {
	joined := inst.joined()
	for i := range inst.opts {
		if i > 0 && inst.gap > 0 {
			c.AddSpace(inst.gap)
		}
		o := inst.opts[i]
		clicked := renderControl(inst.idFor(i), inst.style, inst.frameless, joined,
			*inst.current == o.value, o.label, o.icon, o.tooltip)
		if commit(inst.current, o.value, clicked) {
			changed = true
		}
	}
	return
}

// idFor is option i's id under the pushed scope.
func (inst GroupFluid[T]) idFor(i int) c.WidgetIdCreatorI {
	return optionId(inst.ids, i, func(j int) string { return inst.opts[j].key })
}

// optionId derives option i's id from its key. A key offered twice keeps its
// place as a tie-break, so the two options still read separate clicks; those
// two, and only they, are identified by place.
func optionId(ids *c.WidgetIdStack, i int, keyAt func(j int) string) c.WidgetIdCreatorI {
	key := keyAt(i)
	for j := range i {
		if keyAt(j) == key {
			return ids.PrepareSeq(uint64(i))
		}
	}
	return ids.PrepareStr(key)
}

// Send lays out the bar and discards the change edge.
func (inst GroupFluid[T]) Send() { _ = inst.SendResp() }
