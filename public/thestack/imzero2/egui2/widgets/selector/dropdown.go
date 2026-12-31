package selector

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

// DropdownFluid is the chained builder for a dropdown. Zero value is not
// valid; always start from [Dropdown].
type DropdownFluid[T comparable] struct {
	ids         *c.WidgetIdStack
	scopeKey    string
	current     *T
	opts        []dropdownOption[T]
	placeholder string
	closed      string
	caption     string
	name        string
	tip         string
	why         string
	width       float32
	truncate    bool
}

type dropdownOption[T comparable] struct {
	option[T]
	why string
}

// Dropdown builds an exclusive choice that takes one line and opens a list:
// for more options than a [Segmented] bar has room for, or options from data.
// It binds to current as Segmented does, and derives its ids the same way.
//
//	if selector.Dropdown(ids, "level", &level).
//	    AccessibleName("Level").
//	    Options(levels, floorLabel).
//	    Tip(tipLevel).
//	    SendResp() {
//	    requery()
//	}
//
// The closed box shows the label of the current option, and the list fills
// its row. A caller that sets the value through an operation binds a copy:
//
//	next := inst.level
//	if selector.Dropdown(ids, "level", &next)…SendResp() {
//	    inst.setLevel(next)
//	}
//
// A list of things to do is a menu ([cmdwidget.Item]) and not a dropdown.
func Dropdown[T comparable](ids *c.WidgetIdStack, scopeKey string, current *T) DropdownFluid[T] {
	return DropdownFluid[T]{ids: ids, scopeKey: scopeKey, current: current}
}

func (inst DropdownFluid[T]) add(o option[T], why string) DropdownFluid[T] {
	inst.opts = append(inst.opts, dropdownOption[T]{option: o, why: why})
	return inst
}

// Option appends a choice. Order is the list's order, and the option's id
// follows its value, not its place (see [GroupFluid.Option]).
func (inst DropdownFluid[T]) Option(value T, label string) DropdownFluid[T] {
	return inst.OptionTip(value, label, "")
}

// OptionTip appends a choice with a tooltip; "" is none.
func (inst DropdownFluid[T]) OptionTip(value T, label string, tip string) DropdownFluid[T] {
	return inst.add(option[T]{value: value, key: valueKey(value), label: label, tooltip: tip}, "")
}

// OptionWhy appends a choice that is greyed while why is not "", and then
// shows why in its hover.
func (inst DropdownFluid[T]) OptionWhy(value T, label string, why string) DropdownFluid[T] {
	return inst.add(option[T]{value: value, key: valueKey(value), label: label}, why)
}

// OptionKeyed appends a choice whose id is derived from key (see
// [GroupFluid.OptionKeyed]).
func (inst DropdownFluid[T]) OptionKeyed(value T, key string, label string) DropdownFluid[T] {
	return inst.add(option[T]{value: value, key: key, label: label}, "")
}

// Options appends one choice per value, labelled by label.
func (inst DropdownFluid[T]) Options(values []T, label func(value T) string) DropdownFluid[T] {
	for _, v := range values {
		inst = inst.Option(v, label(v))
	}
	return inst
}

// Placeholder is what the closed box shows while the current value is none of
// the options.
func (inst DropdownFluid[T]) Placeholder(text string) DropdownFluid[T] {
	inst.placeholder = text
	return inst
}

// ClosedText replaces the current option's label in the closed box, for one that
// reads differently there ("50 / page" for "50"). Empty is a no-op.
func (inst DropdownFluid[T]) ClosedText(text string) DropdownFluid[T] {
	inst.closed = text
	return inst
}

// Caption draws a text after the box, and names the box unless
// [DropdownFluid.AccessibleName] does. A text before the box is the caller's.
func (inst DropdownFluid[T]) Caption(text string) DropdownFluid[T] { inst.caption = text; return inst }

