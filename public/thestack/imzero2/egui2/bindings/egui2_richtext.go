package bindings

import (
	"iter"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// RichTextScope is a typed wrapper around AtomsFluid that restricts the
// available methods to only those valid inside a RichText/EndRichText pair.
// Use AtomsFluid.BeginRichText(text) to enter this scope and .End() to exit.
type RichTextScope struct{ a AtomsFluid }

// BeginRichText starts a rich text segment. Chain style methods, then call .End().
//
// This is the only public way to open a rich-text segment: the raw sub-protocol
// methods (richText/richTextColored/endRichText and the style methods) are
// unexported on AtomsFluid (see egui2_definition_d_evaluated.go), so an
// unbalanced chain like Atoms().RichTextColored(...).Text(...) no longer
// compiles — the balancing endRichText is issued by RichTextScope.End().
func (inst AtomsFluid) BeginRichText(text string) RichTextScope {
	return RichTextScope{a: inst.richText(text)}
}

// BeginRichTextColored starts a colored rich text segment.
func (inst AtomsFluid) BeginRichTextColored(cl, bk color.Color, text string) RichTextScope {
	return RichTextScope{a: inst.richTextColored(text, cl, bk)}
}

// Strong applies egui's strong text colour to the rich-text segment (for bold
// weight use Bold). Style methods on RichTextScope each return RichTextScope
// for chaining.
func (inst RichTextScope) Strong() RichTextScope { return RichTextScope{a: inst.a.strong()} }

// Bold sets the segment in the host's bold face. Strong is a colour (egui's
// strong text colour); Bold is a weight, and a host without a bold face
// shows it at regular weight.
func (inst RichTextScope) Bold() RichTextScope      { return RichTextScope{a: inst.a.bold()} }
func (inst RichTextScope) Weak() RichTextScope      { return RichTextScope{a: inst.a.weak()} }
func (inst RichTextScope) Italics() RichTextScope   { return RichTextScope{a: inst.a.italics()} }
func (inst RichTextScope) Underline() RichTextScope { return RichTextScope{a: inst.a.underline()} }
func (inst RichTextScope) Strikethrough() RichTextScope {
	return RichTextScope{a: inst.a.strikethrough()}
}
func (inst RichTextScope) Code() RichTextScope           { return RichTextScope{a: inst.a.code()} }
func (inst RichTextScope) Monospace() RichTextScope      { return RichTextScope{a: inst.a.monospace()} }
func (inst RichTextScope) Heading() RichTextScope        { return RichTextScope{a: inst.a.heading()} }
func (inst RichTextScope) Small() RichTextScope          { return RichTextScope{a: inst.a.small()} }
func (inst RichTextScope) SmallRaised() RichTextScope    { return RichTextScope{a: inst.a.smallRaised()} }
func (inst RichTextScope) Raised() RichTextScope         { return RichTextScope{a: inst.a.raised()} }
func (inst RichTextScope) Size(sz float32) RichTextScope { return RichTextScope{a: inst.a.size(sz)} }
func (inst RichTextScope) ExtraLetterSpacing(sp float32) RichTextScope {
	return RichTextScope{a: inst.a.extraLetterSpacing(sp)}
}
func (inst RichTextScope) LineHeight(lh float32) RichTextScope {
	return RichTextScope{a: inst.a.lineHeight(lh)}
}
func (inst RichTextScope) LineHeightDefault() RichTextScope {
	return RichTextScope{a: inst.a.lineHeightDefault()}
}

// TextStyleName selects a custom TextStyle::Name slot — most commonly
// the IDS-bound "ids-display" or "ids-micro" tiers (ADR-0030 §SD3).
// Built-in tiers (Heading/Body/Small/Monospace/Button) stay on their
// dedicated methods (Heading()/Small()/Monospace()).
func (inst RichTextScope) TextStyleName(name string) RichTextScope {
	return RichTextScope{a: inst.a.textStyleName(name)}
}

// End closes the rich text segment and returns to the AtomsFluid scope.
func (inst RichTextScope) End() AtomsFluid { return inst.a.endRichText() }

// --- iter.Seq-based rich text scoping ---

// StyledText opens a rich text scope as an iterator. The defer inside the
// iterator writes EndRichText, so the scope cannot be left unclosed.
//
//	a := c.Atoms()
//	for rt := range a.StyledText("bold") {
//	    rt.Strong()
//	}
//	c.Button(ids, a.Keep()).Send()
func (inst AtomsFluid) StyledText(text string) iter.Seq[RichTextScope] {
	return func(yield func(RichTextScope) bool) {
		scope := inst.BeginRichText(text)
		defer func() { scope.End() }()
		yield(scope)
	}
}

// StyledTextColored opens a colored rich text scope as an iterator.
func (inst AtomsFluid) StyledTextColored(cl, bk color.Color, text string) iter.Seq[RichTextScope] {
	return func(yield func(RichTextScope) bool) {
		scope := inst.BeginRichTextColored(cl, bk, text)
		defer func() { scope.End() }()
		yield(scope)
	}
}

// RichTextLabel displays a single styled rich text label. Style the text inside the loop body.
//
//	for rt := range c.RichTextLabel("hello") {
//	    rt.Strong().Italics()
//	}
func RichTextLabel(text string) iter.Seq[RichTextScope] {
	a := Atoms()
	return func(yield func(RichTextScope) bool) {
		scope := a.BeginRichText(text)
		defer func() { LabelAtoms(scope.End().Keep()).Send() }()
		yield(scope)
	}
}

// RichTextLabelColored displays a single colored styled rich text label.
func RichTextLabelColored(cl, bk color.Color, text string) iter.Seq[RichTextScope] {
	a := Atoms()
	return func(yield func(RichTextScope) bool) {
		scope := a.BeginRichTextColored(cl, bk, text)
		defer func() { LabelAtoms(scope.End().Keep()).Send() }()
		yield(scope)
	}
}
