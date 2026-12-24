package configview

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

const (
	tipReveal = "Show it in this window until another variable is selected. An agent never sees it."
	tipSecret = "Its value is hidden here, and never given to an agent"
)

// row is a variable by name.
func (inst *App) row(name string) (r *varRow, ok bool) {
	for i := range inst.vars {
		if inst.vars[i].spec.Name == name {
			return &inst.vars[i], true
		}
	}
	return
}

// field is one labelled value of the page.
func field(name, value string, mono bool) {
	atoms := c.Atoms().BeginRichText(name + "  ").Weak().End()
	if mono {
		atoms = atoms.BeginRichText(value).Monospace().End()
	} else {
		atoms = atoms.Text(value)
	}
	c.LabelAtoms(atoms.Keep()).Wrap().Send()
}

// renderPage is everything about the selected variable: what it does, its
// value and where that comes from, and how to set it.
func (inst *App) renderPage() {
	if inst.revealFor != inst.selected {
		inst.revealFor, inst.reveal = inst.selected, false
	}
	r, ok := inst.row(inst.selected)
	if !ok {
		c.Label("Select a variable to read what it does, where its value comes from and how to set it.").Wrap().Send()
		return
	}
	s := &r.spec
	c.LabelAtoms(c.Atoms().BeginRichText(s.Name).Heading().End().Keep()).Wrap().Send()
	for range c.Horizontal().KeepIter() {
		badge.New(inst.ids.PrepareStr("type"), typeText(s.Type)).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
		if s.Sensitive {
			badge.New(inst.ids.PrepareStr("secret"), icons.PhLock+" Secret").Tone(badge.ToneWarning).
				Variant(badge.VariantSoft).Size(badge.SizeSm).Tooltip(tipSecret).Send()
		}
	}
	c.Label(sentence(s.Description)).Wrap().Send()

	sectionhead.New("Value").Send()
	text, withheld := shownValue(s, r.value, inst.reveal)
	if r.value == "" {
		field("In use", "none", false)
	} else {
		field("In use", text, true)
	}
	if withheld || inst.reveal {
		for range c.HoverText(tipReveal).KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("reveal"), inst.reveal, "Show what is hidden").SendRespVal(&inst.reveal)
		}
	}
	field("Comes from", sourceText(r), false)
	if r.invalid != "" {
		c.LabelAtoms(c.Atoms().BeginRichTextColored(ink(styletokens.WarningDefault.AsHex()), color.Transparent,
			icons.PhWarning+" The environment sets it to no effect: "+r.invalid+".").End().Keep()).Wrap().Send()
	}
	if def, _ := shownValue(s, s.Default, inst.reveal); def == "" {
		field("Default", "none", false)
	} else {
		field("Default", def, true)
	}
	if len(s.Allowed) > 0 {
		field("Accepts", strings.Join(s.Allowed, ", "), true)
	}

	sectionhead.New("How to set it").Send()
	c.Label("In the environment the program is started from; it takes effect at the next start. For example:").Wrap().Send()
	c.LabelAtoms(c.Atoms().BeginRichText(exampleOf(s)).Monospace().End().Keep()).Wrap().Send()
	if s.CliFlagName != "" {
		c.LabelAtoms(c.Atoms().Text("Commands that have the flag ").BeginRichText("--" + s.CliFlagName).Monospace().End().
			Text(" take it from there first.").Keep()).Wrap().Send()
	}
	if r.file != "" {
		c.LabelAtoms(c.Atoms().Text("To keep the secret out of the environment, write it to a file and name the file in ").
			BeginRichText(r.file).Monospace().End().Text(".").Keep()).Wrap().Send()
	}

	sectionhead.New("In the code").Send()
	field("Declared by", s.Origin.Package, true)
}

// sentence opens a description with a capital and ends it with a period.
// Declarations write them either way.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if first, _, _ := strings.Cut(s, " "); first == strings.ToLower(first) && !strings.ContainsAny(first, "_./=:(") {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, ")") {
		s += "."
	}
	return s
}
