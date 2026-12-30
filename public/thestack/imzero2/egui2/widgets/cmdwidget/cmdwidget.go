// Package cmdwidget draws a command the person can give: an item of a menu, a
// setting a menu shows as a checked item, and a button of a toolbar. They are
// fluid widgets (ADR-0267) that differ in looks and share one rule: a command
// that does not apply is greyed and says why in its hover, in place of its
// tooltip (keelson-ux C4).
//
//	for range c.MenuButton(atomsMenuJob).KeepIter() {
//	    for range c.IdScope(ids.PrepareStr("menu-job")) {
//	        if cmdwidget.Item(ids.PrepareStr("retry"), "Retry job").Tip(tipRetry).Why(whyNoRetry).SendResp() {
//	            retry()
//	        }
//	        if cmdwidget.Check(ids.PrepareStr("follow"), "Follow the newest", follow).Tip(tipFollow).SendResp() {
//	            setFollow(!follow)
//	        }
//	    }
//	}
//
// A reason is a sentence, or "" when the command applies. Why takes several
// and shows the first that holds, so the callers list them from the most
// basic to the most particular; WhyUnless makes one from a condition.
//
// SendResp says whether the command was given in the last frame. It is false
// for a greyed command whatever that frame reported: the response is a frame
// old, and the command may have stopped applying since.
//
// A menu lists the same commands in every state, so one that does not apply
// is drawn greyed and not left out. One choice of several is a selector, and
// a place to go to in a side pane is a listrow.
package cmdwidget

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// FirstWhy is the first reason that holds, "" when none does.
func FirstWhy(whys ...string) (why string) {
	for _, why = range whys {
		if why != "" {
			return
		}
	}
	return ""
}

// WhyUnless is why, or "" when ok.
func WhyUnless(ok bool, why string) string {
	if ok {
		return ""
	}
	return why
}

// ItemFluid is a command in a menu, built by Item and drawn by SendResp.
type ItemFluid struct {
	id       c.WidgetIdCreatorI
	label    string
	shortcut string
	tip      string
	why      string
}

// Item starts a menu's command.
func Item(id c.WidgetIdCreatorI, label string) ItemFluid {
	return ItemFluid{id: id, label: label}
}

// Shortcut names the key that gives the same command, at the item's right
// edge. It is text only: the caller captures the key.
func (inst ItemFluid) Shortcut(keys string) ItemFluid { inst.shortcut = keys; return inst }

// Tip is the tooltip while the command applies.
func (inst ItemFluid) Tip(text string) ItemFluid { inst.tip = text; return inst }

// Why greys the item when one of the reasons is not "", and shows the first
// such in the hover.
func (inst ItemFluid) Why(whys ...string) ItemFluid { inst.why = FirstWhy(whys...); return inst }

// SendResp draws the item and says whether it was chosen.
func (inst ItemFluid) SendResp() (chosen bool) {
	return send(inst.why, func() bool {
		b := c.Button(inst.id, c.Atoms().Text(inst.label).Keep())
		if inst.shortcut != "" {
			b = b.ShortcutText(inst.shortcut)
		}
		if tip := FirstWhy(inst.why, inst.tip); tip != "" {
			b = b.HoverText(tip)
		}
		return b.SendResp().HasPrimaryClicked()
	})
}

// CheckFluid is an on/off setting in a menu, built by Check and drawn by
// SendResp.
type CheckFluid struct {
	id    c.WidgetIdCreatorI
	label string
	on    bool
	tip   string
	why   string
}

// Check starts a setting drawn as a checked item; on is what it is now.
func Check(id c.WidgetIdCreatorI, label string, on bool) CheckFluid {
	return CheckFluid{id: id, label: label, on: on}
}

// Tip is the tooltip while the setting applies.
func (inst CheckFluid) Tip(text string) CheckFluid { inst.tip = text; return inst }

// Why greys the setting when one of the reasons is not "", and shows the
// first such in the hover.
func (inst CheckFluid) Why(whys ...string) CheckFluid { inst.why = FirstWhy(whys...); return inst }

// SendResp draws the setting and says whether it was clicked. It changes
// nothing: the caller sets the setting, through its operation where it has
// one, and passes the new state in the next frame.
func (inst CheckFluid) SendResp() (clicked bool) {
	draw := func() bool {
		return send(inst.why, func() bool {
			// The client writes the flipped value back; on is read from the
			// caller every frame, so nobody reads this one.
			written := inst.on
			return c.Checkbox(inst.id, inst.on, inst.label).SendRespVal(&written).HasPrimaryClicked()
		})
	}
	tip := FirstWhy(inst.why, inst.tip)
	if tip == "" {
		return draw()
	}
	// Around the greyed scope and not in it: egui shows no such tooltip in a
	// disabled ui, which is where the reason is needed.
	for range c.HoverText(tip).KeepIter() {
		clicked = draw()
	}
	return
}

// ButtonFluid is a command in a toolbar or a pane, built by Button and drawn
// by SendResp.
type ButtonFluid struct {
	id    c.WidgetIdCreatorI
	label string
	kind  c.ButtonKindE
	name  string
	tip   string
	why   string
}

// Button starts a button that gives a command, of the secondary kind.
func Button(id c.WidgetIdCreatorI, label string) ButtonFluid {
	return ButtonFluid{id: id, label: label}
}

// Kind is the button's rank among those beside it (ADR-0273).
func (inst ButtonFluid) Kind(kind c.ButtonKindE) ButtonFluid { inst.kind = kind; return inst }

// AccessibleName replaces the label in the accessibility tree, for a label
// that is an icon alone.
func (inst ButtonFluid) AccessibleName(name string) ButtonFluid { inst.name = name; return inst }

// Tip is the tooltip while the command applies.
func (inst ButtonFluid) Tip(text string) ButtonFluid { inst.tip = text; return inst }

// Why greys the button when one of the reasons is not "", and shows the
// first such in the hover. A reason the person has to act on belongs beside
// the button too.
func (inst ButtonFluid) Why(whys ...string) ButtonFluid { inst.why = FirstWhy(whys...); return inst }

// SendResp draws the button and says whether it was pressed. The label stays
// on one line, and a kind without a frame at rest keeps the frame's room, so
// that neither the pointer nor a narrow row moves what is beside it.
func (inst ButtonFluid) SendResp() (pressed bool) {
	return send(inst.why, func() bool {
		b := c.Button(inst.id, c.Atoms().Text(inst.label).Keep()).Kind(inst.kind).ReserveFrame().Extend()
		if inst.name != "" {
			b = b.AccessibleName(inst.name)
		}
		if tip := FirstWhy(inst.why, inst.tip); tip != "" {
			b = b.HoverText(tip)
		}
		return b.SendResp().HasPrimaryClicked()
	})
}

// send draws a command, in a greyed scope when there is a reason to. One that
// applies stands in the caller's ui itself: a row that wraps moves a button
// to its next line, but breaks the label of one that stands in a scope.
func send(why string, draw func() (clicked bool)) (given bool) {
	if why == "" {
		return draw()
	}
	for range c.EnabledUi(false).KeepIter() {
		draw()
	}
	return false
}