// AccessibleName names the box in the accessibility tree. What it shows is
// its value there, so without a name a scene or an agent has only that to
// find it by.
func (inst DropdownFluid[T]) AccessibleName(name string) DropdownFluid[T] {
	inst.name = name
	return inst
}

// Tip is the tooltip of the closed box while the choice applies.
func (inst DropdownFluid[T]) Tip(text string) DropdownFluid[T] { inst.tip = text; return inst }

// Why greys the box when one of the reasons is not "", and shows the first
// such in the hover.
func (inst DropdownFluid[T]) Why(whys ...string) DropdownFluid[T] {
	inst.why = cmdwidget.FirstWhy(whys...)
	return inst
}

// Width is the closed box's least width. Zero (the default) is the theme's.
func (inst DropdownFluid[T]) Width(px float32) DropdownFluid[T] { inst.width = px; return inst }

// Truncate cuts a closed text that is wider than the room there is; the list
// shows it whole.
func (inst DropdownFluid[T]) Truncate() DropdownFluid[T] { inst.truncate = true; return inst }

// SendResp draws the dropdown and returns true on the frame a click moves the
// selection. A click that arrives after the box or the option was greyed is
// dropped.
func (inst DropdownFluid[T]) SendResp() (changed bool) {
	draw := func() {
		if inst.why == "" {
			changed = inst.renderBox()
			return
		}
		for range c.EnabledUi(false).KeepIter() {
			inst.renderBox()
		}
	}
	tip := cmdwidget.FirstWhy(inst.why, inst.tip)
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		if tip == "" {
			draw()
			continue
		}
		// Around the greyed scope: egui shows no such tooltip in a disabled
		// ui, which is where the reason is needed.
		for range c.HoverText(tip).KeepIter() {
			draw()
		}
	}
	return
}

// Send draws the dropdown and discards the change edge.
func (inst DropdownFluid[T]) Send() { _ = inst.SendResp() }

// shownText is what the closed box shows.
func (inst DropdownFluid[T]) shownText() string {
	if inst.closed != "" {
		return inst.closed
	}
	for i := range inst.opts {
		if inst.opts[i].value == *inst.current {
			return inst.opts[i].label
		}
	}
	return inst.placeholder
}

func (inst DropdownFluid[T]) renderBox() (changed bool) {
	box := c.ComboBox(inst.ids.PrepareStr("box"),
		c.WidgetText().Text(inst.caption).Keep(), c.WidgetText().Text(inst.shownText()).Keep())
	if name := cmdwidget.FirstWhy(inst.name, inst.caption); name != "" {
		box = box.AccessibleName(name)
	}
	if inst.width > 0 {
		box = box.Width(inst.width)
	}
	if inst.truncate {
		box = box.Truncate()
	}
	picked := -1
	for range box.KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("options")) {
			for i := range inst.opts {
				if inst.renderOption(i) {
					picked = i
				}
			}
		}
	}
	if inst.why != "" || picked < 0 {
		return false
	}
	return commit(inst.current, inst.opts[picked].value, true)
}

// renderOption draws one row of the list and says whether it was clicked. The
// current option is marked by its fill, which a frameless button has not.
func (inst DropdownFluid[T]) renderOption(i int) (clicked bool) {
	o := inst.opts[i]
	draw := func() bool {
		return renderControl(inst.idFor(i), StyleSelectable, false, false, *inst.current == o.value, o.label, o.icon, "")
	}
	greyed := func() {
		if o.why == "" {
			clicked = draw()
			return
		}
		for range c.EnabledUi(false).KeepIter() {
			draw()
		}
	}
	tip := cmdwidget.FirstWhy(o.why, o.tooltip)
	if tip == "" {
		greyed()
		return
	}
	for range c.HoverText(tip).KeepIter() {
		greyed()
	}
	return
}

// idFor is option i's id under the list's scope.
func (inst DropdownFluid[T]) idFor(i int) c.WidgetIdCreatorI {
	return optionId(inst.ids, i, func(j int) string { return inst.opts[j].key })
}
